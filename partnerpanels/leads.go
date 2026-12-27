package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/golaravel/gofilament/pkg/saleskit"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Leads: who may become a customer of a partner, or a reseller of a
// distributor. The owner of a lead is the partner's org (TenantID).

const (
	// LeadsSlug is the slug of a partner's leads: businesses that may
	// become customers.
	LeadsSlug = leads.Slug
	// ResellerLeadsSlug is a distributor's other list: companies that may
	// become its resellers.
	ResellerLeadsSlug = "reseller-leads"
	// LeadKindReseller is the kind (leads.Lead.Kind) of those.
	LeadKindReseller = "reseller"
)

// LeadScreens are the leads of a partner panel (AgentOptions.Leads).
type LeadScreens struct {
	Leads *leads.Screens
	// Resellers is there for distributors.
	Resellers *leads.Screens
}

func (s *LeadScreens) all() []*leads.Screens {
	switch {
	case s == nil:
		return nil
	case s.Resellers != nil:
		return []*leads.Screens{s.Resellers, s.Leads}
	}
	return []*leads.Screens{s.Leads}
}

// LeadMessageOptions are what messages to many leads need.
type LeadMessageOptions struct {
	// Ready are messages to start from. nil: the ones of the sales kit.
	Ready func(ctx context.Context, p *partners.Partner) ([]leads.Text, error)
	// HandURL is leads.MessagesConfig.HandURL.
	HandURL func(ctx context.Context, org, message, lead string) string
	// PerDay is how many emails one partner sends in a day (default 100).
	PerDay int
}

func (o *LeadMessageOptions) perDay() int { return cmp.Or(o.PerDay, 100) }

// leadMessages configures the screen of messages to many leads.
func leadMessages(m *partners.Manager, o AgentOptions) *leads.MessagesConfig {
	lm := o.LeadMessages
	if lm == nil {
		return nil
	}
	c := &leads.MessagesConfig{HandURL: lm.HandURL, Help: "Write only to people you have spoken with, or who wrote to you. At most " + strconv.Itoa(lm.perDay()) + " emails go out in a day, the rest the day after."}
	switch kit := salesKitScreen(m, o); {
	case lm.Ready != nil:
		c.Ready = func(ctx *filament.Context) ([]leads.Text, error) {
			p, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			return lm.Ready(ctx.GoContext(), p)
		}
	case kit != nil:
		c.Ready = func(ctx *filament.Context) ([]leads.Text, error) {
			list, err := kit.List(ctx)
			var out []leads.Text
			for _, r := range list {
				if r.Kind == saleskit.KindMessage {
					out = append(out, leads.Text{Title: r.Name(), Text: r.Share})
				}
			}
			return out, err
		}
	}
	return c
}

// SendLeadMessages sends the partners' emails to their leads that are due
// (AgentOptions.LeadMessages). Call it every few minutes. send gets the
// message and the lead it goes to; give each email a way to say no, which
// calls talks.Leads.StopMail.
func SendLeadMessages(ctx context.Context, m *partners.Manager, l *talks.Leads, o LeadMessageOptions, send func(ctx context.Context, p *partners.Partner, msg *talks.Mailing, to *talks.Lead) error) error {
	var failed error
	err := eachPartner(ctx, m, func(p *partners.Partner) {
		_, err := l.Deliver(ctx, p.TenantID, o.perDay(), func(ctx context.Context, msg *talks.Mailing, to *talks.Lead) error { return send(ctx, p, msg, to) })
		failed = errors.Join(failed, err)
	})
	return errors.Join(err, failed)
}

// eachPartner runs fn for the partners who work now, the oldest first.
func eachPartner(ctx context.Context, m *partners.Manager, fn func(p *partners.Partner)) error {
	const size = 200
	for page := 1; ; page++ {
		list, _, err := m.Partners(ctx, partners.PartnerQuery{Statuses: []partners.Status{partners.Onboarding, partners.Active}, Page: page, PerPage: size, Oldest: true})
		if err != nil {
			return err
		}
		for _, p := range list {
			if p.TenantID != "" {
				fn(p)
			}
		}
		if len(list) < size {
			return nil
		}
	}
}

