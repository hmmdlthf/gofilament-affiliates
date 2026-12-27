package partnerpanels_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/sales"
	"github.com/hmmdlthf/golaravel/pkg/brandkit"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	papers "github.com/hmmdlthf/golaravel/pkg/sales"
)

func (a *teamApp) salesConfig() *sales.Config {
	a.t.Helper()
	engine, err := papers.New(papers.Options{Store: &papers.MemoryStore{}, Invoices: invoice.New(invoice.Options{Store: invoice.NewMemoryStore(), Tenancy: true, Now: a.m.Now}),
		Business: func(context.Context, string) (brandkit.Business, error) { return brandkit.Business{Name: "Rita"}, nil },
		Currency: func(context.Context, string) (string, error) { return "LKR", nil }, Now: a.m.Now})
	if err != nil {
		a.t.Fatal(err)
	}
	site, err := papers.NewSite(papers.SiteOptions{Sales: engine, Key: []byte("k"), Path: "/papers"})
	if err != nil {
		a.t.Fatal(err)
	}
	return &sales.Config{Sales: engine, Site: site, Key: []byte("k"), WhatsAppURL: "/wa",
		Offers: func(*filament.Context) ([]string, error) { return nil, nil }, // this test's billing has no plans
		Base:   func(_ context.Context, org string) (string, error) { return "https://" + org + ".app.test", nil }}
}

// A quote for a lead is written on the lead, and only who works with the
// area sees the papers.
func TestSalesOfPartners(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		lead, err := a.leads.Add(ctx, "org", talks.Lead{Name: "Lanka Hardware", Phone: "0771234567"}, "Olive")
		if err != nil {
			t.Fatal(err)
		}
		const quotes = "resources/" + sales.SlugQuotes
		form := a.want(200, "1", "GET", quotes+"/form", nil)
		if !strings.Contains(form, "Lanka Hardware (Lead)") {
			t.Fatalf("%s: the lead can't be chosen: %s", kind, form)
		}
		who, _ := json.Marshal(papers.Customer{ID: "lead:" + lead.ID, Name: "Lanka Hardware", Phone: "0771234567"})
		var made struct{ ID string }
		out := a.want(201, "1", "POST", quotes, map[string]any{"customer": string(who), "lines": []any{map[string]any{"name": "Setup", "price": 15000}}})
		if err := json.Unmarshal([]byte(out), &made); err != nil || made.ID == "" {
			t.Fatalf("%v in %s", err, out)
		}
		engine := a.opts.Sales.Sales
		q, err := engine.QuoteSent(ctx, "org", made.ID)
		if err != nil {
			t.Fatal(err)
		}
		if q.By != "Olive" {
			t.Errorf("written by %q", q.By)
		}
		partnerpanels.QuoteOnLead(ctx, a.leads, "org", q)
		partnerpanels.QuoteOnLead(ctx, a.leads, "org", q) // sent again
		a.want(200, "1", "POST", quotes+"/"+q.ID+"/actions/no", map[string]any{"reason": "Too expensive"})
		if lead, err = a.leads.Lead(ctx, "org", lead.ID); err != nil {
			t.Fatal(err)
		}
		if lead.Stage != talks.StageOffer || lead.Offer != "Quote Q-00001, LKR 15,000.00" || len(lead.Log) != 4 {
			t.Errorf("%s: the lead is %+v", kind, lead)
		}

		limit := func(l partners.AreaLevel) {
			t.Helper()
			if _, err := a.m.SaveMember(ctx, a.p.ID, "2", "1", func(x *partners.Member) error {
				x.Limited, x.Areas[partnerpanels.AreaSales] = true, l
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		limit(partners.AreaSee)
		a.want(200, "2", "GET", quotes, nil)
		a.want(403, "2", "POST", quotes, map[string]any{"name": "X"})
		limit(partners.AreaNone)
		if code, _ := a.do("2", "GET", quotes, nil); code < 400 {
			t.Errorf("%s: Ed sees the quotes", kind)
		}
	}
}

// A distributor chooses its resellers, not those of others.
func TestSaleCustomers(t *testing.T) {
	a := newTeamApp(t, partners.Distributor)
	ctx := context.Background()
	if _, err := a.m.UpdateSettings(ctx, func(s *partners.Settings) error { s.Join[partners.Reseller] = partners.JoinOpen; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"North", "South"} {
		r, err := a.m.Apply(ctx, partners.Application{Kind: partners.Reseller, Name: name, Email: strings.ToLower(name) + "@partner.test", Country: "gb"})
		if err != nil {
			t.Fatal(err)
		}
		if name == "South" {
			continue
		}
		if _, err := a.m.UpdatePartner(ctx, r.ID, "staff", func(p *partners.Partner) error { p.ParentID = a.p.ID; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	form := a.want(200, "1", "GET", "resources/"+sales.SlugQuotes+"/form", nil)
	if !strings.Contains(form, "North (Reseller)") || strings.Contains(form, "South") {
		t.Fatalf("the choice is wrong: %s", form)
	}
}

// A partner's repeating invoice is written once on its day.
func TestRunSales(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Reseller)
	engine := a.opts.Sales.Sales
	if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.UpdatePartner(ctx, a.p.ID, "", func(p *partners.Partner) error { p.TenantID = "org"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SaveRepeat(ctx, "org", papers.Repeat{Paper: papers.Paper{Customer: papers.Customer{Name: "Galle Books"},
		Lines: []papers.Line{{Name: "Support", Quantity: 1, Price: 3000_00}}}, Months: 1, Next: engine.Today()}); err != nil {
		t.Fatal(err)
	}
	made := 0
	for range 2 {
		if err := partnerpanels.RunSales(ctx, a.m, engine, func(p *partners.Partner, drafts []*invoice.Invoice) {
			if p.ID != a.p.ID || len(drafts) != 1 || drafts[0].Customer.Name != "Galle Books" {
				t.Errorf("%s got %+v", p.Name, drafts)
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
