package partnerpanels

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/campaigns"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	links "github.com/hmmdlthf/golaravel/pkg/campaigns"
	"github.com/hmmdlthf/golaravel/pkg/landing"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

const (
	// OwnPagesSlug is the slug of the pages partners make with their AI,
	// ReviewPagesSlug of the staff's list of them (Marketing.Review).
	OwnPagesSlug    = campaigns.SlugOwn
	ReviewPagesSlug = campaigns.SlugReview
)

// PageOptions are the looks of the partners' pages (MarketingOptions.Pages).
type PageOptions struct {
	// Location is where the times of own pages are told. nil: UTC.
	Location *time.Location

	// Brief is what a prompt for an AI says about a partner's page: a Visit
	// as Preview gives it. Required.
	Brief func(ctx context.Context, v *Visit) (landing.Brief, error)
	// Look is an address of the partner's own where only it can look at one
	// of its own pages by ID, or at the ready-made one (campaigns.PageID).
	// With staff also at one that was taken down. Required.
	Look func(ctx context.Context, p *partners.Partner, id string, staff bool) (string, error)
	// Picture is the address of a picture of a theme. Optional.
	Picture func(ctx context.Context, p *partners.Partner, theme string) string
	// Languages are those of the form, PromptLanguages those to ask an AI
	// for. The first is the usual one.
	Languages, PromptLanguages []forms.Option
	// Disk is where the partners' photos are kept, Directory the folder.
	// "": no photos.
	Disk, Directory string
	// Front is the partner's own website, whose front the page may be ("":
	// it has none). Optional.
	Front func(ctx context.Context, p *partners.Partner) string
	// FrontHint says what else changes then, such as where to sign in.
	FrontHint string
	// TakenDown is called after staff took a page down, such as to email the
	// partner. Optional.
	TakenDown func(ctx context.Context, p *partners.Partner, page *links.Own)
}

// Preview is the page of the partner whose org it is, also while it is
// switched off: the ready-made one (campaigns.PageID), or one of its own by
// ID. With staff also one that was taken down.
func (k *Marketing) Preview(ctx context.Context, org, id string, staff bool) (*Visit, error) {
	page, err := k.o.Campaigns.Page(ctx, org)
	if err != nil {
		return nil, err
	}
	v, err := k.visit(ctx, org, "", page)
	if err != nil || id == links.PageID {
		return v, err
	}
	x, html, err := k.o.Campaigns.Own(ctx, org, id)
	if errors.Is(err, links.ErrNotFound) || err == nil && !x.TakenDown.IsZero() && !staff {
		return nil, partners.ErrNotFound
	}
	v.Own = html
	return v, err
}

// Front is the page of the partner whose org it is when it wants it at the
// front of its own website. partners.ErrNotFound: it doesn't.
func (k *Marketing) Front(ctx context.Context, org string) (*Visit, error) {
	page, err := k.o.Campaigns.Page(ctx, org)
	if err != nil {
		return nil, err
	}
	if !page.Front || k.o.Pages == nil {
		return nil, partners.ErrNotFound
	}
	return k.Visit(ctx, org, "")
}

// pages adds PageOptions to the screens.
func (k *Marketing) pages(cfg *campaigns.Config, o AgentOptions) {
	x := k.o.Pages
	cfg.Languages, cfg.PhotoDisk, cfg.PhotoDirectory, cfg.FrontHint = x.Languages, x.Disk, x.Directory, x.FrontHint
	cfg.Themes = func(ctx *filament.Context) []landing.Theme {
		all := landing.Themes()
		if p, err := o.PartnerOf(ctx); err == nil && p.Kind == partners.Distributor { // its page has no prices
			all = slices.DeleteFunc(all, func(t landing.Theme) bool { return t.Parts[0] == landing.PartPrices })
		}
		return all
	}
	if x.Picture != nil {
		cfg.ThemePicture = func(ctx *filament.Context, id string) string {
			p, err := o.PartnerOf(ctx)
			if err != nil {
				return ""
			}
			return x.Picture(ctx.GoContext(), p, id)
		}
	}
	if x.Front != nil {
		cfg.Front = func(ctx *filament.Context) string {
			p, err := o.PartnerOf(ctx)
			if err != nil {
				return ""
			}
			return x.Front(ctx.GoContext(), p)
		}
	}
	cfg.Location = x.Location
	cfg.Look = func(ctx *filament.Context, id string) (string, error) {
		p, err := o.PartnerOf(ctx)
		if err != nil {
			return "", err
		}
		return x.Look(ctx.GoContext(), p, id, false)
	}
	cfg.Own = &campaigns.OwnConfig{Languages: x.PromptLanguages, Brief: func(ctx *filament.Context, topic string) (landing.Brief, error) {
		p, err := o.PartnerOf(ctx)
		if err != nil {
			return landing.Brief{}, err
		}
		page, err := k.o.Campaigns.Page(ctx.GoContext(), p.TenantID)
		if err != nil {
			return landing.Brief{}, err
		}
		if topic != "" {
			page.Topic = topic
		}
		v, err := k.visit(ctx.GoContext(), p.TenantID, "", page)
		if err != nil {
			return landing.Brief{}, err
		}
		return x.Brief(ctx.GoContext(), v)
	}}
}

