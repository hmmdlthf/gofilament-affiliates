package partnerpanels_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/support"
)

// A reseller who turned it on gets its own customers' new questions, and
// GoPOS or whoever runs the platform everything else and what waits too long.
func TestResellerAnswersFirst(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Reseller)
	a.asks.Attach(func(context.Context, *support.Ticket) string { return "ops" })
	if _, err := a.m.UpdateSettings(ctx, func(s *partners.Settings) error {
		s.Steps = map[partners.Kind][]partners.Step{partners.Reseller: {{Key: partners.StepTraining, Label: "Training", Required: false}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff"}); err != nil {
		t.Fatal(err)
	}
	p, err := a.m.UpdatePartner(ctx, a.p.ID, "staff", func(p *partners.Partner) error { p.TenantID = "org"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != partners.Active {
		t.Fatalf("the reseller is %s", p.Status)
	}
	at, err := a.m.AttributeManual(ctx, "shop-1", p.ID, "staff")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(id, tenant, panel, user string) string {
		t.Helper()
		if err := a.chat.Store().CreateTicket(ctx, &support.Ticket{ID: id, TenantID: tenant, PanelID: panel, UserKey: user, Subject: "About " + id}); err != nil {
			t.Fatal(err)
		}
		if err := a.chat.EscalateToLive(ctx, id, "asked"); err != nil {
			t.Fatal(err)
		}
		tk, _ := a.chat.Store().GetTicket(ctx, id)
		return tk.TargetPanel
	}
	target := func(id string) string {
		tk, _ := a.chat.Store().GetTicket(ctx, id)
		return tk.TargetPanel
	}
	const path = "resources/" + support.InboxSlug
	if got := ask("OFF", "shop-1", "shop", "u"); got != "ops" {
		t.Fatalf("it is off, but went to %s", got)
	}

	// only who may change the program turns it on
	if _, err := a.m.SaveMember(ctx, p.ID, "2", "1", func(x *partners.Member) error {
		x.Limited, x.Areas = true, map[string]partners.AreaLevel{"questions": partners.AreaChange}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, out := a.do("2", "POST", path+"/actions/who", map[string]any{"who": "you"}); code == 200 {
		t.Fatalf("an employee turned it on: %s", out)
	}
	a.want(200, "1", "POST", path+"/actions/who", map[string]any{"who": "you"})

	for _, x := range []struct{ id, tenant, panel, user, want string }{
		{"OWN", "shop-1", "shop", "u", "partner:org"}, {"OTHER", "shop-2", "shop", "u", "ops"},
		{"PANEL", "shop-1", "affiliate", "u", "ops"}, {"DELEGATE", "shop-1", "shop", "delegate", "ops"},
	} {
		if got := ask(x.id, x.tenant, x.panel, x.user); got != x.want {
			t.Errorf("%s went to %s, want %s", x.id, got, x.want)
		}
	}
	if len(a.told) != 1 || a.told[0] != "Rita OWN" {
		t.Errorf("told: %v", a.told)
	}
	if tk, _ := a.chat.Store().GetTicket(ctx, "OWN"); tk.Messages[len(tk.Messages)-1].Content != "Rita will answer here." {
		t.Errorf("the customer is told: %+v", tk.Messages)
	}
	out := a.want(200, "2", "GET", path, nil)
	if !strings.Contains(out, "About OWN") || strings.Contains(out, "OFF") || strings.Contains(out, "OTHER") {
		t.Fatalf("the reseller's list: %s", out)
	}
	a.want(200, "2", "POST", path+"/OWN/actions/reply", map[string]any{"message": "Hello"})

	// only see: reading, not answering; without the area nothing
	level := func(l partners.AreaLevel) {
		if _, err := a.m.SaveMember(ctx, p.ID, "2", "1", func(x *partners.Member) error { x.Areas = map[string]partners.AreaLevel{"questions": l}; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	level(partners.AreaSee)
	a.want(200, "2", "GET", path+"/OWN", nil)
	for _, act := range []string{"reply", "pass", "solved"} {
		if code, _ := a.do("2", "POST", path+"/OWN/actions/"+act, map[string]any{"message": "x"}); code == 200 {
			t.Errorf("who only sees may %s", act)
		}
	}
	level(partners.AreaNone)
	a.want(403, "2", "GET", path, nil)
	if code, out := a.do("2", "GET", path+"/OWN", nil); code == 200 {
		t.Errorf("without the area: %s", out)
	}

	// answered questions stay, late ones move on
	if n, err := a.asks.Sweep(ctx); n != 0 || err != nil {
		t.Fatalf("passed on %d: %v", n, err)
	}
	ask("LATE", "shop-1", "shop", "u")
	tk, _ := a.chat.Store().GetTicket(ctx, "LATE")
	old := time.Now().Add(-25 * time.Hour)
	tk.EscalatedAt = &old
	for i := range tk.Messages {
		tk.Messages[i].CreatedAt = old
	}
	if err := a.chat.Store().UpdateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	if n, err := a.asks.Sweep(ctx); n != 1 || err != nil || target("LATE") != "ops" || target("OWN") != "partner:org" {
		t.Fatalf("passed on %d: %v, LATE is with %s", n, err, target("LATE"))
	}

	// turned off: open questions go to the platform at once
	a.want(200, "1", "POST", path+"/actions/who", map[string]any{"who": "platform"})
	if got := target("OWN"); got != "ops" {
		t.Errorf("turned off, but still with %s", got)
	}
	a.want(200, "1", "POST", path+"/actions/who", map[string]any{"who": "you"})

	// a customer who leaves
	ask("LEFT", "shop-1", "shop", "u")
	if _, err := a.m.EndAttribution(ctx, at.ID, "left"); err != nil {
		t.Fatal(err)
	}
	if n, _ := a.asks.Sweep(ctx); n > 1 {
		t.Errorf("passed on %d", n)
	}
	if got := ask("AFTER", "shop-1", "shop", "u"); got != "ops" {
		t.Errorf("no longer its customer, but went to %s", got)
	}
}
