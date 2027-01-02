package affiliates

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gcontext "github.com/hmmdlthf/golaravel/pkg/context"
	"github.com/hmmdlthf/golaravel/pkg/signing"
)

// SigningOptions configure a page where agreements are read, printed and
// signed (golaravel's pkg/signing). All are optional.
type SigningOptions struct {
	// From is who the agreements are from, and their brand color (#rrggbb).
	// Default: the program's name, or the host of the business's site.
	From func(ctx context.Context) (name, color string)
	// Zone is the time zone signing times are shown in (default UTC).
	Zone func(ctx context.Context) *time.Location
	// Disk keeps the photos and scans of signed papers: a private golaravel
	// storage disk, default "local".
	Disk string
	// MaxBytes is the most a signed paper may weigh (default 25 MB). The app
	// must let requests of Manager.SigningBody bytes reach
	// Manager.SigningPath.
	MaxBytes int64
	// Wrap is around the page, such as to translate it. Optional.
	Wrap func(http.Handler) http.Handler
	// Off leaves the page out: agreements are accepted with a button.
	Off bool
}

// signLinkTTL is how long a link to an agreement works: links are made when
// a list or a page of the panel is shown.
const signLinkTTL = 12 * time.Hour

// AgreementTitle is the title of a program's terms on the page where they
// are signed.
const AgreementTitle = "Affiliate agreement"

// PaperStatus is where a signed paper stands.
type PaperStatus string

const (
	// PaperWaiting: staff have to compare it with the text.
	PaperWaiting PaperStatus = "waiting"
	// PaperConfirmed: it was right, and the agreement is accepted.
	PaperConfirmed PaperStatus = "confirmed"
	// PaperReturned: it was sent back to the signer, with a reason.
	PaperReturned PaperStatus = "returned"
)

// SignedPaper is an agreement an affiliate printed, signed by hand and sent
// back as photos or a scan. It counts once staff confirm it.
type SignedPaper struct {
	ID           string `json:"id"`
	TenantID     string `json:"tenant_id,omitempty"`
	AffiliateID  string `json:"affiliate_id"`
	TermsVersion int    `json:"terms_version"`
	// Text is the agreement as it was shown when the paper was sent.
	// signing.Code(Text) is the code printed on it.
	Text string `json:"text"`
	// Signature holds the files, and who sent them and when.
	Signature    *signing.Signature `json:"signature"`
	Status       PaperStatus        `json:"status"`
	Reason       string             `json:"reason,omitempty"`
	DecidedBy    string             `json:"decided_by,omitempty"`
	DecidedAt    time.Time          `json:"decided_at,omitzero"`
	AcceptanceID string             `json:"acceptance_id,omitempty"`
	CreatedAt    time.Time          `json:"created_at"`
	Version      int                `json:"version"`
}

func (s *SignedPaper) ver() *int { return &s.Version }
func (s *SignedPaper) doc() Doc {
	d := Doc{Kind: kindPaper, ID: s.ID, Tenant: s.TenantID, K1: s.AffiliateID, K2: string(s.Status), K3: strconv.Itoa(s.TermsVersion),
		Search: lower(s.Signature.Name), CreatedAt: s.CreatedAt}
	if s.Status == PaperWaiting {
		d.Uniq = fmt.Sprintf("waiting:%s:%s:%d", s.TenantID, s.AffiliateID, s.TermsVersion)
	}
	return d
}

type clientIPKey struct{}

func (m *Manager) openSigning(o *SigningOptions) error {
	if o == nil || o.Off {
		return nil
	}
	if len(m.key) == 0 {
		return fmt.Errorf("%w: Options.LinkKey is required for Signing", ErrInvalid)
	}
	s, err := signing.NewSite(signing.SiteOptions{Key: m.key, Path: m.SigningPath(), Load: m.loadDocument, Sign: m.signDocument,
		Disk: o.Disk, Dir: "affiliate-agreements", MaxBytes: o.MaxBytes, Now: m.now,
		ClientIP: func(r *http.Request) string {
			ip, _ := r.Context().Value(clientIPKey{}).(string)
			return ip
		}})
	m.signing, m.signSite = *o, s
	return err
}

