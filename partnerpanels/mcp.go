package partnerpanels

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// AI connector tools (gofilament Panel.MCP providers): read-only tools over
// what the partner screens show. Every tool names a permission
// (ToolOptions.Ability, default the matching screen's "<slug>.viewAny") and an
// area (ToolOptions.Group). They never return contact details, tax ids or
// signed links, and change nothing.

// ToolOptions configure a set of AI tools.
type ToolOptions struct {
	// Ability is the permission every tool of the set needs (one the app
	// already checks, e.g. "billing.view"); default each tool's screen
	// permission ("subscriptions.viewAny", ...).
	Ability string
	// Change is the permission the tools that change data need (AI change);
	// default each tool's screen permission ("partner-customers.create", ...).
	Change string
	// EmailOff reports that the app can't send email now. The tools that
	// only work through an email (a new customer's sign-in link, an
	// invitation) then refuse instead of leaving someone waiting.
	EmailOff func() bool
	// Group is the tools' area (AI permissions); default the screens' menu
	// group.
	Group string
}

func toolOpts(opts []ToolOptions) ToolOptions {
	if len(opts) > 0 {
		return opts[0]
	}
	return ToolOptions{}
}

func (o ToolOptions) ability(def string) string { return payment.Pick(o.Ability, def) }
func (o ToolOptions) change(def string) string  { return payment.Pick(o.Change, def) }

// ---- shared ----------------------------------------------------------------------

const maxToolRows = 50

