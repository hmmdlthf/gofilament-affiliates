package partnerpanels_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/brandstudio"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/golaravel/gofilament/pkg/panelthemes"
	"github.com/golaravel/gofilament/pkg/payroll"
	"github.com/golaravel/gofilament/pkg/saleskit"
	"github.com/golaravel/gofilament/pkg/support"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	"github.com/hmmdlthf/golaravel/pkg/books"
	"github.com/hmmdlthf/golaravel/pkg/brandkit"
	"github.com/hmmdlthf/golaravel/pkg/campaigns"
	gcontext "github.com/hmmdlthf/golaravel/pkg/context"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	"github.com/hmmdlthf/golaravel/pkg/landing"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
	salaries "github.com/hmmdlthf/golaravel/pkg/payroll"
	"github.com/hmmdlthf/golaravel/pkg/records"
	texts "github.com/hmmdlthf/golaravel/pkg/saleskit"
	lessons "github.com/hmmdlthf/golaravel/pkg/training"
)

// noBilling has no customers, plans or subscriptions.
type noBilling struct{ billing.Service }

func (noBilling) Invoices() *invoice.Manager { return invoice.New(invoice.Options{}) }
func (noBilling) Payments() *payment.Manager {
	return payment.NewManager(payment.Options{Registry: payment.NewRegistry(), BaseURL: "https://app.test"})
}

func (noBilling) BeforeRenewal(func(context.Context, *billing.Subscription)) {}
func (noBilling) UsePricer(billing.PriceFunc)                                {}
func (noBilling) Plans(context.Context) ([]*billing.Plan, error)             { return nil, nil }
func (noBilling) Prices(context.Context, string) ([]*billing.Price, error)   { return nil, nil }

func (noBilling) LiveSubscription(context.Context, string) (*billing.Subscription, error) {
	return nil, billing.ErrNotFound
}

// noDesigns is an empty brand studio.
type noDesigns struct{ brandstudio.Store }

// teamApp is a partner panel whose user is the bearer token: "1" owns it.
type teamApp struct {
	t     *testing.T
	app   *golaravel.Engine
	m     *partners.Manager
	p     *partners.Partner
	team  *partnerpanels.Team
	opts  partnerpanels.AgentOptions
	panel *filament.Panel
	users []partnerpanels.TeamUser
	sent  []string
	leads *talks.Leads
	demos partnerpanels.DemoOptions
	chat  *support.Service
	asks  *partnerpanels.Questions
	told  []string
	links *campaigns.Campaigns
	later *time.Duration // how far the clock is ahead
}

