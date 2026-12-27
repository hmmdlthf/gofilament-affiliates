package partnerpanels_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// joins makes someone a live partner under parent.
func (a *teamApp) joins(kind partners.Kind, name, parent string) *partners.Partner {
	a.t.Helper()
	ctx := context.Background()
	if _, err := a.m.UpdateSettings(ctx, func(s *partners.Settings) error { s.Join[kind] = partners.JoinOpen; return nil }); err != nil {
		a.t.Fatal(err)
	}
	p, err := a.m.Apply(ctx, partners.Application{Kind: kind, Name: name, Email: strings.ToLower(name) + "@other.test", Country: "gb"})
	if err != nil {
		a.t.Fatal(err)
	}
	return a.live(p.ID, "org-"+name, parent)
}

func (a *teamApp) live(id, tenant, parent string) *partners.Partner {
	a.t.Helper()
	ctx := context.Background()
	if _, err := a.m.Approve(ctx, id, partners.ApproveRequest{By: "staff", BillingMode: partners.PartnerBills}); err != nil {
		a.t.Fatal(err)
	}
	p, err := a.m.UpdatePartner(ctx, id, "staff", func(p *partners.Partner) error { p.TenantID, p.ParentID = tenant, parent; return nil })
	if err != nil {
		a.t.Fatal(err)
	}
	return p
}

func (a *teamApp) tool(set mcp.Set, name string, args mcp.Args) string {
	a.t.Helper()
	return a.toolAs("1", set, name, args)
}

func (a *teamApp) toolAs(user string, set mcp.Set, name string, args mcp.Args) string {
	a.t.Helper()
	fc := filamentContext(a.t, user)
	filament.NewResource[struct{}]("any").SerializeList(fc, nil) // puts fc in its own context, as a request does
	for _, tool := range set.Tools {
		if tool.Name == name {
			r, err := tool.Handle(fc.GoContext(), nil, args)
			if err != nil {
				a.t.Fatal(name, err)
			}
			b, _ := json.Marshal(r)
			return strings.ReplaceAll(string(b), `\"`, `"`)
		}
	}
	a.t.Fatal("no tool", name)
	return ""
}

func (a *teamApp) has(out string, words ...string) {
	a.t.Helper()
	for _, w := range words {
		if !strings.Contains(out, w) {
			a.t.Fatalf("no %q in %s", w, out)
		}
	}
}

