package affiliates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// ---- the offer -------------------------------------------------------------------------------

// RuleText says a commission rule in words: "10% on everything",
// "$2.00 per unit on product p-1, first purchase only".
func RuleText(r Rule, currency string) string {
	var what string
	switch r.Type {
	case Percent:
		what = strconv.FormatFloat(float64(r.Rate)/100, 'f', -1, 64) + "%"
	default:
		per := r.Per
		if per == "" {
			per = PerSale
		}
		what = payment.FormatMoney(r.Amount, currency) + " per " + string(per)
	}
	on := "everything"
	switch r.Match {
	case MatchCategory:
		on = "category " + strings.Join(r.Refs, ", ")
	case MatchProduct:
		on = "product " + strings.Join(r.Refs, ", ")
	}
	out := what + " on " + on
	switch r.Duration {
	case FirstPurchase:
		out += ", first purchase only"
	case ForMonths:
		out += fmt.Sprintf(", for %d months", r.Months)
	}
	return out
}

// OfferText is what a plan pays, in words (the default plan for an empty
// id); "" when there is no plan.
func (m *Manager) OfferText(ctx context.Context, planID string) string {
	plan, err := m.planOf(ctx, &Affiliate{PlanID: planID})
	if err != nil || len(plan.Rules) == 0 {
		return ""
	}
	cur := ""
	if prog, err := m.Program(ctx); err == nil {
		cur = prog.Currency
	}
	parts := make([]string, 0, len(plan.Rules))
	for _, r := range plan.Rules {
		parts = append(parts, RuleText(r, cur))
	}
	return strings.Join(parts, "; ")
}

// ---- invitations -----------------------------------------------------------------------------

// ResendInvite renews a pending invitation (expired or not): a new expiry
// and a new link, sent again through EventInvited (Reason "resent").
func (m *Manager) ResendInvite(ctx context.Context, id, by string) (*Invite, string, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, "", err
	}
	if len(m.key) == 0 {
		return nil, "", fmt.Errorf("%w: Options.LinkKey is required for invitations", ErrDisabled)
	}
	i, err := change[Invite](ctx, m, kindInvite, id, func(i *Invite) error {
		if i.Status != InvitePending {
			return fmt.Errorf("%w: the invitation is %s", ErrStatus, i.Status)
		}
		i.ExpiresAt, i.SentAt = m.now().Add(m.inviteTTL), m.now()
		delete(i.Reminded, EventRemindInvite)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	m.emit(EventInvited, i.TenantID, Event{Invite: i, Reason: "resent", Offer: m.OfferText(ctx, i.PlanID)})
	return i, m.inviteToken(i), nil
}

// ---- joining ---------------------------------------------------------------------------------

// RejectWith turns an application down; tell says the reason may go in
// the email to the applicant (Event.ShareReason).
func (m *Manager) RejectWith(ctx context.Context, id, by, reason string, tell bool) (*Affiliate, error) {
	a, err := m.move(ctx, id, []Status{Pending}, Rejected, by, reason)
	if err != nil {
		return nil, err
	}
	m.emit(EventAffiliatePrefix+string(Rejected), a.TenantID, Event{Affiliate: a, Reason: reason, ShareReason: tell && strings.TrimSpace(reason) != ""})
	return a, nil
}

// activeEvent fires the active event with the affiliate's referral code
// and link, making a code when they have none.
func (m *Manager) activeEvent(ctx context.Context, a *Affiliate, reason string) {
	e := Event{Affiliate: a, Reason: reason}
	codes, _, err := m.Codes(ctx, a.ID, 1, 50)
	if err == nil {
		for _, c := range codes {
			if c.Active {
				e.Code = c.Code
				break
			}
		}
		if e.Code == "" {
			if c, err := m.CreateCode(ctx, a.ID, "", ""); err == nil {
				e.Code = c.Code
			}
		}
	}
	if e.Code != "" {
		e.Link = m.referralLink(a.TenantID, e.Code)
	}
	m.emit(EventAffiliatePrefix+string(Active), a.TenantID, e)
}

// ---- getting started -------------------------------------------------------------------------

// Getting-started step keys.
const (
	StepTerms     = "terms"
	StepPayout    = "payout"
	StepShare     = "share"
	StepFirstSale = "first_sale"
)

// Step is a getting-started step and whether it is done.
type Step struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Done  bool   `json:"done"`
}

