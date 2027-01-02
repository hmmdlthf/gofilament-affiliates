package panels

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Permissions of the portal's AI tools (mcp.Tool.Ability). Affiliates have
// no roles: a signed-in affiliate holds all of them, for AI read and AI
// change; what an AI app may do is narrowed by the connection (its scopes
// and the areas ticked when connecting).
const (
	PermLinksView     = "affiliate_links.view"
	PermLinksCreate   = "affiliate_links.create"
	PermReferralsView = "affiliate_referrals.view"
	PermEarningsView  = "affiliate_earnings.view"
	PermLeadsView     = "affiliate_leads.view"
	PermLeadsChange   = "affiliate_leads.change"
	PermNewsView      = "affiliate_news.view"
)

// AffiliateUser is a signed-in affiliate of the portal. It holds the
// portal's permissions (Perm*) and gives them to AI apps
// (filament.AIPermissionUser).
type AffiliateUser struct {
	filament.PanelUser
}

// HasPermission reports whether permission is one of the portal's.
func (u *AffiliateUser) HasPermission(permission string) bool {
	switch permission {
	case PermLinksView, PermLinksCreate, PermReferralsView, PermEarningsView, PermLeadsView, PermLeadsChange, PermNewsView:
		return true
	}
	return false
}

// AIEnabled is always true: affiliates have no roles to switch AI off.
func (u *AffiliateUser) AIEnabled() bool { return true }

// HasAIPermission follows HasPermission, for reading and changing.
func (u *AffiliateUser) HasAIPermission(permission string, _ bool) bool {
	return u.HasPermission(permission)
}

func portalUser(a *affiliates.Affiliate) *AffiliateUser {
	return &AffiliateUser{filament.PanelUser{ID: a.ID, Login: a.ID, Name: a.Name, Email: a.Email, Role: "affiliate"}}
}

// loadPortalUser loads an affiliate who may still sign in (pending ones see
// their status; suspended, rejected and terminated ones are refused).
func loadPortalUser(ctx *filament.Context, m *affiliates.Manager, o Options, id string) (auth.Authenticatable, error) {
	a, err := m.Affiliate(o.scoped(ctx), id)
	if err != nil || a.Status == affiliates.Rejected || a.Status == affiliates.Terminated || a.Status == affiliates.Suspended {
		return nil, errNotAffiliate
	}
	return portalUser(a), nil
}

// ---- queries shared by the screens and the AI tools ----

func codeRow(m *affiliates.Manager, c *affiliates.Code) *CodeRow {
	r := &CodeRow{ID: c.ID, Code: c.Code, Link: m.CodeLink(c), Label: c.Label, Clicks: c.Clicks, Signups: c.Signups, State: "Active", active: c.Active}
	if !c.Active {
		r.State = "Off"
	}
	return r
}

// listCodes is the Referral codes screen's query.
func listCodes(ctx *filament.Context, m *affiliates.Manager, o Options, a *affiliates.Affiliate, page, perPage int) ([]*CodeRow, int, error) {
	list, n, err := m.Codes(o.scoped(ctx), a.ID, page, perPage)
	if err != nil {
		return nil, 0, err
	}
	rows := make([]*CodeRow, len(list))
	for i, c := range list {
		rows[i] = codeRow(m, c)
	}
	return rows, n, nil
}

// listCustomers is the Customers screen's query (names masked when the
// program masks them).
func listCustomers(ctx *filament.Context, m *affiliates.Manager, o Options, a *affiliates.Affiliate, page, perPage int) ([]*CustomerRow, int, error) {
	list, n, err := m.Customers(o.scoped(ctx), a.ID, page, perPage)
	if err != nil {
		return nil, 0, err
	}
	rows := make([]*CustomerRow, len(list))
	for i, c := range list {
		rows[i] = &CustomerRow{ID: c.Link.ID, Customer: pickText(c.Label, "Customer"), Since: day(c.Since), Source: c.Link.Source, Sales: c.Sales,
			Earned: payment.FormatMoney(c.Earned, c.Currency)}
	}
	return rows, n, nil
}

// ---- AI tools ----

// toolCtx is the panel Context of a tool call: the handler's context, else
// the caller's (Allow runs before the handler's context is set up).
func toolCtx(ctx context.Context, c *mcp.Caller) *filament.Context {
	if fc := filament.FromContext(ctx); fc != nil {
		return fc
	}
	if c != nil && c.Values != nil {
		if fc, ok := c.Values["filament.ctx"].(*filament.Context); ok {
			return fc
		}
	}
	return nil
}

var pageArgs = map[string]mcp.Schema{
	"limit":  mcp.Integer("How many to return, 1 to 50 (default 20)"),
	"cursor": mcp.String("next_cursor from the previous page"),
}

func withPageArgs(props map[string]mcp.Schema) map[string]mcp.Schema {
	for k, v := range pageArgs {
		props[k] = v
	}
	return props
}

