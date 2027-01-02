package panels_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/panels"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	links "github.com/hmmdlthf/golaravel/pkg/campaigns"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	days "github.com/hmmdlthf/golaravel/pkg/planner"
	"github.com/hmmdlthf/golaravel/pkg/privacy"
	"github.com/hmmdlthf/golaravel/pkg/records"
	texts "github.com/hmmdlthf/golaravel/pkg/saleskit"
	lessons "github.com/hmmdlthf/golaravel/pkg/training"
)

// kitApp is a shop's back office and its affiliates' portal with every tool.
type kitApp struct {
	t     *testing.T
	m     *affiliates.Manager
	kit   *panels.Toolkit
	leads *talks.Leads
	now   time.Time
	mine  panels.PortalResources
	admin panels.AdminResources
	ctx   context.Context // the shop "cakes"
	all   context.Context // every tenant
	h     http.Handler
	token map[string]string
	ann   *affiliates.Affiliate
	panel *filament.Panel
}

func newKitApp(t *testing.T) *kitApp {
	t.Helper()
	a := &kitApp{t: t, now: time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC), token: map[string]string{}, // a Wednesday
		ctx: affiliates.ForTenant(t.Context(), "cakes"), all: privacy.WithBypassTenancy(t.Context())}
	clock := func() time.Time { return a.now }
	var err error
	a.m, err = affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{Tenancy: true, Now: clock}),
		LinkKey: []byte("k"), BaseURL: "https://app.test", SiteURL: func(tenant string) string { return "https://" + tenant + ".test" }, PortalURL: "/affiliate", Now: clock})
	a.ok(err)
	a.leads, err = talks.New(talks.Options{Store: &records.MemoryStore{}, Now: clock})
	a.ok(err)
	plan, err := days.New(days.Options{Store: &records.MemoryStore{}, Now: clock, Also: []days.Source{days.LeadFollowUps(a.leads)}})
	a.ok(err)
	a.kit, err = panels.NewToolkit(a.m, panels.ToolkitOptions{Leads: a.leads, Messages: true, Plan: plan, Kit: texts.New(&records.MemoryStore{}),
		HandURL: func(_ context.Context, owner, msg, lead string) string {
			return "https://app.test/hand/" + owner + "/" + msg + "/" + lead
		},
		Training: lessons.New(&records.MemoryStore{}), Campaigns: links.New(&records.MemoryStore{}),
		Lessons: []lessons.Lesson{{ID: "first", Title: "Your first sale", About: "Who to ask", Minutes: 2, Parts: []lessons.Part{{Title: "Ask", Text: "Hello {name}"}}}}})
	a.ok(err)

	tenancy := &filament.TenantConfig{CanAccessTenant: func(*filament.Context, string) bool { return true }}
	office := filament.NewPanel("app").Path("/app").Tenancy(tenancy).TokenValidator(func(*filament.Context, string) (auth.Authenticatable, error) {
		return &filament.PanelUser{ID: "1", Login: "owner"}, nil
	})
	a.admin = panels.Admin(office, a.m, panels.Options{Toolkit: a.kit, AIChangePermission: "affiliates.update"})
	a.panel = filament.NewPanel("affiliate").Path("/affiliate").Tenancy(tenancy)
	a.mine = panels.Portal(a.panel, a.m, panels.PortalOptions{Options: panels.Options{Toolkit: a.kit}})
	g := golaravel.New()
	a.ok(office.Register(g))
	a.ok(a.panel.Register(g))
	a.h = g

	_, err = a.m.SaveProgram(a.ctx, affiliates.Program{Currency: "USD"})
	a.ok(err)
	_, err = a.m.SavePlan(a.ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}})
	a.ok(err)
	a.ann = a.join("ann")
	a.join("bob")
	return a
}

func (a *kitApp) ok(err error) {
	a.t.Helper()
	if err != nil {
		a.t.Fatal(err)
	}
}

