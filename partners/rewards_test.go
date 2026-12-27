package partners_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partners"
)

func TestRewards(t *testing.T) {
	w, d, a, b, _, _ := distributorWorld(t)
	ctx, m := context.Background(), w.m
	var got []string
	for _, name := range []string{partners.EventRewardOffered, partners.EventRewardReached, partners.EventRewardGiven} {
		w.b.ev.Listen(name, func(p any) error {
			e := p.(partners.Event)
			got = append(got, strings.TrimPrefix(name, "partners.reward.")+" "+e.Partner.Name)
			return nil
		})
	}
	shop := func(p *partners.Partner, name string) {
		t.Helper()
		c, _, err := m.CreateCustomer(ctx, p.ID, partners.NewCustomer{Name: name, Email: name + "@shop.test"})
		w.ok(err)
		_, err = m.Order(ctx, p.ID, c.TenantID, partners.OrderRequest{PriceID: "pro_usd"})
		w.ok(err)
	}
	today := w.b.now().UTC().Format("2006-01-02")
	good := partners.Reward{Title: "January race", Gives: "A tablet", Customers: 2, Until: today}
	for _, bad := range []func(r *partners.Reward){
		func(r *partners.Reward) { r.Title = "" }, func(r *partners.Reward) { r.Gives = " " }, func(r *partners.Reward) { r.Customers = 0 },
		func(r *partners.Reward) { r.Until = "2020-01-01" }, func(r *partners.Reward) { r.From = "2999-01-01" }, func(r *partners.Reward) { r.Sales = 5 },
		func(r *partners.Reward) { r.To = []string{"nobody"} }} {
		r := good
		bad(&r)
		if _, err := m.OfferReward(ctx, d.ID, r, "d"); !errors.Is(err, partners.ErrInvalid) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	if _, err := m.OfferReward(ctx, a.ID, good, "a"); !errors.Is(err, partners.ErrInvalid) {
		t.Error("a reseller offers rewards", err)
	}
	race, err := m.OfferReward(ctx, d.ID, good, "d")
	w.ok(err)
	buys, err := m.OfferReward(ctx, d.ID, partners.Reward{Title: "Sell more", Gives: "USD 50", Sales: 10000, Currency: "usd", Until: today, To: []string{b.ID}}, "d")
	w.ok(err)

	shop(a, "one")
	if n, err := m.CountRewards(ctx); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if err := m.GiveReward(ctx, d.ID, race.ID, a.ID, partners.RewardGiven{}); !errors.Is(err, partners.ErrInvalid) {
		t.Error("given before it was reached", err)
	}
	shop(a, "two")
	shop(b, "three") // 8000 bought
	list, far, err := m.RewardsFor(ctx, b.ID)
	w.ok(err)
	if len(list) != 2 || far[0].Sales != 8000 && far[1].Sales != 8000 {
		t.Fatalf("%+v %+v", list, far)
	}
	if list, _, _ := m.RewardsFor(ctx, a.ID); len(list) != 1 || list[0].ID != race.ID {
		t.Fatalf("a sees %+v", list)
	}
	for range 2 {
		if _, err := m.CountRewards(ctx); err != nil {
			t.Fatal(err)
		}
	}
	w.ok(m.GiveReward(ctx, d.ID, race.ID, a.ID, partners.RewardGiven{Note: "By hand"}))
	if err := m.GiveReward(ctx, d.ID, race.ID, a.ID, partners.RewardGiven{}); !errors.Is(err, partners.ErrInvalid) {
		t.Error("given twice", err)
	}
	if s := strings.Join(got, ", "); s != "offered Dist, offered Dist, reached Ann, given Ann" {
		t.Error(s)
	}
	w.ok(m.StopReward(ctx, d.ID, buys.ID))
	shop(b, "four")
	if n, _ := m.CountRewards(ctx); n != 1 { // the race, by Ben too
		t.Error("counted", n)
	}
	if r, err := m.Reward(ctx, d.ID, buys.ID); err != nil || len(r.Reached) != 0 {
		t.Errorf("a stopped reward was reached: %+v %v", r, err)
	}
	if list, _, _ := m.RewardsFor(ctx, b.ID); len(list) != 1 {
		t.Error("a stopped reward is still offered")
	}
	if _, err := m.Reward(ctx, a.ID, race.ID); !errors.Is(err, partners.ErrNotFound) {
		t.Error("anyone reads it", err)
	}
}

func TestRegisteredLeads(t *testing.T) {
	w, d, a, b, _, _ := distributorWorld(t)
	ctx, m := context.Background(), w.m
	released := 0
	w.b.ev.Listen(partners.EventLeadReleased, func(any) error { released++; return nil })
	w.ok(m.SetAreas(ctx, d.ID, b.ID, []string{" Kandy", "kandy", "Nuwara  Eliya"}, "d"))
	if err := m.SetAreas(ctx, a.ID, b.ID, []string{"Galle"}, "a"); !errors.Is(err, partners.ErrNotFound) {
		t.Error("anyone sets areas", err)
	}
	lead := partners.LeadClaim{LeadID: "l1", Name: "Kade Mart", Place: "12 Hill Street, Kandy", Phone: "077 123 4567", Email: "Owner@kade.test"}
	c, err := m.ClaimLead(ctx, a.ID, lead)
	w.ok(err)
	if c.Until != w.b.now().UTC().AddDate(0, 0, partners.ClaimDays).Format("2006-01-02") || c.OtherArea != "Ben" {
		t.Fatalf("%+v", c)
	}
	if again, err := m.ClaimLead(ctx, a.ID, lead); err != nil || again.ID != c.ID {
		t.Error("registered twice", again, err)
	}
	for _, bad := range []partners.LeadClaim{{Name: "X"}, {Name: "X", Phone: "123"}, {Phone: "0771234999"}} {
		if _, err := m.ClaimLead(ctx, a.ID, bad); !errors.Is(err, partners.ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	// nobody else gets it, in any way
	if _, err := m.ClaimLead(ctx, b.ID, partners.LeadClaim{Name: "Kade", Phone: "+94771234567"}); !errors.Is(err, partners.ErrDuplicate) || strings.Contains(err.Error(), "Ann") {
		t.Error("the other reseller registers it too:", err)
	}
	if _, _, err := m.CreateCustomer(ctx, b.ID, partners.NewCustomer{Name: "Kade", Email: "owner@kade.test"}); !errors.Is(err, partners.ErrDuplicate) {
		t.Error("the other reseller creates it:", err)
	}
	if _, err := m.InviteCustomer(ctx, b.ID, partners.CustomerInviteRequest{Email: "owner@kade.test"}); !errors.Is(err, partners.ErrDuplicate) {
		t.Error("the other reseller invites it:", err)
	}
	if err := m.EndClaim(ctx, b.ID, c.ID, ""); !errors.Is(err, partners.ErrNotFound) {
		t.Error("the other reseller lets it go:", err)
	}
	w.ok(m.ExtendClaim(ctx, d.ID, c.ID, w.b.now().AddDate(0, 3, 0).Format("2006-01-02")))
	w.ok(m.EndClaim(ctx, d.ID, c.ID, "No visit in weeks"))
	if released != 1 {
		t.Error("the reseller wasn't told")
	}
	c, err = m.ClaimLead(ctx, b.ID, lead)
	w.ok(err)
	if c.OtherArea != "" {
		t.Error("Kandy is Ben's own area")
	}
	w.ok(m.WonClaims(ctx, b.ID, "l1", "", ""))
	if list, _ := m.ClaimsOf(ctx, b.ID); len(list) != 1 || !list[0].Won {
		t.Errorf("%+v", list)
	}

	// the distributor's own rules
	w.ok(m.SaveClaimRules(ctx, d.ID, partners.ClaimRules{Days: 10, Most: 1}))
	w.ok(m.SaveClaimRules(ctx, d.ID, partners.ClaimRules{Days: 5, Most: 1}))
	_, err = m.ClaimLead(ctx, a.ID, partners.LeadClaim{Name: "One", Phone: "0711111111"})
	w.ok(err)
	if _, err := m.ClaimLead(ctx, a.ID, partners.LeadClaim{Name: "Two", Phone: "0722222222"}); !errors.Is(err, partners.ErrInvalid) {
		t.Error("more than allowed", err)
	}
	w.ok(m.SaveClaimRules(ctx, d.ID, partners.ClaimRules{Off: true, Days: 5, Most: 1}))
	if _, _, err := m.CreateCustomer(ctx, b.ID, partners.NewCustomer{Name: "One", Email: "one@one.test"}); err != nil {
		t.Error(err)
	}
	if _, err := m.ClaimLead(ctx, a.ID, partners.LeadClaim{Name: "Two", Phone: "0722222222"}); !errors.Is(err, partners.ErrDisabled) {
		t.Error("registered though it is off", err)
	}
}
