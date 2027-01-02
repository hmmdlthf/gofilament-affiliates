package affiliates

import (
	"errors"
	"strings"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/signing"
)

var (
	// ErrNotFound is returned for a record that does not exist in the
	// caller's scope.
	ErrNotFound = errors.New("affiliates: not found")
	// ErrInvalid is returned for malformed input.
	ErrInvalid = errors.New("affiliates: invalid")
	// ErrConflict is returned by stores when a record changed since it was
	// read.
	ErrConflict = errors.New("affiliates: changed concurrently")
	// ErrDuplicate is returned for an id or unique key in use.
	ErrDuplicate = errors.New("affiliates: already exists")
	// ErrStatus is returned when the record's status doesn't allow the
	// operation.
	ErrStatus = errors.New("affiliates: not allowed in this status")
	// ErrDisabled is returned for something the program or the app doesn't
	// support (open sign-up on an invite-only program, payout batches
	// without a payments manager).
	ErrDisabled = errors.New("affiliates: not enabled")
	// ErrInsufficient is returned for a payout larger than the balance.
	ErrInsufficient = errors.New("affiliates: balance too low")
	// ErrSelfReferral is returned when an affiliate would be credited for
	// their own purchase (the app's IsSelf hook said so).
	ErrSelfReferral = errors.New("affiliates: self-referral")
	// ErrCredentials is returned for a wrong email or password.
	ErrCredentials = errors.New("affiliates: wrong email or password")
	// ErrExpired is returned for an invitation, reset token or cookie that
	// is too old or has been used.
	ErrExpired = errors.New("affiliates: expired")
)

// Status is an affiliate's status.
type Status string

const (
	// Pending is an application waiting for staff.
	Pending Status = "pending"
	// Active affiliates can earn and sign in.
	Active Status = "active"
	// Rejected is an application staff turned down.
	Rejected Status = "rejected"
	// Suspended affiliates keep what they earned but earn nothing new.
	Suspended Status = "suspended"
	// Terminated affiliates have left the program for good.
	Terminated Status = "terminated"
)

// Live reports whether the affiliate is part of the program (not an
// application or a rejected one).
func (s Status) Live() bool { return s == Active || s == Suspended || s == Terminated }

// JoinMode is how affiliates join a program.
type JoinMode string

const (
	JoinInvite JoinMode = "invite"
	JoinOpen   JoinMode = "open"
	JoinBoth   JoinMode = "both"
)

// Touch is which referral wins when a customer follows more than one.
type Touch string

const (
	// FirstTouch keeps the first affiliate that referred the customer.
	FirstTouch Touch = "first"
	// LastTouch moves the customer to the latest affiliate, until their
	// first purchase locks the link.
	LastTouch Touch = "last"
)

// EarnOn is when a credit sale (one not yet paid) earns commission.
type EarnOn string

const (
	// EarnOnPayment earns when the app reports the sale paid (the default).
	EarnOnPayment EarnOn = "payment"
	// EarnOnBilled earns when the sale is recorded.
	EarnOnBilled EarnOn = "billed"
)

// DiscountType is a coupon discount's kind.
type DiscountType string

const (
	DiscountPercent DiscountType = "percent" // Value in basis points
	DiscountFixed   DiscountType = "fixed"   // Value in minor units
)

// Discount is what a customer gets for using an affiliate's code.
type Discount struct {
	Type  DiscountType `json:"type,omitempty"`
	Value int64        `json:"value,omitempty"`
}

// Apply returns the discount on amount (never more than amount).
func (d Discount) Apply(amount int64) int64 {
	switch d.Type {
	case DiscountPercent:
		return min(share(amount, d.Value, 10000), amount)
	case DiscountFixed:
		return min(d.Value, amount)
	}
	return 0
}

