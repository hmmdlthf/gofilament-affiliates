package panels_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/panels"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
)

type portal struct {
	h     http.Handler
	m     *affiliates.Manager
	clock *time.Time
	reset []string
}

func newPortal(t *testing.T, registration bool, mod ...func(*affiliates.Options, *panels.PortalOptions)) *portal {
	t.Helper()
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	a := &portal{clock: &now}
	var err error
	eo := affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{Tenancy: true, Now: func() time.Time { return *a.clock }}),
		LinkKey: []byte("k"), BaseURL: "https://shop.test", Now: func() time.Time { return *a.clock }}
	po := panels.PortalOptions{Registration: registration,
		SendResetLink: func(_ *filament.Context, af *affiliates.Affiliate, link string) error {
			a.reset = append(a.reset, af.Email+" "+link)
			return nil
		}}
	for _, fn := range mod {
		fn(&eo, &po)
	}
	a.m, err = affiliates.New(eo)
	if err != nil {
		t.Fatal(err)
	}
	p := filament.NewPanel("affiliate").Path("/affiliate").
		Tenancy(&filament.TenantConfig{CanAccessTenant: func(*filament.Context, string) bool { return true }})
	panels.Portal(p, a.m, po)
	g := golaravel.New()
	if err := p.Register(g); err != nil {
		t.Fatal(err)
	}
	a.h = g
	return a
}

