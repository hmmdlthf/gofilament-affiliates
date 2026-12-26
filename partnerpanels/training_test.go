package partnerpanels_test

import (
	"context"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
)

func TestTrainingCompletesTheStep(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		if _, err := a.m.Approve(ctx, a.p.ID, partners.ApproveRequest{By: "staff", BillingMode: map[partners.Kind]partners.BillingMode{partners.Reseller: partners.PartnerBills}[kind]}); err != nil {
			t.Fatal(err)
		}
		// an employee who may see nothing else still learns
		if _, err := a.m.SaveMember(ctx, a.p.ID, "2", "1", func(x *partners.Member) error { x.Limited = true; return nil }); err != nil {
			t.Fatal(err)
		}
		path := "resources/" + partnerpanels.TrainingSlug
		if out := a.want(200, "2", "GET", path+"/hello", nil); !strings.Contains(out, "Say hello for Rita") || !strings.Contains(out, "Say Acme.") {
			t.Errorf("%s: %s", kind, out)
		}
		a.want(200, "2", "POST", path+"/hello/actions/read", nil)
		if out := a.want(200, "1", "GET", "resources/my-team", nil); !strings.Contains(out, "1 of 2 lessons") || !strings.Contains(out, "Not started") {
			t.Errorf("%s: My team: %s", kind, out)
		}
		if p, _ := a.m.Partner(ctx, a.p.ID); !p.Steps[partners.StepTraining].IsZero() {
			t.Errorf("%s: trained after one lesson", kind)
		}
		a.want(200, "2", "POST", path+"/"+string(kind)+"/actions/answer-"+string(kind), map[string]any{"q_q": "1"})
		p, _ := a.m.Partner(ctx, a.p.ID)
		at := p.Steps[partners.StepTraining]
		if at.IsZero() {
			t.Fatalf("%s: the training step isn't done", kind)
		}
		// the next who finishes changes nothing
		a.want(200, "1", "POST", path+"/hello/actions/read", nil)
		a.want(200, "1", "POST", path+"/"+string(kind)+"/actions/answer-"+string(kind), map[string]any{"q_q": "1"})
		if p, _ := a.m.Partner(ctx, a.p.ID); !p.Steps[partners.StepTraining].Equal(at) {
			t.Errorf("%s: the date of the training moved", kind)
		}
		if _, err := a.m.Suspend(ctx, a.p.ID, "late", "staff"); err != nil {
			t.Fatal(err)
		}
		if code, out := a.do("1", "GET", path, nil); code == 200 && strings.Contains(out, "Say hello") {
			t.Errorf("%s: a suspended partner still has lessons: %s", kind, out)
		}
	}
}
