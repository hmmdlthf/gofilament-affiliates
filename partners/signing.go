package partners

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hmmdlthf/golaravel/pkg/ai"
	gcontext "github.com/hmmdlthf/golaravel/pkg/context"
	"github.com/hmmdlthf/golaravel/pkg/payment"
	"github.com/hmmdlthf/golaravel/pkg/signing"
)

// SigningOptions configure the page where agreements are read, printed and
// signed (golaravel's pkg/signing). All are optional.
type SigningOptions struct {
	// From is who the agreements are from, and their brand color (#rrggbb).
	// Default: the host of the business's site.
	From func(ctx context.Context) (name, color string)
	// Zone is the time zone signing times are shown in (default UTC).
	Zone func(ctx context.Context) *time.Location
	// Disk keeps the photos and scans of signed papers: a private golaravel
	// storage disk, default "local".
	Disk string
	// MaxBytes is the most a signed paper may weigh (default 25 MB). The app
	// must let requests of Manager.SigningBody bytes reach Prefix + "/sign".
	MaxBytes int64
	// Wrap is around the page, such as to translate it. Optional.
	Wrap func(http.Handler) http.Handler
	// Off leaves the page out: partners accept with a button.
	Off bool
}

// signLinkTTL is how long a link to an agreement works: links are made when
// a list or a page of the panel is shown.
const signLinkTTL = 12 * time.Hour

// PaperStatus is where a signed paper stands.
type PaperStatus string

const (
	// PaperWaiting: staff have to compare it with the text.
	PaperWaiting PaperStatus = "waiting"
	// PaperConfirmed: it was right, and the agreement is accepted.
	PaperConfirmed PaperStatus = "confirmed"
	// PaperReturned: it was sent back to the partner, with a reason.
	PaperReturned PaperStatus = "returned"
)

// SignedPaper is an agreement a partner printed, signed by hand and sent
// back as photos or a scan. It counts once staff confirm it.
type SignedPaper struct {
	ID          string `json:"id"`
	PartnerID   string `json:"partner_id"`
	AgreementID string `json:"agreement_id"`
	Key         string `json:"key"`
	VersionNo   int    `json:"version_no"`
	Title       string `json:"title"`
	// Text is the agreement as it was shown when the paper was sent.
	// signing.Code(Text) is the code printed on it.
	Text string `json:"text"`
	// Signature holds the files, and who sent them and when.
	Signature *signing.Signature `json:"signature"`
	// UserName is the account that sent it.
	UserName     string      `json:"user_name,omitempty"`
	Status       PaperStatus `json:"status"`
	Reason       string      `json:"reason,omitempty"`
	DecidedBy    string      `json:"decided_by,omitempty"`
	DecidedAt    time.Time   `json:"decided_at,omitzero"`
	AcceptanceID string      `json:"acceptance_id,omitempty"`
	CreatedAt    time.Time   `json:"created_at"`
	Version      int         `json:"version"`
}

type clientIPKey struct{}

func (m *Manager) openSigning() error {
	if len(m.linkKey) == 0 || m.signing.Off {
		return nil
	}
	s, err := signing.NewSite(signing.SiteOptions{Key: m.linkKey, Path: m.prefix + "/sign", Load: m.loadDocument, Sign: m.signDocument,
		Disk: m.signing.Disk, Dir: "agreements", MaxBytes: m.signing.MaxBytes, Now: m.now,
		ClientIP: func(r *http.Request) string {
			ip, _ := r.Context().Value(clientIPKey{}).(string)
			return ip
		}})
	m.signSite = s
	return err
}

// CanSign reports whether there is a page to sign agreements on.
func (m *Manager) CanSign() bool { return m.signSite != nil }

// SigningPath is where that page is, and SigningBody the largest request it
// takes (0 without one).
func (m *Manager) SigningPath() string { return m.prefix + "/sign" }

// SigningBody: see SigningPath.
func (m *Manager) SigningBody() int64 {
	if m.signSite == nil {
		return 0
	}
	return m.signSite.MaxBytes()
}

// AgreementAI is Options.AgreementAI.
func (m *Manager) AgreementAI() ai.Provider { return m.agreementAI }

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
	r.Scope = m.ScopeOf(ctx)
	return m.signSite.Link(m.site(r.Scope), r, signLinkTTL)
}

