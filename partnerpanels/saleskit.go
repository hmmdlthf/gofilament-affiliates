package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/saleskit"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	texts "github.com/hmmdlthf/golaravel/pkg/saleskit"
)

// SalesKitSlug is the slug of the Sales kit screen.
const SalesKitSlug = saleskit.Slug

// SalesKitOptions are what a partner sells the product with, next to the
// leaflets of the brand studio: messages, presentations, price sheets. The
// app has the material; the partner's link, brand and prices come from the
// Seller.
type SalesKitOptions struct {
	// Ready is the material for one seller (required).
	Ready func(ctx context.Context, s Seller) ([]saleskit.Item, error)
	// Values are what placeholders in messages become, besides {link} (the
	// partner's link) and {name} (the partner). Placeholders explains them.
	Values       func(ctx context.Context, s Seller) map[string]string
	Placeholders []saleskit.Placeholder
	// Languages are the other languages the material is in
	// (saleskit.Item.Language), each with a tab.
	Languages []string
	// Kit keeps the messages partners write themselves, by their org
	// (TenantID). nil: only the ready ones.
	Kit *texts.Kit
	// Selling has the Website of resellers and distributors, for {link}: the
	// same one as the leaflets'.
	Selling SellingOptions
	// Demos adds a screen with workspaces full of examples to show. It
	// belongs to the same area of My team. nil: no such screen.
	Demos *DemoOptions
}

const ctxSeller = "partnerpanels.seller"

// salesKitScreen configures a partner's kit (nil without
// AgentOptions.SalesKit).
func salesKitScreen(m *partners.Manager, o AgentOptions) *saleskit.Screens {
	k := o.SalesKit
	if k == nil {
		return nil
	}
	// what it sells at which price, read once per request
	seller := func(ctx *filament.Context) (Seller, error) {
		if v, ok := ctx.Get(ctxSeller); ok {
			if s, ok := v.(Seller); ok {
				return s, nil
			}
		}
		p, err := o.PartnerOf(ctx)
		if err != nil {
			return Seller{}, err
		}
		s, err := k.Selling.sellerOf(ctx.GoContext(), m, p)
		if err == nil {
			ctx.Set(ctxSeller, s)
		}
		return s, err
	}
	cfg := saleskit.Config{Slug: SalesKitSlug, Group: cmp.Or(o.NavigationGroup, "Customers"), Kit: k.Kit, Languages: k.Languages,
		Owner: func(ctx *filament.Context) string {
			p, err := o.PartnerOf(ctx)
			if err != nil || !p.Status.Live() {
				return ""
			}
			return p.TenantID
		},
		Ready: func(ctx *filament.Context) ([]saleskit.Item, error) {
			s, err := seller(ctx)
			if err != nil {
				return nil, err
			}
			return k.Ready(ctx.GoContext(), s)
		},
		Values: func(ctx *filament.Context) (map[string]string, error) {
			s, err := seller(ctx)
			if err != nil {
				return nil, err
			}
			v := map[string]string{"link": s.Link, "name": s.Partner.Name}
			if k.Values != nil {
				maps.Copy(v, k.Values(ctx.GoContext(), s))
			}
			return v, nil
		},
		Placeholders: append([]saleskit.Placeholder{{Name: "link", Means: "your own link"}, {Name: "name", Means: "your name"}}, k.Placeholders...),
	}
	if t := o.Team; t != nil {
		cfg.CanSee = func(ctx *filament.Context) bool { return t.Level(ctx, AreaSalesKit).Sees() }
		cfg.CanEdit = func(ctx *filament.Context) bool { return t.Level(ctx, AreaSalesKit).Changes() }
	}
	s, err := saleskit.New(cfg)
	if err != nil {
		panic(err) // the app left out something New needs
	}
	return s
}

func addSalesKit(p *filament.Panel, m *partners.Manager, o AgentOptions) *saleskit.Screens {
	s := salesKitScreen(m, o)
	if s != nil {
		s.Screens(p)
	}
	return s
}

