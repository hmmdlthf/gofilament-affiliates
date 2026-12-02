package affiliates

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/golaravel/pkg/payment"
)

// Payouts:
//
//   - RecordPayout records money paid outside the engine (cash, bank, credit
//     against what the affiliate owes the shop): it comes off the payable
//     balance at once.
//   - CreatePayoutBatches makes draft batches through golaravel payout
//     drivers (Stripe Connect, PayPal Payouts, manual_payout), one per
//     gateway, of every active affiliate owed at least the program's
//     threshold. Each amount moves from payable to "in transit" at once, so
//     it is never paid twice. Staff review the drafts and send them
//     (SendPayoutBatch) or cancel them (CancelPayoutBatch). Payout events then
//     settle the ledger: paid goes to "paid", failed or canceled goes back
//     to payable, returned (after being paid) goes back to payable.
//
// All of it runs in one tenant's scope, in the tenant's payment scope.

func pctx(ctx context.Context, tenant string) context.Context { return payment.ForTenant(ctx, tenant) }

// Payout states in the ledger.
const (
	payoutReserved = "reserved"
	payoutReleased = "released"
	payoutPaid     = "paid"
	payoutReturned = "returned"
)

// Payout statuses of a manual payout.
const PayoutRecorded = "recorded"

// Payout returns a payout.
func (m *Manager) Payout(ctx context.Context, id string) (*Payout, error) {
	return get[Payout](ctx, m, kindPayout, id)
}

// Payouts lists an affiliate's payouts (every affiliate's with ""), newest
// first.
func (m *Manager) Payouts(ctx context.Context, affiliateID string, page, perPage int) ([]*Payout, int, error) {
	return find[Payout](ctx, m, kindPayout, Filter{K1: affiliateID, Page: page, PerPage: perPage})
}

// PayoutRequest records a manual payout.
type PayoutRequest struct {
	AffiliateID string
	Amount      int64
	Currency    string
	// Method is how it was paid: "cash", "bank_transfer", "credit", ...
	Method    string
	Reference string
	Note      string
	PaidAt    time.Time
	By        string
	// Key makes the call idempotent: the same key returns the first payout.
	Key string
}

// RecordPayout records money paid to an affiliate outside the engine. It
// comes off the payable balance; the amount may be at most that balance.
// The app posts it in its own books from the affiliates.payout.recorded
// event (cash drawer, bank account, or credit on the affiliate's customer
// account).
func (m *Manager) RecordPayout(ctx context.Context, req PayoutRequest) (*Payout, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	req.Currency = strings.ToUpper(strings.TrimSpace(req.Currency))
	if req.Amount <= 0 || len(req.Currency) != 3 {
		return nil, fmt.Errorf("%w: a payout needs an amount and a currency", ErrInvalid)
	}
	a, err := m.Affiliate(ctx, req.AffiliateID)
	if err != nil {
		return nil, err
	}
	if a.Status == Pending || a.Status == Rejected {
		return nil, fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
	}
	if req.Key != "" {
		list, _, err := find[Payout](ctx, m, kindPayout, Filter{K1: a.ID})
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			if p.Key == req.Key {
				return p, nil
			}
		}
	}
	payable, err := m.payableIn(ctx, a.TenantID, a.ID, req.Currency)
	if err != nil {
		return nil, err
	}
	if req.Amount > payable {
		return nil, fmt.Errorf("%w: %s is owed", ErrInsufficient, payment.FormatMoney(max(payable, 0), req.Currency))
	}
	now := m.now()
	po := &Payout{ID: newID("po"), TenantID: a.TenantID, AffiliateID: a.ID, Amount: req.Amount, Currency: req.Currency,
		Method: pick(req.Method, "bank_transfer"), Reference: strings.TrimSpace(req.Reference), Note: req.Note, By: req.By, Key: req.Key,
		Status: PayoutRecorded, PaidAt: req.PaidAt, CreatedAt: now}
	if po.PaidAt.IsZero() {
		po.PaidAt = now
	}
	acc, err := m.accounts(ctx, a.TenantID, a.ID)
	if err != nil {
		return nil, err
	}
	if err := m.post(ctx, a.TenantID, "payout:"+po.ID, "Payout to "+a.Name, "payout:"+po.ID, po.PaidAt,
		map[string]string{"affiliate": a.ID, "reference": po.Reference}, po.Amount, po.Currency, acc.payable, acc.paid); err != nil {
		return nil, err
	}
	if err := m.create(ctx, po); err != nil {
		if errors.Is(err, ErrDuplicate) && req.Key != "" {
			// a concurrent call with the same key won
			if list, _, ferr := find[Payout](ctx, m, kindPayout, Filter{K1: a.ID}); ferr == nil {
				for _, p := range list {
					if p.Key == req.Key {
						return p, nil
					}
				}
			}
		}
		return nil, err
	}
	if err := m.markPaid(ctx, a.TenantID, a.ID); err != nil {
		return nil, err
	}
	m.emit(EventPayoutRecorded, a.TenantID, Event{Affiliate: a, Payout: po, Amount: po.Amount, Currency: po.Currency, At: po.PaidAt})
	return po, nil
}

