package affiliates_test

import (
	"context"
	"sync"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/golaravel/pkg/ledger"
	"github.com/golaravel/golaravel/pkg/privacy"
)

// the app's orders hook is declared for later phases
type noOrders struct{}

func (noOrders) Catalog(context.Context) ([]affiliates.CatalogItem, error) { return nil, nil }
func (noOrders) PlaceOrder(context.Context, *affiliates.Affiliate, affiliates.Order) (*affiliates.OrderSummary, error) {
	return nil, nil
}
func (noOrders) Orders(context.Context, *affiliates.Affiliate) ([]affiliates.OrderSummary, error) {
	return nil, nil
}

var _ affiliates.Orders = noOrders{}

func TestOptionsAreChecked(t *testing.T) {
	_, err := affiliates.New(affiliates.Options{})
	is(t, err, affiliates.ErrInvalid)
	_, err = affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore()})
	is(t, err, affiliates.ErrInvalid)
	e := newEnv(t, affiliates.NewMemoryStore())
	_, err = affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{})})
	is(t, err, affiliates.ErrInvalid) // a ledger without tenancy
	m, err := affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: e.led, Orders: noOrders{}})
	ok(t, err)
	if m.OrdersHook() == nil {
		t.Fatal("no orders hook")
	}
	// invitations and cookies need a key
	_, _, err = m.Invite(tenant("x"), affiliates.InviteRequest{Email: "a@b.test"})
	is(t, err, affiliates.ErrDisabled)
}

func TestConcurrentSalesEarnOnce(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		var wg sync.WaitGroup
		ids := make([]string, 6)
		for i := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, err := e.m.RecordSale(s.ctx, sale("race", "c1", "ANN", line("1", 10000)))
				if err == nil && c != nil {
					ids[i] = c.ID
				}
			}()
		}
		wg.Wait()
		_, n, _ := e.m.Commissions(s.ctx, affiliates.CommissionQuery{})
		eq(t, "one commission", n, 1)
		// the ledger holds the commission once, whoever won
		eq(t, "hold", e.balance(t, s.ctx, s.aff).Hold, int64(1000))
		c, _ := e.m.RecordSale(s.ctx, sale("race", "c1", "ANN", line("1", 10000)))
		for _, id := range ids {
			if id != "" && id != c.ID {
				t.Fatalf("got commission %s, want %s", id, c.ID)
			}
		}
	})
}

func TestStoreBasics(t *testing.T) {
	for _, b := range backends() {
		t.Run(b.name, func(t *testing.T) {
			ctx := context.Background()
			s := b.make(t)
			d := &affiliates.Doc{Kind: "k", ID: "1", Tenant: "a", K1: "x", Uniq: "u", Search: "hello", Body: []byte(`{}`)}
			ok(t, s.Create(ctx, d))
			is(t, s.Create(ctx, &affiliates.Doc{Kind: "k", ID: "1", Body: []byte(`{}`)}), affiliates.ErrDuplicate)
			is(t, s.Create(ctx, &affiliates.Doc{Kind: "k", ID: "2", Uniq: "u", Body: []byte(`{}`)}), affiliates.ErrDuplicate)
			ok(t, s.Create(ctx, &affiliates.Doc{Kind: "other", ID: "2", Uniq: "u", Body: []byte(`{}`)})) // unique per kind
			got, err := s.Get(ctx, "k", "1")
			ok(t, err)
			eq(t, "tenant", got.Tenant, "a")
			_, err = s.Get(ctx, "k", "nope")
			is(t, err, affiliates.ErrNotFound)

			// optimistic versions
			stale := *got
			got.K1 = "y"
			ok(t, s.Update(ctx, got))
			eq(t, "version", got.Version, 1)
			is(t, s.Update(ctx, &stale), affiliates.ErrConflict)
			is(t, s.Update(ctx, &affiliates.Doc{Kind: "k", ID: "zzz", Body: []byte(`{}`)}), affiliates.ErrNotFound)

			// the tenant is part of every find
			ok(t, s.Create(ctx, &affiliates.Doc{Kind: "k", ID: "3", Tenant: "b", K1: "y", Body: []byte(`{}`)}))
			_, n, _ := s.Find(ctx, "k", affiliates.Filter{Tenant: "a"})
			eq(t, "a", n, 1)
			_, n, _ = s.Find(ctx, "k", affiliates.Filter{Tenant: "b", K1: "y"})
			eq(t, "b", n, 1)
			_, n, _ = s.Find(ctx, "k", affiliates.Filter{Tenant: ""})
			eq(t, "platform", n, 0)
			_, n, _ = s.Find(ctx, "k", affiliates.Filter{AllTenants: true})
			eq(t, "all", n, 2)
			_, n, _ = s.Find(ctx, "k", affiliates.Filter{AllTenants: true, Search: "HELLO"})
			eq(t, "search", n, 1)
			l, n, _ := s.Find(ctx, "k", affiliates.Filter{AllTenants: true, PerPage: 1, Page: 2, Oldest: true})
			eq(t, "paged total", n, 2)
			eq(t, "page", len(l), 1)
		})
	}
}

func TestSQLStoreRejectsABadPrefix(t *testing.T) {
	_, err := affiliates.NewSQLStore(nil, "sqlite", "bad prefix; drop")
	if err == nil {
		t.Fatal("accepted a bad table prefix")
	}
	s, err := affiliates.NewSQLStore(nil, "sqlite", "platform_")
	ok(t, err)
	eq(t, "table", s.Table(), "platform_affiliate_docs")
}

func TestAffiliateBalancesInOneRead(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		bo := e.affiliate(t, s.ctx, "bo@pudding.test", "Bo Chan")
		idle := e.affiliate(t, s.ctx, "cy@pudding.test", "Cy Dee")
		e.shop(t, "cakes", nil)
		e.earnPayable(t, s, s.aff, "b1", 10000)
		e.earnPayable(t, s, bo, "b2", 30000)
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		e.earnPayable(t, s, bo, "b3", 20000) // still on hold
		_, err := e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: bo.ID, Amount: 1000, Currency: "USD"})
		ok(t, err)
		rows, n, err := e.m.AffiliateBalances(s.ctx, affiliates.AffiliateQuery{})
		ok(t, err)
		eq(t, "affiliates", n, 3)
		got := map[string]affiliates.AffiliateBalance{}
		for _, r := range rows {
			got[r.Affiliate.ID] = r
		}
		eq(t, "ann payable", got[s.aff.ID].Balances[0].Payable, int64(1000))
		b := got[bo.ID].Balances[0]
		eq(t, "bo payable", b.Payable, int64(2000))
		eq(t, "bo hold", b.Hold, int64(2000))
		eq(t, "bo paid", b.Paid, int64(1000))
		eq(t, "idle affiliate has none", len(got[idle.ID].Balances), 0)
		_, _, err = e.m.AffiliateBalances(context.Background(), affiliates.AffiliateQuery{})
		is(t, err, privacy.ErrTenantMissing)
	})
}
