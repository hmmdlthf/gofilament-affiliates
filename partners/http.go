package partners

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	gcontext "github.com/hmmdlthf/golaravel/pkg/context"
	"github.com/hmmdlthf/golaravel/pkg/router"
)

// Routes mounts the public endpoints:
//
//	GET  /r/:code                    referral link: sets the cookie, redirects to LandingURL
//	GET  /partners/apply/:kind       the application form (?invite=TOKEN for invitations)
//	POST /partners/apply/:kind       submits it (form or JSON)
//	GET  /partners/pay               a reseller's customer pays its invoice (CustomerPayLink)
//	GET  /partners/card              a partner saves a card for its statements (CardLink)
func (m *Manager) Routes(r router.RouteRegistrar) {
	if m.trade == nil { // referrals and payments are of the billed programs
		r.GET("/r/:code", m.handleReferral)
		r.GET(m.prefix+"/pay", m.handleCustomerPay)
		r.GET(m.prefix+"/card", m.handleCard)
	}
	if m.signSite != nil {
		r.GET(m.prefix+"/sign", m.handleSign)
		r.POST(m.prefix+"/sign", m.handleSign)
	}
	r.GET(m.prefix+"/apply/:kind", m.handleApplyForm)
	r.POST(m.prefix+"/apply/:kind", m.handleApply)
}

func (m *Manager) handleReferral(c *gcontext.Context) error {
	m.track(c.Context(), &c.Response, c.Request, c.Param("code"))
	to := m.landing
	// a relative ?to=/pricing keeps visitors on the app
	if t := c.Request.URL.Query().Get("to"); strings.HasPrefix(t, "/") && !strings.HasPrefix(t, "//") {
		if u, err := url.Parse(t); err == nil && u.Host == "" {
			to = strings.TrimRight(m.baseURL, "/") + u.RequestURI()
		}
	}
	return c.Redirect(http.StatusFound, to)
}

