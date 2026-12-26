package partnerpanels

import (
	"cmp"
	"context"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/brandstudio"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/brandkit"
)

// StudioResources are the brand studio's screens. Details is nil without
// Config.SaveBusiness, Marketing without Config.Items.
type StudioResources struct {
	Seals   *filament.BaseResource[*brandstudio.SealRow]
	Papers  *filament.BaseResource[*brandstudio.PaperRow]
	Details *filament.BaseResource[*brandstudio.DetailsRow]
	// Marketing is Leaflets & banners (see SellingItems).
	Marketing *filament.BaseResource[*brandstudio.AdvertRow]
	// Files serves the downloads at Config.FilesURL.
	Files *brandstudio.Studio
}

// addStudio adds the brand studio to a partner's panel. The account is the
// partner's org.
func addStudio(p *filament.Panel, m *partners.Manager, o AgentOptions) StudioResources {
	if o.Studio == nil {
		return StudioResources{}
	}
	cfg := *o.Studio
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "Brand studio")
	cfg.Account = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	if cfg.Business == nil {
		cfg.Business = func(ctx context.Context, account string) (brandkit.Business, error) {
			pt, err := m.PartnerByTenant(ctx, account)
			if err != nil {
				return brandkit.Business{}, err
			}
			return StudioBusiness(pt), nil
		}
	}
	cfg.Seals, cfg.Papers = o.studioAccess(AreaSeals, cfg.Seals), o.studioAccess(AreaPapers, cfg.Papers)
	cfg.BusinessDetails = o.studioAccess(AreaPapers, cfg.BusinessDetails)
	cfg.Marketing = o.studioAccess(AreaMarketing, cfg.Marketing)
	s, err := brandstudio.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	r := StudioResources{Seals: s.Seals(), Papers: s.Papers(), Files: s}
	if cfg.Items.Find != nil {
		r.Marketing = s.Marketing()
		p.Resource(r.Marketing)
	}
	p.Resource(r.Seals).Resource(r.Papers)
	if cfg.SaveBusiness != nil {
		r.Details = s.Details()
		p.Resource(r.Details)
	}
	return r
}

// studioAccess is what the owner chose for a member (My team), and the app's
// own rule for everyone else.
func (o AgentOptions) studioAccess(area string, own brandstudio.Access) brandstudio.Access {
	if o.Team == nil {
		return own
	}
	rule := func(own func(*filament.Context) bool, may func(partners.AreaLevel) bool) func(*filament.Context) bool {
		return func(ctx *filament.Context) bool {
			if o.Team.Limited(ctx) {
				return may(o.Team.Level(ctx, area))
			}
			return own == nil || own(ctx)
		}
	}
	return brandstudio.Access{CanView: rule(own.CanView, partners.AreaLevel.Sees), CanManage: rule(own.CanManage, partners.AreaLevel.Changes)}
}

// StudioBusiness is what a partner's record says about its business. The
// logo's file isn't in it: set Logo from the app's storage.
func StudioBusiness(pt *partners.Partner) brandkit.Business {
	b := brandkit.Business{Name: pt.Name, LegalName: pt.Name, TaxNo: pt.TaxID, Address: pt.Address, Phone: pt.Phone, Email: pt.Email, Website: pt.Website}
	if br := pt.Brand; br != nil {
		b.Name, b.Color, b.LogoURL = cmp.Or(br.Name, pt.Name), br.PrimaryColor, br.LogoURL
		b.Phone, b.Email = cmp.Or(br.SupportPhone, b.Phone), cmp.Or(br.SupportEmail, b.Email)
	}
	return b
}
