package affiliates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ---- programs --------------------------------------------------------------------------------

// Program returns the scope's program settings: the saved ones, or the
// defaults (Saved false) before SaveProgram is first called. Reads across
// tenants (a bypass) are refused: a program belongs to one tenant.
func (m *Manager) Program(ctx context.Context) (*Program, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	list, _, err := find[Program](ctx, m, kindProgram, Filter{PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(list) > 0 {
		list[0].Saved = true
		return list[0], nil
	}
	return &Program{TenantID: t, JoinMode: JoinInvite, HoldDays: m.defHold, EarnOn: EarnOnPayment, Touch: FirstTouch, WindowDays: 30}, nil
}

// SaveProgram creates or updates the scope's program. The tenant, id and
// creation time are kept; every other field is replaced, so load the
// program, change it and save it (a Program without Terms clears them,
// and commissions held for the terms are then paid).
func (m *Manager) SaveProgram(ctx context.Context, p Program) (*Program, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	p.Currency = strings.ToUpper(strings.TrimSpace(p.Currency))
	if len(p.Currency) != 3 {
		return nil, fmt.Errorf("%w: the program needs a 3-letter currency", ErrInvalid)
	}
	p.JoinMode = pickMode(p.JoinMode)
	switch p.JoinMode {
	case JoinInvite, JoinOpen, JoinBoth:
	default:
		return nil, fmt.Errorf("%w: join mode %q", ErrInvalid, p.JoinMode)
	}
	if p.EarnOn == "" {
		p.EarnOn = EarnOnPayment
	}
	if p.EarnOn != EarnOnPayment && p.EarnOn != EarnOnBilled {
		return nil, fmt.Errorf("%w: earn on %q", ErrInvalid, p.EarnOn)
	}
	if p.Touch == "" {
		p.Touch = FirstTouch
	}
	if p.Touch != FirstTouch && p.Touch != LastTouch {
		return nil, fmt.Errorf("%w: touch %q", ErrInvalid, p.Touch)
	}
	if p.HoldDays < 0 || p.WindowDays < 0 || p.PayoutThreshold < 0 {
		return nil, fmt.Errorf("%w: hold days, window and threshold can't be negative", ErrInvalid)
	}
	switch p.Coupon.Type {
	case "":
		p.Coupon = Discount{}
	case DiscountPercent:
		if p.Coupon.Value < 0 || p.Coupon.Value > 10000 {
			return nil, fmt.Errorf("%w: a percent coupon is 0 to 10000 basis points", ErrInvalid)
		}
	case DiscountFixed:
		if p.Coupon.Value < 0 {
			return nil, fmt.Errorf("%w: the coupon can't be negative", ErrInvalid)
		}
	default:
		return nil, fmt.Errorf("%w: coupon type %q", ErrInvalid, p.Coupon.Type)
	}
	now := m.now()
	cur, err := m.Program(ctx)
	if err != nil {
		return nil, err
	}
	p.Terms = strings.TrimSpace(p.Terms)
	if !p.TermsSigning.Valid() {
		return nil, fmt.Errorf("%w: a way to sign %q", ErrInvalid, p.TermsSigning)
	}
	p.NotifyEmails = cleanEmails(p.NotifyEmails)
	if !cur.Saved {
		p.TermsVersion, p.TermsAt = 0, time.Time{}
		if p.Terms != "" {
			p.TermsVersion, p.TermsAt = 1, now
		}
		p.ID, p.TenantID, p.CreatedAt, p.UpdatedAt = newID("prog"), t, now, now
		if err := m.create(ctx, &p); err != nil {
			return nil, err
		}
		return &p, nil
	}
	return change[Program](ctx, m, kindProgram, cur.ID, func(x *Program) error {
		id, ten, created, ver := x.ID, x.TenantID, x.CreatedAt, x.Version
		// the terms' version goes up only when the text changes
		p.TermsVersion, p.TermsAt = x.TermsVersion, x.TermsAt
		if p.Terms != "" && p.Terms != x.Terms {
			p.TermsVersion, p.TermsAt = x.TermsVersion+1, now
		}
		*x = p
		x.ID, x.TenantID, x.CreatedAt, x.UpdatedAt, x.Version = id, ten, created, now, ver
		x.Saved = true
		return nil
	})
}

// cleanEmails trims, lowercases and drops empty and repeated addresses.
func cleanEmails(in []string) []string {
	var out []string
	for _, e := range in {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != "" && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

func pickMode(j JoinMode) JoinMode {
	if j == "" {
		return JoinInvite
	}
	return j
}

// hold is the program's hold period.
func (p *Program) hold() int { return p.HoldDays }

// ---- plans -----------------------------------------------------------------------------------

func (r *Rule) normalize() error {
	if r.Match == "" {
		r.Match = MatchAll
	}
	if r.Duration == "" {
		r.Duration = Lifetime
	}
	switch r.Match {
	case MatchAll:
		r.Refs = nil
	case MatchCategory, MatchProduct:
		var refs []string
		for _, x := range r.Refs {
			if x = strings.TrimSpace(x); x != "" {
				refs = append(refs, x)
			}
		}
		if len(refs) == 0 {
			return fmt.Errorf("%w: a %s rule needs refs", ErrInvalid, r.Match)
		}
		r.Refs = refs
	default:
		return fmt.Errorf("%w: match %q", ErrInvalid, r.Match)
	}
	switch r.Duration {
	case Lifetime, FirstPurchase:
		r.Months = 0
	case ForMonths:
		if r.Months <= 0 {
			return fmt.Errorf("%w: give the number of months", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: duration %q", ErrInvalid, r.Duration)
	}
	switch r.Type {
	case Percent:
		if r.Rate <= 0 || r.Rate > 10000 {
			return fmt.Errorf("%w: a percent rule's rate is 1 to 10000 basis points", ErrInvalid)
		}
		r.Amount, r.Per = 0, ""
	case Fixed:
		if r.Amount <= 0 {
			return fmt.Errorf("%w: a fixed rule needs an amount", ErrInvalid)
		}
		if r.Per == "" {
			r.Per = PerSale
		}
		if r.Per != PerSale && r.Per != PerUnit {
			return fmt.Errorf("%w: per %q", ErrInvalid, r.Per)
		}
		r.Rate = 0
	default:
		return fmt.Errorf("%w: rule type %q", ErrInvalid, r.Type)
	}
	return nil
}

// SavePlan creates a plan (empty ID) or updates one. Marking a plan Default
// unmarks the tenant's other default.
func (m *Manager) SavePlan(ctx context.Context, p Plan) (*Plan, error) {
	t, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Rules) == 0 {
		return nil, fmt.Errorf("%w: a plan needs a name and at least one rule", ErrInvalid)
	}
	p.Rules = slices.Clone(p.Rules)
	for i := range p.Rules {
		if err := p.Rules[i].normalize(); err != nil {
			return nil, err
		}
	}
	now := m.now()
	var out *Plan
	if p.ID == "" {
		p.ID, p.TenantID, p.CreatedAt, p.UpdatedAt = newID("plan"), t, now, now
		if err := m.create(ctx, &p); err != nil {
			return nil, err
		}
		out = &p
	} else {
		out, err = change[Plan](ctx, m, kindPlan, p.ID, func(x *Plan) error {
			x.Name, x.Default, x.Rules, x.UpdatedAt = p.Name, p.Default, p.Rules, now
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if out.Default {
		others, _, err := find[Plan](ctx, m, kindPlan, Filter{K1: "default"})
		if err != nil {
			return nil, err
		}
		for _, o := range others {
			if o.ID != out.ID {
				if _, err := change[Plan](ctx, m, kindPlan, o.ID, func(x *Plan) error { x.Default = false; return nil }); err != nil {
					return nil, err
				}
			}
		}
	}
	return out, nil
}

// Plan returns a plan.
func (m *Manager) Plan(ctx context.Context, id string) (*Plan, error) {
	return get[Plan](ctx, m, kindPlan, id)
}

// Plans lists the scope's plans, newest first.
func (m *Manager) Plans(ctx context.Context) ([]*Plan, error) {
	out, _, err := find[Plan](ctx, m, kindPlan, Filter{})
	return out, err
}

// DefaultPlan returns the tenant's default plan, or ErrNotFound.
func (m *Manager) DefaultPlan(ctx context.Context) (*Plan, error) {
	list, _, err := find[Plan](ctx, m, kindPlan, Filter{K1: "default", PerPage: 1})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

// planOf is the plan an affiliate earns on: their own, else the default.
func (m *Manager) planOf(ctx context.Context, a *Affiliate) (*Plan, error) {
	if a.PlanID != "" {
		p, err := m.Plan(ctx, a.PlanID)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	return m.DefaultPlan(ctx)
}

// ---- rule evaluation -------------------------------------------------------------------------

// specificity ranks how narrowly a rule matches a line: product over
// category over everything, or -1 for no match.
func (r *Rule) specificity(l SaleLine) int {
	switch r.Match {
	case MatchProduct:
		if slices.Contains(r.Refs, l.ProductRef) && l.ProductRef != "" {
			return 3
		}
		return -1
	case MatchCategory:
		if slices.Contains(r.Refs, l.CategoryRef) && l.CategoryRef != "" {
			return 2
		}
		return -1
	}
	return 1
}

// customerHistory is what the engine knows of a customer's earlier
// commissioned sales with the affiliate.
type customerHistory struct {
	// First is the time of their first commissioned sale (zero: none yet).
	First time.Time
}

// allows reports whether the rule still earns for a sale at time at.
func (r *Rule) allows(h customerHistory, at time.Time) bool {
	switch r.Duration {
	case FirstPurchase:
		return h.First.IsZero()
	case ForMonths:
		return h.First.IsZero() || at.Before(h.First.AddDate(0, r.Months, 0))
	}
	return true
}

// compute returns the commission on each line of a sale.
func (p *Plan) compute(prog *Program, s Sale, h customerHistory) []CommissionLine {
	out := make([]CommissionLine, len(s.Lines))
	for i, l := range s.Lines {
		out[i] = CommissionLine{LineRef: l.Ref, Qty: l.Qty, Net: l.Net}
		if l.Net <= 0 {
			continue
		}
		best, score := -1, -1
		for j := range p.Rules {
			r := &p.Rules[j]
			if !r.allows(h, s.At) || (r.Type == Fixed && r.Per == PerSale) {
				continue
			}
			if r.Type == Fixed && !strings.EqualFold(s.Currency, prog.Currency) {
				continue
			}
			if sc := r.specificity(l); sc > score {
				best, score = j, sc
			}
		}
		if best < 0 {
			continue
		}
		r := &p.Rules[best]
		switch r.Type {
		case Percent:
			out[i].Amount = share(l.Net, int64(r.Rate), 10000)
		case Fixed:
			out[i].Amount = int64(float64(r.Amount)*l.Qty + 0.5)
		}
	}
	// a fixed amount per sale: the most specific matching rule earns it
	// once, spread over the lines it matches by their net
	if strings.EqualFold(s.Currency, prog.Currency) {
		best, score := -1, -1
		for j := range p.Rules {
			r := &p.Rules[j]
			if r.Type != Fixed || r.Per != PerSale || !r.allows(h, s.At) {
				continue
			}
			for _, l := range s.Lines {
				if l.Net > 0 {
					if sc := r.specificity(l); sc > score {
						best, score = j, sc
					}
				}
			}
		}
		if best >= 0 {
			r := &p.Rules[best]
			var idx []int
			var total int64
			for i, l := range s.Lines {
				if l.Net > 0 && r.specificity(l) >= 0 {
					idx, total = append(idx, i), total+l.Net
				}
			}
			left, rest := r.Amount, total
			for k, i := range idx {
				part := left
				if k < len(idx)-1 {
					part = share(left, s.Lines[i].Net, rest)
				}
				out[i].Amount += part
				left -= part
				rest -= s.Lines[i].Net
			}
		}
	}
	return out
}