// Program is a tenant's affiliate program settings.
type Program struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id,omitempty"`
	Name     string `json:"name,omitempty"`
	// Currency is the program's currency: fixed commissions and the payout
	// threshold are in it.
	Currency string   `json:"currency"`
	JoinMode JoinMode `json:"join_mode"`
	// HoldDays is how long a commission waits before it becomes payable.
	HoldDays int `json:"hold_days"`
	// PayoutThreshold is the payable balance (in Currency) from which
	// CreatePayoutBatches pays an affiliate.
	PayoutThreshold int64 `json:"payout_threshold,omitempty"`
	// Coupon is the discount a customer gets with an affiliate's code.
	Coupon Discount `json:"coupon,omitempty"`
	// MaskCustomerNames hides customers' names from affiliates ("Jane D.").
	MaskCustomerNames bool `json:"mask_customer_names,omitempty"`
	// EarnOn says when a credit sale earns; default on payment.
	EarnOn EarnOn `json:"earn_on,omitempty"`
	// Touch is first or last; default first.
	Touch Touch `json:"touch,omitempty"`
	// WindowDays is how long a referral (a cookie, or a customer who hasn't
	// bought yet) stays valid; 0 never expires.
	WindowDays int `json:"window_days,omitempty"`
	// NotifyEmails are the staff told of new applications (the app sends
	// the email from the pending event's Notify).
	NotifyEmails []string `json:"notify_emails,omitempty"`
	// Terms are the affiliate terms (Markdown) with variables, such as
	// {{shop}}, {{name}} and {{commission}} (TermsVariables lists them).
	// Affiliates accept them before their commissions are paid.
	// TermsVersion goes up each time the text changes (SaveProgram).
	Terms        string    `json:"terms,omitempty"`
	TermsVersion int       `json:"terms_version,omitempty"`
	TermsAt      time.Time `json:"terms_at,omitzero"`
	// TermsSigning is how the terms may be signed, with Options.Signing.
	// Empty: the affiliate chooses.
	TermsSigning signing.Rule `json:"terms_signing,omitempty"`
	// Saved is false for the defaults returned before the program is saved.
	Saved     bool      `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

// RuleType is a commission rule's kind.
type RuleType string

const (
	// Percent earns Rate basis points of the net.
	Percent RuleType = "percent"
	// Fixed earns Amount per sale or per unit.
	Fixed RuleType = "fixed"
)

// Per is what a fixed rule's amount is for.
type Per string

const (
	PerSale Per = "sale"
	PerUnit Per = "unit"
)

// Match is which lines of a sale a rule is for.
type Match string

const (
	MatchAll      Match = "all"
	MatchCategory Match = "category"
	MatchProduct  Match = "product"
)

// Duration is how long a rule earns on a customer.
type Duration string

const (
	// Lifetime earns on every sale of the customer (the default).
	Lifetime Duration = "lifetime"
	// FirstPurchase earns on the customer's first purchase only.
	FirstPurchase Duration = "first"
	// ForMonths earns for Months months after the first purchase.
	ForMonths Duration = "months"
)

// Rule is one commission rule of a plan.
type Rule struct {
	Type RuleType `json:"type"`
	// Rate is basis points of the net (1000 = 10%), for percent rules.
	Rate int `json:"rate,omitempty"`
	// Amount is minor units in the program's currency, for fixed rules.
	Amount int64 `json:"amount,omitempty"`
	// Per is what Amount is for; default per sale.
	Per Per `json:"per,omitempty"`
	// Match selects the lines the rule is for; Refs are the category or
	// product refs the app uses. Default all lines.
	Match Match    `json:"match,omitempty"`
	Refs  []string `json:"refs,omitempty"`
	// Duration limits how long it earns; Months is for ForMonths.
	Duration Duration `json:"duration,omitempty"`
	Months   int      `json:"months,omitempty"`
}

// Plan is a set of commission rules.
type Plan struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id,omitempty"`
	Name     string `json:"name"`
	// Default marks the plan affiliates without one of their own use. At
	// most one plan per tenant is the default.
	Default   bool      `json:"default,omitempty"`
	Rules     []Rule    `json:"rules"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

// Profile is what an affiliate tells about themself.
type Profile struct {
	Phone   string `json:"phone,omitempty"`
	Address string `json:"address,omitempty"`
	Country string `json:"country,omitempty"`
	Company string `json:"company,omitempty"`
	Website string `json:"website,omitempty"`
	About   string `json:"about,omitempty"`
}

// PayoutDetails say how an affiliate is paid.
type PayoutDetails struct {
	// Method is "cash", "bank_transfer", "credit", ... (free text for
	// manual payouts).
	Method string `json:"method,omitempty"`
	// Details are the bank or wallet fields the shop pays from.
	Details map[string]string `json:"details,omitempty"`
	// AccountID is the golaravel payment.PayoutAccount used by payout
	// batches.
	AccountID string `json:"account_id,omitempty"`
}

// Tier is a performance level affiliates qualify for based on completed sales
// and revenue. Higher Rank wins when multiple tiers qualify.
type Tier struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id,omitempty"`
	Name       string    `json:"name"`
	Rank       int       `json:"rank"`
	BonusRate  int       `json:"bonus_rate,omitempty"`  // extra basis points (500 = +5%)
	MinSales   int       `json:"min_sales,omitempty"`   // minimum non-voided sales
	MinRevenue int64     `json:"min_revenue,omitempty"` // minimum sale base in minor units
	Badge      string    `json:"badge,omitempty"`
	Archived   bool      `json:"archived,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Version    int       `json:"version"`
}

// Campaign is a time-bound promotional commission boost (optionally restricted
// to a specific referral code).
type Campaign struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id,omitempty"`
	Name       string    `json:"name"`
	Code       string    `json:"code,omitempty"` // empty = all affiliate sales
	Active     bool      `json:"active"`
	StartsAt   time.Time `json:"starts_at,omitempty"`
	EndsAt     time.Time `json:"ends_at,omitempty"`
	BonusRate  int       `json:"bonus_rate,omitempty"` // extra basis points (500 = +5%)
	Multiplier float64   `json:"multiplier,omitempty"` // e.g. 1.5 or 2.0 (<= 1 = 1x)
	Archived   bool      `json:"archived,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Version    int       `json:"version"`
}

// StatusChange is a line of an affiliate's status history.
type StatusChange struct {
	Status Status    `json:"status"`
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

// Affiliate is a person (or business) who refers customers or takes orders.
type Affiliate struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id,omitempty"`
	Status   Status `json:"status"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	// PlanID is the affiliate's commission plan; empty uses the default.
	PlanID string `json:"plan_id,omitempty"`
	// TierID and TierName are the affiliate's current tier (from EvaluateTiers).
	TierID   string            `json:"tier_id,omitempty"`
	TierName string            `json:"tier_name,omitempty"`
	Profile  Profile           `json:"profile,omitempty"`
	Payout   PayoutDetails     `json:"payout,omitempty"`
	Meta     map[string]string `json:"meta,omitempty"`
	// InviteID is the invitation they joined by.
	InviteID string `json:"invite_id,omitempty"`
	// TermsVersion is the version of the terms they last accepted.
	TermsVersion    int       `json:"terms_version,omitempty"`
	TermsAcceptedAt time.Time `json:"terms_accepted_at,omitzero"`
	// Reminded records the reminders sent, by key, so each goes once.
	Reminded map[string]time.Time `json:"reminded,omitempty"`
	// NoPage is there when the business switched off their own page (SetPage).
	// NoWeekly switches off their weekly summary, and WeeklyAt is the Monday
	// of the last one (TakeWeek).
	NoPage    bool           `json:"no_page,omitempty"`
	NoWeekly  bool           `json:"no_weekly,omitempty"`
	WeeklyAt  string         `json:"weekly_at,omitempty"`
	History   []StatusChange `json:"history,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	Version   int            `json:"version"`
}

