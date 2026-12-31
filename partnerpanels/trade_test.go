package partnerpanels_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/privacy"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
)

type shopTrade struct{ rates map[string]int }

func (s *shopTrade) Open(_ context.Context, p *partners.Partner, d int) (string, error) {
	s.rates[p.ID] = d
	return "c-" + p.ID, nil
}
func (s *shopTrade) Close(_ context.Context, p *partners.Partner) error {
	delete(s.rates, p.ID)
	return nil
}
func (s *shopTrade) Prices(_ context.Context, p *partners.Partner, _ string, _, _ int) ([]partners.TradePrice, int, error) {
	return []partners.TradePrice{{Ref: "1", Name: "Laptop stand", List: 10000, Price: int64(10000 - s.rates[p.ID]), Currency: "USD"}}, 1, nil
}
func (s *shopTrade) Bills(context.Context, *partners.Partner, int, int) ([]partners.TradeBill, int, error) {
	return []partners.TradeBill{{Ref: "INV-7", At: time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), Total: 8000, Open: 3000, Currency: "USD"}}, 1, nil
}
func (s *shopTrade) Owed(context.Context, *partners.Partner) (map[string]int64, error) {
	return map[string]int64{"USD": 3000}, nil
}

type tradePanels struct {
	t *testing.T
	h http.Handler
	m *partners.Manager
	// denied are the actions staff may not do
	denied map[string]bool
	trade  *shopTrade
}

func newTradePanels(t *testing.T) *tradePanels {
	t.Helper()
	a := &tradePanels{t: t, denied: map[string]bool{}, trade: &shopTrade{rates: map[string]int{}}}
	var err error
	a.m, err = partners.New(partners.Options{Store: partners.NewMemoryStore(), Trade: a.trade, BaseURL: "https://app.test", Prefix: "/resellers",
		PortalURL: "/partner", LinkKey: []byte("0123456789abcdef0123456789abcdef"), Config: partners.Config{Resellers: true, Distributors: true},
		Scope: partnerpanels.PanelScope, SiteURL: func(s string) string { return "https://" + s + ".test" }})
	if err != nil {
		t.Fatal(err)
	}
	any := &filament.TenantConfig{CanAccessTenant: func(*filament.Context, string) bool { return true }}
	staff := filament.NewPanel("app").Path("/app").Tenancy(any).TokenValidator(func(*filament.Context, string) (auth.Authenticatable, error) {
		return &filament.PanelUser{ID: "1", Login: "owner", Email: "boss@shop.test"}, nil
	})
	partnerpanels.TradeAdmin(staff, a.m, partnerpanels.TradeOptions{Can: func(_ *filament.Context, action string) bool { return !a.denied[action] }})
	portal := filament.NewPanel("partner").Path("/partner").Tenancy(any)
	partnerpanels.TradePortal(portal, a.m)
	g := golaravel.New()
	for _, p := range []*filament.Panel{staff, portal} {
		if err := p.Register(g); err != nil {
			t.Fatal(err)
		}
	}
	a.h = g
	return a
}

func (a *tradePanels) do(shop, token, method, path string, body any) (int, string) {
	a.t.Helper()
	var buf strings.Builder
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "http://example.com"+path, strings.NewReader(buf.String()))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("X-Tenant-ID", shop)
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// staff calls the shop's admin and expects it to work.
func (a *tradePanels) staff(shop, method, path string, body any) string {
	a.t.Helper()
	code, out := a.do(shop, "t", method, "/app/api/resources/"+path, body)
	if code >= 300 {
		a.t.Fatalf("%s %s: %d %s", method, path, code, out)
	}
	return out
}

func (a *tradePanels) login(shop, email, password string) string {
	a.t.Helper()
	_, out := a.do(shop, "", "POST", "/partner/api/login", map[string]string{"username": email, "email": email, "password": password})
	var v struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal([]byte(out), &v)
	return v.Token
}

func shopCtx(id string) context.Context { return privacy.WithTenantID(context.Background(), id) }

func (a *tradePanels) accept(shop, email string) *partners.Partner {
	a.t.Helper()
	c := shopCtx(shop)
	list, _, err := a.m.Invites(c, partners.Filter{})
	if err != nil {
		a.t.Fatal(err)
	}
	for _, i := range list {
		if i.Email == email && i.UsedAt.IsZero() {
			p, err := a.m.Apply(c, partners.Application{Kind: i.Kind, Name: "Co " + email, Email: email, Invite: i.ID, Password: "long enough"})
			if err != nil {
				a.t.Fatal(err)
			}
			return p
		}
	}
	a.t.Fatalf("no invitation for %s", email)
	return nil
}

