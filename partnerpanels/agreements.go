package partnerpanels

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
	panelsigning "github.com/golaravel/gofilament/pkg/signing"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/hmmdlthf/golaravel/pkg/signing"

	"github.com/golaravel/gofilament-affiliates/partners"
)

// SignedPapersSlug is the screen of agreements signed by hand, to check.
const SignedPapersSlug = "partner-signed-papers"

// justAccept is the choice of an agreement that needs no signature.
const justAccept = "accept"

// agreementWords names the columns the agreement screens work out, for the
// reader's language.
func agreementWords(p *filament.Panel) {
	for slug, columns := range map[string][]string{"partner-agreements": {"applies_to", "how"}, "partner-acceptances": {"how", "intact"},
		SignedPapersSlug: {"state"}} {
		for _, c := range columns {
			p.WordKeys(slug + "." + c)
		}
	}
}

func signingLabel(r signing.Rule) string {
	if r == "" {
		return "An Accept button is enough"
	}
	return r.Label()
}

// ---- agreements --------------------------------------------------------------------

// AgreementRow is an agreement version as the panel shows it.
type AgreementRow struct {
	*partners.Agreement
	KindLabel   string `json:"kind_label"`
	AppliesTo   string `json:"applies_to"`
	DeadlineTxt string `json:"deadline_text"`
	Accepted    int    `json:"accepted"`
	// Signing is the form's choice, How its words.
	Signing string `json:"signing"`
	How     string `json:"how"`

	link   string
	latest bool
}

func agreementRow(ctx context.Context, m *partners.Manager, a *partners.Agreement) *AgreementRow {
	r := &AgreementRow{Agreement: a, KindLabel: a.Kind.Label(), DeadlineTxt: day(a.Deadline), Signing: string(a.Signing),
		How: signingLabel(a.Signing), link: m.TemplateLink(ctx, a.ID)}
	if r.Signing == "" {
		r.Signing = justAccept
	}
	r.latest, _ = m.Latest(ctx, a)
	if todo := m.AgreementHold(ctx, a); todo != "" && r.latest {
		r.How = "Can't be signed yet. " + todo
	}
	var to []string
	if a.PartnerID != "" {
		name := a.PartnerID
		if p, err := m.Partner(ctx, a.PartnerID); err == nil {
			name = p.Name
		}
		to = append(to, name+" (custom terms)")
	}
	if a.TierID != "" {
		if t, err := m.Tier(ctx, a.TierID); err == nil {
			to = append(to, t.Name+" tier")
		}
	}
	if a.ProgramID != "" {
		if g, err := m.Program(ctx, a.ProgramID); err == nil {
			to = append(to, g.Name+" program")
		}
	}
	if a.Mode != "" {
		to = append(to, modeWords(a.Kind, a.Mode))
	}
	if r.AppliesTo = strings.Join(to, ", "); r.AppliesTo == "" {
		r.AppliesTo = "All " + strings.ToLower(a.Kind.Label()) + "s"
	}
	_, r.Accepted, _ = m.AllAcceptances(ctx, partners.Filter{K3: a.ID, PerPage: 1})
	return r
}

// modeWords says who a billing mode is for, in a few words.
func modeWords(k partners.Kind, mode partners.BillingMode) string {
	switch {
	case mode == partners.PartnerPrice && k == partners.Agent:
		return "Agents who set their own price"
	case mode == partners.PartnerPrice:
		return "Resellers who set prices, billed by us"
	case mode == partners.PartnerBills:
		return "Resellers who bill their customers"
	case k == partners.Agent:
		return "Agents who earn commission"
	}
	return "Customers billed by us at our price"
}

// modeField chooses the agreement by how the partner's customers are billed,
// or is nil when every partner has the same way.
func modeField(m *partners.Manager) *forms.SelectField {
	if m.Trade() != nil {
		return nil
	}
	var opts []forms.Option
	if m.Enabled(partners.Agent) {
		opts = append(opts, forms.Option{Value: string(partners.Agent) + ":" + string(partners.PlatformBills), Label: "Agents who earn commission"},
			forms.Option{Value: string(partners.Agent) + ":" + string(partners.PartnerPrice), Label: "Agents who set their own price"})
	}
	if m.Enabled(partners.Reseller) {
		opts = append(opts, forms.Option{Value: string(partners.Reseller) + ":" + string(partners.PlatformBills), Label: "Resellers: we bill at our price"},
			forms.Option{Value: string(partners.Reseller) + ":" + string(partners.PartnerPrice), Label: "Resellers who set prices, billed by us"},
			forms.Option{Value: string(partners.Reseller) + ":" + string(partners.PartnerBills), Label: "Resellers who bill their customers"})
	}
	if len(opts) == 0 {
		return nil
	}
	return forms.Select("mode_choice").Label("Only for a way of billing").OptionList(opts...).HiddenOnEdit()
}

