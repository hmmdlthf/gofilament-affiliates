package affiliates

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// ---- codes -----------------------------------------------------------------------------------

// NormalizeCode upper-cases a code and checks it: 3 to 32 letters, digits,
// dashes and underscores.
func NormalizeCode(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) < 3 || len(s) > 32 {
		return "", fmt.Errorf("%w: a code is 3 to 32 characters", ErrInvalid)
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return "", fmt.Errorf("%w: a code has letters, digits, - and _ only", ErrInvalid)
		}
	}
	return s, nil
}

func generateCode(name string) string {
	var letters []rune
	for _, r := range strings.ToUpper(name) {
		if r >= 'A' && r <= 'Z' {
			letters = append(letters, r)
		}
		if len(letters) == 5 {
			break
		}
	}
	prefix := string(letters)
	if len(prefix) < 3 {
		prefix = "REF"
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(1000))
	return prefix + fmt.Sprintf("%03d", n.Int64())
}

// CreateCode gives an active affiliate a code (empty makes one from their
// name). Codes are unique in the tenant.
func (m *Manager) CreateCode(ctx context.Context, affiliateID, code, label string) (*Code, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	if a.Status != Active {
		return nil, fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
	}
	gen := strings.TrimSpace(code) == ""
	for try := 0; ; try++ {
		c := code
		if gen {
			c = generateCode(a.Name)
		}
		c, err := NormalizeCode(c)
		if err != nil {
			return nil, err
		}
		x := &Code{ID: newID("code"), TenantID: t, AffiliateID: a.ID, Code: c, Label: strings.TrimSpace(label), Active: true, CreatedAt: m.now()}
		err = m.create(ctx, x)
		if errors.Is(err, ErrDuplicate) {
			if gen && try < 20 {
				continue
			}
			return nil, fmt.Errorf("%w: the code %s is taken", ErrDuplicate, c)
		}
		if err != nil {
			return nil, err
		}
		return x, nil
	}
}

// Codes lists an affiliate's codes (every code with an empty id).
func (m *Manager) Codes(ctx context.Context, affiliateID string, page, perPage int) ([]*Code, int, error) {
	return find[Code](ctx, m, kindCode, Filter{K1: affiliateID, Page: page, PerPage: perPage})
}

