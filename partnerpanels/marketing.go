package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/campaigns"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	links "github.com/hmmdlthf/golaravel/pkg/campaigns"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Marketing: a page of the partner's own where businesses leave their
// details, and campaigns with a link each to it. The app serves the page
// (Marketing.Visit says what is on it), and who writes there becomes a lead.

const (
	// CampaignsSlug is the slug of the Campaigns screen, MyPageSlug of My
	// page.
	CampaignsSlug = campaigns.Slug
	MyPageSlug    = campaigns.SlugPage
)

// MarketingOptions are what NewMarketing needs.
type MarketingOptions struct {
	// Campaigns keeps the campaigns and pages by the partner's org
	// (TenantID), and Leads who wrote there (both required).
	Campaigns *links.Campaigns
	Leads     *talks.Leads
	// Address is a partner's page without a campaign, such as
	// "https://partner.example.com/start" (required). A campaign's page is
	// at /<code> under it.
	Address func(ctx context.Context, p *partners.Partner) (string, error)
	// Selling has the Subjects a page can be about (required): the leaflets'.
	Selling SellingOptions
	// Hint says over the page's settings what is on the page.
	Hint string
	// Pages adds looks to choose from, photos, and pages partners make with
	// an AI of their own. nil: the page has one look.
	Pages *PageOptions
}

// Marketing is the partners' campaigns and pages (AgentOptions.Marketing).
type Marketing struct {
	m *partners.Manager
	o MarketingOptions
}

// NewMarketing checks the options.
func NewMarketing(m *partners.Manager, o MarketingOptions) (*Marketing, error) {
	if o.Campaigns == nil || o.Leads == nil || o.Address == nil || o.Selling.Subjects == nil {
		return nil, errors.New("partnerpanels: MarketingOptions needs Campaigns, Leads, Address and Selling.Subjects")
	}
	if o.Pages != nil && (o.Pages.Brief == nil || o.Pages.Look == nil) {
		return nil, errors.New("partnerpanels: PageOptions needs Brief and Look")
	}
	return &Marketing{m, o}, nil
}

// Visit is a partner's page as one link shows it.
type Visit struct {
	Seller Seller
	// Subject is what the page is about.
	Subject Subject
	// Page is what the partner decided about it.
	Page links.Page
	// Campaign is whose link it is; nil: the page's own.
	Campaign *links.Campaign
	// Usual says that it is about what the page is always about, so the
	// partner's own words, and its own page, are meant for it.
	Usual bool
	// Own is the HTML of the partner's own page to show ("": the ready-made
	// one). Show it only if landing.Check still takes it.
	Own string
	// Address is the page's full address, and Start where to sign up: an
	// agent's referral link, the campaign's own when it has one. Resellers
	// and distributors have none, because they set customers up themselves.
	Address, Start string
}

// ID is what the visit counts for.
func (v *Visit) ID() string {
	if v.Campaign != nil {
		return v.Campaign.ID
	}
	return links.PageID
}

// Visit is the page of the partner whose org it is, for the link that ends
// in code ("": the page's own). partners.ErrNotFound: there is no such page,
// it is switched off, or the partner is no longer one.
func (k *Marketing) Visit(ctx context.Context, org, code string) (*Visit, error) {
	page, err := k.o.Campaigns.Page(ctx, org)
	if err != nil {
		return nil, err
	}
	if !page.On {
		return nil, partners.ErrNotFound
	}
	v, err := k.visit(ctx, org, code, page)
	if err == nil && v.Usual && k.o.Pages != nil {
		v.Own, err = k.o.Campaigns.Shown(ctx, org, page)
	}
	return v, err
}

func (k *Marketing) visit(ctx context.Context, org, code string, page links.Page) (*Visit, error) {
	var err error
	v := &Visit{Page: page}
	if code != "" {
		v.Campaign, err = k.o.Campaigns.ByCode(ctx, org, code)
		if errors.Is(err, links.ErrNotFound) {
			return nil, partners.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
	}
	if v.Seller, err = k.o.Selling.Seller(ctx, k.m, org); err != nil {
		return nil, err
	}
	all, err := k.o.Selling.Subjects(ctx, v.Seller)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, partners.ErrNotFound
	}
	pick := func(topic string) { // if it is still sold
		if i := slices.IndexFunc(all, func(s Subject) bool { return s.ID == topic }); i >= 0 {
			v.Subject = all[i]
		}
	}
	v.Subject = all[0]
	pick(page.Topic)
	usual := v.Subject.ID
	if v.Campaign != nil {
		pick(v.Campaign.Topic)
	}
	v.Usual = v.Subject.ID == usual
	if v.Address, err = k.o.Address(ctx, v.Seller.Partner); err != nil {
		return nil, err
	}
	if v.Campaign != nil {
		v.Address += "/" + v.Campaign.Code
	}
	if v.Seller.Partner.Kind == partners.Agent {
		v.Start = v.Seller.Link
		if v.Campaign != nil && v.Campaign.Ref != "" {
			if c, err := k.m.Code(ctx, v.Campaign.Ref); err == nil && c.Active {
				v.Start = k.m.ReferralLink(c.ID)
			}
		}
	}
	return v, nil
}