// credential is an affiliate's sign-in, kept apart from the affiliate so it
// never travels with it.
type credential struct {
	ID           string    `json:"id"` // the affiliate's id
	TenantID     string    `json:"tenant_id,omitempty"`
	Email        string    `json:"email"`
	Hash         string    `json:"hash,omitempty"`
	ResetHash    string    `json:"reset_hash,omitempty"`
	ResetExpires time.Time `json:"reset_expires,omitzero"`
	CreatedAt    time.Time `json:"created_at"`
	Version      int       `json:"version"`
}

// InviteStatus is an invitation's state.
type InviteStatus string

const (
	InvitePending  InviteStatus = "pending"
	InviteAccepted InviteStatus = "accepted"
	InviteRevoked  InviteStatus = "revoked"
	// InviteExpired is never stored: State reports it for a pending
	// invitation past its expiry.
	InviteExpired InviteStatus = "expired"
)

// Invite is an invitation to join the program.
type Invite struct {
	ID          string       `json:"id"`
	TenantID    string       `json:"tenant_id,omitempty"`
	Email       string       `json:"email"`
	Name        string       `json:"name,omitempty"`
	PlanID      string       `json:"plan_id,omitempty"`
	Status      InviteStatus `json:"status"`
	ExpiresAt   time.Time    `json:"expires_at"`
	AffiliateID string       `json:"affiliate_id,omitempty"`
	By          string       `json:"by,omitempty"`
	// Note is the inviter's personal note, shown on the join page and in
	// the email.
	Note string `json:"note,omitempty"`
	// SentAt is when it was last resent (CreatedAt before that).
	SentAt time.Time `json:"sent_at,omitzero"`
	// Reminded records the reminders sent, by key, so each goes once.
	Reminded  map[string]time.Time `json:"reminded,omitempty"`
	CreatedAt time.Time            `json:"created_at"`
	Version   int                  `json:"version"`
}

