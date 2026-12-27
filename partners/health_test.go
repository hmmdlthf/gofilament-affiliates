package partners_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/events"
	"github.com/hmmdlthf/golaravel/pkg/ledger"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
)

// healthWorld is newWorld with an app that knows when its shops were used.
func healthWorld(t *testing.T) (w *world, used, ended map[string]time.Time, sold map[string]bool, sent *[]partners.Event) {
	w = newWorld(t)
	used, ended, sold, sent = map[string]time.Time{}, map[string]time.Time{}, map[string]bool{}, &[]partners.Event{}
	ev := events.NewDispatcher()
	ev.Listen(partners.EventHealthWaiting, func(p any) error { *sent = append(*sent, p.(partners.Event)); return nil })
	some := func(from map[string]time.Time) func(context.Context, []string) (map[string]time.Time, error) {
		return func(_ context.Context, ids []string) (map[string]time.Time, error) {
			out := map[string]time.Time{}
			for _, id := range ids {
				if at, ok := from[id]; ok {
					out[id] = at
				}
			}
			return out, nil
		}
	}
	var err error
	w.m, err = partners.New(partners.Options{Store: partners.NewMemoryStore(), Billing: w.b, Ledger: ledger.New(ledger.Options{Now: w.b.now}),
		Events: ev, Config: partners.Config{Agents: true, Resellers: true, Distributors: true}, BaseURL: "https://app.test",
		LinkKey: []byte("k"), Now: w.b.now,
		ProvisionTenant: func(_ context.Context, p *partners.Partner) (string, error) { return "org-" + p.ID, nil },
		ProvisionCustomer: func(_ context.Context, _ *partners.Partner, c partners.NewCustomer) (string, error) {
			return "cust-" + strings.Split(c.Email, "@")[0], nil
		},
		CustomerSteps: []partners.CustomerStep{{Key: "sale", Label: "First sale", Next: "Make a sale"}},
		CustomerProgress: func(_ context.Context, ids []string) (map[string]map[string]time.Time, error) {
			out := map[string]map[string]time.Time{}
			for _, id := range ids {
				if out[id] = map[string]time.Time{}; sold[id] {
					out[id]["sale"] = time.Time{}
				}
			}
			return out, nil
		},
		CustomerUsed: some(used), PlansEnded: some(ended),
	})
	w.ok(err)
	return w, used, ended, sold, sent
}