var applyTmpl = template.Must(template.New("apply").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Become a{{if .An}}n{{end}} {{.Kind}}</title>
<style>
:root{color-scheme:light dark;--bg:#f8fafc;--fg:#0f172a;--muted:#64748b;--card:#fff;--line:#e2e8f0;--accent:#4f46e5;--err:#b91c1c}
@media (prefers-color-scheme:dark){:root{--bg:#0b1120;--fg:#e2e8f0;--muted:#94a3b8;--card:#111827;--line:#1f2937;--accent:#818cf8;--err:#f87171}}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,sans-serif}
main{max-width:560px;margin:40px auto;padding:0 16px}
.card{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:24px}
h1{font-size:22px;margin:0 0 4px}p{color:var(--muted);margin:0 0 20px}
label{display:block;font-weight:600;margin:14px 0 4px}
input,textarea,select{width:100%;box-sizing:border-box;padding:9px 11px;border:1px solid var(--line);border-radius:8px;background:transparent;color:inherit;font:inherit}
button{margin-top:20px;background:var(--accent);color:#fff;border:0;border-radius:8px;padding:10px 18px;font:inherit;font-weight:600;cursor:pointer}
.err{color:var(--err);margin-bottom:12px}.ok{font-size:17px}
.offer{border:1px solid var(--line);border-radius:8px;padding:12px 14px;margin-bottom:16px}.offer p{margin:4px 0 0;color:inherit}
.next{color:var(--muted);padding-left:20px;margin:0 0 8px}
.go{color:var(--accent);font-weight:600}
</style></head><body><main><div class="card">
{{if .Approved}}<h1>Welcome</h1><p class="ok">Your account is ready.</p>{{if .SignInURL}}<p><a class="go" href="{{.SignInURL}}">Sign in</a></p>{{end}}
{{else if .Done}}<h1>Thanks, we have your application</h1><p class="ok">We'll review it and email you at {{.Email}}.</p>
{{else}}<h1>Become a{{if .An}}n{{end}} {{.Kind}}</h1><p>Tell us about {{if .CompanyOptional}}yourself{{else}}your company{{end}}.{{if not .Ready}} We review every application.{{end}}</p>
{{if .OfferText}}<div class="offer"><strong>Your offer</strong><p>{{.OfferText}}</p>{{if .Note}}<p><em>{{.Note}}</em>{{if .InvitedBy}} — {{.InvitedBy}}{{end}}</p>{{end}}</div>{{end}}
{{if not .Ready}}<ol class="next"><li>Apply with this form.</li><li>We review your application and email you.</li><li>{{if .Password}}You sign in with your email and password.{{else}}You set up your account and partner panel.{{end}}</li></ol>{{end}}
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
<form method="post">
<input type="hidden" name="invite" value="{{.Invite}}">
{{if .CompanyOptional}}<label for="contact">Your name *</label><input id="contact" name="contact" required value="{{.V.contact}}">
<label for="name">Company, if you have one</label><input id="name" name="name" value="{{.V.name}}">
{{else}}<label for="name">Company *</label><input id="name" name="name" required value="{{.V.name}}">
<label for="contact">Your name</label><input id="contact" name="contact" value="{{.V.contact}}">{{end}}
{{if .CustomOffered}}<label for="custom">How do you want to sell?</label><select id="custom" name="custom">
<option value="0">At your normal prices, for a fixed commission</option>
<option value="1"{{if eq .V.custom "1"}} selected{{end}}>At my own prices, earning up to {{.CustomMax}} of them</option></select>{{end}}
<label for="email">Email *</label><input id="email" name="email" type="email" required value="{{.V.email}}"{{if .EmailFixed}} readonly{{end}}>
{{if .Password}}<label for="password">Password to sign in with *</label><input id="password" name="password" type="password" minlength="8" autocomplete="new-password" required>{{end}}
<label for="phone">Phone</label><input id="phone" name="phone" value="{{.V.phone}}">
<label for="country">Country</label><input id="country" name="country" maxlength="2" placeholder="US" value="{{.V.country}}">
<label for="website">Website</label><input id="website" name="website" type="url" value="{{.V.website}}">
<label for="tax_id">Tax ID</label><input id="tax_id" name="tax_id" value="{{.V.tax_id}}">
{{range .Fields}}<label for="f_{{.Name}}">{{.Label}}{{if .Required}} *{{end}}</label>
{{if eq .Type "textarea"}}<textarea id="f_{{.Name}}" name="f_{{.Name}}" rows="3"{{if .Required}} required{{end}}>{{index $.V (print "f_" .Name)}}</textarea>
{{else if eq .Type "select"}}<select id="f_{{.Name}}" name="f_{{.Name}}"{{if .Required}} required{{end}}><option value=""></option>{{$cur := index $.V (print "f_" .Name)}}{{range .Options}}<option{{if eq . $cur}} selected{{end}}>{{.}}</option>{{end}}</select>
{{else}}<input id="f_{{.Name}}" name="f_{{.Name}}" type="{{if .Type}}{{.Type}}{{else}}text{{end}}"{{if .Required}} required{{end}} value="{{index $.V (print "f_" .Name)}}">{{end}}
{{end}}
<button type="submit">{{if .Ready}}Create my account{{else}}Apply{{end}}</button>
</form>{{end}}
</div></main></body></html>`))

// ApplyPage is the application form's content, for Options.RenderApply.
type ApplyPage struct {
	// Kind is the partner kind; KindLabel its lower-case name ("agent"),
	// and An whether it takes "an".
	Kind      Kind
	KindLabel string
	An        bool
	// CompanyOptional: people without a company can apply, with their own
	// name (agents).
	CompanyOptional bool
	// Invite is the invitation token; Offer, OfferText, Note and InvitedBy
	// describe it (empty without one). EmailFixed: the email is the
	// invitation's.
	Invite     string
	Offer      *Offer
	OfferText  string
	Note       string
	InvitedBy  string
	EmailFixed bool
	// CustomOffered: an agent may ask to set its own prices (the form sends
	// custom=1), earning up to CustomMax ("65%") of them.
	CustomOffered bool
	CustomMax     string
	// Fields are the kind's extra fields; V the values to show ("name",
	// "email", ..., "f_<field>").
	Fields []Field
	V      map[string]string
	Error  string
	// Password: the applicant chooses a password to sign in with (field
	// "password"). Ready: the invitation needs no review, so the account is
	// ready at once; Approved: it is, and SignInURL is where to sign in.
	Password  bool
	Ready     bool
	Approved  bool
	SignInURL string
	// Done: the application was received, for Email.
	Done  bool
	Email string
}

// applyView is what the built-in template reads.
type applyView struct {
	*ApplyPage
	Kind string
}

func (m *Manager) applyPage(c *gcontext.Context, k Kind) (*ApplyPage, error) {
	if !m.Enabled(k) {
		return nil, ErrDisabled
	}
	set, err := m.Settings(c.Context())
	if err != nil {
		return nil, err
	}
	inv := c.Request.URL.Query().Get("invite")
	if inv == "" {
		inv = c.Request.FormValue("invite")
	}
	if set.Paused[k] || (inv == "" && set.JoinMode(k) == JoinInvite) {
		return nil, ErrDisabled
	}
	page := &ApplyPage{Kind: k, KindLabel: strings.ToLower(k.Label()), An: k == Agent, CompanyOptional: k.CompanyOptional(), Invite: inv, Fields: set.Fields[k],
		V: map[string]string{}}
	if n, ok, err := m.CustomAgentPublic(c.Context()); err == nil && ok && k == Agent && inv == "" {
		page.CustomOffered, page.CustomMax = true, pct(n)
		if c.Request.URL.Query().Get("type") == "custom" {
			page.V["custom"] = "1"
		}
	}
	page.Password = m.trade != nil
	if inv != "" {
		i, err := m.InviteByID(c.Context(), inv)
		if (err != nil || i.Kind != k) && set.JoinMode(k) == JoinInvite {
			return nil, ErrDisabled // not an invitation of this program
		}
		if err == nil && i.Kind == k {
			page.V["email"] = i.Email
			if page.CompanyOptional {
				page.V["contact"] = i.Name
			} else {
				page.V["name"] = i.Name
			}
			page.EmailFixed, page.Offer, page.InvitedBy = true, i.Offer, i.By
			page.Ready = m.ready(i)
			page.OfferText = m.OfferText(c.Context(), k, i.Offer)
			if i.Offer != nil {
				page.Note = i.Offer.Note
			}
		}
	}
	return page, nil
}

func (m *Manager) handleApplyForm(c *gcontext.Context) error {
	page, err := m.applyPage(c, Kind(c.Param("kind")))
	if err != nil {
		return c.String(http.StatusNotFound, "Applications are closed.")
	}
	return m.renderApply(c, http.StatusOK, page)
}

func (m *Manager) renderApply(c *gcontext.Context, status int, page *ApplyPage) error {
	c.Response.Header().Set("Cache-Control", "no-store")
	if m.renderApplyFn != nil {
		out, err := m.renderApplyFn(c, page)
		if err != nil {
			return err
		}
		if out != "" {
			return c.HTML(status, out)
		}
	}
	var b strings.Builder
	if err := applyTmpl.Execute(&b, applyView{ApplyPage: page, Kind: page.KindLabel}); err != nil {
		return err
	}
	return c.HTML(status, b.String())
}

func (m *Manager) handleApply(c *gcontext.Context) error {
	k := Kind(c.Param("kind"))
	jsonReq := strings.HasPrefix(c.Request.Header.Get("Content-Type"), "application/json")
	if jsonReq {
		var a Application
		if err := c.BindJSON(&a); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		}
		a.Kind = k
		p, err := m.Apply(c.Context(), a)
		if err != nil {
			return c.JSON(applyStatus(err), map[string]string{"error": cleanErr(err)})
		}
		return c.JSON(http.StatusCreated, map[string]string{"id": p.ID, "status": string(p.Status)})
	}
	page, err := m.applyPage(c, k)
	if err != nil {
		return c.String(http.StatusNotFound, "Applications are closed.")
	}
	_ = c.Request.ParseForm()
	a := Application{Kind: k, Fields: map[string]string{}, Invite: c.Request.PostForm.Get("invite")}
	for key, vals := range c.Request.PostForm {
		v := strings.TrimSpace(strings.Join(vals, ", "))
		if key == "password" {
			a.Password = vals[0]
			continue
		}
		page.V[key] = v
		switch key {
		case "name":
			a.Name = v
		case "contact":
			a.Contact = v
		case "email":
			a.Email = v
		case "phone":
			a.Phone = v
		case "country":
			a.Country = v
		case "website":
			a.Website = v
		case "tax_id":
			a.TaxID = v
		case "custom":
			a.Custom = v == "1"
		}
	}
	for _, f := range page.Fields {
		if v := page.V["f_"+f.Name]; v != "" {
			a.Fields[f.Name] = v
		}
	}
	if page.EmailFixed {
		// Apply uses the invitation's address; show that one
		if inv, err := m.InviteByID(c.Context(), a.Invite); err == nil {
			a.Email, page.V["email"] = inv.Email, inv.Email
		}
	}
	if page.Password && a.Password == "" {
		page.Error = "Choose a password to sign in with."
		return m.renderApply(c, http.StatusUnprocessableEntity, page)
	}
	p, err := m.Apply(c.Context(), a)
	if err != nil {
		page.Error = cleanErr(err)
		return m.renderApply(c, applyStatus(err), page)
	}
	page.Done, page.Email = true, a.Email
	if m.trade != nil && p.MaySignIn() {
		page.Approved, page.SignInURL = true, m.SignInURL(m.ScopeOf(c.Context()))
	}
	return m.renderApply(c, http.StatusCreated, page)
}

func applyStatus(err error) int {
	switch {
	case errors.Is(err, ErrDisabled):
		return http.StatusForbidden
	case errors.Is(err, ErrDuplicate), errors.Is(err, ErrStatus):
		return http.StatusConflict
	}
	return http.StatusUnprocessableEntity
}

// cleanErr strips the package prefixes for people to read.
func cleanErr(err error) string {
	msg := err.Error()
	for _, p := range []string{"partners: invalid: ", "partners: not enabled: ", "partners: not allowed in this status: ",
		"partners: already exists: ", "partners: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	return msg
}