// paging reads limit and cursor (a page number) as the resource tools do.
func paging(a mcp.Args) (page, limit int, bad *mcp.Result) {
	limit = 20
	if n, ok := a.Int64("limit"); ok && n > 0 {
		limit = int(min(n, 50))
	}
	page = 1
	if cur := a.String("cursor"); cur != "" {
		n, err := strconv.Atoi(cur)
		if err != nil || n < 1 {
			r := mcp.Error("invalid cursor; use next_cursor from the previous result, or leave it out for the first page")
			return 0, 0, &r
		}
		page = n
	}
	return page, limit, nil
}

// listResult is {items, next_cursor, total}.
func listResult[T any](items []T, total, page, limit int) mcp.Result {
	if items == nil {
		items = []T{}
	}
	out := map[string]any{"items": items, "total": total}
	if page*limit < total {
		out["next_cursor"] = strconv.Itoa(page + 1)
	}
	return mcp.JSON(out)
}

// decimal is minor units as a decimal string ("1250" -> "12.50").
func decimal(n int64) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	return fmt.Sprintf("%s%d.%02d", sign, n/100, n%100)
}

var readOnly = mcp.Annotations{ReadOnly: true, Idempotent: true}

// portalTools are the affiliate's own tools: their links, the customers
// they referred and what they earned, and creating a link.
func portalTools(m *affiliates.Manager, o Options) mcp.Set {
	self := func(ctx context.Context, c *mcp.Caller) (*filament.Context, *affiliates.Affiliate, *mcp.Result) {
		fc := toolCtx(ctx, c)
		if fc == nil {
			r := mcp.Error("not signed in")
			return nil, nil, &r
		}
		a, err := me(fc, m, o, true)
		if err != nil {
			r := mcp.Error("Your affiliate account is not active yet; the business has to approve it first.")
			return nil, nil, &r
		}
		return fc, a, nil
	}
	group := o.NavigationGroup
	return mcp.Set{Tools: []mcp.Tool{
		{
			Name:        "links_list",
			Title:       "List my referral links",
			Group:       group,
			Description: "List your referral codes with their share links, clicks, sign-ups and whether they are on. Returns {items, next_cursor, total}. Changes nothing.",
			Annotations: readOnly,
			Ability:     PermLinksView,
			Input:       mcp.Object(withPageArgs(map[string]mcp.Schema{})),
			Handle: func(ctx context.Context, c *mcp.Caller, args mcp.Args) (mcp.Result, error) {
				fc, a, bad := self(ctx, c)
				if bad != nil {
					return *bad, nil
				}
				page, limit, bad := paging(args)
				if bad != nil {
					return *bad, nil
				}
				rows, n, err := listCodes(fc, m, o, a, page, limit)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				return listResult(rows, n, page, limit), nil
			},
		},
		{
			Name:  "link_create",
			Title: "Create a referral link",
			Group: group,
			Description: "Create a new referral code for you, with its share link. Customers who use it are credited to you. " +
				"The code is 3–32 letters, digits, - and _ (blank: one is made); the label says where you use it. Returns the new link.",
			Annotations: mcp.Annotations{},
			Ability:     PermLinksCreate,
			Confirm:     mcp.ConfirmByClient,
			Input: mcp.Object(map[string]mcp.Schema{
				"code":  mcp.String("The code customers type, e.g. ANN10 (optional)"),
				"label": mcp.String("Where you use it, e.g. Market stall (optional)"),
			}),
			Summary: func(args mcp.Args) string {
				s := "Create a referral code"
				if code := strings.TrimSpace(args.String("code")); code != "" {
					s += " " + strings.ToUpper(code)
				}
				if label := strings.TrimSpace(args.String("label")); label != "" {
					s += fmt.Sprintf(" (%s)", label)
				}
				return s
			},
			Handle: func(ctx context.Context, c *mcp.Caller, args mcp.Args) (mcp.Result, error) {
				fc, a, bad := self(ctx, c)
				if bad != nil {
					return *bad, nil
				}
				code, err := m.CreateCode(o.scoped(fc), a.ID, strings.TrimSpace(args.String("code")), strings.TrimSpace(args.String("label")))
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				return mcp.JSON(codeRow(m, code)), nil
			},
		},
		{
			Name:        "referrals_list",
			Title:       "List my referred customers",
			Group:       group,
			Description: "List the customers you referred, newest first: since when, how they came, their purchases and what you earned from them. Names may be shortened by the business. Returns {items, next_cursor, total}. Changes nothing.",
			Annotations: readOnly,
			Ability:     PermReferralsView,
			Input:       mcp.Object(withPageArgs(map[string]mcp.Schema{})),
			Handle: func(ctx context.Context, c *mcp.Caller, args mcp.Args) (mcp.Result, error) {
				fc, a, bad := self(ctx, c)
				if bad != nil {
					return *bad, nil
				}
				page, limit, bad := paging(args)
				if bad != nil {
					return *bad, nil
				}
				rows, n, err := listCustomers(fc, m, o, a, page, limit)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				return listResult(rows, n, page, limit), nil
			},
		},
		{
			Name:        "earnings_summary",
			Title:       "My earnings",
			Group:       group,
			Description: "What you earned, per currency: owed to you now, on hold (payable after the hold period) and paid to you, as decimal strings; with your customer count and tier. Changes nothing.",
			Annotations: readOnly,
			Ability:     PermEarningsView,
			Handle: func(ctx context.Context, c *mcp.Caller, _ mcp.Args) (mcp.Result, error) {
				fc, a, bad := self(ctx, c)
				if bad != nil {
					return *bad, nil
				}
				sc := o.scoped(fc)
				bals, err := m.Balances(sc, a.ID)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				sort.Slice(bals, func(i, j int) bool { return bals[i].Currency < bals[j].Currency })
				type balance struct {
					Currency string `json:"currency"`
					Owed     string `json:"owed"`
					OnHold   string `json:"on_hold"`
					Paid     string `json:"paid"`
				}
				out := []balance{}
				for _, b := range bals {
					out = append(out, balance{Currency: b.Currency, Owed: decimal(b.Payable), OnHold: decimal(b.Hold), Paid: decimal(b.Paid)})
				}
				_, customers, err := m.Customers(sc, a.ID, 1, 1)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				res := map[string]any{"balances": out, "customers": customers}
				if a.TierName != "" {
					res["tier"] = a.TierName
				}
				return mcp.JSON(res), nil
			},
		},
	}}
}

