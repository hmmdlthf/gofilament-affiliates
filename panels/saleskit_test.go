package panels_test

import (
	"context"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
)

func TestAdminProducts(t *testing.T) {
	a := newApp(t)
	ctx := affiliates.ForTenant(context.Background(), "vendor")
	assets := []map[string]any{
		{"kind": "presentation", "title": "Pitch deck", "url": "https://sales.test/p/university-revenue", "note": "Before the demo"},
		{"kind": "text", "title": "First email", "text": "See {link}"},
	}
	if code, out := a.call(t, "vendor", "POST", "affiliate-products", map[string]any{"name": "University Revenue", "summary": "For finance teams", "asset_items": assets}); code >= 300 {
		t.Fatalf("create: %d %s", code, out)
	}
	bad := []map[string]any{{"kind": "link", "title": "Demo", "url": "javascript:alert(1)"}}
	if code, out := a.call(t, "vendor", "POST", "affiliate-products", map[string]any{"name": "Bad", "asset_items": bad}); code != 422 || !strings.Contains(out, "asset_items") {
		t.Fatalf("bad link: %d %s", code, out)
	}
	_, out := a.call(t, "vendor", "GET", "affiliate-products", nil)
	if !strings.Contains(out, "University Revenue") || !strings.Contains(out, "1 presentation, 1 text to reuse") {
		t.Fatalf("list: %s", out)
	}
	list, _ := a.m.Products(ctx)
	if len(list) != 1 || len(list[0].Assets) != 2 {
		t.Fatalf("saved: %+v", list)
	}
	if _, out := a.call(t, "other", "GET", "affiliate-products", nil); strings.Contains(out, "University Revenue") {
		t.Fatalf("leak: %s", out)
	}
	if code, out := a.call(t, "vendor", "DELETE", "affiliate-products/"+list[0].ID, nil); code >= 300 {
		t.Fatalf("delete: %d %s", code, out)
	}
	if list, _ = a.m.Products(ctx); len(list) != 0 {
		t.Fatal("deleted product still listed")
	}
}

func TestPortalSalesKit(t *testing.T) {
	a := newPortal(t, false)
	ctx := affiliates.ForTenant(context.Background(), "vendor")
	if _, err := a.m.SaveProgram(ctx, affiliates.Program{Currency: "LKR"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.SaveProduct(ctx, affiliates.Product{Name: "University Revenue", Assets: []affiliates.Asset{
		{Kind: affiliates.AssetPresentation, Title: "Pitch deck", URL: "https://sales.test/p/university-revenue"},
		{Kind: affiliates.AssetText, Title: "First email", Text: "Have a look: {link}"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.SaveProduct(ctx, affiliates.Product{Name: "GoPOS", Assets: []affiliates.Asset{
		{Kind: affiliates.AssetLink, Title: "Demo video", URL: "https://sales.test/gopos"},
	}}); err != nil {
		t.Fatal(err)
	}
	_, tok, _ := a.m.Invite(ctx, affiliates.InviteRequest{Email: "kasun@x.test", Name: "Kasun"})
	k, err := a.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	codes, _, _ := a.m.Codes(ctx, k.ID, 1, 10)
	for _, c := range codes {
		a.m.SetCodeActive(ctx, c.ID, false)
	}
	if _, err := a.m.CreateCode(ctx, k.ID, "KASUN", ""); err != nil {
		t.Fatal(err)
	}
	token := a.login(t, "vendor", "kasun@x.test", "correct horse")
	code, out := a.do("GET", "resources/my-sales-kit", "vendor", token, "")
	if code != 200 {
		t.Fatalf("kit: %d %s", code, out)
	}
	for _, want := range []string{"https://sales.test/p/university-revenue?ref=KASUN", "Have a look: https://shop.test/r/KASUN", "https://sales.test/gopos?ref=KASUN", "Presentation"} {
		if !strings.Contains(out, want) {
			t.Errorf("kit is missing %q: %s", want, out)
		}
	}
	_, out = a.do("GET", "resources/my-sales-kit?search=gopos", "vendor", token, "")
	if strings.Contains(out, "university-revenue") || !strings.Contains(out, "gopos") {
		t.Errorf("search for a product: %s", out)
	}
	if code, _ := a.do("GET", "resources/my-sales-kit", "vendor", "", ""); code == 200 {
		t.Error("the kit opened without signing in")
	}
}