func TestCustomerHealth(t *testing.T) {
	w, used, ended, sold, sent := healthWorld(t)
	ctx, m := context.Background(), w.m
	d := w.active(partners.Distributor, "Dana", partners.PartnerBills)
	r := w.active(partners.Reseller, "Rita", "")
	_, err := m.UpdatePartner(ctx, r.ID, "staff", func(p *partners.Partner) error { p.ParentID = d.ID; return nil })
	w.ok(err)

	subs := map[string]*billing.Subscription{}
	ids := map[string]string{}
	for _, name := range []string{"Late", "Quiet", "Leaving", "Trial", "Ended", "Renews", "Good", "New", "Setup"} {
		tenant, at, err := m.CreateCustomer(ctx, r.ID, partners.NewCustomer{Name: name + " Shop", Email: strings.ToLower(name) + "@shop.test"})
		w.ok(err)
		_ = tenant
		ids[name], sold[at.TenantID], used[at.TenantID] = at.ID, name != "New" && name != "Setup", w.now
		if name == "New" {
			continue
		}
		c, err := w.b.CustomerByTenant(ctx, at.TenantID)
		w.ok(err)
		subs[name], err = w.b.Subscribe(ctx, c.ID, billing.SubscribeRequest{PriceID: "pro_usd"})
		w.ok(err)
	}
	subs["Late"].Status = billing.PastDue
	subs["Leaving"].CancelAtPeriodEnd = true
	subs["Trial"].Status, subs["Trial"].TrialEnd = billing.Trialing, w.now.AddDate(0, 0, 14)
	subs["Renews"].CurrentPeriodEnd = w.now.AddDate(0, 0, 12)
	subs["Ended"].Status = billing.Canceled
	ended["cust-ended"] = w.now.AddDate(0, 0, 1)

	w.now = w.now.AddDate(0, 0, 8)
	for id := range used {
		if id != "cust-quiet" && id != "cust-setup" {
			used[id] = w.now
		}
	}
	list, err := m.CustomerHealth(ctx, r.ID)
	w.ok(err)
	var got []string
	for _, h := range list {
		s := strings.TrimSuffix(h.Name, " Shop") + "=" + string(h.State)
		if h.Attention {
			s += "!"
		}
		got = append(got, s)
	}
	if s := strings.Join(got, " "); s != "Late=late! Quiet=quiet! Leaving=leaving! Trial=trial! Ended=ended! Renews=renews Good=good New=new Setup=new" {
		t.Fatalf("got %s", s)
	}
	if h := list[1]; h.Why != "Not used for 8 days." || !strings.HasPrefix(h.Message, "Hi Quiet Shop, ") {
		t.Fatalf("quiet: %+v", h)
	}

	// told once
	for range 2 {
		_, err := m.RemindHealth(ctx)
		w.ok(err)
	}
	if len(*sent) != 1 || (*sent)[0].Partner.ID != r.ID || len((*sent)[0].Health) != 5 {
		t.Fatalf("reminders: %+v", *sent)
	}

	// a distributor sees them too, without their names or the reseller's notes
	w.ok(m.LookAgain(ctx, r.ID, ids["Quiet"], w.now.AddDate(0, 0, 3), "On holiday"))
	theirs, err := m.CustomerHealth(ctx, d.ID)
	w.ok(err)
	if len(theirs) != 9 || theirs[0].Reseller.ID != r.ID || strings.Contains(theirs[0].Name+theirs[0].Message, "Late Shop") ||
		!strings.HasPrefix(theirs[0].Message, "Hi Rita, ") || theirs[1].Card.Note != "" || !theirs[1].Attention {
		t.Fatalf("the distributor sees %+v %+v", theirs[0], theirs[1])
	}
	other := w.active(partners.Distributor, "Omar", partners.PartnerBills)
	if l, err := m.CustomerHealth(ctx, other.ID); err != nil || len(l) != 0 {
		t.Fatalf("another distributor sees %v %v", l, err)
	}

	// they spoke: it waits, then comes back and is told again
	find := func(name string) *partners.Health {
		t.Helper()
		list, err := m.CustomerHealth(ctx, r.ID)
		w.ok(err)
		for _, h := range list {
			if h.ID == ids[name] {
				return h
			}
		}
		t.Fatal("no " + name)
		return nil
	}
	if h := find("Quiet"); h.Attention || h.Card.Note != w.now.Format("2 Jan 2006")+": On holiday" || !strings.Contains(h.Why, "Look again on") {
		t.Fatalf("after a call: %+v", h)
	}
	if j := w.journey(r.ID, ids["Quiet"]); !j.Card.NextAt.IsZero() {
		t.Error("the onboarding's own follow-up changed")
	}
	_, err = m.RemindHealth(ctx)
	w.ok(err)
	w.now = w.now.AddDate(0, 0, 3)
	_, err = m.RemindHealth(ctx)
	w.ok(err)
	if len(*sent) != 2 || len((*sent)[1].Health) != 1 || (*sent)[1].Health[0].ID != ids["Quiet"] {
		t.Fatalf("after waiting: %+v", (*sent)[1:])
	}

	// one that left long ago needs nobody any more
	w.now = w.now.AddDate(0, 0, 30)
	if h := find("Ended"); h.Attention || h.State != partners.HealthEnded {
		t.Errorf("ended long ago: %+v", h)
	}
	w.ok(m.LookAgain(ctx, r.ID, ids["Quiet"], time.Time{}, ""))
	if err := m.LookAgain(ctx, r.ID, ids["Quiet"], w.now.AddDate(2, 0, 0), ""); err == nil {
		t.Error("two years away is fine")
	}
	if err := m.LookAgain(ctx, d.ID, ids["Quiet"], w.now, ""); err == nil {
		t.Error("a distributor writes on its reseller's customer")
	}
}

// An agent sees a masked name, which must not get into a message.
func TestHealthOfAgentsCustomers(t *testing.T) {
	w, used, _, sold, _ := healthWorld(t)
	ctx := context.Background()
	_, err := w.m.SaveProgram(ctx, &partners.Program{Name: "Default", Default: true, Rules: []partners.Rule{{Type: partners.Percent, Rate: 2000}}})
	w.ok(err)
	a := w.active(partners.Agent, "Amal", "")
	s := w.shop(a, "t-corner", partners.SourceLink)
	sold[s.TenantID], used[s.TenantID] = true, w.now
	w.now = w.now.AddDate(0, 0, 7)
	list, err := w.m.CustomerHealth(ctx, a.ID)
	w.ok(err)
	if len(list) != 1 || list[0].State != partners.HealthQuiet || !strings.HasPrefix(list[0].Message, "Hi, is everything") || strings.Contains(list[0].Message, "*") {
		t.Fatalf("%+v", list)
	}
}