// adminTools are the business's read-only tools, listed to those who may
// list the matching screen (its CanViewAny, which apps gate by feature and
// permission).
func adminTools(m *affiliates.Manager, o Options, r AdminResources) mcp.Set {
	viewer := func(can func(*filament.Context) bool) func(context.Context, *mcp.Caller) bool {
		return func(ctx context.Context, c *mcp.Caller) bool {
			fc := toolCtx(ctx, c)
			return fc != nil && can(fc)
		}
	}
	statuses := []string{string(affiliates.Pending), string(affiliates.Active), string(affiliates.Suspended), string(affiliates.Rejected), string(affiliates.Terminated)}
	return mcp.Set{Tools: []mcp.Tool{
		{
			Name:  "affiliates_list",
			Title: "List affiliates",
			Group: o.NavigationGroup,
			Description: "List the affiliates of the program with their status, commission plan, join date and balances (owed, on hold, paid). " +
				"Filter by status or search by name or email. Returns {items, next_cursor, total}. Changes nothing.",
			Annotations: readOnly,
			Ability:     o.AIPermission,
			Allow:       viewer(r.Affiliates.CanViewAnyRecords),
			Input: mcp.Object(withPageArgs(map[string]mcp.Schema{
				"search": mcp.String("Name or email to search for"),
				"status": mcp.Enum("Only affiliates in this status", statuses...),
			})),
			Handle: func(ctx context.Context, c *mcp.Caller, args mcp.Args) (mcp.Result, error) {
				fc := toolCtx(ctx, c)
				if fc == nil || !r.Affiliates.CanViewAnyRecords(fc) {
					return mcp.Error("you may not see the affiliates"), nil
				}
				page, limit, bad := paging(args)
				if bad != nil {
					return *bad, nil
				}
				st := args.String("status")
				if st != "" && !contains(statuses, st) {
					return mcp.Error(fmt.Sprintf("unknown status %q; use one of %s", st, strings.Join(statuses, ", "))), nil
				}
				rows, n, err := listAffiliates(fc, m, o, args.String("search"), affiliates.Status(st), page, limit)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				for _, row := range rows {
					row.Phone, row.InviteURL = "", "" // contact details and invitation links stay in the panel
				}
				return listResult(rows, n, page, limit), nil
			},
		},
		{
			Name:        "affiliate_payouts_list",
			Title:       "List affiliate payouts",
			Group:       o.NavigationGroup,
			Description: "List payouts made to affiliates, newest first: date, affiliate, amount, method, reference and status. Optionally for one affiliate (affiliate_id from affiliates_list). Returns {items, next_cursor, total}. Changes nothing.",
			Annotations: readOnly,
			Ability:     o.AIPermission,
			Allow:       viewer(r.Payouts.CanViewAnyRecords),
			Input: mcp.Object(withPageArgs(map[string]mcp.Schema{
				"affiliate_id": mcp.String("Only this affiliate's payouts (id from affiliates_list)"),
			})),
			Handle: func(ctx context.Context, c *mcp.Caller, args mcp.Args) (mcp.Result, error) {
				fc := toolCtx(ctx, c)
				if fc == nil || !r.Payouts.CanViewAnyRecords(fc) {
					return mcp.Error("you may not see affiliate payouts"), nil
				}
				page, limit, bad := paging(args)
				if bad != nil {
					return *bad, nil
				}
				id := strings.TrimSpace(args.String("affiliate_id"))
				if id != "" {
					if _, err := m.Affiliate(o.scoped(fc), id); err != nil {
						return mcp.Error(fmt.Sprintf("no affiliate %q; take the id from affiliates_list", id)), nil
					}
				}
				rows, n, err := listPayouts(fc, m, o, id, page, limit)
				if err != nil {
					return mcp.Error(pErr(err).Error()), nil
				}
				return listResult(rows, n, page, limit), nil
			},
		},
	}}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
