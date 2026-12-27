package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// Customer onboarding: where each of the partner's customers is, on the way
// from signing up to running on its own (partners.Journey), as a list and a
// board. Distributors get the same for their resellers.

// Slugs of the onboarding screens.
const (
	CustomerOnboardingSlug = "customer-onboarding"
	ResellerOnboardingSlug = "reseller-onboarding"
)

// OnboardingRow is one customer (or reseller) on the onboarding screen.
type OnboardingRow struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	State    string           `json:"state"`
	Stage    string           `json:"stage"`
	Next     string           `json:"next"`
	Progress string           `json:"progress"`
	Why      string           `json:"why"`
	LastAt   string           `json:"last_at"`
	Started  string           `json:"started"`
	Owner    string           `json:"owner"`
	InCharge string           `json:"in_charge"` // Owner as the form's value
	NextAt   string           `json:"next_at"`
	Note     string           `json:"note"`
	Message  string           `json:"message"`
	Done     []string         `json:"done_steps"`
	Steps    []OnboardingStep `json:"steps"`
	closed   bool
}

// OnboardingStep is a step on a customer's page.
type OnboardingStep struct {
	Label string `json:"label"`
	State string `json:"state"`
	When  string `json:"when"`
}

const (
	stateAttention = "Needs attention"
	stateOpen      = "In progress"
	stateFinished  = "Finished"
	stateStopped   = "Stopped"
)

func onboardingRow(j *partners.Journey, name func(partners.Carer) string) *OnboardingRow {
	who := partners.Carer{UserID: j.Card.UserID, Name: j.Card.Owner}
	r := &OnboardingRow{ID: j.ID, Name: j.Name, State: stateOpen, Stage: j.Stage, Next: j.Next, Why: j.Why, LastAt: day(j.LastAt),
		Started: day(j.StartedAt), Owner: name(who), InCharge: carerValue(who), NextAt: day(j.Card.NextAt), Note: j.Card.Note, Message: j.Message,
		Progress: fmt.Sprintf("%d of %d", j.DoneCount(), len(j.Steps)), Done: []string{}, closed: j.Card.Closed != ""}
	switch {
	case j.Attention:
		r.State = stateAttention
	case j.Stage == partners.StageFinished:
		r.State = stateFinished
	case j.Stage == partners.StageStopped:
		r.State = stateStopped
	}
	next := j.Open()
	for _, s := range j.Steps {
		st := OnboardingStep{Label: s.Label, State: "To do", When: day(s.DoneAt)}
		if s.Done {
			st.State = "Done"
			if s.Own {
				r.Done = append(r.Done, s.Key)
			}
		} else if next {
			st.State, next = "Next", false
		}
		r.Steps = append(r.Steps, st)
	}
	return r
}

// boardText is the second line of a card on the board.
func (r *OnboardingRow) boardText() string {
	parts := []string{r.Progress + " steps"}
	if r.Owner != "" {
		parts = append(parts, r.Owner)
	}
	if r.Why != "" {
		parts = append(parts, r.Why)
	} else if r.NextAt != "" {
		parts = append(parts, "Follow up "+r.NextAt)
	}
	return strings.Join(parts, " · ")
}

