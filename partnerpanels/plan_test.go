package partnerpanels_test

import (
	"context"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/planner"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	days "github.com/hmmdlthf/golaravel/pkg/planner"
	"github.com/hmmdlthf/golaravel/pkg/records"
)

func (a *teamApp) planConfig() *planner.Config {
	d, err := days.New(days.Options{Store: &records.MemoryStore{}, Also: partnerpanels.PlanSources(a.m, a.leads)})
	if err != nil {
		a.t.Fatal(err)
	}
	return &planner.Config{Planner: d}
}

const (
	dayPlan = "resources/" + planner.SlugPlan
	myLeave = "resources/" + planner.SlugMine
	leave   = "resources/" + planner.SlugLeave
)

// Ed may use nothing but his own day; the owner plans for everyone.
func TestDayPlan(t *testing.T) {
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := newTeamApp(t, kind)
		ctx, d := context.Background(), a.opts.Plan.Planner
		today := d.Today(0)
		a.limit(partners.AreaNone)
		if _, err := a.leads.Add(ctx, "org", talks.Lead{Name: "Kandy Tech", UserID: "2", NextAt: today}, "Ed"); err != nil {
			t.Fatal(err)
		}
		a.want(201, "1", "POST", dayPlan, map[string]any{"title": "Fix the printer", "kind": "visit", "day": today, "user_id": "2"})
		a.want(201, "1", "POST", dayPlan, map[string]any{"title": "Pay the rent", "kind": "task", "day": today, "user_id": "1"})
		a.has(a.want(200, "1", "GET", dayPlan, nil), "Kandy Tech", "Fix the printer", "Pay the rent")
		out := a.want(200, "2", "GET", dayPlan, nil)
		a.has(out, "Fix the printer")
		a.hasNot(out, "Pay the rent", "Kandy Tech") // he may not see leads
		a.has(a.want(200, "2", "GET", "widgets", nil), "Your day", "Fix the printer")
		a.want(201, "2", "POST", dayPlan, map[string]any{"title": "Buy cables", "kind": "task", "day": today, "user_id": "1"})
		a.has(a.want(200, "2", "GET", dayPlan, nil), "Buy cables")

		// leave: Ed asks, only the owner says yes, and it is off his salary
		a.want(403, "2", "GET", leave, nil)
		a.want(403, "1", "GET", myLeave, nil)
		month := time.Now().UTC().Format("2006-01")
		a.want(201, "1", "POST", "resources/salaries", map[string]any{"name": "Ed", "user_id": "2", "per": "month", "pay": 100000, "currency": "LKR"})
		a.want(200, "1", "POST", "resources/payslips/actions/make", map[string]any{"month": month})
		a.want(201, "2", "POST", myLeave, map[string]any{"type": "unpaid", "from": month + "-01", "to": month + "-02"})
		a.has(a.want(200, "1", "GET", leave, nil), `"name":"Ed"`, "Waiting")
		list, err := d.Leaves(ctx, "org")
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		a.has(a.want(200, "1", "GET", "resources/payslips", nil), "LKR 100,000.00")
		a.want(200, "1", "POST", leave+"/"+list[0].ID+"/actions/approve", map[string]any{})
		a.hasNot(a.want(200, "1", "GET", "resources/payslips", nil), `"net":"LKR 100,000.00"`)
		a.has(a.want(200, "2", "GET", myLeave, nil), "Approved")

		// what Ed still has to do goes to the owner
		a.want(200, "1", "POST", "resources/my-team/2/actions/hand_over", map[string]any{"to": "1"})
		a.hasNot(a.want(200, "2", "GET", dayPlan, nil), "Fix the printer")
	}
}