func TestResultsAndNewsOfDistributor(t *testing.T) {
	a := newTeamApp(t, partners.Distributor)
	a.live(a.p.ID, "org", "")
	ann, ben := a.joins(partners.Reseller, "Ann", a.p.ID), a.joins(partners.Reseller, "Ben", a.p.ID)
	other := a.joins(partners.Reseller, "Stranger", "")

	const results = "resources/" + partnerpanels.ResellerResultsSlug
	out := a.want(200, "1", "GET", results, nil)
	a.has(out, "Ann", "Ben", "No target")
	if strings.Contains(out, "Stranger") {
		t.Fatal("someone else's reseller", out)
	}
	a.want(200, "1", "PUT", results+"/"+ann.ID, map[string]any{"target_customers": "3", "target_sales": "", "target_currency": ""})
	a.has(a.want(200, "1", "GET", results, nil), "On the way", "0 of 3 new customers")
	a.has(a.want(200, "1", "GET", results+"/"+ann.ID, nil), `"target_customers":"3"`)
	a.want(422, "1", "PUT", results+"/"+ann.ID, map[string]any{"target_customers": "many"})
	for _, id := range []string{other.ID, "x"} {
		if code, out := a.do("1", "PUT", results+"/"+id, map[string]any{"target_customers": "3"}); code < 400 {
			t.Fatal("a target for someone else's reseller", out)
		}
		if code, _ := a.do("1", "GET", results+"/"+id, nil); code != 404 {
			t.Fatal("someone else's results", code)
		}
	}

	const news = "resources/" + partnerpanels.ResellerNewsSlug
	if code, out := a.do("1", "POST", news, map[string]any{"title": "New prices", "kind": "news", "text": "", "link": ""}); code != 422 {
		t.Fatal(code, out)
	}
	if code, out := a.do("1", "POST", news, map[string]any{"title": "Bad", "kind": "news", "link": "http://x.test"}); code != 422 || !strings.Contains(out, `"link"`) {
		t.Fatal(code, out)
	}
	if code, out := a.do("1", "POST", news, map[string]any{"title": "New prices", "kind": "news", "text": "From March.", "to": []string{ben.ID}}); code != 201 {
		t.Fatal(code, out)
	}
	sent, err := a.m.NewsSent(context.Background(), a.p.ID)
	if err != nil || len(sent) != 1 {
		t.Fatal(sent, err)
	}
	if _, err := a.m.OpenNews(context.Background(), ben.ID, sent[0].ID); err != nil {
		t.Fatal(err)
	}
	a.has(a.want(200, "1", "GET", news, nil), "1 of 1", "Chosen resellers")
	page := a.want(200, "1", "GET", news+"/"+sent[0].ID, nil)
	a.has(page, "Opened", "Ben")
	if strings.Contains(page, "Ann") {
		t.Fatal(page)
	}

	set := partnerpanels.DistributorTools(a.m, a.opts).(mcp.Set)
	a.has(a.tool(set, "resellers_results", mcp.Args{}), `"total":2`, "0 of 3 new customers")
	a.has(a.tool(set, "resellers_results", mcp.Args{"month": "2099-01"}), "not a month up to today")
	a.has(a.tool(set, "resellers_set_target", mcp.Args{"id": other.ID, "customers": float64(2)}), "not one of your resellers")
	a.has(a.tool(set, "resellers_set_target", mcp.Args{"id": ann.ID, "sales": "10"}), "Nothing was changed")
	a.has(a.tool(set, "resellers_set_target", mcp.Args{"id": ann.ID, "customers": float64(5)}), `"customers":5`)
	a.has(a.want(200, "1", "GET", results, nil), "0 of 5 new customers")
	a.has(a.tool(set, "reseller_news_send", mcp.Args{"title": "Hi", "text": "x", "to": []any{other.ID}}), "Nothing was sent")
	a.has(a.tool(set, "reseller_news_send", mcp.Args{"title": "Lesson", "text": "Watch it", "kind": "lesson"}), `"state":"sent"`)
	a.has(a.tool(set, "reseller_news_list", mcp.Args{}), `"total":2`, "0 of 2", "All resellers")

	a.want(200, "1", "POST", news+"/"+sent[0].ID+"/actions/remove", map[string]any{})
	if out := a.want(200, "1", "GET", news, nil); strings.Contains(out, "New prices") {
		t.Fatal("still there", out)
	}
}

func TestNewsOfReseller(t *testing.T) {
	a := newTeamApp(t, partners.Reseller)
	a.live(a.p.ID, "org", "")
	const news = "resources/" + partnerpanels.DistributorNewsSlug
	a.want(403, "1", "GET", news, nil) // it has no distributor
	d := a.joins(partners.Distributor, "Dora", "")
	if _, err := a.m.UpdatePartner(context.Background(), a.p.ID, "staff", func(p *partners.Partner) error { p.ParentID = d.ID; return nil }); err != nil {
		t.Fatal(err)
	}
	n, err := a.m.SendNews(context.Background(), d.ID, partners.News{Title: "Leaflet", Link: "https://files.test/a.pdf", Kind: partners.NewsMaterial}, "d")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.m.SetTarget(context.Background(), d.ID, a.p.ID, partners.Target{Customers: 4}, "d"); err != nil {
		t.Fatal(err)
	}
	set := partnerpanels.ResellerTools(a.m, a.opts).(mcp.Set)
	a.has(a.tool(set, "distributor_news_list", mcp.Args{}), "Leaflet", `"state":"New"`)
	a.has(a.want(200, "1", "GET", news, nil), "Leaflet", `"state":"New"`)
	a.has(a.want(200, "1", "GET", news+"/"+n.ID, nil), "https://files.test/a.pdf")
	a.has(a.want(200, "1", "GET", news, nil), `"state":"Opened"`)
	a.want(403, "1", "PUT", news+"/"+n.ID, map[string]any{"title": "x"})
	a.has(a.want(200, "1", "GET", "widgets", nil), "0 of 4")
}
