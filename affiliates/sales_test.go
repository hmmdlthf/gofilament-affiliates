package affiliates_test

import (
	"context"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/golaravel/pkg/ledger"
)

func TestRecordSaleIsIdempotent(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		sl := sale("bill-1", "c1", "ANN", line("1", 6000), line("2", 4000))
		c, err := e.m.RecordSale(s.ctx, sl)
		ok(t, err)
		eq(t, "amount", c.Amount, int64(1000))
		eq(t, "base", c.Base, int64(10000))
		eq(t, "status", c.Status, affiliates.CommissionPending)
		eq(t, "hold", c.HoldUntil, e.clock.now().AddDate(0, 0, 7))
		eq(t, "plan", c.PlanID, s.plan.ID)
		eq(t, "customer", c.CustomerRef, "c1")
		eq(t, "code", c.Code, "ANN")
		eq(t, "lines", len(c.Lines), 2)

		// again, and again with a different body: the same commission, one posting
		for _, again := range []affiliates.Sale{sl, sale("bill-1", "c1", "ANN", line("1", 99999))} {
			c2, err := e.m.RecordSale(s.ctx, again)
			ok(t, err)
			eq(t, "same commission", c2.ID, c.ID)
			eq(t, "same amount", c2.Amount, int64(1000))
		}
		_, n, _ := e.m.Commissions(s.ctx, affiliates.CommissionQuery{})
		eq(t, "one commission", n, 1)
		eq(t, "created events", e.saw(affiliates.EventCommissionCreated), 1)
		b := e.balance(t, s.ctx, s.aff)
		eq(t, "hold", b.Hold, int64(1000))
		eq(t, "payable", b.Payable, int64(0))
		ev := e.last(affiliates.EventCommissionCreated)
		eq(t, "event amount", ev.Amount, int64(1000))
		eq(t, "event tenant", ev.TenantID, "pudding")
		eq(t, "event affiliate", ev.Affiliate.ID, s.aff.ID)

		// the ledger holds the expense against the hold account, one entry
		exp, err := e.led.AccountByCode(ledger.ForTenant(context.Background(), "pudding"), affiliates.AccountCommissionExpense)
		ok(t, err)
		bal, _ := e.led.Balance(ledger.ForTenant(context.Background(), "pudding"), exp.ID, "USD")
		eq(t, "expense", bal.Normal, int64(1000))

		// a sale with no affiliate earns nothing and says why; a replay agrees
		c, err = e.m.RecordSale(s.ctx, sale("bill-2", "stranger", "", line("1", 5000)))
		ok(t, err)
		if c != nil {
			t.Fatal("no-affiliate sale earned")
		}
		rec, _ := e.m.SaleByRef(s.ctx, "bill-2")
		eq(t, "status", rec.Status, affiliates.SaleNone)
		c, err = e.m.RecordSale(s.ctx, sale("bill-2", "stranger", "ANN", line("1", 5000)))
		ok(t, err)
		if c != nil {
			t.Fatal("a replay changed the outcome")
		}

		// validation
		for _, bad := range []affiliates.Sale{
			{Currency: "USD", Lines: []affiliates.SaleLine{line("1", 1)}},
			{Ref: "x", Currency: "US", Lines: []affiliates.SaleLine{line("1", 1)}},
			{Ref: "x", Currency: "USD"},
			sale("x", "", "", line("1", -5)),
			sale("x", "", "", line("1", 5), line("1", 5)),
		} {
			_, err := e.m.RecordSale(s.ctx, bad)
			is(t, err, affiliates.ErrInvalid)
		}
	})
}

