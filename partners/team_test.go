package partners_test

import (
	"context"
	"errors"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partners"
)

func TestTeamMembers(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	r := w.active(partners.Reseller, "Rita", "")

	// nothing decided: everything, as before there were teams
	who, err := m.Member(ctx, r.ID, "u2")
	if err != nil || who != nil || who.Level("customers") != partners.AreaChange {
		t.Fatalf("undecided user: %+v %v", who, err)
	}
	set := func(fn func(x *partners.Member) error) (*partners.Member, error) {
		return m.SaveMember(ctx, r.ID, "u2", "u1", fn)
	}
	who, err = set(func(x *partners.Member) error {
		x.Title, x.Limited = " Sales ", true
		x.Areas["customers"], x.Areas["earnings"], x.Areas["prices"] = partners.AreaChange, partners.AreaSee, partners.AreaNone
		return nil
	})
	w.ok(err)
	if who.Title != "Sales" || !who.Level("customers").Changes() || who.Level("earnings").Changes() || !who.Level("earnings").Sees() ||
		who.Level("prices").Sees() || who.Level("anything").Sees() || len(who.Areas) != 2 || who.UpdatedBy != "u1" {
		t.Fatalf("limited member: %+v", who)
	}
	if _, err := set(func(x *partners.Member) error { x.Areas["customers"] = "boss"; return nil }); !errors.Is(err, partners.ErrInvalid) {
		t.Fatalf("an unknown level: %v", err)
	}
	who, err = set(func(x *partners.Member) error { x.Off = true; return nil })
	w.ok(err)
	if who.Level("customers").Sees() {
		t.Fatal("someone who left still sees customers")
	}
	all, err := m.Members(ctx, r.ID)
	w.ok(err)
	if len(all) != 1 || all["u2"] == nil {
		t.Fatalf("members: %+v", all)
	}
	if _, err := m.SaveMember(ctx, "nobody", "u2", "u1", func(*partners.Member) error { return nil }); !errors.Is(err, partners.ErrNotFound) {
		t.Fatalf("a member of no partner: %v", err)
	}
}

// Only members who may work in customers' shops open one, and a session that
// is open ends when the owner takes that away.
func TestTeamShops(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	r := w.active(partners.Reseller, "Rita", "")
	c, _, err := m.CreateCustomer(ctx, r.ID, partners.NewCustomer{Name: "Corner Shop", Email: "corner@shop.test"})
	w.ok(err)
	grants, _, err := m.AccessGrants(ctx, partners.AccessQuery{PartnerID: r.ID, Status: partners.AccessActive})
	w.ok(err)
	if len(grants) == 0 {
		g, err := m.RequestAccess(ctx, r.ID, c.TenantID, "MANAGER", 7, "", "u1")
		w.ok(err)
		_, err = m.ApproveAccess(ctx, g.ID, c.TenantID, "owner")
		w.ok(err)
		grants = append(grants, g)
	}
	u := partners.Delegate{ID: "u2", Name: "Sam"}
	token, err := m.DelegationToken(ctx, grants[0].ID, u)
	w.ok(err)
	check := func(may bool) {
		t.Helper()
		list, err := m.Delegations(ctx, r.ID, u)
		w.ok(err)
		_, err = m.VerifyDelegation(ctx, token)
		if (len(list) == 1) != may || (err == nil) != may {
			t.Fatalf("may work in shops: want %v, got %d shops and %v", may, len(list), err)
		}
	}
	check(true)
	level := func(l partners.AreaLevel) {
		t.Helper()
		_, err := m.SaveMember(ctx, r.ID, "u2", "u1", func(x *partners.Member) error {
			x.Limited, x.Areas[partners.AreaShops] = true, l
			return nil
		})
		w.ok(err)
	}
	level(partners.AreaNone)
	check(false)
	level(partners.AreaChange)
	check(true)
	_, err = m.SaveMember(ctx, r.ID, "u2", "u1", func(x *partners.Member) error { x.Off = true; return nil })
	w.ok(err)
	check(false)
}
