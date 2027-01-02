package bulletin

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
)

var (
	kindNames  = map[Kind]string{Note: "News", Material: "Sales material", Lesson: "Lesson"}
	kindColors = map[string]string{"News": "info", "Sales material": "success", "Lesson": "warning"}
)

// Who has read a message.
const (
	Opened    = "Opened"
	NotOpened = "Not opened"
	New       = "New"
)

// NewsRow is one piece of news, for who sent it or for who got it.
type NewsRow struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Text  string `json:"text"`
	Link  string `json:"link"`
	Sent  string `json:"sent"`
	// To, Opened and Readers are for the sender.
	To      string       `json:"to_text"`
	Opened  string       `json:"opened"`
	Readers []NewsReader `json:"readers"`
	// State is the reader's: New or Opened.
	State string `json:"state"`
}

// NewsReader is who got it, on the sender's page.
type NewsReader struct {
	Name  string `json:"name"`
	State string `json:"state"`
	When  string `json:"when"`
}

// Row is a message on a screen.
func (m Message) Row(id string, sent time.Time) *NewsRow {
	return &NewsRow{ID: id, Kind: kindNames[m.Kind], Title: m.Title, Text: m.Text, Link: m.Link, Sent: dayText(sent)}
}

func dayText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(dayLayout)
}

// ReadBy adds who got it, and when they opened it (zero: not yet). to says
// who it is for (Words.To).
func (r *NewsRow) ReadBy(to string, names []string, opened []time.Time) *NewsRow {
	r.To = to
	n := 0
	for i, name := range names {
		v := NewsReader{Name: name, State: NotOpened, When: dayText(opened[i])}
		if !opened[i].IsZero() {
			v.State, n = Opened, n+1
		}
		r.Readers = append(r.Readers, v)
	}
	r.Opened = fmt.Sprintf("%d of %d", n, len(names))
	return r
}

// GotAs is the row of somebody who opened it then (zero: not yet).
func (r *NewsRow) GotAs(opened time.Time) *NewsRow {
	if r.State = New; !opened.IsZero() {
		r.State = Opened
	}
	return r
}

// SentNews configures the sender's screen.
type SentNews struct {
	Slug, Plural, Group, Icon string
	Sort                      int
	Words                     Words
	// Help is said under the link's box.
	LinkHelp string
	// Receivers can be chosen to send it to.
	Receivers func(ctx *filament.Context) []forms.Option
	// List is what was sent, newest first (nil: the user has no such
	// screen).
	List func(ctx *filament.Context) ([]*NewsRow, error)
	// Send and Remove answer with an error in plain words.
	Send   func(ctx *filament.Context, m Message, to []string) error
	Remove func(ctx *filament.Context, id string) error
	// CanRemove decides who takes something back. nil: who sees the screen.
	CanRemove func(ctx *filament.Context) bool
}

