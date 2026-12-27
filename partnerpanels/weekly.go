package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/sales"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	papers "github.com/hmmdlthf/golaravel/pkg/sales"
)

const (
	// weeklyDays is how many days from Monday a summary may still go out,
	// such as after the app was down.
	weeklyDays = 3
	// rewardEnds is how many days before its last day a reward is in the
	// summary of who hasn't reached it.
	rewardEnds = 14
	// weeklyNames is how many names a line has at most.
	weeklyNames = 5
)

// WeeklyOptions configure RunWeekly.
type WeeklyOptions struct {
	// Leads and Sales add what is in AgentOptions.Leads and Sales. Optional.
	Leads *talks.Leads
	Sales *papers.Sales
	// Location is where a week starts (nil: UTC), and Hour the hour of
	// Monday from which the summary goes out.
	Location *time.Location
	Hour     int
}

// Week is a partner's summary: what changed in the week that ended, and what
// there is to do now. It is for the partner itself, as it has its earnings.
type Week struct {
	Partner *partners.Partner
	// From and Until are the first day of the week that ended, and of this one.
	From, Until time.Time
	Changed, Do []WeekLine
}

// WeekLine is a line of a summary, and the screen to see more on.
type WeekLine struct{ Text, Slug string }

// RunWeekly gives send the summary of every partner once a week, from Monday
// at o.Hour. Partners who switched it off get none, nor those with nothing to
// tell. Call it every few minutes, such as with RunDue.
func RunWeekly(ctx context.Context, m *partners.Manager, o WeeklyOptions, send func(w *Week)) error {
	until := weekStart(m.Now(), o.Location)
	if now := m.Now(); now.Before(until.Add(time.Duration(o.Hour)*time.Hour)) || !now.Before(until.AddDate(0, 0, weeklyDays)) {
		return nil
	}
	set, err := m.Settings(ctx)
	if err != nil || set.Reminders.Off {
		return err
	}
	monday := until.Format(time.DateOnly)
	var failed error
	err = eachPartner(ctx, m, func(p *partners.Partner) {
		if p.NoWeekly || p.WeeklyAt >= monday || p.ApprovedAt.IsZero() {
			return
		}
		w, err := WeekOf(ctx, m, o, p)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("partner %s: %w", p.ID, err)) // the others still get theirs
			return
		}
		first, err := m.TakeWeek(ctx, p.ID, monday)
		failed = errors.Join(failed, err)
		if first && len(w.Changed)+len(w.Do) > 0 {
			send(w)
		}
	})
	return errors.Join(err, failed)
}

// weekStart is the Monday before t, at midnight.
func weekStart(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, loc)
}

// WeekOf is the partner's summary of last week.
func WeekOf(ctx context.Context, m *partners.Manager, o WeeklyOptions, p *partners.Partner) (*Week, error) {
	w := &Week{Partner: p, Until: weekStart(m.Now(), o.Location)}
	w.From = w.Until.AddDate(0, 0, -7)
	for _, add := range []func(context.Context, *partners.Manager, WeeklyOptions) error{w.customers, w.earned, w.resellers, w.leads, w.sales} {
		if err := add(ctx, m, o); err != nil {
			return nil, err
		}
	}
	return w, nil
}

func (w *Week) in(t time.Time) bool { return !t.Before(w.From) && t.Before(w.Until) }

func (w *Week) changed(slug, text string) { w.Changed = append(w.Changed, WeekLine{text, slug}) }
func (w *Week) do(slug, text string)      { w.Do = append(w.Do, WeekLine{text, slug}) }

// named adds the names, but not too many.
func named(text string, names []string) string {
	if len(names) == 0 {
		return text
	}
	more := ""
	if n := len(names) - weeklyNames; n > 0 {
		names, more = names[:weeklyNames], fmt.Sprintf(" and %d more", n)
	}
	return text + ": " + strings.Join(names, ", ") + more
}

