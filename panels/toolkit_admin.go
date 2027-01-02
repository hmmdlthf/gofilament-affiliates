package panels

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
)

// The business's side of the toolkit (Options.Toolkit): how its affiliates
// do, its lessons for them, and which tools they have. News and rewards are
// in news.go.

// ResultRow is how one affiliate does.
type ResultRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	New       int    `json:"new"`
	Orders    int    `json:"orders"`
	Sales     string `json:"sales"`
	Earned    string `json:"earned"`
	Customers int    `json:"customers"`
	Clicks    int    `json:"clicks"`
	LastSale  string `json:"last_sale"`
	Why       string `json:"why"`
	// Months, Leads, Training and Page are on the affiliate's own page.
	Months   []ResultMonth `json:"months,omitempty"`
	Leads    string        `json:"leads,omitempty"`
	Training string        `json:"training,omitempty"`
	Page     string        `json:"page,omitempty"`
	noPage   bool
}

// ResultMonth is one month of it.
type ResultMonth struct {
	Month  string `json:"month"`
	New    int    `json:"new"`
	Orders int    `json:"orders"`
	Sales  string `json:"sales"`
	Earned string `json:"earned"`
}

const (
	stateSelling = "Selling"
	stateQuiet   = "Quiet"
	stateNew     = "No sale yet"
)

var resultColors = map[string]string{stateSelling: "success", stateQuiet: "warning", stateNew: "info"}

func resultRow(r *affiliates.Result, now time.Time) *ResultRow {
	mo := r.Month()
	out := &ResultRow{ID: r.Affiliate.ID, Name: r.Affiliate.Name, State: stateSelling, New: mo.New, Orders: mo.Orders, Sales: moneyList(mo.Sales),
		Earned: moneyList(mo.Earned), Customers: r.Customers, Clicks: r.Clicks, LastSale: day(r.LastSaleAt), noPage: r.Affiliate.NoPage}
	switch {
	case r.Quiet && r.LastSaleAt.IsZero():
		out.State, out.Why = stateQuiet, "No sale yet."
	case r.Quiet:
		out.State, out.Why = stateQuiet, fmt.Sprintf("No sale for %d days.", int(now.Sub(r.LastSaleAt).Hours()/24))
	case r.LastSaleAt.IsZero():
		out.State = stateNew
	}
	for i := len(r.Months) - 1; i >= 0; i-- {
		x := &r.Months[i]
		label := x.Month
		if t, err := time.Parse("2006-01", x.Month); err == nil {
			label = t.Format("January 2006")
		}
		out.Months = append(out.Months, ResultMonth{Month: label, New: x.New, Orders: x.Orders, Sales: moneyList(x.Sales), Earned: moneyList(x.Earned)})
	}
	return out
}

// more fills in what the affiliate's own page says about the tools. Leads are
// only counted: who they are is the affiliate's business.
func (k *Toolkit) more(ctx context.Context, a *affiliates.Affiliate, row *ResultRow) error {
	if k.o.Leads != nil {
		list, err := k.o.Leads.List(ctx, Owner(a))
		if err != nil {
			return err
		}
		open := 0
		for _, l := range list {
			if l.Open() {
				open++
			}
		}
		row.Leads = fmt.Sprintf("%d open, %d in all", open, len(list))
	}
	if k.o.Training != nil {
		own, err := k.lessonsOf(ctx)
		if err != nil {
			return err
		}
		all := append(own, k.o.Lessons...)
		p, err := k.o.Training.Progress(ctx, Owner(a), a.ID)
		if err != nil {
			return err
		}
		switch done, of := p.Count(all); {
		case of == 0:
		case done == 0:
			row.Training = "Not started"
		case done == of:
			row.Training = "Finished"
		default:
			row.Training = fmt.Sprintf("%d of %d lessons", done, of)
		}
	}
	if k.o.Campaigns != nil {
		p, err := k.o.Campaigns.Page(ctx, Owner(a))
		if err != nil {
			return err
		}
		switch {
		case a.NoPage:
			row.Page = "You switched it off"
		case !p.On:
			row.Page = "Not used"
		default:
			row.Page = k.PageURL(ctx, a, "")
		}
	}
	return nil
}

func resultsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*ResultRow] {
	k := o.Toolkit
	res := readOnlyList(filament.NewResource[*ResultRow](ResultsSlug).
		ModelName("Affiliate").PluralModelName("Results").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-chart-bar").NavigationSort(2).
		RecordID(func(r *ResultRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		Tabs(&filament.ResourceTab{Key: "all", Label: "This month"},
			&filament.ResourceTab{Key: "quiet", Label: stateQuiet, Query: map[string]string{"quiet": "1"}}))
	page := func(on bool) *tables.TableAction[*ResultRow] {
		a := tables.Action[*ResultRow]("page_off").Label("Switch their page off").Icon("heroicon-eye-slash").Color("danger").
			RequiresConfirmation().ModalHeading("Switch their page off?").ModalDescription("Nobody can open it until you switch it on again. What they wrote stays.")
		if on {
			a = tables.Action[*ResultRow]("page_on").Label("Allow their page").Icon("heroicon-eye").Color("success")
		}
		return a.Visible(func(r *ResultRow) bool { return k.o.Campaigns != nil && r.noPage == on }).
			Authorize(func(ctx context.Context, _ *ResultRow) bool { return o.allow(ctx, "page") }).
			Handle(func(ctx context.Context, r *ResultRow, _ map[string]any) error {
				_, err := m.SetPage(o.scopedGo(ctx), r.ID, on)
				return pErr(err)
			})
	}
	res.Table(func(t *tables.Table[*ResultRow]) *tables.Table[*ResultRow] {
		return t.Columns(
			tables.TextColumn[*ResultRow]("name").Label("Affiliate").Weight("bold"),
			tables.BadgeColumn[*ResultRow]("state").Label("Status").Colors(resultColors),
			tables.TextColumn[*ResultRow]("new").Label("New customers"),
			tables.TextColumn[*ResultRow]("orders").Label("Sales"),
			tables.TextColumn[*ResultRow]("sales").Label("Sold for"),
			tables.TextColumn[*ResultRow]("earned").Label("Commission"),
			tables.TextColumn[*ResultRow]("last_sale").Label("Last sale"),
			tables.TextColumn[*ResultRow]("customers").Label("Customers in all").Toggleable().ToggledHiddenByDefault(),
			tables.TextColumn[*ResultRow]("clicks").Label("Clicks in all").Toggleable().ToggledHiddenByDefault(),
		).Actions(tables.ViewAction[*ResultRow](), page(false), page(true))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		state := infolists.BadgeEntry("state").Colors(resultColors)
		state.Label("Status")
		return i.Schema(
			infolists.Section("Now").Columns(3).Schema(
				infolists.TextEntry("name").Label("Affiliate").Weight("bold"), state,
				infolists.TextEntry("why").Label("Why it needs you"),
				infolists.TextEntry("customers").Label("Customers in all"),
				infolists.TextEntry("clicks").Label("Clicks in all"),
				infolists.TextEntry("last_sale").Label("Last sale"),
				infolists.TextEntry("leads").Label("Their leads"),
				infolists.TextEntry("training").Label("Training"),
				infolists.TextEntry("page").Label("Their page"),
			),
			infolists.Section("Month by month").Schema(
				infolists.RepeatableEntry("months").Columns(5).Schema(
					infolists.TextEntry("month").Label("Month").Weight("bold"),
					infolists.TextEntry("new").Label("New customers"),
					infolists.TextEntry("orders").Label("Sales"),
					infolists.TextEntry("sales").Label("Sold for"),
					infolists.TextEntry("earned").Label("Commission"),
				),
			),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*ResultRow, int, error) {
		rows, err := resultRows(ctx, m, o)
		q := strings.ToLower(strings.TrimSpace(search))
		var out []*ResultRow
		for _, r := range rows {
			if (filters["quiet"] == "" || r.State == stateQuiet) && strings.Contains(strings.ToLower(r.Name), q) {
				out = append(out, r)
			}
		}
		return pageOf(out, page, perPage), len(out), err
	})
	res.OnFind(func(ctx *filament.Context, id string) (*ResultRow, error) {
		rows, err := resultRows(ctx, m, o)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.ID == id {
				c := o.scoped(ctx)
				a, err := m.Affiliate(c, id)
				if err != nil {
					return nil, notFound(err)
				}
				return r, k.more(c, a, r)
			}
		}
		return nil, filament.ErrRecordNotFound
	})
	return res
}

func resultRows(ctx *filament.Context, m *affiliates.Manager, o Options) ([]*ResultRow, error) {
	list, err := m.Results(o.scoped(ctx), o.Toolkit.location(ctx.GoContext(), o.TenantOf(ctx)))
	rows := make([]*ResultRow, len(list))
	for i, r := range list {
		rows[i] = resultRow(r, m.Now())
	}
	return rows, err
}

// ---- lessons ---------------------------------------------------------------------

// LessonRow is a lesson the business wrote.
type LessonRow struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	About   string `json:"about"`
	Text    string `json:"text"`
	Link    string `json:"link"`
	Minutes int    `json:"minutes"`
	Sort    int    `json:"sort"`
	Shown   bool   `json:"shown"`
	State   string `json:"state"`
}

func lessonRow(l *affiliates.Lesson) *LessonRow {
	r := &LessonRow{ID: l.ID, Title: l.Title, About: l.About, Text: l.Text, Link: l.Link, Minutes: l.Minutes, Sort: l.Sort, Shown: !l.Off, State: "Shown"}
	if l.Off {
		r.State = "Hidden"
	}
	return r
}

func ticked(v any) bool { return v == true || str(v) == "true" || str(v) == "1" || str(v) == "on" }

func lessonsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*LessonRow] {
	res := filament.NewResource[*LessonRow](LessonsSlug).
		ModelName("Lesson").PluralModelName("Lessons").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-academic-cap").NavigationSort(6).
		RecordID(func(r *LessonRow) string { return r.ID })
	res.Table(func(t *tables.Table[*LessonRow]) *tables.Table[*LessonRow] {
		return t.Columns(
			tables.TextColumn[*LessonRow]("title").Label("Title").Weight("bold"),
			tables.TextColumn[*LessonRow]("about").Label("What it is about").Limit(80),
			tables.TextColumn[*LessonRow]("minutes").Label("Minutes"),
			tables.BadgeColumn[*LessonRow]("state").Label("Status").Colors(map[string]string{"Shown": "success", "Hidden": "gray"}),
		).Actions(tables.EditAction[*LessonRow](), tables.DeleteAction[*LessonRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		link := forms.TextInput("link").Label("Link")
		link.HelperText("A video or a page. It starts with https://")
		minutes := forms.TextInput("minutes").Label("Minutes").Numeric()
		minutes.HelperText("How long it takes.")
		return f.Schema(forms.Section("Lesson").Description("Your affiliates find it under Training, before the ready-made lessons. {name} becomes the affiliate's name.").Columns(2).Schema(
			forms.TextInput("title").Label("Title").Required(),
			forms.TextInput("about").Label("What it is about"),
			forms.Textarea("text").Label("Text").Required().Rows(12).ColumnSpan(2),
			link, minutes,
			forms.TextInput("sort").Label("Place in the list").Numeric().Default("0"),
			forms.Toggle("shown").Label("Show it to affiliates").Default(true),
		))
	})
	read := func(id string, data map[string]any) affiliates.Lesson {
		n := func(key string) int { v, _ := strconv.Atoi(strings.TrimSuffix(str(data[key]), ".0")); return v }
		l := affiliates.Lesson{ID: id, Title: str(data["title"]), About: str(data["about"]), Text: str(data["text"]), Link: str(data["link"]),
			Minutes: n("minutes"), Sort: n("sort")}
		if v, ok := data["shown"]; ok {
			l.Off = !ticked(v)
		}
		return l
	}
	said := func(err error) error {
		if err == nil {
			return nil
		}
		field := "text"
		for word, key := range map[string]string{"title": "title", "about": "about", "link": "link", "minutes": "minutes"} {
			if strings.Contains(err.Error(), word) {
				field = key
			}
		}
		return fieldErr(field, err)
	}
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		_, err := m.SaveLesson(o.scoped(ctx), read("", data))
		return said(err)
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		_, err := m.SaveLesson(o.scoped(ctx), read(id, data))
		return said(err)
	})
	res.OnDelete(func(ctx *filament.Context, id string) error { return pErr(m.DeleteLesson(o.scoped(ctx), id)) })
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*LessonRow, int, error) {
		list, err := m.Lessons(o.scoped(ctx))
		q := strings.ToLower(strings.TrimSpace(search))
		var rows []*LessonRow
		for _, l := range list {
			if strings.Contains(strings.ToLower(l.Title+" "+l.About), q) {
				rows = append(rows, lessonRow(l))
			}
		}
		return pageOf(rows, page, perPage), len(rows), err
	})
	res.OnFind(func(ctx *filament.Context, id string) (*LessonRow, error) {
		l, err := m.Lesson(o.scoped(ctx), id)
		if err != nil {
			return nil, notFound(err)
		}
		return lessonRow(l), nil
	})
	return res
}

