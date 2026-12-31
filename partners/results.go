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

// How a distributor's resellers do: new and lost customers and what they buy
// each month, the target the distributor set, who has gone quiet, and what
// they owe of their credit limit. Counts and the distributor's own money
// only: it never sees who the customers are.

const (
	// QuietDays without a new customer make a reseller quiet.
	QuietDays = 45
	// CreditWarning is the part of a credit limit, in percent, from which
	// a partner is warned.
	CreditWarning = 80
	// ResultMonths is how many months ResellerResults goes back.
	ResultMonths = 6

	monthLayout = "2006-01"
)

// Target is what a distributor wants a reseller to reach each month. Zero
// parts aren't asked for.
type Target struct {
	// Customers are new customers.
	Customers int `json:"customers,omitempty"`
	// Sales is what the reseller buys from the distributor, in Currency.
	Sales    int64  `json:"sales,omitempty"`
	Currency string `json:"currency,omitempty"`
}

// IsZero reports whether nothing is asked for.
func (t Target) IsZero() bool { return t.Customers == 0 && t.Sales == 0 }

type targetSince struct {
	Month string `json:"month"` // "2026-01"
	Target
	By string    `json:"by,omitempty"`
	At time.Time `json:"at"`
}

// resellerTarget keeps a reseller's targets, so that past months keep the
// target they had.
type resellerTarget struct {
	ID            string        `json:"id"`
	DistributorID string        `json:"distributor_id"`
	ResellerID    string        `json:"reseller_id"`
	Since         []targetSince `json:"since"` // oldest first
	CreatedAt     time.Time     `json:"created_at"`
	Version       int           `json:"version"`
}

func (t *resellerTarget) ver() *int { return &t.Version }
func (t *resellerTarget) doc() Doc {
	return Doc{Kind: kindTarget, ID: t.ID, K1: t.DistributorID, K2: t.ResellerID, CreatedAt: t.CreatedAt}
}

// in is the target of a month.
func (t *resellerTarget) in(month string) Target {
	var out Target
	if t != nil {
		for _, s := range t.Since {
			if s.Month <= month {
				out = s.Target
			}
		}
	}
	return out
}

func targetID(distributorID, resellerID string) string { return distributorID + ":" + resellerID }

// resellerOfDistributor is a reseller the distributor supplies.
func (m *Manager) resellerOfDistributor(ctx context.Context, distributorID, resellerID string) (*Partner, error) {
	p, err := m.Partner(ctx, resellerID)
	if err != nil {
		return nil, err
	}
	if distributorID == "" || p.Kind != Reseller || p.ParentID != distributorID {
		return nil, ErrNotFound
	}
	return p, nil
}

// SetTarget sets a reseller's monthly target from this month on; an empty
// one ends it. Past months keep theirs.
func (m *Manager) SetTarget(ctx context.Context, distributorID, resellerID string, t Target, by string) error {
	if _, err := m.resellerOfDistributor(ctx, distributorID, resellerID); err != nil {
		return err
	}
	if t.Customers < 0 || t.Sales < 0 || t.Customers > 100_000 {
		return fmt.Errorf("%w: a target is a number from 0", ErrInvalid)
	}
	if t.Currency = strings.ToUpper(strings.TrimSpace(t.Currency)); t.Sales == 0 {
		t.Currency = ""
	} else if len(t.Currency) != 3 {
		return fmt.Errorf("%w: the currency of the target", ErrInvalid)
	}
	now := m.now()
	next := targetSince{Month: monthStart(now).Format(monthLayout), Target: t, By: by, At: now}
	set := func(r *resellerTarget) error {
		r.Since = append(slices.DeleteFunc(r.Since, func(s targetSince) bool { return s.Month >= next.Month }), next)
		return nil
	}
	id := targetID(distributorID, resellerID)
	for {
		_, err := change[resellerTarget](ctx, m, kindTarget, id, set)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		r := &resellerTarget{ID: id, DistributorID: distributorID, ResellerID: resellerID, CreatedAt: now}
		_ = set(r)
		if err = m.create(ctx, r); !errors.Is(err, ErrDuplicate) {
			return err
		}
	}
}

