package affiliates_test

import (
	"context"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/golaravel/pkg/ledger"
	"github.com/golaravel/golaravel/pkg/privacy"
)

func TestScopeFailsClosed(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		bg := context.Background()
		_, err := e.m.Program(bg)
		is(t, err, privacy.ErrTenantMissing)
		_, err = e.m.SaveProgram(bg, affiliates.Program{Currency: "USD"})
		is(t, err, privacy.ErrTenantMissing)
		_, _, err = e.m.Affiliates(bg, affiliates.AffiliateQuery{})
		is(t, err, privacy.ErrTenantMissing)
		_, err = e.m.RecordSale(bg, sale("x", "c", "", line("1", 100)))
		is(t, err, privacy.ErrTenantMissing)
		_, _, err = e.m.Invite(bg, affiliates.InviteRequest{Email: "a@b.test"})
		is(t, err, privacy.ErrTenantMissing)
		_, err = e.m.RunDue(bg)
		is(t, err, privacy.ErrTenantMissing)
		_, err = e.m.CheckCredentials(bg, "a@b.test", "whatever1")
		is(t, err, privacy.ErrTenantMissing)

		// a bypass reads everything but writes nothing
		e.shop(t, "pudding", nil)
		byp := privacy.WithBypassTenancy(bg)
		_, n, err := e.m.Affiliates(byp, affiliates.AffiliateQuery{})
		ok(t, err)
		eq(t, "affiliates under bypass", n, 1)
		_, err = e.m.RecordSale(byp, sale("x", "c", "", line("1", 100)))
		is(t, err, privacy.ErrTenantMissing)
		_, err = e.m.SaveProgram(byp, affiliates.Program{Currency: "USD"})
		is(t, err, privacy.ErrTenantMissing)

		// privacy.WithTenantID scopes like ForTenant; ForTenant wins over a bypass
		_, n, err = e.m.Affiliates(privacy.WithTenantID(bg, "pudding"), affiliates.AffiliateQuery{})
		ok(t, err)
		eq(t, "affiliates in tenant", n, 1)
		_, n, err = e.m.Affiliates(affiliates.ForTenant(byp, "nobody"), affiliates.AffiliateQuery{})
		ok(t, err)
		eq(t, "affiliates in another tenant", n, 0)
	})
}

func TestTenantsAreIsolated(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		a := e.shop(t, "pudding", nil)
		b := e.shop(t, "cakes", nil)
		bg := context.Background()

		// ids of another tenant are not found, whatever the record
		_, err := e.m.Affiliate(b.ctx, a.aff.ID)
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.Plan(b.ctx, a.plan.ID)
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.Balances(b.ctx, a.aff.ID)
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.Suspend(b.ctx, a.aff.ID, "x", "")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.CreateCode(b.ctx, a.aff.ID, "STEAL", "")
		is(t, err, affiliates.ErrNotFound)
		list, n, err := e.m.Affiliates(b.ctx, affiliates.AffiliateQuery{})
		ok(t, err)
		eq(t, "cakes affiliates", n, 1)
		eq(t, "cakes affiliate", list[0].ID, b.aff.ID)

		// the same code in two tenants belongs to each; a code of another
		// tenant credits nobody
		ca := e.code(t, a.ctx, a.aff, "SWEET10")
		cb := e.code(t, b.ctx, b.aff, "SWEET10")
		if ca.ID == cb.ID {
			t.Fatal("same code row in two tenants")
		}
		_, err = e.m.CreateCode(a.ctx, a.aff.ID, "sweet10", "")
		is(t, err, affiliates.ErrDuplicate)
		c, err := e.m.RecordSale(b.ctx, sale("b1", "cust", "SWEET10", line("1", 10000)))
		ok(t, err)
		eq(t, "cakes sale credited to cakes", c.AffiliateID, b.aff.ID)
		_, err = e.m.RecordSale(a.ctx, sale("b1", "cust", "NOPE", line("1", 10000)))
		ok(t, err) // the same sale ref in another tenant is another sale
		_, err = e.m.CommissionOfSale(a.ctx, "b1")
		is(t, err, affiliates.ErrNotFound)
		if _, err := e.m.Commission(a.ctx, c.ID); err == nil {
			t.Fatal("pudding read a cakes commission")
		}
		_, n, err = e.m.Commissions(a.ctx, affiliates.CommissionQuery{})
		ok(t, err)
		eq(t, "pudding commissions", n, 0)
		_, n, err = e.m.Commissions(privacy.WithBypassTenancy(bg), affiliates.CommissionQuery{})
		ok(t, err)
		eq(t, "all commissions", n, 1)

		// customers and links are per tenant
		_, err = e.m.CustomerLink(a.ctx, "cust")
		is(t, err, affiliates.ErrNotFound)
		l, err := e.m.CustomerLink(b.ctx, "cust")
		ok(t, err)
		eq(t, "link affiliate", l.AffiliateID, b.aff.ID)

		// credentials are per tenant
		_, err = e.m.CheckCredentials(a.ctx, "ann@cakes.test", "correct horse")
		is(t, err, affiliates.ErrCredentials)
		_, err = e.m.CheckCredentials(b.ctx, "ann@cakes.test", "correct horse")
		ok(t, err)

		// the money is in each tenant's own books
		_, err = e.led.AccountByCode(ledger.ForTenant(bg, "pudding"), affiliates.HoldAccount(b.aff.ID))
		is(t, err, ledger.ErrNotFound)
		acc, err := e.led.AccountByCode(ledger.ForTenant(bg, "cakes"), affiliates.HoldAccount(b.aff.ID))
		ok(t, err)
		if acc.TenantID != "cakes" {
			t.Fatalf("account tenant %q", acc.TenantID)
		}

		// RunDue under a bypass works every tenant, each in its own books
		_, err = e.m.RecordSale(a.ctx, sale("a1", "x", "", line("1", 10000)))
		ok(t, err)
		_, err = e.m.RecordSale(a.ctx, sale("a2", "y", "SWEET10", line("1", 20000)))
		ok(t, err)
		e.clock.days(8)
		r, err := e.m.RunDue(privacy.WithBypassTenancy(bg))
		ok(t, err)
		eq(t, "due everywhere", r.Payable, 2)
		eq(t, "cakes payable", e.balance(t, b.ctx, b.aff).Payable, int64(1000))
		eq(t, "pudding payable", e.balance(t, a.ctx, a.aff).Payable, int64(2000))
	})
}

func TestPlatformProgramIsSeparate(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		ctx := affiliates.ForPlatform(context.Background())
		_, err := e.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinOpen, HoldDays: 1})
		ok(t, err)
		_, err = e.m.SavePlan(ctx, affiliates.Plan{Name: "P", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 2000}}})
		ok(t, err)
		a, err := e.m.Apply(ctx, affiliates.ApplyRequest{Name: "Plat", Email: "p@x.test"})
		ok(t, err)
		eq(t, "tenant", a.TenantID, "")
		e.shop(t, "pudding", nil)
		_, n, _ := e.m.Affiliates(ctx, affiliates.AffiliateQuery{})
		eq(t, "platform affiliates", n, 1)
		_, n, _ = e.m.Affiliates(tenant("pudding"), affiliates.AffiliateQuery{})
		eq(t, "tenant affiliates", n, 1)
	})
}
