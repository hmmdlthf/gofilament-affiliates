package partners

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/billing"
)

// Journeys: where each of a partner's customers (or a distributor's
// resellers) is on the way from signing up to running on its own. Most steps
// tick themselves, from what the platform knows; the partner adds steps of
// its own, a note, a next date and who looks after the customer.

// CustomerStep is a step a new customer takes in the app, known to
// Options.CustomerProgress: "Products added", "First sale" ...
type CustomerStep struct {
	Key   string
	Label string
	// Next is what is left to do while the step isn't done: "Add products".
	Next string
	// Message is what the partner can send the customer about it.
	// {{customer}} and {{partner}} are replaced.
	Message string
}

// Journey steps the engine knows itself.
const (
	JourneySignedUp = "signed_up"
	JourneyPlan     = "plan"
	// A distributor's resellers.
	JourneyInvited       = "invited"
	JourneyApplied       = "applied"
	JourneyApproved      = "approved"
	JourneyAgreement     = "agreement"
	JourneyAccount       = "account"
	JourneyPrices        = "prices"
	JourneyFirstCustomer = "first_customer"
)

// Journey stages besides the key of the step that comes next.
const (
	// StageOwn: only the partner's own steps are left.
	StageOwn      = "own"
	StageFinished = "finished"
	StageStopped  = "stopped"
)

// Stage is a column of the journey board: a step to do, or how it ended.
type Stage struct{ Key, Label string }

// JourneyStep is one step of a journey.
type JourneyStep struct {
	Key   string
	Label string
	Next  string
	// Own steps are the partner's, ticked by hand.
	Own  bool
	Done bool
	// DoneAt is zero when the step is done and nobody knows since when.
	DoneAt  time.Time
	message string
}

// Journey is one customer (or reseller) and how far it is.
type Journey struct {
	// ID is the attribution's, the reseller's partner id, or the id of an
	// invitation that isn't used yet.
	ID string
	// TenantID is the customer's workspace ("" for a reseller).
	TenantID  string
	Name      string
	StartedAt time.Time
	Steps     []JourneyStep
	// Stage is the key of the first step not done, or StageOwn,
	// StageFinished or StageStopped.
	Stage string
	// Next is what to do now ("" when finished or stopped).
	Next string
	// LastAt is when the customer last got a step further.
	LastAt time.Time
	// Attention: the partner should do something, and Why.
	Attention bool
	Why       string
	// Message is ready to send to the customer about the next step.
	Message string
	Card    JourneyCard
	// waiting is on the platform, not on the customer: never stuck.
	waiting bool
	// invite is the invitation a reseller came from: its card carries on.
	invite string
}

// Open reports whether the journey is still going.
func (j *Journey) Open() bool { return j.Stage != StageFinished && j.Stage != StageStopped }

// DoneCount is how many steps are done.
func (j *Journey) DoneCount() int {
	n := 0
	for _, s := range j.Steps {
		if s.Done {
			n++
		}
	}
	return n
}

