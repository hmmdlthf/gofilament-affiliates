package affiliates_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/golaravel/pkg/golaravel"
	"github.com/golaravel/golaravel/pkg/hash"
)

func (e *env) serve(t *testing.T, method, path, tenantID string, form url.Values, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	app := golaravel.New()
	e.m.Routes(app.Router)
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	req.Header.Set("X-Tenant", tenantID)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "aff_ref", Value: cookie})
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec
}

func TestReferralLinkSetsTheCookie(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		c := e.code(t, s.ctx, s.aff, "ann10")
		eq(t, "link", e.m.ReferralLink("ann10"), "https://shop.test/r/ANN10")

		rec := e.serve(t, "GET", "/r/ann10", "pudding", nil, "")
		eq(t, "status", rec.Code, 302)
		eq(t, "landing", rec.Header().Get("Location"), "https://shop.test")
		var ck *http.Cookie
		for _, x := range rec.Result().Cookies() {
			if x.Name == "aff_ref" {
				ck = x
			}
		}
		if ck == nil || !ck.HttpOnly || ck.MaxAge != 30*24*3600 {
			t.Fatalf("cookie %+v", ck)
		}
		got, _ := e.m.CodeByValue(s.ctx, "ANN10")
		eq(t, "click counted", got.Clicks, 1)
		eq(t, "code", got.ID, c.ID)

		// the app reads the cookie back at signup
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(ck)
		l, err := e.m.AttributeFromCookie(s.ctx, "cust-1", e.m.ReferralCookie(req))
		ok(t, err)
		eq(t, "attributed", l.AffiliateID, s.aff.ID)
		eq(t, "no cookie", e.m.ReferralCookie(httptest.NewRequest("GET", "/", nil)), "")

		// a relative ?to= stays on the app; others are ignored; unknown codes still redirect without a cookie
		eq(t, "to", e.serve(t, "GET", "/r/ann10?to=/menu", "pudding", nil, "").Header().Get("Location"), "https://shop.test/menu")
		eq(t, "evil", e.serve(t, "GET", "/r/ann10?to=//evil.test", "pudding", nil, "").Header().Get("Location"), "https://shop.test")
		rec = e.serve(t, "GET", "/r/NOSUCH", "pudding", nil, "")
		eq(t, "unknown", rec.Code, 302)
		eq(t, "no cookie for an unknown code", len(rec.Result().Cookies()), 0)
		// another tenant's host doesn't know the code
		rec = e.serve(t, "GET", "/r/ann10", "cakes", nil, "")
		eq(t, "other tenant", len(rec.Result().Cookies()), 0)
	})
}

