package partners_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/events"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"

	"github.com/golaravel/gofilament-affiliates/partners"
)

type shopKey struct{}

func inShop(id string) context.Context {
	return context.WithValue(context.Background(), shopKey{}, id)
}

// fakeTrade remembers the discount of each partner's account.
type fakeTrade struct {
	rates map[string]int
	fail  error
	calls int
}

func (f *fakeTrade) Open(_ context.Context, p *partners.Partner, d int) (string, error) {
	f.calls++
	if f.fail != nil {
		return "", f.fail
	}
	f.rates[p.ID] = d
	return "acct_" + p.ID, nil
}
func (f *fakeTrade) Close(_ context.Context, p *partners.Partner) error {
	delete(f.rates, p.ID)
	return f.fail
}
func (f *fakeTrade) Prices(context.Context, *partners.Partner, string, int, int) ([]partners.TradePrice, int, error) {
	return nil, 0, nil
}
func (f *fakeTrade) Bills(context.Context, *partners.Partner, int, int) ([]partners.TradeBill, int, error) {
	return nil, 0, nil
}
func (f *fakeTrade) Owed(context.Context, *partners.Partner) (map[string]int64, error) {
	return nil, nil
}

type tradeApp struct {
	missing []string // variables without a value
	m       *partners.Manager
	trade   *fakeTrade
	now     time.Time
	seen    []string // scope + " " + event
	full    bool
}

func newTradeApp(t *testing.T) *tradeApp {
	t.Helper()
	a := &tradeApp{trade: &fakeTrade{rates: map[string]int{}}, now: time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)}
	ev := events.NewDispatcher()
	for _, n := range []string{partners.EventInvited, "partners.partner.applied", "partners.partner.active"} {
		ev.Listen(n, func(p any) error {
			a.seen = append(a.seen, p.(partners.Event).Scope+" "+n)
			return nil
		})
	}
	var err error
	a.m, err = partners.New(partners.Options{Store: partners.NewMemoryStore(), Events: ev, Trade: a.trade, BaseURL: "https://app.test",
		AgreementMissing: func(context.Context) ([]string, string) { return a.missing, "Fill in the business details." },
		Prefix:           "/resellers", PortalURL: "/partner", LinkKey: []byte("0123456789abcdef0123456789abcdef"),
		Config:  partners.Config{Resellers: true, Distributors: true},
		Scope:   func(ctx context.Context) string { s, _ := ctx.Value(shopKey{}).(string); return s },
		SiteURL: func(s string) string { return "https://" + s + ".test" },
		CanAdd: func(context.Context) error {
			if a.full {
				return errors.New("the plan is full")
			}
			return nil
		},
		Now: func() time.Time { return a.now }})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func (a *tradeApp) join(t *testing.T, shop string, k partners.Kind, email string, off int) *partners.Partner {
	t.Helper()
	ctx := inShop(shop)
	i, _, err := a.m.InviteWith(ctx, partners.InviteRequest{Kind: k, Email: email, By: "boss", Offer: &partners.Offer{Terms: &partners.Terms{MonthlyRate: off}}})
	if err != nil {
		t.Fatal(err)
	}
	return must[*partners.Partner](t)(a.m.Apply(ctx, partners.Application{Kind: k, Name: email, Email: email, Invite: i.ID, Password: "long enough"}))
}

func TestTradeScopesKeepShopsApart(t *testing.T) {
	a := newTradeApp(t)
	p := a.join(t, "one", partners.Reseller, "ann@r.test", 2000)
	// the same email may resell for another shop
	q := a.join(t, "two", partners.Reseller, "ann@r.test", 500)
	if a.trade.rates[p.ID] != 2000 || a.trade.rates[q.ID] != 500 {
		t.Fatalf("rates %v", a.trade.rates)
	}
	if _, err := a.m.Partner(inShop("two"), p.ID); !errors.Is(err, partners.ErrNotFound) {
		t.Fatalf("shop two reads a partner of shop one: %v", err)
	}
	if _, n, _ := a.m.Partners(inShop("two"), partners.PartnerQuery{}); n != 1 {
		t.Fatalf("shop two lists %d", n)
	}
	if _, _, err := a.m.Partners(context.Background(), partners.PartnerQuery{}); !errors.Is(err, partners.ErrScope) {
		t.Fatalf("no shop: %v", err)
	}
	if q, err := a.m.Partner(partners.ForScope(context.Background(), "one"), p.ID); err != nil || q.ID != p.ID {
		t.Fatalf("ForScope: %v", err)
	}
	if _, err := a.m.Settings(context.Background()); !errors.Is(err, partners.ErrScope) {
		t.Fatalf("settings without a shop: %v", err)
	}
	must[*partners.Settings](t)(a.m.UpdateSettings(inShop("one"), func(s *partners.Settings) error {
		s.Join = map[partners.Kind]partners.JoinMode{partners.Reseller: partners.JoinOpen}
		return nil
	}))
	if s := must[*partners.Settings](t)(a.m.Settings(inShop("two"))); s.JoinMode(partners.Reseller) == partners.JoinOpen {
		t.Fatal("a setting of shop one reached shop two")
	}
	tok := a.m.AccessToken(inShop("one"), p)
	if _, err := a.m.PartnerByToken(inShop("one"), tok); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.PartnerByToken(inShop("two"), tok); err == nil {
		t.Fatal("a token of shop one works in shop two")
	}
	a.now = a.now.Add(13 * time.Hour)
	if _, err := a.m.PartnerByToken(inShop("one"), tok); err == nil {
		t.Fatal("the token never expires")
	}
	if got := strings.Join(a.seen, "|"); !strings.HasPrefix(got, "one "+partners.EventInvited+"|one partners.partner.applied|one partners.partner.active|two ") {
		t.Fatalf("events %s", got)
	}
}

