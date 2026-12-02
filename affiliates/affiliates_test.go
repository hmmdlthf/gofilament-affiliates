package affiliates_test

import (
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

func TestProgramAndPlans(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		ctx := tenant("pudding")
		p, err := e.m.Program(ctx)
		ok(t, err)
		if p.Saved || p.JoinMode != affiliates.JoinInvite || p.EarnOn != affiliates.EarnOnPayment || p.Touch != affiliates.FirstTouch {
			t.Fatalf("defaults %+v", p)
		}
		_, err = e.m.SaveProgram(ctx, affiliates.Program{Currency: "US"})
		is(t, err, affiliates.ErrInvalid)
		_, err = e.m.SaveProgram(ctx, affiliates.Program{Currency: "usd", JoinMode: "x"})
		is(t, err, affiliates.ErrInvalid)
		_, err = e.m.SaveProgram(ctx, affiliates.Program{Currency: "usd", Coupon: affiliates.Discount{Type: affiliates.DiscountPercent, Value: 20000}})
		is(t, err, affiliates.ErrInvalid)
		p, err = e.m.SaveProgram(ctx, affiliates.Program{Name: "Pudding Pals", Currency: "usd", JoinMode: affiliates.JoinBoth, HoldDays: 5,
			PayoutThreshold: 2500, MaskCustomerNames: true, Touch: affiliates.LastTouch, WindowDays: 14,
			Coupon: affiliates.Discount{Type: affiliates.DiscountPercent, Value: 500}})
		ok(t, err)
		eq(t, "currency", p.Currency, "USD")
		id := p.ID
		p, err = e.m.SaveProgram(ctx, affiliates.Program{Currency: "EUR", HoldDays: 3})
		ok(t, err)
		eq(t, "same program", p.ID, id)
		got, _ := e.m.Program(ctx)
		if !got.Saved || got.Currency != "EUR" || got.HoldDays != 3 || got.JoinMode != affiliates.JoinInvite {
			t.Fatalf("saved %+v", got)
		}
		eq(t, "discount", affiliates.Discount{Type: affiliates.DiscountPercent, Value: 500}.Apply(10000), int64(500))
		eq(t, "fixed discount capped", affiliates.Discount{Type: affiliates.DiscountFixed, Value: 900}.Apply(500), int64(500))

		for _, bad := range []affiliates.Plan{
			{Name: "", Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 100}}},
			{Name: "x"},
			{Name: "x", Rules: []affiliates.Rule{{Type: affiliates.Percent}}},
			{Name: "x", Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 20000}}},
			{Name: "x", Rules: []affiliates.Rule{{Type: affiliates.Fixed}}},
			{Name: "x", Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 100, Match: affiliates.MatchCategory}}},
			{Name: "x", Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 100, Duration: affiliates.ForMonths}}},
			{Name: "x", Rules: []affiliates.Rule{{Type: "weird", Rate: 100}}},
		} {
			_, err := e.m.SavePlan(ctx, bad)
			is(t, err, affiliates.ErrInvalid)
		}
		a := must(e.m.SavePlan(ctx, affiliates.Plan{Name: "A", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 500}}}))
		b := must(e.m.SavePlan(ctx, affiliates.Plan{Name: "B", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Fixed, Amount: 100}}}))
		def, err := e.m.DefaultPlan(ctx)
		ok(t, err)
		eq(t, "default plan", def.ID, b.ID)
		a, _ = e.m.Plan(ctx, a.ID)
		if a.Default {
			t.Fatal("two default plans")
		}
		eq(t, "per defaults to sale", def.Rules[0].Per, affiliates.PerSale)
		_, err = e.m.DefaultPlan(tenant("empty"))
		is(t, err, affiliates.ErrNotFound)
	})
}

