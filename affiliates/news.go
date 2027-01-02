package affiliates

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/golaravel/gofilament-affiliates/bulletin"
)

const kindNews = "news"

// EventNewsSent: the business sent its affiliates something (Event.News, and
// Event.Affiliates who get it).
const EventNewsSent = "affiliates.news.sent"

// News is what a business sends to its affiliates: news, sales material or a
// lesson, with who opened it.
type News struct {
	ID       string        `json:"id"`
	TenantID string        `json:"tenant_id,omitempty"`
	Kind     bulletin.Kind `json:"kind"`
	Title    string        `json:"title"`
	Text     string        `json:"text,omitempty"`
	// Link is a page, a video or a file on the web.
	Link string `json:"link,omitempty"`
	// To are the affiliates it is for; none means all of them, also those who
	// join later.
	To []string `json:"to,omitempty"`
	By string   `json:"by,omitempty"`
	// Opened says when each affiliate first opened it.
	Opened map[string]time.Time `json:"opened,omitempty"`
	// RemovedAt hides it from everyone.
	RemovedAt time.Time `json:"removed_at,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (n *News) ver() *int { return &n.Version }
func (n *News) doc() Doc {
	d := Doc{Kind: kindNews, ID: n.ID, Tenant: n.TenantID, K2: "sent", Search: lower(n.Title, n.Text), CreatedAt: n.CreatedAt}
	if !n.RemovedAt.IsZero() {
		d.K2 = "removed"
	}
	return d
}

// Message is what was sent.
func (n *News) Message() bulletin.Message {
	return bulletin.Message{Kind: n.Kind, Title: n.Title, Text: n.Text, Link: n.Link}
}

// For reports whether an affiliate gets it.
func (n *News) For(affiliateID string) bool { return forOne(n.To, affiliateID) }

func forOne(to []string, affiliateID string) bool {
	return len(to) == 0 || slices.Contains(to, affiliateID)
}

// ActiveAffiliates are the ones who work for the business now.
func (m *Manager) ActiveAffiliates(ctx context.Context) ([]*Affiliate, error) {
	list, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2: string(Active), Oldest: true})
	return list, err
}

// receivers are the active affiliates, or those of them in to, and their ids
// (nil for all). what is said when there is none: "send it to".
func (m *Manager) receivers(ctx context.Context, to []string, what string) ([]*Affiliate, []string, error) {
	all, err := m.ActiveAffiliates(ctx)
	if err != nil {
		return nil, nil, err
	}
	var ids []string
	if len(to) > 0 {
		all = slices.DeleteFunc(all, func(a *Affiliate) bool { return !slices.Contains(to, a.ID) })
		for _, a := range all {
			ids = append(ids, a.ID)
		}
	}
	if len(all) == 0 {
		return nil, nil, fmt.Errorf("%w: you have no active affiliates to %s yet", ErrInvalid, what)
	}
	return all, ids, nil
}

// SendNews sends n (Kind, Title, Text, Link, To) to the business's affiliates.
func (m *Manager) SendNews(ctx context.Context, n News, by string) (*News, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	msg, err := n.Message().Clean()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	list, to, err := m.receivers(ctx, n.To, "send it to")
	if err != nil {
		return nil, err
	}
	out := &News{ID: newID("news"), TenantID: t, Kind: msg.Kind, Title: msg.Title, Text: msg.Text, Link: msg.Link, To: to, By: by, CreatedAt: m.now()}
	if err := m.create(ctx, out); err != nil {
		return nil, err
	}
	m.emit(EventNewsSent, t, Event{News: out, Affiliates: list})
	return out, nil
}

// NewsSent is what the business sent, newest first.
func (m *Manager) NewsSent(ctx context.Context) ([]*News, error) {
	list, _, err := find[News](ctx, m, kindNews, Filter{K2: "sent"})
	return list, err
}

// NewsFor is what an affiliate got, newest first.
func (m *Manager) NewsFor(ctx context.Context, affiliateID string) ([]*News, error) {
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil || a.Status != Active {
		return nil, err
	}
	list, err := m.NewsSent(at(ctx, a.TenantID))
	return slices.DeleteFunc(list, func(n *News) bool { return !n.For(a.ID) }), err
}

// OpenNews is one of them, marked as opened.
func (m *Manager) OpenNews(ctx context.Context, affiliateID, id string) (*News, error) {
	list, err := m.NewsFor(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(n *News) bool { return n.ID == id })
	if i < 0 {
		return nil, ErrNotFound
	}
	if !list[i].Opened[affiliateID].IsZero() {
		return list[i], nil
	}
	return change[News](at(ctx, list[i].TenantID), m, kindNews, id, func(n *News) error {
		if n.Opened == nil {
			n.Opened = map[string]time.Time{}
		}
		if n.Opened[affiliateID].IsZero() {
			n.Opened[affiliateID] = m.now()
		}
		return nil
	})
}

// RemoveNews takes back what the business sent. The emails already went.
func (m *Manager) RemoveNews(ctx context.Context, id string) error {
	if _, err := writeTenant(ctx); err != nil {
		return err
	}
	_, err := change[News](ctx, m, kindNews, id, func(n *News) error {
		if !n.RemovedAt.IsZero() {
			return ErrNotFound
		}
		n.RemovedAt = m.now()
		return nil
	})
	return err
}
