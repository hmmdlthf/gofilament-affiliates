package partnerpanels_test

import (
	"context"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
)

func TestRewardsAndClaimsOfDistributor(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Distributor)
	a.ready()
	a.live(a.p.ID, "org", "")
	ann, ben := a.joins(partners.Reseller, "Ann", a.p.ID), a.joins(partners.Reseller, "Ben", a.p.ID)
	const rewards, claims, results = "resources/" + partnerpanels.ResellerRewardsSlug, "resources/" + partnerpanels.LeadClaimsSlug, "resources/" + partnerpanels.ResellerResultsSlug

	until := a.m.Now().AddDate(0, 1, 0).Format("2006-01-02")
	good := func() map[string]any {
		return map[string]any{"title": "Race", "gives": "A tablet", "until": until, "target_customers": "1", "to": []string{}}
	}
	for field, value := range map[string]string{"title": "", "gives": "", "until": "2020-01-01", "target_customers": "0"} {
		data := good()
		data[field] = value
		code, out := a.do("1", "POST", rewards, data)
		if code != 422 {
			t.Fatal(field, code, out)
		}
		a.has(out, `"`+field+`"`)
	}
	if code, out := a.do("1", "POST", rewards, good()); code != 201 {
		t.Fatal(code, out)
	}
	list, err := a.m.Rewards(ctx, a.p.ID)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	one := rewards + "/" + list[0].ID
	a.has(a.want(200, "1", "GET", rewards, nil), "A tablet", "1 new customer", "Nobody yet", "Running")
	a.has(a.want(200, "1", "GET", one, nil), "Ann", "Ben", "0 of 1 customer", "On the way")
	if code, out := a.do("1", "POST", one+"/actions/given", map[string]any{}); code < 400 {
		t.Fatal("given though nobody reached it", out)
	}
	if _, err := a.m.AttributeManual(ctx, "Kade", ann.ID, "staff"); err != nil {
		t.Fatal(err)
	}
	if n, err := a.m.CountRewards(ctx); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	a.has(a.want(200, "1", "GET", rewards, nil), "1 reseller, 1 to give")
	a.want(422, "1", "POST", one+"/actions/given", map[string]any{"to": []string{ben.ID}})
	a.want(200, "1", "POST", one+"/actions/given", map[string]any{"note": "Serial 12"})
	page := a.want(200, "1", "GET", one, nil)
	a.has(page, "Serial 12", "Given")
	a.hasNot(page, "Kade")
	a.want(200, "1", "POST", one+"/actions/stop", map[string]any{})
	a.has(a.want(200, "1", "GET", rewards, nil), "Stopped")

	// areas
	a.want(200, "1", "PUT", results+"/"+ben.ID, map[string]any{"areas": "Kandy,  Matale, kandy"})
	a.has(a.want(200, "1", "GET", results+"/"+ben.ID, nil), `"areas":"Kandy, Matale"`)

	// registered leads
	c, err := a.m.ClaimLead(ctx, ann.ID, partners.LeadClaim{LeadID: "l", Name: "Green Pharmacy", Place: "Kandy", Phone: "0771234567", Email: "green@shop.test"})
	if err != nil {
		t.Fatal(err)
	}
	out := a.want(200, "1", "GET", claims, nil)
	a.has(out, "Green Pharmacy", "Ann", "In the area of Ben", "Protected")
	a.hasNot(out+a.want(200, "1", "GET", claims+"/"+c.ID, nil), "0771234567", "green@shop.test")
	a.want(200, "1", "PUT", "resources/my-team/2", everything("own"))
	a.hasNot(a.want(200, "2", "GET", claims, nil), "Green Pharmacy")
	if code, _ := a.do("2", "POST", claims+"/"+c.ID+"/actions/release", map[string]any{}); code < 400 {
		t.Fatal("let go by who may not see it")
	}
	a.want(403, "2", "GET", rewards, nil)
	a.want(422, "1", "POST", claims+"/"+c.ID+"/actions/longer", map[string]any{"until": "2020-01-01"})
	a.want(200, "1", "POST", claims+"/"+c.ID+"/actions/longer", map[string]any{"until": until})
	a.has(a.want(200, "1", "GET", claims, nil), until)
	a.want(200, "1", "POST", claims+"/"+c.ID+"/actions/release", map[string]any{"reason": "No visit"})
	a.has(a.want(200, "1", "GET", claims+"?filter_show=ended", nil), "No visit", "Let go")
	won, err := a.m.ClaimLead(ctx, ann.ID, partners.LeadClaim{LeadID: "w", Name: "Won Mart", Phone: "0777654321"})
	if err == nil {
		err = a.m.WonClaims(ctx, ann.ID, won.LeadID, "", "")
	}
	if err != nil {
		t.Fatal(err)
	}
	out = a.want(200, "1", "GET", claims, nil)
	a.has(out, "Won Mart", `"state":"Ended"`)
	a.hasNot(out, "customer")
	a.want(422, "1", "POST", claims+"/actions/rules", map[string]any{"on": true, "days": "0", "most": "5"})
	a.want(200, "1", "POST", claims+"/actions/rules", map[string]any{"on": false, "days": "30", "most": "5"})
	if r, _ := a.m.ClaimRules(ctx, a.p.ID); !r.Off || r.Days != 30 || r.Most != 5 {
		t.Fatalf("%+v", r)
	}
}

