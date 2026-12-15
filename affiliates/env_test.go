package affiliates_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/mattn/go-sqlite3"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/golaravel/pkg/database"
	"github.com/golaravel/golaravel/pkg/events"
	"github.com/golaravel/golaravel/pkg/ledger"
	"github.com/golaravel/golaravel/pkg/payment"
	"github.com/golaravel/golaravel/pkg/session"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }
func (c *clock) days(n int)          { c.add(time.Duration(n) * 24 * time.Hour) }

type env struct {
	m     *affiliates.Manager
	led   *ledger.Ledger
	pay   *payment.Manager
	ev    *events.Dispatcher
	clock *clock
	store affiliates.Store

	mu     sync.Mutex
	fired  []string
	events []affiliates.Event
	// isSelf is the app's self-referral hook in the tests.
	self map[string]bool
	// assets is the app's Options.Assets hook in the tests.
	assets func(ctx context.Context, p *affiliates.Product) []affiliates.Asset
}

// backend is a store the tests run on.
type backend struct {
	name string
	make func(t *testing.T) affiliates.Store
}

func backends() []backend {
	bs := []backend{
		{"memory", func(*testing.T) affiliates.Store { return affiliates.NewMemoryStore() }},
		{"sqlite", func(t *testing.T) affiliates.Store {
			return sqlStore(t, "sqlite3", database.SQLite, "file:"+filepath.Join(t.TempDir(), "aff.db")+"?_busy_timeout=5000&_txlock=immediate")
		}},
	}
	if dsn := os.Getenv("TEST_PG_URL"); dsn != "" {
		bs = append(bs, backend{"postgres", func(t *testing.T) affiliates.Store { return sqlStore(t, "pgx", database.Postgres, dsn) }})
	}
	if dsn := os.Getenv("TEST_MYSQL_DSN"); dsn != "" {
		bs = append(bs, backend{"mysql", func(t *testing.T) affiliates.Store { return sqlStore(t, "mysql", database.MySQL, dsn) }})
	}
	return bs
}

var storeN int