// Review is the staff's list of the pages partners made themselves, to look
// at them and take one down. Put it in the platform's panel. nil without
// MarketingOptions.Pages.
func (k *Marketing) Review(canSee, canEdit func(*filament.Context) bool) *filament.BaseResource[*campaigns.ReviewRow] {
	x := k.o.Pages
	if x == nil {
		return nil
	}
	of := func(ctx context.Context, org string) (*partners.Partner, error) { return k.m.PartnerByTenant(ctx, org) }
	return campaigns.Review(campaigns.ReviewConfig{Campaigns: k.o.Campaigns, Group: PartnersGroup, Sort: 12, Location: x.Location, CanSee: canSee, CanEdit: canEdit,
		Name: func(ctx context.Context, org string) string {
			p, err := of(ctx, org)
			if err != nil {
				return ""
			}
			return p.Name
		},
		Look: func(ctx context.Context, org, id string) (string, error) {
			p, err := of(ctx, org)
			if errors.Is(err, partners.ErrNotFound) {
				return "", nil
			}
			if err != nil {
				return "", err
			}
			return x.Look(ctx, p, id, true)
		},
		TakenDown: func(ctx context.Context, org string, page *links.Own) {
			if p, err := of(ctx, org); err == nil && x.TakenDown != nil {
				x.TakenDown(ctx, p, page)
			}
		}})
}

