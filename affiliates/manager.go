// Package affiliates is a multi-tenant, source-agnostic affiliate engine.
//
// Each tenant (a shop on a SaaS, or the app itself with tenant "") runs its
// own program: affiliates who refer customers or take orders earn
// commission on the sales the app pushes in. The engine owns the affiliates,
// codes, customer links, commissions and payouts, and keeps the money in
// golaravel's double-entry ledger. It never touches the app's own tables:
// the app feeds it sales (RecordSale, RecordRefund, VoidSale) and posts into
// its own books from the events it dispatches.
//
//	m, _ := affiliates.New(affiliates.Options{
//		Store:   store,
//		Ledger:  ledger.New(ledger.Options{Store: ls, Tenancy: true}),
//		LinkKey: key,
//	})
//	ctx := affiliates.ForTenant(ctx, "pudding")
//	a, _ := m.Invite(ctx, affiliates.InviteRequest{Email: "ann@example.com"})
//	m.RecordSale(ctx, affiliates.Sale{Ref: "bill-1", Code: "ANN10", Currency: "USD", ...})
package affiliates

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/events"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
	"github.com/hmmdlthf/golaravel/pkg/payment"
	"github.com/hmmdlthf/golaravel/pkg/signing"
)

// Options configure a Manager.
type Options struct {
	Store Store
	// Ledger keeps the money. It must be built with Tenancy: true so every
	// tenant has its own books (New refuses one that is not); the engine
	// posts in the tenant of each record.
	Ledger *ledger.Ledger
	// Payments pays affiliates through golaravel payout drivers
	// (CreatePayoutBatches). Optional: without it only manual payouts
	// (RecordPayout) work. Use the same Events dispatcher as for payments.
	Payments *payment.Manager
	// Events receives the engine's events and is where it listens for
	// payout events; default the global dispatcher.
	Events *events.Dispatcher
	// IsSelf reports whether a customer is the affiliate themself (their
	// own customer record, their email), so they earn nothing on their own
	// purchases. Without it no check is made.
	IsSelf func(ctx context.Context, a *Affiliate, customerRef, email string) bool
	// Orders is the app's hook for agents placing orders from the portal;
	// the engine only keeps it for the screens (see Orders).
	Orders Orders
	// LinkKey signs invitation links and referral cookies. Required for
	// both; keep it secret and stable.
	LinkKey []byte
	// BaseURL is the app's public URL, for InviteURL.
	BaseURL string
	// SiteURL is the public URL a tenant's Routes are served on, for apps
	// where each tenant has its own host: referral links, invitations, the
	// application page and the sign-in address are then the tenant's own.
	// Default, and when it returns "": BaseURL.
	SiteURL func(tenantID string) string
	// JoinPath is where the join page is mounted by Routes, default "/join".
	JoinPath string
	// ReferralPath is where referral links are mounted by Routes, default
	// "/r/" (the link is SiteURL or BaseURL, + ReferralPath + code).
	ReferralPath string
	// LandingURL is where a referral link sends visitors; default the
	// tenant's SiteURL or BaseURL, or "/" without one. A relative ?to=/path on the link overrides it.
	LandingURL string
	// CookieName is the referral cookie; default "aff_ref".
	CookieName string
	// PortalURL is where affiliates sign in: the join page sends new ones
	// there. A path ("/affiliate") is on the tenant's own site (SignInURL).
	PortalURL string
	// Scope puts a request into its tenant's scope for Routes (from the
	// host, say). Default: the request's own context, which must already
	// carry the tenant (privacy.WithTenantID) or the routes answer 404.
	Scope func(ctx context.Context, r *http.Request) context.Context
	// TokenHours is how long portal access tokens last (default 12).
	TokenHours int
	// InviteDays is how long invitations last (default 14).
	InviteDays int
	// ResetMinutes is how long a password reset token lasts (default 60).
	ResetMinutes int
	// DefaultHoldDays is the hold of programs that were never saved
	// (default 14).
	DefaultHoldDays int
	// CanAdd checks whether another affiliate or invite may be added in the
	// tenant's scope (e.g. plan limits). Returning an error blocks Apply and
	// Invite.
	CanAdd func(ctx context.Context) error
	// Assets adds assets to a product's sales kit from the app's own lists,
	// with nothing to enter on the screen: every presentation of the
	// product in a GoFilament presentations library, say. Optional.
	Assets func(ctx context.Context, p *Product) []Asset
	// AssetRefParam is the query parameter that carries an affiliate's code
	// on presentation and link assets; default "ref" (what GoFilament
	// presentations read).
	AssetRefParam string
	// Signing turns on a page where affiliates read, print and sign the
	// program's terms (at JoinPath + "/sign", mounted by Routes), on the
	// screen or on paper. Without it they accept them with a button. It
	// needs LinkKey.
	Signing *SigningOptions
	// TermsVars adds {{names}} for the terms, such as the business's legal
	// name. "shop_address" is also part of {{shop_details}}. It has to return
	// every name, also those without a value. Optional.
	TermsVars func(ctx context.Context) map[string]string
	Now       func() time.Time
	Logger    *slog.Logger
}

