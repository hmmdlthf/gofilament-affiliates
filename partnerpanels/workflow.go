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

// WorkflowMapID is the id of the partner panels' workflow map
// (#/maps/workflow).
const WorkflowMapID = "workflow"

// partnerWorkflow gives a partner panel its Workflow screen: the partner's
// day-to-day work as blocks of tasks joined by arrows. It is left out when
// the app declared a map with the same id before (such as ResellerMap with a
// block of its own added), and when the partner screens are one group in a
// panel with other work (AgentOptions.NavigationGroup).
func partnerWorkflow(p *filament.Panel, o AgentOptions, m *filament.WorkflowMap) {
	if o.NavigationGroup != "" {
		return
	}
	for _, own := range p.GetWorkflowMaps() {
		if own.ID() == m.ID() {
			return
		}
	}
	p.WorkflowMap(m)
}

func newPartnerMap() *filament.WorkflowMap {
	return filament.NewWorkflowMap(WorkflowMapID).Label("Workflow").Icon("map").NavigationSort(-1)
}

// addProgram is the block every partner has: who they are to the platform.
func addProgram(m *filament.WorkflowMap, block *filament.WorkflowMapBlock, brand bool) {
	m.Block(block.Icon("identification"))
	m.Task(filament.MapScreen("partner-program", "program").Label("My program").Cell(0, 0).LeadsTo("partner-agreements"))
	agreements := filament.MapScreen("partner-agreements", "program").Label("Agreements").Cell(1, 0)
	m.Task(agreements)
	// there with AgentOptions.Team
	m.Task(filament.MapScreen(TeamSlug, "program").Label("My team").Icon("user-group").Cell(0, 1).LeadsTo(payroll.SlugPayslips))
	// there with AgentOptions.Salaries
	m.Task(filament.MapScreen(payroll.SlugPayslips, "program").Label("Pay salaries").Icon("banknotes").Cell(0, 2))
	// there with AgentOptions.Goals
	m.Task(filament.MapScreen(goals.SlugGoals, "program").Label("Goals and commission").Icon("flag").Cell(0, 3).LeadsTo(payroll.SlugPayslips))
	// there with AgentOptions.Plan
	m.Task(filament.MapScreen(planner.SlugPlan, "program").Label("Day plan").Icon("calendar-days").Cell(1, 3))
	m.Task(filament.MapScreen(planner.SlugLeave, "program").Label("Leave").Icon("sun").Cell(0, 4).LeadsTo(payroll.SlugPayslips))
	// there with AgentOptions.Training
	m.Task(filament.MapScreen(TrainingSlug, "program").Label("Training").Icon("academic-cap").Cell(1, 2))
	if brand {
		agreements.LeadsTo("partner-brand")
		m.Task(filament.MapScreen("partner-brand", "program").Label("My brand").Icon("color-swatch").Cell(1, 1))
	}
}

// marketingBlock is how new customers hear of the partner: there with
// AgentOptions.Marketing, LeadMessages and Studio.Items.
func marketingBlock(m *filament.WorkflowMap, row int) {
	m.Block(filament.MapBlock("marketing", "Marketing").At(0, row).Span(3, 1).Icon("megaphone")).
		Task(filament.MapScreen(MyPageSlug, "marketing").Label("My page").Icon("globe-alt").Cell(0, 0).LeadsTo(CampaignsSlug)).
		Task(filament.MapScreen(OwnPagesSlug, "marketing").Label("Pages from my AI").Icon("sparkles").Cell(0, 1).LeadsTo(MyPageSlug)).
		Task(filament.MapScreen(CampaignsSlug, "marketing").Label("Campaigns").Icon("megaphone").Cell(1, 0).LeadsTo(LeadsSlug)).
		Task(filament.MapScreen(leads.MessagesSlug, "marketing").Label("Messages to leads").Icon("envelope").Cell(2, 0)).
		Task(filament.MapScreen(brandstudio.SlugMarketing, "marketing").Label("Leaflets & banners").Icon("photo").Cell(3, 0))
}

