package affiliates

import (
	"context"
	"crypto/sha256"
	_ "embed" // the ready agreement
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/hmmdlthf/golaravel/pkg/payment"
)

//go:embed agreement.md
var starterTerms string

// StarterTerms is a ready agreement between a business and its affiliates
// (Markdown with the variables of TermsVariables), for a business to start
// from. It says what this engine does: when a purchase earns, when it is
// paid, what a return takes back. Nothing uses it until the business saves it
// as its Program.Terms. It is not legal advice.
func StarterTerms() string { return strings.TrimSpace(starterTerms) }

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
	vars := m.termsVars(ctx, prog, a)
	pairs := make([]string, 0, 2*len(vars))
	for k, v := range vars {
		pairs = append(pairs, "{{"+k+"}}", v)
	}
	return strings.NewReplacer(pairs...).Replace(prog.Terms), prog.TermsVersion, nil
}

// TermsVariables are the names the terms may use in {{ }}, the app's own
// (Options.TermsVars) included.
func (m *Manager) TermsVariables(ctx context.Context) []string {
	vars := m.termsVars(ctx, &Program{}, &Affiliate{})
	out := make([]string, 0, len(vars))
	for k := range vars {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (m *Manager) termsVars(ctx context.Context, prog *Program, a *Affiliate) map[string]string {
	date := prog.TermsAt
	if date.IsZero() {
		date = prog.UpdatedAt
	}
	v := map[string]string{"shop_address": ""}
	if m.termsOwn != nil {
		for k, x := range m.termsOwn(ctx) {
			v[k] = oneLine(x)
		}
	}
	shop := pick(prog.Name, m.businessName(ctx, prog))
	commission := m.OfferText(ctx, a.PlanID)
	minimum := "There is no smallest amount."
	if prog.PayoutThreshold > 0 {
		minimum = "We pay once at least " + payment.FormatMoney(prog.PayoutThreshold, prog.Currency) + " is payable."
	}
	earning := "On a purchase on credit you earn once the customer has paid it."
	if prog.EarnOn == EarnOnBilled {
		earning = "On a purchase on credit you earn when we bill it."
	}
	referral := "the first affiliate whose link or code they used"
	if prog.Touch == LastTouch {
		referral = "the latest affiliate whose link or code they used before their first purchase"
	}
	window := "There is no time limit between opening your link and the first purchase."
	if prog.WindowDays > 0 {
		window = fmt.Sprintf("An opened link counts for %d days; after a first purchase the customer stays yours.", prog.WindowDays)
	}
	for k, x := range map[string]string{
		"shop": shop, "name": a.Name, "commission": commission, "hold_days": strconv.Itoa(prog.HoldDays),
		"payout_threshold": payment.FormatMoney(prog.PayoutThreshold, prog.Currency), "date": date.Format("2 Jan 2006"),
		"email": a.Email, "phone": a.Profile.Phone, "address": a.Profile.Place(), "company": a.Profile.Company,
		"shop_details": commas(m.businessName(ctx, prog), v["shop_address"]),
		"your_details": commas(a.Name, a.Profile.Company, a.Profile.Place(), a.Email, a.Profile.Phone),
		"payout_rule":  minimum, "credit_rule": earning, "referral_rule": referral, "link_rule": window,
	} {
		v[k] = oneLine(x)
	}
	return v
}

// Place is the address with the country, on one line.
func (p Profile) Place() string { return commas(p.Address, p.Country) }

// oneLine keeps a value from breaking the text it is put in.
func oneLine(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.Trim(strings.Join(strings.Fields(l), " "), ", "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, ", ")
}

func commas(parts ...string) string { return oneLine(strings.Join(parts, "\n")) }

// termsGap says the terms name the affiliate's commission while there is no
// commission plan for them.
func (m *Manager) termsGap(ctx context.Context, prog *Program, a *Affiliate) bool {
	return strings.Contains(prog.Terms, "{{commission}}") && m.OfferText(ctx, a.PlanID) == ""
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
// were shown, with a button. A version that is no longer current (the shop
// changed the terms meanwhile) is ErrStatus: show the new text. With a page
// to sign on (Options.Signing) a button is not enough: see SignTerms.
func (m *Manager) AcceptTerms(ctx context.Context, affiliateID string, version int, ip, userAgent string) (*Acceptance, error) {
	if _, err := writeTenant(ctx); err != nil {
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
	if m.CanSign() {
		return nil, fmt.Errorf("%w: the agreement has to be signed", ErrInvalid)
	}
	if version != cur {
		return nil, fmt.Errorf("%w: the terms changed; read the new version", ErrStatus)
	}
	return m.accepted(ctx, a, &Acceptance{TermsVersion: cur, Text: text, IP: ip, UserAgent: userAgent})
}

// accepted keeps an acceptance and lets the affiliate's earnings go.
func (m *Manager) accepted(ctx context.Context, a *Affiliate, acc *Acceptance) (*Acceptance, error) {
	sum := sha256.Sum256([]byte(acc.Text))
	now := m.now()
	acc.ID, acc.TenantID, acc.AffiliateID, acc.Name = pick(acc.ID, newID("acc")), a.TenantID, a.ID, a.Name
	acc.Hash, acc.AcceptedAt = hex.EncodeToString(sum[:]), now
	if err := m.create(ctx, acc); err != nil {
		return nil, err
	}
	a, err := change[Affiliate](ctx, m, kindAffiliate, a.ID, func(x *Affiliate) error {
		if acc.TermsVersion < x.TermsVersion { // a paper of an older version, checked late
			return nil
		}
		x.TermsVersion, x.TermsAcceptedAt, x.UpdatedAt = acc.TermsVersion, now, now
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.emit(EventTermsAccepted, a.TenantID, Event{Affiliate: a, Acceptance: acc})
	return acc, nil
}

// Acceptances lists an affiliate's acceptances of the terms, newest first.
func (m *Manager) Acceptances(ctx context.Context, affiliateID string) ([]*Acceptance, error) {
	out, _, err := find[Acceptance](ctx, m, kindAcceptance, Filter{K1: affiliateID, PerPage: 500})
	return out, err
}

// AllAcceptances lists everybody's acceptances, newest first. search looks
// at the affiliate's name.
func (m *Manager) AllAcceptances(ctx context.Context, search string, page, perPage int) ([]*Acceptance, int, error) {
	return find[Acceptance](ctx, m, kindAcceptance, Filter{Search: search, Page: page, PerPage: perPage})
}

// Acceptance returns an acceptance.
func (m *Manager) Acceptance(ctx context.Context, id string) (*Acceptance, error) {
	return get[Acceptance](ctx, m, kindAcceptance, id)
}

// Verify reports whether an acceptance's text still matches its hash.
func (a *Acceptance) Verify() bool {
	sum := sha256.Sum256([]byte(a.Text))
	return hex.EncodeToString(sum[:]) == a.Hash
}

func (p *Program) hasTerms() bool { return p.TermsVersion > 0 && strings.TrimSpace(p.Terms) != "" }
