package affiliates

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	gcontext "github.com/hmmdlthf/golaravel/pkg/context"
	"github.com/hmmdlthf/golaravel/pkg/router"
)

// ReferralLink is the link for a code on the app's own address (BaseURL).
// With Options.SiteURL use CodeLink, which is on the tenant's site.
func (m *Manager) ReferralLink(code string) string { return m.referralLink("", code) }

// CodeLink is the link an affiliate shares for a code, on its tenant's site.
func (m *Manager) CodeLink(c *Code) string { return m.referralLink(c.TenantID, c.Code) }

func (m *Manager) referralLink(tenantID, code string) string {
	return m.site(tenantID) + m.refPath + strings.ToUpper(strings.TrimSpace(code))
}

// Site is the public URL a tenant's pages are on, without a slash at the end.
func (m *Manager) Site(tenantID string) string { return m.site(tenantID) }

// site is the public URL a tenant's routes are served on, without a slash
// at the end.
func (m *Manager) site(tenantID string) string {
	if m.siteURL != nil && tenantID != "" {
		if u := strings.TrimRight(m.siteURL(tenantID), "/"); u != "" {
			return u
		}
	}
	return m.baseURL
}

// SignInURL is where a tenant's affiliates sign in ("" without
// Options.PortalURL).
func (m *Manager) SignInURL(tenantID string) string {
	if strings.HasPrefix(m.portalURL, "/") {
		return m.site(tenantID) + m.portalURL
	}
	return m.portalURL
}

// JoinURL is a tenant's application page. It answers 404 while the program
// is by invitation only.
func (m *Manager) JoinURL(tenantID string) string { return m.site(tenantID) + m.joinPath }

// AccessToken is a signed token for an active affiliate's portal sessions
// (a panel's TokenValidator reads it back with AffiliateByToken). It lasts
// Options.TokenHours.
func (m *Manager) AccessToken(a *Affiliate) string {
	p := strings.Join([]string{"t", a.ID, a.TenantID, strconv.FormatInt(m.now().Add(m.tokenTTL).Unix(), 10)}, "|")
	return base64Token(p, m.sign(p))
}

// AffiliateByToken returns the active affiliate an AccessToken is for, in
// the scope of the context (a token of another tenant is ErrNotFound).
func (m *Manager) AffiliateByToken(ctx context.Context, token string) (*Affiliate, error) {
	f, err := m.openToken(token, "t")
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
	exp, _ := strconv.ParseInt(f[3], 10, 64)
	if !m.now().Before(time.Unix(exp, 0)) {
		return nil, ErrExpired
	}
	a, err := m.Affiliate(at(ctx, f[2]), f[1])
	if err != nil {
		return nil, err
	}
	if a.Status != Active {
		return nil, fmt.Errorf("%w: the affiliate is %s", ErrStatus, a.Status)
	}
	return a, nil
}

// Routes mounts the public endpoints:
//
//	GET  /r/:code    a referral link: counts the click, sets the cookie, redirects to the landing page
//	GET  /join       the join page: ?invite=TOKEN accepts an invitation, otherwise the sign-up form (open programs)
//	POST /join       submits it
//	GET  /join/sign  the page where the terms are read, printed and signed (Options.Signing)
//	POST /join/sign  signs them
//
// The request must be in a tenant's scope (Options.Scope).
func (m *Manager) Routes(r router.RouteRegistrar) {
	r.GET(m.refPath+":code", m.handleReferral)
	r.GET(m.joinPath, m.handleJoinForm)
	r.POST(m.joinPath, m.handleJoin)
	if m.signSite != nil {
		r.GET(m.SigningPath(), m.handleSign)
		r.POST(m.SigningPath(), m.handleSign)
	}
}

func (m *Manager) routeCtx(c *gcontext.Context) context.Context {
	if m.scopeFn != nil {
		return m.scopeFn(c.Context(), c.Request)
	}
	return c.Context()
}

func (m *Manager) handleReferral(c *gcontext.Context) error {
	ctx := m.routeCtx(c)
	site := m.baseURL
	if s, err := resolve(ctx); err == nil {
		site = m.site(s.tenant)
	}
	to := pick(m.landing, site, "/")
	if t := c.Request.URL.Query().Get("to"); strings.HasPrefix(t, "/") && !strings.HasPrefix(t, "//") {
		if u, err := url.Parse(t); err == nil && u.Host == "" {
			to = site + u.RequestURI()
		}
	}
	if ck, err := m.Click(ctx, c.Param("code")); err == nil {
		days := 30
		if p, err := m.Program(ctx); err == nil && p.WindowDays > 0 {
			days = p.WindowDays
		}
		http.SetCookie(&c.Response, &http.Cookie{Name: m.cookie, Value: ck, Path: "/", MaxAge: days * 24 * 3600, HttpOnly: true,
			SameSite: http.SameSiteLaxMode, Secure: c.Request.TLS != nil || c.Request.Header.Get("X-Forwarded-Proto") == "https"})
	}
	return c.Redirect(http.StatusFound, to)
}

// ReferralCookie reads the referral cookie of a request ("" when none), for
// AttributeFromCookie.
func (m *Manager) ReferralCookie(r *http.Request) string {
	if ck, err := r.Cookie(m.cookie); err == nil {
		return ck.Value
	}
	return ""
}

