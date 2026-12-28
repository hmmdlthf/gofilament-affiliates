package partners_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
	gcontext "github.com/hmmdlthf/golaravel/pkg/context"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
)

// custom takes a custom agent to active, with the program of 20% for a year
// and a price of 100.00, sold at sell.
func (w *world) custom(name string, sell int64) *partners.Partner {
	w.t.Helper()
	ctx, m := context.Background(), w.m
	_, err := m.SaveProgram(ctx, &partners.Program{Name: "Default", Default: true, HoldDays: 30,
		Rules: []partners.Rule{{Type: partners.Percent, Rate: 2000, SetupRate: 1000, Duration: partners.Recurring, Months: 12}}})
	w.ok(err)
	p := w.active(partners.Agent, name, "") // regular first: nothing signed blocks the switch below
	p, err = m.SetBillingMode(ctx, p.ID, partners.PartnerPrice, "staff")
	w.ok(err)
	if p.OwnPrices() || p.Proposal == nil {
		w.t.Fatal("a partner that signed takes its new terms without accepting them")
	}
	_, err = m.Accept(ctx, p.ID, p.Proposal.AgreementID, partners.AcceptInfo{UserID: "u1"})
	w.ok(err)
	if sell > 0 {
		_, err = m.SetSellPrice(ctx, p.ID, "pro_usd", sell, 0, "partner")
		w.ok(err)
	}
	p, err = m.Partner(ctx, p.ID)
	w.ok(err)
	if !p.OwnPrices() {
		w.t.Fatal("not a custom agent after accepting")
	}
	return p
}

// shop signs a tenant up through p's link and returns its subscription.
func (w *world) shop(p *partners.Partner, tenant string, src partners.Source) *billing.Subscription {
	w.t.Helper()
	ctx, m := context.Background(), w.m
	c, err := w.b.EnsureCustomer(ctx, billing.Customer{TenantID: tenant, Name: tenant, Email: tenant + "@shop.test"})
	w.ok(err)
	if src == partners.SourceManual {
		_, err = m.AttributeManual(ctx, tenant, p.ID, "staff")
	} else {
		codes, cerr := m.Codes(ctx, p.ID)
		w.ok(cerr)
		_, err = m.Attribute(ctx, partners.AttributeRequest{TenantID: tenant, Code: codes[0].ID, Source: src})
	}
	w.ok(err)
	s, err := w.b.Subscribe(ctx, c.ID, billing.SubscribeRequest{PriceID: "pro_usd"})
	w.ok(err)
	return s
}

func (w *world) earned(p *partners.Partner, tenant string) *partners.Commission {
	w.t.Helper()
	list, _, err := w.m.Commissions(context.Background(), partners.CommissionQuery{PartnerID: p.ID, PerPage: 100})
	w.ok(err)
	for _, c := range list {
		if c.TenantID == tenant {
			return c
		}
	}
	return &partners.Commission{}
}

func TestCustomAgentEarnsWhatIsAboveOurPart(t *testing.T) {
	// 100.00 less 20% is 80.00 kept
	for _, c := range []struct{ sell, billed, earns int64 }{
		{0, 10000, 2000}, // no price of its own: as a regular agent
		{10000, 10000, 2000},
		{12000, 12000, 4000},
		{20000, 20000, 12000},
		{40000, 40000, 26000}, // 320.00 is 80%: the cap leaves 65%
	} {
		t.Run(fmt.Sprint(c.sell), func(t *testing.T) {
			w := newWorld(t)
			p := w.custom("Kamala", c.sell)
			s := w.shop(p, "cafe", partners.SourceLink)
			inv := w.payInvoice(s.LatestInvoiceID)
			got := w.earned(p, "cafe")
			if inv.Total != c.billed || got.Amount != c.earns {
				t.Fatalf("billed %d earned %d, want %d and %d", inv.Total, got.Amount, c.billed, c.earns)
			}
			// what we keep is nowhere on what the partner sees
			if got.Cost != 0 || got.Rate != 0 {
				t.Errorf("the commission shows how it was worked out: cost %d rate %d", got.Cost, got.Rate)
			}
			w.posted("commission:"+got.ID, fmt.Sprintf("partners:commission_expense %d", c.earns),
				fmt.Sprintf("partner:%s:pending %d", p.ID, -c.earns))
			price, err := w.b.Price(context.Background(), "pro_usd")
			w.ok(err)
			if n, err := w.m.CustomAgentEarns(context.Background(), "", price, c.billed); err != nil || n != c.earns {
				t.Errorf("the calculator says %d (%v), the bill earned %d", n, err, c.earns)
			}
			if n, err := w.m.AgentEarns(context.Background(), p, price, c.billed); err != nil || n != c.earns {
				t.Errorf("the partner's screen says %d (%v), the bill earned %d", n, err, c.earns)
			}
		})
	}
}