// leadScreens configures a partner's leads (nil without AgentOptions.Leads).
func leadScreens(m *partners.Manager, o AgentOptions, kind partners.Kind) *LeadScreens {
	if o.Leads == nil {
		return nil
	}
	cfg := *o.Leads
	cfg.Slug, cfg.Kind = LeadsSlug, ""
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "Customers")
	cfg.Owner = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	if cfg.Currency == nil {
		cfg.Currency = func(*filament.Context) string { return payment.Pick(o.Currency, "USD") }
	}
	if cfg.Message == nil {
		cfg.Message = leadMessage
	}
	if t := o.Team; t != nil {
		cfg.CanSee = func(ctx *filament.Context) bool { return t.Level(ctx, AreaLeads).Sees() }
		cfg.CanEdit = func(ctx *filament.Context) bool { return t.Level(ctx, AreaLeads).Changes() }
		// a member the owner limited works with their own leads
		cfg.SeesAll = func(ctx *filament.Context) bool { return !t.Limited(ctx) }
		if cfg.Users == nil {
			cfg.Users = t.leadUsers
		}
		if cfg.UserName == nil {
			cfg.UserName = t.nameOf
		}
	}
	made := func(c leads.Config) *leads.Screens {
		s, err := leads.New(c)
		if err != nil {
			panic(err) // the app left out something New needs
		}
		return s
	}
	switch kind {
	case partners.Reseller:
		cfg.Offers = func(ctx *filament.Context) ([]leads.Offer, error) {
			pt, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			return resellerOffers(ctx.GoContext(), m, pt)
		}
		cfg.Actions = append(slices.Clip(cfg.Actions), registerAction(m, o))
	case partners.Distributor:
		cfg.Group = cmp.Or(o.Leads.Group, o.NavigationGroup, "Resellers")
		r := cfg
		r.Slug, r.Kind, r.Name, r.Plural, r.Icon = ResellerLeadsSlug, LeadKindReseller, "Future reseller", "Future resellers", "heroicon-building-office"
		r.Receivers, r.OnPass = nil, nil
		r.Messages = leadMessages(m, o) // shops are written to by the reseller who gets them
		cfg.Name, cfg.Plural = "Shop lead", "Shop leads"
		cfg.Currency = nil // the reseller who gets the lead sells
		cfg.Receivers = func(ctx *filament.Context) ([]leads.User, error) {
			pt, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			list, err := o.resellers(ctx, m, pt.ID)
			var out []leads.User
			for _, x := range list {
				if x.TenantID != "" && (x.Status == partners.Active || x.Status == partners.Onboarding) {
					name := x.Name
					if len(x.Areas) > 0 {
						name += " (" + strings.Join(x.Areas, ", ") + ")"
					}
					out = append(out, leads.User{ID: x.TenantID, Name: name})
				}
			}
			return out, err
		}
		return &LeadScreens{Leads: made(cfg), Resellers: made(r)}
	}
	cfg.Messages = leadMessages(m, o)
	return &LeadScreens{Leads: made(cfg)}
}

// addLeads adds a partner's leads to its panel, with who to get back to on
// the dashboard.
func addLeads(p *filament.Panel, m *partners.Manager, o AgentOptions, kind partners.Kind) *LeadScreens {
	s := leadScreens(m, o, kind)
	for _, x := range s.all() {
		x.Screens(p)
		p.Widgets(x.Widget())
	}
	return s
}

func (t *Team) leadUsers(ctx *filament.Context) ([]leads.User, error) {
	list, err := t.people(ctx)
	out := make([]leads.User, len(list))
	for i, c := range list {
		out[i] = leads.User{ID: c.UserID, Name: c.Name}
	}
	return out, err
}

