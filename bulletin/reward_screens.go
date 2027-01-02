package bulletin

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// RewardRow is one reward, for who offers it or for who can get it.
type RewardRow struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Gives string `json:"gives"`
	Text  string `json:"text"`
	Goal  string `json:"goal"`
	From  string `json:"from"`
	Until string `json:"until"`
	State string `json:"state"`
	// To, Reached and Resellers are for who offers it: who can get it, and
	// how far each of them is.
	To        string         `json:"to_text"`
	Reached   string         `json:"reached"`
	Resellers []RewardPerson `json:"resellers"`
	// SoFar, Mine and Given are the signed-in user's own.
	SoFar string `json:"so_far"`
	Mine  string `json:"mine"`
	Given string `json:"given"`

	running, waiting bool
	toGive           int
}

// RewardPerson is how far somebody is, on the page of who offers it.
type RewardPerson struct {
	Name  string `json:"name"`
	SoFar string `json:"so_far"`
	State string `json:"state"`
	Given string `json:"given"`
}

// How far somebody is.
const (
	OnTheWay      = "On the way"
	RewardReached = "Reached"
	RewardGiven   = "Given"
	RewardMissed  = "Not reached"
)

var (
	stateNames   = map[State]string{Coming: "Not started", Running: "Running", Over: "Over", Stopped: "Stopped"}
	stateColors  = map[string]string{"Not started": "info", "Running": "success", "Over": "gray", "Stopped": "gray"}
	personColors = map[string]string{OnTheWay: "info", RewardReached: "warning", RewardGiven: "success", RewardMissed: "gray"}
)

// Goal says in words what somebody has to reach, such as "10 new customers".
// sell is what Sales counts: "buy for", "sell for".
func (t Terms) Goal(sell string) string {
	var parts []string
	if t.Customers > 0 && t.Paying {
		parts = append(parts, Plural(t.Customers, "new customer who pays", "new customers who pay"))
	} else if t.Customers > 0 {
		parts = append(parts, Plural(t.Customers, "new customer", "new customers"))
	}
	if t.Sales > 0 {
		parts = append(parts, sell+" "+payment.FormatMoney(t.Sales, t.Currency))
	}
	return strings.Join(parts, " and ")
}

// SoFar is how far somebody is, beside the goal.
func (t Terms) SoFar(customers int, sales int64) string {
	var parts []string
	if t.Customers > 0 {
		parts = append(parts, fmt.Sprintf("%d of %s", customers, Plural(t.Customers, "customer", "customers")))
	}
	if t.Sales > 0 {
		parts = append(parts, payment.FormatMoney(sales, t.Currency)+" of "+payment.FormatMoney(t.Sales, t.Currency))
	}
	return strings.Join(parts, ", ")
}

// Progress is how far somebody is with a reward.
type Progress struct {
	Customers int
	Sales     int64
	// ReachedAt is zero until it is reached; Given is nil until it is given.
	ReachedAt time.Time
	Given     *Given
}

// Says is somebody's state in words, and what they were given.
func (t Terms) Says(x Progress, now, stopped time.Time) (state, given string) {
	if x.Given != nil {
		given = "On " + x.Given.Day
		if x.Given.Note != "" {
			given += ": " + x.Given.Note
		}
		return RewardGiven, given
	}
	if !x.ReachedAt.IsZero() || t.Counting(now, stopped) && t.Met(x.Customers, x.Sales) { // it is written down within the hour
		return RewardReached, ""
	}
	if s := t.State(now, stopped); s == Over || s == Stopped {
		return RewardMissed, ""
	}
	return OnTheWay, ""
}

// Row is a reward on a screen. to says who can get it, sell is Goal's, and
// reached and given are how many did.
func (t Terms) Row(id, to, sell string, w Words, now, stopped time.Time, reached, given int) *RewardRow {
	s := t.State(now, stopped)
	r := &RewardRow{ID: id, Title: t.Title, Gives: t.Gives, Text: t.Text, Goal: t.Goal(sell), From: t.From, Until: t.Until, State: stateNames[s],
		To: to, running: s == Coming || s == Running, waiting: reached > given, toGive: reached - given, Reached: "Nobody yet"}
	if reached > 0 {
		r.Reached = Plural(reached, w.One, w.Many)
		if r.toGive > 0 {
			r.Reached += fmt.Sprintf(", %d to give", r.toGive)
		}
	}
	return r
}

