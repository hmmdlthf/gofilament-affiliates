package partnerpanels_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/costs"
	"github.com/hmmdlthf/golaravel/pkg/books"
	spending "github.com/hmmdlthf/golaravel/pkg/costs"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
)

func (a *teamApp) costsConfig() *costs.Config {
	a.t.Helper()
	engine, err := spending.New(spending.Options{Store: &spending.MemoryStore{}, Books: books.New(books.Options{Ledger: ledger.New(ledger.Options{Tenancy: true}),
		Defaults: func(context.Context, string) books.Settings { return books.Settings{Base: "LKR"} }}),
		Currency: func(context.Context, string) (string, error) { return "LKR", nil }})
	if err != nil {
		a.t.Fatal(err)
	}
	return &costs.Config{Costs: engine}
}

// An employee hands in what they paid whatever areas they have, and only who
// works with the area sees the partner's costs.
func TestCostsOfPartners(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		engine := a.opts.Costs.Costs
		const all, mine = "resources/" + costs.SlugCosts, "resources/" + costs.SlugClaims
		limit := func(l partners.AreaLevel) {
			t.Helper()
			if _, err := a.m.SaveMember(ctx, a.p.ID, "2", "1", func(x *partners.Member) error {
				x.Limited, x.Areas[partnerpanels.AreaCosts] = true, l
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		limit(partners.AreaNone)
		if code, _ := a.do("2", "GET", all, nil); code < 400 {
			t.Errorf("%s: Ed sees the costs", kind)
		}
		cats, err := engine.Categories(ctx, "org")
		if err != nil {
			t.Fatal(err)
		}
		cost := map[string]any{"supplier": "Bus to Galle", "amount": 500, "for": cats[0].Code, "date": engine.Today()}
		var made struct{ ID string }
		if out := a.want(201, "2", "POST", mine, cost); json.Unmarshal([]byte(out), &made) != nil || made.ID == "" {
			t.Fatal(out)
		}
		a.want(403, "1", "GET", mine, nil) // the owner has no need of it
		list := a.want(200, "1", "GET", all, nil)
		if !strings.Contains(list, "Bus to Galle") || !strings.Contains(list, "Ed") {
			t.Errorf("%s: the owner sees %s", kind, list)
		}
		a.want(200, "1", "POST", all+"/"+made.ID+"/actions/approve", map[string]any{})
		c, err := engine.Cost(ctx, "org", made.ID)
		if err != nil {
			t.Fatal(err)
		}
		if c.ClaimBy == nil || c.ClaimBy.Name != "Ed" || c.DecidedBy != "Olive" || engine.Status(c) == spending.Waiting {
			t.Errorf("%s: the claim is %+v", kind, c)
		}
		limit(partners.AreaSee)
		a.want(200, "2", "GET", all, nil)
		a.want(403, "2", "POST", all, cost)
	}
}

// A partner's repeating cost is written once on its day.
func TestRunCosts(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Reseller)
	engine := a.opts.Costs.Costs
	if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.UpdatePartner(ctx, a.p.ID, "", func(p *partners.Partner) error { p.TenantID = "org"; return nil }); err != nil {
		t.Fatal(err)
	}
	cats, err := engine.Categories(ctx, "org")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SaveRepeat(ctx, "org", spending.Repeat{Supplier: "Office rent", Amount: 30000_00, For: cats[0].Code, Months: 1, Next: engine.Today()}); err != nil {
		t.Fatal(err)
	}
	made := 0
	for range 2 {
		if err := partnerpanels.RunCosts(ctx, a.m, engine, func(p *partners.Partner, bills []*spending.Cost) {
			if p.ID != a.p.ID || len(bills) != 1 || bills[0].Supplier != "Office rent" {
				t.Errorf("%s got %+v", p.Name, bills)
			}
			made++
		}); err != nil {
			t.Fatal(err)
		}
	}
	if made != 1 {
		t.Errorf("written %d times", made)
	}
}
