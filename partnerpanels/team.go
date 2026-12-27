package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/brandstudio"
	"github.com/golaravel/gofilament/pkg/costs"
	"github.com/golaravel/gofilament/pkg/devices"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/goals"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/golaravel/gofilament/pkg/payroll"
	"github.com/golaravel/gofilament/pkg/planner"
	"github.com/golaravel/gofilament/pkg/sales"
	"github.com/golaravel/gofilament/pkg/support"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// My team: a partner's own employees. The owner adds them, each with their
// own sign-in, and decides area by area whether they don't see it, see it, or
// see and change it. The same decision holds for the screens, the dashboard,
// AI apps and customers' own panels (delegated access).

// TeamSlug is the slug of the My team screen.
const TeamSlug = "my-team"

// Areas of the partner panels (partners.Member.Areas). partners.AreaShops is
// one more, for resellers.
const (
	AreaCustomers = "customers"
	AreaPrices    = "prices"
	AreaEarnings  = "earnings"
	AreaProgram   = "program"
	AreaPapers    = "papers"    // with AgentOptions.Studio
	AreaSeals     = "seals"     // with AgentOptions.Studio
	AreaSalaries  = "salaries"  // with AgentOptions.Salaries, Goals or Plan
	AreaLeads     = "leads"     // with AgentOptions.Leads
	AreaSalesKit  = "sales-kit" // with AgentOptions.SalesKit
	AreaQuestions = "questions" // with AgentOptions.Questions
	AreaSales     = "sales"     // with AgentOptions.Sales
	AreaCosts     = "costs"     // with AgentOptions.Costs
	AreaDevices   = "devices"   // with AgentOptions.Devices
	AreaMarketing = "marketing" // with AgentOptions.Marketing or Studio.Items
)

// TeamUser is a user of the partner's workspace, as the app knows them.
type TeamUser struct {
	ID    string
	Name  string
	Email string
	// Owner may do everything and is changed by nobody on this screen.
	Owner  bool
	Active bool
}

// NewTeamUser is someone to add. Password is "" when they get a link to
// choose one (TeamOptions.SendLink).
type NewTeamUser struct{ Name, Email, Password string }

// TeamOptions connect My team to the app's users. A function refuses input
// with a *forms.ValidationError on "name", "email" or "password".
type TeamOptions struct {
	// Users are the workspace's users (required, with Add, Update and
	// SetActive).
	Users func(ctx *filament.Context) ([]TeamUser, error)
	// Add makes a user who can't see anything outside the partner's panel,
	// and returns their id. It sends nothing.
	Add func(ctx *filament.Context, u NewTeamUser) (string, error)
	// Update changes a user's name and email.
	Update func(ctx *filament.Context, id, name, email string) error
	// SetActive lets a user sign in, or no longer: their sessions end too.
	SetActive func(ctx *filament.Context, id string, active bool) error
	// SendLink emails a user the link to choose their password; nil: the
	// owner types one.
	SendLink func(ctx *filament.Context, id string) error
	// IsOwner says whether the signed-in user owns the workspace (required).
	IsOwner func(ctx *filament.Context) bool
	// Areas are the app's own, after the partner's.
	Areas []TeamArea
	// PartnerOf is AgentOptions.PartnerOf.
	PartnerOf func(ctx *filament.Context) (*partners.Partner, error)
}

// TeamArea is a group of screens a member may use or not.
type TeamArea struct {
	Key, Label, Help string
	// Slugs are its screens (resources and pages).
	Slugs []string
	// Kinds are the partners that have it; empty: all.
	Kinds []partners.Kind
	// YesNo has no "can see": the member may, or may not.
	YesNo bool
	// Private areas are for the owner and the members the owner gave them
	// to: not for someone nobody decided about (Team.Private).
	Private bool
}

// Team is who works for a partner and what each may do
// (AgentOptions.Team). Without one, whoever signs in to the partner's
// workspace may use every screen.
type Team struct {
	m *partners.Manager
	o TeamOptions
}

// NewTeam connects the app's users.
func NewTeam(m *partners.Manager, o TeamOptions) (*Team, error) {
	if o.Users == nil || o.Add == nil || o.Update == nil || o.SetActive == nil || o.IsOwner == nil {
		return nil, errors.New("partnerpanels: TeamOptions needs Users, Add, Update, SetActive and IsOwner")
	}
	if o.PartnerOf == nil {
		o.PartnerOf = AgentOptions{}.withDefaults(m).PartnerOf
	}
	return &Team{m: m, o: o}, nil
}