func TestCustomAgentMaximum(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	p := w.custom("Kamala", 40000)
	price, err := w.b.Price(ctx, "pro_usd")
	w.ok(err)
	earns := func(want int64) {
		t.Helper()
		if n, err := m.AgentEarns(ctx, p, price, 40000); err != nil || n != want {
			t.Fatalf("earns %d (%v), want %d", n, err, want)
		}
	}
	earns(26000)
	_, err = m.UpdateSettings(ctx, func(s *partners.Settings) error { s.CustomAgentCap = 7000; return nil })
	w.ok(err)
	earns(28000) // for everyone
	p, err = m.SetAgentMaxRate(ctx, p.ID, 9000, "staff")
	w.ok(err)
	earns(32000) // for this one: all of what is above our part
	p, err = m.SetAgentMaxRate(ctx, p.ID, 1000, "staff")
	w.ok(err)
	earns(8000) // never less than a regular partner's 20%
	p, err = m.SetAgentMaxRate(ctx, p.ID, 0, "staff")
	w.ok(err)
	earns(28000)
	if _, err := m.SetAgentMaxRate(ctx, p.ID, 10001, "staff"); err == nil {
		t.Error("took a maximum above 100%")
	}
}

func TestCustomAgentPriceRules(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	p := w.custom("Kamala", 0)
	if _, err := m.SetSellPrice(ctx, p.ID, "pro_usd", 9999, 0, "partner"); err == nil || !strings.Contains(err.Error(), "below our price") {
		t.Fatalf("sold below our price: %v", err)
	}
	price, err := w.b.Price(ctx, "pro_usd")
	w.ok(err)
	if _, err := m.CustomAgentEarns(ctx, "", price, 9999); err == nil {
		t.Error("the calculator took a price below ours")
	}
	early := w.shop(p, "early", partners.SourceLink) // signed up before there was a price
	w.now = w.now.Add(time.Hour)
	_, err = m.SetSellPrice(ctx, p.ID, "pro_usd", 15000, 7000, "partner")
	w.ok(err)
	p, err = m.Partner(ctx, p.ID)
	w.ok(err)

	at := func(s *billing.Subscription, when time.Time) int64 {
		t.Helper()
		o, ok := w.b.pricer(ctx, s, price, when)
		if !ok {
			return price.Amount
		}
		if o.SetupFee != price.SetupFee {
			t.Fatalf("the setup fee became %d", o.SetupFee)
		}
		return o.Amount
	}
	if n := at(early, w.now.AddDate(0, 0, 13)); n != 10000 {
		t.Errorf("a customer pays the new price without 14 days' notice: %d", n)
	}
	if n := at(early, w.now.AddDate(0, 0, 14)); n != 15000 {
		t.Errorf("a customer still pays %d after the notice", n)
	}
	w.now = w.now.Add(time.Hour)
	if n := at(w.shop(p, "late", partners.SourceCode), w.now); n != 15000 {
		t.Errorf("a new customer pays %d", n)
	}
	// staff made it the partner of a shop that never saw its prices
	s := w.shop(p, "ours", partners.SourceManual)
	if _, ok := w.b.pricer(ctx, s, price, w.now); ok {
		t.Error("a shop given to the partner by staff pays the partner's price")
	}
	w.payInvoice(s.LatestInvoiceID)
	if c := w.earned(p, "ours"); c.Amount != 2000 || c.Rate != 2000 {
		t.Errorf("earned %d at %d on our price", c.Amount, c.Rate)
	}
	// it came by the link, but the sign-up page didn't show the partner's prices
	c, err := w.b.EnsureCustomer(ctx, billing.Customer{TenantID: "unshown", Name: "U", Email: "u@shop.test"})
	w.ok(err)
	codes, err := m.Codes(ctx, p.ID)
	w.ok(err)
	_, err = m.Attribute(ctx, partners.AttributeRequest{TenantID: "unshown", Code: codes[0].ID, OurPrices: true})
	w.ok(err)
	if s, err = w.b.Subscribe(ctx, c.ID, billing.SubscribeRequest{PriceID: "pro_usd"}); err != nil || at(s, w.now) != 10000 {
		t.Errorf("pays a price it was never shown (%v)", err)
	}
	// a limited-time offer runs its months before the partner's price
	early.Offer = &billing.SubscriptionOffer{From: w.now, Until: w.now.AddDate(0, 3, 0), Prices: map[string]int64{"pro_usd": 5000}}
	if n := at(early, w.now.AddDate(0, 1, 0)); n != 10000 {
		t.Errorf("the offer was taken away: %d", n)
	}
	if n := at(early, w.now.AddDate(0, 3, 0)); n != 15000 {
		t.Errorf("pays %d after the offer", n)
	}
	early.Offer = nil
	offers, err := m.PlanOffers(ctx, p)
	w.ok(err)
	if len(offers) != 1 || offers[0].Amount != 15000 {
		t.Errorf("offers %+v", offers)
	}
	// our price passes the partner's: nobody pays less than ours
	price.Amount = 16000
	if n := at(early, w.now.AddDate(0, 1, 0)); n != 16000 {
		t.Errorf("pays %d, below our price", n)
	}
}

