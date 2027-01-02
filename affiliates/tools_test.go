package affiliates_test

import (
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/hmmdlthf/golaravel/pkg/privacy"
)

func TestNews(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		var sent []affiliates.Event
		e.ev.Listen(affiliates.EventNewsSent, func(p any) error { sent = append(sent, p.(affiliates.Event)); return nil })
		_, err := e.m.SendNews(tenant("empty"), affiliates.News{Title: "Hi", Text: "Hello"}, "boss")
		is(t, err, affiliates.ErrInvalid) // nobody to send it to

		s := e.shop(t, "shop", nil)
		bob := e.affiliate(t, s.ctx, "bob@shop.test", "Bob")
		other := e.shop(t, "other", nil)
		_, err = e.m.SendNews(s.ctx, affiliates.News{Title: "Hi", Link: "http://x.test"}, "boss")
		is(t, err, affiliates.ErrInvalid)
		n := must(e.m.SendNews(s.ctx, affiliates.News{Title: "New menu", Text: "From Monday"}, "boss"))
		only := must(e.m.SendNews(s.ctx, affiliates.News{Title: "For Bob", Text: "Well done", To: []string{bob.ID, other.aff.ID}}, "boss"))
		eq(t, "got the first", len(sent[0].Affiliates), 2)
		eq(t, "got the second", len(sent[1].Affiliates), 1)
		eq(t, "ann has", len(must(e.m.NewsFor(s.ctx, s.aff.ID))), 1)
		eq(t, "bob has", len(must(e.m.NewsFor(s.ctx, bob.ID))), 2)
		eq(t, "the other shop has", len(must(e.m.NewsFor(other.ctx, other.aff.ID))), 0)

		_, err = e.m.OpenNews(s.ctx, s.aff.ID, only.ID)
		is(t, err, affiliates.ErrNotFound) // it isn't for Ann
		must(e.m.OpenNews(s.ctx, s.aff.ID, n.ID))
		e.clock.days(1)
		got := must(e.m.OpenNews(s.ctx, s.aff.ID, n.ID))
		eq(t, "first opened", got.Opened[s.aff.ID].Equal(e.clock.now().AddDate(0, 0, -1)), true)
		is(t, e.m.RemoveNews(other.ctx, n.ID), affiliates.ErrNotFound)
		ok(t, e.m.RemoveNews(s.ctx, n.ID))
		eq(t, "ann has after", len(must(e.m.NewsFor(s.ctx, s.aff.ID))), 0)
	})
}

func TestRewards(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		reached, given := 0, 0
		e.ev.Listen(affiliates.EventRewardReached, func(any) error { reached++; return nil })
		e.ev.Listen(affiliates.EventRewardGiven, func(any) error { given++; return nil })
		s := e.shop(t, "shop", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		// one before the reward starts doesn't count
		must(e.m.RecordSale(s.ctx, sale("s0", "c0", "ANN", line("a", 90000))))
		e.clock.days(1)
		day := func(n int) string { return e.clock.now().AddDate(0, 0, n).Format(time.DateOnly) }
		_, err := e.m.OfferReward(s.ctx, affiliates.Reward{Title: "Race", Gives: "A phone", Until: day(10)}, "boss")
		is(t, err, affiliates.ErrInvalid) // no goal
		r := must(e.m.OfferReward(s.ctx, affiliates.Reward{Title: "Race", Gives: "A phone", Customers: 2, Paying: true, Sales: 30000, Currency: "USD", Until: day(10)}, "boss"))
		must(e.m.RecordSale(s.ctx, sale("s1", "c1", "ANN", line("a", 20000))))
		must(e.m.Attribute(s.ctx, "c2", "ANN")) // came, but bought nothing yet
		all := privacy.WithBypassTenancy(t.Context())
		eq(t, "reached", must(e.m.CountRewards(all)), 0)
		_, far, err := e.m.RewardsFor(s.ctx, s.aff.ID)
		ok(t, err)
		eq(t, "customers", far[0].Customers, 1)
		eq(t, "sales", far[0].Sales, 20000)
		is(t, e.m.GiveReward(s.ctx, r.ID, s.aff.ID, bulletin.Given{}), affiliates.ErrInvalid)
		must(e.m.RecordSale(s.ctx, sale("s2", "c2", "ANN", line("a", 15000))))
		must(e.m.RecordRefund(s.ctx, affiliates.Refund{Ref: "r1", SaleRef: "s1", Lines: []affiliates.RefundLine{{LineRef: "a", Net: 10000}}}))
		eq(t, "reached with a return", must(e.m.CountRewards(all)), 0)
		must(e.m.RecordSale(s.ctx, sale("s3", "c2", "ANN", line("a", 5000))))
		eq(t, "reached now", must(e.m.CountRewards(all)), 1)
		eq(t, "once", must(e.m.CountRewards(all)), 0)
		ok(t, e.m.GiveReward(s.ctx, r.ID, s.aff.ID, bulletin.Given{Note: "serial 7"}))
		is(t, e.m.GiveReward(s.ctx, r.ID, s.aff.ID, bulletin.Given{}), affiliates.ErrInvalid)
		ok(t, e.m.StopReward(s.ctx, r.ID))
		is(t, e.m.StopReward(s.ctx, r.ID), affiliates.ErrInvalid)
		list, _, err := e.m.RewardsFor(s.ctx, s.aff.ID)
		ok(t, err)
		eq(t, "still there for who reached it", len(list), 1)
		eq(t, "events", [2]int{reached, given}, [2]int{1, 1})
		_, err = e.m.Reward(tenant("other"), r.ID)
		is(t, err, affiliates.ErrNotFound)
	})
}

