package affiliates_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

const shopTerms = "{{shop}} affiliate terms for {{name}}: you earn {{commission}}, paid after {{hold_days}} days."

func TestTermsHold(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = shopTerms })
		e.code(t, s.ctx, s.aff, "ANN")
		a := must(e.m.Affiliate(s.ctx, s.aff.ID))
		eq(t, "needs terms", e.m.NeedsTerms(s.ctx, a), true)
		c, err := e.m.RecordSale(s.ctx, sale("bill-1", "c1", "ANN", line("1", 10000)))
		ok(t, err)
		eq(t, "credited", c.Amount, int64(1000))
		e.clock.days(8)
		r, err := e.m.RunDue(s.ctx)
		ok(t, err)
		eq(t, "none released", r.Payable, 0)
		eq(t, "still pending", must(e.m.Commission(s.ctx, c.ID)).Status, affiliates.CommissionPending)
		_, err = e.m.MakePayable(s.ctx, c.ID)
		is(t, err, affiliates.ErrStatus)

		text, v, err := e.m.TermsFor(s.ctx, a)
		ok(t, err)
		eq(t, "version", v, 1)
		eq(t, "rendered", text, "pudding affiliate terms for Ann Lee: you earn 10% on everything, paid after 7 days.")
		acc, err := e.m.AcceptTerms(s.ctx, a.ID, 1, "203.0.113.9", "Firefox")
		ok(t, err)
		sum := sha256.Sum256([]byte(text))
		eq(t, "hash", acc.Hash, hex.EncodeToString(sum[:]))
		eq(t, "ip", acc.IP, "203.0.113.9")
		eq(t, "event", e.saw(affiliates.EventTermsAccepted), 1)
		eq(t, "accepted", e.m.NeedsTerms(s.ctx, must(e.m.Affiliate(s.ctx, a.ID))), false)
		r, err = e.m.RunDue(s.ctx)
		ok(t, err)
		eq(t, "released", r.Payable, 1)
		list, err := e.m.Acceptances(s.ctx, a.ID)
		ok(t, err)
		eq(t, "one acceptance", len(list), 1)
	})
}

func TestTermsVersions(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = shopTerms })
		e.code(t, s.ctx, s.aff, "ANN")
		prog := must(e.m.Program(s.ctx))
		eq(t, "v1", prog.TermsVersion, 1)
		must(e.m.AcceptTerms(s.ctx, s.aff.ID, 1, "", ""))
		// the same text again: no new version
		must(e.m.SaveProgram(s.ctx, *prog))
		eq(t, "still v1", must(e.m.Program(s.ctx)).TermsVersion, 1)
		prog = must(e.m.Program(s.ctx))
		prog.Terms = shopTerms + " Be nice."
		prog = must(e.m.SaveProgram(s.ctx, *prog))
		eq(t, "v2", prog.TermsVersion, 2)
		a := must(e.m.Affiliate(s.ctx, s.aff.ID))
		eq(t, "asked again", e.m.NeedsTerms(s.ctx, a), true)
		_, err := e.m.AcceptTerms(s.ctx, a.ID, 1, "", "")
		is(t, err, affiliates.ErrStatus)
		// earnings keep flowing on v1
		c, err := e.m.RecordSale(s.ctx, sale("bill-1", "c1", "ANN", line("1", 10000)))
		ok(t, err)
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		eq(t, "payable", must(e.m.Commission(s.ctx, c.ID)).Status, affiliates.CommissionPayable)
		text, _, _ := e.m.TermsFor(s.ctx, a)
		if !strings.HasSuffix(text, "Be nice.") {
			t.Fatalf("text %q", text)
		}
	})
}

func TestNoTerms(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		eq(t, "no terms", e.m.NeedsTerms(s.ctx, s.aff), false)
		c, err := e.m.RecordSale(s.ctx, sale("bill-1", "c1", "ANN", line("1", 10000)))
		ok(t, err)
		e.clock.days(8)
		must(e.m.RunDue(s.ctx))
		eq(t, "payable", must(e.m.Commission(s.ctx, c.ID)).Status, affiliates.CommissionPayable)
		_, err = e.m.AcceptTerms(s.ctx, s.aff.ID, 1, "", "")
		is(t, err, affiliates.ErrDisabled)
	})
}