// salesKitTools are the partner's sales kit for AI apps.
func salesKitTools(m *partners.Manager, o AgentOptions, to ToolOptions, group string, kind partners.Kind, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	s := salesKitScreen(m, o)
	if s == nil {
		return nil
	}
	mine := func(ctx context.Context) *mcp.Result {
		p, err := partnerFor(ctx, o)
		if err == nil && p.Kind == kind {
			return nil
		}
		r := mcp.Error(errNoPartner.Error())
		return &r
	}
	item := func(r *saleskit.Row) map[string]any {
		it := map[string]any{"id": r.ID, "kind": r.Kind, "title": r.Title, "when_to_use": r.Note, "send": r.Share, "own": r.Own}
		if r.Language != "" {
			it["language"] = r.Language
		}
		if r.Link != "" {
			it["link"] = r.Link
		} else {
			it["written_as"] = r.Text
		}
		return it
	}
	out := []mcp.Tool{{
		Name: "sales_kit_list", Title: "List your sales kit", Group: group, Ability: to.ability(SalesKitSlug + ".viewAny"), Allow: allow, Annotations: readOnlyTool,
		Description: "What you sell with: messages, presentations and price sheets with your own link and today's prices. " +
			"send is the text as it goes to a customer. Returns {items, next_cursor, total}. It sends nothing.",
		Input: pagingProps(map[string]mcp.Schema{"search": mcp.String("Words in the title, kind, use, language or text")}),
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			page, limit, bad := toolPage(a)
			if bad == nil {
				bad = mine(ctx)
			}
			if bad != nil {
				return *bad, nil
			}
			list, err := s.List(toolCtx(ctx))
			if err != nil {
				return mcp.Result{}, err
			}
			q := strings.ToLower(strings.TrimSpace(a.String("search")))
			list = slices.DeleteFunc(list, func(r *saleskit.Row) bool {
				return !strings.Contains(strings.ToLower(r.Name()+" "+r.Kind+" "+r.Note+" "+r.Share), q)
			})
			var items []map[string]any
			for _, r := range pageOf(list, page, limit) {
				items = append(items, item(r))
			}
			return listResult(items, page, limit, len(list)), nil
		},
	}}
	out = append(out, demoTools(o, to, group, mine, allow)...)
	if o.SalesKit.Kit == nil {
		return out
	}
	words := []string{"{link} your own link", "{name} your name"}
	for _, p := range o.SalesKit.Placeholders {
		words = append(words, "{"+p.Name+"} "+p.Means)
	}
	return append(out, mcp.Tool{
		Name: "sales_kit_save", Title: "Save a message of your own", Group: group, Ability: to.change(SalesKitSlug + ".create"), Allow: allow, Annotations: changeTool,
		Description: "Adds a message to your sales kit, or changes one of your own. It sends nothing. The ready ones can't be changed: save your own version. " +
			"Placeholders are filled in whenever it is used: " + strings.Join(words, ", ") + ".",
		Input: mcp.Object(map[string]mcp.Schema{
			"id":    mcp.String("One of your own messages, to change it. Leave it out for a new one"),
			"title": mcp.String("A name for the message"),
			"text":  mcp.String("The message, in any language"),
			"note":  mcp.String("When to use it"),
		}, "title", "text"),
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			if bad := mine(ctx); bad != nil {
				return *bad, nil
			}
			r, err := s.Save(toolCtx(ctx), a.String("id"), a.String("title"), a.String("note"), a.String("text"))
			var v *forms.ValidationError
			switch {
			case errors.As(err, &v):
				for _, msg := range v.Errors {
					return mcp.Error("Nothing was saved: " + msg), nil
				}
			case errors.Is(err, filament.ErrRecordNotFound):
				return mcp.Error("That is not one of your own messages.", "call sales_kit_list for the ids"), nil
			case errors.Is(err, filament.ErrForbidden):
				return mcp.Error("You may not write messages."), nil
			}
			if err != nil {
				return mcp.Result{}, err
			}
			return mcp.JSON(item(r)), nil
		},
	})
}
