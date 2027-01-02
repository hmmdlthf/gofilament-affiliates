package panels

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
	"github.com/hmmdlthf/golaravel/pkg/session"
)

// PortalOptions configure the affiliates' own panel.
type PortalOptions struct {
	Options
	// SendResetLink mails a password reset link to an affiliate. Without it
	// the forgot-password screen is off.
	SendResetLink func(ctx *filament.Context, a *affiliates.Affiliate, link string) error
	// Registration turns on the panel's sign-up screen, offered only while
	// the program is open to applications. New affiliates are applications until the business approves
	// them, and see only their status until then.
	Registration bool
	// Sessions, when set, runs the web sign-in on golaravel sessions
	// (Panel.Sessions); without it only the token API signs in.
	Sessions *session.Manager
	// ShareMessage goes with a referral link when it is shared.
	ShareMessage string
	// ShareText is the referral links widget's description.
	ShareText string
	// ProfileSteps asks for what is missing on a page of steps (phone,
	// address, how they are paid, the agreement), with a notice on the
	// dashboard until it is complete, in place of the Getting started list.
	// The Flutter app needs an AdminPage with the id ProfileStepsID whose
	// builder is SetupChecklistPage.
	ProfileSteps bool
}

// PortalResources are an affiliate's own screens.
type PortalResources struct {
	// GettingStarted is the affiliate's checklist (nil with
	// PortalOptions.ProfileSteps, which is then in ProfileSteps); Terms
	// shows the agreement, to sign or to accept.
	GettingStarted *filament.BaseResource[*StepRow]
	ProfileSteps   *filament.SetupChecklist
	Terms          *filament.BaseResource[*TermsRow]
	Codes          *filament.BaseResource[*CodeRow]
	Customers      *filament.BaseResource[*CustomerRow]
	Commissions    *filament.BaseResource[*CommissionRow]
	Payouts        *filament.BaseResource[*PayoutRow]
	Statement      *filament.BaseResource[*StatementRow]
	Profile        *filament.BaseResource[*ProfileRow]
	// Toolkit has the sales kit (every product's presentations, links,
	// downloads and texts, with the affiliate's code already in them) and the
	// screens of Options.Toolkit.
	Toolkit ToolkitScreens
	Stats   *widgets.StatsOverviewWidget
	Share   *widgets.ShareWidget
	// User loads a signed-in affiliate by id (the panel's user id), e.g.
	// for MCPOptions.User; suspended, rejected and terminated affiliates
	// are refused.
	User func(ctx *filament.Context, id string) (auth.Authenticatable, error)
	// MCP are the portal's AI tools for MCPOptions.Providers: links_list,
	// referrals_list, earnings_summary and link_create.
	MCP mcp.Provider
}

// CodeRow is a referral code.
type CodeRow struct {
	ID      string `json:"id"`
	Code    string `json:"code"`
	Link    string `json:"link"`
	Label   string `json:"label,omitempty"`
	Clicks  int    `json:"clicks"`
	Signups int    `json:"signups"`
	State   string `json:"state"`
	active  bool
}

// CustomerRow is a customer, with only what the affiliate may see.
type CustomerRow struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Since    string `json:"since"`
	Source   string `json:"source"`
	Sales    int    `json:"sales"`
	Earned   string `json:"earned"`
}

// StatementRow is a line of the statement.
type StatementRow struct {
	ID          string `json:"id"`
	Date        string `json:"date"`
	Description string `json:"description"`
	Amount      string `json:"amount"`
	Balance     string `json:"balance"`
}

// ProfileRow is the affiliate's own record.
type ProfileRow struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Status        string `json:"status"`
	Phone         string `json:"phone,omitempty"`
	Address       string `json:"address,omitempty"`
	Country       string `json:"country,omitempty"`
	Company       string `json:"company,omitempty"`
	Website       string `json:"website,omitempty"`
	About         string `json:"about,omitempty"`
	PayoutMethod  string `json:"payout_method,omitempty"`
	PayoutAccount string `json:"payout_account,omitempty"`
	noWeekly      bool
	active        bool
	// PaidBy is the payout method in words.
	PaidBy string `json:"paid_by,omitempty"`
}

var errNotAffiliate = errors.New("you are not an affiliate of this program, or your account is not active")