func TestAttributionOrderOfAPurchase(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		bo := e.affiliate(t, s.ctx, "bo@pudding.test", "Bo Chan")
		ag := e.affiliate(t, s.ctx, "ag@pudding.test", "Agent Smith")
		e.code(t, s.ctx, s.aff, "ANN")
		e.code(t, s.ctx, bo, "BOB")
		_, err := e.m.Attribute(s.ctx, "c1", "ANN") // c1 is Ann's customer

		// 1. a code on the sale wins over the link, and over the agent
		sl := sale("b1", "c1", "BOB", line("1", 10000))
		sl.AgentID = ag.ID
		c, err := e.m.RecordSale(s.ctx, sl)
		ok(t, err)
		eq(t, "code wins", c.AffiliateID, bo.ID)
		l, _ := e.m.CustomerLink(s.ctx, "c1")
		eq(t, "the link stays", l.AffiliateID, s.aff.ID)
		// 2. the link, over the agent
		sl = sale("b2", "c1", "", line("1", 10000))
		sl.AgentID = ag.ID
		c, _ = e.m.RecordSale(s.ctx, sl)
		eq(t, "link", c.AffiliateID, s.aff.ID)
		// 3. the agent who placed the order
		sl = sale("b3", "c9", "", line("1", 10000))
		sl.AgentID = ag.ID
		c, _ = e.m.RecordSale(s.ctx, sl)
		eq(t, "agent", c.AffiliateID, ag.ID)
		// a code that doesn't exist falls through
		c, _ = e.m.RecordSale(s.ctx, sale("b4", "c1", "NOSUCH", line("1", 10000)))
		eq(t, "unknown code", c.AffiliateID, s.aff.ID)
		// a referred first purchase links the customer
		c, _ = e.m.RecordSale(s.ctx, sale("b5", "c5", "BOB", line("1", 10000)))
		eq(t, "referred", c.AffiliateID, bo.ID)
		l, err = e.m.CustomerLink(s.ctx, "c5")
		ok(t, err)
		eq(t, "linked by the sale", l.AffiliateID, bo.ID)
		eq(t, "source", l.Source, "sale")
		c, _ = e.m.RecordSale(s.ctx, sale("b6", "c5", "", line("1", 10000)))
		eq(t, "next purchase", c.AffiliateID, bo.ID)

		// a suspended affiliate earns nothing new; what was earned stays
		_, err = e.m.Suspend(s.ctx, bo.ID, "owner", "")
		ok(t, err)
		c, err = e.m.RecordSale(s.ctx, sale("b7", "c5", "", line("1", 10000)))
		ok(t, err)
		if c != nil {
			t.Fatal("suspended affiliate earned")
		}
		rec, _ := e.m.SaleByRef(s.ctx, "b7")
		eq(t, "note", rec.Note, "the affiliate is suspended")
		eq(t, "still hold", e.balance(t, s.ctx, bo).Hold, int64(3000))
	})
}

