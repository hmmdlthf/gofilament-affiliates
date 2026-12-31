package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/privacy"
)

// The screens of a business that has its own resellers and distributors
// (partners.Options.Trade): they buy from it at a discount and sell on, at
// their own prices. TradeAdmin is for the business; TradePortal, in
// tradeportal.go, for them.

// PanelScope is a partners.Options.Scope for panels with tenants: each
// tenant of the panel has its own programs. Elsewhere the context's tenant
// (privacy.WithTenantID) counts.
func PanelScope(ctx context.Context) string {
	if fc := filament.FromContext(ctx); fc != nil && fc.Tenant() != "" {
		return fc.Tenant()
	}
	id, _ := privacy.TenantFromContext(ctx)
	return id
}

// Slugs of the TradeAdmin screens.
const (
	TradeResellersSlug    = "resellers"
	TradeDistributorsSlug = "distributors"
	TradeInvitesSlug      = "partner-invites"
	TradeLevelsSlug       = "reseller-levels"
	TradeAgreementsSlug   = "partner-agreements"
	TradeAcceptancesSlug  = "partner-acceptances"
	TradeSettingsSlug     = "reseller-settings"
)

// TradeOptions configure TradeAdmin.
type TradeOptions struct {
	// NavigationGroup of the screens; default PartnersGroup.
	NavigationGroup string
	// Can authorizes changes ("invite", "approve", "reject", "suspend",
	// "reactivate", "terminate", "edit"). Default: all allowed.
	Can func(ctx *filament.Context, action string) bool
}

func (o TradeOptions) may(ctx *filament.Context, action string) bool {
	return o.Can == nil || o.Can(ctx, action)
}

func (o TradeOptions) allow(ctx context.Context, action string) bool {
	if o.Can == nil {
		return true
	}
	fc := filament.FromContext(ctx)
	return fc != nil && o.Can(fc, action)
}

// TradeAdminResources are the business's screens. Resellers or Distributors
// is nil when the manager doesn't have that kind.
type TradeAdminResources struct {
	Resellers    *filament.BaseResource[*TradeRow]
	Distributors *filament.BaseResource[*TradeRow]
	Invites      *filament.BaseResource[*InviteRow]
	Levels       *filament.BaseResource[*TradeLevelRow]
	Agreements   *filament.BaseResource[*AgreementRow]
	Acceptances  *filament.BaseResource[*AcceptanceRow]
	// SignedPapers are copies signed by hand, to check. nil without a page
	// to sign on (partners.Manager.CanSign).
	SignedPapers *filament.BaseResource[*SignedPaperRow]
	Settings     *filament.BaseResource[*TradeSettingsRow]
	// Waiting is a dashboard notice while applications wait for a yes.
	Waiting *widgets.BannerWidget
}

// Screens are the resources there are, to gate them together.
func (r TradeAdminResources) Screens() []filament.ResourceInterface {
	var out []filament.ResourceInterface
	if r.Resellers != nil {
		out = append(out, r.Resellers)
	}
	if r.Distributors != nil {
		out = append(out, r.Distributors)
	}
	if r.SignedPapers != nil {
		out = append(out, r.SignedPapers)
	}
	return append(out, r.Invites, r.Levels, r.Agreements, r.Acceptances, r.Settings)
}