// leadMessage is what a WhatsApp message to a lead starts with.
func leadMessage(_ context.Context, l *talks.Lead) string {
	msg := "Hello " + cmp.Or(l.Contact, l.Name) + ", "
	if l.Offer != "" {
		msg += "here is our offer: " + l.Offer + "."
	}
	return msg
}

// resellerOffers are the plans on sale at the reseller's own prices. A plan
// the reseller has no price for yet isn't there.
func resellerOffers(ctx context.Context, m *partners.Manager, p *partners.Partner) ([]leads.Offer, error) {
	b := m.Billing()
	plans, err := b.Plans(ctx)
	if err != nil {
		return nil, err
	}
	var out []leads.Offer
	for _, pl := range plans {
		if pl.Archived {
			continue
		}
		prices, err := b.Prices(ctx, pl.ID)
		if err != nil {
			return nil, err
		}
		for _, pr := range prices {
			if pr.Archived || p.Mode() != partners.PlatformBills && pr.Collection == billing.CollectGateway {
				continue
			}
			yours := *pr
			switch p.Mode() {
			case partners.PartnerBills:
				if _, _, err := m.Cost(ctx, p, pr, m.Now()); err != nil {
					continue // not sold to this reseller
				}
				if n, ok := p.Prices[pr.ID]; ok {
					yours.Amount = n
				}
			case partners.PartnerPrice:
				h := p.SellPrices[pr.ID]
				i := len(h) - 1
				if i < 0 {
					continue
				}
				yours.Amount, yours.SetupFee = h[i].Amount, h[i].SetupFee
			}
			out = append(out, leads.Offer{ID: pr.ID, Label: pl.Name + ", " + yours.LabelWithSetup(), Amount: yours.Amount, Currency: yours.Currency})
		}
	}
	return out, nil
}

// WinLead closes the lead behind a partner event, so nobody has to: call it
// for partners.EventAttributed (a customer signed up with the partner), and
// for "partners.partner.onboarding" and "partners.partner.active" (a reseller
// joined a distributor). It finds the lead by email address or phone number,
// and returns nil when there is none. What a reseller registered with its
// distributor for them ends too. Who looked after the lead looks after
// the customer from then on.
func WinLead(ctx context.Context, m *partners.Manager, l *talks.Leads, e partners.Event) (*talks.Lead, error) {
	p := e.Partner
	if p == nil {
		return nil, nil
	}
	if a := e.Attribution; a != nil {
		if p.TenantID == "" || m.Billing() == nil {
			return nil, nil
		}
		c, err := m.Billing().CustomerByTenant(ctx, a.TenantID)
		if err != nil {
			if errors.Is(err, billing.ErrNotFound) {
				return nil, nil
			}
			return nil, err
		}
		lead, err := l.Won(ctx, p.TenantID, a.TenantID, "", c.Email)
		if err != nil {
			return nil, err
		}
		if lead == nil {
			return nil, m.WonClaims(ctx, p.ID, "", "", c.Email)
		}
		if err := m.WonClaims(ctx, p.ID, lead.ID, "", c.Email); err != nil {
			return lead, err
		}
		return lead, m.PutFirstInCharge(ctx, p.ID, a.ID, partners.Carer{UserID: lead.UserID})
	}
	if p.ParentID == "" {
		return nil, nil
	}
	d, err := m.Partner(ctx, p.ParentID)
	if err != nil || d.TenantID == "" {
		return nil, err
	}
	lead, err := l.Won(ctx, d.TenantID, p.ID, p.Phone, p.Email)
	if err != nil || lead == nil {
		return lead, err
	}
	return lead, m.PutFirstInCharge(ctx, d.ID, p.ID, partners.Carer{UserID: lead.UserID})
}

