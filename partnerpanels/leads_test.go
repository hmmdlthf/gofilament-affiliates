package partnerpanels_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// CustomerByTenant: every workspace's owner has an address named after it.
func (noBilling) CustomerByTenant(_ context.Context, id string) (*billing.Customer, error) {
	return &billing.Customer{TenantID: id, Email: id + "@shop.test"}, nil
}

func (a *teamApp) limit(l partners.AreaLevel) {
	a.t.Helper()
	if _, err := a.m.SaveMember(context.Background(), a.p.ID, "2", "1", func(x *partners.Member) error {
		x.Limited, x.Areas[partnerpanels.AreaLeads] = true, l
		return nil
	}); err != nil {
		a.t.Fatal(err)
	}
}

func TestLeadsOfTeam(t *testing.T) {
	a := newTeamApp(t, partners.Reseller)
	const path = "resources/leads"
	if code, out := a.do("1", "POST", path, map[string]any{"name": "Lanka Hardware", "phone": "0771234567", "stage": "new", "user_id": "1"}); code != 201 {
		t.Fatal(code, out)
	}
	if out := a.want(200, "2", "GET", path, nil); !strings.Contains(out, "Lanka Hardware") || !strings.Contains(out, `"user":"Olive"`) {
		t.Fatal("someone nobody limited sees every lead", out)
	}
	a.limit(partners.AreaChange)
	if code, out := a.do("2", "POST", path, map[string]any{"name": "Green Pharmacy", "stage": "new", "user_id": "1"}); code != 201 {
		t.Fatal(code, out)
	}
	if out := a.want(200, "2", "GET", path, nil); strings.Contains(out, "Lanka Hardware") || !strings.Contains(out, "Green Pharmacy") || !strings.Contains(out, `"user":"Ed"`) {
		t.Fatal("a limited member sees only their own", out)
	}
	a.limit(partners.AreaSee)
	a.want(200, "2", "GET", path, nil)
	a.want(403, "2", "POST", path, map[string]any{"name": "Another", "stage": "new"})
	a.limit(partners.AreaNone)
	a.want(403, "2", "GET", path, nil)
}

