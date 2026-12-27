package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// HealthSlug is the screen that says which customers may leave
// (partners.Health): dates only, never what they sell.
const HealthSlug = "customer-health"

// HealthRow is one customer.
type HealthRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Reseller string `json:"reseller"`
	State    string `json:"state"`
	Why      string `json:"why"`
	Used     string `json:"used"`
	Ends     string `json:"ends"`
	Again    string `json:"again"`
	Owner    string `json:"owner"`
	Note     string `json:"note"`
	Message  string `json:"message"`

	attention bool
	kind      partners.HealthState // not "state": columns find fields whatever their case
}

var healthLabels = map[partners.HealthState]string{partners.HealthLate: "Bill not paid", partners.HealthQuiet: "Not using it",
	partners.HealthLeaving: "Canceled", partners.HealthTrial: "Trial ends", partners.HealthEnded: "Plan ended",
	partners.HealthRenews: "Renews soon", partners.HealthGood: "Doing well", partners.HealthNew: "Setting up"}

var healthColors = map[string]string{"Bill not paid": "danger", "Not using it": "warning", "Canceled": "danger", "Trial ends": "warning",
	"Plan ended": "gray", "Renews soon": "info", "Doing well": "success", "Setting up": "gray"}

func healthRow(h *partners.Health, name func(partners.Carer) string) *HealthRow {
	r := &HealthRow{ID: h.ID, Name: h.Name, State: healthLabels[h.State], Why: h.Why, Used: day(h.UsedAt), Ends: day(h.EndsAt),
		Again: day(h.Card.HealthAt), Owner: name(partners.Carer{UserID: h.Card.UserID, Name: h.Card.Owner}), Note: h.Card.Note, Message: h.Message, attention: h.Attention, kind: h.State}
	if h.Reseller != nil {
		r.Reseller = h.Reseller.Name
	}
	return r
}

// healthRows are the customers of the signed-in partner, worked out once per
// request: the list, the number in the menu and the dashboard all ask.
func healthRows(ctx *filament.Context, m *partners.Manager, o AgentOptions, kind partners.Kind) ([]*HealthRow, error) {
	const key = "partnerpanels.health"
	if v, ok := ctx.Get(key); ok {
		if rows, ok := v.([]*HealthRow); ok {
			return rows, nil
		}
	}
	p, err := o.PartnerOf(ctx)
	if err != nil || p.Kind != kind {
		return nil, nil
	}
	list, err := m.CustomerHealth(ctx.GoContext(), p.ID)
	if err != nil {
		return nil, err
	}
	care := o.care(ctx)
	var rows []*HealthRow
	for _, h := range list {
		if care.Has(healthOwner(h)) {
			rows = append(rows, healthRow(h, func(c partners.Carer) string { return o.carerName(ctx, c) }))
		}
	}
	ctx.Set(key, rows)
	return rows, nil
}

// healthOwner is who somebody is in charge of: the customer, or for a
// distributor its reseller.
func healthOwner(h *partners.Health) string {
	if h.Reseller != nil {
		return h.Reseller.ID
	}
	return h.ID
}