// Portal turns a panel into the affiliates' own portal. It signs affiliates
// in with the module's credentials (an email and a password), so the app
// needs no user table for them, and adds their screens: a dashboard of
// balances with their referral links (copy, share, QR), Codes, Customers,
// Commissions, Payouts, Statement, a Sales kit (each product's presentations,
// links and texts with their code in them) and Profile with payout details. The
// tenant is the panel's tenant (or Options.TenantOf), so one panel serves
// every tenant's affiliates by host; BrandUsing gives it each shop's brand.
func Portal(p *filament.Panel, m *affiliates.Manager, opts ...PortalOptions) PortalResources {
	var o PortalOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	o.Options = o.Options.withDefaults()
	if o.NavigationGroup == "Affiliates" {
		o.NavigationGroup = "My affiliate account"
	}
	user := portalUser
	p.AuthValidator(func(ctx *filament.Context, username, password string) (auth.Authenticatable, string, error) {
		a, err := m.CheckCredentials(o.scoped(ctx), username, password)
		if err != nil {
			return nil, "", err
		}
		return user(a), m.AccessToken(a), nil
	})
	p.TokenValidator(func(ctx *filament.Context, token string) (auth.Authenticatable, error) {
		a, err := m.AffiliateByToken(o.scoped(ctx), token)
		if err != nil {
			return nil, err
		}
		return user(a), nil
	})
	if o.Sessions != nil {
		p.Sessions(o.Sessions, func(ctx *filament.Context, id string) (auth.Authenticatable, error) {
			return loadPortalUser(ctx, m, o.Options, id)
		})
	}
	self := func(ctx *filament.Context, u auth.Authenticatable) (*affiliates.Affiliate, error) {
		return m.Affiliate(o.scoped(ctx), u.GetAuthIdentifier())
	}
	acc := filament.Accounts{
		Profile: func(ctx *filament.Context, u auth.Authenticatable) (string, string, error) {
			a, err := self(ctx, u)
			if err != nil {
				return "", "", err
			}
			return a.Name, a.Email, nil
		},
		UpdateProfile: func(ctx *filament.Context, u auth.Authenticatable, name, email string) error {
			a, err := self(ctx, u)
			if err != nil {
				return err
			}
			if email != a.Email {
				return &forms.ValidationError{Errors: map[string]string{"email": "Ask the business to change your email address."}}
			}
			_, err = m.UpdateProfile(o.scoped(ctx), a.ID, name, a.Profile)
			return pErr(err)
		},
		PasswordHash: func(ctx *filament.Context, u auth.Authenticatable) (string, error) {
			return m.PasswordHash(o.scoped(ctx), u.GetAuthIdentifier())
		},
		UpdatePassword: func(ctx *filament.Context, u auth.Authenticatable, newHash string) error {
			return pErr(m.SetPasswordHash(o.scoped(ctx), u.GetAuthIdentifier(), newHash))
		},
		FindByEmail: func(ctx *filament.Context, email string) (auth.Authenticatable, error) {
			a, err := m.AffiliateByEmail(o.scoped(ctx), email)
			if err != nil {
				return nil, err
			}
			return user(a), nil
		},
	}
	if o.SendResetLink != nil {
		acc.SendResetLink = func(ctx *filament.Context, u auth.Authenticatable, _, link string) error {
			a, err := self(ctx, u)
			if err != nil {
				return err
			}
			return o.SendResetLink(ctx, a, link)
		}
	}
	if o.Registration {
		acc.Register = func(ctx *filament.Context, name, email, passwordHash string) (auth.Authenticatable, error) {
			a, err := m.Apply(o.scoped(ctx), affiliates.ApplyRequest{Name: name, Email: email, PasswordHash: passwordHash})
			if errors.Is(err, affiliates.ErrDuplicate) {
				return nil, filament.ErrEmailTaken
			}
			if err != nil {
				return nil, fieldErr("email", err)
			}
			return user(a), nil
		}
		p.RegistrationUsing(func(ctx *filament.Context) bool {
			prog, err := m.Program(o.scoped(ctx))
			return err == nil && prog.JoinMode != affiliates.JoinInvite
		})
	}
	p.Accounts(acc).Login().Profile()
	if acc.SendResetLink != nil {
		p.PasswordReset()
	}

	r := PortalResources{Codes: myCodes(m, o), Customers: myCustomers(m, o), Commissions: myCommissions(m, o), Payouts: myPayouts(m, o),
		Statement: myStatement(m, o), Profile: myProfile(m, o), Stats: myStats(m, o), Share: myShare(m, o)}
	r.Terms = myTerms(m, o)
	if o.ProfileSteps {
		r.ProfileSteps = profileSteps(m, o)
		p.Page(r.ProfileSteps)
		p.Widgets(r.ProfileSteps.Widget().Text("You can share your links already. We need these details to reach you and to pay you."))
	} else {
		r.GettingStarted = myGettingStarted(m, o)
		p.Resource(r.GettingStarted)
	}
	p.Resource(r.Terms).Resource(r.Codes).Resource(r.Customers).Resource(r.Commissions).Resource(r.Payouts).Resource(r.Statement).Resource(r.Profile)
	p.Widgets(r.Stats, r.Share)
	r.Toolkit = addToolkit(p, m, o)
	r.User = func(ctx *filament.Context, id string) (auth.Authenticatable, error) {
		return loadPortalUser(ctx, m, o.Options, id)
	}
	r.MCP = mcp.Set{Tools: append(portalTools(m, o.Options).Tools, toolkitTools(m, o, r.Toolkit)...)}
	return r
}