func TestApplicationsAndStatuses(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		ctx := tenant("pudding")
		// invite-only by default
		_, err := e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob", Email: "bob@x.test"})
		is(t, err, affiliates.ErrDisabled)
		must(e.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinOpen}))

		_, err = e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob", Email: "not-an-email"})
		is(t, err, affiliates.ErrInvalid)
		_, err = e.m.Apply(ctx, affiliates.ApplyRequest{Name: "", Email: "bob@x.test"})
		is(t, err, affiliates.ErrInvalid)
		_, err = e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob", Email: "bob@x.test", Password: "short"})
		is(t, err, affiliates.ErrInvalid)
		bob, err := e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob", Email: "Bob@X.test", Password: "bobs password",
			Profile: affiliates.Profile{Phone: "+94 77 000 0000", Country: "LK"}})
		ok(t, err)
		eq(t, "status", bob.Status, affiliates.Pending)
		eq(t, "email is normalised", bob.Email, "bob@x.test")
		eq(t, "pending event", e.saw("affiliates.affiliate.pending"), 1)
		_, err = e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob again", Email: "bob@x.test"})
		is(t, err, affiliates.ErrDuplicate)

		// pending: no sign-in, no codes
		_, err = e.m.CheckCredentials(ctx, "bob@x.test", "bobs password")
		is(t, err, affiliates.ErrStatus)
		_, err = e.m.CreateCode(ctx, bob.ID, "", "")
		is(t, err, affiliates.ErrStatus)
		_, err = e.m.Suspend(ctx, bob.ID, "owner", "")
		is(t, err, affiliates.ErrStatus)

		// rejected, then applies again
		bob, err = e.m.Reject(ctx, bob.ID, "owner", "not now")
		ok(t, err)
		eq(t, "rejected", bob.Status, affiliates.Rejected)
		_, err = e.m.Approve(ctx, bob.ID, "owner")
		is(t, err, affiliates.ErrStatus)
		bob, err = e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob B", Email: "bob@x.test"})
		ok(t, err)
		eq(t, "applied again", bob.Status, affiliates.Pending)
		eq(t, "new name", bob.Name, "Bob B")

		e.clock.days(1)
		bob, err = e.m.Approve(ctx, bob.ID, "owner")
		ok(t, err)
		eq(t, "active", bob.Status, affiliates.Active)
		got, err := e.m.CheckCredentials(ctx, "bob@x.test", "bobs password")
		ok(t, err)
		eq(t, "signed in", got.ID, bob.ID)

		bob, err = e.m.Suspend(ctx, bob.ID, "owner", "complaints")
		ok(t, err)
		_, err = e.m.CheckCredentials(ctx, "bob@x.test", "bobs password")
		is(t, err, affiliates.ErrStatus)
		_, err = e.m.Suspend(ctx, bob.ID, "owner", "")
		is(t, err, affiliates.ErrStatus)
		bob, err = e.m.Reactivate(ctx, bob.ID, "owner")
		ok(t, err)
		bob, err = e.m.Terminate(ctx, bob.ID, "owner", "left")
		ok(t, err)
		eq(t, "terminated", bob.Status, affiliates.Terminated)
		_, err = e.m.Reactivate(ctx, bob.ID, "owner")
		is(t, err, affiliates.ErrStatus)

		var hist []string
		for _, h := range bob.History {
			hist = append(hist, string(h.Status))
		}
		eq(t, "history", strings.Join(hist, ","), "pending,rejected,pending,active,suspended,active,terminated")
		eq(t, "who", bob.History[4].By+"/"+bob.History[4].Reason, "owner/complaints")
		for _, s := range []string{"active", "rejected", "suspended", "terminated"} {
			if e.saw("affiliates.affiliate."+s) == 0 {
				t.Fatalf("no %s event", s)
			}
		}
		eq(t, "active events", e.saw("affiliates.affiliate.active"), 2)

		// lists and search
		_, n, _ := e.m.Affiliates(ctx, affiliates.AffiliateQuery{Status: affiliates.Terminated})
		eq(t, "terminated", n, 1)
		_, n, _ = e.m.Affiliates(ctx, affiliates.AffiliateQuery{Search: "bob b"})
		eq(t, "search", n, 1)
		_, err = e.m.AffiliateByEmail(ctx, "BOB@x.test")
		ok(t, err)

		// profile and payout details
		bob, err = e.m.UpdateProfile(ctx, bob.ID, "Robert", affiliates.Profile{Company: "Bob & Co"})
		ok(t, err)
		eq(t, "name", bob.Name, "Robert")
		bob, err = e.m.SetPayoutDetails(ctx, bob.ID, affiliates.PayoutDetails{Method: "cash"})
		ok(t, err)
		eq(t, "method", bob.Payout.Method, "cash")
		_, err = e.m.SetPlan(ctx, bob.ID, "plan_missing")
		is(t, err, affiliates.ErrInvalid)
	})
}