// customers are who came, who left, and who needs a call. A distributor hears
// only how many each of its resellers has.
func (w *Week) customers(ctx context.Context, m *partners.Manager, _ WeeklyOptions) error {
	p := w.Partner
	health, err := m.CustomerHealth(ctx, p.ID)
	if err != nil {
		return err
	}
	names := map[string]string{}
	var ended, call []string
	for _, h := range health {
		names[h.ID] = h.Name
		if h.State == partners.HealthEnded && w.in(h.EndsAt) {
			ended = append(ended, h.Name)
		}
		if h.Attention {
			call = append(call, h.Name)
		}
	}
	whose := ""
	if p.Kind == partners.Distributor {
		whose, ended, call = " of your resellers", make([]string, len(ended)), make([]string, len(call))
	}
	list := func(names []string) []string {
		if whose != "" {
			return nil
		}
		return names
	}

	if p.Kind != partners.Distributor {
		attrs, _, err := m.Attributions(ctx, partners.AttributionQuery{PartnerID: p.ID})
		if err != nil {
			return err
		}
		var came []string
		left := 0
		for _, a := range attrs {
			if name := names[a.ID]; w.in(a.StartedAt) && a.Live() && name != "" {
				came = append(came, name)
			}
			if !a.Live() && w.in(a.EndedAt) {
				left++
			}
		}
		if len(came) > 0 {
			w.changed(CustomerOnboardingSlug, named(plural(len(came), "new customer", "new customers"), came))
		}
		if left > 0 {
			w.changed("", plural(left, "customer is", "customers are")+" no longer yours")
		}
	}
	if n := len(ended); n > 0 {
		w.changed(HealthSlug, named(plural(n, "customer"+whose+" ended the plan", "customers"+whose+" ended their plan"), list(ended)))
	}
	if n := len(call); n > 0 {
		w.do(HealthSlug, named(plural(n, "customer"+whose+" may leave", "customers"+whose+" may leave"), list(call)))
	}

	slug, one, many := CustomerOnboardingSlug, "customer is stuck while starting", "customers are stuck while starting"
	if p.Kind == partners.Distributor {
		slug, one, many = ResellerOnboardingSlug, "reseller is stuck while starting", "resellers are stuck while starting"
	}
	journeys, err := m.Journeys(ctx, p.ID)
	if err != nil {
		return err
	}
	var stuck []string
	for _, j := range journeys {
		if j.Open() && j.Attention {
			stuck = append(stuck, j.Name)
		}
	}
	if len(stuck) > 0 {
		w.do(slug, named(plural(len(stuck), one, many), stuck))
	}
	return nil
}

// earned is what the week brought the partner from the platform.
func (w *Week) earned(ctx context.Context, m *partners.Manager, _ WeeklyOptions) error {
	list, _, err := m.Commissions(ctx, partners.CommissionQuery{PartnerID: w.Partner.ID})
	if err != nil {
		return err
	}
	sum := map[string]int64{}
	for _, c := range list {
		if w.in(c.CreatedAt) && !c.Test && c.Status != partners.Voided && c.Net() > 0 {
			sum[c.Currency] += c.Net()
		}
	}
	if len(sum) > 0 {
		w.changed("", "You earned "+moneyList(sum))
	}
	return nil
}

// resellers are how a distributor's do, and the rewards on both sides.
func (w *Week) resellers(ctx context.Context, m *partners.Manager, _ WeeklyOptions) error {
	p, now := w.Partner, m.Now()
	if p.Kind == partners.Reseller {
		list, far, err := m.RewardsFor(ctx, p.ID)
		if err != nil {
			return err
		}
		for i, r := range list {
			ends, err := time.Parse(time.DateOnly, r.Until)
			if err != nil || r.State(now) != partners.RewardRunning || !far[i].ReachedAt.IsZero() || ends.After(now.AddDate(0, 0, rewardEnds)) {
				continue
			}
			w.do(MyRewardsSlug, fmt.Sprintf("The reward “%s” ends on %s. You have %s", r.Title, ends.Format("2 January"), rewardSoFar(r, far[i])))
		}
		return nil
	}
	if p.Kind != partners.Distributor {
		return nil
	}
	list, err := m.ResellerResults(ctx, p.ID, time.Time{})
	if err != nil {
		return err
	}
	var came, joined, quiet []string
	total := 0
	for _, r := range list {
		if w.in(r.Reseller.ApprovedAt) {
			joined = append(joined, r.Reseller.Name)
		}
		if r.Quiet {
			quiet = append(quiet, r.Reseller.Name)
		}
		attrs, _, err := m.Attributions(ctx, partners.AttributionQuery{PartnerID: r.Reseller.ID})
		if err != nil {
			return err
		}
		n := 0
		for _, a := range attrs {
			if w.in(a.StartedAt) {
				n++
			}
		}
		if total += n; n > 0 {
			came = append(came, fmt.Sprintf("%s (%d)", r.Reseller.Name, n))
		}
	}
	if len(joined) > 0 {
		w.changed("", named(plural(len(joined), "new reseller", "new resellers"), joined))
	}
	if total > 0 {
		w.changed(ResellerResultsSlug, named(plural(total, "new customer of your resellers", "new customers of your resellers"), came))
	}
	if len(quiet) > 0 {
		w.do(ResellerResultsSlug, named(fmt.Sprintf("%s no new customer for %d days", plural(len(quiet), "reseller has", "resellers have"), partners.QuietDays), quiet))
	}
	rewards, err := m.Rewards(ctx, p.ID)
	if err != nil {
		return err
	}
	give := 0
	for _, r := range rewards {
		for id := range r.Reached {
			if _, given := r.Given[id]; !given {
				give++
			}
		}
	}
	if give > 0 {
		w.do(ResellerRewardsSlug, "You have "+plural(give, "reward", "rewards")+" to give")
	}
	return nil
}