// MonthResult is one month of a reseller.
type MonthResult struct {
	Month string `json:"month"` // "2026-01"
	// New customers signed up with the reseller; Lost ones ended their plan
	// or left the reseller.
	New  int `json:"new"`
	Lost int `json:"lost"`
	// Sales is what the reseller bought from its distributor per currency:
	// its charges, or the wholesale amount of what its customers paid.
	Sales  map[string]int64 `json:"sales"`
	Target Target           `json:"target"`
}

// Reached reports whether the month has a target and met it.
func (r *MonthResult) Reached() bool {
	return !r.Target.IsZero() && r.New >= r.Target.Customers && r.Sales[r.Target.Currency] >= r.Target.Sales
}

// Credit is what a partner owes its seller in one currency.
type Credit struct {
	Currency string `json:"currency"`
	Owes     int64  `json:"owes"`
	// Limit is 0 when there is none.
	Limit int64 `json:"limit,omitempty"`
}

// Used is the part of the limit used, in percent (0 without a limit).
func (c Credit) Used() int {
	if c.Limit <= 0 || c.Owes <= 0 {
		return 0
	}
	return int(c.Owes * 100 / c.Limit)
}

// ResellerResult is how one reseller does.
type ResellerResult struct {
	Reseller *Partner
	// Months are the last ResultMonths, oldest first; the last one is the
	// month asked for.
	Months []MonthResult
	// Customers it has now, and how many of them have a plan (or a trial).
	Customers, WithPlan int
	// LastNewAt is when its last customer came (zero: none yet).
	LastNewAt time.Time
	// Quiet: no new customer for QuietDays, as a reseller that can sell.
	Quiet bool
	// Credits are per currency; Late are statements past their due date.
	Credits []Credit
	Late    int
}

// Month is the month asked for.
func (r *ResellerResult) Month() *MonthResult { return &r.Months[len(r.Months)-1] }

// CreditWarning is the credit nearest its limit, once it passed the
// warning; false when there is none.
func (r *ResellerResult) CreditWarning() (Credit, bool) {
	var out Credit
	for _, c := range r.Credits {
		if c.Used() >= CreditWarning && c.Used() > out.Used() {
			out = c
		}
	}
	return out, out.Limit > 0
}

// ResellerResults are a distributor's approved resellers in a month (zero:
// this one), the best first.
func (m *Manager) ResellerResults(ctx context.Context, distributorID string, month time.Time) ([]*ResellerResult, error) {
	list, err := m.Resellers(ctx, distributorID)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(p *Partner) bool { return p.ApprovedAt.IsZero() || p.Status == Terminated || p.Status == Rejected })
	return m.resellerResults(ctx, distributorID, list, month)
}

