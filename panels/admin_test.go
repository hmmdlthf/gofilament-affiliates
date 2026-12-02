package panels_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/panels"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/golaravel/pkg/auth"
	"github.com/golaravel/golaravel/pkg/golaravel"
	"github.com/golaravel/golaravel/pkg/ledger"
)

type app struct {
	h     http.Handler
	m     *affiliates.Manager
	clock *time.Time
}

func newApp(t *testing.T) *app {
	t.Helper()
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	a := &app{clock: &now}
	var err error
	a.m, err = affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{Tenancy: true, Now: func() time.Time { return *a.clock }}),
		LinkKey: []byte("k"), Now: func() time.Time { return *a.clock }})
	if err != nil {
		t.Fatal(err)
	}
	user := func(*filament.Context, string) (auth.Authenticatable, error) {
		return &filament.PanelUser{ID: "1", Login: "owner"}, nil
	}
	p := filament.NewPanel("app").Path("/app").TokenValidator(user).
		Tenancy(&filament.TenantConfig{CanAccessTenant: func(*filament.Context, string) bool { return true }})
	panels.Admin(p, a.m)
	g := golaravel.New()
	if err := p.Register(g); err != nil {
		t.Fatal(err)
	}
	a.h = g
	return a
}

func (a *app) call(t *testing.T, tenant, method, path string, body any) (int, string) {
	t.Helper()
	var buf strings.Builder
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "http://example.com/app/api/resources/"+path, strings.NewReader(buf.String()))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer t")
	req.Header.Set("X-Tenant-ID", tenant)
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestAdminScreens(t *testing.T) {
	a := newApp(t)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	if _, err := a.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}}); err != nil {
		t.Fatal(err)
	}

	// an application waits for approval; the owner approves it from the screen
	ap, err := a.m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob Ray", Email: "bob@x.test"})
	if err != nil {
		t.Fatal(err)
	}
	code, list := a.call(t, "pudding", "GET", "affiliates?filter[status]=pending", nil)
	if code != 200 || !strings.Contains(list, "Bob Ray") || !strings.Contains(list, "Pending") {
		t.Fatalf("list: %d %s", code, list)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliates/"+ap.ID+"/actions/approve", map[string]any{}); code != 200 {
		t.Fatalf("approve: %d %s", code, out)
	}
	if got, _ := a.m.Affiliate(ctx, ap.ID); got.Status != affiliates.Active || got.History[len(got.History)-1].By != "owner" {
		t.Fatalf("after approve %+v", got)
	}
	// approving twice is an error, shown as text
	if code, out := a.call(t, "pudding", "POST", "affiliates/"+ap.ID+"/actions/approve", map[string]any{}); code < 400 || strings.Contains(out, "affiliates:") {
		t.Fatalf("approve again: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliates/"+ap.ID+"/actions/suspend", map[string]any{"reason": "complaints"}); code != 200 {
		t.Fatalf("suspend: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliates/"+ap.ID+"/actions/reactivate", map[string]any{}); code != 200 {
		t.Fatalf("reactivate: %d %s", code, out)
	}

	// invite from the screen
	if code, out := a.call(t, "pudding", "POST", "affiliates", map[string]any{"name": "Cy", "email": "cy@x.test"}); code >= 300 {
		t.Fatalf("invite: %d %s", code, out)
	}
	if invs, n, _ := a.m.Invites(ctx, affiliates.InvitePending, 1, 10); n != 1 || invs[0].Email != "cy@x.test" || invs[0].By != "owner" {
		t.Fatalf("invites %+v", invs)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliates", map[string]any{"email": "nope"}); code != 422 || !strings.Contains(out, "email") {
		t.Fatalf("bad invite: %d %s", code, out)
	}

	// a sale earns, the hold ends, the commission shows, and the owner pays it out
	c, err := a.m.RecordSale(ctx, affiliates.Sale{Ref: "bill-1", Currency: "USD", AgentID: ap.ID, Lines: []affiliates.SaleLine{{Ref: "1", Qty: 1, Net: 20000}}})
	if err != nil || c == nil {
		t.Fatal(c, err)
	}
	_, out := a.call(t, "pudding", "GET", "affiliate-commissions", nil)
	if !strings.Contains(out, "bill-1") || !strings.Contains(out, "USD 20.00") || !strings.Contains(out, "Pending") || !strings.Contains(out, "Bob Ray") {
		t.Fatalf("commissions: %s", out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-commissions/"+c.ID+"/actions/release", map[string]any{}); code != 200 {
		t.Fatalf("release: %d %s", code, out)
	}
	_, out = a.call(t, "pudding", "GET", "affiliates", nil)
	if !strings.Contains(out, "USD 20.00") {
		t.Fatalf("owed on the list: %s", out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-commissions/"+c.ID+"/actions/clawback", map[string]any{"amount": "5.00", "reason": "damaged"}); code != 200 {
		t.Fatalf("clawback: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-payouts", map[string]any{"affiliate_id": ap.ID, "amount": "50.00", "method": "cash"}); code != 422 || !strings.Contains(out, "owed") {
		t.Fatalf("too much: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-payouts", map[string]any{"affiliate_id": ap.ID, "amount": "15.00", "method": "cash", "reference": "till 2"}); code >= 300 {
		t.Fatalf("payout: %d %s", code, out)
	}
	_, out = a.call(t, "pudding", "GET", "affiliate-payouts", nil)
	if !strings.Contains(out, "Bob Ray") || !strings.Contains(out, "USD 15.00") || !strings.Contains(out, "till 2") {
		t.Fatalf("payouts: %s", out)
	}
	if bals, _ := a.m.Balances(ctx, ap.ID); len(bals) != 1 || bals[0].Payable != 0 || bals[0].Paid != 1500 {
		t.Fatalf("balances %+v", bals)
	}

	// another tenant's panel sees none of it
	for _, res := range []string{"affiliates", "affiliate-commissions", "affiliate-payouts"} {
		_, out := a.call(t, "cakes", "GET", res, nil)
		if strings.Contains(out, "Bob Ray") || strings.Contains(out, "bill-1") {
			t.Fatalf("%s leaks across tenants: %s", res, out)
		}
	}
	if code, _ := a.call(t, "cakes", "POST", "affiliates/"+ap.ID+"/actions/suspend", map[string]any{"reason": "x"}); code < 400 {
		t.Fatal("another tenant suspended an affiliate")
	}
	if got, _ := a.m.Affiliate(ctx, ap.ID); got.Status != affiliates.Active {
		t.Fatalf("status %s", got.Status)
	}
}
