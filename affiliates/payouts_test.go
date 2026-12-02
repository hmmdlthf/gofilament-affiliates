package affiliates_test

import (
	"context"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/golaravel/pkg/payment"
)

func (e *env) earnPayable(t *testing.T, s *shop, a *affiliates.Affiliate, ref string, net int64) *affiliates.Commission {
	t.Helper()
	c, err := e.m.RecordSale(s.ctx, affiliates.Sale{Ref: ref, Currency: "USD", AgentID: a.ID, Lines: []affiliates.SaleLine{line("1", net)}})
	ok(t, err)
	if c == nil {
		t.Fatal("no commission")
	}
	e.clock.add(time.Minute) // sales have their own times
	return c
}

func TestManualPayoutsAndStatement(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		c1 := e.earnPayable(t, s, s.aff, "b1", 10000)
		c2 := e.earnPayable(t, s, s.aff, "b2", 10000)
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		eq(t, "payable", e.balance(t, s.ctx, s.aff).Payable, int64(2000))

		po := affiliates.PayoutRequest{AffiliateID: s.aff.ID, Amount: 1000, Currency: "usd", Method: "cash", Reference: "till 1", By: "owner", Key: "k1"}
		_, err := e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: s.aff.ID, Amount: 2001, Currency: "USD"})
		is(t, err, affiliates.ErrInsufficient)
		_, err = e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: s.aff.ID, Amount: 0, Currency: "USD"})
		is(t, err, affiliates.ErrInvalid)
		_, err = e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: "aff_x", Amount: 1, Currency: "USD"})
		is(t, err, affiliates.ErrNotFound)
		p, err := e.m.RecordPayout(s.ctx, po)
		ok(t, err)
		eq(t, "status", p.Status, affiliates.PayoutRecorded)
		eq(t, "currency", p.Currency, "USD")
		p2, err := e.m.RecordPayout(s.ctx, po) // the same key
		ok(t, err)
		eq(t, "idempotent", p2.ID, p.ID)
		b := e.balance(t, s.ctx, s.aff)
		eq(t, "payable", b.Payable, int64(1000))
		eq(t, "paid", b.Paid, int64(1000))
		eq(t, "recorded events", e.saw(affiliates.EventPayoutRecorded), 1)
		ev := e.last(affiliates.EventPayoutRecorded)
		eq(t, "event amount", ev.Amount, int64(1000))
		eq(t, "event method", ev.Payout.Method, "cash")
		got1, _ := e.m.Commission(s.ctx, c1.ID)
		got2, _ := e.m.Commission(s.ctx, c2.ID)
		eq(t, "oldest is paid", got1.Status, affiliates.CommissionPaid)
		eq(t, "newest is payable", got2.Status, affiliates.CommissionPayable)

		t0 := e.clock.now()
		e.clock.add(time.Minute)
		_, err = e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: s.aff.ID, Amount: 1000, Currency: "USD", Method: "credit"})
		ok(t, err)
		got2, _ = e.m.Commission(s.ctx, c2.ID)
		eq(t, "all paid", got2.Status, affiliates.CommissionPaid)
		list, n, _ := e.m.Payouts(s.ctx, s.aff.ID, 1, 10)
		eq(t, "payouts", n, 2)
		eq(t, "newest first", list[0].Method, "credit")
		_, n, _ = e.m.Payouts(tenant("cakes"), "", 1, 10)
		eq(t, "other tenant", n, 0)

		// a clawback after being paid reopens nothing but the balance
		_, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "b2", Ref: "ret", Lines: []affiliates.RefundLine{{LineRef: "1", Net: 5000}}})
		ok(t, err)
		eq(t, "clawed back", e.balance(t, s.ctx, s.aff).Payable, int64(-500))

		// the statement of what became payable, was clawed back and paid
		st, err := e.m.Statement(s.ctx, s.aff.ID, "USD", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), e.clock.now().Add(time.Hour))
		ok(t, err)
		eq(t, "lines", len(st.Lines), 5)
		eq(t, "opening", st.Opening, int64(0))
		eq(t, "closing", st.Closing, int64(-500))
		st, _ = e.m.Statement(s.ctx, s.aff.ID, "USD", t0.Add(30*time.Second), e.clock.now().Add(time.Hour))
		eq(t, "later opening", st.Opening, int64(1000))
		eq(t, "later lines", len(st.Lines), 2)
		_, err = e.m.Statement(tenant("cakes"), s.aff.ID, "USD", time.Time{}, time.Now())
		is(t, err, affiliates.ErrNotFound)
		pending := e.shop(t, "empty", nil)
		st, err = e.m.Statement(pending.ctx, pending.aff.ID, "USD", time.Time{}, time.Now())
		ok(t, err)
		eq(t, "empty statement", len(st.Lines), 0)

		// applicants and rejected people are not paid
		_ = must(e.m.Suspend(s.ctx, s.aff.ID, "o", ""))
		_, err = e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: s.aff.ID, Amount: 1, Currency: "USD"})
		is(t, err, affiliates.ErrInsufficient) // suspended may be paid what they are owed
	})
}