// areas are the areas of a kind of partner, in the menu's order, with
// those of the screens the app has.
func (t *Team) areas(kind partners.Kind, o AgentOptions) []TeamArea {
	customers := TeamArea{Key: AreaCustomers, Label: "Customers", Help: "Customers, their plans, onboarding and invitations.",
		Slugs: []string{"referral-codes", "referred-customers", "partner-customers", CustomerOnboardingSlug, HealthSlug, "customer-invitations", "partner-transfers"}}
	if kind == partners.Distributor {
		customers.Label, customers.Help = "Resellers", "Resellers, their onboarding, results, targets, rewards, registered leads and brands, and what you send them."
		customers.Slugs = []string{"my-resellers", ResellerOnboardingSlug, ResellerResultsSlug, ResellerRewardsSlug, LeadClaimsSlug, HealthSlug, ResellerNewsSlug, "reseller-brands"}
	}
	prices := TeamArea{Key: AreaPrices, Label: "Prices and invoices", Help: "What customers pay, and their invoices.",
		Kinds: []partners.Kind{partners.Reseller}, Slugs: []string{"your-prices", "customer-prices", "customer-invoices", "my-prices"}}
	if kind == partners.Agent {
		prices.Label, prices.Help = "Your prices", "What the customers you bring pay, when you set your own prices."
		prices.Kinds, prices.Slugs = []partners.Kind{partners.Agent}, []string{"your-prices"}
	}
	if kind == partners.Distributor {
		prices.Label, prices.Help = "Prices and reseller bills", "What resellers pay, and their monthly bills."
		prices.Kinds, prices.Slugs = []partners.Kind{partners.Distributor}, []string{"partner-price-lists", "reseller-statements"}
	}
	all := []TeamArea{customers,
		{Key: partners.AreaShops, Label: "Customers' own panels", Help: "Open the panel of a customer who gave you access, and work there.",
			Kinds: []partners.Kind{partners.Reseller}, Slugs: []string{"partner-access"}, YesNo: true},
		prices,
		{Key: AreaEarnings, Label: "Earnings", Help: "What you earn, payouts, bills and how you are paid.",
			Slugs: []string{"partner-commissions", "partner-payouts", "partner-statement", "partner-statements", "partner-money",
				"partner-payment", "partner-payout-account"}},
	}
	if o.Leads != nil {
		all = slices.Insert(all, 0, TeamArea{Key: AreaLeads, Label: "Leads", Help: "Who may become a customer. They see the leads they are in charge of, not the others.",
			Slugs: []string{ResellerLeadsSlug, LeadsSlug, leads.MessagesSlug}})
	}
	if o.SalesKit != nil {
		i := slices.IndexFunc(all, func(a TeamArea) bool { return a.Key == AreaCustomers })
		all = slices.Insert(all, i, TeamArea{Key: AreaSalesKit, Label: "Sales kit", Help: "Messages, presentations and prices to sell with. Who may change it writes your own messages and makes demo shops.",
			Slugs: []string{SalesKitSlug, DemosSlug}})
	}
	if o.Questions != nil {
		i := slices.IndexFunc(all, func(a TeamArea) bool { return a.Key == AreaCustomers })
		all = slices.Insert(all, i+1, TeamArea{Key: AreaQuestions, Label: "Customer questions", Help: "Read what customers ask in the help chat, and answer them.",
			Kinds: []partners.Kind{partners.Reseller}, Slugs: []string{support.InboxSlug}})
	}
	if o.Sales != nil {
		all = append(all, TeamArea{Key: AreaSales, Label: "Quotes and invoices", Help: "What you sell yourself, such as setup and training: quotes, invoices, payments and the price list.",
			Slugs: sales.Slugs()})
	}
	if o.Devices != nil {
		all = append(all, TeamArea{Key: AreaDevices, Label: "Devices", Help: "Printers, scanners and tills in stock, which customer has which, and warranties.",
			Kinds: []partners.Kind{partners.Reseller, partners.Distributor}, Slugs: devices.Slugs()})
	}
	if o.Costs != nil {
		all = append(all, TeamArea{Key: AreaCosts, Label: "Costs and suppliers", Help: "What you spend, supplier bills, and paying back what employees paid. Everyone can hand in what they paid themselves, whatever you choose here.",
			Slugs: []string{costs.SlugCosts, costs.SlugRepeats, costs.SlugSuppliers}})
	}
	if o.Salaries != nil || o.Goals != nil || o.Plan != nil {
		a := TeamArea{Key: AreaSalaries, Label: "Salaries", Help: "What everyone in your team earns, and paying them.", Private: true}
		if o.Goals != nil {
			a.Help = "What everyone in your team earns, their sales goals, and paying them."
			a.Slugs = append(a.Slugs, goals.SlugGoals)
		}
		if o.Plan != nil {
			a.Help = strings.TrimSuffix(a.Help, ", and paying them.") + ", paying them, and saying yes to leave."
			a.Slugs = append(a.Slugs, planner.SlugLeave)
		}
		if o.Salaries != nil {
			a.Slugs = append(a.Slugs, payroll.Slugs()...)
		}
		all = append(all, a)
	}
	all = append(all,
		TeamArea{Key: AreaProgram, Label: "My program", Help: "Your details, agreements, brand, themes and seasonal looks.",
			Slugs: []string{"partner-program", "partner-agreements", "partner-brand", "panel-themes", "customer-themes", "seasonal-looks"}})
	if o.Marketing != nil || o.Studio != nil && o.Studio.Items.Find != nil {
		all = append(all, TeamArea{Key: AreaMarketing, Label: "Marketing", Help: "Your page and campaigns, leaflets, posters, posts and banners.",
			Slugs: []string{CampaignsSlug, MyPageSlug, OwnPagesSlug, brandstudio.SlugMarketing}})
	}
	if o.Studio != nil {
		all = append(all,
			TeamArea{Key: AreaPapers, Label: "Business papers", Help: "Business cards, letterheads, email signatures and the details on them.",
				Slugs: []string{brandstudio.SlugPapers, brandstudio.SlugDetails}},
			TeamArea{Key: AreaSeals, Label: "Seals and stamps", Help: "Your company seal. Who sees it can also download it.",
				Slugs: []string{brandstudio.SlugSeals}})
	}
	if kind == partners.Reseller {
		i := slices.IndexFunc(all, func(a TeamArea) bool { return a.Key == o.newsArea() })
		all[i].Slugs = append(all[i].Slugs, DistributorNewsSlug)
		for i := range all {
			switch all[i].Key {
			case AreaEarnings:
				all[i].Slugs = append(all[i].Slugs, MyRewardsSlug)
			case AreaLeads:
				all[i].Slugs = append(all[i].Slugs, RegisteredLeadsSlug)
			}
		}
	}
	all = append(all, t.o.Areas...)
	return slices.DeleteFunc(all, func(a TeamArea) bool { return len(a.Kinds) > 0 && !slices.Contains(a.Kinds, kind) })
}

