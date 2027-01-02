// Package panels has the GoFilament screens of the affiliate engine:
// Admin for the business that runs the program, and (next) Portal for its
// affiliates.
package panels

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/hmmdlthf/golaravel/pkg/ai"
	"github.com/hmmdlthf/golaravel/pkg/payment"
)

const timeLayout = "2006-01-02"

// Options configure the screens.
type Options struct {
	// TenantOf is the tenant whose program the request is for; default the
	// panel's tenant (ctx.Tenant()), which is "" for a panel without
	// tenancy (the app's own program).
	TenantOf func(ctx *filament.Context) string
	// NavigationGroup of the screens; default "Affiliates".
	NavigationGroup string
	// Can authorizes row actions ("approve", "reject", "suspend", "reactivate",
	// "terminate", "release", "clawback", "off", "on", "countersign",
	// "confirm_paper", "return_paper"). Default: all allowed.
	Can func(ctx *filament.Context, action string) bool
	// RefOptions provides selectable product/category refs for the Plans rule
	// form. When nil, staff type comma-separated refs.
	RefOptions func(ctx context.Context) []forms.Option
	// PayoutMethods overrides the manual payout method select options
	// (default: cash, bank_transfer, credit).
	PayoutMethods map[string]string
	// PayoutAccounts optionally provides a select of accounts for manual payouts.
	PayoutAccounts func(ctx context.Context) []forms.Option
	// Currency is the one a program starts with when staff write the
	// agreement before they saved the Program settings. Without it they are
	// asked to fill those in first.
	Currency func(ctx context.Context) string
	// AIPermission is the permission the admin screens' AI tools stand
	// for (mcp.Tool.Ability); default "affiliates.view".
	AIPermission string
	// AIChangePermission is the one for affiliate_news_send, which needs
	// Toolkit. "" (default): there is no such tool.
	AIChangePermission string
	// Toolkit is what affiliates work with besides their codes: leads, a day
	// plan, their own page, lessons, news, rewards and a weekly summary. Give
	// the same one to Admin, which gets Results, News and material, Extra
	// rewards, Lessons and What affiliates can use. nil: none of it. Can is
	// also asked about "news", "rewards" and "page" then.
	Toolkit *Toolkit
	// AI changes the agreement's text on request ("Change with AI").
	// Optional: without it staff can copy a prompt for an AI app of theirs.
	AI ai.Provider
}

func (o Options) allow(ctx context.Context, action string) bool {
	if o.Can == nil {
		return true
	}
	fc := filament.FromContext(ctx)
	if fc == nil {
		return false
	}
	return o.Can(fc, action)
}

func (o Options) payoutMethods() map[string]string {
	if len(o.PayoutMethods) > 0 {
		return o.PayoutMethods
	}
	return map[string]string{
		"cash":          "Cash",
		"bank_transfer": "Bank transfer",
		"credit":        "Customer credit",
	}
}

// methodLabel is a payout method in words.
func (o Options) methodLabel(method string) string {
	if l := o.payoutMethods()[method]; l != "" {
		return l
	}
	return method
}

var errNoRecord = errors.New("record not found")

func (o Options) withDefaults() Options {
	if o.TenantOf == nil {
		o.TenantOf = func(ctx *filament.Context) string { return ctx.Tenant() }
	}
	if o.NavigationGroup == "" {
		o.NavigationGroup = "Affiliates"
	}
	if o.AIPermission == "" {
		o.AIPermission = "affiliates.view"
	}
	return o
}

// scoped is the request's context in its tenant's scope.
func (o Options) scoped(ctx *filament.Context) context.Context {
	return affiliates.ForTenant(ctx.GoContext(), o.TenantOf(ctx))
}

// scopedGo scopes a handler's context.Context (actions run with one).
func (o Options) scopedGo(ctx context.Context) context.Context {
	if fc := filament.FromContext(ctx); fc != nil {
		return o.scoped(fc)
	}
	return ctx
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func actor(ctx context.Context) string {
	if fc := filament.FromContext(ctx); fc != nil && fc.User() != nil {
		if u, ok := fc.User().(interface{ GetEmail() string }); ok && u.GetEmail() != "" {
			return u.GetEmail()
		}
		return fc.User().GetAuthIdentifier()
	}
	return "staff"
}

// pErr turns an engine error into a message for the screen.
func pErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, p := range []string{"affiliates: invalid: ", "affiliates: not allowed in this status: ", "affiliates: not enabled: ",
		"affiliates: already exists: ", "affiliates: balance too low: ", "affiliates: ", "ledger: "} {
		msg = strings.TrimPrefix(msg, p)
	}
	return fmt.Errorf("%s", msg)
}

func fieldErr(field string, err error) error {
	return &forms.ValidationError{Errors: map[string]string{field: pErr(err).Error()}}
}

func day(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(timeLayout)
}

func moneyList(by map[string]int64) string {
	curs := make([]string, 0, len(by))
	for c := range by {
		curs = append(curs, c)
	}
	sort.Strings(curs)
	var parts []string
	for _, c := range curs {
		parts = append(parts, payment.FormatMoney(by[c], c))
	}
	if len(parts) == 0 {
		return "–"
	}
	return strings.Join(parts, " · ")
}

// amount reads "12.50" as minor units.
func amount(v any) (int64, error) {
	s := strings.ReplaceAll(str(v), ",", "")
	if s == "" {
		return 0, fmt.Errorf("enter an amount")
	}
	var whole, frac int64
	parts := strings.SplitN(s, ".", 2)
	if _, err := fmt.Sscanf(parts[0], "%d", &whole); err != nil || whole < 0 {
		return 0, fmt.Errorf("%q is not an amount", s)
	}
	if len(parts) == 2 {
		f := (parts[1] + "00")[:2]
		if _, err := fmt.Sscanf(f, "%d", &frac); err != nil {
			return 0, fmt.Errorf("%q is not an amount", s)
		}
	}
	return whole*100 + frac, nil
}

func pageOf[T any](rows []T, page, perPage int) []T {
	if perPage <= 0 {
		return rows
	}
	if page < 1 {
		page = 1
	}
	from := (page - 1) * perPage
	if from >= len(rows) {
		return nil
	}
	return rows[from:min(from+perPage, len(rows))]
}