// me is the signed-in affiliate; most screens need an active one.
func me(ctx *filament.Context, m *affiliates.Manager, o Options, active bool) (*affiliates.Affiliate, error) {
	if ctx.User() == nil {
		return nil, errNotAffiliate
	}
	a, err := m.Affiliate(o.scoped(ctx), ctx.User().GetAuthIdentifier())
	if err != nil || (active && a.Status != affiliates.Active) {
		return nil, errNotAffiliate
	}
	return a, nil
}

func ownOnly[T any](res *filament.BaseResource[T]) *filament.BaseResource[T] {
	return readOnlyList(res.CanCreate(func(*filament.Context) bool { return false }))
}

func myStats(m *affiliates.Manager, o PortalOptions) *widgets.StatsOverviewWidget {
	return widgets.NewStatsOverviewWidget(func(ctx *filament.Context) []widgets.Stat {
		a, err := me(ctx, m, o.Options, false)
		if err != nil {
			return nil
		}
		status := *widgets.NewStat("Account", titleOf(string(a.Status))).Color("info")
		if a.Status != affiliates.Active {
			return []widgets.Stat{*status.Description("Your account is not active yet")}
		}
		c := o.scoped(ctx)
		owed, held, paid := map[string]int64{}, map[string]int64{}, map[string]int64{}
		if bals, err := m.Balances(c, a.ID); err == nil {
			for _, b := range bals {
				owed[b.Currency], held[b.Currency], paid[b.Currency] = b.Payable, b.Hold, b.Paid
			}
		}
		_, customers, _ := m.Customers(c, a.ID, 1, 1)
		stats := []widgets.Stat{
			*widgets.NewStat("Owed to you", moneyList(owed)).Description("Paid out when it reaches the threshold").Color("success"),
			*widgets.NewStat("On hold", moneyList(held)).Description("Payable after the hold period"),
			*widgets.NewStat("Paid to you", moneyList(paid)),
			*widgets.NewStat("Customers", strconv.Itoa(customers)).Description("Customers you referred"),
		}
		if a.TierName != "" {
			stats = append(stats, *widgets.NewStat("Tier", a.TierName).Color("info"))
		}
		return stats
	}).Span(3).Key("affiliate-stats")
}

func myShare(m *affiliates.Manager, o PortalOptions) *widgets.ShareWidget {
	return widgets.NewShareWidget("Your referral links").
		Description(pickText(o.ShareText, "Share a link or show the code at the counter; customers who buy are credited to you.")).
		EmptyText("Create a code to share it here.").
		Items(func(ctx *filament.Context) []widgets.ShareItem {
			a, err := me(ctx, m, o.Options, true)
			if err != nil {
				return nil
			}
			codes, _, err := m.Codes(o.scoped(ctx), a.ID, 1, 100)
			if err != nil {
				return nil
			}
			var out []widgets.ShareItem
			for _, c := range codes {
				// a campaign's link is shared on Campaigns
				if c.Active && !(o.Toolkit != nil && strings.HasPrefix(c.Label, campaignLabel)) {
					out = append(out, widgets.ShareItem{Label: pickText(c.Label, c.Code), URL: m.CodeLink(c), Message: o.ShareMessage,
						Subtitle: fmt.Sprintf("%s · %d clicks · %d sign-ups", c.Code, c.Clicks, c.Signups)})
				}
			}
			return out
		}).Span(3).Key("affiliate-share")
}

