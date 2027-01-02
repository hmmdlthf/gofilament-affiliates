package panels

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/golaravel/gofilament/pkg/campaigns"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/golaravel/gofilament/pkg/planner"
	"github.com/golaravel/gofilament/pkg/saleskit"
	"github.com/golaravel/gofilament/pkg/training"
	links "github.com/hmmdlthf/golaravel/pkg/campaigns"
	"github.com/hmmdlthf/golaravel/pkg/landing"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	days "github.com/hmmdlthf/golaravel/pkg/planner"
	texts "github.com/hmmdlthf/golaravel/pkg/saleskit"
	lessons "github.com/hmmdlthf/golaravel/pkg/training"
)

// The toolkit: what affiliates work with besides their codes and earnings.
// The engines are golaravel's and the screens gofilament's, the same ones a
// partner has (partnerpanels). Everything an affiliate writes is kept by
// Owner, and the business chooses which tools there are (affiliates.Tools).

// Slugs of an affiliate's screens.
const (
	MyKitSlug      = "my-sales-kit"
	MyLeadsSlug    = leads.Slug
	MyMessagesSlug = leads.MessagesSlug
	MyPlanSlug     = planner.SlugPlan
	MyTrainingSlug = training.Slug
	MyPageSlug     = campaigns.SlugPage
	MyLinksSlug    = campaigns.Slug
	MyNewsSlug     = "my-news"
	MyRewardsSlug  = "my-rewards"
)

// ShopTopic is what an affiliate's page is about when it isn't a product.
const ShopTopic = "shop"

// ToolkitOptions are the engines. Each is optional, and without it that tool
// isn't there.
type ToolkitOptions struct {
	// Leads are the affiliates' own lists of who may buy. CountryCode ("94")
	// is for phone numbers written without one.
	Leads       *talks.Leads
	CountryCode string
	// Messages lets affiliates write one email to many leads, when the
	// business wants that too. HandURL is leads.MessagesConfig.HandURL with
	// the affiliate's Owner, and PerDay how many emails one affiliate sends in
	// a day (default 30).
	Messages bool
	HandURL  func(ctx context.Context, owner, message, lead string) string
	PerDay   int
	// Plan is the day plan. Give it days.LeadFollowUps(Leads) as a source.
	Plan *days.Planner
	// Kit keeps the messages affiliates write themselves. Ready are messages
	// of the app, in Languages besides the usual one; {link}, {code}, {name}
	// and Values are filled in.
	Kit          *texts.Kit
	Ready        func(ctx context.Context, a *affiliates.Affiliate) []saleskit.Item
	Values       func(ctx context.Context, a *affiliates.Affiliate) map[string]string
	Placeholders []saleskit.Placeholder
	Languages    []string
	// Training keeps who finished which of Lessons, and of the lessons the
	// business writes.
	Training *lessons.Training
	Lessons  []lessons.Lesson
	// Campaigns keeps the affiliates' own pages and the links to them. The
	// app serves the pages (Toolkit.Visit) at PagePath (default "/a/") on the
	// business's address: the affiliate's code, and "/" and a campaign's code.
	Campaigns *links.Campaigns
	PagePath  string
	// PageHint says over the page's settings what is on it. Themes and
	// PageLanguages can be chosen. nil: they aren't asked.
	PageHint      string
	Themes        func(ctx *filament.Context) []landing.Theme
	ThemePicture  func(ctx *filament.Context, id string) string
	PageLanguages []forms.Option

	// Runs decides whether a tenant's affiliates get reminders, summaries and
	// messages now, and have a page. nil: all of them.
	Runs func(ctx context.Context, tenantID string) bool
	// Location is where a day and a week start (nil: UTC).
	Location func(ctx context.Context, tenantID string) *time.Location
}

// Toolkit is the tools of one app. Give it to Portal, and to Admin for the
// screens of the business (Options.Toolkit).
type Toolkit struct {
	m *affiliates.Manager
	o ToolkitOptions
}