// latestAgreements are the newest versions, to start another one from.
func latestAgreements(ctx context.Context, m *partners.Manager) []*partners.Agreement {
	all, _, err := m.Agreements(ctx, partners.AgreementQuery{})
	if err != nil {
		return nil
	}
	var out []*partners.Agreement
	for _, a := range all { // newest first
		if !a.Resign && !slices.ContainsFunc(out, func(b *partners.Agreement) bool { return b.SameLine(a) }) {
			out = append(out, a)
		}
	}
	return out
}

func startFrom(m *partners.Manager) *forms.SelectField {
	f := forms.Select("from").Label("Start from an agreement you have").OptionsUsing(func(ctx context.Context) []forms.Option {
		var out []forms.Option
		for _, a := range latestAgreements(ctx, m) {
			out = append(out, forms.Option{Value: a.ID, Label: fmt.Sprintf("%s (%s, version %d)", a.Title, agreementRow(ctx, m, a).AppliesTo, a.VersionNo)})
		}
		return out
	}).HiddenOnEdit().ColumnSpan(2)
	f.BaseField.HelperText("Choose one and press the button: its title and text are filled in below, for you to change.")
	f.BaseField.Actions(forms.FieldAction{Name: "fill", Label: "Fill in its text", Icon: "document-duplicate",
		Run: func(ctx context.Context, in forms.FieldActionInput) (forms.FieldActionResult, error) {
			a, err := m.Agreement(ctx, in.Text(in.Field))
			if err != nil {
				return forms.FieldActionResult{}, fmt.Errorf("choose an agreement first")
			}
			rule := string(a.Signing)
			if rule == "" {
				rule = justAccept
			}
			return forms.FieldActionResult{Set: map[string]any{"title": a.Title, "body": a.Body, "signing": rule},
				Message: "The text is filled in below."}, nil
		}})
	return f
}

func signingField(m *partners.Manager) *forms.SelectField {
	f := panelsigning.RuleField("signing")
	var opts []forms.Option
	for _, r := range signing.Rules() {
		opts = append(opts, forms.Option{Value: string(r), Label: r.Label()})
	}
	return f.OptionList(append(opts, forms.Option{Value: justAccept, Label: signingLabel("")})...)
}

func signingRule(v any) signing.Rule {
	if s := str(v); s == "" || s == justAccept {
		return ""
	}
	return signing.Rule(str(v)) // PublishAgreement refuses unknown ones
}

