package partners

import (
	"context"
	"errors"
	"time"
)

// Trade is what an app implements for resellers and distributors who buy
// goods or services from a business at a discount and sell them on, instead
// of selling the app's own plans (Options.Billing). The engine keeps the
// partners, what each one gets off, their agreements and their sign-in; the
// app keeps the customer account they buy on, its prices and its bills.
//
// With Options.Scope one Manager runs the programs of many businesses.
type Trade interface {
	// Open gives an active partner an account to buy on, at a discount off
	// the normal prices (basis points), and returns its reference. It is
	// called again when the discount changes, and when it failed before, so
	// it must do no harm twice. p.TradeRef is the account of last time.
	Open(ctx context.Context, p *Partner, discount int) (ref string, err error)
	// Close takes the discount off the account of a partner that isn't
	// active any more. What it bought and owes stays.
	Close(ctx context.Context, p *Partner) error
	// Prices are what the partner pays for the business's products.
	Prices(ctx context.Context, p *Partner, search string, page, perPage int) ([]TradePrice, int, error)
	// Bills are the partner's purchases, newest first.
	Bills(ctx context.Context, p *Partner, page, perPage int) ([]TradeBill, int, error)
	// Owed is what the partner still has to pay, by currency.
	Owed(ctx context.Context, p *Partner) (map[string]int64, error)
}

// TradePrice is a product a partner can buy: the normal price and its own.
type TradePrice struct {
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	List     int64  `json:"list"`
	Price    int64  `json:"price"`
	Currency string `json:"currency"`
}

// TradeBill is one purchase of a partner.
type TradeBill struct {
	Ref      string    `json:"ref"`
	At       time.Time `json:"at"`
	Total    int64     `json:"total"`
	Open     int64     `json:"open"`
	Currency string    `json:"currency"`
}

// Trade returns the app's trade hook, or nil.
func (m *Manager) Trade() Trade { return m.trade }

// Discount is what a partner gets off the business's prices now (basis
// points): its own terms, else its tier's.
func (m *Manager) Discount(ctx context.Context, p *Partner) int {
	r, _ := m.ratesFor(ctx, p, nil, "", m.now())
	return r.Monthly
}

// SyncTrade makes a partner's account match its status and discount. It does
// nothing when they match already. The manager calls it on every change, and
// RunDue for the ones that failed.
func (m *Manager) SyncTrade(ctx context.Context, partnerID string) (*Partner, error) {
	if m.trade == nil {
		return nil, nil
	}
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	why, err := m.Restricted(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	open, rate := p.Status == Active && why == "", m.Discount(ctx, p)
	ref := p.TradeRef
	switch {
	case open && (!p.TradeOpen || p.TradeRate != rate || p.TradeError != ""):
		ref, err = m.trade.Open(ctx, p, rate)
	case !open && (p.TradeOpen || p.TradeError != "" && p.TradeRef != ""):
		rate = 0
		err = m.trade.Close(ctx, p)
	default:
		return p, nil
	}
	failed := err
	q, err := change[Partner](ctx, m, kindPartner, p.ID, func(p *Partner) error {
		if failed != nil {
			p.TradeError = cleanErr(failed)
			return nil
		}
		p.TradeRef, p.TradeOpen, p.TradeRate, p.TradeError = ref, open, rate, ""
		return nil
	})
	return q, errors.Join(failed, err)
}

// runTrade is RunDue for a business's own resellers: there are no
// subscriptions, commissions or statements to look at.
func (m *Manager) runTrade(ctx context.Context) (DueResult, error) {
	var r DueResult
	err := m.promoteRates(ctx)
	if err != nil {
		return r, err
	}
	if err = m.eachPartner(ctx, []Status{Active, Suspended, Terminated}, func(p *Partner) error {
		if _, err := m.SyncTrade(ctx, p.ID); err != nil {
			m.log.Error("partners: account of a partner", "partner", p.ID, "error", err)
		}
		return nil
	}); err != nil {
		return r, err
	}
	r.Reminders, err = m.SendReminders(ctx)
	return r, err
}

// tradeSteps is the checklist of a business's own resellers unless staff
// chose steps: only what they must agree to.
func tradeSteps() []Step {
	return []Step{{Key: StepAgreement, Label: "Accept the partner agreement", Required: true}}
}

// ready reports whether who uses the invitation needs no review: the
// business itself chose them and their discount.
func (m *Manager) ready(i *Invite) bool {
	return m.trade != nil && (i.ParentID == "" || i.Approved)
}
