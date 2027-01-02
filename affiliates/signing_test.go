package affiliates_test

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/signing"
	"github.com/hmmdlthf/golaravel/pkg/storage"
)

// withSigning gives the env an engine with a page to sign on.
func (e *env) withSigning(t *testing.T) http.Handler {
	t.Helper()
	t.Cleanup(storage.Swap("local", storage.NewMemoryDriver()))
	m, err := affiliates.New(affiliates.Options{Store: e.store, Ledger: e.led, Events: e.ev,
		LinkKey: []byte("link-key"), BaseURL: "https://shop.test", Now: e.clock.now, Signing: &affiliates.SigningOptions{},
		SiteURL: func(t string) string { return "https://" + t + ".test" },
		TermsVars: func(ctx context.Context) map[string]string {
			return map[string]string{"shop_address": "1 Main Street\nColombo", "reg_no": "PV 1"}
		}})
	if err != nil {
		t.Fatal(err)
	}
	e.m = m
	app := golaravel.New()
	m.Routes(app)
	return app
}

var docField = regexp.MustCompile(`name="doc" value="([0-9a-f]+)"`)

func open(h http.Handler, link string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", link, nil))
	return rec.Code, rec.Body.String()
}

func sign(h http.Handler, link, way string, files ...string) (int, string) {
	_, page := open(h, link)
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	if m := docField.FindStringSubmatch(page); m != nil {
		_ = w.WriteField("doc", m[1])
	}
	for k, v := range map[string]string{"way": way, "name": "Ann Lee", "agree": "1"} {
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
	h.ServeHTTP(rec, r)
	return rec.Code, rec.Body.String()
}

func first[T any](list []T, _ int, err error) T {
	if err != nil {
		panic(err)
	}
	return list[0]
}

func TestSignTermsOnTheScreen(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		h := e.withSigning(t)
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = shopTerms + " {{shop_details}} {{reg_no}}" })
		link := e.m.AgreementLink(s.ctx, s.aff)
		if !strings.HasPrefix(link, "https://pudding.test/join/sign?") {
			t.Fatal(link)
		}
		code, page := open(h, link)
		for _, want := range []string{"Affiliate agreement", "you earn 10% on everything", "pudding, 1 Main Street, Colombo PV 1", "On behalf of pudding", "Ann Lee"} {
			if code != 200 || !strings.Contains(page, want) {
				t.Errorf("%d: no %q", code, want)
			}
		}
		// the button is not enough
		if _, err := e.m.AcceptTerms(s.ctx, s.aff.ID, 1, "", ""); !errors.Is(err, affiliates.ErrInvalid) {
			t.Errorf("accepted without signing: %v", err)
		}
		if code, page := sign(h, link, "typed"); code != 303 {
			t.Fatalf("signed: %d %s", code, page)
		}
		a := must(e.m.Affiliate(s.ctx, s.aff.ID))
		eq(t, "accepted", a.TermsVersion, 1)
		eq(t, "event", e.saw(affiliates.EventTermsAccepted), 1)
		acc := must(e.m.Acceptances(s.ctx, a.ID))[0]
		if acc.Signature == nil || acc.Signature.Way != signing.Typed || acc.Signature.DocHash != acc.Hash || !acc.Verify() || acc.Name != "Ann Lee" {
			t.Errorf("acceptance %+v", acc)
		}
		sign(h, link, "typed") // pressed twice
		eq(t, "one acceptance", len(must(e.m.Acceptances(s.ctx, a.ID))), 1)

		// the shop signs too
		must(e.m.Countersign(s.ctx, acc.ID, "boss", &signing.Signature{Way: signing.Typed, Name: "The Boss"}))
		if _, err := e.m.Countersign(s.ctx, acc.ID, "boss", &signing.Signature{Way: signing.Typed, Name: "The Boss"}); !errors.Is(err, affiliates.ErrStatus) {
			t.Errorf("countersigned twice: %v", err)
		}
		for _, l := range []string{link, e.m.AcceptanceLink(s.ctx, acc.ID)} {
			if _, page := open(h, l); !strings.Contains(page, "The Boss") || strings.Contains(page, "<form") {
				t.Error("no countersignature, or it still asks")
			}
		}
		// another shop can't see it
		if _, err := e.m.Acceptance(affiliates.ForTenant(context.Background(), "cakes"), acc.ID); !errors.Is(err, affiliates.ErrNotFound) {
			t.Errorf("another shop's: %v", err)
		}
		// a new version is asked again; the old one stays readable
		prog := must(e.m.Program(s.ctx))
		prog.Terms, prog.TermsSigning = "New {{name}}", signing.DrawnOnly
		must(e.m.SaveProgram(s.ctx, *prog))
		if _, page := open(h, link); !strings.Contains(page, "New Ann Lee") || !strings.Contains(page, "<form") {
			t.Error("the new version isn't asked")
		}
		if code, _ := sign(h, link, "typed"); code == 303 {
			t.Error("typed, where it has to be drawn")
		}
		if _, page := open(h, e.m.AcceptanceLink(s.ctx, acc.ID)); !strings.Contains(page, "you earn 10%") {
			t.Error("the old version is gone")
		}
		if code, page := open(h, e.m.TemplateLink(s.ctx)); code != 200 || !strings.Contains(page, "{{name}}") {
			t.Errorf("template %d", code)
		}
	})
}

