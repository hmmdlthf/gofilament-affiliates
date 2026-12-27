package partnerpanels

import (
	"cmp"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/devices"
	"github.com/golaravel/gofilament/pkg/filament"
	things "github.com/hmmdlthf/golaravel/pkg/devices"
)

// addDevices adds the printers, scanners and tills a reseller or distributor
// sells or lends (AgentOptions.Devices), with the warranties that end soon on
// the dashboard. The owner of a device is the partner's org (TenantID).
func addDevices(p *filament.Panel, m *partners.Manager, o AgentOptions) *devices.Screens {
	if o.Devices == nil {
		return nil
	}
	cfg := *o.Devices
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "My sales")
	cfg.Sort = cmp.Or(cfg.Sort, 10) // after quotes and invoices
	cfg.Owner = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	if cfg.Customers == nil {
		cfg.Customers = func(ctx *filament.Context) ([]things.Holder, error) {
			pt, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			return deviceCustomers(ctx, m, o, pt)
		}
	}
	if cfg.Shows == nil {
		cfg.Shows = func(ctx *filament.Context) func(*things.Device) bool {
			care, me := o.care(ctx), ctx.User().GetAuthIdentifier()
			return func(x *things.Device) bool {
				switch {
				case x.Holder == nil:
					return true
				case x.Holder.ID == "": // a typed name: whoever gave it
					return care.All() || x.GivenBy == me
				}
				_, id, _ := strings.Cut(x.Holder.ID, ":")
				return care.Has(id)
			}
		}
	}
	if t := o.Team; t != nil {
		cfg.CanSee = func(ctx *filament.Context) bool { return t.Level(ctx, AreaDevices).Sees() }
		cfg.CanEdit = func(ctx *filament.Context) bool { return t.Level(ctx, AreaDevices).Changes() }
		if cfg.UserName == nil {
			cfg.UserName = t.nameOf
		}
	}
	s, err := devices.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	s.Screens(p)
	p.Widgets(s.Widget())
	return s
}

// deviceCustomers are who can get a device: a reseller's customers or a
// distributor's resellers the signed-in user may see.
func deviceCustomers(ctx *filament.Context, m *partners.Manager, o AgentOptions, p *partners.Partner) ([]things.Holder, error) {
	var out []things.Holder
	if p.Kind == partners.Distributor {
		list, err := o.resellers(ctx, m, p.ID)
		for _, x := range list {
			out = append(out, things.Holder{ID: saleReseller + x.ID, Name: x.Name})
		}
		return out, err
	}
	list, err := saleCustomers(ctx, m, o, p, nil)
	for _, c := range list {
		if strings.HasPrefix(c.ID, saleCustomer) {
			out = append(out, things.Holder{ID: c.ID, Name: cmp.Or(c.Name, c.Email, "A customer without a name")})
		}
	}
	return out, err
}
