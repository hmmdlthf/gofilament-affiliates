package partnerpanels

import (
	"errors"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/widgets"
)

// Extra rewards a distributor promises its resellers for a goal
// (partners.Reward): its own screen, and what each reseller sees.

// Slugs of the reward screens: the distributor's, and its resellers'.
const (
	ResellerRewardsSlug = "reseller-rewards"
	MyRewardsSlug       = "my-rewards"
)

// RewardRow is one reward on either screen.
type RewardRow = bulletin.RewardRow

// RewardReseller is how far a reseller is, on the distributor's page.
type RewardReseller = bulletin.RewardPerson

const buys = "buy for"

func plural(n int, one, many string) string { return bulletin.Plural(n, one, many) }

// RewardGoal says in words what a reseller has to reach, such as "10 new
// customers".
func RewardGoal(r *partners.Reward) string { return r.Terms().Goal(buys) }

// rewardSoFar is how far a reseller is, beside the goal.
func rewardSoFar(r *partners.Reward, x *partners.RewardProgress) string {
	return r.Terms().SoFar(x.Customers, x.Sales)
}

func progressOf(x *partners.RewardProgress) bulletin.Progress {
	return bulletin.Progress{Customers: x.Customers, Sales: x.Sales, ReachedAt: x.ReachedAt, Given: x.Given}
}

func rewardRow(r *partners.Reward, now time.Time) *RewardRow {
	return r.Terms().Row(r.ID, resellerWords.To(len(r.To)), buys, resellerWords, now, r.StoppedAt, len(r.Reached), len(r.Given))
}

// offeredRewards is the distributor's screen.
func offeredRewards(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*RewardRow] {
	return bulletin.OfferedRewards{Slug: ResellerRewardsSlug, Plural: "Extra rewards", Group: group, Sort: 4, Words: resellerWords, Now: m.Now,
		Paying: "Only customers who pay", PayingHelp: "A free trial doesn't count until they pay.", Sales: "Buys from you", SalesHelp: "What they need to buy from you, before tax.",
		GiveNote:   "The reseller gets an email and sees it in its panel. This writes nothing in your accounts.",
		Currencies: func(ctx *filament.Context) []string { return targetCurrencies(ctx.GoContext(), m) },
		Receivers:  o.resellerOptions(m),
		List: func(ctx *filament.Context) ([]*RewardRow, error) {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return nil, nil
			}
			list, err := m.Rewards(ctx.GoContext(), id)
			rows := make([]*RewardRow, len(list))
			for i, r := range list {
				rows[i] = rewardRow(r, m.Now())
			}
			return rows, err
		},
		Find: func(ctx *filament.Context, rewardID string) (*RewardRow, error) {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return nil, filament.ErrRecordNotFound
			}
			r, err := m.Reward(ctx.GoContext(), id, rewardID)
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
				v.State, v.Given = r.Terms().Says(progressOf(x), m.Now(), r.StoppedAt)
				row.Resellers = append(row.Resellers, v)
			}
			return row, nil
		},
		Offer: func(ctx *filament.Context, t bulletin.Terms, to []string) error {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return errNoPartner
			}
			c := ctx.GoContext()
			_, err := m.OfferReward(c, id, partners.Reward{Title: t.Title, Gives: t.Gives, Text: t.Text, Customers: t.Customers, Paying: t.Paying,
				Sales: t.Sales, Currency: t.Currency, From: t.From, Until: t.Until, To: to}, actor(c))
			return pErr(err)
		},
		Give: func(ctx *filament.Context, rewardID string, to []string, g bulletin.Given) error {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return errNoPartner
			}
			c := ctx.GoContext()
			if len(to) == 0 {
				r, err := m.Reward(c, id, rewardID)
				if err != nil {
					return pErr(err)
				}
				for who := range r.Reached {
					if _, done := r.Given[who]; !done {
						to = append(to, who)
					}
				}
			}
			g.By = actor(c)
			for _, who := range to {
				if err := m.GiveReward(c, id, rewardID, who, g); err != nil {
					return pErr(err)
				}
			}
			return nil
		},
		Stop: func(ctx *filament.Context, rewardID string) error {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return errNoPartner
			}
			return pErr(m.StopReward(ctx.GoContext(), id, rewardID))
		},
	}.Resource()
}

// myRewards is a reseller's screen. Resellers without a distributor don't
// have it.
func myRewards(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*RewardRow] {
	return bulletin.MyRewards{Slug: MyRewardsSlug, Plural: "Extra rewards", Group: group, Sort: 5,
		Sees: func(ctx *filament.Context) bool { return withDistributor(o, ctx) != "" },
		List: func(ctx *filament.Context) ([]*RewardRow, error) {
			id := withDistributor(o, ctx)
			if id == "" {
				return nil, nil
			}
			list, far, err := m.RewardsFor(ctx.GoContext(), id)
			out := make([]*RewardRow, len(list))
			for i, r := range list {
				out[i] = rewardRow(r, m.Now()).As(r.Terms(), progressOf(far[i]), m.Now(), r.StoppedAt)
			}
			return out, err
		},
	}.Resource()
}

// rewardsWidget shows a reseller how far it is with the rewards it can still
// reach.
func rewardsWidget(m *partners.Manager, o AgentOptions) *widgets.ProgressWidget {
	return bulletin.RewardsWidget("my-rewards", o.sees(AreaEarnings, nil), func(ctx *filament.Context) []widgets.ProgressItem {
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
			if bar, ok := r.Terms().Bar(progressOf(far[i]), m.Now(), r.StoppedAt); ok {
				out = append(out, bar)
			}
		}
		return out
	})
}

// dayOf is a chosen day without its time.
func dayOf(v any) string {
	d, _, _ := strings.Cut(str(v), "T")
	return d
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