// CanSign reports whether there is a page to sign the agreement on
// (Options.Signing).
func (m *Manager) CanSign() bool { return m.signSite != nil }

// SigningPath is where that page is, and SigningBody the largest request it
// takes (0 without one).
func (m *Manager) SigningPath() string { return m.joinPath + "/sign" }

// SigningBody: see SigningPath.
func (m *Manager) SigningBody() int64 {
	if m.signSite == nil {
		return 0
	}
	return m.signSite.MaxBytes()
}

func (m *Manager) handleSign(c *gcontext.Context) error {
	r := c.Request.WithContext(context.WithValue(c.Request.Context(), clientIPKey{}, c.ClientIP()))
	var h http.Handler = m.signSite
	if m.signing.Wrap != nil {
		h = m.signing.Wrap(h)
	}
	h.ServeHTTP(&c.Response, r)
	return nil
}

func (m *Manager) docLink(ctx context.Context, r signing.Ref) string {
	if m.signSite == nil {
		return ""
	}
	t, err := writeTenant(ctx)
	if err != nil {
		return ""
	}
	r.Scope = t
	return m.signSite.Link(m.site(t), r, signLinkTTL)
}

// AgreementLink is the page where an affiliate reads, prints and signs the
// program's terms; "" without a page. Give it only to them: whoever has the
// link can sign, for 12 hours.
func (m *Manager) AgreementLink(ctx context.Context, a *Affiliate) string {
	return m.docLink(ctx, signing.Ref{ID: "terms:" + a.ID, UserID: a.ID, Name: a.Name})
}

// AcceptanceLink opens an accepted version of the agreement with its
// signatures, to read and print.
func (m *Manager) AcceptanceLink(ctx context.Context, acceptanceID string) string {
	return m.docLink(ctx, signing.Ref{ID: "acceptance:" + acceptanceID, ReadOnly: true})
}

// TemplateLink opens the program's terms as they are written, before an
// affiliate's details are filled in.
func (m *Manager) TemplateLink(ctx context.Context) string {
	return m.docLink(ctx, signing.Ref{ID: "template", ReadOnly: true})
}

// PaperLink opens the text a signed paper should have, with the photos or
// scans under it.
func (m *Manager) PaperLink(ctx context.Context, paperID string) string {
	return m.docLink(ctx, signing.Ref{ID: "paper:" + paperID, ReadOnly: true})
}

func (m *Manager) loadDocument(ctx context.Context, r signing.Ref) (*signing.Document, error) {
	d, err := m.document(at(ctx, r.Scope), r)
	if errors.Is(err, ErrNotFound) {
		return nil, signing.ErrNotFound
	}
	return d, err
}

