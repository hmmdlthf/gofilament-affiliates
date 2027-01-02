package partnerpanels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/golaravel/gofilament-affiliates/bulletin"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// What a distributor sends its resellers: news, sales material and lessons,
// and who opened it (partners.News).

// Slugs of the news screens: the distributor's, and its resellers'.
const (
	ResellerNewsSlug    = "reseller-news"
	DistributorNewsSlug = "distributor-news"
)

// NewsRow is one piece of news on either screen.
type NewsRow = bulletin.NewsRow

// NewsReader is a reseller on the page of what was sent.
type NewsReader = bulletin.NewsReader

// resellerWords are what the people of a distributor are called.
var resellerWords = bulletin.Words{One: "reseller", Many: "resellers"}

func sentRow(n *partners.News, readers []partners.NewsReader) *NewsRow {
	names, opened := make([]string, len(readers)), make([]time.Time, len(readers))
	for i, x := range readers {
		names[i], opened[i] = x.Reseller.Name, x.OpenedAt
	}
	return n.Message().Row(n.ID, n.CreatedAt).ReadBy(resellerWords.To(len(n.To)), names, opened)
}

func gotRow(n *partners.News, resellerID string) *NewsRow {
	return n.Message().Row(n.ID, n.CreatedAt).GotAs(n.Opened[resellerID])
}

// distributorOf is the signed-in distributor.
func (o AgentOptions) distributorOf(ctx *filament.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	p, err := o.PartnerOf(ctx)
	if err != nil || p.Kind != partners.Distributor {
		return "", false
	}
	return p.ID, true
}

// resellerOptions are the signed-in distributor's resellers who work now.
func (o AgentOptions) resellerOptions(m *partners.Manager) func(ctx *filament.Context) []forms.Option {
	return func(ctx *filament.Context) []forms.Option {
		id, ok := o.distributorOf(ctx)
		if !ok {
			return nil
		}
		list, _ := m.Resellers(ctx.GoContext(), id)
		var out []forms.Option
		for _, p := range list {
			if p.Status.Live() && p.TenantID != "" {
				out = append(out, forms.Option{Value: p.ID, Label: p.Name})
			}
		}
		return out
	}
}

// sentNews is the distributor's screen.
func sentNews(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*NewsRow] {
	return bulletin.SentNews{Slug: ResellerNewsSlug, Plural: "News and material", Group: group, Sort: 4, Words: resellerWords,
		LinkHelp:  "A video, a shared file, or a presentation from your Sales kit. It starts with https://",
		Receivers: o.resellerOptions(m),
		List: func(ctx *filament.Context) ([]*NewsRow, error) {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return nil, nil
			}
			list, readers, err := m.NewsWithReaders(ctx.GoContext(), id)
			rows := make([]*NewsRow, len(list))
			for i, n := range list {
				rows[i] = sentRow(n, readers[i])
			}
			return rows, err
		},
		Send: func(ctx *filament.Context, msg bulletin.Message, to []string) error {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return errNoPartner
			}
			c := ctx.GoContext()
			_, err := m.SendNews(c, id, partners.News{Title: msg.Title, Text: msg.Text, Link: msg.Link, Kind: msg.Kind, To: to}, actor(c))
			return pErr(err)
		},
		Remove: func(ctx *filament.Context, newsID string) error {
			id, ok := o.distributorOf(ctx)
			if !ok {
				return errNoPartner
			}
			return pErr(m.RemoveNews(ctx.GoContext(), id, newsID))
		},
	}.Resource()
}

// gotNews is the resellers' screen, and their dashboard's list of what they
// haven't opened yet. Resellers without a distributor don't have it.
func gotNews(m *partners.Manager, o AgentOptions, group string) (*filament.BaseResource[*NewsRow], *widgets.TableWidget) {
	sees := func(ctx *filament.Context) bool { return withDistributor(o, ctx) != "" }
	c := bulletin.GotNews{Slug: DistributorNewsSlug, Plural: "From your distributor", Group: group, Sort: 4, Sees: sees,
		Heading: "New from your distributor", Key: "distributor-news", WidgetSees: o.sees(o.newsArea(), sees),
		List: func(ctx *filament.Context) ([]*NewsRow, error) {
			id := withDistributor(o, ctx)
			if id == "" {
				return nil, nil
			}
			list, err := m.NewsFor(ctx.GoContext(), id)
			out := make([]*NewsRow, len(list))
			for i, n := range list {
				out[i] = gotRow(n, id)
			}
			return out, err
		},
		Open: func(ctx *filament.Context, newsID string) (*NewsRow, error) {
			id := withDistributor(o, ctx)
			if id == "" {
				return nil, filament.ErrRecordNotFound
			}
			n, err := m.OpenNews(ctx.GoContext(), id, newsID)
			if errors.Is(err, partners.ErrNotFound) {
				return nil, filament.ErrRecordNotFound
			}
			if err != nil {
				return nil, err
			}
			return gotRow(n, id), nil
		}}
	return c.Resource(), c.Widget()
}