func TestJoinPage(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		ctx := tenant("pudding")
		must(e.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinInvite}))
		eq(t, "invite only: closed", e.serve(t, "GET", "/join", "pudding", nil, "").Code, 404)
		eq(t, "post closed", e.serve(t, "POST", "/join", "pudding", url.Values{"name": {"Z"}, "email": {"z@x.test"}, "password": {"password1"}}, "").Code, 404)

		// an invitation
		_, tok, _ := e.m.Invite(ctx, affiliates.InviteRequest{Email: "cy@x.test", Name: "Cy Dee"})
		rec := e.serve(t, "GET", "/join?invite="+tok, "pudding", nil, "")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "cy@x.test") || !strings.Contains(rec.Body.String(), "Cy Dee") {
			t.Fatalf("invite page: %d %s", rec.Code, rec.Body.String())
		}
		eq(t, "bad token", e.serve(t, "GET", "/join?invite=bad", "pudding", nil, "").Code, 404)
		eq(t, "other tenant", e.serve(t, "GET", "/join?invite="+tok, "cakes", nil, "").Code, 404)
		rec = e.serve(t, "POST", "/join", "pudding", url.Values{"invite": {tok}, "name": {"Cy Dee"}, "password": {"short"}}, "")
		eq(t, "weak password", rec.Code, 422)
		rec = e.serve(t, "POST", "/join", "pudding", url.Values{"invite": {tok}, "name": {"Cy Dee"}, "password": {"a long password"}}, "")
		if rec.Code != 201 || !strings.Contains(rec.Body.String(), "https://shop.test/affiliate") {
			t.Fatalf("accept: %d %s", rec.Code, rec.Body.String())
		}
		_, err := e.m.CheckCredentials(ctx, "cy@x.test", "a long password")
		ok(t, err)
		eq(t, "used", e.serve(t, "POST", "/join", "pudding", url.Values{"invite": {tok}, "name": {"Cy"}, "password": {"a long password"}}, "").Code, 404)

		// open sign-up
		must(e.m.SaveProgram(ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinOpen}))
		eq(t, "open form", e.serve(t, "GET", "/join", "pudding", nil, "").Code, 200)
		form := url.Values{"name": {"Di Ray"}, "email": {"di@x.test"}, "phone": {"077"}, "password": {"another pass"}}
		rec = e.serve(t, "POST", "/join", "pudding", form, "")
		if rec.Code != 201 || !strings.Contains(rec.Body.String(), "di@x.test") {
			t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
		}
		a, _ := e.m.AffiliateByEmail(ctx, "di@x.test")
		eq(t, "pending", a.Status, affiliates.Pending)
		eq(t, "phone", a.Profile.Phone, "077")
		eq(t, "twice", e.serve(t, "POST", "/join", "pudding", form, "").Code, 409)
	})
}

func TestAccessTokensAndPasswordHashes(t *testing.T) {
	each(t, func(t *testing.T, e *env) {
		s := e.shop(t, "pudding", nil)
		tok := e.m.AccessToken(s.aff)
		a, err := e.m.AffiliateByToken(s.ctx, tok)
		ok(t, err)
		eq(t, "who", a.ID, s.aff.ID)
		_, err = e.m.AffiliateByToken(s.ctx, tok+"x")
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.AffiliateByToken(tenant("cakes"), tok)
		is(t, err, affiliates.ErrNotFound)
		_, err = e.m.AffiliateByToken(context.Background(), tok)
		if err == nil {
			t.Fatal("a token worked without a scope")
		}
		// suspended: the token stops working
		must(e.m.Suspend(s.ctx, s.aff.ID, "o", ""))
		_, err = e.m.AffiliateByToken(s.ctx, tok)
		is(t, err, affiliates.ErrStatus)
		must(e.m.Reactivate(s.ctx, s.aff.ID, "o"))
		e.clock.add(13 * time.Hour)
		_, err = e.m.AffiliateByToken(s.ctx, tok)
		is(t, err, affiliates.ErrExpired)

		// a password hash from a panel
		h, _ := e.m.PasswordHash(s.ctx, s.aff.ID)
		if !hash.Check("correct horse", h) {
			t.Fatal("stored hash does not match")
		}
		nh, _ := hash.Make("from the panel")
		ok(t, e.m.SetPasswordHash(s.ctx, s.aff.ID, nh))
		_, err = e.m.CheckCredentials(s.ctx, "ann@pudding.test", "from the panel")
		ok(t, err)
		is(t, e.m.SetPasswordHash(s.ctx, s.aff.ID, ""), affiliates.ErrInvalid)

		// applying with a hash
		must(e.m.SaveProgram(s.ctx, affiliates.Program{Currency: "USD", JoinMode: affiliates.JoinOpen}))
		ap, err := e.m.Apply(s.ctx, affiliates.ApplyRequest{Name: "Eve", Email: "eve@x.test", PasswordHash: nh})
		ok(t, err)
		must(e.m.Approve(s.ctx, ap.ID, "o"))
		_, err = e.m.CheckCredentials(s.ctx, "eve@x.test", "from the panel")
		ok(t, err)
	})
}