// Steps is an affiliate's getting-started checklist. The terms step is
// there only when the program has terms.
func (m *Manager) Steps(ctx context.Context, affiliateID string) ([]Step, error) {
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	ctx = at(ctx, a.TenantID)
	var out []Step
	if prog, err := m.Program(ctx); err == nil && prog.hasTerms() {
		label := "Accept the agreement"
		if m.CanSign() {
			label = "Sign the agreement"
		}
		out = append(out, Step{Key: StepTerms, Label: label, Done: a.TermsVersion > 0 || m.paperWaits(ctx, a.ID)})
	}
	out = append(out, Step{Key: StepPayout, Label: "Add your payout details", Done: a.Payout.Method != "" || a.Payout.AccountID != ""})
	codes, _, err := m.Codes(ctx, a.ID, 1, 500)
	if err != nil {
		return nil, err
	}
	shared := false
	for _, c := range codes {
		shared = shared || c.Clicks > 0 || c.Signups > 0
	}
	out = append(out, Step{Key: StepShare, Label: "Share your link", Done: shared})
	_, n, err := m.Commissions(ctx, CommissionQuery{AffiliateID: a.ID, PerPage: 1})
	if err != nil {
		return nil, err
	}
	return append(out, Step{Key: StepFirstSale, Label: "Your first referral", Done: n > 0}), nil
}

// ---- for the shop ----------------------------------------------------------------------------

// Attention is something staff should look at.
type Attention struct {
	// Kind is "application", "invite_expiring", "paper" (a signed copy of
	// the terms to check), "terms", "payout" or "no_plan" (no affiliate or
	// invitation, one for all).
	Kind        string    `json:"kind"`
	AffiliateID string    `json:"affiliate_id,omitempty"`
	InviteID    string    `json:"invite_id,omitempty"`
	Name        string    `json:"name,omitempty"`
	Email       string    `json:"email"`
	Text        string    `json:"text"`
	Since       time.Time `json:"since"`
}

// How long before things need attention or a reminder.
const (
	expiringSoon   = 2 * 24 * time.Hour
	setupGrace     = 7 * 24 * time.Hour
	remindInvite   = 3 * 24 * time.Hour
	remindApply    = 2 * 24 * time.Hour
	remindTermsAge = 3 * 24 * time.Hour
)

// MissingPlan reports whether someone would earn nothing on their sales
// because there is no commission plan for them: an affiliate or a pending
// invitation without a plan of their own, while no plan is the default.
func (m *Manager) MissingPlan(ctx context.Context) (bool, error) {
	since, err := m.missingPlanSince(ctx)
	return !since.IsZero(), err
}

// missingPlanSince is when the first of those joined or was invited (zero:
// everyone has a plan).
func (m *Manager) missingPlanSince(ctx context.Context) (time.Time, error) {
	var since time.Time
	if _, err := writeTenant(ctx); err != nil {
		return since, err
	}
	if _, err := m.DefaultPlan(ctx); !errors.Is(err, ErrNotFound) {
		return since, err
	}
	first := func(t time.Time) {
		if since.IsZero() || t.Before(since) {
			since = t
		}
	}
	for _, st := range []Status{Active, Pending} {
		list, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2: string(st), PerPage: 500})
		if err != nil {
			return time.Time{}, err
		}
		for _, a := range list {
			if _, err := m.planOf(ctx, a); errors.Is(err, ErrNotFound) {
				first(a.CreatedAt)
			} else if err != nil {
				return time.Time{}, err
			}
		}
	}
	invs, _, err := find[Invite](ctx, m, kindInvite, Filter{K2: string(InvitePending), PerPage: 500})
	if err != nil {
		return time.Time{}, err
	}
	for _, i := range invs {
		if i.State(m.now()) == InvitePending && i.PlanID == "" {
			first(i.CreatedAt)
		}
	}
	return since, nil
}