func agreementsResource(m *partners.Manager, may ...func(*filament.Context) bool) *filament.BaseResource[*AgreementRow] {
	res := filament.NewResource[*AgreementRow]("partner-agreements").
		ModelName("Agreement").PluralModelName("Agreements").
		NavigationGroup(PartnersGroup).NavigationIcon("heroicon-document-text").NavigationSort(5).
		RecordID(func(a *AgreementRow) string { return a.ID }).
		// a change of one partner's terms (Resign) has its own steps
		CanEdit(func(ctx *filament.Context, a *AgreementRow) bool {
			for _, ok := range may {
				if !ok(ctx) {
					return false
				}
			}
			return a == nil || a.latest && !a.Resign
		}).
		CanDelete(func(*filament.Context, *AgreementRow) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
	res.Table(func(t *tables.Table[*AgreementRow]) *tables.Table[*AgreementRow] {
		cols := []tables.ColumnRenderer[*AgreementRow]{
			tables.TextColumn[*AgreementRow]("title").Label("Agreement").Weight("bold").Searchable(),
			tables.TextColumn[*AgreementRow]("key").Label("Key"),
			tables.TextColumn[*AgreementRow]("version_no").Label("Version"),
			tables.TextColumn[*AgreementRow]("applies_to").Label("Applies to"),
		}
		if m.CanSign() {
			cols = append(cols, tables.TextColumn[*AgreementRow]("how").Label("How to sign"))
		}
		return t.Columns(append(cols,
			tables.TextColumn[*AgreementRow]("required").Label("Required"),
			tables.TextColumn[*AgreementRow]("deadline_text").Label("Deadline"),
			tables.TextColumn[*AgreementRow]("accepted").Label("Accepted by"),
		)...).Filters(tables.SelectFilter("kind").Label("Kind").Options(kindOptions(m))).Actions(
			tables.ViewAction[*AgreementRow](),
			tables.Action[*AgreementRow]("read").Label("Read and print").Icon("heroicon-printer").
				Visible(func(a *AgreementRow) bool { return a.link != "" }).URL(func(a *AgreementRow) string { return a.link }),
			tables.EditAction[*AgreementRow](),
		)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		marks := m.AgreementVariables(context.Background())
		who := []forms.Component{
			forms.Select("kind").Label("Kind").Required().Options(kindOptions(m)).HiddenOnEdit(),
			forms.Select("partner_id").Label("Custom terms for one partner").OptionsUsing(func(ctx context.Context) []forms.Option {
				list, _, _ := m.Partners(ctx, partners.PartnerQuery{Statuses: []partners.Status{partners.Onboarding, partners.Active, partners.Suspended}})
				var out []forms.Option
				for _, p := range list {
					out = append(out, forms.Option{Value: p.ID, Label: p.Name + " (" + p.Kind.Label() + ")"})
				}
				return out
			}).HiddenOnEdit(),
			forms.Select("tier_id").Label("Only for a tier").OptionsUsing(tierOptions(m, "")).HiddenOnEdit(),
		}
		if m.Trade() == nil && m.Enabled(partners.Agent) {
			who = append(who, forms.Select("program_id").Label("Only for a commission program (agents)").OptionsUsing(programOptions(m)).HiddenOnEdit())
		}
		if mode := modeField(m); mode != nil {
			who = append(who, mode)
		}
		doc := forms.TextInput("key").Label("Document").Default(partners.AgreementKeyPartner).
			HelperText("partner = the partner agreement (onboarding). Others: dpa, brand ...")
		doc.HiddenOnEdit()
		what := []forms.Component{startFrom(m), forms.TextInput("title").Label("Title").Required(), doc}
		if m.CanSign() {
			what = append(what, signingField(m))
		}
		what = append(what,
			forms.Toggle("required").Label("Everyone must accept this version").HelperText("Off: partners who accepted an earlier version are not asked again."),
			help(forms.DatePicker("deadline").Label("Accept by"), "After it, partners who haven't accepted can't take new orders or referrals."),
		)
		return f.Schema(
			forms.Section("Who it is for").Description("Leave the choices empty for one agreement for everybody of this kind. A partner gets the one that fits it best: its own, then its program's, its way of billing, its tier's.").
				Columns(2).Schema(who...).HiddenOnEdit(),
			forms.Section("The agreement").Description("Saving always adds a new version. Partners keep the version they accepted.").Columns(2).Schema(what...),
			forms.Section("Text").Schema(
				forms.MarkdownEditor("body").Label("Agreement (Markdown)").Required().Rows(24).
					HelperText("Names in double curly brackets are filled in for each partner: {{"+strings.Join(marks, "}}, {{")+"}}."),
				panelsigning.Editor{AI: m.AgreementAI(), Marks: marks, About: func(ctx context.Context, in forms.FieldActionInput) string {
					kind := partners.Kind(in.Text("kind"))
					if a, err := m.Agreement(ctx, in.RecordID); in.RecordID != "" && err == nil {
						kind = a.Kind
					}
					return "An agreement between a business and one of its partners. Kind of partner: " + kind.Label() + "."
				}}.Field("change"),
				forms.KeyValue("vars").Label("Extra variables"),
			),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		facts := []infolists.Entry{
			infolists.TextEntry("title").Label("Title").Weight("bold"), infolists.TextEntry("version_no").Label("Version"),
			infolists.TextEntry("applies_to").Label("Applies to"), infolists.TextEntry("required").Label("Required"),
			infolists.TextEntry("deadline_text").Label("Deadline"), infolists.TextEntry("accepted").Label("Accepted by"),
		}
		if m.CanSign() {
			facts = append(facts, infolists.TextEntry("how").Label("How to sign"))
		}
		return i.Schema(
			infolists.Section("Agreement").Columns(3).Schema(facts...),
			infolists.Section("Text").Schema(infolists.TextEntry("body").Label("").Formatted()),
		)
	})
	publish := func(ctx *filament.Context, a partners.Agreement, data map[string]any) error {
		deadline, err := dateArg(data["deadline"])
		if err != nil {
			return pFieldErr("deadline", err)
		}
		if a.Required = truthy(data["required"]); a.Required {
			a.Deadline = deadline
		}
		if !a.Deadline.IsZero() && a.Deadline.Before(m.Now().Add(-24*time.Hour)) {
			return pFieldErr("deadline", fmt.Errorf("choose a day that is still to come, or leave it empty"))
		}
		a.Title, a.Body, a.Vars, a.PublishedBy = str(data["title"]), str(data["body"]), strMap(data["vars"]), actor(ctx.GoContext())
		if v, ok := data["signing"]; ok {
			a.Signing = signingRule(v)
		}
		if _, err = m.PublishAgreement(ctx.GoContext(), a); err != nil {
			return pFieldErr("title", err)
		}
		return nil
	}
	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		a := partners.Agreement{Kind: partners.Kind(str(data["kind"])), Key: str(data["key"]), PartnerID: str(data["partner_id"]),
			TierID: str(data["tier_id"]), ProgramID: str(data["program_id"])}
		if kind, mode, ok := strings.Cut(str(data["mode_choice"]), ":"); ok {
			if kind != string(a.Kind) {
				return pFieldErr("mode_choice", fmt.Errorf("this way of billing is for another kind of partner"))
			}
			a.Mode = partners.BillingMode(mode)
		}
		return publish(ctx, a, data)
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		a, err := m.Agreement(ctx.GoContext(), id)
		if err != nil {
			return errNoRecord
		}
		if ok, err := m.Latest(ctx.GoContext(), a); err != nil || !ok || a.Resign {
			return pFieldErr("title", fmt.Errorf("there is a newer version of this agreement: change that one"))
		}
		return publish(ctx, partners.Agreement{Kind: a.Kind, Key: a.Key, PartnerID: a.PartnerID, TierID: a.TierID, ProgramID: a.ProgramID,
			Mode: a.Mode, Signing: a.Signing}, data)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*AgreementRow, int, error) {
		list, n, err := m.Agreements(ctx.GoContext(), partners.AgreementQuery{Kind: partners.Kind(filters["kind"]), Search: search,
			Page: page, PerPage: perPage})
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*AgreementRow, len(list))
		for i, a := range list {
			rows[i] = agreementRow(ctx.GoContext(), m, a)
		}
		return rows, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*AgreementRow, error) {
		a, err := m.Agreement(ctx.GoContext(), id)
		if err != nil {
			return nil, errNoRecord
		}
		return agreementRow(ctx.GoContext(), m, a), nil
	})
	return res
}

