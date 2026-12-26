package partners_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/brandstudio"
)

// Leaflets show what the partner's own customers pay, never its cost, and
// lead to the partner.
func TestSelling(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	m := w.m
	w.b.plans = append([]*billing.Plan{
		{ID: "secret", Name: "Secret", Sort: 1},
		{ID: "max", Name: "Max", Public: true, Sort: 3},
	}, w.b.plans...)
	price := func(id, plan string, amount, setup int64, every billing.Interval) *billing.Price {
		return &billing.Price{ID: id, PlanID: plan, Currency: "USD", Amount: amount, SetupFee: setup, Interval: every, IntervalCount: 1, Collection: billing.CollectInvoice}
	}
	w.b.prices = append(w.b.prices, price("secret_usd", "secret", 100, 0, billing.Monthly),
		price("max_year", "max", 200000, 0, billing.Yearly), price("max_usd", "max", 20000, 500, billing.Monthly))
	offers := func(p *partners.Partner) string {
		t.Helper()
		p, err := m.Partner(ctx, p.ID)
		w.ok(err)
		list, err := m.PlanOffers(ctx, p)
		w.ok(err)
		out := ""
		for _, o := range list {
			out += fmt.Sprintf("%s %s %d+%d;", o.Plan.Name, o.Price.Interval, o.Amount, o.SetupFee)
		}
		return out
	}
	want := func(p *partners.Partner, list string) {
		t.Helper()
		if got := offers(p); got != list {
			t.Errorf("%s sells %q, want %q", p.Name, got, list)
		}
	}
	agent := w.active(partners.Agent, "Agency", "")
	want(agent, "Pro month 10000+0;Max month 20000+500;")
	biller := w.active(partners.Reseller, "Biller", partners.PartnerBills)
	_, err := m.UpdatePartner(ctx, biller.ID, "staff", func(p *partners.Partner) error {
		p.Prices, p.Website = map[string]int64{"max_usd": 15000}, "biller.test"
		return nil
	})
	w.ok(err)
	want(biller, "Pro month 10000+0;Max month 15000+0;")
	pricer := w.active(partners.Reseller, "Pricer", partners.PartnerBills)
	_, err = m.UpdatePartner(ctx, pricer.ID, "staff", func(p *partners.Partner) error { p.BillingMode = partners.PartnerPrice; return nil })
	w.ok(err)
	want(pricer, "")
	_, err = m.SavePriceList(ctx, &partners.PriceList{Name: "Wholesale", PartnerID: pricer.ID, Items: map[string]int64{"max_usd": 9000}})
	w.ok(err)
	want(pricer, "") // it hasn't chosen a price
	_, err = m.SetSellPrice(ctx, pricer.ID, "max_usd", 12000, 700, "staff")
	w.ok(err)
	want(pricer, "Max month 12000+700;")

	items := partnerpanels.SellingItems(m, partnerpanels.SellingOptions{Subjects: func(_ context.Context, s partnerpanels.Seller) ([]partnerpanels.Subject, error) {
		o, ok := s.Cheapest()
		return []partnerpanels.Subject{{ID: "food", Name: "For restaurants", Text: "Orders at the table", Price: fmt.Sprint(o.Amount, ok),
			Photo: func(context.Context) []byte { return []byte("photo") }}, {ID: "shops", Name: "For shops"}}, nil
	}})
	it, err := items.Find(ctx, agent.TenantID, "food")
	w.ok(err)
	codes, _ := m.Codes(ctx, agent.ID)
	if it.Price != "10000 true" || it.Link != "https://app.test/r/"+codes[0].ID || it.Text == "" || string(it.Photo) != "photo" {
		t.Errorf("the agent's leaflet: %+v", it)
	}
	if it, _ = items.Find(ctx, biller.TenantID, "food"); it.Link != "https://biller.test" {
		t.Errorf("the reseller's link: %q", it.Link)
	}
	_, err = m.SetCodeActive(ctx, codes[0].ID, false)
	w.ok(err)
	if it, _ = items.Find(ctx, agent.TenantID, "food"); it.Link != "" {
		t.Errorf("a link that is switched off: %q", it.Link)
	}
	if got := items.Search(ctx, agent.TenantID, "REST", 10); len(got) != 1 || got[0].Value != "food" || items.Label(ctx, agent.TenantID, "shops") != "For shops" {
		t.Errorf("the picker: %v", got)
	}
	_, err = m.Suspend(ctx, agent.ID, "staff", "test")
	w.ok(err)
	for account, id := range map[string]string{agent.TenantID: "food", biller.TenantID: "gone", "nobody": "food"} {
		if _, err := items.Find(ctx, account, id); !errors.Is(err, brandstudio.ErrNoItem) {
			t.Errorf("%s %s: %v", account, id, err)
		}
	}
}