// Customers and leads to get back to are on the plan of who looks after them,
// and what is written down there is kept where they are.
func TestDayPlanFollowUps(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Reseller)
	a.ready()
	a.live(a.p.ID, "org", "")
	today := a.opts.Plan.Planner.Today(0)
	var ids []string
	for _, s := range []string{"shop-1", "shop-2"} {
		at, err := a.m.AttributeManual(ctx, s, a.p.ID, "staff")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, at.ID)
		if _, err := a.m.UpdateJourney(ctx, a.p.ID, at.ID, func(c *partners.JourneyCard) error {
			c.NextAt, _ = time.Parse(time.DateOnly, today)
			c.UserID = map[string]string{"shop-1": "2", "shop-2": "1"}[s]
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	lead, err := a.leads.Add(ctx, "org", talks.Lead{Name: "Kandy Tech", UserID: "2", NextAt: today}, "Ed")
	if err != nil {
		t.Fatal(err)
	}
	a.want(200, "1", "PUT", "resources/my-team/2", everything("own"))
	out := a.want(200, "2", "GET", dayPlan, nil)
	a.has(out, "Kandy Tech", ids[0], `"what":"Lead"`, `"what":"Customer"`)
	a.hasNot(out, ids[1])
	a.has(a.want(200, "1", "GET", dayPlan, nil), ids[0], ids[1], "Kandy Tech")
	shop, other := dayPlan+"/customer:"+ids[0], dayPlan+"/customer:"+ids[1]
	a.want(404, "2", "POST", other+"/actions/move", map[string]any{"day": "2099-01-01"})
	a.want(200, "2", "POST", shop+"/actions/move", map[string]any{"day": "2099-01-01"})
	a.want(200, "2", "POST", shop+"/actions/follow", map[string]any{"result": "They like it", "next": "2099-02-01"})
	j, err := a.m.Journey(ctx, a.p.ID, ids[0])
	if err != nil || j.Card.NextAt.Format(time.DateOnly) != "2099-02-01" {
		t.Fatal(j, err)
	}
	a.has(j.Card.Note, "They like it")
	a.want(200, "2", "POST", dayPlan+"/lead:"+lead.ID+"/actions/follow", map[string]any{"result": "Not now"})
	if lead, err = a.leads.Lead(ctx, "org", lead.ID); err != nil || lead.NextAt != "" || lead.Log[0].Text != "Not now" || lead.Log[0].By != "Ed" {
		t.Fatal(lead, err)
	}

	// who may only look can't change it there either
	data := everything("own")
	data["area_customers"] = "see"
	a.want(200, "1", "PUT", "resources/my-team/2", data)
	a.want(409, "2", "POST", shop+"/actions/move", map[string]any{"day": "2099-01-01"})

	// AI apps
	tools := partnerpanels.ResellerTools(a.m, a.opts).(mcp.Set)
	as := func(user, tool string, args mcp.Args) string {
		t.Helper()
		return a.toolAs(user, tools, tool, args)
	}
	a.has(as("2", "plan_add", mcp.Args{"what": "Call the bank", "day": today, "kind": "call"}), "Call the bank")
	a.has(as("2", "plan_add", mcp.Args{"what": "Call the bank", "day": "soon"}), "Nothing was changed")
	out = as("2", "plan_list", mcp.Args{})
	a.has(out, "Call the bank", `"mine":true`, `"who":"Ed"`, `"total":1`)
	a.hasNot(as("1", "plan_list", mcp.Args{"mine": true}), "Call the bank")
	a.has(as("2", "plan_done", mcp.Args{"id": "customer:" + ids[1], "result": "x"}), "not on the plan")
	list, err := a.opts.Plan.Planner.Tasks(ctx, "org")
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	a.has(as("2", "plan_move", mcp.Args{"id": "task:" + list[0].ID, "day": "2099-01-05", "time": "09:00"}), "2099-01-05")
	a.has(as("2", "plan_done", mcp.Args{"id": "task:" + list[0].ID, "result": "Paid"}), "true")
	a.has(as("2", "plan_list", mcp.Args{"done": true}), "Paid", `"done_by":"Ed"`)

	// the morning's list, once
	if _, err := a.opts.Plan.Planner.Add(ctx, "org", days.Task{Title: "Bring the scanner", Day: today, UserID: "2"}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for range 2 {
		if err := partnerpanels.RemindPlan(ctx, a.m, a.opts.Plan.Planner, func(_ *partners.Partner, by map[string][]days.Item) { n += len(by["2"]) }); err != nil {
			t.Fatal(err)
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
}