// TradeAdmin adds the business's own resellers and distributors to its
// panel: a list of each (New invites one), invitations, levels with their
// discount, agreements and settings.
func TradeAdmin(p *filament.Panel, m *partners.Manager, opts ...TradeOptions) TradeAdminResources {
	var o TradeOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.NavigationGroup == "" {
		o.NavigationGroup = PartnersGroup
	}
	r := TradeAdminResources{Invites: tradeInvites(m, o), Levels: tradeLevels(m, o),
		Agreements: agreementsResource(m, func(ctx *filament.Context) bool { return o.may(ctx, "edit") }).NavigationGroup(o.NavigationGroup).NavigationSort(24).
			CanCreate(func(ctx *filament.Context) bool { return o.may(ctx, "edit") }),
		Acceptances: acceptancesResource(m, func(ctx context.Context) bool { return o.allow(ctx, "edit") }).NavigationGroup(o.NavigationGroup).NavigationSort(25),
		Settings:    tradeSettings(m, o)}
	if m.Enabled(partners.Reseller) {
		r.Resellers = tradePartners(m, o, partners.Reseller)
		p.Resource(r.Resellers)
	}
	if m.Enabled(partners.Distributor) {
		r.Distributors = tradePartners(m, o, partners.Distributor)
		p.Resource(r.Distributors)
	}
	p.Resource(r.Invites).Resource(r.Levels).Resource(r.Agreements).Resource(r.Acceptances).Resource(r.Settings)
	if m.CanSign() {
		r.SignedPapers = signedPapersResource(m, func(ctx context.Context) bool { return o.allow(ctx, "edit") }).NavigationGroup(o.NavigationGroup).NavigationSort(25)
		p.Resource(r.SignedPapers)
	}
	agreementWords(p)
	r.Waiting = tradeWaiting(p, m, r)
	p.Widgets(r.Waiting)
	for slug, columns := range map[string][]string{TradeResellersSlug: {"kind_label", "status_text"}, TradeDistributorsSlug: {"kind_label", "status_text"},
		TradeInvitesSlug: {"kind_label", "state"}, TradeLevelsSlug: {"kind_label"}, TradeSettingsSlug: {"name", "resellers", "distributors"}} {
		for _, c := range columns {
			p.WordKeys(slug + "." + c)
		}
	}
	return r
}

var waitingStatuses = []partners.Status{partners.Applied, partners.UnderReview}

func tradeWaiting(p *filament.Panel, m *partners.Manager, r TradeAdminResources) *widgets.BannerWidget {
	slug, res := TradeResellersSlug, r.Resellers
	if res == nil {
		slug, res = TradeDistributorsSlug, r.Distributors
	}
	w := widgets.NewBannerWidget("New applications are waiting", "Someone wants to sell your products. Say yes or no under Resellers or Distributors.").
		Icon("heroicon-inbox-arrow-down").Action("Open", strings.TrimRight(p.GetPath(), "/")+"/resources/"+slug)
	w.SetID("reseller-applications")
	w.VisibleWhen(func(ctx *filament.Context) bool {
		if res == nil || !res.CanViewAnyRecords(ctx) {
			return false
		}
		_, n, err := m.Partners(ctx.GoContext(), partners.PartnerQuery{Statuses: waitingStatuses, PerPage: 1})
		return err == nil && n > 0
	})
	return w
}

// TradeRow is a reseller or distributor as the business sees it.
type TradeRow struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Contact    string `json:"contact"`
	Email      string `json:"email"`
	Phone      string `json:"phone"`
	Country    string `json:"country"`
	Website    string `json:"website"`
	TaxID      string `json:"tax_id"`
	Address    string `json:"address"`
	KindLabel  string `json:"kind_label"`
	StatusText string `json:"status_text"`
	Level      string `json:"level"`
	Discount   string `json:"discount"`
	Applied    string `json:"applied"`
	Parent     string `json:"parent"`
	Resellers  string `json:"resellers"`
	Owed       string `json:"owed"`
	Checklist  string `json:"checklist"`
	Proposal   string `json:"proposal"`
	Problem    string `json:"problem"`
	Duplicates string `json:"duplicates"`
	Fields     string `json:"fields"`
	Timeline   string `json:"timeline"`
	// The form's.
	TierID   string `json:"tier_id"`
	OwnPct   string `json:"own_discount"`
	ParentID string `json:"parent_id"`
	status   partners.Status
}

var tradeStatus = map[partners.Status]string{partners.Applied: "Waiting for your yes", partners.UnderReview: "Waiting for your yes",
	partners.Rejected: "Rejected", partners.Onboarding: "Has to accept the agreement", partners.Active: "Active", partners.Suspended: "Suspended", partners.Terminated: "Ended"}

var tradeStatusColors = map[string]string{"Waiting for your yes": "warning", "Rejected": "gray", "Has to accept the agreement": "info",
	"Active": "success", "Suspended": "danger", "Ended": "gray"}

