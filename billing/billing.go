// Package billing is the contract between the partner programs (package
// partners) and the app's recurring billing: plans, prices, customers,
// subscriptions and what the programs call on them.
//
// gofilament-saas implements it (*saas.Billing is a Service, and its Price,
// Customer and Subscription are these types), so an app with it passes its
// billing as it is. An app with other billing implements Service itself.
package billing

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/invoice"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Errors a Service returns, wrapped or not.
var (
	// ErrNotFound: a plan, price, customer or subscription that does not
	// exist.
	ErrNotFound = errors.New("saas: not found")
	// ErrInvalid: malformed input.
	ErrInvalid = errors.New("saas: invalid")
	// ErrStatus: the subscription's status doesn't allow the change.
	ErrStatus = errors.New("saas: not allowed in this status")
)

// Interval is how often a price bills.
type Interval string

const (
	Monthly Interval = "month"
	Yearly  Interval = "year"
)

// Collection is how a subscription is paid.
type Collection string

const (
	// CollectCard: the customer saves a card; the billing run invoices and
	// charges it every period. Plan changes are prorated.
	CollectCard Collection = "card"
	// CollectGateway: the gateway runs the subscription (Stripe Billing,
	// PayPal, PayHere Recurring); each renewal becomes a paid invoice. Plan
	// changes take effect at the next renewal.
	CollectGateway Collection = "gateway"
	// CollectInvoice: invoices are sent and paid by any means (bank
	// transfer, a pay link); nothing is charged automatically.
	CollectInvoice Collection = "invoice"
)