func TestResults(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "shop", nil)
		e.affiliate(t, s.ctx, "bob@shop.test", "Bob")
		e.code(t, s.ctx, s.aff, "ANN")
		must(e.m.RecordSale(s.ctx, sale("s1", "c1", "ANN", line("a", 20000))))
		e.clock.days(40)
		eq(t, "best first", must(e.m.Results(s.ctx, nil))[0].Quiet, true) // nobody sold for 40 days
		must(e.m.RecordSale(s.ctx, sale("s2", "c1", "ANN", line("a", 10000))))
		must(e.m.RecordSale(s.ctx, sale("s3", "c3", "ANN", line("a", 5000))))
		res := must(e.m.Results(s.ctx, nil))
		ann, bob := res[0], res[1]
		eq(t, "first", ann.Affiliate.ID, s.aff.ID)
		eq(t, "this month", ann.Month().Sales["USD"], 15000)
		eq(t, "orders", ann.Month().Orders, 2)
		eq(t, "earned", ann.Month().Earned["USD"], 1500)
		eq(t, "new", ann.Month().New, 1)
		eq(t, "the month before", ann.Months[4].Sales["USD"], 20000)
		eq(t, "customers", ann.Customers, 2)
		eq(t, "ann quiet", ann.Quiet, false)
		eq(t, "bob quiet", bob.Quiet, true)
		eq(t, "bob never sold", bob.LastSaleAt.IsZero(), true)
		e.clock.days(300)
		eq(t, "last sale, long ago", must(e.m.Results(s.ctx, nil))[0].LastSaleAt.IsZero(), false)
	})
}

func TestToolSettings(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		linked := 0
		e.ev.Listen(affiliates.EventCustomerLinked, func(p any) error {
			if ev := p.(affiliates.Event); ev.Affiliate != nil && ev.Customer.CustomerRef == "c1" {
				linked++
			}
			return nil
		})
		s := e.shop(t, "shop", nil)
		e.code(t, s.ctx, s.aff, "ANN")
		must(e.m.Attribute(s.ctx, "c1", "ANN"))
		must(e.m.Attribute(s.ctx, "c1", "ANN"))
		eq(t, "linked once", linked, 1)

		x := must(e.m.Tools(s.ctx))
		eq(t, "usual", x.Leads && x.Page && x.Plan && x.Training && x.Weekly && !x.Messages, true)
		x.Messages = true
		ok(t, e.m.SaveTools(s.ctx, x))
		eq(t, "messages on", must(e.m.Tools(s.ctx)).Messages, true)
		x.Leads = false
		ok(t, e.m.SaveTools(s.ctx, x))
		x = must(e.m.Tools(s.ctx))
		eq(t, "page and messages need leads", x.Page || x.Messages, false)
		eq(t, "another shop", must(e.m.Tools(tenant("other"))).Leads, true)

		eq(t, "first week", must(e.m.TakeWeek(s.ctx, s.aff.ID, "2026-01-12")), true)
		eq(t, "again", must(e.m.TakeWeek(s.ctx, s.aff.ID, "2026-01-12")), false)
		eq(t, "page off", must(e.m.SetPage(s.ctx, s.aff.ID, false)).NoPage, true)

		_, err := e.m.SaveLesson(s.ctx, affiliates.Lesson{Title: "No text"})
		is(t, err, affiliates.ErrInvalid)
		l := must(e.m.SaveLesson(s.ctx, affiliates.Lesson{Title: "Our menu", Text: "Kottu first.", Sort: 2}))
		must(e.m.SaveLesson(s.ctx, affiliates.Lesson{Title: "Who we are", Text: "A bakery.", Sort: 1}))
		eq(t, "first", must(e.m.Lessons(s.ctx))[0].Title, "Who we are")
		is(t, e.m.DeleteLesson(tenant("other"), l.ID), affiliates.ErrNotFound)
		ok(t, e.m.DeleteLesson(s.ctx, l.ID))
		eq(t, "left", len(must(e.m.Lessons(s.ctx))), 1)
	})
}
