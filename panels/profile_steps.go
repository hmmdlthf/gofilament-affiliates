package panels

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
)

// ProfileStepsID is the page of PortalOptions.ProfileSteps.
const ProfileStepsID = "affiliate-profile"

const bankTransfer = "bank_transfer"

// methodOptions are the ways to be paid, with the one the affiliate has now
// when it is none of them (it was free text once).
func methodOptions(m *affiliates.Manager, o PortalOptions) forms.OptionsFunc {
	return func(ctx context.Context) []forms.Option {
		methods := o.payoutMethods()
		var out []forms.Option
		for _, k := range slices.Sorted(maps.Keys(methods)) {
			out = append(out, forms.Option{Value: k, Label: methods[k]})
		}
		if fc := filament.FromContext(ctx); fc != nil {
			if a, err := me(fc, m, o.Options, false); err == nil && a.Payout.Method != "" && methods[a.Payout.Method] == "" {
				out = append(out, forms.Option{Value: a.Payout.Method, Label: a.Payout.Method})
			}
		}
		return out
	}
}

func payoutFields(m *affiliates.Manager, o PortalOptions, required bool) []forms.Component {
	account := forms.Textarea("payout_account").Label("Account details").Rows(4).Placeholder("Bank, branch, account name and account number")
	account.HelperText("For a bank transfer: your bank, branch, account name and account number.")
	return []forms.Component{forms.Select("payout_method").Label("How do you want to be paid?").Required(required).OptionsUsing(methodOptions(m, o)), account}
}

// setPayout saves how an affiliate is paid, from the payout fields that
// were sent.
func setPayout(ctx context.Context, m *affiliates.Manager, a *affiliates.Affiliate, data map[string]any) error {
	d := a.Payout
	d.Details = maps.Clone(d.Details)
	if d.Details == nil {
		d.Details = map[string]string{}
	}
	if v, ok := data["payout_method"]; ok {
		d.Method = str(v)
	}
	if v, ok := data["payout_account"]; ok {
		d.Details["account"] = str(v)
	}
	if d.Method == bankTransfer && d.Details["account"] == "" {
		return fieldErr("payout_account", fmt.Errorf("fill in the bank account to pay to"))
	}
	_, err := m.SetPayoutDetails(ctx, a.ID, d)
	return pErr(err)
}

