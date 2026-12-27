package partnerpanels

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Extra rewards a distributor promises its resellers for a goal
// (partners.Reward): its own screen, and what each reseller sees.

// Slugs of the reward screens: the distributor's, and its resellers'.
const (
	ResellerRewardsSlug = "reseller-rewards"
	MyRewardsSlug       = "my-rewards"
)

// RewardRow is one reward on either screen.
type RewardRow struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Gives string `json:"gives"`
	Text  string `json:"text"`
	Goal  string `json:"goal"`
	From  string `json:"from"`
	Until string `json:"until"`
	State string `json:"state"`
	// To, Reached and Resellers are for the distributor.
	To        string           `json:"to_text"`
	Reached   string           `json:"reached"`
	Resellers []RewardReseller `json:"resellers"`
	// SoFar, Mine and Given are the reseller's own.
	SoFar string `json:"so_far"`
	Mine  string `json:"mine"`
	Given string `json:"given"`

	stoppable, waiting bool
}

// RewardReseller is how far a reseller is, on the distributor's page.
type RewardReseller struct {
	Name  string `json:"name"`
	SoFar string `json:"so_far"`
	State string `json:"state"`
	Given string `json:"given"`
}

const (
	rewardOnWay   = "On the way"
	rewardReached = "Reached"
	rewardGiven   = "Given"
	rewardMissed  = "Not reached"
)

var (
	rewardStates = map[partners.RewardState]string{partners.RewardComing: "Not started", partners.RewardRunning: "Running",
		partners.RewardOver: "Over", partners.RewardStopped: "Stopped"}
	rewardStateColors = map[string]string{"Not started": "info", "Running": "success", "Over": "gray", "Stopped": "gray"}
	rewardColors      = map[string]string{rewardOnWay: "info", rewardReached: "warning", rewardGiven: "success", rewardMissed: "gray"}
)

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// RewardGoal says in words what a reseller has to reach, such as "10 new
// customers".
func RewardGoal(r *partners.Reward) string {
	var parts []string
	if r.Customers > 0 && r.Paying {
		parts = append(parts, plural(r.Customers, "new customer who pays", "new customers who pay"))
	} else if r.Customers > 0 {
		parts = append(parts, plural(r.Customers, "new customer", "new customers"))
	}
	if r.Sales > 0 {
		parts = append(parts, "buy for "+payment.FormatMoney(r.Sales, r.Currency))
	}
	return strings.Join(parts, " and ")
}

// rewardSoFar is how far a reseller is, beside the goal.
func rewardSoFar(r *partners.Reward, x *partners.RewardProgress) string {
	var parts []string
	if r.Customers > 0 {
		parts = append(parts, fmt.Sprintf("%d of %s", x.Customers, plural(r.Customers, "customer", "customers")))
	}
	if r.Sales > 0 {
		parts = append(parts, payment.FormatMoney(x.Sales, r.Currency)+" of "+payment.FormatMoney(r.Sales, r.Currency))
	}
	return strings.Join(parts, ", ")
}

func rewardMine(r *partners.Reward, x *partners.RewardProgress, now time.Time) (state, given string) {
	if x.Given != nil {
		given = "On " + x.Given.Day
		if x.Given.Note != "" {
			given += ": " + x.Given.Note
		}
		return rewardGiven, given
	}
	if !x.ReachedAt.IsZero() || r.Counting(now) && r.Met(x) { // it is written down within the hour
		return rewardReached, ""
	}
	if s := r.State(now); s == partners.RewardOver || s == partners.RewardStopped {
		return rewardMissed, ""
	}
	return rewardOnWay, ""
}

func rewardRow(r *partners.Reward, now time.Time) *RewardRow {
	s := r.State(now)
	out := &RewardRow{ID: r.ID, Title: r.Title, Gives: r.Gives, Text: r.Text, Goal: RewardGoal(r), From: r.From, Until: r.Until, State: rewardStates[s],
		To: "All resellers", stoppable: s == partners.RewardComing || s == partners.RewardRunning, waiting: len(r.Reached) > len(r.Given)}
	if len(r.To) > 0 {
		out.To = "Chosen resellers"
	}
	out.Reached = "Nobody yet"
	if n := len(r.Reached); n > 0 {
		out.Reached = plural(n, "reseller", "resellers")
		if w := n - len(r.Given); w > 0 {
			out.Reached += fmt.Sprintf(", %d to give", w)
		}
	}
	return out
}

func searchRewards(list []*RewardRow, search string) []*RewardRow {
	q := strings.ToLower(strings.TrimSpace(search))
	return slices.DeleteFunc(list, func(r *RewardRow) bool {
		return !strings.Contains(strings.ToLower(r.Title+" "+r.Gives+" "+r.Text), q)
	})
}

