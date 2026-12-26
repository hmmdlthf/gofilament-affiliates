package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// What a distributor sends its resellers: news, sales material and lessons,
// and who opened it (partners.News).

// Slugs of the news screens: the distributor's, and its resellers'.
const (
	ResellerNewsSlug    = "reseller-news"
	DistributorNewsSlug = "distributor-news"
)

var newsKinds = map[partners.NewsKind]string{partners.NewsNote: "News", partners.NewsMaterial: "Sales material", partners.NewsLesson: "Lesson"}

var newsColors = map[string]string{"News": "info", "Sales material": "success", "Lesson": "warning"}

// NewsRow is one piece of news on either screen.
type NewsRow struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Text  string `json:"text"`
	Link  string `json:"link"`
	Sent  string `json:"sent"`
	// To, Opened and Readers are for the distributor.
	To      string       `json:"to_text"`
	Opened  string       `json:"opened"`
	Readers []NewsReader `json:"readers"`
	// State is the reseller's: New or Opened.
	State string `json:"state"`
}

// NewsReader is a reseller on the page of what was sent.
type NewsReader struct {
	Name  string `json:"name"`
	State string `json:"state"`
	When  string `json:"when"`
}

const (
	newsOpened = "Opened"
	newsNot    = "Not opened"
	newsNew    = "New"
)

func newsRow(n *partners.News) *NewsRow {
	return &NewsRow{ID: n.ID, Kind: newsKinds[n.Kind], Title: n.Title, Text: n.Text, Link: n.Link, Sent: day(n.CreatedAt)}
}

func sentRow(n *partners.News, readers []partners.NewsReader) *NewsRow {
	r := newsRow(n)
	r.To = "All resellers"
	if len(n.To) > 0 {
		r.To = "Chosen resellers"
	}
	opened := 0
	for _, x := range readers {
		v := NewsReader{Name: x.Reseller.Name, State: newsNot, When: day(x.OpenedAt)}
		if !x.OpenedAt.IsZero() {
			v.State, opened = newsOpened, opened+1
		}
		r.Readers = append(r.Readers, v)
	}
	r.Opened = fmt.Sprintf("%d of %d", opened, len(readers))
	return r
}

func gotRow(n *partners.News, resellerID string) *NewsRow {
	r := newsRow(n)
	if r.State = newsNew; !n.Opened[resellerID].IsZero() {
		r.State = newsOpened
	}
	return r
}

func searchNews(list []*NewsRow, search string) []*NewsRow {
	q := strings.ToLower(strings.TrimSpace(search))
	return slices.DeleteFunc(list, func(r *NewsRow) bool { return !strings.Contains(strings.ToLower(r.Title+" "+r.Text), q) })
}

