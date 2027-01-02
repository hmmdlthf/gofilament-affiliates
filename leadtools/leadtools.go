// Package leadtools are the tools AI apps work with somebody's leads with: a
// partner's (partnerpanels) and an affiliate's (panels).
package leadtools

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/leads"
	talks "github.com/hmmdlthf/golaravel/pkg/leads"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

// Config says whose leads they are.
type Config struct {
	Leads *talks.Leads
	// Open is the list a call is about, for who is signed in, or why not.
	Open func(ctx context.Context, caller *mcp.Caller, a mcp.Args) (*filament.Context, *leads.Screens, *mcp.Result)
	// Writes is the list leads_message writes to. nil: there is no such tool.
	Writes func(ctx context.Context, caller *mcp.Caller) (*filament.Context, *leads.Screens, *mcp.Result)
	// Currency is what a lead's worth is given in.
	Currency func(ctx *filament.Context) string
	// Args are more arguments of leads_list, leads_add and leads_note, for
	// Open.
	Args map[string]mcp.Schema

	Group string
	// View, Create and Update are the permissions (mcp.Tool.Ability).
	View, Create, Update string
	Allow                func(context.Context, *mcp.Caller) bool
}

func (c Config) props(p map[string]mcp.Schema) map[string]mcp.Schema {
	for k, v := range c.Args {
		p[k] = v
	}
	return p
}

var readOnly = mcp.Annotations{ReadOnly: true, Idempotent: true}

// page reads limit (1 to 50, default 20) and cursor (a page number).
func page(a mcp.Args) (n, limit int, bad *mcp.Result) {
	n, limit = 1, 20
	if v, ok := a.Int64("limit"); ok && v > 0 {
		limit = int(min(v, 50))
	}
	if cur := a.String("cursor"); cur != "" {
		v, err := strconv.Atoi(cur)
		if err != nil || v < 1 {
			r := mcp.Error("invalid cursor; use next_cursor from the previous result, or leave it out for the first page")
			return 0, 0, &r
		}
		n = v
	}
	return n, limit, nil
}

func paging(p map[string]mcp.Schema) mcp.Schema {
	p["limit"] = mcp.Integer("How many to return, 1 to 50 (default 20)")
	p["cursor"] = mcp.String("next_cursor from the previous page")
	return mcp.Object(p)
}

func result(items []map[string]any, n, limit, total int) mcp.Result {
	if items == nil {
		items = []map[string]any{}
	}
	next := ""
	if n*limit < total {
		next = strconv.Itoa(n + 1)
	}
	return mcp.JSON(map[string]any{"items": items, "next_cursor": next, "total": total})
}

