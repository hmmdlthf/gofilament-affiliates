package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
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
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// How a distributor's resellers do (partners.ResellerResult): the best
// first, with their target of the month, who has gone quiet and who nears
// its credit limit. Resellers see their own target on their dashboard.

// ResellerResultsSlug is the slug of the results screen.
const ResellerResultsSlug = "reseller-results"

// ResultRow is a reseller on the results screen.
type ResultRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	New         int    `json:"new"`
	Lost        int    `json:"lost"`
	Customers   int    `json:"customers"`
	Sales       string `json:"sales"`
	Target      string `json:"target"`
	TargetState string `json:"target_state"`
	Why         string `json:"why"`
	Training    string `json:"training"`
	LastNew     string `json:"last_new"`
	Credit      string `json:"credit"`
	// TargetCustomers and TargetSales fill in the form.
	TargetCustomers string        `json:"target_customers"`
	TargetSales     string        `json:"target_sales"`
	TargetCurrency  string        `json:"target_currency"`
	Areas           string        `json:"areas"`
	Months          []ResultMonth `json:"months"`
}

// ResultMonth is one of the past months on a reseller's page, newest first.
type ResultMonth struct {
	Month  string `json:"month"`
	New    int    `json:"new"`
	Lost   int    `json:"lost"`
	Sales  string `json:"sales"`
	Target string `json:"target"`
	State  string `json:"state"`
}

const (
	targetNone    = "No target"
	targetReached = "Reached"
	targetOnWay   = "On the way"
	targetMissed  = "Missed"
)

var targetColors = map[string]string{targetNone: "gray", targetReached: "success", targetOnWay: "info", targetMissed: "warning"}

// targetText is a month's target with the result beside it.
func targetText(r *partners.MonthResult) string {
	var parts []string
	if n := r.Target.Customers; n > 0 {
		word := "new customers"
		if n == 1 {
			word = "new customer"
		}
		parts = append(parts, fmt.Sprintf("%d of %d %s", r.New, n, word))
	}
	if v, cur := r.Target.Sales, r.Target.Currency; v > 0 {
		parts = append(parts, payment.FormatMoney(r.Sales[cur], cur)+" of "+payment.FormatMoney(v, cur))
	}
	return strings.Join(parts, ", ")
}

func creditText(c partners.Credit) string {
	if c.Limit <= 0 {
		return payment.FormatMoney(c.Owes, c.Currency)
	}
	return fmt.Sprintf("%s of %s (%d%%)", payment.FormatMoney(c.Owes, c.Currency), payment.FormatMoney(c.Limit, c.Currency), c.Used())
}