// ---- payment accounts ------------------------------------------------------------------------

func (m *Manager) needPayments() error {
	if m.payments == nil {
		return fmt.Errorf("%w: no payments manager", ErrDisabled)
	}
	return nil
}

// PayoutGateways lists the tenant's gateways that can pay out.
func (m *Manager) PayoutGateways(ctx context.Context) ([]*payment.GatewayConfig, error) {
	if err := m.needPayments(); err != nil {
		return nil, err
	}
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	all, err := m.payments.GatewayConfigs(pctx(ctx, t))
	if err != nil {
		return nil, err
	}
	var out []*payment.GatewayConfig
	for _, g := range all {
		if d, ok := m.payments.Registry().Driver(g.Driver); ok && d.Features.Payouts && g.Enabled {
			out = append(out, g)
		}
	}
	return out, nil
}

// SetUpPayoutAccount opens a payout account for an affiliate on one of the
// tenant's payout gateways and links it. details fill the driver's
// PayoutFields (bank details for manual payouts, an email for PayPal).
func (m *Manager) SetUpPayoutAccount(ctx context.Context, affiliateID, gatewayID, currency string, details map[string]string) (*payment.PayoutAccount, error) {
	if err := m.needPayments(); err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	if !a.Status.Live() {
		return nil, fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
	}
	acct, err := m.payments.CreatePayoutAccount(pctx(ctx, a.TenantID), gatewayID, payment.PayoutAccountRequest{
		Recipient: payment.Recipient{OwnerType: "affiliate", OwnerID: a.ID, Name: a.Name, Email: a.Email, Country: a.Profile.Country,
			Currency: strings.ToUpper(currency)},
		Details: details})
	if err != nil {
		return nil, err
	}
	if _, err := change[Affiliate](ctx, m, kindAffiliate, a.ID, func(x *Affiliate) error {
		x.Payout.AccountID, x.UpdatedAt = acct.ID, m.now()
		return nil
	}); err != nil {
		return nil, err
	}
	return acct, nil
}

// PayoutAccountOf returns an affiliate's payout account (masked).
func (m *Manager) PayoutAccountOf(ctx context.Context, affiliateID string) (*payment.PayoutAccount, error) {
	if err := m.needPayments(); err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	if a.Payout.AccountID == "" {
		return nil, ErrNotFound
	}
	return m.payments.PayoutAccount(pctx(ctx, a.TenantID), a.Payout.AccountID)
}

// ---- batches ---------------------------------------------------------------------------------

// DuePayout is an affiliate owed at least their program's threshold.
type DuePayout struct {
	Affiliate *Affiliate
	Currency  string
	Amount    int64
}

