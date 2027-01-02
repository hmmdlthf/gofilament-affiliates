package panels_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	gopath "path"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/panels"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
)

type app struct {
	h     http.Handler
	m     *affiliates.Manager
	clock *time.Time
}

func newApp(t *testing.T, mod ...func(*affiliates.Options)) *app {
	t.Helper()
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	a := &app{clock: &now}
	var err error
	eo := affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{Tenancy: true, Now: func() time.Time { return *a.clock }}),
		LinkKey: []byte("k"), BaseURL: "https://shop.test", PortalURL: "/affiliate", Now: func() time.Time { return *a.clock }}
	for _, fn := range mod {
		fn(&eo)
	}
	a.m, err = affiliates.New(eo)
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

// dashboard is what the panel's dashboard shows.
func (a *app) dashboard(t *testing.T, tenant string) string {
	t.Helper()
	code, out := a.call(t, tenant, "GET", "../widgets", nil)
	if code != 200 {
		t.Fatalf("dashboard: %d %s", code, out)
	}
	return out
}

func (a *app) call(t *testing.T, tenant, method, path string, body any) (int, string) {
	t.Helper()
	var buf strings.Builder
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "http://example.com"+gopath.Join("/app/api/resources", path), strings.NewReader(buf.String()))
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

func TestProgramAndPlanScreens(t *testing.T) {
	a := newApp(t)
	ctx := affiliates.ForTenant(context.Background(), "pudding")

	// before it is saved the screen shows the defaults
	_, out := a.call(t, "pudding", "GET", "affiliate-program", nil)
	if !strings.Contains(out, "Not yet") {
		t.Fatalf("defaults: %s", out)
	}
	if code, out := a.call(t, "pudding", "PUT", "affiliate-program/program", map[string]any{"currency": "xx"}); code != 422 || !strings.Contains(out, "currency") {
		t.Fatalf("bad currency: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "PUT", "affiliate-program/program", map[string]any{"name": "Pudding Pals", "currency": "usd", "join_mode": "both",
		"hold_days": "10", "payout_threshold": "25.00", "touch": "last", "window_days": "14", "mask_customer_names": true,
		"coupon_type": "percent", "coupon_value": "7.5"}); code >= 300 {
		t.Fatalf("save program: %d %s", code, out)
	}
	p, _ := a.m.Program(ctx)
	if !p.Saved || p.Currency != "USD" || p.JoinMode != affiliates.JoinBoth || p.HoldDays != 10 || p.PayoutThreshold != 2500 ||
		p.Touch != affiliates.LastTouch || p.WindowDays != 14 || !p.MaskCustomerNames || p.Coupon.Type != affiliates.DiscountPercent || p.Coupon.Value != 750 {
		t.Fatalf("program %+v", p)
	}
	// a partial update keeps the rest
	if code, out := a.call(t, "pudding", "PUT", "affiliate-program/program", map[string]any{"hold_days": "3"}); code >= 300 {
		t.Fatalf("partial: %d %s", code, out)
	}
	if p, _ = a.m.Program(ctx); p.HoldDays != 3 || p.Currency != "USD" || p.Coupon.Value != 750 || p.PayoutThreshold != 2500 {
		t.Fatalf("after partial %+v", p)
	}
	if _, out := a.call(t, "cakes", "GET", "affiliate-program", nil); strings.Contains(out, "Pudding Pals") {
		t.Fatalf("program leaks across tenants: %s", out)
	}

	// plans, with their rules
	rules := []any{
		map[string]any{"type": "percent", "rate": "12.5", "match": "all", "duration": "lifetime"},
		map[string]any{"type": "fixed", "amount": "2.00", "per": "unit", "match": "category", "refs": "drinks, snacks", "duration": "months", "months": "6"},
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-plans", map[string]any{"name": "Gold", "default": true, "rule_items": rules}); code >= 300 {
		t.Fatalf("create plan: %d %s", code, out)
	}
	plans, _ := a.m.Plans(ctx)
	if len(plans) != 1 || !plans[0].Default || len(plans[0].Rules) != 2 {
		t.Fatalf("plans %+v", plans)
	}
	r0, r1 := plans[0].Rules[0], plans[0].Rules[1]
	if r0.Type != affiliates.Percent || r0.Rate != 1250 || r1.Type != affiliates.Fixed || r1.Amount != 200 || r1.Per != affiliates.PerUnit ||
		r1.Match != affiliates.MatchCategory || len(r1.Refs) != 2 || r1.Refs[1] != "snacks" || r1.Duration != affiliates.ForMonths || r1.Months != 6 {
		t.Fatalf("rules %+v", plans[0].Rules)
	}
	_, out = a.call(t, "pudding", "GET", "affiliate-plans", nil)
	if !strings.Contains(out, "12.5% on everything") || !strings.Contains(out, "USD 2.00 per unit on category drinks, snacks, for 6 months") {
		t.Fatalf("plan list: %s", out)
	}
	_, out = a.call(t, "pudding", "GET", "affiliate-plans/"+plans[0].ID, nil)
	if !strings.Contains(out, `"rate":"12.5"`) || !strings.Contains(out, `"amount":"2.00"`) {
		t.Fatalf("plan record: %s", out)
	}
	if code, out := a.call(t, "pudding", "PUT", "affiliate-plans/"+plans[0].ID, map[string]any{"name": "Gold+", "default": true,
		"rule_items": []any{map[string]any{"type": "percent", "rate": "15"}}}); code >= 300 {
		t.Fatalf("edit plan: %d %s", code, out)
	}
	if got, _ := a.m.Plan(ctx, plans[0].ID); got.Name != "Gold+" || len(got.Rules) != 1 || got.Rules[0].Rate != 1500 {
		t.Fatalf("edited %+v", got)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-plans", map[string]any{"name": "Bad", "rule_items": []any{map[string]any{"type": "percent", "rate": "250"}}}); code != 422 {
		t.Fatalf("bad rate: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-plans", map[string]any{"name": "Empty"}); code != 422 {
		t.Fatalf("no rules: %d %s", code, out)
	}
	if _, out := a.call(t, "cakes", "GET", "affiliate-plans", nil); strings.Contains(out, "Gold") {
		t.Fatalf("plans leak across tenants: %s", out)
	}
	if code, _ := a.call(t, "cakes", "PUT", "affiliate-plans/"+plans[0].ID, map[string]any{"name": "Hijack", "rule_items": rules}); code < 400 {
		t.Fatal("another tenant edited a plan")
	}
}

func TestAdminCodes(t *testing.T) {
	a := newApp(t)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	a.m.SaveProgram(ctx, affiliates.Program{Currency: "USD"})
	_, tok, _ := a.m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann Lee"})
	ann, _ := a.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	if code, out := a.call(t, "pudding", "POST", "affiliate-codes", map[string]any{"affiliate_id": ann.ID, "code": "ann10", "label": "Flyer"}); code >= 300 {
		t.Fatalf("create: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-codes", map[string]any{"affiliate_id": ann.ID, "code": "ANN10"}); code != 422 {
		t.Fatalf("duplicate: %d %s", code, out)
	}
	_, out := a.call(t, "pudding", "GET", "affiliate-codes", nil)
	if !strings.Contains(out, "ANN10") || !strings.Contains(out, "Ann Lee") || !strings.Contains(out, "/r/ANN10") {
		t.Fatalf("list: %s", out)
	}
	c, _ := a.m.CodeByValue(ctx, "ANN10")
	if code, out := a.call(t, "pudding", "POST", "affiliate-codes/"+c.ID+"/actions/off", map[string]any{}); code != 200 {
		t.Fatalf("off: %d %s", code, out)
	}
	if c, _ = a.m.CodeByValue(ctx, "ANN10"); c.Active {
		t.Fatal("still on")
	}
	if _, out := a.call(t, "cakes", "GET", "affiliate-codes", nil); strings.Contains(out, "ANN10") {
		t.Fatalf("leak: %s", out)
	}
	if code, _ := a.call(t, "cakes", "POST", "affiliate-codes/"+c.ID+"/actions/on", map[string]any{}); code < 400 {
		t.Fatal("another tenant turned a code on")
	}
}