// CodeByValue returns a code by what customers type, active or not.
func (m *Manager) CodeByValue(ctx context.Context, code string) (*Code, error) {
	c, err := NormalizeCode(code)
	if err != nil {
		return nil, ErrNotFound
	}
	list, _, err := find[Code](ctx, m, kindCode, Filter{K4: c, PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// SetCodeActive turns a code on or off.
func (m *Manager) SetCodeActive(ctx context.Context, id string, active bool) (*Code, error) {
	return change[Code](ctx, m, kindCode, id, func(c *Code) error { c.Active = active; return nil })
}

// usable returns the active code and its active affiliate.
func (m *Manager) usable(ctx context.Context, code string) (*Code, *Affiliate, error) {
	c, err := m.CodeByValue(ctx, code)
	if err != nil {
		return nil, nil, err
	}
	if !c.Active {
		return nil, nil, ErrNotFound
	}
	a, err := m.Affiliate(at(ctx, c.TenantID), c.AffiliateID)
	if err != nil {
		return nil, nil, err
	}
	if a.Status != Active {
		return nil, nil, ErrNotFound
	}
	return c, a, nil
}

func (m *Manager) bump(ctx context.Context, id string, clicks, signups int) {
	_, _ = change[Code](ctx, m, kindCode, id, func(c *Code) error {
		c.Clicks += clicks
		c.Signups += signups
		return nil
	})
}

// Coupon is what a customer gets for using a code.
type Coupon struct {
	Code        string
	AffiliateID string
	Discount    Discount
}

// Coupon checks a code at the till and returns its discount (zero when the
// program gives none). The app applies it as a bill discount.
func (m *Manager) Coupon(ctx context.Context, code string) (*Coupon, error) {
	c, a, err := m.usable(ctx, code)
	if err != nil {
		return nil, err
	}
	prog, err := m.Program(at(ctx, c.TenantID))
	if err != nil {
		return nil, err
	}
	return &Coupon{Code: c.Code, AffiliateID: a.ID, Discount: prog.Coupon}, nil
}

// ---- referral cookie -------------------------------------------------------------------------

// Click counts a visit to a code's link and returns the signed cookie value
// to set (the app's /r/<code> route sets it, then redirects). A code that
// doesn't exist or isn't usable answers ErrNotFound.
func (m *Manager) Click(ctx context.Context, code string) (string, error) {
	if len(m.key) == 0 {
		return "", fmt.Errorf("%w: Options.LinkKey is required for referral cookies", ErrDisabled)
	}
	c, _, err := m.usable(ctx, code)
	if err != nil {
		return "", err
	}
	m.bump(at(ctx, c.TenantID), c.ID, 1, 0)
	p := strings.Join([]string{"c", c.Code, c.TenantID, strconv.FormatInt(m.now().Unix(), 10)}, "|")
	return base64.RawURLEncoding.EncodeToString([]byte(p)) + "." + m.sign(p), nil
}

// ---- attribution -----------------------------------------------------------------------------

// AttributeRequest links a customer to the affiliate whose code they used.
type AttributeRequest struct {
	CustomerRef string
	// Code is the referral code, or leave it empty and set Cookie.
	Code string
	// Cookie is the value Click returned, read back from the browser.
	Cookie string
	// Name and Email are the customer's, for the portal's customer list and
	// the self-referral check.
	Name, Email string
	// Source is recorded on the link; default "code" or "cookie".
	Source string
}

// Attribute links a customer to the affiliate who owns code, following the
// program's rules:
//
//   - a customer with no link gets one (its window, when the program has
//     one, runs from now until their first credited purchase);
//   - first touch keeps the existing affiliate; last touch moves the
//     customer to the newest, until a purchase locks the link;
//   - once locked, only staff move a customer (MoveCustomer);
//   - the app's IsSelf hook refuses an affiliate's own customer record
//     (ErrSelfReferral).
//
// It returns the link the customer ends up with.
func (m *Manager) Attribute(ctx context.Context, customerRef, code string) (*Link, error) {
	return m.AttributeWith(ctx, AttributeRequest{CustomerRef: customerRef, Code: code})
}

// AttributeFromCookie is Attribute with a referral cookie, which must be
// signed by this app and still inside the program's window.
func (m *Manager) AttributeFromCookie(ctx context.Context, customerRef, cookie string) (*Link, error) {
	return m.AttributeWith(ctx, AttributeRequest{CustomerRef: customerRef, Cookie: cookie})
}

// AttributeWith is Attribute with every option.
func (m *Manager) AttributeWith(ctx context.Context, req AttributeRequest) (*Link, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	req.CustomerRef = strings.TrimSpace(req.CustomerRef)
	if req.CustomerRef == "" {
		return nil, fmt.Errorf("%w: a customer ref is required", ErrInvalid)
	}
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	source := pick(req.Source, "code")
	if req.Code == "" && req.Cookie != "" {
		f, err := m.openToken(req.Cookie, "c")
		if err != nil || len(f) != 4 || f[2] != t {
			return nil, ErrNotFound
		}
		ts, _ := strconv.ParseInt(f[3], 10, 64)
		if prog.WindowDays > 0 && !m.now().Before(time.Unix(ts, 0).AddDate(0, 0, prog.WindowDays)) {
			return nil, fmt.Errorf("%w: the referral is older than %d days", ErrExpired, prog.WindowDays)
		}
		req.Code, source = f[1], pick(req.Source, "cookie")
	}
	code, aff, err := m.usable(ctx, req.Code)
	if err != nil {
		return nil, err
	}
	if m.selfReferral(ctx, aff, req.CustomerRef, req.Email) {
		return nil, ErrSelfReferral
	}
	return m.link(ctx, prog, aff, code, req.CustomerRef, req.Name, source, true)
}

func (m *Manager) selfReferral(ctx context.Context, a *Affiliate, customerRef, email string) bool {
	if email != "" && strings.EqualFold(strings.TrimSpace(email), a.Email) {
		return true
	}
	return m.isSelf != nil && m.isSelf(ctx, a, customerRef, email)
}

// liveLink returns the customer's live link, ending it first when its
// window passed without a purchase.
func (m *Manager) liveLink(ctx context.Context, customerRef string) (*Link, error) {
	list, _, err := find[Link](ctx, m, kindLink, Filter{K1: customerRef, K2: string(LinkLive), PerPage: 1})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	l := list[0]
	if l.LockedAt.IsZero() && !l.ExpiresAt.IsZero() && !m.now().Before(l.ExpiresAt) {
		if _, err := m.endLink(ctx, l.ID, "", "window passed"); err != nil {
			return nil, err
		}
		return nil, nil
	}
	return l, nil
}

func (m *Manager) endLink(ctx context.Context, id, by, reason string) (*Link, error) {
	return change[Link](ctx, m, kindLink, id, func(l *Link) error {
		now := m.now()
		l.Status, l.EndedAt = LinkEnded, now
		l.History = append(l.History, LinkChange{At: now, From: l.AffiliateID, By: by, Reason: reason})
		return nil
	})
}

// link finds, creates or moves the customer's link to aff.
func (m *Manager) link(ctx context.Context, prog *Program, aff *Affiliate, code *Code, customerRef, name, source string, byTouch bool) (*Link, error) {
	t := aff.TenantID
	for range 3 {
		cur, err := m.liveLink(ctx, customerRef)
		if err != nil {
			return nil, err
		}
		if cur != nil {
			if cur.AffiliateID == aff.ID {
				return cur, nil
			}
			if byTouch && (prog.Touch != LastTouch || !cur.LockedAt.IsZero()) {
				return cur, nil // keeps their affiliate
			}
			if _, err := m.endLink(ctx, cur.ID, "", "moved to "+aff.ID+" by "+source); err != nil {
				return nil, err
			}
		}
		now := m.now()
		l := &Link{ID: newID("lnk"), TenantID: t, CustomerRef: customerRef, CustomerLabel: strings.TrimSpace(name), AffiliateID: aff.ID, Source: source,
			Status: LinkLive, StartedAt: now, CreatedAt: now}
		if cur != nil {
			l.History = append(l.History, LinkChange{At: now, From: cur.AffiliateID, To: aff.ID, Reason: source})
		}
		if code != nil {
			l.Code = code.Code
		}
		if source == "staff" {
			l.LockedAt = now
		} else if prog.WindowDays > 0 {
			l.ExpiresAt = now.AddDate(0, 0, prog.WindowDays)
		}
		if err := m.create(ctx, l); err != nil {
			if errors.Is(err, ErrDuplicate) {
				continue // linked meanwhile
			}
			return nil, err
		}
		if code != nil {
			m.bump(ctx, code.ID, 0, 1)
		}
		m.emit(EventCustomerLinked, t, Event{Affiliate: aff, Customer: l})
		return l, nil
	}
	return nil, ErrConflict
}

// CustomerLink returns the customer's live link, or ErrNotFound.
func (m *Manager) CustomerLink(ctx context.Context, customerRef string) (*Link, error) {
	if _, err := resolve(ctx); err != nil {
		return nil, err
	}
	l, err := m.liveLink(ctx, customerRef)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, ErrNotFound
	}
	return l, nil
}

// MoveCustomer links a customer to an affiliate on staff's say, whatever
// the touch rule or lock. Only staff move them again.
func (m *Manager) MoveCustomer(ctx context.Context, customerRef, affiliateID, by string) (*Link, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, err
	}
	if a.Status != Active {
		return nil, fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
	}
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	return m.link(ctx, prog, a, nil, strings.TrimSpace(customerRef), "", "staff", false)
}

// ReleaseCustomer ends a customer's link: later sales earn nothing for
// anyone unless they come with a code.
func (m *Manager) ReleaseCustomer(ctx context.Context, customerRef, by, reason string) error {
	if _, err := writeTenant(ctx); err != nil {
		return err
	}
	l, err := m.liveLink(ctx, customerRef)
	if err != nil {
		return err
	}
	if l == nil {
		return ErrNotFound
	}
	_, err = m.endLink(ctx, l.ID, by, pick(reason, "released"))
	return err
}

// CustomerView is a customer as the affiliate's portal shows them.
type CustomerView struct {
	CustomerRef string
	// Label is the customer's name, masked when the program says so.
	Label string
	Since time.Time
	Sales int
	// Earned is the net commission on the customer's sales.
	Earned   int64
	Currency string
	Link     *Link
}

// MaskName hides most of a name: "Jane Doe" becomes "Jane D.".
func MaskName(n string) string {
	f := strings.Fields(n)
	switch len(f) {
	case 0:
		return ""
	case 1:
		r := []rune(f[0])
		return string(r[:1]) + "***"
	}
	last := []rune(f[len(f)-1])
	return f[0] + " " + string(last[:1]) + "."
}

// Customers lists an affiliate's customers (live links), newest first, with
// their names masked when the program masks them.
func (m *Manager) Customers(ctx context.Context, affiliateID string, page, perPage int) ([]CustomerView, int, error) {
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, 0, err
	}
	links, n, err := find[Link](ctx, m, kindLink, Filter{K3: affiliateID, K2: string(LinkLive), Page: page, PerPage: perPage})
	if err != nil {
		return nil, 0, err
	}
	out := make([]CustomerView, 0, len(links))
	for _, l := range links {
		v := CustomerView{CustomerRef: l.CustomerRef, Label: l.CustomerLabel, Since: l.StartedAt, Link: l, Currency: prog.Currency}
		if prog.MaskCustomerNames {
			v.Label = MaskName(v.Label)
		}
		cs, _, err := find[Commission](at(ctx, l.TenantID), m, kindCommission, Filter{K1: affiliateID, K4: l.CustomerRef})
		if err != nil {
			return nil, 0, err
		}
		for _, c := range cs {
			if c.Status != CommissionVoided {
				v.Sales++
			}
			v.Earned += c.Net()
		}
		out = append(out, v)
	}
	return out, n, nil
}

// MainCode is the oldest of an affiliate's codes that is on, which stands for
// them on their own page. nil: there is none.
func (m *Manager) MainCode(ctx context.Context, affiliateID string) *Code {
	list, _, err := find[Code](ctx, m, kindCode, Filter{K1: affiliateID, Oldest: true})
	if err != nil {
		return nil
	}
	for _, c := range list {
		if c.Active {
			return c
		}
	}
	return nil
}

// CustomerLinks are the customers an affiliate has now.
func (m *Manager) CustomerLinks(ctx context.Context, affiliateID string) ([]*Link, error) {
	if affiliateID == "" {
		return nil, ErrNotFound
	}
	list, _, err := find[Link](ctx, m, kindLink, Filter{K3: affiliateID, K2: string(LinkLive)})
	return list, err
}
