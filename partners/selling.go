package partners

import (
	"context"
	"slices"

	"github.com/golaravel/gofilament-affiliates/billing"
)

// PlanOffer is what a new customer of a partner pays for a plan, before tax.
type PlanOffer struct {
	Plan  *billing.Plan
	Price *billing.Price
	// Amount is per unit and period, SetupFee once per customer, in minor
	// units of Price.Currency.
	Amount, SetupFee int64
}

// PlanOffers are the public plans a partner sells, with the prices its
// customers pay: the platform's for an agent (or its own, for a custom one), and
// a reseller's own where it sets or bills them. A plan has one price here: the monthly one, else the
// yearly one. Plans a reseller has no price for are left out, and a
// distributor, who sells to resellers, has none.
func (m *Manager) PlanOffers(ctx context.Context, p *Partner) ([]PlanOffer, error) {
	if p.Kind == Distributor {
		return nil, nil
	}
	plans, err := m.billing.Plans(ctx)
	if err != nil {
		return nil, err
	}
	plans = slices.DeleteFunc(slices.Clone(plans), func(pl *billing.Plan) bool { return pl.Archived || !pl.Public })
	slices.SortStableFunc(plans, func(a, b *billing.Plan) int { return a.Sort - b.Sort })
	var out []PlanOffer
	for _, pl := range plans {
		prices, err := m.billing.Prices(ctx, pl.ID)
		if err != nil {
			return nil, err
		}
		var best *PlanOffer
		for _, pr := range prices {
			if pr.Archived || pr.PerSeat || pr.IntervalCount > 1 || pr.Interval != billing.Monthly && pr.Interval != billing.Yearly {
				continue
			}
			if best != nil && (best.Price.Interval == billing.Monthly || pr.Interval == billing.Yearly) {
				continue
			}
			if o, ok := m.planOffer(ctx, p, pl, pr); ok {
				best = &o
			}
		}
		if best != nil {
			out = append(out, *best)
		}
	}
	return out, nil
}

// planOffer is what p's customers pay for a price; ok is false when p
// doesn't sell it.
func (m *Manager) planOffer(ctx context.Context, p *Partner, pl *billing.Plan, pr *billing.Price) (PlanOffer, bool) {
	o := PlanOffer{Plan: pl, Price: pr, Amount: pr.Amount, SetupFee: pr.SetupFee}
	if p.Kind == Agent {
		o.Amount = m.AgentPrice(p, pr)
		o.SetupFee, _ = m.AgentSetupFee(ctx, p, pr)
		return o, true
	}
	if p.Mode() == PlatformBills {
		return o, true
	}
	if pr.Collection == billing.CollectGateway {
		return o, false // can't be resold
	}
	if p.Mode() == PartnerBills {
		if own, ok := p.Prices[pr.ID]; ok {
			o.Amount = own
		}
		o.SetupFee = 0 // its own invoices have none
		return o, true
	}
	hist := p.SellPrices[pr.ID]
	if _, err := m.Wholesale(ctx, p, pr); err != nil || len(hist) == 0 {
		return o, false
	}
	o.Amount, o.SetupFee = hist[len(hist)-1].Amount, hist[len(hist)-1].SetupFee
	return o, true
}