// resultRow shows a reseller's results; now tells a month that is still
// running from one that ended.
func resultRow(r *partners.ResellerResult, now time.Time) *ResultRow {
	this := now.UTC().Format("2006-01")
	state := func(mo *partners.MonthResult) string {
		switch {
		case mo.Target.IsZero():
			return targetNone
		case mo.Reached():
			return targetReached
		case mo.Month < this:
			return targetMissed
		}
		return targetOnWay
	}
	mo := r.Month()
	out := &ResultRow{ID: r.Reseller.ID, Name: r.Reseller.Name, New: mo.New, Lost: mo.Lost, Customers: r.WithPlan, Sales: moneyList(mo.Sales),
		Target: targetText(mo), TargetState: state(mo), LastNew: day(r.LastNewAt), Areas: strings.Join(r.Reseller.Areas, ", ")}
	if out.Training = day(r.Reseller.Steps[partners.StepTraining]); out.Training == "" {
		out.Training = "Not finished"
	} else {
		out.Training = "Finished on " + out.Training
	}
	if mo.Target.Customers > 0 {
		out.TargetCustomers = strconv.Itoa(mo.Target.Customers)
	}
	if out.TargetCurrency = mo.Target.Currency; mo.Target.Sales > 0 {
		out.TargetSales = payment.Decimal(mo.Target.Sales, mo.Target.Currency)
	}
	for i := len(r.Months) - 1; i >= 0; i-- {
		x := &r.Months[i]
		label := x.Month
		if t, err := time.Parse("2006-01", x.Month); err == nil {
			label = t.Format("January 2006")
		}
		out.Months = append(out.Months, ResultMonth{Month: label, New: x.New, Lost: x.Lost, Sales: moneyList(x.Sales),
			Target: targetText(x), State: state(x)})
	}
	var credits, why []string
	for _, c := range r.Credits {
		credits = append(credits, creditText(c))
	}
	out.Credit = strings.Join(credits, ", ")
	if c, ok := r.CreditWarning(); ok {
		if c.Used() >= 100 {
			why = append(why, "Its credit limit is reached.")
		} else {
			why = append(why, fmt.Sprintf("%d%% of its credit limit is used.", c.Used()))
		}
	}
	switch {
	case r.Late == 1:
		why = append(why, "A bill is late.")
	case r.Late > 1:
		why = append(why, fmt.Sprintf("%d bills are late.", r.Late))
	}
	switch {
	case r.Quiet && r.LastNewAt.IsZero():
		why = append(why, "No customer yet.")
	case r.Quiet:
		why = append(why, fmt.Sprintf("No new customer for %d days.", int(now.Sub(r.LastNewAt).Hours()/24)))
	}
	out.Why = strings.Join(why, " ")
	return out
}

// targetCurrencies are the currencies the platform sells its plans in.
func targetCurrencies(ctx context.Context, m *partners.Manager) []string {
	var out []string
	if m.Billing() == nil {
		return nil
	}
	prices, _ := m.Billing().Prices(ctx, "")
	for _, p := range prices {
		if !p.Archived && p.Currency != "" && !slices.Contains(out, p.Currency) {
			out = append(out, p.Currency)
		}
	}
	slices.Sort(out)
	return out
}

// readTarget reads a target as typed.
func readTarget(ctx context.Context, m *partners.Manager, customers, sales, currency string) (partners.Target, error) {
	var t partners.Target
	if customers != "" {
		n, err := strconv.Atoi(strings.TrimSuffix(customers, ".0"))
		if err != nil || n < 0 {
			return t, pFieldErr("target_customers", errors.New("type a whole number"))
		}
		t.Customers = n
	}
	if sales == "" {
		return t, nil
	}
	have := targetCurrencies(ctx, m)
	if t.Currency = strings.ToUpper(currency); t.Currency == "" && len(have) > 0 {
		t.Currency = have[0]
	}
	if !slices.Contains(have, t.Currency) {
		return t, pFieldErr("target_currency", errors.New("choose one of "+strings.Join(have, ", ")))
	}
	v, err := payment.ParseDecimal(strings.ReplaceAll(sales, ",", ""), t.Currency)
	if err != nil || v < 0 {
		return t, pFieldErr("target_sales", errors.New("type an amount"))
	}
	t.Sales = v
	return t, nil
}

const ctxResults = "partnerpanels.results"

// resellerRows are the signed-in distributor's results; the dashboard and
// the menu's badge read them once per request.
func resellerRows(m *partners.Manager, o AgentOptions, ctx *filament.Context, month time.Time) ([]*ResultRow, error) {
	p, err := o.PartnerOf(ctx)
	if err != nil || p.Kind != partners.Distributor {
		return nil, nil
	}
	if v, ok := ctx.Get(ctxResults); ok && month.IsZero() {
		if rows, ok := v.([]*ResultRow); ok {
			return rows, nil
		}
	}
	list, err := m.ResellerResults(ctx.GoContext(), p.ID, month)
	if err != nil {
		return nil, err
	}
	care := o.care(ctx)
	rows := make([]*ResultRow, 0, len(list))
	for _, r := range list {
		if row := resultRow(r, m.Now()); care.Has(row.ID) {
			rows = append(rows, row)
		}
	}
	if month.IsZero() {
		ctx.Set(ctxResults, rows)
	}
	return rows, nil
}

