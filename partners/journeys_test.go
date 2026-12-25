package partners_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/events"
	"github.com/hmmdlthf/golaravel/pkg/ledger"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
)

// journeyWorld is newWorld with an app that knows two steps of its shops.
func journeyWorld(t *testing.T) (w *world, facts map[string]map[string]time.Time, sent *[]partners.Event) {
	w = newWorld(t)
	facts = map[string]map[string]time.Time{}
	sent = &[]partners.Event{}
	ev := events.NewDispatcher()
	ev.Listen(partners.EventJourneysWaiting, func(p any) error { *sent = append(*sent, p.(partners.Event)); return nil })
	var err error
	w.m, err = partners.New(partners.Options{Store: partners.NewMemoryStore(), Billing: w.b, Ledger: ledger.New(ledger.Options{Now: w.b.now}),
		Events: ev, Config: partners.Config{Agents: true, Resellers: true, Distributors: true}, BaseURL: "https://app.test",
		LinkKey: []byte("k"), Now: w.b.now,
		ProvisionTenant: func(_ context.Context, p *partners.Partner) (string, error) { return "org-" + p.ID, nil },
		ProvisionCustomer: func(_ context.Context, _ *partners.Partner, c partners.NewCustomer) (string, error) {
			return "cust-" + strings.Split(c.Email, "@")[0], nil
		},
		CustomerSteps: []partners.CustomerStep{
			{Key: "products", Label: "Products added", Next: "Add products", Message: "Hi {{customer}}, {{partner}} here. Need help adding products?"},
			{Key: "sale", Label: "First sale", Next: "Make a sale"},
		},
		CustomerProgress: func(_ context.Context, ids []string) (map[string]map[string]time.Time, error) { return facts, nil },
		OwnSteps:         map[partners.Kind][]string{partners.Reseller: {"Printer connected", "Staff trained"}},
	})
	w.ok(err)
	return w, facts, sent
}

func (w *world) journey(partnerID, id string) *partners.Journey {
	w.t.Helper()
	j, err := w.m.Journey(context.Background(), partnerID, id)
	w.ok(err)
	return j
}

func TestCustomerJourney(t *testing.T) {
	w, facts, sent := journeyWorld(t)
	ctx, m := context.Background(), w.m
	r := w.active(partners.Reseller, "Rita", "")
	tenant, at, err := m.CreateCustomer(ctx, r.ID, partners.NewCustomer{Name: "Corner Shop", Email: "corner@shop.test"})
	w.ok(err)
	_ = tenant

	j := w.journey(r.ID, at.ID)
	if j.Stage != "products" || j.Next != "Add products" || j.DoneCount() != 1 || len(j.Steps) != 6 || j.Attention ||
		j.Name != "Corner Shop" || j.Message != "Hi Corner Shop, Rita here. Need help adding products?" {
		t.Fatalf("new customer: %+v", j)
	}

	// five days without a step: stuck, and the partner hears once
	w.now = w.now.AddDate(0, 0, 4)
	if _, err := m.RemindJourneys(ctx); err != nil || len(*sent) != 0 {
		t.Fatalf("reminded too early: %v %v", *sent, err)
	}
	w.now = w.now.AddDate(0, 0, 1)
	for range 2 {
		_, err := m.RemindJourneys(ctx)
		w.ok(err)
	}
	if len(*sent) != 1 || (*sent)[0].Partner.ID != r.ID || len((*sent)[0].Journeys) != 1 || (*sent)[0].Journeys[0].Why != "No progress for 5 days." {
		t.Fatalf("stuck reminder: %+v", *sent)
	}

	// a planned follow-up: quiet until the day, then a reminder of its own
	next := w.now.AddDate(0, 0, 3)
	j, err = m.UpdateJourney(ctx, r.ID, at.ID, func(c *partners.JourneyCard) error {
		c.NextAt, c.Note, c.Owner = next, " Call the owner ", "Nimal"
		return nil
	})
	w.ok(err)
	if j.Attention || j.Card.Note != "Call the owner" || j.Card.Owner != "Nimal" {
		t.Fatalf("with a follow-up: %+v", j)
	}
	w.now = next
	_, err = m.RemindJourneys(ctx)
	w.ok(err)
	if len(*sent) != 2 || !strings.HasPrefix((*sent)[1].Journeys[0].Why, "Follow-up was planned for 18 Jan 2026") {
		t.Fatalf("follow-up reminder: %+v", *sent)
	}
	_, err = m.UpdateJourney(ctx, r.ID, at.ID, func(c *partners.JourneyCard) error { c.NextAt = time.Time{}; return nil })
	w.ok(err)

	// the shop gets on: the app's steps and the plan tick themselves
	facts[at.TenantID] = map[string]time.Time{"products": w.now, "sale": w.now}
	if j = w.journey(r.ID, at.ID); j.Stage != partners.JourneyPlan || j.Attention {
		t.Fatalf("selling: %+v", j)
	}
	w.now = w.now.AddDate(0, 0, 1)
	c, err := w.b.CustomerByTenant(ctx, at.TenantID)
	w.ok(err)
	_, err = w.b.Subscribe(ctx, c.ID, billing.SubscribeRequest{PriceID: "pro_usd"})
	w.ok(err)
	if j = w.journey(r.ID, at.ID); j.Stage != partners.StageOwn || j.Next != "Printer connected" ||
		!j.Steps[3].DoneAt.Equal(w.now) || !j.LastAt.Equal(w.now) {
		t.Fatalf("on a plan: %+v", j)
	}

	// the partner's own steps finish it
	own, err := m.OwnSteps(ctx, r.ID)
	w.ok(err)
	j, err = m.UpdateJourney(ctx, r.ID, at.ID, func(c *partners.JourneyCard) error {
		for _, s := range own {
			c.Done[s.Key] = w.now
		}
		return nil
	})
	w.ok(err)
	if j.Stage != partners.StageFinished || j.Next != "" {
		t.Fatalf("all done: %+v", j)
	}
	// a finished customer never counts as stuck
	w.now = w.now.AddDate(0, 0, 60)
	if j = w.journey(r.ID, at.ID); j.Attention {
		t.Fatalf("finished and stuck: %+v", j)
	}

	// closing by hand and opening again
	j, err = m.UpdateJourney(ctx, r.ID, at.ID, func(c *partners.JourneyCard) error { c.Closed = partners.StageStopped; return nil })
	w.ok(err)
	if j.Stage != partners.StageStopped || j.Card.ClosedAt.IsZero() || j.Message != "" {
		t.Fatalf("stopped: %+v", j)
	}
	if _, err := m.UpdateJourney(ctx, r.ID, at.ID, func(c *partners.JourneyCard) error { c.Closed = "lost"; return nil }); !errors.Is(err, partners.ErrInvalid) {
		t.Fatalf("an unknown ending: %v", err)
	}
}

