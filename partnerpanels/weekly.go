package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/sales"
	"github.com/hmmdlthf/golaravel/pkg/invoice"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	papers "github.com/hmmdlthf/golaravel/pkg/sales"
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
	bulletin.Week
}

// WeekLine is a line of a summary, and the screen to see more on.
type WeekLine = bulletin.WeekLine

// RunWeekly gives send the summary of every partner once a week, from Monday
// at o.Hour. Partners who switched it off get none, nor those with nothing to
// tell. Call it every few minutes, such as with RunDue.
func RunWeekly(ctx context.Context, m *partners.Manager, o WeeklyOptions, send func(w *Week)) error {
	week := bulletin.WeekEnded(m.Now(), o.Location)
	if !week.Goes(m.Now(), o.Hour) {
		return nil
	}
	set, err := m.Settings(ctx)
	if err != nil || set.Reminders.Off {
		return err
	}
	monday := week.Monday()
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
		if first && !w.Empty() {
			send(w)
		}
	})
	return errors.Join(err, failed)
}

// WeekOf is the partner's summary of last week.
func WeekOf(ctx context.Context, m *partners.Manager, o WeeklyOptions, p *partners.Partner) (*Week, error) {
	w := &Week{Partner: p, Week: bulletin.WeekEnded(m.Now(), o.Location)}
	for _, add := range []func(context.Context, *partners.Manager, WeeklyOptions) error{w.customers, w.earned, w.resellers, w.leads, w.sales} {
		if err := add(ctx, m, o); err != nil {
			return nil, err
		}
	}
	return w, nil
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
		if h.State == partners.HealthEnded && w.In(h.EndsAt) {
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
			if name := names[a.ID]; w.In(a.StartedAt) && a.Live() && name != "" {
				came = append(came, name)
			}
			if !a.Live() && w.In(a.EndedAt) {
				left++
			}
		}
		if len(came) > 0 {
			w.News(CustomerOnboardingSlug, bulletin.Named(plural(len(came), "new customer", "new customers"), came))
		}
		if left > 0 {
			w.News("", plural(left, "customer is", "customers are")+" no longer yours")
		}
	}
	if n := len(ended); n > 0 {
		w.News(HealthSlug, bulletin.Named(plural(n, "customer"+whose+" ended the plan", "customers"+whose+" ended their plan"), list(ended)))
	}
	if n := len(call); n > 0 {
		w.Todo(HealthSlug, bulletin.Named(plural(n, "customer"+whose+" may leave", "customers"+whose+" may leave"), list(call)))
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
		w.Todo(slug, bulletin.Named(plural(len(stuck), one, many), stuck))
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
		if w.In(c.CreatedAt) && !c.Test && c.Status != partners.Voided && c.Net() > 0 {
			sum[c.Currency] += c.Net()
		}
	}
	w.Earned(sum, moneyList)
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
			w.Reward(MyRewardsSlug, r.Terms(), progressOf(far[i]), now, r.StoppedAt)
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
		if w.In(r.Reseller.ApprovedAt) {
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
			if w.In(a.StartedAt) {
				n++
			}
		}
		if total += n; n > 0 {
			came = append(came, fmt.Sprintf("%s (%d)", r.Reseller.Name, n))
		}
	}
	if len(joined) > 0 {
		w.News("", bulletin.Named(plural(len(joined), "new reseller", "new resellers"), joined))
	}
	if total > 0 {
		w.News(ResellerResultsSlug, bulletin.Named(plural(total, "new customer of your resellers", "new customers of your resellers"), came))
	}
	if len(quiet) > 0 {
		w.Todo(ResellerResultsSlug, bulletin.Named(fmt.Sprintf("%s no new customer for %d days", plural(len(quiet), "reseller has", "resellers have"), partners.QuietDays), quiet))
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
		w.Todo(ResellerRewardsSlug, "You have "+plural(give, "reward", "rewards")+" to give")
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
	of := func(resellers bool) []*talks.Lead {
		return slices.DeleteFunc(slices.Clone(list), func(l *talks.Lead) bool { return (l.Kind == LeadKindReseller) != resellers })
	}
	w.Leads(o.Leads, of(false), LeadsSlug, "lead", "leads")
	w.Leads(o.Leads, of(true), ResellerLeadsSlug, "future reseller", "future resellers")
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
			if w.In(x.At) {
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
		w.News(sales.SlugInvoices, "Paid on your own invoices: "+moneyList(paid))
	}
	if len(owed) > 0 {
		w.Todo(sales.SlugInvoices, bulletin.Named("Invoices not paid in time, "+moneyList(owed), late))
	}
	return nil
}
