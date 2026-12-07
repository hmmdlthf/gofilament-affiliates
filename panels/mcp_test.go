package panels_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/panels"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/golaravel/pkg/auth"
	"github.com/golaravel/golaravel/pkg/golaravel"
	"github.com/golaravel/golaravel/pkg/ledger"
	"github.com/golaravel/golaravel/pkg/mcp"
	"github.com/golaravel/golaravel/pkg/mcp/oauth"
)

type mcpOut struct {
	Status int
	Result struct {
		Tools []struct {
			Name        string          `json:"name"`
			Annotations map[string]bool `json:"annotations"`
		} `json:"tools"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (o mcpOut) text() string {
	var b strings.Builder
	for _, c := range o.Result.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func (o mcpOut) tools() []string {
	var names []string
	for _, t := range o.Result.Tools {
		names = append(names, t.Name)
	}
	return names
}

// mcpClient calls a panel's connector with a static token.
type mcpClient struct {
	t      *testing.T
	url    string
	secret string
}

func newMCPClient(t *testing.T, p *filament.Panel, base, user, tenant string, scopes ...string) *mcpClient {
	t.Helper()
	secret, _, err := p.MCPAuth().CreateStaticToken(context.Background(), oauth.StaticToken{
		Identity: oauth.Identity{UserID: user, TenantID: tenant}, Audience: base + p.MCPPath(), Scopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	return &mcpClient{t: t, url: base + p.MCPPath(), secret: secret}
}

func (c *mcpClient) rpc(method string, params any) mcpOut {
	c.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest(http.MethodPost, c.url, strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var out mcpOut
	_ = json.NewDecoder(res.Body).Decode(&out)
	out.Status = res.StatusCode
	return out
}

func (c *mcpClient) list() []string { return c.rpc("tools/list", nil).tools() }

func (c *mcpClient) call(tool string, args map[string]any) mcpOut {
	return c.rpc("tools/call", map[string]any{"name": tool, "arguments": args})
}

func newManager(t *testing.T, clock *time.Time) *affiliates.Manager {
	t.Helper()
	m, err := affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{Tenancy: true, Now: func() time.Time { return *clock }}),
		LinkKey: []byte("k"), BaseURL: "https://shop.test", Now: func() time.Time { return *clock }})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPortalMCP(t *testing.T) {
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 7, MaskCustomerNames: true})
	must(err)
	_, err = m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}})
	must(err)
	_, tok, _ := m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann Lee"})
	ann, err := m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	must(err)
	_, tok, _ = m.Invite(ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo Chan"})
	bo, err := m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "bos password"})
	must(err)
	pat, err := m.Apply(ctx, affiliates.ApplyRequest{Name: "Pat", Email: "pat@x.test", PasswordHash: "x"})
	must(err)

	p := filament.NewPanel("affiliate").Path("/affiliate").
		Tenancy(&filament.TenantConfig{CanAccessTenant: func(*filament.Context, string) bool { return true }})
	r := panels.Portal(p, m)
	p.MCP(filament.MCPOptions{Store: oauth.NewMemoryStore(), SignInSecret: []byte(strings.Repeat("s", 32)), User: r.User,
		Providers: []mcp.Provider{r.MCP}})
	g := golaravel.New()
	must(p.Register(g))
	hs := httptest.NewServer(g)
	t.Cleanup(hs.Close)

	annAI := newMCPClient(t, p, hs.URL, ann.ID, "pudding", "read", "write")
	boAI := newMCPClient(t, p, hs.URL, bo.ID, "pudding", "read", "write")
	tools := annAI.list()
	for _, want := range []string{"me", "links_list", "link_create", "referrals_list", "earnings_summary"} {
		if !slices.Contains(tools, want) {
			t.Fatalf("tools %v lack %s", tools, want)
		}
	}
	if tools := newMCPClient(t, p, hs.URL, ann.ID, "pudding", "read").list(); slices.Contains(tools, "link_create") || !slices.Contains(tools, "links_list") {
		t.Fatalf("read-only connection: %v", tools)
	}

	// link_create, then links_list; each affiliate sees only their own
	out := annAI.call("link_create", map[string]any{"code": "ann10", "label": "Stall"})
	if out.Result.IsError || !strings.Contains(out.text(), `"code":"ANN10"`) || !strings.Contains(out.text(), "https://shop.test/r/ANN10") {
		t.Fatalf("link_create: %+v", out)
	}
	if out := boAI.call("link_create", map[string]any{"code": "ANN10"}); !out.Result.IsError {
		t.Fatalf("duplicate code: %s", out.text())
	}
	if out := annAI.call("links_list", nil); !strings.Contains(out.text(), "ANN10") || !strings.Contains(out.text(), `"total":1`) || !strings.Contains(out.text(), "Stall") {
		t.Fatalf("links_list: %s", out.text())
	}
	if out := boAI.call("links_list", nil); strings.Contains(out.text(), "ANN10") || !strings.Contains(out.text(), `"total":0`) {
		t.Fatalf("bo sees ann's links: %s", out.text())
	}
	if out := annAI.call("links_list", map[string]any{"cursor": "x"}); !out.Result.IsError {
		t.Fatalf("bad cursor: %s", out.text())
	}
	// paging
	_, err = m.CreateCode(ctx, ann.ID, "ANN20", "")
	must(err)
	if out := annAI.call("links_list", map[string]any{"limit": 1}); !strings.Contains(out.text(), `"next_cursor":"2"`) || !strings.Contains(out.text(), `"total":2`) {
		t.Fatalf("page 1: %s", out.text())
	}
	if out := annAI.call("links_list", map[string]any{"limit": 1, "cursor": "2"}); strings.Contains(out.text(), "next_cursor") {
		t.Fatalf("page 2: %s", out.text())
	}

	// a sale: the customer shows masked; earnings on hold
	_, err = m.RecordSale(ctx, affiliates.Sale{Ref: "bill-1", CustomerRef: "c1", CustomerName: "Jane Doe", Code: "ANN10", Currency: "USD",
		Lines: []affiliates.SaleLine{{Ref: "1", Qty: 1, Net: 20000}}})
	must(err)
	if out := annAI.call("referrals_list", nil); !strings.Contains(out.text(), "Jane D.") || strings.Contains(out.text(), "Jane Doe") || !strings.Contains(out.text(), `"total":1`) {
		t.Fatalf("referrals_list: %s", out.text())
	}
	if out := boAI.call("referrals_list", nil); strings.Contains(out.text(), "Jane") {
		t.Fatalf("bo sees ann's referrals: %s", out.text())
	}
	out = annAI.call("earnings_summary", nil)
	if !strings.Contains(out.text(), `"currency":"USD"`) || !strings.Contains(out.text(), `"on_hold":"20.00"`) || !strings.Contains(out.text(), `"owed":"0.00"`) ||
		!strings.Contains(out.text(), `"customers":1`) {
		t.Fatalf("earnings_summary: %s", out.text())
	}

	// an applicant waiting for approval gets nothing yet
	if out := newMCPClient(t, p, hs.URL, pat.ID, "pudding", "read").call("links_list", nil); !out.Result.IsError || !strings.Contains(out.text(), "not active") {
		t.Fatalf("pending affiliate: %+v", out)
	}
	// another tenant's token does not reach pudding's affiliate
	if out := newMCPClient(t, p, hs.URL, ann.ID, "cakes", "read").call("links_list", nil); strings.Contains(out.text(), "ANN10") {
		t.Fatalf("cakes token: %s", out.text())
	}
	// a suspended affiliate is refused at once
	_, err = m.Suspend(ctx, ann.ID, "owner", "x")
	must(err)
	if out := annAI.call("links_list", nil); out.Status == 200 && strings.Contains(out.text(), "ANN10") {
		t.Fatalf("suspended affiliate: %+v", out)
	}
}

// staff is a back-office user with plain permissions (no panel roles).
type staff struct {
	filament.PanelUser
	perms []string
}

func (s *staff) HasPermission(p string) bool { return slices.Contains(s.perms, p) }

func TestAdminMCP(t *testing.T) {
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	m := newManager(t, &now)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 0})
	must(err)
	_, err = m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}})
	must(err)
	_, tok, _ := m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann Lee"})
	ann, err := m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	must(err)
	_, err = m.UpdateProfile(ctx, ann.ID, "Ann Lee", affiliates.Profile{Phone: "0771234567"})
	must(err)
	_, tok, _ = m.Invite(ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo Chan"})
	bo, err := m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "bos password"})
	must(err)
	_, err = m.Apply(ctx, affiliates.ApplyRequest{Name: "Pat", Email: "pat@x.test", PasswordHash: "x"})
	must(err)
	_, err = m.CreateCode(ctx, ann.ID, "ANN10", "")
	must(err)
	_, err = m.RecordSale(ctx, affiliates.Sale{Ref: "bill-1", CustomerRef: "c1", CustomerName: "Jane Doe", Code: "ANN10", Currency: "USD",
		Lines: []affiliates.SaleLine{{Ref: "1", Qty: 1, Net: 20000}}})
	must(err)
	_, _ = m.RunDue(ctx)
	_, err = m.RecordPayout(ctx, affiliates.PayoutRequest{AffiliateID: ann.ID, Amount: 1500, Currency: "USD", Method: "cash", Reference: "till 3"})
	must(err)

	users := map[string]*staff{
		"owner":   {PanelUser: filament.PanelUser{ID: "owner", Login: "owner"}, perms: []string{"affiliates.view"}},
		"cashier": {PanelUser: filament.PanelUser{ID: "cashier", Login: "cashier"}},
	}
	load := func(_ *filament.Context, id string) (auth.Authenticatable, error) { return users[id], nil }
	p := filament.NewPanel("app").Path("/app").TokenValidator(func(*filament.Context, string) (auth.Authenticatable, error) { return users["owner"], nil }).
		Tenancy(&filament.TenantConfig{CanAccessTenant: func(*filament.Context, string) bool { return true }})
	r := panels.Admin(p, m)
	payoutsOn := true
	r.Payouts.CanViewAny(func(*filament.Context) bool { return payoutsOn })
	p.MCP(filament.MCPOptions{Store: oauth.NewMemoryStore(), SignInSecret: []byte(strings.Repeat("s", 32)), User: load,
		Providers: []mcp.Provider{r.MCP}})
	g := golaravel.New()
	must(p.Register(g))
	hs := httptest.NewServer(g)
	t.Cleanup(hs.Close)

	owner := newMCPClient(t, p, hs.URL, "owner", "pudding", "read")
	tools := owner.list()
	if !slices.Contains(tools, "affiliates_list") || !slices.Contains(tools, "affiliate_payouts_list") {
		t.Fatalf("owner tools: %v", tools)
	}
	if tools := newMCPClient(t, p, hs.URL, "cashier", "pudding", "read").list(); slices.Contains(tools, "affiliates_list") || slices.Contains(tools, "affiliate_payouts_list") {
		t.Fatalf("cashier without affiliates.view: %v", tools)
	}

	out := owner.call("affiliates_list", nil)
	if out.Result.IsError || !strings.Contains(out.text(), "Ann Lee") || !strings.Contains(out.text(), "Bo Chan") || !strings.Contains(out.text(), `"total":3`) {
		t.Fatalf("affiliates_list: %s", out.text())
	}
	if strings.Contains(out.text(), "0771234567") {
		t.Fatalf("phone reached the AI: %s", out.text())
	}
	if out := owner.call("affiliates_list", map[string]any{"status": "pending"}); !strings.Contains(out.text(), "Pat") || strings.Contains(out.text(), "Ann") {
		t.Fatalf("pending: %s", out.text())
	}
	if out := owner.call("affiliates_list", map[string]any{"search": "bo@"}); !strings.Contains(out.text(), "Bo Chan") || strings.Contains(out.text(), "Ann") {
		t.Fatalf("search: %s", out.text())
	}
	if out := owner.call("affiliates_list", map[string]any{"status": "gone"}); !out.Result.IsError {
		t.Fatalf("bad status: %s", out.text())
	}
	if out := owner.call("affiliates_list", map[string]any{"limit": 2}); !strings.Contains(out.text(), `"next_cursor":"2"`) {
		t.Fatalf("paging: %s", out.text())
	}

	out = owner.call("affiliate_payouts_list", nil)
	if out.Result.IsError || !strings.Contains(out.text(), "Ann Lee") || !strings.Contains(out.text(), "USD 15.00") || !strings.Contains(out.text(), "till 3") {
		t.Fatalf("affiliate_payouts_list: %s", out.text())
	}
	if out := owner.call("affiliate_payouts_list", map[string]any{"affiliate_id": bo.ID}); !strings.Contains(out.text(), `"total":0`) {
		t.Fatalf("bo's payouts: %s", out.text())
	}
	if out := owner.call("affiliate_payouts_list", map[string]any{"affiliate_id": "nope"}); !out.Result.IsError {
		t.Fatalf("unknown affiliate: %s", out.text())
	}
	// the screen's own access check hides the tool
	payoutsOn = false
	if tools := owner.list(); slices.Contains(tools, "affiliate_payouts_list") || !slices.Contains(tools, "affiliates_list") {
		t.Fatalf("payouts screen off: %v", tools)
	}
	if out := owner.call("affiliate_payouts_list", nil); !out.Result.IsError && out.Error == nil {
		t.Fatalf("payouts tool ran with the screen off: %+v", out)
	}
}