func TestRules(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		plan := func(rules ...affiliates.Rule) *affiliates.Affiliate {
			t.Helper()
			name := time.Now().Format("150405.000000000")
			p := must(e.m.SavePlan(s.ctx, affiliates.Plan{Name: name, Rules: rules}))
			a := e.affiliate(t, s.ctx, name+"@x.test", "Plan Person")
			must(e.m.SetPlan(s.ctx, a.ID, p.ID))
			return a
		}
		earn := func(a *affiliates.Affiliate, ref string, lines ...affiliates.SaleLine) int64 {
			t.Helper()
			sl := sale(ref, "", "", lines...)
			sl.AgentID = a.ID
			c, err := e.m.RecordSale(s.ctx, sl)
			ok(t, err)
			if c == nil {
				return 0
			}
			return c.Amount
		}
		drink := affiliates.SaleLine{Ref: "d", ProductRef: "cola", CategoryRef: "drinks", Qty: 3, Net: 9000}
		food := affiliates.SaleLine{Ref: "f", ProductRef: "pudding", CategoryRef: "food", Qty: 1, Net: 1000}

		a := plan(affiliates.Rule{Type: affiliates.Percent, Rate: 1250})
		eq(t, "percent", earn(a, "r1", drink, food), int64(1250))
		eq(t, "rounding per line", earn(a, "r2", affiliates.SaleLine{Ref: "1", Qty: 1, Net: 333}, affiliates.SaleLine{Ref: "2", Qty: 1, Net: 333}), int64(84))

		a = plan(affiliates.Rule{Type: affiliates.Percent, Rate: 1000},
			affiliates.Rule{Type: affiliates.Percent, Rate: 2000, Match: affiliates.MatchCategory, Refs: []string{"drinks"}},
			affiliates.Rule{Type: affiliates.Percent, Rate: 5000, Match: affiliates.MatchProduct, Refs: []string{"pudding"}})
		eq(t, "most specific per line", earn(a, "r3", drink, food), int64(1800+500))

		a = plan(affiliates.Rule{Type: affiliates.Percent, Rate: 1000, Match: affiliates.MatchCategory, Refs: []string{"food"}})
		eq(t, "only a category", earn(a, "r4", drink, food), int64(100))
		eq(t, "no matching line", earn(a, "r5", drink), int64(0))
		rec, _ := e.m.SaleByRef(s.ctx, "r5")
		eq(t, "status", rec.Status, affiliates.SaleNone)

		a = plan(affiliates.Rule{Type: affiliates.Fixed, Amount: 200, Per: affiliates.PerUnit})
		eq(t, "per unit", earn(a, "r6", drink, food), int64(200*3+200))
		a = plan(affiliates.Rule{Type: affiliates.Fixed, Amount: 500, Per: affiliates.PerUnit, Match: affiliates.MatchProduct, Refs: []string{"cola"}})
		eq(t, "per unit of a product", earn(a, "r7", drink, food), int64(1500))

		a = plan(affiliates.Rule{Type: affiliates.Fixed, Amount: 500})
		c := must(e.m.RecordSale(s.ctx, affiliates.Sale{Ref: "r8", Currency: "USD", AgentID: a.ID, Lines: []affiliates.SaleLine{drink, food}}))
		eq(t, "per sale", c.Amount, int64(500))
		eq(t, "spread by net", c.Lines[0].Amount+c.Lines[1].Amount, int64(500))
		eq(t, "spread, drinks", c.Lines[0].Amount, int64(450))
		eq(t, "per sale once", earn(a, "r9", food), int64(500))
		// fixed amounts are in the program's currency
		sl := affiliates.Sale{Ref: "r10", Currency: "EUR", AgentID: a.ID, Lines: []affiliates.SaleLine{food}}
		c, err := e.m.RecordSale(s.ctx, sl)
		ok(t, err)
		if c != nil {
			t.Fatal("a fixed amount earned in another currency")
		}

		// per sale next to percent
		a = plan(affiliates.Rule{Type: affiliates.Percent, Rate: 1000}, affiliates.Rule{Type: affiliates.Fixed, Amount: 300})
		eq(t, "percent and per sale", earn(a, "r11", drink, food), int64(1000+300))
		// zero net lines earn nothing
		a = plan(affiliates.Rule{Type: affiliates.Percent, Rate: 1000})
		eq(t, "free items", earn(a, "r12", affiliates.SaleLine{Ref: "1", Qty: 1, Net: 0}), int64(0))

		// no plan at all
		s2 := e.shop(t, "cakes", nil)
		must(e.m.SavePlan(s2.ctx, affiliates.Plan{Name: "x", Default: false, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1}}}))
		p, _ := e.m.DefaultPlan(s2.ctx)
		must(e.m.SavePlan(s2.ctx, affiliates.Plan{ID: p.ID, Name: "Standard", Default: false, Rules: p.Rules}))
		c, err = e.m.RecordSale(s2.ctx, affiliates.Sale{Ref: "n1", Currency: "USD", AgentID: s2.aff.ID, Lines: []affiliates.SaleLine{food}})
		ok(t, err)
		if c != nil {
			t.Fatal("earned without a plan")
		}
		rec, _ = e.m.SaleByRef(s2.ctx, "n1")
		eq(t, "note", rec.Note, "no commission plan")
	})
}