func (m *Manager) document(ctx context.Context, r signing.Ref) (*signing.Document, error) {
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	d := &signing.Document{Title: AgreementTitle, Zone: time.UTC}
	if m.signing.Zone != nil {
		d.Zone = m.signing.Zone(ctx)
	}
	d.From = m.businessName(ctx, prog)
	if m.signing.From != nil {
		_, d.Color = m.signing.From(ctx)
	}
	version := func(n int, when time.Time) string {
		s := fmt.Sprintf("Version %d", n)
		if !when.IsZero() {
			s += ", " + when.In(d.Zone).Format("2 January 2006")
		}
		return s
	}
	parties := func(name string, theirs, ours *signing.Signature, open bool) {
		d.Parties = []signing.Party{{Label: "On behalf of " + d.From, Signature: ours}, {Label: "The affiliate, " + name, Signature: theirs, Signer: open}}
	}
	accepted := func(acc *Acceptance, a *Affiliate) *signing.Document {
		d.Body, d.Version, d.State = acc.Text, version(acc.TermsVersion, time.Time{}), signing.Done
		parties(a.Name, acc.shown(a), acc.counter(), false)
		d.Copies = copies(acc.Signature)
		return d
	}
	what, id, _ := strings.Cut(r.ID, ":")
	switch what {
	case "template":
		if !prog.hasTerms() {
			return nil, ErrNotFound
		}
		d.Body, d.Version = prog.Terms, version(prog.TermsVersion, prog.TermsAt)
		d.Parties = []signing.Party{{Label: "On behalf of " + d.From}, {Label: "The affiliate"}}
		return d, nil
	case "acceptance":
		acc, err := m.Acceptance(ctx, id)
		if err != nil {
			return nil, err
		}
		a, err := m.Affiliate(ctx, acc.AffiliateID)
		if err != nil {
			return nil, err
		}
		return accepted(acc, a), nil
	case "paper":
		s, err := m.Paper(ctx, id)
		if err != nil {
			return nil, err
		}
		a, err := m.Affiliate(ctx, s.AffiliateID)
		if err != nil {
			return nil, err
		}
		d.Body, d.Version, d.State = s.Text, version(s.TermsVersion, time.Time{}), signing.Reading
		parties(a.Name, nil, nil, false)
		d.Copies = copies(s.Signature)
		return d, nil
	case "terms":
	default:
		return nil, ErrNotFound
	}
	a, err := m.Affiliate(ctx, id)
	if err != nil {
		return nil, err
	}
	if !prog.hasTerms() {
		return nil, ErrNotFound
	}
	if a.TermsVersion >= prog.TermsVersion {
		accs, err := m.Acceptances(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		if len(accs) > 0 {
			return accepted(accs[0], a), nil
		}
	}
	paper, err := m.lastPaper(ctx, a.ID, prog.TermsVersion)
	if err != nil {
		return nil, err
	}
	d.Version, d.Rule, d.AskRole = version(prog.TermsVersion, prog.TermsAt), prog.TermsSigning, a.Profile.Company != ""
	if paper != nil && paper.Status == PaperWaiting {
		d.Body, d.State = paper.Text, signing.Checking
		parties(a.Name, paper.Signature, nil, false)
		d.Copies = copies(paper.Signature)
		return d, nil
	}
	if d.Body, _, err = m.TermsFor(ctx, a); err != nil {
		return nil, err
	}
	if paper != nil && paper.Status == PaperReturned {
		d.Note = "Your signed copy was sent back: " + paper.Reason
	}
	if a.Status != Active {
		d.State = signing.Reading
	}
	if m.termsGap(ctx, prog, a) {
		d.State, d.Note = signing.Reading, "This agreement isn't complete yet: your commission is not decided. You can read it now, and sign it later."
	}
	parties(a.Name, nil, nil, true)
	return d, nil
}

func copies(s *signing.Signature) []signing.File {
	if s == nil {
		return nil
	}
	return s.Files
}

// shown is the affiliate's signature, or, for a version accepted with the
// button, who did.
func (a *Acceptance) shown(aff *Affiliate) *signing.Signature {
	if a.Signature != nil {
		return a.Signature
	}
	return &signing.Signature{Way: "Accepted in the panel", Name: pick(a.Name, aff.Name), At: a.AcceptedAt}
}

func (a *Acceptance) counter() *signing.Signature {
	if a.CountersignedAt.IsZero() {
		return nil
	}
	return a.Countersignature
}

func (m *Manager) signDocument(ctx context.Context, r signing.Ref, d *signing.Document, s *signing.Signature) error {
	what, id, _ := strings.Cut(r.ID, ":")
	if what != "terms" || r.ReadOnly {
		return signing.Problem("This document can't be signed.")
	}
	_, _, err := m.SignTerms(at(ctx, r.Scope), id, d.Body, s)
	var p signing.Problem
	if err != nil && !errors.As(err, &p) && (errors.Is(err, ErrInvalid) || errors.Is(err, ErrStatus)) {
		return signing.Problem(sentence(err))
	}
	return err
}

// sentence is an error of this package in words for a page.
func sentence(err error) string {
	msg := err.Error()
	for _, e := range []error{ErrInvalid, ErrStatus} {
		msg = strings.TrimPrefix(msg, e.Error()+": ")
	}
	r, n := utf8.DecodeRuneInString(msg)
	return string(unicode.ToUpper(r)) + msg[n:] + "."
}

// SignTerms records an affiliate's signature on the program's terms, whose
// text, as rendered for them, is text. One given on the screen accepts the
// terms. One on paper waits for staff (ConfirmPaper, ReturnPaper); until
// then the affiliate's earnings wait as before.
func (m *Manager) SignTerms(ctx context.Context, affiliateID, text string, s *signing.Signature) (*Acceptance, *SignedPaper, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, nil, err
	}
	a, err := m.Affiliate(ctx, affiliateID)
	if err != nil {
		return nil, nil, err
	}
	if a.Status != Active {
		return nil, nil, fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
	}
	prog, err := m.Program(ctx)
	if err != nil {
		return nil, nil, err
	}
	now, cur, err := m.TermsFor(ctx, a)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case cur == 0:
		return nil, nil, fmt.Errorf("%w: the program has no terms", ErrDisabled)
	case a.TermsVersion >= cur:
		return nil, nil, fmt.Errorf("%w: you signed this version already", ErrStatus)
	case now != text:
		return nil, nil, fmt.Errorf("%w: the agreement changed; read the new version", ErrStatus)
	case m.termsGap(ctx, prog, a):
		return nil, nil, fmt.Errorf("%w: the agreement isn't complete yet", ErrStatus)
	}
	if err := s.Check(prog.TermsSigning); err != nil {
		return nil, nil, err
	}
	if s.DocHash != signing.Hash(text) {
		return nil, nil, fmt.Errorf("%w: the signature is for another text", ErrInvalid)
	}
	if s.Way != signing.Paper {
		acc, err := m.accepted(ctx, a, &Acceptance{TermsVersion: cur, Text: text, IP: s.IP, UserAgent: s.UserAgent, Signature: s})
		return acc, nil, err
	}
	paper := &SignedPaper{ID: newID("ppr"), TenantID: t, AffiliateID: a.ID, TermsVersion: cur, Text: text, Signature: s,
		Status: PaperWaiting, CreatedAt: m.now()}
	if err := m.create(ctx, paper); errors.Is(err, ErrDuplicate) {
		return nil, nil, fmt.Errorf("%w: a signed copy is being checked already", ErrStatus)
	} else if err != nil {
		return nil, nil, err
	}
	m.emit(EventPaperSent, t, Event{Affiliate: a, Paper: paper, Notify: prog.NotifyEmails})
	return nil, paper, nil
}

