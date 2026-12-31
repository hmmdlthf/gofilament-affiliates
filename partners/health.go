package partners

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/billing"
)

// Customer health: which of a partner's customers are about to leave, told
// by dates only: when the app was last used, when a trial or a plan ends,
// since when a bill is open. A distributor sees the customers of its
// resellers, with masked names. Customers that haven't got going yet belong
// to the onboarding (Journeys).

// HealthState is how a customer is doing.
type HealthState string

const (
	HealthLate    HealthState = "late"    // a bill isn't paid
	HealthQuiet   HealthState = "quiet"   // the app isn't used any more
	HealthLeaving HealthState = "leaving" // the plan was canceled and ends soon
	HealthTrial   HealthState = "trial"   // the trial ends soon
	HealthEnded   HealthState = "ended"   // the plan or trial is over
	HealthRenews  HealthState = "renews"  // fine, and the plan renews soon
	HealthGood    HealthState = "good"
	HealthNew     HealthState = "new" // still being set up
)

const (
	// healthSoon days before a trial or a canceled plan ends, and before a
	// plan renews, it is "soon".
	healthSoon = 7
	// healthEnded days after its plan ended a customer can still be won
	// back; then it needs nobody's attention any more.
	healthEnded = 30
)

// Health is how one customer is doing.
type Health struct {
	// ID is the attribution's.
	ID       string
	TenantID string
	Name     string
	// Reseller looks after the customer; set for a distributor.
	Reseller *Partner
	State    HealthState
	// UsedAt is when the app was last used (zero: nobody knows). EndsAt is
	// when the trial or plan ends or ended, or when it renews.
	UsedAt, EndsAt time.Time
	// Why says it in a sentence. Attention: the partner should call.
	Why       string
	Attention bool
	// Message is ready to send: to the customer, or to its reseller.
	Message string
	Card    JourneyCard
	key     string // what a reminder is about
}

// CustomerHealth is how the partner's customers (a distributor's: its
// resellers' customers) are doing: the ones needing attention first, then
// by name.
func (m *Manager) CustomerHealth(ctx context.Context, partnerID string) ([]*Health, error) {
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	set, err := m.Settings(ctx)
	if err != nil {
		return nil, err
	}
	return m.health(ctx, p, set)
}