// NewToolkit checks the options.
func NewToolkit(m *affiliates.Manager, o ToolkitOptions) (*Toolkit, error) {
	if m == nil {
		return nil, errors.New("panels: a toolkit needs the affiliates")
	}
	if o.Leads == nil && (o.Campaigns != nil || o.Messages) {
		return nil, errors.New("panels: Campaigns and Messages need Leads")
	}
	if err := lessons.Validate(o.Lessons); err != nil {
		return nil, err
	}
	if o.PagePath = cmp.Or(o.PagePath, "/a/"); !strings.HasPrefix(o.PagePath, "/") || !strings.HasSuffix(o.PagePath, "/") {
		return nil, errors.New("panels: PagePath starts and ends with /")
	}
	if o.PerDay <= 0 {
		o.PerDay = 30
	}
	return &Toolkit{m, o}, nil
}

// Owner is whose leads, messages, plan, pages and lessons an affiliate's are,
// in the engines of ToolkitOptions.
func Owner(a *affiliates.Affiliate) string { return a.TenantID + ":" + a.ID }

// SplitOwner is the tenant and the affiliate of an Owner.
func SplitOwner(owner string) (tenantID, affiliateID string) {
	tenantID, affiliateID, _ = strings.Cut(owner, ":")
	return
}

func (k *Toolkit) location(ctx context.Context, tenantID string) *time.Location {
	if k != nil && k.o.Location != nil {
		if l := k.o.Location(ctx, tenantID); l != nil {
			return l
		}
	}
	return time.UTC
}

const ctxToolUser = "affiliates.tools"

type toolUser struct {
	a     *affiliates.Affiliate
	tools affiliates.Tools
}

// kitOf is one panel's use of the toolkit.
type kitOf struct {
	*Toolkit
	m *affiliates.Manager
	o PortalOptions
}

// user is the signed-in affiliate and what the business lets them use, read
// once per request. nil: nobody active.
func (k kitOf) user(ctx *filament.Context) *toolUser {
	if ctx == nil {
		return nil
	}
	if v, ok := ctx.Get(ctxToolUser); ok {
		u, _ := v.(*toolUser)
		return u
	}
	var u *toolUser
	if a, err := me(ctx, k.m, k.o.Options, true); err == nil {
		if t, err := k.m.Tools(k.o.scoped(ctx)); err == nil {
			u = &toolUser{a, t}
		}
	}
	ctx.Set(ctxToolUser, u)
	return u
}

// owner is the signed-in affiliate's Owner while the business has the tool
// on, "" otherwise, which hides its screens.
func (k kitOf) owner(on func(t affiliates.Tools) bool) func(ctx *filament.Context) string {
	return func(ctx *filament.Context) string {
		if u := k.user(ctx); u != nil && on(u.tools) {
			return Owner(u.a)
		}
		return ""
	}
}

func (k kitOf) group() string { return k.o.NavigationGroup }

func (k kitOf) currency(ctx *filament.Context) string {
	if p, err := k.m.Program(k.o.scoped(ctx)); err == nil {
		return p.Currency
	}
	return ""
}

func (k kitOf) userName(ctx *filament.Context) string {
	if u := k.user(ctx); u != nil {
		return u.a.Name
	}
	return ""
}

// made panics when the app left out something a screen needs.
func made[T any](s T, err error) T {
	if err != nil {
		panic(err)
	}
	return s
}

func usesLeads(t affiliates.Tools) bool { return t.Leads }

// ---- leads -----------------------------------------------------------------------

func (k kitOf) leadScreens() *leads.Screens {
	if k.Toolkit == nil || k.Toolkit.o.Leads == nil {
		return nil
	}
	x := k.Toolkit.o
	c := leads.Config{Leads: x.Leads, Owner: k.owner(usesLeads), UserName: k.userName, Currency: k.currency, CountryCode: x.CountryCode, Group: k.group(), Sort: 10,
		Message: func(_ context.Context, l *talks.Lead) string { return "Hello " + cmp.Or(l.Contact, l.Name) + ", " }}
	if x.Messages {
		c.Messages = &leads.MessagesConfig{HandURL: x.HandURL, Sort: 11,
			CanSee: func(ctx *filament.Context) bool { u := k.user(ctx); return u != nil && u.tools.Messages },
			Help:   fmt.Sprintf("Write only to people you have spoken with, or who wrote to you. At most %d emails go out in a day, the rest the day after.", x.PerDay),
			Ready: func(ctx *filament.Context) ([]leads.Text, error) {
				list, err := k.salesKit().List(ctx)
				var out []leads.Text
				for _, r := range list {
					if r.Kind == saleskit.KindMessage {
						out = append(out, leads.Text{Title: r.Name(), Text: r.Share})
					}
				}
				return out, err
			}}
	}
	return made(leads.New(c))
}

