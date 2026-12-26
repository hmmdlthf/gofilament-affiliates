package partners_test

import (
	"context"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partners"
)

// A distributor has no customers of its own: its tier follows its
// resellers' customers.
func TestDistributorTierCountsItsResellersCustomers(t *testing.T) {
	w, d, a, b, _, _ := distributorWorld(t)
	ctx, m := context.Background(), w.m
	tier := func(key string, rank, customers int) string {
		t.Helper()
		x := &partners.Tier{Kind: partners.Distributor, Key: key, Name: key, Rank: rank, Discount: 3000 + rank*100}
		if customers > 0 {
			x.Criteria = []partners.Criterion{{Metric: partners.ActiveCustomers, Min: int64(customers)}}
		}
		x, err := m.SaveTier(ctx, x)
		w.ok(err)
		return x.ID
	}
	registered, silver := tier("registered", 1, 0), tier("silver", 2, 3)
	shop := func(p *partners.Partner, name string) string {
		t.Helper()
		c, _, err := m.CreateCustomer(ctx, p.ID, partners.NewCustomer{Name: name, Email: name + "@shop.test"})
		w.ok(err)
		_, err = m.Order(ctx, p.ID, c.TenantID, partners.OrderRequest{PriceID: "pro_usd"})
		w.ok(err)
		return c.TenantID
	}
	check := func(what, tierID string, active, fresh int) {
		t.Helper()
		p, err := m.Evaluate(ctx, d.ID)
		w.ok(err)
		x, err := m.Metrics(ctx, d.ID)
		w.ok(err)
		if p.TierID != tierID || x.ActiveCustomers != active || x.NewCustomers != fresh {
			t.Fatalf("%s: tier %q (want %q), %d active (want %d), %d new (want %d)", what, p.TierID, tierID, x.ActiveCustomers, active, x.NewCustomers, fresh)
		}
	}

	check("no shops", registered, 0, 0)
	one := shop(a, "one")
	shop(b, "two")
	// a reseller of nobody, and one of another distributor, don't count
	shop(w.active(partners.Reseller, "Direct", partners.PartnerBills), "direct")
	d2 := w.active(partners.Distributor, "Other", partners.PartnerBills)
	other, err := m.UpdatePartner(ctx, w.active(partners.Reseller, "Theirs", partners.PartnerBills).ID, "staff",
		func(p *partners.Partner) error { p.ParentID = d2.ID; return nil })
	w.ok(err)
	shop(other, "theirs")
	check("one shop each", registered, 2, 2)
	pr, err := m.Progress(ctx, d.ID)
	w.ok(err)
	if pr.Next == nil || len(pr.Lines) != 1 || pr.Lines[0].Text != "2 of 3" {
		t.Fatalf("progress %+v", pr)
	}
	shop(b, "three")
	check("three shops", silver, 3, 3)

	// a shop that goes from one of its resellers to another isn't a new one
	w.now = w.now.AddDate(0, 5, 0)
	check("five months later", silver, 3, 0)
	_, err = m.RequestTransfer(ctx, partners.TransferRequest{TenantID: one, ToPartnerID: b.ID, ByKind: partners.ByStaff, By: "staff", Immediate: true})
	w.ok(err)
	check("moved", silver, 3, 0)
	if x, err := m.Metrics(ctx, b.ID); err != nil || x.NewCustomers != 1 || x.ActiveCustomers != 3 {
		t.Fatalf("it is new to the reseller: %+v %v", x, err)
	}

	// a shop that stops no longer counts: a warning, then down
	s, err := w.b.LiveSubscription(ctx, one)
	w.ok(err)
	_, err = w.b.Cancel(ctx, s.ID, false, "")
	w.ok(err)
	check("first review below", silver, 2, 0)
	check("second review below", registered, 2, 0)
}
