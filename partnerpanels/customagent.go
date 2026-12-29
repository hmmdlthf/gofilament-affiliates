package partnerpanels

import (
	"context"
	"errors"
	"fmt"

	"github.com/golaravel/gofilament-affiliates/billing"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Agents of two types: regular ones sell at the platform's prices, custom
// ones (partners.Partner.OwnPrices) at their own.
const (
	agentRegular = "regular"
	agentCustom  = "custom"
)

var agentTypes = map[string]string{agentRegular: "Regular: sells at our prices", agentCustom: "Custom: sets its own prices"}

func maxRateField() forms.Component {
	return forms.TextInput("max_rate_pct").Label("Most it earns of its price (%)").
		HelperText("Custom only. Blank: the general maximum in Program settings.")
}

// agentOffer reads the agent type fields into o. base is what blank fields
// keep (nil: a regular agent).
func agentOffer(data map[string]any, o, base *partners.Offer) error {
	o.BillingMode, o.MaxRate = "", 0
	if base != nil {
		o.BillingMode, o.MaxRate = base.BillingMode, base.MaxRate
	}
	switch str(data["agent_type"]) {
	case agentRegular:
		o.BillingMode, o.MaxRate = partners.PlatformBills, 0
	case agentCustom:
		o.BillingMode = partners.PartnerPrice
	}
	if v := str(data["max_rate_pct"]); v != "" && o.BillingMode != partners.PlatformBills {
		n, err := bp(v)
		if err != nil {
			return pFieldErr("max_rate_pct", err)
		}
		o.MaxRate = n
	}
	return nil
}

// agentTypeText is an agent's type for staff and the agent itself.
func agentTypeText(ctx context.Context, m *partners.Manager, p *partners.Partner) string {
	if !p.OwnPrices() {
		return "Sells at our prices"
	}
	text := "Sets its own prices, earns up to " + pct0(m.CustomAgentCap(ctx, p)) + " of them"
	if m.SetsSetupFee(ctx, p, &billing.Price{}) {
		text += ", and sets its own setup fee"
	}
	return text
}

// agentTypeAction changes an agent between regular and custom, and the most
// it earns of its own prices.
func agentTypeAction(m *partners.Manager) *tables.TableAction[*PartnerRow] {
	return tables.Action[*PartnerRow]("agent_type").Label("Partner type").Icon("heroicon-tag").
		Visible(func(p *PartnerRow) bool { return p.Kind == partners.Agent && p.Status.Live() }).
		Form(func(f *forms.Form) *forms.Form {
			return f.Schema(
				help(forms.Select("agent_type").Label("Type").Options(agentTypes),
					"Blank: as it is. A partner that signed the agreement accepts the change first. The customers it has keep the prices they came on."),
				forms.TextInput("max_rate_pct").Label("Most it earns of its price (%)").
					HelperText("For its own prices, from the next payment on. Blank: as it is. 0: the general maximum in Program settings."),
			)
		}).
		Handle(func(ctx context.Context, p *PartnerRow, data map[string]any) error {
			if v := str(data["max_rate_pct"]); v != "" {
				n, err := bp(v)
				if err != nil {
					return pFieldErr("max_rate_pct", err)
				}
				if _, err := m.SetAgentMaxRate(ctx, p.ID, n, actor(ctx)); err != nil {
					return pFieldErr("max_rate_pct", err)
				}
			}
			mode := map[string]partners.BillingMode{agentRegular: partners.PlatformBills, agentCustom: partners.PartnerPrice}[str(data["agent_type"])]
			if mode == "" {
				return nil
			}
			if _, err := m.SetBillingMode(ctx, p.ID, mode, actor(ctx)); err != nil {
				return pFieldErr("agent_type", err)
			}
			return nil
		}).SuccessMessage("Partner type saved")
}

// AgentPriceRow is one price a custom agent sells. It never says what the
// platform keeps.
type AgentPriceRow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	List  string `json:"list"`
	Price string `json:"your_price"`
	Earns string `json:"earns"`
	Since string `json:"since"`
	// Setup is the one-time setup fee its customers pay.
	Setup string `json:"your_setup"`
	// The form's values. SetsSetup is "yes" when the partner sets the setup
	// fee; SetupEdit is empty while it is the platform's.
	PriceEdit string `json:"price"`
	SetupEdit string `json:"setup_fee"`
	SetsSetup string `json:"sets_setup"`
}

