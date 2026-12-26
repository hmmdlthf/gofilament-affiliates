package partnerpanels_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
)

func TestDemosAreThePartnersOwn(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff", BillingMode: map[partners.Kind]partners.BillingMode{partners.Reseller: partners.PartnerBills}[kind]}); err != nil {
			t.Fatal(err)
		}
		state := partnerpanels.DemoNone
		a.demos.List = func(_ context.Context, account string) ([]partnerpanels.Demo, error) {
			return []partnerpanels.Demo{{Key: "cafe", Title: "Café", Note: account, State: state, Link: "https://cafe.test", User: "demo", Password: "secret-1"}}, nil
		}
		a.demos.Make = func(_ context.Context, account, key string) error {
			if account != "org" || key != "cafe" {
				t.Errorf("%s: makes %s of %s", kind, key, account)
			}
			if state == partnerpanels.DemoMaking {
				return partnerpanels.ErrDemoBusy
			}
			state = partnerpanels.DemoMaking
			return nil
		}
		path := "resources/" + partnerpanels.DemosSlug
		list := func(user string) string {
			t.Helper()
			code, out := a.do(user, "GET", path, nil)
			if code != 200 {
				t.Fatalf("%s: %d %v", kind, code, out)
			}
			return fmt.Sprint(out)
		}
		if got := list("1"); !strings.Contains(got, "Not made yet") || strings.Contains(got, "secret-1") {
			t.Errorf("%s: before it is made: %s", kind, got)
		}

		// who only sees the kit makes nothing
		if _, err := a.m.SaveMember(ctx, a.p.ID, "2", "1", func(x *partners.Member) error {
			x.Limited, x.Areas[partnerpanels.AreaSalesKit] = true, partners.AreaSee
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if code, _ := a.do("2", "POST", path+"/cafe/actions/make", map[string]any{}); code < 400 || state != partnerpanels.DemoNone {
			t.Errorf("%s: an employee who only sees makes a demo: %d", kind, code)
		}
		if code, out := a.do("1", "POST", path+"/cafe/actions/make", map[string]any{}); code != 200 || state != partnerpanels.DemoMaking {
			t.Fatalf("%s: %d %v", kind, code, out)
		}
		if got := list("2"); !strings.Contains(got, "Being made") {
			t.Errorf("%s: %s", kind, got)
		}
		state = partnerpanels.DemoReady
		if got := list("2"); !strings.Contains(got, "secret-1") || !strings.Contains(got, "Try it yourself") {
			t.Errorf("%s: ready: %s", kind, got)
		}

		if code, _ := a.do("2", "POST", path+"/cafe/actions/fresh", map[string]any{}); code < 400 || state != partnerpanels.DemoReady {
			t.Errorf("%s: an employee who only sees starts it fresh: %d", kind, code)
		}

		if _, err := a.m.Suspend(ctx, a.p.ID, "late", "staff"); err != nil {
			t.Fatal(err)
		}
		if code, out := a.do("1", "GET", path, nil); code == 200 && strings.Contains(fmt.Sprint(out), "secret-1") {
			t.Errorf("%s: a suspended partner still has demos: %v", kind, out)
		}
	}
}
