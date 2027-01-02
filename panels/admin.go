package panels

import (
	"context"
	"fmt"
	"strconv"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// AdminResources are the business's own affiliate screens.
type AdminResources struct {
	Affiliates  *filament.BaseResource[*AffiliateRow]
	Commissions *filament.BaseResource[*CommissionRow]
	Payouts     *filament.BaseResource[*PayoutRow]
	Codes       *filament.BaseResource[*AdminCodeRow]
	Plans       *filament.BaseResource[*PlanRow]
	Tiers       *filament.BaseResource[*TierRow]
	Campaigns   *filament.BaseResource[*CampaignRow]
	// Products are what affiliates sell, each with its sales kit.
	Products *filament.BaseResource[*ProductRow]
	Program  *filament.BaseResource[*ProgramRow]
	// Agreement is what affiliates accept, one text for all;
	// SignedAgreements is who accepted which version, and SignedPapers the
	// copies signed on paper, to check (nil without affiliates.Options.Signing).
	Agreement        *filament.BaseResource[*AgreementRow]
	SignedAgreements *filament.BaseResource[*SignedAgreementRow]
	SignedPapers     *filament.BaseResource[*SignedPaperRow]
	// Invitations lists invitations (resend, cancel); Attention is what
	// needs staff: applications, invitations expiring, set-up not done.
	Invitations *filament.BaseResource[*InvitationRow]
	Attention   *filament.BaseResource[*AttentionRow]
	Stats       *widgets.StatsOverviewWidget
	// PlanWarning is on the dashboard while affiliates earn nothing because
	// there is no commission plan, for users who may see Attention.
	PlanWarning *widgets.BannerWidget
	// MCP are the screens' AI tools for MCPOptions.Providers:
	// affiliates_list and affiliate_payouts_list, read-only, each listed
	// only to users who may list its screen (CanViewAny).
	MCP mcp.Provider
	// Toolkit are the screens of Options.Toolkit.
	Toolkit ToolkitResources
}

// AffiliateRow is an affiliate with their balances, as the screen lists them.
type AffiliateRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Phone     string `json:"phone,omitempty"`
	Status    string `json:"status"`
	Plan      string `json:"plan,omitempty"`
	Payable   string `json:"payable"`
	Hold      string `json:"hold"`
	Paid      string `json:"paid"`
	Joined    string `json:"joined"`
	status    affiliates.Status
	Invite    bool   `json:"-"`
	InviteURL string `json:"invite_url,omitempty"`
	// Timeline is the affiliate's story, a line each (the record view).
	Timeline string `json:"timeline,omitempty"`
	// Terms says whether they accepted the program's terms.
	Terms string `json:"terms,omitempty"`
	// Address, PaidBy and Account are on their own page only.
	Address string `json:"address,omitempty"`
	PaidBy  string `json:"paid_by,omitempty"`
	Account string `json:"payout_account,omitempty"`
}

// CommissionRow is a commission as the screen lists it.
type CommissionRow struct {
	ID        string `json:"id"`
	Sale      string `json:"sale"`
	Affiliate string `json:"affiliate"`
	Customer  string `json:"customer,omitempty"`
	Amount    string `json:"amount"`
	Net       string `json:"net"`
	Status    string `json:"status"`
	Date      string `json:"date"`
	HoldUntil string `json:"hold_until,omitempty"`
	status    affiliates.CommissionStatus
}

// PayoutRow is a payout as the screen lists it.
type PayoutRow struct {
	ID        string `json:"id"`
	Affiliate string `json:"affiliate"`
	Amount    string `json:"amount"`
	Method    string `json:"method"`
	Reference string `json:"reference,omitempty"`
	Status    string `json:"status"`
	Date      string `json:"date"`
	By        string `json:"by,omitempty"`
}

