package affiliates

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// SaveTier creates or updates a commission tier.
func (m *Manager) SaveTier(ctx context.Context, t Tier) (*Tier, error) {
	ten, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" {
		return nil, fmt.Errorf("%w: tier name is required", ErrInvalid)
	}
	if t.BonusRate < 0 || t.MinSales < 0 || t.MinRevenue < 0 {
		return nil, fmt.Errorf("%w: tier thresholds and bonus rate cannot be negative", ErrInvalid)
	}
	now := m.now()
	if t.ID == "" {
		t.ID, t.TenantID, t.CreatedAt, t.UpdatedAt = newID("tier"), ten, now, now
		if err := m.create(ctx, &t); err != nil {
			return nil, err
		}
		return &t, nil
	}
	return change[Tier](ctx, m, kindTier, t.ID, func(cur *Tier) error {
		cur.Name, cur.Rank, cur.BonusRate = t.Name, t.Rank, t.BonusRate
		cur.MinSales, cur.MinRevenue, cur.Badge = t.MinSales, t.MinRevenue, strings.TrimSpace(t.Badge)
		cur.UpdatedAt = now
		return nil
	})
}

// Tier returns one tier by ID.
func (m *Manager) Tier(ctx context.Context, id string) (*Tier, error) {
	return get[Tier](ctx, m, kindTier, id)
}

// Tiers returns all non-archived tiers for the tenant ordered by Rank ascending.
func (m *Manager) Tiers(ctx context.Context) ([]*Tier, error) {
	list, _, err := find[Tier](ctx, m, kindTier, Filter{PerPage: 200})
	if err != nil {
		return nil, err
	}
	out := make([]*Tier, 0, len(list))
	for _, t := range list {
		if !t.Archived {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank < out[j].Rank
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

// DeleteTier archives a tier so it is no longer listed or evaluated.
func (m *Manager) DeleteTier(ctx context.Context, id string) error {
	_, err := change[Tier](ctx, m, kindTier, id, func(cur *Tier) error {
		cur.Archived = true
		cur.UpdatedAt = m.now()
		return nil
	})
	return err
}

// EvaluateTiers checks each active affiliate's non-voided sales count and
// revenue against the workspace's tiers and updates TierID/TierName to the
// highest qualifying tier. Returns the number of affiliates updated.
func (m *Manager) EvaluateTiers(ctx context.Context) (int, error) {
	if _, err := writeTenant(ctx); err != nil {
		return 0, err
	}
	tiers, err := m.Tiers(ctx)
	if err != nil || len(tiers) == 0 {
		return 0, err
	}
	affs, _, err := find[Affiliate](ctx, m, kindAffiliate, Filter{K2: string(Active), PerPage: 1000})
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, a := range affs {
		comms, _, err := find[Commission](ctx, m, kindCommission, Filter{K1: a.ID, PerPage: 2000})
		if err != nil {
			return updated, err
		}
		var sales int
		var rev int64
		for _, c := range comms {
			if c.Status == CommissionVoided {
				continue
			}
			sales++
			rev += c.Base
		}
		var best *Tier
		for _, t := range tiers {
			if sales >= t.MinSales && rev >= t.MinRevenue {
				if best == nil || t.Rank >= best.Rank {
					best = t
				}
			}
		}
		wantID, wantName := "", ""
		if best != nil {
			wantID, wantName = best.ID, best.Name
		}
		if a.TierID == wantID && a.TierName == wantName {
			continue
		}
		now := m.now()
		if _, err := change[Affiliate](ctx, m, kindAffiliate, a.ID, func(cur *Affiliate) error {
			cur.TierID, cur.TierName, cur.UpdatedAt = wantID, wantName, now
			return nil
		}); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

// SaveCampaign creates or updates a promotional campaign.
func (m *Manager) SaveCampaign(ctx context.Context, c Campaign) (*Campaign, error) {
	ten, err := writeTenant(ctx)
	if err != nil {
		return nil, err
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return nil, fmt.Errorf("%w: campaign name is required", ErrInvalid)
	}
	if c.BonusRate < 0 || c.Multiplier < 0 {
		return nil, fmt.Errorf("%w: campaign boost cannot be negative", ErrInvalid)
	}
	if !c.StartsAt.IsZero() && !c.EndsAt.IsZero() && c.EndsAt.Before(c.StartsAt) {
		return nil, fmt.Errorf("%w: campaign end must be after start", ErrInvalid)
	}
	c.Code = strings.ToUpper(strings.TrimSpace(c.Code))
	now := m.now()
	if c.ID == "" {
		c.ID, c.TenantID, c.CreatedAt, c.UpdatedAt = newID("camp"), ten, now, now
		if err := m.create(ctx, &c); err != nil {
			return nil, err
		}
		return &c, nil
	}
	return change[Campaign](ctx, m, kindCampaign, c.ID, func(cur *Campaign) error {
		cur.Name, cur.Code, cur.Active = c.Name, c.Code, c.Active
		cur.StartsAt, cur.EndsAt = c.StartsAt, c.EndsAt
		cur.BonusRate, cur.Multiplier = c.BonusRate, c.Multiplier
		cur.UpdatedAt = now
		return nil
	})
}

// Campaign returns one campaign by ID.
func (m *Manager) Campaign(ctx context.Context, id string) (*Campaign, error) {
	return get[Campaign](ctx, m, kindCampaign, id)
}

// Campaigns returns all non-archived campaigns for the tenant.
func (m *Manager) Campaigns(ctx context.Context) ([]*Campaign, error) {
	list, _, err := find[Campaign](ctx, m, kindCampaign, Filter{PerPage: 200})
	if err != nil {
		return nil, err
	}
	out := make([]*Campaign, 0, len(list))
	for _, c := range list {
		if !c.Archived {
			out = append(out, c)
		}
	}
	return out, nil
}

// DeleteCampaign archives a campaign so it is no longer listed or applied.
func (m *Manager) DeleteCampaign(ctx context.Context, id string) error {
	_, err := change[Campaign](ctx, m, kindCampaign, id, func(cur *Campaign) error {
		cur.Archived = true
		cur.Active = false
		cur.UpdatedAt = m.now()
		return nil
	})
	return err
}

// ActiveCampaigns returns active campaigns matching at and code (or all codes
// when c.Code is empty).
func (m *Manager) ActiveCampaigns(ctx context.Context, at time.Time, code string) ([]*Campaign, error) {
	list, err := m.Campaigns(ctx)
	if err != nil {
		return nil, err
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	var out []*Campaign
	for _, c := range list {
		if !c.Active {
			continue
		}
		if !c.StartsAt.IsZero() && at.Before(c.StartsAt) {
			continue
		}
		if !c.EndsAt.IsZero() && at.After(c.EndsAt) {
			continue
		}
		if c.Code != "" && !strings.EqualFold(c.Code, code) {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}
