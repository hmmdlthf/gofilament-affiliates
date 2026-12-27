package partners

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
)

// Team: a partner's own employees. The app keeps the users (they sign in to
// the partner's workspace); the engine keeps what each one may see there, by
// area ("customers", "earnings" ...).

// AreaLevel is how far a member may use an area. The zero value is not at all.
type AreaLevel string

const (
	AreaNone   AreaLevel = ""
	AreaSee    AreaLevel = "see"
	AreaChange AreaLevel = "change"
)

// Sees and Changes report what the level allows.
func (l AreaLevel) Sees() bool    { return l == AreaSee || l == AreaChange }
func (l AreaLevel) Changes() bool { return l == AreaChange }

// AreaShops is the area of working inside customers' own panels (delegated
// access). It has no "see": what a member may do there is the access's role.
const AreaShops = "shops"

// Member is what a partner decided about one user of its workspace.
type Member struct {
	ID        string `json:"id"` // partner id + ":" + user id
	PartnerID string `json:"partner_id"`
	UserID    string `json:"user_id"`
	Title     string `json:"title,omitempty"`
	Phone     string `json:"phone,omitempty"`
	// Limited members have the Areas listed and no others. The rest may do
	// everything but manage the team, as every user could before there were
	// teams.
	Limited bool                 `json:"limited"`
	Areas   map[string]AreaLevel `json:"areas,omitempty"`
	// OwnOnly: a limited member sees only the customers (a distributor's: the
	// resellers) they are in charge of (Manager.PutInCharge).
	OwnOnly bool `json:"own_only,omitempty"`
	// Off: they may not sign in any more; no access of theirs works.
	Off       bool      `json:"off,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (t *Member) ver() *int { return &t.Version }
func (t *Member) doc() Doc {
	return Doc{Kind: kindMember, ID: t.ID, K1: t.PartnerID, K2: t.UserID, CreatedAt: t.CreatedAt}
}

// Level is how far the member may use an area. A nil member (nothing was
// decided about the user) may do everything.
func (t *Member) Level(area string) AreaLevel {
	switch {
	case t == nil:
		return AreaChange
	case t.Off:
		return AreaNone
	case !t.Limited:
		return AreaChange
	}
	return t.Areas[area]
}

// SeesOwnOnly reports whether the member sees only the customers they are in
// charge of.
func (t *Member) SeesOwnOnly() bool { return t != nil && t.Limited && t.OwnOnly }

func memberID(partnerID, userID string) string { return partnerID + ":" + userID }

// Member is what was decided about a user, or nil when nothing was.
func (m *Manager) Member(ctx context.Context, partnerID, userID string) (*Member, error) {
	if partnerID == "" || userID == "" {
		return nil, ErrNotFound
	}
	t, err := get[Member](ctx, m.store, kindMember, memberID(partnerID, userID))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return t, err
}

// Members are a partner's decisions, by user id. Users without one are left
// out.
func (m *Manager) Members(ctx context.Context, partnerID string) (map[string]*Member, error) {
	if partnerID == "" {
		return nil, ErrNotFound
	}
	list, _, err := find[Member](ctx, m.store, kindMember, Filter{K1: partnerID})
	if err != nil {
		return nil, err
	}
	out := make(map[string]*Member, len(list))
	for _, t := range list {
		out[t.UserID] = t
	}
	return out, nil
}

// SaveMember changes what was decided about a user, starting from "may do
// everything". by is who changed it.
func (m *Manager) SaveMember(ctx context.Context, partnerID, userID, by string, fn func(t *Member) error) (*Member, error) {
	if partnerID == "" || userID == "" {
		return nil, ErrNotFound
	}
	if _, err := m.Partner(ctx, partnerID); err != nil {
		return nil, err
	}
	apply := func(t *Member) error {
		t.Areas = maps.Clone(t.Areas)
		if t.Areas == nil {
			t.Areas = map[string]AreaLevel{}
		}
		if err := fn(t); err != nil {
			return err
		}
		for k, l := range t.Areas {
			switch {
			case l == AreaNone:
				delete(t.Areas, k)
			case !l.Sees():
				return fmt.Errorf("%w: %q is not a level", ErrInvalid, l)
			}
		}
		t.Title, t.Phone = strings.TrimSpace(t.Title), strings.TrimSpace(t.Phone)
		if len([]rune(t.Title)) > 80 || len([]rune(t.Phone)) > 40 {
			return fmt.Errorf("%w: the job title or the phone number is too long", ErrInvalid)
		}
		t.ID, t.PartnerID, t.UserID = memberID(partnerID, userID), partnerID, userID
		t.UpdatedBy, t.UpdatedAt = by, m.now()
		return nil
	}
	for range 3 {
		t, err := change[Member](ctx, m, kindMember, memberID(partnerID, userID), apply)
		if !errors.Is(err, ErrNotFound) {
			return t, err
		}
		t = &Member{CreatedAt: m.now()}
		if err := apply(t); err != nil {
			return nil, err
		}
		if err := m.create(ctx, t); !errors.Is(err, ErrDuplicate) {
			return t, err
		}
	}
	return nil, ErrConflict
}

// mayWorkInShop: a partner's user may open a customer's panel unless the
// partner decided otherwise, or gave them only customers of their own. When
// that can't be read, they may not.
func (m *Manager) mayWorkInShop(ctx context.Context, userID string, a *Attribution) bool {
	t, err := m.Member(ctx, a.PartnerID, userID)
	if err != nil || !t.Level(AreaShops).Changes() {
		return false
	}
	if !t.SeesOwnOnly() {
		return true
	}
	c, err := get[JourneyCard](ctx, m.store, kindJourney, a.ID)
	return err == nil && c.PartnerID == a.PartnerID && c.UserID == userID
}
