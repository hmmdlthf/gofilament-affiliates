package panels

import (
	"context"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/campaigns"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/golaravel/gofilament/pkg/planner"
	"github.com/golaravel/gofilament/pkg/saleskit"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/golaravel/gofilament/pkg/training"
)

// ToolkitScreens are an affiliate's screens of the toolkit; those the app
// doesn't offer are nil.
type ToolkitScreens struct {
	SalesKit *saleskit.Screens
	Leads    *leads.Screens
	Plan     *planner.Screens
	Pages    *campaigns.Screens
	Training *training.Screens
}

// addToolkit adds the sales kit, and what Options.Toolkit brings.
func addToolkit(p *filament.Panel, m *affiliates.Manager, o PortalOptions) ToolkitScreens {
	k := kitOf{o.Toolkit, m, o}
	s := ToolkitScreens{SalesKit: k.salesKit()}
	s.SalesKit.Screens(p)
	if o.Toolkit == nil {
		return s
	}
	news := k.news()
	rewards, far := k.rewards()
	p.Resource(news.Resource()).Resource(rewards)
	p.Widgets(news.Widget(), far)
	if s.Leads = k.leadScreens(); s.Leads != nil {
		s.Leads.Screens(p)
		w := s.Leads.Widget()
		w.Span(3)
		p.Widgets(w)
	}
	if s.Plan = k.planScreens(); s.Plan != nil {
		s.Plan.Screens(p)
		p.Widgets(s.Plan.Widget())
	}
	if s.Pages = k.pageScreens(); s.Pages != nil {
		s.Pages.Screens(p)
	}
	if s.Training = k.trainingScreens(); s.Training != nil {
		s.Training.Screens(p)
		w := s.Training.Progress("Your training")
		w.Description("Short lessons about what we sell and how to sell it.").Span(3)
		p.Widgets(w)
	}
	return s
}

// weeklyActions let an affiliate stop the weekly summary, on My details.
func weeklyActions(m *affiliates.Manager, o PortalOptions) []*tables.TableAction[*ProfileRow] {
	if o.Toolkit == nil {
		return nil
	}
	act := func(on bool) *tables.TableAction[*ProfileRow] {
		a := tables.Action[*ProfileRow]("weekly_off").Label("Stop the weekly email").Icon("heroicon-envelope")
		if on {
			a = tables.Action[*ProfileRow]("weekly_on").Label("Get the weekly email").Icon("heroicon-envelope")
		}
		return a.Visible(func(r *ProfileRow) bool { return r.active && r.noWeekly == on }).
			Handle(func(ctx context.Context, _ *ProfileRow, _ map[string]any) error {
				fc := filament.FromContext(ctx)
				if fc == nil {
					return errNotAffiliate
				}
				a, err := me(fc, m, o.Options, true)
				if err != nil {
					return err
				}
				_, err = m.SetWeekly(o.scoped(fc), a.ID, on)
				return pErr(err)
			})
	}
	return []*tables.TableAction[*ProfileRow]{act(false), act(true)}
}
