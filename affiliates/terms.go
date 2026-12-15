package affiliates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/golaravel/golaravel/pkg/payment"
)

// TermsFor renders the program's terms for an affiliate, with the
// variables filled in, and their version. Empty text and 0 when the
// program has no terms.
func (m *Manager) TermsFor(ctx context.Context, a *Affiliate) (string, int, error) {
	prog, err := m.Program(ctx)
	if err != nil {
		return "", 0, err
	}
	if !prog.hasTerms() {
		return "", 0, nil
	}
	date := prog.TermsAt
	if date.IsZero() {
		date = prog.UpdatedAt
	}
	r := strings.NewReplacer(
		"{{shop}}", prog.Name,
		"{{name}}", a.Name,
		"{{commission}}", m.OfferText(ctx, a.PlanID),
		"{{hold_days}}", strconv.Itoa(prog.HoldDays),
		"{{payout_threshold}}", payment.FormatMoney(prog.PayoutThreshold, prog.Currency),
		"{{date}}", date.Format("2 Jan 2006"),
	)
	return r.Replace(prog.Terms), prog.TermsVersion, nil
}

// NeedsTerms says the program has terms the affiliate hasn't accepted (in
// their latest version).
func (m *Manager) NeedsTerms(ctx context.Context, a *Affiliate) bool {
	prog, err := m.Program(ctx)
	return err == nil && prog.hasTerms() && a.TermsVersion < prog.TermsVersion
}

// heldForTerms says an affiliate's commissions wait: the program has terms
// and they never accepted any version. Someone who accepted an older
// version keeps earning while asked to accept the new one.
func (m *Manager) heldForTerms(ctx context.Context, affiliateID string) bool {
	prog, err := m.Program(ctx)
	if err != nil || !prog.hasTerms() {
		return false
	}
	a, err := m.Affiliate(ctx, affiliateID)
	return err == nil && a.TermsVersion == 0
}

// AcceptTerms records an affiliate's acceptance of the terms' version they
// were shown. A version that is no longer current (the shop changed the
// terms meanwhile) is ErrStatus: show the new text.
func (m *Manager) AcceptTerms(ctx context.Context, affiliateID string, version int, ip, userAgent string) (*Acceptance, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	text, cur, err := m.TermsFor(ctx, a)
	if err != nil {
		return nil, err
	}
	if cur == 0 {
		return nil, fmt.Errorf("%w: the program has no terms", ErrDisabled)
	}
	if version != cur {
		return nil, fmt.Errorf("%w: the terms changed; read the new version", ErrStatus)
	}
	sum := sha256.Sum256([]byte(text))
	now := m.now()
	acc := &Acceptance{ID: newID("acc"), TenantID: t, AffiliateID: a.ID, TermsVersion: cur, Text: text, Hash: hex.EncodeToString(sum[:]),
		IP: ip, UserAgent: userAgent, AcceptedAt: now}
	if err := m.create(ctx, acc); err != nil {
		return nil, err
	}
	a, err = change[Affiliate](ctx, m, kindAffiliate, a.ID, func(x *Affiliate) error {
		x.TermsVersion, x.TermsAcceptedAt, x.UpdatedAt = cur, now, now
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.emit(EventTermsAccepted, t, Event{Affiliate: a, Acceptance: acc})
	return acc, nil
}

// Acceptances lists an affiliate's acceptances of the terms, newest first.
func (m *Manager) Acceptances(ctx context.Context, affiliateID string) ([]*Acceptance, error) {
	out, _, err := find[Acceptance](ctx, m, kindAcceptance, Filter{K1: affiliateID, PerPage: 500})
	return out, err
}

func (p *Program) hasTerms() bool { return p.TermsVersion > 0 && strings.TrimSpace(p.Terms) != "" }
