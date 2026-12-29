package panels_test

import (
	"context"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

// The sign-up link is on the sign-in screen only while the program takes
// applications.
func TestPortalSignUpFollowsTheProgram(t *testing.T) {
	a := newPortal(t, true)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	offered := func() bool {
		t.Helper()
		code, out := a.do("GET", "boot", "pudding", "", "")
		if code != 200 {
			t.Fatalf("boot: %d %s", code, out)
		}
		return strings.Contains(out, `"registration":true`)
	}
	if offered() {
		t.Fatal("a program by invitation only offers sign-up")
	}
	if _, err := a.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinBoth}); err != nil {
		t.Fatal(err)
	}
	if !offered() {
		t.Fatal("an open program doesn't offer sign-up")
	}
}

// The business sees where its affiliates sign in and apply, and is warned
// while it has affiliates but no commission plan.
func TestAdminAddressesAndPlanWarning(t *testing.T) {
	a := newApp(t)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	_, out := a.call(t, "pudding", "GET", "affiliate-program", nil)
	if !strings.Contains(out, `"sign_in_url":"https://shop.test/affiliate"`) || strings.Contains(out, "/join") {
		t.Fatalf("by invitation: %s", out)
	}
	if _, err := a.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinOpen}); err != nil {
		t.Fatal(err)
	}
	if _, out = a.call(t, "pudding", "GET", "affiliate-program", nil); !strings.Contains(out, `"join_url":"https://shop.test/join"`) {
		t.Fatalf("open: %s", out)
	}

	const warning = "Your affiliates earn nothing yet"
	if out := a.dashboard(t, "pudding"); strings.Contains(out, warning) {
		t.Fatalf("warned with no affiliates: %s", out)
	}
	if _, _, err := a.m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test"}); err != nil {
		t.Fatal(err)
	}
	if out := a.dashboard(t, "pudding"); !strings.Contains(out, warning) {
		t.Fatalf("no warning: %s", out)
	}
	if _, out := a.call(t, "pudding", "GET", "affiliate-attention", nil); !strings.Contains(out, "Commission plan") {
		t.Fatalf("attention: %s", out)
	}
	if _, err := a.m.SavePlan(ctx, affiliates.Plan{Name: "S", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}}); err != nil {
		t.Fatal(err)
	}
	if out := a.dashboard(t, "pudding"); strings.Contains(out, warning) {
		t.Fatalf("still warned: %s", out)
	}
}