// ---- day plan --------------------------------------------------------------------

func (k kitOf) planScreens() *planner.Screens {
	if k.Toolkit == nil || k.Toolkit.o.Plan == nil {
		return nil
	}
	x := k.Toolkit.o
	c := planner.Config{Planner: x.Plan, Owner: k.owner(func(t affiliates.Tools) bool { return t.Plan }), UserName: k.userName, CountryCode: x.CountryCode, Group: k.group(), Sort: 12,
		SeesAll: func(*filament.Context) bool { return true }, // it is all their own
		Shows: func(ctx *filament.Context) func(days.Item) bool {
			u := k.user(ctx)
			return func(it days.Item) bool {
				return u != nil && u.tools.Leads || !strings.HasPrefix(it.Key, planner.LeadKey+":")
			}
		}}
	if x.Leads != nil {
		c.Others = map[string]planner.Other{planner.LeadKey: planner.Leads(x.Leads, k.owner(usesLeads), k.userName, nil)}
		c.Customers = func(ctx *filament.Context) ([]planner.Customer, error) {
			owner := k.owner(usesLeads)(ctx)
			if owner == "" {
				return nil, nil
			}
			list, err := x.Leads.List(ctx.GoContext(), owner)
			var out []planner.Customer
			for _, l := range list {
				if l.Open() {
					out = append(out, planner.Customer{Key: planner.LeadKey + ":" + l.ID, Name: l.Name, Phone: l.Phone, Place: l.Place})
				}
			}
			return out, err
		}
	}
	return made(planner.New(c))
}

// ---- sales kit -------------------------------------------------------------------

// salesKit is what the business gives its affiliates to sell each product
// with, the app's ready messages and the affiliate's own.
func (k kitOf) salesKit() *saleskit.Screens {
	c := saleskit.Config{Slug: MyKitSlug, Group: k.group(), Sort: 1,
		Owner: k.owner(func(affiliates.Tools) bool { return true }),
		Ready: func(ctx *filament.Context) ([]saleskit.Item, error) {
			u := k.user(ctx)
			if u == nil {
				return nil, nil
			}
			kit, err := k.m.SalesKit(k.o.scoped(ctx), u.a.ID, "")
			if err != nil {
				return nil, pErr(err)
			}
			var out []saleskit.Item
			for _, p := range kit.Products {
				for i, a := range p.Assets {
					it := saleskit.Item{ID: fmt.Sprintf("%s-%d", p.Product.ID, i), Kind: assetKindLabels[string(a.Kind)], Title: p.Product.Name + ": " + a.Title,
						Note: a.Note, Link: a.Share}
					if a.Kind == affiliates.AssetText {
						it.Kind, it.Text, it.Link = saleskit.KindMessage, a.Share, ""
					}
					out = append(out, it)
				}
			}
			if k.Toolkit != nil && k.Toolkit.o.Ready != nil {
				out = append(out, k.Toolkit.o.Ready(k.o.scoped(ctx), u.a)...)
			}
			return out, nil
		},
		Values: func(ctx *filament.Context) (map[string]string, error) {
			v := map[string]string{"link": "", "code": "", "name": ""}
			u := k.user(ctx)
			if u == nil {
				return v, nil
			}
			v["name"] = u.a.Name
			if c := k.m.MainCode(k.o.scoped(ctx), u.a.ID); c != nil {
				v["link"], v["code"] = k.m.CodeLink(c), c.Code
			}
			if k.Toolkit != nil && k.Toolkit.o.Values != nil {
				maps.Copy(v, k.Toolkit.o.Values(k.o.scoped(ctx), u.a))
			}
			return v, nil
		},
		Placeholders: []saleskit.Placeholder{{Name: "link", Means: "your own link"}, {Name: "code", Means: "your code"}, {Name: "name", Means: "your name"}}}
	if k.Toolkit != nil {
		c.Kit, c.Languages = k.Toolkit.o.Kit, k.Toolkit.o.Languages
		c.Placeholders = append(c.Placeholders, k.Toolkit.o.Placeholders...)
	}
	return made(saleskit.New(c))
}