// leads are the ones who came and were won, and who to get back to this week.
func (w *Week) leads(ctx context.Context, _ *partners.Manager, o WeeklyOptions) error {
	if o.Leads == nil {
		return nil
	}
	list, err := o.Leads.List(ctx, w.Partner.TenantID)
	if err != nil {
		return err
	}
	last := w.Until.AddDate(0, 0, 6).Format(time.DateOnly)
	type kind struct{ slug, one, many string }
	for _, k := range []kind{{LeadsSlug, "lead", "leads"}, {ResellerLeadsSlug, "future reseller", "future resellers"}} {
		var due []string
		fresh, won, lost := 0, 0, 0
		for _, l := range list {
			if (l.Kind == LeadKindReseller) != (k.slug == ResellerLeadsSlug) {
				continue
			}
			if w.in(l.CreatedAt) {
				fresh++
			}
			if !l.Open() && w.in(l.ClosedAt) {
				if l.Stage == talks.StageWon {
					won++
				} else {
					lost++
				}
			}
			if l.Open() && l.PassedTo == "" && (o.Leads.Due(l) != "" || l.NextAt != "" && l.NextAt <= last) {
				due = append(due, l.Name)
			}
		}
		var parts []string
		for _, x := range []struct {
			n    int
			text string
		}{{fresh, "new"}, {won, "won"}, {lost, "lost"}} {
			if x.n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", x.n, x.text))
			}
		}
		if len(parts) > 0 {
			w.changed(k.slug, strings.ToUpper(k.many[:1])+k.many[1:]+": "+strings.Join(parts, ", "))
		}
		if len(due) > 0 {
			w.do(k.slug, named(plural(len(due), k.one, k.many)+" to get back to this week", due))
		}
	}
	return nil
}

// sales is what the partner's own customers paid, and what they owe too long.
func (w *Week) sales(ctx context.Context, _ *partners.Manager, o WeeklyOptions) error {
	if o.Sales == nil {
		return nil
	}
	list, err := o.Sales.Invoices(ctx, w.Partner.TenantID)
	if err != nil {
		return err
	}
	paid, owed := map[string]int64{}, map[string]int64{}
	var late []string
	for _, inv := range list {
		if inv.Kind == invoice.KindCreditNote {
			continue
		}
		for _, x := range inv.Payments {
			if w.in(x.At) {
				paid[inv.Currency] += x.Amount
			}
		}
		if o.Sales.Overdue(inv) {
			owed[inv.Currency] += inv.AmountDue
			if !slices.Contains(late, inv.Customer.Name) {
				late = append(late, inv.Customer.Name)
			}
		}
	}
	if len(paid) > 0 {
		w.changed(sales.SlugInvoices, "Paid on your own invoices: "+moneyList(paid))
	}
	if len(owed) > 0 {
		w.do(sales.SlugInvoices, named("Invoices not paid in time, "+moneyList(owed), late))
	}
	return nil
}