// ownPageTools let an AI app that a partner connected write its page. It puts
// a draft in place; only the partner publishes it, on the screen.
func ownPageTools(s *campaigns.Screens, o AgentOptions, to ToolOptions, group string, allow func(context.Context, *mcp.Caller) bool, mine func(context.Context) *mcp.Result) []mcp.Tool {
	if o.Marketing.o.Pages == nil {
		return nil
	}
	item := func(r *campaigns.OwnRow) map[string]any {
		it := map[string]any{"id": r.ID, "name": r.Name, "state": r.State, "added": r.Added}
		if r.Look != "" {
			it["look_at_it"] = r.Look
		}
		if r.Reason != "" {
			it["why_it_was_taken_down"] = r.Reason
		}
		return it
	}
	fail := func(err error) (mcp.Result, error) {
		var v *forms.ValidationError
		switch {
		case errors.As(err, &v):
			return mcp.Error("Nothing was saved: " + v.Error()), nil
		case errors.Is(err, filament.ErrForbidden):
			return mcp.Error("You may not change the page."), nil
		case errors.Is(err, filament.ErrRecordNotFound):
			return mcp.Error("There is no such page. own_pages_list has them."), nil
		}
		return mcp.Result{}, err
	}
	return []mcp.Tool{{
		Name: "own_pages_list", Title: "List your own landing pages", Group: group, Ability: to.ability(OwnPagesSlug + ".viewAny"), Allow: allow, Annotations: readOnlyTool,
		Description: "The landing pages you made with an AI, the newest first, with which one visitors see and a link to look at each. With id: that one, with its HTML. " +
			"Without one of them, visitors see the ready-made page. Changes nothing.",
		Input: mcp.Object(map[string]mcp.Schema{"id": mcp.String("A page's id, to get its HTML too")}),
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			if bad := mine(ctx); bad != nil {
				return *bad, nil
			}
			if id := a.String("id"); id != "" {
				r, err := s.OwnPage(toolCtx(ctx), id)
				if err != nil {
					return fail(err)
				}
				it := item(r)
				it["html"] = r.HTML
				return mcp.JSON(it), nil
			}
			list, err := s.Owns(toolCtx(ctx))
			if err != nil {
				return fail(err)
			}
			items := []map[string]any{}
			for _, r := range list {
				items = append(items, item(r))
			}
			return mcp.JSON(map[string]any{"items": items, "total": len(items)}), nil
		},
	}, {
		Name: "own_pages_prompt", Title: "Get the rules for your landing page", Group: group, Ability: to.ability(OwnPagesSlug + ".viewAny"), Allow: allow, Annotations: readOnlyTool,
		Description: "What to know before you write a landing page for this partner: what they sell, what is true, the marks for the form, phone number and prices, and the rules. " +
			"Read it first, then write the page and give it to own_pages_draft. Changes nothing.",
		Input: mcp.Object(map[string]mcp.Schema{
			"about":    mcp.String("What the page is about, as it is called on the screen, e.g. for restaurants. Leave it out for the usual page"),
			"language": mcp.String("The language's code, e.g. en, si, ta or ar"),
			"style":    mcp.String("How it should look and sound"),
			"wish":     mcp.String("What else the partner wants"),
		}),
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			if bad := mine(ctx); bad != nil {
				return *bad, nil
			}
			fc := toolCtx(ctx)
			topic, names, err := topicOf(fc, s, a.String("about"))
			if err != nil {
				return mcp.Result{}, err
			}
			if names != "" {
				return mcp.Error("about is one of " + names), nil
			}
			all, err := s.Prompts(fc, campaigns.Wishes{Topic: topic, Style: a.String("style"), Lang: a.String("language"), Wish: a.String("wish")})
			if err != nil {
				return fail(err)
			}
			return mcp.Text(all[0].Text + "\nGive the whole file to own_pages_draft instead of answering with it."), nil
		},
	}, {
		Name: "own_pages_draft", Title: "Put a draft of your landing page in place", Group: group, Ability: to.change(OwnPagesSlug + ".create"), Allow: allow, Annotations: changeTool,
		Description: "Checks the HTML of a landing page and keeps it as a draft, with a link to look at it. Visitors don't see it: the partner publishes it on the screen Pages from my AI. " +
			"Read own_pages_prompt first. If something has to change, nothing is saved and you get the list.",
		Input: mcp.Object(map[string]mcp.Schema{
			"name": mcp.String("A name for the partner's list, e.g. Christmas page"),
			"html": mcp.String("The whole HTML file"),
		}, "name", "html"),
		Summary: func(a mcp.Args) string { return "Put the draft " + a.String("name") + " in place" },
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			if bad := mine(ctx); bad != nil {
				return *bad, nil
			}
			r, report, err := s.AddOwn(toolCtx(ctx), a.String("name"), a.String("html"))
			if err != nil {
				return fail(err)
			}
			if len(report.Problems) > 0 {
				return mcp.Error("Nothing was saved. Put this right and send the whole file again:\n- " + strings.Join(report.Problems, "\n- ")), nil
			}
			it := item(r)
			it["next"] = "Show the partner the link. They publish it under Marketing > Pages from my AI."
			if len(report.Notes) > 0 {
				it["notes"] = report.Notes
			}
			return mcp.JSON(it), nil
		},
	}}
}

// topicOf finds what a page is about by a part of its name ("": not asked).
// names are there when nothing fits.
func topicOf(ctx *filament.Context, s *campaigns.Screens, about string) (id, names string, err error) {
	about = strings.ToLower(strings.TrimSpace(about))
	if about == "" {
		return "", "", nil
	}
	list, err := s.Topics(ctx)
	if err != nil {
		return "", "", err
	}
	var all []string
	for _, t := range list {
		if strings.Contains(strings.ToLower(t.Name), about) {
			return t.ID, "", nil
		}
		all = append(all, t.Name)
	}
	return "", strings.Join(all, "; "), nil
}
