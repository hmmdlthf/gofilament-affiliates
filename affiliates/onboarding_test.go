package affiliates_test

import (
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

func TestInviteOffer(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		eq(t, "offer", e.m.OfferText(s.ctx, ""), "10% on everything")
		eq(t, "offer of the plan", e.m.OfferText(s.ctx, s.plan.ID), "10% on everything")
		i, tok, err := e.m.Invite(s.ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo", PlanID: s.plan.ID, Note: " Loved your cake blog! "})
		ok(t, err)
		eq(t, "note", i.Note, "Loved your cake blog!")
		eq(t, "event offer", e.last(affiliates.EventInvited).Offer, "10% on everything")
		body := e.serve(t, "GET", "/join?invite="+tok, "pudding", nil, "").Body.String()
		for _, want := range []string{"10% on everything", "Loved your cake blog!", "expires on " + i.ExpiresAt.Format("2 Jan 2006")} {
			if !strings.Contains(body, want) {
				t.Fatalf("join page lacks %q:\n%s", want, body)
			}
		}
	})
}

func TestResendInvite(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		i, _, err := e.m.Invite(s.ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo"})
		ok(t, err)
		eq(t, "pending", i.State(e.clock.now()), affiliates.InvitePending)
		e.clock.days(30)
		eq(t, "expired", i.State(e.clock.now()), affiliates.InviteExpired)
		before := e.saw(affiliates.EventInvited)
		r, tok, err := e.m.ResendInvite(s.ctx, i.ID, "staff")
		ok(t, err)
		eq(t, "pending again", r.State(e.clock.now()), affiliates.InvitePending)
		if !r.ExpiresAt.After(e.clock.now()) {
			t.Fatal("expiry not renewed")
		}
		eq(t, "sent again", e.saw(affiliates.EventInvited), before+1)
		eq(t, "reason", e.last(affiliates.EventInvited).Reason, "resent")
		_, err = e.m.AcceptInvite(s.ctx, tok, affiliates.AcceptRequest{Password: "a long password"})
		ok(t, err)
		_, _, err = e.m.ResendInvite(s.ctx, i.ID, "staff")
		is(t, err, affiliates.ErrStatus)
	})
}

func TestJoinEvents(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.NotifyEmails = []string{"owner@pudding.test"} })
		a, err := e.m.Apply(s.ctx, affiliates.ApplyRequest{Name: "Cy", Email: "cy@x.test", Password: "a long password"})
		ok(t, err)
		ev := e.last("affiliates.affiliate.pending")
		if len(ev.Notify) != 1 || ev.Notify[0] != "owner@pudding.test" {
			t.Fatalf("notify %v", ev.Notify)
		}
		must(e.m.Approve(s.ctx, a.ID, "staff"))
		ev = e.last("affiliates.affiliate.active")
		if ev.Code == "" {
			t.Fatal("no code on approval")
		}
		eq(t, "link", ev.Link, e.m.ReferralLink(ev.Code))
		// a second activation (reactivate) reuses the code
		must(e.m.Suspend(s.ctx, a.ID, "staff", ""))
		must(e.m.Reactivate(s.ctx, a.ID, "staff"))
		eq(t, "same code", e.last("affiliates.affiliate.active").Code, ev.Code)

		b, err := e.m.Apply(s.ctx, affiliates.ApplyRequest{Name: "Di", Email: "di@x.test"})
		ok(t, err)
		must(e.m.RejectWith(s.ctx, b.ID, "staff", "no website", true))
		ev = e.last("affiliates.affiliate.rejected")
		eq(t, "share", ev.ShareReason, true)
		eq(t, "reason", ev.Reason, "no website")
		c, _ := e.m.Apply(s.ctx, affiliates.ApplyRequest{Name: "Ed", Email: "ed@x.test"})
		must(e.m.Reject(s.ctx, c.ID, "staff", "internal note"))
		eq(t, "not shared", e.last("affiliates.affiliate.rejected").ShareReason, false)
	})
}

func TestSteps(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = shopTerms })
		steps := must(e.m.Steps(s.ctx, s.aff.ID))
		eq(t, "four steps", len(steps), 4)
		eq(t, "terms first", steps[0].Key, affiliates.StepTerms)
		for _, st := range steps {
			eq(t, st.Key+" not done", st.Done, false)
		}
		must(e.m.AcceptTerms(s.ctx, s.aff.ID, 1, "", ""))
		must(e.m.SetPayoutDetails(s.ctx, s.aff.ID, affiliates.PayoutDetails{Method: "cash"}))
		c := e.code(t, s.ctx, s.aff, "ANN")
		_, err := e.m.Click(s.ctx, c.Code)
		ok(t, err)
		must(e.m.RecordSale(s.ctx, sale("bill-1", "c1", "ANN", line("1", 10000))))
		for _, st := range must(e.m.Steps(s.ctx, s.aff.ID)) {
			eq(t, st.Key+" done", st.Done, true)
		}
		// no terms: no terms step
		o := e.shop(t, "cakes", nil)
		eq(t, "three steps", len(must(e.m.Steps(o.ctx, o.aff.ID))), 3)
	})
}

