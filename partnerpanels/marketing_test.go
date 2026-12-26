package partnerpanels_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

func marketingApp(t *testing.T, kind partners.Kind) *teamApp {
	t.Helper()
	a := newTeamApp(t, kind)
	ctx := context.Background()
	if _, err := a.m.UpdateSettings(ctx, func(s *partners.Settings) error { // the shortest way to a partner who works
		s.Steps = map[partners.Kind][]partners.Step{kind: {{Key: partners.StepTraining, Label: "Training", Required: true}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.CompleteStep(ctx, a.p.ID, partners.StepTraining, true, "staff"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.UpdatePartner(ctx, a.p.ID, "", func(p *partners.Partner) error { p.TenantID = "org"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.SaveProgram(ctx, &partners.Program{Name: "Default", Default: true, Rules: []partners.Rule{{Type: partners.Percent, Rate: 2000}}}); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestMarketingBringsLeads(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := marketingApp(t, kind)
		k := a.opts.Marketing
		if _, err := k.Visit(ctx, "org", ""); !errors.Is(err, partners.ErrNotFound) {
			t.Fatalf("%s: a page nobody switched on: %v", kind, err)
		}
		path := "resources/" + partnerpanels.CampaignsSlug
		a.want(201, "1", "POST", path, map[string]any{"name": "Christmas post", "where": "Facebook", "topic": "cafe"})
		v, err := k.Visit(ctx, "org", "christmas-post")
		if err != nil {
			t.Fatal(kind, err)
		}
		if v.Subject.ID != "cafe" || v.Address != "https://org.app.test/start/christmas-post" {
			t.Fatalf("%s: %+v", kind, v)
		}
		if _, err := k.Visit(ctx, "org", "nothing"); !errors.Is(err, partners.ErrNotFound) {
			t.Fatalf("%s: a campaign that isn't there: %v", kind, err)
		}
		// an agent's customers sign up by themselves, and count for the campaign
		if ref := v.Campaign.Ref; kind == partners.Agent && (ref == "" || !strings.HasSuffix(v.Start, ref)) || kind != partners.Agent && ref+v.Start != "" {
			t.Fatalf("%s: code %q, start at %q", kind, ref, v.Start)
		}
		for range 2 {
			if err := k.Opened(ctx, v); err != nil {
				t.Fatal(err)
			}
			if _, _, err := k.Wrote(ctx, v, talks.Lead{Name: "Green Café", Phone: "0771234567"}, "Call me"); err != nil {
				t.Fatal(err)
			}
		}
		list, err := a.leads.List(ctx, "org")
		if err != nil || len(list) != 1 || list[0].Source != "Christmas post" || list[0].Campaign != v.Campaign.ID || list[0].Kind != "" {
			t.Fatalf("%s: %+v %v", kind, list, err)
		}
		if kind == partners.Agent {
			for _, tenant := range []string{"s1", "s2"} {
				if _, err := a.m.Attribute(ctx, partners.AttributeRequest{TenantID: tenant, Code: v.Campaign.Ref, Source: partners.SourceLink, CustomerEmail: tenant + "@shop.test"}); err != nil {
					t.Fatal(err)
				}
			}
			// the lead is one of the two: it counts once
			if _, err := a.leads.Won(ctx, "org", "s1", "0771234567", ""); err != nil {
				t.Fatal(err)
			}
		}
		out := a.want(200, "1", "GET", path, nil)
		want := []string{`"opened":2`, `"leads":1`, map[bool]string{true: `"customers":2`, false: `"customers":0`}[kind == partners.Agent]}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Fatalf("%s: no %s in %s", kind, w, out)
			}
		}

		if v, err = k.Visit(ctx, "org", ""); err != nil {
			t.Fatal(err)
		}
		_, isNew, err := k.Wrote(ctx, v, talks.Lead{Name: "Second", Phone: "0777654321"}, "")
		if err != nil || !isNew {
			t.Fatal(isNew, err)
		}
		list, _ = a.leads.List(ctx, "org")
		for _, l := range list {
			if l.Name == "Second" && (l.Source != "My page" || (l.Kind == partnerpanels.LeadKindReseller) != (kind == partners.Distributor)) {
				t.Fatalf("%s: %+v", kind, l)
			}
		}

		// who only sees marketing makes no campaigns
		if _, err := a.m.SaveMember(ctx, a.p.ID, "2", "1", func(x *partners.Member) error {
			x.Limited, x.Areas[partnerpanels.AreaMarketing] = true, partners.AreaSee
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		a.want(200, "2", "GET", path, nil)
		a.want(403, "2", "POST", path, map[string]any{"name": "Mine", "where": "Facebook", "topic": "cafe"})

		if _, err := a.m.Suspend(ctx, a.p.ID, "late", "staff"); err != nil {
			t.Fatal(err)
		}
		if _, err := k.Visit(ctx, "org", ""); !errors.Is(err, partners.ErrNotFound) {
			t.Fatalf("%s: the page of a suspended partner: %v", kind, err)
		}
	}
}

func TestMessagesToLeads(t *testing.T) {
	ctx := context.Background()
	a := marketingApp(t, partners.Reseller)
	path := "resources/lead-messages"
	if out := a.want(200, "1", "GET", path+"/form", nil); !strings.Contains(out, "Rita sells Acme.") {
		t.Fatal("the messages of the sales kit are not there to start from: " + out)
	}
	if _, err := a.leads.Add(ctx, "org", talks.Lead{Name: "One", Email: "one@shop.test"}, ""); err != nil {
		t.Fatal(err)
	}
	set := partnerpanels.ResellerTools(a.m, a.opts).(mcp.Set)
	call := func(name string, args mcp.Args) string {
		t.Helper()
		fc := filamentContext(t, "1")
		filament.NewResource[struct{}]("any").SerializeList(fc, nil)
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
	for _, c := range []struct {
		name string
		args mcp.Args
		want string
	}{
		{"leads_message", mcp.Args{"subject": "Hello", "text": "Hi", "stages": "soon"}, "stages are some of new"},
		{"leads_message", mcp.Args{"subject": "Hello", "text": "Hi", "stages": "won"}, "Nobody there"},
		{"leads_message", mcp.Args{"subject": "Hello", "text": "Hi {customer}", "stages": "new, contacted"}, `"emails":1`},
		{"campaigns_add", mcp.Args{"name": "Leaflet", "where": "Moon"}, "where is one of"},
		{"campaigns_add", mcp.Args{"name": "Leaflet", "where": "Facebook", "about": "banks"}, "about is one of"},
		{"campaigns_add", mcp.Args{"name": "Leaflet", "where": "Facebook", "about": "CAFÉ", "cost": "50.00"}, "https://org.app.test/start/leaflet"},
		{"campaigns_list", mcp.Args{}, `"cost":"USD 50.00"`},
	} {
		if out := call(c.name, c.args); !strings.Contains(out, c.want) {
			t.Fatalf("%s %v: no %q in %s", c.name, c.args, c.want, out)
		}
	}
	if p, _ := a.links.Page(ctx, "org"); !p.On {
		t.Fatal("the link of a campaign leads nowhere")
	}
	if c, err := a.links.ByCode(ctx, "org", "leaflet"); err != nil || c.Topic != "cafe" {
		t.Fatal(c, err)
	}

	sent := 0
	send := func(_ context.Context, p *partners.Partner, m *talks.Mailing, to *talks.Lead) error {
		sent++
		if p.Name != "Rita" || m.TextFor(to) != "Hi One" {
			t.Errorf("%s: %q", p.Name, m.TextFor(to))
		}
		return nil
	}
	if err := partnerpanels.SendLeadMessages(ctx, a.m, a.leads, partnerpanels.LeadMessageOptions{}, send); err != nil || sent != 0 {
		t.Fatalf("%d went out at once: %v", sent, err)
	}
	*a.later = 11 * time.Minute
	for range 2 {
		if err := partnerpanels.SendLeadMessages(ctx, a.m, a.leads, partnerpanels.LeadMessageOptions{}, send); err != nil {
			t.Fatal(err)
		}
	}
	if sent != 1 {
		t.Fatalf("sent %d times", sent)
	}
}
