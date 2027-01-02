package panels

import (
	"context"
	"fmt"
	"strings"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
)

// InvitationRow is an invitation as the screen lists it.
type InvitationRow struct {
	ID      string `json:"id"`
	Email   string `json:"email"`
	Name    string `json:"name,omitempty"`
	Plan    string `json:"plan,omitempty"`
	Note    string `json:"note,omitempty"`
	State   string `json:"state"`
	Expires string `json:"expires"`
	Sent    string `json:"sent"`
	// Link is the join link while it works, for who may invite.
	Link  string `json:"link,omitempty"`
	state affiliates.InviteStatus
}

var inviteColors = map[string]string{"Pending": "warning", "Accepted": "success", "Revoked": "gray", "Expired": "danger"}

// invitationsResource lists invitations: resend (new link, new expiry)
// or cancel the ones not used, and the link to copy for when the email
// doesn't arrive.
func invitationsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*InvitationRow] {
	res := filament.NewResource[*InvitationRow]("affiliate-invitations").
		ModelName("Invitation").PluralModelName("Invitations").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-envelope").NavigationSort(2).
		RecordID(func(r *InvitationRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false })
	readOnlyList(res)
	open := func(r *InvitationRow) bool {
		return r.state == affiliates.InvitePending || r.state == affiliates.InviteExpired
	}
	res.Table(func(t *tables.Table[*InvitationRow]) *tables.Table[*InvitationRow] {
		return t.Columns(
			tables.TextColumn[*InvitationRow]("email").Label("Email").Weight("bold"),
			tables.TextColumn[*InvitationRow]("name").Label("Name"),
			tables.TextColumn[*InvitationRow]("plan").Label("Plan"),
			tables.BadgeColumn[*InvitationRow]("state").Label("State").Colors(inviteColors),
			tables.TextColumn[*InvitationRow]("expires").Label("Expires"),
			tables.TextColumn[*InvitationRow]("sent").Label("Sent"),
			tables.TextColumn[*InvitationRow]("link").Label("Invitation link").Limit(40).Copyable(),
		).Actions(
			tables.Action[*InvitationRow]("resend").Label("Resend").Icon("heroicon-arrow-path").Visible(open).
				Authorize(func(ctx context.Context, _ *InvitationRow) bool { return o.allow(ctx, "invite") }).
				Handle(func(ctx context.Context, r *InvitationRow, _ map[string]any) error {
					_, _, err := m.ResendInvite(o.scopedGo(ctx), r.ID, actor(ctx))
					return pErr(err)
				}).SuccessMessage("Sent again"),
			tables.Action[*InvitationRow]("cancel").Label("Cancel").Icon("heroicon-x-mark").Color("danger").Visible(open).
				RequiresConfirmation().
				Authorize(func(ctx context.Context, _ *InvitationRow) bool { return o.allow(ctx, "invite") }).
				Handle(func(ctx context.Context, r *InvitationRow, _ map[string]any) error {
					_, err := m.RevokeInvite(o.scopedGo(ctx), r.ID)
					return pErr(err)
				}).SuccessMessage("Cancelled"),
		)
	})
	plans := func(ctx context.Context) map[string]string {
		out := map[string]string{}
		if list, err := m.Plans(ctx); err == nil {
			for _, p := range list {
				out[p.ID] = p.Name
			}
		}
		return out
	}
	row := func(ctx *filament.Context, i *affiliates.Invite, names map[string]string) *InvitationRow {
		st := i.State(m.Now())
		r := &InvitationRow{ID: i.ID, Email: i.Email, Name: i.Name, Plan: names[i.PlanID], Note: i.Note, State: titleOf(string(st)),
			Expires: i.ExpiresAt.Format("2 Jan 2006"), Sent: i.CreatedAt.Format("2 Jan 2006"), state: st}
		if st == affiliates.InvitePending && (o.Can == nil || o.Can(ctx, "invite")) {
			r.Link = m.InviteLink(i)
		}
		return r
	}
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*InvitationRow, int, error) {
		c := o.scoped(ctx)
		list, n, err := m.Invites(c, "", page, perPage)
		if err != nil {
			return nil, 0, err
		}
		names := plans(c)
		out := make([]*InvitationRow, len(list))
		for k, i := range list {
			out[k] = row(ctx, i, names)
		}
		return out, n, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*InvitationRow, error) {
		c := o.scoped(ctx)
		list, _, err := m.Invites(c, "", 1, 500)
		if err != nil {
			return nil, err
		}
		for _, i := range list {
			if i.ID == id {
				return row(ctx, i, plans(c)), nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})
	return res
}