func TestSignTermsOnPaper(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		h := e.withSigning(t)
		sent := 0
		e.ev.Listen(affiliates.EventPaperSent, func(p any) error {
			if x := p.(affiliates.Event); x.Paper != nil && len(x.Notify) == 1 {
				sent++
			}
			return nil
		})
		s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms, p.NotifyEmails = shopTerms, []string{"owner@pudding.test"} })
		must(e.m.RecordSale(s.ctx, sale("b-1", "c-1", e.code(t, s.ctx, s.aff, "ANN10").Code, affiliates.SaleLine{ProductRef: "p-1", Qty: 1, Net: 1000})))
		link := e.m.AgreementLink(s.ctx, s.aff)
		if code, page := sign(h, link, "paper", "scan.pdf"); code != 303 {
			t.Fatalf("sent: %d %s", code, page)
		}
		eq(t, "told staff", sent, 1)
		if _, page := open(h, link); strings.Contains(page, "<form") {
			t.Error("asks again while it is checked")
		}
		// a copy to check doesn't release earnings, but the affiliate has done their part
		e.clock.add(30 * 24 * time.Hour)
		must(e.m.RunDue(s.ctx))
		eq(t, "still waits", first(e.m.Commissions(s.ctx, affiliates.CommissionQuery{})).Status, affiliates.CommissionPending)
		eq(t, "step", must(e.m.Steps(s.ctx, s.aff.ID))[0].Done, true)
		kinds := map[string]int{}
		for _, x := range must(e.m.NeedsAttention(s.ctx)) {
			kinds[x.Kind]++
		}
		eq(t, "to check", kinds["paper"], 1)
		eq(t, "not missing", kinds["terms"], 0)

		paper := first(e.m.Papers(s.ctx, affiliates.PaperQuery{Status: affiliates.PaperWaiting}))
		if _, err := e.m.ReturnPaper(s.ctx, paper.ID, " ", "boss"); !errors.Is(err, affiliates.ErrInvalid) {
			t.Errorf("no reason: %v", err)
		}
		must(e.m.ReturnPaper(s.ctx, paper.ID, "Page 2 is missing", "boss"))
		if _, page := open(h, link); !strings.Contains(page, "Page 2 is missing") || !strings.Contains(page, "<form") {
			t.Error("not asked again with the reason")
		}
		if code, _ := sign(h, link, "paper", "scan2.pdf"); code != 303 {
			t.Fatal("second copy")
		}
		p := must(e.m.LastPaper(s.ctx, s.aff.ID))
		// the shop changes the text meanwhile: the copy still counts for its version
		prog := must(e.m.Program(s.ctx))
		prog.Terms += " More."
		must(e.m.SaveProgram(s.ctx, *prog))
		acc := must(e.m.ConfirmPaper(s.ctx, p.ID, "boss"))
		if acc.PaperID != p.ID || acc.CheckedBy != "boss" || acc.TermsVersion != 1 || len(acc.Signature.Files) != 1 {
			t.Errorf("acceptance %+v", acc)
		}
		if _, err := e.m.ConfirmPaper(s.ctx, p.ID, "boss"); !errors.Is(err, affiliates.ErrStatus) {
			t.Errorf("confirmed twice: %v", err)
		}
		must(e.m.RunDue(s.ctx))
		eq(t, "earnings go", first(e.m.Commissions(s.ctx, affiliates.CommissionQuery{})).Status, affiliates.CommissionPayable)
		eq(t, "asked for version 2", e.m.NeedsTerms(s.ctx, must(e.m.Affiliate(s.ctx, s.aff.ID))), true)
	})
}

// Terms that name a commission can't be signed while there is none.
func TestTermsWithoutACommission(t *testing.T) {
	e := newEnv(t, affiliates.NewMemoryStore())
	h := e.withSigning(t)
	s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = affiliates.StarterTerms() })
	link := e.m.AgreementLink(s.ctx, s.aff)
	if _, page := open(h, link); !strings.Contains(page, "<form") {
		t.Fatal("can't sign")
	}
	for _, p := range must(e.m.Plans(s.ctx)) {
		p.Default = false
		must(e.m.SavePlan(s.ctx, *p))
	}
	if code, page := open(h, link); code != 200 || strings.Contains(page, "<form") || !strings.Contains(page, "isn&#39;t complete yet") {
		t.Errorf("%d: still asks to sign", code)
	}
}

// Every name in the ready agreement is one the engine fills in.
func TestStarterTerms(t *testing.T) {
	e := newEnv(t, affiliates.NewMemoryStore())
	s := e.shop(t, "pudding", func(p *affiliates.Program) { p.Terms = affiliates.StarterTerms() })
	text, _, err := e.m.TermsFor(s.ctx, s.aff)
	if err != nil || strings.Contains(text, "{{") || strings.Contains(text, "****") || len(text) < 3000 {
		t.Errorf("%v: %s", err, text)
	}
	for _, want := range []string{"**pudding**", "You earn 10% on everything.", "payable 7 days after", "There is no smallest amount", "the first affiliate whose link"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q", want)
		}
	}
	if _, err := affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: e.led, Signing: &affiliates.SigningOptions{}}); !errors.Is(err, affiliates.ErrInvalid) {
		t.Errorf("signing without a key: %v", err)
	}
}
