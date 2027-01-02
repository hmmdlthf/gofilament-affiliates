package panels_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/panels"
	"github.com/hmmdlthf/golaravel/pkg/signing"
)

func withSigning(o *affiliates.Options) { o.Signing = &affiliates.SigningOptions{} }

// program sets up a shop with an affiliate.
func program(t *testing.T, m *affiliates.Manager, terms string) (context.Context, *affiliates.Affiliate) {
	t.Helper()
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	if _, err := m.SaveProgram(ctx, affiliates.Program{Name: "Pudding", Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 7, Terms: terms}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}}); err != nil {
		t.Fatal(err)
	}
	_, tok, _ := m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann Lee"})
	a, err := m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	return ctx, a
}

func signTerms(t *testing.T, m *affiliates.Manager, ctx context.Context, id string, way signing.Way) (*affiliates.Acceptance, *affiliates.SignedPaper) {
	t.Helper()
	a, _ := m.Affiliate(ctx, id)
	text, _, err := m.TermsFor(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	s := &signing.Signature{Way: way, Name: "Ann Lee", DocHash: signing.Hash(text), At: m.Now()}
	if way == signing.Paper {
		s.Files = []signing.File{{Path: "x.pdf", Name: "x.pdf"}}
	}
	acc, paper, err := m.SignTerms(ctx, id, text, s)
	if err != nil {
		t.Fatal(err)
	}
	return acc, paper
}

func has(t *testing.T, what string, code int, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if code != 200 || !strings.Contains(out, w) {
			t.Errorf("%s: %d, no %q in %s", what, code, w, out)
		}
	}
}

func TestAgreementScreens(t *testing.T) {
	a := newApp(t, withSigning)
	ctx, ann := program(t, a.m, "")
	code, out := a.call(t, "pudding", "GET", "affiliate-agreement", nil)
	has(t, "list", code, out, "Not written yet")
	// the ready text is offered, and nobody is asked before it is saved
	code, out = a.call(t, "pudding", "POST", "affiliate-agreement/form/field-action?field=terms&action=fill&id=agreement", map[string]any{})
	has(t, "fill", code, out, "{{shop_details}}")
	if a.m.NeedsTerms(ctx, ann) {
		t.Error("asked before it was saved")
	}
	if code, out := a.call(t, "pudding", "PUT", "affiliate-agreement/agreement", map[string]any{"terms": affiliates.StarterTerms(), "terms_signing": "choice"}); code != 200 {
		t.Fatalf("save: %d %s", code, out)
	}
	// the settings don't touch it
	if code, out := a.call(t, "pudding", "PUT", "affiliate-program/program", map[string]any{"name": "Pudding Shop"}); code != 200 {
		t.Fatalf("settings: %d %s", code, out)
	}
	code, out = a.call(t, "pudding", "GET", "affiliate-agreement", nil)
	has(t, "list", code, out, "Version 1", "0 of 1", "The signer chooses", "/join/sign?")

	_, paper := signTerms(t, a.m, ctx, ann.ID, signing.Paper)
	code, out = a.call(t, "pudding", "GET", "affiliate-signed-papers", nil)
	has(t, "papers", code, out, "To check", "Ann Lee")
	code, out = a.call(t, "pudding", "GET", "affiliate-attention", nil)
	has(t, "attention", code, out, "Signed paper")
	if code, out := a.call(t, "cakes", "POST", "affiliate-signed-papers/"+paper.ID+"/actions/confirm", map[string]any{}); code == 200 {
		t.Errorf("another shop confirmed it: %s", out)
	}
	if code, out := a.call(t, "pudding", "POST", "affiliate-signed-papers/"+paper.ID+"/actions/confirm", map[string]any{}); code != 200 {
		t.Fatalf("confirm: %d %s", code, out)
	}
	code, out = a.call(t, "pudding", "GET", "affiliate-signed-agreements", nil)
	has(t, "signed", code, out, "Signed on paper", "Ann Lee", "/join/sign?")
	accs, _ := a.m.Acceptances(ctx, ann.ID)
	if code, out := a.call(t, "pudding", "POST", "affiliate-signed-agreements/"+accs[0].ID+"/actions/countersign", map[string]any{"name": "The Boss", "role": "Director"}); code != 200 {
		t.Fatalf("countersign: %d %s", code, out)
	}
	code, out = a.call(t, "pudding", "GET", "affiliate-signed-agreements/"+accs[0].ID, nil)
	has(t, "record", code, out, "The Boss, Director", "Text matches its hash")
}