// page reads limit (1–50, default 20) and cursor (a page number).
func toolPage(a mcp.Args) (page, limit int, bad *mcp.Result) {
	limit = 20
	if n, ok := a.Int64("limit"); ok && n > 0 {
		limit = int(min(n, maxToolRows))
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

func listResult(items []map[string]any, page, limit, total int) mcp.Result {
	if items == nil {
		items = []map[string]any{}
	}
	next := ""
	if page*limit < total {
		next = strconv.Itoa(page + 1)
	}
	return mcp.JSON(map[string]any{"items": items, "next_cursor": next, "total": total})
}

func pagingProps(extra map[string]mcp.Schema) mcp.Schema {
	props := map[string]mcp.Schema{
		"limit":  mcp.Integer("How many to return, 1 to 50 (default 20)"),
		"cursor": mcp.String("next_cursor from the previous page"),
	}
	for k, v := range extra {
		props[k] = v
	}
	return mcp.Object(props)
}

// money is a decimal string ("29.00"); currency goes next to it.
func money(amount int64, currency string) string { return payment.Decimal(amount, currency) }

func moneyMap(by map[string]int64) map[string]string {
	out := map[string]string{}
	for cur, v := range by {
		out[cur] = money(v, cur)
	}
	return out
}

var readOnlyTool = mcp.Annotations{ReadOnly: true, Idempotent: true}

func toolCtx(ctx context.Context) *filament.Context { return filament.MCPContext(ctx) }

func enumKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// subscriptionItem is a subscription for an AI app (no links).
func subscriptionItem(r *subscriptionView) map[string]any {
	return map[string]any{"id": r.ID, "workspace": r.TenantID, "customer": r.CustomerName, "plan": r.PlanName, "price": r.PriceText,
		"add_ons": r.AddonsText, "status": string(r.Status), "next": r.Renews, "period": r.PeriodText, "scheduled_change": r.PendingText,
		"cancel_at_period_end": r.CancelAtPeriodEnd, "collection": string(r.Collection), "last_payment_problem": r.LastFailure,
		"failed_attempts": r.FailedAttempts}
}

// ---- partners ---------------------------------------------------------------------------

// partnerFor is the request's partner (AgentOptions.PartnerOf).
func partnerFor(ctx context.Context, o AgentOptions) (*partners.Partner, error) {
	fc := toolCtx(ctx)
	if fc == nil {
		return nil, errNoPartner
	}
	p, err := o.PartnerOf(fc)
	if err != nil {
		return nil, errNoPartner
	}
	return p, nil
}

// hasPartner: the tool's Allow for the partner's own tools.
func hasPartner(m *partners.Manager, o AgentOptions, kind partners.Kind) func(context.Context, *mcp.Caller) bool {
	return func(ctx context.Context, c *mcp.Caller) bool {
		fc := callerContext(ctx, c)
		if fc == nil {
			return false
		}
		p, err := o.PartnerOf(fc)
		return err == nil && (kind == "" || p.Kind == kind)
	}
}

// callerContext is the panel Context of a tool's Allow check.
func callerContext(ctx context.Context, c *mcp.Caller) *filament.Context {
	if fc := toolCtx(ctx); fc != nil {
		return fc
	}
	if c != nil && c.Values != nil {
		fc, _ := c.Values["filament.ctx"].(*filament.Context)
		return fc
	}
	return nil
}

func commissionItem(r *CommissionRow) map[string]any {
	it := map[string]any{"id": r.ID, "date": r.Created, "kind": r.KindLabel, "invoice": r.InvoiceNumber, "customer": r.Customer,
		"currency": r.Currency, "amount": money(r.Net(), r.Currency), "base": money(r.Base, r.Currency), "status": string(r.Status)}
	if r.Rate > 0 {
		it["rate"] = r.RateText
	}
	if r.Status == partners.Pending {
		it["approved_on"] = r.Hold
	}
	if r.Reversed != "" {
		it["reversals"] = r.Reversed
	}
	return it
}

func commissionsTool(m *partners.Manager, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool) mcp.Tool {
	return mcp.Tool{
		Name: "commissions_list", Title: "List commissions", Group: group, Ability: to.ability("partner-commissions.viewAny"),
		Description: "What you earned on your customers' paid invoices, newest first: amount (decimal string in its currency), " +
			"status (pending until the refund window ends, then approved, or voided) and reversals. Returns {items, next_cursor, total}. Changes nothing.",
		Input: pagingProps(map[string]mcp.Schema{
			"status": mcp.Enum("Only commissions in this state", "pending", "approved", "voided"),
			"search": mcp.String("Text to search for, as in the list's search box"),
		}),
		Annotations: readOnlyTool,
		Allow:       allow,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			p, err := partnerFor(ctx, o)
			if err != nil {
				return mcp.Error(err.Error()), nil
			}
			list, n, err := m.Commissions(ctx, partners.CommissionQuery{PartnerID: p.ID, Status: partners.CommissionStatus(a.String("status")),
				Search: a.String("search"), Page: page, PerPage: limit})
			if err != nil {
				return mcp.Result{}, err
			}
			items := make([]map[string]any, 0, len(list))
			for _, c := range list {
				items = append(items, commissionItem(commissionRow(ctx, m, c)))
			}
			return listResult(items, page, limit, n), nil
		},
	}
}

func payoutsTool(m *partners.Manager, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool) mcp.Tool {
	return mcp.Tool{
		Name: "payouts_list", Title: "List payouts", Group: group, Ability: to.ability("partner-payouts.viewAny"),
		Description: "The payouts sent to you, newest first: amount (decimal string in its currency), how and when it was paid, " +
			"and its status. Returns {items, next_cursor, total}. Changes nothing.",
		Input:       pagingProps(nil),
		Annotations: readOnlyTool,
		Allow:       allow,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			p, err := partnerFor(ctx, o)
			if err != nil {
				return mcp.Error(err.Error()), nil
			}
			list, n, err := m.Payouts(ctx, p.ID, page, limit)
			if err != nil {
				return mcp.Result{}, err
			}
			items := make([]map[string]any, 0, len(list))
			for _, x := range list {
				r := payoutRow(ctx, m, x)
				items = append(items, map[string]any{"id": x.ID, "amount": money(x.Amount, x.Currency), "currency": x.Currency,
					"method": x.Method, "status": r.StatusText, "paid": r.Paid, "created": day(x.CreatedAt)})
			}
			return listResult(items, page, limit, n), nil
		},
	}
}