// Admin adds the business's affiliate screens to a panel: Affiliates
// (applications, invitations, approve, reject, suspend, reactivate,
// terminate, with balances), Commissions (release early, claw back) and
// Payouts (record a payout), Commission plans, Products with their sales kit and Program settings, plus a dashboard of what is owed.
func Admin(p *filament.Panel, m *affiliates.Manager, opts ...Options) AdminResources {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	o = o.withDefaults()
	r := AdminResources{Affiliates: affiliatesResource(m, o), Commissions: commissionsResource(m, o), Payouts: payoutsResource(m, o),
		Codes: codesResource(m, o), Plans: plansResource(m, o), Tiers: tiersResource(m, o), Campaigns: campaignsResource(m, o),
		Products: productsResource(m, o), Program: programResource(m, o), Stats: statsWidget(m, o),
		Invitations: invitationsResource(m, o), Attention: attentionResource(m, o), Agreement: agreementResource(m, o),
		SignedAgreements: signedAgreementsResource(m, o)}
	p.Resource(r.Attention).Resource(r.Invitations).Resource(r.Affiliates).Resource(r.Commissions).Resource(r.Codes).Resource(r.Payouts).
		Resource(r.Plans).Resource(r.Tiers).Resource(r.Campaigns).Resource(r.Products).Resource(r.Program).
		Resource(r.Agreement).Resource(r.SignedAgreements)
	if m.CanSign() {
		r.SignedPapers = signedPapersResource(m, o)
		p.Resource(r.SignedPapers)
	}
	r.PlanWarning = planWarning(m, o, r.Attention)
	p.Widgets(r.PlanWarning, r.Stats)
	r.Toolkit = addToolkitAdmin(p, m, o)
	r.MCP = mcp.Set{Tools: append(adminTools(m, o, r).Tools, toolkitAdminTools(m, o, r.Toolkit)...)}
	return r
}

func planWarning(m *affiliates.Manager, o Options, attention *filament.BaseResource[*AttentionRow]) *widgets.BannerWidget {
	w := widgets.NewBannerWidget("Your affiliates earn nothing yet",
		"There is no commission plan, so their sales earn nothing. Add one under Commission plans and make it the default.").
		Icon("heroicon-exclamation-triangle")
	w.SetID("affiliate-plan-warning")
	w.VisibleWhen(func(ctx *filament.Context) bool {
		if !attention.CanViewAnyRecords(ctx) {
			return false
		}
		missing, err := m.MissingPlan(o.scoped(ctx))
		return err == nil && missing
	})
	return w
}

func statsWidget(m *affiliates.Manager, o Options) *widgets.StatsOverviewWidget {
	return widgets.NewStatsOverviewWidget(func(ctx *filament.Context) []widgets.Stat {
		c := o.scoped(ctx)
		owed, held, paid := map[string]int64{}, map[string]int64{}, map[string]int64{}
		rows, _, err := m.AffiliateBalances(c, affiliates.AffiliateQuery{})
		if err != nil {
			return nil
		}
		for _, r := range rows {
			for _, b := range r.Balances {
				owed[b.Currency] += b.Payable
				held[b.Currency] += b.Hold
				paid[b.Currency] += b.Paid
			}
		}
		_, active, _ := m.Affiliates(c, affiliates.AffiliateQuery{Status: affiliates.Active, PerPage: 1})
		_, pending, _ := m.Affiliates(c, affiliates.AffiliateQuery{Status: affiliates.Pending, PerPage: 1})
		return []widgets.Stat{
			*widgets.NewStat("Owed to affiliates", moneyList(owed)).Description("Payable now").Color("success"),
			*widgets.NewStat("On hold", moneyList(held)).Description("Payable after the hold period"),
			*widgets.NewStat("Paid out", moneyList(paid)),
			*widgets.NewStat("Affiliates", strconv.Itoa(active)).Description(strconv.Itoa(pending) + " waiting for approval").Color("info"),
		}
	}).Span(3).Key("affiliate-stats")
}

func readOnlyList[T any](res *filament.BaseResource[T]) *filament.BaseResource[T] {
	return res.CanEdit(func(*filament.Context, T) bool { return false }).
		CanDelete(func(*filament.Context, T) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
}

var affiliateColors = map[string]string{"Active": "success", "Pending": "warning", "Suspended": "danger", "Rejected": "gray", "Terminated": "gray"}

func titleOf(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]-32*boolInt(s[0] >= 'a' && s[0] <= 'z')) + s[1:]
}

