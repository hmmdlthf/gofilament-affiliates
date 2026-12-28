package partners

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Custom agents (an Agent with BillingMode PartnerPrice) choose what the
// customers they bring pay, from the platform's price up. The platform bills
// that price and pays a commission on it, so everything about commissions
// (holds, the earning window, clawbacks, payouts) works as for any agent.
//
// What the platform keeps of a price is its own price less the commission a
// regular agent earns on it. A custom agent earns what is above that, up to
// a share of the price (the cap): with a price of 2,500 and a 20% commission
// 2,000 is kept, so selling at 10,000 earns 8,000, or 6,500 with a cap of
// 65%. At the platform's own price both kinds earn the same.
//
// An agent whose rate on setup fees is 100% keeps them whole, so it sets them
// too (SetAgentPrice): any amount, below the platform's as well.
//
// What is kept is the platform's business: it is never part of what a
// partner is shown, and callers must not send it to one.

// DefaultCustomAgentCap is the most of its price a custom agent earns unless
// staff set something else (basis points).
const DefaultCustomAgentCap = 6500

// OwnPrices reports whether p is an agent that sets its own prices.
func (p *Partner) OwnPrices() bool { return p.Kind == Agent && p.Mode() == PartnerPrice }

// CustomAgentCap is the most of its price p earns, in basis points: its own
// maximum, else the general one.
func (m *Manager) CustomAgentCap(ctx context.Context, p *Partner) int {
	if p != nil && p.MaxRate > 0 {
		return p.MaxRate
	}
	if set, err := m.Settings(ctx); err == nil {
		return set.CustomAgentCap
	}
	return DefaultCustomAgentCap
}

// CustomAgentPublic reports whether people can apply to be a custom agent on
// their own, and the most of its price a new one earns (basis points).
func (m *Manager) CustomAgentPublic(ctx context.Context) (maxRate int, ok bool, err error) {
	set, err := m.Settings(ctx)
	if err != nil {
		return 0, false, err
	}
	return set.CustomAgentCap, set.CustomAgentPublic && m.Enabled(Agent) && !set.Paused[Agent], nil
}

// CustomAgentEarns is what a new custom agent earns each period a customer
// pays amount for price, a price of planID: on the program's rates, for as
// long as a regular agent earns. Below the platform's price is an error.
func (m *Manager) CustomAgentEarns(ctx context.Context, planID string, price *billing.Price, amount int64) (int64, error) {
	p := &Partner{Kind: Agent, BillingMode: PartnerPrice}
	if t, err := m.lowestTier(ctx, Agent); err == nil {
		p.TierID = t.ID
	}
	if planID == "" && price != nil {
		planID = price.PlanID
	}
	return m.earnsAt(ctx, p, planID, price, amount)
}

// AgentEarns is what custom agent p earns now each period a customer pays
// amount for price, before the hold.
func (m *Manager) AgentEarns(ctx context.Context, p *Partner, price *billing.Price, amount int64) (int64, error) {
	return m.earnsAt(ctx, p, price.PlanID, price, amount)
}

func (m *Manager) earnsAt(ctx context.Context, p *Partner, planID string, price *billing.Price, amount int64) (int64, error) {
	if price == nil {
		return 0, fmt.Errorf("%w: a price is required", ErrInvalid)
	}
	if amount < price.Amount {
		return 0, errBelowList(price)
	}
	prog, _ := m.programOf(ctx, p)
	r, ok := m.ratesFor(ctx, p, prog, planID, m.now())
	if !ok {
		return 0, fmt.Errorf("%w: no commission is paid on this plan", ErrInvalid)
	}
	kept := price.Amount - r.on(price.Amount, price.Currency)
	return ownPriceEarns(amount, kept, r.on(amount, price.Currency), m.CustomAgentCap(ctx, p)), nil
}

func errBelowList(price *billing.Price) error {
	return fmt.Errorf("%w: the price can't be below our price of %s", ErrInvalid, payment.FormatMoney(price.Amount, price.Currency))
}

// allSetup reports whether the rates leave the platform nothing of a setup fee.
func (r Rates) allSetup() bool { return !r.Flat && r.Setup == 10000 }