// join signs a new affiliate up, with their name as their code.
func (a *kitApp) join(name string) *affiliates.Affiliate {
	a.t.Helper()
	email := name + "@x.test"
	_, tok, err := a.m.Invite(a.ctx, affiliates.InviteRequest{Email: email, Name: name})
	a.ok(err)
	x, err := a.m.AcceptInvite(a.ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	a.ok(err)
	codes, _, err := a.m.Codes(a.ctx, x.ID, 1, 10)
	a.ok(err)
	for _, c := range codes {
		_, err := a.m.SetCodeActive(a.ctx, c.ID, false)
		a.ok(err)
	}
	_, err = a.m.CreateCode(a.ctx, x.ID, strings.ToUpper(name), "")
	a.ok(err)
	a.login(name)
	a.now = a.now.Add(time.Second) // codes made later are younger than this one
	return x
}

func (a *kitApp) login(name string) {
	a.t.Helper()
	var v struct{ Token string }
	a.ok(json.Unmarshal([]byte(a.want(200, "", "POST", "login", map[string]any{"username": name + "@x.test", "email": name + "@x.test", "password": "correct horse"})), &v))
	a.token[name] = v.Token
}

func (a *kitApp) do(who, method, path string, body any) (int, string) {
	a.t.Helper()
	raw := ""
	if body != nil {
		b, err := json.Marshal(body)
		a.ok(err)
		raw = string(b)
	}
	base, token := "/affiliate/api/", a.token[who]
	if who == "shop" {
		base, token = "/app/api/", "t"
	}
	req := httptest.NewRequest(method, "http://example.com"+base+path, strings.NewReader(raw))
	req.RemoteAddr = "203.0.113.9:1234"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tenant-ID", "cakes")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (a *kitApp) want(code int, who, method, path string, body any) string {
	a.t.Helper()
	got, out := a.do(who, method, path, body)
	if got != code {
		a.t.Fatalf("%s %s %s: %d, not %d: %s", who, method, path, got, code, out)
	}
	return out
}

func (a *kitApp) has(out string, want ...string) {
	a.t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			a.t.Fatalf("no %q in %s", w, out)
		}
	}
}

func (a *kitApp) hasNot(out string, not ...string) {
	a.t.Helper()
	for _, w := range not {
		if strings.Contains(out, w) {
			a.t.Fatalf("%q is in %s", w, out)
		}
	}
}

func (a *kitApp) sell(ref, customer, code string, minor int64) {
	a.t.Helper()
	_, err := a.m.RecordSale(a.ctx, affiliates.Sale{Ref: ref, CustomerRef: customer, Code: code, Currency: "USD", At: a.now,
		Lines: []affiliates.SaleLine{{Ref: "l", Net: minor}}})
	a.ok(err)
}

