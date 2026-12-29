package panels

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
)

// ProgramRow is a tenant's program settings, as the screen shows them.
type ProgramRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Currency  string `json:"currency"`
	JoinMode  string `json:"join_mode"`
	HoldDays  int    `json:"hold_days"`
	Threshold string `json:"payout_threshold"`
	Coupon    string `json:"coupon_type"`
	CouponVal string `json:"coupon_value"`
	Mask      bool   `json:"mask_customer_names"`
	EarnOn    string `json:"earn_on"`
	Touch     string `json:"touch"`
	Window    int    `json:"window_days"`
	Saved     string `json:"saved"`
	// Notify are the staff emails told of new applications, comma separated.
	Notify string `json:"notify_emails"`
	// Terms are the affiliate terms (Markdown); TermsVersion their version.
	Terms        string `json:"terms"`
	TermsVersion int    `json:"terms_version"`
	// SignInURL is where affiliates sign in; JoinURL is the application page
	// (empty while the program is by invitation only).
	SignInURL string `json:"sign_in_url,omitempty"`
	JoinURL   string `json:"join_url,omitempty"`
}

// PlanRow is a commission plan, as the screen shows it.
type PlanRow struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Default   bool             `json:"default"`
	Rules     string           `json:"rules"`
	RuleItems []map[string]any `json:"rule_items"`
}

