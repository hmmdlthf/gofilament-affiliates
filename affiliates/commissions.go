package affiliates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/golaravel/golaravel/pkg/ledger"
)

// Ledger accounts. Each tenant's ledger has one expense account and, per
// affiliate, four liability accounts: what is on hold, what is payable, what
// is on its way in a payout batch, and what has been paid out so far.
const (
	AccountCommissionExpense = "affiliates:commission_expense"
)

func HoldAccount(affiliateID string) string      { return "affiliate:" + affiliateID + ":hold" }
func PayableAccount(affiliateID string) string   { return "affiliate:" + affiliateID + ":payable" }
func InTransitAccount(affiliateID string) string { return "affiliate:" + affiliateID + ":in_transit" }
func PaidAccount(affiliateID string) string      { return "affiliate:" + affiliateID + ":paid" }

// lctx is the ledger context of a tenant.
func lctx(ctx context.Context, tenant string) context.Context { return ledger.ForTenant(ctx, tenant) }

func (m *Manager) account(ctx context.Context, tenant, code, name string, t ledger.AccountType) (*ledger.Account, error) {
	return m.ledger.EnsureAccount(lctx(ctx, tenant), ledger.Account{Code: code, Name: name, Type: t})
}

type accounts struct{ expense, hold, payable, transit, paid *ledger.Account }

func (m *Manager) accounts(ctx context.Context, tenant, affID string) (*accounts, error) {
	var a accounts
	var err error
	for _, x := range []struct {
		dst  **ledger.Account
		code string
		name string
		t    ledger.AccountType
	}{
		{&a.expense, AccountCommissionExpense, "Affiliate commissions", ledger.Expense},
		{&a.hold, HoldAccount(affID), "Commissions on hold: " + affID, ledger.Liability},
		{&a.payable, PayableAccount(affID), "Commissions payable: " + affID, ledger.Liability},
		{&a.transit, InTransitAccount(affID), "Payouts in transit: " + affID, ledger.Liability},
		{&a.paid, PaidAccount(affID), "Paid out: " + affID, ledger.Liability},
	} {
		if *x.dst, err = m.account(ctx, tenant, x.code, x.name, x.t); err != nil {
			return nil, err
		}
	}
	return &a, nil
}

func (m *Manager) post(ctx context.Context, tenant, key, desc, ref string, at time.Time, meta map[string]string, amount int64, cur string, debit, credit *ledger.Account) error {
	if amount <= 0 {
		return nil
	}
	_, err := m.ledger.Post(lctx(ctx, tenant), ledger.Transaction{Key: key, Description: desc, Ref: ref, Meta: meta, PostedAt: at,
		Entries: []ledger.Entry{ledger.Debit(debit.ID, amount, cur), ledger.Credit(credit.ID, amount, cur)}})
	return err
}

// syncLedger posts every ledger transaction a commission implies. The keys
// derive from the commission, so posting again is a no-op: it is called
// after any change, and by RepairLedger.
func (m *Manager) syncLedger(ctx context.Context, c *Commission) error {
	a, err := m.accounts(ctx, c.TenantID, c.AffiliateID)
	if err != nil {
		return err
	}
	ref := "sale:" + c.SaleRef
	meta := map[string]string{"affiliate": c.AffiliateID, "commission": c.ID, "sale": c.SaleRef}
	if err := m.post(ctx, c.TenantID, "commission:"+c.ID, "Commission on "+c.SaleRef, ref, c.CreatedAt, meta, c.Amount, c.Currency, a.expense, a.hold); err != nil {
		return err
	}
	var before int64 // reversed while on hold
	for _, r := range c.Reversals {
		key := "commission:" + c.ID + ":rev:" + r.Ref
		if r.Clawback {
			err = m.post(ctx, c.TenantID, key, "Clawback on "+c.SaleRef+": "+r.Reason, ref, r.At, meta, r.Amount, c.Currency, a.payable, a.expense)
		} else {
			before += r.Amount
			err = m.post(ctx, c.TenantID, key, "Reversal on "+c.SaleRef+": "+r.Reason, ref, r.At, meta, r.Amount, c.Currency, a.hold, a.expense)
		}
		if err != nil {
			return err
		}
	}
	if !c.PayableAt.IsZero() {
		return m.post(ctx, c.TenantID, "commission:"+c.ID+":payable", "Commission payable on "+c.SaleRef, ref, c.PayableAt, meta, c.Amount-before, c.Currency, a.hold, a.payable)
	}
	return nil
}