// RemindLeads gives send, once a partner, the leads whose follow-up day has
// come, for a message to who looks after each (talks.Lead.UserID). Every day
// chosen is given once: call it as often as you like, such as with RunDue.
func RemindLeads(ctx context.Context, m *partners.Manager, l *talks.Leads, send func(p *partners.Partner, due []*talks.Lead)) error {
	set, err := m.Settings(ctx)
	if err != nil || set.Reminders.Off {
		return err
	}
	var failed error
	err = eachPartner(ctx, m, func(p *partners.Partner) {
		due, err := l.Remind(ctx, p.TenantID)
		failed = errors.Join(failed, err) // one partner's trouble must not stop the others'
		if len(due) > 0 {
			send(p, due)
		}
	})
	return errors.Join(err, failed)
}

// leadTools are the partner's leads for AI apps.
func leadTools(m *partners.Manager, o AgentOptions, to ToolOptions, group string, kind partners.Kind, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	s := leadScreens(m, o, kind)
	if s == nil {
		return nil
	}
	const which = "Which list: customers (shops, the default) or resellers (companies that may become your resellers)"
	props := func(p map[string]mcp.Schema) map[string]mcp.Schema {
		if kind == partners.Distributor {
			p["list"] = mcp.String(which)
		}
		return p
	}
	// open is the list a call is about, for the signed-in partner.
	open := func(ctx context.Context, a mcp.Args) (*filament.Context, *leads.Screens, *mcp.Result) {
		p, err := partnerFor(ctx, o)
		if err != nil || p.Kind != kind {
			r := mcp.Error(errNoPartner.Error())
			return nil, nil, &r
		}
		switch a.String("list") {
		case "", "customers":
			return toolCtx(ctx), s.Leads, nil
		case "resellers":
			if s.Resellers != nil {
				return toolCtx(ctx), s.Resellers, nil
			}
		}
		r := mcp.Error("list is customers or resellers")
		return nil, nil, &r
	}
	stageKeys, stageNames := []string{}, map[string]string{}
	for _, x := range o.Leads.Leads.Stages() {
		stageKeys, stageNames[x.Key] = append(stageKeys, x.Key), x.Label
	}
	item := func(l *talks.Lead) map[string]any {
		it := map[string]any{"id": l.ID, "name": l.Name, "contact": l.Contact, "phone": l.Phone, "email": l.Email, "place": l.Place, "business": l.Business,
			"source": l.Source, "stage": l.Stage, "stage_name": stageNames[l.Stage], "follow_up": l.NextAt, "follow_up_for": l.Next, "why_now": o.Leads.Leads.Due(l),
			"added": l.CreatedAt.Format("2006-01-02")}
		if l.Value > 0 {
			it["worth"], it["currency"] = money(l.Value, l.Currency), l.Currency
		}
		if l.Offer != "" {
			it["offered"] = l.Offer
		}
		if l.Reason != "" {
			it["lost_because"] = l.Reason
		}
		it["passed_on"] = l.PassedTo != ""
		if len(l.Log) > 0 {
			var log []map[string]any
			for _, e := range l.Log[:min(len(l.Log), 5)] {
				log = append(log, map[string]any{"day": e.At.Format("2006-01-02"), "what": e.What, "text": e.Text, "by": e.By})
			}
			it["last_notes"] = log
		}
		return it
	}
	refused := func(err error) (mcp.Result, error) {
		var f *talks.FieldError
		var v *forms.ValidationError
		switch {
		case errors.As(err, &f):
			return mcp.Error("Nothing was changed: " + f.Message + "."), nil
		case errors.As(err, &v):
			for _, msg := range v.Errors {
				return mcp.Error("Nothing was changed: " + msg), nil
			}
		case errors.Is(err, filament.ErrRecordNotFound), errors.Is(err, talks.ErrNotFound):
			return mcp.Error("There is no such lead.", "call leads_list for the ids"), nil
		case errors.Is(err, filament.ErrForbidden):
			return mcp.Error("You may not change leads."), nil
		}
		return mcp.Result{}, err
	}
	tools := []mcp.Tool{
		{
			Name: "leads_list", Title: "List your leads", Group: group, Ability: to.ability(LeadsSlug + ".viewAny"), Allow: allow, Annotations: readOnlyTool,
			Description: "Businesses that may become customers: who they are, the stage of the talks, the next follow-up and the last notes; " +
				"why_now says why someone should get back to them today. Open ones come first, the soonest follow-up at the top. " +
				"Returns {items, next_cursor, total}. Changes nothing.",
			Input: pagingProps(props(map[string]mcp.Schema{
				"due":    mcp.Boolean("Only the ones to get back to now"),
				"stage":  mcp.String("Only this stage: " + strings.Join(stageKeys, ", ")),
				"search": mcp.String("Words in the name, contact, phone, email, place or kind of business"),
			})),
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				page, limit, bad := toolPage(a)
				if bad != nil {
					return *bad, nil
				}
				fc, x, bad := open(ctx, a)
				if bad != nil {
					return *bad, nil
				}
				list, err := x.List(fc)
				if err != nil {
					return mcp.Result{}, err
				}
				q, stage, due := strings.ToLower(strings.TrimSpace(a.String("search"))), a.String("stage"), a.Bool("due")
				list = slices.DeleteFunc(list, func(l *talks.Lead) bool {
					return stage != "" && l.Stage != stage || due && o.Leads.Leads.Due(l) == "" ||
						!strings.Contains(strings.ToLower(strings.Join([]string{l.Name, l.Contact, l.Phone, l.Email, l.Place, l.Business}, " ")), q)
				})
				var items []map[string]any
				for _, l := range pageOf(list, page, limit) {
					items = append(items, item(l))
				}
				return listResult(items, page, limit, len(list)), nil
			},
		},
		{
			Name: "leads_add", Title: "Add a lead", Group: group, Ability: to.change(LeadsSlug + ".create"), Allow: allow, Annotations: changeTool,
			Description: "Writes down a business that may become a customer. It sends nothing to them. Refused when the phone number or email address is on the list already.",
			Input: mcp.Object(props(map[string]mcp.Schema{
				"name":          mcp.String("The business or person"),
				"contact":       mcp.String("Who to ask for"),
				"phone":         mcp.String("Phone number, as the user gave it"),
				"email":         mcp.String("Email address, as the user gave it"),
				"place":         mcp.String("Town or address"),
				"business":      mcp.String("Kind of business, e.g. Grocery"),
				"source":        mcp.String("How they were found, e.g. Visit, Facebook"),
				"worth":         mcp.String("What it is worth when they say yes, e.g. 5000.00, in the partner's currency"),
				"follow_up":     mcp.String("Day to get back to them, YYYY-MM-DD"),
				"follow_up_for": mcp.String("What for, e.g. Show the demo"),
				"note":          mcp.String("What is known about them already"),
			}), "name"),
			Summary: func(a mcp.Args) string { return "Add the lead " + a.String("name") },
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, x, bad := open(ctx, a)
				if bad != nil {
					return *bad, nil
				}
				l := talks.Lead{Name: a.String("name"), Contact: a.String("contact"), Phone: a.String("phone"), Email: a.String("email"), Place: a.String("place"),
					Business: a.String("business"), Source: a.String("source"), NextAt: a.String("follow_up"), Next: a.String("follow_up_for"),
					Log: []talks.Entry{{Text: a.String("note")}}}
				if w := strings.ReplaceAll(strings.TrimSpace(a.String("worth")), ",", ""); w != "" {
					l.Currency = payment.Pick(o.Currency, "USD")
					n, err := strconv.ParseFloat(w, 64)
					if err != nil || math.IsNaN(n) || n < 0 || n > 1e12 {
						return mcp.Error("worth is an amount, e.g. 5000.00"), nil
					}
					l.Value = int64(math.Round(n * math.Pow10(payment.Exponent(l.Currency))))
				}
				added, err := x.Add(fc, l)
				if err != nil {
					return refused(err)
				}
				return mcp.JSON(item(added)), nil
			},
		},
		{
			Name: "leads_note", Title: "Write down a talk with a lead", Group: group, Ability: to.change(LeadsSlug + ".update"), Allow: allow, Annotations: changeTool,
			Description: "Writes down what was said, plans the next follow-up, or moves a lead to another stage (won: they became a customer; lost: they said no). " +
				"It sends nothing to them.",
			Input: mcp.Object(props(map[string]mcp.Schema{
				"id":        mcp.String("id from leads_list"),
				"what":      mcp.String("Call, Visit, Message or Note"),
				"text":      mcp.String("What was said"),
				"follow_up": mcp.String("Day to get back to them, YYYY-MM-DD"),
				"stage":     mcp.String("New stage: " + strings.Join(stageKeys, ", ")),
				"reason":    mcp.String("Why they said no, with the stage lost"),
			}), "id"),
			Summary: func(a mcp.Args) string {
				if st := a.String("stage"); st != "" {
					return "Move a lead to " + cmp.Or(stageNames[st], st)
				}
				return "Write down a talk with a lead"
			},
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, x, bad := open(ctx, a)
				if bad != nil {
					return *bad, nil
				}
				st := a.String("stage")
				if st != "" && stageNames[st] == "" {
					return mcp.Error("stage is one of " + strings.Join(stageKeys, ", ")), nil
				}
				if st == "" && a.String("text") == "" && a.String("what") == "" && a.String("follow_up") == "" {
					return mcp.Error("Nothing to write down: give text, follow_up or stage."), nil
				}
				l, err := x.Note(fc, a.String("id"), a.String("what"), a.String("text"), a.String("follow_up"), st, a.String("reason"))
				if err != nil {
					return refused(err)
				}
				return mcp.JSON(item(l)), nil
			},
		},
	}
	if o.LeadMessages == nil {
		return tools
	}
	list := s.Leads
	if s.Resellers != nil {
		list = s.Resellers // the only ones a distributor writes to
	}
	return append(tools, mcp.Tool{
		Name: "leads_message", Title: "Write one message to many leads", Group: group, Ability: to.change(LeadsSlug + ".update"), Allow: allow, Annotations: changeTool,
		Description: "Writes one message to many leads. It emails those with an email address, 10 minutes later, so that the user can still stop it on the screen Messages to leads. " +
			"For those with only a phone number it prepares WhatsApp messages that the user sends one by one there. " +
			"Show the user the text and who gets it before you call this.",
		Input: mcp.Object(map[string]mcp.Schema{
			"subject":  mcp.String("Subject of the email"),
			"text":     mcp.String("The message. {customer} becomes the name of who gets it"),
			"stages":   mcp.String("Who gets it: stages, with commas between them, of " + strings.Join(stageKeys, ", ")),
			"business": mcp.String("Only this kind of business, as leads_list gives it"),
		}, "subject", "text", "stages"),
		Summary: func(a mcp.Args) string {
			return "Send \"" + a.String("subject") + "\" to the leads in: " + a.String("stages")
		},
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			if p, err := partnerFor(ctx, o); err != nil || p.Kind != kind {
				return mcp.Error(errNoPartner.Error()), nil
			}
			var stages []string
			for st := range strings.SplitSeq(a.String("stages"), ",") {
				if st = strings.TrimSpace(st); st == "" {
					continue
				}
				if stageNames[st] == "" {
					return mcp.Error("stages are some of " + strings.Join(stageKeys, ", ")), nil
				}
				stages = append(stages, st)
			}
			msg, err := list.Message(toolCtx(ctx), a.String("subject"), a.String("text"), stages, a.String("business"))
			if err != nil {
				return refused(err)
			}
			mail, hand := 0, 0
			for _, x := range msg.To {
				if x.State == talks.ToHand {
					hand++
				} else {
					mail++
				}
			}
			return mcp.JSON(map[string]any{"id": msg.ID, "emails": mail, "whatsapp_to_send_by_hand": hand}), nil
		},
	})
}
