package panels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/widgets"
)

// What a business tells and promises its affiliates: news with who opened it,
// and extra rewards. The screens are the ones a distributor and its resellers
// have (package bulletin).

// Slugs of the business's screens of the toolkit.
const (
	NewsSlug    = "affiliate-news"
	RewardsSlug = "affiliate-rewards"
	ResultsSlug = "affiliate-results"
	LessonsSlug = "affiliate-lessons"
	ToolsSlug   = "affiliate-tools"
)

var affiliateWords = bulletin.Words{One: "affiliate", Many: "affiliates"}

const sells = "sell for"

// receivers are the affiliates something can be sent to.
func receivers(m *affiliates.Manager, o Options) func(ctx *filament.Context) []forms.Option {
	return func(ctx *filament.Context) []forms.Option {
		list, _ := m.ActiveAffiliates(o.scoped(ctx))
		out := make([]forms.Option, len(list))
		for i, a := range list {
			out[i] = forms.Option{Value: a.ID, Label: a.Name}
		}
		return out
	}
}

// notFound is the panel's own error for a record that isn't there.
func notFound(err error) error {
	if errors.Is(err, affiliates.ErrNotFound) {
		return filament.ErrRecordNotFound
	}
	return err
}

// sentRows are what the business sent, newest first, with who opened it.
func sentRows(ctx context.Context, m *affiliates.Manager) ([]*bulletin.NewsRow, error) {
	list, err := m.NewsSent(ctx)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	all, err := m.ActiveAffiliates(ctx)
	rows := make([]*bulletin.NewsRow, len(list))
	for i, n := range list {
		var names []string
		var opened []time.Time
		for _, a := range all {
			if n.For(a.ID) {
				names, opened = append(names, a.Name), append(opened, n.Opened[a.ID])
			}
		}
		rows[i] = n.Message().Row(n.ID, n.CreatedAt).ReadBy(affiliateWords.To(len(n.To)), names, opened)
	}
	return rows, err
}

func newsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*bulletin.NewsRow] {
	return bulletin.SentNews{Slug: NewsSlug, Plural: "News and material", Group: o.NavigationGroup, Sort: 6, Words: affiliateWords,
		LinkHelp:  "A video, a shared file or a page. It starts with https://",
		Receivers: receivers(m, o),
		List:      func(ctx *filament.Context) ([]*bulletin.NewsRow, error) { return sentRows(o.scoped(ctx), m) },
		Send: func(ctx *filament.Context, msg bulletin.Message, to []string) error {
			_, err := m.SendNews(o.scoped(ctx), affiliates.News{Title: msg.Title, Text: msg.Text, Link: msg.Link, Kind: msg.Kind, To: to}, actor(ctx.GoContext()))
			return pErr(err)
		},
		Remove:    func(ctx *filament.Context, id string) error { return pErr(m.RemoveNews(o.scoped(ctx), id)) },
		CanRemove: func(ctx *filament.Context) bool { return o.Can == nil || o.Can(ctx, "news") },
	}.Resource()
}

// gotRows are what an affiliate got, newest first.
func gotRows(ctx context.Context, m *affiliates.Manager, affiliateID string) ([]*bulletin.NewsRow, error) {
	list, err := m.NewsFor(ctx, affiliateID)
	out := make([]*bulletin.NewsRow, len(list))
	for i, n := range list {
		out[i] = n.Message().Row(n.ID, n.CreatedAt).GotAs(n.Opened[affiliateID])
	}
	return out, err
}

func (k kitOf) news() bulletin.GotNews {
	return bulletin.GotNews{Slug: MyNewsSlug, Plural: "News", Group: k.group(), Sort: 14, Heading: "News for you", Key: "affiliate-news",
		Sees: func(ctx *filament.Context) bool { return k.user(ctx) != nil },
		List: func(ctx *filament.Context) ([]*bulletin.NewsRow, error) {
			u := k.user(ctx)
			if u == nil {
				return nil, nil
			}
			return gotRows(k.o.scoped(ctx), k.m, u.a.ID)
		},
		Open: func(ctx *filament.Context, id string) (*bulletin.NewsRow, error) {
			u := k.user(ctx)
			if u == nil {
				return nil, filament.ErrRecordNotFound
			}
			n, err := k.m.OpenNews(k.o.scoped(ctx), u.a.ID, id)
			if err != nil {
				return nil, notFound(err)
			}
			return n.Message().Row(n.ID, n.CreatedAt).GotAs(n.Opened[u.a.ID]), nil
		}}
}

// ---- extra rewards ---------------------------------------------------------------

func rewardRow(m *affiliates.Manager, r *affiliates.Reward) *bulletin.RewardRow {
	return r.Terms().Row(r.ID, affiliateWords.To(len(r.To)), sells, affiliateWords, m.Now(), r.StoppedAt, len(r.Reached), len(r.Given))
}

func rewardRows(ctx context.Context, m *affiliates.Manager) ([]*bulletin.RewardRow, error) {
	list, err := m.Rewards(ctx)
	rows := make([]*bulletin.RewardRow, len(list))
	for i, r := range list {
		rows[i] = rewardRow(m, r)
	}
	return rows, err
}

func rewardsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*bulletin.RewardRow] {
	return bulletin.OfferedRewards{Slug: RewardsSlug, Plural: "Extra rewards", Group: o.NavigationGroup, Sort: 6, Words: affiliateWords, Now: m.Now,
		Paying: "Only customers who buy", PayingHelp: "A customer who only signed up doesn't count until they buy.",
		Sales: "Sells for", SalesHelp: "What their customers need to buy, less what they return.",
		GiveNote: "The affiliate gets an email and sees it in their portal. This writes nothing in your accounts, and is not part of their commission.",
		Currencies: func(ctx *filament.Context) []string {
			if p, err := m.Program(o.scoped(ctx)); err == nil && p.Currency != "" {
				return []string{p.Currency}
			}
			return nil
		},
		Receivers: receivers(m, o),
		List:      func(ctx *filament.Context) ([]*bulletin.RewardRow, error) { return rewardRows(o.scoped(ctx), m) },
		Find: func(ctx *filament.Context, id string) (*bulletin.RewardRow, error) {
			c := o.scoped(ctx)
			r, err := m.Reward(c, id)
			if err != nil {
				return nil, notFound(err)
			}
			list, err := m.RewardProgress(c, r)
			if err != nil {
				return nil, err
			}
			row := rewardRow(m, r)
			for _, x := range list {
				v := bulletin.RewardPerson{Name: x.Affiliate.Name, SoFar: r.Terms().SoFar(x.Customers, x.Sales)}
				v.State, v.Given = r.Terms().Says(x.Progress, m.Now(), r.StoppedAt)
				row.Resellers = append(row.Resellers, v)
			}
			return row, nil
		},
		Offer: func(ctx *filament.Context, t bulletin.Terms, to []string) error {
			_, err := m.OfferReward(o.scoped(ctx), rewardOf(t, to), actor(ctx.GoContext()))
			return pErr(err)
		},
		Give: func(ctx *filament.Context, id string, to []string, g bulletin.Given) error {
			c := o.scoped(ctx)
			if len(to) == 0 {
				r, err := m.Reward(c, id)
				if err != nil {
					return pErr(err)
				}
				for who := range r.Reached {
					if _, done := r.Given[who]; !done {
						to = append(to, who)
					}
				}
				slices.Sort(to)
			}
			g.By = actor(ctx.GoContext())
			for _, who := range to {
				if err := m.GiveReward(c, id, who, g); err != nil {
					return pErr(err)
				}
			}
			return nil
		},
		Stop:      func(ctx *filament.Context, id string) error { return pErr(m.StopReward(o.scoped(ctx), id)) },
		CanChange: func(ctx *filament.Context) bool { return o.Can == nil || o.Can(ctx, "rewards") },
	}.Resource()
}

func rewardOf(t bulletin.Terms, to []string) affiliates.Reward {
	return affiliates.Reward{Title: t.Title, Gives: t.Gives, Text: t.Text, Customers: t.Customers, Paying: t.Paying, Sales: t.Sales,
		Currency: t.Currency, From: t.From, Until: t.Until, To: to}
}

// myRewardRows are the rewards an affiliate can get or got.
func myRewardRows(ctx context.Context, m *affiliates.Manager, affiliateID string) ([]*bulletin.RewardRow, error) {
	list, far, err := m.RewardsFor(ctx, affiliateID)
	out := make([]*bulletin.RewardRow, len(list))
	for i, r := range list {
		out[i] = rewardRow(m, r).As(r.Terms(), far[i].Progress, m.Now(), r.StoppedAt)
	}
	return out, err
}

func (k kitOf) rewards() (*filament.BaseResource[*bulletin.RewardRow], *widgets.ProgressWidget) {
	sees := func(ctx *filament.Context) bool { return k.user(ctx) != nil }
	res := bulletin.MyRewards{Slug: MyRewardsSlug, Plural: "Extra rewards", Group: k.group(), Sort: 7, Sees: sees,
		List: func(ctx *filament.Context) ([]*bulletin.RewardRow, error) {
			u := k.user(ctx)
			if u == nil {
				return nil, nil
			}
			return myRewardRows(k.o.scoped(ctx), k.m, u.a.ID)
		}}.Resource()
	return res, bulletin.RewardsWidget("affiliate-rewards", sees, func(ctx *filament.Context) []widgets.ProgressItem {
		u := k.user(ctx)
		if u == nil {
			return nil
		}
		list, far, err := k.m.RewardsFor(k.o.scoped(ctx), u.a.ID)
		if err != nil {
			return nil
		}
		var out []widgets.ProgressItem
		for i, r := range list {
			if bar, ok := r.Terms().Bar(far[i].Progress, k.m.Now(), r.StoppedAt); ok {
				out = append(out, bar)
			}
		}
		return out
	})
}

// checkIDs says which id isn't one of the active affiliates.
func checkIDs(ctx context.Context, m *affiliates.Manager, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	all, err := m.ActiveAffiliates(ctx)
	if err != nil {
		return err
	}
	var wrong []string
	for _, id := range ids {
		if !slices.ContainsFunc(all, func(a *affiliates.Affiliate) bool { return a.ID == id }) {
			wrong = append(wrong, fmt.Sprintf("%q", id))
		}
	}
	if len(wrong) > 0 {
		return fmt.Errorf("%s: no active affiliate with this id; take it from affiliates_list", strings.Join(wrong, ", "))
	}
	return nil
}
