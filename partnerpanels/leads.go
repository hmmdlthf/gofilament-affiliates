package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/leadtools"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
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
	// open is the list a call is about, for the signed-in partner.
	open := func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (*filament.Context, *leads.Screens, *mcp.Result) {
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
	cfg := leadtools.Config{Leads: o.Leads.Leads, Open: open, Group: group, View: to.ability(LeadsSlug + ".viewAny"), Create: to.change(LeadsSlug + ".create"),
		Update: to.change(LeadsSlug + ".update"), Allow: allow, Currency: func(*filament.Context) string { return payment.Pick(o.Currency, "USD") }}
	if kind == partners.Distributor {
		cfg.Args = map[string]mcp.Schema{"list": mcp.String("Which list: customers (shops, the default) or resellers (companies that may become your resellers)")}
	}
	if o.LeadMessages != nil {
		cfg.Writes = func(ctx context.Context, _ *mcp.Caller) (*filament.Context, *leads.Screens, *mcp.Result) {
			p, err := partnerFor(ctx, o)
			if err != nil || p.Kind != kind {
				r := mcp.Error(errNoPartner.Error())
				return nil, nil, &r
			}
			if s.Resellers != nil {
				return toolCtx(ctx), s.Resellers, nil // the only ones a distributor writes to
			}
			return toolCtx(ctx), s.Leads, nil
		}
	}
	return leadtools.Tools(cfg)
}
