package partners

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// NewsKind says what a message to resellers is.
type NewsKind string

// The kinds of news.
const (
	NewsNote     NewsKind = "news"
	NewsMaterial NewsKind = "material"
	NewsLesson   NewsKind = "lesson"
)

// News is what a distributor sends to its resellers: news, sales material or
// a lesson, with who opened it.
type News struct {
	ID            string   `json:"id"`
	DistributorID string   `json:"distributor_id"`
	Kind          NewsKind `json:"kind"`
	Title         string   `json:"title"`
	Text          string   `json:"text,omitempty"`
	// Link is a page, a video or a file on the web.
	Link string `json:"link,omitempty"`
	// To are the resellers it is for; none means all of them, also those
	// who join later.
	To []string `json:"to,omitempty"`
	By string   `json:"by,omitempty"`
	// Opened says when each reseller first opened it.
	Opened map[string]time.Time `json:"opened,omitempty"`
	// RemovedAt hides it from everyone.
	RemovedAt time.Time `json:"removed_at,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (n *News) ver() *int { return &n.Version }
func (n *News) doc() Doc {
	d := Doc{Kind: kindNews, ID: n.ID, K1: n.DistributorID, K2: "sent", Search: lower(n.Title, n.Text), CreatedAt: n.CreatedAt}
	if !n.RemovedAt.IsZero() {
		d.K2 = "removed"
	}
	return d
}

// For reports whether a reseller gets it.
func (n *News) For(resellerID string) bool {
	return len(n.To) == 0 || slices.Contains(n.To, resellerID)
}

// EventNewsSent: a distributor sent its resellers something (Partner is the
// distributor, News, and Partners who get it).
const EventNewsSent = "partners.news.sent"

// newsReceivers are the resellers who get news now.
func (m *Manager) newsReceivers(ctx context.Context, distributorID string) ([]*Partner, error) {
	list, err := m.Resellers(ctx, distributorID)
	return slices.DeleteFunc(list, func(p *Partner) bool { return !p.Status.Live() || p.TenantID == "" }), err
}

// SendNews sends n (Kind, Title, Text, Link, To) to a distributor's resellers.
func (m *Manager) SendNews(ctx context.Context, distributorID string, n News, by string) (*News, error) {
	d, err := m.Partner(ctx, distributorID)
	if err != nil {
		return nil, err
	}
	if d.Kind != Distributor {
		return nil, fmt.Errorf("%w: only distributors have resellers", ErrInvalid)
	}
	if !d.Status.Live() {
		return nil, fmt.Errorf("%w: your account is not active", ErrStatus)
	}
	out := &News{ID: newID("news"), DistributorID: d.ID, Kind: n.Kind, Title: strings.TrimSpace(n.Title), Text: strings.TrimSpace(n.Text),
		Link: strings.TrimSpace(n.Link), By: by, CreatedAt: m.now()}
	switch out.Kind {
	case "":
		out.Kind = NewsNote
	case NewsNote, NewsMaterial, NewsLesson:
	default:
		return nil, fmt.Errorf("%w: news, material or a lesson", ErrInvalid)
	}
	switch {
	case out.Title == "" || len([]rune(out.Title)) > 120 || strings.ContainsAny(out.Title, "\r\n"):
		return nil, fmt.Errorf("%w: give it a title of up to 120 characters", ErrInvalid)
	case out.Text == "" && out.Link == "":
		return nil, fmt.Errorf("%w: write a text or add a link", ErrInvalid)
	case len([]rune(out.Text)) > 5000:
		return nil, fmt.Errorf("%w: keep the text under 5,000 characters", ErrInvalid)
	}
	if out.Link != "" {
		if u, err := url.Parse(out.Link); err != nil || u.Scheme != "https" || u.Host == "" || len(out.Link) > 1000 {
			return nil, fmt.Errorf("%w: a link starts with https://", ErrInvalid)
		}
	}
	all, err := m.newsReceivers(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	to := all
	if len(n.To) > 0 {
		to = nil
		for _, p := range all {
			if slices.Contains(n.To, p.ID) {
				to, out.To = append(to, p), append(out.To, p.ID)
			}
		}
	}
	if len(to) == 0 {
		return nil, fmt.Errorf("%w: you have no resellers to send it to yet", ErrInvalid)
	}
	if err := m.create(ctx, out); err != nil {
		return nil, err
	}
	m.send(ctx, EventNewsSent, Event{Partner: d, News: out, Partners: to})
	return out, nil
}

// NewsReader is one reseller of a piece of news.
type NewsReader struct {
	Reseller *Partner
	// OpenedAt is zero while it hasn't opened it.
	OpenedAt time.Time
}

// NewsSent is what a distributor sent, newest first.
func (m *Manager) NewsSent(ctx context.Context, distributorID string) ([]*News, error) {
	if distributorID == "" {
		return nil, nil
	}
	list, _, err := find[News](ctx, m.store, kindNews, Filter{K1: distributorID, K2: "sent"})
	return list, err
}

// NewsReaders are who gets a piece of news today, and when each opened it.
func (m *Manager) NewsReaders(ctx context.Context, n *News) ([]NewsReader, error) {
	list, err := m.newsReceivers(ctx, n.DistributorID)
	if err != nil {
		return nil, err
	}
	return n.readers(list), nil
}

func (n *News) readers(list []*Partner) []NewsReader {
	var out []NewsReader
	for _, p := range list {
		if n.For(p.ID) {
			out = append(out, NewsReader{Reseller: p, OpenedAt: n.Opened[p.ID]})
		}
	}
	return out
}

// NewsWithReaders is NewsSent with NewsReaders of each.
func (m *Manager) NewsWithReaders(ctx context.Context, distributorID string) ([]*News, [][]NewsReader, error) {
	list, err := m.NewsSent(ctx, distributorID)
	if err != nil || len(list) == 0 {
		return nil, nil, err
	}
	resellers, err := m.newsReceivers(ctx, distributorID)
	if err != nil {
		return nil, nil, err
	}
	readers := make([][]NewsReader, len(list))
	for i, n := range list {
		readers[i] = n.readers(resellers)
	}
	return list, readers, nil
}

// NewsFor is what a reseller got from its distributor, newest first.
func (m *Manager) NewsFor(ctx context.Context, resellerID string) ([]*News, error) {
	p, err := m.Partner(ctx, resellerID)
	if err != nil {
		return nil, err
	}
	if !p.Status.Live() {
		return nil, nil
	}
	list, err := m.NewsSent(ctx, p.ParentID)
	return slices.DeleteFunc(list, func(n *News) bool { return !n.For(p.ID) }), err
}

// OpenNews is one of them, marked as opened.
func (m *Manager) OpenNews(ctx context.Context, resellerID, id string) (*News, error) {
	list, err := m.NewsFor(ctx, resellerID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(n *News) bool { return n.ID == id })
	if i < 0 {
		return nil, ErrNotFound
	}
	if !list[i].Opened[resellerID].IsZero() {
		return list[i], nil
	}
	return change[News](ctx, m, kindNews, id, func(n *News) error {
		if n.Opened == nil {
			n.Opened = map[string]time.Time{}
		}
		if n.Opened[resellerID].IsZero() {
			n.Opened[resellerID] = m.now()
		}
		return nil
	})
}

// RemoveNews takes back what a distributor sent. The emails already went.
func (m *Manager) RemoveNews(ctx context.Context, distributorID, id string) error {
	_, err := change[News](ctx, m, kindNews, id, func(n *News) error {
		if distributorID == "" || n.DistributorID != distributorID || !n.RemovedAt.IsZero() {
			return ErrNotFound
		}
		n.RemovedAt = m.now()
		return nil
	})
	return err
}
