package panels

import (
	"context"
	"fmt"
	"strings"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	panelsigning "github.com/golaravel/gofilament/pkg/signing"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/hmmdlthf/golaravel/pkg/signing"
)

// The slugs of the agreement's screens.
const (
	AgreementSlug        = "affiliate-agreement"
	SignedAgreementsSlug = "affiliate-signed-agreements"
	SignedPapersSlug     = "affiliate-signed-papers"
)

const minuteLayout = "2006-01-02 15:04 MST"

// ---- the business: writing it ----------------------------------------------------------------

// AgreementRow is the agreement of a tenant's program, one record.
type AgreementRow struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Text    string `json:"terms"`
	Signing string `json:"terms_signing"`
	How     string `json:"how"`
	// Accepted is how many of the active affiliates accepted this version.
	Accepted string `json:"accepted"`
	link     string
}

const notWritten = "Not written yet"

func ruleLabel(m *affiliates.Manager, r signing.Rule) string {
	if !m.CanSign() {
		return "With a button"
	}
	return r.Label()
}

func agreementResource(m *affiliates.Manager, o Options) *filament.BaseResource[*AgreementRow] {
	res := filament.NewResource[*AgreementRow](AgreementSlug).
		ModelName("Agreement").PluralModelName("Agreement").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-document-text").NavigationSort(5).
		RecordID(func(r *AgreementRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false }).
		CanDelete(func(*filament.Context, *AgreementRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	load := func(ctx *filament.Context) (*AgreementRow, error) {
		c := o.scoped(ctx)
		p, err := m.Program(c)
		if err != nil {
			return nil, err
		}
		r := &AgreementRow{ID: "agreement", Title: affiliates.AgreementTitle, State: notWritten, Text: p.Terms,
			Signing: string(panelsigning.Rule(string(p.TermsSigning))), How: ruleLabel(m, p.TermsSigning)}
		if p.Terms == "" {
			return r, nil
		}
		r.State, r.link = fmt.Sprintf("Version %d, %s", p.TermsVersion, day(p.TermsAt)), m.TemplateLink(c)
		list, _, err := m.Affiliates(c, affiliates.AffiliateQuery{Status: affiliates.Active, PerPage: 1000})
		if err != nil {
			return nil, err
		}
		n := 0
		for _, a := range list {
			if a.TermsVersion >= p.TermsVersion {
				n++
			}
		}
		r.Accepted = fmt.Sprintf("%d of %d", n, len(list))
		return r, nil
	}
	res.Table(func(t *tables.Table[*AgreementRow]) *tables.Table[*AgreementRow] {
		return t.Columns(
			tables.TextColumn[*AgreementRow]("title").Label("Agreement").Weight("bold"),
			tables.BadgeColumn[*AgreementRow]("state").Label("State").Colors(map[string]string{notWritten: "warning"}),
			tables.TextColumn[*AgreementRow]("how").Label("How they accept it"),
			tables.TextColumn[*AgreementRow]("accepted").Label("Accepted by"),
		).Actions(
			tables.EditAction[*AgreementRow](),
			tables.Action[*AgreementRow]("read").Label("Read and print").Icon("heroicon-printer").
				Visible(func(r *AgreementRow) bool { return r.link != "" }).URL(func(r *AgreementRow) string { return r.link }),
		)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		marks := m.TermsVariables(context.Background())
		text := forms.MarkdownEditor("terms").Label("Agreement (Markdown)").Rows(24).
			HelperText("Names in double curly brackets are filled in for each affiliate: {{" + strings.Join(marks, "}}, {{") + "}}.").
			Actions(forms.FieldAction{Name: "fill", Label: "Fill in the ready agreement", Icon: "document-duplicate",
				Confirm: func(ctx context.Context) string {
					if p, err := m.Program(o.scopedGo(ctx)); err == nil && p.Terms != "" {
						return "This replaces the text in the field. Your saved agreement stays until you save."
					}
					return ""
				},
				Run: func(context.Context, forms.FieldActionInput) (forms.FieldActionResult, error) {
					return forms.FieldActionResult{Set: map[string]any{"terms": affiliates.StarterTerms()},
						Message: "The ready agreement is filled in. Read it, change what doesn't suit you, and save."}, nil
				}})
		fields := []forms.Component{text, panelsigning.Editor{AI: o.AI, Body: "terms", Marks: marks,
			About: func(context.Context, forms.FieldActionInput) string {
				return "An agreement between a business and the people who recommend it to customers for a commission (affiliates)."
			}}.Field("change")}
		if m.CanSign() {
			fields = append([]forms.Component{panelsigning.RuleField("terms_signing")}, fields...)
		}
		return f.Schema(forms.Section("Agreement with your affiliates").
			Description("Affiliates read and accept it in their own account. Until they do, their commission is counted but not paid. " +
				"When you change the text, everyone is asked again, and those who accepted before keep earning. Leave it empty to work without one. " +
				"The ready agreement is a start, not legal advice: let a lawyer read it if you can.").
			Columns(1).Schema(fields...))
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*AgreementRow, int, error) {
		r, err := load(ctx)
		if err != nil {
			return nil, 0, err
		}
		return []*AgreementRow{r}, 1, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*AgreementRow, error) {
		if id != "agreement" {
			return nil, errNoRecord
		}
		return load(ctx)
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		c := o.scoped(ctx)
		p, err := m.Program(c)
		if err != nil || id != "agreement" {
			return errNoRecord
		}
		if p.Currency == "" && o.Currency != nil {
			p.Currency = o.Currency(ctx.GoContext())
		}
		if p.Currency == "" {
			return fieldErr("terms", fmt.Errorf("fill in the Program settings first"))
		}
		if v, ok := data["terms"]; ok {
			p.Terms = str(v)
		}
		if v, ok := data["terms_signing"]; ok {
			p.TermsSigning = panelsigning.Rule(str(v))
		}
		if _, err := m.SaveProgram(c, *p); err != nil {
			return fieldErr("terms", err)
		}
		return nil
	})
	return res
}

// ---- the business: what was signed -----------------------------------------------------------

// SignedAgreementRow is a version of the agreement an affiliate accepted.
type SignedAgreementRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	VersionNo   int    `json:"version_no"`
	SignedBy    string `json:"signed_by"`
	How         string `json:"how"`
	When        string `json:"when"`
	IP          string `json:"ip"`
	UserAgent   string `json:"user_agent"`
	CheckedBy   string `json:"checked_by"`
	Countersign string `json:"countersign"`
	Hash        string `json:"hash"`
	Code        string `json:"code"`
	Intact      string `json:"intact"`
	Text        string `json:"text"`

	link string
	open bool // still to countersign
}

func nameRole(s *signing.Signature) string {
	if s.Role != "" {
		return s.Name + ", " + s.Role
	}
	return s.Name
}

func signedRow(ctx context.Context, m *affiliates.Manager, a *affiliates.Acceptance) *SignedAgreementRow {
	r := &SignedAgreementRow{ID: a.ID, Name: a.Name, VersionNo: a.TermsVersion, SignedBy: a.Name, How: "Accepted with the button",
		When: a.AcceptedAt.Format(minuteLayout), IP: a.IP, UserAgent: a.UserAgent, CheckedBy: a.CheckedBy, Hash: a.Hash, Code: signing.Code(a.Text),
		Intact: "Text matches its hash", Text: a.Text, link: m.AcceptanceLink(ctx, a.ID), open: m.CanSign() && a.CountersignedAt.IsZero()}
	if r.Name == "" {
		if aff, err := m.Affiliate(ctx, a.AffiliateID); err == nil {
			r.Name, r.SignedBy = aff.Name, aff.Name
		}
	}
	if s := a.Signature; s != nil {
		r.How, r.SignedBy = s.Way.Label(), nameRole(s)
	}
	if !a.Verify() {
		r.Intact = "TEXT CHANGED: does not match its hash"
	}
	if s := a.Countersignature; s != nil {
		r.Countersign = nameRole(s) + ", " + day(a.CountersignedAt)
	}
	return r
}

func signedAgreementsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*SignedAgreementRow] {
	res := readOnlyList(filament.NewResource[*SignedAgreementRow](SignedAgreementsSlug).
		ModelName("Signed agreement").PluralModelName("Signed agreements").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-pencil-square").NavigationSort(6).
		RecordID(func(r *SignedAgreementRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false }))
	res.Table(func(t *tables.Table[*SignedAgreementRow]) *tables.Table[*SignedAgreementRow] {
		return t.Columns(
			tables.TextColumn[*SignedAgreementRow]("name").Label("Affiliate").Weight("bold").Searchable(),
			tables.TextColumn[*SignedAgreementRow]("version_no").Label("Version"),
			tables.TextColumn[*SignedAgreementRow]("signed_by").Label("Signed by"),
			tables.TextColumn[*SignedAgreementRow]("how").Label("How"),
			tables.TextColumn[*SignedAgreementRow]("when").Label("When"),
			tables.TextColumn[*SignedAgreementRow]("countersign").Label("Countersigned"),
		).Actions(
			tables.ViewAction[*SignedAgreementRow](),
			tables.Action[*SignedAgreementRow]("open").Label("Read and print").Icon("heroicon-printer").
				Visible(func(r *SignedAgreementRow) bool { return r.link != "" }).URL(func(r *SignedAgreementRow) string { return r.link }),
			tables.Action[*SignedAgreementRow]("countersign").Label("Countersign").Icon("heroicon-pencil").
				Visible(func(r *SignedAgreementRow) bool { return r.open }).
				Authorize(func(ctx context.Context, _ *SignedAgreementRow) bool { return o.allow(ctx, "countersign") }).
				ModalHeading("Countersign for the business").
				Form(func(f *forms.Form) *forms.Form { return f.Schema(panelsigning.SignFields()...) }).
				Handle(func(ctx context.Context, r *SignedAgreementRow, data map[string]any) error {
					s, err := panelsigning.Signed(ctx, data)
					if err != nil {
						return err
					}
					_, err = m.Countersign(o.scopedGo(ctx), r.ID, actor(ctx), s)
					return pErr(err)
				}).SuccessMessage("Countersigned"),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("Record").Columns(3).Schema(
				infolists.TextEntry("name").Label("Affiliate"), infolists.TextEntry("version_no").Label("Version"),
				infolists.TextEntry("signed_by").Label("Signed by"), infolists.TextEntry("how").Label("How"),
				infolists.TextEntry("when").Label("When"), infolists.TextEntry("ip").Label("IP address"),
				infolists.TextEntry("user_agent").Label("Browser"), infolists.TextEntry("checked_by").Label("Paper checked by"),
				infolists.TextEntry("countersign").Label("Countersigned"), infolists.TextEntry("hash").Label("SHA-256").Copyable(),
				infolists.TextEntry("code").Label("Code on the document"), infolists.TextEntry("intact").Label("Integrity"),
			),
			infolists.Section("Text as accepted").Schema(infolists.TextEntry("text").Label("").Formatted()),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*SignedAgreementRow, int, error) {
		c := o.scoped(ctx)
		list, n, err := m.AllAcceptances(c, search, page, perPage)
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*SignedAgreementRow, len(list))
		for i, a := range list {
			rows[i] = signedRow(c, m, a)
		}
		return rows, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*SignedAgreementRow, error) {
		c := o.scoped(ctx)
		a, err := m.Acceptance(c, id)
		if err != nil {
			return nil, errNoRecord
		}
		return signedRow(c, m, a), nil
	})
	return res
}

