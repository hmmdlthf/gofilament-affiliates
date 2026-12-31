package partners

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/leads"
)

// Two resellers of one distributor shouldn't fight over a shop. A reseller
// registers a lead with its distributor, and for some time no other reseller
// of that distributor can register, invite or create that customer. And a
// distributor says which areas each reseller works in.

const (
	// ClaimDays is how long a registered lead is protected, and ClaimsAtOnce
	// how many one reseller can have, unless the distributor chose otherwise.
	ClaimDays    = 60
	ClaimsAtOnce = 50
)

// ClaimRules are a distributor's rules for registered leads.
type ClaimRules struct {
	// Off: resellers can't register leads, and nothing is protected.
	Off bool `json:"off,omitempty"`
	// Days a lead is protected, and how many leads one reseller can have
	// registered at once.
	Days int `json:"days"`
	Most int `json:"most"`
}

type claimRules struct {
	ID string `json:"id"` // the distributor
	ClaimRules
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (r *claimRules) ver() *int { return &r.Version }
func (r *claimRules) doc() Doc  { return Doc{Kind: kindClaimRules, ID: r.ID, CreatedAt: r.CreatedAt} }

// LeadClaim is a lead a reseller registered with its distributor.
type LeadClaim struct {
	ID            string `json:"id"`
	DistributorID string `json:"distributor_id"`
	ResellerID    string `json:"reseller_id"`
	// LeadID is the reseller's own lead.
	LeadID string `json:"lead_id,omitempty"`
	Name   string `json:"name"`
	Place  string `json:"place,omitempty"`
	// Phone and Email find the same business again. Only the reseller sees
	// them.
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
	// By is who in the reseller's team registered it.
	By Carer `json:"by,omitzero"`
	// OtherArea is the reseller whose area the place is in, by name, when it
	// isn't in one of its own.
	OtherArea string `json:"other_area,omitempty"`
	// Until is the last day of the protection, 2006-01-02.
	Until string `json:"until"`
	// EndedAt is set when it ended before that; Won when they became the
	// reseller's customer, else Reason says why.
	EndedAt   time.Time `json:"ended_at,omitzero"`
	Won       bool      `json:"won,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (c *LeadClaim) ver() *int { return &c.Version }
func (c *LeadClaim) doc() Doc {
	d := Doc{Kind: kindClaim, ID: c.ID, K1: c.DistributorID, K2: "open", K3: c.ResellerID, Search: lower(c.Name, c.Place), CreatedAt: c.CreatedAt}
	if !c.EndedAt.IsZero() {
		d.K2 = "ended"
	}
	return d
}

// Open reports whether the lead is protected at a time.
func (c *LeadClaim) Open(now time.Time) bool {
	return c.EndedAt.IsZero() && now.UTC().Format(dayLayout) <= c.Until
}

// EventLeadReleased: a distributor let a registered lead go (Partner is the
// reseller, with the Distributor and Claim).
const EventLeadReleased = "partners.lead.released"

// ClaimRules are a distributor's rules.
func (m *Manager) ClaimRules(ctx context.Context, distributorID string) (ClaimRules, error) {
	r, err := get[claimRules](ctx, m.store, kindClaimRules, distributorID)
	if errors.Is(err, ErrNotFound) {
		return ClaimRules{Days: ClaimDays, Most: ClaimsAtOnce}, nil
	}
	if err != nil {
		return ClaimRules{}, err
	}
	return r.ClaimRules, nil
}

// SaveClaimRules changes them. Leads that are registered already keep their
// days.
func (m *Manager) SaveClaimRules(ctx context.Context, distributorID string, r ClaimRules) error {
	d, err := m.Partner(ctx, distributorID)
	if err != nil {
		return err
	}
	switch {
	case d.Kind != Distributor:
		return fmt.Errorf("%w: only distributors have resellers", ErrInvalid)
	case r.Days < 1 || r.Days > 366:
		return fmt.Errorf("%w: from 1 to 366 days", ErrInvalid)
	case r.Most < 1 || r.Most > 1000:
		return fmt.Errorf("%w: from 1 to 1,000 leads at once", ErrInvalid)
	}
	for {
		_, err := change[claimRules](ctx, m, kindClaimRules, d.ID, func(x *claimRules) error { x.ClaimRules = r; return nil })
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if err = m.create(ctx, &claimRules{ID: d.ID, ClaimRules: r, CreatedAt: m.now()}); !errors.Is(err, ErrDuplicate) {
			return err
		}
	}
}

// Claims are the leads a distributor's resellers registered, the newest
// first.
func (m *Manager) Claims(ctx context.Context, distributorID string) ([]*LeadClaim, error) {
	if distributorID == "" {
		return nil, nil
	}
	list, _, err := find[LeadClaim](ctx, m.store, kindClaim, Filter{K1: distributorID})
	return list, err
}

// ClaimsOf are the leads a reseller registered with its distributor, the
// newest first.
func (m *Manager) ClaimsOf(ctx context.Context, resellerID string) ([]*LeadClaim, error) {
	p, err := m.Partner(ctx, resellerID)
	if err != nil || p.ParentID == "" {
		return nil, err
	}
	list, _, err := find[LeadClaim](ctx, m.store, kindClaim, Filter{K1: p.ParentID, K3: p.ID})
	return list, err
}

// claimed is who registered a business with a distributor, or nil. Resellers
// who no longer work with it protect nothing.
func (m *Manager) claimed(ctx context.Context, distributorID, phone, email string) (*LeadClaim, error) {
	if distributorID == "" || phone == "" && email == "" {
		return nil, nil
	}
	list, _, err := find[LeadClaim](ctx, m.store, kindClaim, Filter{K1: distributorID, K2: "open", Oldest: true})
	if err != nil {
		return nil, err
	}
	now := m.now()
	for _, c := range list {
		if !c.Open(now) || leads.Match([]*leads.Lead{{Phone: c.Phone, Email: c.Email}}, phone, email) == nil {
			continue
		}
		p, err := m.Partner(ctx, c.ResellerID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if err == nil && p.ParentID == distributorID && p.Status.Live() {
			return c, nil
		}
	}
	return nil, nil
}

// othersLead refuses a business that another reseller registered.
func (m *Manager) othersLead(ctx context.Context, p *Partner, phone, email string) error {
	if p.Kind != Reseller || p.ParentID == "" {
		return nil
	}
	if r, err := m.ClaimRules(ctx, p.ParentID); err != nil || r.Off {
		return err
	}
	c, err := m.claimed(ctx, p.ParentID, phone, email)
	if err != nil || c == nil || c.ResellerID == p.ID {
		return err
	}
	return fmt.Errorf("%w: another reseller registered this business first, until %s. Your distributor can let it go", ErrDuplicate, c.Until)
}

// ClaimLead registers a lead of a reseller (LeadID, Name, Place, Phone,
// Email, By) with its distributor. The same lead again gives the claim it
// has.
func (m *Manager) ClaimLead(ctx context.Context, resellerID string, l LeadClaim) (*LeadClaim, error) {
	p, err := m.Partner(ctx, resellerID)
	if err != nil {
		return nil, err
	}
	if p.Kind != Reseller || p.ParentID == "" {
		return nil, fmt.Errorf("%w: you have no distributor to register it with", ErrInvalid)
	}
	if !p.Status.Live() {
		return nil, fmt.Errorf("%w: your account is not active", ErrStatus)
	}
	rules, err := m.ClaimRules(ctx, p.ParentID)
	if err != nil {
		return nil, err
	}
	if rules.Off {
		return nil, fmt.Errorf("%w: your distributor doesn't take registered leads", ErrDisabled)
	}
	now := m.now()
	c := &LeadClaim{ID: newID("claim"), DistributorID: p.ParentID, ResellerID: p.ID, LeadID: l.LeadID, Name: strings.TrimSpace(l.Name),
		Place: strings.TrimSpace(l.Place), Phone: strings.TrimSpace(l.Phone), Email: strings.ToLower(strings.TrimSpace(l.Email)), By: l.By,
		Until: now.UTC().AddDate(0, 0, rules.Days).Format(dayLayout), CreatedAt: now}
	// matches itself: a phone number of three digits finds nobody
	if c.Name == "" || leads.Match([]*leads.Lead{{Phone: c.Phone, Email: c.Email}}, c.Phone, c.Email) == nil {
		return nil, fmt.Errorf("%w: write down its phone number or email address first", ErrInvalid)
	}
	if err := m.othersLead(ctx, p, c.Phone, c.Email); err != nil {
		return nil, err
	}
	mine, err := m.ClaimsOf(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	mine = slices.DeleteFunc(mine, func(x *LeadClaim) bool { return !x.Open(now) })
	for _, x := range mine {
		if c.LeadID != "" && x.LeadID == c.LeadID || leads.Match([]*leads.Lead{{Phone: x.Phone, Email: x.Email}}, c.Phone, c.Email) != nil {
			return x, nil
		}
	}
	if len(mine) >= rules.Most {
		return nil, fmt.Errorf("%w: you have %d leads registered, which is all you can have at once. Let one go first", ErrInvalid, len(mine))
	}
	if c.OtherArea, err = m.otherArea(ctx, p, c.Place); err != nil {
		return nil, err
	}
	if err := m.create(ctx, c); err != nil {
		return nil, err
	}
	// somebody was a moment earlier
	if first, err := m.claimed(ctx, p.ParentID, c.Phone, c.Email); err == nil && first != nil && first.ID != c.ID && first.ResellerID != p.ID {
		if _, err := change[LeadClaim](ctx, m, kindClaim, c.ID, func(x *LeadClaim) error {
			x.EndedAt, x.Reason = now, "Another reseller was first"
			return nil
		}); err != nil {
			return nil, err
		}
		return nil, m.othersLead(ctx, p, c.Phone, c.Email)
	}
	return c, nil
}

// EndClaim ends the protection of a lead, for the reseller who registered it
// or its distributor (partnerID).
func (m *Manager) EndClaim(ctx context.Context, partnerID, id, reason string) error {
	if len([]rune(reason)) > 300 {
		return fmt.Errorf("%w: keep the reason under 300 characters", ErrInvalid)
	}
	byDistributor := false
	c, err := change[LeadClaim](ctx, m, kindClaim, id, func(c *LeadClaim) error {
		if partnerID == "" || c.DistributorID != partnerID && c.ResellerID != partnerID {
			return ErrNotFound
		}
		if !c.Open(m.now()) {
			return fmt.Errorf("%w: it isn't protected any more", ErrInvalid)
		}
		byDistributor = c.DistributorID == partnerID
		c.EndedAt, c.Reason = m.now(), strings.TrimSpace(reason)
		return nil
	})
	if err != nil || !byDistributor {
		return err
	}
	ev := Event{Claim: c}
	if ev.Partner, err = m.Partner(ctx, c.ResellerID); err != nil {
		return err
	}
	if ev.Distributor, err = m.Partner(ctx, c.DistributorID); err != nil {
		return err
	}
	m.send(ctx, EventLeadReleased, ev)
	return nil
}

// ExtendClaim gives a registered lead another last day.
func (m *Manager) ExtendClaim(ctx context.Context, distributorID, id, until string) error {
	d, err := time.Parse(dayLayout, until)
	if now := m.now(); err != nil || until < now.UTC().Format(dayLayout) || d.After(now.AddDate(1, 0, 1)) {
		return fmt.Errorf("%w: choose a day within a year from today", ErrInvalid)
	}
	c, err := get[LeadClaim](ctx, m.store, kindClaim, id)
	if err != nil {
		return err
	}
	if distributorID == "" || c.DistributorID != distributorID {
		return ErrNotFound
	}
	if other, err := m.claimed(ctx, distributorID, c.Phone, c.Email); err != nil {
		return err
	} else if other != nil && other.ID != c.ID {
		return fmt.Errorf("%w: another reseller has registered it since", ErrDuplicate)
	}
	_, err = change[LeadClaim](ctx, m, kindClaim, id, func(c *LeadClaim) error {
		if !c.EndedAt.IsZero() {
			return fmt.Errorf("%w: it ended", ErrInvalid)
		}
		c.Until = until
		return nil
	})
	return err
}

// WonClaims closes what a reseller registered for a business that became its
// customer.
func (m *Manager) WonClaims(ctx context.Context, resellerID, leadID, phone, email string) error {
	mine, err := m.ClaimsOf(ctx, resellerID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, c := range mine {
		if !c.Open(m.now()) || !(leadID != "" && c.LeadID == leadID) && leads.Match([]*leads.Lead{{Phone: c.Phone, Email: c.Email}}, phone, email) == nil {
			continue
		}
		if _, err := change[LeadClaim](ctx, m, kindClaim, c.ID, func(c *LeadClaim) error {
			c.EndedAt, c.Won = m.now(), true
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// ---- areas -----------------------------------------------------------------------

// SetAreas says in which towns or districts a distributor's reseller works.
// Two resellers may have the same one.
func (m *Manager) SetAreas(ctx context.Context, distributorID, resellerID string, areas []string, by string) error {
	if _, err := m.resellerOfDistributor(ctx, distributorID, resellerID); err != nil {
		return err
	}
	var list []string
	for _, a := range areas {
		a = strings.Join(strings.Fields(a), " ")
		if a == "" || slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, a) }) {
			continue
		}
		if len([]rune(a)) > 60 {
			return fmt.Errorf("%w: keep an area under 60 letters", ErrInvalid)
		}
		list = append(list, a)
	}
	if len(list) > 50 {
		return fmt.Errorf("%w: no more than 50 areas", ErrInvalid)
	}
	_, err := m.UpdatePartner(ctx, resellerID, by, func(p *Partner) error {
		if !slices.Equal(p.Areas, list) {
			p.Areas = list
			p.log(m.now(), by, "Areas: "+cmp.Or(strings.Join(list, ", "), "none"))
		}
		return nil
	})
	return err
}

// WorksIn reports whether a place is in one of the reseller's areas.
func (p *Partner) WorksIn(place string) bool {
	return slices.ContainsFunc(p.Areas, func(a string) bool { return hasWords(place, a) })
}

// hasWords reports whether words are in text as whole words, whatever the
// capitals: "Kandy" is in "12 Hill Street, Kandy", not in "Kandyan Road".
func hasWords(text, words string) bool {
	split := func(s string) string {
		return " " + strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return strings.ContainsRune(" ,.;:/()-\t\r\n", r) }), " ") + " "
	}
	w := split(words)
	return strings.TrimSpace(w) != "" && strings.Contains(split(text), w)
}

// otherArea is the reseller of the same distributor whose area a place is
// in, when it isn't in one of p's own.
func (m *Manager) otherArea(ctx context.Context, p *Partner, place string) (string, error) {
	if place == "" || p.WorksIn(place) {
		return "", nil
	}
	list, err := m.newsReceivers(ctx, p.ParentID)
	if err != nil {
		return "", err
	}
	for _, x := range list {
		if x.ID != p.ID && x.WorksIn(place) {
			return x.Name, nil
		}
	}
	return "", nil
}