// statementsTool lists a partner's monthly statements: the bills it got
// (from the platform or its distributor) and, with issued, the ones a
// distributor sent its resellers.
func statementsTool(m *partners.Manager, o AgentOptions, to ToolOptions, group string, issued bool, allow func(context.Context, *mcp.Caller) bool) mcp.Tool {
	desc := "Your monthly statements (bills for your customers' subscriptions), newest first: month, total (decimal string in " +
		"its currency), due date and state (open, overdue, paid, void)."
	input := map[string]mcp.Schema{"status": mcp.Enum("Only statements in this state", "open", "paid", "void")}
	if issued {
		desc += " With issued=true, the statements you sent your resellers instead."
		input["issued"] = mcp.Boolean("The statements you issued your resellers (default: the ones you received)")
	}
	return mcp.Tool{
		Name: "statements_list", Title: "List statements", Group: group, Ability: to.ability("partner-statements.viewAny"),
		Description: desc + " Returns {items, next_cursor, total}. Changes nothing.",
		Input:       pagingProps(input),
		Annotations: readOnlyTool,
		Allow:       allow,
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad != nil {
				return *bad, nil
			}
			p, err := partnerFor(ctx, o)
			if err != nil {
				return mcp.Error(err.Error()), nil
			}
			status := partners.StatementStatus(a.String("status"))
			if status != "" && status != partners.StatementOpen && status != partners.StatementPaid && status != partners.StatementVoid {
				return mcp.Error(fmt.Sprintf("status %q is not one of open, paid, void", status)), nil
			}
			if issued && a.Bool("issued") && (!o.Team.Level(toolCtx(ctx), AreaPrices).Sees() || o.Team.ownOnly(toolCtx(ctx))) {
				return mcp.Error("you may not see the statements sent to resellers; the owner decides this on My team"), nil
			}
			q := partners.StatementQuery{BuyerID: p.ID, Status: status, Page: page, PerPage: limit}
			if issued && a.Bool("issued") {
				q.BuyerID, q.SellerID = "", &p.ID
			}
			list, n, err := m.Statements(ctx, q)
			if err != nil {
				return mcp.Result{}, err
			}
			items := make([]map[string]any, 0, len(list))
			for _, st := range list {
				v := statementView(ctx, m, st, false)
				it := map[string]any{"id": st.ID, "month": st.Month, "invoice": st.InvoiceNumber, "from": v.Seller, "to": v.Buyer,
					"currency": st.Currency, "total": money(st.Total, st.Currency), "lines": st.Lines, "issued": v.Issued, "due": v.DueText,
					"state": strings.ToLower(v.State)}
				if !st.PaidAt.IsZero() {
					it["paid"] = day(st.PaidAt)
				}
				items = append(items, it)
			}
			return listResult(items, page, limit, n), nil
		},
	}
}

