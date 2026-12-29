package affiliates

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/hmmdlthf/golaravel/pkg/hash"
)

func normEmail(e string) (string, error) {
	e = strings.ToLower(strings.TrimSpace(e))
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e {
		return "", fmt.Errorf("%w: %q is not an email address", ErrInvalid, e)
	}
	return e, nil
}

// ---- reading ---------------------------------------------------------------------------------

// Affiliate returns an affiliate.
func (m *Manager) Affiliate(ctx context.Context, id string) (*Affiliate, error) {
	return get[Affiliate](ctx, m, kindAffiliate, id)
}

// AffiliateByEmail returns the scope's affiliate with that email.
func (m *Manager) AffiliateByEmail(ctx context.Context, email string) (*Affiliate, error) {
	list, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K4: strings.ToLower(strings.TrimSpace(email)), PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// AffiliateQuery filters Affiliates.
type AffiliateQuery struct {
	Status  Status
	PlanID  string
	Search  string
	Page    int
	PerPage int
}

// Affiliates lists affiliates, newest first.
func (m *Manager) Affiliates(ctx context.Context, q AffiliateQuery) ([]*Affiliate, int, error) {
	return find[Affiliate](ctx, m, kindAffiliate, Filter{K1: q.PlanID, K2: string(q.Status), Search: q.Search, Page: q.Page, PerPage: q.PerPage})
}

// ---- joining ---------------------------------------------------------------------------------

// ApplyRequest is a sign-up on a program that is open.
type ApplyRequest struct {
	Name     string
	Email    string
	Password string // optional: sets the sign-in at once
	// PasswordHash is the same as Password, already hashed with golaravel's
	// hash.Make (a panel's sign-up form gives one).
	PasswordHash string
	Profile      Profile
	Meta         map[string]string
}

// Apply records an application, pending until staff approve it. The
// program's join mode must be open or both.
func (m *Manager) Apply(ctx context.Context, req ApplyRequest) (*Affiliate, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	if prog.JoinMode == JoinInvite {
		return nil, fmt.Errorf("%w: the program is by invitation only", ErrDisabled)
	}
	email, err := normEmail(req.Email)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: a name is required", ErrInvalid)
	}
	if m.canAdd != nil {
		if err := m.canAdd(ctx); err != nil {
			return nil, err
		}
	}
	if req.Password != "" {
		if err := checkPassword(req.Password); err != nil {
			return nil, err
		}
	}
	now := m.now()
	a := &Affiliate{ID: newID("aff"), TenantID: t, Status: Pending, Name: name, Email: email, Profile: req.Profile, Meta: req.Meta,
		History: []StatusChange{{Status: Pending, At: now, By: "applicant"}}, CreatedAt: now, UpdatedAt: now}
	if err := m.create(ctx, a); err != nil {
		if !errors.Is(err, ErrDuplicate) {
			return nil, err
		}
		// someone turned down may apply again
		old, gerr := m.AffiliateByEmail(ctx, email)
		if gerr != nil || old.Status != Rejected {
			return nil, fmt.Errorf("%w: %s has already applied", ErrDuplicate, email)
		}
		a, err = change[Affiliate](ctx, m, kindAffiliate, old.ID, func(x *Affiliate) error {
			x.Status, x.Name, x.Profile, x.Meta, x.UpdatedAt = Pending, name, req.Profile, req.Meta, now
			x.History = append(x.History, StatusChange{Status: Pending, At: now, By: "applicant", Reason: "applied again"})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if req.Password != "" {
		if err := m.SetPassword(ctx, a.ID, req.Password); err != nil {
			return nil, err
		}
	} else if req.PasswordHash != "" {
		if err := m.SetPasswordHash(ctx, a.ID, req.PasswordHash); err != nil {
			return nil, err
		}
	}
	m.emit(EventAffiliatePrefix+string(Pending), t, Event{Affiliate: a, Notify: prog.NotifyEmails})
	return a, nil
}

// InviteRequest invites someone to join.
type InviteRequest struct {
	Email  string
	Name   string
	PlanID string
	By     string
	// Note is a personal note for the invitee.
	Note string
}

// Invite creates an invitation. The returned token is the signed link
// secret: mail InviteURL(token) to the invitee, who calls AcceptInvite.
func (m *Manager) Invite(ctx context.Context, req InviteRequest) (*Invite, string, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, "", err
	}
	if len(m.key) == 0 {
		return nil, "", fmt.Errorf("%w: Options.LinkKey is required for invitations", ErrDisabled)
	}
	email, err := normEmail(req.Email)
	if err != nil {
		return nil, "", err
	}
	if req.PlanID != "" {
		if _, err := m.Plan(ctx, req.PlanID); err != nil {
			return nil, "", fmt.Errorf("%w: unknown plan", ErrInvalid)
		}
	}
	if m.canAdd != nil {
		if err := m.canAdd(ctx); err != nil {
			return nil, "", err
		}
	}
	if a, err := m.AffiliateByEmail(ctx, email); err == nil && a.Status != Rejected && a.Status != Pending {
		return nil, "", fmt.Errorf("%w: %s is already an affiliate", ErrDuplicate, email)
	}
	now := m.now()
	i := &Invite{ID: newID("inv"), TenantID: t, Email: email, Name: strings.TrimSpace(req.Name), PlanID: req.PlanID, Status: InvitePending,
		ExpiresAt: now.Add(m.inviteTTL), By: req.By, Note: strings.TrimSpace(req.Note), CreatedAt: now}
	if err := m.create(ctx, i); err != nil {
		return nil, "", err
	}
	m.emit(EventInvited, t, Event{Invite: i, Reason: req.By, Offer: m.OfferText(ctx, i.PlanID)})
	return i, m.inviteToken(i), nil
}

func (m *Manager) sign(payload string) string {
	h := hmac.New(sha256.New, m.key)
	h.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func (m *Manager) inviteToken(i *Invite) string {
	p := strings.Join([]string{"i", i.ID, i.TenantID, strconv.FormatInt(i.ExpiresAt.Unix(), 10)}, "|")
	return base64.RawURLEncoding.EncodeToString([]byte(p)) + "." + m.sign(p)
}

// InviteLink is the join link of an invitation (for the emails of
// EventInvited and EventRemindInvite).
func (m *Manager) InviteLink(i *Invite) string {
	return m.JoinURL(i.TenantID) + "?invite=" + m.inviteToken(i)
}

// InviteToken is the signed token of an invitation's join link, for apps
// that build the link on their own host.
func (m *Manager) InviteToken(i *Invite) string { return m.inviteToken(i) }

// InviteURL is the link for an invitation token on the app's own address
// (BaseURL). With Options.SiteURL use InviteLink.
func (m *Manager) InviteURL(token string) string {
	return m.baseURL + m.joinPath + "?invite=" + token
}

// openToken checks a token's signature and kind and returns its fields.
func (m *Manager) openToken(token, kind string) ([]string, error) {
	enc, sig, ok := strings.Cut(token, ".")
	if !ok || len(m.key) == 0 {
		return nil, ErrNotFound
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil || subtle.ConstantTimeCompare([]byte(sig), []byte(m.sign(string(raw)))) != 1 {
		return nil, ErrNotFound
	}
	f := strings.Split(string(raw), "|")
	if len(f) < 2 || f[0] != kind {
		return nil, ErrNotFound
	}
	return f, nil
}

// InviteByToken returns the invitation a link token is for (to show the
// join page). It must be called in the invitation's tenant scope.
func (m *Manager) InviteByToken(ctx context.Context, token string) (*Invite, error) {
	f, err := m.openToken(token, "i")
	if err != nil || len(f) != 4 {
		return nil, ErrNotFound
	}
	s, err := resolve(ctx)
	if err != nil {
		return nil, err
	}
	if !s.owns(f[2]) {
		return nil, ErrNotFound
	}
	i, err := get[Invite](at(ctx, f[2]), m, kindInvite, f[1])
	if err != nil {
		return nil, err
	}
	if i.Status != InvitePending {
		return nil, fmt.Errorf("%w: the invitation was %s", ErrExpired, i.Status)
	}
	if !m.now().Before(i.ExpiresAt) {
		return nil, fmt.Errorf("%w: the invitation has expired", ErrExpired)
	}
	return i, nil
}

// AcceptRequest is what an invitee fills in.
type AcceptRequest struct {
	Name     string // default the invitation's
	Password string
	Profile  Profile
}

// AcceptInvite turns an invitation into an active affiliate with a sign-in.
func (m *Manager) AcceptInvite(ctx context.Context, token string, req AcceptRequest) (*Affiliate, error) {
	i, err := m.InviteByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	ctx = at(ctx, i.TenantID)
	if err := checkPassword(req.Password); err != nil {
		return nil, err
	}
	name := pick(strings.TrimSpace(req.Name), i.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: a name is required", ErrInvalid)
	}
	if m.canAdd != nil {
		if err := m.canAdd(ctx); err != nil {
			return nil, err
		}
	}
	now := m.now()
	a := &Affiliate{ID: newID("aff"), TenantID: i.TenantID, Status: Active, Name: name, Email: i.Email, PlanID: i.PlanID, Profile: req.Profile,
		InviteID: i.ID, History: []StatusChange{{Status: Active, At: now, By: "invitation"}}, CreatedAt: now, UpdatedAt: now}
	if err := m.create(ctx, a); err != nil {
		if !errors.Is(err, ErrDuplicate) {
			return nil, err
		}
		old, gerr := m.AffiliateByEmail(ctx, i.Email)
		if gerr != nil || (old.Status != Pending && old.Status != Rejected) {
			return nil, fmt.Errorf("%w: %s is already an affiliate", ErrDuplicate, i.Email)
		}
		a, err = change[Affiliate](ctx, m, kindAffiliate, old.ID, func(x *Affiliate) error {
			x.Status, x.Name, x.InviteID, x.UpdatedAt = Active, name, i.ID, now
			x.PlanID = pick(i.PlanID, x.PlanID)
			x.History = append(x.History, StatusChange{Status: Active, At: now, By: "invitation"})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if err := m.SetPassword(ctx, a.ID, req.Password); err != nil {
		return nil, err
	}
	if _, err := change[Invite](ctx, m, kindInvite, i.ID, func(x *Invite) error {
		x.Status, x.AffiliateID = InviteAccepted, a.ID
		return nil
	}); err != nil {
		return nil, err
	}
	m.activeEvent(ctx, a, "invitation")
	return a, nil
}

// RevokeInvite withdraws a pending invitation.
func (m *Manager) RevokeInvite(ctx context.Context, id string) (*Invite, error) {
	return change[Invite](ctx, m, kindInvite, id, func(i *Invite) error {
		if i.Status != InvitePending {
			return fmt.Errorf("%w: the invitation is %s", ErrStatus, i.Status)
		}
		i.Status = InviteRevoked
		return nil
	})
}

// Invites lists invitations, newest first.
func (m *Manager) Invites(ctx context.Context, status InviteStatus, page, perPage int) ([]*Invite, int, error) {
	return find[Invite](ctx, m, kindInvite, Filter{K2: string(status), Page: page, PerPage: perPage})
}

// ---- status ----------------------------------------------------------------------------------

func (m *Manager) transition(ctx context.Context, id string, from []Status, to Status, by, reason string) (*Affiliate, error) {
	a, err := m.move(ctx, id, from, to, by, reason)
	if err != nil {
		return nil, err
	}
	if to == Active {
		m.activeEvent(ctx, a, reason)
	} else {
		m.emit(EventAffiliatePrefix+string(to), a.TenantID, Event{Affiliate: a, Reason: reason})
	}
	return a, nil
}

// move changes an affiliate's status, recording it in the history.
func (m *Manager) move(ctx context.Context, id string, from []Status, to Status, by, reason string) (*Affiliate, error) {
	return change[Affiliate](ctx, m, kindAffiliate, id, func(a *Affiliate) error {
		ok := false
		for _, f := range from {
			ok = ok || f == a.Status
		}
		if !ok {
			return fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
		}
		now := m.now()
		a.Status, a.UpdatedAt = to, now
		a.History = append(a.History, StatusChange{Status: to, At: now, By: by, Reason: reason})
		return nil
	})
}

// Approve accepts an application.
func (m *Manager) Approve(ctx context.Context, id, by string) (*Affiliate, error) {
	return m.transition(ctx, id, []Status{Pending}, Active, by, "")
}

// Reject turns an application down.
func (m *Manager) Reject(ctx context.Context, id, by, reason string) (*Affiliate, error) {
	return m.RejectWith(ctx, id, by, reason, false)
}

// Suspend stops an active affiliate earning on new sales and signing in.
func (m *Manager) Suspend(ctx context.Context, id, by, reason string) (*Affiliate, error) {
	return m.transition(ctx, id, []Status{Active}, Suspended, by, reason)
}

// Reactivate lifts a suspension.
func (m *Manager) Reactivate(ctx context.Context, id, by string) (*Affiliate, error) {
	return m.transition(ctx, id, []Status{Suspended}, Active, by, "")
}

// Terminate ends an affiliate's part in the program for good. What they
// earned stays payable.
func (m *Manager) Terminate(ctx context.Context, id, by, reason string) (*Affiliate, error) {
	return m.transition(ctx, id, []Status{Active, Suspended}, Terminated, by, reason)
}

// ---- profile ---------------------------------------------------------------------------------

// UpdateProfile changes an affiliate's name and profile.
func (m *Manager) UpdateProfile(ctx context.Context, id, name string, p Profile) (*Affiliate, error) {
	return change[Affiliate](ctx, m, kindAffiliate, id, func(a *Affiliate) error {
		if n := strings.TrimSpace(name); n != "" {
			a.Name = n
		}
		a.Profile, a.UpdatedAt = p, m.now()
		return nil
	})
}

// SetPayoutDetails sets how an affiliate is paid.
func (m *Manager) SetPayoutDetails(ctx context.Context, id string, d PayoutDetails) (*Affiliate, error) {
	return change[Affiliate](ctx, m, kindAffiliate, id, func(a *Affiliate) error {
		a.Payout, a.UpdatedAt = d, m.now()
		return nil
	})
}

// SetPlan gives an affiliate a commission plan ("" for the default); it
// applies to sales recorded from then on.
func (m *Manager) SetPlan(ctx context.Context, id, planID string) (*Affiliate, error) {
	if planID != "" {
		if _, err := m.Plan(ctx, planID); err != nil {
			return nil, fmt.Errorf("%w: unknown plan", ErrInvalid)
		}
	}
	return change[Affiliate](ctx, m, kindAffiliate, id, func(a *Affiliate) error {
		a.PlanID, a.UpdatedAt = planID, m.now()
		return nil
	})
}

// ---- credentials -----------------------------------------------------------------------------

func checkPassword(p string) error {
	if len(p) < 8 {
		return fmt.Errorf("%w: the password needs at least 8 characters", ErrInvalid)
	}
	return nil
}

func (m *Manager) credential(ctx context.Context, id string) (*credential, error) {
	return get[credential](ctx, m, kindCredential, id)
}

// SetPassword sets (or replaces) an affiliate's password. It is stored as a
// golaravel hash.
func (m *Manager) SetPassword(ctx context.Context, id, password string) error {
	if err := checkPassword(password); err != nil {
		return err
	}
	a, err := m.Affiliate(ctx, id)
	if err != nil {
		return err
	}
	h, err := hash.Make(password)
	if err != nil {
		return err
	}
	return m.storeHash(ctx, a, h)
}

// SetPasswordHash stores a password already hashed with golaravel's
// hash.Make (what a panel's change-password form gives).
func (m *Manager) SetPasswordHash(ctx context.Context, id, passwordHash string) error {
	if passwordHash == "" {
		return fmt.Errorf("%w: no password", ErrInvalid)
	}
	a, err := m.Affiliate(ctx, id)
	if err != nil {
		return err
	}
	return m.storeHash(ctx, a, passwordHash)
}

// PasswordHash returns an affiliate's stored password hash, for a panel's
// change-password check. It is "" until a password is set.
func (m *Manager) PasswordHash(ctx context.Context, id string) (string, error) {
	c, err := m.credential(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return c.Hash, nil
}

func (m *Manager) storeHash(ctx context.Context, a *Affiliate, h string) error {
	c, err := m.credential(at(ctx, a.TenantID), a.ID)
	if errors.Is(err, ErrNotFound) {
		c = &credential{ID: a.ID, TenantID: a.TenantID, Email: a.Email, Hash: h, CreatedAt: m.now()}
		return m.create(ctx, c)
	}
	if err != nil {
		return err
	}
	_, err = change[credential](at(ctx, a.TenantID), m, kindCredential, a.ID, func(c *credential) error {
		c.Hash, c.ResetHash, c.ResetExpires, c.Email = h, "", time.Time{}, a.Email
		return nil
	})
	return err
}

// CheckCredentials verifies an email and password in the scope's tenant and
// returns the affiliate. Only active affiliates sign in; a wrong email, a
// wrong password and an affiliate without a password all answer
// ErrCredentials.
func (m *Manager) CheckCredentials(ctx context.Context, email, password string) (*Affiliate, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	a, err := m.AffiliateByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		_ = hash.Check(password, dummyHash()) // keep the time alike
		return nil, ErrCredentials
	}
	if err != nil {
		return nil, err
	}
	c, err := m.credential(ctx, a.ID)
	if err != nil || c.Hash == "" || !hash.Check(password, c.Hash) {
		return nil, ErrCredentials
	}
	if a.Status != Active {
		return nil, fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
	}
	return a, nil
}

var dummy string

func dummyHash() string {
	if dummy == "" {
		dummy, _ = hash.Make("not-a-password")
	}
	return dummy
}

// RequestPasswordReset makes a one-hour reset token for the affiliate with
// that email; the app mails it. An unknown email answers ErrNotFound (the
// caller should not tell the visitor).
func (m *Manager) RequestPasswordReset(ctx context.Context, email string) (string, error) {
	if _, err := writeTenant(ctx); err != nil {
		return "", err
	}
	a, err := m.AffiliateByEmail(ctx, email)
	if err != nil {
		return "", err
	}
	if _, err := m.credential(ctx, a.ID); err != nil {
		// never had a password (an application): give them one to set
		if !errors.Is(err, ErrNotFound) {
			return "", err
		}
		if err := m.create(ctx, &credential{ID: a.ID, TenantID: a.TenantID, Email: a.Email, CreatedAt: m.now()}); err != nil && !errors.Is(err, ErrDuplicate) {
			return "", err
		}
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	secret := hex.EncodeToString(b)
	if _, err := change[credential](ctx, m, kindCredential, a.ID, func(c *credential) error {
		c.ResetHash, c.ResetExpires = hashToken(secret), m.now().Add(m.resetTTL)
		return nil
	}); err != nil {
		return "", err
	}
	return a.ID + "." + secret, nil
}

func hashToken(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ResetPassword sets a new password with a token from RequestPasswordReset,
// once, in the token's tenant scope.
func (m *Manager) ResetPassword(ctx context.Context, token, password string) (*Affiliate, error) {
	if _, err := writeTenant(ctx); err != nil {
		return nil, err
	}
	id, secret, ok := strings.Cut(token, ".")
	if !ok {
		return nil, ErrExpired
	}
	if err := checkPassword(password); err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, id)
	if err != nil {
		return nil, ErrExpired
	}
	c, err := m.credential(ctx, id)
	if err != nil || c.ResetHash == "" || subtle.ConstantTimeCompare([]byte(c.ResetHash), []byte(hashToken(secret))) != 1 || !m.now().Before(c.ResetExpires) {
		return nil, ErrExpired
	}
	if err := m.SetPassword(ctx, id, password); err != nil {
		return nil, err
	}
	return a, nil
}