// Plan is what is sold: "starter", "pro". Its features are applied to the
// tenants subscribed to it through golaravel's features plan layer.
type Plan struct {
	ID          string `json:"id"`
	Key         string `json:"key"` // unique, used as the features plan key
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Features are feature key → value, checked against the features
	// manager when saved.
	Features map[string]any `json:"features,omitempty"`
	// Public plans are offered to customers; others are assigned by staff.
	Public bool `json:"public"`
	// Archived plans can't be chosen any more; existing subscribers keep
	// them.
	Archived  bool      `json:"archived"`
	TrialDays int       `json:"trial_days,omitempty"`
	Sort      int       `json:"sort"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

// Price is what a plan costs in one currency and interval.
type Price struct {
	ID            string     `json:"id"`
	PlanID        string     `json:"plan_id"`
	Currency      string     `json:"currency"`
	Amount        int64      `json:"amount"` // per unit and period, minor units
	Interval      Interval   `json:"interval"`
	IntervalCount int        `json:"interval_count"`
	Collection    Collection `json:"collection"`
	// GatewayID is the gateway that collects it (a card gateway for
	// CollectCard, the subscription gateway for CollectGateway). Empty uses
	// Options.GatewayID.
	GatewayID string `json:"gateway_id,omitempty"`
	// PerSeat prices multiply by the subscription's quantity.
	PerSeat bool `json:"per_seat,omitempty"`
	// SetupFee is charged once per customer (minor units, in Currency), on
	// the first invoice of its first subscription; an upgrade to a price
	// with a higher fee charges the difference. Gateway-run prices can't
	// have one.
	SetupFee  int64     `json:"setup_fee,omitempty"`
	Archived  bool      `json:"archived"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

// Label is "USD 29.00 / month".
func (p *Price) Label() string {
	every := string(p.Interval)
	if p.IntervalCount > 1 {
		every = strconv.Itoa(p.IntervalCount) + " " + every + "s"
	}
	s := payment.FormatMoney(p.Amount, p.Currency) + " / " + every
	if p.PerSeat {
		s += " per seat"
	}
	return s
}

// SetupLabel is "+ $250.00 setup" for a price with a setup fee, else "".
func (p *Price) SetupLabel() string {
	if p.SetupFee <= 0 {
		return ""
	}
	return "+ " + payment.FormatMoney(p.SetupFee, p.Currency) + " setup"
}

// LabelWithSetup is Label followed by SetupLabel.
func (p *Price) LabelWithSetup() string {
	if s := p.SetupLabel(); s != "" {
		return p.Label() + " " + s
	}
	return p.Label()
}

// LineCosts are the LineCost and LineUpstream of an amount.
type LineCosts struct {
	Cost     int64 `json:"cost,omitempty"`
	Upstream int64 `json:"upstream,omitempty"`
}

// Customer is the billing side of one tenant.
type Customer struct {
	ID string `json:"id"`
	// TenantID is the gofilament tenant the customer pays for. Unique.
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Country  string `json:"country,omitempty"`
	Address  string `json:"address,omitempty"`
	TaxID    string `json:"tax_id,omitempty"`
	Currency string `json:"currency,omitempty"`
	// PaymentMethodID is the saved card card-billed subscriptions charge.
	PaymentMethodID string `json:"payment_method_id,omitempty"`
	// Credit is money owed to the customer per currency (from downgrades),
	// taken off the next invoices.
	Credit map[string]int64 `json:"credit,omitempty"`
	// CreditCosts is how much of Credit, per currency, was the seller's
	// cost (LineCosts of the lines it came from): taking the credit off an
	// invoice takes those costs back in proportion, so a reseller gives back
	// its share of the credit, not the platform.
	CreditCosts map[string]LineCosts `json:"credit_costs,omitempty"`
	// SetupCharged is the setup fee already charged per currency (on
	// invoices that weren't voided): a later subscription or upgrade pays
	// only what a higher fee adds. SetupLastActive is when the customer was
	// last invoiced; a new subscription more than Options.SetupWindow after
	// it pays the setup fee again.
	SetupCharged    map[string]int64 `json:"setup_charged,omitempty"`
	SetupLastActive time.Time        `json:"setup_last_active,omitzero"`
	// OwnedAddons are the one-time add-ons paid for, by key, with when. They
	// stay through plan changes and new subscriptions.
	OwnedAddons map[string]time.Time `json:"owned_addons,omitempty"`
	Meta        map[string]string    `json:"meta,omitempty"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
	Version     int                  `json:"version"`
}

// Status is where a subscription stands.
type Status string

const (
	// Incomplete: waiting for the first payment (a gateway checkout, or a
	// card that has to be saved first).
	Incomplete Status = "incomplete"
	// Trialing: in the free trial.
	Trialing Status = "trialing"
	// Active: paid up.
	Active Status = "active"
	// PastDue: a renewal failed; retries are scheduled (dunning). The
	// tenant keeps its features during the grace period.
	PastDue Status = "past_due"
	// Canceled: ended early, or after dunning gave up.
	Canceled Status = "canceled"
	// Ended: ran to the end after a cancel at period end.
	Ended Status = "ended"
)

// Live reports whether the subscription gives the tenant its plan.
func (s Status) Live() bool { return s == Trialing || s == Active || s == PastDue }

// Subscription is a customer's subscription to a plan's price.
type Subscription struct {
	ID         string     `json:"id"`
	CustomerID string     `json:"customer_id"`
	TenantID   string     `json:"tenant_id"`
	PlanID     string     `json:"plan_id"`
	PriceID    string     `json:"price_id"`
	Addons     []string   `json:"addons,omitempty"`
	Quantity   int        `json:"quantity"`
	Status     Status     `json:"status"`
	Collection Collection `json:"collection"`
	Currency   string     `json:"currency"`

	CurrentPeriodStart time.Time `json:"current_period_start"`
	CurrentPeriodEnd   time.Time `json:"current_period_end"`
	TrialEnd           time.Time `json:"trial_end,omitzero"`

	// CancelAtPeriodEnd ends the subscription when the period ends.
	CancelAtPeriodEnd bool      `json:"cancel_at_period_end,omitempty"`
	CanceledAt        time.Time `json:"canceled_at,omitzero"`
	EndedAt           time.Time `json:"ended_at,omitzero"`
	CancelReason      string    `json:"cancel_reason,omitempty"`

	// PendingPriceID and PendingQuantity take effect at the next renewal
	// (a downgrade, or any change of a gateway-run subscription).
	PendingPriceID  string `json:"pending_price_id,omitempty"`
	PendingQuantity int    `json:"pending_quantity,omitempty"`

	// LatestInvoiceID is the invoice of the current period.
	LatestInvoiceID string `json:"latest_invoice_id,omitempty"`
	// PaymentSubscriptionID is the pkg/payment subscription of a
	// gateway-run subscription.
	PaymentSubscriptionID string `json:"payment_subscription_id,omitempty"`
	// PendingPaymentSubID is the replacement gateway subscription of a plan
	// change, until its checkout is finished.
	PendingPaymentSubID string `json:"pending_payment_sub_id,omitempty"`
	// BilledTo is the partner that pays for the subscription (a reseller
	// that bills its customers itself). Such subscriptions never invoice the
	// customer: each period fires EventPeriodStarted and plan changes fire
	// EventPlanChanged, and the partner module bills the partner.
	BilledTo string `json:"billed_to,omitempty"`
	// CheckoutURL is where the customer finishes a gateway checkout while
	// the subscription is incomplete.
	CheckoutURL string `json:"checkout_url,omitempty"`
	// Offer is the limited-time offer the subscription was started with or
	// given; nil is none. It stays after its months are over.
	Offer *SubscriptionOffer `json:"offer,omitempty"`

	// Dunning
	FailedAttempts int       `json:"failed_attempts,omitempty"`
	NextRetryAt    time.Time `json:"next_retry_at,omitzero"`
	LastFailure    string    `json:"last_failure,omitempty"`

	Meta      map[string]string `json:"meta,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	Version   int               `json:"version"`
}

// SubscriptionOffer is an offer as a subscription holds it: a copy of what
// the customer was promised, so a later change of the offer never reaches it.
type SubscriptionOffer struct {
	OfferID string `json:"offer_id"`
	Name    string `json:"name"`
	// Prices is what each covered price (by its ID) costs per unit and
	// period during the offer, minor units. Other prices bill in full.
	Prices map[string]int64 `json:"prices"`
	Months int              `json:"months"`
	// From and Until bound the periods that get the offer price: those
	// starting at From or later and before Until.
	From  time.Time `json:"from"`
	Until time.Time `json:"until"`
	// RefusesReferral says the offer can't be combined with a referral
	// reward for the new customer.
	RefusesReferral bool `json:"refuses_referral,omitempty"`
	// Told are the notices (days before Until) already given.
	Told []int `json:"told,omitempty"`
}

// PriceAt is what a period of the price starting at at costs under the offer;
// false when the offer doesn't cover it. It is safe on nil.
func (o *SubscriptionOffer) PriceAt(priceID string, at time.Time) (int64, bool) {
	if o == nil || at.Before(o.From) || !at.Before(o.Until) {
		return 0, false
	}
	v, ok := o.Prices[priceID]
	return v, ok
}

// Event is the payload of billing events.
type Event struct {
	Subscription *Subscription
	From         Status
	// InvoiceID is set for invoice events.
	InvoiceID string
	Reason    string
	// PeriodStart and PeriodEnd are the period of EventPeriodStarted, and
	// what is left of the period on EventPlanChanged.
	PeriodStart time.Time
	PeriodEnd   time.Time
	// FromPriceID and FromQuantity are what a plan change moved from; At is
	// when it took effect.
	FromPriceID  string
	FromQuantity int
	// FromPeriodStart and FromPeriodEnd are the period the change happened
	// in (before a change of interval started a new one).
	FromPeriodStart time.Time
	FromPeriodEnd   time.Time
	At              time.Time
}

// SubscribeRequest starts a subscription.
type SubscribeRequest struct {
	PriceID  string
	Addons   []string
	Quantity int // seats, for per-seat prices; default 1
	// TrialDays overrides the plan's trial (nil uses the plan's; 0 none).
	// Gateway-run subscriptions don't have trials.
	TrialDays *int
	// SuccessURL and CancelURL are where a gateway checkout returns.
	SuccessURL string
	CancelURL  string
	Meta       map[string]string
	// BilledTo makes the subscription partner-billed (see
	// Subscription.BilledTo). Gateway-run prices can't be.
	BilledTo string
	// OfferID starts the subscription on a limited-time offer. OfferSeen is
	// when the customer was shown it, for an app that lets someone finish a
	// sign-up opened before the offer closed; zero is now.
	OfferID   string
	OfferSeen time.Time
}

// ChangeRequest changes a subscription's plan or seats.
type ChangeRequest struct {
	PriceID  string // empty keeps the price (a seat change)
	Quantity int    // 0 keeps the quantity
	// AtPeriodEnd schedules the change for the next renewal instead of now.
	// Downgrades default to it.
	AtPeriodEnd *bool
	SuccessURL  string
	CancelURL   string
}

// CustomerQuery filters Customers.
type CustomerQuery struct {
	Search  string
	Page    int
	PerPage int
}

// PriceOverride is what a PriceFunc bills a subscription instead of its
// price's list amounts. Amounts are per unit and period, minor units, in the
// price's currency.
type PriceOverride struct {
	// Amount replaces the price's amount.
	Amount int64
	// SetupFee replaces the price's setup fee.
	SetupFee int64
	// Cost is what one unit costs the seller (tagged on lines as LineCost);
	// 0 tags nothing.
	Cost int64
	// Upstream is what one unit costs the seller's supplier (tagged on
	// lines as LineUpstream); 0 tags nothing.
	Upstream int64
	// Note is added to the invoice's notes ("Billed on behalf of Acme").
	Note string
}

// PriceFunc decides what a subscription pays for a price for a period
// starting at at. It returns false to bill the list price.
type PriceFunc func(ctx context.Context, s *Subscription, p *Price, at time.Time) (PriceOverride, bool)

// Events a Service fires for partner-billed subscriptions (BilledTo), with an
// Event as the payload.
const (
	// EventPeriodStarted fires when a partner-billed subscription starts a
	// paid period: on subscribing, at the end of a trial, at every renewal,
	// and when a change of interval starts a new period.
	EventPeriodStarted = "saas.subscription.period_started"
	// EventPlanChanged fires when a subscription's plan or seats changed.
	EventPlanChanged = "saas.subscription.plan_changed"
)

// Keys of the metadata a Service puts on what it issues, which the partner
// programs read to know whom an invoice or a payment is for. They are stored
// with the records, so their values don't change.
const (
	MetaCustomer     = "saas_customer"     // invoices: the Customer's ID
	MetaSubscription = "saas_subscription" // invoices: the Subscription's ID
	MetaInvoice      = "saas_invoice"      // payments: the invoice they pay
)

// Tags on invoice lines (invoice.Line.Meta).
const (
	// LineFee says what a line is: FeeSetup, or FeeRecurring.
	LineFee      = "fee"
	FeeSetup     = "setup"
	FeeRecurring = "recurring"
	// LineCost holds what a line costs its seller (minor units, scaled like
	// the line's amount): set on lines priced by a PriceFunc that names a
	// Cost, so a reseller's share of a line is its net amount less its cost.
	LineCost = "cost"
	// LineUpstream holds what a line costs the seller's own supplier (a
	// reseller's distributor buys at it), scaled like LineCost.
	LineUpstream = "upstream_cost"
)

// Service is the recurring billing partner programs run on. A paid invoice
// (invoice.EventPaid, with MetaCustomer) earns the customer's partner its
// share.
type Service interface {
	// Payments and Invoices are the managers billing collects and issues
	// with; GatewayID and IssuerID are the platform's own in them.
	Payments() *payment.Manager
	Invoices() *invoice.Manager
	GatewayID() string
	IssuerID() string
	// PayLink is the public page where an invoice is paid, and InvoiceLink
	// the one that shows it.
	PayLink(invoiceID string) string
	InvoiceLink(invoiceID string) string

	Plan(ctx context.Context, id string) (*Plan, error)
	Plans(ctx context.Context) ([]*Plan, error)
	Price(ctx context.Context, id string) (*Price, error)
	Prices(ctx context.Context, planID string) ([]*Price, error)

	// EnsureCustomer returns the tenant's customer, creating it if needed.
	EnsureCustomer(ctx context.Context, c Customer) (*Customer, error)
	Customer(ctx context.Context, id string) (*Customer, error)
	CustomerByTenant(ctx context.Context, tenantID string) (*Customer, error)
	Customers(ctx context.Context, q CustomerQuery) ([]*Customer, int, error)

	Subscribe(ctx context.Context, customerID string, req SubscribeRequest) (*Subscription, error)
	Subscription(ctx context.Context, id string) (*Subscription, error)
	// LiveSubscription is the tenant's trialing, active or past-due one.
	LiveSubscription(ctx context.Context, tenantID string) (*Subscription, error)
	ChangePlan(ctx context.Context, subID string, req ChangeRequest) (*Subscription, error)
	Cancel(ctx context.Context, subID string, atPeriodEnd bool, reason string) (*Subscription, error)
	Resume(ctx context.Context, subID string) (*Subscription, error)
	// SetBilledTo makes a partner pay for the subscription ("": its customer).
	SetBilledTo(ctx context.Context, subID, partnerID string) (*Subscription, error)

	// BeforeRenewal registers fn to run before each renewal; the renewal
	// then reloads the subscription, so fn may change it.
	BeforeRenewal(fn func(ctx context.Context, s *Subscription))
	// UsePricer bills subscriptions at the prices fn gives.
	UsePricer(fn PriceFunc)
}

// InvoiceContext is ctx in the scope Service invoices are kept in.
func InvoiceContext(ctx context.Context) context.Context { return invoice.ForPlatform(ctx) }

// Addons is what a Service with add-ons also has, for their names.
type Addons interface {
	// AddonName is the name of the add-on with key, "" when there is none.
	AddonName(ctx context.Context, key string) string
}

// AddonName is the name of an add-on on s, or its key when s doesn't know it.
func AddonName(ctx context.Context, s Service, key string) string {
	if a, ok := s.(Addons); ok {
		if name := a.AddonName(ctx, key); name != "" {
			return name
		}
	}
	return key
}
