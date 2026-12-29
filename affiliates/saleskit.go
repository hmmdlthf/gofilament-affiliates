package affiliates

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// AssetKind is what a sales asset is.
type AssetKind string

const (
	// AssetPresentation is a pitch deck an affiliate shows or sends (a
	// GoFilament presentations link, say). Its link carries the affiliate's
	// code.
	AssetPresentation AssetKind = "presentation"
	// AssetLink is a web page: a landing page, a demo, a video. Its link
	// carries the affiliate's code.
	AssetLink AssetKind = "link"
	// AssetFile is a download: a brochure, a price list, a logo pack.
	AssetFile AssetKind = "file"
	// AssetText is words to reuse: an email, a message, a call script.
	// "{link}" in it becomes the affiliate's referral link and "{code}" their
	// code.
	AssetText AssetKind = "text"
)

// AssetKinds are the kinds an asset may have.
var AssetKinds = []AssetKind{AssetPresentation, AssetLink, AssetFile, AssetText}

// Asset is one thing an affiliate uses to sell a product.
type Asset struct {
	Kind  AssetKind `json:"kind"`
	Title string    `json:"title"`
	// URL is the asset's address (presentation, link, file).
	URL string `json:"url,omitempty"`
	// Text is the words of a text asset.
	Text string `json:"text,omitempty"`
	// Note says when to use it ("send after the first call").
	Note string `json:"note,omitempty"`
}