// AttentionRow is something staff should look at.
type AttentionRow struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
	Text  string `json:"text"`
	Since string `json:"since"`
}

var attentionKinds = map[string]string{"application": "Application", "invite_expiring": "Invitation expiring", "terms": "Terms",
	"payout": "Payout details", "no_plan": "Commission plan"}

// attentionResource is the "Needs attention" list.
func attentionResource(m *affiliates.Manager, o Options) *filament.BaseResource[*AttentionRow] {
	res := filament.NewResource[*AttentionRow]("affiliate-attention").
		ModelName("Needs attention").PluralModelName("Needs attention").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-bell-alert").NavigationSort(0).
		RecordID(func(r *AttentionRow) string { return r.ID }).
		CanCreate(func(*filament.Context) bool { return false })
	readOnlyList(res)
	res.Table(func(t *tables.Table[*AttentionRow]) *tables.Table[*AttentionRow] {
		return t.Columns(
			tables.BadgeColumn[*AttentionRow]("kind").Label("What"),
			tables.TextColumn[*AttentionRow]("name").Label("Name").Weight("bold"),
			tables.TextColumn[*AttentionRow]("email").Label("Email"),
			tables.TextColumn[*AttentionRow]("text").Label("Details"),
			tables.TextColumn[*AttentionRow]("since").Label("Since"),
		)
	})
	list := func(ctx *filament.Context) ([]*AttentionRow, error) {
		items, err := m.NeedsAttention(o.scoped(ctx))
		if err != nil {
			return nil, err
		}
		out := make([]*AttentionRow, len(items))
		for k, a := range items {
			out[k] = &AttentionRow{ID: a.Kind + "~" + a.AffiliateID + a.InviteID, Kind: attentionKinds[a.Kind], Name: a.Name, Email: a.Email,
				Text: a.Text, Since: a.Since.Format("2 Jan 2006")}
		}
		return out, nil
	}
	res.OnList(func(ctx *filament.Context, _, _, _ string, page, perPage int, _ map[string]string) ([]*AttentionRow, int, error) {
		rows, err := list(ctx)
		if err != nil {
			return nil, 0, err
		}
		return pageOf(rows, page, perPage), len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*AttentionRow, error) {
		rows, err := list(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})
	return res
}

// timelineText is an affiliate's timeline, a line each.
func timelineText(ctx context.Context, m *affiliates.Manager, id string) string {
	lines, err := m.Timeline(ctx, id)
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.At.Format("2 Jan 2006") + "  " + l.Text)
		if l.By != "" && l.By != "invitation" && l.By != "applicant" {
			b.WriteString(" (" + l.By + ")")
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

// ---- portal ----------------------------------------------------------------------------------

// StepRow is a getting-started step.
type StepRow struct {
	ID    string `json:"id"`
	Step  string `json:"step"`
	State string `json:"state"`
}

// myGettingStarted is the affiliate's checklist.
func myGettingStarted(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*StepRow] {
	res := filament.NewResource[*StepRow]("getting-started").
		ModelName("Getting started").PluralModelName("Getting started").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-rocket-launch").NavigationSort(-2).
		RecordID(func(r *StepRow) string { return r.ID })
	ownOnly(res)
	res.Table(func(t *tables.Table[*StepRow]) *tables.Table[*StepRow] {
		return t.Columns(
			tables.TextColumn[*StepRow]("step").Label("Step").Weight("bold"),
			tables.BadgeColumn[*StepRow]("state").Label("").Colors(map[string]string{"✓ Done": "success", "To do": "warning"}),
		)
	})
	list := func(ctx *filament.Context) ([]*StepRow, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, nil
		}
		steps, err := m.Steps(o.scoped(ctx), a.ID)
		if err != nil {
			return nil, err
		}
		out := make([]*StepRow, len(steps))
		for k, s := range steps {
			out[k] = &StepRow{ID: s.Key, Step: s.Label, State: "To do"}
			if s.Done {
				out[k].State = "✓ Done"
			}
		}
		return out, nil
	}
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*StepRow, int, error) {
		rows, err := list(ctx)
		return rows, len(rows), err
	})
	res.OnFind(func(ctx *filament.Context, id string) (*StepRow, error) {
		rows, _ := list(ctx)
		for _, r := range rows {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, fmt.Errorf("record not found")
	})
	return res
}

