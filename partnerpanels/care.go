package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
)

// Who in the team looks after which customer, and members who see only their
// own (partners.Care). Every screen and AI tool that shows customers (a
// distributor's: resellers) asks care.

const ctxCare = "partnerpanels.care"

// care is which customers the signed-in user may see. When that can't be
// read, none.
func (o AgentOptions) care(ctx *filament.Context) *partners.Care {
	t := o.Team
	if t == nil {
		return nil
	}
	a := t.access(ctx)
	switch {
	case a.failed:
		return partners.NoCare()
	case a.owner || !a.member.SeesOwnOnly():
		return nil
	}
	if v, ok := ctx.Get(ctxCare); ok {
		if c, ok := v.(*partners.Care); ok {
			return c
		}
	}
	c, err := t.m.CareOf(ctx.GoContext(), a.member.PartnerID, a.member.UserID)
	if err != nil {
		return partners.NoCare()
	}
	ctx.Set(ctxCare, c)
	return c
}

// careFor is care for an AI tool.
func (o AgentOptions) careFor(ctx context.Context) *partners.Care {
	if o.Team == nil {
		return nil
	}
	fc := toolCtx(ctx)
	if fc == nil {
		return partners.NoCare()
	}
	return o.care(fc)
}

// resellers are those of a distributor the signed-in user may see.
func (o AgentOptions) resellers(ctx *filament.Context, m *partners.Manager, distributorID string) ([]*partners.Partner, error) {
	list, err := m.Resellers(ctx.GoContext(), distributorID)
	c := o.care(ctx)
	return slices.DeleteFunc(list, func(p *partners.Partner) bool { return !c.Has(p.ID) }), err
}

// Screens and AI tools about all customers at once, which a member who sees
// only their own doesn't get.
var (
	wholeSlugs = map[string]bool{"partner-transfers": true, ResellerNewsSlug: true, ResellerRewardsSlug: true, "reseller-statements": true, "partner-price-lists": true}
	wholeTools = map[string]bool{"reseller_news_list": true, "reseller_news_send": true}
)

// ownOnly reports whether the signed-in user sees only the customers they
// are in charge of.
func (t *Team) ownOnly(ctx *filament.Context) bool {
	return t != nil && !t.access(ctx).owner && t.access(ctx).member.SeesOwnOnly()
}

// me is the signed-in user as someone to put in charge of what they add. The
// owner looks after everyone, so that is nobody.
func (t *Team) me(ctx *filament.Context) partners.Carer {
	if t == nil || ctx == nil || ctx.User() == nil || t.access(ctx).owner || t.access(ctx).failed {
		return partners.Carer{}
	}
	return partners.Carer{UserID: ctx.User().GetAuthIdentifier(), Name: t.nameOf(ctx)}
}

func (o AgentOptions) toolMe(ctx context.Context) partners.Carer { return o.Team.me(toolCtx(ctx)) }