// onboardingScreen is the onboarding list and board of a partner panel, and
// the dashboard widget with the ones that need the partner now.
func onboardingScreen(m *partners.Manager, o AgentOptions, group string, kind partners.Kind) (*filament.BaseResource[*OnboardingRow], *widgets.TableWidget) {
	slug, model, plural, who := CustomerOnboardingSlug, "Customer", "Customer onboarding", "customer"
	if kind == partners.Distributor {
		slug, model, plural, who = ResellerOnboardingSlug, "Reseller", "Reseller onboarding", "reseller"
	}
	partnerOf := func(ctx context.Context) (*partners.Partner, error) {
		fc := filament.FromContext(ctx)
		if fc == nil {
			return nil, errNoPartner
		}
		p, err := o.PartnerOf(fc)
		if err != nil || p.Kind != kind {
			return nil, errNoPartner
		}
		return p, nil
	}
	rows := func(ctx *filament.Context) ([]*OnboardingRow, error) {
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != kind {
			return nil, nil
		}
		list, err := m.Journeys(ctx.GoContext(), p.ID)
		if err != nil {
			return nil, err
		}
		var out []*OnboardingRow
		for _, j := range list {
			if o.care(ctx).Has(j.ID) {
				out = append(out, onboardingRow(j, func(c partners.Carer) string { return o.carerName(ctx, c) }))
			}
		}
		return out, nil
	}
	ownLabels := func(ctx context.Context) []partners.OwnStep {
		p, err := partnerOf(ctx)
		if err != nil {
			return nil
		}
		own, _ := m.OwnSteps(ctx, p.ID)
		return own
	}
	change := func(ctx context.Context, id string, fn func(c *partners.JourneyCard) error) error {
		p, err := partnerOf(ctx)
		if err != nil {
			return err
		}
		if fc := filament.FromContext(ctx); !o.care(fc).Has(id) {
			return errNoRecord
		}
		_, err = m.UpdateJourney(ctx, p.ID, id, fn)
		return err
	}
	closeAs := func(as string) func(ctx context.Context, r *OnboardingRow, _ map[string]any) error {
		return func(ctx context.Context, r *OnboardingRow, _ map[string]any) error {
			return pErr(change(ctx, r.ID, func(c *partners.JourneyCard) error { c.Closed = as; return nil }))
		}
	}

	res := filament.NewResource[*OnboardingRow](slug).
		ModelName(model).PluralModelName(plural).
		NavigationGroup(group).NavigationIcon("heroicon-clipboard-document-check").NavigationSort(3).
		RecordID(func(r *OnboardingRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanDelete(func(*filament.Context, *OnboardingRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false }).
		Tabs(&filament.ResourceTab{Key: "open", Label: "Open", Query: map[string]string{"state": "open"}},
			&filament.ResourceTab{Key: "attention", Label: stateAttention, Query: map[string]string{"state": "attention"}},
			&filament.ResourceTab{Key: "finished", Label: stateFinished, Query: map[string]string{"state": "finished"}},
			&filament.ResourceTab{Key: "all", Label: "All"}).
		NavigationBadge(func(ctx *filament.Context) string {
			list, err := rows(ctx)
			n := 0
			for _, r := range list {
				if r.State == stateAttention {
					n++
				}
			}
			if err != nil || n == 0 {
				return ""
			}
			return strconv.Itoa(n)
		})

	res.Table(func(t *tables.Table[*OnboardingRow]) *tables.Table[*OnboardingRow] {
		return t.Columns(
			tables.TextColumn[*OnboardingRow]("name").Label(model).Weight("bold"),
			tables.BadgeColumn[*OnboardingRow]("state").Label("Status").
				Colors(map[string]string{stateAttention: "warning", stateOpen: "info", stateFinished: "success", stateStopped: "gray"}),
			tables.TextColumn[*OnboardingRow]("next").Label("Next step"),
			tables.TextColumn[*OnboardingRow]("progress").Label("Steps done"),
			tables.TextColumn[*OnboardingRow]("why").Label("Why now"),
			tables.TextColumn[*OnboardingRow]("last_at").Label("Last progress").Toggleable().ToggledHiddenByDefault(),
			tables.TextColumn[*OnboardingRow]("owner").Label("In charge"),
			tables.TextColumn[*OnboardingRow]("next_at").Label("Follow up"),
		).HeaderActions(
			tables.Action[*OnboardingRow]("own_steps").Label("My steps").Icon("heroicon-list-bullet").
				ModalHeading("Your own steps").
				ModalDescription("Things you do with every "+who+", such as a visit or training. You tick them yourself, for each "+who+".").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.Textarea("steps").Label("Steps, one on each line").Rows(6).
						DefaultUsing(func(ctx context.Context) any {
							var l []string
							for _, s := range ownLabels(ctx) {
								l = append(l, s.Label)
							}
							return strings.Join(l, "\n")
						}))
				}).
				Handle(func(ctx context.Context, _ *OnboardingRow, data map[string]any) error {
					p, err := partnerOf(ctx)
					if err != nil {
						return err
					}
					if _, err := m.SetOwnSteps(ctx, p.ID, strings.Split(str(data["steps"]), "\n")); err != nil {
						return pFieldErr("steps", err)
					}
					return nil
				}).SuccessMessage("Your steps are saved"),
		).Actions(
			tables.ViewAction[*OnboardingRow](),
			tables.EditAction[*OnboardingRow]().Label("Update"),
			tables.Action[*OnboardingRow]("message").Label("Send on WhatsApp").Icon("heroicon-chat-bubble-left-right").Color("success").
				Visible(func(r *OnboardingRow) bool { return r.Message != "" }).
				URL(func(r *OnboardingRow) string { return "https://wa.me/?text=" + url.QueryEscape(r.Message) }),
			tables.Action[*OnboardingRow]("finish").Label("Mark as finished").Icon("heroicon-check-circle").
				Visible(func(r *OnboardingRow) bool {
					return r.Stage != partners.StageFinished && r.Stage != partners.StageStopped
				}).
				RequiresConfirmation().ModalHeading("Mark as finished").
				ModalDescription("They are up and running. You can open it again later.").
				Handle(closeAs(partners.StageFinished)).SuccessMessage("Finished"),
			tables.Action[*OnboardingRow]("stop").Label("Stopped").Icon("heroicon-x-circle").Color("danger").
				Visible(func(r *OnboardingRow) bool {
					return r.Stage != partners.StageFinished && r.Stage != partners.StageStopped
				}).
				RequiresConfirmation().ModalHeading("Mark as stopped").
				ModalDescription("They decided not to go on. This only takes them off your list; their account doesn't change.").
				Handle(closeAs(partners.StageStopped)).SuccessMessage("Taken off your list"),
			tables.Action[*OnboardingRow]("reopen").Label("Open again").Icon("heroicon-arrow-uturn-left").
				Visible(func(r *OnboardingRow) bool { return r.closed }).
				Handle(closeAs("")).SuccessMessage("Open again"),
		)
	})

	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Follow-up").Description("Only you and your team see this.").Columns(2).Schema(
			forms.CheckboxList("done_steps").Label("Your own steps").
				HelperText("Change the list with My steps, above the "+who+"s.").
				OptionsUsing(func(ctx context.Context) []forms.Option {
					var out []forms.Option
					for _, s := range ownLabels(ctx) {
						out = append(out, forms.Option{Value: s.Key, Label: s.Label})
					}
					return out
				}),
			help(forms.DatePicker("next_at").Label("Follow up on"), "You get a reminder that day. Until then they don't count as stuck."),
			inCharge(o),
			forms.Textarea("note").Label("Note"),
		))
	})

	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section(model).Columns(3).Schema(
				infolists.TextEntry("name").Label(model).Weight("bold"),
				infolists.BadgeEntry("state").
					Colors(map[string]string{stateAttention: "warning", stateOpen: "info", stateFinished: "success", stateStopped: "gray"}),
				infolists.TextEntry("next").Label("Next step"),
				infolists.TextEntry("why").Label("Why now"),
				infolists.TextEntry("last_at").Label("Last progress"),
				infolists.TextEntry("started").Label("Started"),
			),
			infolists.Section("Steps").Schema(
				infolists.RepeatableEntry("steps").Columns(3).Schema(
					infolists.TextEntry("label").Label("Step"),
					infolists.BadgeEntry("state").Colors(map[string]string{"Done": "success", "Next": "warning", "To do": "gray"}),
					infolists.TextEntry("when").Label("Done on"),
				),
			),
			infolists.Section("Follow-up").Columns(2).Schema(
				infolists.TextEntry("owner").Label("In charge"),
				infolists.TextEntry("next_at").Label("Follow up on"),
				infolists.TextEntry("note").Label("Note"),
				infolists.TextEntry("message").Label("Message you can send").Copyable(),
			),
		)
	})

	var cols []filament.KanbanColumn
	for _, s := range m.JourneyStages(kind) {
		color := "info"
		switch s.Key {
		case partners.StageFinished:
			color = "success"
		case partners.StageStopped:
			color = "gray"
		}
		cols = append(cols, filament.KanbanColumn{Value: s.Key, Label: s.Label, Color: color})
	}
	res.Kanban(filament.KanbanConfig[*OnboardingRow]{Field: "stage", Columns: cols,
		Title:       func(r *OnboardingRow) string { return r.Name },
		Description: func(r *OnboardingRow) string { return r.boardText() }})

	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*OnboardingRow, int, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, 0, err
		}
		q := strings.ToLower(strings.TrimSpace(search))
		var out []*OnboardingRow
		for _, r := range list {
			if stage := filters["stage"]; stage != "" && r.Stage != stage {
				continue
			}
			switch filters["state"] {
			case "open":
				if r.State != stateOpen && r.State != stateAttention {
					continue
				}
			case "attention":
				if r.State != stateAttention {
					continue
				}
			case "finished":
				if r.Stage != partners.StageFinished {
					continue
				}
			}
			if q == "" || strings.Contains(strings.ToLower(r.Name+" "+r.Owner+" "+r.Note), q) {
				out = append(out, r)
			}
		}
		return pageOf(out, page, perPage), len(out), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*OnboardingRow, error) {
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != kind {
			return nil, fmt.Errorf("record not found")
		}
		if !o.care(ctx).Has(id) {
			return nil, errNoRecord
		}
		j, err := m.Journey(ctx.GoContext(), p.ID, id)
		if errors.Is(err, partners.ErrNotFound) {
			return nil, fmt.Errorf("record not found")
		}
		if err != nil {
			return nil, err
		}
		return onboardingRow(j, func(c partners.Carer) string { return o.carerName(ctx, c) }), nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		c := ctx.GoContext()
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != kind {
			return errNoPartner
		}
		if !o.care(ctx).Has(id) {
			return errNoRecord
		}
		if stage, ok := data["stage"]; ok { // a card moved on the board
			j, err := m.Journey(c, p.ID, id)
			if err != nil {
				return pErr(err)
			}
			as := str(stage)
			if as != partners.StageFinished && as != partners.StageStopped {
				if j.Card.Closed == "" {
					return errors.New("the steps tick themselves as the " + who + " gets further; you can move a card to Finished or Stopped")
				}
				as = "" // back on the list, at the step it is really at
			}
			_, err = m.UpdateJourney(c, p.ID, id, func(c *partners.JourneyCard) error { c.Closed = as; return nil })
			return pErr(err)
		}
		var next time.Time
		if v := str(data["next_at"]); v != "" {
			if next, err = time.Parse(time.DateOnly, v[:min(len(v), 10)]); err != nil {
				return pFieldErr("next_at", errors.New("choose a date"))
			}
		}
		j, err := m.Journey(c, p.ID, id)
		if err != nil {
			return pErr(err)
		}
		who := partners.Carer{UserID: j.Card.UserID, Name: j.Card.Owner}
		if v, ok := data["in_charge"]; ok {
			if who, err = readCarer(ctx, o, str(v), who); err != nil {
				return err
			}
		}
		_, err = m.UpdateJourney(c, p.ID, id, func(card *partners.JourneyCard) error {
			done := map[string]time.Time{}
			for _, k := range stringList(data["done_steps"]) {
				if at, ok := card.Done[k]; ok {
					done[k] = at
				} else {
					done[k] = m.Now()
				}
			}
			card.Done, card.NextAt = done, next
			card.Note, card.UserID, card.Owner = str(data["note"]), who.UserID, who.Name
			return nil
		})
		return pErr(err)
	})

	w := widgets.NewTableWidget(plural+": who needs you").
		Description("They stopped at a step, or a follow-up is due.").
		Columns(widgets.TableWidgetColumn{Name: "name", Label: model}, widgets.TableWidgetColumn{Name: "next", Label: "Next step"},
			widgets.TableWidgetColumn{Name: "why", Label: "Why now"}).
		Rows(func(ctx *filament.Context) []map[string]any {
			list, _ := rows(ctx)
			var out []map[string]any
			for _, r := range list {
				if r.State == stateAttention && len(out) < 5 {
					out = append(out, map[string]any{"name": r.Name, "next": r.Next, "why": r.Why,
						widgets.RowURL: resourceLink(ctx, slug+"/"+url.PathEscape(r.ID))})
				}
			}
			return out
		})
	w.Span(3).Key("partner-onboarding").VisibleWhen(o.sees(AreaCustomers, func(ctx *filament.Context) bool {
		list, _ := rows(ctx)
		return len(list) > 0 && list[0].State == stateAttention // they come first
	}))
	return res, w
}

