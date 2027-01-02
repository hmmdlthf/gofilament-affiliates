package panels_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

func TestOnboardingAdmin(t *testing.T) {
	a := newApp(t)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	if _, err := a.m.SaveProgram(ctx, affiliates.Program{Name: "Pudding", Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}}); err != nil {
		t.Fatal(err)
	}
	// the agreement, and staff emails on the program
	if code, out := a.call(t, "pudding", "PUT", "affiliate-agreement/agreement", map[string]any{"terms": "Terms for {{name}}"}); code != 200 {
		t.Fatalf("agreement: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "PUT", "affiliate-program/program", map[string]any{"notify_emails": "Owner@pudding.test, ops@pudding.test"}); code != 200 {
		t.Fatalf("program: %d %s", code, out)
	}
	p, _ := a.m.Program(ctx)
	if p.TermsVersion != 1 || len(p.NotifyEmails) != 2 || p.NotifyEmails[0] != "owner@pudding.test" {
		t.Fatalf("program %+v", p)
	}
	// an invitation with a note, listed, resent, cancelled
	if code, out := a.call(t, "pudding", "POST", "affiliates", map[string]any{"email": "bo@x.test", "name": "Bo", "note": "Hi Bo"}); code >= 300 {
		t.Fatalf("invite: %d %s", code, out)
	}
	code, list := a.call(t, "pudding", "GET", "affiliate-invitations", nil)
	if code != 200 || !strings.Contains(list, "bo@x.test") || !strings.Contains(list, "Pending") {
		t.Fatalf("invitations: %d %s", code, list)
	}
	invs, _, _ := a.m.Invites(ctx, "", 1, 10)
	if invs[0].Note != "Hi Bo" {
		t.Fatalf("note %q", invs[0].Note)
	}
	// its link is there to copy, for when the email doesn't arrive
	if got, want := inviteLink(t, a), a.m.InviteLink(invs[0]); got != want {
		t.Fatalf("link %q, want %q", got, want)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-invitations/"+invs[0].ID+"/actions/resend", map[string]any{}); code != 200 {
		t.Fatalf("resend: %d %s", code, out)
	}
	invs, _, _ = a.m.Invites(ctx, "", 1, 10)
	if got, want := inviteLink(t, a), a.m.InviteLink(invs[0]); got != want {
		t.Fatalf("link after resending %q, want %q", got, want)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-invitations/"+invs[0].ID+"/actions/cancel", map[string]any{}); code != 200 {
		t.Fatalf("cancel: %d %s", code, out)
	}
	if i, _, _ := a.m.Invites(ctx, "", 1, 10); i[0].Status != affiliates.InviteRevoked {
		t.Fatalf("not cancelled: %s", i[0].Status)
	}
	if got := inviteLink(t, a); got != "" {
		t.Fatalf("a cancelled invitation still shows its link %q", got)
	}
	// an application needs attention; rejecting it can tell the reason
	ap, err := a.m.Apply(ctx, affiliates.ApplyRequest{Name: "Cy", Email: "cy@x.test"})
	if err != nil {
		t.Fatal(err)
	}
	if code, out := a.call(t, "pudding", "GET", "affiliate-attention", nil); code != 200 || !strings.Contains(out, "cy@x.test") || !strings.Contains(out, "Application") {
		t.Fatalf("attention: %d %s", code, out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliates/"+ap.ID+"/actions/reject", map[string]any{"reason": "no website", "tell": true}); code != 200 {
		t.Fatalf("reject: %d %s", code, out)
	}
	// the record shows the timeline
	if code, out := a.call(t, "pudding", "GET", "affiliates/"+ap.ID, nil); code != 200 || !strings.Contains(out, "Rejected: no website") {
		t.Fatalf("view: %d %s", code, out)
	}
}

// inviteLink is the link the Invitations screen shows for the first one.
func inviteLink(t *testing.T, a *app) string {
	t.Helper()
	code, out := a.call(t, "pudding", "GET", "affiliate-invitations", nil)
	var list struct {
		Data []struct {
			Link string `json:"link"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &list); code != 200 || err != nil || len(list.Data) == 0 {
		t.Fatalf("invitations: %d %v %s", code, err, out)
	}
	return list.Data[0].Link
}

func TestOnboardingPortal(t *testing.T) {
	a := newPortal(t, false)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	if _, err := a.m.SaveProgram(ctx, affiliates.Program{Name: "Pudding", Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 7,
		Terms: "Hello {{name}}, you earn {{commission}}."}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}}); err != nil {
		t.Fatal(err)
	}
	_, tok, _ := a.m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann Lee"})
	ann, err := a.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	token := a.login(t, "pudding", "ann@x.test", "correct horse")
	code, out := a.do("GET", "resources/getting-started", "pudding", token, "")
	if code != 200 || !strings.Contains(out, "Accept the agreement") || !strings.Contains(out, "To do") {
		t.Fatalf("getting started: %d %s", code, out)
	}
	code, out = a.do("GET", "resources/terms/v1", "pudding", token, "")
	if code != 200 || !strings.Contains(out, "Hello Ann Lee, you earn 10% on everything.") {
		t.Fatalf("terms: %d %s", code, out)
	}
	if code, out := a.do("POST", "resources/terms/v1/actions/accept", "pudding", token, "{}"); code != 200 {
		t.Fatalf("accept: %d %s", code, out)
	}
	accs, _ := a.m.Acceptances(ctx, ann.ID)
	if len(accs) != 1 || accs[0].IP != "203.0.113.9" {
		t.Fatalf("acceptances %+v", accs)
	}
	if _, out := a.do("GET", "resources/getting-started", "pudding", token, ""); !strings.Contains(out, "✓ Done") {
		t.Fatalf("after: %s", out)
	}
}
