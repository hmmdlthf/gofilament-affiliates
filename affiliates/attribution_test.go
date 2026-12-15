package affiliates_test

import (
	"context"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

func TestCodes(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) {
			p.Coupon = affiliates.Discount{Type: affiliates.DiscountPercent, Value: 1000}
		})
		c := e.code(t, s.ctx, s.aff, "ann10")
		eq(t, "upper case", c.Code, "ANN10")
		e.clock.add(time.Minute)
		g, err := e.m.CreateCode(s.ctx, s.aff.ID, "", "flyer")
		ok(t, err)
		if len(g.Code) < 6 || g.Code[:3] != "ANN" {
			t.Fatalf("generated %q", g.Code)
		}
		for _, bad := range []string{"ab", "has space", "bad!", "waytoolongwaytoolongwaytoolongwaytoolong"} {
			_, err := e.m.CreateCode(s.ctx, s.aff.ID, bad, "")
			is(t, err, affiliates.ErrInvalid)
		}
		_, err = e.m.CreateCode(s.ctx, s.aff.ID, "Ann10", "")
		is(t, err, affiliates.ErrDuplicate)
		list, n, _ := e.m.Codes(s.ctx, s.aff.ID, 1, 10)
		eq(t, "codes (one made when they joined)", n, 3)
		eq(t, "newest first", list[0].ID, g.ID)

		// coupon at the till
		cp, err := e.m.Coupon(s.ctx, " ann10 ")
		ok(t, err)
		eq(t, "coupon", cp.Discount.Apply(8000), int64(800))
		eq(t, "coupon affiliate", cp.AffiliateID, s.aff.ID)
		_, err = e.m.Coupon(s.ctx, "NOSUCH")
		is(t, err, affiliates.ErrNotFound)

		// clicks and signups are counted
		for range 3 {
			_, err := e.m.Click(s.ctx, "ANN10")
			ok(t, err)
		}
		_, err = e.m.Attribute(s.ctx, "cust-1", "ANN10")
		ok(t, err)
		_, err = e.m.Attribute(s.ctx, "cust-1", "ANN10") // the same customer is not a second signup
		ok(t, err)
		_, err = e.m.Attribute(s.ctx, "cust-2", "ANN10")
		ok(t, err)
		c, _ = e.m.CodeByValue(s.ctx, "ann10")
		eq(t, "clicks", c.Clicks, 3)
		eq(t, "signups", c.Signups, 2)

		// an off code, and a code of a suspended affiliate, credit nobody
		_, err = e.m.SetCodeActive(s.ctx, c.ID, false)
		ok(t, err)
		_, err = e.m.Attribute(s.ctx, "cust-3", "ANN10")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.Click(s.ctx, "ANN10")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.Suspend(s.ctx, s.aff.ID, "owner", "")
		ok(t, err)
		_, err = e.m.Attribute(s.ctx, "cust-3", g.Code)
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.CreateCode(s.ctx, s.aff.ID, "NEW123", "")
		is(t, err, affiliates.ErrStatus)
	})
}