// myAgentPrices is a custom agent's "Your prices" screen: what the customers
// it brings pay for each plan, and what it earns of that.
func myAgentPrices(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*AgentPriceRow] {
	own := func(ctx *filament.Context) (*partners.Partner, bool) {
		p, err := o.PartnerOf(ctx)
		return p, err == nil && p.OwnPrices()
	}
	rows := func(ctx *filament.Context) ([]*AgentPriceRow, error) {
		p, ok := own(ctx)
		if !ok {
			return nil, nil
		}
		c, b := ctx.GoContext(), m.Billing()
		plans, err := b.Plans(c)
		if err != nil {
			return nil, err
		}
		var out []*AgentPriceRow
		for _, pl := range plans {
			if pl.Archived || !pl.Public {
				continue
			}
			prices, err := b.Prices(c, pl.ID)
			if err != nil {
				return nil, err
			}
			for _, pr := range prices {
				if pr.Archived || pr.Collection == billing.CollectGateway {
					continue
				}
				amount := m.AgentPrice(p, pr)
				earns, err := m.AgentEarns(c, p, pr, amount)
				if err != nil {
					continue // its program doesn't pay on this plan
				}
				r := &AgentPriceRow{ID: pr.ID, Name: pl.Name + " · " + pr.Label(), List: payment.FormatMoney(pr.Amount, pr.Currency),
					Price: payment.FormatMoney(amount, pr.Currency), Earns: payment.FormatMoney(earns, pr.Currency), Since: "–",
					PriceEdit: payment.Decimal(amount, pr.Currency)}
				if h := p.SellPrices[pr.ID]; len(h) > 0 {
					r.Since = day(h[len(h)-1].At)
				} else {
					r.Price += " (ours)"
				}
				fee, ownFee := m.AgentSetupFee(c, p, pr)
				r.Setup = "–"
				if fee > 0 {
					r.Setup = payment.FormatMoney(fee, pr.Currency)
				}
				if ownFee {
					r.SetupEdit = payment.Decimal(fee, pr.Currency)
				}
				if m.SetsSetupFee(c, p, pr) {
					r.SetsSetup = "yes"
				}
				out = append(out, r)
			}
		}
		return out, nil
	}
	res := filament.NewResource[*AgentPriceRow]("your-prices").
		ModelName("Price").PluralModelName("Your prices").
		NavigationGroup(group).NavigationIcon("heroicon-tag").NavigationSort(5).
		RecordID(func(r *AgentPriceRow) string { return r.ID }).
		CanViewAny(func(ctx *filament.Context) bool { _, ok := own(ctx); return ok }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanDelete(func(*filament.Context, *AgentPriceRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	res.Table(func(t *tables.Table[*AgentPriceRow]) *tables.Table[*AgentPriceRow] {
		return t.Columns(
			tables.TextColumn[*AgentPriceRow]("name").Label("Plan and price").Weight("bold"),
			tables.TextColumn[*AgentPriceRow]("list").Label("Our price"),
			tables.TextColumn[*AgentPriceRow]("your_price").Label("Your price"),
			tables.TextColumn[*AgentPriceRow]("earns").Label("You earn each time"),
			tables.TextColumn[*AgentPriceRow]("your_setup").Label("Setup fee"),
			tables.TextColumn[*AgentPriceRow]("since").Label("Since"),
		).Actions(tables.EditAction[*AgentPriceRow]().Label("Set your price"))
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Your price").
			Description("What customers who come by your link or code pay, before tax. It can't be below our price. The higher it is, "+
				"the more of it you earn; the list shows how much once you save. Customers you already have are told, and pay a new "+
				"price from a later renewal. Price a plan's yearly line too: customers can switch to it.").
			Schema(forms.TextInput("price").Label("Price per period").Required()),
			forms.Hidden("sets_setup"),
			forms.Section("Setup fee").VisibleWhen("sets_setup", "yes").
				Description("Charged once, on a new customer's first bill, before tax. You keep all of it. Customers you already have "+
					"don't pay it. Set it on a plan's yearly line too.").
				Schema(forms.TextInput("setup_fee").Label("Setup fee").HelperText("0 for none. Blank: our setup fee, if the plan has one.")))
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		p, ok := own(ctx)
		if !ok {
			return errNoPartner
		}
		pr, err := m.Billing().Price(ctx.GoContext(), id)
		if err != nil {
			return fmt.Errorf("record not found")
		}
		amount, err := payment.ParseDecimal(str(data["price"]), pr.Currency)
		if err != nil || amount < 0 {
			return pFieldErr("price", errors.New("enter a price, e.g. 3500.00"))
		}
		if v, sent := data["setup_fee"]; sent && m.SetsSetupFee(ctx.GoContext(), p, pr) {
			fee, ferr := parseOptionalMoney(str(v), pr.Currency)
			if ferr != nil {
				return pFieldErr("setup_fee", errors.New("enter a fee, e.g. 5000.00, or 0 for none"))
			}
			_, err = m.SetAgentPrice(ctx.GoContext(), p.ID, id, amount, fee, actor(ctx.GoContext()))
		} else { // the setup fee stays as it is
			_, err = m.SetSellPrice(ctx.GoContext(), p.ID, id, amount, 0, actor(ctx.GoContext()))
		}
		if err != nil {
			return pFieldErr("price", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*AgentPriceRow, int, error) {
		list, err := rows(ctx)
		return pageOf(list, page, perPage), len(list), err
	})
	res.OnFind(func(ctx *filament.Context, id string) (*AgentPriceRow, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})
	return res
}