// Product is something affiliates sell, with its sales kit.
type Product struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id,omitempty"`
	Name     string `json:"name"`
	// Summary is a sentence on what it is and who it is for.
	Summary string `json:"summary,omitempty"`
	// Ref is the product or category ref the app uses in sales and
	// commission rules, so the kit and the commission talk about the same
	// thing. Optional.
	Ref string `json:"ref,omitempty"`
	// Sort orders products in the kit (lowest first).
	Sort      int       `json:"sort,omitempty"`
	Assets    []Asset   `json:"assets,omitempty"`
	Archived  bool      `json:"archived,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

const kindProduct = "product"

func (p *Product) ver() *int { return &p.Version }
func (p *Product) doc() Doc {
	return Doc{Kind: kindProduct, ID: p.ID, Tenant: p.TenantID, K1: p.Ref, Search: lower(p.Name, p.Summary, p.Ref), CreatedAt: p.CreatedAt}
}

func cleanAssets(in []Asset) ([]Asset, error) {
	out := make([]Asset, 0, len(in))
	for i, a := range in {
		a.Title, a.URL, a.Text, a.Note = strings.TrimSpace(a.Title), strings.TrimSpace(a.URL), strings.TrimSpace(a.Text), strings.TrimSpace(a.Note)
		if a.Title == "" && a.URL == "" && a.Text == "" {
			continue
		}
		if a.Title == "" {
			return nil, fmt.Errorf("%w: asset %d needs a title", ErrInvalid, i+1)
		}
		switch a.Kind {
		case AssetPresentation, AssetLink, AssetFile:
			u, err := url.Parse(a.URL)
			if a.URL == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return nil, fmt.Errorf("%w: asset %q needs a full http(s) address", ErrInvalid, a.Title)
			}
		case AssetText:
			if a.Text == "" {
				return nil, fmt.Errorf("%w: asset %q needs its text", ErrInvalid, a.Title)
			}
		default:
			return nil, fmt.Errorf("%w: asset %q: kind %q is not presentation, link, file or text", ErrInvalid, a.Title, a.Kind)
		}
		out = append(out, a)
	}
	return out, nil
}

// SaveProduct creates or updates a product and its sales kit.
func (m *Manager) SaveProduct(ctx context.Context, p Product) (*Product, error) {
	ten, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	p.Name, p.Summary, p.Ref = strings.TrimSpace(p.Name), strings.TrimSpace(p.Summary), strings.TrimSpace(p.Ref)
	if p.Name == "" {
		return nil, fmt.Errorf("%w: product name is required", ErrInvalid)
	}
	assets, err := cleanAssets(p.Assets)
	if err != nil {
		return nil, err
	}
	now := m.now()
	if p.ID == "" {
		p.ID, p.TenantID, p.Assets, p.CreatedAt, p.UpdatedAt, p.Archived = newID("prod"), ten, assets, now, now, false
		if err := m.create(ctx, &p); err != nil {
			return nil, err
		}
		return &p, nil
	}
	return change[Product](ctx, m, kindProduct, p.ID, func(cur *Product) error {
		cur.Name, cur.Summary, cur.Ref, cur.Sort, cur.Assets, cur.UpdatedAt = p.Name, p.Summary, p.Ref, p.Sort, assets, now
		return nil
	})
}

// Product returns one product by ID.
func (m *Manager) Product(ctx context.Context, id string) (*Product, error) {
	return get[Product](ctx, m, kindProduct, id)
}

// Products returns the tenant's products that are not archived, by Sort
// then name.
func (m *Manager) Products(ctx context.Context) ([]*Product, error) {
	list, _, err := find[Product](ctx, m, kindProduct, Filter{PerPage: 500})
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, p := range list {
		if !p.Archived {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// DeleteProduct archives a product: it leaves every affiliate's kit.
func (m *Manager) DeleteProduct(ctx context.Context, id string) error {
	_, err := change[Product](ctx, m, kindProduct, id, func(cur *Product) error {
		cur.Archived, cur.UpdatedAt = true, m.now()
		return nil
	})
	return err
}

// KitAsset is an asset made ready for one affiliate.
type KitAsset struct {
	Asset
	// Share is what the affiliate sends: the URL with their code, or the
	// text with their link in it.
	Share string `json:"share"`
	// Auto marks an asset that came from Options.Assets (the app's own
	// list, e.g. every presentation of the product) rather than the screen.
	Auto bool `json:"auto,omitempty"`
}

// KitProduct is a product with its assets ready for one affiliate.
type KitProduct struct {
	Product *Product   `json:"product"`
	Assets  []KitAsset `json:"assets"`
}

// Kit is an affiliate's sales kit.
type Kit struct {
	// Code is the code the links carry ("" when the affiliate has no active
	// code yet: the links then go out without one).
	Code string `json:"code,omitempty"`
	// Link is the affiliate's referral link for Code.
	Link     string       `json:"link,omitempty"`
	Products []KitProduct `json:"products"`
}

// SalesKit returns every product with its assets, made ready for one
// affiliate: presentation and link addresses carry their code (?ref=CODE,
// Options.AssetRefParam), and "{link}" and "{code}" in text assets become
// their referral link and code. Assets the app adds through Options.Assets
// come after the ones saved on the product. code picks which of their active
// codes to use; "" uses the oldest.
func (m *Manager) SalesKit(ctx context.Context, affiliateID, code string) (*Kit, error) {
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	if a.Status != Active {
		return nil, fmt.Errorf("%w: the sales kit is for active affiliates", ErrStatus)
	}
	codes, _, err := m.Codes(ctx, a.ID, 1, 200)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(codes, func(i, j int) bool { return codes[i].CreatedAt.Before(codes[j].CreatedAt) })
	kit := &Kit{}
	want := strings.ToUpper(strings.TrimSpace(code))
	for _, c := range codes {
		if c.Active && (want == "" || c.Code == want) {
			kit.Code = c.Code
			break
		}
	}
	if want != "" && kit.Code == "" {
		return nil, fmt.Errorf("%w: %s is not one of your active codes", ErrNotFound, want)
	}
	if kit.Code != "" {
		kit.Link = m.referralLink(a.TenantID, kit.Code)
	}
	products, err := m.Products(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range products {
		kp := KitProduct{Product: p}
		add := func(as []Asset, auto bool) {
			for _, as := range as {
				kp.Assets = append(kp.Assets, KitAsset{Asset: as, Share: m.share(as, kit), Auto: auto})
			}
		}
		add(p.Assets, false)
		if m.assets != nil {
			extra, err := cleanAssets(m.assets(ctx, p))
			if err != nil {
				m.log.Warn("affiliates: Options.Assets returned an asset that was left out", "product", p.ID, "error", err)
			}
			add(extra, true)
		}
		kit.Products = append(kit.Products, kp)
	}
	return kit, nil
}

func (m *Manager) share(a Asset, kit *Kit) string {
	switch a.Kind {
	case AssetText:
		link := kit.Link
		if link == "" {
			link = m.landing
		}
		return strings.NewReplacer("{link}", link, "{code}", kit.Code).Replace(a.Text)
	case AssetPresentation, AssetLink:
		if kit.Code == "" {
			return a.URL
		}
		u, err := url.Parse(a.URL)
		if err != nil {
			return a.URL
		}
		q := u.Query()
		q.Set(m.assetRef, kit.Code)
		u.RawQuery = q.Encode()
		return u.String()
	}
	return a.URL
}