func pickText(vals ...string) string { return payment.Pick(vals...) }

func myCodes(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*CodeRow] {
	res := filament.NewResource[*CodeRow]("my-codes").
		ModelName("Referral code").PluralModelName("Referral codes").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-link").NavigationSort(2).
		RecordID(func(c *CodeRow) string { return c.ID }).
		CanEdit(func(*filament.Context, *CodeRow) bool { return false }).
		CanDelete(func(*filament.Context, *CodeRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	toggle := func(on bool) func(context.Context, *CodeRow, map[string]any) error {
		return func(ctx context.Context, c *CodeRow, _ map[string]any) error {
			fc := filament.FromContext(ctx)
			if fc == nil {
				return errNotAffiliate
			}
			a, err := me(fc, m, o.Options, true)
			if err != nil {
				return err
			}
			code, err := m.CodeByValue(o.scoped(fc), c.Code)
			if err != nil || code.AffiliateID != a.ID {
				return errNotAffiliate
			}
			_, err = m.SetCodeActive(o.scoped(fc), code.ID, on)
			return pErr(err)
		}
	}
	res.Table(func(t *tables.Table[*CodeRow]) *tables.Table[*CodeRow] {
		return t.Columns(
			tables.TextColumn[*CodeRow]("code").Label("Code").Weight("bold").Copyable(),
			tables.TextColumn[*CodeRow]("link").Label("Share link").Copyable(),
			tables.TextColumn[*CodeRow]("label").Label("Label"),
			tables.TextColumn[*CodeRow]("clicks").Label("Clicks"),
			tables.TextColumn[*CodeRow]("signups").Label("Sign-ups"),
			tables.BadgeColumn[*CodeRow]("state").Label("State").Colors(map[string]string{"Active": "success", "Off": "gray"}),
		).Actions(
			tables.Action[*CodeRow]("off").Label("Turn off").Icon("heroicon-pause").Visible(func(c *CodeRow) bool { return c.active }).
				Handle(toggle(false)).SuccessMessage("Turned off"),
			tables.Action[*CodeRow]("on").Label("Turn on").Icon("heroicon-play").Visible(func(c *CodeRow) bool { return !c.active }).
				Handle(toggle(true)).SuccessMessage("Turned on"),
		)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("New referral code").Columns(2).Schema(
			forms.TextInput("code").Label("Code").HelperText("3–32 letters, digits, - and _. Blank: one is made for you."),
			forms.TextInput("label").Label("Label").HelperText("Where you use it, e.g. Market stall"),
		))
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return err
		}
		if _, err := m.CreateCode(o.scoped(ctx), a.ID, str(data["code"]), str(data["label"])); err != nil {
			return fieldErr("code", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*CodeRow, int, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, 0, nil
		}
		return listCodes(ctx, m, o.Options, a, page, perPage)
	})
	res.OnFind(func(ctx *filament.Context, id string) (*CodeRow, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, fmt.Errorf("record not found")
		}
		list, _, err := m.Codes(o.scoped(ctx), a.ID, 1, 200)
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			if c.ID == id {
				return codeRow(m, c), nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})
	return res
}

func myCustomers(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*CustomerRow] {
	res := ownOnly(filament.NewResource[*CustomerRow]("my-customers").
		ModelName("Customer").PluralModelName("Customers").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-users").NavigationSort(3).
		RecordID(func(c *CustomerRow) string { return c.ID }))
	res.Table(func(t *tables.Table[*CustomerRow]) *tables.Table[*CustomerRow] {
		return t.Columns(
			tables.TextColumn[*CustomerRow]("customer").Label("Customer").Weight("bold"),
			tables.TextColumn[*CustomerRow]("since").Label("Since"),
			tables.TextColumn[*CustomerRow]("source").Label("Came by"),
			tables.TextColumn[*CustomerRow]("sales").Label("Purchases"),
			tables.TextColumn[*CustomerRow]("earned").Label("You earned"),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*CustomerRow, int, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, 0, nil
		}
		return listCustomers(ctx, m, o.Options, a, page, perPage)
	})
	return res
}

func myCommissions(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*CommissionRow] {
	res := ownOnly(filament.NewResource[*CommissionRow]("my-commissions").
		ModelName("Commission").PluralModelName("Commissions").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-banknotes").NavigationSort(4).
		RecordID(func(c *CommissionRow) string { return c.ID }))
	res.Table(func(t *tables.Table[*CommissionRow]) *tables.Table[*CommissionRow] {
		return t.Columns(
			tables.TextColumn[*CommissionRow]("date").Label("Date"),
			tables.TextColumn[*CommissionRow]("sale").Label("Sale"),
			tables.TextColumn[*CommissionRow]("customer").Label("Customer"),
			tables.TextColumn[*CommissionRow]("net").Label("Commission"),
			tables.BadgeColumn[*CommissionRow]("status").Label("Status").Colors(commissionColors),
			tables.TextColumn[*CommissionRow]("hold_until").Label("Payable on"),
		).Filters(tables.SelectFilter("status").Label("Status").Options(map[string]string{
			string(affiliates.CommissionPending): "Pending", string(affiliates.CommissionPayable): "Payable", string(affiliates.CommissionPaid): "Paid",
			string(affiliates.CommissionVoided): "Voided", string(affiliates.CommissionReversed): "Reversed"}))
	})
	prog := func(ctx *filament.Context) (*affiliates.Program, bool) {
		pr, err := m.Program(o.scoped(ctx))
		return pr, err == nil
	}
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, filters map[string]string) ([]*CommissionRow, int, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, 0, nil
		}
		list, n, err := m.Commissions(o.scoped(ctx), affiliates.CommissionQuery{AffiliateID: a.ID, Status: affiliates.CommissionStatus(filters["status"]),
			Page: page, PerPage: perPage})
		if err != nil {
			return nil, 0, err
		}
		pr, _ := prog(ctx)
		rows := make([]*CommissionRow, len(list))
		for i, c := range list {
			rows[i] = commissionRow(c, a.Name)
			if pr != nil && pr.MaskCustomerNames {
				rows[i].Customer = affiliates.MaskName(c.CustomerLabel)
			}
		}
		return rows, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*CommissionRow, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, fmt.Errorf("record not found")
		}
		c, err := m.Commission(o.scoped(ctx), id)
		if err != nil || c.AffiliateID != a.ID {
			return nil, fmt.Errorf("record not found")
		}
		r := commissionRow(c, a.Name)
		if pr, ok := prog(ctx); ok && pr.MaskCustomerNames {
			r.Customer = affiliates.MaskName(c.CustomerLabel)
		}
		return r, nil
	})
	return res
}

