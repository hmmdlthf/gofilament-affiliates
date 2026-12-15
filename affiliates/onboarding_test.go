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

var _ = time.Second