func has(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("no %q in %s", w, out)
		}
	}
}

func hasNot(t *testing.T, out string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if strings.Contains(out, w) {
			t.Errorf("%q in %s", w, out)
		}
	}
}

func TestTradeAdminRunsTheShopsOwnProgram(t *testing.T) {
	a := newTradePanels(t)
	// without a level a discount must be given
	if code, out := a.do("one", "t", "POST", "/app/api/resources/resellers", map[string]any{"email": "ann@r.test"}); code < 400 || !strings.Contains(out, "enter a discount") {
		t.Fatalf("no discount: %d %s", code, out)
	}
	a.staff("one", "POST", "reseller-levels", map[string]any{"kind": "reseller", "name": "Silver", "discount_pct": "10"})
	a.staff("one", "POST", "reseller-levels", map[string]any{"kind": "reseller", "name": "ذهبي", "discount_pct": "20"})
	a.staff("one", "POST", "resellers", map[string]any{"email": "ann@r.test", "name": "Ann"})
	has(t, a.staff("one", "GET", "partner-invites", nil), "ann@r.test", "https://one.test/resellers/apply/reseller", "10% off")
	ann := a.accept("one", "ann@r.test")
	has(t, a.staff("one", "GET", "resellers", nil), "ann@r.test", "Silver", `"discount":"10%"`, `"status_text":"Active"`)
	hasNot(t, a.staff("two", "GET", "resellers", nil), "ann@r.test")
	if code, _ := a.do("two", "t", "GET", "/app/api/resources/resellers/"+ann.ID, nil); code != 404 {
		t.Errorf("shop two opens a reseller of shop one: %d", code)
	}
	if code, _ := a.do("one", "t", "GET", "/app/api/resources/distributors/"+ann.ID, nil); code != 404 {
		t.Errorf("a reseller under distributors: %d", code)
	}
	// a level and a discount of its own
	levels, _ := a.m.Tiers(shopCtx("one"), partners.Reseller)
	gold := levels[len(levels)-1]
	a.staff("one", "PUT", "resellers/"+ann.ID, map[string]any{"name": "Ann & Co", "tier_id": gold.ID, "own_discount": ""})
	if a.trade.rates[ann.ID] != 2000 {
		t.Fatalf("on the higher level %d", a.trade.rates[ann.ID])
	}
	a.staff("one", "PUT", "resellers/"+ann.ID, map[string]any{"own_discount": "12.5"})
	if a.trade.rates[ann.ID] != 1250 {
		t.Fatalf("own discount %d", a.trade.rates[ann.ID])
	}
	has(t, a.staff("one", "GET", "resellers/"+ann.ID, nil), "12.5%", "30.00")
	a.staff("one", "PUT", "resellers/"+ann.ID, map[string]any{"own_discount": ""})
	a.staff("one", "PUT", "reseller-levels/"+gold.ID, map[string]any{"name": gold.Name, "discount_pct": "25"})
	if a.trade.rates[ann.ID] != 2500 {
		t.Fatalf("after the level's change %d", a.trade.rates[ann.ID])
	}
	// a distributor and its reseller, approved by staff
	a.staff("one", "POST", "distributors", map[string]any{"email": "dan@d.test", "own_discount": "30"})
	dan := a.accept("one", "dan@d.test")
	tok := a.login("one", "dan@d.test", "long enough")
	if code, out := a.do("one", tok, "POST", "/partner/api/resources/my-resellers", map[string]any{"email": "rob@r.test"}); code >= 300 {
		t.Fatalf("a distributor invites: %d %s", code, out)
	}
	rob := a.accept("one", "rob@r.test")
	_, dash := a.do("one", "t", "GET", "/app/api/widgets", nil)
	has(t, dash, "New applications are waiting")
	a.denied["approve"] = true
	if code, _ := a.do("one", "t", "POST", "/app/api/resources/resellers/"+rob.ID+"/actions/approve", map[string]any{"own_discount": "5"}); code < 400 {
		t.Error("approved without the permission")
	}
	a.denied["approve"] = false
	a.staff("one", "POST", "resellers/"+rob.ID+"/actions/approve", map[string]any{"own_discount": "5"})
	if a.trade.rates[rob.ID] != 500 {
		t.Fatalf("approved at %d", a.trade.rates[rob.ID])
	}
	has(t, a.staff("one", "GET", "resellers/"+rob.ID, nil), "Co dan@d.test")
	has(t, a.staff("one", "GET", "distributors/"+dan.ID, nil), "Co rob@r.test")
	// staff may name a distributor for a reseller they invite: no review
	a.staff("one", "POST", "resellers", map[string]any{"email": "sue@r.test", "own_discount": "8", "parent_id": dan.ID})
	if p := a.accept("one", "sue@r.test"); p.Status != partners.Active || p.ParentID != dan.ID {
		t.Fatalf("invited by staff under a distributor: %+v", p)
	}
	if code, _ := a.do("one", "t", "POST", "/app/api/resources/resellers", map[string]any{"email": "x@r.test", "own_discount": "8", "parent_id": ann.ID}); code < 400 {
		t.Error("a reseller taken as distributor")
	}
	a.staff("one", "POST", "resellers/"+ann.ID+"/actions/suspend", map[string]any{"reason": "late"})
	a.staff("one", "POST", "resellers/"+ann.ID+"/actions/reactivate", nil)
	a.staff("one", "POST", "resellers/"+ann.ID+"/actions/terminate", map[string]any{"reason": "closed"})
	if _, ok := a.trade.rates[ann.ID]; ok {
		t.Error("the discount stays after the end")
	}
	// joining
	a.staff("one", "PUT", "reseller-settings/settings", map[string]any{"join_reseller": "both", "notify": "a@shop.test, b@shop.test"})
	has(t, a.staff("one", "GET", "reseller-settings", nil), "https://one.test/partner", "https://one.test/resellers/apply/reseller", "a@shop.test, b@shop.test")
	hasNot(t, a.staff("two", "GET", "reseller-settings", nil), "apply/reseller")
	if code, _ := a.do("one", "t", "PUT", "/app/api/resources/reseller-settings/settings", map[string]any{"notify": "nobody"}); code < 400 {
		t.Error("a bad address is saved")
	}
}

