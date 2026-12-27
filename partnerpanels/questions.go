package partnerpanels

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/support"
	"github.com/golaravel/gofilament/pkg/tables"
)

// Customer questions: a reseller who wants to answers its customers' help
// chat first, and passes on what it can't solve (gofilament's support.Inbox).

// QuestionOptions let resellers answer their customers' help chat first. It
// is off for each reseller until it turns it on.
type QuestionOptions struct {
	// Service is the app's help chat (required).
	Service *support.Service
	// PassTo is the panel that gets what a reseller passes on (required), and
	// PassName its name on the button.
	PassTo, PassName string
	// Panels are the panels customers ask from; questions from others never
	// go to a reseller (required).
	Panels []string
	// Customer names a customer's workspace.
	Customer func(ctx context.Context, tenantID string) string
	// Skip, when set, keeps a question away from the reseller, such as one
	// its own people asked while they worked in the customer's workspace.
	Skip func(ctx context.Context, t *support.Ticket) bool
	// OnNew tells a reseller that a customer waits, by email for example.
	OnNew func(ctx context.Context, p *partners.Partner, t *support.Ticket)
	// Wait is how long a customer waits before the question is passed on by
	// itself (default 24 hours).
	Wait time.Duration
}

// Questions routes customers' questions to their resellers.
type Questions struct {
	m *partners.Manager
	o QuestionOptions

	mu    sync.Mutex
	known map[string]knownCustomer
}

// knownCustomer remembers for a moment whose customer a workspace is: a list
// asks it for every row.
type knownCustomer struct {
	org string
	at  time.Time
}

const targetPrefix = "partner:"

// NewQuestions checks the options. Pass the result as AgentOptions.Questions,
// then call Attach and Run.
func NewQuestions(m *partners.Manager, o QuestionOptions) (*Questions, error) {
	if o.Service == nil || o.PassTo == "" || len(o.Panels) == 0 {
		return nil, errors.New("partnerpanels: QuestionOptions needs Service, PassTo and Panels")
	}
	if o.Wait <= 0 {
		o.Wait = 24 * time.Hour
	}
	return &Questions{m: m, o: o, known: map[string]knownCustomer{}}, nil
}

// Attach hands new questions to resellers. next decides about all others,
// such as filament.SupportParent. Call it once every panel is registered: a
// panel sets a hook of its own then.
func (q *Questions) Attach(next func(ctx context.Context, t *support.Ticket) string) {
	q.o.Service.SetParent(func(ctx context.Context, t *support.Ticket) string {
		if p := q.reseller(ctx, t); p != nil {
			return targetPrefix + p.TenantID
		}
		if next == nil {
			return ""
		}
		return next(ctx, t)
	})
	q.o.Service.SetAnswerer(func(ctx context.Context, t *support.Ticket) string {
		if p := q.at(ctx, t.TargetPanel); p != nil {
			return p.Name
		}
		return ""
	})
	q.o.Service.OnEvent(func(ev any) {
		e, ok := ev.(*support.TicketEscalatedEvent)
		if !ok || q.o.OnNew == nil || !strings.HasPrefix(e.TargetPanel, targetPrefix) {
			return
		}
		ctx := context.Background()
		if p := q.at(ctx, e.TargetPanel); p != nil {
			q.o.OnNew(ctx, p, e.Ticket)
		}
	})
}

// reseller is who answers a new question first, nil for the platform. When
// it can't be read it is the platform too, so that nobody waits in vain.
func (q *Questions) reseller(ctx context.Context, t *support.Ticket) *partners.Partner {
	if t == nil || t.TenantID == "" || !slices.Contains(q.o.Panels, t.PanelID) || q.o.Skip != nil && q.o.Skip(ctx, t) {
		return nil
	}
	org, err := q.orgOf(ctx, t.TenantID)
	if err != nil {
		slog.ErrorContext(ctx, "partnerpanels: whose customer asks", "tenant", t.TenantID, "error", err)
		return nil
	}
	p := q.at(ctx, targetPrefix+org)
	if p == nil || !p.AnswersFirst {
		return nil
	}
	return p
}

// at is the active reseller of a target, nil for any other.
func (q *Questions) at(ctx context.Context, target string) *partners.Partner {
	org, ok := strings.CutPrefix(target, targetPrefix)
	if !ok || org == "" {
		return nil
	}
	p, err := q.m.PartnerByTenant(ctx, org)
	if err != nil || p.Kind != partners.Reseller || p.Status != partners.Active {
		return nil
	}
	return p
}