func lastMonth(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.UTC)
}

// resultScreens are the results screen, the dashboard's numbers of the month
// and its list of resellers who need the distributor.
func resultScreens(m *partners.Manager, o AgentOptions, group string) (*filament.BaseResource[*ResultRow], *widgets.StatsOverviewWidget, *widgets.TableWidget) {
	rows := func(ctx *filament.Context, month time.Time) ([]*ResultRow, error) {
		return resellerRows(m, o, ctx, month)
	}
	no := func(*filament.Context) bool { return false }
	res := filament.NewResource[*ResultRow](ResellerResultsSlug).
		ModelName("Reseller").PluralModelName("Results and targets").
		NavigationGroup(group).NavigationIcon("heroicon-chart-bar").NavigationSort(3).
		RecordID(func(r *ResultRow) string { return r.ID }).
		CanCreate(no).CanDelete(func(*filament.Context, *ResultRow) bool { return false }).CanDeleteAny(no).
		Tabs(&filament.ResourceTab{Key: "now", Label: "This month"},
			&filament.ResourceTab{Key: "last", Label: "Last month", Query: map[string]string{"month": "last"}},
			&filament.ResourceTab{Key: "attention", Label: stateAttention, Query: map[string]string{"attention": "1"}})
	res.Table(func(t *tables.Table[*ResultRow]) *tables.Table[*ResultRow] {
		return t.Columns(
			tables.TextColumn[*ResultRow]("name").Label("Reseller").Weight("bold"),
			tables.BadgeColumn[*ResultRow]("target_state").Label("Target").Colors(targetColors),
			tables.TextColumn[*ResultRow]("target").Label("So far"),
			tables.TextColumn[*ResultRow]("new").Label("New"),
			tables.TextColumn[*ResultRow]("lost").Label("Lost"),
			tables.TextColumn[*ResultRow]("sales").Label("Bought from you"),
			tables.TextColumn[*ResultRow]("why").Label("Why it needs you"),
			tables.TextColumn[*ResultRow]("areas").Label("Areas").Toggleable().ToggledHiddenByDefault(),
			tables.TextColumn[*ResultRow]("customers").Label("Customers on a plan now").Toggleable().ToggledHiddenByDefault(),
			tables.TextColumn[*ResultRow]("credit").Label("Owes you").Toggleable().ToggledHiddenByDefault(),
			tables.TextColumn[*ResultRow]("last_new").Label("Last new customer").Toggleable().ToggledHiddenByDefault(),
		).Actions(tables.ViewAction[*ResultRow](), tables.EditAction[*ResultRow]().Label("Set target and areas"))
	})
	res.Form(func(f *forms.Form) *forms.Form {
		currency := forms.Select("target_currency").OptionsUsing(func(ctx context.Context) []forms.Option {
			var out []forms.Option
			for _, c := range targetCurrencies(ctx, m) {
				out = append(out, forms.Option{Value: c, Label: c})
			}
			return out
		}).Label("Currency")
		currency.HelperText("Only needed with an amount.")
		return f.Schema(forms.Section("Target for each month").
			Description("It counts from this month on, until you change it. The reseller sees it on its dashboard, with how far it is. Leave a box empty to not ask for it.").
			Columns(3).Schema(
			help(forms.TextInput("target_customers").Label("New customers").Numeric(), "How many new customers each month."),
			help(forms.TextInput("target_sales").Label("Buys from you").Numeric(), "What it buys from you each month, before tax."),
			currency,
		), forms.Section("Areas").Schema(
			help(forms.TextInput("areas").Label("Where it works").Placeholder("Kandy, Matale"),
				"Towns or districts, with a comma between them. You see them when you pass a shop lead on, and when a reseller registers a lead in the area of another. The reseller sees its own."),
		))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("This month").Columns(3).Schema(
				infolists.TextEntry("name").Label("Reseller").Weight("bold"),
				badge("target_state", "Target", targetColors),
				infolists.TextEntry("target").Label("So far"),
				infolists.TextEntry("customers").Label("Customers on a plan now"),
				infolists.TextEntry("last_new").Label("Last new customer"),
				infolists.TextEntry("credit").Label("Owes you"),
				infolists.TextEntry("why").Label("Why it needs you"),
				infolists.TextEntry("training").Label("Training"),
				infolists.TextEntry("areas").Label("Areas"),
			),
			infolists.Section("Month by month").Schema(
				infolists.RepeatableEntry("months").Columns(3).Schema(
					infolists.TextEntry("month").Label("Month").Weight("bold"),
					badge("state", "Target", targetColors),
					infolists.TextEntry("target").Label("Result"),
					infolists.TextEntry("new").Label("New customers"),
					infolists.TextEntry("lost").Label("Lost customers"),
					infolists.TextEntry("sales").Label("Bought from you"),
				),
			),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*ResultRow, int, error) {
		var month time.Time
		if filters["month"] == "last" {
			month = lastMonth(m.Now())
		}
		list, err := rows(ctx, month)
		if err != nil {
			return nil, 0, err
		}
		q := strings.ToLower(strings.TrimSpace(search))
		var out []*ResultRow
		for _, r := range list {
			if (filters["attention"] == "" || r.Why != "") && strings.Contains(strings.ToLower(r.Name), q) {
				out = append(out, r)
			}
		}
		return pageOf(out, page, perPage), len(out), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*ResultRow, error) {
		p, err := o.PartnerOf(ctx)
		if err != nil {
			return nil, filament.ErrRecordNotFound
		}
		if !o.care(ctx).Has(id) {
			return nil, filament.ErrRecordNotFound
		}
		r, err := m.ResellerResult(ctx.GoContext(), p.ID, id, time.Time{})
		if errors.Is(err, partners.ErrNotFound) {
			return nil, filament.ErrRecordNotFound
		}
		if err != nil {
			return nil, err
		}
		return resultRow(r, m.Now()), nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		c := ctx.GoContext()
		p, err := o.PartnerOf(ctx)
		if err != nil {
			return errNoPartner
		}
		if !o.care(ctx).Has(id) {
			return errNoRecord
		}
		t, err := readTarget(c, m, str(data["target_customers"]), str(data["target_sales"]), str(data["target_currency"]))
		if err != nil {
			return err
		}
		if v, ok := data["areas"]; ok {
			if err := m.SetAreas(c, p.ID, id, strings.Split(str(v), ","), actor(c)); errors.Is(err, partners.ErrInvalid) {
				return pFieldErr("areas", err)
			} else if err != nil {
				return pErr(err)
			}
		}
		return pErr(m.SetTarget(c, p.ID, id, t, actor(c)))
	})

	stats := widgets.NewStatsOverviewWidget(func(ctx *filament.Context) []widgets.Stat {
		list, _ := rows(ctx, time.Time{})
		fresh, lost, asked, reached, attention := 0, 0, 0, 0, 0
		for _, r := range list {
			fresh, lost = fresh+r.New, lost+r.Lost
			if r.TargetState != targetNone {
				asked++
			}
			if r.TargetState == targetReached {
				reached++
			}
			if r.Why != "" {
				attention++
			}
		}
		target, about := "–", "Set one for each reseller"
		if asked > 0 {
			target, about = fmt.Sprintf("%d of %d", reached, asked), "Resellers who reached theirs this month"
		}
		best := "–"
		if len(list) > 0 && list[0].New > 0 {
			best = list[0].Name
		}
		return []widgets.Stat{
			*widgets.NewStat("New customers", strconv.Itoa(fresh)).Description("Of your resellers, this month").Color("success"),
			*widgets.NewStat("Lost customers", strconv.Itoa(lost)).Description("This month"),
			*widgets.NewStat("Targets reached", target).Description(about).Color("info"),
			*widgets.NewStat("Best this month", best).Description("Most new customers"),
		}
	}).Span(3).Key("reseller-results")
	has := func(ctx *filament.Context) bool { list, _ := rows(ctx, time.Time{}); return len(list) > 0 }
	stats.VisibleWhen(o.sees(AreaCustomers, has))

	w := widgets.NewTableWidget("Resellers who need you").
		Description("They have gone quiet, are near their credit limit, or a bill is late.").
		Columns(widgets.TableWidgetColumn{Name: "name", Label: "Reseller"}, widgets.TableWidgetColumn{Name: "why", Label: "Why now"}).
		Rows(func(ctx *filament.Context) []map[string]any {
			list, _ := rows(ctx, time.Time{})
			var out []map[string]any
			for _, r := range list {
				if r.Why != "" && len(out) < 5 {
					out = append(out, map[string]any{"name": r.Name, "why": r.Why, widgets.RowURL: resourceLink(ctx, ResellerResultsSlug+"/"+url.PathEscape(r.ID))})
				}
			}
			return out
		})
	w.Span(3).Key("resellers-attention").VisibleWhen(o.sees(AreaCustomers, func(ctx *filament.Context) bool {
		list, _ := rows(ctx, time.Time{})
		return slices.ContainsFunc(list, func(r *ResultRow) bool { return r.Why != "" })
	}))
	return res, stats, w
}

