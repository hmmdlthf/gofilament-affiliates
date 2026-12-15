package affiliates

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/golaravel/golaravel/pkg/payment"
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
		i.ExpiresAt = m.now().Add(m.inviteTTL)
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
		e.Link = m.ReferralLink(e.Code)
	}
	m.emit(EventAffiliatePrefix+string(Active), a.TenantID, e)
}
