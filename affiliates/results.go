package affiliates

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

const (
	// QuietDays is how long an affiliate brings no sale before they are quiet.
	QuietDays = 30
	// resultMonths is how many months Results go back.
	resultMonths = 6
)

// MonthResult is what an affiliate brought in a month.
type MonthResult struct {
	Month string // 2006-01
	// New is how many customers came with them.
	New int
	// Orders, Sales and Earned are what their customers bought, and the
	// commission on it, per currency and less what was returned.
	Orders        int
	Sales, Earned map[string]int64
}

// Result is how an affiliate does.
type Result struct {
	Affiliate *Affiliate
	// Months are the last six, the oldest first, the running one last.
	Months []MonthResult
	// Customers are linked to them now, and Clicks are on all their links.
	Customers, Clicks int
	// LastSaleAt is zero when they never sold.
	LastSaleAt time.Time
	// Quiet: active for longer than QuietDays, without a sale in that time.
	Quiet bool
}

// Month is the running one.
func (r *Result) Month() *MonthResult { return &r.Months[len(r.Months)-1] }

// Results are how the active affiliates do, the best of the running month
// first. loc is where a month starts (nil: UTC).
func (m *Manager) Results(ctx context.Context, loc *time.Location) ([]*Result, error) {
	if loc == nil {
		loc = time.UTC
	}
	list, err := m.ActiveAffiliates(ctx)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	now := m.now().In(loc)
	first := time.Date(now.Year(), now.Month()-resultMonths+1, 1, 0, 0, 0, 0, loc)
	byID := make(map[string]*Result, len(list))
	out := make([]*Result, len(list))
	for i, a := range list {
		r := &Result{Affiliate: a}
		for n := range resultMonths {
			r.Months = append(r.Months, MonthResult{Month: first.AddDate(0, n, 0).Format("2006-01"), Sales: map[string]int64{}, Earned: map[string]int64{}})
		}
		out[i], byID[a.ID] = r, r
	}
	// of finds the month of something an affiliate did.
	of := func(affiliateID string, t time.Time) *MonthResult {
		r := byID[affiliateID]
		if r == nil {
			return nil
		}
		t = t.In(loc)
		i := (t.Year()-first.Year())*12 + int(t.Month()) - int(first.Month())
		if i < 0 || i >= resultMonths {
			return nil
		}
		return &r.Months[i]
	}
	links, _, err := find[Link](ctx, m, kindLink, Filter{K2: string(LinkLive)})
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if r := byID[l.AffiliateID]; r != nil {
			r.Customers++
		}
		if x := of(l.AffiliateID, l.StartedAt); x != nil {
			x.New++
		}
	}
	codes, _, err := find[Code](ctx, m, kindCode, Filter{})
	if err != nil {
		return nil, err
	}
	for _, c := range codes {
		if r := byID[c.AffiliateID]; r != nil {
			r.Clicks += c.Clicks
		}
	}
	sales, err := m.commissionsSince(ctx, "", first)
	if err != nil {
		return nil, err
	}
	for _, c := range sales {
		n := c.sold()
		if n <= 0 {
			continue
		}
		if r := byID[c.AffiliateID]; r != nil && c.SaleAt.After(r.LastSaleAt) {
			r.LastSaleAt = c.SaleAt
		}
		if x := of(c.AffiliateID, c.SaleAt); x != nil {
			x.Orders++
			x.Sales[c.Currency] += n
			x.Earned[c.Currency] += c.Net()
		}
	}
	quiet := now.AddDate(0, 0, -QuietDays)
	for _, r := range out {
		if r.LastSaleAt.IsZero() { // longer ago than the months, or never
			if c, _, err := find[Commission](ctx, m, kindCommission, Filter{K1: r.Affiliate.ID, PerPage: 1}); err != nil {
				return nil, err
			} else if len(c) > 0 {
				r.LastSaleAt = c[0].SaleAt
			}
		}
		r.Quiet = joinedAt(r.Affiliate).Before(quiet) && r.LastSaleAt.Before(quiet)
	}
	total := func(r *Result) (n int64) {
		for _, v := range r.Month().Sales {
			n += v
		}
		return
	}
	slices.SortStableFunc(out, func(a, b *Result) int {
		return cmp.Or(cmp.Compare(total(b), total(a)), cmp.Compare(b.Month().New, a.Month().New),
			strings.Compare(strings.ToLower(a.Affiliate.Name), strings.ToLower(b.Affiliate.Name)))
	})
	return out, nil
}

// EarnedIn is how many sales an affiliate's customers made between two times,
// and the commission on them, per currency.
func (m *Manager) EarnedIn(ctx context.Context, affiliateID string, from, until time.Time) (orders int, earned map[string]int64, err error) {
	if affiliateID == "" {
		return 0, nil, ErrNotFound
	}
	list, err := m.commissionsSince(ctx, affiliateID, from)
	earned = map[string]int64{}
	for _, c := range list {
		if c.SaleAt.Before(from) || !c.SaleAt.Before(until) || c.sold() <= 0 {
			continue
		}
		orders++
		if n := c.Net(); n > 0 {
			earned[c.Currency] += n
		}
	}
	return orders, earned, err
}