// PaperQuery filters Papers.
type PaperQuery struct {
	AffiliateID   string
	Status        PaperStatus
	Search        string
	Page, PerPage int
}

// Papers lists signed papers, newest first.
func (m *Manager) Papers(ctx context.Context, q PaperQuery) ([]*SignedPaper, int, error) {
	return find[SignedPaper](ctx, m, kindPaper, Filter{K1: q.AffiliateID, K2: string(q.Status), Search: q.Search, Page: q.Page, PerPage: q.PerPage})
}

// Paper returns a signed paper.
func (m *Manager) Paper(ctx context.Context, id string) (*SignedPaper, error) {
	return get[SignedPaper](ctx, m, kindPaper, id)
}

// lastPaper is the newest signed paper an affiliate sent of a version of the
// terms, or nil.
func (m *Manager) lastPaper(ctx context.Context, affiliateID string, version int) (*SignedPaper, error) {
	list, _, err := find[SignedPaper](ctx, m, kindPaper, Filter{K1: affiliateID, K3: strconv.Itoa(version), PerPage: 1})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// LastPaper is the newest signed paper an affiliate sent of the current
// terms, or nil.
func (m *Manager) LastPaper(ctx context.Context, affiliateID string) (*SignedPaper, error) {
	prog, err := m.Program(ctx)
	if err != nil || !prog.hasTerms() {
		return nil, err
	}
	return m.lastPaper(ctx, affiliateID, prog.TermsVersion)
}

// paperWaits says staff still have to check an affiliate's signed copy of
// the current terms.
func (m *Manager) paperWaits(ctx context.Context, affiliateID string) bool {
	p, err := m.LastPaper(ctx, affiliateID)
	return err == nil && p != nil && p.Status == PaperWaiting
}

// ConfirmPaper says that a signed paper has all pages of its text, signed.
// The affiliate has then accepted that version of the terms.
func (m *Manager) ConfirmPaper(ctx context.Context, id, by string) (*Acceptance, error) {
	s, err := m.Paper(ctx, id)
	if err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, s.AffiliateID)
	if err != nil {
		return nil, err
	}
	// decided first, so that two people who press at once make one acceptance
	accID := newID("acc")
	if s, err = m.decide(ctx, id, PaperConfirmed, "", by, accID); err != nil {
		return nil, err
	}
	return m.accepted(ctx, a, &Acceptance{ID: accID, TermsVersion: s.TermsVersion, Text: s.Text, IP: s.Signature.IP, UserAgent: s.Signature.UserAgent,
		Signature: s.Signature, PaperID: s.ID, CheckedBy: by})
}