func TestAttributionTouchRules(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		// first touch: the first affiliate keeps the customer
		s := e.shop(t, "pudding", nil)
		bo := e.affiliate(t, s.ctx, "bo@pudding.test", "Bo Chan")
		e.code(t, s.ctx, s.aff, "ANN")
		e.code(t, s.ctx, bo, "BOB")
		l, err := e.m.Attribute(s.ctx, "c1", "ANN")
		ok(t, err)
		eq(t, "first", l.AffiliateID, s.aff.ID)
		l, err = e.m.Attribute(s.ctx, "c1", "BOB")
		ok(t, err)
		eq(t, "first touch keeps", l.AffiliateID, s.aff.ID)

		// last touch moves a customer who hasn't bought yet, then locks
		s2 := e.shop(t, "cakes", func(p *affiliates.Program) { p.Touch = affiliates.LastTouch })
		bo2 := e.affiliate(t, s2.ctx, "bo@cakes.test", "Bo Chan")
		e.code(t, s2.ctx, s2.aff, "ANN")
		e.code(t, s2.ctx, bo2, "BOB")
		l, _ = e.m.Attribute(s2.ctx, "c1", "ANN")
		eq(t, "ann first", l.AffiliateID, s2.aff.ID)
		l, err = e.m.Attribute(s2.ctx, "c1", "BOB")
		ok(t, err)
		eq(t, "last touch moves", l.AffiliateID, bo2.ID)
		if len(l.History) != 1 || l.History[0].From != s2.aff.ID {
			t.Fatalf("history %+v", l.History)
		}
		live, _ := e.m.CustomerLink(s2.ctx, "c1")
		eq(t, "one live link", live.ID, l.ID)
		_, err = e.m.RecordSale(s2.ctx, sale("b1", "c1", "", line("1", 10000)))
		ok(t, err)
		l, _ = e.m.Attribute(s2.ctx, "c1", "ANN")
		eq(t, "locked by the first purchase", l.AffiliateID, bo2.ID)
		if l.LockedAt.IsZero() || !l.ExpiresAt.IsZero() {
			t.Fatalf("lock %+v", l)
		}

		// only staff move a customer
		l, err = e.m.MoveCustomer(s2.ctx, "c1", s2.aff.ID, "owner")
		ok(t, err)
		eq(t, "moved by staff", l.AffiliateID, s2.aff.ID)
		eq(t, "source", l.Source, "staff")
		l, _ = e.m.Attribute(s2.ctx, "c1", "BOB")
		eq(t, "staff's move stays", l.AffiliateID, s2.aff.ID)
		c, err := e.m.RecordSale(s2.ctx, sale("b2", "c1", "", line("1", 10000)))
		ok(t, err)
		eq(t, "next sale goes to the new affiliate", c.AffiliateID, s2.aff.ID)
		ok(t, e.m.ReleaseCustomer(s2.ctx, "c1", "owner", ""))
		c, err = e.m.RecordSale(s2.ctx, sale("b3", "c1", "", line("1", 10000)))
		ok(t, err)
		if c != nil {
			t.Fatal("a released customer earned")
		}
		_, err = e.m.MoveCustomer(s2.ctx, "c1", "aff_missing", "owner")
		is(t, err, affiliates.ErrNotFound)
	})
}

func TestAttributionWindow(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.WindowDays = 10 })
		bo := e.affiliate(t, s.ctx, "bo@pudding.test", "Bo Chan")
		e.code(t, s.ctx, s.aff, "ANN")
		e.code(t, s.ctx, bo, "BOB")

		// a customer who doesn't buy inside the window is free again
		l, _ := e.m.Attribute(s.ctx, "c1", "ANN")
		if l.ExpiresAt.IsZero() {
			t.Fatal("no expiry")
		}
		e.clock.days(9)
		l, _ = e.m.Attribute(s.ctx, "c1", "BOB")
		eq(t, "still ann's", l.AffiliateID, s.aff.ID)
		e.clock.days(2)
		_, err := e.m.CustomerLink(s.ctx, "c1")
		is(t, err, affiliates.ErrNotFound)
		l, err = e.m.Attribute(s.ctx, "c1", "BOB")
		ok(t, err)
		eq(t, "bob after the window", l.AffiliateID, bo.ID)
		old, _, _ := e.m.Customers(s.ctx, s.aff.ID, 1, 10)
		eq(t, "ann's customers", len(old), 0)

		// a purchase inside the window locks the link for good
		e.clock.days(5)
		_, err = e.m.RecordSale(s.ctx, sale("s1", "c1", "", line("1", 10000)))
		ok(t, err)
		e.clock.days(100)
		l, err = e.m.CustomerLink(s.ctx, "c1")
		ok(t, err)
		eq(t, "still bob's", l.AffiliateID, bo.ID)

		// cookies carry the code, signed, for the window
		ck, err := e.m.Click(s.ctx, "ANN")
		ok(t, err)
		l, err = e.m.AttributeFromCookie(s.ctx, "c2", ck)
		ok(t, err)
		eq(t, "cookie", l.AffiliateID, s.aff.ID)
		eq(t, "source", l.Source, "cookie")
		_, err = e.m.AttributeFromCookie(s.ctx, "c3", ck+"x")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.AttributeFromCookie(s.ctx, "c3", "junk")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.AttributeFromCookie(tenant("cakes"), "c3", ck)
		is(t, err, affiliates.ErrNotFound)
		e.clock.days(11)
		_, err = e.m.AttributeFromCookie(s.ctx, "c3", ck)
		is(t, err, affiliates.ErrExpired)

		// no window: never expires
		s2 := e.shop(t, "cakes", func(p *affiliates.Program) { p.WindowDays = 0 })
		e.code(t, s2.ctx, s2.aff, "ANN")
		l, _ = e.m.Attribute(s2.ctx, "c1", "ANN")
		if !l.ExpiresAt.IsZero() {
			t.Fatal("expiry without a window")
		}
		ck, _ = e.m.Click(s2.ctx, "ANN")
		e.clock.days(400)
		_, err = e.m.AttributeFromCookie(s2.ctx, "c9", ck)
		ok(t, err)
	})
}

