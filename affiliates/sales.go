package affiliates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SaleByRef returns a recorded sale.
func (m *Manager) SaleByRef(ctx context.Context, ref string) (*SaleRecord, error) {
	list, _, err := find[SaleRecord](ctx, m, kindSale, Filter{K1: strings.TrimSpace(ref), PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// CommissionOfSale returns the commission a sale earned, or ErrNotFound.
func (m *Manager) CommissionOfSale(ctx context.Context, saleRef string) (*Commission, error) {
	list, _, err := find[Commission](ctx, m, kindCommission, Filter{K3: saleRef, PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// RecordSale is how the app pushes in a sale. It finds the affiliate (the
// code on the sale, else the customer's link, else the agent who placed
// the order), the plan and its rules, and earns the commission: pending for
// the program's hold days. It returns the commission, or nil when the sale
// earned nothing (SaleByRef says why).
//
// It is idempotent per Sale.Ref: recording a sale again returns the same
// result and changes nothing, and finishes a sale a crash left half done.
func (m *Manager) RecordSale(ctx context.Context, s Sale) (*Commission, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	s.Ref = strings.TrimSpace(s.Ref)
	s.Currency = strings.ToUpper(strings.TrimSpace(s.Currency))
	if s.Ref == "" || len(s.Currency) != 3 || len(s.Lines) == 0 {
		return nil, fmt.Errorf("%w: a sale needs a ref, a currency and lines", ErrInvalid)
	}
	if s.At.IsZero() {
		s.At = m.now()
	}
	s.Lines = slices.Clone(s.Lines)
	for i := range s.Lines {
		l := &s.Lines[i]
		if l.Net < 0 || l.Qty < 0 {
			return nil, fmt.Errorf("%w: a line's net and quantity can't be negative", ErrInvalid)
		}
		if l.Ref == "" {
			l.Ref = strconv.Itoa(i + 1)
		}
		for _, o := range s.Lines[:i] {
			if o.Ref == l.Ref {
				return nil, fmt.Errorf("%w: line ref %q is used twice", ErrInvalid, l.Ref)
			}
		}
	}
	rec := &SaleRecord{Sale: s, ID: newID("sale"), TenantID: t, Status: SaleNew, CreatedAt: m.now()}
	if err := m.create(ctx, rec); err != nil {
		if !errors.Is(err, ErrDuplicate) {
			return nil, err
		}
		if rec, err = m.SaleByRef(ctx, s.Ref); err != nil {
			return nil, err
		}
		if rec.Status != SaleNew {
			c, err := m.CommissionOfSale(ctx, rec.Ref)
			if errors.Is(err, ErrNotFound) {
				return nil, nil
			}
			return c, err
		}
	}
	return m.process(ctx, rec)
}

// finishSale records the outcome of a sale.
func (m *Manager) finishSale(ctx context.Context, rec *SaleRecord, status SaleStatus, affID, commissionID, note string) (*SaleRecord, error) {
	return change[SaleRecord](ctx, m, kindSale, rec.ID, func(x *SaleRecord) error {
		if x.Status == SaleVoided {
			return nil
		}
		x.Status, x.AffiliateID, x.Note = status, pick(affID, x.AffiliateID), note
		x.CommissionID = pick(commissionID, x.CommissionID)
		return nil
	})
}

// credited finds who a sale is credited to: the code, the customer's link,
// the agent. A nil affiliate comes with the reason.
func (m *Manager) credited(ctx context.Context, prog *Program, rec *SaleRecord) (*Affiliate, string, error) {
	var aff *Affiliate
	if strings.TrimSpace(rec.Code) != "" {
		code, a, err := m.usable(ctx, rec.Code)
		if err == nil {
			if m.selfReferral(ctx, a, rec.CustomerRef, rec.CustomerEmail) {
				return nil, "self-referral", nil
			}
			aff = a
			if rec.CustomerRef != "" {
				// a referred purchase links the customer (or, with last
				// touch, moves a customer who hasn't bought yet)
				if _, err := m.link(ctx, prog, a, code, rec.CustomerRef, rec.CustomerName, "sale", true); err != nil {
					return nil, "", err
				}
			}
		} else if !errors.Is(err, ErrNotFound) {
			return nil, "", err
		}
	}
	if aff == nil && rec.CustomerRef != "" {
		l, err := m.liveLink(ctx, rec.CustomerRef)
		if err != nil {
			return nil, "", err
		}
		if l != nil {
			a, err := m.Affiliate(ctx, l.AffiliateID)
			if err != nil {
				return nil, "", err
			}
			if m.selfReferral(ctx, a, rec.CustomerRef, rec.CustomerEmail) {
				return nil, "self-referral", nil
			}
			aff = a
		}
	}
	if aff == nil && rec.AgentID != "" {
		a, err := m.Affiliate(ctx, rec.AgentID)
		if err == nil {
			if m.selfReferral(ctx, a, rec.CustomerRef, rec.CustomerEmail) {
				return nil, "self-referral", nil
			}
			aff = a
		} else if !errors.Is(err, ErrNotFound) {
			return nil, "", err
		}
	}
	if aff == nil {
		return nil, "no affiliate", nil
	}
	if aff.Status != Active {
		return nil, "the affiliate is " + string(aff.Status), nil
	}
	return aff, "", nil
}

func (m *Manager) process(ctx context.Context, rec *SaleRecord) (*Commission, error) {
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	aff, why, err := m.credited(ctx, prog, rec)
	if err != nil {
		return nil, err
	}
	if aff == nil {
		_, err := m.finishSale(ctx, rec, SaleNone, "", "", why)
		return nil, err
	}
	if rec.Credit && prog.EarnOn == EarnOnPayment {
		_, err := m.finishSale(ctx, rec, SaleAwaiting, aff.ID, "", "waiting for payment")
		return nil, err
	}
	return m.earn(ctx, prog, rec, aff)
}

// earn makes the commission of a sale for an affiliate.
func (m *Manager) earn(ctx context.Context, prog *Program, rec *SaleRecord, aff *Affiliate) (*Commission, error) {
	plan, err := m.planOf(ctx, aff)
	if errors.Is(err, ErrNotFound) {
		_, err = m.finishSale(ctx, rec, SaleNone, aff.ID, "", "no commission plan")
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	// what the affiliate already earned on this customer (first purchase,
	// N months)
	var h customerHistory
	if rec.CustomerRef != "" {
		prior, _, err := find[Commission](ctx, m, kindCommission, Filter{K1: aff.ID, K4: rec.CustomerRef, Oldest: true})
		if err != nil {
			return nil, err
		}
		for _, p := range prior {
			if p.SaleRef != rec.Ref && p.Status != CommissionVoided && (h.First.IsZero() || p.SaleAt.Before(h.First)) {
				h.First = p.SaleAt
			}
		}
	}
	lines := plan.compute(prog, rec.Sale, h)
	var extraBps int
	if aff.TierID != "" {
		if tier, err := m.Tier(ctx, aff.TierID); err == nil && tier.BonusRate > 0 {
			extraBps += tier.BonusRate
		}
	}
	var mult float64
	if camps, err := m.ActiveCampaigns(ctx, rec.Sale.At, rec.Sale.Code); err == nil {
		var campBps int
		for _, c := range camps {
			if c.Multiplier > mult {
				mult = c.Multiplier
			}
			if c.BonusRate > campBps {
				campBps = c.BonusRate
			}
		}
		extraBps += campBps
	}
	var amount int64
	for i := range lines {
		if mult > 1 {
			lines[i].Amount = int64(float64(lines[i].Amount)*mult + 0.5)
		}
		if extraBps > 0 && lines[i].Net > 0 {
			lines[i].Amount += (lines[i].Net*int64(extraBps) + 5000) / 10000
		}
		amount += lines[i].Amount
	}
	if amount <= 0 {
		_, err = m.finishSale(ctx, rec, SaleNone, aff.ID, "", "no rule earned anything")
		return nil, err
	}
	now := m.now()
	c := &Commission{ID: newID("com"), TenantID: rec.TenantID, AffiliateID: aff.ID, SaleRef: rec.Ref, CustomerRef: rec.CustomerRef,
		CustomerLabel: rec.CustomerName, Code: strings.ToUpper(strings.TrimSpace(rec.Code)), PlanID: plan.ID, Currency: rec.Currency, Base: rec.Net(),
		Amount: amount, Lines: lines, Status: CommissionPending, SaleAt: rec.At, HoldUntil: now.AddDate(0, 0, prog.hold()), CreatedAt: now}
	created := true
	if err := m.create(ctx, c); err != nil {
		if !errors.Is(err, ErrDuplicate) {
			return nil, err
		}
		if c, err = m.CommissionOfSale(ctx, rec.Ref); err != nil {
			return nil, err
		}
		created = false
	}
	if err := m.syncLedger(ctx, c); err != nil {
		return nil, err
	}
	if _, err := m.finishSale(ctx, rec, SaleEarned, aff.ID, c.ID, ""); err != nil {
		return nil, err
	}
	m.lockLink(ctx, rec.CustomerRef, aff.ID)
	if created {
		m.emit(EventCommissionCreated, c.TenantID, Event{Commission: c, Affiliate: aff, Amount: c.Amount, Currency: c.Currency})
		if prog.hold() == 0 {
			if p, err := m.makePayable(ctx, c.ID); err == nil {
				c = p
			}
		}
	}
	// refunds that came before a credit sale was paid
	if refunds, _, err := find[RefundRecord](ctx, m, kindRefund, Filter{K1: rec.Ref, Oldest: true}); err == nil {
		for _, r := range refunds {
			if !r.Applied {
				if c2, err := m.applyRefund(ctx, r, c); err == nil && c2 != nil {
					c = c2
				}
			}
		}
	}
	return c, nil
}

// lockLink fixes a customer's link to the affiliate after their first
// credited purchase: the window no longer ends it.
func (m *Manager) lockLink(ctx context.Context, customerRef, affID string) {
	if customerRef == "" {
		return
	}
	l, err := m.liveLink(ctx, customerRef)
	if err != nil || l == nil || l.AffiliateID != affID || !l.LockedAt.IsZero() {
		return
	}
	_, _ = change[Link](ctx, m, kindLink, l.ID, func(x *Link) error {
		x.LockedAt, x.ExpiresAt = m.now(), time.Time{}
		return nil
	})
}

// SalePaid tells the engine a credit sale was paid. With the program's
// EarnOn "payment" (the default) that is when it earns; otherwise it does
// nothing. Idempotent.
func (m *Manager) SalePaid(ctx context.Context, ref string) (*Commission, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	rec, err := m.SaleByRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	switch rec.Status {
	case SaleAwaiting:
	case SaleNew:
		return m.process(ctx, rec)
	default:
		c, err := m.CommissionOfSale(ctx, rec.Ref)
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return c, err
	}
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	aff, err := m.Affiliate(ctx, rec.AffiliateID)
	if err != nil {
		return nil, err
	}
	if aff.Status != Active {
		_, err := m.finishSale(ctx, rec, SaleNone, aff.ID, "", "the affiliate is "+string(aff.Status))
		return nil, err
	}
	return m.earn(ctx, prog, rec, aff)
}

// VoidSale takes a sale back entirely (a voided bill): its commission is
// reversed in full, a clawback if it was already payable. Idempotent.
func (m *Manager) VoidSale(ctx context.Context, ref string) error {
	if _, err := writeTenant(ctx); err != nil {
		return err
	}
	rec, err := m.SaleByRef(ctx, ref)
	if err != nil {
		return err
	}
	if rec.Status != SaleVoided {
		if _, err := change[SaleRecord](ctx, m, kindSale, rec.ID, func(x *SaleRecord) error {
			x.Status = SaleVoided
			return nil
		}); err != nil {
			return err
		}
	}
	c, err := m.CommissionOfSale(ctx, rec.Ref)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = m.reverse(ctx, c.ID, "void", "sale voided", func(c *Commission) []Reversal {
		if n := c.Net(); n > 0 {
			for i := range c.Lines {
				c.Lines[i].Reversed = c.Lines[i].Amount
			}
			return []Reversal{{Ref: "void", Amount: n}}
		}
		return nil
	})
	return err
}

// RecordRefund takes back the commission on a refunded sale, in proportion
// to what was refunded (lines, or the whole sale when Lines is empty).
// During the hold it lowers what will be payable; after it, it is a
// clawback on the payable balance, which may go negative and is carried
// forward. Idempotent per Refund.Ref.
func (m *Manager) RecordRefund(ctx context.Context, r Refund) (*Commission, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	r.Ref, r.SaleRef = strings.TrimSpace(r.Ref), strings.TrimSpace(r.SaleRef)
	if r.Ref == "" || r.SaleRef == "" {
		return nil, fmt.Errorf("%w: a refund needs its own ref and the sale's", ErrInvalid)
	}
	for _, l := range r.Lines {
		if l.LineRef == "" || l.Net < 0 || l.Qty < 0 || (l.Net == 0 && l.Qty == 0) {
			return nil, fmt.Errorf("%w: a refunded line needs its ref and a net or quantity", ErrInvalid)
		}
	}
	sale, err := m.SaleByRef(ctx, r.SaleRef)
	if err != nil {
		return nil, err
	}
	if r.At.IsZero() {
		r.At = m.now()
	}
	rec := &RefundRecord{Refund: r, ID: newID("ref"), TenantID: t, CreatedAt: m.now()}
	if err := m.create(ctx, rec); err != nil {
		if !errors.Is(err, ErrDuplicate) {
			return nil, err
		}
		list, _, ferr := find[RefundRecord](ctx, m, kindRefund, Filter{K1: r.SaleRef})
		if ferr != nil {
			return nil, ferr
		}
		rec = nil
		for _, x := range list {
			if x.Ref == r.Ref {
				rec = x
			}
		}
		if rec == nil {
			return nil, ErrDuplicate
		}
	}
	c, err := m.CommissionOfSale(ctx, sale.Ref)
	if errors.Is(err, ErrNotFound) {
		return nil, nil // nothing earned (yet): applied when it earns
	}
	if err != nil {
		return nil, err
	}
	if rec.Applied {
		return c, nil
	}
	return m.applyRefund(ctx, rec, c)
}

func qtyMilli(q float64) int64 { return int64(q*1000 + 0.5) }

// applyRefund reverses the commission lines a refund covers.
func (m *Manager) applyRefund(ctx context.Context, rec *RefundRecord, c *Commission) (*Commission, error) {
	var total int64
	out, err := m.reverse(ctx, c.ID, "refund:"+rec.Ref, "refund "+rec.Ref, func(c *Commission) []Reversal {
		total = 0
		var revs []Reversal
		lines := rec.Lines
		if len(lines) == 0 {
			for _, l := range c.Lines {
				lines = append(lines, RefundLine{LineRef: l.LineRef, Qty: l.Qty - l.RefundedQty, Net: l.Net - l.RefundedNet})
			}
		}
		remaining := c.Net()
		for _, rl := range lines {
			i := slices.IndexFunc(c.Lines, func(l CommissionLine) bool { return l.LineRef == rl.LineRef })
			if i < 0 {
				continue
			}
			cl := &c.Lines[i]
			cl.RefundedNet += rl.Net
			cl.RefundedQty += rl.Qty
			var want int64
			if cl.Net > 0 {
				want = share(cl.Amount, min(cl.RefundedNet, cl.Net), cl.Net)
			}
			if cl.Qty > 0 {
				want = max(want, share(cl.Amount, min(qtyMilli(cl.RefundedQty), qtyMilli(cl.Qty)), qtyMilli(cl.Qty)))
			}
			delta := min(want-cl.Reversed, remaining)
			if delta <= 0 {
				continue
			}
			cl.Reversed += delta
			remaining -= delta
			total += delta
			revs = append(revs, Reversal{Ref: "refund:" + rec.Ref + ":" + rl.LineRef, LineRef: rl.LineRef, Amount: delta, At: m.now(), Reason: "refund " + rec.Ref})
		}
		return revs
	})
	if err != nil {
		return nil, err
	}
	if _, err := change[RefundRecord](ctx, m, kindRefund, rec.ID, func(x *RefundRecord) error { x.Applied = true; return nil }); err != nil {
		return nil, err
	}
	return out, nil
}