// badge is a labelled badge of a page.
func badge(name, label string, colors map[string]string) *infolists.BadgeEntryDef {
	b := infolists.BadgeEntry(name).Colors(colors)
	b.Label(label)
	return b
}

// newsArea is the area a reseller's news belongs to: what it sells with.
func (o AgentOptions) newsArea() string {
	if o.SalesKit != nil {
		return AreaSalesKit
	}
	return AreaCustomers
}

// newsTools let a distributor's AI apps send news and see who opened it.
func newsTools(m *partners.Manager, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	return []mcp.Tool{{
		Name: "reseller_news_list", Title: "List what you sent your resellers", Group: group, Ability: to.ability(ResellerNewsSlug + ".viewAny"), Allow: allow,
		Description: "News, sales material and lessons you sent your resellers, newest first, with who opened each. " +
			"Returns {items, next_cursor, total}. Changes nothing.",
		Input: pagingProps(nil), Annotations: readOnlyTool,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			d, bad := partnerOfKind(ctx, o, partners.Distributor)
			if bad != nil {
				return *bad, nil
			}
			list, readers, err := m.NewsWithReaders(ctx, d.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			items := make([]map[string]any, len(list))
			for i, n := range list {
				r := sentRow(n, readers[i])
				items[i] = map[string]any{"id": r.ID, "kind": r.Kind, "title": r.Title, "text": r.Text, "link": r.Link, "sent": r.Sent, "to": r.To,
					"opened_by": r.Opened, "resellers": r.Readers}
			}
			return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
		},
	}, {
		Name: "reseller_news_send", Title: "Send news to your resellers", Group: group, Ability: to.change(ResellerNewsSlug + ".create"), Allow: allow,
		Description: "Sends news, sales material or a lesson to your resellers: by email, and in their panel. An email can't be taken back, " +
			"so show the user the title, the text and who gets it first.",
		Input: mcp.Object(map[string]mcp.Schema{
			"title": mcp.String("Up to 120 characters"),
			"text":  mcp.String("Plain text"),
			"link":  mcp.String("A page, video or shared file, starting with https://"),
			"kind":  mcp.Enum("Default news", string(partners.NewsNote), string(partners.NewsMaterial), string(partners.NewsLesson)),
			"to": {"type": "array", "items": mcp.String("Reseller id"),
				"description": "Reseller ids from resellers_list; none sends it to all of them"},
		}, "title"),
		Annotations: changeTool,
		Summary: func(a mcp.Args) string {
			who := "all your resellers"
			if n := len(a.Strings("to")); n > 0 {
				who = fmt.Sprintf("%d of your resellers", n)
			}
			return "Send \"" + a.String("title") + "\" to " + who
		},
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			d, bad := partnerOfKind(ctx, o, partners.Distributor)
			if bad == nil {
				bad = to.noEmail()
			}
			if bad != nil {
				return *bad, nil
			}
			mine, err := m.Resellers(ctx, d.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			for _, id := range a.Strings("to") {
				if !slices.ContainsFunc(mine, func(p *partners.Partner) bool { return p.ID == id }) {
					return mcp.Error(fmt.Sprintf("Nothing was sent: %q is not one of your resellers.", id), "call resellers_list for their ids"), nil
				}
			}
			n, err := m.SendNews(ctx, d.ID, partners.News{Title: a.String("title"), Text: a.String("text"), Link: a.String("link"),
				Kind: partners.NewsKind(a.String("kind")), To: a.Strings("to")}, actor(ctx))
			if err != nil {
				return toolErr(err), nil
			}
			return mcp.JSON(map[string]any{"id": n.ID, "title": n.Title, "state": "sent"}), nil
		},
	}}
}

// gotNewsTool lets a reseller's AI apps read what its distributor sent. It
// doesn't count as opened.
func gotNewsTool(m *partners.Manager, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool) mcp.Tool {
	return mcp.Tool{
		Name: "distributor_news_list", Title: "List what your distributor sent", Group: group, Ability: to.ability(DistributorNewsSlug + ".viewAny"), Allow: allow,
		Description: "News, sales material and lessons from your distributor, newest first. Returns {items, next_cursor, total}. Changes nothing.",
		Input:       pagingProps(nil), Annotations: readOnlyTool,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			p, bad := partnerOfKind(ctx, o, partners.Reseller)
			if bad != nil {
				return *bad, nil
			}
			list, err := m.NewsFor(ctx, p.ID)
			if err != nil {
				return mcp.Result{}, err
			}
			items := make([]map[string]any, len(list))
			for i, n := range list {
				r := gotRow(n, p.ID)
				items[i] = map[string]any{"id": r.ID, "kind": r.Kind, "title": r.Title, "text": r.Text, "link": r.Link, "sent": r.Sent, "state": r.State}
			}
			return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
		},
	}
}
