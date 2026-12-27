package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/sales"
	"github.com/hmmdlthf/golaravel/pkg/brandkit"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/payment"
	papers "github.com/hmmdlthf/golaravel/pkg/sales"
)

// Sales: the quotes and invoices a partner writes for its own work, such as
// setup, training or a printer. They have nothing to do with the platform's
// own bills. The owner of a paper is the partner's org (TenantID).

// what comes before the id in papers.Customer.ID
const (
	saleLead     = "lead:"
	saleCustomer = "customer:"
	saleReseller = "reseller:"
)

// addSales adds a partner's quotes and invoices to its panel
// (AgentOptions.Sales), with who still has to pay on the dashboard.
func addSales(p *filament.Panel, m *partners.Manager, o AgentOptions, l *LeadScreens) *sales.Screens {
	if o.Sales == nil {
		return nil
	}
	cfg := *o.Sales
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "My sales")
	cfg.Owner = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	if cfg.Business == nil {
		cfg.Business = func(ctx context.Context, owner string) (brandkit.Business, error) {
			pt, err := m.PartnerByTenant(ctx, owner)
			if err != nil {
				return brandkit.Business{}, err
			}
			return StudioBusiness(pt), nil
		}
	}
	if cfg.Customers == nil {
		cfg.Customers = func(ctx *filament.Context) ([]sales.Customer, error) {
			pt, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			return saleCustomers(ctx, m, o, pt, l)
		}
	}
	if cfg.Offers == nil {
		cfg.Offers = func(ctx *filament.Context) ([]string, error) {
			pt, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			list, err := m.PlanOffers(ctx.GoContext(), pt)
			out := make([]string, len(list))
			for i, x := range list {
				yours := *x.Price
				yours.Amount, yours.SetupFee = x.Amount, x.SetupFee
				out[i] = x.Plan.Name + ", " + yours.LabelWithSetup()
			}
			return out, err
		}
	}
	if t := o.Team; t != nil {
		cfg.CanSee = func(ctx *filament.Context) bool { return t.Level(ctx, AreaSales).Sees() }
		cfg.CanEdit = func(ctx *filament.Context) bool { return t.Level(ctx, AreaSales).Changes() }
		if cfg.UserName == nil {
			cfg.UserName = t.nameOf
		}
	}
	if o.Leads != nil {
		then := cfg.OnQuote
		cfg.OnQuote = func(ctx context.Context, owner string, q *papers.Quote) {
			QuoteOnLead(ctx, o.Leads.Leads, owner, q)
			if then != nil {
				then(ctx, owner, q)
			}
		}
	}
	s, err := sales.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	s.Screens(p)
	p.Widgets(s.Widget())
	return s
}

// nameOf is what the signed-in user is called.
func (t *Team) nameOf(ctx *filament.Context) string {
	id := ctx.User().GetAuthIdentifier()
	users, _ := t.leadUsers(ctx)
	for _, u := range users {
		if u.ID == id {
			return u.Name
		}
	}
	return actor(ctx.GoContext())
}

// saleCustomers are who a partner can choose on a paper: a reseller's
// customers, a distributor's resellers, and the leads the user sees. An
// agent's customers aren't there, because an agent sees no names.
func saleCustomers(ctx *filament.Context, m *partners.Manager, o AgentOptions, p *partners.Partner, l *LeadScreens) ([]sales.Customer, error) {
	var out []sales.Customer
	var errs []error
	care := o.care(ctx)
	switch p.Kind {
	case partners.Reseller:
		for page := 1; ; page++ {
			list, _, err := m.ResellerCustomers(ctx.GoContext(), p.ID, page, 200)
			for _, x := range list {
				if c := x.Customer; c != nil && care.Has(x.Attribution.ID) {
					out = append(out, sales.Customer{Group: "Customer", Customer: papers.Customer{ID: saleCustomer + c.TenantID, Name: c.Name, Email: c.Email,
						Address: c.Address, TaxID: c.TaxID}})
				}
			}
			if errs = append(errs, err); err != nil || len(list) < 200 {
				break
			}
		}
	case partners.Distributor:
		list, err := o.resellers(ctx, m, p.ID)
		errs = append(errs, err)
		for _, x := range list {
			out = append(out, sales.Customer{Group: "Reseller", Customer: papers.Customer{ID: saleReseller + x.ID, Name: x.Name, Email: x.Email, Phone: x.Phone,
				Address: x.Address, TaxID: x.TaxID}})
		}
	}
	for _, s := range l.all() {
		list, err := s.List(ctx)
		errs = append(errs, err)
		for _, x := range list {
			if x.Open() {
				out = append(out, sales.Customer{Group: "Lead", Customer: papers.Customer{ID: saleLead + x.ID, Name: x.Name, Email: x.Email, Phone: x.Phone, Address: x.Place}})
			}
		}
	}
	return out, errors.Join(errs...)
}

// QuoteOnLead writes on a partner's lead what became of a quote for it: sent
// (the lead moves on to "offer"), or what they answered. The panel does it
// for what happens there; call it from papers.SiteOptions.OnAnswer too.
func QuoteOnLead(ctx context.Context, l *talks.Leads, owner string, q *papers.Quote) {
	id, ok := strings.CutPrefix(q.Customer.ID, saleLead)
	if !ok {
		return
	}
	lead, err := l.Lead(ctx, owner, id)
	if err != nil || !lead.Open() {
		return // deleted or closed since
	}
	amount := payment.FormatMoney(q.Sums.Total, q.Currency)
	switch q.Status {
	case papers.Sent:
		offer := "Quote " + q.Number + ", " + amount
		if q.Plus != "" {
			offer += " and " + q.Plus
		}
		if offer == lead.Offer {
			return // sent again
		}
		// what the plan is worth stays; the quote is for the partner's own work
		_, _ = l.Offer(ctx, owner, id, q.By, offer, 0, "")
	case papers.Accepted:
		_, _ = l.Note(ctx, owner, id, cmp.Or(q.AnswerBy, q.By), "Quote", "Said yes to quote "+q.Number+", "+amount, "")
	case papers.Declined:
		text := "Said no to quote " + q.Number
		if q.Reason != "" {
			text += ": " + q.Reason
		}
		_, _ = l.Note(ctx, owner, id, cmp.Or(q.AnswerBy, q.By), "Quote", text, "")
	}
}

// RunSales writes the invoices that repeat and are due, for every partner,
// and brings their books up to date. made gets a partner's new drafts, such as
// to tell it to send them. Call it every hour or so.
func RunSales(ctx context.Context, m *partners.Manager, s *papers.Sales, made func(p *partners.Partner, drafts []*invoice.Invoice)) error {
	var failed error
	err := eachPartner(ctx, m, func(p *partners.Partner) {
		drafts, err := s.Run(ctx, p.TenantID)
		failed = errors.Join(failed, err) // one partner's trouble must not stop the others'
		if len(drafts) > 0 && made != nil {
			made(p, drafts)
		}
	})
	return errors.Join(err, failed)
}
