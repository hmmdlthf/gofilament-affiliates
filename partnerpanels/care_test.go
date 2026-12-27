package partnerpanels_test

import (
	"context"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/support"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// everything is what the owner sends for Ed on My team: everything, and which
// customers.
func everything(which string) map[string]any {
	data := map[string]any{"name": "Ed", "email": "ed@partner.test", "own_only": which}
	for _, k := range []string{"customers", "questions", "shops", "papers", "leads", "sales-kit", "marketing", "salaries", "sales", "costs", "devices", "seals",
		"prices", "earnings", "program", "books"} {
		data["area_"+k] = "change"
	}
	return data
}

func (a *teamApp) hasNot(out string, words ...string) {
	a.t.Helper()
	for _, w := range words {
		if strings.Contains(out, w) {
			a.t.Fatalf("%q in %s", w, out)
		}
	}
}

// ready lets the partner work as soon as it is approved.
func (a *teamApp) ready() {
	a.t.Helper()
	if _, err := a.m.UpdateSettings(context.Background(), func(s *partners.Settings) error {
		steps := []partners.Step{{Key: partners.StepTraining, Label: "Training"}}
		s.Steps = map[partners.Kind][]partners.Step{partners.Reseller: steps, partners.Distributor: steps}
		return nil
	}); err != nil {
		a.t.Fatal(err)
	}
}

func TestOwnCustomersOnly(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Reseller)
	a.ready()
	a.live(a.p.ID, "org", "")
	a.asks.Attach(func(context.Context, *support.Ticket) string { return "ops" })
	const questions = "resources/" + support.InboxSlug
	a.want(200, "1", "POST", questions+"/actions/who", map[string]any{"who": "you"})
	var ids []string
	for _, s := range []string{"shop-1", "shop-2"} {
		at, err := a.m.AttributeManual(ctx, s, a.p.ID, "staff")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, at.ID)
		if err := a.chat.Store().CreateTicket(ctx, &support.Ticket{ID: "Q-" + s, TenantID: s, PanelID: "shop", UserKey: "u", Subject: "Help " + s}); err != nil {
			t.Fatal(err)
		}
		if err := a.chat.EscalateToLive(ctx, "Q-"+s, "asked"); err != nil {
			t.Fatal(err)
		}
	}
	const team, onboarding = "resources/my-team/2", "resources/" + partnerpanels.CustomerOnboardingSlug
	a.has(a.want(200, "2", "GET", onboarding, nil), ids[0], ids[1])

	a.want(200, "1", "PUT", team, everything("own"))
	a.has(a.want(200, "1", "GET", team, nil), `"own_only":"own"`, "Only their own customers")
	a.hasNot(a.want(200, "2", "GET", onboarding, nil), ids[0], ids[1])

	// the owner puts Ed in charge of one; Ed can't take the other, or give his away
	card := map[string]any{"note": "Call on Monday", "in_charge": "2", "next_at": "", "done_steps": []string{}}
	a.want(200, "1", "PUT", onboarding+"/"+ids[0], card)
	out := a.want(200, "2", "GET", onboarding, nil)
	a.has(out, ids[0], `"owner":"Ed"`)
	a.hasNot(out, ids[1])
	card["in_charge"] = "1"
	a.want(422, "2", "PUT", onboarding+"/"+ids[0], card)
	card["in_charge"] = ""
	a.want(200, "2", "PUT", onboarding+"/"+ids[0], card)
	a.has(a.want(200, "2", "GET", onboarding+"/"+ids[0], nil), `"in_charge":"2"`)
	a.want(404, "2", "GET", onboarding+"/"+ids[1], nil)
	if code, out := a.do("2", "PUT", onboarding+"/"+ids[1], card); code < 400 {
		t.Fatal("changed someone else's customer", out)
	}
	for _, slug := range []string{"partner-customers", partnerpanels.HealthSlug} {
		out := a.want(200, "2", "GET", "resources/"+slug, nil)
		a.has(out, `"total":1`)
		a.has(a.want(200, "1", "GET", "resources/"+slug, nil), `"total":2`)
	}
	out = a.want(200, "2", "GET", questions, nil)
	a.has(out, "Help shop-1")
	a.hasNot(out, "Help shop-2")
	a.want(404, "2", "GET", questions+"/Q-shop-2", nil)
	if code, out := a.do("2", "POST", questions+"/Q-shop-2/actions/reply", map[string]any{"message": "Hi"}); code < 400 {
		t.Fatal("answered someone else's customer", out)
	}
	a.want(403, "2", "GET", "resources/partner-transfers", nil)
	a.want(200, "1", "GET", "resources/partner-transfers", nil)

	// AI apps, as Ed and as the owner
	tools := partnerpanels.ResellerTools(a.m, a.opts).(mcp.Set)
	as := func(user, tool string, args mcp.Args) string {
		t.Helper()
		return a.toolAs(user, tools, tool, args)
	}
	for _, tool := range []string{"onboarding_list", "health_list", "customers_list"} {
		a.has(as("1", tool, mcp.Args{}), `"total":2`)
		a.has(as("2", tool, mcp.Args{}), `"total":1`)
	}
	a.has(as("2", "customers_get", mcp.Args{"workspace": "shop-2"}), "not one of your customers")

	// Ed leaves: his customer and open lead go to the owner
	lead, err := a.leads.Add(ctx, "org", talks.Lead{Name: "Hot lead", UserID: "2"}, "Ed")
	if err != nil {
		t.Fatal(err)
	}
	const over = team + "/actions/hand_over"
	a.want(422, "1", "POST", over, map[string]any{"to": "2"})
	a.want(200, "1", "POST", over, map[string]any{"to": "1"})
	a.hasNot(a.want(200, "2", "GET", onboarding, nil), ids[0])
	if l, err := a.leads.Lead(ctx, "org", lead.ID); err != nil || l.UserID != "1" {
		t.Fatalf("the lead: %+v %v", l, err)
	}
	a.want(200, "1", "PUT", team, everything("all"))
	a.has(a.want(200, "2", "GET", onboarding, nil), ids[0], ids[1])
}