// JourneyCard is what the partner keeps about one journey.
type JourneyCard struct {
	ID        string `json:"id"`
	PartnerID string `json:"partner_id"`
	// Done are the partner's own steps ticked, by key.
	Done map[string]time.Time `json:"done,omitempty"`
	Note string               `json:"note,omitempty"`
	// NextAt is the day to follow up; until then the customer isn't stuck.
	NextAt time.Time `json:"next_at,omitzero"`
	// Owner is who in the partner's team looks after the customer, and
	// UserID their user ("" for a name typed by hand). With a UserID the app
	// may know a newer name.
	Owner  string `json:"owner,omitempty"`
	UserID string `json:"user_id,omitempty"`
	// Closed ends the journey by hand: StageFinished or StageStopped.
	Closed   string    `json:"closed,omitempty"`
	ClosedAt time.Time `json:"closed_at,omitzero"`
	// Reminded is the last reminder sent, so each goes once.
	Reminded string `json:"reminded,omitempty"`
	// HealthAt is when to look at the customer's health again, and
	// HealthReminded the last reminder about it.
	HealthAt       time.Time `json:"health_at,omitzero"`
	HealthReminded string    `json:"health_reminded,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
	CreatedAt      time.Time `json:"created_at"`
	Version        int       `json:"version"`
}

func (c *JourneyCard) ver() *int { return &c.Version }
func (c *JourneyCard) doc() Doc {
	return Doc{Kind: kindJourney, ID: c.ID, K1: c.PartnerID, CreatedAt: c.CreatedAt}
}

// OwnStep is a step a partner adds for all its customers.
type OwnStep struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// ownSteps is a partner's list of own steps.
type ownSteps struct {
	ID        string    `json:"id"` // the partner
	Steps     []OwnStep `json:"steps"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (s *ownSteps) ver() *int { return &s.Version }
func (s *ownSteps) doc() Doc  { return Doc{Kind: kindOwnSteps, ID: s.ID, CreatedAt: s.CreatedAt} }

const maxOwnSteps = 20

// ownStepsDays after everything else is done, own steps nobody ticked no
// longer keep a journey open: the customer runs on its own.
const ownStepsDays = 30

// OwnSteps are the steps the partner added; until it saves its own list,
// Options.OwnSteps for its kind.
func (m *Manager) OwnSteps(ctx context.Context, partnerID string) ([]OwnStep, error) {
	s, err := get[ownSteps](ctx, m.store, kindOwnSteps, partnerID)
	if err == nil {
		return s.Steps, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	var out []OwnStep
	for i, l := range m.starterSteps[p.Kind] {
		out = append(out, OwnStep{Key: fmt.Sprintf("starter%d", i+1), Label: l})
	}
	return out, nil
}

// SetOwnSteps saves the partner's own steps, in order. A step that keeps its
// text, or only changes its text in place, keeps its ticks.
func (m *Manager) SetOwnSteps(ctx context.Context, partnerID string, labels []string) ([]OwnStep, error) {
	old, err := m.OwnSteps(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	var clean []string
	for _, l := range labels {
		l = strings.TrimSpace(l)
		if l == "" || slices.ContainsFunc(clean, func(x string) bool { return strings.EqualFold(x, l) }) {
			continue
		}
		if len([]rune(l)) > 80 {
			return nil, fmt.Errorf("%w: keep each step under 80 characters", ErrInvalid)
		}
		clean = append(clean, l)
	}
	if len(clean) > maxOwnSteps {
		return nil, fmt.Errorf("%w: at most %d steps", ErrInvalid, maxOwnSteps)
	}
	steps := make([]OwnStep, len(clean))
	used := map[string]bool{}
	for i, l := range clean {
		steps[i].Label = l
		for _, o := range old {
			if strings.EqualFold(o.Label, l) {
				steps[i].Key, used[o.Key] = o.Key, true
			}
		}
	}
	for i := range steps {
		if steps[i].Key != "" {
			continue
		}
		// reworded: same place in a list of the same length
		if len(old) == len(steps) && !used[old[i].Key] {
			steps[i].Key, used[old[i].Key] = old[i].Key, true
			continue
		}
		steps[i].Key = newID("step")
	}
	_, err = change[ownSteps](ctx, m, kindOwnSteps, partnerID, func(s *ownSteps) error { s.Steps = steps; return nil })
	if errors.Is(err, ErrNotFound) {
		err = m.create(ctx, &ownSteps{ID: partnerID, Steps: steps, CreatedAt: m.now()})
	}
	return steps, err
}

// JourneyStages are the columns of a partner kind's journey board, in order.
func (m *Manager) JourneyStages(k Kind) []Stage {
	var out []Stage
	for _, s := range m.journeySteps(k) {
		if s.Next != "" {
			out = append(out, Stage{s.Key, s.Next})
		}
	}
	return append(out, Stage{StageOwn, "Your own steps"}, Stage{StageFinished, "Finished"}, Stage{StageStopped, "Stopped"})
}

// journeySteps are the steps that tick themselves, in order.
func (m *Manager) journeySteps(k Kind) []JourneyStep {
	if k == Distributor {
		return []JourneyStep{
			{Key: JourneyInvited, Label: "Invited"},
			{Key: JourneyApplied, Label: "Applied", Next: "Apply",
				message: "Hi {{customer}}, your invitation to become our reseller is waiting. Can I help you with the application?"},
			{Key: JourneyApproved, Label: "Approved", Next: "Application review"},
			{Key: JourneyAgreement, Label: "Agreement signed", Next: "Sign the agreement",
				message: "Hi {{customer}}, you're approved. The next step is to accept the agreement in your reseller panel. Any questions about it?"},
			{Key: JourneyAccount, Label: "Account ready", Next: "Finish the account",
				message: "Hi {{customer}}, a few details are still missing in your reseller panel. The Getting started list on your dashboard shows them."},
			{Key: JourneyPrices, Label: "Prices set", Next: "Set prices",
				message: "Hi {{customer}}, your account is ready. Next, set the prices your customers pay. Shall we go through them together?"},
			{Key: JourneyFirstCustomer, Label: "First customer", Next: "Find the first customer",
				message: "Hi {{customer}}, you're all set to sell. Do you have a first customer in mind? I'm happy to help."},
		}
	}
	out := []JourneyStep{{Key: JourneySignedUp, Label: "Signed up"}}
	for _, s := range m.customerSteps {
		out = append(out, JourneyStep{Key: s.Key, Label: s.Label, Next: s.Next, message: s.Message})
	}
	return append(out, JourneyStep{Key: JourneyPlan, Label: "Plan active", Next: "Start a plan",
		message: "Hi {{customer}}, are you ready to choose your plan? Tell me if you'd like help picking the right one."})
}

// Journeys are the journeys of the partner's customers (a distributor's: its
// resellers and open invitations): the ones needing attention first, then
// the newest.
func (m *Manager) Journeys(ctx context.Context, partnerID string) ([]*Journey, error) {
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	return m.journeys(ctx, p, "", nil)
}

// Journey is one of the partner's journeys.
func (m *Manager) Journey(ctx context.Context, partnerID, id string) (*Journey, error) {
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, ErrNotFound
	}
	list, err := m.journeys(ctx, p, id, nil)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// UpdateJourney changes what the partner keeps about a journey: its own
// ticks (keys of OwnSteps), the note, the next date, who looks after it, and
// whether it ended.
func (m *Manager) UpdateJourney(ctx context.Context, partnerID, id string, fn func(c *JourneyCard) error) (*Journey, error) {
	j, err := m.Journey(ctx, partnerID, id)
	if err != nil {
		return nil, err
	}
	apply := func(c *JourneyCard) error {
		was := c.Closed
		if c.Done == nil {
			c.Done = map[string]time.Time{}
		}
		if err := fn(c); err != nil {
			return err
		}
		if c.Closed != "" && c.Closed != StageFinished && c.Closed != StageStopped {
			return fmt.Errorf("%w: a journey ends finished or stopped", ErrInvalid)
		}
		if c.Closed != was {
			c.ClosedAt = time.Time{}
			if c.Closed != "" {
				c.ClosedAt = m.now()
			}
		}
		c.Note, c.Owner = strings.TrimSpace(c.Note), strings.TrimSpace(c.Owner)
		if len([]rune(c.Note)) > 5000 || len([]rune(c.Owner)) > 120 {
			return fmt.Errorf("%w: the note or the name is too long", ErrInvalid)
		}
		c.UpdatedAt = m.now()
		return nil
	}
	if err := m.changeCard(ctx, partnerID, j, apply); err != nil {
		return nil, err
	}
	return m.Journey(ctx, partnerID, id)
}

// FollowUps are the partner's open journeys that have a day to follow up
// (JourneyCard.NextAt), the soonest first.
func (m *Manager) FollowUps(ctx context.Context, partnerID string) ([]*Journey, error) {
	cards, err := m.cards(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	var out []*Journey
	for id, c := range cards {
		if c.NextAt.IsZero() || c.Closed != "" {
			continue
		}
		j, err := m.Journey(ctx, partnerID, id)
		if errors.Is(err, ErrNotFound) {
			continue // not theirs any more, or an invitation that was used
		}
		if err != nil {
			return nil, err
		}
		if j.Open() {
			out = append(out, j)
		}
	}
	slices.SortFunc(out, func(a, b *Journey) int {
		return cmp.Or(a.Card.NextAt.Compare(b.Card.NextAt), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

// FollowUp writes down what came of a follow-up, in the journey's note, and
// plans the next one (zero: none).
func (m *Manager) FollowUp(ctx context.Context, partnerID, id, text string, next time.Time) error {
	_, err := m.UpdateJourney(ctx, partnerID, id, func(c *JourneyCard) error {
		if text = strings.TrimSpace(text); text != "" {
			// the newest first, and what no longer fits goes
			note := []rune(m.now().Format("2 Jan 2006") + ": " + text + "\n" + c.Note)
			c.Note = string(note[:min(len(note), 5000)])
		}
		c.NextAt = next
		return nil
	})
	return err
}

// changeCard changes a journey's card, made on first use.
func (m *Manager) changeCard(ctx context.Context, partnerID string, j *Journey, fn func(c *JourneyCard) error) error {
	for range 3 {
		_, err := change[JourneyCard](ctx, m, kindJourney, j.ID, fn)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		c := j.Card // a reseller's starts from its invitation's
		c.ID, c.PartnerID, c.Version, c.CreatedAt = j.ID, partnerID, 0, m.now()
		c.Done = maps.Clone(c.Done)
		if err := fn(&c); err != nil {
			return err
		}
		if err := m.create(ctx, &c); !errors.Is(err, ErrDuplicate) {
			return err
		}
	}
	return ErrConflict
}

// journeys builds the partner's journeys; only the one with id when set,
// and only those keep accepts (asked before billing is, so a job over every
// partner stays cheap: Stage and Next are not final yet).
func (m *Manager) journeys(ctx context.Context, p *Partner, id string, keep func(j *Journey, stuckDays int) bool) ([]*Journey, error) {
	set, err := m.Settings(ctx)
	if err != nil {
		return nil, err
	}
	var list []*Journey
	if p.Kind == Distributor {
		list, err = m.resellerJourneys(ctx, p, id)
	} else {
		list, err = m.customerJourneys(ctx, p, id)
	}
	if err != nil || len(list) == 0 {
		return nil, err
	}
	own, err := m.OwnSteps(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	cards := map[string]*JourneyCard{}
	if id != "" {
		for _, key := range []string{id, list[0].invite} {
			c, err := get[JourneyCard](ctx, m.store, kindJourney, key)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return nil, err
			}
			if err == nil {
				cards[key] = c
			}
		}
	} else {
		all, _, err := find[JourneyCard](ctx, m.store, kindJourney, Filter{K1: p.ID})
		if err != nil {
			return nil, err
		}
		for _, c := range all {
			cards[c.ID] = c
		}
	}
	var out []*Journey
	for _, j := range list {
		c := cards[j.ID]
		if c == nil {
			c = cards[j.invite]
		}
		if c != nil && c.PartnerID == p.ID {
			j.Card = *c
		}
		for _, s := range own {
			at, ok := j.Card.Done[s.Key]
			j.Steps = append(j.Steps, JourneyStep{Key: s.Key, Label: s.Label, Next: s.Label, Own: true, Done: ok, DoneAt: at})
		}
		j.LastAt = j.StartedAt
		for _, s := range j.Steps {
			if s.Done && s.DoneAt.After(j.LastAt) {
				j.LastAt = s.DoneAt
			}
		}
		if keep != nil && !keep(j, set.CustomerStuckDays) {
			continue
		}
		if p.Kind != Distributor {
			m.planStep(ctx, p, j)
		}
		m.settleJourney(p, j, set.CustomerStuckDays)
		out = append(out, j)
	}
	slices.SortStableFunc(out, func(a, b *Journey) int {
		if a.Attention != b.Attention {
			if a.Attention {
				return -1
			}
			return 1
		}
		if a.Attention {
			return a.LastAt.Compare(b.LastAt) // the longest waiting first
		}
		return b.StartedAt.Compare(a.StartedAt)
	})
	return out, nil
}

// customerJourneys are the partner's current customers, with the steps the
// app knows.
func (m *Manager) customerJourneys(ctx context.Context, p *Partner, id string) ([]*Journey, error) {
	var attrs []*Attribution
	if id != "" {
		a, err := m.Attribution(ctx, id)
		if errors.Is(err, ErrNotFound) || (err == nil && (a.PartnerID != p.ID || !a.Live())) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		attrs = append(attrs, a)
	} else {
		var err error
		if attrs, _, err = m.Attributions(ctx, AttributionQuery{PartnerID: p.ID, Live: true}); err != nil || len(attrs) == 0 {
			return nil, err
		}
	}
	facts := map[string]map[string]time.Time{}
	if m.customerProgress != nil {
		ids := make([]string, len(attrs))
		for i, a := range attrs {
			ids[i] = a.TenantID
		}
		var err error
		if facts, err = m.customerProgress(ctx, ids); err != nil {
			return nil, err
		}
	}
	out := make([]*Journey, 0, len(attrs))
	for _, a := range attrs {
		j := &Journey{ID: a.ID, TenantID: a.TenantID, Name: payPick(a.CustomerLabel, a.TenantID), StartedAt: a.StartedAt,
			Steps: m.journeySteps(p.Kind)}
		for i := range j.Steps {
			s := &j.Steps[i]
			if s.Key == JourneySignedUp {
				s.Done, s.DoneAt = true, a.StartedAt
			} else if at, ok := facts[a.TenantID][s.Key]; ok {
				s.Done, s.DoneAt = true, at
			}
		}
		out = append(out, j)
	}
	return out, nil
}

// planStep asks billing whether the customer's plan runs, and its name for
// a reseller, who sees it anyway (agents keep the privacy-safe one).
func (m *Manager) planStep(ctx context.Context, p *Partner, j *Journey) {
	if m.billing == nil {
		return
	}
	if p.Kind == Reseller {
		if c, err := m.billing.CustomerByTenant(ctx, j.TenantID); err == nil {
			j.Name = payPick(c.Name, j.Name)
		}
	}
	if s, err := m.billing.LiveSubscription(ctx, j.TenantID); err == nil {
		for i := range j.Steps {
			if j.Steps[i].Key == JourneyPlan {
				if j.Steps[i].Done = s.Status == billing.Active || s.Status == billing.PastDue; !j.Steps[i].Done {
					continue
				}
				// it runs since it was ordered, or since its trial ended
				j.Steps[i].DoneAt = s.CreatedAt
				if s.TrialEnd.After(s.CreatedAt) && !s.TrialEnd.After(m.now()) {
					j.Steps[i].DoneAt = s.TrialEnd
				}
				if j.Steps[i].DoneAt.After(j.LastAt) {
					j.LastAt = j.Steps[i].DoneAt
				}
			}
		}
	}
}

// resellerJourneys are a distributor's resellers and its invitations nobody
// has used yet.
func (m *Manager) resellerJourneys(ctx context.Context, d *Partner, id string) ([]*Journey, error) {
	invites := map[string]*Invite{}
	all, _, err := find[Invite](ctx, m.store, kindInvite, Filter{K1: string(Reseller)})
	if err != nil {
		return nil, err
	}
	for _, i := range all {
		if i.ParentID == d.ID {
			invites[i.ID] = i
		}
	}
	list, err := m.Resellers(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	var out []*Journey
	for _, p := range list {
		inv := invites[p.InviteID]
		delete(invites, p.InviteID)
		if id != "" && p.ID != id {
			continue
		}
		j, err := m.resellerJourney(ctx, p, inv)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	for _, i := range invites {
		if !i.UsedAt.IsZero() || !i.CanceledAt.IsZero() || (id != "" && i.ID != id) {
			continue
		}
		j := &Journey{ID: i.ID, Name: payPick(i.Name, i.Email), StartedAt: i.CreatedAt, Steps: m.journeySteps(Distributor)}
		j.Steps[0].Done, j.Steps[0].DoneAt = true, i.CreatedAt
		if !m.now().Before(i.ExpiresAt) {
			j.Why = "The invitation expired. Invite them again."
		}
		out = append(out, j)
	}
	return out, nil
}

func (m *Manager) resellerJourney(ctx context.Context, p *Partner, inv *Invite) (*Journey, error) {
	j := &Journey{ID: p.ID, Name: p.Name, StartedAt: p.AppliedAt, Steps: m.journeySteps(Distributor), invite: p.InviteID}
	done := map[string]time.Time{JourneyInvited: p.AppliedAt, JourneyApplied: p.AppliedAt}
	if inv != nil {
		j.StartedAt = inv.CreatedAt
		done[JourneyInvited] = inv.CreatedAt
	}
	if !p.ApprovedAt.IsZero() {
		done[JourneyApproved] = p.ApprovedAt
		pending, err := m.PendingAgreements(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if len(pending) == 0 {
			var at time.Time
			acc, _, err := find[Acceptance](ctx, m.store, kindAcceptance, Filter{K1: p.ID})
			if err != nil {
				return nil, err
			}
			for _, a := range acc { // the first one signed
				if at.IsZero() || a.AcceptedAt.Before(at) {
					at = a.AcceptedAt
				}
			}
			done[JourneyAgreement] = at
		}
	}
	if !p.ActivatedAt.IsZero() {
		done[JourneyAccount] = p.ActivatedAt
	}
	attrs, _, err := m.Attributions(ctx, AttributionQuery{PartnerID: p.ID})
	if err != nil {
		return nil, err
	}
	var first time.Time
	for _, a := range attrs {
		if first.IsZero() || a.StartedAt.Before(first) {
			first = a.StartedAt
		}
	}
	if len(attrs) > 0 {
		done[JourneyFirstCustomer] = first
	}
	// one that sells at the list price has none of its own
	if len(p.SellPrices) > 0 || len(p.Prices) > 0 || len(attrs) > 0 {
		done[JourneyPrices] = time.Time{}
	}
	for i := range j.Steps {
		at, ok := done[j.Steps[i].Key]
		j.Steps[i].Done, j.Steps[i].DoneAt = ok, at
	}
	switch p.Status {
	case Applied, UnderReview:
		j.waiting = true
	case Suspended:
		j.Why = "Their account is suspended."
	case Rejected:
		j.Stage = StageStopped
	case Terminated:
		j.Stage = StageStopped
	}
	return j, nil
}

// settleJourney decides the stage, what comes next and whether the partner should
// step in. The steps are complete by now.
func (m *Manager) settleJourney(p *Partner, j *Journey, stuckDays int) {
	now := m.now()
	stuck := time.Duration(stuckDays) * day
	stage, next, message := StageFinished, "", ""
	var lastAuto time.Time
	for _, s := range j.Steps {
		if s.Done {
			if !s.Own && s.DoneAt.After(lastAuto) {
				lastAuto = s.DoneAt
			}
			continue
		}
		if stage != StageFinished {
			continue
		}
		stage, next, message = s.Key, s.Next, s.message
		if s.Own {
			stage = StageOwn
			if now.Sub(lastAuto) >= ownStepsDays*day {
				stage, next = StageFinished, ""
			}
			break
		}
	}
	if j.Stage == "" { // not stopped already
		j.Stage = payPick(j.Card.Closed, stage)
	}
	if !j.Open() {
		next = ""
	}
	j.Next = next
	if j.Stage != StageStopped {
		if message == "" {
			message = "Hi {{customer}}, how is it going? Tell me if I can help with anything."
		}
		j.Message = greet(message, p, j.Name)
	}
	switch {
	case j.Stage == StageStopped:
		j.Why = ""
	case !j.Card.NextAt.IsZero():
		j.Why = ""
		if !now.Before(j.Card.NextAt) {
			j.Why = "Follow-up was planned for " + j.Card.NextAt.Format("2 Jan 2006") + "."
		}
	case j.Stage == StageFinished:
		j.Why = ""
	case j.Why != "" || j.waiting:
	case now.Sub(j.LastAt) >= stuck:
		j.Why = fmt.Sprintf("No progress for %d days.", int(now.Sub(j.LastAt)/day))
	}
	j.Attention = j.Why != ""
}

// EventJourneysWaiting: customers (a distributor's: resellers) of a partner
// need its attention since the last reminder (Partner, Journeys). Each stop
// and each planned follow-up is reported once.
const EventJourneysWaiting = "partners.journeys.waiting"

// RemindJourneys tells partners which of their customers got stuck or are
// due a follow-up, one event per partner, and returns how many went. RunDue
// calls it about once an hour.
func (m *Manager) RemindJourneys(ctx context.Context) (int, error) {
	set, err := m.Settings(ctx)
	if err != nil || set.Reminders.Off {
		return 0, err
	}
	now := m.now()
	key := func(j *Journey) string {
		if !j.Card.NextAt.IsZero() {
			return "next:" + j.Card.NextAt.Format(time.DateOnly)
		}
		return fmt.Sprintf("stuck:%d", j.LastAt.Unix())
	}
	sent := 0
	err = m.eachPartner(ctx, []Status{Onboarding, Active}, func(p *Partner) error {
		list, err := m.journeys(ctx, p, "", func(j *Journey, stuckDays int) bool {
			at := j.Card.NextAt
			if at.IsZero() {
				at = j.LastAt.Add(time.Duration(stuckDays) * day)
			}
			return j.Card.Closed != StageStopped && due(at, now) && j.Card.Reminded != key(j)
		})
		if err != nil {
			// one partner's trouble must not stop the others' reminders
			m.log.Error("partners: customer reminders", "partner", p.ID, "error", err)
			return nil
		}
		var fresh []*Journey
		for _, j := range list {
			if !j.Attention {
				continue
			}
			k, first := key(j), false
			if err := m.changeCard(ctx, p.ID, j, func(c *JourneyCard) error {
				first = c.Reminded != k
				c.Reminded = k
				return nil
			}); err != nil {
				return err
			}
			if first {
				fresh = append(fresh, j)
			}
		}
		if len(fresh) > 0 {
			m.send(ctx, EventJourneysWaiting, Event{Partner: p, Journeys: fresh})
			sent++
		}
		return nil
	})
	return sent, err
}
