package panels

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/tables"
)

// TierRow is a commission tier as the admin screen lists it.
type TierRow struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Rank       int    `json:"rank"`
	BonusRate  string `json:"bonus_rate"`
	MinSales   int    `json:"min_sales"`
	MinRevenue string `json:"min_revenue"`
	Badge      string `json:"badge,omitempty"`
}

func tierRow(t *affiliates.Tier) *TierRow {
	return &TierRow{
		ID:         t.ID,
		Name:       t.Name,
		Rank:       t.Rank,
		BonusRate:  fmt.Sprintf("+%.2f%%", float64(t.BonusRate)/100),
		MinSales:   t.MinSales,
		MinRevenue: fmt.Sprintf("%.2f", float64(t.MinRevenue)/100),
		Badge:      t.Badge,
	}
}

func tiersResource(m *affiliates.Manager, o Options) *filament.BaseResource[*TierRow] {
	res := filament.NewResource[*TierRow]("affiliate-tiers").
		ModelName("Tier").PluralModelName("Tiers").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-trophy").NavigationSort(6).
		RecordID(func(r *TierRow) string { return r.ID })

	res.Table(func(t *tables.Table[*TierRow]) *tables.Table[*TierRow] {
		return t.Columns(
			tables.TextColumn[*TierRow]("name").Label("Tier").Weight("bold"),
			tables.TextColumn[*TierRow]("rank").Label("Rank"),
			tables.TextColumn[*TierRow]("bonus_rate").Label("Bonus rate"),
			tables.TextColumn[*TierRow]("min_sales").Label("Min sales"),
			tables.TextColumn[*TierRow]("min_revenue").Label("Min revenue"),
			tables.TextColumn[*TierRow]("badge").Label("Badge"),
		)
	})

	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Tier").Columns(2).Schema(
			forms.TextInput("name").Label("Name").Required(),
			forms.TextInput("rank").Label("Rank").Default("1"),
			forms.TextInput("bonus_rate_pct").Label("Bonus rate (%)").Default("0").HelperText("Extra percentage added on top of the plan rate"),
			forms.TextInput("min_sales").Label("Minimum sales").Default("0"),
			forms.TextInput("min_revenue").Label("Minimum revenue").Default("0"),
			forms.TextInput("badge").Label("Badge"),
		))
	})

	parseTier := func(id string, data map[string]any) affiliates.Tier {
		rank, _ := strconv.Atoi(strings.TrimSpace(str(data["rank"])))
		minSales, _ := strconv.Atoi(strings.TrimSpace(str(data["min_sales"])))
		pct, _ := strconv.ParseFloat(strings.TrimSpace(str(data["bonus_rate_pct"])), 64)
		rev, _ := strconv.ParseFloat(strings.TrimSpace(str(data["min_revenue"])), 64)
		return affiliates.Tier{
			ID:         id,
			Name:       str(data["name"]),
			Rank:       rank,
			BonusRate:  int(pct*100 + 0.5),
			MinSales:   minSales,
			MinRevenue: int64(rev*100 + 0.5),
			Badge:      str(data["badge"]),
		}
	}

	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		_, err := m.SaveTier(o.scoped(ctx), parseTier("", data))
		return pErr(err)
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		_, err := m.SaveTier(o.scoped(ctx), parseTier(id, data))
		return pErr(err)
	})
	res.OnDelete(func(ctx *filament.Context, id string) error {
		return pErr(m.DeleteTier(o.scoped(ctx), id))
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*TierRow, int, error) {
		list, err := m.Tiers(o.scoped(ctx))
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*TierRow, len(list))
		for i, t := range list {
			rows[i] = tierRow(t)
		}
		return rows, len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*TierRow, error) {
		t, err := m.Tier(o.scoped(ctx), id)
		if err != nil {
			return nil, err
		}
		return tierRow(t), nil
	})
	return res
}

// CampaignRow is a promotional campaign as the admin screen lists it.
type CampaignRow struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Code       string `json:"code,omitempty"`
	Active     string `json:"active"`
	Boost      string `json:"boost"`
	Window     string `json:"window,omitempty"`
}