// ---- acceptances -------------------------------------------------------------------

// AcceptanceRow is an acceptance record as the panel shows it.
type AcceptanceRow struct {
	*partners.Acceptance
	PartnerName string `json:"partner_name"`
	When        string `json:"when"`
	Intact      string `json:"intact"`
	Countersign string `json:"countersign"`
	// How it was signed, and by whom.
	How      string `json:"how"`
	SignedBy string `json:"signed_by"`
	Code     string `json:"code"`
	// The drawings stay out of lists; the page of the agreement shows them.
	Signature        *struct{} `json:"signature,omitempty"`
	Countersignature *struct{} `json:"countersignature,omitempty"`

	link string
}

func nameRole(s *signing.Signature) string {
	if s.Role != "" {
		return s.Name + ", " + s.Role
	}
	return s.Name
}

func acceptanceRow(ctx context.Context, m *partners.Manager, a *partners.Acceptance) *AcceptanceRow {
	r := &AcceptanceRow{Acceptance: a, When: a.AcceptedAt.Format("2006-01-02 15:04 MST"), Intact: "Text matches its hash",
		How: "Accepted with the button", SignedBy: a.UserName, Code: signing.Code(a.Text), link: m.AcceptanceLink(ctx, a.ID)}
	if s := a.Signature; s != nil {
		r.How, r.SignedBy = s.Way.Label(), nameRole(s)
	}
	if !a.Verify() {
		r.Intact = "TEXT CHANGED: does not match its hash"
	}
	if p, err := m.Partner(ctx, a.PartnerID); err == nil {
		r.PartnerName = p.Name
	}
	if !a.CountersignedAt.IsZero() {
		by := a.CountersignedBy
		if s := a.Countersignature; s != nil {
			by = nameRole(s)
		}
		r.Countersign = by + ", " + day(a.CountersignedAt)
	}
	return r
}

// personName is the signed-in user's own name, or "".
func personName(ctx context.Context) string {
	if fc := filament.FromContext(ctx); fc != nil && fc.User() != nil {
		if u, ok := fc.User().(interface{ GetName() string }); ok && !strings.Contains(u.GetName(), "@") {
			return u.GetName()
		}
	}
	return ""
}