// NeedsAttention lists a missing commission plan, applications waiting, invitations expiring within
// two days, and affiliates active for a week who haven't accepted the
// terms or added payout details; oldest first.
func (m *Manager) NeedsAttention(ctx context.Context) ([]Attention, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	now := m.now()
	var out []Attention
	pend, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2: string(Pending), PerPage: 500})
	if err != nil {
		return nil, err
	}
	for _, a := range pend {
		out = append(out, Attention{Kind: "application", AffiliateID: a.ID, Name: a.Name, Email: a.Email, Since: a.UpdatedAt,
			Text: "Applied " + a.UpdatedAt.Format("2 Jan") + "; waiting for review"})
	}
	invs, _, err := find[Invite](ctx, m, kindInvite, Filter{K2: string(InvitePending), PerPage: 500})
	if err != nil {
		return nil, err
	}
	for _, i := range invs {
		if i.State(now) == InvitePending && i.ExpiresAt.Sub(now) <= expiringSoon {
			out = append(out, Attention{Kind: "invite_expiring", InviteID: i.ID, Name: i.Name, Email: i.Email, Since: i.CreatedAt,
				Text: "Invitation not used; expires " + i.ExpiresAt.Format("2 Jan")})
		}
	}
	papers, _, err := m.Papers(ctx, PaperQuery{Status: PaperWaiting, PerPage: 500})
	if err != nil {
		return nil, err
	}
	for _, p := range papers {
		if a, err := m.Affiliate(ctx, p.AffiliateID); err == nil {
			out = append(out, Attention{Kind: "paper", AffiliateID: a.ID, Name: a.Name, Email: a.Email, Since: p.CreatedAt,
				Text: "Sent a signed copy of the agreement to check"})
		}
	}
	act, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2: string(Active), PerPage: 500})
	if err != nil {
		return nil, err
	}
	for _, a := range act {
		since := joinedAt(a)
		if now.Sub(since) < setupGrace {
			continue
		}
		if m.NeedsTerms(ctx, a) && !m.paperWaits(ctx, a.ID) {
			out = append(out, Attention{Kind: "terms", AffiliateID: a.ID, Name: a.Name, Email: a.Email, Since: since,
				Text: "Hasn't accepted the agreement"})
		}
		if a.Payout.Method == "" && a.Payout.AccountID == "" {
			out = append(out, Attention{Kind: "payout", AffiliateID: a.ID, Name: a.Name, Email: a.Email, Since: since,
				Text: "Hasn't added payout details"})
		}
	}
	slices.SortStableFunc(out, func(x, y Attention) int { return x.Since.Compare(y.Since) })
	if since, err := m.missingPlanSince(ctx); err != nil {
		return nil, err
	} else if !since.IsZero() {
		// first: it holds back everyone's earnings
		out = slices.Insert(out, 0, Attention{Kind: "no_plan", Since: since,
			Text: "Your affiliates' sales earn nothing until you add a commission plan and make it the default"})
	}
	return out, nil
}

// joinedAt is when an affiliate last became active.
func joinedAt(a *Affiliate) time.Time { return lastAt(a, Active) }

// lastAt is when an affiliate last took a status (CreatedAt when never).
func lastAt(a *Affiliate, s Status) time.Time {
	for i := len(a.History) - 1; i >= 0; i-- {
		if a.History[i].Status == s {
			return a.History[i].At
		}
	}
	return a.CreatedAt
}

// lastSent is when an invitation was last sent.
func lastSent(i *Invite) time.Time {
	if i.SentAt.After(i.CreatedAt) {
		return i.SentAt
	}
	return i.CreatedAt
}

// TimelineEntry is a line of an affiliate's timeline.
type TimelineEntry struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	By   string    `json:"by,omitempty"`
}

var statusWords = map[Status]string{Pending: "Applied", Active: "Active", Rejected: "Rejected", Suspended: "Suspended",
	Terminated: "Terminated"}