func TestOwnResellersOnly(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Distributor)
	a.ready()
	a.live(a.p.ID, "org", "")
	ann, ben := a.joins(partners.Reseller, "Ann", a.p.ID), a.joins(partners.Reseller, "Ben", a.p.ID)
	a.want(200, "1", "PUT", "resources/my-team/2", everything("own"))
	a.want(200, "1", "POST", "resources/my-resellers/"+ann.ID+"/actions/in_charge", map[string]any{"in_charge": "2"})
	if code, out := a.do("2", "POST", "resources/my-resellers/"+ann.ID+"/actions/in_charge", map[string]any{"in_charge": "1"}); code < 400 {
		t.Fatal("Ed gave a reseller away", out)
	}
	for _, slug := range []string{"my-resellers", partnerpanels.ResellerResultsSlug, partnerpanels.ResellerOnboardingSlug} {
		out := a.want(200, "2", "GET", "resources/"+slug, nil)
		a.has(out, "Ann")
		a.hasNot(out, "Ben")
		a.want(404, "2", "GET", "resources/"+slug+"/"+ben.ID, nil)
	}
	for _, slug := range []string{partnerpanels.ResellerNewsSlug, "reseller-statements", "partner-price-lists"} {
		a.want(403, "2", "GET", "resources/"+slug, nil)
	}
	if code, _ := a.do("2", "PUT", "resources/"+partnerpanels.ResellerResultsSlug+"/"+ben.ID, map[string]any{"target_customers": "3"}); code < 400 {
		t.Fatal("a target for someone else's reseller")
	}
	// who invites a reseller looks after it
	if code, out := a.do("2", "POST", "resources/my-resellers", map[string]any{"email": "cid@r.test", "name": "Cid", "billing_mode": ""}); code >= 300 {
		t.Fatal(code, out)
	}
	a.has(a.want(200, "2", "GET", "resources/"+partnerpanels.ResellerOnboardingSlug, nil), "Cid", "Ann")
	c, err := a.m.CareOf(ctx, a.p.ID, "2")
	if err != nil || !c.Has(ann.ID) || c.Has(ben.ID) {
		t.Fatal(c, err)
	}
}
