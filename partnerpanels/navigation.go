package partnerpanels

import (
	"github.com/golaravel/gofilament/pkg/brandstudio"
	"github.com/golaravel/gofilament/pkg/costs"
	"github.com/golaravel/gofilament/pkg/devices"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/goals"
	"github.com/golaravel/gofilament/pkg/leads"
	"github.com/golaravel/gofilament/pkg/payroll"
	"github.com/golaravel/gofilament/pkg/planner"
	"github.com/golaravel/gofilament/pkg/sales"
	"github.com/golaravel/gofilament/pkg/support"
)

// partnerMenu arranges a partner panel's side menu, unless the app has its
// own: a layout set before (Panel.NavigationLayout), or one group for every
// screen (AgentOptions.NavigationGroup). An app can also set its layout
// after Agent, Reseller or Distributor, such as ResellerMenu with a group of
// its own added; the last one counts. Screens no layout names keep their
// own group, below these.
func partnerMenu(p *filament.Panel, o AgentOptions, groups ...*filament.NavigationGroupDef) {
	wording(p)
	if o.NavigationGroup != "" || len(p.NavigationLayoutSlugs()) > 0 {
		return
	}
	p.NavigationLayout(groups...)
}

// AgentMenu is the side menu of the agent panel: every screen by its slug.
func AgentMenu() []*filament.NavigationGroupDef {
	return []*filament.NavigationGroupDef{
		dayMenu(),
		filament.NavGroup("Customers", LeadsSlug, SalesKitSlug, DemosSlug, "referral-codes", "your-prices", "referred-customers", CustomerOnboardingSlug, HealthSlug).Icon("users"),
		salesMenu(),
		costsMenu(),
		filament.NavGroup("Earnings", "partner-commissions", "partner-payouts", "partner-statement",
			"partner-payout-account").Icon("banknotes"),
		marketingMenu(),
		teamMenu(),
		filament.NavGroup("My program", "partner-program", "partner-agreements", TrainingSlug, "panel-themes").Icon("identification"),
		studioMenu(),
	}
}

// ResellerMenu is the side menu of the reseller panel: every screen by its slug.
func ResellerMenu() []*filament.NavigationGroupDef {
	return []*filament.NavigationGroupDef{
		dayMenu(),
		filament.NavGroup("Customers", LeadsSlug, SalesKitSlug, DemosSlug, DistributorNewsSlug, RegisteredLeadsSlug, "partner-customers", support.InboxSlug, CustomerOnboardingSlug, HealthSlug, "customer-invitations", "partner-transfers", "partner-access").Icon("users"),
		filament.NavGroup("Prices & invoices", "your-prices", "customer-prices", "customer-invoices", "my-prices").Icon("tag"),
		salesMenu(),
		costsMenu(),
		filament.NavGroup("Earnings & bills", "partner-commissions", "partner-payouts", "partner-statement",
			MyRewardsSlug, "partner-money", "partner-statements", "partner-payment", "partner-payout-account").Icon("banknotes"),
		marketingMenu(),
		teamMenu(),
		filament.NavGroup("My program", "partner-program", "partner-agreements", TrainingSlug, "partner-brand",
			"panel-themes", "customer-themes", "seasonal-looks").Icon("identification"),
		studioMenu(),
	}
}

// DistributorMenu is the side menu of the distributor panel: every screen by its slug.
func DistributorMenu() []*filament.NavigationGroupDef {
	return []*filament.NavigationGroupDef{
		dayMenu(),
		filament.NavGroup("Resellers", ResellerLeadsSlug, LeadsSlug, SalesKitSlug, DemosSlug, "my-resellers", ResellerOnboardingSlug, ResellerResultsSlug, ResellerRewardsSlug, LeadClaimsSlug, HealthSlug, ResellerNewsSlug, "reseller-brands", "partner-price-lists", "reseller-statements").Icon("office-building"),
		salesMenu(),
		costsMenu(),
		filament.NavGroup("Earnings & bills", "partner-commissions", "partner-payouts", "partner-statements",
			"partner-payment", "partner-payout-account").Icon("banknotes"),
		marketingMenu(),
		teamMenu(),
		filament.NavGroup("My program", "partner-program", "partner-agreements", TrainingSlug, "partner-brand",
			"panel-themes", "customer-themes", "seasonal-looks").Icon("identification"),
		studioMenu(),
	}
}

// dayMenu holds what everyone in the team uses of AgentOptions.Plan.
func dayMenu() *filament.NavigationGroupDef {
	return filament.NavGroup("My day", planner.SlugPlan, planner.SlugMine).Icon("calendar-days")
}

// teamMenu holds the screens of AgentOptions.Team, Goals, Plan and Salaries.
func teamMenu() *filament.NavigationGroupDef {
	return filament.NavGroup("My team", TeamSlug, planner.SlugLeave, goals.SlugGoals, payroll.SlugPeople, payroll.SlugPayslips, payroll.SlugAdvances, payroll.SlugDues,
		payroll.SlugPapers, payroll.SlugGratuity, goals.SlugMine, payroll.SlugMine).Icon("user-group")
}

// salesMenu holds the screens of AgentOptions.Sales and Devices.
func salesMenu() *filament.NavigationGroupDef {
	return filament.NavGroup("My sales", sales.SlugQuotes, sales.SlugInvoices, sales.SlugRepeats, sales.SlugItems, devices.SlugDevices, devices.SlugModels).Icon("receipt")
}

// costsMenu holds the screens of AgentOptions.Costs.
func costsMenu() *filament.NavigationGroupDef {
	return filament.NavGroup("My costs", costs.SlugCosts, costs.SlugRepeats, costs.SlugSuppliers, costs.SlugClaims).Icon("wallet")
}

// marketingMenu holds the screens of AgentOptions.Marketing, LeadMessages and
// Studio.Items.
func marketingMenu() *filament.NavigationGroupDef {
	return filament.NavGroup("Marketing", CampaignsSlug, MyPageSlug, OwnPagesSlug, leads.MessagesSlug, brandstudio.SlugMarketing).Icon("megaphone")
}

// studioMenu holds the screens of AgentOptions.Studio.
func studioMenu() *filament.NavigationGroupDef {
	return filament.NavGroup("Brand studio", "business-papers", "seals", "business-details").Icon("sparkles")
}