// ---- training --------------------------------------------------------------------

// lessonsOf are the lessons a business wrote, as the training shows them.
func (k *Toolkit) lessonsOf(ctx context.Context) ([]lessons.Lesson, error) {
	list, err := k.m.Lessons(ctx)
	var out []lessons.Lesson
	for _, l := range list {
		if l.Off {
			continue
		}
		text := l.Text
		if l.Link != "" {
			text += "\n\n" + l.Link
		}
		out = append(out, lessons.Lesson{ID: "own-" + strings.ReplaceAll(l.ID, "_", "-"), Title: l.Title, About: l.About, Minutes: l.Minutes,
			Parts: []lessons.Part{{Title: l.Title, Text: text}}})
	}
	return out, err
}

func (k kitOf) trainingScreens() *training.Screens {
	if k.Toolkit == nil || k.Toolkit.o.Training == nil {
		return nil
	}
	x := k.Toolkit.o
	return made(training.New(training.Config{Training: x.Training, Lessons: x.Lessons, Group: k.group(), Sort: 15,
		Owner: k.owner(func(t affiliates.Tools) bool { return t.Training }),
		More:  func(ctx *filament.Context) ([]lessons.Lesson, error) { return k.lessonsOf(k.o.scoped(ctx)) },
		Values: func(ctx *filament.Context) map[string]string {
			u := k.user(ctx)
			if u == nil {
				return nil
			}
			v := map[string]string{"name": u.a.Name}
			if x.Values != nil {
				maps.Copy(v, x.Values(k.o.scoped(ctx), u.a))
			}
			return v
		}}))
}

// ---- own page and campaigns ------------------------------------------------------

func hasPage(t affiliates.Tools) bool { return t.Page }

func (k kitOf) pageScreens() *campaigns.Screens {
	if k.Toolkit == nil || k.Toolkit.o.Campaigns == nil {
		return nil
	}
	x := k.Toolkit.o
	allowed := func(ctx *filament.Context) bool { u := k.user(ctx); return u != nil && !u.a.NoPage }
	return made(campaigns.New(campaigns.Config{Campaigns: x.Campaigns, Owner: k.owner(hasPage), CanSee: allowed, Currency: k.currency,
		Hint: x.PageHint, Themes: x.Themes, ThemePicture: x.ThemePicture, Languages: x.PageLanguages, Group: k.group(), Sort: 13,
		Link: func(ctx *filament.Context, code string) (string, error) {
			u := k.user(ctx)
			if u == nil {
				return "", errNotAffiliate
			}
			return k.PageURL(k.o.scoped(ctx), u.a, code), nil
		},
		Topics: func(ctx *filament.Context) ([]campaigns.Topic, error) {
			c := k.o.scoped(ctx)
			list, err := k.m.Products(c)
			out := []campaigns.Topic{{ID: ShopTopic, Name: "Everything we sell"}}
			for _, p := range list {
				out = append(out, campaigns.Topic{ID: p.ID, Name: p.Name})
			}
			return out, err
		},
		Results: func(ctx *filament.Context) (map[string]campaigns.Result, error) {
			u := k.user(ctx)
			if u == nil {
				return nil, errNotAffiliate
			}
			return k.pageResults(k.o.scoped(ctx), u.a)
		},
		// who buys right away, without leaving their details, counts too
		OnNew: func(ctx *filament.Context, c *links.Campaign) error {
			u := k.user(ctx)
			if u == nil {
				return errNotAffiliate
			}
			code, err := k.m.CreateCode(k.o.scoped(ctx), u.a.ID, "", campaignLabel+c.Name)
			if err == nil {
				c.Ref = code.Code
			}
			return pErr(err)
		}}))
}

