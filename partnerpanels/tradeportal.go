package partnerpanels

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/widgets"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	"github.com/hmmdlthf/golaravel/pkg/payment"
	"github.com/hmmdlthf/golaravel/pkg/session"
)

// Slugs of the TradePortal screens.
const (
	MyTradePricesSlug = "my-prices"
	MyPurchasesSlug   = "my-purchases"
	MyResellersSlug   = "my-resellers"
	MyDetailsSlug     = "my-details"
)

// TradePortalOptions configure TradePortal.
type TradePortalOptions struct {
	// Sessions runs the web sign-in on golaravel sessions
	// (Panel.Sessions); without it only the token API signs in.
	Sessions *session.Manager
	// SendResetLink mails a password reset link. Without it the
	// forgot-password screen is off.
	SendResetLink func(ctx *filament.Context, p *partners.Partner, link string) error
	// NavigationGroup of the screens; default "My account".
	NavigationGroup string
}

// TradePortalResources are a reseller's or distributor's own screens.
type TradePortalResources struct {
	Prices     *filament.BaseResource[*TradePriceRow]
	Purchases  *filament.BaseResource[*TradeBillRow]
	Resellers  *filament.BaseResource[*MyResellerRow] // distributors only
	Agreements *filament.BaseResource[*MyAgreementRow]
	Details    *filament.BaseResource[*TradeDetailsRow]
	Stats      *widgets.StatsOverviewWidget
	// ToAccept asks them to accept the agreement before they can buy.
	ToAccept *widgets.BannerWidget
}

// TradePriceRow is a product at the partner's price.
type TradePriceRow struct {
	partners.TradePrice
	ListText  string `json:"list_text"`
	PriceText string `json:"price_text"`
}

// TradeBillRow is a purchase.
type TradeBillRow struct {
	ID        string `json:"id"`
	Date      string `json:"date"`
	TotalText string `json:"total_text"`
	OpenText  string `json:"open_text"`
	State     string `json:"state"`
}

// MyResellerRow is a distributor's reseller or an open invitation of one.
type MyResellerRow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	State string `json:"state"`
	Since string `json:"since"`
	Link  string `json:"link"`
}