// A change of plan credits the unused time of the old one: what was earned on
// it comes off too, whichever of the two plans the partner priced.
func TestCustomAgentPlanChange(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	p := w.custom("Kamala", 0)
	s := w.shop(p, "cafe", partners.SourceLink)
	pay := func(lines ...invoice.Line) {
		t.Helper()
		ictx := invoice.ForPlatform(ctx)
		inv, err := w.b.inv.CreateDraft(ictx, invoice.Invoice{IssuerID: w.b.issuer, Currency: "USD", Customer: invoice.Party{Name: "C"},
			Lines: lines, Meta: map[string]string{billing.MetaCustomer: s.CustomerID, billing.MetaSubscription: s.ID}})
		w.ok(err)
		inv, err = w.b.inv.Finalize(ictx, inv.ID)
		w.ok(err)
		w.payInvoice(inv.ID)
	}
	tag := func(v string) map[string]string { return map[string]string{billing.LineCost: v} }
	pay(invoice.Line{Description: "unused", Amount: -5000}, invoice.Line{Description: "rest", Amount: 20000, Meta: tag("10000")},
		invoice.Line{Description: "setup", Amount: 3000, Meta: map[string]string{"fee": billing.FeeSetup}})
	got := w.earned(p, "cafe")
	// 10,000 on the new plan, less 20% of 5,000, and 10% of the setup fee
	if got.Amount != 9000+300 || got.SetupAmount != 300 {
		t.Fatalf("earned %d, of it %d on the setup fee", got.Amount, got.SetupAmount)
	}
	// refunding half takes half back
	if _, err := m.ReverseInvoice(ctx, got.InvoiceID, "r1", 1, 2, "refund"); err != nil {
		t.Fatal(err)
	}
	if c, _ := m.Commission(ctx, got.ID); c.Net() != 4650 {
		t.Errorf("keeps %d of a half refunded invoice", c.Net())
	}
}

func TestCustomAgentStopsWithTheProgram(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	p := w.custom("Kamala", 20000)
	first := w.shop(p, "cafe", partners.SourceLink)
	w.payInvoice(first.LatestInvoiceID)
	w.now = w.now.AddDate(1, 0, 1)
	again, err := w.b.Subscribe(ctx, first.CustomerID, billing.SubscribeRequest{PriceID: "pro_usd"})
	w.ok(err)
	w.payInvoice(again.LatestInvoiceID)
	list, _, err := m.Commissions(ctx, partners.CommissionQuery{PartnerID: p.ID})
	w.ok(err)
	if len(list) != 1 {
		t.Fatalf("%d commissions, the program pays for 12 months", len(list))
	}
}