// salesBlock is what the partner sells itself: there with AgentOptions.Sales
// and Devices.
func salesBlock(m *filament.WorkflowMap, row int) {
	m.Block(filament.MapBlock("sales", "My sales").At(0, row).Span(3, 1).Icon("receipt")).
		Task(filament.MapScreen(sales.SlugItems, "sales").Label("Price list").Icon("tag").Cell(0, 0).LeadsTo(sales.SlugQuotes)).
		Task(filament.MapScreen(sales.SlugQuotes, "sales").Label("Quotes").Icon("document-text").Cell(1, 0).LeadsTo(sales.SlugInvoices)).
		Task(filament.MapScreen(sales.SlugInvoices, "sales").Label("Invoices").Icon("receipt-tax").Cell(2, 0)).
		Task(filament.MapScreen(sales.SlugRepeats, "sales").Label("Repeating invoices").Icon("arrow-path").Cell(3, 0)).
		Task(filament.MapScreen(devices.SlugModels, "sales").Label("Devices in stock").Icon("cube").Cell(0, 1).LeadsTo(devices.SlugDevices)).
		Task(filament.MapScreen(devices.SlugDevices, "sales").Label("Devices").Icon("printer").Cell(1, 1))
}

// costsBlock is what the partner spends: there with AgentOptions.Costs.
func costsBlock(m *filament.WorkflowMap, row int) {
	m.Block(filament.MapBlock("costs", "My costs").At(0, row).Span(3, 1).Icon("wallet")).
		Task(filament.MapScreen(costs.SlugSuppliers, "costs").Label("Suppliers").Icon("truck").Cell(0, 0).LeadsTo(costs.SlugCosts)).
		Task(filament.MapScreen(costs.SlugCosts, "costs").Label("Costs and bills").Icon("wallet").Cell(1, 0)).
		Task(filament.MapScreen(costs.SlugRepeats, "costs").Label("Repeating costs").Icon("arrow-path").Cell(2, 0).LeadsTo(costs.SlugCosts)).
		Task(filament.MapScreen(costs.SlugClaims, "costs").Label("Costs I paid").Icon("receipt").Cell(0, 0))
}

// AgentMap is the workflow map of the agent panel: every screen by its slug.
func AgentMap() *filament.WorkflowMap {
	m := newPartnerMap().
		Block(filament.MapBlock("customers", "Customers").At(0, 0).Span(3, 1).Icon("users")).
		Block(filament.MapBlock("earnings", "Earnings").At(0, 1).Span(3, 1).Icon("banknotes")).
		// there with AgentOptions.Leads
		Task(filament.MapScreen(LeadsSlug, "customers").Label("Leads").Icon("phone").LeadsTo("referral-codes")).
		// there with AgentOptions.SalesKit
		Task(filament.MapScreen(SalesKitSlug, "customers").Label("Sales kit").Icon("presentation-chart-bar").LeadsTo("referral-codes")).
		// there with SalesKitOptions.Demos
		Task(filament.MapScreen(DemosSlug, "customers").Label("Demo shops").Icon("play").LeadsTo("referral-codes")).
		// for agents that set their own prices
		Task(filament.MapScreen("your-prices", "customers").Label("My selling prices").Icon("tag").LeadsTo("referral-codes")).
		Task(filament.MapScreen("referral-codes", "customers").Label("Referral links").LeadsTo("referred-customers")).
		Task(filament.MapScreen("referred-customers", "customers").Label("My customers").LeadsTo(CustomerOnboardingSlug)).
		Task(filament.MapScreen(CustomerOnboardingSlug, "customers").Label("Onboarding").Icon("clipboard-document-check").
			LeadsTo(HealthSlug, "partner-commissions")).
		Task(filament.MapScreen(HealthSlug, "customers").Label("Customer health").Icon("heart")).
		Task(filament.MapScreen("partner-commissions", "earnings").Label("Commissions").Cell(1, 0).LeadsTo("partner-payouts")).
		Task(filament.MapScreen("partner-payouts", "earnings").Label("Payouts").Cell(2, 0).LeadsTo("partner-statement")).
		Task(filament.MapScreen("partner-statement", "earnings").Label("Statement").Cell(2, 1)).
		Task(filament.MapScreen("partner-payout-account", "earnings").Label("Where I'm paid").Cell(0, 0))
	marketingBlock(m, 2)
	salesBlock(m, 3)
	costsBlock(m, 4)
	addProgram(m, filament.MapBlock("program", "My program").At(3, 0).Span(1, 2), false)
	return m
}