// orgOf is the workspace of the reseller a customer belongs to, "" for none.
func (q *Questions) orgOf(ctx context.Context, tenantID string) (string, error) {
	a, err := q.m.AttributionFor(ctx, tenantID)
	if errors.Is(err, partners.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if a.PartnerKind != partners.Reseller {
		return "", nil
	}
	p, err := q.m.Partner(ctx, a.PartnerID)
	if err != nil {
		return "", err
	}
	return p.TenantID, nil
}

// theirs reports whether the customer who asked is still the target's. An
// answer counts for a few seconds.
func (q *Questions) theirs(ctx context.Context, target string, t *support.Ticket) bool {
	q.mu.Lock()
	k, ok := q.known[t.TenantID]
	q.mu.Unlock()
	if !ok || time.Since(k.at) > 5*time.Second {
		org, err := q.orgOf(ctx, t.TenantID)
		if err != nil {
			return false
		}
		k = knownCustomer{org, time.Now()}
		q.mu.Lock()
		if len(q.known) > 5000 {
			clear(q.known)
		}
		q.known[t.TenantID] = k
		q.mu.Unlock()
	}
	return k.org != "" && target == targetPrefix+k.org
}

// Sweep passes on every question that waited too long, and those of
// resellers who no longer answer them: turned off, not active, or the
// customer has left. It returns how many.
func (q *Questions) Sweep(ctx context.Context) (int, error) {
	list, err := q.o.Service.Store().ListTickets(ctx, support.TicketFilter{Mode: support.ModeLive})
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, t := range list {
		if !strings.HasPrefix(t.TargetPanel, targetPrefix) || t.Status == support.StatusResolved || t.Status == support.StatusClosed {
			continue
		}
		p := q.at(ctx, t.TargetPanel)
		since := support.WaitingSince(t)
		reason := ""
		switch {
		case p == nil:
			reason = "Its reseller is not active."
		case !p.AnswersFirst:
			reason = p.Name + " no longer answers customers first."
		case !q.theirs(ctx, t.TargetPanel, t):
			reason = "It is no longer a customer of " + p.Name + "."
		case !since.IsZero() && q.m.Now().Sub(since) >= q.o.Wait:
			reason = p.Name + " didn't answer in time."
		default:
			continue
		}
		ok, err := q.o.Service.PassOn(ctx, t.ID, q.o.PassTo, reason)
		if err != nil {
			errs = append(errs, err)
		} else if ok {
			n++
		}
	}
	return n, errors.Join(errs...)
}

// Run sweeps every few minutes until ctx ends.
func (q *Questions) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if _, err := q.Sweep(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "partnerpanels: questions that waited too long", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// addQuestions adds the reseller's screen.
func addQuestions(p *filament.Panel, m *partners.Manager, o AgentOptions, group string) *support.Inbox {
	q := o.Questions
	if q == nil {
		return nil
	}
	me := func(ctx *filament.Context) *partners.Partner {
		pt, err := o.PartnerOf(ctx)
		if err != nil || pt.Kind != partners.Reseller || pt.Status != partners.Active {
			return nil
		}
		return pt
	}
	box, err := support.NewInbox(support.InboxConfig{Service: q.o.Service, PassTo: q.o.PassTo, PassName: q.o.PassName, Customer: q.o.Customer,
		Target: func(ctx *filament.Context) string {
			if pt := me(ctx); pt != nil && pt.TenantID != "" {
				return targetPrefix + pt.TenantID
			}
			return ""
		},
		Allow: q.theirs, Sees: func(ctx *filament.Context, t *support.Ticket) bool { return o.care(ctx).Has(t.TenantID) }, Group: group, Sort: 4})
	if err != nil {
		panic(err) // NewQuestions checked what it needs
	}
	name := payPick(q.o.PassName, "Support")
	const you, them = "you", "platform"
	box.Resource.CanViewAny(func(ctx *filament.Context) bool {
		pt, err := o.PartnerOf(ctx)
		return err == nil && pt.Kind == partners.Reseller
	})
	box.Resource.ExtendTable(func(t *tables.Table[*support.Question]) *tables.Table[*support.Question] {
		return t.HeaderActions(tables.Action[*support.Question]("who").Label("Who answers first?").Icon("heroicon-adjustments-horizontal").
			ModalHeading("Who answers your customers first?").
			ModalDescription("Customers ask in the help chat of their shop. The assistant answers what it can. This is about the questions it hands to a person.").
			Authorize(func(ctx context.Context, _ *support.Question) bool {
				fc := filament.FromContext(ctx)
				return fc != nil && me(fc) != nil && o.Team.Level(fc, AreaProgram).Changes()
			}).
			Form(func(f *forms.Form) *forms.Form {
				who := forms.Radio("who").Label("Who answers first").OptionsUsing(func(context.Context) []forms.Option {
					return []forms.Option{
						{Value: you, Label: "We do", Description: "You get an email for each new question, and pass on what you can't solve. After a day without an answer, " + name + " takes over. You see questions asked from now on."},
						{Value: them, Label: name + " does", Description: "You don't see the questions."},
					}
				}).
					DefaultUsing(func(ctx context.Context) any {
						if fc := filament.FromContext(ctx); fc != nil {
							if pt := me(fc); pt != nil && pt.AnswersFirst {
								return you
							}
						}
						return them
					})
				return f.Schema(who)
			}).
			Handle(func(ctx context.Context, _ *support.Question, data map[string]any) error {
				fc := filament.FromContext(ctx)
				if fc == nil {
					return errNoPartner
				}
				pt := me(fc)
				if pt == nil {
					return errNoPartner
				}
				on := str(data["who"]) == you
				if !on && str(data["who"]) != them {
					return pFieldErr("who", errors.New("choose who answers"))
				}
				if _, err := m.UpdatePartner(ctx, pt.ID, actor(ctx), func(x *partners.Partner) error { x.AnswersFirst = on; return nil }); err != nil {
					return pErr(err)
				}
				if !on {
					_, err := q.Sweep(ctx) // nobody waits for an answer that won't come
					return err
				}
				return nil
			}).SuccessMessage("Saved"))
	})
	p.Resource(box.Resource)
	w := box.Widget()
	w.Span(3).VisibleWhen(o.sees(AreaQuestions, box.HasWaiting))
	p.Widgets(w)
	return box
}