// countersignature reads the form of the Countersign action.
func countersignature(ctx context.Context, data map[string]any) (*signing.Signature, error) {
	s := &signing.Signature{Way: signing.Typed, Name: str(data["name"]), Role: str(data["role"])}
	ink, err := forms.SignatureInk(data["drawing"])
	if err != nil {
		return nil, pFieldErr("drawing", err)
	}
	if ink != nil {
		s.Way, s.Image = signing.Drawn, ink
	}
	if fc := filament.FromContext(ctx); fc != nil {
		if u := fc.User(); u != nil {
			s.UserID = u.GetAuthIdentifier()
		}
		if fc.Context != nil && fc.Request != nil {
			s.IP, s.UserAgent = fc.ClientIP(), fc.Request.UserAgent()
		}
	}
	return s, nil
}

func acceptancesResource(m *partners.Manager, allow ...func(context.Context) bool) *filament.BaseResource[*AcceptanceRow] {
	res := readOnly(filament.NewResource[*AcceptanceRow]("partner-acceptances").
		ModelName("Acceptance").PluralModelName("Acceptances").
		NavigationGroup(PartnersGroup).NavigationIcon("heroicon-pencil-square").NavigationSort(6).
		RecordID(func(a *AcceptanceRow) string { return a.ID }))
	res.Table(func(t *tables.Table[*AcceptanceRow]) *tables.Table[*AcceptanceRow] {
		return t.Columns(
			tables.TextColumn[*AcceptanceRow]("partner_name").Label("Partner").Weight("bold"),
			tables.TextColumn[*AcceptanceRow]("title").Label("Agreement").Searchable(),
			tables.TextColumn[*AcceptanceRow]("version_no").Label("Version"),
			tables.TextColumn[*AcceptanceRow]("signed_by").Label("Accepted by"),
			tables.TextColumn[*AcceptanceRow]("how").Label("How"),
			tables.TextColumn[*AcceptanceRow]("when").Label("When"),
			tables.TextColumn[*AcceptanceRow]("countersign").Label("Countersigned"),
		).Actions(
			tables.ViewAction[*AcceptanceRow](),
			tables.Action[*AcceptanceRow]("open").Label("Read and print").Icon("heroicon-printer").
				Visible(func(a *AcceptanceRow) bool { return a.link != "" }).URL(func(a *AcceptanceRow) string { return a.link }),
			tables.Action[*AcceptanceRow]("countersign").Label("Countersign").Icon("heroicon-pencil").
				Visible(func(a *AcceptanceRow) bool { return a.CountersignedAt.IsZero() }).Authorize(allowed[*AcceptanceRow](allow)).
				ModalHeading("Countersign for the business").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(
						forms.TextInput("name").Label("Your full name").Required().DefaultUsing(func(ctx context.Context) any { return personName(ctx) }),
						forms.TextInput("role").Label("Your position").Placeholder("Director"),
						help(forms.Signature("drawing").Label("Your signature"), "Leave it empty to sign with your typed name."),
					)
				}).
				Handle(func(ctx context.Context, a *AcceptanceRow, data map[string]any) error {
					if str(data["name"]) == "" { // a run without the form
						_, err := m.Countersign(ctx, a.ID, actor(ctx))
						return pErr(err)
					}
					s, err := countersignature(ctx, data)
					if err != nil {
						return err
					}
					_, err = m.CountersignWith(ctx, a.ID, actor(ctx), s)
					return pErr(err)
				}).SuccessMessage("Countersigned"),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		return i.Schema(
			infolists.Section("Record").Columns(3).Schema(
				infolists.TextEntry("partner_name").Label("Partner"), infolists.TextEntry("title").Label("Agreement"),
				infolists.TextEntry("version_no").Label("Version"), infolists.TextEntry("signed_by").Label("Accepted by"),
				infolists.TextEntry("how").Label("How"), infolists.TextEntry("user_name").Label("Account"),
				infolists.TextEntry("user_id").Label("User ID"), infolists.TextEntry("when").Label("When"),
				infolists.TextEntry("ip").Label("IP address"), infolists.TextEntry("user_agent").Label("Browser"),
				infolists.TextEntry("checked_by").Label("Paper checked by"),
				infolists.TextEntry("countersign").Label("Countersigned"), infolists.TextEntry("hash").Label("SHA-256").Copyable(),
				infolists.TextEntry("code").Label("Code on the document"),
				infolists.TextEntry("intact").Label("Integrity"), infolists.TextEntry("copy_path").Label("Stored copy"),
			),
			infolists.Section("Text as accepted").Schema(infolists.TextEntry("text").Label("").Formatted()),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*AcceptanceRow, int, error) {
		list, n, err := m.AllAcceptances(ctx.GoContext(), partners.Filter{Search: search, Page: page, PerPage: perPage})
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*AcceptanceRow, len(list))
		for i, a := range list {
			rows[i] = acceptanceRow(ctx.GoContext(), m, a)
		}
		return rows, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*AcceptanceRow, error) {
		a, err := m.Acceptance(ctx.GoContext(), id)
		if err != nil {
			return nil, errNoRecord
		}
		return acceptanceRow(ctx.GoContext(), m, a), nil
	})
	return res
}