// Manager runs the affiliate programs.
type Manager struct {
	store                               Store
	ledger                              *ledger.Ledger
	payments                            *payment.Manager
	dispatch                            func(name string, payload any)
	isSelf                              func(ctx context.Context, a *Affiliate, customerRef, email string) bool
	orders                              Orders
	key                                 []byte
	baseURL                             string
	siteURL                             func(tenantID string) string
	joinPath                            string
	refPath, landing, cookie, portalURL string
	scopeFn                             func(ctx context.Context, r *http.Request) context.Context
	tokenTTL                            time.Duration
	inviteTTL, resetTTL                 time.Duration
	defHold                             int
	canAdd                              func(ctx context.Context) error
	assets                              func(ctx context.Context, p *Product) []Asset
	assetRef                            string
	signing                             SigningOptions
	signSite                            *signing.Site
	termsOwn                            func(ctx context.Context) map[string]string
	now                                 func() time.Time
	log                                 *slog.Logger
}

// New returns a Manager. With Payments set it listens for payout events to
// settle batched payouts.
func New(opts Options) (*Manager, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("%w: Store is required", ErrInvalid)
	}
	if opts.Ledger == nil {
		return nil, fmt.Errorf("%w: Ledger is required", ErrInvalid)
	}
	if !opts.Ledger.Tenancy() {
		return nil, fmt.Errorf("%w: build the Ledger with Tenancy: true, so each tenant has its own books", ErrInvalid)
	}
	m := &Manager{store: opts.Store, ledger: opts.Ledger, payments: opts.Payments, isSelf: opts.IsSelf, orders: opts.Orders,
		key: opts.LinkKey, baseURL: strings.TrimRight(opts.BaseURL, "/"), joinPath: "/" + strings.Trim(pick(opts.JoinPath, "/join"), "/"),
		inviteTTL: time.Duration(max(opts.InviteDays, 0)) * 24 * time.Hour, resetTTL: time.Duration(max(opts.ResetMinutes, 0)) * time.Minute,
		defHold: opts.DefaultHoldDays, canAdd: opts.CanAdd, now: opts.Now, log: opts.Logger,
		assets: opts.Assets, assetRef: pick(opts.AssetRefParam, "ref"), termsOwn: opts.TermsVars}
	m.refPath = "/" + strings.Trim(pick(opts.ReferralPath, "/r/"), "/") + "/"
	m.siteURL = opts.SiteURL
	m.landing, m.cookie, m.portalURL, m.scopeFn = opts.LandingURL, pick(opts.CookieName, "aff_ref"), opts.PortalURL, opts.Scope
	m.tokenTTL = time.Duration(max(opts.TokenHours, 0)) * time.Hour
	if m.tokenTTL == 0 {
		m.tokenTTL = 12 * time.Hour
	}
	if m.inviteTTL == 0 {
		m.inviteTTL = 14 * 24 * time.Hour
	}
	if m.resetTTL == 0 {
		m.resetTTL = time.Hour
	}
	if m.defHold <= 0 {
		m.defHold = 14
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.log == nil {
		m.log = slog.Default()
	}
	if err := m.openSigning(opts.Signing); err != nil {
		return nil, err
	}
	var listen func(string, events.Listener)
	if d := opts.Events; d != nil {
		listen, m.dispatch = d.Listen, func(n string, p any) { _ = d.Dispatch(n, p) }
	} else {
		listen, m.dispatch = events.Listen, func(n string, p any) { _ = events.Dispatch(n, p) }
	}
	if m.payments != nil {
		listen(payment.EventPayoutUpdated, func(p any) error {
			if e, ok := p.(payment.PayoutStatusEvent); ok && e.Payout != nil && e.Payout.Metadata["affiliate"] != "" {
				if err := m.onPayoutEvent(context.Background(), e.Payout); err != nil {
					m.log.Error("affiliates: payout", "payout", e.Payout.ID, "error", err)
				}
			}
			return nil
		})
	}
	return m, nil
}