func tradeRow(ctx context.Context, m *partners.Manager, p *partners.Partner, detail bool) *TradeRow {
	r := &TradeRow{ID: p.ID, Name: p.Name, Contact: p.Contact, Email: p.Email, Phone: p.Phone, Country: p.Country, Website: p.Website,
		TaxID: p.TaxID, Address: p.Address, KindLabel: p.Kind.Label(), StatusText: tradeStatus[p.Status], Applied: day(p.AppliedAt),
		TierID: p.TierID, ParentID: p.ParentID, status: p.Status}
	if p.Status != partners.Applied && p.Status != partners.UnderReview && p.Status != partners.Rejected {
		r.Discount = pct0(m.Discount(ctx, p))
	}
	if t, err := m.Tier(ctx, p.TierID); err == nil {
		r.Level = t.Name
	}
	if p.Terms != nil {
		r.OwnPct = strings.TrimSuffix(pct0(p.Terms.MonthlyRate), "%")
	}
	if p.ParentID != "" {
		if d, err := m.Partner(ctx, p.ParentID); err == nil {
			r.Parent = d.Name
		}
	}
	if !detail {
		return r
	}
	full := partnerRow(ctx, m, p, true)
	r.Checklist, r.Proposal, r.Duplicates, r.Fields, r.Timeline = full.ChecklistText, full.ProposalText, full.Duplicates, full.FieldsText, full.TimelineText
	if p.TradeError != "" {
		r.Problem = "The discount could not be set on their account yet. It is tried again by itself: " + p.TradeError
	}
	if full.Restricted != "" {
		r.Problem = strings.TrimSpace(full.Restricted + "\n" + r.Problem)
	}
	if owed, err := m.Trade().Owed(ctx, p); err == nil {
		r.Owed = moneyList(owed)
	}
	if p.Kind == partners.Distributor {
		if list, err := m.Resellers(ctx, p.ID); err == nil {
			names := make([]string, len(list))
			for i, x := range list {
				names[i] = x.Name
			}
			r.Resellers = strings.Join(names, ", ")
		}
	}
	return r
}

// discountFields are a level or a discount of its own.
func discountFields(m *partners.Manager, kind partners.Kind) []forms.Component {
	return []forms.Component{
		help(forms.Select("tier_id").Label("Level"), "Its discount is used. Blank: the lowest level.").OptionsUsing(tierOptions(m, kind)),
		forms.TextInput("own_discount").Label("Discount of their own (%)").HelperText("Off your normal prices, in place of the level's. For example 15."),
	}
}

// discountOf reads discountFields. One of them must say something.
func discountOf(ctx context.Context, m *partners.Manager, kind partners.Kind, data map[string]any) (tier string, t *partners.Terms, err error) {
	tier = str(data["tier_id"])
	if v := str(data["own_discount"]); v != "" {
		rate, err := bp(v)
		if err != nil {
			return "", nil, pFieldErr("own_discount", err)
		}
		return tier, &partners.Terms{MonthlyRate: rate}, nil
	}
	if levels, err := m.Tiers(ctx, kind); err == nil && len(levels) == 0 {
		return "", nil, pFieldErr("own_discount", errors.New("enter a discount, or add a level first"))
	}
	return tier, nil, nil
}

