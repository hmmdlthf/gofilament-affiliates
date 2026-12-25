package partners_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/hmmdlthf/golaravel/pkg/golaravel"

	"github.com/golaravel/gofilament-affiliates/partners"
)

// A person without a company becomes an agent with their own name;
// a reseller needs a company.
func TestApplyWithoutACompany(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	_, err := w.m.UpdateSettings(ctx, func(s *partners.Settings) error {
		s.Join = map[partners.Kind]partners.JoinMode{partners.Agent: partners.JoinOpen, partners.Reseller: partners.JoinOpen}
		return nil
	})
	w.ok(err)
	r := golaravel.New()
	w.m.Routes(r.Router)
	send := func(kind partners.Kind, form url.Values) (int, string) {
		var req *http.Request
		if form == nil {
			req = httptest.NewRequest("GET", "/partners/apply/"+string(kind), nil)
		} else {
			req = httptest.NewRequest("POST", "/partners/apply/"+string(kind), strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	if code, body := send(partners.Agent, nil); code != 200 || !strings.Contains(body, "Company, if you have one") {
		t.Fatalf("agent form: %d %s", code, body)
	}
	if code, body := send(partners.Reseller, nil); code != 200 || !strings.Contains(body, "Company *") {
		t.Fatalf("reseller form: %d %s", code, body)
	}

	person := url.Values{"contact": {" Nimal Perera "}, "email": {"nimal@example.com"}, "country": {"lk"}}
	if code, body := send(partners.Agent, person); code != http.StatusCreated {
		t.Fatalf("apply: %d %s", code, body)
	}
	list, _, err := w.m.Partners(ctx, partners.PartnerQuery{Kind: partners.Agent})
	w.ok(err)
	if len(list) != 1 || list[0].Name != "Nimal Perera" || list[0].Contact != "Nimal Perera" {
		t.Fatalf("applicant: %+v", list)
	}

	if code, body := send(partners.Agent, url.Values{"email": {"x@example.com"}}); code != 422 || !strings.Contains(body, "your name is required") {
		t.Fatalf("no name: %d %s", code, body)
	}
	if code, body := send(partners.Reseller, person); code != 422 || !strings.Contains(body, "company name is required") {
		t.Fatalf("reseller without a company: %d %s", code, body)
	}
	if got := partners.DefaultSteps(partners.Agent)[1].Label; got != "Your details" {
		t.Fatalf("agent's profile step: %q", got)
	}
}