func (a *portal) do(method, path, tenant, token, body string) (int, string) {
	req := httptest.NewRequest(method, "http://example.com/affiliate/api/"+path, strings.NewReader(body))
	req.RemoteAddr = "203.0.113.9:1234"
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("X-Tenant-ID", tenant)
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (a *portal) login(t *testing.T, tenant, email, password string) string {
	t.Helper()
	code, out := a.do("POST", "login", tenant, "", `{"username":"`+email+`","password":"`+password+`","email":"`+email+`"}`)
	var v map[string]any
	_ = json.Unmarshal([]byte(out), &v)
	tok, _ := v["token"].(string)
	if code != 200 || tok == "" {
		t.Fatalf("login %s: %d %s", email, code, out)
	}
	return tok
}

func TestPortal(t *testing.T) {
	a := newPortal(t, true)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := a.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinBoth, HoldDays: 7, MaskCustomerNames: true})
	must(err)
	_, err = a.m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{{Type: affiliates.Percent, Rate: 1000}}})
	must(err)
	_, tok, _ := a.m.Invite(ctx, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann Lee"})
	ann, err := a.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "correct horse"})
	must(err)
	_, tok, _ = a.m.Invite(ctx, affiliates.InviteRequest{Email: "bo@x.test", Name: "Bo Chan"})
	bo, err := a.m.AcceptInvite(ctx, tok, affiliates.AcceptRequest{Password: "bos password"})
	must(err)
	// a second tenant with an affiliate of the same email
	cakes := affiliates.ForTenant(context.Background(), "cakes")
	_, err = a.m.SaveProgram(cakes, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinInvite})
	must(err)
	_, tok, _ = a.m.Invite(cakes, affiliates.InviteRequest{Email: "ann@x.test", Name: "Ann Cakes"})
	_, err = a.m.AcceptInvite(cakes, tok, affiliates.AcceptRequest{Password: "cakes password"})
	must(err)

	// sign-in is by the module's credentials, per tenant
	if code, _ := a.do("POST", "login", "pudding", "", `{"username":"ann@x.test","password":"wrong password","email":"ann@x.test"}`); code == 200 {
		t.Fatal("signed in with a wrong password")
	}
	if code, _ := a.do("POST", "login", "pudding", "", `{"username":"ann@x.test","password":"cakes password","email":"ann@x.test"}`); code == 200 {
		t.Fatal("signed in to one tenant with another tenant's password")
	}
	token := a.login(t, "pudding", "ann@x.test", "correct horse")
	boToken := a.login(t, "pudding", "bo@x.test", "bos password")
	// a token works only on its own tenant's host
	if code, _ := a.do("GET", "resources/my-codes", "cakes", token, ""); code == 200 {
		t.Fatal("a pudding token worked on cakes")
	}
	if code, _ := a.do("GET", "resources/my-codes", "pudding", "", ""); code == 200 {
		t.Fatal("no token worked")
	}

	// codes: create, list, turn off
	if code, out := a.do("POST", "resources/my-codes", "pudding", token, `{"code":"ann10","label":"Stall"}`); code >= 300 {
		t.Fatalf("create code: %d %s", code, out)
	}
	if code, out := a.do("POST", "resources/my-codes", "pudding", boToken, `{"code":"ANN10"}`); code != 422 || !strings.Contains(out, "code") {
		t.Fatalf("duplicate code: %d %s", code, out)
	}
	_, out := a.do("GET", "resources/my-codes", "pudding", token, "")
	if !strings.Contains(out, "ANN10") || !strings.Contains(out, "https://shop.test/r/ANN10") || !strings.Contains(out, "Stall") {
		t.Fatalf("codes: %s", out)
	}
	_, out = a.do("GET", "resources/my-codes", "pudding", boToken, "")
	if strings.Contains(out, "ANN10") {
		t.Fatalf("bo sees ann's code: %s", out)
	}
	codes, _, _ := a.m.Codes(ctx, ann.ID, 1, 10)
	if code, out := a.do("POST", "resources/my-codes/"+codes[0].ID+"/actions/off", "pudding", boToken, `{}`); code < 400 {
		t.Fatalf("bo turned off ann's code: %d %s", code, out)
	}
	if c, _ := a.m.CodeByValue(ctx, "ANN10"); !c.Active {
		t.Fatal("ann's code was turned off")
	}

	// sales: ann's customer shows masked, with the commission
	_, err = a.m.RecordSale(ctx, affiliates.Sale{Ref: "bill-1", CustomerRef: "c1", CustomerName: "Jane Doe", Code: "ANN10", Currency: "USD",
		Lines: []affiliates.SaleLine{{Ref: "1", Qty: 1, Net: 20000}}})
	must(err)
	_, out = a.do("GET", "resources/my-customers", "pudding", token, "")
	if !strings.Contains(out, "Jane D.") || strings.Contains(out, "Jane Doe") || !strings.Contains(out, "USD 20.00") {
		t.Fatalf("customers: %s", out)
	}
	_, out = a.do("GET", "resources/my-commissions", "pudding", token, "")
	if !strings.Contains(out, "bill-1") || !strings.Contains(out, "Pending") || !strings.Contains(out, "Jane D.") {
		t.Fatalf("commissions: %s", out)
	}
	for _, res := range []string{"my-commissions", "my-customers", "my-payouts", "my-statement"} {
		if _, out := a.do("GET", "resources/"+res, "pudding", boToken, ""); strings.Contains(out, "bill-1") || strings.Contains(out, "Jane") {
			t.Fatalf("bo sees ann's %s: %s", res, out)
		}
	}
	com, _ := a.m.CommissionOfSale(ctx, "bill-1")
	if code, _ := a.do("GET", "resources/my-commissions/"+com.ID, "pudding", boToken, ""); code == 200 {
		t.Fatal("bo opened ann's commission")
	}
	*a.clock = a.clock.AddDate(0, 0, 8)
	_, _ = a.m.RunDue(ctx)
	if code, _ := a.do("GET", "resources/my-codes", "pudding", token, ""); code == 200 {
		t.Fatal("an expired token worked")
	}
	token = a.login(t, "pudding", "ann@x.test", "correct horse")
	boToken = a.login(t, "pudding", "bo@x.test", "bos password")
	if _, err := a.m.RecordPayout(ctx, affiliates.PayoutRequest{AffiliateID: ann.ID, Amount: 1500, Currency: "USD", Method: "cash", Reference: "till 3"}); err != nil {
		t.Fatal(err)
	}
	_, out = a.do("GET", "resources/my-payouts", "pudding", token, "")
	if !strings.Contains(out, "USD 15.00") || !strings.Contains(out, "till 3") {
		t.Fatalf("payouts: %s", out)
	}
	_, out = a.do("GET", "resources/my-statement", "pudding", token, "")
	if !strings.Contains(out, "Payout") || !strings.Contains(out, "USD 5.00") {
		t.Fatalf("statement: %s", out)
	}

	// profile: edit your own details; others' ids are not found
	if code, out := a.do("PUT", "resources/my-profile/"+ann.ID, "pudding", token, `{"name":"Ann L.","phone":"077","payout_method":"bank_transfer","payout_account":"HSBC 123"}`); code >= 300 {
		t.Fatalf("update profile: %d %s", code, out)
	}
	got, _ := a.m.Affiliate(ctx, ann.ID)
	if got.Name != "Ann L." || got.Profile.Phone != "077" || got.Payout.Method != "bank_transfer" || got.Payout.Details["account"] != "HSBC 123" {
		t.Fatalf("profile %+v", got)
	}
	if code, _ := a.do("PUT", "resources/my-profile/"+ann.ID, "pudding", boToken, `{"name":"Hacked"}`); code < 400 {
		t.Fatal("bo edited ann's profile")
	}
	if got, _ := a.m.Affiliate(ctx, ann.ID); got.Name != "Ann L." {
		t.Fatalf("name %q", got.Name)
	}
	_ = bo

	// a suspended affiliate is locked out at once
	if _, err := a.m.Suspend(ctx, ann.ID, "owner", "x"); err != nil {
		t.Fatal(err)
	}
	if code, _ := a.do("GET", "resources/my-codes", "pudding", token, ""); code == 200 {
		t.Fatal("a suspended affiliate still has access")
	}
	if code, _ := a.do("POST", "login", "pudding", "", `{"username":"ann@x.test","password":"correct horse","email":"ann@x.test"}`); code == 200 {
		t.Fatal("a suspended affiliate signed in")
	}
}