// Orders is the hook an app implements to let agents place orders from the
// affiliate portal. The order lives in the app; the engine only credits the
// sale it later pushes in (Sale.AgentID). v0.1 declares it and does not use
// it.
type Orders interface {
	// Catalog is what the agent can order.
	Catalog(ctx context.Context) ([]CatalogItem, error)
	// PlaceOrder places an order for a customer of the agent.
	PlaceOrder(ctx context.Context, a *Affiliate, o Order) (*OrderSummary, error)
	// Orders lists the agent's orders.
	Orders(ctx context.Context, a *Affiliate) ([]OrderSummary, error)
}

// CatalogItem is something an agent can order.
type CatalogItem struct {
	ProductRef  string `json:"product_ref"`
	CategoryRef string `json:"category_ref,omitempty"`
	Name        string `json:"name"`
	Price       int64  `json:"price"`
	Currency    string `json:"currency"`
}

// OrderLine is a line of an order.
type OrderLine struct {
	ProductRef string  `json:"product_ref"`
	Qty        float64 `json:"qty"`
}

// Order is what an agent orders for a customer.
type Order struct {
	CustomerRef string      `json:"customer_ref,omitempty"`
	Customer    string      `json:"customer,omitempty"`
	Lines       []OrderLine `json:"lines"`
	Note        string      `json:"note,omitempty"`
}

// OrderSummary is an order as the portal lists it.
type OrderSummary struct {
	Ref      string    `json:"ref"`
	Customer string    `json:"customer,omitempty"`
	Total    int64     `json:"total"`
	Currency string    `json:"currency"`
	Status   string    `json:"status,omitempty"`
	At       time.Time `json:"at"`
}

// Now is the manager's clock (Options.Now).
func (m *Manager) Now() time.Time { return m.now() }

// OrdersHook returns the app's orders hook, or nil.
func (m *Manager) OrdersHook() Orders { return m.orders }