var joinTmpl = template.Must(template.New("join").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Invite}}Join the program{{else}}Become an affiliate{{end}}</title>
<style>
:root{color-scheme:light dark;--bg:#f8fafc;--fg:#0f172a;--muted:#64748b;--card:#fff;--line:#e2e8f0;--accent:#4f46e5;--err:#b91c1c}
@media (prefers-color-scheme:dark){:root{--bg:#0b1120;--fg:#e2e8f0;--muted:#94a3b8;--card:#111827;--line:#1f2937;--accent:#818cf8;--err:#f87171}}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,sans-serif}
main{max-width:520px;margin:40px auto;padding:0 16px}
.card{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:24px}
h1{font-size:22px;margin:0 0 4px}p{color:var(--muted);margin:0 0 20px}
label{display:block;font-weight:600;margin:14px 0 4px}
input{width:100%;box-sizing:border-box;padding:9px 11px;border:1px solid var(--line);border-radius:8px;background:transparent;color:inherit;font:inherit}
button,a.btn{display:inline-block;margin-top:20px;background:var(--accent);color:#fff;border:0;border-radius:8px;padding:10px 18px;font:inherit;font-weight:600;cursor:pointer;text-decoration:none}
.err{color:var(--err);margin-bottom:12px}
p.offer{color:var(--fg);font-weight:600}
blockquote{margin:0 0 20px;padding:8px 14px;border-left:3px solid var(--accent);white-space:pre-line}
</style></head><body><main><div class="card">
{{if .Done}}<h1>{{if .Invite}}You're in{{else}}Thanks, we have your application{{end}}</h1>
<p>{{if .Invite}}Your affiliate account is ready.{{else}}We'll review it and email you at {{.Email}}.{{end}}</p>
{{if and .Invite .PortalURL}}<a class="btn" href="{{.PortalURL}}">Sign in</a>{{end}}
{{else}}<h1>{{if .Invite}}Join the program{{else}}Become an affiliate{{end}}</h1>
{{if .Offer}}<p class="offer">You'd earn {{.Offer}}.</p>{{end}}
{{if .Note}}<blockquote>{{.Note}}</blockquote>{{end}}
<p>{{if .Invite}}Choose a password for {{.Email}}.{{if .Expires}} This invitation expires on {{.Expires}}.{{end}}{{else}}Tell us about yourself. We review every application.{{end}}</p>
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
<form method="post">
<input type="hidden" name="invite" value="{{.Invite}}">
<label for="name">Name *</label><input id="name" name="name" required value="{{.Name}}">
{{if not .Invite}}<label for="email">Email *</label><input id="email" name="email" type="email" required value="{{.Email}}">
<label for="phone">Phone</label><input id="phone" name="phone" value="{{.Phone}}">{{end}}
<label for="password">Password *</label><input id="password" name="password" type="password" minlength="8" required autocomplete="new-password">
<button type="submit">{{if .Invite}}Create my account{{else}}Apply{{end}}</button>
</form>{{end}}
</div></main></body></html>`))

type joinPage struct {
	Invite, Name, Email, Phone, Error, PortalURL string
	Offer, Note, Expires                         string
	Done                                         bool
}

func (m *Manager) renderJoin(c *gcontext.Context, status int, p *joinPage) error {
	var b strings.Builder
	if err := joinTmpl.Execute(&b, p); err != nil {
		return err
	}
	c.Response.Header().Set("Cache-Control", "no-store")
	return c.HTML(status, b.String())
}

func (m *Manager) joinState(c *gcontext.Context) (context.Context, *joinPage, error) {
	ctx := m.routeCtx(c)
	token := c.Request.URL.Query().Get("invite")
	if token == "" {
		token = c.Request.FormValue("invite")
	}
	page := &joinPage{Invite: token, PortalURL: m.portalURL}
	if token != "" {
		i, err := m.InviteByToken(ctx, token)
		if err != nil {
			return ctx, nil, err
		}
		page.Email, page.Name, page.Note = i.Email, i.Name, i.Note
		page.Offer, page.Expires = m.OfferText(at(ctx, i.TenantID), i.PlanID), i.ExpiresAt.Format("2 Jan 2006")
		return ctx, page, nil
	}
	prog, err := m.Program(ctx)
	if err != nil {
		return ctx, nil, err
	}
	if prog.JoinMode == JoinInvite {
		return ctx, nil, ErrDisabled
	}
	return ctx, page, nil
}

func (m *Manager) handleJoinForm(c *gcontext.Context) error {
	_, page, err := m.joinState(c)
	if err != nil {
		return c.String(http.StatusNotFound, "This page is not available.")
	}
	return m.renderJoin(c, http.StatusOK, page)
}

func (m *Manager) handleJoin(c *gcontext.Context) error {
	ctx, page, err := m.joinState(c)
	if err != nil {
		return c.String(http.StatusNotFound, "This page is not available.")
	}
	_ = c.Request.ParseForm()
	f := c.Request.PostForm
	page.Name = strings.TrimSpace(f.Get("name"))
	if page.Invite != "" {
		_, err = m.AcceptInvite(ctx, page.Invite, AcceptRequest{Name: page.Name, Password: f.Get("password")})
	} else {
		page.Email, page.Phone = strings.TrimSpace(f.Get("email")), strings.TrimSpace(f.Get("phone"))
		_, err = m.Apply(ctx, ApplyRequest{Name: page.Name, Email: page.Email, Password: f.Get("password"), Profile: Profile{Phone: page.Phone}})
	}
	if err != nil {
		page.Error = cleanErr(err)
		code := http.StatusUnprocessableEntity
		if errors.Is(err, ErrDuplicate) {
			code = http.StatusConflict
		}
		return m.renderJoin(c, code, page)
	}
	page.Done = true
	return m.renderJoin(c, http.StatusCreated, page)
}

func cleanErr(err error) string {
	msg := err.Error()
	for _, p := range []string{"affiliates: invalid: ", "affiliates: already exists: ", "affiliates: expired: ", "affiliates: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	return msg
}

func base64Token(payload, sig string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
}
