package affiliates_test

import (
	"context"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/golaravel/pkg/ledger"
)

func expense(t *testing.T, e *env, tenantID string) int64 {
	t.Helper()
	ctx := ledger.ForTenant(context.Background(), tenantID)
	acc, err := e.led.AccountByCode(ctx, affiliates.AccountCommissionExpense)
	ok(t, err)
	b, err := e.led.Balance(ctx, acc.ID, "USD")
	ok(t, err)
	return b.Normal
}

func TestRefundDuringHold(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		c := must(e.m.RecordSale(s.ctx, sale("b1", "c1", "ANN", line("A", 6000), line("B", 4000))))
		eq(t, "earned", c.Amount, int64(1000))

		// refund line B in full: 400 comes off the hold
		c, err := e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b1", Ref: "ret-1", Lines: []affiliates.RefundLine{{LineRef: "B", Net: 4000, Qty: 1}}})
		ok(t, err)
		eq(t, "net", c.Net(), int64(600))
		eq(t, "still pending", c.Status, affiliates.CommissionPending)
		eq(t, "reversal", len(c.Reversals), 1)
		if c.Reversals[0].Clawback {
			t.Fatal("a hold reversal is not a clawback")
		}
		eq(t, "hold", e.balance(t, s.ctx, s.aff).Hold, int64(600))
		eq(t, "reversed event", e.saw(affiliates.EventCommissionReversed), 1)
		eq(t, "reversed amount", e.last(affiliates.EventCommissionReversed).Amount, int64(400))

		// the same refund again changes nothing
		c, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b1", Ref: "ret-1", Lines: []affiliates.RefundLine{{LineRef: "B", Net: 4000}}})
		ok(t, err)
		eq(t, "net", c.Net(), int64(600))
		eq(t, "reversed events", e.saw(affiliates.EventCommissionReversed), 1)

		// half of line A, by quantity only: line A has qty 1, so refund 0.5
		c, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b1", Ref: "ret-2", Lines: []affiliates.RefundLine{{LineRef: "A", Qty: 0.5}}})
		ok(t, err)
		eq(t, "net after half of A", c.Net(), int64(300))
		// ...and more than is left of A is capped
		c, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b1", Ref: "ret-3", Lines: []affiliates.RefundLine{{LineRef: "A", Net: 9000}}})
		ok(t, err)
		eq(t, "everything refunded", c.Net(), int64(0))
		eq(t, "voided", c.Status, affiliates.CommissionVoided)
		eq(t, "hold", e.balance(t, s.ctx, s.aff).Hold, int64(0))
		eq(t, "expense nets out", expense(t, e, "pudding"), int64(0))
		r, _ := e.m.RunDue(s.ctx)
		eq(t, "a voided commission is not released", r.Payable, 0)

		// unknown sale, and an unknown line, are harmless
		_, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "nope", Ref: "r"})
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b1", Ref: ""})
		is(t, err, affiliates.ErrInvalid)
		_, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b1", Ref: "r9", Lines: []affiliates.RefundLine{{LineRef: "A"}}})
		is(t, err, affiliates.ErrInvalid)

		// a full refund with no lines, partly through the hold
		c = must(e.m.RecordSale(s.ctx, sale("b2", "c1", "", line("A", 5000), line("B", 5000))))
		c, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b2", Ref: "ret-b2"})
		ok(t, err)
		eq(t, "whole sale refunded", c.Status, affiliates.CommissionVoided)
		eq(t, "expense", expense(t, e, "pudding"), int64(0))
	})
}