// ResellerMap is the workflow map of the reseller panel: every screen by its
// slug. A reseller sees the prices, invoices and earnings of its own billing
// mode, so tasks of different modes share a cell.
func ResellerMap() *filament.WorkflowMap {
	m := newPartnerMap().
		Block(filament.MapBlock("customers", "Customers").At(0, 0).Span(3, 1).Icon("users")).
		Block(filament.MapBlock("prices", "Prices & invoices").At(0, 1).Span(3, 1).Icon("tag")).
		Block(filament.MapBlock("earnings", "Earnings & bills").At(0, 2).Span(3, 1).Icon("banknotes")).
		// there with AgentOptions.Leads
		Task(filament.MapScreen(LeadsSlug, "customers").Label("Leads").Icon("phone").Cell(0, 1).LeadsTo("partner-customers")).
		// there with AgentOptions.SalesKit
		Task(filament.MapScreen(SalesKitSlug, "customers").Label("Sales kit").Icon("presentation-chart-bar").Cell(2, 1).LeadsTo("partner-customers")).
		// there with SalesKitOptions.Demos
		Task(filament.MapScreen(DemosSlug, "customers").Label("Demo shops").Icon("play").Cell(3, 1).LeadsTo("partner-customers")).
		// for resellers with a distributor
		Task(filament.MapScreen(DistributorNewsSlug, "customers").Label("From your distributor").Icon("megaphone").Cell(0, 2)).
		Task(filament.MapScreen(RegisteredLeadsSlug, "customers").Label("Registered leads").Icon("shield-check").Cell(3, 2)).
		Task(filament.MapScreen("customer-invitations", "customers").Label("Invite a customer").Opens(filament.MapCreate).Cell(0, 0).
			LeadsTo("partner-customers")).
		Task(filament.MapScreen("partner-customers", "customers").Label("My customers").Cell(1, 0).
			LeadsTo(CustomerOnboardingSlug, "customer-prices", "customer-invoices", "partner-commissions")).
		Task(filament.MapScreen(CustomerOnboardingSlug, "customers").Label("Onboarding").Icon("clipboard-document-check").Cell(1, 1).LeadsTo(HealthSlug)).
		Task(filament.MapScreen(HealthSlug, "customers").Label("Customer health").Icon("heart").Cell(2, 2)).
		Task(filament.MapScreen("partner-transfers", "customers").Label("Take over a customer").Cell(2, 0).
			LeadsTo("partner-customers")).
		Task(filament.MapScreen("partner-access", "customers").Label("Customer access").Cell(3, 0)).
		// there with AgentOptions.Questions
		Task(filament.MapScreen(support.InboxSlug, "customers").Label("Customer questions").Icon("chat-bubble-left-right").Cell(1, 2)).
		// the reseller sells at its own prices, the platform bills
		Task(filament.MapScreen("your-prices", "prices").Label("My selling prices").Cell(1, 0).LeadsTo("customer-prices")).
		Task(filament.MapScreen("customer-prices", "prices").Label("Customer prices").Cell(0, 0)).
		// the reseller buys from its supplier and bills its customers
		Task(filament.MapScreen("my-prices", "prices").Label("My prices").Cell(1, 0).LeadsTo("customer-invoices")).
		Task(filament.MapScreen("customer-invoices", "prices").Label("Customer invoices").Cell(0, 0)).
		Task(filament.MapScreen("partner-statements", "earnings").Label("Bills").Icon("receipt").Cell(0, 0).LeadsTo("partner-payment")).
		Task(filament.MapScreen("partner-payment", "earnings").Label("How I pay").Cell(1, 0)).
		Task(filament.MapScreen("partner-money", "earnings").Label("Money").Cell(0, 1).LeadsTo("partner-commissions")).
		Task(filament.MapScreen("partner-commissions", "earnings").Label("Earnings").Cell(0, 0).LeadsTo("partner-payouts")).
		Task(filament.MapScreen("partner-payouts", "earnings").Label("Payouts").Cell(1, 0).LeadsTo("partner-statement")).
		Task(filament.MapScreen("partner-statement", "earnings").Label("Statement").Cell(2, 0)).
		Task(filament.MapScreen(MyRewardsSlug, "earnings").Label("Extra rewards").Icon("gift").Cell(2, 1)).
		Task(filament.MapScreen("partner-payout-account", "earnings").Label("Where I'm paid").Cell(1, 1).Feeds("partner-payouts"))
	marketingBlock(m, 3)
	salesBlock(m, 4)
	costsBlock(m, 5)
	addProgram(m, filament.MapBlock("program", "My program").At(3, 0).Span(1, 2), true)
	return m
}