func (a *portal) setup(t *testing.T, token string) (done map[string]bool, out string) {
	t.Helper()
	code, out := a.do("GET", "setup/affiliate-profile", "pudding", token, "")
	var v struct {
		Steps []struct {
			Key  string `json:"key"`
			Done bool   `json:"done"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 200 {
		t.Fatalf("steps: %d %s", code, out)
	}
	done = map[string]bool{}
	for _, s := range v.Steps {
		done[s.Key] = s.Done
	}
	return done, out
}

func TestProfileSteps(t *testing.T) {
	a := newPortal(t, false, func(o *affiliates.Options, p *panels.PortalOptions) { withSigning(o); p.ProfileSteps = true })
	ctx, ann := program(t, a.m, "Hello {{your_details}}")
	token := a.login(t, "pudding", "ann@x.test", "correct horse")
	if code, _ := a.do("GET", "resources/getting-started", "pudding", token, ""); code != 404 {
		t.Errorf("getting started is still there: %d", code)
	}
	done, out := a.setup(t, token)
	if len(done) != 4 || done["contact"] || done["address"] || done["payout"] || done["agreement"] || !strings.Contains(out, "/join/sign?") {
		t.Fatalf("at the start: %s", out)
	}
	post := func(step, body string, want int) {
		t.Helper()
		if code, out := a.do("POST", "setup/affiliate-profile/steps/"+step, "pudding", token, body); code != want {
			t.Errorf("%s: %d %s", step, code, out)
		}
	}
	post("contact", `{"phone":""}`, 422)
	post("contact", `{"phone":"+94 77 123 4567"}`, 200)
	post("address", `{"address":"12 Main Street\nKandy","country":"Sri Lanka"}`, 200)
	post("payout", `{"payout_method":"bank_transfer","payout_account":""}`, 422)
	post("payout", `{"payout_method":"bank_transfer","payout_account":"HNB Kandy 123"}`, 200)
	got, _ := a.m.Affiliate(ctx, ann.ID)
	if got.Name != "Ann Lee" || got.Profile.Phone != "+94 77 123 4567" || got.Profile.Place() != "12 Main Street, Kandy, Sri Lanka" ||
		got.Payout.Method != "bank_transfer" || got.Payout.Details["account"] != "HNB Kandy 123" {
		t.Errorf("saved %+v", got)
	}
	code, out := a.do("GET", "resources/terms", "pudding", token, "")
	has(t, "terms", code, out, "Please read and sign", "/join/sign?")
	code, out = a.do("GET", "resources/terms/v1", "pudding", token, "")
	has(t, "text", code, out, "Hello Ann Lee, 12 Main Street, Kandy, Sri Lanka, ann@x.test, +94 77 123 4567")
	if code, _ := a.do("POST", "resources/terms/v1/actions/accept", "pudding", token, "{}"); code == 200 {
		t.Error("accepted without a signature")
	}
	// a paper on its way is the affiliate's part done
	_, paper := signTerms(t, a.m, ctx, ann.ID, signing.Paper)
	if done, out := a.setup(t, token); !done["agreement"] || !strings.Contains(out, `"percent":100`) {
		t.Errorf("paper sent: %s", out)
	}
	if _, err := a.m.ReturnPaper(ctx, paper.ID, "Blurry", "boss"); err != nil {
		t.Fatal(err)
	}
	code, out = a.do("GET", "resources/terms", "pudding", token, "")
	has(t, "sent back", code, out, "Sent back", "Blurry")
	signTerms(t, a.m, ctx, ann.ID, signing.Typed)
	code, out = a.do("GET", "resources/terms", "pudding", token, "")
	has(t, "signed", code, out, "Signed")
	// a new version: the one they signed stays readable
	prog, _ := a.m.Program(ctx)
	prog.Terms = "New text"
	if _, err := a.m.SaveProgram(ctx, *prog); err != nil {
		t.Fatal(err)
	}
	code, out = a.do("GET", "resources/terms", "pudding", token, "")
	has(t, "versions", code, out, "version 2", "Earlier version", "version 1")
	if done, _ := a.setup(t, token); done["agreement"] {
		t.Error("the new version isn't asked")
	}
}

// Without a page to sign on, the last step has the text and a switch.
func TestProfileStepsWithAButton(t *testing.T) {
	a := newPortal(t, false, func(_ *affiliates.Options, p *panels.PortalOptions) { p.ProfileSteps = true })
	ctx, ann := program(t, a.m, "Hello {{name}}")
	token := a.login(t, "pudding", "ann@x.test", "correct horse")
	code, out := a.do("GET", "setup/affiliate-profile/steps/agreement/form", "pudding", token, "")
	has(t, "form", code, out, "Hello Ann Lee")
	if code, _ := a.do("POST", "setup/affiliate-profile/steps/agreement", "pudding", token, `{"accept":false,"version":"1"}`); code != 422 {
		t.Errorf("not accepted: %d", code)
	}
	if code, out := a.do("POST", "setup/affiliate-profile/steps/agreement", "pudding", token, `{"accept":true,"version":"1"}`); code != 200 {
		t.Errorf("accepted: %d %s", code, out)
	}
	if accs, _ := a.m.Acceptances(ctx, ann.ID); len(accs) != 1 || accs[0].IP == "" {
		t.Errorf("acceptances %+v", accs)
	}
	// without an agreement there is no step
	prog, _ := a.m.Program(ctx)
	prog.Terms = ""
	_, _ = a.m.SaveProgram(ctx, *prog)
	if done, _ := a.setup(t, token); len(done) != 3 {
		t.Errorf("steps %v", done)
	}
}