func TestClawbackAndNegativeBalanceCarriedForward(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		c1 := must(e.m.RecordSale(s.ctx, sale("b1", "c1", "ANN", line("1", 10000))))
		must(e.m.RecordSale(s.ctx, sale("b2", "c2", "ANN", line("1", 20000))))
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		eq(t, "payable", e.balance(t, s.ctx, s.aff).Payable, int64(3000))

		// all of it is paid out...
		_, err := e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: s.aff.ID, Amount: 3000, Currency: "USD", Method: "cash"})
		ok(t, err)
		eq(t, "payable", e.balance(t, s.ctx, s.aff).Payable, int64(0))
		eq(t, "paid", e.balance(t, s.ctx, s.aff).Paid, int64(3000))

		// ...then a customer returns half of b2: a clawback, payable goes negative
		c2, err := e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b2", Ref: "ret-1", Lines: []affiliates.RefundLine{{LineRef: "1", Net: 10000}}})
		ok(t, err)
		eq(t, "net", c2.Net(), int64(1000))
		if !c2.Reversals[0].Clawback {
			t.Fatal("a reversal after the hold is a clawback")
		}
		eq(t, "negative balance", e.balance(t, s.ctx, s.aff).Payable, int64(-1000))
		eq(t, "events", e.last(affiliates.EventCommissionReversed).Amount, int64(1000))

		// a negative balance can't be paid out
		_, err = e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: s.aff.ID, Amount: 100, Currency: "USD"})
		is(t, err, affiliates.ErrInsufficient)
		due, err := e.m.DuePayouts(s.ctx)
		ok(t, err)
		eq(t, "nobody is due", len(due), 0)

		// the next commission pays the debt first
		must(e.m.RecordSale(s.ctx, sale("b3", "c3", "ANN", line("1", 15000)))) // 1500
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		eq(t, "carried forward", e.balance(t, s.ctx, s.aff).Payable, int64(500))
		due, _ = e.m.DuePayouts(s.ctx)
		eq(t, "due", len(due), 1)
		eq(t, "due amount", due[0].Amount, int64(500))

		// the whole of b1 comes back too, after it was paid
		c1, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b1", Ref: "ret-2"})
		ok(t, err)
		eq(t, "b1 fully reversed", c1.Status, affiliates.CommissionReversed)
		eq(t, "b1 net", c1.Net(), int64(0))
		eq(t, "balance", e.balance(t, s.ctx, s.aff).Payable, int64(-500))
		// the sale is voided later on: nothing more to take
		ok(t, e.m.VoidSale(s.ctx, "b1"))
		eq(t, "balance", e.balance(t, s.ctx, s.aff).Payable, int64(-500))
		// the shop's expense is what is still earned: b2 1000 + b3 1500
		eq(t, "expense", expense(t, e, "pudding"), int64(2500))
	})
}

func TestVoidSale(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		c := must(e.m.RecordSale(s.ctx, sale("b1", "c1", "ANN", line("1", 10000))))
		ok(t, e.m.VoidSale(s.ctx, "b1"))
		ok(t, e.m.VoidSale(s.ctx, "b1")) // idempotent
		c, _ = e.m.Commission(s.ctx, c.ID)
		eq(t, "voided in the hold", c.Status, affiliates.CommissionVoided)
		eq(t, "hold", e.balance(t, s.ctx, s.aff).Hold, int64(0))
		eq(t, "one event", e.saw(affiliates.EventCommissionReversed), 1)
		rec, _ := e.m.SaleByRef(s.ctx, "b1")
		eq(t, "sale", rec.Status, affiliates.SaleVoided)
		// recording the voided sale again returns what is there
		c2, err := e.m.RecordSale(s.ctx, sale("b1", "c1", "ANN", line("1", 10000)))
		ok(t, err)
		eq(t, "same", c2.ID, c.ID)

		// after it was payable: a clawback
		c = must(e.m.RecordSale(s.ctx, sale("b2", "c1", "", line("1", 10000))))
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		ok(t, e.m.VoidSale(s.ctx, "b2"))
		c, _ = e.m.Commission(s.ctx, c.ID)
		eq(t, "reversed", c.Status, affiliates.CommissionReversed)
		eq(t, "payable", e.balance(t, s.ctx, s.aff).Payable, int64(0))
		eq(t, "expense", expense(t, e, "pudding"), int64(0))

		// a refund after a void adds nothing
		_, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b2", Ref: "late"})
		ok(t, err)
		eq(t, "payable", e.balance(t, s.ctx, s.aff).Payable, int64(0))

		// a credit sale voided before it was paid
		sl := sale("c1", "c9", "ANN", line("1", 10000))
		sl.Credit = true
		must(e.m.RecordSale(s.ctx, sl))
		ok(t, e.m.VoidSale(s.ctx, "c1"))
		c3, err := e.m.SalePaid(s.ctx, "c1")
		ok(t, err)
		if c3 != nil {
			t.Fatal("a voided sale earned when paid")
		}
		is(t, e.m.VoidSale(s.ctx, "unknown"), affiliates.ErrNotFound)
	})
}

func TestManualClawback(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		c := must(e.m.RecordSale(s.ctx, affiliates.Sale{Ref: "b1", Currency: "USD", AgentID: s.aff.ID, Lines: []affiliates.SaleLine{line("1", 10000)}}))
		_, err := e.m.Clawback(s.ctx, c.ID, 0, "x", "owner")
		is(t, err, affiliates.ErrInvalid)
		c, err = e.m.Clawback(s.ctx, c.ID, 300, "chargeback", "owner")
		ok(t, err)
		eq(t, "net", c.Net(), int64(700))
		eq(t, "hold", e.balance(t, s.ctx, s.aff).Hold, int64(700))
	})
}

func TestRepairLedger(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		must(e.m.RecordSale(s.ctx, sale("b1", "c1", "ANN", line("1", 10000))))
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		n, err := e.m.RepairLedger(s.ctx)
		ok(t, err)
		eq(t, "commissions", n, 1)
		eq(t, "unchanged", e.balance(t, s.ctx, s.aff).Payable, int64(1000))
	})
}

var _ = time.Now