// readReward reads a reward as typed.
func readReward(ctx context.Context, m *partners.Manager, data map[string]any) (partners.Reward, error) {
	r := partners.Reward{Title: str(data["title"]), Gives: str(data["gives"]), Text: str(data["text"]), Paying: truthy(data["paying"]),
		From: dayOf(data["from"]), Until: dayOf(data["until"]), To: stringList(data["to"])}
	t, err := readTarget(ctx, m, str(data["target_customers"]), str(data["target_sales"]), str(data["target_currency"]))
	r.Customers, r.Sales, r.Currency = t.Customers, t.Sales, t.Currency
	return r, err
}

// dayOf is a chosen day without its time.
func dayOf(v any) string {
	d, _, _ := strings.Cut(str(v), "T")
	return d
}

// offeredRewards is the distributor's screen.
func offeredRewards(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*RewardRow] {
	me := func(ctx *filament.Context) (string, bool) {
		if ctx == nil {
			return "", false
		}
		p, err := o.PartnerOf(ctx)
		if err != nil || p.Kind != partners.Distributor {
			return "", false
		}
		return p.ID, true
	}
	resellers := func(ctx context.Context) []forms.Option {
		id, ok := me(filament.FromContext(ctx))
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
	}
	res := filament.NewResource[*RewardRow](ResellerRewardsSlug).
		ModelName("Reward").PluralModelName("Extra rewards").
		NavigationGroup(group).NavigationIcon("heroicon-gift").NavigationSort(4).
		RecordID(func(r *RewardRow) string { return r.ID }).
		CanEdit(func(*filament.Context, *RewardRow) bool { return false }).
		CanDelete(func(*filament.Context, *RewardRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false }).
		NavigationBadge(func(ctx *filament.Context) string {
			id, ok := me(ctx)
			if !ok {
				return ""
			}
			n := 0
			list, _ := m.Rewards(ctx.GoContext(), id)
			for _, r := range list {
				n += len(r.Reached) - len(r.Given)
			}
			if n <= 0 {
				return ""
			}
			return strconv.Itoa(n)
		})
	res.Table(func(t *tables.Table[*RewardRow]) *tables.Table[*RewardRow] {
		return t.Columns(
			tables.TextColumn[*RewardRow]("title").Label("Title").Weight("bold"),
			tables.BadgeColumn[*RewardRow]("state").Label("Status").Colors(rewardStateColors),
			tables.TextColumn[*RewardRow]("gives").Label("What they get"),
			tables.TextColumn[*RewardRow]("goal").Label("For"),
			tables.TextColumn[*RewardRow]("reached").Label("Reached by"),
			tables.TextColumn[*RewardRow]("until").Label("Last day"),
			tables.TextColumn[*RewardRow]("to_text").Label("Who can get it").Toggleable().ToggledHiddenByDefault(),
			tables.TextColumn[*RewardRow]("from").Label("First day").Toggleable().ToggledHiddenByDefault(),
		).Actions(tables.ViewAction[*RewardRow](),
			tables.Action[*RewardRow]("given").Label("I gave it").Icon("heroicon-check-circle").Color("success").
				Visible(func(r *RewardRow) bool { return r.waiting }).
				ModalHeading("Who got it?").
				ModalDescription("The reseller gets an email and sees it in its panel. This writes nothing in your accounts.").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(
						forms.CheckboxList("to").Label("Only these resellers").HelperText("Choose none for everyone who reached it and didn't get it yet.").OptionsUsing(resellers),
						help(forms.DatePicker("day").Label("Day").DefaultUsing(func(context.Context) any { return m.Now().UTC().Format(timeLayout) }), "When you gave it."),
						help(forms.TextInput("note").Label("Note").MaxLength(500), "Such as a serial number or how you paid. The reseller sees it."),
					)
				}).
				Handle(func(ctx context.Context, r *RewardRow, data map[string]any) error {
					id, ok := me(filament.FromContext(ctx))
					if !ok {
						return errNoPartner
					}
					to := stringList(data["to"])
					if len(to) == 0 {
						x, err := m.Reward(ctx, id, r.ID)
						if err != nil {
							return pErr(err)
						}
						for who := range x.Reached {
							if _, done := x.Given[who]; !done {
								to = append(to, who)
							}
						}
					}
					for _, who := range to {
						err := m.GiveReward(ctx, id, r.ID, who, partners.RewardGiven{Day: dayOf(data["day"]), Note: str(data["note"]), By: actor(ctx)})
						if err != nil {
							return pFieldErr("to", err)
						}
					}
					return nil
				}).SuccessMessage("Written down"),
			tables.Action[*RewardRow]("stop").Label("Stop it").Icon("heroicon-x-circle").Color("danger").
				Visible(func(r *RewardRow) bool { return r.stoppable }).
				RequiresConfirmation().ModalHeading("Stop this reward?").
				ModalDescription("Nobody else can reach it. Who reached it already still gets it from you.").
				Handle(func(ctx context.Context, r *RewardRow, _ map[string]any) error {
					id, ok := me(filament.FromContext(ctx))
					if !ok {
						return errNoPartner
					}
					return conflict(m.StopReward(ctx, id, r.ID))
				}).SuccessMessage("Stopped"))
	})
	res.Form(func(f *forms.Form) *forms.Form {
		text := forms.Textarea("text").Label("More about it").Rows(3)
		text.HelperText("Rules they should know. You can leave it empty.")
		return f.Schema(
			forms.Section("The reward").Description("They get an email, see it in their panel, and see how far they are. You give the reward yourself.").Columns(2).Schema(
				help(forms.TextInput("title").Label("Title").Required().Placeholder("New Year race"), "What you call it."),
				help(forms.TextInput("gives").Label("What they get").Required().Placeholder("A tablet"), "A gift, or an amount of money."),
				help(forms.DatePicker("from").Label("First day").DefaultUsing(func(context.Context) any { return m.Now().UTC().Format(timeLayout) }), "What they sell from this day on counts."),
				help(forms.DatePicker("until").Label("Last day").Required(), "What they sell up to and on this day counts."),
				text,
			),
			forms.Section("The goal").Description("Fill in one box or both. With both, they need both.").Columns(2).Schema(
				help(forms.TextInput("target_customers").Label("New customers").Numeric(), "How many new customers they need."),
				forms.Toggle("paying").Label("Only customers who pay").HelperText("A free trial doesn't count until they pay."),
				help(forms.TextInput("target_sales").Label("Buys from you").Numeric(), "What they need to buy from you, before tax."),
				help(forms.Select("target_currency").Label("Currency").OptionsUsing(func(ctx context.Context) []forms.Option {
					var out []forms.Option
					for _, c := range targetCurrencies(ctx, m) {
						out = append(out, forms.Option{Value: c, Label: c})
					}
					return out
				}), "Only needed with an amount."),
			),
			forms.Section("Who can get it").Schema(
				forms.CheckboxList("to").Label("Only these resellers").HelperText("Choose none for all of them, also those who join later.").OptionsUsing(resellers),
			),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("Reward").Columns(3).Schema(
				infolists.TextEntry("title").Label("Title").Weight("bold"),
				badge("state", "Status", rewardStateColors),
				infolists.TextEntry("gives").Label("What they get"),
				infolists.TextEntry("goal").Label("For"),
				infolists.TextEntry("from").Label("First day"),
				infolists.TextEntry("until").Label("Last day"),
				infolists.TextEntry("text").Label("More about it"),
			),
			infolists.Section("How far they are").Schema(
				infolists.RepeatableEntry("resellers").Columns(3).Schema(
					infolists.TextEntry("name").Label("Reseller").Weight("bold"),
					badge("state", "Status", rewardColors),
					infolists.TextEntry("so_far").Label("So far"),
					infolists.TextEntry("given").Label("Given"),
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
		r, err := readReward(c, m, data)
		if err != nil {
			return err
		}
		if _, err = m.OfferReward(c, id, r, actor(c)); err == nil {
			return nil
		}
		field := "title"
		for _, x := range [][2]string{{"what they get", "gives"}, {"goal", "target_customers"}, {"currency", "target_currency"}, {"last day", "until"}, {"text under", "text"}, {"resellers", "to"}} {
			if strings.Contains(err.Error(), x[0]) {
				field = x[1]
				break
			}
		}
		return pFieldErr(field, err)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*RewardRow, int, error) {
		id, ok := me(ctx)
		if !ok {
			return nil, 0, nil
		}
		list, err := m.Rewards(ctx.GoContext(), id)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*RewardRow, len(list))
		for i, r := range list {
			rows[i] = rewardRow(r, m.Now())
		}
		rows = searchRewards(rows, search)
		return pageOf(rows, page, perPage), len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*RewardRow, error) {
		mine, ok := me(ctx)
		if !ok {
			return nil, filament.ErrRecordNotFound
		}
		r, err := m.Reward(ctx.GoContext(), mine, id)
		if errors.Is(err, partners.ErrNotFound) {
			return nil, filament.ErrRecordNotFound
		}
		if err != nil {
			return nil, err
		}
		list, err := m.RewardProgress(ctx.GoContext(), r)
		if err != nil {
			return nil, err
		}
		row := rewardRow(r, m.Now())
		for _, x := range list {
			v := RewardReseller{Name: x.Reseller.Name, SoFar: rewardSoFar(r, x)}
			v.State, v.Given = rewardMine(r, x, m.Now())
			row.Resellers = append(row.Resellers, v)
		}
		return row, nil
	})
	return res
}

// myRewards is a reseller's screen. Resellers without a distributor don't
// have it.
func myRewards(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*RewardRow] {
	rows := func(ctx *filament.Context) ([]*RewardRow, error) {
		id := withDistributor(o, ctx)
		if id == "" {
			return nil, nil
		}
		list, far, err := m.RewardsFor(ctx.GoContext(), id)
		out := make([]*RewardRow, len(list))
		for i, r := range list {
			out[i] = rewardRow(r, m.Now())
			out[i].SoFar = rewardSoFar(r, far[i])
			out[i].Mine, out[i].Given = rewardMine(r, far[i], m.Now())
		}
		return out, err
	}
	res := readOnly(filament.NewResource[*RewardRow](MyRewardsSlug).
		ModelName("Reward").PluralModelName("Extra rewards").
		NavigationGroup(group).NavigationIcon("heroicon-gift").NavigationSort(5).
		RecordID(func(r *RewardRow) string { return r.ID }).
		CanViewAny(func(ctx *filament.Context) bool { return withDistributor(o, ctx) != "" }))
	res.Table(func(t *tables.Table[*RewardRow]) *tables.Table[*RewardRow] {
		return t.Columns(
			tables.TextColumn[*RewardRow]("gives").Label("What you get").Weight("bold"),
			tables.BadgeColumn[*RewardRow]("mine").Label("Status").Colors(rewardColors),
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
			badge("mine", "Status", rewardColors),
			infolists.TextEntry("gives").Label("What you get"),
			infolists.TextEntry("goal").Label("For"),
			infolists.TextEntry("so_far").Label("So far"),
			infolists.TextEntry("from").Label("First day"),
			infolists.TextEntry("until").Label("Last day"),
			infolists.TextEntry("text").Label("More about it"),
			infolists.TextEntry("given").Label("Given to you"),
		))
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*RewardRow, int, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, 0, err
		}
		list = searchRewards(list, search)
		return pageOf(list, page, perPage), len(list), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*RewardRow, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, filament.ErrRecordNotFound
	})
	return res
}