// DistributorMap is the workflow map of the distributor panel: every screen
// by its slug.
func DistributorMap() *filament.WorkflowMap {
	m := newPartnerMap().
		Block(filament.MapBlock("resellers", "Resellers").At(0, 0).Span(3, 1).Icon("building-storefront")).
		Block(filament.MapBlock("earnings", "Earnings & bills").At(0, 1).Span(3, 1).Icon("banknotes")).
		// there with AgentOptions.Leads
		Task(filament.MapScreen(ResellerLeadsSlug, "resellers").Label("Future resellers").Icon("building-office").LeadsTo("my-resellers")).
		Task(filament.MapScreen(LeadsSlug, "resellers").Label("Shop leads").Icon("phone").LeadsTo("my-resellers")).
		// there with AgentOptions.SalesKit
		Task(filament.MapScreen(SalesKitSlug, "resellers").Label("Sales kit").Icon("presentation-chart-bar").LeadsTo("my-resellers")).
		// there with SalesKitOptions.Demos
		Task(filament.MapScreen(DemosSlug, "resellers").Label("Demo shops").Icon("play").LeadsTo("my-resellers")).
		Task(filament.MapScreen("partner-price-lists", "resellers").Label("Price lists").LeadsTo("my-resellers")).
		Task(filament.MapScreen("my-resellers", "resellers").Label("My resellers").LeadsTo(ResellerOnboardingSlug, ResellerResultsSlug, "reseller-statements", "partner-commissions")).
		Task(filament.MapScreen(ResellerNewsSlug, "resellers").Label("Send news and material").Icon("megaphone").LeadsTo("my-resellers")).
		Task(filament.MapScreen(ResellerResultsSlug, "resellers").Label("Results and targets").Icon("chart-bar")).
		Task(filament.MapScreen(ResellerRewardsSlug, "resellers").Label("Extra rewards").Icon("gift").LeadsTo("my-resellers")).
		Task(filament.MapScreen(LeadClaimsSlug, "resellers").Label("Registered leads").Icon("shield-check")).
		Task(filament.MapScreen(HealthSlug, "resellers").Label("Customer health").Icon("heart")).
		Task(filament.MapScreen(ResellerOnboardingSlug, "resellers").Label("Onboarding").Icon("clipboard-document-check")).
		Task(filament.MapScreen("reseller-statements", "resellers").Label("Reseller statements").Icon("receipt")).
		Task(filament.MapScreen("reseller-brands", "resellers").Label("Reseller brands").Icon("color-swatch")).
		Task(filament.MapScreen("partner-commissions", "earnings").Label("Commissions").Cell(1, 0).LeadsTo("partner-payouts")).
		Task(filament.MapScreen("partner-payouts", "earnings").Label("Payouts").Cell(2, 0)).
		Task(filament.MapScreen("partner-payout-account", "earnings").Label("Where I'm paid").Cell(2, 1).Feeds("partner-payouts")).
		Task(filament.MapScreen("partner-statements", "earnings").Label("Bills").Icon("receipt").Cell(0, 0).LeadsTo("partner-payment")).
		Task(filament.MapScreen("partner-payment", "earnings").Label("How I pay").Cell(0, 1))
	marketingBlock(m, 2)
	salesBlock(m, 3)
	costsBlock(m, 4)
	addProgram(m, filament.MapBlock("program", "My program").At(3, 0).Span(1, 2), true)
	return m
}