// TermsRow is the program's terms as the affiliate reads them.
type TermsRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	State    string `json:"state"`
	Accepted string `json:"accepted,omitempty"`
	version  int
	needs    bool
}

// myTerms shows the terms and takes the affiliate's acceptance.
func myTerms(m *affiliates.Manager, o PortalOptions) *filament.BaseResource[*TermsRow] {
	res := filament.NewResource[*TermsRow]("terms").
		ModelName("Terms").PluralModelName("Terms").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-document-check").NavigationSort(-1).
		RecordID(func(r *TermsRow) string { return r.ID })
	ownOnly(res)
	load := func(ctx *filament.Context) (*TermsRow, error) {
		a, err := me(ctx, m, o.Options, true)
		if err != nil {
			return nil, err
		}
		c := o.scoped(ctx)
		text, v, err := m.TermsFor(c, a)
		if err != nil || v == 0 {
			return nil, err
		}
		r := &TermsRow{ID: fmt.Sprintf("v%d", v), Title: fmt.Sprintf("Affiliate terms, version %d", v), Text: text, version: v,
			needs: m.NeedsTerms(c, a), State: "Accepted"}
		if r.needs {
			r.State = "Please read and accept"
		}
		if !a.TermsAcceptedAt.IsZero() {
			r.Accepted = a.TermsAcceptedAt.Format("2 Jan 2006")
		}
		return r, nil
	}
	res.Table(func(t *tables.Table[*TermsRow]) *tables.Table[*TermsRow] {
		return t.Columns(
			tables.TextColumn[*TermsRow]("title").Label("Terms").Weight("bold"),
			tables.BadgeColumn[*TermsRow]("state").Label("").Colors(map[string]string{"Accepted": "success", "Please read and accept": "warning"}),
			tables.TextColumn[*TermsRow]("accepted").Label("Accepted on"),
		).Actions(
			tables.ViewAction[*TermsRow](),
			tables.Action[*TermsRow]("accept").Label("I accept").Icon("heroicon-check").Color("success").
				Visible(func(r *TermsRow) bool { return r.needs }).
				ModalHeading("Accept the terms").ModalDescription("Accepting records your name, the time, your IP address and browser with a copy of these terms.").
				RequiresConfirmation().
				Handle(func(ctx context.Context, r *TermsRow, _ map[string]any) error {
					fc := filament.FromContext(ctx)
					if fc == nil || fc.User() == nil {
						return errNotAffiliate
					}
					ip, ua := "", ""
					if fc.Context != nil && fc.Request != nil {
						ip, ua = fc.ClientIP(), fc.Request.UserAgent()
					}
					_, err := m.AcceptTerms(o.scoped(fc), fc.User().GetAuthIdentifier(), r.version, ip, ua)
					return pErr(err)
				}).SuccessMessage("Thank you. Your earnings will be paid as they fall due."),
		)
	})
	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.MarkdownEditor("text").Label("Terms").Disabled())
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*TermsRow, int, error) {
		r, err := load(ctx)
		if err != nil || r == nil {
			return nil, 0, nil
		}
		return []*TermsRow{r}, 1, nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TermsRow, error) {
		r, err := load(ctx)
		if err != nil || r == nil || r.ID != id {
			return nil, fmt.Errorf("record not found")
		}
		return r, nil
	})
	return res
}