// teamAccess is what the signed-in user may do, read once per request.
type teamAccess struct {
	owner  bool
	member *partners.Member
	failed bool // it couldn't be read: nothing
}

const ctxTeam = "partnerpanels.team"

func (t *Team) access(ctx *filament.Context) teamAccess {
	if ctx == nil || ctx.Context == nil || ctx.User() == nil {
		return teamAccess{failed: true}
	}
	if v, ok := ctx.Get(ctxTeam); ok {
		if a, ok := v.(teamAccess); ok {
			return a
		}
	}
	a := teamAccess{owner: t.o.IsOwner(ctx)}
	if p, err := t.o.PartnerOf(ctx); err == nil { // else: no partner, and every screen is empty
		member, err := t.m.Member(ctx.GoContext(), p.ID, ctx.User().GetAuthIdentifier())
		switch {
		case err != nil:
			a.failed = !a.owner
		case a.owner && member != nil && (member.Limited || member.Off):
			// made an owner since: what was decided before no longer counts,
			// also where only the decision is asked (delegated access)
			_, _ = t.m.SaveMember(ctx.GoContext(), p.ID, member.UserID, "", func(x *partners.Member) error {
				x.Limited, x.Off = false, false
				return nil
			})
		default:
			a.member = member
		}
	}
	ctx.Set(ctxTeam, a)
	return a
}