// healthScreen is the list of a partner's customers by how they are doing (a
// distributor's: the customers of its resellers), and the dashboard widget
// with the ones to call now.
func healthScreen(m *partners.Manager, o AgentOptions, group string, kind partners.Kind) (*filament.BaseResource[*HealthRow], *widgets.TableWidget) {
	of := kind == partners.Distributor
	res := readOnly(filament.NewResource[*HealthRow](HealthSlug).
		ModelName("Customer").PluralModelName("Customer health").
		NavigationGroup(group).NavigationIcon("heroicon-heart").NavigationSort(3).
		RecordID(func(r *HealthRow) string { return r.ID }).
		Tabs(&filament.ResourceTab{Key: "call", Label: "To call", Query: map[string]string{"show": "call"}},
			&filament.ResourceTab{Key: "quiet", Label: "Not using it", Query: map[string]string{"show": "quiet"}},
			&filament.ResourceTab{Key: "ends", Label: "Ends or renews soon", Query: map[string]string{"show": "ends"}},
			&filament.ResourceTab{Key: "all", Label: "All"}))
	// a distributor has many more of them and only looks: no number that every
	// screen has to wait for
	if !of {
		res.NavigationBadge(func(ctx *filament.Context) string {
			rows, err := healthRows(ctx, m, o, kind)
			n := 0
			for _, r := range rows {
				if r.attention {
					n++
				}
			}
			if err != nil || n == 0 {
				return ""
			}
			return strconv.Itoa(n)
		})
	}

	res.Table(func(t *tables.Table[*HealthRow]) *tables.Table[*HealthRow] {
		cols := []tables.ColumnRenderer[*HealthRow]{tables.TextColumn[*HealthRow]("name").Label("Customer").Weight("bold")}
		if of {
			cols = append(cols, tables.TextColumn[*HealthRow]("reseller").Label("Reseller"))
		}
		cols = append(cols,
			tables.BadgeColumn[*HealthRow]("state").Label("Status").Colors(healthColors),
			tables.TextColumn[*HealthRow]("why").Label("Why"),
			tables.TextColumn[*HealthRow]("used").Label("Last used"),
			tables.TextColumn[*HealthRow]("ends").Label("Ends or renews"))
		if !of {
			cols = append(cols, tables.TextColumn[*HealthRow]("owner").Label("In charge"))
		}
		label := "Send on WhatsApp"
		if of {
			label = "Tell the reseller on WhatsApp"
		}
		acts := []*tables.TableAction[*HealthRow]{
			tables.ViewAction[*HealthRow](),
			tables.Action[*HealthRow]("message").Label(label).Icon("heroicon-chat-bubble-left-right").Color("success").
				Visible(func(r *HealthRow) bool { return r.Message != "" }).
				URL(func(r *HealthRow) string { return "https://wa.me/?text=" + url.QueryEscape(r.Message) })}
		if !of {
			acts = append(acts, tables.Action[*HealthRow]("done").Label("I spoke with them").Icon("heroicon-check-circle").
				ModalHeading("You spoke with them").ModalDescription("They leave the list To call until you want to look again.").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(
						help(forms.Select("days").Label("Look again in").Options(map[string]string{"3": "3 days", "7": "A week", "14": "Two weeks", "30": "A month"}).
							Default("7").Required(), "If it is still so then, they are back on the list."),
						forms.Textarea("note").Label("What they said").Rows(4),
					)
				}).
				Handle(func(ctx context.Context, r *HealthRow, data map[string]any) error {
					fc := filament.FromContext(ctx)
					if fc == nil {
						return errNoPartner
					}
					p, err := o.PartnerOf(fc)
					if err != nil || p.Kind != kind {
						return errNoPartner
					}
					days, err := strconv.Atoi(str(data["days"]))
					if err != nil || days < 1 || days > 365 {
						return pFieldErr("days", errors.New("choose when to look again"))
					}
					if !o.care(fc).Has(r.ID) {
						return errNoRecord
					}
					return pErr(m.LookAgain(ctx, p.ID, r.ID, m.Now().AddDate(0, 0, days), str(data["note"])))
				}).SuccessMessage("Noted"))
		}
		return t.Columns(cols...).Actions(acts...)
	})

	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		status := infolists.BadgeEntry("state").Colors(healthColors)
		status.Label("Status")
		about := []infolists.Entry{
			infolists.TextEntry("name").Label("Customer").Weight("bold"),
			status,
			infolists.TextEntry("why").Label("Why"),
			infolists.TextEntry("used").Label("Last used"),
			infolists.TextEntry("ends").Label("Ends or renews"),
		}
		follow := []infolists.Entry{infolists.TextEntry("message").Label("Message you can send").Copyable()}
		if of {
			about = append(about, infolists.TextEntry("reseller").Label("Reseller"))
		} else {
			follow = append(follow, infolists.TextEntry("again").Label("Look again on"), infolists.TextEntry("owner").Label("In charge"),
				infolists.TextEntry("note").Label("Note"))
		}
		return i.Schema(infolists.Section("Customer").Columns(3).Schema(about...), infolists.Section("What you can do").Columns(2).Schema(follow...))
	})

	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*HealthRow, int, error) {
		rows, err := healthRows(ctx, m, o, kind)
		if err != nil {
			return nil, 0, err
		}
		q := strings.ToLower(strings.TrimSpace(search))
		var out []*HealthRow
		for _, r := range rows {
			switch filters["show"] {
			case "call":
				if !r.attention {
					continue
				}
			case "quiet":
				if r.kind != partners.HealthQuiet {
					continue
				}
			case "ends":
				if r.kind != partners.HealthTrial && r.kind != partners.HealthLeaving && r.kind != partners.HealthRenews {
					continue
				}
			}
			if q == "" || strings.Contains(strings.ToLower(r.Name+" "+r.Reseller+" "+r.Owner+" "+r.Note), q) {
				out = append(out, r)
			}
		}
		return pageOf(out, page, perPage), len(out), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*HealthRow, error) {
		rows, err := healthRows(ctx, m, o, kind)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})

	calls := func(ctx *filament.Context) []*HealthRow {
		rows, _ := healthRows(ctx, m, o, kind)
		for i, r := range rows {
			if !r.attention { // they come first
				return rows[:i]
			}
		}
		return rows
	}
	cols := []widgets.TableWidgetColumn{{Name: "name", Label: "Customer"}, {Name: "state", Label: "Status"}, {Name: "why", Label: "Why"}}
	title, about := "Customers to call", "They may leave: they stopped using it, didn't pay, or their plan ends."
	if of {
		cols = append(cols[:1:1], append([]widgets.TableWidgetColumn{{Name: "reseller", Label: "Reseller"}}, cols[1:]...)...)
		title, about = "Your resellers' customers who may leave", "They stopped using it, didn't pay, or their plan ends. Ask the reseller to call them."
	}
	w := widgets.NewTableWidget(title).Description(about).Columns(cols...).
		Rows(func(ctx *filament.Context) []map[string]any {
			var out []map[string]any
			for _, r := range calls(ctx) {
				if len(out) < 5 {
					out = append(out, map[string]any{"name": r.Name, "reseller": r.Reseller, "state": r.State, "why": r.Why,
						widgets.RowURL: resourceLink(ctx, HealthSlug+"/"+url.PathEscape(r.ID))})
				}
			}
			return out
		})
	w.Span(3).Key("partner-health").VisibleWhen(o.sees(AreaCustomers, func(ctx *filament.Context) bool { return len(calls(ctx)) > 0 }))
	return res, w
}