// State is the invitation's status, expired for a pending one past its
// expiry.
func (i *Invite) State(now time.Time) InviteStatus {
	if i.Status == InvitePending && !now.Before(i.ExpiresAt) {
		return InviteExpired
	}
	return i.Status
}

// Acceptance is an affiliate's acceptance of a version of the program's
// terms: the text as they saw it, its SHA-256 (hex), and where from.
type Acceptance struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenant_id,omitempty"`
	AffiliateID string `json:"affiliate_id"`
	// Name is the affiliate's name at the time.
	Name         string    `json:"name,omitempty"`
	TermsVersion int       `json:"terms_version"`
	Text         string    `json:"text"`
	Hash         string    `json:"hash"`
	IP           string    `json:"ip,omitempty"`
	UserAgent    string    `json:"user_agent,omitempty"`
	AcceptedAt   time.Time `json:"accepted_at"`
	// Signature is how they signed; nil when they pressed a button.
	Signature *signing.Signature `json:"signature,omitempty"`
	// PaperID and CheckedBy are the signed paper and who confirmed it.
	PaperID   string `json:"paper_id,omitempty"`
	CheckedBy string `json:"checked_by,omitempty"`
	// Countersignature is the business's own (Countersign).
	Countersignature *signing.Signature `json:"countersignature,omitempty"`
	CountersignedBy  string             `json:"countersigned_by,omitempty"`
	CountersignedAt  time.Time          `json:"countersigned_at,omitzero"`
	Version          int                `json:"version"`
}

