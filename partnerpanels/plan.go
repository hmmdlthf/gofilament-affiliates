package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/planner"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	days "github.com/hmmdlthf/golaravel/pkg/planner"

	talks "github.com/hmmdlthf/golaravel/pkg/leads"
)

// The day plan: what everyone in a partner's team does today and in the days
// after, with the leads and customers to get back to, and their leave. The
// owner of a plan is the partner's org (TenantID).

// Keys of what PlanSources bring, up to ":".
const (
	planLead     = "lead"
	planCustomer = "customer"
)

// PlanSources are what a partner's plan has besides its tasks
// (days.Options.Also): the leads and the customers (a distributor's:
// resellers) somebody wants to get back to. l may be nil.
func PlanSources(m *partners.Manager, l *talks.Leads) []days.Source {
	out := []days.Source{func(ctx context.Context, owner string) ([]days.Item, error) {
		p, err := m.PartnerByTenant(ctx, owner)
		if errors.Is(err, partners.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		list, err := m.FollowUps(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		var out []days.Item
		for _, j := range list {
			title := "Get back to " + j.Name
			if j.Next != "" {
				title += ": " + j.Next
			}
			out = append(out, days.Item{Key: planCustomer + ":" + j.ID, Kind: days.FollowUp, Title: title, Day: j.Card.NextAt.Format(time.DateOnly),
				UserID: j.Card.UserID, About: j.Name, Note: j.Card.Note})
		}
		return out, nil
	}}
	if l != nil {
		out = append(out, days.LeadFollowUps(l))
	}
	return out
}

// planScreens configures a partner's day plan (nil without
// AgentOptions.Plan).
func planScreens(m *partners.Manager, o AgentOptions, kind partners.Kind) *planner.Screens {
	if o.Plan == nil {
		return nil
	}
	cfg := *o.Plan
	cfg.Group = cmp.Or(cfg.Group, o.NavigationGroup, "My day")
	cfg.Owner = func(ctx *filament.Context) string {
		pt, err := o.PartnerOf(ctx)
		if err != nil {
			return ""
		}
		return pt.TenantID
	}
	t := o.Team
	// a member the owner limited sees what they do themselves
	cfg.SeesAll = func(ctx *filament.Context) bool { return !t.Limited(ctx) }
	cfg.Shows = func(ctx *filament.Context) func(days.Item) bool {
		leads, customers, care := t.Level(ctx, AreaLeads).Sees(), t.Level(ctx, AreaCustomers).Sees(), o.care(ctx)
		return func(x days.Item) bool {
			switch source, id, _ := strings.Cut(x.Key, ":"); source {
			case planLead:
				return leads
			case planCustomer:
				return customers && care.Has(id)
			}
			return true
		}
	}
	if t != nil {
		// whoever works for the partner, whatever else they may use
		cfg.CanAsk = func(ctx *filament.Context) bool {
			a := t.access(ctx)
			return !a.owner && !a.failed && (a.member == nil || !a.member.Off)
		}
		cfg.SeesLeave = func(ctx *filament.Context) bool { return t.Private(ctx, AreaSalaries).Sees() }
		cfg.CanDecide = func(ctx *filament.Context) bool { return t.Private(ctx, AreaSalaries).Changes() }
		if cfg.Users == nil {
			cfg.Users = func(ctx *filament.Context) ([]planner.User, error) {
				list, err := t.people(ctx)
				out := make([]planner.User, len(list))
				for i, c := range list {
					out[i] = planner.User{ID: c.UserID, Name: c.Name}
				}
				return out, err
			}
		}
		if cfg.UserName == nil {
			cfg.UserName = t.nameOf
		}
	}
	if cfg.Customers == nil {
		l := leadScreens(m, o, kind)
		cfg.Customers = func(ctx *filament.Context) ([]planner.Customer, error) {
			pt, err := o.PartnerOf(ctx)
			if err != nil {
				return nil, err
			}
			return planCustomers(ctx, m, o, pt, l)
		}
	}
	who := "Customer"
	if kind == partners.Distributor {
		who = "Reseller"
	}
	may := func(ctx *filament.Context, area string) error {
		if !t.Level(ctx, area).Changes() {
			return filament.ActionConflict("You can look at this, but not change it.")
		}
		return nil
	}
	others := map[string]planner.Other{planCustomer: {Label: who,
		Done: func(ctx *filament.Context, id, text, next string) error {
			return customerFollowUp(ctx, m, o, may, id, text, next)
		},
		Move: func(ctx *filament.Context, id, day string) error {
			return customerFollowUp(ctx, m, o, may, id, "", day)
		}}}
	if o.Leads != nil {
		others[planLead] = leadFollowUps(o, may, cfg.Owner)
	}
	for k, x := range cfg.Others {
		others[k] = x
	}
	cfg.Others = others
	s, err := planner.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	return s
}

func customerFollowUp(ctx *filament.Context, m *partners.Manager, o AgentOptions, may func(*filament.Context, string) error, id, text, next string) error {
	if err := may(ctx, AreaCustomers); err != nil {
		return err
	}
	p, err := o.PartnerOf(ctx)
	if err != nil {
		return errNoPartner
	}
	var at time.Time
	if next != "" {
		if at, err = time.Parse(time.DateOnly, next); err != nil {
			return pFieldErr("next", errors.New("choose a day"))
		}
	}
	return pErr(m.FollowUp(ctx.GoContext(), p.ID, id, text, at))
}

func leadFollowUps(o AgentOptions, may func(*filament.Context, string) error, owner func(*filament.Context) string) planner.Other {
	l := o.Leads.Leads
	name := func(ctx *filament.Context) string {
		if o.Team == nil {
			return actor(ctx.GoContext())
		}
		return o.Team.nameOf(ctx)
	}
	explain := func(err error) error {
		var f *talks.FieldError
		switch {
		case errors.As(err, &f):
			field := map[string]string{"text": "result", "next_at": "next"}[f.Field]
			return pFieldErr(cmp.Or(field, "result"), errors.New(f.Message))
		case errors.Is(err, talks.ErrNotFound):
			return filament.ErrRecordNotFound
		}
		return err
	}
	set := func(ctx *filament.Context, id string, fn func(*talks.Lead)) error {
		_, err := l.Update(ctx.GoContext(), owner(ctx), id, name(ctx), func(x *talks.Lead) error { fn(x); return nil })
		return explain(err)
	}
	return planner.Other{Label: "Lead",
		Done: func(ctx *filament.Context, id, text, next string) error {
			if err := may(ctx, AreaLeads); err != nil {
				return err
			}
			x, err := l.Note(ctx.GoContext(), owner(ctx), id, name(ctx), "", text, next)
			if err != nil || next != "" || x.NextAt == "" {
				return explain(err)
			}
			return set(ctx, id, func(x *talks.Lead) { x.NextAt, x.Next = "", "" }) // it was for a later day
		},
		Move: func(ctx *filament.Context, id, day string) error {
			if err := may(ctx, AreaLeads); err != nil {
				return err
			}
			return set(ctx, id, func(x *talks.Lead) { x.NextAt = day })
		}}
}

// planCustomers are who a task can be about: the ones on the partner's
// papers, and an agent's customers by the name the agent sees.
func planCustomers(ctx *filament.Context, m *partners.Manager, o AgentOptions, p *partners.Partner, l *LeadScreens) ([]planner.Customer, error) {
	var out []planner.Customer
	if !o.Team.Level(ctx, AreaCustomers).Sees() {
		p = &partners.Partner{Kind: ""} // only leads, which look after themselves
	}
	list, err := saleCustomers(ctx, m, o, p, l)
	for _, c := range list {
		x := planner.Customer{Key: c.ID, Name: c.Name, Phone: c.Phone, Place: strings.Join(strings.Fields(c.Address), " ")}
		if c.Group != "Customer" {
			x.Name += " (" + strings.ToLower(c.Group) + ")"
		}
		out = append(out, x)
	}
	if p.Kind == partners.Agent {
		attrs, _, err2 := o.attributions(ctx, m, partners.AttributionQuery{PartnerID: p.ID, Live: true})
		err = errors.Join(err, err2)
		for _, a := range attrs {
			if a.CustomerLabel != "" {
				out = append(out, planner.Customer{Key: saleCustomer + a.TenantID, Name: a.CustomerLabel})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b planner.Customer) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, err
}

// addPlan adds the day plan and leave to a partner's panel, with everyone's
// own day on the dashboard.
func addPlan(p *filament.Panel, m *partners.Manager, o AgentOptions, kind partners.Kind) *planner.Screens {
	s := planScreens(m, o, kind)
	if s != nil {
		s.Screens(p)
		p.Widgets(s.Widget())
	}
	return s
}

// RemindPlan gives send, once a day and partner, what each user still has to
// do that day of their tasks, visits and calls, by user ID ("" is nobody's).
// The leads and customers to get back to have reminders of their own
// (RemindLeads, partners.Manager.RunDue). Call it every hour or so, from the
// time of the morning it should go out.
func RemindPlan(ctx context.Context, m *partners.Manager, d *days.Planner, send func(p *partners.Partner, byUser map[string][]days.Item)) error {
	set, err := m.Settings(ctx)
	if err != nil || set.Reminders.Off {
		return err
	}
	var failed error
	err = eachPartner(ctx, m, func(p *partners.Partner) {
		failed = errors.Join(failed, d.Morning(ctx, p.TenantID, func(by map[string][]days.Item) { send(p, by) }))
	})
	return errors.Join(err, failed)
}

// planTools are the day plan for AI apps. Leave isn't there.
func planTools(m *partners.Manager, o AgentOptions, to ToolOptions, group string, kind partners.Kind, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	s := planScreens(m, o, kind)
	if s == nil {
		return nil
	}
	engine := o.Plan.Planner
	open := func(ctx context.Context) (*filament.Context, *mcp.Result) {
		p, err := partnerFor(ctx, o)
		if err != nil || p.Kind != kind {
			r := mcp.Error(errNoPartner.Error())
			return nil, &r
		}
		return toolCtx(ctx), nil
	}
	refused := func(err error) (mcp.Result, error) {
		var f *days.FieldError
		var v *forms.ValidationError
		var c *filament.ActionConflictError
		switch {
		case errors.As(err, &f):
			return mcp.Error("Nothing was changed: " + f.Message + "."), nil
		case errors.As(err, &v):
			for _, msg := range v.Errors {
				return mcp.Error("Nothing was changed: " + msg), nil
			}
		case errors.As(err, &c):
			return mcp.Error("Nothing was changed: " + c.Message), nil
		case errors.Is(err, filament.ErrRecordNotFound), errors.Is(err, days.ErrNotFound):
			return mcp.Error("That is not on the plan.", "call plan_list for the ids"), nil
		case errors.Is(err, filament.ErrForbidden):
			return mcp.Error("You may not change the plan."), nil
		}
		return mcp.Result{}, err
	}
	ability := planner.SlugPlan
	return []mcp.Tool{
		{
			Name: "plan_list", Title: "Show the day plan", Group: group, Ability: to.ability(ability + ".viewAny"), Allow: allow, Annotations: readOnlyTool,
			Description: "What has to be done, by day: tasks, visits and calls, and the leads and customers to get back to (kind follow_up). " +
				"An employee whose access is limited gets only their own; mine says which are the user's. Days somebody is on leave have the kind away. Returns {items, next_cursor, total}. Changes nothing.",
			Input: pagingProps(map[string]mcp.Schema{
				"until": mcp.String("Only up to this day, YYYY-MM-DD, with everything that is late (default: today)"),
				"mine":  mcp.Boolean("Only what the user does themselves"),
				"done":  mcp.Boolean("What was done instead, the last first"),
			}),
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				page, limit, bad := toolPage(a)
				if bad != nil {
					return *bad, nil
				}
				fc, bad := open(ctx)
				if bad != nil {
					return *bad, nil
				}
				list, err := s.Plan(fc)
				if err != nil {
					return mcp.Result{}, err
				}
				until, me := cmp.Or(a.String("until"), engine.Today(0)), fc.User().GetAuthIdentifier()
				people, _ := o.Team.people(fc)
				var items []map[string]any
				for _, x := range list {
					if x.Done != a.Bool("done") || !x.Done && x.Day > until || a.Bool("mine") && x.UserID != me {
						continue
					}
					it := map[string]any{"id": x.Key, "what": x.Title, "kind": x.Kind, "day": x.Day, "time": x.Time, "customer": x.About, "phone": x.Phone,
						"where": x.Place, "note": x.Note, "late": x.Late, "mine": x.UserID == me}
					if i := slices.IndexFunc(people, func(c partners.Carer) bool { return c.UserID == x.UserID }); i >= 0 {
						it["who"] = people[i].Name
					}
					if x.Task != nil && x.Done {
						it["result"], it["done_by"] = x.Task.Result, x.Task.DoneBy
					}
					items = append(items, it)
				}
				return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
			},
		},
		{
			Name: "plan_add", Title: "Plan a task", Group: group, Ability: to.change(ability + ".create"), Allow: allow, Annotations: changeTool,
			Description: "Puts a task, visit or call on the user's own day plan. It tells no customer.",
			Input: mcp.Object(map[string]mcp.Schema{
				"what":     mcp.String("What has to be done, in a few words"),
				"kind":     mcp.String("task (the default), visit or call"),
				"day":      mcp.String("YYYY-MM-DD"),
				"time":     mcp.String("HH:MM, when it has a time"),
				"customer": mcp.String("Who it is for"),
				"phone":    mcp.String("Their phone number, as the user gave it"),
				"where":    mcp.String("Address or place"),
				"note":     mcp.String("Anything else to know"),
			}, "what", "day"),
			Summary: func(a mcp.Args) string { return "Plan \"" + a.String("what") + "\" on " + a.String("day") },
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, bad := open(ctx)
				if bad != nil {
					return *bad, nil
				}
				t, err := s.Add(fc, days.Task{Title: a.String("what"), Kind: a.String("kind"), Day: a.String("day"), Time: a.String("time"), About: a.String("customer"),
					Phone: a.String("phone"), Place: a.String("where"), Note: a.String("note"), UserID: fc.User().GetAuthIdentifier()})
				if err != nil {
					return refused(err)
				}
				return mcp.JSON(map[string]any{"id": "task:" + t.ID, "what": t.Title, "day": t.Day, "time": t.Time}), nil
			},
		},
		{
			Name: "plan_done", Title: "Finish something on the plan", Group: group, Ability: to.change(ability + ".update"), Allow: allow, Annotations: changeTool,
			Description: "Says a task was done, or writes down a talk with a lead or customer. It sends nothing to them.",
			Input: mcp.Object(map[string]mcp.Schema{
				"id":        mcp.String("id from plan_list"),
				"result":    mcp.String("What came of it. Needed for a lead or customer"),
				"follow_up": mcp.String("For a lead or customer: the day to get back to them again, YYYY-MM-DD"),
			}, "id"),
			Summary: func(mcp.Args) string { return "Finish something on the day plan" },
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, bad := open(ctx)
				if bad != nil {
					return *bad, nil
				}
				if !strings.HasPrefix(a.String("id"), "task:") && strings.TrimSpace(a.String("result")) == "" {
					return mcp.Error("result says what came of the talk"), nil
				}
				if err := s.Finish(fc, a.String("id"), a.String("result"), a.String("follow_up")); err != nil {
					return refused(err)
				}
				return mcp.JSON(map[string]any{"done": true}), nil
			},
		},
		{
			Name: "plan_move", Title: "Move something on the plan", Group: group, Ability: to.change(ability + ".update"), Allow: allow, Annotations: changeTool,
			Description: "Gives a task, or a lead or customer to get back to, another day.",
			Input: mcp.Object(map[string]mcp.Schema{
				"id":   mcp.String("id from plan_list"),
				"day":  mcp.String("YYYY-MM-DD"),
				"time": mcp.String("HH:MM, for a task"),
			}, "id", "day"),
			Summary: func(a mcp.Args) string { return "Move something on the day plan to " + a.String("day") },
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, bad := open(ctx)
				if bad != nil {
					return *bad, nil
				}
				var clock *string
				if v := a.String("time"); v != "" {
					clock = &v
				}
				if err := s.Move(fc, a.String("id"), a.String("day"), clock); err != nil {
					return refused(err)
				}
				return mcp.JSON(map[string]any{"moved_to": a.String("day")}), nil
			},
		},
	}
}