// Level is how far the signed-in user may use an area. Without a Team,
// everyone may change everything.
func (t *Team) Level(ctx *filament.Context, area string) partners.AreaLevel {
	if t == nil {
		return partners.AreaChange
	}
	a := t.access(ctx)
	switch {
	case a.failed:
		return partners.AreaNone
	case a.owner:
		return partners.AreaChange
	}
	return a.member.Level(area)
}

// Private is Level for a private area: someone whose access the owner never
// limited doesn't have it either.
func (t *Team) Private(ctx *filament.Context, area string) partners.AreaLevel {
	if t == nil || !t.Limited(ctx) && !t.access(ctx).owner {
		return partners.AreaNone
	}
	return t.Level(ctx, area)
}

// Limited reports whether the owner chose what the signed-in user may do.
// An app whose areas had rules of their own before keeps them for the rest.
func (t *Team) Limited(ctx *filament.Context) bool {
	if t == nil {
		return false
	}
	a := t.access(ctx)
	return a.failed || !a.owner && a.member != nil && (a.member.Limited || a.member.Off)
}

// everyoneSlugs show people only what is theirs: their payslips, goal, costs,
// lessons, plan and leave. They have them whatever else they may use.
var everyoneSlugs = map[string]bool{payroll.SlugMine: true, goals.SlugMine: true, costs.SlugClaims: true, TrainingSlug: true,
	planner.SlugPlan: true, planner.SlugMine: true}

// everyoneTools are the same for AI apps.
var everyoneTools = map[string]bool{"plan_list": true, "plan_add": true, "plan_done": true, "plan_move": true}

// screenLevel is the rule for Panel.ScreenAccess.
func (t *Team) screenLevel(areas []TeamArea) func(ctx *filament.Context, slug string) filament.ScreenLevel {
	bySlug, private := map[string]string{}, map[string]bool{}
	for _, a := range areas {
		for _, s := range a.Slugs {
			bySlug[s], private[s] = a.Key, a.Private
		}
	}
	return func(ctx *filament.Context, slug string) filament.ScreenLevel {
		if slug == TeamSlug {
			if t.access(ctx).owner {
				return filament.ScreenFull
			}
			return filament.ScreenHidden
		}
		if wholeSlugs[slug] && t.ownOnly(ctx) {
			return filament.ScreenHidden
		}
		if !t.Limited(ctx) && (!private[slug] || t.access(ctx).owner) {
			return filament.ScreenFull
		}
		if everyoneSlugs[slug] && !t.access(ctx).failed {
			return filament.ScreenFull
		}
		area, ok := bySlug[slug]
		if !ok {
			return filament.ScreenHidden // nobody decided about it
		}
		l := t.Level(ctx, area)
		if private[slug] {
			l = t.Private(ctx, area)
		}
		switch {
		case l.Changes():
			return filament.ScreenFull
		case l.Sees():
			return filament.ScreenReadOnly
		}
		return filament.ScreenHidden
	}
}

// sees is the VisibleWhen of a dashboard widget about an area; own is the
// widget's own rule.
func (o AgentOptions) sees(area string, own func(ctx *filament.Context) bool) func(ctx *filament.Context) bool {
	return func(ctx *filament.Context) bool {
		return o.Team.Level(ctx, area).Sees() && (own == nil || own(ctx))
	}
}

// addTeam adds My team and puts every member's limits on the panel.
func addTeam(p *filament.Panel, o AgentOptions, group string, kind partners.Kind) *filament.BaseResource[*TeamRow] {
	if o.Team == nil {
		return nil
	}
	areas := o.Team.areas(kind, o)
	res := o.Team.screen(areas, group, o, kind)
	p.Resource(res)
	p.ScreenAccess(o.Team.screenLevel(areas))
	return res
}