func TestInvitations(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		ctx := tenant("pudding")
		inv, tok, err := e.m.Invite(ctx, affiliates.InviteRequest{Email: "Cy@x.test", Name: "Cy", By: "owner"})
		ok(t, err)
		eq(t, "event", e.saw(affiliates.EventInvited), 1)
		if !strings.HasPrefix(e.m.InviteURL(tok), "https://shop.test/join?invite=") {
			t.Fatal(e.m.InviteURL(tok))
		}
		got, err := e.m.InviteByToken(ctx, tok)
		ok(t, err)
		eq(t, "invite", got.ID, inv.ID)

		// a tampered token, and another tenant's page, find nothing
		_, err = e.m.InviteByToken(ctx, tok[:len(tok)-2]+"xx")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.InviteByToken(ctx, "garbage")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.InviteByToken(tenant("cakes"), tok)
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "short"})
		is(t, err, affiliates.ErrInvalid)

		a, err := e.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "a long password", Profile: affiliates.Profile{Country: "LK"}})
		ok(t, err)
		eq(t, "active at once", a.Status, affiliates.Active)
		eq(t, "name from the invitation", a.Name, "Cy")
		eq(t, "invite id", a.InviteID, inv.ID)
		_, err = e.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "a long password"})
		is(t, err, affiliates.ErrExpired) // used
		_, _, err = e.m.Invite(ctx, affiliates.InviteRequest{Email: "cy@x.test"})
		is(t, err, affiliates.ErrDuplicate)

		// revoked and expired
		_, tok2, _ := e.m.Invite(ctx, affiliates.InviteRequest{Email: "di@x.test"})
		i2, _, _ := e.m.Invites(ctx, affiliates.InvitePending, 1, 10)
		_, err = e.m.RevokeInvite(ctx, i2[0].ID)
		ok(t, err)
		_, err = e.m.InviteByToken(ctx, tok2)
		is(t, err, affiliates.ErrExpired)
		_, tok3, _ := e.m.Invite(ctx, affiliates.InviteRequest{Email: "ed@x.test"})
		e.clock.days(15)
		_, err = e.m.AcceptInvite(ctx, tok3, affiliates.AcceptRequest{Password: "a long password"})
		is(t, err, affiliates.ErrExpired)

		// an applicant who is invited is approved by accepting
		must(e.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinBoth}))
		ap := must(e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Fay", Email: "fay@x.test"}))
		plan := must(e.m.SavePlan(ctx, affiliates.Plan{Name: "Gold", Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 2000}}}))
		_, tok4, err := e.m.Invite(ctx, affiliates.InviteRequest{Email: "fay@x.test", PlanID: plan.ID})
		ok(t, err)
		fay, err := e.m.AcceptInvite(ctx, tok4, affiliates.AcceptRequest{Name: "Fay", Password: "a long password"})
		ok(t, err)
		eq(t, "same record", fay.ID, ap.ID)
		eq(t, "plan", fay.PlanID, plan.ID)
		eq(t, "active", fay.Status, affiliates.Active)
		_, _, err = e.m.Invite(ctx, affiliates.InviteRequest{Email: "x@x.test", PlanID: "plan_nope"})
		is(t, err, affiliates.ErrInvalid)
	})
}

func TestCredentials(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		a, err := e.m.CheckCredentials(s.ctx, "ANN@pudding.test", "correct horse")
		ok(t, err)
		eq(t, "id", a.ID, s.aff.ID)
		for _, c := range [][2]string{{"ann@pudding.test", "wrong horse!"}, {"nobody@pudding.test", "correct horse"}, {"", ""}} {
			_, err := e.m.CheckCredentials(s.ctx, c[0], c[1])
			is(t, err, affiliates.ErrCredentials)
		}
		ok(t, e.m.SetPassword(s.ctx, s.aff.ID, "brand new pass"))
		_, err = e.m.CheckCredentials(s.ctx, "ann@pudding.test", "correct horse")
		is(t, err, affiliates.ErrCredentials)
		_, err = e.m.CheckCredentials(s.ctx, "ann@pudding.test", "brand new pass")
		ok(t, err)
		is(t, e.m.SetPassword(s.ctx, s.aff.ID, "short"), affiliates.ErrInvalid)

		// reset: once, and it expires
		tok, err := e.m.RequestPasswordReset(s.ctx, "ann@pudding.test")
		ok(t, err)
		_, err = e.m.ResetPassword(s.ctx, tok, "pw")
		is(t, err, affiliates.ErrInvalid)
		_, err = e.m.ResetPassword(tenant("cakes"), tok, "another password")
		is(t, err, affiliates.ErrExpired)
		_, err = e.m.ResetPassword(s.ctx, tok+"x", "another password")
		is(t, err, affiliates.ErrExpired)
		_, err = e.m.ResetPassword(s.ctx, tok, "another password")
		ok(t, err)
		_, err = e.m.ResetPassword(s.ctx, tok, "yet another one")
		is(t, err, affiliates.ErrExpired)
		_, err = e.m.CheckCredentials(s.ctx, "ann@pudding.test", "another password")
		ok(t, err)
		tok, _ = e.m.RequestPasswordReset(s.ctx, "ann@pudding.test")
		e.clock.add(2 * time.Hour)
		_, err = e.m.ResetPassword(s.ctx, tok, "late password")
		is(t, err, affiliates.ErrExpired)
		_, err = e.m.RequestPasswordReset(s.ctx, "nobody@pudding.test")
		is(t, err, affiliates.ErrNotFound)
	})
}