func tradePartners(m *partners.Manager, o TradeOptions, kind partners.Kind) *filament.BaseResource[*TradeRow] {
	slug, icon, sort := TradeResellersSlug, "heroicon-building-storefront", 20
	if kind == partners.Distributor {
		slug, icon, sort = TradeDistributorsSlug, "heroicon-truck", 21
	}
	res := filament.NewResource[*TradeRow](slug).
		ModelName(kind.Label()).PluralModelName(kind.Label() + "s").
		NavigationGroup(o.NavigationGroup).NavigationIcon(icon).NavigationSort(sort).
		RecordID(func(p *TradeRow) string { return p.ID }).
		NavigationBadge(func(ctx *filament.Context) string {
			_, n, _ := m.Partners(ctx.GoContext(), partners.PartnerQuery{Kind: kind, Statuses: waitingStatuses, PerPage: 1})
			if n == 0 {
				return ""
			}
			return strconv.Itoa(n)
		}).
		CanDelete(func(*filament.Context, *TradeRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	in := func(ss ...partners.Status) func(*TradeRow) bool {
		return func(p *TradeRow) bool { return slices.Contains(ss, p.status) }
	}
	waits := in(waitingStatuses...)
	action := func(name, label, icon string, show func(*TradeRow) bool) *tables.TableAction[*TradeRow] {
		return tables.Action[*TradeRow](name).Label(label).Icon(icon).Visible(show).
			Authorize(func(ctx context.Context, _ *TradeRow) bool { return o.allow(ctx, name) })
	}
	reason := func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Textarea("reason").Label("Reason").Required())
	}
	res.Table(func(t *tables.Table[*TradeRow]) *tables.Table[*TradeRow] {
		cols := []tables.ColumnRenderer[*TradeRow]{
			tables.TextColumn[*TradeRow]("name").Label("Company").Weight("bold").Searchable(),
			tables.TextColumn[*TradeRow]("email").Label("Email").Searchable().Copyable(),
			tables.TextColumn[*TradeRow]("level").Label("Level"),
			tables.TextColumn[*TradeRow]("discount").Label("Discount"),
		}
		if kind == partners.Reseller && m.Enabled(partners.Distributor) {
			cols = append(cols, tables.TextColumn[*TradeRow]("parent").Label("Distributor"))
		}
		cols = append(cols, tables.BadgeColumn[*TradeRow]("status_text").Label("Status").Colors(tradeStatusColors),
			tables.TextColumn[*TradeRow]("applied").Label("Joined"))
		return t.Columns(cols...).Filters(tables.SelectFilter("status").Label("Status").Options(map[string]string{
			string(partners.Applied): "Waiting for your yes", string(partners.Onboarding): "Has to accept the agreement",
			string(partners.Active): "Active", string(partners.Suspended): "Suspended",
			string(partners.Rejected): "Rejected", string(partners.Terminated): "Ended"})).Actions(
			tables.ViewAction[*TradeRow](), tables.EditAction[*TradeRow](),
			action("approve", "Approve", "heroicon-check", waits).Color("success").
				Form(func(f *forms.Form) *forms.Form { return f.Schema(discountFields(m, kind)...) }).
				Handle(func(ctx context.Context, p *TradeRow, data map[string]any) error {
					tier, terms, err := discountOf(ctx, m, kind, data)
					if err != nil {
						return err
					}
					req := partners.ApproveRequest{TierID: tier, TermsKind: "tier", By: actor(ctx)}
					if terms != nil {
						req.TermsKind, req.Terms = "fixed", terms
					}
					_, err = m.Approve(ctx, p.ID, req)
					return pErr(err)
				}).SuccessMessage("Approved"),
			action("reject", "Reject", "heroicon-x-mark", waits).Color("danger").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.Textarea("reason").Label("Reason").Required(), forms.Toggle("share").Label("Tell them why in the email"))
				}).
				Handle(func(ctx context.Context, p *TradeRow, data map[string]any) error {
					_, err := m.RejectWith(ctx, p.ID, partners.RejectRequest{Reason: str(data["reason"]), Share: truthy(data["share"]), By: actor(ctx)})
					return pErr(err)
				}).SuccessMessage("Rejected"),
			action("suspend", "Suspend", "heroicon-lock-closed", in(partners.Onboarding, partners.Active)).Color("danger").Form(reason).
				ModalDescription("They pay your normal prices and can't sign in until you reactivate them.").
				Handle(func(ctx context.Context, p *TradeRow, data map[string]any) error {
					_, err := m.Suspend(ctx, p.ID, str(data["reason"]), actor(ctx))
					return pErr(err)
				}).SuccessMessage("Suspended"),
			action("reactivate", "Reactivate", "heroicon-play", in(partners.Suspended)).
				Handle(func(ctx context.Context, p *TradeRow, _ map[string]any) error {
					_, err := m.Reactivate(ctx, p.ID, actor(ctx))
					return pErr(err)
				}).SuccessMessage("Reactivated"),
			action("terminate", "End partnership", "heroicon-x-circle", in(partners.Onboarding, partners.Active, partners.Suspended)).Color("danger").Form(reason).
				ModalDescription("The discount stops and they can't sign in any more. What they bought and still owe stays.").
				Handle(func(ctx context.Context, p *TradeRow, data map[string]any) error {
					_, err := m.Terminate(ctx, p.ID, str(data["reason"]), actor(ctx))
					return pErr(err)
				}).SuccessMessage("Ended"),
		)
	})
	// "New" invites someone; the details are theirs to fill in.
	res.Form(func(f *forms.Form) *forms.Form {
		deal := discountFields(m, kind)
		if kind == partners.Reseller && m.Enabled(partners.Distributor) {
			deal = append(deal, help(forms.Select("parent_id").Label("Distributor"), "Who brought them. Blank: they came to you.").OptionsUsing(func(ctx context.Context) []forms.Option {
				list, _, _ := m.Partners(ctx, partners.PartnerQuery{Kind: partners.Distributor, Statuses: []partners.Status{partners.Active}})
				var out []forms.Option
				for _, d := range list {
					out = append(out, forms.Option{Value: d.ID, Label: d.Name})
				}
				return out
			}))
		}
		return f.Schema(
			forms.Section("Company").Columns(2).Schema(
				forms.TextInput("name").Label("Company"),
				forms.TextInput("email").Label("Email").Email().Required(),
			),
			forms.Section("Prices").Description("What they pay is your normal price less this discount, at the till, on invoices and in your online shop.").
				Columns(2).Schema(deal...),
			forms.Section("Invitation").HiddenOnEdit().Description("They get an email with a link where they fill in their details and choose a password.").
				Schema(forms.Textarea("note").Label("Personal note (shown in the email and on the page)")),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		deal := []infolists.Entry{infolists.TextEntry("level").Label("Level"), infolists.TextEntry("discount").Label("Discount"),
			infolists.TextEntry("owed").Label("Owes you"), infolists.TextEntry("proposal").Label("Proposed change"),
			infolists.TextEntry("problem").Label("Needs attention")}
		if kind == partners.Distributor {
			deal = append(deal, infolists.TextEntry("resellers").Label("Resellers"))
		} else {
			deal = append(deal, infolists.TextEntry("parent").Label("Distributor"))
		}
		return i.Schema(
			infolists.Section("Company").Columns(3).Schema(
				infolists.TextEntry("name").Label("Company").Weight("bold"), infolists.TextEntry("status_text").Label("Status"),
				infolists.TextEntry("applied").Label("Joined"), infolists.TextEntry("contact").Label("Contact"),
				infolists.TextEntry("email").Label("Email").Copyable(), infolists.TextEntry("phone").Label("Phone"),
				infolists.TextEntry("country").Label("Country"), infolists.TextEntry("website").Label("Website"),
				infolists.TextEntry("tax_id").Label("Tax ID"), infolists.TextEntry("address").Label("Address"),
			),
			infolists.Section("Prices").Columns(3).Schema(deal...),
			infolists.Section("Application").Columns(3).Schema(infolists.TextEntry("fields").Label("Answers"),
				infolists.TextEntry("duplicates").Label("Possible duplicates"), infolists.TextEntry("checklist").Label("Steps")),
			infolists.Section("Timeline").Schema(infolists.TextEntry("timeline").Label("")),
		)
	})
	res.CanCreate(func(ctx *filament.Context) bool { return o.may(ctx, "invite") })
	res.CanEdit(func(ctx *filament.Context, p *TradeRow) bool {
		return o.may(ctx, "edit") && (p == nil || p.status.Live() || p.status == partners.Suspended)
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		c := ctx.GoContext()
		tier, terms, err := discountOf(c, m, kind, data)
		if err != nil {
			return err
		}
		parent, err := distributorOf(c, m, kind, str(data["parent_id"]))
		if err != nil {
			return err
		}
		_, _, err = m.InviteWith(c, partners.InviteRequest{Kind: kind, Email: str(data["email"]), Name: str(data["name"]), By: actor(c), Approved: true, ParentID: parent,
			Offer: &partners.Offer{TierID: tier, Terms: terms, Note: str(data["note"])}})
		if err != nil {
			return pFieldErr("email", err)
		}
		return nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		c := ctx.GoContext()
		p, err := m.Partner(c, id)
		if err != nil || p.Kind != kind {
			return fmt.Errorf("record not found")
		}
		parent := p.ParentID
		if v, ok := data["parent_id"]; ok && str(v) != parent {
			if parent, err = distributorOf(c, m, kind, str(v)); err != nil {
				return err
			}
		}
		name, email := p.Name, p.Email
		if v, ok := data["name"]; ok {
			name = str(v)
		}
		if v, ok := data["email"]; ok {
			email = str(v)
		}
		if name == "" {
			return pFieldErr("name", errors.New("enter the company's name"))
		}
		if !strings.EqualFold(email, p.Email) {
			if x, err := m.PartnerByEmail(c, email); err == nil && x.ID != id && x.Status != partners.Rejected && x.Status != partners.Terminated {
				return pFieldErr("email", errors.New("another partner signs in with this email"))
			}
		}
		if _, err = m.UpdatePartner(c, id, actor(c), func(p *partners.Partner) error {
			p.Name, p.Email, p.ParentID = name, email, parent
			return nil
		}); err != nil {
			return pFieldErr("email", err)
		}
		if v, ok := data["tier_id"]; ok && str(v) != "" && str(v) != p.TierID {
			if _, err := m.PinTier(c, id, str(v), "chosen by "+actor(c), time.Time{}, actor(c)); err != nil {
				return pFieldErr("tier_id", err)
			}
		}
		v, ok := data["own_discount"]
		if !ok {
			return nil
		}
		if str(v) == "" {
			if p.Terms == nil {
				return nil
			}
			_, err = m.SetTerms(c, id, nil, actor(c))
			return pErr(err)
		}
		rate, err := bp(v)
		if err != nil {
			return pFieldErr("own_discount", err)
		}
		if p.Terms != nil && p.Terms.MonthlyRate == rate {
			return nil
		}
		if _, err = m.SetTerms(c, id, &partners.Terms{MonthlyRate: rate}, actor(c)); err != nil {
			return pFieldErr("own_discount", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*TradeRow, int, error) {
		q := partners.PartnerQuery{Kind: kind, Search: search, Page: page, PerPage: perPage}
		switch s := partners.Status(filters["status"]); s {
		case "":
		case partners.Applied:
			q.Statuses = waitingStatuses
		default:
			q.Status = s
		}
		list, n, err := m.Partners(ctx.GoContext(), q)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*TradeRow, len(list))
		for i, p := range list {
			rows[i] = tradeRow(ctx.GoContext(), m, p, false)
		}
		return rows, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TradeRow, error) {
		p, err := m.Partner(ctx.GoContext(), id)
		if err != nil || p.Kind != kind {
			return nil, fmt.Errorf("record not found")
		}
		return tradeRow(ctx.GoContext(), m, p, true), nil
	})
	return res
}

// distributorOf checks the distributor chosen for a reseller.
func distributorOf(ctx context.Context, m *partners.Manager, kind partners.Kind, id string) (string, error) {
	if id == "" || kind != partners.Reseller {
		return "", nil
	}
	if d, err := m.Partner(ctx, id); err != nil || d.Kind != partners.Distributor {
		return "", pFieldErr("parent_id", errors.New("choose one of your distributors"))
	}
	return id, nil
}

func tradeInvites(m *partners.Manager, o TradeOptions) *filament.BaseResource[*InviteRow] {
	// inviting is New on the resellers' and distributors' lists
	return invitesResource(m, func(ctx context.Context) bool { return o.allow(ctx, "invite") }).
		NavigationGroup(o.NavigationGroup).NavigationSort(22).CanCreate(func(*filament.Context) bool { return false })
}

// TradeLevelRow is a level: a name and a discount.
type TradeLevelRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	KindLabel string `json:"kind_label"`
	Discount  string `json:"discount"`
	Rate      string `json:"discount_pct"`
	Rank      int    `json:"rank"`
	Members   int    `json:"members"`
}

