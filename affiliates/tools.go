package affiliates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	kindTools  = "tools"
	kindLesson = "lesson"
)

// EventCustomerLinked: a customer came to an affiliate, or moved to them
// (Event.Affiliate and Event.Customer).
const EventCustomerLinked = "affiliates.customer.linked"

// Tools are what a business lets its affiliates use in their portal, besides
// their codes, customers and earnings. The app has to offer them too.
type Tools struct {
	TenantID string `json:"tenant_id,omitempty"`
	// Leads is a list of people who may buy, with follow-ups, Plan a day plan
	// and Training the lessons.
	Leads    bool `json:"leads"`
	Plan     bool `json:"plan"`
	Training bool `json:"training"`
	// Page is a page of their own about what the business sells, with a link
	// for each post or leaflet. Who writes there is a lead, so it needs Leads.
	Page bool `json:"page"`
	// Messages lets them send one email to many leads, in the business's
	// name. It needs Leads, and is off until the business wants it.
	Messages bool `json:"messages"`
	// Weekly sends them a summary of their week every Monday.
	Weekly    bool      `json:"weekly"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

func toolsID(tenant string) string { return "tools-" + tenant }

func (t *Tools) ver() *int { return &t.Version }
func (t *Tools) doc() Doc {
	return Doc{Kind: kindTools, ID: toolsID(t.TenantID), Tenant: t.TenantID, Uniq: "tenant:" + t.TenantID, CreatedAt: t.UpdatedAt}
}

// Tools are the business's, or the usual ones when it never chose.
func (m *Manager) Tools(ctx context.Context) (Tools, error) {
	s, err := resolve(ctx)
	if err != nil {
		return Tools{}, err
	}
	t, err := get[Tools](ctx, m, kindTools, toolsID(s.tenant))
	if errors.Is(err, ErrNotFound) {
		return Tools{TenantID: s.tenant, Leads: true, Plan: true, Training: true, Page: true, Weekly: true}, nil
	}
	if err != nil {
		return Tools{}, err
	}
	t.Page, t.Messages = t.Page && t.Leads, t.Messages && t.Leads
	return *t, nil
}

// SaveTools keeps what the business's affiliates may use. What they wrote
// stays, also while a tool is off.
func (m *Manager) SaveTools(ctx context.Context, t Tools) error {
	tenant, err := writeTenant(ctx)
	if err != nil {
		return err
	}
	t.TenantID, t.UpdatedAt = tenant, m.now()
	set := func() error {
		_, err := change[Tools](ctx, m, kindTools, toolsID(tenant), func(cur *Tools) error {
			v := cur.Version
			*cur = t
			cur.Version = v
			return nil
		})
		return err
	}
	if err = set(); !errors.Is(err, ErrNotFound) {
		return err
	}
	if err = m.create(ctx, &t); errors.Is(err, ErrDuplicate) {
		return set() // somebody was first
	}
	return err
}

// SetPage switches an affiliate's own page on or off, whatever they say
// themselves: for a business that doesn't like what is on it.
func (m *Manager) SetPage(ctx context.Context, affiliateID string, on bool) (*Affiliate, error) {
	return m.setAffiliate(ctx, affiliateID, func(a *Affiliate) { a.NoPage = !on })
}

// SetWeekly says whether an affiliate gets the weekly summary.
func (m *Manager) SetWeekly(ctx context.Context, affiliateID string, on bool) (*Affiliate, error) {
	return m.setAffiliate(ctx, affiliateID, func(a *Affiliate) { a.NoWeekly = !on })
}

func (m *Manager) setAffiliate(ctx context.Context, id string, fn func(a *Affiliate)) (*Affiliate, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	return change[Affiliate](ctx, m, kindAffiliate, id, func(a *Affiliate) error {
		fn(a)
		a.UpdatedAt = m.now()
		return nil
	})
}

// TakeWeek reports whether the affiliate's summary of the week that starts on
// monday is still to be sent, and writes down that it is now.
func (m *Manager) TakeWeek(ctx context.Context, affiliateID, monday string) (bool, error) {
	first := false
	_, err := m.setAffiliate(ctx, affiliateID, func(a *Affiliate) {
		if first = a.WeeklyAt < monday; first {
			a.WeeklyAt = monday
		}
	})
	return first && err == nil, err
}

// Lesson is a lesson the business wrote for its affiliates.
type Lesson struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id,omitempty"`
	Title    string `json:"title"`
	About    string `json:"about,omitempty"`
	Text     string `json:"text"`
	Link     string `json:"link,omitempty"`
	Minutes  int    `json:"minutes,omitempty"`
	Sort     int    `json:"sort,omitempty"`
	// Off hides it from the affiliates.
	Off       bool      `json:"off,omitempty"`
	RemovedAt time.Time `json:"removed_at,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Version   int       `json:"version"`
}

func (l *Lesson) ver() *int { return &l.Version }
func (l *Lesson) doc() Doc {
	d := Doc{Kind: kindLesson, ID: l.ID, Tenant: l.TenantID, K2: "kept", Search: lower(l.Title, l.About), CreatedAt: l.CreatedAt}
	if !l.RemovedAt.IsZero() {
		d.K2 = "removed"
	}
	return d
}

// Lessons are the business's, in their order.
func (m *Manager) Lessons(ctx context.Context) ([]*Lesson, error) {
	list, _, err := find[Lesson](ctx, m, kindLesson, Filter{K2: "kept", Oldest: true})
	slices.SortStableFunc(list, func(a, b *Lesson) int { return a.Sort - b.Sort })
	return list, err
}

// Lesson is one of them.
func (m *Manager) Lesson(ctx context.Context, id string) (*Lesson, error) {
	l, err := get[Lesson](ctx, m, kindLesson, id)
	if err == nil && !l.RemovedAt.IsZero() {
		return nil, ErrNotFound
	}
	return l, err
}

// DeleteLesson takes a lesson away.
func (m *Manager) DeleteLesson(ctx context.Context, id string) error {
	if _, err := writeTenant(ctx); err != nil {
		return err
	}
	_, err := change[Lesson](ctx, m, kindLesson, id, func(l *Lesson) error {
		l.RemovedAt = m.now()
		return nil
	})
	return err
}

// SaveLesson adds a lesson (no ID) or changes one.
func (m *Manager) SaveLesson(ctx context.Context, l Lesson) (*Lesson, error) {
	tenant, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	l.Title, l.About, l.Text, l.Link = strings.TrimSpace(l.Title), strings.TrimSpace(l.About), strings.TrimSpace(l.Text), strings.TrimSpace(l.Link)
	bad := func(msg string) error { return fmt.Errorf("%w: %s", ErrInvalid, msg) }
	switch {
	case l.Title == "" || len([]rune(l.Title)) > 120:
		return nil, bad("give it a title of up to 120 characters")
	case len([]rune(l.About)) > 200:
		return nil, bad("say what it is about in up to 200 characters")
	case l.Text == "" || len([]rune(l.Text)) > 20_000:
		return nil, bad("write a text of up to 20,000 characters")
	case l.Link != "" && (!strings.HasPrefix(l.Link, "https://") || len(l.Link) > 1000):
		return nil, bad("a link starts with https://")
	case l.Minutes < 0 || l.Minutes > 600:
		return nil, bad("the minutes are a number from 0 to 600")
	}
	now := m.now()
	if l.ID == "" {
		if _, n, err := find[Lesson](ctx, m, kindLesson, Filter{K2: "kept", PerPage: 1}); err != nil {
			return nil, err
		} else if n >= 100 {
			return nil, bad("there are 100 lessons already")
		}
		l.ID, l.TenantID, l.CreatedAt, l.UpdatedAt = newID("lsn"), tenant, now, now
		return &l, m.create(ctx, &l)
	}
	return change[Lesson](ctx, m, kindLesson, l.ID, func(cur *Lesson) error {
		cur.Title, cur.About, cur.Text, cur.Link, cur.Minutes, cur.Sort, cur.Off = l.Title, l.About, l.Text, l.Link, l.Minutes, l.Sort, l.Off
		cur.UpdatedAt = now
		return nil
	})
}