// AgreementLink is the page where a partner reads, prints and signs an
// agreement, for one of its users. "" without a page. Give it only to that
// user: whoever has the link can sign, for 12 hours.
func (m *Manager) AgreementLink(ctx context.Context, partnerID, agreementID, userID, userName string) string {
	return m.docLink(ctx, signing.Ref{ID: "agreement:" + partnerID + ":" + agreementID, UserID: userID, Name: userName})
}

// AcceptanceLink opens an accepted agreement with its signatures, to read
// and print.
func (m *Manager) AcceptanceLink(ctx context.Context, acceptanceID string) string {
	return m.docLink(ctx, signing.Ref{ID: "acceptance:" + acceptanceID, ReadOnly: true})
}

// TemplateLink opens an agreement as it is written, before a partner's
// details are filled in.
func (m *Manager) TemplateLink(ctx context.Context, agreementID string) string {
	return m.docLink(ctx, signing.Ref{ID: "template:" + agreementID, ReadOnly: true})
}

// PaperLink opens the text a signed paper should have, with the photos or
// scans under it.
func (m *Manager) PaperLink(ctx context.Context, paperID string) string {
	return m.docLink(ctx, signing.Ref{ID: "paper:" + paperID, ReadOnly: true})
}

// FileLink opens a photo or scan of a signed paper.
func (m *Manager) FileLink(ctx context.Context, f signing.File) string {
	if m.signSite == nil {
		return ""
	}
	return m.signSite.FileLink(m.site(m.ScopeOf(ctx)), f, signLinkTTL)
}

// scoped is a context for the business of a signed link.
func scoped(ctx context.Context, r signing.Ref) context.Context {
	if r.Scope != "" {
		return ForScope(ctx, r.Scope)
	}
	return ctx
}

func (m *Manager) loadDocument(ctx context.Context, r signing.Ref) (*signing.Document, error) {
	d, err := m.document(scoped(ctx, r), r)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrScope) {
		return nil, signing.ErrNotFound
	}
	return d, err
}