// sentNews is the distributor's screen.
func sentNews(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*NewsRow] {
	me := func(ctx *filament.Context) (string, bool) {
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != partners.Distributor {
			return "", false
		}
		return p.ID, true
	}
	res := filament.NewResource[*NewsRow](ResellerNewsSlug).
		ModelName("Message").PluralModelName("News and material").
		NavigationGroup(group).NavigationIcon("heroicon-megaphone").NavigationSort(4).
		RecordID(func(r *NewsRow) string { return r.ID }).
		CanEdit(func(*filament.Context, *NewsRow) bool { return false }).
		CanDelete(func(*filament.Context, *NewsRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	res.Table(func(t *tables.Table[*NewsRow]) *tables.Table[*NewsRow] {
		return t.Columns(
			tables.TextColumn[*NewsRow]("title").Label("Title").Weight("bold"),
			tables.BadgeColumn[*NewsRow]("kind").Label("Kind").Colors(newsColors),
			tables.TextColumn[*NewsRow]("to_text").Label("To"),
			tables.TextColumn[*NewsRow]("opened").Label("Opened by"),
			tables.TextColumn[*NewsRow]("sent").Label("Sent on"),
		).Actions(tables.ViewAction[*NewsRow](),
			tables.Action[*NewsRow]("remove").Label("Take back").Icon("heroicon-trash").Color("danger").
				RequiresConfirmation().ModalHeading("Take it back?").
				ModalDescription("Your resellers no longer see it here. The email they got stays with them.").
				Handle(func(ctx context.Context, r *NewsRow, _ map[string]any) error {
					fc := filament.FromContext(ctx)
					if fc == nil {
						return errNoPartner
					}
					id, ok := me(fc)
					if !ok {
						return errNoPartner
					}
					return pErr(m.RemoveNews(ctx, id, r.ID))
				}).SuccessMessage("Taken back"))
	})
	res.Form(func(f *forms.Form) *forms.Form {
		text := forms.Textarea("text").Label("Text").Rows(6)
		text.HelperText("What they should know or do.")
		return f.Schema(forms.Section("Send to your resellers").
			Description("They get an email and see it in their panel. You see who opened it.").Columns(2).Schema(
			forms.TextInput("title").Label("Title").Required(),
			forms.Select("kind").Label("Kind").Options(map[string]string{string(partners.NewsNote): newsKinds[partners.NewsNote],
				string(partners.NewsMaterial): newsKinds[partners.NewsMaterial], string(partners.NewsLesson): newsKinds[partners.NewsLesson]}).
				Default(string(partners.NewsNote)),
			text,
			help(forms.TextInput("link").Label("Link"), "A video, a shared file, or a presentation from your Sales kit. It starts with https://"),
			forms.CheckboxList("to").Label("Only to these resellers").
				HelperText("Choose none to send it to all of them, also to those who join later.").
				OptionsUsing(func(ctx context.Context) []forms.Option {
					fc := filament.FromContext(ctx)
					if fc == nil {
						return nil
					}
					id, ok := me(fc)
					if !ok {
						return nil
					}
					list, _ := m.Resellers(ctx, id)
					var out []forms.Option
					for _, p := range list {
						if p.Status.Live() && p.TenantID != "" {
							out = append(out, forms.Option{Value: p.ID, Label: p.Name})
						}
					}
					return out
				}),
		))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("Message").Schema(
				infolists.TextEntry("title").Label("Title").Weight("bold"),
				badge("kind", "Kind", newsColors),
				infolists.TextEntry("text").Label("Text"),
				infolists.TextEntry("link").Label("Link").Copyable(),
				infolists.TextEntry("sent").Label("Sent on"),
				infolists.TextEntry("opened").Label("Opened by"),
			),
			infolists.Section("Who opened it").Schema(
				infolists.RepeatableEntry("readers").Columns(3).Schema(
					infolists.TextEntry("name").Label("Reseller"),
					badge("state", "Status", map[string]string{newsOpened: "success", newsNot: "gray"}),
					infolists.TextEntry("when").Label("Opened on"),
				),
			),
		)
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		id, ok := me(ctx)
		if !ok {
			return errNoPartner
		}
		c := ctx.GoContext()
		_, err := m.SendNews(c, id, partners.News{Title: str(data["title"]), Text: str(data["text"]), Link: str(data["link"]),
			Kind: partners.NewsKind(str(data["kind"])), To: stringList(data["to"])}, actor(c))
		if err == nil {
			return nil
		}
		field := "title"
		if strings.Contains(err.Error(), "link starts") {
			field = "link"
		} else if strings.Contains(err.Error(), "text") {
			field = "text"
		}
		return pFieldErr(field, err)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*NewsRow, int, error) {
		id, ok := me(ctx)
		if !ok {
			return nil, 0, nil
		}
		list, readers, err := m.NewsWithReaders(ctx.GoContext(), id)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*NewsRow, len(list))
		for i, n := range list {
			rows[i] = sentRow(n, readers[i])
		}
		rows = searchNews(rows, search)
		return pageOf(rows, page, perPage), len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*NewsRow, error) {
		mine, ok := me(ctx)
		if !ok {
			return nil, filament.ErrRecordNotFound
		}
		list, readers, err := m.NewsWithReaders(ctx.GoContext(), mine)
		if err != nil {
			return nil, err
		}
		for i, n := range list {
			if n.ID == id {
				return sentRow(n, readers[i]), nil
			}
		}
		return nil, filament.ErrRecordNotFound
	})
	return res
}