// TradeDetailsRow is the partner's own record.
type TradeDetailsRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind_label"`
	Status   string `json:"status_text"`
	Level    string `json:"level"`
	Discount string `json:"discount"`
	Contact  string `json:"contact"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Country  string `json:"country"`
	Website  string `json:"website"`
	TaxID    string `json:"tax_id"`
	Address  string `json:"address"`
}

func tradeUser(p *partners.Partner) *filament.PanelUser {
	return &filament.PanelUser{ID: p.ID, Login: p.ID, Name: p.Name, Email: p.Email, Role: string(p.Kind)}
}

// TradePortal turns a panel into the portal of a business's resellers and
// distributors (partners.Options.Trade). They sign in with the password
// they chose when they joined, and see their prices, what they bought and
// owe, and the agreement; distributors also their resellers, whom they
// invite. The business is the one of the request (partners.Options.Scope).
func TradePortal(p *filament.Panel, m *partners.Manager, opts ...TradePortalOptions) TradePortalResources {
	var o TradePortalOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.NavigationGroup == "" {
		o.NavigationGroup = "My account"
	}
	load := func(ctx *filament.Context, id string) (*partners.Partner, error) {
		pt, err := m.Partner(ctx.GoContext(), id)
		if err != nil || !pt.MaySignIn() {
			return nil, errNoPartner
		}
		return pt, nil
	}
	self := func(ctx *filament.Context, u auth.Authenticatable) (*partners.Partner, error) {
		return load(ctx, u.GetAuthIdentifier())
	}
	p.AuthValidator(func(ctx *filament.Context, email, password string) (auth.Authenticatable, string, error) {
		pt, err := m.CheckCredentials(ctx.GoContext(), email, password)
		if err != nil {
			return nil, "", err
		}
		return tradeUser(pt), m.AccessToken(ctx.GoContext(), pt), nil
	})
	p.TokenValidator(func(ctx *filament.Context, token string) (auth.Authenticatable, error) {
		pt, err := m.PartnerByToken(ctx.GoContext(), token)
		if err != nil {
			return nil, err
		}
		return tradeUser(pt), nil
	})
	if o.Sessions != nil {
		p.Sessions(o.Sessions, func(ctx *filament.Context, id string) (auth.Authenticatable, error) {
			pt, err := load(ctx, id)
			if err != nil {
				return nil, err
			}
			return tradeUser(pt), nil
		})
	}
	acc := filament.Accounts{
		Profile: func(ctx *filament.Context, u auth.Authenticatable) (string, string, error) {
			pt, err := self(ctx, u)
			if err != nil {
				return "", "", err
			}
			return pt.Name, pt.Email, nil
		},
		UpdateProfile: func(ctx *filament.Context, u auth.Authenticatable, name, email string) error {
			pt, err := self(ctx, u)
			if err != nil {
				return err
			}
			if !strings.EqualFold(email, pt.Email) {
				return &forms.ValidationError{Errors: map[string]string{"email": "Ask the business to change your email address."}}
			}
			if strings.TrimSpace(name) == "" {
				return &forms.ValidationError{Errors: map[string]string{"name": "Enter the company's name."}}
			}
			_, err = m.UpdatePartner(ctx.GoContext(), pt.ID, pt.Email, func(p *partners.Partner) error { p.Name = strings.TrimSpace(name); return nil })
			return pErr(err)
		},
		PasswordHash: func(ctx *filament.Context, u auth.Authenticatable) (string, error) {
			return m.PasswordHash(ctx.GoContext(), u.GetAuthIdentifier())
		},
		UpdatePassword: func(ctx *filament.Context, u auth.Authenticatable, newHash string) error {
			return pErr(m.SetPasswordHash(ctx.GoContext(), u.GetAuthIdentifier(), newHash))
		},
		FindByEmail: func(ctx *filament.Context, email string) (auth.Authenticatable, error) {
			pt, err := m.PartnerByEmail(ctx.GoContext(), email)
			if err != nil {
				return nil, err
			}
			if !pt.MaySignIn() {
				return nil, errNoPartner
			}
			return tradeUser(pt), nil
		},
	}
	if o.SendResetLink != nil {
		acc.SendResetLink = func(ctx *filament.Context, u auth.Authenticatable, _, link string) error {
			pt, err := self(ctx, u)
			if err != nil {
				return err
			}
			return o.SendResetLink(ctx, pt, link)
		}
	}
	p.Accounts(acc).Login().Profile()
	if acc.SendResetLink != nil {
		p.PasswordReset()
	}

	me := func(ctx *filament.Context) (*partners.Partner, error) {
		if ctx == nil || ctx.User() == nil {
			return nil, errNoPartner
		}
		return self(ctx, ctx.User())
	}
	r := TradePortalResources{Prices: myTradePrices(m, me, o.NavigationGroup), Purchases: myPurchases(m, me, o.NavigationGroup),
		Agreements: myAgreements(m, AgentOptions{PartnerOf: me}, o.NavigationGroup).NavigationSort(4),
		Details:    myDetails(m, me, o.NavigationGroup), Stats: myTradeStats(m, me)}
	p.Resource(r.Prices).Resource(r.Purchases)
	if m.Enabled(partners.Distributor) && m.Enabled(partners.Reseller) {
		r.Resellers = myTradeResellers(m, me, o.NavigationGroup)
		p.Resource(r.Resellers)
	}
	p.Resource(r.Agreements).Resource(r.Details)
	r.ToAccept = widgets.NewBannerWidget("Read and accept the agreement", "You get your prices once you have accepted it.").
		Icon("heroicon-document-check").Action("Open the agreement", strings.TrimRight(p.GetPath(), "/")+"/resources/partner-agreements")
	r.ToAccept.SetID("trade-agreement")
	r.ToAccept.VisibleWhen(func(ctx *filament.Context) bool {
		pt, err := me(ctx)
		if err != nil {
			return false
		}
		list, err := m.PendingAgreements(ctx.GoContext(), pt.ID)
		return err == nil && len(list) > 0
	})
	p.Widgets(r.ToAccept, r.Stats)
	p.WordKeys(MyDetailsSlug+".kind_label", MyDetailsSlug+".status_text", MyPurchasesSlug+".state", MyResellersSlug+".state")
	return r
}

type partnerOf func(ctx *filament.Context) (*partners.Partner, error)

func myTradeStats(m *partners.Manager, me partnerOf) *widgets.StatsOverviewWidget {
	return widgets.NewStatsOverviewWidget(func(ctx *filament.Context) []widgets.Stat {
		p, err := me(ctx)
		if err != nil {
			return nil
		}
		c := ctx.GoContext()
		if p.Status != partners.Active {
			return []widgets.Stat{*widgets.NewStat("Account", tradeStatus[p.Status]).Color("warning")}
		}
		stats := []widgets.Stat{*widgets.NewStat("Your discount", pct0(m.Discount(c, p))).Description("Off the normal prices").Color("success")}
		if owed, err := m.Trade().Owed(c, p); err == nil {
			stats = append(stats, *widgets.NewStat("You owe", moneyList(owed)))
		}
		if t, err := m.Tier(c, p.TierID); err == nil && p.Terms == nil {
			stats = append(stats, *widgets.NewStat("Level", t.Name))
		}
		if p.Kind == partners.Distributor {
			if list, err := m.Resellers(c, p.ID); err == nil {
				stats = append(stats, *widgets.NewStat("Your resellers", strconv.Itoa(len(list))))
			}
		}
		return stats
	}).Span(3).Key("trade-stats")
}

// active hides a screen until the partner's prices are there.
func activeOnly(me partnerOf) func(ctx *filament.Context) bool {
	return func(ctx *filament.Context) bool {
		p, err := me(ctx)
		return err == nil && p.Status == partners.Active
	}
}

func myTradePrices(m *partners.Manager, me partnerOf, group string) *filament.BaseResource[*TradePriceRow] {
	res := readOnly(filament.NewResource[*TradePriceRow](MyTradePricesSlug).
		ModelName("Price").PluralModelName("My prices").
		NavigationGroup(group).NavigationIcon("heroicon-tag").NavigationSort(1).
		RecordID(func(r *TradePriceRow) string { return r.Ref })).CanViewAny(activeOnly(me))
	res.Table(func(t *tables.Table[*TradePriceRow]) *tables.Table[*TradePriceRow] {
		return t.Columns(
			tables.TextColumn[*TradePriceRow]("name").Label("Product").Weight("bold").Searchable(),
			tables.TextColumn[*TradePriceRow]("category").Label("Category"),
			tables.TextColumn[*TradePriceRow]("list_text").Label("Normal price"),
			tables.TextColumn[*TradePriceRow]("price_text").Label("You pay"),
		)
	})
	row := func(x partners.TradePrice) *TradePriceRow {
		return &TradePriceRow{TradePrice: x, ListText: payment.FormatMoney(x.List, x.Currency), PriceText: payment.FormatMoney(x.Price, x.Currency)}
	}
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*TradePriceRow, int, error) {
		p, err := me(ctx)
		if err != nil || p.Status != partners.Active {
			return nil, 0, nil
		}
		list, n, err := m.Trade().Prices(ctx.GoContext(), p, search, page, perPage)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*TradePriceRow, len(list))
		for i, x := range list {
			rows[i] = row(x)
		}
		return rows, n, nil
	})
	return res
}

func myPurchases(m *partners.Manager, me partnerOf, group string) *filament.BaseResource[*TradeBillRow] {
	res := readOnly(filament.NewResource[*TradeBillRow](MyPurchasesSlug).
		ModelName("Purchase").PluralModelName("Purchases").
		NavigationGroup(group).NavigationIcon("heroicon-receipt-percent").NavigationSort(2).
		RecordID(func(r *TradeBillRow) string { return r.ID }))
	res.Table(func(t *tables.Table[*TradeBillRow]) *tables.Table[*TradeBillRow] {
		return t.Columns(
			tables.TextColumn[*TradeBillRow]("id").Label("Number").Weight("bold"),
			tables.TextColumn[*TradeBillRow]("date").Label("Date"),
			tables.TextColumn[*TradeBillRow]("total_text").Label("Total"),
			tables.TextColumn[*TradeBillRow]("open_text").Label("Still to pay"),
			tables.BadgeColumn[*TradeBillRow]("state").Label("Status").Colors(map[string]string{"Paid": "success", "To pay": "warning"}),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*TradeBillRow, int, error) {
		p, err := me(ctx)
		if err != nil {
			return nil, 0, nil
		}
		list, n, err := m.Trade().Bills(ctx.GoContext(), p, page, perPage)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*TradeBillRow, len(list))
		for i, b := range list {
			rows[i] = &TradeBillRow{ID: b.Ref, Date: day(b.At), TotalText: payment.FormatMoney(b.Total, b.Currency), State: "Paid"}
			if b.Open > 0 {
				rows[i].OpenText, rows[i].State = payment.FormatMoney(b.Open, b.Currency), "To pay"
			}
		}
		return rows, n, nil
	})
	return res
}

func myTradeResellers(m *partners.Manager, me partnerOf, group string) *filament.BaseResource[*MyResellerRow] {
	distributor := func(ctx *filament.Context) (*partners.Partner, error) {
		p, err := me(ctx)
		if err != nil || p.Kind != partners.Distributor || p.Status != partners.Active {
			return nil, errNoPartner
		}
		return p, nil
	}
	may := func(ctx *filament.Context) bool { _, err := distributor(ctx); return err == nil }
	res := readOnly(filament.NewResource[*MyResellerRow](MyResellersSlug).
		ModelName("Reseller").PluralModelName("My resellers").
		NavigationGroup(group).NavigationIcon("heroicon-building-storefront").NavigationSort(3).
		RecordID(func(r *MyResellerRow) string { return r.ID })).CanViewAny(may).CanCreate(may)
	res.Table(func(t *tables.Table[*MyResellerRow]) *tables.Table[*MyResellerRow] {
		return t.Columns(
			tables.TextColumn[*MyResellerRow]("name").Label("Company").Weight("bold"),
			tables.TextColumn[*MyResellerRow]("email").Label("Email"),
			tables.BadgeColumn[*MyResellerRow]("state").Label("Status").Colors(map[string]string{"Active": "success", "Invited": "info", "Being reviewed": "warning"}),
			tables.TextColumn[*MyResellerRow]("since").Label("Since"),
			tables.TextColumn[*MyResellerRow]("link").Label("Invitation link").Copyable(),
		)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Invite a reseller").Columns(2).Description("They fill in a form through the link in the email. The business then says yes and sets their discount.").Schema(
			forms.TextInput("email").Label("Email").Email().Required(),
			forms.TextInput("name").Label("Company"),
		))
	})
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		d, err := distributor(ctx)
		if err != nil {
			return errNoPartner
		}
		if _, _, err := m.InviteWith(ctx.GoContext(), partners.InviteRequest{Kind: partners.Reseller, Email: str(data["email"]), Name: str(data["name"]),
			By: d.Name, ParentID: d.ID}); err != nil {
			return pFieldErr("email", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*MyResellerRow, int, error) {
		d, err := distributor(ctx)
		if err != nil {
			return nil, 0, nil
		}
		list, err := m.Resellers(ctx.GoContext(), d.ID)
		if err != nil {
			return nil, 0, err
		}
		var rows []*MyResellerRow
		invites, _, err := m.Invites(ctx.GoContext(), partners.Filter{K1: string(partners.Reseller)})
		if err != nil {
			return nil, 0, err
		}
		for _, i := range invites {
			if i.ParentID == d.ID && m.InviteState(ctx.GoContext(), i) == partners.InvitationSent {
				rows = append(rows, &MyResellerRow{ID: i.ID, Name: i.Name, Email: i.Email, State: "Invited", Since: day(i.CreatedAt), Link: m.InviteLink(i)})
			}
		}
		state := map[partners.Status]string{partners.Applied: "Being reviewed", partners.UnderReview: "Being reviewed", partners.Rejected: "Not accepted"}
		for _, p := range list {
			s := state[p.Status]
			if s == "" {
				s = tradeStatus[p.Status]
			}
			rows = append(rows, &MyResellerRow{ID: p.ID, Name: p.Name, Email: p.Email, State: s, Since: day(p.AppliedAt)})
		}
		return pageOf(rows, page, perPage), len(rows), nil
	})
	return res
}

func myDetails(m *partners.Manager, me partnerOf, group string) *filament.BaseResource[*TradeDetailsRow] {
	res := filament.NewResource[*TradeDetailsRow](MyDetailsSlug).
		ModelName("My details").PluralModelName("My details").
		NavigationGroup(group).NavigationIcon("heroicon-identification").NavigationSort(5).
		RecordID(func(r *TradeDetailsRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanDelete(func(*filament.Context, *TradeDetailsRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	row := func(ctx *filament.Context, p *partners.Partner) *TradeDetailsRow {
		t := tradeRow(ctx.GoContext(), m, p, false)
		return &TradeDetailsRow{ID: p.ID, Name: p.Name, Kind: t.KindLabel, Status: t.StatusText, Level: t.Level, Discount: t.Discount,
			Contact: p.Contact, Email: p.Email, Phone: p.Phone, Country: p.Country, Website: p.Website, TaxID: p.TaxID, Address: p.Address}
	}
	res.Table(func(t *tables.Table[*TradeDetailsRow]) *tables.Table[*TradeDetailsRow] {
		return t.Columns(
			tables.TextColumn[*TradeDetailsRow]("name").Label("Company").Weight("bold"),
			tables.TextColumn[*TradeDetailsRow]("kind_label").Label("You are a"),
			tables.TextColumn[*TradeDetailsRow]("status_text").Label("Status"),
			tables.TextColumn[*TradeDetailsRow]("discount").Label("Discount"),
		).Actions(tables.ViewAction[*TradeDetailsRow](), tables.EditAction[*TradeDetailsRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Your details").Description("They go on your bills.").Columns(2).Schema(
			forms.TextInput("contact").Label("Contact name"), forms.TextInput("phone").Label("Phone"),
			forms.TextInput("country").Label("Country (2 letters)"), forms.TextInput("website").Label("Website"),
			forms.TextInput("tax_id").Label("Tax ID"), forms.Textarea("address").Label("Address"),
		))
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(infolists.Section("Your details").Columns(3).Schema(
			infolists.TextEntry("name").Label("Company").Weight("bold"), infolists.TextEntry("kind_label").Label("You are a"),
			infolists.TextEntry("status_text").Label("Status"), infolists.TextEntry("level").Label("Level"),
			infolists.TextEntry("discount").Label("Discount"), infolists.TextEntry("contact").Label("Contact name"),
			infolists.TextEntry("email").Label("Email"), infolists.TextEntry("phone").Label("Phone"),
			infolists.TextEntry("country").Label("Country"), infolists.TextEntry("website").Label("Website"),
			infolists.TextEntry("tax_id").Label("Tax ID"), infolists.TextEntry("address").Label("Address"),
		))
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		p, err := me(ctx)
		if err != nil || id != p.ID {
			return fmt.Errorf("record not found")
		}
		if c := str(data["country"]); c != "" && len(c) != 2 {
			return pFieldErr("country", errors.New("enter the country's two letters, such as LK"))
		}
		_, err = m.UpdatePartner(ctx.GoContext(), p.ID, p.Email, func(p *partners.Partner) error {
			for key, dst := range map[string]*string{"contact": &p.Contact, "phone": &p.Phone, "country": &p.Country,
				"website": &p.Website, "tax_id": &p.TaxID, "address": &p.Address} {
				if v, ok := data[key]; ok {
					*dst = str(v)
				}
			}
			p.Country = strings.ToUpper(p.Country)
			return nil
		})
		return pErr(err)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*TradeDetailsRow, int, error) {
		p, err := me(ctx)
		if err != nil {
			return nil, 0, nil
		}
		return []*TradeDetailsRow{row(ctx, p)}, 1, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TradeDetailsRow, error) {
		p, err := me(ctx)
		if err != nil || id != p.ID {
			return nil, fmt.Errorf("record not found")
		}
		return row(ctx, p), nil
	})
	return res
}