// SignedPaperRow is an agreement an affiliate signed by hand and sent back.
type SignedPaperRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	VersionNo int    `json:"version_no"`
	SignedBy  string `json:"signed_by"`
	When      string `json:"when"`
	Files     int    `json:"files"`
	Code      string `json:"code"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Decided   string `json:"decided"`
	Text      string `json:"text"`

	link    string
	waiting bool
}

var paperStates = map[affiliates.PaperStatus]string{affiliates.PaperWaiting: "To check", affiliates.PaperConfirmed: "Confirmed", affiliates.PaperReturned: "Sent back"}

var paperColors = map[string]string{"To check": "warning", "Confirmed": "success", "Sent back": "gray"}

func signedPapersResource(m *affiliates.Manager, o Options) *filament.BaseResource[*SignedPaperRow] {
	waiting := func(s *SignedPaperRow) bool { return s.waiting }
	row := func(ctx context.Context, s *affiliates.SignedPaper) *SignedPaperRow {
		r := &SignedPaperRow{ID: s.ID, VersionNo: s.TermsVersion, SignedBy: nameRole(s.Signature), When: s.CreatedAt.Format(minuteLayout),
			Files: len(s.Signature.Files), Code: signing.Code(s.Text), State: paperStates[s.Status], Reason: s.Reason, Text: s.Text,
			link: m.PaperLink(ctx, s.ID), waiting: s.Status == affiliates.PaperWaiting}
		if !s.DecidedAt.IsZero() {
			r.Decided = s.DecidedBy + ", " + day(s.DecidedAt)
		}
		if a, err := m.Affiliate(ctx, s.AffiliateID); err == nil {
			r.Name = a.Name
		}
		return r
	}
	res := readOnlyList(filament.NewResource[*SignedPaperRow](SignedPapersSlug).
		ModelName("Signed paper").PluralModelName("Signed papers").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-document-check").NavigationSort(6).
		RecordID(func(s *SignedPaperRow) string { return s.ID }).
		CanCreate(func(*filament.Context) bool { return false }))
	res.Table(func(t *tables.Table[*SignedPaperRow]) *tables.Table[*SignedPaperRow] {
		return t.Columns(
			tables.TextColumn[*SignedPaperRow]("name").Label("Affiliate").Weight("bold"),
			tables.TextColumn[*SignedPaperRow]("version_no").Label("Version"),
			tables.TextColumn[*SignedPaperRow]("signed_by").Label("Signed by").Searchable(),
			tables.TextColumn[*SignedPaperRow]("when").Label("Sent"),
			tables.BadgeColumn[*SignedPaperRow]("state").Label("State").Colors(paperColors),
		).Filters(tables.SelectFilter("status").Label("State").Options(map[string]string{string(affiliates.PaperWaiting): "To check",
			string(affiliates.PaperConfirmed): "Confirmed", string(affiliates.PaperReturned): "Sent back"})).Actions(
			tables.ViewAction[*SignedPaperRow](),
			tables.Action[*SignedPaperRow]("open").Label("Open the pages").Icon("heroicon-document-text").
				URL(func(s *SignedPaperRow) string { return s.link }),
			tables.Action[*SignedPaperRow]("confirm").Label("It is right").Icon("heroicon-check").Color("success").Visible(waiting).
				Authorize(func(ctx context.Context, _ *SignedPaperRow) bool { return o.allow(ctx, "confirm_paper") }).
				RequiresConfirmation().ModalHeading("Confirm the signed copy").
				ModalDescription("Confirm once you have opened the pages and seen that they are all there, signed, and carry the same code as the agreement. The agreement is then accepted.").
				Handle(func(ctx context.Context, s *SignedPaperRow, _ map[string]any) error {
					_, err := m.ConfirmPaper(o.scopedGo(ctx), s.ID, actor(ctx))
					return pErr(err)
				}).SuccessMessage("The agreement is accepted"),
			tables.Action[*SignedPaperRow]("return").Label("Send back").Icon("heroicon-arrow-uturn-left").Color("danger").Visible(waiting).
				Authorize(func(ctx context.Context, _ *SignedPaperRow) bool { return o.allow(ctx, "return_paper") }).
				ModalHeading("Send the copy back").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.Textarea("reason").Label("What is wrong with it").Required().Rows(3).
						Placeholder("The last page with the signature is missing."))
				}).
				Handle(func(ctx context.Context, s *SignedPaperRow, data map[string]any) error {
					_, err := m.ReturnPaper(o.scopedGo(ctx), s.ID, str(data["reason"]), actor(ctx))
					return pErr(err)
				}).SuccessMessage("Sent back to the affiliate"),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		state := infolists.BadgeEntry("state").Colors(paperColors)
		state.Label("State")
		return i.Schema(
			infolists.Section("Signed copy").Columns(3).Schema(
				infolists.TextEntry("name").Label("Affiliate"), infolists.TextEntry("version_no").Label("Version"),
				infolists.TextEntry("signed_by").Label("Signed by"), infolists.TextEntry("when").Label("Sent"),
				infolists.TextEntry("files").Label("Photos or scans"), infolists.TextEntry("code").Label("Code that must be on every page"),
				state, infolists.TextEntry("decided").Label("Checked by"), infolists.TextEntry("reason").Label("Reason"),
			),
			infolists.Section("Text it must have").Schema(infolists.TextEntry("text").Label("").Formatted()),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*SignedPaperRow, int, error) {
		c := o.scoped(ctx)
		list, n, err := m.Papers(c, affiliates.PaperQuery{Status: affiliates.PaperStatus(filters["status"]), Search: search, Page: page, PerPage: perPage})
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*SignedPaperRow, len(list))
		for i, s := range list {
			rows[i] = row(c, s)
		}
		return rows, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*SignedPaperRow, error) {
		c := o.scoped(ctx)
		s, err := m.Paper(c, id)
		if err != nil {
			return nil, errNoRecord
		}
		return row(c, s), nil
	})
	return res
}

// ---- the affiliate's own ---------------------------------------------------------------------

// TermsRow is a version of the program's terms as the affiliate reads it:
// the current one, or one they accepted before.
type TermsRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	State    string `json:"state"`
	Accepted string `json:"accepted,omitempty"`
	// How it may be signed, and what staff wrote about a copy sent back.
	How     string `json:"how,omitempty"`
	Note    string `json:"note,omitempty"`
	version int
	needs   bool
	link    string
}

var termsColors = map[string]string{"Accepted": "success", "Signed": "success", "Please read and accept": "warning", "Please read and sign": "warning",
	"Being checked": "info", "Sent back": "danger", "Earlier version": "gray"}

// myTerms shows the agreement and takes the affiliate's signature on its
// page (Options.Signing), or else their acceptance with a button.
func myTerms(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*TermsRow] {
	res := filament.NewResource[*TermsRow]("terms").
		ModelName("Agreement").PluralModelName("Agreement").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-document-check").NavigationSort(-1).
		RecordID(func(r *TermsRow) string { return r.ID })
	ownOnly(res)
	title := func(v int) string { return fmt.Sprintf("%s, version %d", affiliates.AgreementTitle, v) }
	load := func(ctx *filament.Context) ([]*TermsRow, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, err
		}
		c := o.scoped(ctx)
		prog, err := m.Program(c)
		if err != nil {
			return nil, err
		}
		accs, err := m.Acceptances(c, a.ID)
		if err != nil {
			return nil, err
		}
		done := map[int]*TermsRow{}
		var old []*TermsRow
		for _, x := range accs {
			if done[x.TermsVersion] != nil {
				continue
			}
			r := &TermsRow{ID: x.ID, Title: title(x.TermsVersion), Text: x.Text, State: "Earlier version", Accepted: day(x.AcceptedAt),
				link: m.AcceptanceLink(c, x.ID), How: "Accepted with the button", version: x.TermsVersion}
			if x.Signature != nil {
				r.How = x.Signature.Way.Label()
			}
			done[x.TermsVersion] = r
			old = append(old, r)
		}
		text, v, err := m.TermsFor(c, a)
		if err != nil || v == 0 {
			return old, err
		}
		id := fmt.Sprintf("v%d", v)
		if r := done[v]; r != nil && !m.NeedsTerms(c, a) {
			r.ID, r.State = id, "Accepted"
			if m.CanSign() && r.How != "Accepted with the button" {
				r.State = "Signed"
			}
			return old, nil
		}
		r := &TermsRow{ID: id, Title: title(v), Text: text, version: v, needs: true, State: "Please read and accept", How: ruleLabel(m, prog.TermsSigning),
			link: m.AgreementLink(c, a)}
		if m.CanSign() {
			r.State = "Please read and sign"
			paper, err := m.LastPaper(c, a.ID)
			if err != nil {
				return nil, err
			}
			if paper != nil {
				switch paper.Status {
				case affiliates.PaperWaiting:
					r.State, r.needs, r.Note = "Being checked", false, "We have your signed copy and are checking it."
				case affiliates.PaperReturned:
					r.State, r.Note = "Sent back", paper.Reason
				}
			}
		}
		return append([]*TermsRow{r}, old...), nil
	}
	res.Table(func(t *tables.Table[*TermsRow]) *tables.Table[*TermsRow] {
		return t.Columns(
			tables.TextColumn[*TermsRow]("title").Label("Agreement").Weight("bold"),
			tables.BadgeColumn[*TermsRow]("state").Label("State").Colors(termsColors),
			tables.TextColumn[*TermsRow]("accepted").Label("Accepted on"),
		).Actions(
			tables.Action[*TermsRow]("sign").Label("Read and sign").Icon("heroicon-pencil-square").Color("success").
				Visible(func(r *TermsRow) bool { return r.needs && r.link != "" }).
				URL(func(r *TermsRow) string { return r.link }).RefreshOnReturn(),
			tables.Action[*TermsRow]("read").Label("Read and print").Icon("heroicon-printer").
				Visible(func(r *TermsRow) bool { return !r.needs && r.link != "" }).
				URL(func(r *TermsRow) string { return r.link }).RefreshOnReturn(),
			tables.ViewAction[*TermsRow](),
			tables.Action[*TermsRow]("accept").Label("I accept").Icon("heroicon-check").Color("success").
				Visible(func(r *TermsRow) bool { return r.needs && !m.CanSign() }).
				ModalHeading("Accept the agreement").ModalDescription("Accepting records your name, the time, your IP address and browser with a copy of this agreement.").
				RequiresConfirmation().
				Handle(func(ctx context.Context, r *TermsRow, _ map[string]any) error {
					fc := filament.FromContext(ctx)
					if fc == nil {
						return errNotAffiliate
					}
					return pErr(acceptTerms(fc, m, o, r.version))
				}).SuccessMessage("Thank you. Your earnings will be paid as they fall due."),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("Agreement").Columns(3).Schema(
				infolists.TextEntry("title").Label("Agreement").Weight("bold"), infolists.TextEntry("state").Label("State"),
				infolists.TextEntry("accepted").Label("Accepted on"), infolists.TextEntry("how").Label("How"),
				infolists.TextEntry("note").Label("Note"),
			),
			infolists.Section("Text").Schema(infolists.TextEntry("text").Label("").Formatted()),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*TermsRow, int, error) {
		rows, err := load(ctx)
		if err != nil {
			return nil, 0, nil
		}
		return pageOf(rows, page, perPage), len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TermsRow, error) {
		rows, err := load(ctx)
		if err != nil {
			return nil, errNoRecord
		}
		for _, r := range rows {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, errNoRecord
	})
	return res
}

func acceptTerms(ctx *filament.Context, m *affiliates.Manager, o PortalOptions, version int) error {
	a, err := me(ctx, m, o.Options, true)
	if err != nil {
		return err
	}
	ip, ua := "", ""
	if ctx.Context != nil && ctx.Request != nil {
		ip, ua = ctx.ClientIP(), ctx.Request.UserAgent()
	}
	_, err = m.AcceptTerms(o.scoped(ctx), a.ID, version, ip, ua)
	return err
}