func TestRuleDurations(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		for _, tc := range []struct {
			name string
			rule affiliates.Rule
			// does the sale at each month offset (0, 1, 3) earn?
			want [3]bool
		}{
			{"first", affiliates.Rule{Type: affiliates.Percent, Rate: 1000, Duration: affiliates.FirstPurchase}, [3]bool{true, false, false}},
			{"months", affiliates.Rule{Type: affiliates.Percent, Rate: 1000, Duration: affiliates.ForMonths, Months: 2}, [3]bool{true, true, false}},
			{"lifetime", affiliates.Rule{Type: affiliates.Percent, Rate: 1000}, [3]bool{true, true, true}},
		} {
			p := must(e.m.SavePlan(s.ctx, affiliates.Plan{Name: tc.name, Rules: []affiliates.Rule{tc.rule}}))
			a := e.affiliate(t, s.ctx, tc.name+"@x.test", "Dur "+tc.name)
			must(e.m.SetPlan(s.ctx, a.ID, p.ID))
			start := e.clock.now()
			for i, off := range []int{0, 1, 3} {
				sl := sale(tc.name+string(rune('a'+i)), "cust-"+tc.name, "", line("1", 10000))
				sl.AgentID, sl.At = a.ID, start.AddDate(0, off, 1)
				c, err := e.m.RecordSale(s.ctx, sl)
				ok(t, err)
				if got := c != nil; got != tc.want[i] {
					t.Fatalf("%s: sale %d earned=%v, want %v", tc.name, i, got, tc.want[i])
				}
			}
		}
		// a fully refunded first purchase doesn't count as the first
		p := must(e.m.SavePlan(s.ctx, affiliates.Plan{Name: "f2", Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000, Duration: affiliates.FirstPurchase}}}))
		a := e.affiliate(t, s.ctx, "f2@x.test", "F Two")
		must(e.m.SetPlan(s.ctx, a.ID, p.ID))
		first := sale("v1", "cv", "", line("1", 10000))
		first.AgentID = a.ID
		must(e.m.RecordSale(s.ctx, first))
		ok(t, e.m.VoidSale(s.ctx, "v1"))
		second := sale("v2", "cv", "", line("1", 10000))
		second.AgentID = a.ID
		c, err := e.m.RecordSale(s.ctx, second)
		ok(t, err)
		if c == nil {
			t.Fatal("the next purchase should be the first one")
		}
	})
}

func TestHoldThenPayable(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil) // 7 days
		c := must(e.m.RecordSale(s.ctx, sale("b1", "c1", "", affiliates.SaleLine{Ref: "1", Qty: 1, Net: 10000})))
		if c != nil {
			t.Fatal("no affiliate yet")
		}
		e.code(t, s.ctx, s.aff, "ANN")
		c = must(e.m.RecordSale(s.ctx, sale("b2", "c1", "ANN", line("1", 10000))))

		r, err := e.m.RunDue(s.ctx)
		ok(t, err)
		eq(t, "nothing due on day 0", r.Payable, 0)
		e.clock.days(6)
		r, _ = e.m.RunDue(s.ctx)
		eq(t, "nothing due on day 6", r.Payable, 0)
		b := e.balance(t, s.ctx, s.aff)
		eq(t, "hold", b.Hold, int64(1000))
		eq(t, "payable", b.Payable, int64(0))

		e.clock.days(1)
		r, err = e.m.RunDue(s.ctx)
		ok(t, err)
		eq(t, "due on day 7", r.Payable, 1)
		c, _ = e.m.Commission(s.ctx, c.ID)
		eq(t, "status", c.Status, affiliates.CommissionPayable)
		eq(t, "payable at", c.PayableAt, e.clock.now())
		b = e.balance(t, s.ctx, s.aff)
		eq(t, "hold", b.Hold, int64(0))
		eq(t, "payable", b.Payable, int64(1000))
		eq(t, "payable events", e.saw(affiliates.EventCommissionPayable), 1)
		eq(t, "payable amount", e.last(affiliates.EventCommissionPayable).Amount, int64(1000))
		r, _ = e.m.RunDue(s.ctx)
		eq(t, "once", r.Payable, 0)
		eq(t, "events once", e.saw(affiliates.EventCommissionPayable), 1)

		// released early by staff, and no hold at all
		c2 := must(e.m.RecordSale(s.ctx, sale("b3", "c1", "", line("1", 20000))))
		c2, err = e.m.MakePayable(s.ctx, c2.ID)
		ok(t, err)
		eq(t, "early", c2.Status, affiliates.CommissionPayable)
		_, err = e.m.MakePayable(s.ctx, c2.ID)
		is(t, err, affiliates.ErrStatus)
		s0 := e.shop(t, "cakes", func(p *affiliates.Program) { p.HoldDays = 0 })
		c3 := must(e.m.RecordSale(s0.ctx, affiliates.Sale{Ref: "z", Currency: "USD", AgentID: s0.aff.ID, Lines: []affiliates.SaleLine{line("1", 10000)}}))
		eq(t, "no hold", c3.Status, affiliates.CommissionPayable)
		eq(t, "payable now", e.balance(t, s0.ctx, s0.aff).Payable, int64(1000))
	})
}