// ResellerResult is one reseller's.
func (m *Manager) ResellerResult(ctx context.Context, distributorID, resellerID string, month time.Time) (*ResellerResult, error) {
	p, err := m.resellerOfDistributor(ctx, distributorID, resellerID)
	if err != nil {
		return nil, err
	}
	if p.ApprovedAt.IsZero() {
		return nil, ErrNotFound
	}
	out, err := m.resellerResults(ctx, distributorID, []*Partner{p}, month)
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

func (m *Manager) resellerResults(ctx context.Context, distributorID string, list []*Partner, month time.Time) ([]*ResellerResult, error) {
	if distributorID == "" || len(list) == 0 {
		return nil, nil
	}
	now := m.now()
	if month.IsZero() {
		month = now
	}
	last := monthStart(month)
	months := make([]string, ResultMonths)
	for i := range months {
		months[i] = last.AddDate(0, i-ResultMonths+1, 0).Format(monthLayout)
	}
	at := func(t time.Time) int { return slices.Index(months, monthStart(t).Format(monthLayout)) }

	targets := map[string]*resellerTarget{}
	ts, _, err := find[resellerTarget](ctx, m.store, kindTarget, Filter{K1: distributorID})
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		targets[t.ResellerID] = t
	}
	// what the distributor earned on the customers of partner-price resellers
	supplies, _, err := find[Commission](ctx, m.store, kindCommission, Filter{K1: distributorID})
	if err != nil {
		return nil, err
	}
	supplied := map[string][]*Commission{}
	for _, c := range supplies {
		if c.Kind == KindSupply && c.Status != Voided && !c.Test {
			supplied[c.AttributionID] = append(supplied[c.AttributionID], c)
		}
	}

	var out []*ResellerResult
	for _, p := range list {
		r := &ResellerResult{Reseller: p, Months: make([]MonthResult, len(months))}
		for i, k := range months {
			r.Months[i] = MonthResult{Month: k, Sales: map[string]int64{}, Target: targets[p.ID].in(k)}
		}
		attrs, _, err := m.Attributions(ctx, AttributionQuery{PartnerID: p.ID})
		if err != nil {
			return nil, err
		}
		var planless []string
		since := map[string]time.Time{}
		for _, a := range attrs {
			if i := at(a.StartedAt); i >= 0 {
				r.Months[i].New++
			}
			if a.StartedAt.After(r.LastNewAt) {
				r.LastNewAt = a.StartedAt
			}
			for _, c := range supplied[a.ID] {
				if i := at(c.InvoiceDate); i >= 0 {
					base := c.Base
					if c.Amount > 0 {
						base = base * c.Net() / c.Amount // less refunds
					}
					r.Months[i].Sales[c.Currency] += base
				}
			}
			if !a.Live() {
				if i := at(a.EndedAt); i >= 0 {
					r.Months[i].Lost++
				}
				continue
			}
			r.Customers++
			if m.billing == nil {
				continue
			}
			s, err := m.billing.LiveSubscription(ctx, a.TenantID)
			switch {
			case err == nil && s != nil:
				r.WithPlan++
			case err == nil || errors.Is(err, billing.ErrNotFound):
				planless = append(planless, a.TenantID)
				since[a.TenantID] = a.StartedAt
			default:
				return nil, err
			}
		}
		if m.plansEnded != nil && len(planless) > 0 {
			ended, err := m.plansEnded(ctx, planless)
			if err != nil {
				return nil, err
			}
			for id, t := range ended {
				// a plan from before it came to this reseller isn't its loss
				if i := at(t); i >= 0 && !since[id].IsZero() && t.After(since[id]) {
					r.Months[i].Lost++
				}
			}
		}
		charges, _, err := find[Charge](ctx, m.store, kindCharge, Filter{K1: p.ID, K3: "seller:" + distributorID})
		if err != nil {
			return nil, err
		}
		for _, c := range charges {
			if i := at(c.CreatedAt); i >= 0 {
				r.Months[i].Sales[c.Currency] += c.Amount
			}
		}
		if err := m.credits(ctx, p, r); err != nil {
			return nil, err
		}
		from := p.ActivatedAt
		if r.LastNewAt.After(from) {
			from = r.LastNewAt
		}
		r.Quiet = p.Status == Active && !from.IsZero() && !now.Before(from.AddDate(0, 0, QuietDays))
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b *ResellerResult) int {
		x, y := a.Month(), b.Month()
		return cmp.Or(cmp.Compare(y.New, x.New), cmp.Compare(mostSales(y), mostSales(x)), cmp.Compare(b.WithPlan, a.WithPlan),
			strings.Compare(a.Reseller.Name, b.Reseller.Name))
	})
	return out, nil
}

// mostSales only orders the list; amounts of different currencies aren't added.
func mostSales(r *MonthResult) int64 {
	var out int64
	for _, v := range r.Sales {
		out = max(out, v)
	}
	return out
}

