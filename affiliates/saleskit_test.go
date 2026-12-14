package affiliates_test

import (
	"context"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

func TestProductsAndSalesKit(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		ctx := tenant("vendor")
		for _, bad := range []affiliates.Product{
			{Name: " "},
			{Name: "x", Assets: []affiliates.Asset{{Kind: affiliates.AssetLink, Title: "Demo", URL: "javascript:alert(1)"}}},
			{Name: "x", Assets: []affiliates.Asset{{Kind: affiliates.AssetLink, Title: "Demo", URL: "/relative"}}},
			{Name: "x", Assets: []affiliates.Asset{{Kind: affiliates.AssetText, Title: "Email"}}},
			{Name: "x", Assets: []affiliates.Asset{{Kind: "video", Title: "Clip", URL: "https://x.test"}}},
			{Name: "x", Assets: []affiliates.Asset{{Kind: affiliates.AssetFile, URL: "https://x.test/a.pdf"}}},
		} {
			_, err := e.m.SaveProduct(ctx, bad)
			is(t, err, affiliates.ErrInvalid)
		}

		uni := must(e.m.SaveProduct(ctx, affiliates.Product{Name: "University Revenue", Summary: "Revenue for universities", Ref: "unirev", Sort: 1,
			Assets: []affiliates.Asset{
				{Kind: affiliates.AssetPresentation, Title: "Pitch deck", URL: "https://sales.test/p/university-revenue", Note: "Show it before the demo"},
				{Kind: affiliates.AssetFile, Title: "Brochure", URL: "https://sales.test/files/unirev.pdf"},
				{Kind: affiliates.AssetText, Title: "First email", Text: "Hello, see {link} (code {code})."},
				{}, // a blank row from the form is dropped
			}}))
		eq(t, "blank asset dropped", len(uni.Assets), 3)
		pos := must(e.m.SaveProduct(ctx, affiliates.Product{Name: "GoPOS", Sort: 0}))
		old := must(e.m.SaveProduct(ctx, affiliates.Product{Name: "Old thing"}))
		ok(t, e.m.DeleteProduct(ctx, old.ID))
		list := must(e.m.Products(ctx))
		if len(list) != 2 || list[0].ID != pos.ID || list[1].ID != uni.ID {
			t.Fatalf("products: want GoPOS then University Revenue, archived left out; got %d", len(list))
		}
		// Another tenant sees none of them.
		eq(t, "other tenant", len(must(e.m.Products(tenant("other")))), 0)

		// The app adds every presentation of a product, with nothing to enter.
		e.assets = func(_ context.Context, p *affiliates.Product) []affiliates.Asset {
			if p.Ref != "unirev" {
				return nil
			}
			return []affiliates.Asset{{Kind: affiliates.AssetPresentation, Title: "Short deck", URL: "https://sales.test/p/unirev-short?lang=en"}}
		}

		a := e.affiliate(t, ctx, "kasun@agents.test", "Kasun Perera")
		codes, _, _ := e.m.Codes(ctx, a.ID, 1, 50)
		for _, c := range codes {
			_, err := e.m.SetCodeActive(ctx, c.ID, false)
			ok(t, err)
		}
		kit := must(e.m.SalesKit(ctx, a.ID, ""))
		eq(t, "no code yet", kit.Code, "")
		eq(t, "link without a code", kit.Products[1].Assets[0].Share, "https://sales.test/p/university-revenue")

		e.code(t, ctx, a, "KASUN")
		kit = must(e.m.SalesKit(ctx, a.ID, ""))
		eq(t, "code", kit.Code, "KASUN")
		eq(t, "referral link", kit.Link, "https://shop.test/r/KASUN")
		eq(t, "products", len(kit.Products), 2)
		as := kit.Products[1].Assets
		eq(t, "assets with the app's", len(as), 4)
		eq(t, "deck carries the code", as[0].Share, "https://sales.test/p/university-revenue?ref=KASUN")
		eq(t, "file as it is", as[1].Share, "https://sales.test/files/unirev.pdf")
		eq(t, "text filled in", as[2].Share, "Hello, see https://shop.test/r/KASUN (code KASUN).")
		eq(t, "auto asset", as[3].Auto, true)
		eq(t, "auto deck keeps its query", as[3].Share, "https://sales.test/p/unirev-short?lang=en&ref=KASUN")
		if as[0].Auto {
			t.Error("a saved asset is not automatic")
		}

		_, err := e.m.SalesKit(ctx, a.ID, "NOPE")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.Suspend(ctx, a.ID, "staff", "test")
		ok(t, err)
		_, err = e.m.SalesKit(ctx, a.ID, "")
		is(t, err, affiliates.ErrStatus)

		// Saving again replaces the kit.
		uni.Assets = []affiliates.Asset{{Kind: affiliates.AssetLink, Title: "Demo video", URL: "https://sales.test/v"}}
		uni = must(e.m.SaveProduct(ctx, *uni))
		if len(uni.Assets) != 1 || !strings.Contains(uni.Assets[0].Title, "video") {
			t.Fatalf("assets after save: %+v", uni.Assets)
		}
	})
}