// teamToolAreas are the areas of the partner's AI tools. A tool that isn't
// here is only for those whose access nobody limited.
var teamToolAreas = map[string]string{
	"customers_list": AreaCustomers, "customers_get": AreaCustomers, "customers_create": AreaCustomers, "customers_invite": AreaCustomers,
	"customers_invitations_list": AreaCustomers, "customers_invitations_withdraw": AreaCustomers, "plans_list": AreaCustomers,
	"customers_order": AreaCustomers, "customers_change_plan": AreaCustomers, "customers_cancel_plan": AreaCustomers,
	"customers_keep_plan": AreaCustomers, "customers_request_access": AreaCustomers, "customers_end_access": partners.AreaShops,
	"referrals_list": AreaCustomers, "onboarding_list": AreaCustomers, "health_list": AreaCustomers, "resellers_list": AreaCustomers, "resellers_get": AreaCustomers, "resellers_invite": AreaCustomers,
	"resellers_invitations_list": AreaCustomers, "resellers_invitations_withdraw": AreaCustomers,
	"resellers_results": AreaCustomers, "resellers_set_target": AreaCustomers, "reseller_news_list": AreaCustomers, "reseller_news_send": AreaCustomers,
	"leads_list": AreaLeads, "leads_add": AreaLeads, "leads_note": AreaLeads, "leads_message": AreaLeads,
	"campaigns_list": AreaMarketing, "campaigns_add": AreaMarketing,
	"own_pages_list": AreaMarketing, "own_pages_prompt": AreaMarketing, "own_pages_draft": AreaMarketing,
	"sales_kit_list": AreaSalesKit, "sales_kit_save": AreaSalesKit,
	"demo_shops_list": AreaSalesKit, "demo_shops_make": AreaSalesKit,
	"commissions_list": AreaEarnings, "commissions_summary": AreaEarnings, "payouts_list": AreaEarnings, "statements_list": AreaEarnings,
}

// toolArea is the area of a tool ("": nobody decided about it).
func (o AgentOptions) toolArea(name string) string {
	if name == "distributor_news_list" {
		return o.newsArea()
	}
	return teamToolAreas[name]
}

// limitTools puts the members' limits on a set of AI tools.
func (o AgentOptions) limitTools(s mcp.Set) mcp.Provider {
	if o.Team == nil {
		return s
	}
	for i := range s.Tools {
		tool := &s.Tools[i]
		own, area, change := tool.Allow, o.toolArea(tool.Name), !tool.Annotations.ReadOnly
		tool.Allow = func(ctx context.Context, c *mcp.Caller) bool {
			fc := callerContext(ctx, c)
			if fc == nil {
				return false
			}
			if o.Team.Limited(fc) {
				if wholeTools[tool.Name] && o.Team.ownOnly(fc) {
					return false
				}
				if l := o.Team.Level(fc, area); !everyoneTools[tool.Name] && (area == "" || !l.Sees() || change && !l.Changes()) {
					return false
				}
			}
			return own == nil || own(ctx, c)
		}
	}
	return s
}

// ---- the screen -------------------------------------------------------------------------

// TeamRow is someone on the My team screen.
type TeamRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Title  string `json:"title"`
	Phone  string `json:"phone"`
	Access string `json:"access"`
	State  string `json:"state"`
	// Training is how far they are with AgentOptions.Training.
	Training string `json:"training,omitempty"`
	// OwnOnly is which customers they see: careAll or careOwn.
	OwnOnly string `json:"own_only"`
	owner   bool
	active  bool
	levels  map[string]partners.AreaLevel
}

// MarshalJSON adds the level of each area, which the form fills in.
func (r *TeamRow) MarshalJSON() ([]byte, error) {
	type plain TeamRow
	extra := map[string]any{}
	for k, l := range r.levels {
		extra[areaField(k)] = levelValue(l)
	}
	return marshalWith((*plain)(r), extra)
}

const (
	careAll     = "all"
	careOwn     = "own"
	teamActive  = "Active"
	teamStopped = "No longer here"
)

func areaField(key string) string { return "area_" + key }

// form values of a level: a select's "" means nothing was chosen
func levelValue(l partners.AreaLevel) string { return payment.Pick(string(l), "none") }

func levelOf(v string) partners.AreaLevel {
	switch l := partners.AreaLevel(v); l {
	case partners.AreaSee, partners.AreaChange:
		return l
	}
	return partners.AreaNone
}