// rewardsWidget shows a reseller how far it is with the rewards it can still
// reach.
func rewardsWidget(m *partners.Manager, o AgentOptions) *widgets.ProgressWidget {
	items := func(ctx *filament.Context) []widgets.ProgressItem {
		id := withDistributor(o, ctx)
		if id == "" {
			return nil
		}
		list, far, err := m.RewardsFor(ctx.GoContext(), id)
		if err != nil {
			return nil
		}
		var out []widgets.ProgressItem
		for i, r := range list {
			x := far[i]
			if r.State(m.Now()) != partners.RewardRunning || !x.ReachedAt.IsZero() || r.Met(x) || len(out) == 5 {
				continue
			}
			// with two goals, the one that is further away
			now, goal := float64(x.Customers), float64(r.Customers)
			if v := float64(r.Sales); v > 0 && (goal == 0 || float64(x.Sales)/v < now/goal) {
				now, goal = float64(x.Sales), v
			}
			out = append(out, widgets.ProgressItem{Label: r.Gives, Current: now, Max: goal, Percentage: min(100, now*100/goal), Color: "amber",
				Subtitle: rewardSoFar(r, x) + ", until " + r.Until})
		}
		return out
	}
	w := widgets.NewProgressWidget("Extra rewards you can reach").Items(items)
	w.Key("my-rewards").VisibleWhen(o.sees(AreaEarnings, func(ctx *filament.Context) bool { return len(items(ctx)) > 0 }))
	return w
}

// withDistributor is the signed-in reseller's id when it has a distributor.
func withDistributor(o AgentOptions, ctx *filament.Context) string {
	if ctx == nil {
		return ""
	}
	p, err := o.PartnerOf(ctx)
	if err != nil || p.Kind != partners.Reseller || p.ParentID == "" {
		return ""
	}
	return p.ID
}

// conflict lets an action without a form say why it didn't run.
func conflict(err error) error {
	if err == nil {
		return nil
	}
	return filament.ActionConflict(sentence(pErr(err).Error()))
}

// sentence is a message starting with a capital and ending with a full stop.
func sentence(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	s = strings.ToUpper(string(r[:1])) + string(r[1:])
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}