func campaignRow(c *affiliates.Campaign) *CampaignRow {
	state := "Off"
	if c.Active {
		state = "Active"
	}
	boost := ""
	if c.Multiplier > 1 {
		boost = fmt.Sprintf("%.2gx", c.Multiplier)
	}
	if c.BonusRate > 0 {
		if boost != "" {
			boost += " + "
		}
		boost += fmt.Sprintf("%.2f%%", float64(c.BonusRate)/100)
	}
	win := ""
	if !c.StartsAt.IsZero() || !c.EndsAt.IsZero() {
		s, e := "now", "forever"
		if !c.StartsAt.IsZero() {
			s = c.StartsAt.Format("2006-01-02")
		}
		if !c.EndsAt.IsZero() {
			e = c.EndsAt.Format("2006-01-02")
		}
		win = s + " → " + e
	}
	return &CampaignRow{ID: c.ID, Name: c.Name, Code: c.Code, Active: state, Boost: boost, Window: win}
}

func campaignsResource(m *affiliates.Manager, o Options) *filament.BaseResource[*CampaignRow] {
	res := filament.NewResource[*CampaignRow]("affiliate-campaigns").
		ModelName("Campaign").PluralModelName("Campaigns").
		NavigationGroup(o.NavigationGroup).NavigationIcon("heroicon-sparkles").NavigationSort(7).
		RecordID(func(r *CampaignRow) string { return r.ID })

	res.Table(func(t *tables.Table[*CampaignRow]) *tables.Table[*CampaignRow] {
		return t.Columns(
			tables.TextColumn[*CampaignRow]("name").Label("Campaign").Weight("bold"),
			tables.TextColumn[*CampaignRow]("code").Label("Code"),
			tables.BadgeColumn[*CampaignRow]("active").Label("State").Colors(map[string]string{"Active": "success", "Off": "gray"}),
			tables.TextColumn[*CampaignRow]("boost").Label("Boost"),
			tables.TextColumn[*CampaignRow]("window").Label("Window"),
		)
	})

	res.Form(func(f *forms.Form) *forms.Form {
		return f.Schema(forms.Section("Campaign").Columns(2).Schema(
			forms.TextInput("name").Label("Name").Required(),
			forms.TextInput("code").Label("Code").HelperText("Blank: applies to all affiliate sales"),
			forms.Toggle("active").Label("Active").Default(true),
			forms.TextInput("bonus_rate_pct").Label("Bonus rate (%)").Default("0"),
			forms.TextInput("multiplier").Label("Multiplier").Default("1"),
			forms.TextInput("starts_at").Label("Starts (YYYY-MM-DD)"),
			forms.TextInput("ends_at").Label("Ends (YYYY-MM-DD)"),
		))
	})

	parseCamp := func(id string, data map[string]any) affiliates.Campaign {
		pct, _ := strconv.ParseFloat(strings.TrimSpace(str(data["bonus_rate_pct"])), 64)
		mult, _ := strconv.ParseFloat(strings.TrimSpace(str(data["multiplier"])), 64)
		var starts, ends time.Time
		if s := strings.TrimSpace(str(data["starts_at"])); s != "" {
			starts, _ = time.Parse("2006-01-02", s)
		}
		if s := strings.TrimSpace(str(data["ends_at"])); s != "" {
			if t, err := time.Parse("2006-01-02", s); err == nil {
				ends = t.Add(24*time.Hour - time.Nanosecond)
			}
		}
		active := true
		if v, ok := data["active"].(bool); ok {
			active = v
		}
		return affiliates.Campaign{
			ID:         id,
			Name:       str(data["name"]),
			Code:       str(data["code"]),
			Active:     active,
			BonusRate:  int(pct*100 + 0.5),
			Multiplier: mult,
			StartsAt:   starts,
			EndsAt:     ends,
		}
	}

	res.OnCreate(func(ctx *filament.Context, data map[string]any) error {
		_, err := m.SaveCampaign(o.scoped(ctx), parseCamp("", data))
		return pErr(err)
	})
	res.OnUpdate(func(ctx *filament.Context, id string, data map[string]any) error {
		_, err := m.SaveCampaign(o.scoped(ctx), parseCamp(id, data))
		return pErr(err)
	})
	res.OnDelete(func(ctx *filament.Context, id string) error {
		return pErr(m.DeleteCampaign(o.scoped(ctx), id))
	})
	res.OnList(func(ctx *filament.Context, _, _, _ string, _, _ int, _ map[string]string) ([]*CampaignRow, int, error) {
		list, err := m.Campaigns(o.scoped(ctx))
		if err != nil {
			return nil, 0, err
		}
		rows := make([]*CampaignRow, len(list))
		for i, c := range list {
			rows[i] = campaignRow(c)
		}
		return rows, len(rows), nil
	})
	res.OnFind(func(ctx *filament.Context, id string) (*CampaignRow, error) {
		c, err := m.Campaign(o.scoped(ctx), id)
		if err != nil {
			return nil, err
		}
		return campaignRow(c), nil
	})
	return res
}
