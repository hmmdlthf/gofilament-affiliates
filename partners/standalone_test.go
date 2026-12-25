package partners_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/events"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
	"github.com/hmmdlthf/golaravel/pkg/payment"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
)

// The partner programs run on any billing.Service. These tests use the
// smallest one that works (fakeBilling), so they also show what an app without
// gofilament-saas has to write. gofilament-saas tests the programs in full on
// its own billing.

// fakeBilling is a billing.Service in memory: monthly prices, one invoice per
// period, no trials, no proration.
type fakeBilling struct {
	pay       *payment.Manager
	inv       *invoice.Manager
	issuer    string
	ev        *events.Dispatcher
	now       func() time.Time
	plans     []*billing.Plan
	prices    []*billing.Price
	customers []*billing.Customer
	subs      []*billing.Subscription
	pricer    billing.PriceFunc
	renewal   []func(context.Context, *billing.Subscription)
}

var _ billing.Service = (*fakeBilling)(nil)

func find[T any](list []*T, ok func(*T) bool) (*T, error) {
	for _, v := range list {
		if ok(v) {
			return v, nil
		}
	}
	return nil, billing.ErrNotFound
}

func (b *fakeBilling) Payments() *payment.Manager   { return b.pay }
func (b *fakeBilling) Invoices() *invoice.Manager   { return b.inv }
func (b *fakeBilling) GatewayID() string            { return "test" }
func (b *fakeBilling) IssuerID() string             { return b.issuer }
func (b *fakeBilling) PayLink(id string) string     { return "https://app.test/pay/" + id }
func (b *fakeBilling) InvoiceLink(id string) string { return "https://app.test/invoice/" + id }