func TestPortalSignUpAndPasswordReset(t *testing.T) {
	a := newPortal(t, true)
	ctx := affiliates.ForTenant(context.Background(), "pudding")
	if _, err := a.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinOpen}); err != nil {
		t.Fatal(err)
	}
	// sign-up makes an application; the person cannot sign in until approved
	code, out := a.do("POST", "register", "pudding", "", `{"name":"Dee Ray","email":"dee@x.test","password":"a long password","password_confirmation":"a long password"}`)
	if code != 201 {
		t.Fatalf("register: %d %s", code, out)
	}
	dee, err := a.m.AffiliateByEmail(ctx, "dee@x.test")
	if err != nil || dee.Status != affiliates.Pending {
		t.Fatalf("applicant %+v %v", dee, err)
	}
	if code, _ := a.do("POST", "login", "pudding", "", `{"username":"dee@x.test","password":"a long password","email":"dee@x.test"}`); code == 200 {
		t.Fatal("an applicant signed in")
	}
	if code, _ := a.do("POST", "register", "pudding", "", `{"name":"Dee","email":"dee@x.test","password":"a long password","password_confirmation":"a long password"}`); code < 400 {
		t.Fatal("registered the same email twice")
	}
	if _, err := a.m.Approve(ctx, dee.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	a.login(t, "pudding", "dee@x.test", "a long password")

	// forgot password mails a link the app sends
	if code, out := a.do("POST", "forgot-password", "pudding", "", `{"email":"dee@x.test"}`); code != 200 {
		t.Fatalf("forgot: %d %s", code, out)
	}
	if len(a.reset) != 1 || !strings.HasPrefix(a.reset[0], "dee@x.test ") {
		t.Fatalf("reset mails %v", a.reset)
	}
	// unknown addresses get the same answer and no mail
	if code, _ := a.do("POST", "forgot-password", "pudding", "", `{"email":"nobody@x.test"}`); code != 200 || len(a.reset) != 1 {
		t.Fatalf("unknown address: %d %v", code, a.reset)
	}
}