func TestTradePortalShowsOnlyTheirOwn(t *testing.T) {
	a := newTradePanels(t)
	c := shopCtx("one")
	ag, err := a.m.PublishAgreement(c, partners.Agreement{Kind: partners.Reseller, Key: partners.AgreementKeyPartner, Title: "Terms", Body: "Be fair.", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"ann@r.test", "bob@r.test"} {
		a.staff("one", "POST", "resellers", map[string]any{"email": e, "own_discount": "20"})
	}
	ann, bob := a.accept("one", "ann@r.test"), a.accept("one", "bob@r.test")
	if a.login("one", "ann@r.test", "wrong pass") != "" || a.login("two", "ann@r.test", "long enough") != "" {
		t.Fatal("signed in with a wrong password or in another shop")
	}
	tok := a.login("one", "ann@r.test", "long enough")
	get := func(path string) string {
		t.Helper()
		_, out := a.do("one", tok, "GET", "/partner/api/"+path, nil)
		return out
	}
	hasNot(t, get("resources/my-prices"), "Laptop stand")
	has(t, get("widgets"), "Read and accept the agreement")
	if code, out := a.do("one", tok, "POST", "/partner/api/resources/partner-agreements/"+ag.ID+"/actions/accept", nil); code >= 300 {
		t.Fatalf("accept: %d %s", code, out)
	}
	has(t, get("resources/my-prices"), "Laptop stand", "100.00", "80.00")
	has(t, get("resources/my-purchases"), "INV-7", "80.00", "30.00", "To pay")
	has(t, get("widgets"), "20%")
	has(t, get("resources/my-details"), ann.ID)
	hasNot(t, get("resources/my-details"), bob.ID)
	if code, _ := a.do("one", tok, "PUT", "/partner/api/resources/my-details/"+bob.ID, map[string]any{"phone": "1"}); code < 400 {
		t.Error("ann changes bob's details")
	}
	if code, out := a.do("one", tok, "PUT", "/partner/api/resources/my-details/"+ann.ID, map[string]any{"phone": "077", "email": "x@x.test"}); code >= 300 {
		t.Errorf("own details: %d %s", code, out)
	}
	if p, _ := a.m.Partner(c, ann.ID); p.Phone != "077" || p.Email != "ann@r.test" {
		t.Errorf("details %q %q", p.Phone, p.Email)
	}
	// a reseller has no resellers
	if code, _ := a.do("one", tok, "POST", "/partner/api/resources/my-resellers", map[string]any{"email": "z@r.test"}); code < 400 {
		t.Error("a reseller invites a reseller")
	}
	// a token works in its own shop, until they are suspended
	if code, _ := a.do("two", tok, "GET", "/partner/api/resources/my-details", nil); code == 200 {
		t.Error("the token works in another shop")
	}
	if _, err := a.m.Suspend(c, ann.ID, "late", "boss"); err != nil {
		t.Fatal(err)
	}
	if code, _ := a.do("one", tok, "GET", "/partner/api/resources/my-details", nil); code == 200 {
		t.Error("suspended, yet signed in")
	}
}
