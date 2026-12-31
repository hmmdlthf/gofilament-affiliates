package partners

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/hash"
)

// Sign-in with an email and password, for apps whose partners have no
// workspace of their own (Trade). Apps with ProvisionTenant don't use it.

// ErrCredentials is returned for a wrong email or password.
var ErrCredentials = errors.New("partners: wrong email or password")

const kindCredential = "credential"

type credential struct {
	ID        string    `json:"id"` // the partner's
	Hash      string    `json:"hash"`
	CreatedAt time.Time `json:"created_at"`
	Version   int       `json:"version"`
}

func (c *credential) ver() *int { return &c.Version }
func (c *credential) doc() Doc {
	return Doc{Kind: kindCredential, ID: c.ID, CreatedAt: c.CreatedAt}
}

func checkPassword(p string) error {
	if len(p) < 8 {
		return fmt.Errorf("%w: the password needs at least 8 characters", ErrInvalid)
	}
	return nil
}

// SetPasswordHash stores a password hashed with golaravel's hash.Make.
func (m *Manager) SetPasswordHash(ctx context.Context, partnerID, passwordHash string) error {
	if passwordHash == "" {
		return fmt.Errorf("%w: no password", ErrInvalid)
	}
	if _, err := m.Partner(ctx, partnerID); err != nil {
		return err
	}
	err := m.create(ctx, &credential{ID: partnerID, Hash: passwordHash, CreatedAt: m.now()})
	if !errors.Is(err, ErrDuplicate) {
		return err
	}
	_, err = change[credential](ctx, m, kindCredential, partnerID, func(c *credential) error {
		c.Hash = passwordHash
		return nil
	})
	return err
}

// PasswordHash is a partner's stored hash, "" until it has a password.
func (m *Manager) PasswordHash(ctx context.Context, partnerID string) (string, error) {
	c, err := get[credential](ctx, m.store, kindCredential, partnerID)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return c.Hash, nil
}

// PartnerByEmail is the live partner with an email, else the newest
// application with it.
func (m *Manager) PartnerByEmail(ctx context.Context, email string) (*Partner, error) {
	list, _, err := find[Partner](ctx, m.store, kindPartner, Filter{K4: strings.ToLower(strings.TrimSpace(email))})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(email) == "" || len(list) == 0 {
		return nil, ErrNotFound
	}
	for _, p := range list {
		if p.Status.Live() {
			return p, nil
		}
	}
	return list[0], nil
}

// MaySignIn reports whether a partner may use its panel: once approved,
// until it is suspended or the partnership ends.
func (p *Partner) MaySignIn() bool { return p.Status == Onboarding || p.Status == Active }

// CheckCredentials is the partner with that email and password. A wrong
// email, a wrong password and a partner without one all answer
// ErrCredentials.
func (m *Manager) CheckCredentials(ctx context.Context, email, password string) (*Partner, error) {
	p, err := m.PartnerByEmail(ctx, email)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	stored := ""
	if p != nil {
		if stored, err = m.PasswordHash(ctx, p.ID); err != nil {
			return nil, err
		}
	}
	if stored == "" {
		_, _ = hash.Make(password) // keep the time alike
		return nil, ErrCredentials
	}
	if !hash.Check(password, stored) {
		return nil, ErrCredentials
	}
	if !p.MaySignIn() {
		return nil, fmt.Errorf("%w: your application is %s", ErrStatus, strings.ReplaceAll(string(p.Status), "_", " "))
	}
	return p, nil
}

// AccessToken is a signed token for a partner's panel, good for twelve hours
// and only in its own business's program; PartnerByToken reads it.
func (m *Manager) AccessToken(ctx context.Context, p *Partner) string {
	if len(m.linkKey) == 0 {
		return ""
	}
	exp := strconv.FormatInt(m.now().Add(12*time.Hour).Unix(), 10)
	return p.ID + "." + exp + "." + m.sign("signin", m.ScopeOf(ctx), p.ID, exp)
}

// PartnerByToken returns the partner an AccessToken is for.
func (m *Manager) PartnerByToken(ctx context.Context, token string) (*Partner, error) {
	f := strings.Split(token, ".")
	if len(f) != 3 || len(m.linkKey) == 0 || !hmac.Equal([]byte(f[2]), []byte(m.sign("signin", m.ScopeOf(ctx), f[0], f[1]))) {
		return nil, ErrNotFound
	}
	if exp, err := strconv.ParseInt(f[1], 10, 64); err != nil || m.now().Unix() >= exp {
		return nil, ErrNotFound
	}
	p, err := m.Partner(ctx, f[0])
	if err != nil {
		return nil, err
	}
	if !p.MaySignIn() {
		return nil, ErrStatus
	}
	return p, nil
}