func TestTradeAccountFollowsThePartner(t *testing.T) {
	a := newTradeApp(t)
	ctx := inShop("one")
	tier := must[*partners.Tier](t)(a.m.SaveTier(ctx, &partners.Tier{Kind: partners.Reseller, Key: "gold", Name: "Gold", Discount: 1500}))
	p := a.join(t, "one", partners.Reseller, "ann@r.test", 2000)
	if p.Status != partners.Active || !p.TradeOpen || p.TradeRef != "acct_"+p.ID {
		t.Fatalf("invited partner %+v", p)
	}
	// from its own discount to the level's
	p = must[*partners.Partner](t)(a.m.SetTerms(ctx, p.ID, nil, "boss"))
	if p.TierID != tier.ID || a.trade.rates[p.ID] != 1500 {
		t.Fatalf("level %q rate %d", p.TierID, a.trade.rates[p.ID])
	}
	// the level's new discount applies at once
	tier.Discount = 2500
	must[*partners.Tier](t)(a.m.SaveTier(ctx, tier))
	if a.trade.rates[p.ID] != 2500 {
		t.Fatalf("after the level changed %d", a.trade.rates[p.ID])
	}
	n := a.trade.calls
	must[partners.DueResult](t)(a.m.RunDue(ctx))
	if a.trade.calls != n {
		t.Fatal("RunDue opened an account that was right")
	}
	must[*partners.Partner](t)(a.m.Suspend(ctx, p.ID, "late", "boss"))
	if _, ok := a.trade.rates[p.ID]; ok {
		t.Fatal("a suspended partner keeps the discount")
	}
	if _, err := a.m.CheckCredentials(ctx, "ann@r.test", "long enough"); !errors.Is(err, partners.ErrStatus) {
		t.Fatalf("suspended sign-in: %v", err)
	}
	// an account that can't be opened is tried again
	a.trade.fail = errors.New("database away")
	must[*partners.Partner](t)(a.m.Reactivate(ctx, p.ID, "boss"))
	if p = must[*partners.Partner](t)(a.m.Partner(ctx, p.ID)); p.TradeOpen || p.TradeError == "" {
		t.Fatalf("failed open %+v", p)
	}
	a.trade.fail = nil
	must[partners.DueResult](t)(a.m.RunDue(ctx))
	if p = must[*partners.Partner](t)(a.m.Partner(ctx, p.ID)); !p.TradeOpen || p.TradeError != "" || a.trade.rates[p.ID] != 2500 {
		t.Fatalf("after RunDue %+v", p)
	}
	must[*partners.Partner](t)(a.m.Terminate(ctx, p.ID, "done", "boss"))
	if len(a.trade.rates) != 0 {
		t.Fatal("a former partner keeps the discount")
	}
}