func TestToolkitLeadsAndPlan(t *testing.T) {
	a := newKitApp(t)
	a.want(201, "ann", "POST", "resources/leads", map[string]any{"name": "Nimal", "phone": "0771234567", "stage": "new", "next_at": "2026-03-04", "next": "Call"})
	a.has(a.want(200, "ann", "GET", "resources/leads", nil), "Nimal")
	a.hasNot(a.want(200, "bob", "GET", "resources/leads", nil), "Nimal")
	a.has(a.want(200, "ann", "GET", "resources/"+panels.MyPlanSlug, nil), "Nimal")

	// writing to many is off until the shop wants it
	if code, _ := a.do("ann", "GET", "resources/"+panels.MyMessagesSlug, nil); code != 403 {
		t.Fatalf("messages while they are off: %d", code)
	}
	a.has(a.want(200, "shop", "GET", "resources/affiliate-tools", nil), `"off":"Messages to many leads"`)
	a.want(200, "shop", "PUT", "resources/affiliate-tools/tools", map[string]any{"messages": true})
	a.want(200, "ann", "GET", "resources/"+panels.MyMessagesSlug, nil)
	a.has(a.want(422, "shop", "PUT", "resources/affiliate-tools/tools", map[string]any{"leads": false}), "need Leads")

	// the shop sees how many, never who
	out := a.want(200, "shop", "GET", "resources/affiliate-results/"+a.ann.ID, nil)
	a.has(out, "1 open, 1 in all", "Not started")
	a.hasNot(out, "Nimal", "0771234567")

	reminded := 0
	a.ok(a.kit.RemindLeads(a.all, func(x *affiliates.Affiliate, due []*talks.Lead) {
		if reminded++; x.ID != a.ann.ID || len(due) != 1 {
			t.Errorf("%s: %d", x.Name, len(due))
		}
	}))
	if reminded != 1 {
		t.Fatalf("reminded %d", reminded)
	}

	// without leads they are gone, also from the day plan, and nobody is reminded
	a.want(200, "shop", "PUT", "resources/affiliate-tools/tools", map[string]any{"leads": false, "page": false, "messages": false})
	if code, _ := a.do("ann", "GET", "resources/leads", nil); code != 403 {
		t.Fatalf("leads while they are off: %d", code)
	}
	a.hasNot(a.want(200, "ann", "GET", "resources/"+panels.MyPlanSlug, nil), "Nimal")
	a.want(200, "shop", "PUT", "resources/affiliate-tools/tools", map[string]any{"leads": true})
	a.has(a.want(200, "ann", "GET", "resources/leads", nil), "Nimal")

	// a suspended affiliate has nothing
	_, err := a.m.Suspend(a.ctx, a.ann.ID, "boss", "")
	a.ok(err)
	if code, out := a.do("ann", "GET", "resources/leads", nil); code == 200 {
		t.Fatalf("a suspended affiliate: %s", out)
	}
}