func TestCustomAgentBackToRegular(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	p := w.custom("Kamala", 20000)
	old := w.shop(p, "old", partners.SourceLink)
	p, err := m.SetBillingMode(ctx, p.ID, partners.PlatformBills, "staff")
	w.ok(err)
	_, err = m.Accept(ctx, p.ID, p.Proposal.AgreementID, partners.AcceptInfo{UserID: "u1"})
	w.ok(err)
	p, err = m.Partner(ctx, p.ID)
	w.ok(err)
	if p.OwnPrices() {
		t.Fatal("still sets its prices")
	}
	price, err := w.b.Price(ctx, "pro_usd")
	w.ok(err)
	if o, ok := w.b.pricer(ctx, old, price, w.now.AddDate(0, 1, 0)); !ok || o.Amount != 20000 {
		t.Errorf("a customer it had moved to %d", o.Amount)
	}
	if _, ok := w.b.pricer(ctx, w.shop(p, "new", partners.SourceLink), price, w.now); ok {
		t.Error("a new customer still pays its price")
	}
	if n := m.AgentPrice(p, price); n != 10000 {
		t.Errorf("its link shows %d", n)
	}
	if _, err := m.SetSellPrice(ctx, p.ID, "pro_usd", 30000, 0, "partner"); err == nil {
		t.Error("a regular agent set a price")
	}
	if _, err := m.SetBillingMode(ctx, p.ID, partners.PartnerBills, "staff"); err == nil {
		t.Error("an agent bills")
	}
}

func TestApplyAsCustomAgent(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	_, err := m.SaveProgram(ctx, &partners.Program{Name: "Default", Default: true, HoldDays: 30,
		Rules: []partners.Rule{{Type: partners.Percent, Rate: 2000}}})
	w.ok(err)
	apply := func(name string) *partners.Partner {
		t.Helper()
		p, err := m.Apply(ctx, partners.Application{Kind: partners.Agent, Contact: name, Email: name + "@partner.test", Custom: true})
		w.ok(err)
		return p
	}
	_, err = m.UpdateSettings(ctx, func(s *partners.Settings) error {
		s.Join = map[partners.Kind]partners.JoinMode{partners.Agent: partners.JoinOpen}
		return nil
	})
	w.ok(err)
	if _, ok, err := m.CustomAgentPublic(ctx); ok || err != nil {
		t.Fatalf("open to everyone before staff say so (%v)", err)
	}
	if p := apply("early"); p.OwnPrices() {
		t.Error("applied to set prices while that is closed")
	}
	_, err = m.UpdateSettings(ctx, func(s *partners.Settings) error { s.CustomAgentPublic = true; return nil })
	w.ok(err)
	if n, ok, err := m.CustomAgentPublic(ctx); n != 6500 || !ok || err != nil {
		t.Fatalf("public %d %v %v", n, ok, err)
	}
	p := apply("nimal")
	if !p.OwnPrices() {
		t.Fatal("the application lost the choice")
	}
	p, err = m.Approve(ctx, p.ID, partners.ApproveRequest{By: "staff"})
	w.ok(err)
	steps, err := m.Checklist(ctx, p.ID)
	w.ok(err)
	i := -1
	for k, s := range steps {
		if s.Key == partners.StepPrices {
			i = k
		}
	}
	if !p.OwnPrices() || i < 0 || steps[i].Done {
		t.Fatalf("approved as %q with steps %+v", p.BillingMode, steps)
	}
	_, err = m.SetSellPrice(ctx, p.ID, "pro_usd", 12000, 0, "partner")
	w.ok(err)
	if steps, _ = m.Checklist(ctx, p.ID); !steps[i].Done {
		t.Error("the prices step isn't done")
	}

	// staff can say no to the prices and yes to the person
	p, err = m.Approve(ctx, apply("sunil").ID, partners.ApproveRequest{By: "staff", BillingMode: partners.PlatformBills})
	w.ok(err)
	if p.OwnPrices() {
		t.Error("staff chose regular")
	}
}