// DuePayouts lists the active affiliates whose payable balance reached the
// program's payout threshold (any positive balance when there is none).
func (m *Manager) DuePayouts(ctx context.Context) ([]DuePayout, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	list, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2In: []string{string(Active), string(Suspended), string(Terminated)}, Oldest: true})
	if err != nil {
		return nil, err
	}
	var out []DuePayout
	for _, a := range list {
		bals, err := m.balances(ctx, t, a.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bals {
			th := int64(0)
			if b.Currency == prog.Currency {
				th = prog.PayoutThreshold
			}
			if b.Payable > 0 && b.Payable >= th {
				out = append(out, DuePayout{Affiliate: a, Currency: b.Currency, Amount: b.Payable})
			}
		}
	}
	return out, nil
}

// BatchResult is a batch created by CreatePayoutBatches.
type BatchResult struct {
	Batch *payment.PayoutBatch
	// Payouts are the affiliate payouts in it.
	Payouts []*Payout
}

// SkippedPayout is an affiliate owed money that couldn't be batched.
type SkippedPayout struct {
	Affiliate *Affiliate
	Currency  string
	Amount    int64
	Reason    string
}

// CreatePayoutBatches makes draft batches, one per payout gateway, of every
// affiliate owed at least the program's threshold whose payout account is
// active. The amounts move to "in transit" at once. Staff review the drafts
// and send them with SendPayoutBatch. Affiliates without a usable payout
// account come back as skipped: pay them with RecordPayout.
func (m *Manager) CreatePayoutBatches(ctx context.Context, note, by string) ([]BatchResult, []SkippedPayout, error) {
	if err := m.needPayments(); err != nil {
		return nil, nil, err
	}
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, nil, err
	}
	due, err := m.DuePayouts(ctx)
	if err != nil {
		return nil, nil, err
	}
	type item struct {
		a   *Affiliate
		acc *payment.PayoutAccount
		cur string
		amt int64
	}
	byGateway := map[string][]item{}
	var skipped []SkippedPayout
	for _, d := range due {
		skip := func(why string) {
			skipped = append(skipped, SkippedPayout{Affiliate: d.Affiliate, Currency: d.Currency, Amount: d.Amount, Reason: why})
		}
		if d.Affiliate.Status != Active && d.Affiliate.Status != Terminated && d.Affiliate.Status != Suspended {
			continue
		}
		acc, err := m.PayoutAccountOf(ctx, d.Affiliate.ID)
		if err != nil {
			skip("no payout account: record a manual payout instead")
			continue
		}
		if acc.Status != payment.AccountActive {
			skip("the payout account is " + string(acc.Status))
			continue
		}
		byGateway[acc.GatewayID] = append(byGateway[acc.GatewayID], item{d.Affiliate, acc, d.Currency, d.Amount})
	}
	gws := make([]string, 0, len(byGateway))
	for g := range byGateway {
		gws = append(gws, g)
	}
	sort.Strings(gws)
	run := newID("run") // each run is its own set of payouts, so a canceled batch can be made again
	var out []BatchResult
	for _, gw := range gws {
		items := byGateway[gw]
		reqs := make([]payment.PayoutRequest, 0, len(items))
		for _, it := range items {
			reqs = append(reqs, payment.PayoutRequest{AccountID: it.acc.ID, Amount: it.amt, Currency: it.cur,
				Key: "affiliate:" + it.a.ID + ":" + it.cur + ":" + run, Reference: "Affiliate commission", Description: "Payout to " + it.a.Name,
				Metadata: map[string]string{"affiliate": it.a.ID}})
		}
		b, err := m.payments.CreatePayoutBatch(pctx(ctx, t), gw, reqs, note, by)
		if err != nil {
			return out, skipped, err
		}
		_, list, err := m.payments.PayoutBatchSummary(pctx(ctx, t), b.ID)
		if err != nil {
			return out, skipped, err
		}
		res := BatchResult{Batch: b}
		for _, po := range list {
			pp, err := m.trackPayout(ctx, po, by)
			if err != nil {
				return out, skipped, err
			}
			res.Payouts = append(res.Payouts, pp)
		}
		out = append(out, res)
	}
	return out, skipped, nil
}