func tradeLevels(m *partners.Manager, o TradeOptions) *filament.BaseResource[*TradeLevelRow] {
	res := filament.NewResource[*TradeLevelRow](TradeLevelsSlug).
		ModelName("Level").PluralModelName("Levels").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-trophy").NavigationSort(23).
		RecordID(func(t *TradeLevelRow) string { return t.ID }).
		CanCreate(func(ctx *filament.Context) bool { return o.may(ctx, "edit") }).
		CanEdit(func(ctx *filament.Context, _ *TradeLevelRow) bool { return o.may(ctx, "edit") }).
		CanDelete(func(*filament.Context, *TradeLevelRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	row := func(t *partners.Tier, on map[string]int) *TradeLevelRow {
		return &TradeLevelRow{ID: t.ID, Name: t.Name, Kind: string(t.Kind), KindLabel: t.Kind.Label(), Discount: pct0(t.Discount),
			Rate: strings.TrimSuffix(pct0(t.Discount), "%"), Rank: t.Rank, Members: on[t.ID]}
	}
	res.Table(func(t *tables.Table[*TradeLevelRow]) *tables.Table[*TradeLevelRow] {
		return t.Columns(
			tables.TextColumn[*TradeLevelRow]("name").Label("Level").Weight("bold"),
			tables.TextColumn[*TradeLevelRow]("kind_label").Label("For"),
			tables.TextColumn[*TradeLevelRow]("discount").Label("Discount"),
			tables.TextColumn[*TradeLevelRow]("members").Label("On this level"),
		).Actions(tables.EditAction[*TradeLevelRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Level").Columns(2).Description("A discount off your normal prices. A change reaches everyone on the level at once, except those with a discount of their own.").Schema(
			forms.Select("kind").Label("For").Required().HiddenOnEdit().Options(kindOptions(m)),
			forms.TextInput("name").Label("Name").Required().HelperText("For example Silver."),
			forms.TextInput("discount_pct").Label("Discount (%)").Required(),
			forms.TextInput("rank").Label("Order").Numeric().HelperText("Higher is better. New ones start on the lowest."),
		))
	})
	save := func(ctx *filament.Context, t *partners.Tier, data map[string]any) error {
		rate, err := bp(data["discount_pct"])
		if err != nil {
			return pFieldErr("discount_pct", err)
		}
		t.Discount = rate
		if v := str(data["name"]); v != "" {
			t.Name = v
		}
		if v := str(data["rank"]); v != "" {
			if t.Rank, err = strconv.Atoi(v); err != nil {
				return pFieldErr("rank", errors.New("enter a whole number"))
			}
		}
		if _, err := m.SaveTier(ctx.GoContext(), t); err != nil {
			return pFieldErr("name", err)
		}
		return nil
	}
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		t := &partners.Tier{Kind: partners.Kind(str(data["kind"]))}
		list, err := m.Tiers(ctx.GoContext(), t.Kind)
		if err != nil {
			return err
		}
		used := map[string]bool{}
		for _, x := range list {
			used[x.Key] = true
			t.Rank = max(t.Rank, x.Rank+1)
			if strings.EqualFold(x.Name, str(data["name"])) {
				return pFieldErr("name", errors.New("there is a level with this name"))
			}
		}
		for n := len(list) + 1; t.Key == "" || used[t.Key]; n++ { // names may be in any script
			t.Key = "level-" + strconv.Itoa(n)
		}
		return save(ctx, t, data)
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		t, err := m.Tier(ctx.GoContext(), id)
		if err != nil {
			return fmt.Errorf("record not found")
		}
		if _, ok := data["discount_pct"]; !ok {
			data = maps.Clone(data)
			data["discount_pct"] = strings.TrimSuffix(pct0(t.Discount), "%")
		}
		return save(ctx, t, data)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*TradeLevelRow, int, error) {
		ts, err := m.Tiers(ctx.GoContext(), "")
		if err != nil {
			return nil, 0, err
		}
		on := map[string]int{}
		all, _, err := m.Partners(ctx.GoContext(), partners.PartnerQuery{Statuses: []partners.Status{partners.Onboarding, partners.Active, partners.Suspended}})
		if err != nil {
			return nil, 0, err
		}
		for _, p := range all {
			on[p.TierID]++
		}
		list := pageOf(ts, page, perPage)
		rows := make([]*TradeLevelRow, len(list))
		for i, t := range list {
			rows[i] = row(t, on)
		}
		return rows, len(ts), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TradeLevelRow, error) {
		t, err := m.Tier(ctx.GoContext(), id)
		if err != nil {
			return nil, fmt.Errorf("record not found")
		}
		return row(t, nil), nil
	})
	return res
}

