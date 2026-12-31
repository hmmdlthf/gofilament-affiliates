package partners_test

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/signing"
	"github.com/hmmdlthf/golaravel/pkg/storage"

	"github.com/golaravel/gofilament-affiliates/partners"
)

// signer reads and signs agreements as a partner's browser does.
type signer struct {
	t *testing.T
	h http.Handler
}

func (s *signer) get(link string) (int, string) {
	s.t.Helper()
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, httptest.NewRequest("GET", link, nil))
	return rec.Code, rec.Body.String()
}

var docField = regexp.MustCompile(`name="doc" value="([0-9a-f]+)"`)

func (s *signer) post(link string, fields map[string]string, files ...string) (int, string) {
	s.t.Helper()
	_, page := s.get(link)
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	if m := docField.FindStringSubmatch(page); m != nil {
		_ = w.WriteField("doc", m[1])
	}
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	for _, f := range files {
		x, _ := w.CreateFormFile("files", f)
		_, _ = x.Write([]byte("%PDF-1.7 " + f))
	}
	_ = w.Close()
	r := httptest.NewRequest("POST", link, &b)
	r.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, r)
	return rec.Code, rec.Body.String()
}

func TestSigningAnAgreement(t *testing.T) {
	t.Cleanup(storage.Swap("local", storage.NewMemoryDriver()))
	a := newTradeApp(t)
	ctx := inShop("one")
	ag := must[*partners.Agreement](t)(a.m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Reseller, Title: "Reseller agreement",
		Body: "# Terms\n\n{{partner.name}} gets **{{tier.discount}}** off.", Signing: signing.Choice}))
	p := a.join(t, "one", partners.Reseller, "ann@r.test", 2000)
	app := golaravel.New()
	a.m.Routes(app)
	s := &signer{t, app}
	link := a.m.AgreementLink(ctx, p.ID, ag.ID, "u1", "")
	if !strings.HasPrefix(link, "https://one.test/resellers/sign?") {
		t.Fatalf("link %s", link)
	}
	code, page := s.get(link)
	for _, want := range []string{"Reseller agreement", "ann@r.test gets", "<h1>Terms</h1>", "On behalf of one.test", "Version 1"} {
		if code != 200 || !strings.Contains(page, want) {
			t.Errorf("%d: no %q on the page", code, want)
		}
	}
	// a link of one shop is no use in another
	u, _ := url.Parse(link)
	q := u.Query()
	q.Set("o", "two")
	u.RawQuery = q.Encode()
	if code, _ := s.get(u.String()); code != 403 {
		t.Errorf("another shop's: %d", code)
	}
	// it has to be signed: the button is not enough
	if _, err := a.m.Accept(ctx, p.ID, ag.ID, partners.AcceptInfo{UserID: "u1"}); !errors.Is(err, partners.ErrInvalid) {
		t.Errorf("accepted without a signature: %v", err)
	}
	typed := map[string]string{"way": "typed", "name": "Ann Perera", "role": "Owner", "agree": "1"}
	if code, _ := s.post(link, typed); code != 303 {
		t.Fatalf("typed: %d", code)
	}
	accs := must[[]*partners.Acceptance](t)(a.m.Acceptances(ctx, p.ID))
	if len(accs) != 1 || accs[0].Signature == nil || accs[0].Signature.Name != "Ann Perera" || accs[0].Signature.Role != "Owner" ||
		accs[0].UserID != "u1" || !accs[0].Verify() || accs[0].Signature.DocHash != accs[0].Hash {
		t.Fatalf("acceptance %+v", accs)
	}
	if p = must[*partners.Partner](t)(a.m.Partner(ctx, p.ID)); p.Status != partners.Active {
		t.Errorf("status %s", p.Status)
	}
	s.post(link, typed) // pressed twice
	if len(must[[]*partners.Acceptance](t)(a.m.Acceptances(ctx, p.ID))) != 1 {
		t.Error("signed twice")
	}
	// the business signs too, and the page shows both
	sig := &signing.Signature{Way: signing.Typed, Name: "The Boss", Role: "Director"}
	if _, err := a.m.CountersignWith(ctx, accs[0].ID, "boss", sig); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.CountersignWith(ctx, accs[0].ID, "boss", nil); !errors.Is(err, partners.ErrStatus) {
		t.Errorf("countersigned twice: %v", err)
	}
	if _, page := s.get(a.m.AcceptanceLink(ctx, accs[0].ID)); !strings.Contains(page, "Ann Perera") || !strings.Contains(page, "The Boss") || strings.Contains(page, "<form") {
		t.Error("the signed page has no signatures, or still asks")
	}
	if code, page := s.get(a.m.TemplateLink(ctx, ag.ID)); code != 200 || !strings.Contains(page, "{{partner.name}}") {
		t.Errorf("template: %d", code)
	}
	if code, _ := s.get(a.m.TemplateLink(ctx, "agr_none")); code != 404 {
		t.Errorf("no such agreement: %d", code)
	}
}

