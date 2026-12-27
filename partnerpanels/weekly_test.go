package partnerpanels_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	papers "github.com/hmmdlthf/golaravel/pkg/sales"
)

func at(day int, hour int) time.Time {
	return time.Date(2027, 3, day, hour, 0, 0, 0, time.UTC) // 1 March 2027 is a Monday
}

func (a *teamApp) clock(t time.Time) { *a.later = time.Until(t) }

// week runs the summaries and returns them as text, by partner.
func (a *teamApp) week(o partnerpanels.WeeklyOptions) map[string]string {
	a.t.Helper()
	out := map[string]string{}
	if err := partnerpanels.RunWeekly(context.Background(), a.m, o, func(w *partnerpanels.Week) {
		var b strings.Builder
		for _, l := range w.Changed {
			fmt.Fprintf(&b, "%s [%s]\n", l.Text, l.Slug)
		}
		b.WriteString("--\n")
		for _, l := range w.Do {
			fmt.Fprintf(&b, "%s [%s]\n", l.Text, l.Slug)
		}
		out[w.Partner.Name] += b.String()
	}); err != nil {
		a.t.Fatal(err)
	}
	return out
}

func TestWeekly(t *testing.T) {
	ctx := context.Background()
	a := newTeamApp(t, partners.Distributor)
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a.clock(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	a.live(a.p.ID, "org", "")
	ann, ben := a.joins(partners.Reseller, "Ann", a.p.ID), a.joins(partners.Reseller, "Ben", a.p.ID)
	engine := a.salesConfig().Sales
	o := partnerpanels.WeeklyOptions{Leads: a.leads, Sales: engine, Location: time.FixedZone("", 5*3600+1800), Hour: 7}

	a.clock(at(3, 9)) // the week that is told about
	_, err := a.m.AttributeManual(ctx, "Kade", ann.ID, "staff")
	ok(err)
	_, err = a.leads.Add(ctx, "org-Ann", talks.Lead{Name: "Lanka Hardware", NextAt: "2027-03-12"}, "")
	ok(err)
	won, err := a.leads.Add(ctx, "org-Ann", talks.Lead{Name: "Green Pharmacy"}, "")
	ok(err)
	_, err = a.leads.Update(ctx, "org-Ann", won.ID, "", func(l *talks.Lead) error { l.Stage = talks.StageWon; return nil })
	ok(err)
	_, err = a.leads.Add(ctx, "org-Ann", talks.Lead{Name: "Later", NextAt: "2027-04-20"}, "")
	ok(err)
	_, err = a.m.OfferReward(ctx, a.p.ID, partners.Reward{Title: "March race", Gives: "A tablet", Customers: 2, Until: "2027-03-15"}, "")
	ok(err)
	_, err = a.m.OfferReward(ctx, a.p.ID, partners.Reward{Title: "First one", Gives: "A cap", Customers: 1, Until: "2027-03-05"}, "")
	ok(err)
	_, err = a.m.CountRewards(ctx)
	ok(err)
	paper := papers.Paper{Customer: papers.Customer{Name: "Kade"}, Lines: []papers.Line{{Name: "Setup", Quantity: 1, Price: 500000}}, Days: new(7)}
	for _, pays := range []int64{200000, 0} {
		inv, err := engine.SaveInvoice(ctx, "org-Ann", "", paper)
		ok(err)
		_, err = engine.Issue(ctx, "org-Ann", inv.ID)
		ok(err)
		if pays > 0 {
			_, err = engine.Pay(ctx, "org-Ann", inv.ID, papers.Payment{Amount: pays})
			ok(err)
		}
	}

	a.clock(at(8, 1)) // 6:30 in the morning there
	if got := a.week(o); len(got) != 0 {
		t.Fatal("too early", got)
	}
	a.clock(at(8, 2))
	got := a.week(o)
	for name, want := range map[string]string{
		"Ann": "1 new customer: Customer K*** [customer-onboarding]\nLeads: 3 new, 1 won [leads]\nPaid on your own invoices: LKR 2,000.00 [sales-invoices]\n--\n" +
			"The reward “March race” ends on 15 March. You have 1 of 2 customers [my-rewards]\n1 lead to get back to this week: Lanka Hardware [leads]\n",
		"Ben": "--\nThe reward “March race” ends on 15 March. You have 0 of 2 customers [my-rewards]\n",
		"Rita": "1 new customer of your resellers: Ann (1) [reseller-results]\n--\n" +
			"1 reseller is stuck while starting: Ben [reseller-onboarding]\nYou have 1 reward to give [reseller-rewards]\n",
	} {
		if got[name] != want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got[name], want)
		}
	}
	if got := a.week(o); len(got) != 0 {
		t.Fatal("sent twice", got)
	}

	// the next week, without who switched it off
	a.clock(at(15, 3))
	a.want(200, "1", "PUT", "resources/partner-program/"+a.p.ID, map[string]any{"country": "GB", "address": "1 High St", "weekly": false})
	_, err = a.m.UpdatePartner(ctx, ben.ID, "", func(p *partners.Partner) error { p.Status = partners.Suspended; return nil })
	ok(err)
	got = a.week(o)
	if got["Rita"] != "" || !strings.Contains(got["Ann"], "Invoices not paid in time, LKR 8,000.00: Kade [sales-invoices]") {
		t.Fatal(got)
	}
	a.clock(at(25, 3)) // a Thursday: too late for a summary
	if got := a.week(o); len(got) != 0 {
		t.Fatal(got)
	}
}
