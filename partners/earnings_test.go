package partners_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
)

// An earnings calculator shows what the live program, tiers and price
// lists really give a new partner.
func TestEarnings(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	m := w.m
	price := func(id, plan string, amount, setup int64, every billing.Interval, by billing.Collection) *billing.Price {
		return &billing.Price{ID: id, PlanID: plan, Currency: "USD", Amount: amount, SetupFee: setup, Interval: every, IntervalCount: 1, Collection: by}
	}
	w.b.plans = append(w.b.plans, &billing.Plan{ID: "max", Name: "Max", Public: true, Sort: 3}, &billing.Plan{ID: "secret", Name: "Secret"})
	w.b.prices = append(w.b.prices, price("max_usd", "max", 20000, 5000, billing.Monthly, billing.CollectInvoice),
		price("max_card", "max", 21000, 0, billing.Monthly, billing.CollectGateway),
		price("max_year", "max", 200000, 0, billing.Yearly, billing.CollectInvoice),
		price("secret_usd", "secret", 100, 0, billing.Monthly, billing.CollectInvoice))
	want := func(kind partners.Kind, text string) {
		t.Helper()
		list, err := m.Earnings(ctx, kind)
		w.ok(err)
		got := ""
		for _, l := range list {
			if l.Tier != nil {
				got += l.Tier.Name + ":"
			}
			for _, p := range l.Plans {
				got += " " + p.Price.ID
				if p.Shares {
					got += fmt.Sprintf(" %d+%d", p.Monthly, p.Setup)
				}
				if p.Resold {
					got += fmt.Sprintf(" cost %d", p.Cost)
				}
				if p.Wholesale != nil {
					got += fmt.Sprintf(" keep %d", *p.Wholesale)
				}
			}
			got += "\n"
		}
		if got != text {
			t.Errorf("%s earns:\n%swant:\n%s", kind, got, text)
		}
	}

	if _, err := m.Earnings(ctx, partners.Agent); err == nil {
		t.Error("agents earn without a program")
	}
	_, err := m.SaveProgram(ctx, &partners.Program{Name: "Default", Default: true, Rules: []partners.Rule{
		{Type: partners.Percent, Rate: 2000, SetupRate: 1000, Duration: partners.Recurring, Months: 12},
		{PlanID: "pro", Type: partners.Flat, Amount: 700, Currency: "USD", Duration: partners.FirstPayment}}})
	w.ok(err)
	want(partners.Agent, " pro_usd 700+0 max_usd 4000+500 max_card 4200+0\n")
	if p, err := m.DefaultProgram(ctx); err != nil || p.HoldDays != 30 || p.AttributionDays != 60 {
		t.Errorf("the program's defaults: %+v %v", p, err)
	}

	for i, name := range []string{"start", "gold"} {
		_, err = m.SaveTier(ctx, &partners.Tier{Kind: partners.Reseller, Key: name, Name: name, Rank: i + 1, Discount: 2000 + 500*i, SetupRate: 5000})
		w.ok(err)
	}
	tiers, err := m.Tiers(ctx, partners.Reseller)
	w.ok(err)
	_, err = m.SavePriceList(ctx, &partners.PriceList{Name: "Gold", TierID: tiers[1].ID, Items: map[string]int64{"max_usd": 12345}})
	w.ok(err)
	start, err := m.SavePriceList(ctx, &partners.PriceList{Name: "Start", TierID: tiers[0].ID, Items: map[string]int64{"pro_usd": 9000}})
	w.ok(err)
	_, err = m.UpdateSettings(ctx, func(s *partners.Settings) error { s.WholesaleListID = start.ID; return nil })
	w.ok(err)
	want(partners.Reseller, "start: pro_usd 2000+0 cost 9000 keep 9000 max_usd 4000+2500 cost 16000 max_card 4200+0\n"+
		"gold: pro_usd 2500+0 cost 7500 keep 9000 max_usd 5000+2500 cost 12345 max_card 5250+0\n")
	want(partners.Distributor, " pro_usd cost 10000 max_usd cost 20000 max_card\n")

	// the same numbers a real reseller of the first tier gets
	r := w.active(partners.Reseller, "Tech", partners.PartnerBills)
	pro, err := w.b.Price(ctx, "pro_usd")
	w.ok(err)
	if _, cost, err := m.Cost(ctx, r, pro, time.Now()); err != nil || cost != 9000 {
		t.Errorf("a real reseller pays %d, %v", cost, err)
	}
}
