package partnerpanels_test

import (
	"strings"
	"testing"

	"github.com/hmmdlthf/golaravel/pkg/signing"

	"github.com/golaravel/gofilament-affiliates/partners"
)

func fieldsOf(t *testing.T, a *tradePanels, shop, path string) string {
	t.Helper()
	code, out := a.do(shop, "t", "GET", "/app/api/"+path, nil)
	if code != 200 {
		t.Fatalf("%s: %d %s", path, code, out)
	}
	return out
}

func TestAgreementScreens(t *testing.T) {
	a := newTradePanels(t)
	c := shopCtx("one")
	a.staff("one", "POST", "partner-agreements", map[string]any{"kind": "reseller", "key": "partner", "title": "Terms",
		"body": "# Part 1\n**{{partner.name}}** is fair.", "signing": "choice"})
	list := func() []*partners.Agreement {
		t.Helper()
		l, _, err := a.m.Agreements(c, partners.AgreementQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	first := list()[0]
	if first.Signing != signing.Choice {
		t.Fatalf("rule %q", first.Signing)
	}
	form := map[string]any{"title": "Terms", "body": "Be fairer.", "signing": "paper", "required": true, "deadline": "2020-01-01"}
	if code, out := a.do("one", "t", "PUT", "/app/api/resources/partner-agreements/"+first.ID, form); code != 422 || !strings.Contains(out, "deadline") {
		t.Errorf("a deadline that has passed: %d %s", code, out)
	}
	form["deadline"] = ""
	a.staff("one", "PUT", "partner-agreements/"+first.ID, form)
	l := list()
	if len(l) != 2 || l[0].VersionNo != 2 || l[0].Signing != signing.OnPaper || l[1].Body != first.Body {
		t.Fatalf("changing adds a version: %+v", l)
	}
	if code, _ := a.do("one", "t", "PUT", "/app/api/resources/partner-agreements/"+first.ID, form); code < 400 {
		t.Error("changed an old version")
	}
	has(t, a.staff("one", "GET", "partner-agreements", nil), "https://one.test/resellers/sign?", "Only on paper")
	a.denied["edit"] = true
	if code, _ := a.do("one", "t", "PUT", "/app/api/resources/partner-agreements/"+l[0].ID, form); code < 400 {
		t.Error("changed without the permission")
	}
	delete(a.denied, "edit")

	// the partner signs on paper
	a.staff("one", "POST", "resellers", map[string]any{"email": "ann@r.test", "own_discount": "20"})
	p := a.accept("one", "ann@r.test")
	tok := a.login("one", "ann@r.test", "long enough")
	mine := func() string {
		t.Helper()
		code, out := a.do("one", tok, "GET", "/partner/api/resources/partner-agreements", nil)
		if code != 200 {
			t.Fatalf("%d %s", code, out)
		}
		return out
	}
	has(t, mine(), "To sign", `"actions":["sign"]`, "https://one.test/resellers/sign?")
	if code, _ := a.do("one", tok, "POST", "/partner/api/resources/partner-agreements/"+l[0].ID+"/actions/accept", nil); code < 400 {
		t.Error("accepted with the button")
	}
	send := func() *partners.SignedPaper {
		t.Helper()
		text := a.m.Render(c, l[0], p)
		_, s, err := a.m.SignAgreement(c, p.ID, l[0].ID, "ann", text, &signing.Signature{Way: signing.Paper, Name: "Ann", UserID: "1",
			DocHash: signing.Hash(text), Files: []signing.File{{Path: "agreements/x.pdf", Name: "x.pdf", Type: "application/pdf"}}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := send()
	has(t, mine(), "Being checked")
	row := a.staff("one", "GET", "partner-signed-papers", nil)
	has(t, row, "To check", signing.Code(s.Text))
	hasNot(t, row, "agreements/x.pdf")
	hasNot(t, a.staff("two", "GET", "partner-signed-papers", nil), "To check")
	a.denied["edit"] = true
	if code, _ := a.do("one", "t", "POST", "/app/api/resources/partner-signed-papers/"+s.ID+"/actions/confirm", nil); code < 400 {
		t.Error("confirmed without the permission")
	}
	delete(a.denied, "edit")
	a.staff("one", "POST", "partner-signed-papers/"+s.ID+"/actions/return", map[string]any{"reason": "It is too dark."})
	has(t, mine(), "Sent back", "It is too dark.")
	s = send()
	a.staff("one", "POST", "partner-signed-papers/"+s.ID+"/actions/confirm", nil)
	has(t, mine(), "Accepted", `"actions":["read"]`)

	// and the shop signs
	accs, err := a.m.Acceptances(c, p.ID)
	if err != nil || len(accs) != 1 {
		t.Fatalf("%v %v", accs, err)
	}
	a.staff("one", "POST", "partner-acceptances/"+accs[0].ID+"/actions/countersign", map[string]any{"name": "The Boss", "role": "Director"})
	got := a.staff("one", "GET", "partner-acceptances", nil)
	has(t, got, "The Boss, Director", "Signed on paper")
	hasNot(t, got, `"ip"`+`:"1`, "doc_hash")
}

// The form helps: it fills in another agreement's text, and gives a prompt
// for the person's own AI.
func TestAgreementFormHelps(t *testing.T) {
	a := newTradePanels(t)
	ag, err := a.m.PublishAgreement(shopCtx("one"), partners.Agreement{Kind: partners.Reseller, Title: "Terms", Body: "Be fair.", Signing: signing.OnPaper})
	if err != nil {
		t.Fatal(err)
	}
	run := func(field, action string, state map[string]any) string {
		t.Helper()
		code, out := a.do("one", "t", "POST", "/app/api/resources/partner-agreements/form/field-action?field="+field+"&action="+action, state)
		if code != 200 {
			t.Fatalf("%s: %d %s", action, code, out)
		}
		return out
	}
	has(t, run("from", "fill", map[string]any{"from": ag.ID}), "Be fair.", `"paper"`)
	has(t, run("change", "prompt", map[string]any{"kind": "reseller", "title": "Terms", "body": "Be fair.", "change": "Pay in 7 days"}), "Pay in 7 days", "Be fair.", "partner.name")
	hasNot(t, fieldsOf(t, a, "one", "schema"), `"Change with AI"`) // no AI set
}
