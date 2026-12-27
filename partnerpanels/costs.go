package partnerpanels

import (
	"cmp"
	"context"
	"errors"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/costs"
	"github.com/golaravel/gofilament/pkg/filament"
	spending "github.com/hmmdlthf/golaravel/pkg/costs"
)

// addCosts adds what a partner spends to its panel (AgentOptions.Costs), with
// what must be paid soon on the dashboard. The owner of a cost is the
// partner's org (TenantID).
func addCosts(p *filament.Panel, o AgentOptions) *costs.Screens {
	if o.Costs == nil {
		return nil
	}
	cfg := *o.Costs
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "My costs")
	cfg.Owner = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	if t := o.Team; t != nil {
		cfg.CanSee = func(ctx *filament.Context) bool { return t.Level(ctx, AreaCosts).Sees() }
		cfg.CanEdit = func(ctx *filament.Context) bool { return t.Level(ctx, AreaCosts).Changes() }
		// whoever works for the partner, whatever else they may use; an owner
		// writes the cost down as paid with their own money
		cfg.CanClaim = func(ctx *filament.Context) bool {
			a := t.access(ctx)
			return !a.owner && !a.failed && (a.member == nil || !a.member.Off)
		}
		if cfg.UserName == nil {
			cfg.UserName = t.nameOf
		}
	}
	s, err := costs.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	s.Screens(p)
	p.Widgets(s.Widget())
	return s
}

// RunCosts writes down the costs that repeat and are due, for every partner,
// and brings their books up to date. made gets a partner's new bills, such as
// to tell it. Call it every hour or so.
func RunCosts(ctx context.Context, m *partners.Manager, c *spending.Costs, made func(p *partners.Partner, bills []*spending.Cost)) error {
	var failed error
	err := eachPartner(ctx, m, func(p *partners.Partner) {
		bills, err := c.Run(ctx, p.TenantID)
		failed = errors.Join(failed, err) // one partner's trouble must not stop the others'
		if len(bills) > 0 && made != nil {
			made(p, bills)
		}
	})
	return errors.Join(err, failed)
}