// An agreement whose text has a gap can be read, but nobody signs it.
func TestAgreementWithAGap(t *testing.T) {
	t.Cleanup(storage.Swap("local", storage.NewMemoryDriver()))
	a := newTradeApp(t)
	ctx := inShop("one")
	publish := func(body string, rule signing.Rule) *partners.Agreement {
		return must[*partners.Agreement](t)(a.m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Reseller, Title: "Reseller agreement",
			Body: body, Signing: rule, Required: true}))
	}
	ag := publish("# Terms\n\nBetween {{ company.name }} and {{partner.name}}.", signing.Choice)
	p := a.join(t, "one", partners.Reseller, "ann@r.test", 2000)
	app := golaravel.New()
	a.m.Routes(app)
	s := &signer{t, app}
	link := a.m.AgreementLink(ctx, p.ID, ag.ID, "u1", "")
	typed := map[string]string{"way": "typed", "name": "Ann Perera", "role": "Owner", "agree": "1"}

	a.missing = []string{"company.name"}
	if code, page := s.get(link); code != 200 || !strings.Contains(page, "complete yet") || strings.Contains(page, "<form") {
		t.Errorf("%d: the page still asks for a signature", code)
	}
	s.post(link, typed)
	s.post(link, map[string]string{"way": "paper", "name": "Ann Perera", "role": "Owner", "agree": "1"}, "scan.pdf")
	text := a.m.Render(ctx, ag, p)
	for _, way := range []signing.Way{signing.Typed, signing.Paper} {
		if _, _, err := a.m.SignAgreement(ctx, p.ID, ag.ID, "Ann", text, &signing.Signature{Way: way, Name: "Ann Perera", DocHash: signing.Hash(text)}); !errors.Is(err, partners.ErrInvalid) {
			t.Errorf("signed %s: %v", way, err)
		}
	}
	if list := must[[]*partners.Acceptance](t)(a.m.Acceptances(ctx, p.ID)); len(list) != 0 {
		t.Fatalf("accepted: %+v", list)
	}
	list, err := a.m.NeedsAttention(ctx)
	if err != nil || !slices.ContainsFunc(list, func(x partners.Attention) bool {
		return x.What == partners.AttentionAgreement && strings.Contains(x.Text, "Fill in the business details.")
	}) {
		t.Errorf("staff aren't told: %+v %v", list, err)
	}

	// a text without the variable isn't held, and neither is one with a value
	button := publish("Between Example Ltd and {{partner.name}}.", "")
	if a.m.AgreementHold(ctx, button) != "" {
		t.Error("held without a gap")
	}
	ag = publish("Between {{company.name}} and {{partner.name}}.", "")
	if _, err := a.m.Accept(ctx, p.ID, ag.ID, partners.AcceptInfo{UserID: "u1"}); !errors.Is(err, partners.ErrInvalid) {
		t.Errorf("accepted with the button: %v", err)
	}
	a.missing = nil
	if _, err := a.m.Accept(ctx, p.ID, ag.ID, partners.AcceptInfo{UserID: "u1"}); err != nil {
		t.Errorf("complete: %v", err)
	}
}