func TestCustomAgentTexts(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	p := w.custom("Kamala", 0)
	offer := &partners.Offer{BillingMode: partners.PartnerPrice, MaxRate: 7000}
	text := m.OfferText(ctx, partners.Agent, offer)
	if !strings.Contains(text, "from our normal price up") || !strings.Contains(text, "up to 70%") {
		t.Errorf("offer: %s", text)
	}
	if _, _, err := m.InviteWith(ctx, partners.InviteRequest{Kind: partners.Agent, Email: "a@b.test", Offer: offer}); err != nil {
		t.Error(err)
	}
	for _, bad := range []*partners.Offer{{BillingMode: partners.PartnerBills}, {MaxRate: 7000}, {BillingMode: partners.PartnerPrice, MaxRate: 20000}} {
		if _, _, err := m.InviteWith(ctx, partners.InviteRequest{Kind: partners.Agent, Email: "a@b.test", Offer: bad}); err == nil {
			t.Errorf("offered %+v", bad)
		}
	}
	a, err := m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Agent, Title: "T", Body: "{{commission.rate}}. {{terms.tier_clause}}"})
	w.ok(err)
	if body := m.Render(ctx, a, p); !strings.Contains(body, "up to 65%") || !strings.Contains(body, "20%") {
		t.Errorf("agreement: %s", body)
	}
}

// The page a ?ref= link opens knows who sent the visitor, before its cookie
// comes back.
func TestReferralKnownOnTheFirstPage(t *testing.T) {
	w := newWorld(t)
	p := w.custom("Kamala", 0)
	codes, err := w.m.Codes(context.Background(), p.ID)
	w.ok(err)
	r := httptest.NewRequest("GET", "/pricing?ref="+codes[0].ID, nil)
	r.AddCookie(&http.Cookie{Name: "partner_ref", Value: "OLD.1"})
	r.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	c := gcontext.NewContext()
	c.Reset(httptest.NewRecorder(), r)
	w.ok(w.m.TrackReferrals(c))
	if ref, ok := w.m.ReferralFrom(c.Request); !ok || ref.Code != codes[0].ID {
		t.Errorf("came by %+v", ref)
	}
	if ck, err := c.Request.Cookie("theme"); err != nil || ck.Value != "dark" {
		t.Error("another cookie was lost")
	}
}

// keepsSetup is a custom agent approved on fixed rates of 100% of setup fees
// and 10% of the rest, as staff do it in the approval form.
func (w *world) keepsSetup(setupRate int) *partners.Partner {
	w.t.Helper()
	ctx, m := context.Background(), w.m
	p := w.custom("Nimal", 0)
	p, err := m.SetTerms(ctx, p.ID, &partners.Terms{SetupRate: setupRate, MonthlyRate: 1000}, "staff")
	w.ok(err)
	if p.Proposal != nil {
		_, err = m.Accept(ctx, p.ID, p.Proposal.AgreementID, partners.AcceptInfo{UserID: "u1"})
		w.ok(err)
	}
	p, err = m.SetAgentMaxRate(ctx, p.ID, 10000, "staff")
	w.ok(err)
	return p
}