func TestToolkitPage(t *testing.T) {
	a := newKitApp(t)
	p, err := a.m.SaveProduct(a.ctx, affiliates.Product{Name: "Wedding cake"})
	a.ok(err)
	gone := func(what, code, campaign string) {
		t.Helper()
		if _, err := a.kit.Visit(t.Context(), "cakes", code, campaign); !errors.Is(err, affiliates.ErrNotFound) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	gone("a page nobody switched on", "ANN", "")
	a.want(201, "ann", "POST", "resources/"+panels.MyLinksSlug, map[string]any{"name": "Christmas post", "where": "Facebook", "topic": p.ID})
	v, err := a.kit.Visit(t.Context(), "cakes", "ann", "christmas-post")
	a.ok(err)
	if v.Address != "https://cakes.test/a/ANN/christmas-post" || v.Product == nil || v.Product.ID != p.ID || v.Usual || v.Campaign.Ref == "" ||
		!strings.HasPrefix(v.Start, "https://cakes.test/") || !strings.Contains(v.Start, v.Campaign.Ref) {
		t.Fatalf("%+v %+v", v, v.Campaign)
	}
	gone("another shop", "nobody", "")
	gone("a campaign that isn't there", "ANN", "nothing")
	if _, err := a.kit.Visit(t.Context(), "other", "ANN", ""); !errors.Is(err, affiliates.ErrNotFound) {
		t.Fatalf("another shop's affiliate: %v", err)
	}
	for range 2 {
		a.ok(a.kit.Opened(t.Context(), v))
	}
	_, isNew, err := a.kit.Wrote(t.Context(), v, talks.Lead{Name: "Green Café", Phone: "0771234567"}, "Call me")
	if a.ok(err); !isNew {
		t.Fatal("not new")
	}
	// one who wrote buys, and one who didn't
	a.sell("s1", "c1", v.Campaign.Ref, 10000)
	a.sell("s2", "c2", v.Campaign.Ref, 10000)
	l, err := a.kit.Won(t.Context(), affiliates.Event{Affiliate: a.ann, Customer: &affiliates.Link{CustomerRef: "c1"}}, "0771234567", "")
	if a.ok(err); l == nil || l.Stage != talks.StageWon {
		t.Fatalf("%+v", l)
	}
	a.has(a.want(200, "ann", "GET", "resources/"+panels.MyLinksSlug, nil), `"opened":2`, `"leads":1`, `"customers":2`, "https://cakes.test/a/ANN/christmas-post")
	if out := a.want(200, "ann", "GET", "widgets", nil); !strings.Contains(out, "/r/ANN\"") || strings.Contains(out, "Campaign: ") {
		t.Fatalf("the dashboard shares a campaign's link, or not the affiliate's own: %s", out)
	}

	// the page's own link, and what the shop can do about it
	_, err = a.kit.Visit(t.Context(), "cakes", "ANN", "")
	a.ok(err)
	a.want(200, "shop", "POST", "resources/affiliate-results/"+a.ann.ID+"/actions/page_off", map[string]any{})
	gone("switched off by the shop", "ANN", "")
	if code, _ := a.do("ann", "GET", "resources/"+panels.MyLinksSlug, nil); code != 403 {
		t.Fatalf("campaigns without a page: %d", code)
	}
	a.want(200, "shop", "POST", "resources/affiliate-results/"+a.ann.ID+"/actions/page_on", map[string]any{})
	a.want(200, "shop", "PUT", "resources/affiliate-tools/tools", map[string]any{"page": false})
	gone("pages are off", "ANN", "")
}

func TestToolkitNewsRewardsLessons(t *testing.T) {
	a := newKitApp(t)
	a.want(201, "shop", "POST", "resources/affiliate-news", map[string]any{"title": "New flavours", "text": "Mango is here", "kind": "news", "to": []string{a.ann.ID}})
	a.has(a.want(200, "ann", "GET", "resources/my-news", nil), "New flavours", "New")
	a.hasNot(a.want(200, "bob", "GET", "resources/my-news", nil), "New flavours")
	a.has(a.want(200, "ann", "GET", "widgets", nil), "New flavours")
	id := ""
	{
		list, err := a.m.NewsSent(a.ctx)
		a.ok(err)
		id = list[0].ID
	}
	if code, _ := a.do("bob", "GET", "resources/my-news/"+id, nil); code != 404 {
		t.Fatalf("somebody else's news: %d", code)
	}
	a.want(200, "ann", "GET", "resources/my-news/"+id, nil)
	a.has(a.want(200, "shop", "GET", "resources/affiliate-news", nil), `"opened":"1 of 1"`)

	a.want(201, "shop", "POST", "resources/affiliate-rewards", map[string]any{"title": "March race", "gives": "A phone", "target_sales": "100", "from": "2026-03-01", "until": "2026-03-31"})
	a.sell("s1", "c1", "ANN", 4000)
	a.has(a.want(200, "ann", "GET", "resources/my-rewards", nil), "March race", "sell for", "USD 40.00 of USD 100.00")
	a.sell("s2", "c1", "ANN", 6000)
	_, err := a.m.CountRewards(a.all)
	a.ok(err)
	rw, err := a.m.Rewards(a.ctx)
	a.ok(err)
	a.has(a.want(200, "shop", "GET", "resources/affiliate-rewards/"+rw[0].ID, nil), "Reached", "On the way")
	a.want(200, "shop", "POST", "resources/affiliate-rewards/"+rw[0].ID+"/actions/given", map[string]any{"day": "2026-03-04", "note": "Blue one"})
	a.has(a.want(200, "ann", "GET", "resources/my-rewards", nil), "Given", "Blue one")

	a.want(422, "shop", "POST", "resources/affiliate-lessons", map[string]any{"title": "Photos", "text": "Take good ones", "link": "http://x.test"})
	a.want(201, "shop", "POST", "resources/affiliate-lessons", map[string]any{"title": "Photos", "text": "Take good ones, {name}", "link": "https://x.test/v", "shown": true})
	a.has(a.want(200, "ann", "GET", "resources/training", nil), "Photos", "Your first sale")
	a.has(a.want(200, "shop", "GET", "resources/affiliate-results", nil), `"sales":"USD 100.00"`, `"earned":"USD 10.00"`, "Selling", "No sale yet")
}

func TestToolkitWeekly(t *testing.T) {
	a := newKitApp(t)
	a.sell("s1", "c1", "ANN", 10000)
	_, err := a.m.SendNews(a.ctx, affiliates.News{Title: "New flavours", Text: "Mango"}, "boss")
	a.ok(err)
	_, err = a.leads.Add(t.Context(), panels.Owner(a.ann), talks.Lead{Name: "Nimal", Stage: "new"}, "")
	a.ok(err)
	send := func(at time.Time) (got []*panels.Week) {
		t.Helper()
		a.now = at
		a.ok(a.kit.RunWeekly(a.all, at, 8, func(w *panels.Week) { got = append(got, w) }))
		return
	}
	monday := time.Date(2026, 3, 9, 9, 0, 0, 0, time.UTC)
	if n := send(monday.Add(-3 * time.Hour)); len(n) != 0 { // 6 in the morning
		t.Fatal("too early")
	}
	got := send(monday)
	if len(got) != 2 {
		t.Fatalf("%d summaries", len(got))
	}
	if got[0].Affiliate.ID != a.ann.ID {
		got[0], got[1] = got[1], got[0]
	}
	var said []string
	for _, l := range append(got[0].Changed, got[0].Do...) {
		said = append(said, l.Text)
	}
	a.has(strings.Join(said, "\n"), "1 new customer", "1 sale to your customers", "USD 10.00", "New flavours", "Leads: 1 new")
	if n := send(monday.Add(time.Hour)); len(n) != 0 {
		t.Fatal("twice in a week")
	}
	a.login("ann") // it is days later
	a.want(200, "ann", "POST", "resources/my-profile/"+a.ann.ID+"/actions/weekly_off", map[string]any{})
	for _, w := range send(monday.AddDate(0, 0, 7)) {
		if w.Affiliate.ID == a.ann.ID {
			t.Fatal("sent after they stopped it")
		}
	}
	x, err := a.m.Affiliate(a.ctx, a.ann.ID)
	if a.ok(err); !x.NoWeekly {
		t.Fatal("not kept")
	}
}

func TestToolkitMessages(t *testing.T) {
	a := newKitApp(t)
	l, err := a.leads.Add(t.Context(), panels.Owner(a.ann), talks.Lead{Name: "Nimal", Stage: "new", Email: "nimal@x.test"}, "")
	a.ok(err)
	_, err = a.leads.Mail(t.Context(), panels.Owner(a.ann), talks.Mailing{Subject: "Hello", Text: "Hi {name}", By: "ann"}, []*talks.Lead{l}, 0)
	a.ok(err)
	sent := 0
	send := func() {
		t.Helper()
		a.ok(a.kit.SendLeadMessages(a.all, func(_ context.Context, x *affiliates.Affiliate, _ *talks.Mailing, to *talks.Lead) error {
			if sent++; x.ID != a.ann.ID || to.ID != l.ID {
				t.Errorf("%s to %s", x.Name, to.Name)
			}
			return nil
		}))
	}
	if send(); sent != 0 {
		t.Fatal("sent while the shop has it off")
	}
	tools, err := a.m.Tools(a.ctx)
	a.ok(err)
	tools.Messages = true
	a.ok(a.m.SaveTools(a.ctx, tools))
	if send(); sent != 1 {
		t.Fatalf("sent %d", sent)
	}
}

func TestToolkitAITools(t *testing.T) {
	a := newKitApp(t)
	names := func(p mcp.Provider) (out string) {
		for _, x := range p.(mcp.Set).Tools {
			out += x.Name + " "
		}
		return
	}
	a.has(names(a.mine.MCP), "links_list", "leads_list", "leads_add", "leads_note", "leads_message", "news_list", "rewards_list")
	a.has(names(a.admin.MCP), "affiliates_list", "affiliate_results_list", "affiliate_news_list", "affiliate_news_send", "affiliate_rewards_list")
}