// ResellerTools are a reseller's tools: customers_list and customers_get
// (its customers with their plan, status and its access to their
// workspace) and, for resellers the platform pays, commissions_list and
// payouts_list (its Earnings and Payouts screens); for resellers a
// partner bills, statements_list (its Bills screen). It manages its
// customers with customers_create, customers_invite,
// customers_invitations_list, customers_invitations_withdraw, plans_list,
// customers_order, customers_change_plan, customers_cancel_plan,
// customers_keep_plan, customers_request_access and customers_end_access.
// The client workspaces'
// own tools come from ResellerDelegate. o is what Reseller got.
func ResellerTools(m *partners.Manager, o AgentOptions, opts ...ToolOptions) mcp.Provider {
	to := toolOpts(opts)
	o = o.withDefaults(m)
	group := payment.Pick(to.Group, o.NavigationGroup, "Partner program")
	b := m.Billing()
	reseller := hasPartner(m, o, partners.Reseller)
	earns := func(ctx context.Context, c *mcp.Caller) bool {
		fc := callerContext(ctx, c)
		return reseller(ctx, c) && fc != nil && !partnerBills(fc, o)
	}
	billed := func(ctx context.Context, c *mcp.Caller) bool {
		fc := callerContext(ctx, c)
		return reseller(ctx, c) && fc != nil && partnerBills(fc, o)
	}
	accessOf := func(ctx context.Context, partnerID, tenant string) map[string]any {
		grants, _, err := m.AccessGrants(ctx, partners.AccessQuery{PartnerID: partnerID, TenantID: tenant})
		if err != nil {
			return nil
		}
		for _, g := range grants {
			switch {
			case g.Live(m.Now()):
				return map[string]any{"state": "active", "role": payment.Pick(accessRoleOptions(m)[g.Role], g.Role), "until": day(g.ExpiresAt)}
			case g.Status == partners.AccessRequested:
				return map[string]any{"state": "requested", "role": payment.Pick(accessRoleOptions(m)[g.Role], g.Role)}
			}
		}
		return nil
	}
	customer := func(ctx context.Context, partnerID string, rc partners.ResellerCustomer) map[string]any {
		r := resellerCustomerRow(ctx, b, rc)
		it := map[string]any{"workspace": r.ID, "name": r.Name, "country": r.Country, "plan": r.Plan, "price": r.Price,
			"status": r.Status, "next": r.Renews, "customer_since": r.Since, "source": r.Source, "cancel_at_period_end": r.EndsAtPeriod}
		if acc := accessOf(ctx, partnerID, r.ID); acc != nil {
			it["access"] = acc
		}
		return it
	}
	return o.limitTools(mcp.Set{Tools: slices.Concat(leadTools(m, o, to, group, partners.Reseller, reseller), salesKitTools(m, o, to, group, partners.Reseller, reseller), marketingTools(m, o, to, group, partners.Reseller, reseller), planTools(m, o, to, group, partners.Reseller, reseller), customerManageTools(m, o, to, group), []mcp.Tool{
		gotNewsTool(m, o, to, group, reseller),
		{
			Name: "customers_list", Title: "List your customers", Group: group, Ability: to.ability("partner-customers.viewAny"),
			Description: "The customers you look after: plan, price, status, next renewal and the access you have to their workspace. " +
				"Contact details are not included. Returns {items, next_cursor, total}. Changes nothing.",
			Input:       pagingProps(map[string]mcp.Schema{"search": mcp.String("Text to search for in the name")}),
			Annotations: readOnlyTool,
			Allow:       reseller,
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				page, limit, bad := toolPage(a)
				if bad != nil {
					return *bad, nil
				}
				p, err := partnerFor(ctx, o)
				if err != nil {
					return mcp.Error(err.Error()), nil
				}
				list, _, err := m.ResellerCustomers(ctx, p.ID, 0, 0)
				if err != nil {
					return mcp.Result{}, err
				}
				q := strings.ToLower(strings.TrimSpace(a.String("search")))
				var items []map[string]any
				for _, rc := range list {
					if !o.careFor(ctx).Has(rc.Attribution.ID) {
						continue
					}
					it := customer(ctx, p.ID, rc)
					if q == "" || strings.Contains(strings.ToLower(fmt.Sprint(it["name"])), q) {
						items = append(items, it)
					}
				}
				return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
			},
		},
		{
			Name: "customers_get", Title: "Get a customer", Group: group, Ability: to.ability("partner-customers.viewAny"),
			Description: "One of your customers: plan, price, status, next renewal, scheduled change, payment problems and your " +
				"access to their workspace. Changes nothing.",
			Input:       mcp.Object(map[string]mcp.Schema{"workspace": mcp.String("The customer's workspace key from customers_list")}, "workspace"),
			Annotations: readOnlyTool,
			Allow:       reseller,
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				p, err := partnerFor(ctx, o)
				if err != nil {
					return mcp.Error(err.Error()), nil
				}
				id := strings.TrimSpace(a.String("workspace"))
				at, err := m.AttributionFor(ctx, id)
				if err != nil || at.PartnerID != p.ID || !o.careFor(ctx).Has(at.ID) {
					return mcp.Error(fmt.Sprintf("%q is not one of your customers.", id), "call customers_list for their keys"), nil
				}
				rc := partners.ResellerCustomer{Attribution: at}
				rc.Customer, _ = b.CustomerByTenant(ctx, id)
				rc.Subscription, _ = b.LiveSubscription(ctx, id)
				out := customer(ctx, p.ID, rc)
				if rc.Subscription != nil {
					out["subscription"] = subscriptionItem(subscriptionRow(ctx, b, rc.Subscription))
				}
				return mcp.JSON(out), nil
			},
		},
		onboardingTool(m, o, to, group, partners.Reseller, reseller),
		healthTool(m, o, to, group, partners.Reseller, reseller),
		commissionsTool(m, o, to, group, earns),
		payoutsTool(m, o, to, group, earns),
		statementsTool(m, o, to, group, false, billed),
	})})
}

// ResellerDelegate gives a reseller panel's AI connector the client
// workspaces' tools (filament.MCPDelegate: clients_list and client_<tool>),
// through the access its customers approved: the grant's role, the
// workspace panel's refused screens and the grant's end apply, exactly as
// when it opens their panel. target is the customers' panel (with
// DelegatedAccess); o is what Reseller got. Set Prepare on the result when
// the app resolves the workspace itself (by host).
func ResellerDelegate(target *filament.Panel, m *partners.Manager, o AgentOptions) *filament.MCPDelegate {
	o = o.withDefaults(m)
	return &filament.MCPDelegate{
		Target: target,
		Grants: func(ctx *filament.Context) ([]*filament.Delegation, error) {
			p, err := o.PartnerOf(ctx)
			if err != nil || p.Kind != partners.Reseller {
				return nil, nil
			}
			u := delegateOf(ctx)
			if u.ID == "" {
				return nil, nil
			}
			list, err := m.Delegations(ctx.GoContext(), p.ID, u)
			if err != nil {
				return nil, err
			}
			out := make([]*filament.Delegation, len(list))
			for i, d := range list {
				out[i] = &filament.Delegation{ID: d.GrantID, UserID: d.PartnerID + ":" + d.Delegate.ID, UserName: d.Delegate.Name,
					UserEmail: d.Delegate.Email, OnBehalfOf: d.PartnerName, TenantID: d.TenantID, TenantName: d.TenantName, Role: d.Role,
					ExpiresAt: d.ExpiresAt}
			}
			return out, nil
		},
	}
}