// Tools are leads_list, leads_add, leads_note and leads_message.
func Tools(c Config) []mcp.Tool {
	stageKeys, stageNames := []string{}, map[string]string{}
	for _, x := range c.Leads.Stages() {
		stageKeys, stageNames[x.Key] = append(stageKeys, x.Key), x.Label
	}
	item := func(l *talks.Lead) map[string]any {
		it := map[string]any{"id": l.ID, "name": l.Name, "contact": l.Contact, "phone": l.Phone, "email": l.Email, "place": l.Place, "business": l.Business,
			"source": l.Source, "stage": l.Stage, "stage_name": stageNames[l.Stage], "follow_up": l.NextAt, "follow_up_for": l.Next, "why_now": c.Leads.Due(l),
			"added": l.CreatedAt.Format("2006-01-02")}
		if l.Value > 0 {
			it["worth"], it["currency"] = payment.Decimal(l.Value, l.Currency), l.Currency
		}
		if l.Offer != "" {
			it["offered"] = l.Offer
		}
		if l.Reason != "" {
			it["lost_because"] = l.Reason
		}
		it["passed_on"] = l.PassedTo != ""
		if len(l.Log) > 0 {
			var log []map[string]any
			for _, e := range l.Log[:min(len(l.Log), 5)] {
				log = append(log, map[string]any{"day": e.At.Format("2006-01-02"), "what": e.What, "text": e.Text, "by": e.By})
			}
			it["last_notes"] = log
		}
		return it
	}
	refused := func(err error) (mcp.Result, error) {
		var f *talks.FieldError
		var v *forms.ValidationError
		switch {
		case errors.As(err, &f):
			return mcp.Error("Nothing was changed: " + f.Message + "."), nil
		case errors.As(err, &v):
			for _, msg := range v.Errors {
				return mcp.Error("Nothing was changed: " + msg), nil
			}
		case errors.Is(err, filament.ErrRecordNotFound), errors.Is(err, talks.ErrNotFound):
			return mcp.Error("There is no such lead.", "call leads_list for the ids"), nil
		case errors.Is(err, filament.ErrForbidden):
			return mcp.Error("You may not change leads."), nil
		}
		return mcp.Result{}, err
	}
	tools := []mcp.Tool{
		{
			Name: "leads_list", Title: "List your leads", Group: c.Group, Ability: c.View, Allow: c.Allow, Annotations: readOnly,
			Description: "Businesses that may become customers: who they are, the stage of the talks, the next follow-up and the last notes; " +
				"why_now says why someone should get back to them today. Open ones come first, the soonest follow-up at the top. " +
				"Returns {items, next_cursor, total}. Changes nothing.",
			Input: paging(c.props(map[string]mcp.Schema{
				"due":    mcp.Boolean("Only the ones to get back to now"),
				"stage":  mcp.String("Only this stage: " + strings.Join(stageKeys, ", ")),
				"search": mcp.String("Words in the name, contact, phone, email, place or kind of business"),
			})),
			Handle: func(ctx context.Context, caller *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				n, limit, bad := page(a)
				if bad != nil {
					return *bad, nil
				}
				fc, x, bad := c.Open(ctx, caller, a)
				if bad != nil {
					return *bad, nil
				}
				list, err := x.List(fc)
				if err != nil {
					return mcp.Result{}, err
				}
				q, stage, due := strings.ToLower(strings.TrimSpace(a.String("search"))), a.String("stage"), a.Bool("due")
				list = slices.DeleteFunc(list, func(l *talks.Lead) bool {
					return stage != "" && l.Stage != stage || due && c.Leads.Due(l) == "" ||
						!strings.Contains(strings.ToLower(strings.Join([]string{l.Name, l.Contact, l.Phone, l.Email, l.Place, l.Business}, " ")), q)
				})
				var items []map[string]any
				for _, l := range list[min((n-1)*limit, len(list)):min(n*limit, len(list))] {
					items = append(items, item(l))
				}
				return result(items, n, limit, len(list)), nil
			},
		},
		{
			Name: "leads_add", Title: "Add a lead", Group: c.Group, Ability: c.Create, Allow: c.Allow, Annotations: mcp.Annotations{},
			Description: "Writes down a business that may become a customer. It sends nothing to them. Refused when the phone number or email address is on the list already.",
			Input: mcp.Object(c.props(map[string]mcp.Schema{
				"name":          mcp.String("The business or person"),
				"contact":       mcp.String("Who to ask for"),
				"phone":         mcp.String("Phone number, as the user gave it"),
				"email":         mcp.String("Email address, as the user gave it"),
				"place":         mcp.String("Town or address"),
				"business":      mcp.String("Kind of business, e.g. Grocery"),
				"source":        mcp.String("How they were found, e.g. Visit, Facebook"),
				"worth":         mcp.String("What it is worth when they say yes, e.g. 5000.00, in your own currency"),
				"follow_up":     mcp.String("Day to get back to them, YYYY-MM-DD"),
				"follow_up_for": mcp.String("What for, e.g. Show the demo"),
				"note":          mcp.String("What is known about them already"),
			}), "name"),
			Summary: func(a mcp.Args) string { return "Add the lead " + a.String("name") },
			Handle: func(ctx context.Context, caller *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, x, bad := c.Open(ctx, caller, a)
				if bad != nil {
					return *bad, nil
				}
				l := talks.Lead{Name: a.String("name"), Contact: a.String("contact"), Phone: a.String("phone"), Email: a.String("email"), Place: a.String("place"),
					Business: a.String("business"), Source: a.String("source"), NextAt: a.String("follow_up"), Next: a.String("follow_up_for"),
					Log: []talks.Entry{{Text: a.String("note")}}}
				if w := strings.ReplaceAll(strings.TrimSpace(a.String("worth")), ",", ""); w != "" {
					l.Currency = c.Currency(fc)
					n, err := strconv.ParseFloat(w, 64)
					if err != nil || math.IsNaN(n) || n < 0 || n > 1e12 {
						return mcp.Error("worth is an amount, e.g. 5000.00"), nil
					}
					l.Value = int64(math.Round(n * math.Pow10(payment.Exponent(l.Currency))))
				}
				added, err := x.Add(fc, l)
				if err != nil {
					return refused(err)
				}
				return mcp.JSON(item(added)), nil
			},
		},
		{
			Name: "leads_note", Title: "Write down a talk with a lead", Group: c.Group, Ability: c.Update, Allow: c.Allow, Annotations: mcp.Annotations{},
			Description: "Writes down what was said, plans the next follow-up, or moves a lead to another stage (won: they became a customer; lost: they said no). " +
				"It sends nothing to them.",
			Input: mcp.Object(c.props(map[string]mcp.Schema{
				"id":        mcp.String("id from leads_list"),
				"what":      mcp.String("Call, Visit, Message or Note"),
				"text":      mcp.String("What was said"),
				"follow_up": mcp.String("Day to get back to them, YYYY-MM-DD"),
				"stage":     mcp.String("New stage: " + strings.Join(stageKeys, ", ")),
				"reason":    mcp.String("Why they said no, with the stage lost"),
			}), "id"),
			Summary: func(a mcp.Args) string {
				if st := a.String("stage"); st != "" {
					return "Move a lead to " + cmp.Or(stageNames[st], st)
				}
				return "Write down a talk with a lead"
			},
			Handle: func(ctx context.Context, caller *mcp.Caller, a mcp.Args) (mcp.Result, error) {
				fc, x, bad := c.Open(ctx, caller, a)
				if bad != nil {
					return *bad, nil
				}
				st := a.String("stage")
				if st != "" && stageNames[st] == "" {
					return mcp.Error("stage is one of " + strings.Join(stageKeys, ", ")), nil
				}
				if st == "" && a.String("text") == "" && a.String("what") == "" && a.String("follow_up") == "" {
					return mcp.Error("Nothing to write down: give text, follow_up or stage."), nil
				}
				l, err := x.Note(fc, a.String("id"), a.String("what"), a.String("text"), a.String("follow_up"), st, a.String("reason"))
				if err != nil {
					return refused(err)
				}
				return mcp.JSON(item(l)), nil
			},
		},
	}
	if c.Writes == nil {
		return tools
	}
	return append(tools, mcp.Tool{
		Name: "leads_message", Title: "Write one message to many leads", Group: c.Group, Ability: c.Update, Allow: c.Allow, Annotations: mcp.Annotations{},
		Description: "Writes one message to many leads. It emails those with an email address, 10 minutes later, so that the user can still stop it on the screen Messages to leads. " +
			"For those with only a phone number it prepares WhatsApp messages that the user sends one by one there. " +
			"Show the user the text and who gets it before you call this.",
		Input: mcp.Object(map[string]mcp.Schema{
			"subject":  mcp.String("Subject of the email"),
			"text":     mcp.String("The message. {customer} becomes the name of who gets it"),
			"stages":   mcp.String("Who gets it: stages, with commas between them, of " + strings.Join(stageKeys, ", ")),
			"business": mcp.String("Only this kind of business, as leads_list gives it"),
		}, "subject", "text", "stages"),
		Summary: func(a mcp.Args) string {
			return "Send \"" + a.String("subject") + "\" to the leads in: " + a.String("stages")
		},
		Handle: func(ctx context.Context, caller *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			fc, list, bad := c.Writes(ctx, caller)
			if bad != nil {
				return *bad, nil
			}
			var stages []string
			for st := range strings.SplitSeq(a.String("stages"), ",") {
				if st = strings.TrimSpace(st); st == "" {
					continue
				}
				if stageNames[st] == "" {
					return mcp.Error("stages are some of " + strings.Join(stageKeys, ", ")), nil
				}
				stages = append(stages, st)
			}
			msg, err := list.Message(fc, a.String("subject"), a.String("text"), stages, a.String("business"))
			if err != nil {
				return refused(err)
			}
			mail, hand := 0, 0
			for _, x := range msg.To {
				if x.State == talks.ToHand {
					hand++
				} else {
					mail++
				}
			}
			return mcp.JSON(map[string]any{"id": msg.ID, "emails": mail, "whatsapp_to_send_by_hand": hand}), nil
		},
	})
}