// ---- signed papers -----------------------------------------------------------------

// SignedPaperRow is an agreement that a partner signed by hand and sent back.
type SignedPaperRow struct {
	ID          string `json:"id"`
	PartnerName string `json:"partner_name"`
	Title       string `json:"title"`
	VersionNo   int    `json:"version_no"`
	SignedBy    string `json:"signed_by"`
	SentBy      string `json:"sent_by"`
	When        string `json:"when"`
	Files       int    `json:"files"`
	Code        string `json:"code"`
	State       string `json:"state"`
	Reason      string `json:"reason"`
	Decided     string `json:"decided"`
	Text        string `json:"text"`

	link    string
	waiting bool
}

var paperStates = map[partners.PaperStatus]string{partners.PaperWaiting: "To check", partners.PaperConfirmed: "Confirmed", partners.PaperReturned: "Sent back"}

var paperColors = map[string]string{"To check": "warning", "Confirmed": "success", "Sent back": "gray"}

func signedPaperRow(ctx context.Context, m *partners.Manager, s *partners.SignedPaper) *SignedPaperRow {
	r := &SignedPaperRow{ID: s.ID, Title: s.Title, VersionNo: s.VersionNo, SignedBy: nameRole(s.Signature), SentBy: s.UserName,
		When: s.CreatedAt.Format("2006-01-02 15:04 MST"), Files: len(s.Signature.Files), Code: signing.Code(s.Text), State: paperStates[s.Status],
		Reason: s.Reason, Text: s.Text, link: m.PaperLink(ctx, s.ID), waiting: s.Status == partners.PaperWaiting}
	if !s.DecidedAt.IsZero() {
		r.Decided = s.DecidedBy + ", " + day(s.DecidedAt)
	}
	if p, err := m.Partner(ctx, s.PartnerID); err == nil {
		r.PartnerName = p.Name
	}
	return r
}