func boolInt(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func affiliatesResource(m *affiliates.Manager, o Options) *filament.BaseResource[*AffiliateRow] {
	res := filament.NewResource[*AffiliateRow]("affiliates").
		ModelName("Affiliate").PluralModelName("Affiliates").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-user-group").NavigationSort(1).
		RecordID(func(a *AffiliateRow) string { return a.ID }).
		CanEdit(func(*filament.Context, *AffiliateRow) bool { return false }).
		CanDelete(func(*filament.Context, *AffiliateRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	is := func(ss ...affiliates.Status) func(*AffiliateRow) bool {
		return func(a *AffiliateRow) bool {
			for _, s := range ss {
				if a.status == s {
					return true
				}
			}
			return false
		}
	}
	act := func(fn func(ctx context.Context, id, by, reason string) error) func(context.Context, *AffiliateRow, map[string]any) error {
		return func(ctx context.Context, a *AffiliateRow, data map[string]any) error {
			return pErr(fn(o.scopedGo(ctx), a.ID, actor(ctx), str(data["reason"])))
		}
	}
	reason := func(f *forms.Form) *forms.Form { return f.Schema(forms.Textarea("reason").Label("Reason")) }
	res.Table(func(t *tables.Table[*AffiliateRow]) *tables.Table[*AffiliateRow] {
		return t.Columns(
			tables.TextColumn[*AffiliateRow]("name").Label("Name").Weight("bold").Searchable(),
			tables.TextColumn[*AffiliateRow]("email").Label("Email").Searchable().Copyable(),
			tables.BadgeColumn[*AffiliateRow]("status").Label("Status").Colors(affiliateColors),
			tables.TextColumn[*AffiliateRow]("payable").Label("Owed"),
			tables.TextColumn[*AffiliateRow]("hold").Label("On hold"),
			tables.TextColumn[*AffiliateRow]("paid").Label("Paid"),
			tables.TextColumn[*AffiliateRow]("joined").Label("Joined"),
		).Filters(tables.SelectFilter("status").Label("Status").Options(map[string]string{
			string(affiliates.Pending): "Pending", string(affiliates.Active): "Active", string(affiliates.Suspended): "Suspended",
			string(affiliates.Rejected): "Rejected", string(affiliates.Terminated): "Terminated"})).Actions(
			tables.ViewAction[*AffiliateRow](),
			tables.Action[*AffiliateRow]("approve").Label("Approve").Icon("heroicon-check").Color("success").Visible(is(affiliates.Pending)).
				Authorize(func(ctx context.Context, _ *AffiliateRow) bool { return o.allow(ctx, "approve") }).
				Handle(act(func(ctx context.Context, id, by, _ string) error { _, err := m.Approve(ctx, id, by); return err })).SuccessMessage("Approved"),
			tables.Action[*AffiliateRow]("reject").Label("Reject").Icon("heroicon-x-mark").Color("danger").Visible(is(affiliates.Pending)).
				Authorize(func(ctx context.Context, _ *AffiliateRow) bool { return o.allow(ctx, "reject") }).
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.Textarea("reason").Label("Reason"),
						forms.Toggle("tell").Label("Tell them why in the email"))
				}).
				Handle(func(ctx context.Context, a *AffiliateRow, data map[string]any) error {
					tell := data["tell"] == true || str(data["tell"]) == "true" || str(data["tell"]) == "1"
					_, err := m.RejectWith(o.scopedGo(ctx), a.ID, actor(ctx), str(data["reason"]), tell)
					return pErr(err)
				}).
				SuccessMessage("Rejected"),
			tables.Action[*AffiliateRow]("suspend").Label("Suspend").Icon("heroicon-pause").Color("danger").Visible(is(affiliates.Active)).
				Authorize(func(ctx context.Context, _ *AffiliateRow) bool { return o.allow(ctx, "suspend") }).
				Form(reason).Handle(act(func(ctx context.Context, id, by, why string) error { _, err := m.Suspend(ctx, id, by, why); return err })).
				SuccessMessage("Suspended"),
			tables.Action[*AffiliateRow]("reactivate").Label("Reactivate").Icon("heroicon-play").Visible(is(affiliates.Suspended)).
				Authorize(func(ctx context.Context, _ *AffiliateRow) bool { return o.allow(ctx, "reactivate") }).
				Handle(act(func(ctx context.Context, id, by, _ string) error { _, err := m.Reactivate(ctx, id, by); return err })).SuccessMessage("Reactivated"),
			tables.Action[*AffiliateRow]("terminate").Label("Terminate").Icon("heroicon-no-symbol").Color("danger").
				Authorize(func(ctx context.Context, _ *AffiliateRow) bool { return o.allow(ctx, "terminate") }).
				Visible(is(affiliates.Active, affiliates.Suspended)).Form(reason).
				Handle(act(func(ctx context.Context, id, by, why string) error {
					_, err := m.Terminate(ctx, id, by, why)
					return err
				})).
				SuccessMessage("Terminated"),
		)
	})
	// "New" invites someone: the invitation link goes to them by email from
	// the app (the affiliates.invited event); it is shown once here too.
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Invite an affiliate").Columns(2).Schema(
			forms.TextInput("name").Label("Name"),
			forms.TextInput("email").Label("Email").Required(),
			forms.Select("plan_id").Label("Commission plan").OptionsUsing(planOptions(m, o)),
			forms.Textarea("note").Label("Personal note (shown in the email and on the join page)"),
		))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		status := infolists.BadgeEntry("status").Colors(affiliateColors)
		status.Label("Status")
		return i.Schema(
			infolists.Section("Affiliate").Columns(3).Schema(
				infolists.TextEntry("name").Label("Name").Weight("bold"), status, infolists.TextEntry("joined").Label("Joined"),
				infolists.TextEntry("email").Label("Email").Copyable(), infolists.TextEntry("phone").Label("Phone").Copyable(),
				infolists.TextEntry("address").Label("Address"), infolists.TextEntry("terms").Label("Agreement"),
			),
			infolists.Section("Payment").Columns(3).Schema(
				infolists.TextEntry("payable").Label("Owed"), infolists.TextEntry("hold").Label("On hold"), infolists.TextEntry("paid").Label("Paid"),
				infolists.TextEntry("paid_by").Label("Paid by"), infolists.TextEntry("payout_account").Label("Account details").Copyable(),
			),
			infolists.Section("History").Schema(infolists.TextEntry("timeline").Label("")),
		)
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		_, _, err := m.Invite(o.scoped(ctx), affiliates.InviteRequest{Email: str(data["email"]), Name: str(data["name"]),
			PlanID: str(data["plan_id"]), Note: str(data["note"]), By: actor(ctx.GoContext())})
		if err != nil {
			return fieldErr("email", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*AffiliateRow, int, error) {
		return listAffiliates(ctx, m, o, search, affiliates.Status(filters["status"]), page, perPage)
	})
	res.OnFind(func(ctx *filament.Context, id string) (*AffiliateRow, error) {
		c := o.scoped(ctx)
		a, err := m.Affiliate(c, id)
		if err != nil {
			return nil, fmt.Errorf("record not found")
		}
		bals, _ := m.Balances(c, a.ID)
		r := affiliateRow(a, bals)
		r.Timeline = timelineText(c, m, a.ID)
		r.Address, r.PaidBy, r.Account = a.Profile.Place(), o.methodLabel(a.Payout.Method), a.Payout.Details["account"]
		switch {
		case a.TermsVersion > 0 && !m.NeedsTerms(c, a):
			r.Terms = "Accepted " + a.TermsAcceptedAt.Format("2 Jan 2006")
		case a.TermsVersion > 0:
			r.Terms = "Accepted an older version"
		case m.NeedsTerms(c, a):
			r.Terms = "Not accepted: earnings wait"
		}
		return r, nil
	})
	return res
}