// SetsSetupFee reports whether p is a custom agent that sets the setup fee of
// price: it does while it earns all of it.
func (m *Manager) SetsSetupFee(ctx context.Context, p *Partner, price *billing.Price) bool {
	if !p.OwnPrices() || price.Collection == billing.CollectGateway {
		return false
	}
	prog, _ := m.programOf(ctx, p)
	r, ok := m.ratesFor(ctx, p, prog, price.PlanID, m.now())
	return ok && r.allSetup()
}

// AgentSetupFee is the setup fee a new customer that comes by agent p's link
// or code pays for price now, and whether p set it (else it is the platform's).
func (m *Manager) AgentSetupFee(ctx context.Context, p *Partner, price *billing.Price) (fee int64, own bool) {
	if h := p.SellPrices[price.ID]; len(h) > 0 && h[len(h)-1].OwnSetupFee && m.SetsSetupFee(ctx, p, price) {
		return h[len(h)-1].SetupFee, true
	}
	return price.SetupFee, false
}

// setupFeeFor is the setup fee agent p had set for price when s began. A
// customer never owes one that was set or raised after it signed up.
func setupFeeFor(p *Partner, s *billing.Subscription, price *billing.Price, at time.Time) (fee int64, own bool) {
	if !s.CreatedAt.IsZero() {
		at = s.CreatedAt
	}
	for _, st := range p.SellPrices[price.ID] {
		if !st.At.After(at) {
			fee, own = st.SetupFee, st.OwnSetupFee
		}
	}
	return fee, own
}

// on is what the rates earn on a monthly amount.
func (r Rates) on(amount int64, currency string) int64 {
	if !r.Flat {
		return share(amount, int64(r.Monthly), 10000)
	}
	if amount <= 0 || r.Currency != currency {
		return 0
	}
	return min(r.MonthlyAmount, amount)
}

// ownPriceEarns is what a custom agent earns when a customer paid amount and
// the platform keeps kept of it: what is above kept, at most maxRate of the
// amount, and never less than regular, what a regular agent earns on it.
func ownPriceEarns(amount, kept, regular int64, maxRate int) int64 {
	if amount <= 0 {
		return 0
	}
	return min(max(min(amount-kept, share(amount, int64(maxRate), 10000)), regular), amount)
}

// customAgentPricer bills a customer that came by a custom agent's link or
// code at the agent's price. What it hasn't priced above the platform's is
// billed as for anyone, offers included, and an offer the customer holds
// runs its months first. The setup fee stays the platform's unless the agent
// earns all of it and set its own.
func (m *Manager) customAgentPricer(ctx context.Context, p *Partner, a *Attribution, s *billing.Subscription, price *billing.Price, at time.Time) (billing.PriceOverride, bool) {
	if _, held := s.Offer.PriceAt(price.ID, at); held {
		return billing.PriceOverride{}, false
	}
	amount, fee := price.Amount, price.SetupFee
	if sp, ok := m.SellPriceAt(ctx, p, s, price, at); ok {
		amount = max(amount, sp.Amount)
	}
	own, ownFee := setupFeeFor(p, s, price, at)
	if amount == price.Amount && !ownFee {
		return billing.PriceOverride{}, false
	}
	prog, err := m.Program(ctx, a.ProgramID)
	if err != nil {
		prog, _ = m.programOf(ctx, p)
	}
	r, ok := m.ratesFor(ctx, p, prog, price.PlanID, at)
	if !ok {
		return billing.PriceOverride{}, false // the plan earns it nothing
	}
	if ownFee && r.allSetup() {
		fee = own
	} else if amount == price.Amount {
		return billing.PriceOverride{}, false
	}
	return billing.PriceOverride{Amount: amount, SetupFee: fee, Cost: price.Amount - r.on(price.Amount, price.Currency),
		Note: "Price agreed with your partner, " + p.Name + "."}, true
}

// ownPriceEarned is what a paid invoice of a customer that came for a custom
// agent's prices earns it, setup fees apart. Lines at its prices are tagged
// with what the platform keeps; of the others (its unpriced plans, add-ons,
// credits) the platform keeps all but the regular commission.
func (m *Manager) ownPriceEarned(ctx context.Context, p *Partner, r Rates, inv *invoice.Invoice) int64 {
	var sold, kept int64
	for _, l := range inv.Lines {
		if l.Meta["fee"] == billing.FeeSetup {
			continue
		}
		sold += l.Net
		if v, err := strconv.ParseInt(l.Meta[billing.LineCost], 10, 64); err == nil {
			kept += v
		} else if r.Flat {
			kept += l.Net
		} else {
			kept += l.Net - share(l.Net, int64(r.Monthly), 10000)
		}
	}
	paid := min(inv.AmountPaid, inv.Total)
	sold, kept = share(sold, paid, inv.Total), share(kept, paid, inv.Total)
	return ownPriceEarns(sold, kept, r.on(sold, inv.Currency), m.CustomAgentCap(ctx, p))
}