func TestTradeDistributorsBringResellers(t *testing.T) {
	a := newTradeApp(t)
	ctx := inShop("one")
	d := a.join(t, "one", partners.Distributor, "dan@d.test", 3000)
	i, link, err := a.m.InviteResellerAs(ctx, d.ID, "rob@r.test", "Rob", partners.PartnerBills)
	if err != nil || !strings.HasPrefix(link, "https://one.test/resellers/apply/reseller?invite=") {
		t.Fatalf("link %q: %v", link, err)
	}
	r := must[*partners.Partner](t)(a.m.Apply(ctx, partners.Application{Kind: partners.Reseller, Name: "Rob", Email: "rob@r.test", Invite: i.ID, Password: "long enough"}))
	if r.Status != partners.Applied || r.ParentID != d.ID {
		t.Fatalf("a distributor's reseller needs the shop's yes: %+v", r)
	}
	if _, err := a.m.CheckCredentials(ctx, "rob@r.test", "long enough"); !errors.Is(err, partners.ErrStatus) {
		t.Fatalf("sign-in before the yes: %v", err)
	}
	must[*partners.Partner](t)(a.m.Approve(ctx, r.ID, partners.ApproveRequest{By: "boss", Terms: &partners.Terms{MonthlyRate: 1000}}))
	if a.trade.rates[r.ID] != 1000 {
		t.Fatalf("rates %v", a.trade.rates)
	}
	if list := must[[]*partners.Partner](t)(a.m.Resellers(ctx, d.ID)); len(list) != 1 {
		t.Fatalf("resellers %d", len(list))
	}
	// one account per email, whatever the kind
	if _, _, err := a.m.InviteWith(ctx, partners.InviteRequest{Kind: partners.Distributor, Email: "rob@r.test"}); !errors.Is(err, partners.ErrDuplicate) {
		t.Fatalf("second invitation: %v", err)
	}
	a.full = true
	if _, _, err := a.m.InviteWith(ctx, partners.InviteRequest{Kind: partners.Reseller, Email: "new@r.test"}); err == nil || !strings.Contains(err.Error(), "plan is full") {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestTradeAgreementComesFirst(t *testing.T) {
	a := newTradeApp(t)
	ctx := inShop("one")
	ag := must[*partners.Agreement](t)(a.m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Reseller, Key: partners.AgreementKeyPartner,
		Title: "Reseller terms", Body: "{{partner.name}} buys at our prices less the agreed discount.", Required: true}))
	p := a.join(t, "one", partners.Reseller, "ann@r.test", 2000)
	if p.Status != partners.Onboarding || len(a.trade.rates) != 0 {
		t.Fatalf("before accepting %s %v", p.Status, a.trade.rates)
	}
	if _, err := a.m.CheckCredentials(ctx, "ANN@r.test", "long enough"); err != nil {
		t.Fatalf("they sign in to accept it: %v", err)
	}
	must[*partners.Acceptance](t)(a.m.Accept(ctx, p.ID, ag.ID, partners.AcceptInfo{UserID: p.ID}))
	if p = must[*partners.Partner](t)(a.m.Partner(ctx, p.ID)); p.Status != partners.Active || a.trade.rates[p.ID] != 2000 {
		t.Fatalf("after accepting %s %v", p.Status, a.trade.rates)
	}
}

func TestTradeSignIn(t *testing.T) {
	a := newTradeApp(t)
	ctx := inShop("one")
	p := a.join(t, "one", partners.Reseller, "ann@r.test", 2000)
	for _, c := range [][2]string{{"ann@r.test", "wrong password"}, {"nobody@r.test", "long enough"}, {"", "long enough"}} {
		if _, err := a.m.CheckCredentials(ctx, c[0], c[1]); !errors.Is(err, partners.ErrCredentials) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if _, err := a.m.CheckCredentials(inShop("two"), "ann@r.test", "long enough"); !errors.Is(err, partners.ErrCredentials) {
		t.Errorf("other shop: %v", err)
	}
	if got := must[*partners.Partner](t)(a.m.CheckCredentials(ctx, "ann@r.test", "long enough")); got.ID != p.ID {
		t.Errorf("signed in as %s", got.ID)
	}
	if _, err := a.m.Apply(ctx, partners.Application{Kind: partners.Reseller, Name: "x", Email: "x@r.test", Password: "short"}); err == nil {
		t.Error("a short password is taken")
	}
}

func TestTradeApplyPage(t *testing.T) {
	a := newTradeApp(t)
	ctx := inShop("one")
	r := golaravel.New()
	a.m.Routes(r)
	do := func(method, target string, form url.Values) (int, string) {
		req := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req.WithContext(ctx))
		return w.Code, w.Body.String()
	}
	if code, _ := do("GET", "/resellers/apply/reseller", nil); code != http.StatusNotFound {
		t.Fatalf("open page while by invitation: %d", code)
	}
	_, link, err := a.m.InviteWith(ctx, partners.InviteRequest{Kind: partners.Reseller, Email: "ann@r.test", Offer: &partners.Offer{Terms: &partners.Terms{MonthlyRate: 2000}}})
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(link, "https://one.test")
	code, body := do("GET", path, nil)
	if code != 200 || !strings.Contains(body, "20% off our prices") || !strings.Contains(body, `type="password"`) || strings.Contains(body, "review") {
		t.Fatalf("form %d %s", code, body)
	}
	form := url.Values{"name": {"Ann"}, "email": {"ann@r.test"}, "invite": {link[strings.Index(link, "invite=")+7:]}}
	if code, body = do("POST", path, form); code != http.StatusUnprocessableEntity {
		t.Fatalf("no password %d", code)
	}
	form.Set("password", "secret word")
	if code, body = do("POST", path, form); code != http.StatusCreated || !strings.Contains(body, "https://one.test/partner") {
		t.Fatalf("applied %d %s", code, body)
	}
	if strings.Contains(body, "secret word") {
		t.Fatal("the password is on the page")
	}
	if code, _ := do("GET", "/r/abc", nil); code != http.StatusNotFound {
		t.Fatalf("referral route %d", code)
	}
}