func teamRow(u TeamUser, t *partners.Member, areas []TeamArea, whom string) *TeamRow {
	r := &TeamRow{ID: u.ID, Name: u.Name, Email: u.Email, State: teamActive, OwnOnly: careAll, owner: u.Owner, active: u.Active,
		levels: map[string]partners.AreaLevel{}}
	if !u.Active {
		r.State = teamStopped
	}
	limited := false
	if t != nil {
		r.Title, r.Phone, limited = t.Title, t.Phone, t.Limited && !u.Owner
	}
	var parts, private []string
	for _, a := range areas {
		l := partners.AreaChange
		if limited {
			l = t.Areas[a.Key]
		} else if a.Private && !u.Owner {
			l, private = partners.AreaNone, append(private, strings.ToLower(a.Label))
		}
		r.levels[a.Key] = l
		switch {
		case l == partners.AreaSee:
			parts = append(parts, a.Label+" (only see)")
		case l.Changes():
			parts = append(parts, a.Label)
		}
	}
	switch {
	case u.Owner:
		r.Access = "Everything (owner)"
	case !limited:
		r.Access = "Everything but " + strings.Join(append(private, "this list"), " and ")
	case len(parts) == 0:
		r.Access = "Nothing yet"
	default:
		r.Access = strings.Join(parts, ", ")
	}
	if limited && t.OwnOnly {
		r.OwnOnly = careOwn
		if len(parts) > 0 {
			r.Access += ". Only their own " + whom
		}
	}
	return r
}