// Code is a referral code of an affiliate.
type Code struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenant_id,omitempty"`
	AffiliateID string `json:"affiliate_id"`
	// Code is what customers type or scan, upper case, unique in the tenant.
	Code   string `json:"code"`
	Label  string `json:"label,omitempty"`
	Active bool   `json:"active"`
	// Clicks counts visits to the code's link (Click); Signups counts
	// customers it brought.
	Clicks    int       `json:"clicks"`
	Signups   int       `json:"signups"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

// LinkStatus is a customer link's state.
type LinkStatus string

const (
	LinkLive  LinkStatus = "live"
	LinkEnded LinkStatus = "ended"
)

// LinkChange is a line of a link's history.
type LinkChange struct {
	At     time.Time `json:"at"`
	From   string    `json:"from,omitempty"` // the affiliate before
	To     string    `json:"to,omitempty"`   // the affiliate after
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

// Link ties a customer to the affiliate who gets the credit for them.
type Link struct {
	ID            string `json:"id"`
	TenantID      string `json:"tenant_id,omitempty"`
	CustomerRef   string `json:"customer_ref"`
	CustomerLabel string `json:"customer_label,omitempty"`
	AffiliateID   string `json:"affiliate_id"`
	Code          string `json:"code,omitempty"`
	// Source is "code", "cookie", "sale", "staff".
	Source string     `json:"source"`
	Status LinkStatus `json:"status"`
	// StartedAt is when the link began; ExpiresAt, when set, ends a link the
	// customer has not bought through (the program's window).
	StartedAt time.Time `json:"started_at"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	// LockedAt is the customer's first credited purchase: from then on the
	// link stays until staff move it.
	LockedAt  time.Time    `json:"locked_at,omitzero"`
	EndedAt   time.Time    `json:"ended_at,omitzero"`
	History   []LinkChange `json:"history,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
	Version   int          `json:"version"`
}

// SaleLine is a line of a sale.
type SaleLine struct {
	Ref         string  `json:"ref"`
	ProductRef  string  `json:"product_ref,omitempty"`
	CategoryRef string  `json:"category_ref,omitempty"`
	Qty         float64 `json:"qty"`
	// Net is the line's total after discounts, before tax, in minor units.
	Net int64 `json:"net"`
}

// Sale is what the app pushes in for each sale.
type Sale struct {
	// Ref is the app's id of the sale (a bill number); RecordSale is
	// idempotent per Ref.
	Ref           string `json:"ref"`
	CustomerRef   string `json:"customer_ref,omitempty"`
	CustomerName  string `json:"customer_name,omitempty"`
	CustomerEmail string `json:"customer_email,omitempty"`
	// Code is a referral code typed or scanned with the sale.
	Code string `json:"code,omitempty"`
	// AgentID is the affiliate who placed the order, for sales agents.
	AgentID  string     `json:"agent_id,omitempty"`
	Currency string     `json:"currency"`
	At       time.Time  `json:"at"`
	Lines    []SaleLine `json:"lines"`
	// Credit is a sale not yet paid (an invoice); with the program's EarnOn
	// "payment" it earns when SalePaid is called.
	Credit bool `json:"credit,omitempty"`
}

// Net is the sum of the lines' net.
func (s Sale) Net() int64 {
	var n int64
	for _, l := range s.Lines {
		n += l.Net
	}
	return n
}

// SaleStatus is a recorded sale's state.
type SaleStatus string

const (
	// SaleNew is a sale being processed; a replay finishes it.
	SaleNew SaleStatus = "new"
	// SaleAwaiting is a credit sale waiting to be paid.
	SaleAwaiting SaleStatus = "awaiting_payment"
	// SaleEarned has a commission.
	SaleEarned SaleStatus = "earned"
	// SaleNone earned nothing (no affiliate, no matching rule, self-referral).
	SaleNone SaleStatus = "none"
	// SaleVoided was voided by the app.
	SaleVoided SaleStatus = "voided"
)

// SaleRecord is a recorded sale.
type SaleRecord struct {
	Sale
	ID           string     `json:"id"`
	TenantID     string     `json:"tenant_id,omitempty"`
	Status       SaleStatus `json:"status"`
	AffiliateID  string     `json:"affiliate_id,omitempty"`
	CommissionID string     `json:"commission_id,omitempty"`
	// Note says why a sale earned nothing.
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

// RefundLine is a refunded part of a sale line.
type RefundLine struct {
	LineRef string  `json:"line_ref"`
	Qty     float64 `json:"qty,omitempty"`
	Net     int64   `json:"net"`
}

// Refund is a full or partial refund of a sale.
type Refund struct {
	// SaleRef is the sale; Ref is the app's id of the refund (a return
	// number), and makes RecordRefund idempotent.
	SaleRef string `json:"sale_ref"`
	Ref     string `json:"ref"`
	// Lines are the refunded lines; none refunds the whole sale.
	Lines  []RefundLine `json:"lines,omitempty"`
	Reason string       `json:"reason,omitempty"`
	At     time.Time    `json:"at,omitzero"`
}

// RefundRecord is a recorded refund.
type RefundRecord struct {
	Refund
	ID       string `json:"id"`
	TenantID string `json:"tenant_id,omitempty"`
	// Applied is true once its commission reversal was made.
	Applied   bool      `json:"applied"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

// CommissionStatus is a commission's state.
type CommissionStatus string

const (
	// CommissionPending is on hold.
	CommissionPending CommissionStatus = "pending"
	// CommissionPayable is owed to the affiliate.
	CommissionPayable CommissionStatus = "payable"
	// CommissionPaid has been paid out.
	CommissionPaid CommissionStatus = "paid"
	// CommissionVoided was fully taken back during its hold.
	CommissionVoided CommissionStatus = "voided"
	// CommissionReversed was fully taken back after it became payable.
	CommissionReversed CommissionStatus = "reversed"
)

