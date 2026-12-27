package partnerpanels_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	links "github.com/hmmdlthf/golaravel/pkg/campaigns"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

func TestOwnPages(t *testing.T) {
	ctx := context.Background()
	const html = "<!DOCTYPE html><html><head><title>T</title></head><body><h1>Hello</h1><div>{{form}}</div></body></html>"
	for _, kind := range []partners.Kind{partners.Agent, partners.Reseller, partners.Distributor} {
		a := marketingApp(t, kind)
		k := a.opts.Marketing
		tools := map[partners.Kind]mcp.Provider{partners.Agent: partnerpanels.AgentTools(a.m, a.opts), partners.Reseller: partnerpanels.ResellerTools(a.m, a.opts), partners.Distributor: partnerpanels.DistributorTools(a.m, a.opts)}[kind].(mcp.Set)
		call := func(name string, args mcp.Args, want string) string {
			t.Helper()
			fc := filamentContext(t, "1")
			filament.NewResource[struct{}]("any").SerializeList(fc, nil)
			for _, tool := range tools.Tools {
				if tool.Name != name {
					continue
				}
				r, err := tool.Handle(fc.GoContext(), nil, args)
				if err != nil {
					t.Fatal(name, err)
				}
				b, _ := json.Marshal(r)
				if out := strings.ReplaceAll(string(b), `\"`, `"`); strings.Contains(out, want) {
					return out
				} else {
					t.Fatalf("%s %s: no %q in %s", kind, name, want, out)
				}
			}
			t.Fatal("no tool", name)
			return ""
		}
		form := a.want(200, "1", "GET", "resources/"+partnerpanels.MyPageSlug+"/form?id=page", nil)
		if strings.Contains(form, "Price list") != (kind != partners.Distributor) || !strings.Contains(form, "at the front of my own website") {
			t.Errorf("%s: the looks: %s", kind, form)
		}

		// the partner's AI puts a draft in place, and nobody sees it
		call("own_pages_prompt", mcp.Args{"about": "banks"}, "about is one of")
		call("own_pages_prompt", mcp.Args{"about": "café", "wish": "blue sky"}, "For cafés")
		call("own_pages_draft", mcp.Args{"name": "Bad", "html": "<h1>Hi</h1>"}, "form is missing")
		call("own_pages_draft", mcp.Args{"name": "Mine", "html": html}, "/look/")
		var list struct {
			Data []struct{ ID, State string }
		}
		path := "resources/" + partnerpanels.OwnPagesSlug
		if err := json.Unmarshal([]byte(a.want(200, "1", "GET", path, nil)), &list); err != nil || len(list.Data) != 1 || list.Data[0].State != "Not published" {
			t.Fatalf("%s: %+v %v", kind, list, err)
		}
		id := list.Data[0].ID
		call("own_pages_list", mcp.Args{}, `"total":1`)
		call("own_pages_list", mcp.Args{"id": id}, "Hello")
		call("own_pages_list", mcp.Args{"id": "x"}, "no such page")
		if _, err := k.Visit(ctx, "org", ""); !errors.Is(err, partners.ErrNotFound) {
			t.Fatalf("%s: a draft turned the page on: %v", kind, err)
		}
		if v, err := k.Preview(ctx, "org", id, false); err != nil || v.Own != html {
			t.Fatalf("%s: a look at the draft: %+v %v", kind, v, err)
		}
		if v, err := k.Preview(ctx, "org", links.PageID, false); err != nil || v.Own != "" {
			t.Fatalf("%s: a look at the ready-made page: %+v %v", kind, v, err)
		}

		// published, it is for the page and campaigns about the same thing
		a.want(200, "1", "POST", path+"/"+id+"/actions/publish", map[string]any{})
		usual := map[bool]string{true: "join", false: "app"}[kind == partners.Distributor]
		for name, topic := range map[string]string{"Same": usual, "Other": "cafe"} {
			a.want(201, "1", "POST", "resources/"+partnerpanels.CampaignsSlug, map[string]any{"name": name, "where": "Facebook", "topic": topic})
		}
		for code, own := range map[string]bool{"": true, "same": true, "other": false} {
			if v, err := k.Visit(ctx, "org", code); err != nil || (v.Own != "") != own || v.Usual != own {
				t.Fatalf("%s %q: %+v %v", kind, code, v, err)
			}
		}
		if _, err := k.Front(ctx, "org"); !errors.Is(err, partners.ErrNotFound) {
			t.Fatalf("%s: at the front without being asked: %v", kind, err)
		}
		a.want(200, "1", "PUT", "resources/"+partnerpanels.MyPageSlug+"/page", map[string]any{"front": true})
		if v, err := k.Front(ctx, "org"); err != nil || v.Own == "" {
			t.Fatalf("%s: the front: %+v %v", kind, v, err)
		}

		// staff see it, and can take it down
		staff := k.Review(func(*filament.Context) bool { return true }, func(*filament.Context) bool { return true })
		fc := filamentContext(t, "1")
		if _, err := staff.InvokeAction(fc, "org:"+id, "take_down", map[string]any{"reason": "Not true"}); err != nil {
			t.Fatal(kind, err)
		}
		if len(a.told) != 1 || a.told[0] != a.p.Name+": Not true" {
			t.Fatalf("%s: told %v", kind, a.told)
		}
		if v, err := k.Visit(ctx, "org", ""); err != nil || v.Own != "" {
			t.Fatalf("%s: still there: %+v %v", kind, v, err)
		}
		if _, err := k.Preview(ctx, "org", id, false); !errors.Is(err, partners.ErrNotFound) {
			t.Fatalf("%s: a look at one taken down: %v", kind, err)
		}
		if v, err := k.Preview(ctx, "org", id, true); err != nil || v.Own == "" {
			t.Fatalf("%s: staff look: %v", kind, err)
		}
	}
}
