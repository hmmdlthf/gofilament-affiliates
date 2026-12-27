package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/golaravel/gofilament/pkg/tables"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
)

// Leads a reseller registered with its distributor, so that no other
// reseller of that distributor takes them (partners.LeadClaim).

// Slugs of the registered leads: the distributor's screen, and its
// resellers'.
const (
	LeadClaimsSlug      = "lead-claims"
	RegisteredLeadsSlug = "registered-leads"
)

// ClaimRow is a registered lead on either screen. Phone and Email are only
// there for the reseller.
type ClaimRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Place    string `json:"place"`
	Phone    string `json:"phone,omitempty"`
	Email    string `json:"email,omitempty"`
	Reseller string `json:"reseller,omitempty"`
	By       string `json:"by"`
	Since    string `json:"since"`
	Until    string `json:"until"`
	State    string `json:"state"`
	Why      string `json:"why"`
	open     bool
}

const (
	claimOpen  = "Protected"
	claimWon   = "Became a customer"
	claimEnded = "Let go"
	claimOver  = "Time is over"
	claimDone  = "Ended"
)

var claimColors = map[string]string{claimOpen: "success", claimWon: "info", claimEnded: "gray", claimOver: "warning", claimDone: "gray"}

func claimRow(c *partners.LeadClaim, now time.Time) *ClaimRow {
	r := &ClaimRow{ID: c.ID, Name: c.Name, Place: c.Place, By: c.By.Name, Since: day(c.CreatedAt), Until: c.Until, Why: c.Reason, open: c.Open(now)}
	switch {
	case r.open:
		r.State = claimOpen
	case c.Won:
		r.State = claimWon
	case !c.EndedAt.IsZero():
		r.State = claimEnded
	default:
		r.State = claimOver
	}
	return r
}

func claimTabs() []*filament.ResourceTab {
	return []*filament.ResourceTab{{Key: "open", Label: claimOpen, Query: map[string]string{"show": "open"}},
		{Key: "ended", Label: "Ended", Query: map[string]string{"show": "ended"}}, {Key: "all", Label: "All"}}
}

func filterClaims(list []*ClaimRow, search, show string) []*ClaimRow {
	q := strings.ToLower(strings.TrimSpace(search))
	var out []*ClaimRow
	for _, r := range list {
		if (show == "" || r.open == (show == "open")) && strings.Contains(strings.ToLower(strings.Join([]string{r.Name, r.Place, r.Reseller, r.Phone, r.Email}, " ")), q) {
			out = append(out, r)
		}
	}
	return out
}

func letGo(ctx context.Context, m *partners.Manager, id, claim string, data map[string]any) error {
	if err := m.EndClaim(ctx, id, claim, str(data["reason"])); err != nil {
		return pFieldErr("reason", err)
	}
	return nil
}