func TestPayoutBatches(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.PayoutThreshold = 1500 })
		bg := context.Background()
		pctx := payment.ForTenant(bg, "pudding")
		gwP := &payment.GatewayConfig{ID: "bank-pudding", Driver: "manual_payout", Name: "Bank transfer", Enabled: true}
		gwC := &payment.GatewayConfig{ID: "bank-cakes", Driver: "manual_payout", Name: "Bank", Enabled: true}
		ok(t, e.pay.SaveGateway(pctx, gwP))
		ok(t, e.pay.SaveGateway(payment.ForTenant(bg, "cakes"), gwC))

		gws, err := e.m.PayoutGateways(s.ctx)
		ok(t, err)
		eq(t, "gateways", len(gws), 1)
		eq(t, "tenant gateway", gws[0].ID, gwP.ID)
		_, err = e.m.SetUpPayoutAccount(s.ctx, s.aff.ID, gwC.ID, "USD", map[string]string{"account_holder": "Ann", "account_number": "1"})
		if err == nil {
			t.Fatal("used another tenant's gateway")
		}
		acct, err := e.m.SetUpPayoutAccount(s.ctx, s.aff.ID, gwP.ID, "USD", map[string]string{"account_holder": "Ann Lee", "account_number": "12345678"})
		ok(t, err)
		eq(t, "account tenant", acct.TenantID, "pudding")
		got, err := e.m.PayoutAccountOf(s.ctx, s.aff.ID)
		ok(t, err)
		eq(t, "account", got.ID, acct.ID)

		noAcct := e.affiliate(t, s.ctx, "bo@pudding.test", "Bo Chan")
		small := e.affiliate(t, s.ctx, "cy@pudding.test", "Cy Dee")
		for _, a := range []*affiliates.Affiliate{noAcct, small} {
			_, err := e.m.SetUpPayoutAccount(s.ctx, a.ID, gwP.ID, "USD", map[string]string{"account_holder": a.Name, "account_number": "99"})
			ok(t, err)
		}
		// the second affiliate has no payout account
		must(e.m.SetPayoutDetails(s.ctx, noAcct.ID, affiliates.PayoutDetails{Method: "cash"}))
		e.earnPayable(t, s, s.aff, "b1", 20000)  // 2000: over the threshold
		e.earnPayable(t, s, noAcct, "b2", 20000) // 2000, but no payout account
		e.earnPayable(t, s, small, "b3", 10000)  // 1000: under the threshold
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))

		due, err := e.m.DuePayouts(s.ctx)
		ok(t, err)
		eq(t, "due", len(due), 2)
		res, skipped, err := e.m.CreatePayoutBatches(s.ctx, "January", "owner")
		ok(t, err)
		eq(t, "one batch", len(res), 1)
		eq(t, "batch payouts", len(res[0].Payouts), 1)
		eq(t, "skipped", len(skipped), 1)
		eq(t, "skipped who", skipped[0].Affiliate.ID, noAcct.ID)
		po := res[0].Payouts[0]
		eq(t, "amount", po.Amount, int64(2000))
		eq(t, "batch id", po.BatchID, res[0].Batch.ID)
		b := e.balance(t, s.ctx, s.aff)
		eq(t, "moved out of payable", b.Payable, int64(0))
		eq(t, "in transit", b.InTransit, int64(2000))
		transit, _ := e.m.InTransit(s.ctx, s.aff.ID)
		eq(t, "in transit map", transit["USD"], int64(2000))

		// nothing is batched twice
		res2, _, err := e.m.CreatePayoutBatches(s.ctx, "again", "owner")
		ok(t, err)
		eq(t, "no second batch", len(res2), 0)
		bp, _ := e.m.BatchPayouts(s.ctx, res[0].Batch.ID)
		eq(t, "batch payouts", len(bp), 1)
		batches, n, _ := e.m.PayoutBatches(s.ctx, 1, 10)
		eq(t, "batches", n, 1)
		eq(t, "batch", batches[0].ID, res[0].Batch.ID)

		// another tenant can't send or cancel it
		_, err = e.m.SendPayoutBatch(tenant("cakes"), res[0].Batch.ID, "thief")
		if err == nil {
			t.Fatal("another tenant sent the batch")
		}
		_, err = e.m.CancelPayoutBatch(tenant("cakes"), res[0].Batch.ID, "thief")
		if err == nil {
			t.Fatal("another tenant canceled the batch")
		}
		_, err = e.m.SendPayoutBatch(s.ctx, res[0].Batch.ID, "")
		is(t, err, affiliates.ErrInvalid)

		// cancel the draft: the amount is payable again
		_, err = e.m.CancelPayoutBatch(s.ctx, res[0].Batch.ID, "owner")
		ok(t, err)
		b = e.balance(t, s.ctx, s.aff)
		eq(t, "back in payable", b.Payable, int64(2000))
		eq(t, "no longer in transit", b.InTransit, int64(0))
		eq(t, "canceled event", e.last(affiliates.EventPayoutUpdated).Payout.Status, string(payment.PayoutCanceled))

		// send a new one; the manual driver waits for staff to mark it paid
		res, _, err = e.m.CreatePayoutBatches(s.ctx, "January", "owner")
		ok(t, err)
		_, err = e.m.SendPayoutBatch(s.ctx, res[0].Batch.ID, "owner")
		ok(t, err)
		eq(t, "in transit", e.balance(t, s.ctx, s.aff).InTransit, int64(2000))
		po, _ = e.m.Payout(s.ctx, res[0].Payouts[0].ID)
		eq(t, "processing", po.Status, string(payment.PayoutProcessing))

		// failed: back in the balance, then retried and paid
		_, err = e.pay.MarkPayoutFailed(pctx, po.PaymentPayoutID, "wrong account", "owner")
		ok(t, err)
		b = e.balance(t, s.ctx, s.aff)
		eq(t, "failed: payable again", b.Payable, int64(2000))
		eq(t, "failed: not in transit", b.InTransit, int64(0))
		po, _ = e.m.Payout(s.ctx, po.ID)
		eq(t, "failure", po.Failure, "wrong account")
		_, err = e.pay.RetryPayout(pctx, po.PaymentPayoutID, "owner")
		ok(t, err)
		eq(t, "reserved again", e.balance(t, s.ctx, s.aff).InTransit, int64(2000))
		_, err = e.pay.MarkPayoutPaid(pctx, po.PaymentPayoutID, "TRX-1", "owner")
		ok(t, err)
		b = e.balance(t, s.ctx, s.aff)
		eq(t, "paid", b.Paid, int64(2000))
		eq(t, "nothing in transit", b.InTransit, int64(0))
		eq(t, "nothing payable", b.Payable, int64(0))
		po, _ = e.m.Payout(s.ctx, po.ID)
		eq(t, "status", po.Status, string(payment.PayoutPaid))
		if po.PaidAt.IsZero() {
			t.Fatal("no paid time")
		}
		c, _ := e.m.CommissionOfSale(s.ctx, "b1")
		eq(t, "commission paid", c.Status, affiliates.CommissionPaid)
		c, _ = e.m.CommissionOfSale(s.ctx, "b2")
		eq(t, "unbatched still payable", c.Status, affiliates.CommissionPayable)

		// returned after being paid: back in the balance
		_, err = e.pay.MarkPayoutReturned(pctx, po.PaymentPayoutID, "bank bounced it", "owner")
		ok(t, err)
		b = e.balance(t, s.ctx, s.aff)
		eq(t, "returned: payable", b.Payable, int64(2000))
		c, _ = e.m.CommissionOfSale(s.ctx, "b1")
		eq(t, "commission payable again", c.Status, affiliates.CommissionPayable)

		// the one who has no payout account is paid by hand
		_, err = e.m.RecordPayout(s.ctx, affiliates.PayoutRequest{AffiliateID: noAcct.ID, Amount: 2000, Currency: "USD", Method: "cash"})
		ok(t, err)
		res, skipped, _ = e.m.CreatePayoutBatches(s.ctx, "", "owner")
		eq(t, "returned money is due again", len(res), 1)
		eq(t, "skipped", len(skipped), 0)

		// without a payments manager, batches are off
		m2, _ := affiliates.New(affiliates.Options{Store: e.store, Ledger: e.led})
		_, _, err = m2.CreatePayoutBatches(s.ctx, "", "")
		is(t, err, affiliates.ErrDisabled)
	})
}