// people are who can be put in charge: the team by name. Two with the same
// name are told apart by their email address.
func (t *Team) people(ctx *filament.Context) ([]partners.Carer, error) {
	if t == nil || ctx == nil {
		return nil, nil
	}
	users, err := t.o.Users(ctx)
	if err != nil {
		return nil, err
	}
	same := map[string]int{}
	users = slices.DeleteFunc(slices.Clone(users), func(u TeamUser) bool { return !u.Active })
	for _, u := range users {
		same[strings.ToLower(cmp.Or(u.Name, u.Email))]++
	}
	out := make([]partners.Carer, len(users))
	for i, u := range users {
		out[i] = partners.Carer{UserID: u.ID, Name: cmp.Or(u.Name, u.Email)}
		if same[strings.ToLower(out[i].Name)] > 1 && u.Email != "" && u.Email != out[i].Name {
			out[i].Name += " (" + u.Email + ")"
		}
	}
	slices.SortStableFunc(out, func(a, b partners.Carer) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

const ctxPeople = "partnerpanels.people"

// carerName is what someone in charge is called now, or was when they were
// chosen.
func (o AgentOptions) carerName(ctx *filament.Context, who partners.Carer) string {
	if who.UserID == "" || o.Team == nil || ctx == nil {
		return who.Name
	}
	names, ok := map[string]string(nil), false
	if v, had := ctx.Get(ctxPeople); had {
		names, ok = v.(map[string]string)
	}
	if !ok {
		names = map[string]string{}
		list, _ := o.Team.people(ctx)
		for _, p := range list {
			names[p.UserID] = p.Name
		}
		ctx.Set(ctxPeople, names)
	}
	return cmp.Or(names[who.UserID], who.Name)
}

// carers are who looks after the partner's customers, by name, for a list.
func (o AgentOptions) carers(ctx *filament.Context, m *partners.Manager, partnerID string) (map[string]string, error) {
	all, err := m.InCharge(ctx.GoContext(), partnerID)
	out := make(map[string]string, len(all))
	for id, c := range all {
		out[id] = o.carerName(ctx, c)
	}
	return out, err
}

// The value of someone in charge in a form: their user, or a name typed
// before customers were tied to users.
const carerNamed = "name:"

func carerValue(c partners.Carer) string {
	if c.UserID == "" && c.Name != "" {
		return carerNamed + c.Name
	}
	return c.UserID
}

// inCharge chooses who looks after the customer.
func inCharge(o AgentOptions) forms.Component {
	if o.Team == nil {
		return forms.TextInput("in_charge").Label("In charge").HelperText("Who in your team.")
	}
	f := forms.Select("in_charge").OptionsUsing(func(ctx context.Context) []forms.Option {
		fc := filament.FromContext(ctx)
		if fc == nil {
			return nil
		}
		list, _ := o.Team.people(fc)
		if o.Team.ownOnly(fc) { // others would take it off their list
			id := fc.User().GetAuthIdentifier()
			list = slices.DeleteFunc(list, func(c partners.Carer) bool { return c.UserID != id })
		} else if p, err := o.PartnerOf(fc); err == nil {
			// someone who left, or a name typed before, stays
			used, _ := o.Team.m.Carers(ctx, p.ID)
			for _, c := range used {
				if !slices.ContainsFunc(list, func(x partners.Carer) bool { return x.UserID == c.UserID && (c.UserID != "" || x.Name == c.Name) }) {
					c.Name = cmp.Or(c.Name, "Someone who left")
					list = append(list, c)
				}
			}
		}
		out := make([]forms.Option, len(list))
		for i, c := range list {
			out[i] = forms.Option{Value: carerValue(c), Label: c.Name}
		}
		return out
	}).Label("In charge")
	f.HelperText("Who in your team looks after them.")
	return f
}

// readCarer reads the form's choice.
func readCarer(ctx *filament.Context, o AgentOptions, v string, was partners.Carer) (partners.Carer, error) {
	v = strings.TrimSpace(v)
	switch {
	case o.Team == nil:
		return partners.Carer{Name: v}, nil
	case o.Team.ownOnly(ctx), v == carerValue(was):
		return was, nil
	case v == "":
		return partners.Carer{}, nil
	}
	list, err := o.Team.people(ctx)
	if err != nil {
		return was, err
	}
	for _, c := range list {
		if c.UserID == v {
			return c, nil
		}
	}
	if p, err := o.PartnerOf(ctx); err == nil {
		used, err := o.Team.m.Carers(ctx.GoContext(), p.ID)
		if err != nil {
			return was, err
		}
		for _, c := range used {
			if carerValue(c) == v {
				return c, nil
			}
		}
	}
	return was, pFieldErr("in_charge", errors.New("choose someone of your team"))
}

// inChargeAction puts someone in charge from a list of customers. journey is
// the id of a row's journey ("" for none).
func inChargeAction[T any](m *partners.Manager, o AgentOptions, journey func(r T) string) *tables.TableAction[T] {
	return tables.Action[T]("in_charge").Label("Put in charge").Icon("heroicon-user").
		Visible(func(r T) bool { return o.Team != nil && journey(r) != "" }).
		Authorize(func(ctx context.Context, _ T) bool {
			fc := filament.FromContext(ctx)
			return fc != nil && o.Team != nil && o.Team.Level(fc, AreaCustomers).Changes() && !o.Team.ownOnly(fc)
		}).
		ModalHeading("Who looks after them?").
		ModalDescription("An employee who sees only their own customers sees the ones they are in charge of. You decide this on My team.").
		Form(func(f *forms.Form) *forms.Form { return f.Schema(inCharge(o)) }).
		Handle(func(ctx context.Context, r T, data map[string]any) error {
			fc := filament.FromContext(ctx)
			if fc == nil {
				return errNoPartner
			}
			p, err := o.PartnerOf(fc)
			if err != nil {
				return errNoPartner
			}
			who, err := readCarer(fc, o, str(data["in_charge"]), partners.Carer{})
			if err != nil {
				return err
			}
			return pErr(m.PutInCharge(ctx, p.ID, journey(r), who))
		}).SuccessMessage("Saved")
}

// sentIt reports whether the signed-in user may see an invitation: a member
// who sees only their own customers sees the ones they sent.
func (o AgentOptions) sentIt(ctx *filament.Context, i *partners.CustomerInvite) bool {
	return !o.Team.ownOnly(ctx) || i.UserID == ctx.User().GetAuthIdentifier()
}

// customerInvites are a reseller's invitations the signed-in user may see.
func (o AgentOptions) customerInvites(ctx *filament.Context, m *partners.Manager, partnerID string, page, perPage int) ([]*partners.CustomerInvite, int, error) {
	if !o.Team.ownOnly(ctx) {
		return m.CustomerInvites(ctx.GoContext(), partnerID, page, perPage)
	}
	list, _, err := m.CustomerInvites(ctx.GoContext(), partnerID, 0, 0)
	list = slices.DeleteFunc(list, func(i *partners.CustomerInvite) bool { return !o.sentIt(ctx, i) })
	return pageOf(list, page, perPage), len(list), err
}

// attributions are a partner's customers, past ones too, the signed-in user
// may see.
func (o AgentOptions) attributions(ctx *filament.Context, m *partners.Manager, q partners.AttributionQuery) ([]*partners.Attribution, int, error) {
	c := o.care(ctx)
	if c.All() {
		return m.Attributions(ctx.GoContext(), q)
	}
	page, perPage := q.Page, q.PerPage
	q.Page, q.PerPage = 0, 0
	list, _, err := m.Attributions(ctx.GoContext(), q)
	list = slices.DeleteFunc(list, func(a *partners.Attribution) bool { return !c.Has(a.ID) })
	return pageOf(list, page, perPage), len(list), err
}

// grants is a reseller's access to the customers the signed-in user may see.
func (o AgentOptions) grants(ctx *filament.Context, m *partners.Manager, partnerID string, page, perPage int) ([]*partners.AccessGrant, int, error) {
	c := o.care(ctx)
	if c.All() {
		return m.AccessGrants(ctx.GoContext(), partners.AccessQuery{PartnerID: partnerID, Page: page, PerPage: perPage})
	}
	list, _, err := m.AccessGrants(ctx.GoContext(), partners.AccessQuery{PartnerID: partnerID})
	list = slices.DeleteFunc(list, func(g *partners.AccessGrant) bool { return !c.Has(g.TenantID) })
	return pageOf(list, page, perPage), len(list), err
}

// invoices are the invoices to customers the signed-in user may see.
func (o AgentOptions) invoices(ctx *filament.Context, m *partners.Manager, partnerID string, page, perPage int) ([]*invoice.Invoice, int, error) {
	c := o.care(ctx)
	if c.All() {
		return m.CustomerInvoices(ctx.GoContext(), partnerID, page, perPage)
	}
	list, _, err := m.CustomerInvoices(ctx.GoContext(), partnerID, 0, 0)
	list = slices.DeleteFunc(list, func(i *invoice.Invoice) bool { return !c.Has(i.Meta["tenant"]) })
	return pageOf(list, page, perPage), len(list), err
}

// whom are the ones somebody is in charge of.
func whom(kind partners.Kind) string {
	if kind == partners.Distributor {
		return "resellers"
	}
	return "customers"
}

// claim gives someone who now sees only their own customers the ones that
// have their name on them, from before customers were tied to users.
func (t *Team) claim(ctx *filament.Context, partnerID, id string, data map[string]any) error {
	if str(data["own_only"]) != careOwn {
		return nil
	}
	list, err := t.people(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.UserID == id { // a name two people have was made longer: nobody's
			_, err := t.m.Claim(ctx.GoContext(), partnerID, c)
			return pErr(err)
		}
	}
	return nil
}

// handOver gives someone's customers, and their open leads, to someone else.
func (t *Team) handOver(o AgentOptions, kind partners.Kind, member func(ctx *filament.Context, id string) (*partners.Partner, *TeamRow, error)) *tables.TableAction[*TeamRow] {
	what := whom(kind)
	if o.Leads != nil {
		what += " and leads"
	}
	all := "Everything this person is in charge of goes to someone else, such as when they are away or leave."
	if o.Plan != nil {
		all = "Everything this person is in charge of and still has to do goes to someone else, such as when they are away or leave."
	}
	return tables.Action[*TeamRow]("hand_over").Label("Hand over " + what).Icon("heroicon-arrows-right-left").
		Visible(func(r *TeamRow) bool { return !r.owner }).
		ModalHeading("Who takes over?").
		ModalDescription(all).
		Form(func(f *forms.Form) *forms.Form {
			return f.Schema(forms.Select("to").Label("To").Required().OptionsUsing(func(ctx context.Context) []forms.Option {
				list, _ := t.people(filament.FromContext(ctx))
				out := make([]forms.Option, len(list))
				for i, c := range list {
					out[i] = forms.Option{Value: c.UserID, Label: c.Name}
				}
				return out
			}))
		}).
		Handle(func(c context.Context, r *TeamRow, data map[string]any) error {
			ctx := filament.FromContext(c)
			if ctx == nil {
				return errNoPartner
			}
			p, _, err := member(ctx, r.ID)
			if err != nil {
				return err
			}
			list, err := t.people(ctx)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(list, func(x partners.Carer) bool { return x.UserID == str(data["to"]) })
			if i < 0 || list[i].UserID == r.ID {
				return pFieldErr("to", errors.New("choose someone else of your team"))
			}
			if _, err := t.m.HandOver(c, p.ID, r.ID, list[i]); err != nil {
				return pErr(err)
			}
			if o.Plan != nil {
				if _, err := o.Plan.Planner.GiveAll(c, p.TenantID, r.ID, list[i].UserID); err != nil {
					return err
				}
			}
			if o.Leads == nil || o.Leads.Leads == nil {
				return nil
			}
			leads, err := o.Leads.Leads.List(c, p.TenantID)
			if err != nil {
				return err
			}
			for _, l := range leads {
				if l.UserID != r.ID || !l.Open() {
					continue
				}
				if _, err := o.Leads.Leads.Update(c, p.TenantID, l.ID, t.nameOf(ctx), func(l *talks.Lead) error { l.UserID = list[i].UserID; return nil }); err != nil {
					return err
				}
			}
			return nil
		}).SuccessMessage("Handed over")
}