func pick(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func newID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

// Event names. Apps post into their own books from them.
const (
	EventCommissionCreated  = "affiliates.commission.created"
	EventCommissionPayable  = "affiliates.commission.payable"
	EventCommissionReversed = "affiliates.commission.reversed"
	EventPayoutRecorded     = "affiliates.payout.recorded"
	EventPayoutUpdated      = "affiliates.payout.updated"
	EventInvited            = "affiliates.invited"
	// EventTermsAccepted: an affiliate accepted the program's terms.
	EventTermsAccepted = "affiliates.terms.accepted"
	// EventPaperSent: an affiliate signed the terms on paper and sent photos
	// or a scan (Event.Paper), for the staff in Notify to check.
	EventPaperSent = "affiliates.terms.paper_sent"
	// EventPaperReturned: staff sent it back, with Event.Reason.
	EventPaperReturned = "affiliates.terms.paper_returned"
	// Reminders (SendReminders): an invitation not used, an application
	// waiting (to the staff in Notify), terms not accepted.
	EventRemindInvite      = "affiliates.remind.invite"
	EventRemindApplication = "affiliates.remind.application"
	EventRemindTerms       = "affiliates.remind.terms"
	// EventAffiliatePrefix plus the status ("active", "suspended", ...) is
	// the event of a status change.
	EventAffiliatePrefix = "affiliates.affiliate."
)

// Event is the payload of every event the engine dispatches.
type Event struct {
	TenantID   string
	Affiliate  *Affiliate
	Commission *Commission
	Payout     *Payout
	Invite     *Invite
	// Amount is the amount this event moves: the commission, the part
	// reversed, the part now payable, the payout. In Currency.
	Amount   int64
	Currency string
	Reason   string
	At       time.Time
	// Notify are the staff to tell (an application, a reminder of one).
	Notify []string
	// Offer is what the invitee would earn, in words (OfferText).
	Offer string
	// Code and Link are the affiliate's referral code and link, on the
	// active event.
	Code, Link string
	// ShareReason says the rejection reason may be told to the applicant.
	ShareReason bool
	// Acceptance is the terms accepted (EventTermsAccepted).
	Acceptance *Acceptance
	// News and Reward are what was sent or promised, and Affiliates who it is
	// for (EventNewsSent, EventRewardOffered).
	News       *News
	Reward     *Reward
	Affiliates []*Affiliate
	// Customer is the customer who came (EventCustomerLinked).
	Customer *Link
	// Paper is the signed copy of EventPaperSent and EventPaperReturned.
	Paper *SignedPaper
}

// ---- records kept as docs ------------------------------------------------------------------

const (
	kindProgram    = "program"
	kindPlan       = "plan"
	kindAffiliate  = "affiliate"
	kindCredential = "credential"
	kindInvite     = "invite"
	kindCode       = "code"
	kindLink       = "link"
	kindSale       = "sale"
	kindRefund     = "refund"
	kindCommission = "commission"
	kindPayout     = "payout"
	kindTier       = "tier"
	kindCampaign   = "campaign"
	kindAcceptance = "acceptance"
	kindPaper      = "paper"
)

type record interface {
	doc() Doc
	ver() *int
}

func (p *Program) ver() *int { return &p.Version }
func (p *Program) doc() Doc {
	return Doc{Kind: kindProgram, ID: p.ID, Tenant: p.TenantID, Uniq: "tenant:" + p.TenantID, Search: lower(p.Name), CreatedAt: p.CreatedAt}
}

func (p *Plan) ver() *int { return &p.Version }
func (p *Plan) doc() Doc {
	d := Doc{Kind: kindPlan, ID: p.ID, Tenant: p.TenantID, Search: lower(p.Name), CreatedAt: p.CreatedAt}
	if p.Default {
		d.K1 = "default"
	}
	return d
}

func (t *Tier) ver() *int { return &t.Version }
func (t *Tier) doc() Doc {
	return Doc{Kind: kindTier, ID: t.ID, Tenant: t.TenantID, Search: lower(t.Name), CreatedAt: t.CreatedAt}
}

func (c *Campaign) ver() *int { return &c.Version }
func (c *Campaign) doc() Doc {
	return Doc{Kind: kindCampaign, ID: c.ID, Tenant: c.TenantID, K1: strings.ToUpper(strings.TrimSpace(c.Code)),
		Search: lower(c.Name, c.Code), CreatedAt: c.CreatedAt}
}

func (a *Affiliate) ver() *int { return &a.Version }
func (a *Affiliate) doc() Doc {
	return Doc{Kind: kindAffiliate, ID: a.ID, Tenant: a.TenantID, K1: a.PlanID, K2: string(a.Status), K4: strings.ToLower(a.Email),
		Uniq: "email:" + a.TenantID + ":" + strings.ToLower(a.Email), Search: lower(a.Name, a.Email, a.Profile.Phone, a.Profile.Company), CreatedAt: a.CreatedAt}
}

func (a *Acceptance) ver() *int { return &a.Version }
func (a *Acceptance) doc() Doc {
	return Doc{Kind: kindAcceptance, ID: a.ID, Tenant: a.TenantID, K1: a.AffiliateID, Search: lower(a.Name), CreatedAt: a.AcceptedAt}
}

func (c *credential) ver() *int { return &c.Version }
func (c *credential) doc() Doc {
	return Doc{Kind: kindCredential, ID: c.ID, Tenant: c.TenantID, K1: strings.ToLower(c.Email), CreatedAt: c.CreatedAt}
}

func (i *Invite) ver() *int { return &i.Version }
func (i *Invite) doc() Doc {
	return Doc{Kind: kindInvite, ID: i.ID, Tenant: i.TenantID, K1: strings.ToLower(i.Email), K2: string(i.Status),
		Search: lower(i.Email, i.Name), CreatedAt: i.CreatedAt}
}

func (c *Code) ver() *int { return &c.Version }
func (c *Code) doc() Doc {
	return Doc{Kind: kindCode, ID: c.ID, Tenant: c.TenantID, K1: c.AffiliateID, K4: c.Code, Uniq: "code:" + c.TenantID + ":" + c.Code,
		Search: lower(c.Code, c.Label), CreatedAt: c.CreatedAt}
}

func (l *Link) ver() *int { return &l.Version }
func (l *Link) doc() Doc {
	d := Doc{Kind: kindLink, ID: l.ID, Tenant: l.TenantID, K1: l.CustomerRef, K2: string(l.Status), K3: l.AffiliateID,
		Search: lower(l.CustomerRef, l.CustomerLabel), CreatedAt: l.CreatedAt}
	if l.Status == LinkLive {
		d.Uniq = "live:" + l.TenantID + ":" + l.CustomerRef
	}
	return d
}

func (s *SaleRecord) ver() *int { return &s.Version }
func (s *SaleRecord) doc() Doc {
	return Doc{Kind: kindSale, ID: s.ID, Tenant: s.TenantID, K1: s.Ref, K2: string(s.Status), K3: s.AffiliateID, K4: s.CustomerRef,
		Uniq: "ref:" + s.TenantID + ":" + s.Ref, Search: lower(s.Ref, s.CustomerName, s.Code), CreatedAt: s.CreatedAt}
}

func (r *RefundRecord) ver() *int { return &r.Version }
func (r *RefundRecord) doc() Doc {
	return Doc{Kind: kindRefund, ID: r.ID, Tenant: r.TenantID, K1: r.SaleRef, Uniq: "ref:" + r.TenantID + ":" + r.Ref,
		Search: lower(r.Ref, r.SaleRef), CreatedAt: r.CreatedAt}
}

func (c *Commission) ver() *int { return &c.Version }
func (c *Commission) doc() Doc {
	d := Doc{Kind: kindCommission, ID: c.ID, Tenant: c.TenantID, K1: c.AffiliateID, K2: string(c.Status), K3: c.SaleRef, K4: c.CustomerRef,
		Uniq: "sale:" + c.TenantID + ":" + c.SaleRef, Search: lower(c.SaleRef, c.CustomerLabel, c.Code), CreatedAt: c.CreatedAt}
	if c.Status == CommissionPending {
		d.Due = c.HoldUntil
	}
	return d
}

func (p *Payout) ver() *int { return &p.Version }
func (p *Payout) doc() Doc {
	d := Doc{Kind: kindPayout, ID: p.ID, Tenant: p.TenantID, K1: p.AffiliateID, K2: p.Currency, K3: p.PaymentPayoutID, K4: p.BatchID,
		Search: lower(p.Reference, p.Method), CreatedAt: p.CreatedAt}
	if p.Key != "" {
		d.Uniq = "key:" + p.TenantID + ":" + p.Key
	}
	return d
}

// ---- typed access over the Store -------------------------------------------------------------

func (m *Manager) create(ctx context.Context, r record) error {
	d := r.doc()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = m.now()
	}
	*r.ver() = 0
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	d.Body = b
	return m.store.Create(ctx, &d)
}

