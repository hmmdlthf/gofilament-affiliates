package partnerpanels

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/panelthemes"
	"github.com/hmmdlthf/golaravel/pkg/paneltheme"
)

// ThemeOptions let partners choose their panels' look (AgentOptions.Themes).
// The fields mean what they do in panelthemes.Config; the account is the
// partner's org.
type ThemeOptions struct {
	Themes *panelthemes.Themes
	// CanManage decides who may change a theme (nil: everyone in the panel).
	// For an employee the owner limited in My team, the owner's choice counts.
	CanManage func(ctx *filament.Context) bool
	// Write makes a theme with AI (nil: no AI button), CanWrite who sees it.
	Write    func(ctx *filament.Context, account string, b paneltheme.Brief) (paneltheme.Idea, error)
	CanWrite func(ctx *filament.Context) bool
	// Inherited is how the panel looks without a theme of its own.
	Inherited func(ctx *filament.Context) paneltheme.Theme
	// Changed drops cached brands.
	Changed func()

	// Seasons adds the Seasonal looks screen for resellers (their customers)
	// and distributors (their resellers, and those resellers' customers).
	// nil: no screen. Above are the accounts that may decorate an account,
	// nearest first (nil: Manager.AccountsAbove); Now is the time where an
	// account is.
	Seasons *panelthemes.Seasons
	Above   func(ctx context.Context, account string) []string
	Now     func(ctx context.Context, account string) time.Time
}

// ThemeResources are the theme screens. Customers and Seasons are nil for
// agents.
type ThemeResources struct {
	Themes    *filament.BaseResource[*panelthemes.ThemeRow]
	Customers *filament.BaseResource[*panelthemes.CustomerRow]
	Seasons   *filament.BaseResource[*panelthemes.SeasonRow]
}

// addThemes adds the screens to a partner's panel. A reseller's customers
// are the ones attributed to it now; a distributor's are its resellers.
func addThemes(p *filament.Panel, m *partners.Manager, o AgentOptions, kind partners.Kind) ThemeResources {
	t := o.Themes
	if t == nil || t.Themes == nil {
		return ThemeResources{}
	}
	mine := func(ctx *filament.Context) *partners.Partner {
		pt, err := o.PartnerOf(ctx)
		if err != nil || pt.TenantID == "" {
			return nil
		}
		return pt
	}
	// an owner's choice about an employee counts instead of the app's rule
	canManage := func(ctx *filament.Context) bool {
		if o.Team.Limited(ctx) {
			return o.Team.Level(ctx, AreaProgram).Changes()
		}
		return t.CanManage == nil || t.CanManage(ctx)
	}
	cfg := panelthemes.Config{Themes: t.Themes, CanManage: canManage, Write: t.Write, CanWrite: t.CanWrite, Inherited: t.Inherited,
		Changed: t.Changed, Group: cmp.Or(o.NavigationGroup, "My program"),
		Account: func(ctx *filament.Context) string {
			if pt := mine(ctx); pt != nil {
				return pt.TenantID
			}
			return ""
		},
		Brand: func(ctx *filament.Context) paneltheme.Brief {
			pt := mine(ctx)
			if pt == nil {
				return paneltheme.Brief{}
			}
			b := paneltheme.Brief{Business: pt.Name}
			if pt.Brand != nil {
				b.Business, b.Primary, b.Accent = cmp.Or(pt.Brand.Name, pt.Name), pt.Brand.PrimaryColor, pt.Brand.AccentColor
			}
			return b
		},
	}
	switch kind {
	case partners.Reseller:
		cfg.Customers = themeCustomers(m, o, mine)
	case partners.Distributor:
		cfg.Customers = themeResellers(m, o, mine)
	}
	s, err := panelthemes.NewScreens(cfg)
	if err != nil {
		panic(err) // Themes and Account are set above
	}
	r := ThemeResources{Themes: s.Themes()}
	p.Resource(r.Themes)
	if cfg.Customers != nil {
		r.Customers = s.CustomerThemes()
		p.Resource(r.Customers)
	}
	if t.Seasons == nil || cfg.Customers == nil {
		return r
	}
	accounts := cfg.Customers
	if kind == partners.Distributor {
		accounts = seasonAccounts(m, o, mine)
	}
	above := t.Above
	if above == nil {
		above = m.AccountsAbove
	}
	if r.Seasons, err = panelthemes.SeasonScreen(panelthemes.SeasonConfig{Seasons: t.Seasons, Owner: cfg.Account, Accounts: accounts,
		Above: above, Now: t.Now, CanManage: canManage, Group: cfg.Group}); err != nil {
		panic(err) // everything required is set above
	}
	p.Resource(r.Seasons)
	return r
}

