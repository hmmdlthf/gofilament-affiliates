package partners

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
)

// Who in the partner's team looks after which customer (a distributor's:
// which reseller), and members who see only their own (Member.OwnOnly).

// Carer is someone put in charge of customers. UserID is "" for a name typed
// by hand.
type Carer struct{ UserID, Name string }

// Care is which of a partner's customers one member may see. A nil Care is
// all of them.
type Care struct{ ids map[string]bool }

// All reports whether the member sees every customer.
func (c *Care) All() bool { return c == nil }

// Has reports whether the member may see a customer, by its attribution or
// its tenant; for a distributor's member a reseller, by its partner id, its
// tenant or its invitation. Any of the ids is enough.
func (c *Care) Has(ids ...string) bool {
	return c == nil || slices.ContainsFunc(ids, func(id string) bool { return id != "" && c.ids[id] })
}

// NoCare is the Care of someone who may see no customer at all.
func NoCare() *Care { return &Care{} }

// CareOf is what a partner's user may see: everything, unless the partner
// chose that they see only the customers they are in charge of.
func (m *Manager) CareOf(ctx context.Context, partnerID, userID string) (*Care, error) {
	t, err := m.Member(ctx, partnerID, userID)
	if err != nil {
		return NoCare(), err
	}
	if !t.SeesOwnOnly() {
		return nil, nil
	}
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return NoCare(), err
	}
	cards, err := m.cards(ctx, partnerID)
	if err != nil {
		return NoCare(), err
	}
	c := &Care{ids: map[string]bool{}}
	for id, x := range cards {
		if x.UserID == userID {
			c.ids[id] = true
		}
	}
	if p.Kind != Distributor {
		attrs, _, err := m.Attributions(ctx, AttributionQuery{PartnerID: p.ID, Live: true})
		if err != nil {
			return NoCare(), err
		}
		for _, a := range attrs {
			if c.ids[a.ID] {
				c.ids[a.TenantID] = true
			}
		}
		return c, nil
	}
	list, err := m.Resellers(ctx, p.ID)
	if err != nil {
		return NoCare(), err
	}
	for _, r := range list {
		x := cards[r.ID]
		if x == nil {
			x = cards[r.InviteID] // since they were invited
		}
		if x != nil && x.UserID == userID {
			c.ids[r.ID] = true
			if r.TenantID != "" {
				c.ids[r.TenantID] = true
			}
		} else {
			delete(c.ids, r.InviteID) // someone else's now
		}
	}
	return c, nil
}

// cards are what the partner keeps about its customers or resellers, by id.
func (m *Manager) cards(ctx context.Context, partnerID string) (map[string]*JourneyCard, error) {
	if partnerID == "" {
		return nil, ErrNotFound
	}
	list, _, err := find[JourneyCard](ctx, m.store, kindJourney, Filter{K1: partnerID})
	if err != nil {
		return nil, err
	}
	out := make(map[string]*JourneyCard, len(list))
	for _, c := range list {
		out[c.ID] = c
	}
	return out, nil
}

// InCharge is who looks after each of the partner's customers (or
// resellers), by the id of its journey. Those nobody was chosen for are left
// out.
func (m *Manager) InCharge(ctx context.Context, partnerID string) (map[string]Carer, error) {
	cards, err := m.cards(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	out := map[string]Carer{}
	for id, c := range cards {
		if c.UserID != "" || c.Owner != "" {
			out[id] = Carer{c.UserID, c.Owner}
		}
	}
	return out, nil
}

// PutInCharge says who looks after a customer (or a reseller), by the id of
// its journey. An empty Carer is nobody.
func (m *Manager) PutInCharge(ctx context.Context, partnerID, id string, who Carer) error {
	_, err := m.UpdateJourney(ctx, partnerID, id, func(c *JourneyCard) error {
		c.UserID, c.Owner = who.UserID, who.Name
		return nil
	})
	return err
}

// PutFirstInCharge is PutInCharge for a new customer: who brought it looks
// after it, unless someone does already.
func (m *Manager) PutFirstInCharge(ctx context.Context, partnerID, id string, who Carer) error {
	if who.UserID == "" {
		return nil
	}
	_, err := m.UpdateJourney(ctx, partnerID, id, func(c *JourneyCard) error {
		if c.UserID == "" && c.Owner == "" {
			c.UserID, c.Owner = who.UserID, who.Name
		}
		return nil
	})
	return err
}

// HandOver puts to in charge of every customer from looks after, and returns
// how many that were. An empty to is nobody.
func (m *Manager) HandOver(ctx context.Context, partnerID, from string, to Carer) (int, error) {
	if from == "" || from == to.UserID {
		return 0, nil
	}
	return m.recard(ctx, partnerID, func(c *JourneyCard) bool {
		if c.UserID != from {
			return false
		}
		c.UserID, c.Owner = to.UserID, to.Name
		return true
	})
}

// Claim gives a user the customers that only have their name on them, from
// before customers were tied to users.
func (m *Manager) Claim(ctx context.Context, partnerID string, who Carer) (int, error) {
	name := strings.TrimSpace(who.Name)
	if who.UserID == "" || name == "" {
		return 0, nil
	}
	return m.recard(ctx, partnerID, func(c *JourneyCard) bool {
		if c.UserID != "" || !strings.EqualFold(c.Owner, name) {
			return false
		}
		c.UserID = who.UserID
		return true
	})
}

// recard changes the partner's cards fn says yes to.
func (m *Manager) recard(ctx context.Context, partnerID string, fn func(c *JourneyCard) bool) (int, error) {
	cards, err := m.cards(ctx, partnerID)
	if err != nil {
		return 0, err
	}
	n := 0
	for id, c := range cards {
		if !fn(c) {
			continue
		}
		done := false
		if _, err := change[JourneyCard](ctx, m, kindJourney, id, func(c *JourneyCard) error {
			if done = c.PartnerID == partnerID && fn(c); done {
				c.UpdatedAt = m.now()
			}
			return nil
		}); err != nil && !errors.Is(err, ErrNotFound) {
			return n, err
		}
		if done {
			n++
		}
	}
	return n, nil
}

// Carers are the people in charge of a partner's customers, by name.
func (m *Manager) Carers(ctx context.Context, partnerID string) ([]Carer, error) {
	all, err := m.InCharge(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	var out []Carer
	for _, c := range all {
		if !slices.ContainsFunc(out, func(x Carer) bool { return x.UserID == c.UserID && (c.UserID != "" || x.Name == c.Name) }) {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Carer) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.UserID, b.UserID))
	})
	return out, nil
}