// ---- which tools -----------------------------------------------------------------

// ToolsRow is what the business lets its affiliates use.
type ToolsRow struct {
	ID       string `json:"id"`
	Leads    bool   `json:"leads"`
	Page     bool   `json:"page"`
	Messages bool   `json:"messages"`
	Plan     bool   `json:"plan"`
	Training bool   `json:"training"`
	Weekly   bool   `json:"weekly"`
	On       string `json:"on"`
	Off      string `json:"off"`
}

// toolSwitch is one of them, when the app offers it.
type toolSwitch struct {
	key, label, help string
	of               func(t *affiliates.Tools) *bool
}

func (k *Toolkit) switches() []toolSwitch {
	var out []toolSwitch
	add := func(offered bool, key, label, help string, of func(t *affiliates.Tools) *bool) {
		if offered {
			out = append(out, toolSwitch{key, label, help, of})
		}
	}
	add(k.o.Leads != nil, "leads", "Leads", "A list of people who may buy, with follow-ups. You see how many they have, not who they are.",
		func(t *affiliates.Tools) *bool { return &t.Leads })
	add(k.o.Campaigns != nil, "page", "Their own page", "A page about what you sell, in your name, with a link for each post or leaflet. You can switch off one affiliate's page under Results. It needs Leads.",
		func(t *affiliates.Tools) *bool { return &t.Page })
	add(k.o.Messages, "messages", "Messages to many leads", fmt.Sprintf("Emails go out in your name, at most %d a day for each affiliate, each with a link to get no more. It needs Leads.", k.o.PerDay),
		func(t *affiliates.Tools) *bool { return &t.Messages })
	add(k.o.Plan != nil, "plan", "Day plan", "What they want to do today and later, with their follow-ups in it.", func(t *affiliates.Tools) *bool { return &t.Plan })
	add(k.o.Training != nil, "training", "Training", "Short lessons about selling, and the ones you write under Lessons.", func(t *affiliates.Tools) *bool { return &t.Training })
	add(true, "weekly", "Weekly summary", "An email every Monday with their new customers, sales and what waits for them. Each affiliate can switch it off.",
		func(t *affiliates.Tools) *bool { return &t.Weekly })
	return out
}