func myPayouts(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*PayoutRow] {
	res := ownOnly(filament.NewResource[*PayoutRow]("my-payouts").
		ModelName("Payout").PluralModelName("Payouts").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-arrow-down-tray").NavigationSort(5).
		RecordID(func(p *PayoutRow) string { return p.ID }))
	res.Table(func(t *tables.Table[*PayoutRow]) *tables.Table[*PayoutRow] {
		return t.Columns(
			tables.TextColumn[*PayoutRow]("date").Label("Date"),
			tables.TextColumn[*PayoutRow]("amount").Label("Amount").Weight("bold"),
			tables.TextColumn[*PayoutRow]("method").Label("Method"),
			tables.TextColumn[*PayoutRow]("reference").Label("Reference"),
			tables.BadgeColumn[*PayoutRow]("status").Label("Status").Colors(map[string]string{"Recorded": "success", "Paid": "success",
				"Processing": "info", "Pending": "warning", "Failed": "danger", "Returned": "danger", "Canceled": "gray"}),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*PayoutRow, int, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, 0, nil
		}
		list, n, err := m.Payouts(o.scoped(ctx), a.ID, page, perPage)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*PayoutRow, len(list))
		for i, p := range list {
			rows[i] = payoutRow(p, a.Name)
		}
		return rows, n, nil
	})
	return res
}