// seasonAccounts are a distributor's resellers, each followed by its
// customers.
func seasonAccounts(m *partners.Manager, o AgentOptions, mine func(*filament.Context) *partners.Partner) *panelthemes.Customers {
	resellers := themeResellers(m, o, mine)
	return &panelthemes.Customers{
		One: "Account", Many: "Accounts",
		List: func(ctx *filament.Context, search string, page, perPage int) ([]panelthemes.Customer, int, error) {
			pt := mine(ctx)
			if pt == nil {
				return nil, 0, nil
			}
			list, err := o.resellers(ctx, m, pt.ID)
			if err != nil {
				return nil, 0, pErr(err)
			}
			search = strings.ToLower(strings.TrimSpace(search))
			var out []panelthemes.Customer
			for _, r := range list {
				// a reseller found by name comes with all its customers
				all := strings.Contains(strings.ToLower(r.Name), search)
				if all && r.TenantID != "" {
					out = append(out, panelthemes.Customer{ID: r.TenantID, Name: r.Name})
				}
				customers, _, err := m.Attributions(ctx.GoContext(), partners.AttributionQuery{PartnerID: r.ID, Live: true})
				if err != nil {
					return nil, 0, pErr(err)
				}
				for _, a := range customers {
					if c := themeCustomer(ctx, m, a); all || strings.Contains(strings.ToLower(c.Name), search) {
						c.Name += " (customer of " + r.Name + ")"
						out = append(out, c)
					}
				}
			}
			return pageOf(out, page, perPage), len(out), nil
		},
		Find: func(ctx *filament.Context, id string) (panelthemes.Customer, error) {
			if c, err := resellers.Find(ctx, id); err == nil {
				return c, nil
			}
			pt := mine(ctx)
			if pt == nil {
				return panelthemes.Customer{}, errNoPartner
			}
			a, err := m.AttributionFor(ctx.GoContext(), id)
			if err != nil {
				return panelthemes.Customer{}, panelthemes.ErrNotFound
			}
			r, err := m.Partner(ctx.GoContext(), a.PartnerID)
			if err != nil || r.Kind != partners.Reseller || r.ParentID != pt.ID || !o.care(ctx).Has(r.ID) {
				return panelthemes.Customer{}, panelthemes.ErrNotFound
			}
			return themeCustomer(ctx, m, a), nil
		},
	}
}

// themeCustomer is a customer by its name in billing.
func themeCustomer(ctx *filament.Context, m *partners.Manager, a *partners.Attribution) panelthemes.Customer {
	c := panelthemes.Customer{ID: a.TenantID, Name: cmp.Or(a.CustomerLabel, a.TenantID)}
	if b := m.Billing(); b != nil {
		if bc, err := b.CustomerByTenant(ctx.GoContext(), a.TenantID); err == nil && bc.Name != "" {
			c.Name = bc.Name
		}
	}
	return c
}

func themeCustomers(m *partners.Manager, o AgentOptions, mine func(*filament.Context) *partners.Partner) *panelthemes.Customers {
	return &panelthemes.Customers{
		List: func(ctx *filament.Context, search string, page, perPage int) ([]panelthemes.Customer, int, error) {
			pt := mine(ctx)
			if pt == nil {
				return nil, 0, nil
			}
			list, n, err := o.attributions(ctx, m, partners.AttributionQuery{PartnerID: pt.ID, Live: true, Search: search, Page: page, PerPage: perPage})
			if err != nil {
				return nil, 0, pErr(err)
			}
			out := make([]panelthemes.Customer, 0, len(list))
			for _, a := range list {
				out = append(out, themeCustomer(ctx, m, a))
			}
			return out, n, nil
		},
		Find: func(ctx *filament.Context, id string) (panelthemes.Customer, error) {
			pt := mine(ctx)
			if pt == nil {
				return panelthemes.Customer{}, errNoPartner
			}
			a, err := m.AttributionFor(ctx.GoContext(), id)
			if err != nil || a.PartnerID != pt.ID || !o.care(ctx).Has(a.ID) {
				return panelthemes.Customer{}, panelthemes.ErrNotFound
			}
			return themeCustomer(ctx, m, a), nil
		},
	}
}

func themeResellers(m *partners.Manager, o AgentOptions, mine func(*filament.Context) *partners.Partner) *panelthemes.Customers {
	return &panelthemes.Customers{
		One: "Reseller", Many: "Resellers",
		List: func(ctx *filament.Context, search string, page, perPage int) ([]panelthemes.Customer, int, error) {
			pt := mine(ctx)
			if pt == nil {
				return nil, 0, nil
			}
			list, err := o.resellers(ctx, m, pt.ID)
			if err != nil {
				return nil, 0, pErr(err)
			}
			var out []panelthemes.Customer
			for _, r := range list {
				if r.TenantID != "" && strings.Contains(strings.ToLower(r.Name), strings.ToLower(strings.TrimSpace(search))) {
					out = append(out, panelthemes.Customer{ID: r.TenantID, Name: r.Name})
				}
			}
			return pageOf(out, page, perPage), len(out), nil
		},
		Find: func(ctx *filament.Context, id string) (panelthemes.Customer, error) {
			pt := mine(ctx)
			if pt == nil {
				return panelthemes.Customer{}, errNoPartner
			}
			r, err := m.PartnerByTenant(ctx.GoContext(), id)
			if err != nil || r.ParentID != pt.ID || !o.care(ctx).Has(r.ID) {
				return panelthemes.Customer{}, panelthemes.ErrNotFound
			}
			return panelthemes.Customer{ID: r.TenantID, Name: r.Name}, nil
		},
	}
}