func (b *fakeBilling) Plan(_ context.Context, id string) (*billing.Plan, error) {
	return find(b.plans, func(p *billing.Plan) bool { return p.ID == id })
}
func (b *fakeBilling) Plans(context.Context) ([]*billing.Plan, error) { return b.plans, nil }
func (b *fakeBilling) Price(_ context.Context, id string) (*billing.Price, error) {
	return find(b.prices, func(p *billing.Price) bool { return p.ID == id })
}
func (b *fakeBilling) Prices(_ context.Context, planID string) ([]*billing.Price, error) {
	var out []*billing.Price
	for _, p := range b.prices {
		if planID == "" || p.PlanID == planID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (b *fakeBilling) EnsureCustomer(ctx context.Context, c billing.Customer) (*billing.Customer, error) {
	if old, err := b.CustomerByTenant(ctx, c.TenantID); err == nil {
		return old, nil
	}
	c.ID = fmt.Sprintf("cus_%d", len(b.customers)+1)
	b.customers = append(b.customers, &c)
	return &c, nil
}
func (b *fakeBilling) Customer(_ context.Context, id string) (*billing.Customer, error) {
	return find(b.customers, func(c *billing.Customer) bool { return c.ID == id })
}
func (b *fakeBilling) CustomerByTenant(_ context.Context, id string) (*billing.Customer, error) {
	return find(b.customers, func(c *billing.Customer) bool { return c.TenantID == id })
}
func (b *fakeBilling) Customers(context.Context, billing.CustomerQuery) ([]*billing.Customer, int, error) {
	return b.customers, len(b.customers), nil
}

func (b *fakeBilling) Subscribe(ctx context.Context, customerID string, req billing.SubscribeRequest) (*billing.Subscription, error) {
	c, err := b.Customer(ctx, customerID)
	if err != nil {
		return nil, err
	}
	p, err := b.Price(ctx, req.PriceID)
	if err != nil {
		return nil, err
	}
	s := &billing.Subscription{ID: fmt.Sprintf("sub_%d", len(b.subs)+1), CustomerID: c.ID, TenantID: c.TenantID,
		PlanID: p.PlanID, PriceID: p.ID, Quantity: max(req.Quantity, 1), Status: billing.Active, Collection: p.Collection,
		Currency: p.Currency, CurrentPeriodStart: b.now(), CurrentPeriodEnd: b.now().AddDate(0, 1, 0),
		BilledTo: req.BilledTo, CreatedAt: b.now()}
	b.subs = append(b.subs, s)
	if s.BilledTo != "" { // the partner is charged for the period, not the customer
		return s, b.ev.Dispatch(billing.EventPeriodStarted, billing.Event{Subscription: s,
			PeriodStart: s.CurrentPeriodStart, PeriodEnd: s.CurrentPeriodEnd})
	}
	line := invoice.Line{Description: p.Label(), Amount: p.Amount, Meta: map[string]string{billing.LineFee: billing.FeeRecurring}}
	if b.pricer != nil {
		if o, ok := b.pricer(ctx, s, p, b.now()); ok {
			line.Amount = o.Amount
			line.Meta[billing.LineCost] = fmt.Sprint(o.Cost)
		}
	}
	ictx := invoice.ForPlatform(ctx)
	inv, err := b.inv.CreateDraft(ictx, invoice.Invoice{IssuerID: b.issuer, Currency: p.Currency,
		Customer: invoice.Party{Name: c.Name}, Lines: []invoice.Line{line},
		Meta: map[string]string{billing.MetaCustomer: c.ID, billing.MetaSubscription: s.ID}})
	if err == nil {
		inv, err = b.inv.Finalize(ictx, inv.ID)
	}
	if err != nil {
		return nil, err
	}
	s.LatestInvoiceID = inv.ID
	return s, nil
}
func (b *fakeBilling) Subscription(_ context.Context, id string) (*billing.Subscription, error) {
	return find(b.subs, func(s *billing.Subscription) bool { return s.ID == id })
}
func (b *fakeBilling) LiveSubscription(_ context.Context, tenant string) (*billing.Subscription, error) {
	return find(b.subs, func(s *billing.Subscription) bool { return s.TenantID == tenant && s.Status.Live() })
}
func (b *fakeBilling) ChangePlan(ctx context.Context, id string, req billing.ChangeRequest) (*billing.Subscription, error) {
	s, err := b.Subscription(ctx, id)
	if err == nil && req.PriceID != "" {
		s.PriceID = req.PriceID
	}
	return s, err
}
func (b *fakeBilling) Cancel(ctx context.Context, id string, atEnd bool, reason string) (*billing.Subscription, error) {
	s, err := b.Subscription(ctx, id)
	if err == nil {
		if s.CancelAtPeriodEnd, s.CancelReason = atEnd, reason; !atEnd {
			s.Status = billing.Canceled
		}
	}
	return s, err
}
func (b *fakeBilling) Resume(ctx context.Context, id string) (*billing.Subscription, error) {
	s, err := b.Subscription(ctx, id)
	if err == nil {
		s.CancelAtPeriodEnd = false
	}
	return s, err
}
func (b *fakeBilling) SetBilledTo(ctx context.Context, id, partner string) (*billing.Subscription, error) {
	s, err := b.Subscription(ctx, id)
	if err == nil {
		s.BilledTo = partner
	}
	return s, err
}
func (b *fakeBilling) BeforeRenewal(fn func(context.Context, *billing.Subscription)) {
	b.renewal = append(b.renewal, fn)
}
func (b *fakeBilling) UsePricer(fn billing.PriceFunc) { b.pricer = fn }

// world is an app that runs partner programs on fakeBilling.
type world struct {
	t   *testing.T
	b   *fakeBilling
	m   *partners.Manager
	l   *ledger.Ledger
	now time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	w := &world{t: t, now: time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return w.now }
	ev := events.NewDispatcher()
	reg := payment.NewRegistry()
	reg.Register(payment.TestDriver())
	pay := payment.NewManager(payment.Options{Registry: reg, BaseURL: "https://app.test", Events: ev})
	w.ok(pay.SaveGateway(ctx, &payment.GatewayConfig{ID: "test", Driver: "test", Enabled: true,
		Settings: map[string]string{"signing_secret": "s"}}))
	inv := invoice.New(invoice.Options{Events: ev, Now: clock})
	iss, err := inv.SaveIssuer(ctx, &invoice.Issuer{Party: invoice.Party{Name: "Acme"}})
	w.ok(err)
	w.b = &fakeBilling{pay: pay, inv: inv, issuer: iss.ID, ev: ev, now: clock,
		plans: []*billing.Plan{{ID: "pro", Key: "pro", Name: "Pro", Public: true}},
		prices: []*billing.Price{{ID: "pro_usd", PlanID: "pro", Currency: "USD", Amount: 10000,
			Interval: billing.Monthly, IntervalCount: 1, Collection: billing.CollectInvoice}}}
	w.l = ledger.New(ledger.Options{Now: clock})
	w.m, err = partners.New(partners.Options{Store: partners.NewMemoryStore(), Billing: w.b, Ledger: w.l, Events: ev,
		Config:  partners.Config{Agents: true, Resellers: true},
		BaseURL: "https://app.test", LinkKey: []byte("k"), Now: clock, AccessRoles: map[string]string{"MANAGER": "Manager"},
		ProvisionTenant: func(_ context.Context, p *partners.Partner) (string, error) { return "org-" + p.ID, nil },
		ProvisionCustomer: func(_ context.Context, _ *partners.Partner, c partners.NewCustomer) (string, error) {
			return "cust-" + strings.Split(c.Email, "@")[0], nil
		}})
	w.ok(err)
	return w
}

func (w *world) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

// active takes a partner from application to active.
func (w *world) active(kind partners.Kind, name string, mode partners.BillingMode) *partners.Partner {
	w.t.Helper()
	ctx, m := context.Background(), w.m
	_, err := m.UpdateSettings(ctx, func(s *partners.Settings) error {
		s.Join = map[partners.Kind]partners.JoinMode{kind: partners.JoinOpen}
		return nil
	})
	w.ok(err)
	_, err = m.PublishAgreement(ctx, partners.Agreement{Kind: kind, Title: "Agreement", Body: "{{partner.name}} agrees."})
	w.ok(err)
	p, err := m.Apply(ctx, partners.Application{Kind: kind, Name: name, Email: strings.ToLower(name) + "@partner.test", Country: "gb", TaxID: "GB1"})
	w.ok(err)
	_, err = m.Approve(ctx, p.ID, partners.ApproveRequest{By: "staff", BillingMode: mode})
	w.ok(err)
	p, err = m.UpdatePartner(ctx, p.ID, "staff", func(p *partners.Partner) error { p.Address = "1 Main St"; return nil })
	w.ok(err)
	terms, err := m.CurrentAgreements(ctx, p)
	w.ok(err)
	_, err = m.Accept(ctx, p.ID, terms[0].ID, partners.AcceptInfo{UserID: "u1"})
	w.ok(err)
	step := partners.StepPayoutAccount
	if mode == partners.PartnerBills {
		step = partners.StepBilling
	}
	p, err = m.CompleteStep(ctx, p.ID, step, true, "staff")
	w.ok(err)
	if p.Status != partners.Active {
		w.t.Fatalf("%s is %s", name, p.Status)
	}
	return p
}

func (w *world) payInvoice(id string) *invoice.Invoice {
	w.t.Helper()
	ctx := invoice.ForPlatform(context.Background())
	inv, err := w.b.inv.Invoice(ctx, id)
	w.ok(err)
	inv, err = w.b.inv.RecordPayment(ctx, id, invoice.PaymentRecord{Ref: "bank-" + id, Amount: inv.AmountDue})
	w.ok(err)
	return inv
}

// posting returns the entries of a transaction as "account code amount".
func (w *world) posting(key string) string {
	w.t.Helper()
	ctx := ledger.ForPlatform(context.Background())
	tx, err := w.l.TransactionByKey(ctx, key)
	if err != nil {
		w.t.Fatalf("no transaction %q: %v", key, err)
	}
	var out []string
	for _, e := range tx.Entries {
		a, err := w.l.Account(ctx, e.AccountID)
		w.ok(err)
		out = append(out, fmt.Sprintf("%s %d", a.Code, e.Amount))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func (w *world) posted(key string, want ...string) {
	w.t.Helper()
	slices.Sort(want)
	if got := w.posting(key); got != strings.Join(want, ", ") {
		w.t.Errorf("%s posted\n  %s\nwant\n  %s", key, got, strings.Join(want, ", "))
	}
}

// Accounting reads these: the account codes, transaction keys and metadata
// below are stored in live ledgers and invoices, so they must never change.
// They are spelled out on purpose instead of using the package's constants.

func TestAgentOnAnyBilling(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	_, err := m.SaveProgram(ctx, &partners.Program{Name: "Default", Default: true, HoldDays: 30,
		Rules: []partners.Rule{{Type: partners.Percent, Rate: 2000}}})
	w.ok(err)
	agent := w.active(partners.Agent, "Agency", "")
	codes, err := m.Codes(ctx, agent.ID)
	w.ok(err)
	c, err := w.b.EnsureCustomer(ctx, billing.Customer{TenantID: "shop", Name: "Shop", Email: "owner@shop.test"})
	w.ok(err)
	_, err = m.Attribute(ctx, partners.AttributeRequest{TenantID: "shop", Code: codes[0].ID})
	w.ok(err)

	s, err := w.b.Subscribe(ctx, c.ID, billing.SubscribeRequest{PriceID: "pro_usd"})
	w.ok(err)
	w.payInvoice(s.LatestInvoiceID)
	list, _, err := m.Commissions(ctx, partners.CommissionQuery{PartnerID: agent.ID})
	w.ok(err)
	if len(list) != 1 || list[0].Amount != 2000 || list[0].Status != partners.Pending {
		t.Fatalf("commissions %+v", list)
	}
	com, acct := list[0], "partner:"+agent.ID
	w.posted("commission:"+com.ID, "partners:commission_expense 2000", acct+":pending -2000")

	w.now = w.now.AddDate(0, 0, 31)
	if r, err := m.RunDue(ctx); err != nil || r.Approved != 1 {
		t.Fatalf("run %+v %v", r, err)
	}
	w.posted("commission:"+com.ID+":approve", acct+":pending 2000", acct+":payable -2000")

	po, err := m.RecordPayout(ctx, partners.PayoutRequest{PartnerID: agent.ID, Amount: 2000, Currency: "USD", Reference: "wire 1", By: "staff"})
	w.ok(err)
	w.posted("payout:"+po.ID, acct+":payable 2000", "partners:payout_cash -2000")

	for _, key := range []string{"commission:" + com.ID, "payout:" + po.ID} {
		tx, err := w.l.TransactionByKey(ledger.ForPlatform(ctx), key)
		w.ok(err)
		if tx.Meta["partner"] != agent.ID {
			t.Errorf("%s has no partner in its metadata: %v", key, tx.Meta)
		}
	}
}

func TestResellerOnAnyBilling(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	_, err := m.SaveTier(ctx, &partners.Tier{Kind: partners.Reseller, Key: "registered", Name: "Registered", Rank: 1, Discount: 2000, PaymentTermsDays: 15})
	w.ok(err)
	r := w.active(partners.Reseller, "Wholesale", partners.PartnerBills)

	// prepaid money, by a top-up invoice
	top, _, err := m.TopUp(ctx, r.ID, 3000, "USD")
	w.ok(err)
	if top.Meta["partner_topup"] != r.ID {
		t.Errorf("top-up invoice metadata %v", top.Meta)
	}
	w.payInvoice(top.ID)
	w.posted("topup:"+top.ID, "partners:prepaid_receipts 3000", "partner:"+r.ID+":prepaid -3000")

	// an order for a customer: the reseller owes list less 20%
	c, _, err := m.CreateCustomer(ctx, r.ID, partners.NewCustomer{Name: "Beta", Email: "beta@beta.test"})
	w.ok(err)
	s, err := m.Order(ctx, r.ID, c.TenantID, partners.OrderRequest{PriceID: "pro_usd"})
	w.ok(err)
	if s.BilledTo != r.ID {
		t.Fatalf("billed to %q", s.BilledTo)
	}
	charges, _, err := m.Charges(ctx, partners.ChargeQuery{BuyerID: r.ID})
	w.ok(err)
	if len(charges) != 1 || charges[0].Amount != 8000 {
		t.Fatalf("charges %+v", charges)
	}
	own, _, err := m.CustomerInvoices(ctx, r.ID, 1, 10)
	w.ok(err)
	if len(own) != 1 || own[0].Meta["partner_customer_invoice"] != "1" || own[0].Meta["partner"] != r.ID {
		t.Fatalf("the reseller's own invoices %+v", own)
	}

	_, err = m.SetPayBy(ctx, r.ID, partners.PayByPrepaid, "staff")
	w.ok(err)
	// next month's statement takes the prepaid money first
	w.now = time.Date(2026, 2, 2, 12, 0, 0, 0, time.UTC)
	_, err = m.RunDue(ctx)
	w.ok(err)
	invs, _, err := w.b.inv.Invoices(invoice.ForPlatform(ctx), invoice.Query{})
	w.ok(err)
	i := slices.IndexFunc(invs, func(v *invoice.Invoice) bool { return v.Meta["partner_statement"] != "" })
	if i < 0 {
		t.Fatal("no statement was issued")
	}
	if st := invs[i]; st.Total != 8000 || st.AmountDue != 5000 || st.Meta["partner"] != r.ID {
		t.Fatalf("statement total %d due %d meta %v", st.Total, st.AmountDue, st.Meta)
	}
	if _, ok := invs[i].Meta["seller"]; !ok {
		t.Error("the statement doesn't name its seller")
	}
	txs, _, err := w.l.Transactions(ledger.ForPlatform(ctx), ledger.TxQuery{})
	w.ok(err)
	i = slices.IndexFunc(txs, func(tx *ledger.Transaction) bool { return strings.HasPrefix(tx.Key, "prepaid:") })
	if i < 0 {
		t.Fatal("the prepaid money used was not posted under prepaid:")
	}
	w.posted(txs[i].Key, "partner:"+r.ID+":prepaid 3000", "partners:statement_income -3000")
}

func TestLedgerNamesNeverChange(t *testing.T) {
	for got, want := range map[string]string{
		partners.AccountCommissionExpense: "partners:commission_expense",
		partners.AccountCollections:       "partners:collections",
		partners.AccountPayoutCash:        "partners:payout_cash",
		partners.AccountPrepaidReceipts:   "partners:prepaid_receipts",
		partners.AccountStatementIncome:   "partners:statement_income",
		partners.PendingAccount("p1"):     "partner:p1:pending",
		partners.PayableAccount("p1"):     "partner:p1:payable",
		partners.InTransitAccount("p1"):   "partner:p1:in_transit",
		partners.PrepaidAccount("p1"):     "partner:p1:prepaid",
		billing.MetaCustomer:              "saas_customer",
		billing.MetaSubscription:          "saas_subscription",
		billing.MetaInvoice:               "saas_invoice",
		billing.EventPeriodStarted:        "saas.subscription.period_started",
		billing.EventPlanChanged:          "saas.subscription.plan_changed",
	} {
		if got != want {
			t.Errorf("%q must stay %q", got, want)
		}
	}
}