// gotNews is the resellers' screen, and their dashboard's list of what they
// haven't opened yet. Resellers without a distributor don't have it.
func gotNews(m *partners.Manager, o AgentOptions, group string) (*filament.BaseResource[*NewsRow], *widgets.TableWidget) {
	me := func(ctx *filament.Context) string {
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != partners.Reseller || p.ParentID == "" {
			return ""
		}
		return p.ID
	}
	rows := func(ctx *filament.Context) ([]*NewsRow, error) {
		id := me(ctx)
		if id == "" {
			return nil, nil
		}
		list, err := m.NewsFor(ctx.GoContext(), id)
		out := make([]*NewsRow, len(list))
		for i, n := range list {
			out[i] = gotRow(n, id)
		}
		return out, err
	}
	res := readOnly(filament.NewResource[*NewsRow](DistributorNewsSlug).
		ModelName("Message").PluralModelName("From your distributor").
		NavigationGroup(group).NavigationIcon("heroicon-megaphone").NavigationSort(4).
		RecordID(func(r *NewsRow) string { return r.ID }).
		CanViewAny(func(ctx *filament.Context) bool { return me(ctx) != "" }).
		NavigationBadge(func(ctx *filament.Context) string {
			list, _ := rows(ctx)
			n := 0
			for _, r := range list {
				if r.State == newsNew {
					n++
				}
			}
			if n == 0 {
				return ""
			}
			return fmt.Sprint(n)
		}))
	res.Table(func(t *tables.Table[*NewsRow]) *tables.Table[*NewsRow] {
		return t.Columns(
			tables.TextColumn[*NewsRow]("title").Label("Title").Weight("bold"),
			tables.BadgeColumn[*NewsRow]("state").Label("Status").Colors(map[string]string{newsNew: "warning", newsOpened: "gray"}),
			tables.BadgeColumn[*NewsRow]("kind").Label("Kind").Colors(newsColors),
			tables.TextColumn[*NewsRow]("sent").Label("Sent on"),
		).Actions(tables.ViewAction[*NewsRow]().Label("Read"),
			// after they read it, so that the distributor knows it was opened
			tables.Action[*NewsRow]("link").Label("Open the link").Icon("heroicon-arrow-top-right-on-square").Color("primary").
				Visible(func(r *NewsRow) bool { return r.Link != "" && r.State == newsOpened }).
				URL(func(r *NewsRow) string { return r.Link }))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(infolists.Section("Message").Schema(
			infolists.TextEntry("title").Label("Title").Weight("bold"),
			badge("kind", "Kind", newsColors),
			infolists.TextEntry("text").Label("Text"),
			infolists.TextEntry("link").Label("Link").Copyable(),
			infolists.TextEntry("sent").Label("Sent on"),
		))
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*NewsRow, int, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, 0, err
		}
		list = searchNews(list, search)
		return pageOf(list, page, perPage), len(list), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*NewsRow, error) {
		mine := me(ctx)
		if mine == "" {
			return nil, filament.ErrRecordNotFound
		}
		n, err := m.OpenNews(ctx.GoContext(), mine, id)
		if errors.Is(err, partners.ErrNotFound) {
			return nil, filament.ErrRecordNotFound
		}
		if err != nil {
			return nil, err
		}
		return gotRow(n, mine), nil
	})

	w := widgets.NewTableWidget("New from your distributor").
		Columns(widgets.TableWidgetColumn{Name: "title", Label: "Title"}, widgets.TableWidgetColumn{Name: "kind", Label: "Kind"},
			widgets.TableWidgetColumn{Name: "sent", Label: "Sent on"}).
		Rows(func(ctx *filament.Context) []map[string]any {
			list, _ := rows(ctx)
			var out []map[string]any
			for _, r := range list {
				if r.State == newsNew && len(out) < 5 {
					out = append(out, map[string]any{"title": r.Title, "kind": r.Kind, "sent": r.Sent,
						widgets.RowURL: resourceLink(ctx, DistributorNewsSlug+"/"+url.PathEscape(r.ID))})
				}
			}
			return out
		})
	w.Span(3).Key("distributor-news").VisibleWhen(o.sees(o.newsArea(), func(ctx *filament.Context) bool {
		list, _ := rows(ctx)
		return slices.ContainsFunc(list, func(r *NewsRow) bool { return r.State == newsNew })
	}))
	return res, w
}

// badge is a labelled badge of a page.
func badge(name, label string, colors map[string]string) *infolists.BadgeEntryDef {
	b := infolists.BadgeEntry(name).Colors(colors)
	b.Label(label)
	return b
}

// newsArea is the area a reseller's news belongs to: what it sells with.
func (o AgentOptions) newsArea() string {
	if o.SalesKit != nil {
		return AreaSalesKit
	}
	return AreaCustomers
}

