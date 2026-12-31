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

// Extra rewards: a distributor promises its resellers something for reaching
// a goal between two days, such as a tablet for ten new customers. The
// distributor gives it itself and says so here; no money moves.

const (
	dayLayout = "2006-01-02"
	// PayingGrace is how many days after a reward's last day its customers
	// may still start to pay, when only those who pay count.
	PayingGrace = 30
	// rewardGrace is how long after its last day a reward is still counted,
	// for what comes in late.
	rewardGrace = 2
)

// Reward is what a distributor promises for a goal.
type Reward struct {
	ID            string `json:"id"`
	DistributorID string `json:"distributor_id"`
	Title         string `json:"title"`
	// Gives is what they get, in words: "A tablet", "Rs 25,000".
	Gives string `json:"gives"`
	Text  string `json:"text,omitempty"`
	// Customers is how many new customers they need; Paying counts only those
	// whose plan runs, not trials. Sales is what they must buy, in Currency.
	Customers int    `json:"customers,omitempty"`
	Paying    bool   `json:"paying,omitempty"`
	Sales     int64  `json:"sales,omitempty"`
	Currency  string `json:"currency,omitempty"`
	// From and Until are the first and last day, 2006-01-02.
	From  string `json:"from"`
	Until string `json:"until"`
	// To are the resellers it is for; none means all of them.
	To []string `json:"to,omitempty"`
	By string   `json:"by,omitempty"`
	// Reached and Given are by reseller.
	Reached map[string]time.Time   `json:"reached,omitempty"`
	Given   map[string]RewardGiven `json:"given,omitempty"`
	// StoppedAt ends it early. Who reached it before still gets it.
	StoppedAt time.Time `json:"stopped_at,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

// RewardGiven is a reward that was handed over.
type RewardGiven struct {
	Day  string `json:"day"`
	Note string `json:"note,omitempty"`
	By   string `json:"by,omitempty"`
}

func (r *Reward) ver() *int { return &r.Version }
func (r *Reward) doc() Doc {
	return Doc{Kind: kindReward, ID: r.ID, K1: r.DistributorID, Search: lower(r.Title, r.Gives), CreatedAt: r.CreatedAt}
}

// For reports whether a reseller can get it.
func (r *Reward) For(resellerID string) bool {
	return len(r.To) == 0 || slices.Contains(r.To, resellerID)
}

// RewardState is where a reward is in time.
type RewardState string

// The states of a reward.
const (
	RewardComing  RewardState = "coming"
	RewardRunning RewardState = "running"
	RewardOver    RewardState = "over"
	RewardStopped RewardState = "stopped"
)

// State is where the reward is at a time.
func (r *Reward) State(now time.Time) RewardState {
	today := now.UTC().Format(dayLayout)
	switch {
	case !r.StoppedAt.IsZero():
		return RewardStopped
	case today < r.From:
		return RewardComing
	case today > r.Until:
		return RewardOver
	}
	return RewardRunning
}

// Counting reports whether somebody can still reach it.
func (r *Reward) Counting(now time.Time) bool {
	grace := rewardGrace
	if r.Paying {
		grace = PayingGrace
	}
	return r.StoppedAt.IsZero() && now.UTC().Format(dayLayout) >= r.From && now.UTC().AddDate(0, 0, -grace).Format(dayLayout) <= r.Until
}

// RewardProgress is how far a reseller is.
type RewardProgress struct {
	Reseller  *Partner
	Customers int
	Sales     int64
	// ReachedAt is zero until it is reached; Given is nil until it is given.
	ReachedAt time.Time
	Given     *RewardGiven
}

// Events of rewards. EventRewardOffered has the distributor as Partner and
// who can get it as Partners; the others have the reseller as Partner and the
// Distributor.
const (
	EventRewardOffered = "partners.reward.offered"
	EventRewardReached = "partners.reward.reached"
	EventRewardGiven   = "partners.reward.given"
)

// OfferReward promises a distributor's resellers r (Title, Gives, Text, the
// goal, From, Until, To).
func (m *Manager) OfferReward(ctx context.Context, distributorID string, r Reward, by string) (*Reward, error) {
	d, err := m.Partner(ctx, distributorID)
	if err != nil {
		return nil, err
	}
	if d.Kind != Distributor {
		return nil, fmt.Errorf("%w: only distributors have resellers", ErrInvalid)
	}
	if !d.Status.Live() {
		return nil, fmt.Errorf("%w: your account is not active", ErrStatus)
	}
	now := m.now()
	today := now.UTC().Format(dayLayout)
	out := &Reward{ID: newID("rwd"), DistributorID: d.ID, Title: strings.TrimSpace(r.Title), Gives: strings.TrimSpace(r.Gives), Text: strings.TrimSpace(r.Text),
		Customers: r.Customers, Paying: r.Paying && r.Customers > 0, Sales: r.Sales, Currency: strings.ToUpper(strings.TrimSpace(r.Currency)),
		From: cmp.Or(strings.TrimSpace(r.From), today), Until: strings.TrimSpace(r.Until), By: by, CreatedAt: now}
	if out.Sales == 0 {
		out.Currency = ""
	}
	from, err1 := time.Parse(dayLayout, out.From)
	until, err2 := time.Parse(dayLayout, out.Until)
	switch {
	case out.Title == "" || len([]rune(out.Title)) > 120 || strings.ContainsAny(out.Title, "\r\n"):
		return nil, fmt.Errorf("%w: give it a title of up to 120 characters", ErrInvalid)
	case out.Gives == "" || len([]rune(out.Gives)) > 200:
		return nil, fmt.Errorf("%w: say what they get, in up to 200 characters", ErrInvalid)
	case len([]rune(out.Text)) > 2000:
		return nil, fmt.Errorf("%w: keep the text under 2,000 characters", ErrInvalid)
	case out.Customers < 0 || out.Customers > 100_000 || out.Sales < 0:
		return nil, fmt.Errorf("%w: a goal is a number from 0", ErrInvalid)
	case out.Customers == 0 && out.Sales == 0:
		return nil, fmt.Errorf("%w: set a goal: new customers, or what they buy from you", ErrInvalid)
	case out.Sales > 0 && len(out.Currency) != 3:
		return nil, fmt.Errorf("%w: the currency of the goal", ErrInvalid)
	case err1 != nil || err2 != nil || until.Before(from):
		return nil, fmt.Errorf("%w: the last day is on or after the first day", ErrInvalid)
	case out.Until < today:
		return nil, fmt.Errorf("%w: the last day is over already", ErrInvalid)
	case until.Sub(from) > 366*24*time.Hour:
		return nil, fmt.Errorf("%w: the last day is at most a year after the first day", ErrInvalid)
	}
	all, err := m.newsReceivers(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	to := all
	if len(r.To) > 0 {
		to = nil
		for _, p := range all {
			if slices.Contains(r.To, p.ID) {
				to, out.To = append(to, p), append(out.To, p.ID)
			}
		}
	}
	if len(to) == 0 {
		return nil, fmt.Errorf("%w: you have no resellers to offer it to yet", ErrInvalid)
	}
	if err := m.create(ctx, out); err != nil {
		return nil, err
	}
	m.send(ctx, EventRewardOffered, Event{Partner: d, Reward: out, Partners: to})
	return out, nil
}

// Rewards are a distributor's, the newest first.
func (m *Manager) Rewards(ctx context.Context, distributorID string) ([]*Reward, error) {
	if distributorID == "" {
		return nil, nil
	}
	list, _, err := find[Reward](ctx, m.store, kindReward, Filter{K1: distributorID})
	return list, err
}

// Reward is one of a distributor's.
func (m *Manager) Reward(ctx context.Context, distributorID, id string) (*Reward, error) {
	r, err := get[Reward](ctx, m.store, kindReward, id)
	if err != nil {
		return nil, err
	}
	if distributorID == "" || r.DistributorID != distributorID {
		return nil, ErrNotFound
	}
	return r, nil
}

// RewardProgress is how far each reseller is who can get a reward, the
// nearest first.
func (m *Manager) RewardProgress(ctx context.Context, r *Reward) ([]*RewardProgress, error) {
	list, err := m.newsReceivers(ctx, r.DistributorID)
	if err != nil {
		return nil, err
	}
	var out []*RewardProgress
	for _, p := range list {
		if !r.For(p.ID) {
			continue
		}
		x, err := m.rewardProgress(ctx, r, p)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b *RewardProgress) int {
		return cmp.Or(cmp.Compare(b.Customers, a.Customers), cmp.Compare(b.Sales, a.Sales), strings.Compare(a.Reseller.Name, b.Reseller.Name))
	})
	return out, nil
}

// RewardsFor are the rewards a reseller can get or got from its distributor,
// the newest first, with how far it is.
func (m *Manager) RewardsFor(ctx context.Context, resellerID string) ([]*Reward, []*RewardProgress, error) {
	p, err := m.Partner(ctx, resellerID)
	if err != nil || p.ParentID == "" || !p.Status.Live() {
		return nil, nil, err
	}
	all, err := m.Rewards(ctx, p.ParentID)
	if err != nil {
		return nil, nil, err
	}
	var list []*Reward
	var far []*RewardProgress
	for _, r := range all {
		// one that was stopped is only there for who reached it
		if !r.For(p.ID) || !r.StoppedAt.IsZero() && r.Reached[p.ID].IsZero() {
			continue
		}
		x, err := m.rewardProgress(ctx, r, p)
		if err != nil {
			return nil, nil, err
		}
		list, far = append(list, r), append(far, x)
	}
	return list, far, nil
}

func (m *Manager) rewardProgress(ctx context.Context, r *Reward, p *Partner) (*RewardProgress, error) {
	x := &RewardProgress{Reseller: p, ReachedAt: r.Reached[p.ID]}
	if g, ok := r.Given[p.ID]; ok {
		x.Given = &g
	}
	in := func(t time.Time) bool {
		d := t.UTC().Format(dayLayout)
		return d >= r.From && d <= r.Until
	}
	attrs, _, err := m.Attributions(ctx, AttributionQuery{PartnerID: p.ID})
	if err != nil {
		return nil, err
	}
	for _, a := range attrs {
		if r.Customers == 0 || !in(a.StartedAt) || !a.Live() {
			continue
		}
		if r.Paying {
			pays, err := m.pays(ctx, a.TenantID)
			if err != nil {
				return nil, err
			}
			if !pays {
				continue
			}
		}
		x.Customers++
	}
	if r.Sales > 0 {
		sales, err := m.boughtBy(ctx, r.DistributorID, p.ID, attrs, in)
		if err != nil {
			return nil, err
		}
		x.Sales = sales[r.Currency]
	}
	return x, nil
}

// Met reports whether a reseller is at the goal now.
func (r *Reward) Met(x *RewardProgress) bool {
	return x.Customers >= r.Customers && x.Sales >= r.Sales
}

// StopReward ends a reward early, or before it starts.
func (m *Manager) StopReward(ctx context.Context, distributorID, id string) error {
	// who is there already gets it
	if r, err := m.Reward(ctx, distributorID, id); err != nil {
		return err
	} else if _, err := m.countReward(ctx, r); err != nil {
		return err
	}
	_, err := change[Reward](ctx, m, kindReward, id, func(r *Reward) error {
		if r.DistributorID != distributorID {
			return ErrNotFound
		}
		if s := r.State(m.now()); s != RewardRunning && s != RewardComing {
			return fmt.Errorf("%w: it is over already", ErrInvalid)
		}
		r.StoppedAt = m.now()
		return nil
	})
	return err
}

// GiveReward says that a reseller got its reward.
func (m *Manager) GiveReward(ctx context.Context, distributorID, id, resellerID string, g RewardGiven) error {
	if g.Day = cmp.Or(strings.TrimSpace(g.Day), m.now().UTC().Format(dayLayout)); len([]rune(g.Note)) > 500 {
		return fmt.Errorf("%w: keep the note under 500 characters", ErrInvalid)
	}
	if _, err := time.Parse(dayLayout, g.Day); err != nil {
		return fmt.Errorf("%w: choose the day", ErrInvalid)
	}
	p, err := m.resellerOfDistributor(ctx, distributorID, resellerID)
	if err != nil {
		return err
	}
	r, err := m.Reward(ctx, distributorID, id)
	if err != nil {
		return err
	}
	if _, err := m.countReward(ctx, r); err != nil {
		return err
	}
	r, err = change[Reward](ctx, m, kindReward, id, func(r *Reward) error {
		if r.Reached[resellerID].IsZero() {
			return fmt.Errorf("%w: %s hasn't reached it", ErrInvalid, p.Name)
		}
		if _, ok := r.Given[resellerID]; ok {
			return fmt.Errorf("%w: %s got it already", ErrInvalid, p.Name)
		}
		if r.Given == nil {
			r.Given = map[string]RewardGiven{}
		}
		r.Given[resellerID] = g
		return nil
	})
	if err != nil {
		return err
	}
	ev := Event{Partner: p, Reward: r}
	if ev.Distributor, err = m.Partner(ctx, distributorID); err != nil {
		return err
	}
	m.send(ctx, EventRewardGiven, ev)
	return nil
}

// countReward writes down who reached a reward, and tells them and the
// distributor. It returns how many are new.
func (m *Manager) countReward(ctx context.Context, r *Reward) (int, error) {
	if !r.Counting(m.now()) {
		return 0, nil
	}
	list, err := m.RewardProgress(ctx, r)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range list {
		if !x.ReachedAt.IsZero() || !r.Met(x) {
			continue
		}
		first := false
		saved, err := change[Reward](ctx, m, kindReward, r.ID, func(r *Reward) error {
			if first = r.Reached[x.Reseller.ID].IsZero() && r.StoppedAt.IsZero(); first {
				if r.Reached == nil {
					r.Reached = map[string]time.Time{}
				}
				r.Reached[x.Reseller.ID] = m.now()
			}
			return nil
		})
		if err != nil {
			return n, err
		}
		if !first {
			continue
		}
		ev := Event{Partner: x.Reseller, Reward: saved}
		if ev.Distributor, err = m.Partner(ctx, r.DistributorID); err != nil {
			return n, err
		}
		m.send(ctx, EventRewardReached, ev)
		n++
	}
	return n, nil
}

// CountRewards finds who reached a reward, and returns how many are new.
// RunDue calls it about once an hour.
func (m *Manager) CountRewards(ctx context.Context) (int, error) {
	all, _, err := find[Reward](ctx, m.store, kindReward, Filter{})
	if err != nil {
		return 0, err
	}
	n := 0
	var failed error
	for _, r := range all {
		got, err := m.countReward(ctx, r)
		n, failed = n+got, errors.Join(failed, err) // one distributor's trouble must not stop the others'
	}
	return n, failed
}

// pays reports whether a customer's plan runs, and not as a trial.
func (m *Manager) pays(ctx context.Context, tenantID string) (bool, error) {
	if m.billing == nil {
		return false, nil
	}
	s, err := m.billing.LiveSubscription(ctx, tenantID)
	if errors.Is(err, billing.ErrNotFound) {
		return false, nil
	}
	return err == nil && s != nil && s.Status == billing.Active, err
}

// boughtBy is what a reseller bought from its distributor on the days in
// says, per currency: its charges, and the wholesale amount of what its
// customers paid, less refunds.
func (m *Manager) boughtBy(ctx context.Context, distributorID, resellerID string, attrs []*Attribution, in func(time.Time) bool) (map[string]int64, error) {
	out := map[string]int64{}
	charges, _, err := find[Charge](ctx, m.store, kindCharge, Filter{K1: resellerID, K3: "seller:" + distributorID})
	if err != nil {
		return nil, err
	}
	for _, c := range charges {
		if in(c.CreatedAt) {
			out[c.Currency] += c.Amount
		}
	}
	supplies, _, err := find[Commission](ctx, m.store, kindCommission, Filter{K1: distributorID})
	if err != nil {
		return nil, err
	}
	for _, c := range supplies {
		if c.Kind != KindSupply || c.Status == Voided || c.Test || !in(c.InvoiceDate) ||
			!slices.ContainsFunc(attrs, func(a *Attribution) bool { return a.ID == c.AttributionID }) {
			continue
		}
		base := c.Base
		if c.Amount > 0 {
			base = base * c.Net() / c.Amount
		}
		out[c.Currency] += base
	}
	return out, nil
}