// leadClaims is the distributor's screen: which reseller registered which
// business, by name and town.
func leadClaims(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*ClaimRow] {
	me := func(ctx *filament.Context) string {
		if ctx == nil {
			return ""
		}
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != partners.Distributor {
			return ""
		}
		return p.ID
	}
	rows := func(ctx *filament.Context) ([]*ClaimRow, error) {
		id := me(ctx)
		if id == "" {
			return nil, nil
		}
		list, err := m.Claims(ctx.GoContext(), id)
		if err != nil {
			return nil, err
		}
		names := map[string]string{}
		resellers, err := m.Resellers(ctx.GoContext(), id)
		if err != nil {
			return nil, err
		}
		for _, p := range resellers {
			names[p.ID] = p.Name
		}
		care := o.care(ctx)
		var out []*ClaimRow
		for _, c := range list {
			if names[c.ResellerID] == "" || !care.Has(c.ResellerID) {
				continue // it buys from someone else now
			}
			r := claimRow(c, m.Now())
			r.Reseller = names[c.ResellerID]
			if r.State == claimWon || r.State == claimOver {
				r.State = claimDone // a distributor doesn't see who became a customer
			}
			if r.open && c.OtherArea != "" {
				r.Why = "In the area of " + c.OtherArea
			}
			out = append(out, r)
		}
		return out, nil
	}
	mine := func(ctx context.Context, id string) (string, error) {
		fc := filament.FromContext(ctx)
		list, err := rows(fc)
		if err != nil {
			return "", err
		}
		for _, r := range list {
			if r.ID == id {
				return me(fc), nil
			}
		}
		return "", errNoRecord
	}
	open := func(r *ClaimRow) bool { return r.open }
	res := readOnly(filament.NewResource[*ClaimRow](LeadClaimsSlug).
		ModelName("Registered lead").PluralModelName("Registered leads").
		NavigationGroup(group).NavigationIcon("heroicon-shield-check").NavigationSort(5).
		RecordID(func(r *ClaimRow) string { return r.ID }).
		Tabs(claimTabs()...))
	res.Table(func(t *tables.Table[*ClaimRow]) *tables.Table[*ClaimRow] {
		return t.Columns(
			tables.TextColumn[*ClaimRow]("name").Label("Business").Weight("bold"),
			tables.TextColumn[*ClaimRow]("place").Label("Place"),
			tables.TextColumn[*ClaimRow]("reseller").Label("Reseller"),
			tables.BadgeColumn[*ClaimRow]("state").Label("Status").Colors(claimColors),
			tables.TextColumn[*ClaimRow]("until").Label("Protected until"),
			tables.TextColumn[*ClaimRow]("why").Label("Note"),
			tables.TextColumn[*ClaimRow]("since").Label("Registered on").Toggleable().ToggledHiddenByDefault(),
		).HeaderActions(claimRules(m, o, me)).Actions(tables.ViewAction[*ClaimRow](),
			tables.Action[*ClaimRow]("longer").Label("Give more time").Icon("heroicon-calendar-days").Visible(open).
				ModalHeading("Protect it until when?").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.DatePicker("until").Label("Last day").Required())
				}).
				Handle(func(ctx context.Context, r *ClaimRow, data map[string]any) error {
					id, err := mine(ctx, r.ID)
					if err != nil {
						return err
					}
					if err := m.ExtendClaim(ctx, id, r.ID, dayOf(data["until"])); err != nil {
						return pFieldErr("until", err)
					}
					return nil
				}).SuccessMessage("Saved"),
			tables.Action[*ClaimRow]("release").Label("Let it go").Icon("heroicon-x-circle").Color("danger").Visible(open).
				ModalHeading("Let others have this lead?").
				ModalDescription("Any of your resellers can then register or sell to this business. The reseller who has it now gets an email with your reason.").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.TextInput("reason").Label("Why").MaxLength(300).Placeholder("No visit for two months"))
				}).
				Handle(func(ctx context.Context, r *ClaimRow, data map[string]any) error {
					id, err := mine(ctx, r.ID)
					if err != nil {
						return err
					}
					return letGo(ctx, m, id, r.ID, data)
				}).SuccessMessage("Others can have it now"))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(infolists.Section("Registered lead").
			Description("You see the name and the place. How to reach them stays with the reseller.").Columns(3).Schema(
			infolists.TextEntry("name").Label("Business").Weight("bold"),
			infolists.TextEntry("place").Label("Place"),
			infolists.TextEntry("reseller").Label("Reseller"),
			badge("state", "Status", claimColors),
			infolists.TextEntry("since").Label("Registered on"),
			infolists.TextEntry("until").Label("Protected until"),
			infolists.TextEntry("why").Label("Note"),
		))
	})
	claimLists(res, rows)
	return res
}

// claimLists serve a screen from rows.
func claimLists(res *filament.BaseResource[*ClaimRow], rows func(ctx *filament.Context) ([]*ClaimRow, error)) {
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*ClaimRow, int, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, 0, err
		}
		list = filterClaims(list, search, filters["show"])
		return pageOf(list, page, perPage), len(list), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*ClaimRow, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, filament.ErrRecordNotFound
	})
}

