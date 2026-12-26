package partners_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/ledger"

	"github.com/golaravel/gofilament-affiliates/partners"
)

// distributorWorld is a distributor with two resellers it supplies.
func distributorWorld(t *testing.T) (w *world, d, a, b *partners.Partner, sent *[]any, ended map[string]time.Time) {
	w = newWorld(t)
	ctx := context.Background()
	sent, ended = &[]any{}, map[string]time.Time{}
	ev := w.b.ev
	for _, name := range []string{partners.EventCreditWarning, partners.EventNewsSent} {
		ev.Listen(name, func(p any) error { *sent = append(*sent, p); return nil })
	}
	var err error
	w.m, err = partners.New(partners.Options{Store: partners.NewMemoryStore(), Billing: w.b, Ledger: ledger.New(ledger.Options{Now: w.b.now}),
		Events: ev, Config: partners.Config{Resellers: true, Distributors: true}, BaseURL: "https://app.test",
		LinkKey: []byte("k"), Now: w.b.now,
		ProvisionTenant: func(_ context.Context, p *partners.Partner) (string, error) { return "org-" + p.ID, nil },
		ProvisionCustomer: func(_ context.Context, _ *partners.Partner, c partners.NewCustomer) (string, error) {
			return "cust-" + c.Email, nil
		},
		PlansEnded: func(_ context.Context, ids []string) (map[string]time.Time, error) {
			out := map[string]time.Time{}
			for _, id := range ids {
				if at, ok := ended[id]; ok {
					out[id] = at
				}
			}
			return out, nil
		}})
	w.ok(err)
	_, err = w.m.SaveTier(ctx, &partners.Tier{Kind: partners.Reseller, Key: "registered", Name: "Registered", Rank: 1, Discount: 2000, PaymentTermsDays: 15})
	w.ok(err)
	d = w.active(partners.Distributor, "Dist", partners.PartnerBills)
	under := func(name string) *partners.Partner {
		p := w.active(partners.Reseller, name, partners.PartnerBills)
		p, err := w.m.UpdatePartner(ctx, p.ID, "staff", func(p *partners.Partner) error { p.ParentID = d.ID; return nil })
		w.ok(err)
		return p
	}
	return w, d, under("Ann"), under("Ben"), sent, ended
}

func TestResellerResults(t *testing.T) {
	w, d, a, b, sent, ended := distributorWorld(t)
	ctx, m := context.Background(), w.m
	shop := func(p *partners.Partner, name string) string {
		t.Helper()
		c, _, err := m.CreateCustomer(ctx, p.ID, partners.NewCustomer{Name: name, Email: name + "@shop.test"})
		w.ok(err)
		_, err = m.Order(ctx, p.ID, c.TenantID, partners.OrderRequest{PriceID: "pro_usd"})
		w.ok(err)
		return c.TenantID
	}
	w.ok(m.SetTarget(ctx, d.ID, a.ID, partners.Target{Customers: 2, Sales: 15000, Currency: "usd"}, "d"))
	if err := m.SetTarget(ctx, "", a.ID, partners.Target{Customers: 2}, "d"); !errors.Is(err, partners.ErrNotFound) {
		t.Fatal("anyone sets a target", err)
	}
	if err := m.SetTarget(ctx, d.ID, a.ID, partners.Target{Customers: -1}, "d"); !errors.Is(err, partners.ErrInvalid) {
		t.Fatal("a target below zero", err)
	}
	one := shop(a, "one")
	shop(a, "two")

	list, err := m.ResellerResults(ctx, d.ID, time.Time{})
	w.ok(err)
	if len(list) != 2 || list[0].Reseller.ID != a.ID {
		t.Fatalf("the best isn't first: %+v", list)
	}
	r := list[0]
	if mo := r.Month(); mo.Month != "2026-01" || mo.New != 2 || mo.Lost != 0 || mo.Sales["USD"] != 16000 || !mo.Reached() || r.WithPlan != 2 || r.Quiet {
		t.Fatalf("January: %+v %+v", mo, r)
	}
	if mo := list[1].Month(); mo.Reached() || mo.New != 0 {
		t.Fatalf("Ben has no target to reach: %+v", mo)
	}

	// February: a higher target, one customer stops, nobody new
	w.now = time.Date(2026, 2, 20, 12, 0, 0, 0, time.UTC)
	w.ok(m.SetTarget(ctx, d.ID, a.ID, partners.Target{Customers: 5}, "d"))
	s, err := w.b.LiveSubscription(ctx, one)
	w.ok(err)
	_, err = w.b.Cancel(ctx, s.ID, false, "")
	w.ok(err)
	ended[one] = w.now
	r, err = m.ResellerResult(ctx, d.ID, a.ID, time.Time{})
	w.ok(err)
	if mo := r.Month(); mo.New != 0 || mo.Lost != 1 || mo.Target.Customers != 5 || mo.Reached() || r.Customers != 2 || r.WithPlan != 1 {
		t.Fatalf("February: %+v %+v", mo, r)
	}
	jan := r.Months[len(r.Months)-2]
	if jan.Target.Customers != 2 || !jan.Reached() {
		t.Fatalf("January lost its target: %+v", jan)
	}
	if r.Quiet {
		t.Fatal("quiet too early")
	}
	w.now = w.now.AddDate(0, 0, 10)
	if r, err = m.ResellerResult(ctx, d.ID, a.ID, time.Time{}); err != nil || !r.Quiet {
		t.Fatalf("51 days without a customer: %v %v", r.Quiet, err)
	}

	// another distributor sees nothing of it
	d2 := w.active(partners.Distributor, "Other", partners.PartnerBills)
	if _, err := m.ResellerResult(ctx, d2.ID, a.ID, time.Time{}); !errors.Is(err, partners.ErrNotFound) {
		t.Fatal("another distributor sees the results", err)
	}
	if list, _ := m.ResellerResults(ctx, d2.ID, time.Time{}); len(list) != 0 {
		t.Fatal("another distributor lists them")
	}

	// credit: a warning at 80 %, another at the limit, and again after it paid
	limit := func(v int64) {
		t.Helper()
		_, err := m.UpdatePartner(ctx, a.ID, "staff", func(p *partners.Partner) error { p.CreditLimit = map[string]int64{"USD": v}; return nil })
		w.ok(err)
	}
	warn := func(want int) {
		t.Helper()
		*sent = nil
		_, err := m.RemindCredit(ctx)
		w.ok(err)
		if len(*sent) != want {
			t.Fatalf("%d warnings, want %d: %+v", len(*sent), want, *sent)
		}
	}
	limit(21000)
	warn(0)
	limit(20000)
	warn(1)
	e := (*sent)[0].(partners.Event)
	if e.Partner.ID != a.ID || e.Distributor.ID != d.ID || e.Credit.Owes != 16000 || e.Credit.Used() != 80 {
		t.Fatalf("warning: %+v %+v", e, e.Credit)
	}
	warn(0)
	limit(16000)
	warn(1)
	warn(0)
	limit(100000)
	warn(0)
	limit(16000)
	warn(1) // both levels at once is one warning
	if r, _ = m.ResellerResult(ctx, d.ID, a.ID, time.Time{}); r == nil {
		t.Fatal("no result")
	}
	if c, ok := r.CreditWarning(); !ok || c.Used() != 100 {
		t.Fatalf("credit %+v %v", c, ok)
	}
	if r, _ = m.ResellerResult(ctx, d.ID, b.ID, time.Time{}); len(r.Credits) != 0 {
		t.Fatalf("Ben owes nothing: %+v", r.Credits)
	}
}