// OfferedRewards configures the screen of who offers them.
type OfferedRewards struct {
	Slug, Plural, Group, Icon string
	Sort                      int
	Words                     Words
	// Paying and PayingHelp are the switch for counting only customers who
	// pay ("": it isn't asked). Sales and SalesHelp are the box of the amount
	// to reach.
	Paying, PayingHelp string
	Sales, SalesHelp   string
	// GiveNote is said before a reward is marked as given.
	GiveNote string
	Now      func() time.Time
	// Currencies can be chosen for an amount.
	Currencies func(ctx *filament.Context) []string
	Receivers  func(ctx *filament.Context) []forms.Option
	// List are the rewards, newest first; Find is one with how far everyone
	// is (RewardRow.Resellers).
	List func(ctx *filament.Context) ([]*RewardRow, error)
	Find func(ctx *filament.Context, id string) (*RewardRow, error)
	// Offer, Give and Stop answer with an error in plain words. Give to
	// nobody in particular is to everyone who reached it and didn't get it
	// yet.
	Offer func(ctx *filament.Context, t Terms, to []string) error
	Give  func(ctx *filament.Context, id string, to []string, g Given) error
	Stop  func(ctx *filament.Context, id string) error
	// CanChange decides who gives and stops them. nil: who sees the screen.
	CanChange func(ctx *filament.Context) bool
}

// readTerms reads a reward as typed.
func (c OfferedRewards) readTerms(ctx *filament.Context, data map[string]any) (Terms, error) {
	t := Terms{Title: str(data["title"]), Gives: str(data["gives"]), Text: str(data["text"]), Paying: truthy(data["paying"]),
		From: dayOf(data["from"]), Until: dayOf(data["until"])}
	bad := func(field, msg string) error { return &forms.ValidationError{Errors: map[string]string{field: msg}} }
	if v := str(data["target_customers"]); v != "" {
		n, err := strconv.Atoi(strings.TrimSuffix(v, ".0"))
		if err != nil || n < 0 {
			return t, bad("target_customers", "type a whole number")
		}
		t.Customers = n
	}
	v := strings.ReplaceAll(str(data["target_sales"]), ",", "")
	if v == "" {
		return t, nil
	}
	have := c.Currencies(ctx)
	if t.Currency = strings.ToUpper(str(data["target_currency"])); t.Currency == "" && len(have) > 0 {
		t.Currency = have[0]
	}
	if !slices.Contains(have, t.Currency) {
		return t, bad("target_currency", "choose one of "+strings.Join(have, ", "))
	}
	n, err := payment.ParseDecimal(v, t.Currency)
	if err != nil || n < 0 {
		return t, bad("target_sales", "type an amount")
	}
	t.Sales = n
	return t, nil
}