// stringList reads a checkbox list: []string, or []any from JSON.
func stringList(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		var out []string
		for _, x := range l {
			if s := str(x); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if l != "" {
			return []string{l}
		}
	}
	return nil
}

// onboardingTool lets AI apps read where the customers (or resellers) are.
func onboardingTool(m *partners.Manager, o AgentOptions, to ToolOptions, group string, kind partners.Kind, allow func(context.Context, *mcp.Caller) bool) mcp.Tool {
	slug, whose := CustomerOnboardingSlug, "customers"
	if kind == partners.Distributor {
		slug, whose = ResellerOnboardingSlug, "resellers"
	}
	return mcp.Tool{
		Name: "onboarding_list", Title: "See how far your " + whose + " are", Group: group, Ability: to.ability(slug + ".viewAny"),
		Description: "Where each of your " + whose + " is on the way from signing up to running on its own: steps done, the next step, " +
			"who needs attention and why, the planned follow-up and a message to send. Returns {items, next_cursor, total}. Changes nothing.",
		Input:       pagingProps(map[string]mcp.Schema{"attention": mcp.Boolean("Only the ones that need attention now")}),
		Annotations: readOnlyTool,
		Allow:       allow,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			p, err := partnerFor(ctx, o)
			if err != nil || p.Kind != kind {
				return mcp.Error(errNoPartner.Error()), nil
			}
			list, err := m.Journeys(ctx, p.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			only, care := a.Bool("attention"), o.careFor(ctx)
			var items []map[string]any
			for _, j := range list {
				if only && !j.Attention || !care.Has(j.ID) {
					continue
				}
				r := onboardingRow(j, func(c partners.Carer) string { return o.carerName(toolCtx(ctx), c) })
				items = append(items, map[string]any{"name": r.Name, "status": r.State, "next_step": r.Next, "why": r.Why, "steps": r.Steps,
					"last_progress": r.LastAt, "looked_after_by": r.Owner, "follow_up": r.NextAt, "note": r.Note, "message": r.Message})
			}
			return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
		},
	}
}