// ReturnPaper sends a signed paper back: the affiliate sees the reason, and
// can sign again.
func (m *Manager) ReturnPaper(ctx context.Context, id, reason, by string) (*SignedPaper, error) {
	if reason = strings.TrimSpace(reason); reason == "" {
		return nil, fmt.Errorf("%w: say what is wrong with the copy", ErrInvalid)
	}
	s, err := m.decide(ctx, id, PaperReturned, reason, by, "")
	if err != nil {
		return nil, err
	}
	a, err := m.Affiliate(ctx, s.AffiliateID)
	if err != nil {
		return nil, err
	}
	m.emit(EventPaperReturned, s.TenantID, Event{Affiliate: a, Paper: s, Reason: reason})
	return s, nil
}

func (m *Manager) decide(ctx context.Context, id string, to PaperStatus, reason, by, acceptance string) (*SignedPaper, error) {
	return change[SignedPaper](ctx, m, kindPaper, id, func(s *SignedPaper) error {
		if s.Status != PaperWaiting {
			return fmt.Errorf("%w: this copy was checked already", ErrStatus)
		}
		s.Status, s.Reason, s.DecidedBy, s.DecidedAt, s.AcceptanceID = to, reason, by, m.now(), acceptance
		return nil
	})
}

// Countersign records the business's own signature on an accepted version,
// drawn or typed.
func (m *Manager) Countersign(ctx context.Context, acceptanceID, by string, sig *signing.Signature) (*Acceptance, error) {
	if err := sig.Check(signing.Electronic); err != nil {
		return nil, err
	}
	return change[Acceptance](ctx, m, kindAcceptance, acceptanceID, func(a *Acceptance) error {
		if !a.CountersignedAt.IsZero() {
			return fmt.Errorf("%w: already countersigned", ErrStatus)
		}
		a.CountersignedBy, a.CountersignedAt, a.Countersignature = by, m.now(), sig
		sig.DocHash, sig.At = a.Hash, a.CountersignedAt
		return nil
	})
}

// businessName is who the agreement is from.
func (m *Manager) businessName(ctx context.Context, prog *Program) string {
	if m.signing.From != nil {
		if name, _ := m.signing.From(ctx); strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}
	if prog.Name != "" {
		return prog.Name
	}
	if u, err := url.Parse(m.site(prog.TenantID)); err == nil {
		return u.Hostname()
	}
	return ""
}
