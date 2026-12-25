// Package partnerpanels has the GoFilament screens of the partner programs
// (package partners):
//
//   - PartnersAdmin for the staff who run the programs: applications,
//     partners, tiers, agreements, commissions, payouts and settings.
//   - Agent, Reseller and Distributor for the partners' own panels.
//   - CustomerPartner for the customers' panel: "Your partner".
//   - WhiteLabel for partners' brands, and TreeBilling for invoices between
//     the levels of a tree of accounts (package treebill).
//   - AgentTools, ResellerTools and DistributorTools for AI connectors.
//
// They are ordinary resources and widgets, so the web panel and the Flutter
// admin show them alike. The affiliate engine's screens are in package
// panels.
package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

const timeLayout = "2006-01-02"

// Group is the navigation group of the tree billing screens when
// TreeBillingOptions names none.
var Group = "Billing"

// CustomerOptions configure the customers' own screens (CustomerPartner).
type CustomerOptions struct {
	// TenantOf is the customer the request is for; default the panel's
	// tenant (ctx.Tenant()).
	TenantOf func(ctx *filament.Context) string
	// NavigationGroup of the screens; default "Billing".
	NavigationGroup string
}

// truthy reads a toggle: true from JSON, "1", "true" or "on" from a web form.
func truthy(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	switch strings.ToLower(str(v)) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func plainErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, p := range []string{"saas: not allowed in this status: ", "saas: invalid: ", "saas: ", "payment: ", "invoice: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	return errors.New(msg)
}

func actor(ctx context.Context) string {
	if fc := filament.FromContext(ctx); fc != nil && fc.User() != nil {
		if u, ok := fc.User().(interface{ GetEmail() string }); ok && u.GetEmail() != "" {
			return u.GetEmail()
		}
		return fc.User().GetAuthIdentifier()
	}
	return "staff"
}

func moneyList(by map[string]int64) string {
	curs := make([]string, 0, len(by))
	for c := range by {
		curs = append(curs, c)
	}
	sort.Strings(curs)
	var parts []string
	for _, c := range curs {
		parts = append(parts, payment.FormatMoney(by[c], c))
	}
	if len(parts) == 0 {
		return "–"
	}
	return strings.Join(parts, ", ")
}

func pageOf[T any](rows []T, page, perPage int) []T {
	if perPage <= 0 {
		return rows
	}
	if page < 1 {
		page = 1
	}
	from := (page - 1) * perPage
	if from >= len(rows) {
		return nil
	}
	return rows[from:min(from+perPage, len(rows))]
}

// priceOptions lists the prices a subscription can move to (public plans
// only for customers).
func priceOptions(b billing.Service, publicOnly bool) forms.OptionsFunc {
	return func(ctx context.Context) []forms.Option {
		plans, _ := b.Plans(ctx)
		var out []forms.Option
		for _, pl := range plans {
			if pl.Archived || (publicOnly && !pl.Public) {
				continue
			}
			prices, _ := b.Prices(ctx, pl.ID)
			for _, pr := range prices {
				if !pr.Archived {
					out = append(out, forms.Option{Value: pr.ID, Label: pl.Name + " · " + pr.LabelWithSetup()})
				}
			}
		}
		return out
	}
}

var statusLabels = map[string]string{"incomplete": "Incomplete", "trialing": "Trial", "active": "Active", "past_due": "Past due",
	"canceled": "Canceled", "ended": "Ended", "none": "No plan"}

var invoiceStatusColors = map[string]string{"draft": "gray", "open": "warning", "paid": "success", "void": "gray", "uncollectible": "danger"}

var invoiceStatusLabels = map[string]string{"draft": "Draft", "open": "Open", "paid": "Paid", "void": "Void", "uncollectible": "Uncollectible"}

// subscriptionView is a customer's subscription as its partner sees it.
type subscriptionView struct {
	*billing.Subscription
	CustomerName string
	PlanName     string
	AddonsText   string
	PriceText    string
	PeriodText   string
	Renews       string
	PendingText  string
	PayLink      string
}

func subscriptionRow(ctx context.Context, b billing.Service, s *billing.Subscription) *subscriptionView {
	row := &subscriptionView{Subscription: s}
	if c, err := b.Customer(ctx, s.CustomerID); err == nil {
		row.CustomerName = payment.Pick(c.Name, c.TenantID)
	}
	if p, err := b.Plan(ctx, s.PlanID); err == nil {
		row.PlanName = p.Name
	}
	if len(s.Addons) > 0 {
		names := make([]string, 0, len(s.Addons))
		for _, k := range s.Addons {
			names = append(names, billing.AddonName(ctx, b, k))
		}
		row.AddonsText = strings.Join(names, ", ")
	}
	if pr, err := b.Price(ctx, s.PriceID); err == nil {
		row.PriceText = pr.Label()
		if pr.PerSeat {
			row.PriceText += fmt.Sprintf(" × %d", s.Quantity)
		}
	}
	if !s.CurrentPeriodEnd.IsZero() {
		row.PeriodText = s.CurrentPeriodStart.Format(timeLayout) + " – " + s.CurrentPeriodEnd.Format(timeLayout)
		if s.Status.Live() {
			switch {
			case s.CancelAtPeriodEnd:
				row.Renews = "Ends " + s.CurrentPeriodEnd.Format(timeLayout)
			case s.Status == billing.Trialing:
				row.Renews = "Trial ends " + s.CurrentPeriodEnd.Format(timeLayout)
			default:
				row.Renews = "Renews " + s.CurrentPeriodEnd.Format(timeLayout)
			}
		}
	}
	if s.PendingPriceID != "" {
		if pr, err := b.Price(ctx, s.PendingPriceID); err == nil {
			name := ""
			if p, err := b.Plan(ctx, pr.PlanID); err == nil {
				name = p.Name + " · "
			}
			row.PendingText = "Changes to " + name + pr.Label()
			if s.PendingPaymentSubID != "" {
				row.PendingText += " once the new checkout is finished"
			} else {
				row.PendingText += " at the next renewal"
			}
		}
	}
	if (s.Status == billing.PastDue || s.Status == billing.Incomplete) && s.LatestInvoiceID != "" && s.Collection != billing.CollectGateway {
		row.PayLink = b.PayLink(s.LatestInvoiceID)
	}
	return row
}