func TestNeedsAttention(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = shopTerms })
		must(e.m.Apply(s.ctx, affiliates.ApplyRequest{Name: "Cy", Email: "cy@x.test"}))
		kinds := func() map[string]int {
			out := map[string]int{}
			for _, a := range must(e.m.NeedsAttention(s.ctx)) {
				out[a.Kind]++
			}
			return out
		}
		k := kinds()
		eq(t, "application", k["application"], 1)
		eq(t, "ann too new", k["terms"], 0)
		e.clock.days(5)
		_, _, err := e.m.Invite(s.ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo"})
		ok(t, err)
		e.clock.days(3)
		k = kinds()
		eq(t, "terms", k["terms"], 1)
		eq(t, "payout", k["payout"], 1)
		// invitations last 14 days: sent on day 5, 2 days left on day 17
		e.clock.days(9)
		eq(t, "expiring", kinds()["invite_expiring"], 1)
	})
}

func TestTimeline(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = shopTerms })
		e.clock.add(time.Hour)
		must(e.m.AcceptTerms(s.ctx, s.aff.ID, 1, "", ""))
		e.clock.add(time.Hour)
		e.code(t, s.ctx, s.aff, "ANN")
		must(e.m.RecordSale(s.ctx, sale("bill-1", "c1", "ANN", line("1", 10000))))
		e.clock.add(time.Hour)
		must(e.m.Suspend(s.ctx, s.aff.ID, "owner", "late stock"))
		var texts []string
		for _, l := range must(e.m.Timeline(s.ctx, s.aff.ID)) {
			texts = append(texts, l.Text)
		}
		got := strings.Join(texts, " | ")
		want := "Invited | Joined by invitation | Accepted the agreement (version 1) | First referral: USD 10.00 earned | Suspended: late stock"
		eq(t, "timeline", got, want)
	})
}

func TestReminders(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) {
			p.Terms = shopTerms
			p.NotifyEmails = []string{"Owner@Pudding.test", "owner@pudding.test", " "}
		})
		eq(t, "emails cleaned", len(must(e.m.Program(s.ctx)).NotifyEmails), 1)
		_, _, err := e.m.Invite(s.ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo"})
		ok(t, err)
		must(e.m.Apply(s.ctx, affiliates.ApplyRequest{Name: "Cy", Email: "cy@x.test"}))
		eq(t, "too soon", must(e.m.SendReminders(s.ctx)), 0)
		e.clock.days(4)
		eq(t, "only these", must(e.m.SendReminders(s.ctx, affiliates.EventRemindTerms)), 1)
		eq(t, "the others", must(e.m.SendReminders(s.ctx)), 2)
		eq(t, "invite", e.saw(affiliates.EventRemindInvite), 1)
		eq(t, "application", e.saw(affiliates.EventRemindApplication), 1)
		eq(t, "to staff", e.last(affiliates.EventRemindApplication).Notify[0], "owner@pudding.test")
		eq(t, "terms", e.saw(affiliates.EventRemindTerms), 1)
		eq(t, "once", must(e.m.SendReminders(s.ctx)), 0)
		// new terms: asked again once
		prog := must(e.m.Program(s.ctx))
		prog.Terms += " v2"
		must(e.m.SaveProgram(s.ctx, *prog))
		eq(t, "new version", must(e.m.SendReminders(s.ctx)), 1)
		eq(t, "once more", must(e.m.SendReminders(s.ctx)), 0)
	})
}

func TestRemindersEdges(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil) // no staff emails, no terms
		i, _, err := e.m.Invite(s.ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo"})
		ok(t, err)
		a := must(e.m.Apply(s.ctx, affiliates.ApplyRequest{Name: "Cy", Email: "cy@x.test"}))
		e.clock.days(20)
		eq(t, "expired invite and no one to tell", must(e.m.SendReminders(s.ctx)), 0)
		// resent: the reminder waits three days from the new send
		_, _, err = e.m.ResendInvite(s.ctx, i.ID, "staff")
		ok(t, err)
		eq(t, "not at once", must(e.m.SendReminders(s.ctx)), 0)
		e.clock.days(3)
		eq(t, "after three days", must(e.m.SendReminders(s.ctx)), 1)
		// staff emails added later: the waiting application is reminded
		prog := must(e.m.Program(s.ctx))
		prog.NotifyEmails = []string{"owner@pudding.test"}
		must(e.m.SaveProgram(s.ctx, *prog))
		must(e.m.UpdateProfile(s.ctx, a.ID, "Cy", affiliates.Profile{Phone: "1"}))
		eq(t, "application", must(e.m.SendReminders(s.ctx)), 1)
		// a profile change doesn't re-arm it
		must(e.m.UpdateProfile(s.ctx, a.ID, "Cy", affiliates.Profile{Phone: "2"}))
		eq(t, "once", must(e.m.SendReminders(s.ctx)), 0)
	})
}