func sqlStore(t *testing.T, driver string, d database.Dialect, dsn string) affiliates.Store {
	t.Helper()
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	storeN++
	prefix := fmt.Sprintf("t%d%d_", time.Now().UnixNano()%1e9, storeN)
	s, err := affiliates.NewSQLStore(db, d, prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DROP TABLE IF EXISTS " + s.Table()) })
	for range 2 { // Migrate is repeatable
		if err := s.Migrate(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// each runs a test on every store.
func each(t *testing.T, fn func(t *testing.T, e *env)) {
	t.Helper()
	for _, b := range backends() {
		t.Run(b.name, func(t *testing.T) { fn(t, newEnv(t, b.make(t))) })
	}
}

func newEnv(t *testing.T, store affiliates.Store) *env {
	t.Helper()
	ctx := context.Background()
	ev := events.NewDispatcher()
	clk := &clock{t: time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)}
	reg := payment.NewRegistry()
	reg.Register(payment.TestDriver())
	reg.Register(payment.ManualPayoutDriver())
	pay := payment.NewManager(payment.Options{Registry: reg, BaseURL: "https://shop.test", Events: ev, Tenancy: true,
		Encrypter: session.NewEncrypter("affiliates-test-key")})
	led := ledger.New(ledger.Options{Tenancy: true, Now: clk.now})
	e := &env{led: led, pay: pay, ev: ev, clock: clk, store: store, self: map[string]bool{}}
	m, err := affiliates.New(affiliates.Options{Store: store, Ledger: led, Payments: pay, Events: ev, LinkKey: []byte("link-key"),
		BaseURL: "https://shop.test", Now: clk.now, PortalURL: "https://shop.test/affiliate",
		Scope: func(ctx context.Context, r *http.Request) context.Context {
			return affiliates.ForTenant(ctx, r.Header.Get("X-Tenant"))
		},
		IsSelf: func(_ context.Context, a *affiliates.Affiliate, customerRef, _ string) bool {
			return e.self[a.ID+"|"+customerRef]
		},
		Assets: func(ctx context.Context, p *affiliates.Product) []affiliates.Asset {
			if e.assets == nil {
				return nil
			}
			return e.assets(ctx, p)
		}})
	if err != nil {
		t.Fatal(err)
	}
	e.m = m
	for _, n := range []string{affiliates.EventCommissionCreated, affiliates.EventCommissionPayable, affiliates.EventCommissionReversed,
		affiliates.EventPayoutRecorded, affiliates.EventPayoutUpdated, affiliates.EventInvited,
		"affiliates.affiliate.pending", "affiliates.affiliate.active", "affiliates.affiliate.rejected", "affiliates.affiliate.suspended",
		"affiliates.affiliate.terminated", affiliates.EventTermsAccepted, affiliates.EventRemindInvite,
		affiliates.EventRemindApplication, affiliates.EventRemindTerms} {
		ev.Listen(n, func(name string) events.Listener {
			return func(p any) error {
				e.mu.Lock()
				defer e.mu.Unlock()
				e.fired = append(e.fired, name)
				if x, ok := p.(affiliates.Event); ok {
					e.events = append(e.events, x)
				}
				return nil
			}
		}(n))
	}
	_ = ctx
	return e
}

func (e *env) saw(name string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, f := range e.fired {
		if f == name {
			n++
		}
	}
	return n
}

// last is the payload of the latest event of a name.
func (e *env) last(name string) affiliates.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out affiliates.Event
	for i, f := range e.fired {
		if f == name && i < len(e.events) {
			out = e.events[i]
		}
	}
	return out
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func eq[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

// tenant scopes ctx to a tenant.
func tenant(id string) context.Context { return affiliates.ForTenant(context.Background(), id) }

// shop sets a tenant up: a USD program (7 days hold), a default plan of 10%
// and an active affiliate with a code.
type shop struct {
	ctx  context.Context
	aff  *affiliates.Affiliate
	code *affiliates.Code
	plan *affiliates.Plan
}

func (e *env) shop(t *testing.T, id string, mod func(p *affiliates.Program)) *shop {
	t.Helper()
	ctx := tenant(id)
	p := affiliates.Program{Name: id, Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 7, WindowDays: 30}
	if mod != nil {
		mod(&p)
	}
	must(e.m.SaveProgram(ctx, p))
	plan := must(e.m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}}))
	return &shop{ctx: ctx, plan: plan, aff: e.affiliate(t, ctx, "ann@"+id+".test", "Ann Lee"), code: nil}
}

// affiliate invites and accepts an active affiliate with a code.
func (e *env) affiliate(t *testing.T, ctx context.Context, email, name string) *affiliates.Affiliate {
	t.Helper()
	_, tok, err := e.m.Invite(ctx, affiliates.InviteRequest{Email: email, Name: name})
	ok(t, err)
	a, err := e.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	ok(t, err)
	return a
}

func (e *env) code(t *testing.T, ctx context.Context, a *affiliates.Affiliate, code string) *affiliates.Code {
	t.Helper()
	c, err := e.m.CreateCode(ctx, a.ID, code, "")
	ok(t, err)
	return c
}

func line(ref string, net int64) affiliates.SaleLine {
	return affiliates.SaleLine{Ref: ref, ProductRef: "p-" + ref, CategoryRef: "cat", Qty: 1, Net: net}
}

func sale(ref, customer, code string, lines ...affiliates.SaleLine) affiliates.Sale {
	return affiliates.Sale{Ref: ref, CustomerRef: customer, Code: code, Currency: "USD", Lines: lines}
}

func (e *env) balance(t *testing.T, ctx context.Context, a *affiliates.Affiliate) affiliates.Balance {
	t.Helper()
	bals, err := e.m.Balances(ctx, a.ID)
	ok(t, err)
	for _, b := range bals {
		if b.Currency == "USD" {
			return b
		}
	}
	return affiliates.Balance{Currency: "USD"}
}

var _ = strings.ToUpper