// Referrer is the agent whose code brings a new customer now (clicked is when
// its link was opened, zero for a typed code), as Attribute would credit it
// apart from who the customer is; nil when the code brings none.
func (m *Manager) Referrer(ctx context.Context, code string, clicked time.Time) *Partner {
	_, p, _, err := m.referrer(ctx, code, clicked)
	if err != nil {
		return nil
	}
	return p
}

// AgentPrice is what a new customer that comes by agent p's link or code
// pays for price now: its own price, or the platform's when it set none.
func (m *Manager) AgentPrice(p *Partner, price *billing.Price) int64 {
	if h := p.SellPrices[price.ID]; p.OwnPrices() && price.Collection != billing.CollectGateway && len(h) > 0 {
		return max(h[len(h)-1].Amount, price.Amount)
	}
	return price.Amount
}

// SetAgentPrice sets what the customers of custom agent partnerID pay for a
// price: amount per period, not below the platform's, and the one-time setup
// fee, before tax. A nil setupFee is the platform's; only an agent that earns
// all of a setup fee sets its own (SetsSetupFee), and it is for customers who
// sign up from now on.
func (m *Manager) SetAgentPrice(ctx context.Context, partnerID, priceID string, amount int64, setupFee *int64, by string) (*Partner, error) {
	p, price, err := m.sellable(ctx, partnerID, priceID)
	if err != nil {
		return nil, err
	}
	if p.Kind != Agent {
		return nil, fmt.Errorf("%w: only agents have these prices", ErrInvalid)
	}
	return m.setAgentPrice(ctx, p, price, amount, setupFee, by)
}

func (m *Manager) setAgentPrice(ctx context.Context, p *Partner, price *billing.Price, amount int64, setupFee *int64, by string) (*Partner, error) {
	prog, _ := m.programOf(ctx, p)
	if _, ok := m.ratesFor(ctx, p, prog, price.PlanID, m.now()); !ok {
		return nil, fmt.Errorf("%w: your program doesn't pay on this plan", ErrInvalid)
	}
	if amount < price.Amount {
		return nil, errBelowList(price)
	}
	step := SellPrice{Amount: amount, SetupFee: price.SetupFee, At: m.now(), By: by}
	if setupFee != nil {
		if *setupFee < 0 {
			return nil, fmt.Errorf("%w: a setup fee can't be negative", ErrInvalid)
		}
		if !m.SetsSetupFee(ctx, p, price) {
			return nil, fmt.Errorf("%w: the setup fee is ours", ErrInvalid)
		}
		step.SetupFee, step.OwnSetupFee = *setupFee, true
	}
	return m.addSellPrice(ctx, p, price, step)
}

// SetAgentMaxRate sets the most of its price agent partnerID earns when it
// sets its own prices (basis points); 0 follows the general setting. It
// applies to invoices paid from now on.
func (m *Manager) SetAgentMaxRate(ctx context.Context, partnerID string, maxRate int, by string) (*Partner, error) {
	if !validRate(maxRate) {
		return nil, fmt.Errorf("%w: a maximum is 0–100%%", ErrInvalid)
	}
	return m.UpdatePartner(ctx, partnerID, by, func(p *Partner) error {
		if p.Kind != Agent {
			return fmt.Errorf("%w: only agents have a maximum", ErrInvalid)
		}
		if p.MaxRate == maxRate {
			return nil
		}
		p.MaxRate = maxRate
		text := "Most it earns of its own price: " + pct(maxRate)
		if maxRate == 0 {
			text = "Most it earns of its own price: the general setting"
		}
		p.log(m.now(), by, text)
		return nil
	})
}

// ownSetupText says that a custom agent sets the setup fee.
const ownSetupText = " You also set the one-time setup fee and keep all of it."

// ownPriceText says what a custom agent earns, without how it is worked out.
func ownPriceText(maxRate int) string {
	return "the price your customers pay, from our normal price up. The higher your price, the more of it you earn, up to " +
		pct(maxRate) + "."
}