// RepairLedger reposts the ledger transactions of every commission in the
// scope (only missing ones are written), after a failure between saving a
// commission and posting it.
func (m *Manager) RepairLedger(ctx context.Context) (int, error) {
	all, _, err := find[Commission](ctx, m, kindCommission, Filter{})
	if err != nil {
		return 0, err
	}
	for _, c := range all {
		if err := m.syncLedger(ctx, c); err != nil {
			return 0, fmt.Errorf("commission %s: %w", c.ID, err)
		}
	}
	return len(all), nil
}

// Commission returns a commission.
func (m *Manager) Commission(ctx context.Context, id string) (*Commission, error) {
	return get[Commission](ctx, m, kindCommission, id)
}

// CommissionQuery filters Commissions.
type CommissionQuery struct {
	AffiliateID string
	Status      CommissionStatus
	SaleRef     string
	CustomerRef string
	Search      string
	Page        int
	PerPage     int
}

// Commissions lists commissions, newest first.
func (m *Manager) Commissions(ctx context.Context, q CommissionQuery) ([]*Commission, int, error) {
	return find[Commission](ctx, m, kindCommission, Filter{K1: q.AffiliateID, K2: string(q.Status), K3: q.SaleRef, K4: q.CustomerRef,
		Search: q.Search, Page: q.Page, PerPage: q.PerPage})
}