// Resource is the screen, with the number of rewards to give in the menu.
func (c OfferedRewards) Resource() *filament.BaseResource[*RewardRow] {
	w := c.Words
	res := fixed(filament.NewResource[*RewardRow](c.Slug).
		ModelName("Reward").PluralModelName(c.Plural).
		NavigationGroup(c.Group).NavigationIcon(orText(c.Icon, "heroicon-gift")).NavigationSort(c.Sort).
		RecordID(func(r *RewardRow) string { return r.ID }).
		NavigationBadge(func(ctx *filament.Context) string {
			n := 0
			list, _ := c.List(ctx)
			for _, r := range list {
				n += r.toGive
			}
			if n <= 0 {
				return ""
			}
			return strconv.Itoa(n)
		}))
	may := func(ctx context.Context, _ *RewardRow) bool {
		fc := filament.FromContext(ctx)
		return fc != nil && (c.CanChange == nil || c.CanChange(fc))
	}
	today := func(context.Context) any { return c.Now().UTC().Format(dayLayout) }
	res.Table(func(t *tables.Table[*RewardRow]) *tables.Table[*RewardRow] {
		return t.Columns(
			tables.TextColumn[*RewardRow]("title").Label("Title").Weight("bold"),
			tables.BadgeColumn[*RewardRow]("state").Label("Status").Colors(stateColors),
			tables.TextColumn[*RewardRow]("gives").Label("What they get"),
			tables.TextColumn[*RewardRow]("goal").Label("For"),
			tables.TextColumn[*RewardRow]("reached").Label("Reached by"),
			tables.TextColumn[*RewardRow]("until").Label("Last day"),
			tables.TextColumn[*RewardRow]("to_text").Label("Who can get it").Toggleable().ToggledHiddenByDefault(),
			tables.TextColumn[*RewardRow]("from").Label("First day").Toggleable().ToggledHiddenByDefault(),
		).Actions(tables.ViewAction[*RewardRow](),
			tables.Action[*RewardRow]("given").Label("I gave it").Icon("heroicon-check-circle").Color("success").
				Visible(func(r *RewardRow) bool { return r.waiting }).Authorize(may).
				ModalHeading("Who got it?").
				ModalDescription(c.GiveNote).
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(
						forms.CheckboxList("to").Label("Only these "+w.Many).HelperText("Choose none for everyone who reached it and didn't get it yet.").OptionsUsing(options(c.Receivers)),
						help(forms.DatePicker("day").Label("Day").DefaultUsing(today), "When you gave it."),
						help(forms.TextInput("note").Label("Note").MaxLength(500), "Such as a serial number or how you paid. The "+w.One+" sees it."),
					)
				}).
				Handle(func(ctx context.Context, r *RewardRow, data map[string]any) error {
					fc := filament.FromContext(ctx)
					if fc == nil {
						return filament.ErrForbidden
					}
					return refused(c.Give(fc, r.ID, stringList(data["to"]), Given{Day: dayOf(data["day"]), Note: str(data["note"])}), "to")
				}).SuccessMessage("Written down"),
			tables.Action[*RewardRow]("stop").Label("Stop it").Icon("heroicon-x-circle").Color("danger").
				Visible(func(r *RewardRow) bool { return r.running }).Authorize(may).
				RequiresConfirmation().ModalHeading("Stop this reward?").
				ModalDescription("Nobody else can reach it. Who reached it already still gets it from you.").
				Handle(func(ctx context.Context, r *RewardRow, _ map[string]any) error {
					fc := filament.FromContext(ctx)
					if fc == nil {
						return filament.ErrForbidden
					}
					return conflict(c.Stop(fc, r.ID))
				}).SuccessMessage("Stopped"))
	})
	res.Form(func(f *forms.Form) *forms.Form {
		goal := []forms.Component{help(forms.TextInput("target_customers").Label("New customers").Numeric(), "How many new customers they need.")}
		if c.Paying != "" {
			goal = append(goal, forms.Toggle("paying").Label(c.Paying).HelperText(c.PayingHelp))
		}
		goal = append(goal, help(forms.TextInput("target_sales").Label(c.Sales).Numeric(), c.SalesHelp),
			help(forms.Select("target_currency").Label("Currency").OptionsUsing(options(func(ctx *filament.Context) []forms.Option {
				var out []forms.Option
				for _, x := range c.Currencies(ctx) {
					out = append(out, forms.Option{Value: x, Label: x})
				}
				return out
			})), "Only needed with an amount."))
		return f.Schema(
			forms.Section("The reward").Description("They get an email, see it in their panel, and see how far they are. You give the reward yourself.").Columns(2).Schema(
				help(forms.TextInput("title").Label("Title").Required().Placeholder("New Year race"), "What you call it."),
				help(forms.TextInput("gives").Label("What they get").Required().Placeholder("A tablet"), "A gift, or an amount of money."),
				help(forms.DatePicker("from").Label("First day").DefaultUsing(today), "What they sell from this day on counts."),
				help(forms.DatePicker("until").Label("Last day").Required(), "What they sell up to and on this day counts."),
				help(forms.Textarea("text").Label("More about it").Rows(3), "Rules they should know. You can leave it empty."),
			),
			forms.Section("The goal").Description("Fill in one box or both. With both, they need both.").Columns(2).Schema(goal...),
			forms.Section("Who can get it").Schema(
				forms.CheckboxList("to").Label("Only these "+w.Many).HelperText("Choose none for all of them, also those who join later.").OptionsUsing(options(c.Receivers)),
			),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("Reward").Columns(3).Schema(
				infolists.TextEntry("title").Label("Title").Weight("bold"),
				badge("state", "Status", stateColors),
				infolists.TextEntry("gives").Label("What they get"),
				infolists.TextEntry("goal").Label("For"),
				infolists.TextEntry("from").Label("First day"),
				infolists.TextEntry("until").Label("Last day"),
				infolists.TextEntry("text").Label("More about it"),
			),
			infolists.Section("How far they are").Schema(
				infolists.RepeatableEntry("resellers").Columns(3).Schema(
					infolists.TextEntry("name").Label(w.Title()).Weight("bold"),
					badge("state", "Status", personColors),
					infolists.TextEntry("so_far").Label("So far"),
					infolists.TextEntry("given").Label("Given"),
				),
			),
		)
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		t, err := c.readTerms(ctx, data)
		if err != nil {
			return err
		}
		return refused(c.Offer(ctx, t, stringList(data["to"])), "title", [2]string{"what they get", "gives"}, [2]string{"goal", "target_customers"},
			[2]string{"currency", "target_currency"}, [2]string{"last day", "until"}, [2]string{"text under", "text"}, [2]string{w.Many, "to"})
	})
	listed(res, c.List, c.Find)
	return res
}