func signedPapersResource(m *partners.Manager, allow ...func(context.Context) bool) *filament.BaseResource[*SignedPaperRow] {
	may := allowed[*SignedPaperRow](allow)
	waiting := func(s *SignedPaperRow) bool { return s.waiting }
	res := readOnly(filament.NewResource[*SignedPaperRow](SignedPapersSlug).
		ModelName("Signed paper").PluralModelName("Signed papers").
		NavigationGroup(PartnersGroup).NavigationIcon("heroicon-document-text").NavigationSort(6).
		RecordID(func(s *SignedPaperRow) string { return s.ID }))
	res.Table(func(t *tables.Table[*SignedPaperRow]) *tables.Table[*SignedPaperRow] {
		return t.Columns(
			tables.TextColumn[*SignedPaperRow]("partner_name").Label("Partner").Weight("bold"),
			tables.TextColumn[*SignedPaperRow]("title").Label("Agreement").Searchable(),
			tables.TextColumn[*SignedPaperRow]("version_no").Label("Version"),
			tables.TextColumn[*SignedPaperRow]("signed_by").Label("Signed by"),
			tables.TextColumn[*SignedPaperRow]("when").Label("Sent"),
			tables.BadgeColumn[*SignedPaperRow]("state").Label("State").Colors(paperColors),
		).Filters(tables.SelectFilter("status").Label("State").Options(map[string]string{string(partners.PaperWaiting): "To check",
			string(partners.PaperConfirmed): "Confirmed", string(partners.PaperReturned): "Sent back"})).Actions(
			tables.ViewAction[*SignedPaperRow](),
			tables.Action[*SignedPaperRow]("open").Label("Open the pages").Icon("heroicon-document-text").
				URL(func(s *SignedPaperRow) string { return s.link }),
			tables.Action[*SignedPaperRow]("confirm").Label("It is right").Icon("heroicon-check").Color("success").Visible(waiting).Authorize(may).
				RequiresConfirmation().ModalHeading("Confirm the signed copy").
				ModalDescription("Confirm once you have opened the pages and seen that they are all there, signed, and carry the same code as the agreement. The agreement is then accepted.").
				Handle(func(ctx context.Context, s *SignedPaperRow, _ map[string]any) error {
					_, err := m.ConfirmPaper(ctx, s.ID, actor(ctx))
					return pErr(err)
				}).SuccessMessage("The agreement is accepted"),
			tables.Action[*SignedPaperRow]("return").Label("Send back").Icon("heroicon-arrow-uturn-left").Color("danger").Visible(waiting).Authorize(may).
				ModalHeading("Send the copy back").
				Form(func(f *forms.Form) *forms.Form {
					return f.Schema(forms.Textarea("reason").Label("What is wrong with it").Required().Rows(3).
						Placeholder("The last page with the signature is missing."))
				}).
				Handle(func(ctx context.Context, s *SignedPaperRow, data map[string]any) error {
					_, err := m.ReturnPaper(ctx, s.ID, str(data["reason"]), actor(ctx))
					return pErr(err)
				}).SuccessMessage("Sent back to the partner"),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		state := infolists.BadgeEntry("state").Colors(paperColors)
		state.Label("State")
		return i.Schema(
			infolists.Section("Signed copy").Columns(3).Schema(
				infolists.TextEntry("partner_name").Label("Partner"), infolists.TextEntry("title").Label("Agreement"),
				infolists.TextEntry("version_no").Label("Version"), infolists.TextEntry("signed_by").Label("Signed by"),
				infolists.TextEntry("sent_by").Label("Account"), infolists.TextEntry("when").Label("Sent"),
				infolists.TextEntry("files").Label("Photos or scans"), infolists.TextEntry("code").Label("Code that must be on every page"),
				state, infolists.TextEntry("decided").Label("Checked by"),
				infolists.TextEntry("reason").Label("Reason"),
			),
			infolists.Section("Text it must have").Schema(infolists.TextEntry("text").Label("").Formatted()),
		)
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, filters map[string]string) ([]*SignedPaperRow, int, error) {
		list, n, err := m.Papers(ctx.GoContext(), partners.PaperQuery{Status: partners.PaperStatus(filters["status"]), Search: search, Page: page, PerPage: perPage})
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*SignedPaperRow, len(list))
		for i, s := range list {
			rows[i] = signedPaperRow(ctx.GoContext(), m, s)
		}
		return rows, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*SignedPaperRow, error) {
		s, err := m.Paper(ctx.GoContext(), id)
		if err != nil {
			return nil, errNoRecord
		}
		return signedPaperRow(ctx.GoContext(), m, s), nil
	})
	return res
}

// ---- the partner's own -------------------------------------------------------------

// MyAgreementRow is an agreement as the partner sees it: rendered for them.
type MyAgreementRow struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	VersionNo int    `json:"version_no"`
	Text      string `json:"text"`
	State     string `json:"state"`
	Due       string `json:"due"`
	Accepted  string `json:"accepted"`
	// How it may be signed, and what staff wrote about a copy sent back.
	How  string `json:"how"`
	Note string `json:"note"`

	pending, button bool
	link            string
}