func profileSteps(m *affiliates.Manager, o PortalOptions) *filament.SetupChecklist {
	type aff = *affiliates.Affiliate
	load := func(fn func(a aff) map[string]any) func(*filament.Context) (map[string]any, error) {
		return func(ctx *filament.Context) (map[string]any, error) {
			a, err := me(ctx, m, o.Options, false)
			if err != nil {
				return nil, err
			}
			return fn(a), nil
		}
	}
	done := func(fn func(a aff) bool) func(*filament.Context) (bool, error) {
		return func(ctx *filament.Context) (bool, error) {
			a, err := me(ctx, m, o.Options, false)
			return err == nil && fn(a), err
		}
	}
	save := func(fn func(ctx context.Context, a aff, data map[string]any) error) func(*filament.Context, map[string]any) error {
		return func(ctx *filament.Context, data map[string]any) error {
			a, err := me(ctx, m, o.Options, false)
			if err != nil {
				return err
			}
			return fn(o.scoped(ctx), a, data)
		}
	}
	profile := func(set func(p *affiliates.Profile, data map[string]any)) func(context.Context, aff, map[string]any) error {
		return func(ctx context.Context, a aff, data map[string]any) error {
			p := a.Profile
			set(&p, data)
			_, err := m.UpdateProfile(ctx, a.ID, a.Name, p)
			return pErr(err)
		}
	}
	mine := func(ctx *filament.Context) bool {
		_, err := me(ctx, m, o.Options, false)
		return err == nil
	}

	agreement := filament.NewSetupStep("agreement", "Agreement").Icon("document-text").
		Visible(func(ctx *filament.Context) bool {
			if _, err := me(ctx, m, o.Options, true); err != nil {
				return false
			}
			p, err := m.Program(o.scoped(ctx))
			return err == nil && p.TermsVersion > 0 && strings.TrimSpace(p.Terms) != ""
		}).
		Done(func(ctx *filament.Context) (bool, error) {
			a, err := me(ctx, m, o.Options, true)
			if err != nil {
				return false, err
			}
			c := o.scoped(ctx)
			if !m.NeedsTerms(c, a) {
				return true, nil
			}
			p, err := m.LastPaper(c, a.ID)
			return p != nil && p.Status == affiliates.PaperWaiting, err
		})
	if m.CanSign() {
		agreement.Description("Read the agreement and sign it: on the screen, or on paper if that is offered. Your earnings are paid once it is signed.").
			Link(func(ctx *filament.Context) (string, string, error) {
				a, err := me(ctx, m, o.Options, true)
				if err != nil {
					return "", "", err
				}
				label := "Read and sign"
				if c := o.scoped(ctx); !m.NeedsTerms(c, a) {
					label = "Read and print"
				}
				return label, m.AgreementLink(o.scoped(ctx), a), nil
			})
	} else {
		agreement.Description("Read the agreement and accept it. Your earnings are paid once you have.").
			Form(
				forms.MarkdownEditor("text").Label("Agreement").Rows(16).Disabled(),
				forms.Toggle("accept").Label("I have read the agreement and accept it"),
				forms.Hidden("version"),
			).
			Load(func(ctx *filament.Context) (map[string]any, error) {
				a, err := me(ctx, m, o.Options, true)
				if err != nil {
					return nil, err
				}
				text, v, err := m.TermsFor(o.scoped(ctx), a)
				return map[string]any{"text": text, "version": fmt.Sprint(v), "accept": !m.NeedsTerms(o.scoped(ctx), a)}, err
			}).
			Save(func(ctx *filament.Context, data map[string]any) error {
				if data["accept"] != true && str(data["accept"]) != "true" {
					return fieldErr("accept", fmt.Errorf("switch this on once you have read the agreement"))
				}
				a, err := me(ctx, m, o.Options, true)
				if err != nil {
					return err
				}
				if !m.NeedsTerms(o.scoped(ctx), a) {
					return nil
				}
				var v int
				_, _ = fmt.Sscan(str(data["version"]), &v)
				if err := acceptTerms(ctx, m, o, v); err != nil {
					return fieldErr("accept", err)
				}
				return nil
			})
	}

	return filament.NewSetupChecklist(ProfileStepsID, "Complete your profile").
		Description("We need these details to reach you and to pay you. You can change them here at any time.").
		Steps(
			filament.NewSetupStep("contact", "Phone").Icon("phone").
				Description("So that the business can reach you about your customers and payments.").
				Form(forms.TextInput("phone").Label("Phone number").Tel().Required().MaxLength(30)).
				Visible(mine).
				Load(load(func(a aff) map[string]any { return map[string]any{"phone": a.Profile.Phone} })).
				Done(done(func(a aff) bool { return a.Profile.Phone != "" })).
				Save(save(profile(func(p *affiliates.Profile, d map[string]any) { p.Phone = str(d["phone"]) }))),
			filament.NewSetupStep("address", "Address").Icon("map-pin").
				Description("It is printed on your agreement.").
				Form(
					forms.Textarea("address").Label("Address").Rows(3).Required(),
					forms.TextInput("country").Label("Country").MaxLength(60),
				).
				Visible(mine).
				Load(load(func(a aff) map[string]any {
					return map[string]any{"address": a.Profile.Address, "country": a.Profile.Country}
				})).
				Done(done(func(a aff) bool { return a.Profile.Address != "" })).
				Save(save(profile(func(p *affiliates.Profile, d map[string]any) {
					p.Address, p.Country = str(d["address"]), str(d["country"])
				}))),
			filament.NewSetupStep("payout", "How you are paid").Icon("banknotes").
				Description("The business pays what you are owed this way.").
				Form(payoutFields(m, o, true)...).
				Visible(mine).
				Load(load(func(a aff) map[string]any {
					return map[string]any{"payout_method": a.Payout.Method, "payout_account": a.Payout.Details["account"]}
				})).
				Done(done(func(a aff) bool {
					return a.Payout.AccountID != "" || (a.Payout.Method != "" && (a.Payout.Method != bankTransfer || a.Payout.Details["account"] != ""))
				})).
				Save(save(func(ctx context.Context, a aff, data map[string]any) error { return setPayout(ctx, m, a, data) })),
			agreement,
		)
}