// DistributorTools are a distributor's tools: resellers_list and
// resellers_get (its resellers, as its Resellers screen shows them, without
// contact details) and statements_list (the statements it got and, with
// issued, the ones it sent its resellers), and to add resellers:
// resellers_invite, resellers_invitations_list and
// resellers_invitations_withdraw. o is what Distributor got.
func DistributorTools(m *partners.Manager, o AgentOptions, opts ...ToolOptions) mcp.Provider {
	to := toolOpts(opts)
	o = o.withDefaults(m)
	group := payment.Pick(to.Group, o.NavigationGroup, "Partner program")
	distributor := hasPartner(m, o, partners.Distributor)
	item := func(ctx context.Context, p *partners.Partner) map[string]any {
		r := partnerRow(ctx, m, p, false)
		return map[string]any{"id": p.ID, "name": p.Name, "country": p.Country, "tier": r.TierName, "status": string(p.Status),
			"billing": string(p.Mode()), "applied": r.Applied}
	}
	mine := func(ctx context.Context) (*partners.Partner, *mcp.Result) {
		d, err := partnerFor(ctx, o)
		if err != nil || d.Kind != partners.Distributor {
			r := mcp.Error(errNoPartner.Error())
			return nil, &r
		}
		return d, nil
	}
	return o.limitTools(mcp.Set{Tools: slices.Concat(leadTools(m, o, to, group, partners.Distributor, distributor), salesKitTools(m, o, to, group, partners.Distributor, distributor), marketingTools(m, o, to, group, partners.Distributor, distributor), planTools(m, o, to, group, partners.Distributor, distributor), resellerManageTools(m, o, to, group), resultTools(m, o, to, group, distributor), newsTools(m, o, to, group, distributor), []mcp.Tool{
		onboardingTool(m, o, to, group, partners.Distributor, distributor),
		healthTool(m, o, to, group, partners.Distributor, distributor),
		statementsTool(m, o, to, group, true, distributor),
		{
			Name: "resellers_list", Title: "List your resellers", Group: group, Ability: to.ability("my-resellers.viewAny"),
			Description: "The resellers you supply: tier, status and how they are billed. Contact details are not included. " +
				"Returns {items, next_cursor, total}. Changes nothing.",
			Input:       pagingProps(nil),
			Annotations: readOnlyTool,
			Allow:       distributor,
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				page, limit, bad := toolPage(a)
				if bad != nil {
					return *bad, nil
				}
				d, res := mine(ctx)
				if res != nil {
					return *res, nil
				}
				list, err := o.resellers(toolCtx(ctx), m, d.ID)
				if err != nil {
					return mcp.Result{}, err
				}
				items := make([]map[string]any, 0, len(list))
				for _, p := range list {
					items = append(items, item(ctx, p))
				}
				return listResult(pageOf(items, page, limit), page, limit, len(items)), nil
			},
		},
		{
			Name: "resellers_get", Title: "Get a reseller", Group: group, Ability: to.ability("my-resellers.viewAny"),
			Description: "One of your resellers: tier, status, billing and how many customers it looks after. Changes nothing.",
			Input:       mcp.Object(map[string]mcp.Schema{"id": mcp.String("Reseller id from resellers_list")}, "id"),
			Annotations: readOnlyTool,
			Allow:       distributor,
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				d, res := mine(ctx)
				if res != nil {
					return *res, nil
				}
				p, err := m.Partner(ctx, a.String("id"))
				if err != nil || p.ParentID != d.ID || !o.careFor(ctx).Has(p.ID) {
					return mcp.Error(fmt.Sprintf("%q is not one of your resellers.", a.String("id")), "call resellers_list for their ids"), nil
				}
				out := item(ctx, p)
				_, live, _ := m.Attributions(ctx, partners.AttributionQuery{PartnerID: p.ID, Live: true, PerPage: 1})
				out["customers"] = live
				return mcp.JSON(out), nil
			},
		},
	})})
}

