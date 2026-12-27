package partners_test

import (
	"context"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partners"
)

// ownOnly makes a user of the partner see only their own customers.
func (w *world) ownOnly(p *partners.Partner, user string) {
	_, err := w.m.SaveMember(context.Background(), p.ID, user, "u1", func(x *partners.Member) error {
		x.Limited, x.OwnOnly = true, true
		x.Areas["customers"], x.Areas[partners.AreaShops] = partners.AreaChange, partners.AreaChange
		return nil
	})
	w.ok(err)
}

func TestCareOfCustomers(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	r := w.active(partners.Reseller, "Rita", "")
	ed, sam := partners.Carer{UserID: "ed", Name: "Ed"}, partners.Carer{UserID: "sam", Name: "Sam"}
	shop := func(name string, by partners.Carer) *partners.Attribution {
		t.Helper()
		_, a, err := m.CreateCustomer(ctx, r.ID, partners.NewCustomer{Name: name, Email: name + "@shop.test", By: by})
		w.ok(err)
		return a
	}
	one, two, three := shop("one", ed), shop("two", sam), shop("three", partners.Carer{})
	care := func(user string) *partners.Care {
		t.Helper()
		c, err := m.CareOf(ctx, r.ID, user)
		w.ok(err)
		return c
	}
	if c := care("ed"); !c.All() || !c.Has(two.ID) {
		t.Fatal("someone nobody limited sees everyone")
	}
	w.ownOnly(r, "ed")
	c := care("ed")
	if c.All() || !c.Has(one.ID) || !c.Has(one.TenantID) || c.Has(two.ID, two.TenantID) || c.Has(three.ID) || c.Has("") {
		t.Fatalf("Ed's customers: %+v", c)
	}
	if c := care("sam"); !c.All() {
		t.Fatal("Sam was limited too")
	}

	// put in charge, taken away, and not taken over by whoever adds something
	w.ok(m.PutInCharge(ctx, r.ID, three.ID, ed))
	w.ok(m.PutInCharge(ctx, r.ID, one.ID, partners.Carer{}))
	w.ok(m.PutFirstInCharge(ctx, r.ID, two.ID, ed))
	if c := care("ed"); c.Has(one.ID) || c.Has(two.ID) || !c.Has(three.ID) {
		t.Fatalf("after the change: %+v", c)
	}

	// a customer's panel opens only for who is in charge, at once
	for _, a := range []*partners.Attribution{two, three} {
		if l, _, err := m.AccessGrants(ctx, partners.AccessQuery{PartnerID: r.ID, TenantID: a.TenantID, Status: partners.AccessActive}); err != nil || len(l) == 0 {
			g, err := m.RequestAccess(ctx, r.ID, a.TenantID, "MANAGER", 7, "", "u1")
			w.ok(err)
			_, err = m.ApproveAccess(ctx, g.ID, a.TenantID, "owner")
			w.ok(err)
		}
	}
	u := partners.Delegate{ID: "ed", Name: "Ed"}
	list, err := m.Delegations(ctx, r.ID, u)
	w.ok(err)
	if len(list) != 1 || list[0].TenantID != three.TenantID {
		t.Fatalf("Ed's shops: %+v", list)
	}
	token, err := m.DelegationToken(ctx, list[0].GrantID, u)
	w.ok(err)
	_, err = m.VerifyDelegation(ctx, token)
	w.ok(err)

	// all of it to someone else
	n, err := m.HandOver(ctx, r.ID, "ed", sam)
	w.ok(err)
	if n != 1 || care("ed").Has(three.ID) {
		t.Fatalf("handed over %d", n)
	}
	if _, err := m.VerifyDelegation(ctx, token); err == nil {
		t.Fatal("the shop is still open for who handed it over")
	}
	in, err := m.InCharge(ctx, r.ID)
	w.ok(err)
	if len(in) != 2 || in[three.ID] != sam || in[two.ID] != sam {
		t.Fatalf("in charge: %+v", in)
	}

	// a name typed before customers were tied to users
	w.ok(m.PutInCharge(ctx, r.ID, one.ID, partners.Carer{Name: "ed"}))
	if care("ed").Has(one.ID) {
		t.Fatal("a name alone opened a customer")
	}
	if n, err := m.Claim(ctx, r.ID, ed); err != nil || n != 1 || !care("ed").Has(one.ID) {
		t.Fatal("claimed", n, err)
	}

	// another partner's customers stay out of reach
	r2 := w.active(partners.Reseller, "Rob", "")
	if err := m.PutInCharge(ctx, r2.ID, one.ID, ed); err == nil {
		t.Fatal("another partner put someone in charge")
	}
}

func TestCareOfResellers(t *testing.T) {
	w, _, _ := journeyWorld(t)
	ctx, m := context.Background(), w.m
	d := w.active(partners.Distributor, "Dist", partners.PartnerBills)
	w.ownOnly(d, "ed")
	ed := partners.Carer{UserID: "ed", Name: "Ed"}
	inv, _, err := m.InviteReseller(ctx, d.ID, "new@reseller.test", "New")
	w.ok(err)
	w.ok(m.PutFirstInCharge(ctx, d.ID, inv.ID, ed))
	care := func() *partners.Care {
		t.Helper()
		c, err := m.CareOf(ctx, d.ID, "ed")
		w.ok(err)
		return c
	}
	if !care().Has(inv.ID) {
		t.Fatal("not in charge of who they invited")
	}
	p, err := m.Apply(ctx, partners.Application{Kind: partners.Reseller, Name: "New", Email: "new@reseller.test", Country: "gb", TaxID: "GB2", Invite: inv.ID})
	w.ok(err)
	if !care().Has(p.ID) {
		t.Fatal("lost the reseller when it applied")
	}
	w.ok(m.PutInCharge(ctx, d.ID, p.ID, partners.Carer{UserID: "sam", Name: "Sam"}))
	if care().Has(p.ID, inv.ID) {
		t.Fatal("still theirs through the invitation")
	}
}