// newsTools let a distributor's AI apps send news and see who opened it.
func newsTools(m *partners.Manager, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	return []mcp.Tool{{
		Name: "reseller_news_list", Title: "List what you sent your resellers", Group: group, Ability: to.ability(ResellerNewsSlug + ".viewAny"), Allow: allow,
		Description: "News, sales material and lessons you sent your resellers, newest first, with who opened each. " +
			"Returns {items, next_cursor, total}. Changes nothing.",
		Input: pagingProps(nil), Annotations: readOnlyTool,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			d, bad := partnerOfKind(ctx, o, partners.Distributor)
			if bad != nil {
				return *bad, nil
			}
			list, readers, err := m.NewsWithReaders(ctx, d.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			items := make([]map[string]any, len(list))
			for i, n := range list {
				r := sentRow(n, readers[i])
				items[i] = map[string]any{"id": r.ID, "kind": r.Kind, "title": r.Title, "text": r.Text, "link": r.Link, "sent": r.Sent, "to": r.To,
					"opened_by": r.Opened, "resellers": r.Readers}
			}
			return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
		},
	}, {
		Name: "reseller_news_send", Title: "Send news to your resellers", Group: group, Ability: to.change(ResellerNewsSlug + ".create"), Allow: allow,
		Description: "Sends news, sales material or a lesson to your resellers: by email, and in their panel. An email can't be taken back, " +
			"so show the user the title, the text and who gets it first.",
		Input: mcp.Object(map[string]mcp.Schema{
			"title": mcp.String("Up to 120 characters"),
			"text":  mcp.String("Plain text"),
			"link":  mcp.String("A page, video or shared file, starting with https://"),
			"kind":  mcp.Enum("Default news", string(partners.NewsNote), string(partners.NewsMaterial), string(partners.NewsLesson)),
			"to": {"type": "array", "items": mcp.String("Reseller id"),
				"description": "Reseller ids from resellers_list; none sends it to all of them"},
		}, "title"),
		Annotations: changeTool,
		Summary: func(a mcp.Args) string {
			who := "all your resellers"
			if n := len(a.Strings("to")); n > 0 {
				who = fmt.Sprintf("%d of your resellers", n)
			}
			return "Send \"" + a.String("title") + "\" to " + who
		},
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			d, bad := partnerOfKind(ctx, o, partners.Distributor)
			if bad == nil {
				bad = to.noEmail()
			}
			if bad != nil {
				return *bad, nil
			}
			mine, err := m.Resellers(ctx, d.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			for _, id := range a.Strings("to") {
				if !slices.ContainsFunc(mine, func(p *partners.Partner) bool { return p.ID == id }) {
					return mcp.Error(fmt.Sprintf("Nothing was sent: %q is not one of your resellers.", id), "call resellers_list for their ids"), nil
				}
			}
			n, err := m.SendNews(ctx, d.ID, partners.News{Title: a.String("title"), Text: a.String("text"), Link: a.String("link"),
				Kind: partners.NewsKind(a.String("kind")), To: a.Strings("to")}, actor(ctx))
			if err != nil {
				return toolErr(err), nil
			}
			return mcp.JSON(map[string]any{"id": n.ID, "title": n.Title, "state": "sent"}), nil
		},
	}}
}

// gotNewsTool lets a reseller's AI apps read what its distributor sent. It
// doesn't count as opened.
func gotNewsTool(m *partners.Manager, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool) mcp.Tool {
	return mcp.Tool{
		Name: "distributor_news_list", Title: "List what your distributor sent", Group: group, Ability: to.ability(DistributorNewsSlug + ".viewAny"), Allow: allow,
		Description: "News, sales material and lessons from your distributor, newest first. Returns {items, next_cursor, total}. Changes nothing.",
		Input:       pagingProps(nil), Annotations: readOnlyTool,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			p, bad := partnerOfKind(ctx, o, partners.Reseller)
			if bad != nil {
				return *bad, nil
			}
			list, err := m.NewsFor(ctx, p.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			items := make([]map[string]any, len(list))
			for i, n := range list {
				r := gotRow(n, p.ID)
				items[i] = map[string]any{"id": r.ID, "kind": r.Kind, "title": r.Title, "text": r.Text, "link": r.Link, "sent": r.Sent, "state": r.State}
			}
			return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
		},
	}
}