// AgentTools are an agent's tools: referrals_list (the customers it
// referred, with only what the partner may see), commissions_summary (its
// balances, customers, tier and progress to the next tier, as its
// dashboard shows them), and commissions_list and payouts_list (its
// Commissions and Payouts screens). o is what Agent got.
func AgentTools(m *partners.Manager, o AgentOptions, opts ...ToolOptions) mcp.Provider {
	to := toolOpts(opts)
	o = o.withDefaults(m)
	group := payment.Pick(to.Group, o.NavigationGroup, "Partner program")
	agent := hasPartner(m, o, "")
	return o.limitTools(mcp.Set{Tools: slices.Concat(leadTools(m, o, to, group, partners.Agent, hasPartner(m, o, partners.Agent)), salesKitTools(m, o, to, group, partners.Agent, hasPartner(m, o, partners.Agent)), marketingTools(m, o, to, group, partners.Agent, hasPartner(m, o, partners.Agent)), planTools(m, o, to, group, partners.Agent, hasPartner(m, o, partners.Agent)), []mcp.Tool{
		onboardingTool(m, o, to, group, partners.Agent, hasPartner(m, o, partners.Agent)),
		healthTool(m, o, to, group, partners.Agent, hasPartner(m, o, partners.Agent)),
		commissionsTool(m, o, to, group, agent),
		payoutsTool(m, o, to, group, agent),
		{
			Name: "referrals_list", Title: "List your referrals", Group: group, Ability: to.ability("referred-customers.viewAny"),
			Description: "The customers you referred, newest first: plan, status (paying, trial, payment late, no longer yours), " +
				"since when and how they came. Returns {items, next_cursor, total}. Changes nothing.",
			Input:       pagingProps(nil),
			Annotations: readOnlyTool,
			Allow:       agent,
			Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				page, limit, bad := toolPage(a)
				if bad != nil {
					return *bad, nil
				}
				p, err := partnerFor(ctx, o)
				if err != nil {
					return mcp.Error(err.Error()), nil
				}
				list, n, err := o.attributions(toolCtx(ctx), m, partners.AttributionQuery{PartnerID: p.ID, Page: page, PerPage: limit})
				if err != nil {
					return mcp.Result{}, err
				}
				items := make([]map[string]any, 0, len(list))
				for _, at := range list {
					r := referredRow(ctx, m, at)
					it := map[string]any{"id": r.ID, "customer": r.Customer, "plan": r.Plan, "status": r.Status, "since": r.Since, "via": r.Source}
					if r.Until != "" {
						it["until"] = r.Until
					}
					items = append(items, it)
				}
				return listResult(items, page, limit, n), nil
			},
		},
		{
			Name: "commissions_summary", Title: "Commissions summary", Group: group, Ability: to.ability("partner-commissions.viewAny"),
			Description: "Your balances per currency (owed to you and paid out next, on hold until the refund window ends, in " +
				"transit), how many customers you look after, your tier and what the next tier needs. Changes nothing.",
			Annotations: readOnlyTool,
			Allow:       agent,
			Handle: func(ctx context.Context, _ *mcp.Caller, _ mcp.Args) (mcp.Result, error) {
				p, err := partnerFor(ctx, o)
				if err != nil {
					return mcp.Error(err.Error()), nil
				}
				owed, held, transit := map[string]int64{}, map[string]int64{}, map[string]int64{}
				bals, err := m.Balances(ctx, p.ID)
				if err != nil {
					return mcp.Result{}, err
				}
				for _, bl := range bals {
					owed[bl.Currency], held[bl.Currency], transit[bl.Currency] = bl.Payable, bl.Pending, bl.InTransit
				}
				_, live, _ := m.Attributions(ctx, partners.AttributionQuery{PartnerID: p.ID, Live: true, PerPage: 1})
				out := map[string]any{"owed_to_you": moneyMap(owed), "on_hold": moneyMap(held), "in_transit": moneyMap(transit),
					"customers": live, "status": string(p.Status), "tier": nil}
				if t, err := m.Tier(ctx, p.TierID); err == nil {
					out["tier"] = t.Name
				}
				if pr, err := m.Progress(ctx, p.ID); err == nil && pr.Next != nil {
					var lines []map[string]any
					for _, l := range pr.Lines {
						lines = append(lines, map[string]any{"what": l.Label, "progress": l.Text, "met": l.Met})
					}
					out["next_tier"] = map[string]any{"name": pr.Next.Name, "needs": lines}
				}
				return mcp.JSON(out), nil
			},
		},
	})})
}