func myAgreements(m *partners.Manager, o AgentOptions, group string) *filament.BaseResource[*MyAgreementRow] {
	rows := func(ctx *filament.Context) ([]*MyAgreementRow, error) {
		p, err := o.PartnerOf(ctx)
		if err != nil {
			return nil, nil
		}
		c := ctx.GoContext()
		cur, err := m.CurrentAgreements(c, p)
		if err != nil {
			return nil, err
		}
		pending, err := m.PendingAgreements(c, p.ID)
		if err != nil {
			return nil, err
		}
		acc, err := m.Acceptances(c, p.ID)
		if err != nil {
			return nil, err
		}
		papers, _, err := m.Papers(c, partners.PaperQuery{PartnerID: p.ID})
		if err != nil {
			return nil, err
		}
		user := ""
		if u := ctx.User(); u != nil {
			user = u.GetAuthIdentifier()
		}
		var out []*MyAgreementRow
		for _, a := range cur {
			r := &MyAgreementRow{ID: a.ID, Title: a.Title, VersionNo: a.VersionNo, Text: m.Render(c, a, p), State: "Accepted", Due: day(a.Deadline),
				How: signingLabel(a.Signing), link: m.AgreementLink(c, p.ID, a.ID, user, personName(c))}
			if slices.ContainsFunc(pending, func(x *partners.Agreement) bool { return x.ID == a.ID }) {
				r.State, r.pending = "To accept", true
				if a.Signing != "" {
					r.State = "To sign"
				}
				if i := slices.IndexFunc(papers, func(s *partners.SignedPaper) bool { return s.AgreementID == a.ID }); i >= 0 {
					switch s := papers[i]; s.Status { // the newest
					case partners.PaperWaiting:
						r.State, r.pending, r.Note = "Being checked", false, "We have your signed copy and are checking it."
					case partners.PaperReturned:
						r.State, r.Note = "Sent back", s.Reason
					}
				}
			}
			r.button = r.pending && a.Signing == ""
			for _, x := range acc {
				if x.Key == a.Key && r.Accepted == "" {
					r.Accepted = fmt.Sprintf("Version %d on %s by %s", x.VersionNo, day(x.AcceptedAt), payPick(x.UserName, x.UserID))
				}
			}
			out = append(out, r)
		}
		return out, nil
	}
	res := readOnly(filament.NewResource[*MyAgreementRow]("partner-agreements").
		ModelName("Agreement").PluralModelName("Agreements").
		NavigationGroup(group).NavigationIcon("heroicon-document-check").NavigationSort(2).
		RecordID(func(a *MyAgreementRow) string { return a.ID }))
	res.Table(func(t *tables.Table[*MyAgreementRow]) *tables.Table[*MyAgreementRow] {
		return t.Columns(
			tables.TextColumn[*MyAgreementRow]("title").Label("Agreement").Weight("bold"),
			tables.TextColumn[*MyAgreementRow]("version_no").Label("Version"),
			tables.BadgeColumn[*MyAgreementRow]("state").Label("State").Colors(map[string]string{"Accepted": "success", "To accept": "warning",
				"To sign": "warning", "Being checked": "info", "Sent back": "danger"}),
			tables.TextColumn[*MyAgreementRow]("due").Label("Accept by"),
			tables.TextColumn[*MyAgreementRow]("accepted").Label("Accepted"),
		).Actions(
			tables.Action[*MyAgreementRow]("sign").Label("Read and sign").Icon("heroicon-pencil-square").Color("success").
				Visible(func(a *MyAgreementRow) bool { return a.pending && a.link != "" }).
				URL(func(a *MyAgreementRow) string { return a.link }).RefreshOnReturn(),
			tables.Action[*MyAgreementRow]("read").Label("Read and print").Icon("heroicon-printer").
				Visible(func(a *MyAgreementRow) bool { return !a.pending && a.link != "" }).
				URL(func(a *MyAgreementRow) string { return a.link }).RefreshOnReturn(),
			tables.ViewAction[*MyAgreementRow](),
			tables.Action[*MyAgreementRow]("accept").Label("Accept").Icon("heroicon-check").Color("success").
				Visible(func(a *MyAgreementRow) bool { return a.button }).
				RequiresConfirmation().ModalHeading("Accept the agreement").
				ModalDescription("Accept only once you have read it: its text is on its page (View). Accepting records your name, the time and your IP address.").
				Handle(func(ctx context.Context, a *MyAgreementRow, _ map[string]any) error {
					fc := filament.FromContext(ctx)
					if fc == nil {
						return errNoPartner
					}
					p, err := o.PartnerOf(fc)
					if err != nil {
						return errNoPartner
					}
					info := partners.AcceptInfo{UserID: "user", UserName: actor(ctx)}
					if u := fc.User(); u != nil {
						info.UserID = u.GetAuthIdentifier()
					}
					if fc.Context != nil && fc.Request != nil {
						info.IP, info.UserAgent = fc.ClientIP(), fc.Request.UserAgent()
					}
					_, err = m.Accept(ctx, p.ID, a.ID, info)
					return pErr(err)
				}).SuccessMessage("Accepted"),
		)
	})
	res.Infolist(func(i *infolists.Infolist) *infolists.Infolist {
		facts := []infolists.Entry{
			infolists.TextEntry("title").Label("Agreement").Weight("bold"), infolists.TextEntry("version_no").Label("Version"),
			infolists.TextEntry("state").Label("State"), infolists.TextEntry("accepted").Label("Accepted"),
		}
		if m.CanSign() {
			facts = append(facts, infolists.TextEntry("how").Label("How to sign"), infolists.TextEntry("note").Label("Note"))
		}
		return i.Schema(
			infolists.Section("Agreement").Columns(3).Schema(facts...),
			infolists.Section("Text").Schema(infolists.TextEntry("text").Label("").Formatted()),
		)
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*MyAgreementRow, int, error) {
		list, err := rows(ctx)
		return pageOf(list, page, perPage), len(list), err
	})
	res.OnFind(func(ctx *filament.Context, id string) (*MyAgreementRow, error) {
		list, err := rows(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, errNoRecord
	})
	return res
}