// Own steps nobody ticked don't keep a shop that runs by itself open.
func TestJourneyFinishesWithoutOwnSteps(t *testing.T) {
	w, facts, sent := journeyWorld(t)
	ctx, m := context.Background(), w.m
	r := w.active(partners.Reseller, "Rita", "")
	_, at, err := m.CreateCustomer(ctx, r.ID, partners.NewCustomer{Name: "Old Shop", Email: "old@shop.test"})
	w.ok(err)
	c, err := w.b.CustomerByTenant(ctx, at.TenantID)
	w.ok(err)
	_, err = w.b.Subscribe(ctx, c.ID, billing.SubscribeRequest{PriceID: "pro_usd"})
	w.ok(err)
	facts[at.TenantID] = map[string]time.Time{"products": w.now, "sale": w.now}
	w.now = w.now.AddDate(0, 0, 29)
	if j := w.journey(r.ID, at.ID); j.Stage != partners.StageOwn || !j.Attention {
		t.Fatalf("after 29 days: %+v", j)
	}
	w.now = w.now.AddDate(0, 0, 1)
	if j := w.journey(r.ID, at.ID); j.Stage != partners.StageFinished || j.Attention {
		t.Fatalf("after 30 days: %+v", j)
	}
	// customers from long before the reminders existed send none
	if _, err := m.RemindJourneys(ctx); err != nil || len(*sent) != 0 {
		t.Fatalf("an old customer was reminded: %+v %v", *sent, err)
	}
}