// makePayable moves a pending commission to the payable balance.
func (m *Manager) makePayable(ctx context.Context, id string) (*Commission, error) {
	cur, err := get[Commission](ctx, m, kindCommission, id)
	if err != nil {
		return nil, err
	}
	if m.heldForTerms(ctx, cur.AffiliateID) {
		return nil, fmt.Errorf("%w: the affiliate hasn't accepted the terms", ErrStatus)
	}
	c, err := change[Commission](ctx, m, kindCommission, id, func(c *Commission) error {
		if c.Status != CommissionPending {
			return fmt.Errorf("%w: the commission is %s", ErrStatus, c.Status)
		}
		c.Status, c.PayableAt = CommissionPayable, m.now()
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := m.syncLedger(ctx, c); err != nil {
		return nil, err
	}
	m.emit(EventCommissionPayable, c.TenantID, Event{Commission: c, Amount: c.Net(), Currency: c.Currency})
	return c, nil
}

// MakePayable releases a pending commission before its hold ends (staff
// approving it early).
func (m *Manager) MakePayable(ctx context.Context, id string) (*Commission, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	return m.makePayable(ctx, id)
}

// DueResult is what RunDue did.
type DueResult struct {
	// Payable is how many commissions left their hold.
	Payable int
}

// RunDue makes the commissions whose hold ended payable. Call it from a
// scheduler every few minutes: in one tenant's scope for that tenant, or
// with privacy.WithBypassTenancy for every tenant at once.
func (m *Manager) RunDue(ctx context.Context) (DueResult, error) {
	var r DueResult
	list, _, err := find[Commission](ctx, m, kindCommission, Filter{K2: string(CommissionPending), DueBy: m.now(), Oldest: true})
	if err != nil {
		return r, err
	}
	for _, c := range list {
		if _, err := m.makePayable(at(ctx, c.TenantID), c.ID); err != nil {
			if errors.Is(err, ErrStatus) {
				continue // released meanwhile
			}
			return r, err
		}
		r.Payable++
	}
	return r, nil
}

// reverse takes amounts back from a commission once per ref. fn returns the
// reversals to make (it may also update the lines). During the hold they
// lower what will become payable (voiding the commission at zero); after
// it they are clawbacks against the payable balance, which may go negative
// and is carried forward.
func (m *Manager) reverse(ctx context.Context, id, ref, reason string, fn func(c *Commission) []Reversal) (*Commission, error) {
	var moved int64
	var done bool
	c, err := change[Commission](ctx, m, kindCommission, id, func(c *Commission) error {
		moved, done = 0, false
		if slices.Contains(c.Applied, ref) {
			return nil
		}
		done = true
		c.Applied = append(c.Applied, ref)
		claw := c.Owed()
		for _, r := range fn(c) {
			if r.Amount <= 0 {
				continue
			}
			if r.At.IsZero() {
				r.At = m.now()
			}
			r.Clawback, r.Reason = claw, pick(r.Reason, reason)
			c.Reversals = append(c.Reversals, r)
			moved += r.Amount
		}
		if moved > 0 && c.Net() == 0 {
			if claw {
				c.Status = CommissionReversed
			} else {
				c.Status = CommissionVoided
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !done {
		return c, nil
	}
	if err := m.syncLedger(ctx, c); err != nil {
		return nil, err
	}
	if moved > 0 {
		m.emit(EventCommissionReversed, c.TenantID, Event{Commission: c, Amount: moved, Currency: c.Currency, Reason: reason})
	}
	return c, nil
}

// Clawback takes an amount back from one commission by hand (a chargeback,
// say).
func (m *Manager) Clawback(ctx context.Context, id string, amount int64, reason, by string) (*Commission, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	if amount <= 0 || strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("%w: an amount and a reason are required", ErrInvalid)
	}
	if by != "" {
		reason += " (" + by + ")"
	}
	return m.reverse(ctx, id, "manual:"+newID("m"), reason, func(c *Commission) []Reversal {
		return []Reversal{{Ref: "manual:" + newID("m"), Amount: min(amount, c.Net())}}
	})
}

// ---- balances and statements -----------------------------------------------------------------

// Balance is what an affiliate has in one currency.
type Balance struct {
	Currency string `json:"currency"`
	// Hold is commission still in its hold period.
	Hold int64 `json:"hold"`
	// Payable is what is owed; negative after a clawback, and carried
	// forward against later commissions.
	Payable int64 `json:"payable"`
	// InTransit is in payout batches sent and not yet paid.
	InTransit int64 `json:"in_transit"`
	// Paid is everything paid out so far.
	Paid int64 `json:"paid"`
}

// Balances returns an affiliate's balances per currency.
func (m *Manager) Balances(ctx context.Context, affiliateID string) ([]Balance, error) {
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	return m.balances(ctx, a.TenantID, a.ID)
}

func (m *Manager) balances(ctx context.Context, tenant, affID string) ([]Balance, error) {
	by := map[string]*Balance{}
	for i, code := range []string{HoldAccount(affID), PayableAccount(affID), InTransitAccount(affID), PaidAccount(affID)} {
		acct, err := m.ledger.AccountByCode(lctx(ctx, tenant), code)
		if errors.Is(err, ledger.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		bals, err := m.ledger.Balances(lctx(ctx, tenant), acct.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range bals {
			x := by[b.Currency]
			if x == nil {
				x = &Balance{Currency: b.Currency}
				by[b.Currency] = x
			}
			switch i {
			case 0:
				x.Hold = b.Normal
			case 1:
				x.Payable = b.Normal
			case 2:
				x.InTransit = b.Normal
			default:
				x.Paid = b.Normal
			}
		}
	}
	out := make([]Balance, 0, len(by))
	for _, b := range by {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	return out, nil
}

// payableIn is the affiliate's payable balance in a currency.
func (m *Manager) payableIn(ctx context.Context, tenant, affID, cur string) (int64, error) {
	bals, err := m.balances(ctx, tenant, affID)
	if err != nil {
		return 0, err
	}
	for _, b := range bals {
		if b.Currency == cur {
			return b.Payable, nil
		}
	}
	return 0, nil
}

// Statement is an affiliate's payable account over a period: commissions
// that became payable, clawbacks, payouts, with opening and closing
// balances.
func (m *Manager) Statement(ctx context.Context, affiliateID, currency string, from, to time.Time) (*ledger.Statement, error) {
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	acct, err := m.ledger.AccountByCode(lctx(ctx, a.TenantID), PayableAccount(a.ID))
	if errors.Is(err, ledger.ErrNotFound) {
		return &ledger.Statement{Currency: strings.ToUpper(currency), From: from, To: to}, nil
	}
	if err != nil {
		return nil, err
	}
	return m.ledger.Statement(lctx(ctx, a.TenantID), acct.ID, currency, from, to)
}

// markPaid keeps the commissions' paid status in line with what has been
// paid out: oldest payable commissions are paid while the paid-out total
// covers them.
func (m *Manager) markPaid(ctx context.Context, tenant, affID string) error {
	bals, err := m.balances(ctx, tenant, affID)
	if err != nil {
		return err
	}
	paid := map[string]int64{}
	for _, b := range bals {
		paid[b.Currency] = b.Paid
	}
	list, _, err := find[Commission](lctx2(ctx, tenant), m, kindCommission, Filter{K1: affID, K2In: []string{string(CommissionPayable), string(CommissionPaid)}, Oldest: true})
	if err != nil {
		return err
	}
	run := map[string]int64{}
	for _, c := range list {
		run[c.Currency] += c.Net()
		want := CommissionPayable
		if run[c.Currency] <= paid[c.Currency] {
			want = CommissionPaid
		}
		if c.Status != want {
			if _, err := change[Commission](lctx2(ctx, tenant), m, kindCommission, c.ID, func(x *Commission) error {
				if x.Status == CommissionPayable || x.Status == CommissionPaid {
					x.Status = want
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func lctx2(ctx context.Context, tenant string) context.Context { return ForTenant(ctx, tenant) }

// AffiliateBalance is an affiliate with their balances.
type AffiliateBalance struct {
	Affiliate *Affiliate
	Balances  []Balance
}

// AffiliateBalances lists affiliates (newest first) with their balances for
// a screen of the whole program. It reads every balance in one ledger query
// (golaravel BalancesByPrefix), not one per account. It works in one
// tenant's scope.
func (m *Manager) AffiliateBalances(ctx context.Context, q AffiliateQuery) ([]AffiliateBalance, int, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	list, n, err := m.Affiliates(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	rows, _, err := m.ledger.BalancesByPrefix(lctx(ctx, t), ledger.AccountQuery{CodePrefix: "affiliate:", Type: ledger.Liability})
	if err != nil {
		return nil, 0, err
	}
	kinds := map[string]int{"hold": 0, "payable": 1, "in_transit": 2, "paid": 3}
	by := map[string]map[string]*Balance{} // affiliate id -> currency -> balance
	for _, r := range rows {
		parts := strings.Split(r.Account.Code, ":")
		if len(parts) != 3 {
			continue
		}
		kind, ok := kinds[parts[2]]
		if !ok {
			continue
		}
		for _, b := range r.Balances {
			if by[parts[1]] == nil {
				by[parts[1]] = map[string]*Balance{}
			}
			x := by[parts[1]][b.Currency]
			if x == nil {
				x = &Balance{Currency: b.Currency}
				by[parts[1]][b.Currency] = x
			}
			switch kind {
			case 0:
				x.Hold = b.Normal
			case 1:
				x.Payable = b.Normal
			case 2:
				x.InTransit = b.Normal
			default:
				x.Paid = b.Normal
			}
		}
	}
	out := make([]AffiliateBalance, len(list))
	for i, a := range list {
		out[i].Affiliate = a
		for _, b := range by[a.ID] {
			out[i].Balances = append(out[i].Balances, *b)
		}
		sort.Slice(out[i].Balances, func(x, y int) bool { return out[i].Balances[x].Currency < out[i].Balances[y].Currency })
	}
	return out, n, nil
}