// Resource is the screen.
func (c SentNews) Resource() *filament.BaseResource[*NewsRow] {
	w := c.Words
	res := fixed(filament.NewResource[*NewsRow](c.Slug).
		ModelName("Message").PluralModelName(c.Plural).
		NavigationGroup(c.Group).NavigationIcon(orText(c.Icon, "heroicon-megaphone")).NavigationSort(c.Sort).
		RecordID(func(r *NewsRow) string { return r.ID }))
	res.Table(func(t *tables.Table[*NewsRow]) *tables.Table[*NewsRow] {
		back := tables.Action[*NewsRow]("remove").Label("Take back").Icon("heroicon-trash").Color("danger").
			RequiresConfirmation().ModalHeading("Take it back?").
			ModalDescription("Your " + w.Many + " no longer see it here. The email they got stays with them.").
			Handle(func(ctx context.Context, r *NewsRow, _ map[string]any) error {
				fc := filament.FromContext(ctx)
				if fc == nil {
					return filament.ErrForbidden
				}
				return conflict(c.Remove(fc, r.ID))
			}).SuccessMessage("Taken back")
		if c.CanRemove != nil {
			back.Authorize(func(ctx context.Context, _ *NewsRow) bool {
				fc := filament.FromContext(ctx)
				return fc != nil && c.CanRemove(fc)
			})
		}
		return t.Columns(
			tables.TextColumn[*NewsRow]("title").Label("Title").Weight("bold"),
			tables.BadgeColumn[*NewsRow]("kind").Label("Kind").Colors(kindColors),
			tables.TextColumn[*NewsRow]("to_text").Label("To"),
			tables.TextColumn[*NewsRow]("opened").Label("Opened by"),
			tables.TextColumn[*NewsRow]("sent").Label("Sent on"),
		).Actions(tables.ViewAction[*NewsRow](), back)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Send to your "+w.Many).
			Description("They get an email and see it in their panel. You see who opened it.").Columns(2).Schema(
			forms.TextInput("title").Label("Title").Required(),
			forms.Select("kind").Label("Kind").Options(map[string]string{string(Note): kindNames[Note], string(Material): kindNames[Material],
				string(Lesson): kindNames[Lesson]}).Default(string(Note)),
			help(forms.Textarea("text").Label("Text").Rows(6), "What they should know or do."),
			help(forms.TextInput("link").Label("Link"), c.LinkHelp),
			forms.CheckboxList("to").Label("Only to these "+w.Many).
				HelperText("Choose none to send it to all of them, also to those who join later.").OptionsUsing(options(c.Receivers)),
		))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("Message").Schema(
				infolists.TextEntry("title").Label("Title").Weight("bold"),
				badge("kind", "Kind", kindColors),
				infolists.TextEntry("text").Label("Text"),
				infolists.TextEntry("link").Label("Link").Copyable(),
				infolists.TextEntry("sent").Label("Sent on"),
				infolists.TextEntry("opened").Label("Opened by"),
			),
			infolists.Section("Who opened it").Schema(
				infolists.RepeatableEntry("readers").Columns(3).Schema(
					infolists.TextEntry("name").Label(w.Title()),
					badge("state", "Status", map[string]string{Opened: "success", NotOpened: "gray"}),
					infolists.TextEntry("when").Label("Opened on"),
				),
			),
		)
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		err := c.Send(ctx, Message{Kind: Kind(str(data["kind"])), Title: str(data["title"]), Text: str(data["text"]), Link: str(data["link"])}, stringList(data["to"]))
		return refused(err, "title", [2]string{"link starts", "link"}, [2]string{"text", "text"})
	})
	listed(res, c.List, nil)
	return res
}

// GotNews configures the readers' screen.
type GotNews struct {
	Slug, Plural, Group, Icon string
	Sort                      int
	// Sees decides who has the screen (nil: everybody).
	Sees func(ctx *filament.Context) bool
	// List is what the signed-in user got, newest first; Open is one of
	// them, marked as opened (filament.ErrRecordNotFound: there is none).
	List func(ctx *filament.Context) ([]*NewsRow, error)
	Open func(ctx *filament.Context, id string) (*NewsRow, error)
	// Heading is over the list of new messages on the dashboard, Key its
	// key; WidgetSees decides who has it there (nil: who has the screen).
	Heading, Key string
	WidgetSees   func(ctx *filament.Context) bool
}