// MyRewards configures the screen of who can get them.
type MyRewards struct {
	Slug, Plural, Group, Icon string
	Sort                      int
	Sees                      func(ctx *filament.Context) bool
	// List are the signed-in user's, newest first, with how far they are
	// (RewardRow.As).
	List func(ctx *filament.Context) ([]*RewardRow, error)
}

// As is the row of somebody who is that far.
func (r *RewardRow) As(t Terms, x Progress, now, stopped time.Time) *RewardRow {
	r.SoFar = t.SoFar(x.Customers, x.Sales)
	r.Mine, r.Given = t.Says(x, now, stopped)
	return r
}

// Resource is the screen.
func (c MyRewards) Resource() *filament.BaseResource[*RewardRow] {
	res := fixed(filament.NewResource[*RewardRow](c.Slug).
		ModelName("Reward").PluralModelName(c.Plural).
		NavigationGroup(c.Group).NavigationIcon(orText(c.Icon, "heroicon-gift")).NavigationSort(c.Sort).
		RecordID(func(r *RewardRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false }))
	if c.Sees != nil {
		res.CanViewAny(c.Sees)
	}
	res.Table(func(t *tables.Table[*RewardRow]) *tables.Table[*RewardRow] {
		return t.Columns(
			tables.TextColumn[*RewardRow]("gives").Label("What you get").Weight("bold"),
			tables.BadgeColumn[*RewardRow]("mine").Label("Status").Colors(personColors),
			tables.TextColumn[*RewardRow]("goal").Label("For"),
			tables.TextColumn[*RewardRow]("so_far").Label("So far"),
			tables.TextColumn[*RewardRow]("from").Label("First day"),
			tables.TextColumn[*RewardRow]("until").Label("Last day"),
			tables.TextColumn[*RewardRow]("title").Label("Title"),
		).Actions(tables.ViewAction[*RewardRow]())
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(infolists.Section("Reward").Columns(3).Schema(
			infolists.TextEntry("title").Label("Title").Weight("bold"),
			badge("mine", "Status", personColors),
			infolists.TextEntry("gives").Label("What you get"),
			infolists.TextEntry("goal").Label("For"),
			infolists.TextEntry("so_far").Label("So far"),
			infolists.TextEntry("from").Label("First day"),
			infolists.TextEntry("until").Label("Last day"),
			infolists.TextEntry("text").Label("More about it"),
			infolists.TextEntry("given").Label("Given to you"),
		))
	})
	listed(res, c.List, nil)
	return res
}

// Bar is how far somebody is with a reward they can still reach, for a
// progress widget. false: it isn't running, or they reached it.
func (t Terms) Bar(x Progress, now, stopped time.Time) (widgets.ProgressItem, bool) {
	if t.State(now, stopped) != Running || !x.ReachedAt.IsZero() || t.Met(x.Customers, x.Sales) {
		return widgets.ProgressItem{}, false
	}
	// with two goals, the one that is further away
	n, goal := float64(x.Customers), float64(t.Customers)
	if v := float64(t.Sales); v > 0 && (goal == 0 || float64(x.Sales)/v < n/goal) {
		n, goal = float64(x.Sales), v
	}
	return widgets.ProgressItem{Label: t.Gives, Current: n, Max: goal, Percentage: min(100, n*100/goal), Color: "amber",
		Subtitle: t.SoFar(x.Customers, x.Sales) + ", until " + t.Until}, true
}

// RewardsWidget shows on the dashboard the rewards the user can still reach,
// five at most.
func RewardsWidget(key string, sees func(ctx *filament.Context) bool, items func(ctx *filament.Context) []widgets.ProgressItem) *widgets.ProgressWidget {
	first := func(ctx *filament.Context) []widgets.ProgressItem {
		list := items(ctx)
		return list[:min(len(list), 5)]
	}
	w := widgets.NewProgressWidget("Extra rewards you can reach").Items(first)
	w.Key(key).VisibleWhen(func(ctx *filament.Context) bool { return (sees == nil || sees(ctx)) && len(first(ctx)) > 0 })
	return w
}

func (r *RewardRow) id() string    { return r.ID }
func (r *RewardRow) words() string { return r.Title + " " + r.Gives + " " + r.Text }
