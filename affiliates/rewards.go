package affiliates

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/bulletin"
)

// Extra rewards: the business promises its affiliates something for reaching
// a goal between two days, such as a phone for twenty new customers. It gives
// the reward itself and says so here; no money moves, and commissions stay as
// they are.

const kindReward = "reward"

// Events of rewards. EventRewardOffered has who can get it (Event.Affiliates);
// the others have the Affiliate.
const (
	EventRewardOffered = "affiliates.reward.offered"
	EventRewardReached = "affiliates.reward.reached"
	EventRewardGiven   = "affiliates.reward.given"
)

// Reward is what a business promises its affiliates for a goal. Customers are
// the ones who came with the affiliate in that time, and Sales what the
// affiliate's customers bought.
type Reward struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id,omitempty"`
	Title    string `json:"title"`
	// Gives is what they get, in words: "A phone", "Rs 25,000".
	Gives string `json:"gives"`
	Text  string `json:"text,omitempty"`
	// Paying counts only customers who bought something. Sales is in Currency.
	Customers int    `json:"customers,omitempty"`
	Paying    bool   `json:"paying,omitempty"`
	Sales     int64  `json:"sales,omitempty"`
	Currency  string `json:"currency,omitempty"`
	// From and Until are the first and last day, 2006-01-02.
	From  string `json:"from"`
	Until string `json:"until"`
	// To are the affiliates it is for; none means all of them.
	To []string `json:"to,omitempty"`
	By string   `json:"by,omitempty"`
	// Reached and Given are by affiliate.
	Reached map[string]time.Time      `json:"reached,omitempty"`
	Given   map[string]bulletin.Given `json:"given,omitempty"`
	// StoppedAt ends it early. Who reached it before still gets it.
	StoppedAt time.Time `json:"stopped_at,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (r *Reward) ver() *int { return &r.Version }
func (r *Reward) doc() Doc {
	return Doc{Kind: kindReward, ID: r.ID, Tenant: r.TenantID, Search: lower(r.Title, r.Gives), CreatedAt: r.CreatedAt}
}

// Terms are what it is and what it takes.
func (r *Reward) Terms() bulletin.Terms {
	return bulletin.Terms{Title: r.Title, Gives: r.Gives, Text: r.Text, Customers: r.Customers, Paying: r.Paying, Sales: r.Sales, Currency: r.Currency,
		From: r.From, Until: r.Until}
}

// For reports whether an affiliate can get it.
func (r *Reward) For(affiliateID string) bool { return forOne(r.To, affiliateID) }

// RewardProgress is how far an affiliate is.
type RewardProgress struct {
	Affiliate *Affiliate
	bulletin.Progress
}

// OfferReward promises the affiliates r (Title, Gives, Text, the goal, From,
// Until, To).
func (m *Manager) OfferReward(ctx context.Context, r Reward, by string) (*Reward, error) {
	tenant, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	t, err := r.Terms().Clean(m.now(), "what their customers buy")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	list, to, err := m.receivers(ctx, r.To, "offer it to")
	if err != nil {
		return nil, err
	}
	out := &Reward{ID: newID("rwd"), TenantID: tenant, Title: t.Title, Gives: t.Gives, Text: t.Text, Customers: t.Customers, Paying: t.Paying,
		Sales: t.Sales, Currency: t.Currency, From: t.From, Until: t.Until, To: to, By: by, CreatedAt: m.now()}
	if err := m.create(ctx, out); err != nil {
		return nil, err
	}
	m.emit(EventRewardOffered, tenant, Event{Reward: out, Affiliates: list})
	return out, nil
}

// Rewards are the business's, the newest first.
func (m *Manager) Rewards(ctx context.Context) ([]*Reward, error) {
	list, _, err := find[Reward](ctx, m, kindReward, Filter{})
	return list, err
}

// Reward is one of them.
func (m *Manager) Reward(ctx context.Context, id string) (*Reward, error) {
	return get[Reward](ctx, m, kindReward, id)
}

// RewardProgress is how far each affiliate is who can get a reward, the
// nearest first.
func (m *Manager) RewardProgress(ctx context.Context, r *Reward) ([]*RewardProgress, error) {
	ctx = at(ctx, r.TenantID)
	list, err := m.ActiveAffiliates(ctx)
	if err != nil {
		return nil, err
	}
	var out []*RewardProgress
	for _, a := range list {
		if !r.For(a.ID) {
			continue
		}
		x, err := m.rewardProgress(ctx, r, a)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b *RewardProgress) int {
		return cmp.Or(cmp.Compare(b.Customers, a.Customers), cmp.Compare(b.Sales, a.Sales), strings.Compare(a.Affiliate.Name, b.Affiliate.Name))
	})
	return out, nil
}

// RewardsFor are the rewards an affiliate can get or got, the newest first,
// with how far they are.
func (m *Manager) RewardsFor(ctx context.Context, affiliateID string) ([]*Reward, []*RewardProgress, error) {
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil || a.Status != Active {
		return nil, nil, err
	}
	ctx = at(ctx, a.TenantID)
	all, err := m.Rewards(ctx)
	if err != nil {
		return nil, nil, err
	}
	var list []*Reward
	var far []*RewardProgress
	for _, r := range all {
		// one that was stopped is only there for who reached it
		if !r.For(a.ID) || !r.StoppedAt.IsZero() && r.Reached[a.ID].IsZero() {
			continue
		}
		x, err := m.rewardProgress(ctx, r, a)
		if err != nil {
			return nil, nil, err
		}
		list, far = append(list, r), append(far, x)
	}
	return list, far, nil
}

func (m *Manager) rewardProgress(ctx context.Context, r *Reward, a *Affiliate) (*RewardProgress, error) {
	x := &RewardProgress{Affiliate: a, Progress: bulletin.Progress{ReachedAt: r.Reached[a.ID]}}
	if g, ok := r.Given[a.ID]; ok {
		x.Given = &g
	}
	from, err := time.Parse(time.DateOnly, r.From)
	if err != nil {
		return nil, err
	}
	in, bought := r.Terms().In, map[string]bool{}
	if r.Sales > 0 || r.Paying {
		list, err := m.commissionsSince(ctx, a.ID, from)
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			n := c.sold()
			if n <= 0 {
				continue
			}
			bought[c.CustomerRef] = true // also in the days after the last one
			if c.Currency == r.Currency && in(c.SaleAt) {
				x.Sales += n
			}
		}
	}
	if r.Customers > 0 {
		links, _, err := find[Link](ctx, m, kindLink, Filter{K3: a.ID, K2: string(LinkLive)})
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			if in(l.StartedAt) && (!r.Paying || bought[l.CustomerRef]) {
				x.Customers++
			}
		}
	}
	return x, nil
}

// sold is the net of the sale that wasn't returned.
func (c *Commission) sold() int64 {
	switch {
	case c.Status == CommissionVoided:
		return 0
	case c.Amount > 0:
		return int64(float64(c.Base) * float64(c.Net()) / float64(c.Amount))
	case c.Status == CommissionReversed:
		return 0
	}
	return c.Base
}

// commissionsSince are the ones created from a time on, the newest first
// (affiliateID "": everybody's).
func (m *Manager) commissionsSince(ctx context.Context, affiliateID string, from time.Time) ([]*Commission, error) {
	const size = 500
	var out []*Commission
	for page := 1; ; page++ {
		list, _, err := find[Commission](ctx, m, kindCommission, Filter{K1: affiliateID, Page: page, PerPage: size})
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			if c.CreatedAt.Before(from) {
				return out, nil
			}
			out = append(out, c)
		}
		if len(list) < size {
			return out, nil
		}
	}
}

// StopReward ends a reward early, or before it starts.
func (m *Manager) StopReward(ctx context.Context, id string) error {
	if _, err := writeTenant(ctx); err != nil {
		return err
	}
	// who is there already gets it
	if r, err := m.Reward(ctx, id); err != nil {
		return err
	} else if _, err := m.countReward(ctx, r); err != nil {
		return err
	}
	_, err := change[Reward](ctx, m, kindReward, id, func(r *Reward) error {
		if s := r.Terms().State(m.now(), r.StoppedAt); s != bulletin.Running && s != bulletin.Coming {
			return fmt.Errorf("%w: it is over already", ErrInvalid)
		}
		r.StoppedAt = m.now()
		return nil
	})
	return err
}

// GiveReward says that an affiliate got their reward.
func (m *Manager) GiveReward(ctx context.Context, id, affiliateID string, g bulletin.Given) error {
	tenant, err := writeTenant(ctx)
	if err != nil {
		return err
	}
	if g, err = g.Clean(m.now()); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return err
	}
	r, err := m.Reward(ctx, id)
	if err != nil {
		return err
	}
	if _, err := m.countReward(ctx, r); err != nil {
		return err
	}
	r, err = change[Reward](ctx, m, kindReward, id, func(r *Reward) error {
		if r.Reached[a.ID].IsZero() {
			return fmt.Errorf("%w: %s hasn't reached it", ErrInvalid, a.Name)
		}
		if _, ok := r.Given[a.ID]; ok {
			return fmt.Errorf("%w: %s got it already", ErrInvalid, a.Name)
		}
		if r.Given == nil {
			r.Given = map[string]bulletin.Given{}
		}
		r.Given[a.ID] = g
		return nil
	})
	if err != nil {
		return err
	}
	m.emit(EventRewardGiven, tenant, Event{Affiliate: a, Reward: r})
	return nil
}

// countReward writes down who reached a reward, and tells them. It returns
// how many are new.
func (m *Manager) countReward(ctx context.Context, r *Reward) (int, error) {
	if !r.Terms().Counting(m.now(), r.StoppedAt) {
		return 0, nil
	}
	ctx = at(ctx, r.TenantID)
	list, err := m.RewardProgress(ctx, r)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range list {
		if !x.ReachedAt.IsZero() || !r.Terms().Met(x.Customers, x.Sales) {
			continue
		}
		first := false
		saved, err := change[Reward](ctx, m, kindReward, r.ID, func(r *Reward) error {
			if first = r.Reached[x.Affiliate.ID].IsZero() && r.StoppedAt.IsZero(); first {
				if r.Reached == nil {
					r.Reached = map[string]time.Time{}
				}
				r.Reached[x.Affiliate.ID] = m.now()
			}
			return nil
		})
		if err != nil {
			return n, err
		}
		if first {
			m.emit(EventRewardReached, r.TenantID, Event{Affiliate: x.Affiliate, Reward: saved})
			n++
		}
	}
	return n, nil
}

// CountRewards finds who reached a reward, and returns how many are new. Call
// it about once an hour, in a tenant's scope or across tenants with a bypass.
func (m *Manager) CountRewards(ctx context.Context) (int, error) {
	all, err := m.Rewards(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	var failed error
	for _, r := range all {
		got, err := m.countReward(ctx, r)
		n, failed = n+got, errors.Join(failed, err) // one business's trouble must not stop the others'
	}
	return n, failed
}