// claimRules is where a distributor says for how long a lead is protected.
func claimRules(m *partners.Manager, o AgentOptions, me func(*filament.Context) string) *tables.TableAction[*ClaimRow] {
	rules := func(ctx context.Context) partners.ClaimRules {
		r, _ := m.ClaimRules(ctx, me(filament.FromContext(ctx)))
		return r
	}
	return tables.Action[*ClaimRow]("rules").Label("Rules").Icon("heroicon-cog-6-tooth").
		ModalHeading("Rules for registered leads").
		ModalDescription("A reseller registers a business it is talking to. Until the time is over, your other resellers can't register, invite or create it.").
		Authorize(func(ctx context.Context, _ *ClaimRow) bool {
			fc := filament.FromContext(ctx)
			return me(fc) != "" && o.Team.Level(fc, AreaCustomers).Changes() && !o.Team.ownOnly(fc)
		}).
		Form(func(f *forms.Form) *forms.Form {
			return f.Schema(
				forms.Toggle("on").Label("Resellers can register leads").DefaultUsing(func(ctx context.Context) any { return !rules(ctx).Off }),
				help(forms.TextInput("days").Label("Days a lead is protected").Numeric().Required().
					DefaultUsing(func(ctx context.Context) any { return rules(ctx).Days }), "Leads that are registered already keep the days they have."),
				help(forms.TextInput("most").Label("Leads one reseller can have at once").Numeric().Required().
					DefaultUsing(func(ctx context.Context) any { return rules(ctx).Most }), "So that nobody registers a whole town."),
			)
		}).
		Handle(func(ctx context.Context, _ *ClaimRow, data map[string]any) error {
			fc := filament.FromContext(ctx)
			r := partners.ClaimRules{Off: !truthy(data["on"])}
			for field, to := range map[string]*int{"days": &r.Days, "most": &r.Most} {
				n, err := strconv.Atoi(strings.TrimSuffix(str(data[field]), ".0"))
				if err != nil {
					return pFieldErr(field, errors.New("type a whole number"))
				}
				*to = n
			}
			err := m.SaveClaimRules(ctx, me(fc), r)
			if err == nil {
				return nil
			}
			if strings.Contains(err.Error(), "days") {
				return pFieldErr("days", err)
			}
			return pFieldErr("most", err)
		}).SuccessMessage("Saved")
}