// Opened counts a visit. Leave out programs (visits.IsBot) and the partner's
// own looks (?look=1).
func (k *Marketing) Opened(ctx context.Context, v *Visit) error {
	return k.o.Campaigns.Count(ctx, v.Seller.Partner.TenantID, v.ID(), links.Opened)
}

// Wrote puts who left their details on the partner's list of leads, or adds a
// note to the lead they are already. text is what they wrote.
func (k *Marketing) Wrote(ctx context.Context, v *Visit, l talks.Lead, text string) (lead *talks.Lead, isNew bool, err error) {
	l.Campaign, l.Source = v.ID(), "My page"
	if v.Campaign != nil {
		l.Source = v.Campaign.Name
	}
	if v.Subject.Resellers {
		l.Kind = LeadKindReseller
	}
	return k.o.Leads.Arrive(ctx, v.Seller.Partner.TenantID, l, text)
}

// results are the leads and customers of a partner by campaign. A customer
// counts once: by the lead that was won, or by the referral code of the
// campaign's link.
func (k *Marketing) results(ctx context.Context, p *partners.Partner) (map[string]campaigns.Result, error) {
	list, err := k.o.Leads.List(ctx, p.TenantID)
	if err != nil {
		return nil, err
	}
	out := map[string]campaigns.Result{}
	bought := map[string]bool{} // workspaces that count already
	for _, l := range list {
		if l.Campaign == "" {
			continue
		}
		r := out[l.Campaign]
		r.Leads++
		if l.Stage == talks.StageWon {
			r.Customers++
			bought[l.CustomerID] = true
		}
		out[l.Campaign] = r
	}
	if p.Kind != partners.Agent {
		return out, nil
	}
	all, err := k.o.Campaigns.List(ctx, p.TenantID)
	if err != nil {
		return nil, err
	}
	byRef := map[string]string{}
	for _, c := range all {
		if c.Ref != "" {
			byRef[c.Ref] = c.ID
		}
	}
	if len(byRef) == 0 {
		return out, nil
	}
	customers, _, err := k.m.Attributions(ctx, partners.AttributionQuery{PartnerID: p.ID})
	if err != nil {
		return nil, err
	}
	for _, a := range customers {
		if id := byRef[a.Code]; id != "" && !bought[a.TenantID] {
			bought[a.TenantID] = true
			r := out[id]
			r.Customers++
			out[id] = r
		}
	}
	return out, nil
}

// marketingScreens configures a partner's campaigns and page (nil without
// AgentOptions.Marketing).
func marketingScreens(m *partners.Manager, o AgentOptions) *campaigns.Screens {
	k := o.Marketing
	if k == nil {
		return nil
	}
	cfg := campaigns.Config{Campaigns: k.o.Campaigns, Hint: k.o.Hint, Group: cmp.Or(o.NavigationGroup, "Marketing"),
		Currency: func(*filament.Context) string { return payment.Pick(o.Currency, "USD") },
		Owner: func(ctx *filament.Context) string {
			p, err := o.PartnerOf(ctx)
			if err != nil || !p.Status.Live() {
				return ""
			}
			return p.TenantID
		},
		Link: func(ctx *filament.Context, code string) (string, error) {
			p, err := o.PartnerOf(ctx)
			if err != nil {
				return "", err
			}
			base, err := k.o.Address(ctx.GoContext(), p)
			if code != "" {
				base += "/" + code
			}
			return base, err
		},
		Topics: func(ctx *filament.Context) ([]campaigns.Topic, error) {
			p, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			s, err := k.o.Selling.sellerOf(ctx.GoContext(), m, p)
			if err != nil {
				return nil, err
			}
			all, err := k.o.Selling.Subjects(ctx.GoContext(), s)
			out := make([]campaigns.Topic, len(all))
			for i, v := range all {
				out[i] = campaigns.Topic{ID: v.ID, Name: v.Name}
			}
			return out, err
		},
		Results: func(ctx *filament.Context) (map[string]campaigns.Result, error) {
			p, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			return k.results(ctx.GoContext(), p)
		},
	}
	if k.o.Pages != nil {
		k.pages(&cfg, o)
	}
	if m.Enabled(partners.Agent) {
		// who signs up right away, without leaving their details, counts too
		cfg.OnNew = func(ctx *filament.Context, c *links.Campaign) error {
			p, err := o.PartnerOf(ctx)
			if err != nil || p.Kind != partners.Agent {
				return err
			}
			code, err := m.CreateCode(ctx.GoContext(), p.ID, "", "Campaign: "+c.Name)
			if err != nil {
				return err
			}
			c.Ref = code.ID
			return nil
		}
	}
	if t := o.Team; t != nil {
		cfg.CanSee = func(ctx *filament.Context) bool { return t.Level(ctx, AreaMarketing).Sees() }
		cfg.CanEdit = func(ctx *filament.Context) bool { return t.Level(ctx, AreaMarketing).Changes() }
	}
	s, err := campaigns.New(cfg)
	if err != nil {
		panic(err) // NewMarketing checked them
	}
	return s
}