func TestOwnSteps(t *testing.T) {
	w, _, _ := journeyWorld(t)
	ctx, m := context.Background(), w.m
	r := w.active(partners.Reseller, "Rita", "")
	first, err := m.OwnSteps(ctx, r.ID)
	w.ok(err)
	if len(first) != 2 || first[0].Label != "Printer connected" {
		t.Fatalf("starter steps: %+v", first)
	}
	// reworded in place keeps its key, moved keeps its key, new gets one
	got, err := m.SetOwnSteps(ctx, r.ID, []string{"Printer and scanner connected", "staff trained", "", "Staff trained"})
	w.ok(err)
	if len(got) != 2 || got[0].Key != first[0].Key || got[1].Key != first[1].Key {
		t.Fatalf("reworded: %+v", got)
	}
	got, err = m.SetOwnSteps(ctx, r.ID, []string{"staff trained", "Menu checked", "Printer and scanner connected"})
	w.ok(err)
	if got[0].Key != first[1].Key || got[2].Key != first[0].Key || got[1].Key == "" || got[1].Key == first[0].Key || got[1].Key == first[1].Key {
		t.Fatalf("moved: %+v", got)
	}
	// none at all is a choice too
	if got, err = m.SetOwnSteps(ctx, r.ID, nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err = m.OwnSteps(ctx, r.ID); err != nil || len(got) != 0 {
		t.Fatalf("the starter steps came back: %+v %v", got, err)
	}
}

// A partner reaches only its own customers, and agents see the privacy-safe
// name.
func TestJourneysAreTheirOwn(t *testing.T) {
	w, _, _ := journeyWorld(t)
	ctx, m := context.Background(), w.m
	_, err := m.SaveProgram(ctx, &partners.Program{Name: "Default", Default: true, Rules: []partners.Rule{{Type: partners.Percent, Rate: 2000}}})
	w.ok(err)
	agent, other := w.active(partners.Agent, "Agency", ""), w.active(partners.Agent, "Other", "")
	codes, err := m.Codes(ctx, agent.ID)
	w.ok(err)
	_, err = w.b.EnsureCustomer(ctx, billing.Customer{TenantID: "shop", Name: "Secret Shop Ltd", Email: "owner@shop.test"})
	w.ok(err)
	_, err = m.Attribute(ctx, partners.AttributeRequest{TenantID: "shop", Code: codes[0].ID})
	w.ok(err)
	list, err := m.Journeys(ctx, agent.ID)
	w.ok(err)
	at, err := m.AttributionFor(ctx, "shop")
	w.ok(err)
	if len(list) != 1 || list[0].Name != payPick(at.CustomerLabel, "shop") {
		t.Fatalf("agent's journeys: %+v", list)
	}
	if l, err := m.Journeys(ctx, other.ID); err != nil || len(l) != 0 {
		t.Fatal("another partner sees the customer", l, err)
	}
	if _, err := m.Journey(ctx, other.ID, list[0].ID); !errors.Is(err, partners.ErrNotFound) {
		t.Fatal("another partner opens the customer", err)
	}
	if _, err := m.UpdateJourney(ctx, other.ID, list[0].ID, func(*partners.JourneyCard) error { return nil }); !errors.Is(err, partners.ErrNotFound) {
		t.Fatal("another partner changes the customer", err)
	}
	_, err = m.EndAttribution(ctx, list[0].ID, "left")
	w.ok(err)
	if l, _ := m.Journeys(ctx, agent.ID); len(l) != 0 {
		t.Fatal("a customer that left is still listed")
	}
}

func payPick(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func TestResellerJourney(t *testing.T) {
	w, _, _ := journeyWorld(t)
	ctx, m := context.Background(), w.m
	d := w.active(partners.Distributor, "Dist", partners.PartnerBills)
	inv, _, err := m.InviteReseller(ctx, d.ID, "new@reseller.test", "New Reseller")
	w.ok(err)
	j := w.journey(d.ID, inv.ID)
	if j.Stage != partners.JourneyApplied || j.Name != "New Reseller" {
		t.Fatalf("invited: %+v", j)
	}
	_, err = m.UpdateJourney(ctx, d.ID, inv.ID, func(c *partners.JourneyCard) error { c.Note = "Met at the fair"; return nil })
	w.ok(err)

	w.now = w.now.AddDate(0, 0, 1)
	_, err = m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Reseller, Title: "Agreement", Body: "Yes."})
	w.ok(err)
	p, err := m.Apply(ctx, partners.Application{Kind: partners.Reseller, Name: "New Reseller", Email: "new@reseller.test", Country: "gb",
		TaxID: "GB2", Invite: inv.ID})
	w.ok(err)
	// waiting for the platform's review isn't the reseller being stuck
	w.now = w.now.AddDate(0, 0, 9)
	list, err := m.Journeys(ctx, d.ID)
	w.ok(err)
	if len(list) != 1 || list[0].ID != p.ID || list[0].Stage != partners.JourneyApproved || list[0].Attention || list[0].Card.Note != "Met at the fair" {
		t.Fatalf("applied: %+v", list[0])
	}
	_, err = m.Approve(ctx, p.ID, partners.ApproveRequest{By: "staff"})
	w.ok(err)
	if j = w.journey(d.ID, p.ID); j.Stage != partners.JourneyAgreement || j.Card.Note != "Met at the fair" {
		t.Fatalf("approved: %+v", j)
	}
	// the invitation's note carries on when the reseller's card is written
	j, err = m.UpdateJourney(ctx, d.ID, p.ID, func(c *partners.JourneyCard) error { c.Owner = "Sam"; return nil })
	w.ok(err)
	if j.Card.Note != "Met at the fair" || j.Card.Owner != "Sam" {
		t.Fatalf("card: %+v", j.Card)
	}
	terms, err := m.CurrentAgreements(ctx, p)
	w.ok(err)
	_, err = m.Accept(ctx, p.ID, terms[0].ID, partners.AcceptInfo{UserID: "u"})
	w.ok(err)
	if j = w.journey(d.ID, p.ID); j.Stage != partners.JourneyAccount {
		t.Fatalf("signed: %+v", j)
	}
	// another distributor can't see it
	d2 := w.active(partners.Distributor, "Dist2", partners.PartnerBills)
	if _, err := m.Journey(ctx, d2.ID, p.ID); !errors.Is(err, partners.ErrNotFound) {
		t.Fatal("another distributor opens the reseller", err)
	}
}
