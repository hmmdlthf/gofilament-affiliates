package partnerpanels

import (
	"context"
	"errors"
	"fmt"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/training"
	lessons "github.com/hmmdlthf/golaravel/pkg/training"
)

// TrainingSlug is the slug of the Training screen.
const TrainingSlug = training.Slug

// TrainingOptions teach a partner and its employees the product and how to
// sell it.
type TrainingOptions struct {
	// Training keeps who finished what, by the partner's org (TenantID) and
	// the user (required).
	Training *lessons.Training
	// Lessons are the lessons of a kind of partner (required). None: that
	// kind has no such screen.
	Lessons func(kind partners.Kind) []lessons.Lesson
	// Values are what placeholders in the lessons become, besides {name} (the
	// partner).
	Values func(ctx context.Context, p *partners.Partner) map[string]string
}

// addTraining adds the lessons, which everyone in the team has, whatever else
// they may use. The first who finishes them completes the partner's training
// step.
func addTraining(p *filament.Panel, m *partners.Manager, o AgentOptions, kind partners.Kind) *training.Screens {
	if o.Training == nil {
		return nil
	}
	list := o.Training.Lessons(kind)
	if len(list) == 0 {
		return nil
	}
	group := "My team"
	if o.NavigationGroup != "" {
		group = o.NavigationGroup
	}
	s, err := training.New(training.Config{Training: o.Training.Training, Lessons: list, Group: group,
		Owner: func(ctx *filament.Context) string {
			pt, err := o.PartnerOf(ctx)
			if err != nil || !pt.Status.Live() {
				return ""
			}
			return pt.TenantID
		},
		Values: func(ctx *filament.Context) map[string]string {
			pt, err := o.PartnerOf(ctx)
			if err != nil {
				return nil
			}
			v := map[string]string{"name": pt.Name}
			if o.Training.Values != nil {
				for k, x := range o.Training.Values(ctx.GoContext(), pt) {
					v[k] = x
				}
			}
			return v
		},
		OnFinished: func(ctx *filament.Context, _, _ string) error {
			pt, err := o.PartnerOf(ctx)
			if err != nil || !pt.Steps[partners.StepTraining].IsZero() {
				return err
			}
			_, err = m.CompleteStep(ctx.GoContext(), pt.ID, partners.StepTraining, true, actor(ctx.GoContext()))
			if errors.Is(err, partners.ErrInvalid) {
				return nil // the app's own checklist has no training
			}
			return err
		},
	})
	if err != nil {
		panic(err) // a mistake in the app's lessons
	}
	s.Screens(p)
	w := s.Progress("Your training")
	w.Description("Short lessons about the product and how to sell it.").Span(3)
	p.Widgets(w)
	return s
}

// trained says how far each user of a partner is, for My team.
func (o AgentOptions) trained(ctx context.Context, p *partners.Partner) (func(user string) string, error) {
	if o.Training == nil {
		return nil, nil
	}
	list := o.Training.Lessons(p.Kind)
	if len(list) == 0 {
		return nil, nil
	}
	all, err := o.Training.Training.Everyone(ctx, p.TenantID)
	if err != nil {
		return nil, err
	}
	return func(user string) string {
		switch done, of := all[user].Count(list); done {
		case 0:
			return "Not started"
		case of:
			return "Finished"
		default:
			return fmt.Sprintf("%d of %d lessons", done, of)
		}
	}, nil
}
