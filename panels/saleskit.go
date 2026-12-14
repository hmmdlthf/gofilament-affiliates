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

// KitRow is one asset of the affiliate's sales kit, ready to share.
type KitRow struct {
	ID      string `json:"id"`
	Product string `json:"product"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Note    string `json:"note,omitempty"`
	// Share is the link with the affiliate's code, or the text with their
	// link in it.
	Share string `json:"share"`
	open  string
}

// mySalesKit is every product's assets, made ready for the signed-in
// affiliate: search for a product, open the presentation, copy the link.
func mySalesKit(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*KitRow] {
	res := ownOnly(filament.NewResource[*KitRow]("my-sales-kit").
		ModelName("Sales asset").PluralModelName("Sales kit").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-presentation-chart-bar").NavigationSort(1).
		RecordID(func(r *KitRow) string { return r.ID }))
	res.Table(func(t *tables.Table[*KitRow]) *tables.Table[*KitRow] {
		return t.Columns(
			tables.TextColumn[*KitRow]("product").Label("Product").Weight("bold"),
			tables.BadgeColumn[*KitRow]("kind").Label("Kind").Colors(map[string]string{"Presentation": "primary", "Web page": "info", "Download": "gray", "Text to reuse": "warning"}),
			tables.TextColumn[*KitRow]("title").Label("Asset"),
			tables.TextColumn[*KitRow]("note").Label("When to use it"),
			tables.TextColumn[*KitRow]("share").Label("Your link or text").Copyable().Limit(90),
		).Actions(
			tables.Action[*KitRow]("open").Label("Open").Icon("heroicon-arrow-top-right-on-square").
				Visible(func(r *KitRow) bool { return r.open != "" }).URL(func(r *KitRow) string { return r.open }),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*KitRow, int, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, 0, nil
		}
		kit, err := m.SalesKit(o.scoped(ctx), a.ID, "")
		if err != nil {
			return nil, 0, pErr(err)
		}
		rows := kitRows(kit)
		// Search picks a product (or finds an asset by name).
		q := strings.ToLower(search)
		out := rows[:0]
		for _, r := range rows {
			if q == "" || strings.Contains(strings.ToLower(r.Product+" "+r.Title+" "+r.Note), q) {
				out = append(out, r)
			}
		}
		return pageOf(out, page, perPage), len(out), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*KitRow, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, err
		}
		kit, err := m.SalesKit(o.scoped(ctx), a.ID, "")
		if err != nil {
			return nil, pErr(err)
		}
		for _, r := range kitRows(kit) {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})
	return res
}

func kitRows(kit *affiliates.Kit) []*KitRow {
	var rows []*KitRow
	for _, p := range kit.Products {
		for i, a := range p.Assets {
			r := &KitRow{ID: p.Product.ID + "-" + strconv.Itoa(i), Product: p.Product.Name, Kind: assetKindLabels[string(a.Kind)],
				Title: a.Title, Note: a.Note, Share: a.Share}
			if a.Kind != affiliates.AssetText {
				r.open = a.Share
			}
			rows = append(rows, r)
		}
	}
	return rows
}