// TradeSettingsRow is how resellers and distributors join; there is one.
type TradeSettingsRow struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Reseller     string `json:"join_reseller"`
	Distributor  string `json:"join_distributor"`
	Resellers    string `json:"resellers"`
	Distributors string `json:"distributors"`
	Notify       string `json:"notify"`
	SignIn       string `json:"sign_in_url"`
	ResellerURL  string `json:"reseller_url"`
	DistribURL   string `json:"distributor_url"`
}

var tradeJoin = map[string]string{string(partners.JoinInvite): "By invitation only", string(partners.JoinBoth): "Invitation or application"}

func tradeSettings(m *partners.Manager, o TradeOptions) *filament.BaseResource[*TradeSettingsRow] {
	res := filament.NewResource[*TradeSettingsRow](TradeSettingsSlug).
		ModelName("Joining and sign-in").PluralModelName("Joining and sign-in").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-cog-6-tooth").NavigationSort(26).
		RecordID(func(s *TradeSettingsRow) string { return s.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanEdit(func(ctx *filament.Context, _ *TradeSettingsRow) bool { return o.may(ctx, "edit") }).
		CanDelete(func(*filament.Context, *TradeSettingsRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	load := func(ctx context.Context) (*TradeSettingsRow, error) {
		s, err := m.Settings(ctx)
		if err != nil {
			return nil, err
		}
		scope := m.ScopeOf(ctx)
		r := &TradeSettingsRow{ID: "settings", Name: "Joining and sign-in", Notify: strings.Join(s.NotifyEmails, ", "), SignIn: m.SignInURL(scope)}
		mode := func(k partners.Kind) (string, string, string) {
			if s.JoinMode(k) == partners.JoinInvite {
				return string(partners.JoinInvite), tradeJoin[string(partners.JoinInvite)], ""
			}
			return string(partners.JoinBoth), tradeJoin[string(partners.JoinBoth)], m.ApplyURL(scope, k)
		}
		r.Reseller, r.Resellers, r.ResellerURL = mode(partners.Reseller)
		r.Distributor, r.Distributors, r.DistribURL = mode(partners.Distributor)
		return r, nil
	}
	res.Table(func(t *tables.Table[*TradeSettingsRow]) *tables.Table[*TradeSettingsRow] {
		return t.Columns(
			tables.TextColumn[*TradeSettingsRow]("sign_in_url").Label("They sign in at").Copyable(),
			tables.TextColumn[*TradeSettingsRow]("resellers").Label("Resellers join"),
			tables.TextColumn[*TradeSettingsRow]("reseller_url").Label("Resellers apply at").Copyable(),
			tables.TextColumn[*TradeSettingsRow]("distributors").Label("Distributors join"),
			tables.TextColumn[*TradeSettingsRow]("distributor_url").Label("Distributors apply at").Copyable(),
		).Actions(tables.EditAction[*TradeSettingsRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Joining").Columns(2).Description("With applications, anyone can fill in the form on your site. You say yes or no to each one.").Schema(
			forms.Select("join_reseller").Label("How resellers join").Options(tradeJoin),
			forms.Select("join_distributor").Label("How distributors join").Options(tradeJoin),
			forms.TextInput("notify").Label("Tell these staff of new applications (emails, comma separated)"),
		))
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		if id != "settings" {
			return fmt.Errorf("record not found")
		}
		_, err := m.UpdateSettings(ctx.GoContext(), func(s *partners.Settings) error {
			if s.Join == nil {
				s.Join = map[partners.Kind]partners.JoinMode{}
			}
			for key, k := range map[string]partners.Kind{"join_reseller": partners.Reseller, "join_distributor": partners.Distributor} {
				if v := str(data[key]); v != "" {
					if tradeJoin[v] == "" {
						return pFieldErr(key, errors.New("choose one of the list"))
					}
					s.Join[k] = partners.JoinMode(v)
				}
			}
			if v, ok := data["notify"]; ok {
				s.NotifyEmails = nil
				for _, e := range strings.Split(str(v), ",") {
					if e = strings.TrimSpace(e); e != "" {
						if !strings.Contains(e, "@") {
							return pFieldErr("notify", errors.New("enter email addresses"))
						}
						s.NotifyEmails = append(s.NotifyEmails, e)
					}
				}
			}
			return nil
		})
		var ve *forms.ValidationError
		if errors.As(err, &ve) {
			return ve
		}
		return pErr(err)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*TradeSettingsRow, int, error) {
		r, err := load(ctx.GoContext())
		if err != nil {
			return nil, 0, err
		}
		return []*TradeSettingsRow{r}, 1, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TradeSettingsRow, error) {
		r, err := load(ctx.GoContext())
		if err != nil || id != r.ID {
			return nil, fmt.Errorf("record not found")
		}
		return r, nil
	})
	return res
}