func TestRewardsAndClaimsOfReseller(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Reseller)
	a.ready()
	a.live(a.p.ID, "org", "")
	const rewards, claims, leads = "resources/" + partnerpanels.MyRewardsSlug, "resources/" + partnerpanels.RegisteredLeadsSlug, "resources/leads"
	a.want(403, "1", "GET", rewards, nil) // it has no distributor
	a.want(403, "1", "GET", claims, nil)
	l, err := a.leads.Add(ctx, "org", talks.Lead{Name: "Green Pharmacy", Place: "Galle", Phone: "0771234567"}, "Boss")
	if err != nil {
		t.Fatal(err)
	}
	register := leads + "/" + l.ID + "/actions/register"
	if code, _ := a.do("1", "POST", register, map[string]any{}); code < 400 {
		t.Fatal("registered without a distributor")
	}
	d := a.joins(partners.Distributor, "Dora", "")
	if _, err := a.m.UpdatePartner(ctx, a.p.ID, "staff", func(p *partners.Partner) error { p.ParentID = d.ID; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.OfferReward(ctx, d.ID, partners.Reward{Title: "Race", Gives: "A tablet", Customers: 4, Until: a.m.Now().Format("2006-01-02")}, "d"); err != nil {
		t.Fatal(err)
	}
	a.has(a.want(200, "1", "GET", rewards, nil), "A tablet", "0 of 4 customers", "On the way")
	a.has(a.want(200, "1", "GET", "widgets", nil), "A tablet", "0 of 4 customers")
	a.want(403, "1", "POST", rewards, map[string]any{"title": "x"})

	a.want(200, "1", "POST", register, map[string]any{})
	if code, _ := a.do("1", "POST", register, map[string]any{}); code < 400 {
		t.Fatal("registered twice")
	}
	a.has(a.want(200, "1", "GET", claims, nil), "Green Pharmacy", "0771234567", "Protected")
	// Ed sees only what Ed registered
	a.want(200, "1", "PUT", "resources/my-team/2", everything("own"))
	a.hasNot(a.want(200, "2", "GET", claims, nil), "Green Pharmacy")
	id := func() string {
		list, err := a.m.ClaimsOf(ctx, a.p.ID)
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0].ID
	}()
	if code, _ := a.do("2", "POST", claims+"/"+id+"/actions/release", map[string]any{}); code < 400 {
		t.Fatal("Ed let someone else's go")
	}
	a.want(200, "1", "POST", claims+"/"+id+"/actions/release", map[string]any{})

	// another reseller was first
	bob := a.joins(partners.Reseller, "Bob", d.ID)
	if _, err := a.m.ClaimLead(ctx, bob.ID, partners.LeadClaim{Name: "Green", Phone: "+94771234567"}); err != nil {
		t.Fatal(err)
	}
	out := a.want(409, "1", "POST", register, map[string]any{})
	a.has(out, "Another reseller registered this business first")
	a.hasNot(out, "Bob")
}