// myTarget is a reseller's own target and credit on its dashboard.
func myTarget(m *partners.Manager, o AgentOptions) *widgets.ProgressWidget {
	items := func(ctx *filament.Context) []widgets.ProgressItem {
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != partners.Reseller {
			return nil
		}
		c := ctx.GoContext()
		var out []widgets.ProgressItem
		add := func(label string, now, goal float64, unit, text, color string) {
			out = append(out, widgets.ProgressItem{Label: label, Current: now, Max: goal, Unit: unit, Percentage: min(100, now*100/goal), Color: color, Subtitle: text})
		}
		var credits []partners.Credit
		if p.ParentID != "" && !p.ApprovedAt.IsZero() {
			r, err := m.ResellerResult(c, p.ParentID, p.ID, time.Time{})
			if err != nil {
				return nil
			}
			mo, color := r.Month(), func(done bool) string {
				if done {
					return "emerald"
				}
				return "sky"
			}
			if n := mo.Target.Customers; n > 0 {
				add("New customers this month", float64(mo.New), float64(n), "", fmt.Sprintf("%d of %d", mo.New, n), color(mo.New >= n))
			}
			if v, cur := mo.Target.Sales, mo.Target.Currency; v > 0 {
				got := mo.Sales[cur]
				add("Bought this month", majorUnits(got, cur), majorUnits(v, cur), cur,
					payment.FormatMoney(got, cur)+" of "+payment.FormatMoney(v, cur), color(got >= v))
			}
			credits = r.Credits
		} else if credits, err = m.Credits(c, p); err != nil {
			return nil
		}
		for _, x := range credits {
			if x.Limit > 0 {
				color := "sky"
				switch {
				case x.Used() >= 100:
					color = "red"
				case x.Used() >= partners.CreditWarning:
					color = "amber"
				}
				add("Credit used", majorUnits(max(x.Owes, 0), x.Currency), majorUnits(x.Limit, x.Currency), x.Currency, creditText(x), color)
			}
		}
		return out
	}
	w := widgets.NewProgressWidget("Targets and credit").Items(items)
	w.Key("my-target").VisibleWhen(o.sees(AreaEarnings, func(ctx *filament.Context) bool { return len(items(ctx)) > 0 }))
	return w
}