func TestSigningOnPaper(t *testing.T) {
	t.Cleanup(storage.Swap("local", storage.NewMemoryDriver()))
	a := newTradeApp(t)
	ctx := inShop("one")
	ag := must[*partners.Agreement](t)(a.m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Reseller, Title: "Terms", Body: "Be fair.",
		Signing: signing.OnPaper, Required: true, Deadline: a.now.AddDate(0, 0, 1)}))
	p := a.join(t, "one", partners.Reseller, "ann@r.test", 2000)
	app := golaravel.New()
	a.m.Routes(app)
	s := &signer{t, app}
	link := a.m.AgreementLink(ctx, p.ID, ag.ID, "u1", "")
	if code, _ := s.post(link, map[string]string{"way": "typed", "name": "Ann", "agree": "1"}); code != 422 {
		t.Errorf("typed on a paper only agreement: %d", code)
	}
	paper := map[string]string{"way": "paper", "name": "Ann", "agree": "1"}
	if code, _ := s.post(link, paper, "1.pdf", "2.pdf"); code != 303 {
		t.Fatalf("paper: %d", code)
	}
	w, err := a.m.WaitingPaper(ctx, p.ID, ag.ID)
	if err != nil || w == nil || len(w.Signature.Files) != 2 {
		t.Fatalf("waiting %+v: %v", w, err)
	}
	if accs, _ := a.m.Acceptances(ctx, p.ID); len(accs) != 0 {
		t.Fatal("accepted before anyone checked it")
	}
	if w, _ := a.m.WaitingPaper(inShop("two"), p.ID, ag.ID); w != nil {
		t.Error("another shop sees it")
	}
	s.post(link, paper, "again.pdf")
	if _, n, _ := a.m.Papers(ctx, partners.PaperQuery{PartnerID: p.ID}); n != 1 {
		t.Errorf("%d papers wait", n)
	}
	// the partner did its part: late staff don't restrict it
	a.now = a.now.AddDate(0, 0, 5)
	if why, err := a.m.Restricted(ctx, p.ID); why != "" || err != nil {
		t.Errorf("restricted: %q %v", why, err)
	}
	if list, _ := a.m.NeedsAttention(ctx); len(list) != 1 || list[0].What != partners.AttentionPaper || list[0].PaperID != w.ID {
		t.Errorf("attention %+v", list)
	}
	if _, page := s.get(a.m.PaperLink(ctx, w.ID)); !strings.Contains(page, "The signed copy") || !strings.Contains(page, "1.pdf") || !strings.Contains(page, signing.Code(w.Text)) {
		t.Error("staff don't see the copy")
	}
	if _, err := a.m.ReturnPaper(ctx, w.ID, " ", "boss"); !errors.Is(err, partners.ErrInvalid) {
		t.Errorf("sent back without a reason: %v", err)
	}
	must[*partners.SignedPaper](t)(a.m.ReturnPaper(ctx, w.ID, "Page 2 is missing.", "boss"))
	if why, _ := a.m.Restricted(ctx, p.ID); why == "" {
		t.Error("sent back past the deadline, yet not restricted")
	}
	if _, page := s.get(link); !strings.Contains(page, "Page 2 is missing.") || !strings.Contains(page, "<form") {
		t.Error("the partner can't see why, or can't sign again")
	}
	if code, _ := s.post(link, paper, "all.pdf"); code != 303 {
		t.Fatalf("again: %d", code)
	}
	w, _ = a.m.WaitingPaper(ctx, p.ID, ag.ID)
	// a newer version doesn't undo what they signed
	must[*partners.Agreement](t)(a.m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Reseller, Title: "Terms", Body: "Be fairer.", Signing: signing.Choice}))
	acc := must[*partners.Acceptance](t)(a.m.ConfirmPaper(ctx, w.ID, "boss"))
	if acc.PaperID != w.ID || acc.CheckedBy != "boss" || acc.VersionNo != 1 || acc.Text != "Be fair." {
		t.Errorf("acceptance %+v", acc)
	}
	if _, err := a.m.ConfirmPaper(ctx, w.ID, "boss"); !errors.Is(err, partners.ErrStatus) {
		t.Errorf("confirmed twice: %v", err)
	}
	if p = must[*partners.Partner](t)(a.m.Partner(ctx, p.ID)); p.Status != partners.Active {
		t.Errorf("status %s", p.Status)
	}
}

// An agreement for each plan: the closest one counts.
func TestAgreementForEachPlan(t *testing.T) {
	w := newWorld(t)
	ctx, m := context.Background(), w.m
	pub := func(a partners.Agreement) *partners.Agreement {
		t.Helper()
		a.Title, a.Body = "T", "x"
		got, err := m.PublishAgreement(ctx, a)
		w.ok(err)
		return got
	}
	plain, custom := w.active(partners.Agent, "Plain", ""), w.custom("Kamala", 0) // these publish agreements too
	all := pub(partners.Agreement{Kind: partners.Agent})
	own := pub(partners.Agreement{Kind: partners.Agent, Mode: partners.PartnerPrice})
	pub(partners.Agreement{Kind: partners.Agent, Mode: partners.PartnerPrice})
	current := func(p *partners.Partner) *partners.Agreement {
		t.Helper()
		list, err := m.CurrentAgreements(ctx, p)
		w.ok(err)
		if len(list) != 1 {
			t.Fatalf("%d agreements", len(list))
		}
		return list[0]
	}
	if ok, err := m.Latest(ctx, own); ok || err != nil {
		t.Errorf("version 1 is the latest: %v", err)
	}
	if a := current(plain); a.ID != all.ID {
		t.Errorf("plain agent: %+v", a)
	}
	if a := current(custom); a.Mode != partners.PartnerPrice || a.VersionNo != 2 {
		t.Errorf("custom agent: %+v", a)
	}
	progs, err := m.Programs(ctx)
	w.ok(err)
	of := pub(partners.Agreement{Kind: partners.Agent, ProgramID: progs[0].ID})
	if a := current(plain); a.ID != of.ID {
		t.Errorf("program: %+v", a)
	}
	mine := pub(partners.Agreement{Kind: partners.Agent, PartnerID: plain.ID})
	if a := current(plain); a.ID != mine.ID {
		t.Errorf("its own: %+v", a)
	}
	for _, bad := range []partners.Agreement{{Kind: partners.Reseller, ProgramID: progs[0].ID}, {Kind: partners.Agent, Mode: partners.PartnerBills},
		{Kind: partners.Agent, Signing: "stamp"}} {
		bad.Title, bad.Body = "T", "x"
		if _, err := m.PublishAgreement(ctx, bad); !errors.Is(err, partners.ErrInvalid) {
			t.Errorf("published %+v: %v", bad, err)
		}
	}
	// every variable offered is filled in
	a, err := m.PublishAgreement(ctx, partners.Agreement{Kind: partners.Agent, PartnerID: plain.ID, Title: "T",
		Body: "{{" + strings.Join(m.AgreementVariables(ctx), "}} {{") + "}}"})
	w.ok(err)
	if out := m.Render(ctx, a, plain); strings.Contains(out, "{{") {
		t.Errorf("left: %s", out)
	}
}