// SendPayoutBatch approves and sends a draft batch.
func (m *Manager) SendPayoutBatch(ctx context.Context, batchID, by string) (*payment.PayoutBatch, error) {
	if err := m.needPayments(); err != nil {
		return nil, err
	}
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(by) == "" {
		return nil, fmt.Errorf("%w: say who approves the batch", ErrInvalid)
	}
	return m.payments.SendPayoutBatch(pctx(ctx, t), batchID, by)
}

// CancelPayoutBatch cancels a draft batch; its amounts go back to the
// affiliates' payable balances.
func (m *Manager) CancelPayoutBatch(ctx context.Context, batchID, by string) (*payment.PayoutBatch, error) {
	if err := m.needPayments(); err != nil {
		return nil, err
	}
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	return m.payments.CancelPayoutBatch(pctx(ctx, t), batchID, by)
}

// PayoutBatches lists the tenant's payout batches.
func (m *Manager) PayoutBatches(ctx context.Context, page, perPage int) ([]*payment.PayoutBatch, int, error) {
	if err := m.needPayments(); err != nil {
		return nil, 0, err
	}
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	return m.payments.PayoutBatches(pctx(ctx, t), payment.PayoutBatchQuery{Page: page, PerPage: perPage})
}

// BatchPayouts lists the affiliate payouts of a batch.
func (m *Manager) BatchPayouts(ctx context.Context, batchID string) ([]*Payout, error) {
	out, _, err := find[Payout](ctx, m, kindPayout, Filter{K4: batchID, Oldest: true})
	return out, err
}

