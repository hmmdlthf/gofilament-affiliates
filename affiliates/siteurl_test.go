package affiliates_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/hmmdlthf/golaravel/pkg/events"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
)

// An app that serves each tenant on its own host gives affiliates links to
// their own shop, not to the app's address.
func TestLinksOnEachTenantsOwnSite(t *testing.T) {
	ev := events.NewDispatcher()
	var active affiliates.Event
	ev.Listen("affiliates.affiliate.active", func(p any) error { active, _ = p.(affiliates.Event); return nil })
	m, err := affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{Tenancy: true}),
		LinkKey: []byte("k"), BaseURL: "https://app.test", PortalURL: "/affiliate", Events: ev,
		SiteURL: func(tenantID string) string {
			if tenantID == "unknown" {
				return ""
			}
			return "https://" + tenantID + ".app.test/"
		},
		Scope: func(ctx context.Context, r *http.Request) context.Context {
			return affiliates.ForTenant(ctx, r.Header.Get("X-Tenant"))
		}})
	ok(t, err)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	inv, tok, err := m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann"})
	ok(t, err)
	eq(t, "invitation", m.InviteLink(inv), "https://pudding.app.test/join?invite="+tok)
	a, err := m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "a long password"})
	ok(t, err)
	c, err := m.CreateCode(ctx, a.ID, "ANN10", "")
	ok(t, err)
	eq(t, "code link", m.CodeLink(c), "https://pudding.app.test/r/ANN10")
	eq(t, "event link", active.Link, "https://pudding.app.test/r/"+active.Code)
	kit, err := m.SalesKit(ctx, a.ID, "ANN10")
	ok(t, err)
	eq(t, "sales kit link", kit.Link, "https://pudding.app.test/r/ANN10")
	eq(t, "sign-in", m.SignInURL("pudding"), "https://pudding.app.test/affiliate")
	eq(t, "application page", m.JoinURL("pudding"), "https://pudding.app.test/join")
	eq(t, "a tenant without a site", m.JoinURL("unknown"), "https://app.test/join")

	app := golaravel.New()
	m.Routes(app.Router)
	visit := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("X-Tenant", "pudding")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec.Header().Get("Location")
	}
	eq(t, "landing", visit("/r/ANN10"), "https://pudding.app.test")
	eq(t, "to", visit("/r/ANN10?to=/menu"), "https://pudding.app.test/menu")
}

// Sales earn nothing without a commission plan, so the business is told as
// soon as it has someone to pay.
func TestNoCommissionPlanNeedsAttention(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		ctx := affiliates.ForTenant(context.Background(), "pudding")
		missing := func(name string, want bool) {
			t.Helper()
			got, err := e.m.MissingPlan(ctx)
			ok(t, err)
			eq(t, name, got, want)
			items, err := e.m.NeedsAttention(ctx)
			ok(t, err)
			listed := false
			for _, i := range items {
				listed = listed || i.Kind == "no_plan" && strings.Contains(i.Text, "earn nothing")
			}
			eq(t, name+" (attention)", listed, want)
		}
		missing("nobody yet", false)
		_, tok, err := e.m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann"})
		ok(t, err)
		missing("someone invited", true)
		a, err := e.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "a long password"})
		ok(t, err)
		missing("an affiliate", true)
		p, err := e.m.SavePlan(ctx, affiliates.Plan{Name: "Ann's", Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}})
		ok(t, err)
		if !p.Default {
			_, err = e.m.SetPlan(ctx, a.ID, p.ID)
			ok(t, err)
		}
		missing("they have a plan of their own", false)
		p.Default = true
		_, err = e.m.SavePlan(ctx, *p)
		ok(t, err)
		_, err = e.m.Apply(affiliates.ForTenant(ctx, "pudding"), affiliates.ApplyRequest{Name: "Bo", Email: "bo@x.test"})
		_ = err // the program is by invitation; a default plan covers everyone anyway
		missing("a default plan", false)
	})
}