func myStatement(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*StatementRow] {
	res := ownOnly(filament.NewResource[*StatementRow]("my-statement").
		ModelName("Statement line").PluralModelName("Statement").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-document-chart-bar").NavigationSort(6).
		RecordID(func(r *StatementRow) string { return r.ID }))
	res.Table(func(t *tables.Table[*StatementRow]) *tables.Table[*StatementRow] {
		return t.Columns(
			tables.TextColumn[*StatementRow]("date").Label("Date"),
			tables.TextColumn[*StatementRow]("description").Label("Description"),
			tables.TextColumn[*StatementRow]("amount").Label("Amount"),
			tables.TextColumn[*StatementRow]("balance").Label("Balance"),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*StatementRow, int, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, 0, nil
		}
		c := o.scoped(ctx)
		bals, err := m.Balances(c, a.ID)
		if err != nil {
			return nil, 0, err
		}
		now := time.Now()
		var rows []*StatementRow
		for _, b := range bals {
			st, err := m.Statement(c, a.ID, b.Currency, now.AddDate(-1, 0, 0), now.Add(24*time.Hour))
			if err != nil {
				return nil, 0, err
			}
			for i := len(st.Lines) - 1; i >= 0; i-- {
				l := st.Lines[i]
				rows = append(rows, &StatementRow{ID: l.TxID, Date: day(l.PostedAt), Description: l.Description,
					Amount: payment.FormatMoney(l.Amount, b.Currency), Balance: payment.FormatMoney(l.Balance, b.Currency)})
			}
		}
		return pageOf(rows, page, perPage), len(rows), nil
	})
	return res
}

func myProfile(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*ProfileRow] {
	row := func(a *affiliates.Affiliate) *ProfileRow {
		return &ProfileRow{ID: a.ID, Name: a.Name, Email: a.Email, Status: titleOf(string(a.Status)), Phone: a.Profile.Phone, Address: a.Profile.Address, Country: a.Profile.Country, PaidBy: o.methodLabel(a.Payout.Method),
			Company: a.Profile.Company, Website: a.Profile.Website, About: a.Profile.About, PayoutMethod: a.Payout.Method, PayoutAccount: a.Payout.Details["account"],
			noWeekly: a.NoWeekly, active: a.Status == affiliates.Active}
	}
	res := filament.NewResource[*ProfileRow]("my-profile").
		ModelName("My details").PluralModelName("My details").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-identification").NavigationSort(1).
		RecordID(func(p *ProfileRow) string { return p.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanDelete(func(*filament.Context, *ProfileRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	res.Table(func(t *tables.Table[*ProfileRow]) *tables.Table[*ProfileRow] {
		return t.Columns(
			tables.TextColumn[*ProfileRow]("name").Label("Name").Weight("bold"),
			tables.TextColumn[*ProfileRow]("email").Label("Email"),
			tables.BadgeColumn[*ProfileRow]("status").Label("Status").Colors(affiliateColors),
			tables.TextColumn[*ProfileRow]("paid_by").Label("Paid by"),
		).Actions(append([]*tables.TableAction[*ProfileRow]{tables.EditAction[*ProfileRow]()}, weeklyActions(m, o)...)...)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(
			forms.Section("About you").Columns(2).Schema(
				forms.TextInput("name").Label("Name").Required(),
				forms.TextInput("phone").Label("Phone"),
				forms.Textarea("address").Label("Address"),
				forms.TextInput("country").Label("Country"),
				forms.TextInput("company").Label("Company"),
				forms.TextInput("website").Label("Website"),
				forms.Textarea("about").Label("About"),
			),
			forms.Section("How you are paid").Description("The business pays what you are owed this way.").Columns(2).Schema(payoutFields(m, o, false)...),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*ProfileRow, int, error) {
		a, err := me(ctx, m, o.Options, false)
		if err != nil {
			return nil, 0, nil
		}
		return []*ProfileRow{row(a)}, 1, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*ProfileRow, error) {
		a, err := me(ctx, m, o.Options, false)
		if err != nil || a.ID != id {
			return nil, fmt.Errorf("record not found")
		}
		return row(a), nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		a, err := me(ctx, m, o.Options, false)
		if err != nil || a.ID != id {
			return errNotAffiliate
		}
		c := o.scoped(ctx)
		p := a.Profile
		// a partial update: fields not sent keep their value
		for key, dst := range map[string]*string{"phone": &p.Phone, "address": &p.Address, "country": &p.Country, "company": &p.Company, "website": &p.Website, "about": &p.About} {
			if v, ok := data[key]; ok {
				*dst = str(v)
			}
		}
		if _, err := m.UpdateProfile(c, a.ID, str(data["name"]), p); err != nil {
			return fieldErr("name", err)
		}
		return setPayout(c, m, a, data)
	})
	return res
}