func (m *Manager) health(ctx context.Context, p *Partner, set *Settings) ([]*Health, error) {
	var out []*Health
	if p.Kind == Distributor {
		resellers, err := m.Resellers(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range resellers {
			list, err := m.healthOf(ctx, p, r, set)
			if err != nil {
				return nil, err
			}
			out = append(out, list...)
		}
	} else {
		var err error
		if out, err = m.healthOf(ctx, p, nil, set); err != nil {
			return nil, err
		}
	}
	rank := []HealthState{HealthLate, HealthQuiet, HealthLeaving, HealthTrial, HealthEnded, HealthRenews, HealthGood, HealthNew}
	slices.SortStableFunc(out, func(a, b *Health) int {
		if a.Attention != b.Attention {
			if a.Attention {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(slices.Index(rank, a.State), slices.Index(rank, b.State)),
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return out, nil
}

// healthOf is for the customers of p, or of its reseller.
func (m *Manager) healthOf(ctx context.Context, p, reseller *Partner, set *Settings) ([]*Health, error) {
	of := p
	if reseller != nil {
		of = reseller
	}
	attrs, _, err := m.Attributions(ctx, AttributionQuery{PartnerID: of.ID, Live: true})
	if err != nil || len(attrs) == 0 {
		return nil, err
	}
	ids := make([]string, len(attrs))
	for i, a := range attrs {
		ids[i] = a.TenantID
	}
	used, facts, ended := map[string]time.Time{}, map[string]map[string]time.Time{}, map[string]time.Time{}
	if m.customerUsed != nil {
		if used, err = m.customerUsed(ctx, ids); err != nil {
			return nil, err
		}
	}
	if m.customerProgress != nil {
		if facts, err = m.customerProgress(ctx, ids); err != nil {
			return nil, err
		}
	}
	if m.plansEnded != nil {
		if ended, err = m.plansEnded(ctx, ids); err != nil {
			return nil, err
		}
	}
	cards := map[string]*JourneyCard{}
	if reseller == nil { // what a reseller wrote down is its own
		list, _, err := find[JourneyCard](ctx, m.store, kindJourney, Filter{K1: p.ID})
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			cards[c.ID] = c
		}
	}
	out := make([]*Health, 0, len(attrs))
	for _, a := range attrs {
		h := &Health{ID: a.ID, TenantID: a.TenantID, Name: payPick(a.CustomerLabel, a.TenantID), Reseller: reseller, UsedAt: used[a.TenantID]}
		var sub *billing.Subscription
		if m.billing != nil {
			if of.Kind == Reseller {
				if c, err := m.billing.CustomerByTenant(ctx, a.TenantID); err == nil {
					h.Name = payPick(c.Name, h.Name)
				}
			}
			sub, err = m.billing.LiveSubscription(ctx, a.TenantID)
			if err != nil && !errors.Is(err, billing.ErrNotFound) {
				return nil, err
			}
		}
		if reseller != nil {
			h.Name = mask(h.Name)
		}
		if c := cards[a.ID]; c != nil {
			h.Card = *c
		}
		going := true
		for _, s := range m.customerSteps {
			_, done := facts[a.TenantID][s.Key]
			going = going && done
		}
		end := ended[a.TenantID]
		if end.Before(a.StartedAt) {
			end = time.Time{} // of a plan from before it came to the partner
		}
		m.settleHealth(p, h, sub, end, going, set.CustomerQuietDays)
		out = append(out, h)
	}
	return out, nil
}

// settleHealth decides the state. going: the customer got through the app's
// first steps, so not using it means something.
func (m *Manager) settleHealth(p *Partner, h *Health, s *billing.Subscription, ended time.Time, going bool, quietDays int) {
	now := m.now()
	soon := func(t time.Time) bool { return !t.IsZero() && t.Before(now.AddDate(0, 0, healthSoon)) }
	if s != nil {
		h.EndsAt = s.CurrentPeriodEnd
		if s.Status == billing.Trialing && !s.TrialEnd.IsZero() {
			h.EndsAt = s.TrialEnd
		}
	}
	quiet := going && !h.UsedAt.IsZero() && !now.Before(h.UsedAt.AddDate(0, 0, quietDays))
	message := "Hi {{customer}}, how is it going? Tell me if I can help with anything."
	at := h.EndsAt
	h.Attention = true
	switch {
	case s == nil && !ended.IsZero():
		h.State, h.EndsAt, at = HealthEnded, ended, ended
		h.Why = "Plan ended on " + ended.Format("2 Jan 2006") + "."
		h.Attention = now.Before(ended.AddDate(0, 0, healthEnded))
		message = "Hi {{customer}}, I saw that your plan ended. Is something missing, or can I help you start again?"
	case s == nil:
		h.State, h.Why, h.Attention = HealthNew, "No plan yet.", false
	case s.Status == billing.PastDue:
		h.State, at = HealthLate, s.CurrentPeriodStart
		h.Why = "Bill of " + at.Format("2 Jan") + " isn't paid."
		message = "Hi {{customer}}, your last bill isn't paid yet. Can I help you with the payment, so that nothing stops?"
	case s.CancelAtPeriodEnd:
		h.State = HealthLeaving
		h.Why = "Canceled, ends on " + h.EndsAt.Format("2 Jan") + "."
		message = "Hi {{customer}}, I saw that you want to stop. What didn't work for you? Maybe I can solve it."
	case quiet:
		h.State, at = HealthQuiet, h.UsedAt
		h.Why = fmt.Sprintf("Not used for %d days.", int(now.Sub(h.UsedAt)/day))
		message = "Hi {{customer}}, is everything all right with the system? If something is difficult, I can come by or help you by phone."
	case s.Status == billing.Trialing && soon(h.EndsAt):
		h.State = HealthTrial
		h.Why = "Trial ends on " + h.EndsAt.Format("2 Jan") + "."
		message = "Hi {{customer}}, your trial ends on " + h.EndsAt.Format("2 January") + ". Which plan would you like? I can help you choose."
	case !going:
		h.State, h.Why, h.Attention = HealthNew, "Still setting up.", false
	case s.Status == billing.Active && soon(h.EndsAt):
		h.State, h.Why, h.Attention = HealthRenews, "Plan renews on "+h.EndsAt.Format("2 Jan")+".", false
	default:
		h.State, h.Attention = HealthGood, false
	}
	h.key = string(h.State) + ":" + at.Format(time.DateOnly)
	if t := h.Card.HealthAt; !t.IsZero() && h.Attention && now.Before(t) {
		h.Attention = false
		h.Why += " Look again on " + t.Format("2 Jan 2006") + "."
	} else if !t.IsZero() {
		h.key += ":" + t.Format(time.DateOnly)
	}
	if h.Reseller != nil {
		if h.Attention {
			h.Message = "Hi " + h.Reseller.Name + ", one of your customers, " + h.Name + ", may need a call. " + h.Why
		}
		return
	}
	h.Message = greet(message, p, h.Name)
}

// greet fills in the names of a message to a customer. An agent sees only a
// masked name, which is nothing to write to anyone.
func greet(message string, p *Partner, name string) string {
	if p.Kind == Agent {
		message = strings.NewReplacer(" {{customer}}", "", "{{customer}}", "").Replace(message)
	}
	return strings.NewReplacer("{{customer}}", name, "{{partner}}", p.Name).Replace(message)
}

// LookAgain is for a partner that dealt with a customer: it needs no
// attention before the day next (at most a year away; zero: at once).
// What they said goes on top of the customer's note, with the day; the
// onboarding shows it too.
func (m *Manager) LookAgain(ctx context.Context, partnerID, id string, next time.Time, said string) error {
	if next.After(m.now().AddDate(1, 0, 0)) {
		return fmt.Errorf("%w: at most a year from now", ErrInvalid)
	}
	_, err := m.UpdateJourney(ctx, partnerID, id, func(c *JourneyCard) error {
		c.HealthAt = next
		if said = strings.TrimSpace(said); said != "" {
			c.Note = strings.TrimSpace(m.now().Format("2 Jan 2006") + ": " + said + "\n" + c.Note)
		}
		return nil
	})
	return err
}

// EventHealthWaiting: customers of a partner may leave (Partner, Health).
// Each reason is reported once.
const EventHealthWaiting = "partners.health.waiting"

// RemindHealth tells agents and resellers which of their customers need a
// call, one event per partner, and returns how many went. RunDue calls it
// once a day. A distributor looks at its list; the call is the reseller's.
func (m *Manager) RemindHealth(ctx context.Context) (int, error) {
	set, err := m.Settings(ctx)
	if err != nil || set.Reminders.Off {
		return 0, err
	}
	sent := 0
	err = m.eachPartner(ctx, []Status{Active}, func(p *Partner) error {
		if p.Kind == Distributor {
			return nil
		}
		list, err := m.health(ctx, p, set)
		if err != nil {
			// one partner's trouble must not stop the others' reminders
			m.log.Error("partners: customer health", "partner", p.ID, "error", err)
			return nil
		}
		var fresh []*Health
		for _, h := range list {
			if !h.Attention || h.Card.HealthReminded == h.key {
				continue
			}
			first := false
			if err := m.changeCard(ctx, p.ID, &Journey{ID: h.ID, Card: h.Card}, func(c *JourneyCard) error {
				first = c.HealthReminded != h.key
				c.HealthReminded = h.key
				return nil
			}); err != nil {
				return err
			}
			if first {
				fresh = append(fresh, h)
			}
		}
		if len(fresh) > 0 {
			m.send(ctx, EventHealthWaiting, Event{Partner: p, Health: fresh})
			sent++
		}
		return nil
	})
	return sent, err
}
