package panels

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
)

// StartSlug is the start screen's.
const StartSlug = "affiliate-start"

// StartOptions configure Start.
type StartOptions struct {
	Options
	// Show says whether to offer the screen: the business may have the
	// programs (its plan includes them) but hasn't turned them on.
	Show func(ctx *filament.Context) bool
	// TurnOn turns the programs on for the request's business.
	TurnOn func(ctx context.Context) error
	// Resellers says that the business can have resellers and distributors
	// too (partnerpanels.TradeAdmin), so the screen tells about them.
	Resellers bool
}

// StartRow is one way others sell for the business.
type StartRow struct {
	Name string `json:"name"`
	What string `json:"what"`
	Gets string `json:"gets"`
}

// Start adds the screen a business sees while its affiliate programs are
// off, so that it finds them: what affiliates, resellers and distributors
// are, and one button that turns them on. The commission it asks for becomes
// the default plan of a business that has none.
func Start(p *filament.Panel, m *affiliates.Manager, o StartOptions) *filament.BaseResource[*StartRow] {
	o.Options = o.Options.withDefaults()
	title := "Affiliates"
	if o.Resellers {
		title = "Affiliates and resellers"
	}
	list := []*StartRow{{"Affiliates", "They share your link or code", "A commission on each sale"}}
	if o.Resellers {
		list = append(list, &StartRow{"Resellers", "They buy from you and sell at their own prices", "A discount on your products"},
			&StartRow{"Distributors", "Resellers who also bring you more resellers", "A larger discount"})
	}
	res := readOnlyList(filament.NewResource[*StartRow](StartSlug).
		ModelName(title).PluralModelName(title).
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-user-group").NavigationSort(0).
		RecordID(func(r *StartRow) string { return strings.ToLower(r.Name) }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanViewAny(func(ctx *filament.Context) bool { return o.Show == nil || o.Show(ctx) }))
	res.Table(func(t *tables.Table[*StartRow]) *tables.Table[*StartRow] {
		return t.Columns(
			tables.TextColumn[*StartRow]("name").Label("Who sells for you").Weight("bold"),
			tables.TextColumn[*StartRow]("what").Label("How it works"),
			tables.TextColumn[*StartRow]("gets").Label("What they get"),
		).HeaderActions(tables.Action[*StartRow]("turn_on").Label("Turn on").Icon("heroicon-power").Color("primary"). // primary: a button with words, not only an icon
																Authorize(func(ctx context.Context, _ *StartRow) bool {
				fc := filament.FromContext(ctx)
				return o.allow(ctx, "start") && (o.Show == nil || fc != nil && o.Show(fc))
			}).
			ModalHeading("Let others sell for you").
			Form(func(f *forms.Form) *forms.Form {
				return f.Schema(forms.TextInput("percent").Label("Commission for affiliates (%)").Default("10").
					HelperText("What an affiliate earns from each sale. You can change it later under Commission plans, or leave it empty for now."))
			}).
			Handle(func(ctx context.Context, _ *StartRow, data map[string]any) error {
				return turnOn(o.scopedGo(ctx), m, o, str(data["percent"]))
			}).SuccessMessage("Turned on. Reload the page to see the new screens in the menu."))
	})
	res.OnList(func(_ *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*StartRow, int, error) {
		return list, len(list), nil
	})
	p.Resource(res)
	p.WordKeys(StartSlug+".name", StartSlug+".what", StartSlug+".gets")
	return res
}

func turnOn(ctx context.Context, m *affiliates.Manager, o StartOptions, percent string) error {
	rate := 0.0
	if percent != "" {
		var err error
		if rate, err = strconv.ParseFloat(strings.TrimSuffix(percent, "%"), 64); err != nil || !(rate >= 0 && rate <= 100) {
			return fieldErr("percent", errors.New("enter a percentage from 0 to 100"))
		}
	}
	if rate > 0 {
		plans, err := m.Plans(ctx)
		if err != nil {
			return err
		}
		if len(plans) == 0 { // a business may have one from before it turned the programs off
			if _, err := m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true,
				Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: int(rate*100 + 0.5)}}}); err != nil {
				return fmt.Errorf("the first commission plan: %w", pErr(err))
			}
		}
	}
	if o.TurnOn == nil {
		return nil
	}
	return o.TurnOn(ctx)
}
