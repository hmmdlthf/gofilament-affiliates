package panels

import (
	"context"
	"fmt"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/golaravel/gofilament-affiliates/leadtools"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// toolkitTools are the affiliate's AI tools of the toolkit: their leads, and
// what the business told and promised them.
func toolkitTools(m *affiliates.Manager, o PortalOptions, s ToolkitScreens) []mcp.Tool {
	if o.Toolkit == nil {
		return nil
	}
	k := kitOf{o.Toolkit, m, o}
	self := func(ctx context.Context, c *mcp.Caller) (*filament.Context, *toolUser) {
		fc := toolCtx(ctx, c)
		return fc, k.user(fc)
	}
	// rows is a list without arguments.
	rows := func(name, title, about string, list func(ctx context.Context, affiliateID string) ([]map[string]any, error)) mcp.Tool {
		return mcp.Tool{Name: name, Title: title, Group: o.NavigationGroup, Description: about + " Returns {items, next_cursor, total}. Changes nothing.",
			Annotations: readOnly, Ability: PermNewsView, Input: mcp.Object(withPageArgs(map[string]mcp.Schema{})),
			Handle: func(ctx context.Context, c *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, u := self(ctx, c)
				if u == nil {
					return mcp.Error("Your affiliate account is not active yet; the business has to approve it first."), nil
				}
				page, limit, bad := paging(a)
				if bad != nil {
					return *bad, nil
				}
				items, err := list(o.scoped(fc), u.a.ID)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				return listResult(pageOf(items, page, limit), len(items), page, limit), nil
			}}
	}
	out := []mcp.Tool{
		rows("news_list", "List the news I got", "News, sales material and lessons from the business, newest first.", func(ctx context.Context, id string) ([]map[string]any, error) {
			list, err := gotRows(ctx, m, id)
			items := make([]map[string]any, len(list))
			for i, r := range list {
				items[i] = map[string]any{"id": r.ID, "kind": r.Kind, "title": r.Title, "text": r.Text, "link": r.Link, "sent": r.Sent, "state": r.State}
			}
			return items, err
		}),
		rows("rewards_list", "List my extra rewards", "Extra rewards you can still reach or had, what each is for and how far you are.", func(ctx context.Context, id string) ([]map[string]any, error) {
			list, err := myRewardRows(ctx, m, id)
			items := make([]map[string]any, len(list))
			for i, r := range list {
				items[i] = map[string]any{"id": r.ID, "title": r.Title, "gives": r.Gives, "text": r.Text, "goal": r.Goal, "from": r.From, "until": r.Until,
					"so_far": r.SoFar, "state": r.Mine, "given": r.Given}
			}
			return items, err
		}),
	}
	if s.Leads == nil {
		return out
	}
	may := func(on func(affiliates.Tools) bool) func(context.Context, *mcp.Caller) bool {
		return func(ctx context.Context, c *mcp.Caller) bool { _, u := self(ctx, c); return u != nil && on(u.tools) }
	}
	open := func(on func(affiliates.Tools) bool) func(ctx context.Context, c *mcp.Caller) (*filament.Context, *leads.Screens, *mcp.Result) {
		return func(ctx context.Context, c *mcp.Caller) (*filament.Context, *leads.Screens, *mcp.Result) {
			if fc, u := self(ctx, c); u != nil && on(u.tools) {
				return fc, s.Leads, nil
			}
			r := mcp.Error("The business doesn't have this switched on for its affiliates.")
			return nil, nil, &r
		}
	}
	read := open(usesLeads)
	cfg := leadtools.Config{Leads: o.Toolkit.o.Leads, Group: o.NavigationGroup, View: PermLeadsView, Create: PermLeadsChange, Update: PermLeadsChange,
		Allow: may(usesLeads), Currency: k.currency,
		Open: func(ctx context.Context, c *mcp.Caller, _ mcp.Args) (*filament.Context, *leads.Screens, *mcp.Result) {
			return read(ctx, c)
		}}
	if o.Toolkit.o.Messages {
		cfg.Writes = open(func(t affiliates.Tools) bool { return t.Messages })
	}
	return append(out, leadtools.Tools(cfg)...)
}

// toolkitAdminTools are the business's AI tools of the toolkit.
func toolkitAdminTools(m *affiliates.Manager, o Options, r ToolkitResources) []mcp.Tool {
	if o.Toolkit == nil {
		return nil
	}
	allow := func(can func(*filament.Context) bool) func(context.Context, *mcp.Caller) bool {
		return func(ctx context.Context, c *mcp.Caller) bool { fc := toolCtx(ctx, c); return fc != nil && can(fc) }
	}
	list := func(name, title, about string, can func(*filament.Context) bool, rows func(ctx *filament.Context) ([]map[string]any, error)) mcp.Tool {
		return mcp.Tool{Name: name, Title: title, Group: o.NavigationGroup, Description: about + " Returns {items, next_cursor, total}. Changes nothing.",
			Annotations: readOnly, Ability: o.AIPermission, Allow: allow(can), Input: mcp.Object(withPageArgs(map[string]mcp.Schema{})),
			Handle: func(ctx context.Context, c *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc := toolCtx(ctx, c)
				if fc == nil || !can(fc) {
					return mcp.Error("you may not see this"), nil
				}
				page, limit, bad := paging(a)
				if bad != nil {
					return *bad, nil
				}
				items, err := rows(fc)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				return listResult(pageOf(items, page, limit), len(items), page, limit), nil
			}}
	}
	sends := func(ctx *filament.Context) bool { return o.Can == nil || o.Can(ctx, "news") }
	out := []mcp.Tool{
		list("affiliate_results_list", "List how affiliates do", "How each active affiliate does, the best of this month first: new customers, sales and commission "+
			"of this month, all their customers, their last sale, and whether they went quiet.", r.Results.CanViewAnyRecords,
			func(ctx *filament.Context) ([]map[string]any, error) {
				rows, err := resultRows(ctx, m, o)
				items := make([]map[string]any, len(rows))
				for i, x := range rows {
					items[i] = map[string]any{"id": x.ID, "name": x.Name, "state": x.State, "why": x.Why, "new_customers": x.New, "sales": x.Orders, "sold_for": x.Sales,
						"commission": x.Earned, "customers": x.Customers, "clicks": x.Clicks, "last_sale": x.LastSale}
				}
				return items, err
			}),
		list("affiliate_news_list", "List what you sent your affiliates", "News, sales material and lessons sent to the affiliates, newest first, with who opened each.",
			r.News.CanViewAnyRecords, func(ctx *filament.Context) ([]map[string]any, error) {
				rows, err := sentRows(o.scoped(ctx), m)
				items := make([]map[string]any, len(rows))
				for i, x := range rows {
					items[i] = map[string]any{"id": x.ID, "kind": x.Kind, "title": x.Title, "text": x.Text, "link": x.Link, "sent": x.Sent, "to": x.To,
						"opened_by": x.Opened, "affiliates": x.Readers}
				}
				return items, err
			}),
		list("affiliate_rewards_list", "List extra rewards for affiliates", "The extra rewards offered to affiliates, newest first: what they get, for what, until when, and how many reached it.",
			r.Rewards.CanViewAnyRecords, func(ctx *filament.Context) ([]map[string]any, error) {
				rows, err := rewardRows(o.scoped(ctx), m)
				items := make([]map[string]any, len(rows))
				for i, x := range rows {
					items[i] = map[string]any{"id": x.ID, "title": x.Title, "gives": x.Gives, "text": x.Text, "goal": x.Goal, "from": x.From, "until": x.Until,
						"state": x.State, "to": x.To, "reached_by": x.Reached}
				}
				return items, err
			}),
	}
	if o.AIChangePermission != "" {
		out = append(out, mcp.Tool{
			Name: "affiliate_news_send", Title: "Send news to your affiliates", Group: o.NavigationGroup, Ability: o.AIChangePermission, Confirm: mcp.ConfirmByClient,
			Allow: allow(sends),
			Description: "Sends news, sales material or a lesson to your affiliates: by email, and in their portal. An email can't be taken back, " +
				"so show the user the title, the text and who gets it first.",
			Input: mcp.Object(map[string]mcp.Schema{
				"title": mcp.String("Up to 120 characters"),
				"text":  mcp.String("Plain text"),
				"link":  mcp.String("A page, video or shared file, starting with https://"),
				"kind":  mcp.Enum("Default news", string(bulletin.Note), string(bulletin.Material), string(bulletin.Lesson)),
				"to": {"type": "array", "items": mcp.String("Affiliate id"),
					"description": "Ids from affiliates_list; none sends it to all active affiliates"},
			}, "title"),
			Summary: func(a mcp.Args) string {
				who := "all your affiliates"
				if n := len(a.Strings("to")); n > 0 {
					who = fmt.Sprintf("%d of your affiliates", n)
				}
				return "Send \"" + a.String("title") + "\" to " + who
			},
			Handle: func(ctx context.Context, c *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc := toolCtx(ctx, c)
				if fc == nil || !sends(fc) {
					return mcp.Error("you may not send news to affiliates"), nil
				}
				sc := o.scoped(fc)
				if err := checkIDs(sc, m, a.Strings("to")); err != nil {
					return mcp.Error("Nothing was sent. " + err.Error()), nil
				}
				n, err := m.SendNews(sc, affiliates.News{Title: a.String("title"), Text: a.String("text"), Link: a.String("link"),
					Kind: bulletin.Kind(a.String("kind")), To: a.Strings("to")}, actor(ctx))
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				return mcp.JSON(map[string]any{"id": n.ID, "title": n.Title, "state": "sent"}), nil
			},
		})
	}
	return out
}