func planOptions(m *affiliates.Manager, o Options) forms.OptionsFunc {
	return func(ctx context.Context) []forms.Option {
		out := []forms.Option{{Value: "", Label: "Default plan"}}
		plans, err := m.Plans(o.scopedGo(ctx))
		if err == nil {
			for _, p := range plans {
				out = append(out, forms.Option{Value: p.ID, Label: p.Name})
			}
		}
		return out
	}
}

func affiliateRow(a *affiliates.Affiliate, bals []affiliates.Balance) *AffiliateRow {
	r := &AffiliateRow{ID: a.ID, Name: a.Name, Email: a.Email, Phone: a.Profile.Phone, Status: titleOf(string(a.Status)), Plan: a.PlanID,
		Joined: day(a.CreatedAt), status: a.Status}
	pay, hold, paid := map[string]int64{}, map[string]int64{}, map[string]int64{}
	for _, b := range bals {
		pay[b.Currency], hold[b.Currency], paid[b.Currency] = b.Payable, b.Hold, b.Paid
	}
	r.Payable, r.Hold, r.Paid = moneyList(pay), moneyList(hold), moneyList(paid)
	return r
}

var commissionColors = map[string]string{"Pending": "warning", "Payable": "info", "Paid": "success", "Voided": "gray", "Reversed": "danger"}

func commissionsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*CommissionRow] {
	res := readOnlyList(filament.NewResource[*CommissionRow]("affiliate-commissions").
		ModelName("Commission").PluralModelName("Commissions").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-banknotes").NavigationSort(2).
		RecordID(func(c *CommissionRow) string { return c.ID }).
		CanCreate(func(*filament.Context) bool { return false }))
	res.Table(func(t *tables.Table[*CommissionRow]) *tables.Table[*CommissionRow] {
		return t.Columns(
			tables.TextColumn[*CommissionRow]("sale").Label("Sale").Weight("bold").Searchable(),
			tables.TextColumn[*CommissionRow]("affiliate").Label("Affiliate"),
			tables.TextColumn[*CommissionRow]("customer").Label("Customer"),
			tables.TextColumn[*CommissionRow]("amount").Label("Earned"),
			tables.TextColumn[*CommissionRow]("net").Label("After returns"),
			tables.BadgeColumn[*CommissionRow]("status").Label("Status").Colors(commissionColors),
			tables.TextColumn[*CommissionRow]("hold_until").Label("Payable on"),
			tables.TextColumn[*CommissionRow]("date").Label("Date"),
		).Filters(tables.SelectFilter("status").Label("Status").Options(map[string]string{
			string(affiliates.CommissionPending): "Pending", string(affiliates.CommissionPayable): "Payable", string(affiliates.CommissionPaid): "Paid",
			string(affiliates.CommissionVoided): "Voided", string(affiliates.CommissionReversed): "Reversed"})).Actions(
			tables.Action[*CommissionRow]("release").Label("Make payable now").Icon("heroicon-forward").
				Authorize(func(ctx context.Context, _ *CommissionRow) bool { return o.allow(ctx, "release") }).
				Visible(func(c *CommissionRow) bool { return c.status == affiliates.CommissionPending }).
				Handle(func(ctx context.Context, c *CommissionRow, _ map[string]any) error {
					_, err := m.MakePayable(o.scopedGo(ctx), c.ID)
					return pErr(err)
				}).SuccessMessage("Released"),
			tables.Action[*CommissionRow]("clawback").Label("Claw back").Icon("heroicon-arrow-uturn-left").Color("danger").
				Authorize(func(ctx context.Context, _ *CommissionRow) bool { return o.allow(ctx, "clawback") }).
				Visible(func(c *CommissionRow) bool {
					return c.status == affiliates.CommissionPending || c.status == affiliates.CommissionPayable || c.status == affiliates.CommissionPaid
				}).
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.TextInput("amount").Label("Amount").Required(), forms.Textarea("reason").Label("Reason").Required())
				}).
				Handle(func(ctx context.Context, c *CommissionRow, data map[string]any) error {
					n, err := amount(data["amount"])
					if err != nil {
						return &forms.ValidationError{Errors: map[string]string{"amount": err.Error()}}
					}
					_, err = m.Clawback(o.scopedGo(ctx), c.ID, n, str(data["reason"]), actor(ctx))
					return pErr(err)
				}).SuccessMessage("Clawed back"),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*CommissionRow, int, error) {
		c := o.scoped(ctx)
		list, n, err := m.Commissions(c, affiliates.CommissionQuery{Status: affiliates.CommissionStatus(filters["status"]), Search: search,
			Page: page, PerPage: perPage})
		if err != nil {
			return nil, 0, err
		}
		names := map[string]string{}
		out := make([]*CommissionRow, len(list))
		for i, cm := range list {
			if _, ok := names[cm.AffiliateID]; !ok {
				if a, err := m.Affiliate(c, cm.AffiliateID); err == nil {
					names[cm.AffiliateID] = a.Name
				}
			}
			out[i] = commissionRow(cm, names[cm.AffiliateID])
		}
		return out, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*CommissionRow, error) {
		c := o.scoped(ctx)
		cm, err := m.Commission(c, id)
		if err != nil {
			return nil, fmt.Errorf("record not found")
		}
		name := ""
		if a, err := m.Affiliate(c, cm.AffiliateID); err == nil {
			name = a.Name
		}
		return commissionRow(cm, name), nil
	})
	return res
}

