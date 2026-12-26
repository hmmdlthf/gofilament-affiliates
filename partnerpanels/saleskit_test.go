package partnerpanels_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
)

func TestSalesKitIsThePartnersOwn(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff", BillingMode: map[partners.Kind]partners.BillingMode{partners.Reseller: partners.PartnerBills}[kind]}); err != nil {
			t.Fatal(err)
		}
		path := "resources/" + partnerpanels.SalesKitSlug
		get := func(user string, words ...string) string {
			t.Helper()
			code, out := a.do(user, "GET", path, nil)
			got := fmt.Sprint(out)
			if code != 200 {
				t.Fatalf("%s: %d %s", kind, code, got)
			}
			for _, w := range words {
				if !strings.Contains(got, w) {
					t.Errorf("%s: no %q in %s", kind, w, got)
				}
			}
			return got
		}
		get("1", "Rita sells Acme.", "https://app.test/deck/"+a.p.ID)
		if code, out := a.do("1", "POST", path, map[string]any{"title": "Mine", "text": "Ayubowan from {name}"}); code != 201 {
			t.Fatalf("%s: %d %v", kind, code, out)
		}
		get("1", "Ayubowan from Rita")

		// an employee who may see it uses the messages and writes none
		if _, err := a.m.SaveMember(ctx, a.p.ID, "2", "1", func(x *partners.Member) error {
			x.Limited, x.Areas[partnerpanels.AreaSalesKit] = true, partners.AreaSee
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		get("2", "Ayubowan from Rita")
		if code, _ := a.do("2", "POST", path, map[string]any{"title": "Mine", "text": "Text"}); code != 403 {
			t.Errorf("%s: an employee who only sees writes: %d", kind, code)
		}

		if _, err := a.m.Suspend(ctx, a.p.ID, "late", "staff"); err != nil {
			t.Fatal(err)
		}
		if code, out := a.do("1", "GET", path, nil); code == 200 && strings.Contains(fmt.Sprint(out), "Acme") {
			t.Errorf("%s: a suspended partner still has a kit: %v", kind, out)
		}
	}
}