// credits fills in what a partner owes, its limits and its late statements.
func (m *Manager) credits(ctx context.Context, p *Partner, r *ResellerResult) error {
	list, err := m.Credits(ctx, p)
	if err != nil {
		return err
	}
	r.Credits = list
	late, _, err := find[Statement](ctx, m.store, kindStatement, Filter{K1: p.ID, K2: string(StatementOpen), DueBy: m.now()})
	r.Late = len(late)
	return err
}

// Credits are what a partner owes its seller and its limits, per currency.
func (m *Manager) Credits(ctx context.Context, p *Partner) ([]Credit, error) {
	owes, err := m.Exposure(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	limits := map[string]int64{}
	if t, err := m.Tier(ctx, p.TierID); err == nil {
		for cur, v := range t.CreditLimit {
			limits[cur] = v
		}
	}
	for cur, v := range p.CreditLimit {
		limits[cur] = v
	}
	var out []Credit
	for cur, v := range limits {
		if _, ok := owes[cur]; !ok && v > 0 {
			owes[cur] = 0
		}
	}
	for cur, v := range owes {
		if v != 0 || limits[cur] > 0 {
			out = append(out, Credit{Currency: cur, Owes: v, Limit: limits[cur]})
		}
	}
	slices.SortFunc(out, func(a, b Credit) int { return strings.Compare(a.Currency, b.Currency) })
	return out, nil
}

// EventCreditWarning: what a partner owes passed CreditWarning percent of
// its limit, or the whole limit (Partner, Credit, and Distributor when it
// buys from one). Each goes once, until it owes less again.
const EventCreditWarning = "partners.credit.warning"

// RemindCredit warns partners who come near their credit limit, and returns
// how many warnings went. RunDue calls it about once an hour.
func (m *Manager) RemindCredit(ctx context.Context) (int, error) {
	set, err := m.Settings(ctx)
	if err != nil || set.Reminders.Off || m.billing == nil {
		return 0, err
	}
	sent := 0
	err = m.eachPartner(ctx, []Status{Onboarding, Active}, func(p *Partner) error {
		if p.Kind == Agent {
			return nil // agents buy nothing
		}
		credits, err := m.Credits(ctx, p)
		if err != nil {
			// one partner's trouble must not stop the others' warnings
			m.log.Error("partners: credit warnings", "partner", p.ID, "error", err)
			return nil
		}
		var fresh []Credit
		var gone []string
		mark := map[string]bool{}
		seen := map[string]bool{}
		for _, c := range credits {
			seen[c.Currency] = true
			first := false
			for _, level := range []int{CreditWarning, 100} {
				key := fmt.Sprintf("credit:%s:%d", c.Currency, level)
				_, told := p.Reminded[key]
				switch {
				case c.Used() >= level && !told:
					mark[key], first = true, true
				case c.Used() < level && told:
					gone = append(gone, key)
				}
			}
			if first {
				fresh = append(fresh, c)
			}
		}
		for key := range p.Reminded { // a currency it no longer owes in
			if cur, ok := strings.CutPrefix(key, "credit:"); ok && !seen[cur[:min(3, len(cur))]] {
				gone = append(gone, key)
			}
		}
		if len(mark) == 0 && len(gone) == 0 {
			return nil
		}
		if p, err = change[Partner](ctx, m, kindPartner, p.ID, func(p *Partner) error {
			for _, k := range gone {
				delete(p.Reminded, k)
			}
			if p.Reminded == nil {
				p.Reminded = map[string]time.Time{}
			}
			for k := range mark {
				if _, told := p.Reminded[k]; told {
					fresh = nil // another run was first
				}
				p.Reminded[k] = m.now()
			}
			return nil
		}); err != nil {
			return err
		}
		for i := range fresh {
			ev := Event{Partner: p, Credit: &fresh[i]}
			if p.ParentID != "" {
				if ev.Distributor, err = m.Partner(ctx, p.ParentID); err != nil {
					return err
				}
			}
			m.send(ctx, EventCreditWarning, ev)
			sent++
		}
		return nil
	})
	return sent, err
}