// resultTools let AI apps read the results and set targets.
func resultTools(m *partners.Manager, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	return []mcp.Tool{{
		Name: "resellers_results", Title: "See how your resellers do", Group: group, Ability: to.ability(ResellerResultsSlug + ".viewAny"), Allow: allow,
		Description: "Your resellers with the most new customers first: new and lost customers, what each bought from you, its target and " +
			"result, what it owes of its credit limit, and why it needs you (gone quiet, credit nearly used, late bills). " +
			"Who the customers are is not included. Returns {items, next_cursor, total}. Changes nothing.",
		Input: pagingProps(map[string]mcp.Schema{"month": mcp.String("A month such as 2026-03; default this month. What it owes and why it needs you are always today's"),
			"attention": mcp.Boolean("Only the ones that need you now")}),
		Annotations: readOnlyTool,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			d, bad := partnerOfKind(ctx, o, partners.Distributor)
			if bad != nil {
				return *bad, nil
			}
			var month time.Time
			if v := a.String("month"); v != "" {
				t, err := time.Parse("2006-01", v)
				if err != nil || t.After(m.Now()) {
					return mcp.Error("That is not a month up to today.", "write it as 2026-03"), nil
				}
				month = t
			}
			list, err := m.ResellerResults(ctx, d.ID, month)
			if err != nil {
				return mcp.Result{}, err
			}
			var items []map[string]any
			for _, x := range list {
				r := resultRow(x, m.Now())
				if a.Bool("attention") && r.Why == "" || !o.careFor(ctx).Has(r.ID) {
					continue
				}
				items = append(items, map[string]any{"id": r.ID, "name": r.Name, "month": x.Month().Month, "new_customers": r.New, "lost_customers": r.Lost,
					"customers_on_a_plan": r.Customers, "bought_from_you": r.Sales, "target": r.TargetState, "target_result": r.Target,
					"owes_you": r.Credit, "last_new_customer": r.LastNew, "needs_you": r.Why})
			}
			return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
		},
	}, {
		Name: "resellers_set_target", Title: "Set a reseller's target", Group: group, Ability: to.change(ResellerResultsSlug + ".update"), Allow: allow,
		Description: "Sets what a reseller should reach each month, from this month on. It replaces the target it has; with neither " +
			"part it has none. The reseller sees it on its dashboard.",
		Input: mcp.Object(map[string]mcp.Schema{
			"id":        mcp.String("Reseller id from resellers_list or resellers_results"),
			"customers": mcp.Integer("New customers each month"),
			"sales":     mcp.String("What it buys from you each month, before tax, such as 50000.00"),
			"currency":  mcp.String("Currency of sales, such as LKR; default the platform's"),
		}, "id"),
		Annotations: changeTool,
		Summary: func(a mcp.Args) string {
			return "Set the monthly target of reseller " + a.String("id")
		},
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			d, bad := partnerOfKind(ctx, o, partners.Distributor)
			if bad != nil {
				return *bad, nil
			}
			if !o.careFor(ctx).Has(a.String("id")) {
				return mcp.Error(fmt.Sprintf("%q is not one of your resellers.", a.String("id")), "call resellers_list for their ids"), nil
			}
			customers := ""
			if n, ok := a.Int64("customers"); ok {
				customers = strconv.FormatInt(n, 10)
			}
			t, err := readTarget(ctx, m, customers, a.String("sales"), a.String("currency"))
			var v *forms.ValidationError
			if errors.As(err, &v) {
				for _, msg := range v.Errors {
					err = errors.New(msg)
				}
			}
			if err == nil {
				err = m.SetTarget(ctx, d.ID, a.String("id"), t, actor(ctx))
			}
			if errors.Is(err, partners.ErrNotFound) {
				return mcp.Error(fmt.Sprintf("%q is not one of your resellers.", a.String("id")), "call resellers_list for their ids"), nil
			}
			if err != nil {
				return toolErr(err), nil
			}
			return mcp.JSON(map[string]any{"id": a.String("id"), "customers": t.Customers, "sales": cmp.Or(a.String("sales"), "0"), "currency": t.Currency}), nil
		},
	}}
}