// Resource is the screen, with the number of new messages in the menu.
func (c GotNews) Resource() *filament.BaseResource[*NewsRow] {
	res := fixed(filament.NewResource[*NewsRow](c.Slug).
		ModelName("Message").PluralModelName(c.Plural).
		NavigationGroup(c.Group).NavigationIcon(orText(c.Icon, "heroicon-megaphone")).NavigationSort(c.Sort).
		RecordID(func(r *NewsRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		NavigationBadge(func(ctx *filament.Context) string {
			n := len(c.fresh(ctx))
			if n == 0 {
				return ""
			}
			return fmt.Sprint(n)
		}))
	if c.Sees != nil {
		res.CanViewAny(c.Sees)
	}
	res.Table(func(t *tables.Table[*NewsRow]) *tables.Table[*NewsRow] {
		return t.Columns(
			tables.TextColumn[*NewsRow]("title").Label("Title").Weight("bold"),
			tables.BadgeColumn[*NewsRow]("state").Label("Status").Colors(map[string]string{New: "warning", Opened: "gray"}),
			tables.BadgeColumn[*NewsRow]("kind").Label("Kind").Colors(kindColors),
			tables.TextColumn[*NewsRow]("sent").Label("Sent on"),
		).Actions(tables.ViewAction[*NewsRow]().Label("Read"),
			// after they read it, so that the sender knows it was opened
			tables.Action[*NewsRow]("link").Label("Open the link").Icon("heroicon-arrow-top-right-on-square").Color("primary").
				Visible(func(r *NewsRow) bool { return r.Link != "" && r.State == Opened }).
				URL(func(r *NewsRow) string { return r.Link }))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(infolists.Section("Message").Schema(
			infolists.TextEntry("title").Label("Title").Weight("bold"),
			badge("kind", "Kind", kindColors),
			infolists.TextEntry("text").Label("Text"),
			infolists.TextEntry("link").Label("Link").Copyable(),
			infolists.TextEntry("sent").Label("Sent on"),
		))
	})
	listed(res, c.List, c.Open)
	return res
}

func (c GotNews) fresh(ctx *filament.Context) []*NewsRow {
	list, _ := c.List(ctx)
	return slices.DeleteFunc(slices.Clone(list), func(r *NewsRow) bool { return r.State != New })
}

// Widget lists on the dashboard what the user hasn't opened yet.
func (c GotNews) Widget() *widgets.TableWidget {
	w := widgets.NewTableWidget(c.Heading).
		Columns(widgets.TableWidgetColumn{Name: "title", Label: "Title"}, widgets.TableWidgetColumn{Name: "kind", Label: "Kind"},
			widgets.TableWidgetColumn{Name: "sent", Label: "Sent on"}).
		Rows(func(ctx *filament.Context) []map[string]any {
			var out []map[string]any
			for _, r := range c.fresh(ctx) {
				if len(out) < 5 {
					out = append(out, map[string]any{"title": r.Title, "kind": r.Kind, "sent": r.Sent,
						widgets.RowURL: strings.TrimRight(ctx.Panel().GetPath(), "/") + "/resources/" + c.Slug + "/" + url.PathEscape(r.ID)})
				}
			}
			return out
		})
	w.Span(3).Key(c.Key).VisibleWhen(func(ctx *filament.Context) bool {
		sees := c.WidgetSees
		if sees == nil {
			sees = c.Sees
		}
		return (sees == nil || sees(ctx)) && len(c.fresh(ctx)) > 0
	})
	return w
}

// listed gives a screen its list, searched, and a record by its ID: open's,
// or the one in the list.
func listed[T interface {
	id() string
	words() string
}](res *filament.BaseResource[T], list func(ctx *filament.Context) ([]T, error), open func(ctx *filament.Context, id string) (T, error)) {
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]T, int, error) {
		all, err := list(ctx)
		if err != nil {
			return nil, 0, err
		}
		q := strings.ToLower(strings.TrimSpace(search))
		all = slices.DeleteFunc(all, func(r T) bool { return !strings.Contains(strings.ToLower(r.words()), q) })
		return pageOf(all, page, perPage), len(all), nil
	})
	if open == nil {
		open = func(ctx *filament.Context, id string) (none T, err error) {
			all, err := list(ctx)
			if err != nil {
				return none, err
			}
			for _, r := range all {
				if r.id() == id {
					return r, nil
				}
			}
			return none, filament.ErrRecordNotFound
		}
	}
	res.OnFind(open)
}

func (r *NewsRow) id() string    { return r.ID }
func (r *NewsRow) words() string { return r.Title + " " + r.Text }

func orText(s, other string) string {
	if s == "" {
		return other
	}
	return s
}