func TestCustomAgentSetsTheSetupFee(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	price, err := w.b.Price(ctx, "pro_usd")
	w.ok(err)
	price.SetupFee = 700 // ours
	p := w.keepsSetup(10000)
	fee := func(s *billing.Subscription) int64 {
		t.Helper()
		if o, ok := w.b.pricer(ctx, s, price, w.now); ok {
			return o.SetupFee
		}
		return price.SetupFee
	}
	set := func(amount int64, setup *int64) {
		t.Helper()
		w.now = w.now.Add(time.Hour)
		var err error
		p, err = m.SetAgentPrice(ctx, p.ID, "pro_usd", amount, setup, "partner")
		w.ok(err)
		w.now = w.now.Add(time.Hour)
	}
	if !m.SetsSetupFee(ctx, p, price) {
		t.Fatal("earns all of the setup fee and can't set it")
	}
	if n, own := m.AgentSetupFee(ctx, p, price); n != 700 || own {
		t.Fatalf("before it sets one: %d %v", n, own)
	}
	before := w.shop(p, "before", partners.SourceLink)
	n := int64(5000)
	set(10000, &n) // at our monthly price, with a setup fee
	if got, own := m.AgentSetupFee(ctx, p, price); got != 5000 || !own {
		t.Fatalf("shows %d %v", got, own)
	}
	if got := fee(before); got != 700 {
		t.Errorf("a customer from before the fee owes %d", got)
	}
	s := w.shop(p, "cafe", partners.SourceLink)
	o, ok := w.b.pricer(ctx, s, price, w.now)
	if !ok || o.Amount != 10000 || o.SetupFee != 5000 {
		t.Fatalf("billed %+v", o)
	}
	// a price change on its own keeps the fee
	w.now = w.now.Add(time.Hour)
	p, err = m.SetSellPrice(ctx, p.ID, "pro_usd", 40000, 0, "partner")
	w.ok(err)
	if got, own := m.AgentSetupFee(ctx, p, price); got != 5000 || !own {
		t.Errorf("a new price changed the setup fee to %d", got)
	}
	offers, err := m.PlanOffers(ctx, p)
	w.ok(err)
	if len(offers) != 1 || offers[0].Amount != 40000 || offers[0].SetupFee != 5000 {
		t.Errorf("offers %+v", offers)
	}
	// a raise is for new customers, with no end to it
	n = 9000
	set(40000, &n)
	w.now = w.now.AddDate(0, 6, 0)
	if got := fee(s); got != 5000 {
		t.Errorf("a customer from before the raise owes %d", got)
	}
	if got := fee(w.shop(p, "late", partners.SourceCode)); got != 9000 {
		t.Errorf("a new customer owes %d", got)
	}
	n = 0 // below ours: all of it is the agent's to give away
	set(40000, &n)
	if got := fee(w.shop(p, "free", partners.SourceCode)); got != 0 {
		t.Errorf("a free setup costs %d", got)
	}
	set(40000, nil)
	if got := fee(w.shop(p, "ours", partners.SourceCode)); got != 700 {
		t.Errorf("back to our setup fee: %d", got)
	}
	n = -1
	if _, err := m.SetAgentPrice(ctx, p.ID, "pro_usd", 40000, &n, "partner"); err == nil {
		t.Error("took a negative fee")
	}

	// once we take part of it, the fee is ours again
	n = 5000
	set(40000, &n)
	s = w.shop(p, "shared", partners.SourceLink)
	if got := fee(s); got != 5000 {
		t.Fatalf("owes %d", got)
	}
	p, err = m.SetTerms(ctx, p.ID, &partners.Terms{SetupRate: 2000, MonthlyRate: 1000}, "staff")
	w.ok(err)
	if p.Proposal != nil {
		_, err = m.Accept(ctx, p.ID, p.Proposal.AgreementID, partners.AcceptInfo{UserID: "u1"})
		w.ok(err)
		p, err = m.Partner(ctx, p.ID)
		w.ok(err)
	}
	if got, own := m.AgentSetupFee(ctx, p, price); own || got != 700 || fee(s) != 700 {
		t.Errorf("shows %d and bills %d on a 20%% share", got, fee(s))
	}
	if _, err := m.SetAgentPrice(ctx, p.ID, "pro_usd", 40000, &n, "partner"); err == nil {
		t.Error("an agent on a 20% share set the fee")
	}
}

// The whole setup fee is the agent's, next to what it earns of its price.
func TestCustomAgentEarnsItsSetupFee(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	p := w.keepsSetup(10000)
	s := w.shop(p, "cafe", partners.SourceLink)
	ictx := invoice.ForPlatform(ctx)
	inv, err := w.b.inv.CreateDraft(ictx, invoice.Invoice{IssuerID: w.b.issuer, Currency: "USD", Customer: invoice.Party{Name: "C"},
		Lines: []invoice.Line{{Description: "Pro", Amount: 40000, Meta: map[string]string{billing.LineCost: "9000"}},
			{Description: "Setup fee", Amount: 5000, Meta: map[string]string{"fee": billing.FeeSetup}}},
		Meta: map[string]string{billing.MetaCustomer: s.CustomerID, billing.MetaSubscription: s.ID}})
	w.ok(err)
	inv, err = w.b.inv.Finalize(ictx, inv.ID)
	w.ok(err)
	w.payInvoice(inv.ID)
	if got := w.earned(p, "cafe"); got.SetupAmount != 5000 || got.Amount != 31000+5000 {
		t.Errorf("earned %d, of it %d on the setup fee", got.Amount, got.SetupAmount)
	}
	offer := &partners.Offer{BillingMode: partners.PartnerPrice, Terms: &partners.Terms{SetupRate: 10000, MonthlyRate: 1000}}
	if text := m.OfferText(ctx, partners.Agent, offer); !strings.Contains(text, "set the one-time setup fee and keep all of it") {
		t.Errorf("offer: %s", text)
	}
	offer.Terms.SetupRate = 2000
	if text := m.OfferText(ctx, partners.Agent, offer); strings.Contains(text, "setup fee") {
		t.Errorf("offer: %s", text)
	}
}