func TestNewsForResellers(t *testing.T) {
	w, d, a, b, sent, _ := distributorWorld(t)
	ctx, m := context.Background(), w.m
	for _, bad := range []partners.News{{Text: "x"}, {Title: "x"}, {Title: "x", Link: "javascript:alert(1)"}, {Title: "x", Text: "y", Kind: "z"},
		{Title: "x", Text: "y", To: []string{d.ID}}} {
		if _, err := m.SendNews(ctx, d.ID, bad, "d"); !errors.Is(err, partners.ErrInvalid) {
			t.Errorf("%+v was sent: %v", bad, err)
		}
	}
	if _, err := m.SendNews(ctx, a.ID, partners.News{Title: "x", Text: "y"}, "a"); err == nil {
		t.Error("a reseller sends news")
	}
	all, err := m.SendNews(ctx, d.ID, partners.News{Title: "New prices", Text: "From March."}, "d")
	w.ok(err)
	w.now = w.now.Add(time.Hour)
	one, err := m.SendNews(ctx, d.ID, partners.News{Title: "Leaflet", Link: "https://files.test/a.pdf", Kind: partners.NewsMaterial, To: []string{b.ID}}, "d")
	w.ok(err)
	if len(*sent) != 2 || len((*sent)[0].(partners.Event).Partners) != 2 || len((*sent)[1].(partners.Event).Partners) != 1 {
		t.Fatalf("events %+v", *sent)
	}
	forA, err := m.NewsFor(ctx, a.ID)
	w.ok(err)
	forB, err := m.NewsFor(ctx, b.ID)
	w.ok(err)
	if len(forA) != 1 || len(forB) != 2 || forB[0].ID != one.ID {
		t.Fatalf("Ann got %d, Ben %d", len(forA), len(forB))
	}
	if _, err := m.OpenNews(ctx, a.ID, one.ID); !errors.Is(err, partners.ErrNotFound) {
		t.Fatal("Ann opens Ben's leaflet", err)
	}
	first := w.now
	_, err = m.OpenNews(ctx, a.ID, all.ID)
	w.ok(err)
	w.now = w.now.Add(time.Hour)
	n, err := m.OpenNews(ctx, a.ID, all.ID)
	w.ok(err)
	if !n.Opened[a.ID].Equal(first) {
		t.Errorf("opened %v, not %v", n.Opened[a.ID], first)
	}
	readers, err := m.NewsReaders(ctx, n)
	w.ok(err)
	if len(readers) != 2 || readers[0].OpenedAt.IsZero() == readers[1].OpenedAt.IsZero() {
		t.Fatalf("readers %+v", readers)
	}
	d2 := w.active(partners.Distributor, "Other", partners.PartnerBills)
	if err := m.RemoveNews(ctx, d2.ID, all.ID); !errors.Is(err, partners.ErrNotFound) {
		t.Fatal("another distributor removes it", err)
	}
	w.ok(m.RemoveNews(ctx, d.ID, all.ID))
	if forA, _ = m.NewsFor(ctx, a.ID); len(forA) != 0 {
		t.Fatal("still there after it was removed")
	}
}