func TestSelfReferral(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		// the app's hook says customer "me" is Ann herself
		e.self[s.aff.ID+"|me"] = true
		_, err := e.m.Attribute(s.ctx, "me", "ANN")
		is(t, err, affiliates.ErrSelfReferral)
		_, err = e.m.CustomerLink(s.ctx, "me")
		is(t, err, affiliates.ErrNotFound)
		// ...or by her own email
		_, err = e.m.AttributeWith(s.ctx, affiliates.AttributeRequest{CustomerRef: "other", Code: "ANN", Email: "Ann@pudding.test"})
		is(t, err, affiliates.ErrSelfReferral)

		// her own purchases earn nothing, with the code or without one
		c, err := e.m.RecordSale(s.ctx, sale("b1", "me", "ANN", line("1", 10000)))
		ok(t, err)
		if c != nil {
			t.Fatal("self-referral earned")
		}
		rec, _ := e.m.SaleByRef(s.ctx, "b1")
		eq(t, "status", rec.Status, affiliates.SaleNone)
		eq(t, "note", rec.Note, "self-referral")
		sl := sale("b2", "x", "ANN", line("1", 10000))
		sl.CustomerEmail = "ann@pudding.test"
		c, _ = e.m.RecordSale(s.ctx, sl)
		if c != nil {
			t.Fatal("self-referral by email earned")
		}
		// an agent ordering for herself
		e.self[s.aff.ID+"|me2"] = true
		sl = sale("b3", "me2", "", line("1", 10000))
		sl.AgentID = s.aff.ID
		c, _ = e.m.RecordSale(s.ctx, sl)
		if c != nil {
			t.Fatal("agent's own order earned")
		}
		// a real customer still earns
		c, err = e.m.RecordSale(s.ctx, sale("b4", "real", "ANN", line("1", 10000)))
		ok(t, err)
		eq(t, "amount", c.Amount, int64(1000))
	})
}

func TestCustomersMasked(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.MaskCustomerNames = true })
		e.code(t, s.ctx, s.aff, "ANN")
		sl := sale("b1", "c1", "ANN", line("1", 10000))
		sl.CustomerName = "Jane Doe"
		_, err := e.m.RecordSale(s.ctx, sl)
		ok(t, err)
		sl = sale("b2", "c1", "", line("1", 5000))
		sl.CustomerName = "Jane Doe"
		_, err = e.m.RecordSale(s.ctx, sl)
		ok(t, err)
		list, n, err := e.m.Customers(s.ctx, s.aff.ID, 1, 10)
		ok(t, err)
		eq(t, "customers", n, 1)
		eq(t, "masked", list[0].Label, "Jane D.")
		eq(t, "sales", list[0].Sales, 2)
		eq(t, "earned", list[0].Earned, int64(1500))
		eq(t, "mask", affiliates.MaskName("Jane"), "J***")
		eq(t, "mask", affiliates.MaskName("Mary Ann Smith"), "Mary S.")
		eq(t, "mask", affiliates.MaskName(""), "")

		// unmasked when the program says so
		p, _ := e.m.Program(s.ctx)
		p.MaskCustomerNames = false
		must(e.m.SaveProgram(s.ctx, *p))
		list, _, _ = e.m.Customers(s.ctx, s.aff.ID, 1, 10)
		eq(t, "shown", list[0].Label, "Jane Doe")
	})
}

var _ = context.Background