// toolsResource is one record, like the program's settings.
func toolsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*ToolsRow] {
	all := o.Toolkit.switches()
	row := func(t affiliates.Tools) *ToolsRow {
		r := &ToolsRow{ID: "tools", Leads: t.Leads, Page: t.Page, Messages: t.Messages, Plan: t.Plan, Training: t.Training, Weekly: t.Weekly}
		var on, off []string
		for _, s := range all {
			if *s.of(&t) {
				on = append(on, s.label)
			} else {
				off = append(off, s.label)
			}
		}
		r.On, r.Off = strings.Join(on, ", "), strings.Join(off, ", ")
		return r
	}
	no := func(*filament.Context) bool { return false }
	res := filament.NewResource[*ToolsRow](ToolsSlug).
		ModelName("What affiliates can use").PluralModelName("What affiliates can use").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-wrench-screwdriver").NavigationSort(7).
		RecordID(func(r *ToolsRow) string { return r.ID }).
		CanCreate(no).CanDelete(func(*filament.Context, *ToolsRow) bool { return false }).CanDeleteAny(no)
	res.Table(func(t *tables.Table[*ToolsRow]) *tables.Table[*ToolsRow] {
		return t.Columns(
			tables.TextColumn[*ToolsRow]("on").Label("They have").Weight("bold"),
			tables.TextColumn[*ToolsRow]("off").Label("Switched off"),
		).Actions(tables.EditAction[*ToolsRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		var fields []forms.Component
		for _, s := range all {
			t := forms.Toggle(s.key).Label(s.label)
			t.HelperText(s.help)
			fields = append(fields, t)
		}
		return f.Schema(forms.Section("In the affiliates' portal").
			Description("Besides their codes, customers and earnings. What they wrote stays when you switch something off.").Columns(2).Schema(fields...))
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*ToolsRow, int, error) {
		t, err := m.Tools(o.scoped(ctx))
		if err != nil {
			return nil, 0, err
		}
		return []*ToolsRow{row(t)}, 1, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*ToolsRow, error) {
		t, err := m.Tools(o.scoped(ctx))
		if err != nil || id != "tools" {
			return nil, filament.ErrRecordNotFound
		}
		return row(t), nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		c := o.scoped(ctx)
		t, err := m.Tools(c)
		if err != nil || id != "tools" {
			return filament.ErrRecordNotFound
		}
		for _, s := range all {
			if v, ok := data[s.key]; ok {
				*s.of(&t) = ticked(v)
			}
		}
		if !t.Leads && (t.Page || t.Messages) {
			return fieldErr("leads", fmt.Errorf("their page and messages need Leads; switch those off too"))
		}
		return pErr(m.SaveTools(c, t))
	})
	return res
}

// ToolkitResources are the business's screens of the toolkit, nil without
// Options.Toolkit.
type ToolkitResources struct {
	Results *filament.BaseResource[*ResultRow]
	News    *filament.BaseResource[*bulletin.NewsRow]
	Rewards *filament.BaseResource[*bulletin.RewardRow]
	Lessons *filament.BaseResource[*LessonRow] // nil without Training
	Tools   *filament.BaseResource[*ToolsRow]
}

func addToolkitAdmin(p *filament.Panel, m *affiliates.Manager, o Options) ToolkitResources {
	if o.Toolkit == nil {
		return ToolkitResources{}
	}
	r := ToolkitResources{Results: resultsResource(m, o), News: newsResource(m, o), Rewards: rewardsResource(m, o), Tools: toolsResource(m, o)}
	p.Resource(r.Results).Resource(r.News).Resource(r.Rewards)
	if o.Toolkit.o.Training != nil {
		r.Lessons = lessonsResource(m, o)
		p.Resource(r.Lessons)
	}
	p.Resource(r.Tools)
	return r
}