func (m *Manager) document(ctx context.Context, r signing.Ref) (*signing.Document, error) {
	d := &signing.Document{Zone: time.UTC, AskRole: true}
	if m.signing.Zone != nil {
		d.Zone = m.signing.Zone(ctx)
	}
	if m.signing.From != nil {
		d.From, d.Color = m.signing.From(ctx)
	}
	if d.From == "" {
		if u, err := url.Parse(m.site(m.ScopeOf(ctx))); err == nil {
			d.From = u.Hostname()
		}
	}
	version := func(n int, at time.Time) string {
		s := fmt.Sprintf("Version %d", n)
		if !at.IsZero() {
			s += ", " + at.In(d.Zone).Format("2 January 2006")
		}
		return s
	}
	parties := func(p *Partner, theirs, ours *signing.Signature, open bool) {
		name := "the partner"
		if p != nil {
			name = p.Name
		}
		d.Parties = []signing.Party{{Label: "On behalf of " + d.From, Signature: ours}, {Label: "On behalf of " + name, Signature: theirs, Signer: open}}
	}
	what, id, _ := strings.Cut(r.ID, ":")
	switch what {
	case "template":
		a, err := m.Agreement(ctx, id)
		if err != nil {
			return nil, err
		}
		d.Title, d.Body, d.Version = a.Title, a.Body, version(a.VersionNo, a.CreatedAt)
		parties(nil, nil, nil, false)
		return d, nil
	case "acceptance":
		acc, err := m.Acceptance(ctx, id)
		if err != nil {
			return nil, err
		}
		p, err := m.Partner(ctx, acc.PartnerID)
		if err != nil {
			return nil, err
		}
		d.Title, d.Body, d.Version, d.State = acc.Title, acc.Text, version(acc.VersionNo, time.Time{}), signing.Done
		parties(p, acc.shown(), acc.counter(), false)
		d.Copies = copies(acc.Signature)
		return d, nil
	case "paper":
		s, err := m.Paper(ctx, id)
		if err != nil {
			return nil, err
		}
		p, err := m.Partner(ctx, s.PartnerID)
		if err != nil {
			return nil, err
		}
		d.Title, d.Body, d.Version, d.State = s.Title, s.Text, version(s.VersionNo, time.Time{}), signing.Reading
		parties(p, nil, nil, false)
		d.Copies = copies(s.Signature)
		return d, nil
	case "agreement":
	default:
		return nil, ErrNotFound
	}
	partnerID, agreementID, _ := strings.Cut(id, ":")
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	a, err := m.Agreement(ctx, agreementID)
	if err != nil {
		return nil, err
	}
	d.Title, d.Version, d.Rule, d.AskRole = a.Title, version(a.VersionNo, a.CreatedAt), a.Signing, p.Kind != Agent
	accs, err := m.Acceptances(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	for _, acc := range accs {
		if acc.AgreementID == a.ID {
			d.Body, d.State = acc.Text, signing.Done
			parties(p, acc.shown(), acc.counter(), false)
			d.Copies = copies(acc.Signature)
			return d, nil
		}
	}
	papers, _, err := m.Papers(ctx, PaperQuery{PartnerID: p.ID, AgreementID: a.ID})
	if err != nil {
		return nil, err
	}
	if len(papers) > 0 && papers[0].Status == PaperWaiting {
		d.Body, d.State = papers[0].Text, signing.Checking
		parties(p, papers[0].Signature, nil, false)
		d.Copies = copies(papers[0].Signature)
		return d, nil
	}
	cur, err := m.CurrentAgreements(ctx, p)
	if err != nil {
		return nil, err
	}
	current := false
	for _, c := range cur {
		current = current || c.ID == a.ID
	}
	if !current {
		return nil, ErrNotFound
	}
	if len(papers) > 0 && papers[0].Status == PaperReturned {
		d.Note = "Your signed copy was sent back: " + papers[0].Reason
	}
	d.Body = m.Render(ctx, a, p)
	if !p.Status.Live() {
		d.State = signing.Reading
	}
	if m.AgreementHold(ctx, a) != "" {
		d.State, d.Note = signing.Reading, "This agreement isn't complete yet. You can read it now, and sign it later."
	}
	parties(p, nil, nil, true)
	return d, nil
}

func copies(s *signing.Signature) []signing.File {
	if s == nil {
		return nil
	}
	return s.Files
}

// shown is the partner's signature, or, for one that only accepted, who did.
func (a *Acceptance) shown() *signing.Signature {
	if a.Signature != nil {
		return a.Signature
	}
	return &signing.Signature{Way: "Accepted in the panel", Name: payPick(a.UserName, a.UserID), At: a.AcceptedAt}
}

func (a *Acceptance) counter() *signing.Signature {
	if a.CountersignedAt.IsZero() {
		return nil
	}
	if a.Countersignature != nil {
		return a.Countersignature
	}
	return &signing.Signature{Way: "Countersigned in the panel", Name: a.CountersignedBy, At: a.CountersignedAt}
}

func (m *Manager) signDocument(ctx context.Context, r signing.Ref, d *signing.Document, s *signing.Signature) error {
	ctx = scoped(ctx, r)
	what, id, _ := strings.Cut(r.ID, ":")
	partnerID, agreementID, _ := strings.Cut(id, ":")
	if what != "agreement" || r.ReadOnly {
		return signing.Problem("This document can't be signed.")
	}
	_, _, err := m.SignAgreement(ctx, partnerID, agreementID, r.Name, d.Body, s)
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

// SignAgreement records a partner's signature on an agreement whose text, as
// rendered for it, is text. One given on the screen accepts the agreement.
// One on paper waits for staff (ConfirmPaper, ReturnPaper).
func (m *Manager) SignAgreement(ctx context.Context, partnerID, agreementID, userName, text string, s *signing.Signature) (*Acceptance, *SignedPaper, error) {
	if s == nil {
		return nil, nil, fmt.Errorf("%w: a signature is required", ErrInvalid)
	}
	info := AcceptInfo{UserID: payPick(s.UserID, "user"), UserName: payPick(userName, s.Name), IP: s.IP, UserAgent: s.UserAgent}
	if s.Way != signing.Paper {
		acc, err := m.accept(ctx, partnerID, agreementID, info, accepted{sig: s, text: text})
		return acc, nil, err
	}
	p, err := m.Partner(ctx, partnerID)
	if err != nil {
		return nil, nil, err
	}
	if !p.Status.Live() {
		return nil, nil, fmt.Errorf("%w: the partner is %s", ErrStatus, p.Status)
	}
	a, err := m.Agreement(ctx, agreementID)
	if err != nil {
		return nil, nil, err
	}
	if m.AgreementHold(ctx, a) != "" {
		return nil, nil, errHold
	}
	if err := s.Check(a.Signing); err != nil {
		return nil, nil, err
	}
	if s.DocHash != signing.Hash(text) {
		return nil, nil, fmt.Errorf("%w: the signature is for another text", ErrInvalid)
	}
	paper := &SignedPaper{ID: newID("ppr"), PartnerID: p.ID, AgreementID: a.ID, Key: a.Key, VersionNo: a.VersionNo, Title: a.Title,
		Text: text, Signature: s, UserName: info.UserName, Status: PaperWaiting, CreatedAt: m.now()}
	if err := m.create(ctx, paper); errors.Is(err, ErrDuplicate) {
		return nil, nil, fmt.Errorf("%w: a signed copy is being checked already", ErrInvalid)
	} else if err != nil {
		return nil, nil, err
	}
	_, _ = change[Partner](ctx, m, kindPartner, p.ID, func(p *Partner) error {
		p.log(paper.CreatedAt, info.UserName, fmt.Sprintf("Sent the signed %s (version %d)", a.Title, a.VersionNo))
		return nil
	})
	m.send(ctx, EventPaperSent, Event{Partner: p, Agreement: a, Paper: paper})
	return nil, paper, nil
}

// PaperQuery filters Papers.
type PaperQuery struct {
	PartnerID, AgreementID string
	Status                 PaperStatus
	Search                 string
	Page, PerPage          int
}

// Papers lists signed papers, newest first.
func (m *Manager) Papers(ctx context.Context, q PaperQuery) ([]*SignedPaper, int, error) {
	return find[SignedPaper](ctx, m.store, kindPaper, Filter{K1: q.PartnerID, K2: string(q.Status), K3: q.AgreementID, Search: q.Search,
		Page: q.Page, PerPage: q.PerPage})
}

// Paper returns a signed paper.
func (m *Manager) Paper(ctx context.Context, id string) (*SignedPaper, error) {
	return get[SignedPaper](ctx, m.store, kindPaper, id)
}

// WaitingPaper is the signed paper of a partner's agreement that staff still
// have to check, or nil.
func (m *Manager) WaitingPaper(ctx context.Context, partnerID, agreementID string) (*SignedPaper, error) {
	list, _, err := m.Papers(ctx, PaperQuery{PartnerID: partnerID, AgreementID: agreementID, Status: PaperWaiting, PerPage: 1})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// ConfirmPaper says that a signed paper has all pages of its text, signed.
// The partner has then accepted the agreement.
func (m *Manager) ConfirmPaper(ctx context.Context, id, by string) (*Acceptance, error) {
	s, err := m.Paper(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Status != PaperWaiting {
		return nil, fmt.Errorf("%w: this copy was checked already", ErrStatus)
	}
	acc, err := m.accept(ctx, s.PartnerID, s.AgreementID, AcceptInfo{UserID: payPick(s.Signature.UserID, "user"), UserName: s.UserName, IP: s.Signature.IP,
		UserAgent: s.Signature.UserAgent}, accepted{sig: s.Signature, text: s.Text, paper: s, checkedBy: by})
	if err != nil {
		return nil, err
	}
	_, err = m.decide(ctx, id, PaperConfirmed, "", by, acc.ID)
	return acc, err
}

// ReturnPaper sends a signed paper back: the partner sees the reason, and
// can sign again.
func (m *Manager) ReturnPaper(ctx context.Context, id, reason, by string) (*SignedPaper, error) {
	if reason = strings.TrimSpace(reason); reason == "" {
		return nil, fmt.Errorf("%w: say what is wrong with the copy", ErrInvalid)
	}
	s, err := m.decide(ctx, id, PaperReturned, reason, by, "")
	if err != nil {
		return nil, err
	}
	p, err := m.Partner(ctx, s.PartnerID)
	if err != nil {
		return nil, err
	}
	m.send(ctx, EventPaperReturned, Event{Partner: p, Paper: s, Reason: reason})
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

// ---- variables --------------------------------------------------------------------

// AgreementVariables are the names an agreement may use in {{ }}, besides
// the app's own (Options.AgreementVars) and those of one agreement or partner.
func (m *Manager) AgreementVariables(ctx context.Context) []string {
	out := []string{"partner.name", "partner.kind", "partner.email", "partner.country", "partner.address", "partner.place",
		"partner.tax_id", "tier.name", "tier.discount", "commission.rate", "payment_terms", "date", "terms.setup_rate",
		"terms.monthly_rate", "terms.kind", "terms.tier_clause", "terms.rates_table", "terms.billing_clause", "terms.duration",
		"terms.hold_days", "terms.attribution_days", "terms.payout_minimum", "terms.rate_notice_days", "terms.price_notice_days",
		"terms.grace_days"}
	if m.agreementVars != nil {
		own := make([]string, 0, 4)
		for k := range m.agreementVars(ctx) {
			own = append(own, k)
		}
		sort.Strings(own)
		out = append(out, own...)
	}
	return out
}

// contractVars are the variables for the clauses of a full agreement: the
// program's and the settings' periods, and how the partner's customers are
// billed.
func (m *Manager) contractVars(ctx context.Context, p *Partner) map[string]string {
	v := map[string]string{"terms.duration": "for as long as it pays us", "terms.payout_minimum": "none", "terms.billing_clause": m.billingClause(p),
		"terms.hold_days": "30", "terms.attribution_days": "60", "partner.place": "", "terms.rate_notice_days": "30",
		"terms.price_notice_days": "14", "terms.grace_days": "7"}
	var place []string
	for _, s := range []string{strings.Join(strings.Fields(strings.ReplaceAll(p.Address, "\n", ", ")), " "), p.Country} {
		if s != "" {
			place = append(place, s)
		}
	}
	v["partner.place"] = strings.Join(place, ", ")
	if set, err := m.Settings(ctx); err == nil {
		v["terms.rate_notice_days"], v["terms.price_notice_days"] = itoa(set.RateNoticeDays), itoa(set.PriceNoticeDays)
		if set.ResellerHoldDays > 0 {
			v["terms.hold_days"] = itoa(set.ResellerHoldDays)
		}
		if set.PartnerGraceDays > 0 {
			v["terms.grace_days"] = itoa(set.PartnerGraceDays)
		}
	}
	if p.Kind != Agent {
		return v
	}
	prog, err := m.programOf(ctx, p)
	if err != nil {
		return v
	}
	v["terms.hold_days"], v["terms.attribution_days"] = itoa(int(prog.hold()/day)), itoa(int(prog.attributionWindow()/day))
	if r, ok := m.ratesFor(ctx, p, prog, "", m.now()); ok {
		switch r.Duration {
		case FirstPayment:
			v["terms.duration"] = "on its first payment only"
		case Recurring:
			v["terms.duration"] = fmt.Sprintf("for %d months", r.Months)
		}
	}
	var least []string
	for cur, n := range prog.Threshold {
		if n > 0 {
			least = append(least, payment.FormatMoney(n, cur))
		}
	}
	sort.Strings(least)
	if len(least) > 0 {
		v["terms.payout_minimum"] = strings.Join(least, " or ")
	}
	return v
}

func (m *Manager) billingClause(p *Partner) string {
	switch {
	case m.trade != nil:
		return "You buy from us at your discount and sell at your own prices, in your own name."
	case p.Kind == Distributor:
		return "You buy from us at your discount, set the prices of your resellers and bill them yourself. We bill you with a monthly statement."
	case p.OwnPrices():
		return "You set the price your customers pay. We bill them and collect their payments."
	case p.Kind == Agent:
		return "We bill your customers at our price and collect their payments."
	case p.Mode() == PartnerPrice:
		return "You set the price your customers pay. We bill them at it, collect their payments, and pay you what is above the price at which you buy, less the cost of collecting it."
	case p.Mode() == PartnerBills:
		return "You set your own prices, bill your customers and collect their payments yourself. We bill you for their plans with a monthly statement."
	}
	return "We bill your customers at our price and collect their payments. You earn your share of each payment."
}