func TestLeadsOfDistributor(t *testing.T) {
	a := newTeamApp(t, partners.Distributor)
	ctx := context.Background()
	if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff"}); err != nil {
		t.Fatal(err)
	}
	_, link, err := a.m.InviteWith(ctx, partners.InviteRequest{Kind: partners.Reseller, Email: "mine@reseller.test", Name: "Mine", By: "Rita", ParentID: a.p.ID,
		Offer: &partners.Offer{BillingMode: partners.PartnerBills}})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := a.m.Apply(ctx, partners.Application{Kind: partners.Reseller, Name: "Mine", Email: "mine@reseller.test", Country: "gb", Invite: link[strings.LastIndexAny(link, "/=")+1:]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.Approve(ctx, mine.ID, partners.ApproveRequest{By: "staff"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.UpdatePartner(ctx, mine.ID, "", func(p *partners.Partner) error { p.TenantID = "org-mine"; return nil }); err != nil {
		t.Fatal(err)
	}
	shop := func(name string) string {
		t.Helper()
		if code, out := a.do("1", "POST", "resources/leads", map[string]any{"name": name, "stage": "new"}); code != 201 {
			t.Fatal(code, out)
		}
		list, err := a.leads.List(ctx, "org")
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range list {
			if l.Name == name {
				return l.ID
			}
		}
		t.Fatal("not on the list")
		return ""
	}
	id := shop("Corner Shop")
	if code, out := a.do("1", "POST", "resources/leads/"+id+"/actions/pass", map[string]any{"to": "org-stranger"}); code < 400 {
		t.Fatal("passed on to someone else's reseller", code, out)
	}
	a.want(200, "1", "POST", "resources/leads/"+id+"/actions/pass", map[string]any{"to": "org-mine"})
	if out := a.want(200, "1", "GET", "resources/leads", nil); !strings.Contains(out, "Mine: New") {
		t.Fatal(out)
	}
	if list, err := a.leads.List(ctx, "org-mine"); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if code, out := a.do("1", "POST", "resources/reseller-leads", map[string]any{"name": "Kandy Tech", "email": "kt@tech.test", "stage": "new"}); code != 201 {
		t.Fatal(code, out)
	}
	if out := a.want(200, "1", "GET", "resources/reseller-leads", nil); strings.Contains(out, "Corner Shop") || !strings.Contains(out, "Kandy Tech") {
		t.Fatal(out)
	}

	// Kandy Tech joins
	if _, err := a.m.UpdatePartner(ctx, a.p.ID, "", func(p *partners.Partner) error { p.TenantID = "org"; return nil }); err != nil {
		t.Fatal(err)
	}
	l, err := partnerpanels.WinLead(ctx, a.m, a.leads, partners.Event{Partner: &partners.Partner{ID: "kt", ParentID: a.p.ID, Email: "KT@tech.test"}})
	if err != nil || l == nil || l.Stage != talks.StageWon || l.CustomerID != "kt" {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestWinAndRemindLeads(t *testing.T) {
	a := newTeamApp(t, partners.Reseller)
	ctx := context.Background()
	if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.UpdatePartner(ctx, a.p.ID, "", func(p *partners.Partner) error { p.TenantID = "org"; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, l := range []talks.Lead{{Name: "One", Email: "one@shop.test", NextAt: a.leads.Today()}, {Name: "Two", Email: "two@shop.test"}} {
		if _, err := a.leads.Add(ctx, "org", l, ""); err != nil {
			t.Fatal(err)
		}
	}
	var told []string
	for range 2 {
		if err := partnerpanels.RemindLeads(ctx, a.m, a.leads, func(p *partners.Partner, due []*talks.Lead) {
			for _, l := range due {
				told = append(told, p.Name+": "+l.Name)
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if len(told) != 1 || told[0] != "Rita: One" {
		t.Fatal(told)
	}
	e := partners.Event{Partner: &partners.Partner{TenantID: "org"}, Attribution: &partners.Attribution{TenantID: "two"}}
	l, err := partnerpanels.WinLead(ctx, a.m, a.leads, e)
	if err != nil || l == nil || l.Name != "Two" || l.Stage != talks.StageWon || l.CustomerID != "two" {
		t.Fatalf("%+v %v", l, err)
	}
	if l, err = partnerpanels.WinLead(ctx, a.m, a.leads, e); err != nil || l != nil {
		t.Fatalf("won twice: %+v %v", l, err)
	}
}

func TestLeadTools(t *testing.T) {
	a := newTeamApp(t, partners.Distributor)
	set := partnerpanels.DistributorTools(a.m, a.opts).(mcp.Set)
	call := func(user, name string, args mcp.Args) string {
		t.Helper()
		fc := filamentContext(t, user)
		filament.NewResource[struct{}]("any").SerializeList(fc, nil) // puts fc in its own context, as a request does
		for _, tool := range set.Tools {
			if tool.Name == name {
				r, err := tool.Handle(fc.GoContext(), nil, args)
				if err != nil {
					t.Fatal(name, err)
				}
				b, _ := json.Marshal(r)
				return strings.ReplaceAll(string(b), `\"`, `"`)
			}
		}
		t.Fatal("no tool", name)
		return ""
	}
	has := func(out string, words ...string) {
		t.Helper()
		for _, w := range words {
			if !strings.Contains(out, w) {
				t.Fatalf("no %q in %s", w, out)
			}
		}
	}
	a.limit(partners.AreaChange)
	has(call("1", "leads_add", mcp.Args{"name": "Kandy Tech", "phone": "0771234567", "list": "resellers", "worth": "5,000", "follow_up": a.leads.Today()}), `"worth":"5000.00"`)
	has(call("1", "leads_add", mcp.Args{"name": "Same", "phone": "0771234567", "list": "resellers"}), "Kandy Tech is on your list")
	has(call("1", "leads_add", mcp.Args{"name": "Bad", "follow_up": "soon"}), "Nothing was changed: choose a date")
	has(call("1", "leads_list", mcp.Args{}), `"total":0`)
	has(call("2", "leads_list", mcp.Args{"list": "resellers"}), `"total":0`)
	has(call("1", "leads_list", mcp.Args{"list": "resellers", "due": true}), `"total":1`, "Follow up today")
	has(call("1", "leads_list", mcp.Args{"list": "other"}), "list is customers or resellers")
	list, err := a.leads.List(context.Background(), "org")
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	note := mcp.Args{"id": list[0].ID, "list": "resellers", "what": "Call", "text": "Wants a printer", "stage": "contacted"}
	has(call("2", "leads_note", note), "There is no such lead")
	has(call("1", "leads_note", mcp.Args{"id": list[0].ID, "list": "resellers"}), "Nothing to write down")
	has(call("1", "leads_note", mcp.Args{"id": list[0].ID, "list": "resellers", "stage": "x"}), "stage is one of")
	has(call("1", "leads_note", note), "Wants a printer", `"stage_name":"Contacted"`, `"by":"Olive"`)
}