// campaignLabel starts the label of the code that stands for a campaign.
const campaignLabel = "Campaign: "

func (k *Toolkit) pageResults(ctx context.Context, a *affiliates.Affiliate) (map[string]campaigns.Result, error) {
	all, err := k.o.Campaigns.List(ctx, Owner(a))
	if err != nil {
		return nil, err
	}
	list, err := k.o.Leads.List(ctx, Owner(a))
	if err != nil {
		return nil, err
	}
	came, err := k.m.CustomerLinks(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	customers := make([]campaigns.Customer, len(came))
	for i, l := range came {
		customers[i] = campaigns.Customer{ID: l.CustomerRef, Ref: l.Code}
	}
	return campaigns.Tally(all, list, customers), nil
}

// PageURL is the address of an affiliate's page, or of one campaign ("":
// while they have no code that is on).
func (k *Toolkit) PageURL(ctx context.Context, a *affiliates.Affiliate, campaign string) string {
	c := k.m.MainCode(affiliates.ForTenant(ctx, a.TenantID), a.ID)
	if c == nil {
		return ""
	}
	u := k.m.Site(a.TenantID) + k.o.PagePath + c.Code
	if campaign != "" {
		u += "/" + campaign
	}
	return u
}

// Visit is an affiliate's page as one link shows it.
type Visit struct {
	Affiliate *affiliates.Affiliate
	// Page is what the affiliate decided about it.
	Page links.Page
	// Campaign is whose link it is; nil: the page's own.
	Campaign *links.Campaign
	// Product is what the page is about; nil: everything the business sells.
	Product *affiliates.Product
	// Usual says that it is about what the page is always about, so the
	// affiliate's own words are meant for it.
	Usual bool
	// Address is the page's full address, and Start the referral link to buy
	// by: the campaign's own when it has one.
	Address, Start string
}

// ID is what the visit counts for.
func (v *Visit) ID() string {
	if v.Campaign != nil {
		return v.Campaign.ID
	}
	return links.PageID
}

func (k *Toolkit) runs(ctx context.Context, tenantID string) bool {
	return k.o.Runs == nil || k.o.Runs(ctx, tenantID)
}

// Visit is the page behind an affiliate's code, and a campaign's ("": the
// page's own). affiliates.ErrNotFound: there is no such page, or the
// affiliate or the business switched it off.
func (k *Toolkit) Visit(ctx context.Context, tenantID, code, campaign string) (*Visit, error) {
	if k.o.Campaigns == nil || !k.runs(ctx, tenantID) {
		return nil, affiliates.ErrNotFound
	}
	ctx = affiliates.ForTenant(ctx, tenantID)
	t, err := k.m.Tools(ctx)
	if err != nil {
		return nil, err
	}
	c, err := k.m.CodeByValue(ctx, code)
	if err != nil {
		return nil, err
	}
	a, err := k.m.Affiliate(ctx, c.AffiliateID)
	if err != nil {
		return nil, err
	}
	page, err := k.o.Campaigns.Page(ctx, Owner(a))
	if err != nil {
		return nil, err
	}
	if !t.Page || !c.Active || a.Status != affiliates.Active || a.NoPage || !page.On {
		return nil, affiliates.ErrNotFound
	}
	v := &Visit{Affiliate: a, Page: page, Start: k.m.CodeLink(c)}
	v.Address = k.m.Site(tenantID) + k.o.PagePath + c.Code
	topic := page.Topic
	if campaign != "" {
		v.Campaign, err = k.o.Campaigns.ByCode(ctx, Owner(a), campaign)
		if errors.Is(err, links.ErrNotFound) {
			return nil, affiliates.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		v.Address += "/" + v.Campaign.Code
		if v.Campaign.Ref != "" {
			if own, err := k.m.CodeByValue(ctx, v.Campaign.Ref); err == nil && own.Active && own.AffiliateID == a.ID {
				v.Start = k.m.CodeLink(own)
			}
		}
	}
	all, err := k.m.Products(ctx)
	if err != nil {
		return nil, err
	}
	about := func(id string) *affiliates.Product { // if it is still sold
		if i := slices.IndexFunc(all, func(p *affiliates.Product) bool { return p.ID == id }); i >= 0 {
			return all[i]
		}
		return nil
	}
	v.Product, v.Usual = about(topic), true
	if v.Campaign != nil && v.Campaign.Topic != "" {
		p := about(v.Campaign.Topic)
		if p != nil || v.Campaign.Topic == ShopTopic {
			v.Usual, v.Product = p == v.Product, p
		}
	}
	return v, nil
}

// Opened counts a visit. Leave out programs (visits.IsBot).
func (k *Toolkit) Opened(ctx context.Context, v *Visit) error {
	return k.o.Campaigns.Count(ctx, Owner(v.Affiliate), v.ID(), links.Opened)
}

// Wrote puts who left their details on the affiliate's list of leads, or adds
// a note to the lead they are already. text is what they wrote.
func (k *Toolkit) Wrote(ctx context.Context, v *Visit, l talks.Lead, text string) (lead *talks.Lead, isNew bool, err error) {
	l.Campaign, l.Source = v.ID(), "My page"
	if v.Campaign != nil {
		l.Source = v.Campaign.Name
	}
	return k.o.Leads.Arrive(ctx, Owner(v.Affiliate), l, text)
}

// Won closes the lead behind affiliates.EventCustomerLinked, so that the
// affiliate needn't: by the customer's phone number or email address, which
// the app knows. nil: there is no such lead.
func (k *Toolkit) Won(ctx context.Context, e affiliates.Event, phone, email string) (*talks.Lead, error) {
	if k.o.Leads == nil || e.Affiliate == nil || e.Customer == nil || phone == "" && email == "" {
		return nil, nil
	}
	return k.o.Leads.Won(ctx, Owner(e.Affiliate), e.Customer.CustomerRef, phone, email)
}

// ---- by themselves ---------------------------------------------------------------

// each runs fn for the active affiliates of every business that runs, in its
// scope. Call it across tenants with a bypass. One affiliate's trouble
// doesn't stop the others'.
func (k *Toolkit) each(ctx context.Context, on func(t affiliates.Tools) bool, fn func(ctx context.Context, a *affiliates.Affiliate) error) error {
	all, err := k.m.ActiveAffiliates(ctx)
	if err != nil {
		return err
	}
	var failed error
	open := map[string]bool{}
	for _, a := range all {
		tctx := affiliates.ForTenant(ctx, a.TenantID)
		ok, known := open[a.TenantID]
		if !known {
			t, err := k.m.Tools(tctx)
			failed = errors.Join(failed, err)
			ok = err == nil && on(t) && k.runs(ctx, a.TenantID)
			open[a.TenantID] = ok
		}
		if !ok {
			continue
		}
		if err := fn(tctx, a); err != nil {
			failed = errors.Join(failed, fmt.Errorf("affiliate %s: %w", a.ID, err))
		}
	}
	return failed
}

// SendLeadMessages sends the affiliates' emails to their leads that are due.
// Call it every few minutes. Give each email a way to say no, which calls
// talks.Leads.StopMail.
func (k *Toolkit) SendLeadMessages(ctx context.Context, send func(ctx context.Context, a *affiliates.Affiliate, msg *talks.Mailing, to *talks.Lead) error) error {
	if k.o.Leads == nil || !k.o.Messages {
		return nil
	}
	return k.each(ctx, func(t affiliates.Tools) bool { return t.Messages }, func(ctx context.Context, a *affiliates.Affiliate) error {
		_, err := k.o.Leads.Deliver(ctx, Owner(a), k.o.PerDay, func(ctx context.Context, msg *talks.Mailing, to *talks.Lead) error { return send(ctx, a, msg, to) })
		return err
	})
}

// RemindLeads gives send the leads whose follow-up day has come, once for
// each day chosen. Call it as often as you like.
func (k *Toolkit) RemindLeads(ctx context.Context, send func(a *affiliates.Affiliate, due []*talks.Lead)) error {
	if k.o.Leads == nil {
		return nil
	}
	return k.each(ctx, usesLeads, func(ctx context.Context, a *affiliates.Affiliate) error {
		due, err := k.o.Leads.Remind(ctx, Owner(a))
		if len(due) > 0 {
			send(a, due)
		}
		return err
	})
}

// RemindPlan gives send, once a day, what an affiliate planned for that day.
// Leads have a reminder of their own. Call it every hour or so, from the time
// of the morning it should go out.
func (k *Toolkit) RemindPlan(ctx context.Context, send func(a *affiliates.Affiliate, todo []days.Item)) error {
	if k.o.Plan == nil {
		return nil
	}
	return k.each(ctx, func(t affiliates.Tools) bool { return t.Plan }, func(ctx context.Context, a *affiliates.Affiliate) error {
		return k.o.Plan.Morning(ctx, Owner(a), func(by map[string][]days.Item) {
			var all []days.Item
			for _, list := range by {
				all = append(all, list...)
			}
			if len(all) > 0 {
				send(a, all)
			}
		})
	})
}

// Week is an affiliate's weekly summary.
type Week struct {
	Affiliate *affiliates.Affiliate
	bulletin.Week
}

// RunWeekly gives send the summary of every affiliate once a week, from
// Monday at hour where their business is. Who switched it off gets none, nor
// those with nothing to tell. now is the time (zero: it is time.Now). Call it
// every few minutes.
func (k *Toolkit) RunWeekly(ctx context.Context, now time.Time, hour int, send func(w *Week)) error {
	if now.IsZero() {
		now = time.Now()
	}
	return k.each(ctx, func(t affiliates.Tools) bool { return t.Weekly }, func(ctx context.Context, a *affiliates.Affiliate) error {
		week := bulletin.WeekEnded(now, k.location(ctx, a.TenantID))
		if a.NoWeekly || a.WeeklyAt >= week.Monday() || !week.Goes(now, hour) {
			return nil
		}
		w, err := k.WeekOf(ctx, a, now)
		if err != nil {
			return err
		}
		first, err := k.m.TakeWeek(ctx, a.ID, week.Monday())
		if first && !w.Empty() {
			send(w)
		}
		return err
	})
}

// WeekOf is the affiliate's summary of the week before now.
func (k *Toolkit) WeekOf(ctx context.Context, a *affiliates.Affiliate, now time.Time) (*Week, error) {
	w := &Week{Affiliate: a, Week: bulletin.WeekEnded(now, k.location(ctx, a.TenantID))}
	tools, err := k.m.Tools(ctx)
	if err != nil {
		return nil, err
	}
	came, err := k.m.CustomerLinks(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, l := range came {
		if w.In(l.StartedAt) {
			n++
		}
	}
	if n > 0 {
		w.News("my-customers", bulletin.Plural(n, "new customer", "new customers"))
	}
	orders, earned, err := k.m.EarnedIn(ctx, a.ID, w.From, w.Until)
	if err != nil {
		return nil, err
	}
	if orders > 0 {
		w.News("my-commissions", bulletin.Plural(orders, "sale to your customers", "sales to your customers"))
	}
	w.Earned(earned, moneyList)
	news, err := k.m.NewsFor(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	var unread []string
	for _, x := range news {
		if x.Opened[a.ID].IsZero() && !x.CreatedAt.Before(w.From) {
			unread = append(unread, x.Title)
		}
	}
	if len(unread) > 0 {
		w.Todo(MyNewsSlug, bulletin.Named(bulletin.Plural(len(unread), "message", "messages")+" you haven't read", unread))
	}
	rewards, far, err := k.m.RewardsFor(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	for i, r := range rewards {
		w.Reward(MyRewardsSlug, r.Terms(), far[i].Progress, now, r.StoppedAt)
	}
	if k.o.Leads != nil && tools.Leads {
		list, err := k.o.Leads.List(ctx, Owner(a))
		if err != nil {
			return nil, err
		}
		w.Leads(k.o.Leads, list, MyLeadsSlug, "lead", "leads")
	}
	return w, nil
}