func commissionRow(c *affiliates.Commission, affiliate string) *CommissionRow {
	r := &CommissionRow{ID: c.ID, Sale: c.SaleRef, Affiliate: affiliate, Customer: c.CustomerLabel, Amount: payment.FormatMoney(c.Amount, c.Currency),
		Net: payment.FormatMoney(c.Net(), c.Currency), Status: titleOf(string(c.Status)), Date: day(c.SaleAt), status: c.Status}
	if c.Status == affiliates.CommissionPending {
		r.HoldUntil = day(c.HoldUntil)
	}
	return r
}

func payoutsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*PayoutRow] {
	res := readOnlyList(filament.NewResource[*PayoutRow]("affiliate-payouts").
		ModelName("Payout").PluralModelName("Payouts").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-arrow-up-tray").NavigationSort(3).
		RecordID(func(p *PayoutRow) string { return p.ID }))
	res.Table(func(t *tables.Table[*PayoutRow]) *tables.Table[*PayoutRow] {
		return t.Columns(
			tables.TextColumn[*PayoutRow]("date").Label("Date"),
			tables.TextColumn[*PayoutRow]("affiliate").Label("Affiliate").Weight("bold"),
			tables.TextColumn[*PayoutRow]("amount").Label("Amount"),
			tables.TextColumn[*PayoutRow]("method").Label("Method"),
			tables.TextColumn[*PayoutRow]("reference").Label("Reference"),
			tables.BadgeColumn[*PayoutRow]("status").Label("Status").Colors(map[string]string{"Recorded": "success", "Paid": "success",
				"Processing": "info", "Pending": "warning", "Failed": "danger", "Returned": "danger", "Canceled": "gray"}),
		)
	})
	// "New" records a payout made outside the engine; the app posts it in
	// its books from the affiliates.payout.recorded event.
	res.Form(func(f *forms.Form) *forms.Form {
		fields := []forms.Component{
			forms.Select("affiliate_id").Label("Affiliate").Required().OptionsUsing(payableOptions(m, o)),
			forms.TextInput("amount").Label("Amount").Required(),
			forms.TextInput("currency").Label("Currency").HelperText("Blank: the program's currency"),
			forms.Select("method").Label("Method").Required().Default("bank_transfer").Options(o.payoutMethods()),
		}
		if o.PayoutAccounts != nil {
			fields = append(fields, forms.Select("account").Label("Account").OptionsUsing(o.PayoutAccounts))
		}
		fields = append(fields,
			forms.TextInput("reference").Label("Reference"),
			forms.Textarea("note").Label("Note"),
		)
		return f.Schema(forms.Section("Record a payout").Columns(2).Schema(fields...))
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		c := o.scoped(ctx)
		n, err := amount(data["amount"])
		if err != nil {
			return &forms.ValidationError{Errors: map[string]string{"amount": err.Error()}}
		}
		cur := str(data["currency"])
		if cur == "" {
			if prog, err := m.Program(c); err == nil {
				cur = prog.Currency
			}
		}
		_, err = m.RecordPayout(c, affiliates.PayoutRequest{AffiliateID: str(data["affiliate_id"]), Amount: n, Currency: cur,
			Method: str(data["method"]), Reference: str(data["reference"]), Note: str(data["note"]), By: actor(ctx.GoContext())})
		if err != nil {
			return fieldErr("amount", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*PayoutRow, int, error) {
		return listPayouts(ctx, m, o, "", page, perPage)
	})
	res.OnFind(func(ctx *filament.Context, id string) (*PayoutRow, error) {
		c := o.scoped(ctx)
		p, err := m.Payout(c, id)
		if err != nil {
			return nil, fmt.Errorf("record not found")
		}
		name := ""
		if a, err := m.Affiliate(c, p.AffiliateID); err == nil {
			name = a.Name
		}
		return payoutRow(p, name), nil
	})
	return res
}

func payableOptions(m *affiliates.Manager, o Options) forms.OptionsFunc {
	return func(ctx context.Context) []forms.Option {
		var out []forms.Option
		rows, _, err := m.AffiliateBalances(o.scopedGo(ctx), affiliates.AffiliateQuery{})
		if err != nil {
			return out
		}
		for _, r := range rows {
			if r.Affiliate.Status == affiliates.Pending || r.Affiliate.Status == affiliates.Rejected {
				continue
			}
			label := r.Affiliate.Name
			for _, b := range r.Balances {
				if b.Payable > 0 {
					label += " · owed " + payment.FormatMoney(b.Payable, b.Currency)
				}
			}
			out = append(out, forms.Option{Value: r.Affiliate.ID, Label: label})
		}
		return out
	}
}

func payoutRow(p *affiliates.Payout, affiliate string) *PayoutRow {
	return &PayoutRow{ID: p.ID, Affiliate: affiliate, Amount: payment.FormatMoney(p.Amount, p.Currency), Method: p.Method, Reference: p.Reference,
		Status: titleOf(p.Status), Date: day(p.PaidAt), By: p.By}
}

// AdminCodeRow is a referral code of any affiliate.
type AdminCodeRow struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	Affiliate string `json:"affiliate"`
	Label     string `json:"label,omitempty"`
	Link      string `json:"link"`
	Clicks    int    `json:"clicks"`
	Signups   int    `json:"signups"`
	State     string `json:"state"`
	active    bool
}

func codesResource(m *affiliates.Manager, o Options) *filament.BaseResource[*AdminCodeRow] {
	res := filament.NewResource[*AdminCodeRow]("affiliate-codes").
		ModelName("Referral code").PluralModelName("Referral codes").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-qr-code").NavigationSort(2).
		RecordID(func(c *AdminCodeRow) string { return c.ID }).
		CanEdit(func(*filament.Context, *AdminCodeRow) bool { return false }).
		CanDelete(func(*filament.Context, *AdminCodeRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	toggle := func(on bool) func(context.Context, *AdminCodeRow, map[string]any) error {
		return func(ctx context.Context, c *AdminCodeRow, _ map[string]any) error {
			_, err := m.SetCodeActive(o.scopedGo(ctx), c.ID, on)
			return pErr(err)
		}
	}
	res.Table(func(t *tables.Table[*AdminCodeRow]) *tables.Table[*AdminCodeRow] {
		return t.Columns(
			tables.TextColumn[*AdminCodeRow]("code").Label("Code").Weight("bold").Searchable().Copyable(),
			tables.TextColumn[*AdminCodeRow]("affiliate").Label("Affiliate"),
			tables.TextColumn[*AdminCodeRow]("label").Label("Label"),
			tables.TextColumn[*AdminCodeRow]("clicks").Label("Clicks"),
			tables.TextColumn[*AdminCodeRow]("signups").Label("Sign-ups"),
			tables.BadgeColumn[*AdminCodeRow]("state").Label("State").Colors(map[string]string{"Active": "success", "Off": "gray"}),
		).Actions(
			tables.Action[*AdminCodeRow]("off").Label("Turn off").Icon("heroicon-pause").Visible(func(c *AdminCodeRow) bool { return c.active }).
				Handle(toggle(false)).SuccessMessage("Turned off"),
			tables.Action[*AdminCodeRow]("on").Label("Turn on").Icon("heroicon-play").Visible(func(c *AdminCodeRow) bool { return !c.active }).
				Handle(toggle(true)).SuccessMessage("Turned on"),
		)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("New referral code").Columns(2).Schema(
			forms.Select("affiliate_id").Label("Affiliate").Required().OptionsUsing(activeOptions(m, o)),
			forms.TextInput("code").Label("Code").HelperText("Blank: one is made from the affiliate's name."),
			forms.TextInput("label").Label("Label"),
		))
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		if _, err := m.CreateCode(o.scoped(ctx), str(data["affiliate_id"]), str(data["code"]), str(data["label"])); err != nil {
			return fieldErr("code", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*AdminCodeRow, int, error) {
		c := o.scoped(ctx)
		list, n, err := m.Codes(c, "", page, perPage)
		if err != nil {
			return nil, 0, err
		}
		names := map[string]string{}
		out := make([]*AdminCodeRow, len(list))
		for i, cd := range list {
			if _, ok := names[cd.AffiliateID]; !ok {
				if a, err := m.Affiliate(c, cd.AffiliateID); err == nil {
					names[cd.AffiliateID] = a.Name
				}
			}
			out[i] = &AdminCodeRow{ID: cd.ID, Code: cd.Code, Affiliate: names[cd.AffiliateID], Label: cd.Label, Link: m.CodeLink(cd),
				Clicks: cd.Clicks, Signups: cd.Signups, State: map[bool]string{true: "Active", false: "Off"}[cd.Active], active: cd.Active}
		}
		return out, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*AdminCodeRow, error) {
		rows, _, err := m.Codes(o.scoped(ctx), "", 1, 1000)
		if err != nil {
			return nil, err
		}
		for _, cd := range rows {
			if cd.ID == id {
				return &AdminCodeRow{ID: cd.ID, Code: cd.Code, Label: cd.Label, Link: m.CodeLink(cd), Clicks: cd.Clicks, Signups: cd.Signups,
					State: map[bool]string{true: "Active", false: "Off"}[cd.Active], active: cd.Active}, nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})
	return res
}

func activeOptions(m *affiliates.Manager, o Options) forms.OptionsFunc {
	return func(ctx context.Context) []forms.Option {
		var out []forms.Option
		list, _, err := m.Affiliates(o.scopedGo(ctx), affiliates.AffiliateQuery{Status: affiliates.Active})
		if err != nil {
			return out
		}
		for _, a := range list {
			out = append(out, forms.Option{Value: a.ID, Label: a.Name})
		}
		return out
	}
}

// listAffiliates is the Affiliates screen's query: affiliates with their
// balances, by status and search.
func listAffiliates(ctx *filament.Context, m *affiliates.Manager, o Options, search string, status affiliates.Status, page, perPage int) ([]*AffiliateRow, int, error) {
	rows, n, err := m.AffiliateBalances(o.scoped(ctx), affiliates.AffiliateQuery{Status: status, Search: search, Page: page, PerPage: perPage})
	if err != nil {
		return nil, 0, err
	}
	out := make([]*AffiliateRow, len(rows))
	for i, r := range rows {
		out[i] = affiliateRow(r.Affiliate, r.Balances)
	}
	return out, n, nil
}

// listPayouts is the Payouts screen's query, of one affiliate or ("") all.
func listPayouts(ctx *filament.Context, m *affiliates.Manager, o Options, affiliateID string, page, perPage int) ([]*PayoutRow, int, error) {
	c := o.scoped(ctx)
	list, n, err := m.Payouts(c, affiliateID, page, perPage)
	if err != nil {
		return nil, 0, err
	}
	names := map[string]string{}
	out := make([]*PayoutRow, len(list))
	for i, p := range list {
		if _, ok := names[p.AffiliateID]; !ok {
			if a, err := m.Affiliate(c, p.AffiliateID); err == nil {
				names[p.AffiliateID] = a.Name
			}
		}
		out[i] = payoutRow(p, names[p.AffiliateID])
	}
	return out, n, nil
}
