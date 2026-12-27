package partnerpanels

import (
	"cmp"
	"context"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/payroll"
	"github.com/hmmdlthf/golaravel/pkg/brandkit"
)

// addSalaries adds the salaries of a partner's own employees to its panel
// (AgentOptions.Salaries). The owner of the books and payslips is the
// partner's org.
func addSalaries(p *filament.Panel, m *partners.Manager, o AgentOptions) *payroll.Screens {
	if o.Salaries == nil {
		return nil
	}
	cfg := *o.Salaries
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "My team")
	cfg.Owner = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	cfg.CountsLeave = cfg.CountsLeave || o.Plan != nil && o.Team != nil
	if cfg.Business == nil {
		cfg.Business = func(ctx context.Context, owner string) (brandkit.Business, error) {
			pt, err := m.PartnerByTenant(ctx, owner)
			if err != nil {
				return brandkit.Business{}, err
			}
			return StudioBusiness(pt), nil
		}
	}
	if t := o.Team; t != nil {
		cfg.CanSee = func(ctx *filament.Context) bool { return t.Private(ctx, AreaSalaries).Sees() }
		cfg.CanEdit = func(ctx *filament.Context) bool { return t.Private(ctx, AreaSalaries).Changes() }
		if cfg.Users == nil {
			cfg.Users = func(ctx *filament.Context) ([]payroll.User, error) {
				users, err := t.o.Users(ctx)
				if err != nil {
					return nil, err
				}
				var out []payroll.User
				for _, u := range users {
					if u.Active {
						out = append(out, payroll.User{ID: u.ID, Name: cmp.Or(u.Name, u.Email)})
					}
				}
				return out, nil
			}
		}
	}
	s, err := payroll.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	s.Screens(p)
	return s
}