func addMarketing(p *filament.Panel, m *partners.Manager, o AgentOptions) *campaigns.Screens {
	s := marketingScreens(m, o)
	if s != nil {
		s.Screens(p)
	}
	return s
}

// marketingTools are the partner's campaigns for AI apps.
func marketingTools(m *partners.Manager, o AgentOptions, to ToolOptions, group string, kind partners.Kind, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	s := marketingScreens(m, o)
	if s == nil {
		return nil
	}
	mine := func(ctx context.Context) *mcp.Result {
		p, err := partnerFor(ctx, o)
		if err == nil && p.Kind == kind {
			return nil
		}
		r := mcp.Error(errNoPartner.Error())
		return &r
	}
	item := func(r *campaigns.Row) map[string]any {
		it := map[string]any{"id": r.ID, "name": r.Name, "where": r.Where, "page_about": r.About, "link": r.Link, "state": r.State, "since": r.Started,
			"opened": r.Opened, "left_their_details": r.Leads, "customers": r.Customers}
		if r.Spent != "" {
			it["cost"], it["cost_of_a_lead"] = r.Spent, r.Each
		}
		return it
	}
	return append(ownPageTools(s, o, to, group, allow, mine), []mcp.Tool{{
		Name: "campaigns_list", Title: "List your campaigns", Group: group, Ability: to.ability(CampaignsSlug + ".viewAny"), Allow: allow, Annotations: readOnlyTool,
		Description: "Your posts, ads and leaflets, each with its own link to your page: how often it was opened, how many left their details and how many became customers. " +
			"Returns {items, next_cursor, total}. Changes nothing.",
		Input: pagingProps(map[string]mcp.Schema{}),
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad == nil {
				bad = mine(ctx)
			}
			if bad != nil {
				return *bad, nil
			}
			list, err := s.List(toolCtx(ctx))
			if err != nil {
				return mcp.Result{}, err
			}
			var items []map[string]any
			for _, r := range pageOf(list, page, limit) {
				items = append(items, item(r))
			}
			return listResult(items, page, limit, len(list)), nil
		},
	}, {
		Name: "campaigns_add", Title: "Make a link for a campaign", Group: group, Ability: to.change(CampaignsSlug + ".create"), Allow: allow, Annotations: changeTool,
		Description: "Makes a link of its own for a post, ad or leaflet, to your page. The page is switched on with it. It posts and sends nothing.",
		Input: mcp.Object(map[string]mcp.Schema{
			"name":  mcp.String("A name, e.g. Christmas post"),
			"where": mcp.String("Where it is shown: " + strings.Join(campaigns.Places, ", ")),
			"about": mcp.String("What the page is about, as it is called on the screen, e.g. for restaurants. Leave it out for the usual page"),
			"cost":  mcp.String("What it costs, e.g. 5000.00, in the partner's currency"),
		}, "name", "where"),
		Summary: func(a mcp.Args) string { return "Make a link for the campaign " + a.String("name") },
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			if bad := mine(ctx); bad != nil {
				return *bad, nil
			}
			fc := toolCtx(ctx)
			where := a.String("where")
			if !slices.Contains(campaigns.Places, where) {
				return mcp.Error("where is one of " + strings.Join(campaigns.Places, ", ")), nil
			}
			topic, names, err := topicOf(fc, s, a.String("about"))
			if err != nil {
				return mcp.Result{}, err
			}
			if names != "" {
				return mcp.Error("about is one of " + names), nil
			}
			r, err := s.Save(fc, "", a.String("name"), where, topic, a.String("cost"))
			var v *forms.ValidationError
			switch {
			case errors.As(err, &v):
				for _, msg := range v.Errors {
					return mcp.Error("Nothing was saved: " + msg), nil
				}
			case errors.Is(err, filament.ErrForbidden):
				return mcp.Error("You may not make campaigns."), nil
			}
			if err != nil {
				return mcp.Result{}, err
			}
			return mcp.JSON(item(r)), nil
		},
	}}...)
}
