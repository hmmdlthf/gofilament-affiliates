package partnerpanels_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/goals"
	selling "github.com/hmmdlthf/golaravel/pkg/goals"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/records"
)

func (a *teamApp) goalsConfig() *goals.Config {
	g, err := selling.New(selling.Options{Store: &records.MemoryStore{}, Sales: selling.WonLeads(a.leads, nil)})
	if err != nil {
		a.t.Fatal(err)
	}
	return &goals.Config{Goals: g, Currency: func(*filament.Context) string { return "LKR" }}
}

// An employee wins a lead: it counts for their goal, their commission is on
// the next payslip, and they see only their own.
func TestGoalsScreens(t *testing.T) {
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		ctx, month := context.Background(), time.Now().UTC().Format("2006-01")
		const team, mine = "resources/" + goals.SlugGoals, "resources/" + goals.SlugMine
		if out := a.want(200, "1", "GET", team, nil); !strings.Contains(out, "No goal yet") || !strings.Contains(out, `"total":2`) {
			t.Fatalf("%s: %s", kind, out)
		}
		a.want(403, "2", "GET", team, nil)
		a.want(403, "2", "GET", mine, nil)
		a.want(200, "1", "PUT", team+"/"+month+".2", map[string]any{"goal": 1, "each": 2000, "rate": 10, "bonus": 500, "from": month})
		lead, err := a.leads.Add(ctx, "org", talks.Lead{Name: "Lanka Hardware", UserID: "2", Value: 10_000_00, Currency: "LKR"}, "Ed")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.leads.Update(ctx, "org", lead.ID, "Ed", func(l *talks.Lead) error { l.Stage = talks.StageWon; return nil }); err != nil {
			t.Fatal(err)
		}
		if out := a.want(200, "1", "GET", team, nil); !strings.Contains(out, "Not on the payroll") || !strings.Contains(out, "LKR 3,500.00") {
			t.Fatalf("%s: %s", kind, out)
		}
		if out := a.want(200, "2", "GET", mine, nil); !strings.Contains(out, "1 of 1") || !strings.Contains(out, "Reached") {
			t.Fatalf("%s: %s", kind, out)
		}
		a.want(201, "1", "POST", "resources/salaries", map[string]any{"name": "Ed", "user_id": "2", "per": "month", "pay": 100000, "currency": "LKR", "contributions": true, "taxed": true})
		a.want(200, "1", "POST", "resources/payslips/actions/make", map[string]any{"month": month})
		if out := a.want(200, "1", "GET", "resources/payslips", nil); !strings.Contains(out, "LKR 103,500.00") {
			t.Fatalf("%s: the payslip: %s", kind, out)
		}
		if out := a.want(200, "1", "GET", team, nil); !strings.Contains(out, "By itself") {
			t.Fatalf("%s: %s", kind, out)
		}
	}
}