func TestCreditSalesEarnOnPayment(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		sl := sale("inv-1", "c1", "ANN", line("1", 10000))
		sl.Credit = true
		c, err := e.m.RecordSale(s.ctx, sl)
		ok(t, err)
		if c != nil {
			t.Fatal("a credit sale earned before payment")
		}
		rec, _ := e.m.SaleByRef(s.ctx, "inv-1")
		eq(t, "awaiting", rec.Status, affiliates.SaleAwaiting)
		eq(t, "nothing", e.balance(t, s.ctx, s.aff).Hold, int64(0))
		e.clock.days(20)
		c, err = e.m.SalePaid(s.ctx, "inv-1")
		ok(t, err)
		eq(t, "earned on payment", c.Amount, int64(1000))
		eq(t, "hold starts at payment", c.HoldUntil, e.clock.now().AddDate(0, 0, 7))
		c2, err := e.m.SalePaid(s.ctx, "inv-1")
		ok(t, err)
		eq(t, "idempotent", c2.ID, c.ID)
		_, err = e.m.SalePaid(s.ctx, "inv-none")
		is(t, err, affiliates.ErrNotFound)
		eq(t, "one event", e.saw(affiliates.EventCommissionCreated), 1)

		// a refund that came before the payment applies when it earns
		sl = sale("inv-2", "c1", "ANN", line("1", 10000))
		sl.Credit = true
		must(e.m.RecordSale(s.ctx, sl))
		c, err = e.m.RecordRefund(s.ctx, affiliates.Refund{SaleRef: "inv-2", Ref: "cn-1", Lines: []affiliates.RefundLine{{LineRef: "1", Net: 4000}}})
		ok(t, err)
		if c != nil {
			t.Fatal("refund of an unpaid sale made a commission")
		}
		c, _ = e.m.SalePaid(s.ctx, "inv-2")
		eq(t, "net after the refund", c.Net(), int64(600))

		// a program that earns when billed
		s2 := e.shop(t, "cakes", func(p *affiliates.Program) { p.EarnOn = affiliates.EarnOnBilled })
		sl = affiliates.Sale{Ref: "inv-1", Credit: true, Currency: "USD", AgentID: s2.aff.ID, Lines: []affiliates.SaleLine{line("1", 10000)}}
		c, _ = e.m.RecordSale(s2.ctx, sl)
		eq(t, "earned when billed", c.Amount, int64(1000))
		c, _ = e.m.SalePaid(s2.ctx, "inv-1")
		eq(t, "paying changes nothing", c.Amount, int64(1000))
		_, n, _ := e.m.Commissions(s2.ctx, affiliates.CommissionQuery{})
		eq(t, "one", n, 1)
	})
}