// rows are the partner's users, owners first, then by name; those who left
// come last.
func (t *Team) rows(ctx *filament.Context, areas []TeamArea) (*partners.Partner, []*TeamRow, error) {
	p, err := t.o.PartnerOf(ctx)
	if err != nil {
		return nil, nil, errNoPartner
	}
	users, err := t.o.Users(ctx)
	if err != nil {
		return nil, nil, err
	}
	members, err := t.m.Members(ctx.GoContext(), p.ID)
	if err != nil {
		return nil, nil, err
	}
	out := make([]*TeamRow, len(users))
	for i, u := range users {
		out[i] = teamRow(u, members[u.ID], areas, whom(p.Kind))
	}
	rank := func(r *TeamRow) int {
		switch {
		case !r.active:
			return 2
		case r.owner:
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b *TeamRow) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return p, out, nil
}

func (t *Team) screen(areas []TeamArea, group string, o AgentOptions, kind partners.Kind) *filament.BaseResource[*TeamRow] {
	all := func(ctx *filament.Context) (*partners.Partner, []*TeamRow, error) {
		p, rows, err := t.rows(ctx, areas)
		if err != nil {
			return nil, nil, err
		}
		trained, err := o.trained(ctx.GoContext(), p)
		if err != nil {
			return nil, nil, err
		}
		if trained != nil {
			for _, r := range rows {
				r.Training = trained(r.ID)
			}
		}
		return p, rows, nil
	}
	find := func(ctx *filament.Context, id string) (*partners.Partner, *TeamRow, error) {
		p, rows, err := all(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			if r.ID == id {
				return p, r, nil
			}
		}
		return nil, nil, fmt.Errorf("record not found")
	}
	// member loads a row that may be changed
	member := func(ctx *filament.Context, id string) (*partners.Partner, *TeamRow, error) {
		p, r, err := find(ctx, id)
		if err == nil && r.owner {
			return nil, nil, errors.New("an owner can't be changed here")
		}
		return p, r, err
	}
	res := filament.NewResource[*TeamRow](TeamSlug).
		ModelName("Team member").PluralModelName("My team").
		NavigationGroup(group).NavigationIcon("heroicon-user-group").NavigationSort(9).
		RecordID(func(r *TeamRow) string { return r.ID }).
		// also without the panel's rule: only owners decide
		CanViewAny(t.o.IsOwner).
		CanView(func(ctx *filament.Context, _ *TeamRow) bool { return t.o.IsOwner(ctx) }).
		CanCreate(t.o.IsOwner).
		CanEdit(func(ctx *filament.Context, r *TeamRow) bool { return t.o.IsOwner(ctx) && !r.owner }).
		CanDelete(func(*filament.Context, *TeamRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })

	setActive := func(on bool) func(ctx context.Context, r *TeamRow, _ map[string]any) error {
		return func(c context.Context, r *TeamRow, _ map[string]any) error {
			ctx := filament.FromContext(c)
			if ctx == nil {
				return errNoPartner
			}
			p, _, err := member(ctx, r.ID)
			if err != nil {
				return err
			}
			off := func(v bool) error {
				_, err := t.m.SaveMember(c, p.ID, r.ID, actor(c), func(x *partners.Member) error { x.Off = v; return nil })
				return pErr(err)
			}
			if on {
				if err := t.o.SetActive(ctx, r.ID, true); err != nil {
					return err
				}
				return off(false)
			}
			// their access goes first, whatever happens to the user
			if err := off(true); err != nil {
				return err
			}
			return t.o.SetActive(ctx, r.ID, false)
		}
	}
	res.Table(func(tb *tables.Table[*TeamRow]) *tables.Table[*TeamRow] {
		columns := []tables.ColumnRenderer[*TeamRow]{
			tables.TextColumn[*TeamRow]("name").Label("Name").Weight("bold"),
			tables.TextColumn[*TeamRow]("title").Label("Job"),
			tables.TextColumn[*TeamRow]("email").Label("Email"),
			tables.TextColumn[*TeamRow]("access").Label("May use"),
			tables.BadgeColumn[*TeamRow]("state").Label("Status").Colors(map[string]string{teamActive: "success", teamStopped: "gray"}),
		}
		if o.Training != nil {
			columns = append(columns, tables.TextColumn[*TeamRow]("training").Label("Training"))
		}
		return tb.Columns(columns...).Actions(
			tables.ViewAction[*TeamRow](),
			tables.EditAction[*TeamRow]().Label("Change").Visible(func(r *TeamRow) bool { return !r.owner }),
			tables.Action[*TeamRow]("send_link").Label("Email a password link").Icon("heroicon-envelope").
				Visible(func(r *TeamRow) bool { return t.o.SendLink != nil && r.active && !r.owner && r.Email != "" }).
				RequiresConfirmation().ModalHeading("Email a link to choose a password").
				ModalDescription("For someone new, or who forgot their password. An earlier link stops working.").
				Handle(func(c context.Context, r *TeamRow, _ map[string]any) error {
					ctx := filament.FromContext(c)
					if ctx == nil {
						return errNoPartner
					}
					if _, _, err := member(ctx, r.ID); err != nil {
						return err
					}
					return t.o.SendLink(ctx, r.ID)
				}).SuccessMessage("Link sent"),
			t.handOver(o, kind, member),
			tables.Action[*TeamRow]("stop").Label("Stop access").Icon("heroicon-x-circle").Color("danger").
				Visible(func(r *TeamRow) bool { return r.active && !r.owner }).
				RequiresConfirmation().ModalHeading("Stop their access?").
				ModalDescription("They can't sign in any more, here or in your customers' panels. What they did stays, and you can let them back in later.").
				Handle(setActive(false)).SuccessMessage("They can't sign in any more"),
			tables.Action[*TeamRow]("restore").Label("Let back in").Icon("heroicon-arrow-uturn-left").
				Visible(func(r *TeamRow) bool { return !r.active && !r.owner }).
				RequiresConfirmation().ModalHeading("Let them back in?").
				ModalDescription("They sign in as before and may use what is ticked for them.").
				Handle(setActive(true)).SuccessMessage("They can sign in again"),
		)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		password := "Leave it empty to email them a link to choose their own."
		if t.o.SendLink == nil {
			password = "Give it to them; they sign in with their email."
		}
		person := []forms.Component{
			forms.TextInput("name").Label("Name").Required().MaxLength(120),
			forms.TextInput("email").Label("Email").Email().Required().HelperText("They sign in with it."),
			forms.TextInput("title").Label("Job").MaxLength(80).Placeholder("Sales, support, installer ..."),
			forms.TextInput("phone").Label("Phone").MaxLength(40),
			forms.TextInput("password").Label("Password").Password().MinLength(8).HiddenOnEdit().HelperText(password),
		}
		who, ownHelp := whom(kind), "Also for prices, questions and the customers' own panels."
		if kind != partners.Reseller {
			ownHelp = ""
		}
		var levels []forms.Component
		for _, a := range areas {
			opts := []forms.Option{{Value: "none", Label: "Not shown"}, {Value: string(partners.AreaSee), Label: "Can see"},
				{Value: string(partners.AreaChange), Label: "Can see and change"}}
			if a.YesNo {
				opts = []forms.Option{{Value: "none", Label: "No"}, {Value: string(partners.AreaChange), Label: "Yes"}}
			}
			def := "none"
			if a.Key == AreaCustomers {
				def = string(partners.AreaChange) // what most are hired for
			}
			f := forms.Select(areaField(a.Key)).OptionsUsing(func(context.Context) []forms.Option { return opts }).
				Label(a.Label).Required().Default(def)
			f.HelperText(a.Help)
			levels = append(levels, f)
		}
		return f.Schema(
			forms.Section("Who").Columns(2).Schema(person...),
			forms.Section("Which "+who).Description("Their own are the "+who+" they are in charge of: the ones they add, the ones their leads become, and the ones you choose with Put in charge in your list. Earnings and your own quotes, invoices and accounting always show everyone.").Schema(
				help(forms.Select("own_only").Label("They see").Default(careAll).OptionsUsing(func(context.Context) []forms.Option {
					return []forms.Option{{Value: careAll, Label: "All " + who}, {Value: careOwn, Label: "Only their own " + who}}
				}), ownHelp),
			),
			forms.Section("What they may use").Description("Choose for each part of your panel. Only you, the owner, see this list and change it.").
				Columns(2).Schema(levels...),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		state := infolists.BadgeEntry("state").Colors(map[string]string{teamActive: "success", teamStopped: "gray"})
		state.Label("Status")
		entries := []infolists.Entry{
			infolists.TextEntry("name").Label("Name").Weight("bold"),
			infolists.TextEntry("title").Label("Job"),
			state,
			infolists.TextEntry("email").Label("Email").Copyable(),
			infolists.TextEntry("phone").Label("Phone").Copyable(),
			infolists.TextEntry("access").Label("May use"),
		}
		if o.Training != nil {
			entries = append(entries, infolists.TextEntry("training").Label("Training"))
		}
		return i.Schema(infolists.Section("Team member").Columns(3).Schema(entries...))
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*TeamRow, int, error) {
		_, rows, err := all(ctx)
		if err != nil {
			return nil, 0, err
		}
		if q := strings.ToLower(strings.TrimSpace(search)); q != "" {
			rows = slices.DeleteFunc(rows, func(r *TeamRow) bool {
				return !strings.Contains(strings.ToLower(r.Name+" "+r.Email+" "+r.Title+" "+r.Phone), q)
			})
		}
		return pageOf(rows, page, perPage), len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TeamRow, error) {
		_, r, err := find(ctx, id)
		return r, err
	})
	decide := func(data map[string]any) func(x *partners.Member) error {
		return func(x *partners.Member) error {
			x.Title, x.Phone, x.Limited = str(data["title"]), str(data["phone"]), true
			if v := str(data["own_only"]); v == careAll || v == careOwn {
				x.OwnOnly = v == careOwn
			}
			for _, a := range areas {
				if v, ok := data[areaField(a.Key)]; ok {
					l := levelOf(str(v))
					if a.YesNo && !l.Changes() {
						l = partners.AreaNone
					}
					x.Areas[a.Key] = l
				}
			}
			return nil
		}
	}
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		p, err := t.o.PartnerOf(ctx)
		if err != nil {
			return errNoPartner
		}
		password, _ := data["password"].(string)
		if password == "" && t.o.SendLink == nil {
			return pFieldErr("password", errors.New("choose a password for them"))
		}
		id, err := t.o.Add(ctx, NewTeamUser{Name: str(data["name"]), Email: str(data["email"]), Password: password})
		if err != nil {
			return err
		}
		c := ctx.GoContext()
		if _, err := t.m.SaveMember(c, p.ID, id, actor(c), decide(data)); err != nil {
			// without the owner's choices they could do everything
			return errors.Join(pErr(err), t.o.SetActive(ctx, id, false))
		}
		if err := t.claim(ctx, p.ID, id, data); err != nil {
			return err
		}
		if password == "" {
			if err := t.o.SendLink(ctx, id); err != nil {
				return fmt.Errorf("%s was added, but the email couldn't be sent: use \"Email a password link\" in the list", str(data["name"]))
			}
		}
		return nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		p, r, err := member(ctx, id)
		if err != nil {
			return err
		}
		if name, email := str(data["name"]), str(data["email"]); name != r.Name || email != r.Email {
			if err := t.o.Update(ctx, id, name, email); err != nil {
				return err
			}
		}
		c := ctx.GoContext()
		if _, err = t.m.SaveMember(c, p.ID, id, actor(c), decide(data)); err != nil {
			return pErr(err)
		}
		return t.claim(ctx, p.ID, id, data)
	})
	return res
}
