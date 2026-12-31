package partners

import (
	"context"
	"errors"
	"strings"
)

// ErrScope is returned when a call on programs of many businesses
// (Options.Scope) doesn't say which one it is for.
var ErrScope = errors.New("partners: no business in the context")

type scopeKey struct{}

// ForScope says that calls with the context are for one business's programs.
// It wins over Options.Scope, for work outside a request (a schedule, a
// webhook).
func ForScope(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, scopeKey{}, id)
}

// scopedStore keeps the programs of many businesses in one Store: each
// record's kind carries its business, so a lookup, a search and a unique key
// never reach another one's. A context without a business fails.
type scopedStore struct {
	Store
	scope func(ctx context.Context) string
}

func (s scopedStore) prefix(ctx context.Context) (string, error) {
	id := s.scope(ctx)
	if id == "" || strings.Contains(id, "/") {
		return "", ErrScope
	}
	return id + "/", nil
}

func (s scopedStore) write(ctx context.Context, d *Doc, fn func(context.Context, *Doc) error) error {
	p, err := s.prefix(ctx)
	if err != nil {
		return err
	}
	kind := d.Kind
	d.Kind = p + kind
	defer func() { d.Kind = kind }()
	return fn(ctx, d)
}

func (s scopedStore) Create(ctx context.Context, d *Doc) error {
	return s.write(ctx, d, s.Store.Create)
}

func (s scopedStore) Update(ctx context.Context, d *Doc) error {
	return s.write(ctx, d, s.Store.Update)
}

func (s scopedStore) Get(ctx context.Context, kind, id string) (*Doc, error) {
	p, err := s.prefix(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.Store.Get(ctx, p+kind, id)
	if err != nil {
		return nil, err
	}
	c := *d
	c.Kind = kind
	return &c, nil
}

func (s scopedStore) Find(ctx context.Context, kind string, f Filter) ([]*Doc, int, error) {
	p, err := s.prefix(ctx)
	if err != nil {
		return nil, 0, err
	}
	list, n, err := s.Store.Find(ctx, p+kind, f)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*Doc, len(list))
	for i, d := range list {
		c := *d
		c.Kind = kind
		out[i] = &c
	}
	return out, n, nil
}

// ScopeOf is the business a context's programs are of ("" without
// Options.Scope).
func (m *Manager) ScopeOf(ctx context.Context) string {
	if m.scope == nil {
		return ""
	}
	if id, ok := ctx.Value(scopeKey{}).(string); ok {
		return id
	}
	return m.scope(ctx)
}

// site is the public address a business's pages are on, without a slash at
// the end.
func (m *Manager) site(scope string) string {
	if m.siteURL != nil && scope != "" {
		if u := strings.TrimRight(m.siteURL(scope), "/"); u != "" {
			return u
		}
	}
	return m.baseURL
}

// ApplyURL is the application page of a partner kind. It answers 404 while
// the kind joins by invitation only.
func (m *Manager) ApplyURL(scope string, k Kind) string {
	return m.site(scope) + m.prefix + "/apply/" + string(k)
}

// SignInURL is where a business's partners sign in ("" without
// Options.PortalURL).
func (m *Manager) SignInURL(scope string) string {
	if strings.HasPrefix(m.portalURL, "/") {
		return m.site(scope) + m.portalURL
	}
	return m.portalURL
}

// send fires an event, saying whose program it is of.
func (m *Manager) send(ctx context.Context, name string, e Event) {
	e.Scope = m.ScopeOf(ctx)
	if m.trade != nil && e.Partner != nil && (name == EventPartnerUpdated || name == EventTierChanged) {
		if p, err := m.SyncTrade(ctx, e.Partner.ID); err != nil {
			m.log.Error("partners: account of a partner", "partner", e.Partner.ID, "error", err)
		} else if p != nil {
			*e.Partner = *p
		}
	}
	m.dispatch(name, e)
}
