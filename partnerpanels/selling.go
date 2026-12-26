package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/brandstudio"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/hmmdlthf/golaravel/pkg/brandkit"
)

// Leaflets, banners and posts partners sell the product with. The app has
// the subjects ("for restaurants", "the Pro plan"), the partner's panel adds
// who sells, at which price and with which link.

// Seller is the partner a leaflet is for.
type Seller struct {
	Partner *partners.Partner
	// Brand is the white-label brand the partner's customers see, its own or
	// its distributor's. nil: the platform's.
	Brand *partners.Brand
	// Offers are the plans it sells, with what new customers pay. A
	// distributor has none.
	Offers []partners.PlanOffer
	// Link is where a customer goes: an agent's referral link, or the site
	// of a reseller or distributor. "" is none, so no QR code.
	Link string
}

// Cheapest is the offer with the lowest price a month, for "From". ok is
// false when nothing is priced by the month.
func (s Seller) Cheapest() (o partners.PlanOffer, ok bool) {
	for _, v := range s.Offers {
		if v.Price.Interval == billing.Monthly && v.Amount > 0 && (!ok || v.Price.Currency == o.Price.Currency && v.Amount < o.Amount) {
			o, ok = v, true
		}
	}
	return o, ok
}

// Subject is something a partner can advertise.
type Subject struct {
	// ID is kept with the designs, so it must stay the same.
	ID string
	// Name is the usual headline, Text the sentence under it.
	Name, Text string
	// Price as it should be read, such as "From Rs. 2,900 a month". Optional.
	Price string
	// Terms are always printed. Optional.
	Terms string
	// Description tells an AI what to picture.
	Description string
	// Resellers says that it is for companies that may become resellers, not
	// for customers.
	Resellers bool
	// Photo is read when a design is drawn.
	Photo func(ctx context.Context) []byte
}

// SellingOptions are what SellingItems needs.
type SellingOptions struct {
	// Subjects are what the seller can advertise, in the order of the
	// picker (required).
	Subjects func(ctx context.Context, s Seller) ([]Subject, error)
	// Website is a reseller's or distributor's own site, for the QR code
	// (Partner.Website when nil).
	Website func(ctx context.Context, p *partners.Partner) string
	// Word is what the form calls a subject ("What you sell" when empty).
	Word string
}

// SellingItems are the items of the brand studio's Leaflets & banners in the
// partner panels: set them as AgentOptions.Studio.Items. A partner who is
// suspended or terminated has none, so its designs say so.
func SellingItems(m *partners.Manager, o SellingOptions) brandstudio.Items {
	seller := func(ctx context.Context, account string) (Seller, error) {
		s, err := o.Seller(ctx, m, account)
		if errors.Is(err, partners.ErrNotFound) {
			err = brandstudio.ErrNoItem
		}
		return s, err
	}
	find := func(ctx context.Context, account, id string) (Subject, Seller, error) {
		s, err := seller(ctx, account)
		if err != nil {
			return Subject{}, s, err
		}
		all, err := o.Subjects(ctx, s)
		if err != nil {
			return Subject{}, s, err
		}
		for _, v := range all {
			if v.ID == id {
				return v, s, nil
			}
		}
		return Subject{}, s, brandstudio.ErrNoItem
	}
	return brandstudio.Items{
		Word: cmp.Or(o.Word, "What you sell"), Texts: true,
		Find: func(ctx context.Context, account, id string) (brandkit.Item, error) {
			v, s, err := find(ctx, account, id)
			if err != nil {
				return brandkit.Item{}, err
			}
			it := brandkit.Item{Name: v.Name, Text: v.Text, Price: v.Price, Terms: v.Terms, Description: v.Description, Link: s.Link}
			if v.Photo != nil {
				it.Photo = v.Photo(ctx)
			}
			return it, nil
		},
		Search: func(ctx context.Context, account, query string, limit int) []forms.Option {
			s, err := seller(ctx, account)
			if err != nil {
				return nil
			}
			all, err := o.Subjects(ctx, s)
			if err != nil {
				return nil
			}
			var out []forms.Option
			for _, v := range all {
				if len(out) < limit && strings.Contains(strings.ToLower(v.Name), strings.ToLower(strings.TrimSpace(query))) {
					out = append(out, forms.Option{Value: v.ID, Label: v.Name})
				}
			}
			return out
		},
		Label: func(ctx context.Context, account, id string) string {
			v, _, _ := find(ctx, account, id)
			return v.Name
		},
	}
}

// Seller is the partner whose org account is, as it sells today.
// partners.ErrNotFound when it is no partner, or no longer one: what it
// sells with should say so, or be gone.
func (o SellingOptions) Seller(ctx context.Context, m *partners.Manager, account string) (Seller, error) {
	p, err := m.PartnerByTenant(ctx, account)
	if err != nil {
		return Seller{}, err
	}
	return o.sellerOf(ctx, m, p)
}

func (o SellingOptions) sellerOf(ctx context.Context, m *partners.Manager, p *partners.Partner) (s Seller, err error) {
	if !p.Status.Live() {
		return s, partners.ErrNotFound
	}
	s.Partner = p
	_, s.Brand = m.BrandForPartnerTenant(ctx, p.TenantID)
	if s.Offers, err = m.PlanOffers(ctx, p); err != nil {
		return Seller{}, err
	}
	s.Link, err = o.link(ctx, m, p)
	return s, err
}

// link is where a partner's leaflet leads. A reseller's never goes to the
// platform's own site, which would take the customer away from it.
func (o SellingOptions) link(ctx context.Context, m *partners.Manager, p *partners.Partner) (string, error) {
	if p.Kind != partners.Agent {
		site := p.Website
		if o.Website != nil {
			site = o.Website(ctx, p)
		}
		if site = strings.TrimSpace(site); site != "" && !strings.Contains(site, "://") {
			site = "https://" + site
		}
		return site, nil
	}
	codes, err := m.Codes(ctx, p.ID)
	if err != nil {
		return "", err
	}
	var first *partners.Code // the oldest, so that a new one doesn't change the prints
	for _, c := range codes {
		if c.Active && (first == nil || c.CreatedAt.Before(first.CreatedAt)) {
			first = c
		}
	}
	if first == nil {
		return "", nil
	}
	return m.ReferralLink(first.ID), nil
}