// trackPayout records a payout of the payments manager and reserves its
// amount.
func (m *Manager) trackPayout(ctx context.Context, po *payment.Payout, by string) (*Payout, error) {
	affID := po.Metadata["affiliate"]
	list, _, err := find[Payout](ctx, m, kindPayout, Filter{K3: po.ID, PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(list) > 0 {
		return m.syncPayout(ctx, list[0].ID, po)
	}
	a, err := m.Affiliate(ctx, affID)
	if err != nil {
		return nil, err
	}
	pp := &Payout{ID: newID("po"), TenantID: a.TenantID, AffiliateID: a.ID, Amount: po.Amount, Currency: po.Currency, Method: po.Driver,
		Reference: po.Reference, By: by, PaymentPayoutID: po.ID, BatchID: po.BatchID, GatewayID: po.GatewayID, Status: string(po.Status),
		CreatedAt: m.now()}
	if err := m.create(ctx, pp); err != nil {
		return nil, err
	}
	return m.syncPayout(ctx, pp.ID, po)
}

// syncPayout follows a payout's status into its record and the ledger.
func (m *Manager) syncPayout(ctx context.Context, id string, po *payment.Payout) (*Payout, error) {
	var from string
	pp, err := change[Payout](ctx, m, kindPayout, id, func(pp *Payout) error {
		from = pp.Status
		want := pp.State
		switch po.Status {
		case payment.PayoutPending, payment.PayoutProcessing:
			if pp.State == "" || pp.State == payoutReleased {
				want = payoutReserved
			}
		case payment.PayoutPaid:
			want = payoutPaid
		case payment.PayoutFailed, payment.PayoutCanceled:
			if pp.State == payoutReserved || pp.State == "" {
				want = payoutReleased
			}
		case payment.PayoutReturned:
			want = payoutReturned
		}
		pp.Status, pp.Failure = string(po.Status), po.FailureReason
		if po.Status == payment.PayoutPaid && pp.PaidAt.IsZero() {
			pp.PaidAt = po.PaidAt
			if pp.PaidAt.IsZero() {
				pp.PaidAt = m.now()
			}
		}
		// one ledger move per state change; the key makes a retried save
		// post it once
		for _, step := range payoutSteps(pp.State, want) {
			if err := m.postPayoutStep(ctx, pp, pp.Seq+1, step); err != nil {
				return err
			}
			pp.Seq++
			pp.State = step[1]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if pp.State == payoutPaid || pp.State == payoutReturned || pp.State == payoutReleased {
		if err := m.markPaid(ctx, pp.TenantID, pp.AffiliateID); err != nil {
			return nil, err
		}
	}
	if from != pp.Status {
		a, _ := m.Affiliate(ctx, pp.AffiliateID)
		m.emit(EventPayoutUpdated, pp.TenantID, Event{Affiliate: a, Payout: pp, Amount: pp.Amount, Currency: pp.Currency, Reason: pp.Failure})
	}
	return pp, nil
}

// payoutSteps are the ledger moves from one state to another: a payout paid
// straight from "released" (a retry) is reserved first.
func payoutSteps(from, to string) [][2]string {
	if from == to || to == "" {
		return nil
	}
	switch {
	case from == "" && to == payoutReleased:
		return nil // never reserved
	case (from == "" || from == payoutReleased) && to == payoutPaid:
		return [][2]string{{from, payoutReserved}, {payoutReserved, payoutPaid}}
	case (from == "" || from == payoutReleased) && to == payoutReturned:
		return nil // never paid
	case from == payoutReserved && to == payoutReturned:
		return [][2]string{{from, payoutPaid}, {payoutPaid, payoutReturned}}
	case from == payoutPaid && to != payoutReturned:
		return nil // only a return undoes a paid payout
	case from == payoutReturned:
		return nil
	}
	return [][2]string{{from, to}}
}

func (m *Manager) postPayoutStep(ctx context.Context, pp *Payout, seq int, step [2]string) error {
	a, err := m.accounts(ctx, pp.TenantID, pp.AffiliateID)
	if err != nil {
		return err
	}
	var desc string
	debit, credit := a.payable, a.transit
	switch step[1] {
	case payoutReserved:
		desc = "Payout on its way"
	case payoutReleased:
		debit, credit, desc = a.transit, a.payable, "Payout failed: back in the balance"
	case payoutPaid:
		debit, credit, desc = a.transit, a.paid, "Payout"
	case payoutReturned:
		debit, credit, desc = a.paid, a.payable, "Payout returned: back in the balance"
	default:
		return nil
	}
	return m.post(ctx, pp.TenantID, "payout:"+pp.ID+":"+strconv.Itoa(seq), desc, "payout:"+pp.ID, m.now(),
		map[string]string{"affiliate": pp.AffiliateID, "payout": pp.PaymentPayoutID}, pp.Amount, pp.Currency, debit, credit)
}

// onPayoutEvent follows a golaravel payout of an affiliate.
func (m *Manager) onPayoutEvent(ctx context.Context, po *payment.Payout) error {
	ctx = at(ctx, po.TenantID)
	list, _, err := find[Payout](ctx, m, kindPayout, Filter{K3: po.ID, PerPage: 1})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		// a payout sent outside CreatePayoutBatches (staff in the payments
		// screens): track it too
		_, err = m.trackPayout(ctx, po, pick(po.ApprovedBy, "payments"))
		return err
	}
	_, err = m.syncPayout(ctx, list[0].ID, po)
	return err
}

// InTransit is what an affiliate has on its way per currency.
func (m *Manager) InTransit(ctx context.Context, affiliateID string) (map[string]int64, error) {
	bals, err := m.Balances(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, b := range bals {
		if b.InTransit != 0 {
			out[b.Currency] = b.InTransit
		}
	}
	return out, nil
}