// programResource is one record: the tenant's settings. It is always
// listed, and edited in place.
func programResource(m *affiliates.Manager, o Options) *filament.BaseResource[*ProgramRow] {
	row := func(p *affiliates.Program) *ProgramRow {
		r := &ProgramRow{ID: "program", Name: p.Name, Currency: p.Currency, JoinMode: string(p.JoinMode), HoldDays: p.HoldDays, Mask: p.MaskCustomerNames,
			EarnOn: string(p.EarnOn), Touch: string(p.Touch), Window: p.WindowDays, Coupon: string(p.Coupon.Type), Saved: "Yes",
			Notify: strings.Join(p.NotifyEmails, ", "), Terms: p.Terms, TermsVersion: p.TermsVersion, SignInURL: m.SignInURL(p.TenantID)}
		if p.JoinMode != affiliates.JoinInvite {
			r.JoinURL = m.JoinURL(p.TenantID)
		}
		if !p.Saved {
			r.Saved = "Not yet: these are the defaults"
		}
		if p.PayoutThreshold > 0 {
			r.Threshold = fmt.Sprintf("%.2f", float64(p.PayoutThreshold)/100)
		}
		switch p.Coupon.Type {
		case affiliates.DiscountPercent:
			r.CouponVal = strconv.FormatFloat(float64(p.Coupon.Value)/100, 'f', -1, 64)
		case affiliates.DiscountFixed:
			r.CouponVal = fmt.Sprintf("%.2f", float64(p.Coupon.Value)/100)
		}
		return r
	}
	res := filament.NewResource[*ProgramRow]("affiliate-program").
		ModelName("Program settings").PluralModelName("Program settings").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-cog-6-tooth").NavigationSort(5).
		RecordID(func(p *ProgramRow) string { return p.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanDelete(func(*filament.Context, *ProgramRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	res.Table(func(t *tables.Table[*ProgramRow]) *tables.Table[*ProgramRow] {
		return t.Columns(
			tables.TextColumn[*ProgramRow]("name").Label("Program").Weight("bold"),
			tables.TextColumn[*ProgramRow]("sign_in_url").Label("Affiliates sign in at").Copyable(),
			tables.TextColumn[*ProgramRow]("join_url").Label("Application page").Copyable(),
			tables.TextColumn[*ProgramRow]("currency").Label("Currency"),
			tables.TextColumn[*ProgramRow]("join_mode").Label("Joining"),
			tables.TextColumn[*ProgramRow]("hold_days").Label("Hold (days)"),
			tables.TextColumn[*ProgramRow]("saved").Label("Saved"),
		).Actions(tables.EditAction[*ProgramRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(
			forms.Section("Program").Columns(2).Schema(
				forms.TextInput("name").Label("Name"),
				forms.TextInput("currency").Label("Currency (3 letters)").Required(),
				forms.Select("join_mode").Label("How affiliates join").Options(map[string]string{string(affiliates.JoinInvite): "By invitation only",
					string(affiliates.JoinOpen): "Anyone can apply", string(affiliates.JoinBoth): "Invitation or application"}),
				forms.Select("earn_on").Label("A credit sale earns").Options(map[string]string{string(affiliates.EarnOnPayment): "When it is paid",
					string(affiliates.EarnOnBilled): "When it is billed"}),
			),
			forms.Section("Commission and payouts").Columns(2).Schema(
				forms.TextInput("hold_days").Label("Hold before payable (days)").Numeric(),
				forms.TextInput("payout_threshold").Label("Smallest payout"),
				forms.Select("touch").Label("Customer who follows several referrals").Options(map[string]string{string(affiliates.FirstTouch): "The first affiliate keeps them",
					string(affiliates.LastTouch): "The latest, until their first purchase"}),
				forms.TextInput("window_days").Label("Referral window (days, 0: never ends)").Numeric(),
				forms.Toggle("mask_customer_names").Label("Hide customers' names from affiliates"),
			),
			forms.Section("Joining").Columns(1).Schema(
				forms.TextInput("notify_emails").Label("Tell these staff of new applications (emails, comma separated)"),
				forms.MarkdownEditor("terms").Label("Affiliate terms: affiliates accept them before they are paid. "+
					"You can use {{shop}}, {{name}}, {{commission}}, {{hold_days}}, {{payout_threshold}} and {{date}}. "+
					"Changing the text asks everyone to accept again."),
			),
			forms.Section("Customer discount with a code").Columns(2).Schema(
				forms.Select("coupon_type").Label("Discount").Options(map[string]string{"": "None", string(affiliates.DiscountPercent): "Percent",
					string(affiliates.DiscountFixed): "Fixed amount"}),
				forms.TextInput("coupon_value").Label("Value (percent, or amount)"),
			),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*ProgramRow, int, error) {
		p, err := m.Program(o.scoped(ctx))
		if err != nil {
			return nil, 0, err
		}
		return []*ProgramRow{row(p)}, 1, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*ProgramRow, error) {
		p, err := m.Program(o.scoped(ctx))
		if err != nil || id != "program" {
			return nil, fmt.Errorf("record not found")
		}
		return row(p), nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		c := o.scoped(ctx)
		p, err := m.Program(c)
		if err != nil || id != "program" {
			return fmt.Errorf("record not found")
		}
		set := func(key string, dst *string) {
			if v, ok := data[key]; ok {
				*dst = str(v)
			}
		}
		var join, earn, touch, coupon string
		join, earn, touch, coupon = string(p.JoinMode), string(p.EarnOn), string(p.Touch), string(p.Coupon.Type)
		set("name", &p.Name)
		set("currency", &p.Currency)
		set("terms", &p.Terms)
		if v, ok := data["notify_emails"]; ok {
			p.NotifyEmails = strings.FieldsFunc(str(v), func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
		}
		set("join_mode", &join)
		set("earn_on", &earn)
		set("touch", &touch)
		set("coupon_type", &coupon)
		p.JoinMode, p.EarnOn, p.Touch = affiliates.JoinMode(join), affiliates.EarnOn(earn), affiliates.Touch(touch)
		if v, ok := data["mask_customer_names"]; ok {
			p.MaskCustomerNames = v == true || str(v) == "true" || str(v) == "1"
		}
		for _, n := range []struct {
			key string
			dst *int
		}{{"hold_days", &p.HoldDays}, {"window_days", &p.WindowDays}} {
			if v, ok := data[n.key]; ok && str(v) != "" {
				x, err := strconv.Atoi(str(v))
				if err != nil {
					return &forms.ValidationError{Errors: map[string]string{n.key: "enter a whole number"}}
				}
				*n.dst = x
			}
		}
		if v, ok := data["payout_threshold"]; ok {
			if str(v) == "" {
				p.PayoutThreshold = 0
			} else if p.PayoutThreshold, err = amount(v); err != nil {
				return &forms.ValidationError{Errors: map[string]string{"payout_threshold": err.Error()}}
			}
		}
		old := p.Coupon
		p.Coupon = affiliates.Discount{Type: affiliates.DiscountType(coupon)}
		if coupon != "" {
			cv, sent := data["coupon_value"]
			switch {
			case !sent && p.Coupon.Type == old.Type:
				p.Coupon.Value = old.Value
			case p.Coupon.Type == affiliates.DiscountPercent:
				bps, err := percentBP(cv)
				if err != nil {
					return &forms.ValidationError{Errors: map[string]string{"coupon_value": err.Error()}}
				}
				p.Coupon.Value = int64(bps)
			default:
				if p.Coupon.Value, err = amount(cv); err != nil {
					return &forms.ValidationError{Errors: map[string]string{"coupon_value": err.Error()}}
				}
			}
		}
		if _, err := m.SaveProgram(c, *p); err != nil {
			return fieldErr("currency", err)
		}
		return nil
	})
	return res
}

// percentBP reads "12.5" (percent) as basis points.
func percentBP(v any) (int, error) {
	f, err := strconv.ParseFloat(strings.TrimSuffix(str(v), "%"), 64)
	if err != nil || f < 0 || f > 100 {
		return 0, fmt.Errorf("enter a percentage from 0 to 100")
	}
	return int(f*100 + 0.5), nil
}

func ruleText(r affiliates.Rule, cur string) string { return affiliates.RuleText(r, cur) }

func plansResource(m *affiliates.Manager, o Options) *filament.BaseResource[*PlanRow] {
	row := func(ctx context.Context, p *affiliates.Plan) *PlanRow {
		cur := "USD"
		if pr, err := m.Program(ctx); err == nil && pr.Currency != "" {
			cur = pr.Currency
		}
		r := &PlanRow{ID: p.ID, Name: p.Name, Default: p.Default}
		var texts []string
		for _, ru := range p.Rules {
			texts = append(texts, ruleText(ru, cur))
			it := map[string]any{"type": string(ru.Type), "per": string(ru.Per), "match": string(ru.Match), "refs": strings.Join(ru.Refs, ", "),
				"duration": string(ru.Duration), "months": strconv.Itoa(ru.Months)}
			if ru.Type == affiliates.Percent {
				it["rate"] = strconv.FormatFloat(float64(ru.Rate)/100, 'f', -1, 64)
			} else {
				it["amount"] = fmt.Sprintf("%.2f", float64(ru.Amount)/100)
			}
			r.RuleItems = append(r.RuleItems, it)
		}
		r.Rules = strings.Join(texts, "; ")
		return r
	}
	res := filament.NewResource[*PlanRow]("affiliate-plans").
		ModelName("Commission plan").PluralModelName("Commission plans").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-calculator").NavigationSort(4).
		RecordID(func(p *PlanRow) string { return p.ID }).
		CanDelete(func(*filament.Context, *PlanRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	res.Table(func(t *tables.Table[*PlanRow]) *tables.Table[*PlanRow] {
		return t.Columns(
			tables.TextColumn[*PlanRow]("name").Label("Plan").Weight("bold"),
			tables.BadgeColumn[*PlanRow]("default").Label("Default").Colors(map[string]string{"true": "success"}),
			tables.TextColumn[*PlanRow]("rules").Label("Rules"),
		).Actions(tables.EditAction[*PlanRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		var refsField forms.Component = forms.TextInput("refs").Label("Category or product refs (comma separated)")
		if o.RefOptions != nil {
			refsField = forms.Select("refs").Label("Category or product").Multiple().OptionsUsing(o.RefOptions)
		}
		return f.Schema(
			forms.Section("Plan").Columns(2).Schema(
				forms.TextInput("name").Label("Name").Required(),
				forms.Toggle("default").Label("Plan for affiliates without their own"),
			),
			forms.Section("Rules").Description("For each line of a sale the most specific rule wins: a product, then a category, then everything. A fixed amount per sale is earned once.").Schema(
				forms.Repeater("rule_items").Label("Rules").Grid(4).AddActionLabel("Add a rule").Schema(
					forms.Select("type").Label("Type").Required().Default("percent").Options(map[string]string{"percent": "Percent of the sale", "fixed": "Fixed amount"}),
					forms.TextInput("rate").Label("Percent"),
					forms.TextInput("amount").Label("Fixed amount"),
					forms.Select("per").Label("Fixed amount is").Default("sale").Options(map[string]string{"sale": "Per sale", "unit": "Per unit"}),
					forms.Select("match").Label("On").Default("all").Options(map[string]string{"all": "Everything", "category": "A category", "product": "Products"}),
					refsField,
					forms.Select("duration").Label("Earns").Default("lifetime").Options(map[string]string{"lifetime": "On every purchase",
						"first": "On the first purchase only", "months": "For some months after the first"}),
					forms.TextInput("months").Label("Months").Numeric(),
				),
			),
		)
	})
	read := func(data map[string]any) (affiliates.Plan, error) {
		p := affiliates.Plan{Name: str(data["name"]), Default: data["default"] == true || str(data["default"]) == "true" || str(data["default"]) == "1"}
		for _, it := range items(data["rule_items"]) {
			r := affiliates.Rule{Type: affiliates.RuleType(str(it["type"])), Per: affiliates.Per(str(it["per"])), Match: affiliates.Match(str(it["match"])),
				Duration: affiliates.Duration(str(it["duration"]))}
			switch v := it["refs"].(type) {
			case []any:
				for _, item := range v {
					if x := strings.TrimSpace(fmt.Sprint(item)); x != "" {
						r.Refs = append(r.Refs, x)
					}
				}
			case []string:
				for _, x := range v {
					if x = strings.TrimSpace(x); x != "" {
						r.Refs = append(r.Refs, x)
					}
				}
			default:
				for _, x := range strings.Split(str(v), ",") {
					if x = strings.TrimSpace(x); x != "" {
						r.Refs = append(r.Refs, x)
					}
				}
			}
			var err error
			switch r.Type {
			case affiliates.Percent:
				if r.Rate, err = percentBP(it["rate"]); err != nil {
					return p, &forms.ValidationError{Errors: map[string]string{"rule_items": err.Error()}}
				}
			default:
				if r.Amount, err = amount(it["amount"]); err != nil {
					return p, &forms.ValidationError{Errors: map[string]string{"rule_items": "enter the fixed amount, e.g. 5.00"}}
				}
			}
			if s := str(it["months"]); s != "" {
				if r.Months, err = strconv.Atoi(s); err != nil {
					return p, &forms.ValidationError{Errors: map[string]string{"rule_items": "months is a whole number"}}
				}
			}
			p.Rules = append(p.Rules, r)
		}
		return p, nil
	}
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		p, err := read(data)
		if err != nil {
			return err
		}
		if _, err := m.SavePlan(o.scoped(ctx), p); err != nil {
			return fieldErr("rule_items", err)
		}
		return nil
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		p, err := read(data)
		if err != nil {
			return err
		}
		p.ID = id
		if _, err := m.SavePlan(o.scoped(ctx), p); err != nil {
			return fieldErr("rule_items", err)
		}
		return nil
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*PlanRow, int, error) {
		c := o.scoped(ctx)
		list, err := m.Plans(c)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*PlanRow, 0, len(list))
		for _, p := range list {
			if search == "" || strings.Contains(strings.ToLower(p.Name), strings.ToLower(search)) {
				rows = append(rows, row(c, p))
			}
		}
		return pageOf(rows, page, perPage), len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*PlanRow, error) {
		c := o.scoped(ctx)
		p, err := m.Plan(c, id)
		if err != nil {
			return nil, fmt.Errorf("record not found")
		}
		return row(c, p), nil
	})
	return res
}

func items(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		var out []map[string]any
		for _, i := range x {
			if m, ok := i.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}