// Timeline is an affiliate's story: invited, applied, approved or turned
// down, terms accepted, first click and sale, payouts; oldest first.
func (m *Manager) Timeline(ctx context.Context, affiliateID string) ([]TimelineEntry, error) {
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	ctx = at(ctx, a.TenantID)
	var out []TimelineEntry
	if a.InviteID != "" {
		if i, err := get[Invite](ctx, m, kindInvite, a.InviteID); err == nil {
			out = append(out, TimelineEntry{At: i.CreatedAt, Text: "Invited", By: i.By})
		}
	}
	for _, h := range a.History {
		text := pick(statusWords[h.Status], string(h.Status))
		if h.Status == Active && h.By == "invitation" {
			text = "Joined by invitation"
		}
		if h.Reason != "" {
			text += ": " + h.Reason
		}
		out = append(out, TimelineEntry{At: h.At, Text: text, By: h.By})
	}
	accs, err := m.Acceptances(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	for _, x := range accs {
		how := "Accepted"
		if x.Signature != nil {
			how = "Signed"
		}
		out = append(out, TimelineEntry{At: x.AcceptedAt, Text: fmt.Sprintf("%s the agreement (version %d)", how, x.TermsVersion)})
	}
	if cs, _, err := find[Commission](ctx, m, kindCommission, Filter{K1: a.ID, Oldest: true, PerPage: 1}); err == nil && len(cs) > 0 {
		out = append(out, TimelineEntry{At: cs[0].CreatedAt, Text: "First referral: " + payment.FormatMoney(cs[0].Amount, cs[0].Currency) + " earned"})
	}
	pays, _, err := m.Payouts(ctx, a.ID, 1, 500)
	if err != nil {
		return nil, err
	}
	for _, p := range pays {
		out = append(out, TimelineEntry{At: p.CreatedAt, Text: "Paid " + payment.FormatMoney(p.Amount, p.Currency)})
	}
	slices.SortStableFunc(out, func(x, y TimelineEntry) int { return x.At.Compare(y.At) })
	return out, nil
}

// ---- reminders -------------------------------------------------------------------------------

// SendReminders fires each reminder once: an invitation not used after
// three days (EventRemindInvite), an application waiting two days
// (EventRemindApplication, to the program's NotifyEmails) and terms not
// accepted three days after joining (EventRemindTerms, once per version).
// The app sends the emails. With events it fires only those, for an app that
// doesn't send the others. Run it daily, in a tenant's scope or across
// tenants with a bypass. It returns how many went.
func (m *Manager) SendReminders(ctx context.Context, events ...string) (int, error) {
	now := m.now()
	sent := 0
	wanted := func(event string) bool { return len(events) == 0 || slices.Contains(events, event) }
	errSkip := errors.New("skip")
	invs, _, err := find[Invite](ctx, m, kindInvite, Filter{K2: string(InvitePending), PerPage: 1000})
	if err != nil {
		return 0, err
	}
	if !wanted(EventRemindInvite) {
		invs = nil
	}
	for _, i := range invs {
		due := func(x *Invite) bool {
			return x.State(now) == InvitePending && now.Sub(lastSent(x)) >= remindInvite && x.Reminded[EventRemindInvite].IsZero()
		}
		if !due(i) {
			continue
		}
		tctx := at(ctx, i.TenantID)
		x, err := change[Invite](tctx, m, kindInvite, i.ID, func(x *Invite) error {
			if !due(x) {
				return errSkip // used, cancelled or reminded meanwhile
			}
			if x.Reminded == nil {
				x.Reminded = map[string]time.Time{}
			}
			x.Reminded[EventRemindInvite] = now
			return nil
		})
		if errors.Is(err, errSkip) {
			continue
		}
		if err != nil {
			return sent, err
		}
		m.emit(EventRemindInvite, x.TenantID, Event{Invite: x, Offer: m.OfferText(tctx, x.PlanID)})
		sent++
	}
	remind := func(a *Affiliate, key, event string, e Event) error {
		tctx := at(ctx, a.TenantID)
		x, err := change[Affiliate](tctx, m, kindAffiliate, a.ID, func(x *Affiliate) error {
			if x.Status != a.Status || !x.Reminded[key].IsZero() {
				return errSkip // moved on or reminded meanwhile
			}
			if x.Reminded == nil {
				x.Reminded = map[string]time.Time{}
			}
			x.Reminded[key] = now
			return nil
		})
		if errors.Is(err, errSkip) {
			return nil
		}
		if err != nil {
			return err
		}
		e.Affiliate = x
		m.emit(event, x.TenantID, e)
		sent++
		return nil
	}
	pend, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2: string(Pending), PerPage: 1000})
	if err != nil {
		return sent, err
	}
	if !wanted(EventRemindApplication) {
		pend = nil
	}
	for _, a := range pend {
		applied := lastAt(a, Pending)
		key := EventRemindApplication + ":" + applied.Format(time.RFC3339)
		if now.Sub(applied) < remindApply || !a.Reminded[key].IsZero() {
			continue
		}
		prog, err := m.Program(at(ctx, a.TenantID))
		if err != nil {
			return sent, err
		}
		if len(prog.NotifyEmails) == 0 {
			continue // no one to tell yet; tried again once staff add emails
		}
		if err := remind(a, key, EventRemindApplication, Event{Notify: prog.NotifyEmails}); err != nil {
			return sent, err
		}
	}
	act, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2: string(Active), PerPage: 1000})
	if err != nil {
		return sent, err
	}
	if !wanted(EventRemindTerms) {
		act = nil
	}
	for _, a := range act {
		tctx := at(ctx, a.TenantID)
		if now.Sub(joinedAt(a)) < remindTermsAge || !m.NeedsTerms(tctx, a) || m.paperWaits(tctx, a.ID) {
			continue
		}
		prog, err := m.Program(tctx)
		if err != nil {
			return sent, err
		}
		key := fmt.Sprintf("%s:%d", EventRemindTerms, prog.TermsVersion)
		if !a.Reminded[key].IsZero() {
			continue
		}
		if err := remind(a, key, EventRemindTerms, Event{}); err != nil {
			return sent, err
		}
	}
	return sent, nil
}