// healthTool lets AI apps read how the customers are doing.
func healthTool(m *partners.Manager, o AgentOptions, to ToolOptions, group string, kind partners.Kind, allow func(context.Context, *mcp.Caller) bool) mcp.Tool {
	whose := "your customers"
	if kind == partners.Distributor {
		whose = "your resellers' customers"
	}
	return mcp.Tool{
		Name: "health_list", Title: "See which customers may leave", Group: group, Ability: to.ability(HealthSlug + ".viewAny"),
		Description: "How " + whose + " are doing, by dates only: who stopped using the app, didn't pay, canceled, whose trial ends and who renews soon, " +
			"with a message to send. The ones to call come first. Returns {items, next_cursor, total}. Changes nothing.",
		Input:       pagingProps(map[string]mcp.Schema{"attention": mcp.Boolean("Only the ones to call now")}),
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
			list, err := m.CustomerHealth(ctx, p.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			care := o.careFor(ctx)
			var items []map[string]any
			for _, h := range list {
				if a.Bool("attention") && !h.Attention || !care.Has(healthOwner(h)) {
					continue
				}
				r := healthRow(h, func(c partners.Carer) string { return o.carerName(toolCtx(ctx), c) })
				item := map[string]any{"name": r.Name, "status": r.State, "why": r.Why, "call_now": r.attention, "last_used": r.Used,
					"ends_or_renews": r.Ends, "message": r.Message}
				if h.Reseller != nil {
					item["reseller"] = r.Reseller
				} else {
					item["looked_after_by"], item["look_again"], item["note"] = r.Owner, r.Again, r.Note
				}
				items = append(items, item)
			}
			return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
		},
	}
}