// registeredLeads is a reseller's screen: what it registered with its
// distributor. A member who sees only their own leads sees what they
// registered.
func registeredLeads(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*ClaimRow] {
	rows := func(ctx *filament.Context) ([]*ClaimRow, error) {
		id := withDistributor(o, ctx)
		if id == "" {
			return nil, nil
		}
		list, err := m.ClaimsOf(ctx.GoContext(), id)
		if err != nil {
			return nil, err
		}
		var out []*ClaimRow
		for _, c := range list {
			if o.Team.Limited(ctx) && c.By.UserID != ctx.User().GetAuthIdentifier() {
				continue
			}
			r := claimRow(c, m.Now())
			r.Phone, r.Email, r.By = c.Phone, c.Email, o.carerName(ctx, c.By)
			if r.open && c.OtherArea != "" {
				r.Why = "In another reseller's area"
			}
			out = append(out, r)
		}
		return out, nil
	}
	res := readOnly(filament.NewResource[*ClaimRow](RegisteredLeadsSlug).
		ModelName("Registered lead").PluralModelName("Registered leads").
		NavigationGroup(group).NavigationIcon("heroicon-shield-check").NavigationSort(5).
		RecordID(func(r *ClaimRow) string { return r.ID }).
		CanViewAny(func(ctx *filament.Context) bool { return withDistributor(o, ctx) != "" }).
		Tabs(claimTabs()...))
	res.Table(func(t *tables.Table[*ClaimRow]) *tables.Table[*ClaimRow] {
		return t.Columns(
			tables.TextColumn[*ClaimRow]("name").Label("Business").Weight("bold"),
			tables.TextColumn[*ClaimRow]("place").Label("Place"),
			tables.BadgeColumn[*ClaimRow]("state").Label("Status").Colors(claimColors),
			tables.TextColumn[*ClaimRow]("until").Label("Protected until"),
			tables.TextColumn[*ClaimRow]("why").Label("Note"),
			tables.TextColumn[*ClaimRow]("by").Label("Registered by"),
		).Actions(tables.ViewAction[*ClaimRow](),
			tables.Action[*ClaimRow]("release").Label("Let it go").Icon("heroicon-x-circle").Color("danger").
				Visible(func(r *ClaimRow) bool { return r.open }).
				Authorize(func(ctx context.Context, _ *ClaimRow) bool {
					return o.Team.Level(filament.FromContext(ctx), AreaLeads).Changes()
				}).
				ModalHeading("Let others have this lead?").
				ModalDescription("Other resellers can then register or sell to this business.").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.TextInput("reason").Label("Why").MaxLength(300))
				}).
				Handle(func(ctx context.Context, r *ClaimRow, data map[string]any) error {
					id := withDistributor(o, filament.FromContext(ctx))
					if id == "" {
						return errNoPartner
					}
					return letGo(ctx, m, id, r.ID, data)
				}).SuccessMessage("Others can have it now"))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(infolists.Section("Registered lead").
			Description("Your distributor sees the name and the place, not the phone number or email address.").Columns(3).Schema(
			infolists.TextEntry("name").Label("Business").Weight("bold"),
			infolists.TextEntry("place").Label("Place"),
			badge("state", "Status", claimColors),
			infolists.TextEntry("phone").Label("Phone"),
			infolists.TextEntry("email").Label("Email"),
			infolists.TextEntry("since").Label("Registered on"),
			infolists.TextEntry("until").Label("Protected until"),
			infolists.TextEntry("by").Label("Registered by"),
			infolists.TextEntry("why").Label("Note"),
		))
	})
	claimLists(res, rows)
	return res
}

const ctxClaims = "partnerpanels.claims"

// registerAction registers a reseller's lead with its distributor.
func registerAction(m *partners.Manager, o AgentOptions) leads.Action {
	// protected are the leads that are registered now; nil when this
	// reseller can't register any
	protected := func(ctx *filament.Context) map[string]bool {
		if ctx == nil {
			return nil
		}
		if v, ok := ctx.Get(ctxClaims); ok {
			out, _ := v.(map[string]bool)
			return out
		}
		var out map[string]bool
		if p, err := o.PartnerOf(ctx); err == nil && p.Kind == partners.Reseller && p.ParentID != "" {
			rules, err := m.ClaimRules(ctx.GoContext(), p.ParentID)
			list, err2 := m.ClaimsOf(ctx.GoContext(), p.ID)
			if err == nil && err2 == nil && !rules.Off {
				out = map[string]bool{}
				for _, c := range list {
					if c.Open(m.Now()) {
						out[c.LeadID] = true
					}
				}
			}
		}
		ctx.Set(ctxClaims, out)
		return out
	}
	return leads.Action{Name: "register", Label: "Register with your distributor", Icon: "shield-check", Done: "Registered",
		Help: "Other resellers of your distributor can't take this business from you then. Your distributor sees its name and place, not how to reach it.",
		For: func(ctx *filament.Context, id string) bool {
			p := protected(ctx)
			return p != nil && !p[id]
		},
		Do: func(ctx *filament.Context, l *talks.Lead) error {
			p, err := o.PartnerOf(ctx)
			if err != nil {
				return errNoPartner
			}
			by := o.Team.me(ctx)
			by.UserID, by.Name = cmp.Or(by.UserID, ctx.User().GetAuthIdentifier()), cmp.Or(by.Name, actor(ctx.GoContext()))
			_, err = m.ClaimLead(ctx.GoContext(), p.ID, partners.LeadClaim{LeadID: l.ID, Name: l.Name, Place: l.Place, Phone: l.Phone, Email: l.Email, By: by})
			if err != nil {
				return errors.New(sentence(pErr(err).Error()))
			}
			ctx.Set(ctxClaims, nil)
			return nil
		}}
}