func (m *Manager) save(ctx context.Context, r record) error {
	d := r.doc()
	d.Version = *r.ver()
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	d.Body = b
	if err := m.store.Update(ctx, &d); err != nil {
		return err
	}
	*r.ver() = d.Version
	return nil
}

func decode[T any, P interface {
	*T
	record
}](d *Doc) (P, error) {
	var v T
	p := P(&v)
	if err := json.Unmarshal(d.Body, p); err != nil {
		return nil, err
	}
	*p.ver() = d.Version
	return p, nil
}

// get loads a record by id; a record outside the caller's scope is
// ErrNotFound.
func get[T any, P interface {
	*T
	record
}](ctx context.Context, m *Manager, kind, id string) (P, error) {
	s, err := resolve(ctx)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, ErrNotFound
	}
	d, err := m.store.Get(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	if !s.owns(d.Tenant) {
		return nil, ErrNotFound
	}
	return decode[T, P](d)
}

func find[T any, P interface {
	*T
	record
}](ctx context.Context, m *Manager, kind string, f Filter) ([]P, int, error) {
	s, err := resolve(ctx)
	if err != nil {
		return nil, 0, err
	}
	f.Tenant, f.AllTenants = s.tenant, s.all
	docs, n, err := m.store.Find(ctx, kind, f)
	if err != nil {
		return nil, 0, err
	}
	out := make([]P, 0, len(docs))
	for _, d := range docs {
		v, err := decode[T, P](d)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, n, nil
}

// change loads a record, applies fn and saves it, retrying on conflicts.
func change[T any, P interface {
	*T
	record
}](ctx context.Context, m *Manager, kind, id string, fn func(v P) error) (P, error) {
	for range 8 {
		v, err := get[T, P](ctx, m, kind, id)
		if err != nil {
			return nil, err
		}
		if err := fn(v); err != nil {
			return nil, err
		}
		err = m.save(ctx, v)
		if errors.Is(err, ErrConflict) {
			continue
		}
		return v, err
	}
	return nil, ErrConflict
}

// at returns ctx scoped to a record's tenant, for work found by id or by a
// scan across tenants.
func at(ctx context.Context, tenant string) context.Context { return ForTenant(ctx, tenant) }

func (m *Manager) emit(name, tenant string, e Event) {
	e.TenantID = tenant
	if e.At.IsZero() {
		e.At = m.now()
	}
	m.dispatch(name, e)
}
