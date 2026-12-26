package partners

import (
	"context"
	"slices"
	"time"

	"github.com/golaravel/gofilament-affiliates/billing"
)

// LevelEarnings are what a partner on a tier earns on each public plan.
type LevelEarnings struct {
	Tier  *Tier // nil: the kind has no tiers
	Plans []PlanEarnings
}

// PlanEarnings are what a partner without terms of its own earns on one
// customer of a plan's monthly price, per month and in minor units of
// Price.Currency, before tax and payment fees.
type PlanEarnings struct {
	Plan  *billing.Plan
	Price *billing.Price
	// Rates are its share when the platform bills the customer at the list
	// price: Monthly of each payment and Setup of the setup fee. Shares is
	// false when it earns no share: a distributor, or an agent whose program
	// has no rule for the plan.
	Rates          Rates
	Shares         bool
	Monthly, Setup int64
	// Cost is what a reseller that bills its customers itself, or a
	// distributor, pays the platform. Resold is false for an agent and for
	// a price that can't be resold.
	Cost   int64
	Resold bool
	// Wholesale is what the platform keeps when it bills at a reseller's own
	// price, from the price list new ones start with (nil: not on it).
	Wholesale *int64
}

// Earnings are what new partners of a kind earn on the public plans, one
// entry per tier with the lowest first: the numbers of an earnings
// calculator on a public page. They follow the same rules as real invoices
// and statements.
func (m *Manager) Earnings(ctx context.Context, kind Kind) ([]LevelEarnings, error) {
	plans, err := m.billing.Plans(ctx)
	if err != nil {
		return nil, err
	}
	plans = slices.DeleteFunc(slices.Clone(plans), func(pl *billing.Plan) bool { return pl.Archived || !pl.Public })
	slices.SortStableFunc(plans, func(a, b *billing.Plan) int { return a.Sort - b.Sort })
	tiers, err := m.Tiers(ctx, kind)
	if err != nil {
		return nil, err
	}
	if len(tiers) == 0 {
		tiers = []*Tier{nil}
	}
	var prog *Program
	if kind == Agent {
		if prog, err = m.DefaultProgram(ctx); err != nil {
			return nil, err
		}
	}
	var wholesale map[string]int64
	if kind == Reseller {
		set, err := m.Settings(ctx)
		if err != nil {
			return nil, err
		}
		if set.WholesaleListID != "" {
			l, err := m.PriceList(ctx, set.WholesaleListID)
			if err != nil {
				return nil, err
			}
			wholesale = l.Items
		}
	}
	now := m.now()
	out := make([]LevelEarnings, len(tiers))
	for i, t := range tiers {
		out[i].Tier = t
		p := &Partner{Kind: kind}
		if t != nil {
			p.TierID = t.ID
		}
		for _, pl := range plans {
			prices, err := m.billing.Prices(ctx, pl.ID)
			if err != nil {
				return nil, err
			}
			for _, pr := range prices {
				if pr.Archived || pr.PerSeat || pr.IntervalCount > 1 || pr.Interval != billing.Monthly {
					continue
				}
				e, err := m.planEarnings(ctx, p, prog, pl, pr, now)
				if err != nil {
					return nil, err
				}
				if v, ok := wholesale[pr.ID]; ok && e.Resold {
					e.Wholesale = &v
				}
				out[i].Plans = append(out[i].Plans, e)
			}
		}
	}
	return out, nil
}

func (m *Manager) planEarnings(ctx context.Context, p *Partner, prog *Program, pl *billing.Plan, pr *billing.Price, now time.Time) (PlanEarnings, error) {
	e := PlanEarnings{Plan: pl, Price: pr}
	if p.Kind != Distributor {
		r, ok := m.ratesFor(ctx, p, prog, pl.ID, now)
		if r.Flat && r.Currency != pr.Currency {
			ok = false
		}
		e.Rates, e.Shares = r, ok
		switch {
		case !ok:
		case r.Flat:
			e.Monthly = r.MonthlyAmount
			if pr.SetupFee > 0 {
				e.Setup = r.SetupAmount
			}
		default:
			e.Monthly = share(pr.Amount, int64(r.Monthly), 10000)
			e.Setup = share(pr.SetupFee, int64(r.Setup), 10000)
		}
	}
	if p.Kind != Agent && pr.Collection != billing.CollectGateway {
		_, cost, err := m.Cost(ctx, p, pr, now)
		if err != nil {
			return e, err
		}
		e.Cost, e.Resold = cost, true
	}
	return e, nil
}

// DefaultProgram is the commission program agents join, with its defaults
// filled in (ErrNotFound: there is none).
func (m *Manager) DefaultProgram(ctx context.Context) (*Program, error) {
	p, err := m.programOf(ctx, &Partner{Kind: Agent})
	if err != nil {
		return nil, err
	}
	c := *p
	c.AttributionDays = int(c.attributionWindow() / (24 * time.Hour))
	c.HoldDays = int(c.hold() / (24 * time.Hour))
	return &c, nil
}