func newTeamApp(t *testing.T, kind partners.Kind) *teamApp {
	t.Helper()
	a := &teamApp{t: t, later: new(time.Duration), users: []partnerpanels.TeamUser{
		{ID: "1", Name: "Olive", Email: "olive@partner.test", Owner: true, Active: true},
		{ID: "2", Name: "Ed", Email: "ed@partner.test", Active: true},
	}}
	ctx := context.Background()
	var err error
	a.m, err = partners.New(partners.Options{Store: partners.NewMemoryStore(), LinkKey: []byte("k"), BaseURL: "https://app.test",
		Billing: noBilling{}, Ledger: ledger.New(ledger.Options{}), Now: func() time.Time { return time.Now().Add(*a.later) },
		Config: partners.Config{Agents: true, Resellers: true, Distributors: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.UpdateSettings(ctx, func(s *partners.Settings) error {
		s.Join = map[partners.Kind]partners.JoinMode{kind: partners.JoinOpen}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if a.p, err = a.m.Apply(ctx, partners.Application{Kind: kind, Name: "Rita", Email: "rita@partner.test", Country: "gb"}); err != nil {
		t.Fatal(err)
	}
	partnerOf := func(*filament.Context) (*partners.Partner, error) {
		pt, err := a.m.Partner(ctx, a.p.ID)
		if pt != nil {
			pt.TenantID = "org" // the brand studio's account
		}
		return pt, err
	}
	user := func(id string) *partnerpanels.TeamUser {
		for i := range a.users {
			if a.users[i].ID == id {
				return &a.users[i]
			}
		}
		return nil
	}
	a.team, err = partnerpanels.NewTeam(a.m, partnerpanels.TeamOptions{
		PartnerOf: partnerOf,
		Users:     func(*filament.Context) ([]partnerpanels.TeamUser, error) { return slices.Clone(a.users), nil },
		Add: func(_ *filament.Context, u partnerpanels.NewTeamUser) (string, error) {
			if u.Email == "ed@partner.test" {
				return "", &forms.ValidationError{Errors: map[string]string{"email": "already used"}}
			}
			a.users = append(a.users, partnerpanels.TeamUser{ID: "3", Name: u.Name, Email: u.Email, Active: true})
			return "3", nil
		},
		Update: func(_ *filament.Context, id, name, email string) error {
			user(id).Name, user(id).Email = name, email
			return nil
		},
		SetActive: func(_ *filament.Context, id string, on bool) error { user(id).Active = on; return nil },
		SendLink:  func(_ *filament.Context, id string) error { a.sent = append(a.sent, id); return nil },
		IsOwner:   func(c *filament.Context) bool { return c.User() != nil && c.User().GetAuthIdentifier() == "1" },
		Areas:     []partnerpanels.TeamArea{{Key: "books", Label: "Accounting", Slugs: []string{"books"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := salaries.New(salaries.Options{Store: &salaries.MemoryStore{}, Books: books.New(books.Options{Ledger: ledger.New(ledger.Options{Tenancy: true}),
		Chart: func(string) []books.Account { return books.WithAccounts(books.DefaultChart(), salaries.Accounts()...) }}),
		Rules: func(context.Context, string) salaries.Rules { return salaries.SriLanka() },
		Earned: func(ctx context.Context, owner string) ([]salaries.Earning, error) {
			return a.opts.Goals.Goals.Earned(ctx, owner)
		},
		Unpaid: func(ctx context.Context, owner, month string) (map[string]float64, error) {
			return a.opts.Plan.Planner.UnpaidDays(ctx, owner, month)
		}})
	if err != nil {
		t.Fatal(err)
	}
	if a.leads, err = talks.New(talks.Options{Store: &talks.MemoryStore{}, Now: func() time.Time { return time.Now().Add(*a.later) }}); err != nil {
		t.Fatal(err)
	}
	// the app's own rule for the studio lets nobody but the owner in
	owner := func(c *filament.Context) bool { return c.User() != nil && c.User().GetAuthIdentifier() == "1" }
	only := brandstudio.Access{CanView: owner, CanManage: owner}
	a.demos = partnerpanels.DemoOptions{Make: func(context.Context, string, string) error { return nil },
		List: func(context.Context, string) ([]partnerpanels.Demo, error) { return nil, nil }}
	a.chat = support.NewService(support.NewMemorySupportStore())
	a.asks, err = partnerpanels.NewQuestions(a.m, partnerpanels.QuestionOptions{Service: a.chat, PassTo: "ops", PassName: "Acme", Panels: []string{"shop"},
		Customer: func(_ context.Context, id string) string { return "Shop " + id },
		Skip:     func(_ context.Context, t *support.Ticket) bool { return t.UserKey == "delegate" },
		OnNew: func(_ context.Context, p *partners.Partner, t *support.Ticket) {
			a.told = append(a.told, p.Name+" "+t.ID)
		}})
	if err != nil {
		t.Fatal(err)
	}
	a.links = campaigns.New(&records.MemoryStore{})
	marketing, err := partnerpanels.NewMarketing(a.m, partnerpanels.MarketingOptions{Campaigns: a.links, Leads: a.leads,
		Address: func(_ context.Context, p *partners.Partner) (string, error) {
			return "https://" + p.TenantID + ".app.test/start", nil
		},
		Pages: &partnerpanels.PageOptions{
			Brief: func(_ context.Context, v *partnerpanels.Visit) (landing.Brief, error) {
				return landing.Brief{Name: v.Seller.Partner.Name, What: v.Subject.Name}, nil
			},
			Look: func(_ context.Context, p *partners.Partner, id string, staff bool) (string, error) {
				return fmt.Sprintf("https://%s.app.test/look/%s?staff=%v", p.TenantID, id, staff), nil
			},
			Front: func(context.Context, *partners.Partner) string { return "www.partner.test" },
			TakenDown: func(_ context.Context, p *partners.Partner, x *campaigns.Own) {
				a.told = append(a.told, p.Name+": "+x.Reason)
			},
		},
		Selling: partnerpanels.SellingOptions{Subjects: func(_ context.Context, s partnerpanels.Seller) ([]partnerpanels.Subject, error) {
			out := []partnerpanels.Subject{{ID: "app", Name: "Acme"}, {ID: "cafe", Name: "For cafés"}}
			if s.Partner.Kind == partners.Distributor {
				out = append([]partnerpanels.Subject{{ID: "join", Name: "Become a reseller", Resellers: true}}, out...)
			}
			return out, nil
		}}})
	if err != nil {
		t.Fatal(err)
	}
	a.opts = partnerpanels.AgentOptions{Team: a.team, Questions: a.asks, PartnerOf: partnerOf, Studio: &brandstudio.Config{
		Store: noDesigns{}, Key: []byte("k"), FilesURL: "/files", Seals: only, Papers: only, BusinessDetails: only, Marketing: only,
		Items:        partnerpanels.SellingItems(a.m, partnerpanels.SellingOptions{}),
		SaveBusiness: func(*filament.Context, string, brandkit.Business) error { return nil }},
		Leads: &leads.Config{Leads: a.leads}, Marketing: marketing, Weekly: true, LeadMessages: &partnerpanels.LeadMessageOptions{},
		SalesKit: &partnerpanels.SalesKitOptions{Demos: &a.demos, Kit: texts.New(&records.MemoryStore{}),
			Ready: func(_ context.Context, s partnerpanels.Seller) ([]saleskit.Item, error) {
				return []saleskit.Item{{ID: "hello", Kind: saleskit.KindMessage, Title: "First hello", Text: "{name} sells {app}.\n{link}"},
					{ID: "deck", Kind: "Presentation", Title: "For shops", Link: "https://app.test/deck/" + s.Partner.ID}}, nil
			},
			Values:       func(context.Context, partnerpanels.Seller) map[string]string { return map[string]string{"app": "Acme"} },
			Placeholders: []saleskit.Placeholder{{Name: "app", Means: "the name of the product"}}},
		Training: &partnerpanels.TrainingOptions{Training: lessons.New(&records.MemoryStore{}), Lessons: func(k partners.Kind) []lessons.Lesson {
			return []lessons.Lesson{{ID: "hello", Title: "Say hello for {name}", Parts: []lessons.Part{{Title: "First", Text: "Say {app}."}}},
				{ID: string(k), Title: "For " + string(k), Parts: []lessons.Part{{Title: "First", Text: "Read."}},
					Questions: []lessons.Question{{ID: "q", Ask: "Ready?", Options: []string{"No", "Yes"}, Right: 1, Why: "You are."}}}}
		}, Values: func(context.Context, *partners.Partner) map[string]string { return map[string]string{"app": "Acme"} }},
		Salaries: &payroll.Config{Payroll: pr, Key: []byte("k"), FilesURL: "/payslips"},
		Sales:    a.salesConfig(),
		Costs:    a.costsConfig(),
		Devices:  a.devicesConfig(),
		Goals:    a.goalsConfig(),
		Plan:     a.planConfig(),
		Themes:   &partnerpanels.ThemeOptions{Themes: panelthemes.New(nil), Seasons: &panelthemes.Seasons{}}}
	a.panel = filament.NewPanel("partner").Path("/p").TokenValidator(func(_ *filament.Context, token string) (auth.Authenticatable, error) {
		if u := user(token); u == nil || !u.Active {
			return nil, errors.New("unauthenticated")
		}
		return &filament.PanelUser{ID: token, Login: token}, nil
	})
	a.panel.Page(filament.FlutterPage("books", "Books")).Page(filament.FlutterPage("other", "Other"))
	switch kind {
	case partners.Agent:
		partnerpanels.Agent(a.panel, a.m, a.opts)
	case partners.Reseller:
		partnerpanels.Reseller(a.panel, a.m, a.opts)
	case partners.Distributor:
		partnerpanels.Distributor(a.panel, a.m, a.opts)
	}
	a.app = golaravel.New()
	if err := a.panel.Register(a.app); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *teamApp) do(user, method, path string, body any) (int, string) {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, "http://example.com/p/api/"+path, strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+user)
	rec := httptest.NewRecorder()
	a.app.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (a *teamApp) want(code int, user, method, path string, body any) string {
	a.t.Helper()
	got, out := a.do(user, method, path, body)
	if got != code {
		a.t.Fatalf("%s %s as %s: got %d, want %d: %s", method, path, user, got, code, out)
	}
	return out
}

func TestTeamScreen(t *testing.T) {
	a := newTeamApp(t, partners.Reseller)
	const team = "resources/my-team"
	// before anything is decided everyone uses every screen, but My team
	a.want(200, "2", "GET", "resources/partner-commissions", nil)
	a.want(403, "2", "GET", team, nil)
	a.want(403, "2", "PUT", team+"/2", map[string]any{"name": "Ed", "email": "ed@partner.test", "area_earnings": "change"})
	if out := a.want(200, "1", "GET", team, nil); !strings.Contains(out, "Everything (owner)") || !strings.Contains(out, "Everything but salaries and this list") {
		t.Fatal(out)
	}

	// a new employee, who gets a link to choose a password
	sam := map[string]any{"name": "Sam", "email": "sam@partner.test", "title": "Sales", "area_customers": "change", "area_questions": "none", "area_shops": "none", "area_papers": "see", "area_leads": "none", "area_sales-kit": "none", "area_marketing": "none", "area_salaries": "none", "area_sales": "none", "area_costs": "none", "area_devices": "none", "area_seals": "none",
		"area_prices": "none", "area_earnings": "see", "area_program": "none", "area_books": "none"}
	if code, out := a.do("1", "POST", team, sam); code >= 300 {
		t.Fatal(code, out)
	}
	if len(a.sent) != 1 || a.sent[0] != "3" {
		t.Fatalf("links sent: %v", a.sent)
	}
	if out := a.want(200, "1", "GET", team, nil); !strings.Contains(out, "Customers, Earnings (only see)") {
		t.Fatal(out)
	}
	if out := a.want(200, "1", "GET", team+"/3", nil); !strings.Contains(out, `"area_earnings":"see"`) || !strings.Contains(out, `"area_shops":"none"`) {
		t.Fatal(out)
	}
	a.want(200, "3", "GET", "resources/partner-customers", nil)
	a.want(200, "3", "GET", "resources/partner-commissions", nil)
	a.want(403, "3", "GET", "resources/partner-program", nil)
	a.want(403, "3", "GET", "resources/partner-access", nil)
	a.want(403, "3", "GET", team, nil)
	menu := a.want(200, "3", "GET", "schema", nil)
	for slug, shown := range map[string]bool{"partner-customers": true, "partner-commissions": true, "partner-program": false,
		"my-team": false, "books": false, "other": false} {
		if strings.Contains(menu, `"slug":"`+slug+`"`) != shown {
			t.Errorf("%s in Sam's panel: want %v", slug, shown)
		}
	}

	// refused input reaches the field, and nothing is saved
	if code, out := a.do("1", "POST", team, map[string]any{"name": "Two", "email": "ed@partner.test", "area_customers": "none", "area_questions": "none", "area_shops": "none", "area_papers": "see", "area_leads": "none", "area_sales-kit": "none", "area_marketing": "none", "area_salaries": "none", "area_sales": "none", "area_costs": "none", "area_devices": "none", "area_seals": "none",
		"area_prices": "none", "area_earnings": "none", "area_program": "none", "area_books": "none"}); code != 422 || !strings.Contains(out, "already used") {
		t.Fatal(code, out)
	}

	// changing, stopping, and letting back in
	sam["area_program"], sam["name"] = "see", "Samira"
	a.want(200, "1", "PUT", team+"/3", sam)
	a.want(200, "3", "GET", "resources/partner-program", nil)
	if a.users[2].Name != "Samira" {
		t.Fatalf("name: %+v", a.users[2])
	}
	a.want(200, "1", "POST", team+"/3/actions/stop", map[string]any{})
	a.want(401, "3", "GET", "resources/partner-customers", nil)
	if x, _ := a.m.Member(context.Background(), a.p.ID, "3"); x == nil || !x.Off {
		t.Fatalf("stopped member: %+v", x)
	}
	a.want(200, "1", "POST", team+"/3/actions/restore", map[string]any{})
	a.want(200, "3", "GET", "resources/partner-customers", nil)

	// nobody changes an owner here
	if code, _ := a.do("1", "PUT", team+"/1", sam); code < 400 {
		t.Fatal("an owner was changed")
	}
	if code, _ := a.do("1", "POST", team+"/1/actions/stop", map[string]any{}); code < 400 || !a.users[0].Active {
		t.Fatal("an owner was stopped")
	}
}

// Every screen of a partner panel belongs to an area: one that doesn't would
// be hidden from everybody but the owner.
func TestTeamAreasCoverScreens(t *testing.T) {
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		if _, err := a.m.SaveMember(context.Background(), a.p.ID, "2", "1", func(x *partners.Member) error {
			x.Limited = true
			for _, k := range []string{partnerpanels.AreaCustomers, partnerpanels.AreaPrices, partnerpanels.AreaEarnings, partnerpanels.AreaProgram,
				partnerpanels.AreaPapers, partnerpanels.AreaSeals, partnerpanels.AreaSalaries, partnerpanels.AreaSales, partnerpanels.AreaCosts, partnerpanels.AreaDevices, partnerpanels.AreaLeads, partnerpanels.AreaSalesKit, partnerpanels.AreaMarketing, partnerpanels.AreaQuestions, partners.AreaShops, "books"} {
				x.Areas[k] = partners.AreaChange
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		ctx := filamentContext(t, "2")
		n := 0
		for _, r := range a.panel.GetResources() {
			n++
			if want := r.Slug() != partnerpanels.TeamSlug; (a.panel.AccessTo(ctx, r.Slug()) == filament.ScreenFull) != want {
				t.Errorf("%s: may a member with every area use %s? want %v", kind, r.Slug(), want)
			}
		}
		if n < 8 {
			t.Errorf("%s: only %d screens", kind, n)
		}
	}
}

// The owner's choice counts in the brand studio, not the app's own rule.
func TestTeamStudio(t *testing.T) {
	a := newTeamApp(t, partners.Reseller)
	may := func(user, slug string) (see, change bool) {
		see = a.panel.AccessTo(filamentContext(t, user), slug) != filament.ScreenHidden
		for _, r := range a.panel.GetResources() {
			if v, ok := r.(interface {
				CanViewAnyRecords(*filament.Context) bool
			}); ok && r.Slug() == slug {
				see = see && v.CanViewAnyRecords(filamentContext(t, user))
			}
		}
		code, out := a.do(user, "POST", "resources/"+slug, map[string]any{}) // 422: they may, but nothing is filled in
		if code != 403 && code != 422 {
			t.Fatalf("%s as %s: %d %s", slug, user, code, out)
		}
		return see, code == 422
	}
	check := func(user, slug string, wantSee, wantChange bool) {
		t.Helper()
		if see, change := may(user, slug); see != wantSee || change != wantChange {
			t.Errorf("user %s on %s: sees %v, changes %v; want %v, %v", user, slug, see, change, wantSee, wantChange)
		}
	}
	decide := func(papers, seals partners.AreaLevel) {
		t.Helper()
		if _, err := a.m.SaveMember(context.Background(), a.p.ID, "2", "1", func(x *partners.Member) error {
			x.Limited = true
			x.Areas[partnerpanels.AreaPapers], x.Areas[partnerpanels.AreaSeals] = papers, seals
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check("1", brandstudio.SlugSeals, true, true)
	check("2", brandstudio.SlugPapers, false, false) // nobody decided: the app's rule
	decide(partners.AreaChange, partners.AreaNone)
	check("2", brandstudio.SlugPapers, true, true)
	check("2", brandstudio.SlugSeals, false, false)
	check("2", brandstudio.SlugMarketing, false, false)
	if _, err := a.m.SaveMember(context.Background(), a.p.ID, "2", "1", func(x *partners.Member) error {
		x.Areas[partnerpanels.AreaMarketing] = partners.AreaChange
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check("2", brandstudio.SlugMarketing, true, true)
	decide(partners.AreaNone, partners.AreaSee)
	check("2", brandstudio.SlugPapers, false, false)
	check("2", brandstudio.SlugSeals, true, false)
}

// Salaries are the owner's, and the members' they were given to; everyone
// on the payroll has their own payslips.
func TestTeamSalaries(t *testing.T) {
	a := newTeamApp(t, partners.Distributor)
	const people, mine = "resources/" + payroll.SlugPeople, "resources/" + payroll.SlugMine
	ed := map[string]any{"name": "Ed", "user_id": "2", "per": "month", "pay": 100000, "currency": "LKR", "contributions": true, "taxed": true}
	a.want(403, "2", "GET", mine, nil) // not on the payroll
	a.want(201, "1", "POST", people, ed)
	a.want(200, "1", "POST", "resources/payslips/actions/make", map[string]any{"month": time.Now().Format("2006-01")})
	check := func(see, change bool) {
		t.Helper()
		for _, slug := range payroll.Slugs() {
			if code, out := a.do("2", "GET", "resources/"+slug, nil); (code == 200) != see {
				t.Errorf("Ed on %s: %d %s", slug, code, out)
			}
		}
		if code, out := a.do("2", "POST", people, map[string]any{}); (code == 422) != change || !change && code != 403 {
			t.Errorf("Ed changes salaries: %d %s", code, out)
		}
		if out := a.want(200, "2", "GET", mine, nil); !strings.Contains(out, `"total":0`) { // drafts aren't shown
			t.Error(out)
		}
	}
	check(false, false) // nobody decided about Ed
	for _, l := range []partners.AreaLevel{partners.AreaNone, partners.AreaSee, partners.AreaChange} {
		if _, err := a.m.SaveMember(context.Background(), a.p.ID, "2", "1", func(x *partners.Member) error {
			x.Limited, x.Areas[partnerpanels.AreaSalaries] = true, l
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		check(l.Sees(), l.Changes())
	}
}

func TestTeamTools(t *testing.T) {
	for kind, make := range map[partners.Kind]func(*partners.Manager, partnerpanels.AgentOptions, ...partnerpanels.ToolOptions) mcp.Provider{
		partners.Agent: partnerpanels.AgentTools, partners.Reseller: partnerpanels.ResellerTools, partners.Distributor: partnerpanels.DistributorTools,
	} {
		a := newTeamApp(t, kind)
		set := make(a.m, a.opts).(mcp.Set)
		// everyone has their own day plan
		plan := []string{"plan_add", "plan_done", "plan_move"}
		allowed := func(user string) (read, write []string) {
			c := &mcp.Caller{Values: map[string]any{"filament.ctx": filamentContext(t, user)}}
			for _, tool := range set.Tools {
				if tool.Allow(context.Background(), c) {
					if tool.Annotations.ReadOnly {
						read = append(read, tool.Name)
					} else {
						write = append(write, tool.Name)
					}
				}
			}
			return
		}
		or, ow := allowed("1")
		if len(or) == 0 {
			t.Fatalf("%s: the owner has no tools", kind)
		}
		decide := func(l partners.AreaLevel) {
			if _, err := a.m.SaveMember(context.Background(), a.p.ID, "2", "1", func(x *partners.Member) error {
				x.Limited = true
				for _, k := range []string{partnerpanels.AreaCustomers, partnerpanels.AreaEarnings, partnerpanels.AreaLeads, partnerpanels.AreaSalesKit, partnerpanels.AreaMarketing, partners.AreaShops} {
					x.Areas[k] = l
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		decide(partners.AreaChange) // every tool has an area
		if r, w := allowed("2"); !slices.Equal(r, or) || !slices.Equal(w, ow) {
			t.Errorf("%s: a member with every area has %v %v, the owner %v %v", kind, r, w, or, ow)
		}
		decide(partners.AreaSee)
		if r, w := allowed("2"); !slices.Equal(r, or) || !slices.Equal(w, plan) {
			t.Errorf("%s: a member who only sees has %v %v", kind, r, w)
		}
		decide(partners.AreaNone)
		if r, w := allowed("2"); !slices.Equal(r, []string{"plan_list"}) || !slices.Equal(w, plan) {
			t.Errorf("%s: a member without areas has %v %v", kind, r, w)
		}
	}
}

func filamentContext(t *testing.T, user string) *filament.Context {
	t.Helper()
	gc := gcontext.NewContext()
	gc.Request = httptest.NewRequest("GET", "/", nil)
	gc.Set(auth.ContextUserKey, auth.Authenticatable(&filament.PanelUser{ID: user, Login: user}))
	return filament.NewContext(gc, nil)
}