// CommissionLine is the commission on one line of the sale.
type CommissionLine struct {
	LineRef string  `json:"line_ref"`
	Qty     float64 `json:"qty"`
	Net     int64   `json:"net"`
	Amount  int64   `json:"amount"`
	// RefundedNet and RefundedQty add up the refunds of the line.
	RefundedNet int64   `json:"refunded_net,omitempty"`
	RefundedQty float64 `json:"refunded_qty,omitempty"`
	Reversed    int64   `json:"reversed,omitempty"`
}

// Reversal is an amount taken back from a commission.
type Reversal struct {
	Ref     string    `json:"ref"`
	LineRef string    `json:"line_ref,omitempty"`
	Amount  int64     `json:"amount"`
	At      time.Time `json:"at"`
	Reason  string    `json:"reason,omitempty"`
	// Clawback is a reversal made after the commission was payable: it
	// comes off the payable balance, which may go negative.
	Clawback bool `json:"clawback,omitempty"`
}

// Commission is what an affiliate earned on one sale.
type Commission struct {
	ID            string `json:"id"`
	TenantID      string `json:"tenant_id,omitempty"`
	AffiliateID   string `json:"affiliate_id"`
	SaleRef       string `json:"sale_ref"`
	CustomerRef   string `json:"customer_ref,omitempty"`
	CustomerLabel string `json:"customer_label,omitempty"`
	Code          string `json:"code,omitempty"`
	PlanID        string `json:"plan_id,omitempty"`
	Currency      string `json:"currency"`
	// Base is the sale's net the commission is on.
	Base   int64            `json:"base"`
	Amount int64            `json:"amount"`
	Lines  []CommissionLine `json:"lines,omitempty"`
	Status CommissionStatus `json:"status"`
	SaleAt time.Time        `json:"sale_at"`
	// HoldUntil is when it becomes payable.
	HoldUntil time.Time  `json:"hold_until"`
	PayableAt time.Time  `json:"payable_at,omitzero"`
	Reversals []Reversal `json:"reversals,omitempty"`
	// Applied lists the refunds and voids already taken back, so replaying one
	// changes nothing.
	Applied   []string  `json:"applied,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

// Net is the commission after reversals.
func (c *Commission) Net() int64 {
	n := c.Amount
	for _, r := range c.Reversals {
		n -= r.Amount
	}
	return n
}

// Owed reports whether the commission counts in the payable balance.
func (c *Commission) Owed() bool {
	return c.Status == CommissionPayable || c.Status == CommissionPaid || c.Status == CommissionReversed
}

// Payout is money paid to an affiliate.
type Payout struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenant_id,omitempty"`
	AffiliateID string `json:"affiliate_id"`
	Amount      int64  `json:"amount"`
	Currency    string `json:"currency"`
	// Method is how it was paid: "cash", "bank_transfer", "credit", or the
	// payout driver's name.
	Method    string `json:"method,omitempty"`
	Reference string `json:"reference,omitempty"`
	Note      string `json:"note,omitempty"`
	By        string `json:"by,omitempty"`
	// Key makes RecordPayout idempotent.
	Key string `json:"key,omitempty"`
	// Status is "recorded" for a manual payout, else the golaravel payout's
	// status.
	Status          string    `json:"status"`
	PaymentPayoutID string    `json:"payment_payout_id,omitempty"`
	BatchID         string    `json:"batch_id,omitempty"`
	GatewayID       string    `json:"gateway_id,omitempty"`
	Failure         string    `json:"failure,omitempty"`
	LedgerTx        string    `json:"ledger_tx,omitempty"`
	PaidAt          time.Time `json:"paid_at,omitzero"`
	CreatedAt       time.Time `json:"created_at"`
	// State and Seq track the ledger moves of a batched payout.
	State   string `json:"state,omitempty"`
	Seq     int    `json:"seq,omitempty"`
	Version int    `json:"version"`
}

func lower(s ...string) string { return strings.ToLower(strings.Join(s, " ")) }

// share is amount × part / whole, rounded half away from zero.
func share(amount, part, whole int64) int64 {
	if whole <= 0 {
		return 0
	}
	n := amount * part
	if n < 0 {
		return -((-n*2 + whole) / (whole * 2))
	}
	return (n*2 + whole) / (whole * 2)
}
