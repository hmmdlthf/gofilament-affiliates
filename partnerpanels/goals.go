package partnerpanels

import (
	"cmp"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/goals"
)

// addGoals adds what a partner's employees are asked to sell, and their
// commission (AgentOptions.Goals), with everyone's own goal on the dashboard.
// Who may see salaries sees everyone's.
func addGoals(p *filament.Panel, o AgentOptions) *goals.Screens {
	if o.Goals == nil || o.Team == nil {
		return nil
	}
	cfg, t := *o.Goals, o.Team
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "My team")
	cfg.Sold = cmp.Or(cfg.Sold, "a lead that was won")
	cfg.Owner = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	cfg.CanSee = func(ctx *filament.Context) bool { return t.Private(ctx, AreaSalaries).Sees() }
	cfg.CanEdit = func(ctx *filament.Context) bool { return t.Private(ctx, AreaSalaries).Changes() }
	if cfg.Users == nil {
		cfg.Users = func(ctx *filament.Context) ([]goals.User, error) {
			users, err := t.o.Users(ctx)
			if err != nil {
				return nil, err
			}
			var out []goals.User
			for _, u := range users {
				if u.Active {
					out = append(out, goals.User{ID: u.ID, Name: cmp.Or(u.Name, u.Email)})
				}
			}
			return out, nil
		}
	}
	if s := o.Salaries; cfg.OnPayroll == nil && s != nil {
		cfg.OnPayroll = func(ctx *filament.Context) (map[string]bool, error) {
			people, err := s.Payroll.People(ctx.GoContext(), cfg.Owner(ctx))
			out := map[string]bool{}
			for _, x := range people {
				out[x.UserID] = true
			}
			return out, err
		}
	}
	if cfg.UserName == nil {
		cfg.UserName = t.nameOf
	}
	s, err := goals.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	s.Screens(p)
	p.Widgets(s.Widget())
	return s
}
