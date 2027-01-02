package panels

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
)

// ProductRow is a product and its sales kit, as the admin screen shows it.
type ProductRow struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Summary    string           `json:"summary,omitempty"`
	Ref        string           `json:"ref,omitempty"`
	Sort       int              `json:"sort"`
	Assets     string           `json:"assets"`
	AssetItems []map[string]any `json:"asset_items"`
}

var assetKindLabels = map[string]string{
	string(affiliates.AssetPresentation): "Presentation",
	string(affiliates.AssetLink):         "Web page",
	string(affiliates.AssetFile):         "Download",
	string(affiliates.AssetText):         "Text to reuse",
}

func productRow(p *affiliates.Product) *ProductRow {
	r := &ProductRow{ID: p.ID, Name: p.Name, Summary: p.Summary, Ref: p.Ref, Sort: p.Sort}
	count := map[affiliates.AssetKind]int{}
	for _, a := range p.Assets {
		count[a.Kind]++
		r.AssetItems = append(r.AssetItems, map[string]any{"kind": string(a.Kind), "title": a.Title, "url": a.URL, "text": a.Text, "note": a.Note})
	}
	var parts []string
	for _, k := range affiliates.AssetKinds {
		if n := count[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, strings.ToLower(assetKindLabels[string(k)])))
		}
	}
	r.Assets = strings.Join(parts, ", ")
	if r.Assets == "" {
		r.Assets = "None yet"
	}
	return r
}

// productsResource is the business's products, each with what affiliates
// use to sell it.
func productsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*ProductRow] {
	res := filament.NewResource[*ProductRow]("affiliate-products").
		ModelName("Product").PluralModelName("Products & sales kit").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-presentation-chart-bar").NavigationSort(4).
		RecordID(func(r *ProductRow) string { return r.ID })
	res.Table(func(t *tables.Table[*ProductRow]) *tables.Table[*ProductRow] {
		return t.Columns(
			tables.TextColumn[*ProductRow]("name").Label("Product").Weight("bold"),
			tables.TextColumn[*ProductRow]("summary").Label("What it is").Limit(80),
			tables.TextColumn[*ProductRow]("assets").Label("Sales kit"),
			tables.TextColumn[*ProductRow]("ref").Label("Ref"),
		).Actions(tables.EditAction[*ProductRow]())
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(
			forms.Section("Product").Columns(2).Schema(
				forms.TextInput("name").Label("Name").Required(),
				forms.TextInput("ref").Label("Product or category ref").HelperText("The ref your sales and commission rules use, if any"),
				forms.Textarea("summary").Label("What it is and who it is for").ColumnSpan(2),
				forms.TextInput("sort").Label("Order in the kit").Numeric().Default("0"),
			),
			forms.Section("Sales kit").Description("What affiliates use to sell it. Presentation and web page links carry each affiliate's code, so the sale is theirs. In text, {link} becomes the affiliate's referral link and {code} their code.").Schema(
				forms.Repeater("asset_items").Label("Assets").Grid(2).AddActionLabel("Add an asset").Schema(
					forms.Select("kind").Label("Kind").Required().Default(string(affiliates.AssetPresentation)).Options(assetKindLabels),
					forms.TextInput("title").Label("Title").Required(),
					forms.TextInput("url").Label("Address (https://…)").HelperText("For a presentation, web page or download"),
					forms.TextInput("note").Label("When to use it"),
					forms.Textarea("text").Label("Text to reuse (email, message, call script)").Rows(4).ColumnSpan(2),
				),
			),
		)
	})
	read := func(id string, data map[string]any) affiliates.Product {
		sort, _ := strconv.Atoi(str(data["sort"]))
		p := affiliates.Product{ID: id, Name: str(data["name"]), Summary: str(data["summary"]), Ref: str(data["ref"]), Sort: sort}
		for _, it := range items(data["asset_items"]) {
			p.Assets = append(p.Assets, affiliates.Asset{Kind: affiliates.AssetKind(str(it["kind"])), Title: str(it["title"]),
				URL: str(it["url"]), Text: str(it["text"]), Note: str(it["note"])})
		}
		return p
	}
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		_, err := m.SaveProduct(o.scoped(ctx), read("", data))
		return productErr(err)
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		_, err := m.SaveProduct(o.scoped(ctx), read(id, data))
		return productErr(err)
	})
	res.OnDelete(func(ctx *filament.Context, id string) error {
		return pErr(m.DeleteProduct(o.scoped(ctx), id))
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*ProductRow, int, error) {
		list, err := m.Products(o.scoped(ctx))
		if err != nil {
			return nil, 0, err
		}
		var rows []*ProductRow
		for _, p := range list {
			if search == "" || strings.Contains(strings.ToLower(p.Name+" "+p.Summary), strings.ToLower(search)) {
				rows = append(rows, productRow(p))
			}
		}
		return pageOf(rows, page, perPage), len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*ProductRow, error) {
		p, err := m.Product(o.scoped(ctx), id)
		if err != nil || p.Archived {
			return nil, fmt.Errorf("record not found")
		}
		return productRow(p), nil
	})
	return res
}

func productErr(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "asset") {
		return fieldErr("asset_items", err)
	}
	return fieldErr("name", err)
}
