# Changelog

All notable changes to **gofilament-affiliates** are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.0.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Fixed
- The portal's sign-in screen offers sign-up only while the program takes applications.

### Changed
- `PortalResources.SalesKit` is now in `PortalResources.Toolkit`, and `panels.KitRow` is gone: the sales kit is gofilament's
  `pkg/saleskit`. Its slug stays `my-sales-kit`, and a text asset can have `{name}` too.

### Added
- **A toolkit for affiliates** (`panels.NewToolkit`, `panels.Options.Toolkit`): what partners already had. In the portal: leads
  with follow-ups, one message to many leads, a day plan, their own page with a link for each post or leaflet, their own messages
  in the sales kit, training, news, extra rewards, and a weekly email. In the back office: *Results* month by month, *News and
  material* with who opened it, *Extra rewards*, *Lessons*, and *What affiliates can use*, where a business switches each tool on
  or off. With AI tools for both. Without the option nothing changes but the sales kit. See [README](README.md#toolkit).
- New in the engine: `SendNews`, `OfferReward`, `CountRewards`, `Results`, `Tools`, `SaveLesson`, and the events
  `affiliates.news.sent`, `affiliates.reward.*` and `affiliates.customer.linked`. No new tables.
- News, rewards and the weekly summary of partners and affiliates are one part: the package `bulletin`. The AI tools for leads
  are in `leadtools`. Nothing changed for partners.
- **Affiliates sign an agreement.** With `affiliates.Options.Signing` they read, print and sign the program's terms on a page of
  its own, on the screen or on paper (photos or a scan, which staff check in *Signed papers*). `Program.TermsSigning` allows
  both, or only one. Without it the *I accept* button stays. New: `SignTerms`, `AgreementLink`, `Papers`, `ConfirmPaper`,
  `ReturnPaper`, `Countersign`, `AllAcceptances`, `TenantOf`, and the events `affiliates.terms.paper_sent` and `.paper_returned`. With
  the page, `AcceptTerms` is refused.
- **A screen to write the agreement** (*Agreement*, moved out of *Program settings*), with a ready text to start from
  (`StarterTerms`), and *Signed agreements* with a countersignature. Nothing is asked of affiliates before it is saved.
  `panels.Options.Currency` lets it be written before the Program settings were ever saved.
- `SendReminders` takes the events to send, for an app that sends only some of them.
- More names for the terms (`TermsVariables`), and the app's own (`Options.TermsVars`).
- **"Complete your profile"** for affiliates (`panels.PortalOptions.ProfileSteps`): phone, address, how they are paid and the
  agreement, one step at a time, in place of the *Getting started* list. `Profile.Address` is new.
- An affiliate's page shows staff their address and how they want to be paid.
- **The Invitations screen shows each open invitation's link**, to copy and send yourself when the email doesn't arrive. Only
  those who may invite see it.
- **No agreement is signed with a gap in it.** `Options.AgreementMissing` names the variables an app has no value for yet, such as
  its own registered name. An agreement that uses one can be read but not signed, and staff see what to fill in.
- **Agreements that are signed.** Partners read and print the agreement on a page of its own, and sign it on the screen (drawn
  or typed) or on paper with photos or a scan, which staff check in the new screen *Signed papers*. A version's
  `Agreement.Signing` rule allows both, or only one of them; without a rule an *Accept* button is enough, as before. Staff
  countersign with a signature too. New: `Options.Signing`, `SignAgreement`, `Papers`, `ConfirmPaper`, `ReturnPaper`,
  `CountersignWith`, and the events `partners.agreement.paper_sent` and `.paper_returned`. Call `Manager.Routes` as before.
- **An agreement for each plan**: also for a way of billing (`Agreement.Mode`) and a commission program
  (`Agreement.ProgramID`). *Edit* on the newest version saves the next one, and a new one can start from an existing text.
- **Changing agreements with AI** (`Options.AgreementAI`), or with a prompt for the person's own AI.
- More variables for full agreements, and the app's own (`Options.AgreementVars`). Agreements show headings and bold words
  instead of # and stars.
- **A business's own resellers and distributors** (`partners.Options.Trade` and `Scope`): each tenant of your app can have
  them, with the same applications, invitations, levels, discounts and agreements. They buy its products at a discount.
  Screens: `partnerpanels.TradeAdmin` and `TradePortal`. See [docs/partners.md](docs/partners.md#12a-a-businesss-own-resellers-trade).
- **A start screen** (`panels.Start`) for a business whose affiliate programs are off, with a button that turns them on.
- An invitation link that isn't one no longer opens the application form of a program that is by invitation only.
- **Links on each tenant's own site** (`affiliates.Options.SiteURL`): referral links and QR codes, the sales kit's link,
  invitations, `?to=` and the landing page use the tenant's host instead of `BaseURL`. Without it nothing changes. New:
  `CodeLink`, `SignInURL`, `JoinURL`. `ReferralLink` and `InviteURL` stay on `BaseURL`; use `CodeLink` and `InviteLink`.
- **A warning when there is no commission plan**: on the dashboard (`AdminResources.PlanWarning`) and in *Needs attention*,
  while affiliates or invitations have no plan and none is the default. New: `Manager.MissingPlan`, attention kind `no_plan`.
- *Program settings* lists where affiliates sign in and, while the program is open, the application page, to copy.
- **Looks for partners' pages, and pages made with their own AI** (`MarketingOptions.Pages`): looks, parts, photos and a
  language on *My page*, the screen *Pages from my AI* with prompts to copy, the page at the front of the partner's own domain
  (`Marketing.Front`), and `Marketing.Review` for your staff to take a page down. An AI app that a partner connected can put a
  draft in place (`own_pages_draft`); the partner publishes it. See [docs/partners.md](docs/partners.md#campaigns-and-the-partners-page).
- **Devices** (`AgentOptions.Devices`, gofilament's `pkg/devices`) for resellers and distributors: printers, scanners and
  tills in stock, which customer (a distributor's: reseller) has which, repairs, and until when the warranty runs. In *My
  team* it is the new area `devices`. See [docs/partners.md](docs/partners.md#devices).
- **Ready-made setups for new customers** (`AgentOptions.Setups`): *New customer* and the AI tool `customers_create` ask
  what kind of shop it is, and your `ProvisionCustomer` gets it as `NewCustomer.Setup`.
- **A list of leads from Excel or CSV** with *Import* on Leads (gofilament's `pkg/leads`), and `note` in `leads_add`.
- **Lists for the funds and the tax office, and gratuity** among the salaries of `AgentOptions.Salaries`: who is in each
  month's contributions and tax, half-yearly and yearly lists, and what employees get when they leave. They are in the
  team area `salaries` and on *My team* in the side menu.
- **Day plan and leave** (`AgentOptions.Plan`, gofilament's `pkg/planner`): tasks, visits and calls for everyone in the
  team, on one list and a board of seven days with the leads and customers to get back to (`PlanSources`), and on the
  dashboard. Employees ask for leave; the owner says yes, and unpaid leave is off the salary. Everyone has their own plan
  and leave, whatever else they may use; the area `salaries` decides on leave. `RemindPlan` gives each one's day for an
  email, and AI apps have `plan_list`, `plan_add`, `plan_done` and `plan_move`. New: `Manager.FollowUps`, `FollowUp`. No
  migration here. See [docs/partners.md](docs/partners.md#day-plan-and-leave).
- **Employees who see only their own customers**: on *My team* the owner chooses, for each one, all customers (a
  distributor's: resellers) or only those they are in charge of. It holds on every screen, for AI apps and for the
  customers' own panels. Who adds or invites a customer, or won its lead, is in charge of it; *Put in charge* on the
  lists changes that, and *Hand over customers* on *My team* gives everything to someone else. New: `Manager.CareOf`,
  `InCharge`, `PutInCharge`, `PutFirstInCharge`, `HandOver`, `Claim`, `Carers`, `Member.OwnOnly`, `JourneyCard.UserID`,
  `NewCustomer.By`, `CustomerInviteRequest.By`. Removed: `Manager.JourneyOwners`. No migration. See
  [docs/partners.md](docs/partners.md#only-their-own-customers).
- **Goals and commission for employees** (`AgentOptions.Goals`, gofilament's `pkg/goals`): how many customers each one
  should win in a month, and what they get for it: an amount, a percentage of what the lead is worth, a bonus for the
  goal. It counts won leads, and is on the payslip by itself. Employees see their own on *My goal* and the dashboard; the
  area `salaries` decides who sees everyone's. See [docs/partners.md](docs/partners.md#goals-and-commission).
- **Customer health** for agents, resellers and distributors: which customers may leave, because nobody uses the app,
  a bill is open, or the trial or plan ends, with a message to send. New: `Manager.CustomerHealth`, `LookAgain`,
  `RemindHealth`, `EventHealthWaiting`, `Options.CustomerUsed`, `Settings.CustomerQuietDays`, the screen
  `customer-health`, the dashboard list *Customers to call*, and `health_list` for AI apps. No migration. See
  [docs/partners.md](docs/partners.md#3b-customer-health).
- **Costs and supplier bills** (`AgentOptions.Costs`, gofilament's `pkg/costs`): what a partner spends, its suppliers,
  what must be paid by when, costs that come back every month, and what employees paid themselves and want back. In *My
  team* it is the new area `costs`; everyone in the team can hand in what they paid. `RunCosts` writes the repeating ones
  for all partners. The side menu and the workflow map have a *My costs* group. See
  [docs/partners.md](docs/partners.md#costs-and-supplier-bills).
- **Arabic** for the screens of partners, resellers, distributors and affiliates. The words are in `words/`; a gofilament panel with `Locales("en", "ar")` uses them by
  itself.
- **Quotes and invoices** partners write for their own work, such as setup and training (`AgentOptions.Sales`,
  gofilament's `pkg/sales`): quotes the customer answers on a page of their own, invoices, repeating invoices, a price
  list, and who still has to pay on the dashboard. Customers, resellers and leads can be chosen, and `QuoteOnLead` writes
  on a lead what became of its quote; `RunSales` writes the repeating ones for all partners. In *My team* it is the new area `sales`; the side menu and the workflow map have a
  *My sales* group. See [docs/partners.md](docs/partners.md#quotes-and-invoices).
- **Agents who set their price.** A second type of agent, *custom*, chooses what its customers pay, from the platform's
  price up. The platform keeps its price less the regular commission, and the agent earns the rest up to a cap that staff
  set for everyone (65% to start with) or for one agent. Staff choose the type on approval, by invitation or with
  *Partner type*; the agent sets prices in *Your prices*. New: `Partner.OwnPrices`, `Partner.MaxRate`,
  `Settings.CustomAgentCap`, `Settings.CustomAgentPublic`, `CustomAgentPublic`, `CustomAgentEarns`, `AgentEarns`,
  `AgentPrice`, `Referrer`, `SetAgentMaxRate` and `AttributeRequest.OurPrices`. No migration. See
  [docs/partners.md](docs/partners.md#agents-who-set-their-price).
- **Marketing** for agents, resellers and distributors (`AgentOptions.Marketing`, `NewMarketing`, gofilament's
  `pkg/campaigns`): a page of the partner's own where businesses leave their details, and a link to it for every post, ad
  or leaflet, with what each one brings: visits, leads and customers. The app serves the page: `Marketing.Visit` says what
  is on it, `Marketing.Wrote` makes the lead. In *My team* the area *Leaflets and banners* is now called *Marketing* and
  covers these screens too, and the side menu and the workflow map have a *Marketing* group. AI apps get `campaigns_list`
  and `campaigns_add`. See [docs/partners.md](docs/partners.md#campaigns-and-the-partners-page).
- **One message to many leads** (`AgentOptions.LeadMessages`, `SendLeadMessages`): emails go out by themselves, a hundred a
  day; for leads with only a phone number each WhatsApp message is ready to send. Distributors write to future resellers.
  AI apps get `leads_message`. See [docs/partners.md](docs/partners.md#messages-to-many-leads).
- **What a new partner earns** (`Manager.Earnings`): per tier and public plan, an agent's commission, a reseller's margin,
  and what a reseller or distributor pays, by the same rules as real invoices and statements. It is for an earnings
  calculator on a public page. `Manager.DefaultProgram` is the program agents join, with its defaults filled in. See
  [docs/partners.md](docs/partners.md#an-earnings-calculator).
- **Customer questions** for resellers (`AgentOptions.Questions`, `NewQuestions`, gofilament's `support.Inbox`): a reseller
  who turns it on answers its customers' help chat first, and passes on what it can't solve. What waits a day, and what a
  reseller who left, stopped or was suspended still has, goes to the platform by itself (`Questions.Run`). In *My team* it
  has an area of its own. No migration. See [docs/partners.md](docs/partners.md#customer-questions).
- **Training** for agents, resellers and distributors and their employees (`AgentOptions.Training`, gofilament's
  `pkg/training`): the app's short lessons with questions, how far each employee is on *My team*, and the lessons left on
  the dashboard. The first who finishes completes the partner's `training` step, unless staff did. Distributors see it on
  their resellers. See [docs/partners.md](docs/partners.md#training).
- **Reseller management** for distributors. *Results and targets* shows how each reseller does, the best first: new and
  lost customers, what it bought, a monthly target, six months back, who has gone quiet and what it owes. *News and
  material* sends news, sales material and lessons, and shows who opened them; resellers get *From your distributor*.
  Resellers see their target and credit on the dashboard. `RemindCredit` warns a partner, and its distributor, at 80%
  of its credit limit and at the limit (`EventCreditWarning`); `EventNewsSent` is for the app's email.
  `Options.PlansEnded` counts customers whose plan ended. AI apps get `resellers_results`, `resellers_set_target`,
  `reseller_news_list`, `reseller_news_send` and `distributor_news_list`. No migration. See
  [docs/partners.md](docs/partners.md#results-targets-and-news).
- **Demo shops** for agents, resellers and distributors (`SalesKitOptions.Demos`): workspaces full of examples that the
  partner makes with one press, opens on a phone and sends to customers. AI apps get `demo_shops_list` and
  `demo_shops_make`. See [docs/partners.md](docs/partners.md#demo-shops).
- **Sales kit** for agents, resellers and distributors (`AgentOptions.SalesKit`, gofilament's `pkg/saleskit`): the app's
  messages, presentations and price sheets with the partner's own link, name and prices in them, and messages the partner
  writes itself. In *My team* it has an area of its own. AI apps get `sales_kit_list` and `sales_kit_save`.
  `SellingOptions.Seller` is the partner as it sells today, for public pages. See
  [docs/partners.md](docs/partners.md#sales-kit).
- **Leaflets and banners to sell with.** With `Studio.Items`, agents, resellers and distributors make leaflets, posters,
  online posts, banners and billboards for the platform, with their own name, contact details, link and prices.
  `SellingItems` builds the items from the app's subjects, `Manager.PlanOffers` is what a partner's new customers pay for
  each plan. In *My team* it has an area of its own. See [docs/partners.md](docs/partners.md#brand-studio).
- **Leads** for agents, resellers and distributors (`AgentOptions.Leads`, gofilament's `pkg/leads`): who may become a
  customer, from the first talk to won or lost, with follow-ups. Resellers make offers at their own prices. Distributors
  also have a list of future resellers, and pass shops on to their resellers. `WinLead` closes a lead when the customer
  signs up, `RemindLeads` says who to get back to. AI apps get `leads_list`, `leads_add` and `leads_note`. See
  [docs/partners.md](docs/partners.md#leads).
- **Salaries** for agents', resellers' and distributors' own employees (`AgentOptions.Salaries`, gofilament's
  `pkg/payroll`): salaries, payslips with a PDF, advances, and what is owed to funds and the tax office, in the
  partner's own books. Only the owner sees them, and members the owner gave them to; employees see their own payslips.
  `TeamArea.Private` and `Team.Private` do the same for an app's own areas. See
  [docs/partners.md](docs/partners.md#salaries).
- **Seasonal looks.** With `ThemeOptions.Seasons`, resellers and distributors put a seasonal look (snow at Christmas,
  lanterns at Vesak) on top of one account's theme: a reseller on its customers, a distributor on its resellers and
  their customers. Agents don't get the screen. In *My team* it belongs to My program, and an employee who may change
  that area may use the theme screens and this one without the app's own right for them.
- **My team** for agents, resellers and distributors (`AgentOptions.Team`, `NewTeam`): the owner adds employees, each
  with their own sign-in, and chooses area by area whether they see it, change it or don't have it. It holds for
  screens, dashboard, AI apps, the brand studio (papers and seals apart) and customers' own panels. Needs gofilament's `Panel.ScreenAccess`. See
  [docs/partners.md](docs/partners.md#3b-my-team).
- **Brand studio for partners.** `AgentOptions.Studio` adds *Seals & stamps*, *Business papers* and *Business details* to
  the agent, reseller and distributor panels (gofilament's `pkg/brandstudio`): company and secretary seals, business
  cards, letterheads, envelopes and email signatures for the partner's own business.
- **Customer onboarding** for agents and resellers, and **Reseller onboarding** for distributors: the step each one is
  at, who is stuck, and what to do next, as a list and a board. The app says which steps its customers have done
  (`Options.CustomerSteps`, `Options.CustomerProgress`); partners add their own steps, a follow-up date, a note and who
  looks after them, and send a ready message on WhatsApp. `EventJourneysWaiting` tells a partner once when someone
  stops for `Settings.CustomerStuckDays` days (default 5) or a follow-up is due. AI apps read it with
  `onboarding_list`. See [docs/partners.md](docs/partners.md#3a-customer-onboarding).
- **People without a company can become agents.** The application form asks them for their name, and the company is
  optional (`Kind.CompanyOptional`, `ApplyPage.CompanyOptional` for apps that render the form). Without one, the agent
  goes by their own name. Resellers and distributors still need a company.
- Agents see only their own details on *My program*: the customers' payment gateway and invoice tax are gone, since
  agents bill nobody. `AgentOptions.Currency` is the currency offered first for payouts.
- `billing.Subscription.Offer` (`SubscriptionOffer`): the limited-time offer a subscription holds, and
  `SubscribeRequest.OfferID` to start on one. gofilament-saas runs the offers. Commissions and margins that are a
  percentage of a bill follow what the customer really pays.
- **Partners choose how panels look.** `AgentOptions.Themes` adds *Themes* to the agent, reseller and distributor
  panels (gofilament's `pkg/panelthemes`): a ready-made theme, one of their own, or one an AI writes. Distributors
  also choose the look of their resellers' panels, and resellers of their customers' panels, for all of them or one
  by one. `WhiteLabelOptions.Themes` shows the result; `Manager.AccountsAbove` says whose choices reach a tenant.
- **Partner programs for a platform's own agents, resellers and distributors,** moved here from gofilament-saas:
  - `partners`: applications, onboarding, agreements, tiers, referral links, commissions, reseller margins, price
    lists, statements, prepaid balances, payouts, transfers, delegated access, brands and domains. See
    [docs/partners.md](docs/partners.md).
  - `partnerpanels`: their screens and AI tools ([docs/partner-ai-tools.md](docs/partner-ai-tools.md)).
  - `treebill`: accounts in a tree bill the accounts below them ([docs/tree-billing.md](docs/tree-billing.md)).
  - `billing`: the contract the programs need from an app's recurring billing (`billing.Service`). gofilament-saas
    implements it; an app with other billing can too.

  Tables, screen addresses, AI tool names, events and ledger accounts are the ones gofilament-saas used.
- **AI apps can manage partners' accounts** ([docs/partner-ai-tools.md](docs/partner-ai-tools.md)). `ResellerTools`: create and invite
  customers, see the plans, order, change, cancel and keep a customer's plan, ask for access and end it.
  `DistributorTools`: invite resellers and follow or withdraw the invitations. They need AI change on
  `ToolOptions.Change`; plan changes are confirmed first. `ToolOptions.EmailOff` refuses what needs an email while the
  app can't send one.
- The brand screens work for AI apps too (`partner_brand_*`, `AgentOptions.AI`).
- **Reseller brands** (`reseller-brands`): distributors set their resellers' brands for them, in the panel and through AI apps.
- `partners.Options.NewCustomerAccess`: a reseller can work in the panel of a customer it creates, for some days, with
  one role. The customer sees it on *Your partner* and can end it.
- The agent, reseller and distributor panels have a *Workflow* screen: the partner's work as blocks of tasks joined by
  arrows, each opening its screen. `AgentMap`, `ResellerMap` and `DistributorMap` return the maps. Declare one with
  blocks of your own added (`Panel.WorkflowMap`) before `Agent`, `Reseller` or `Distributor` and it is used instead.
  Panels with `AgentOptions.NavigationGroup` don't get it.
- The tests run on GitHub, on SQLite, MySQL and Postgres.

### Changed
- Requires gofilament newer than v1.95.0 and golaravel newer than v1.45.0. The `affiliates` engine and its `panels`
  are unchanged.

### Fixed
- **Distributors move up by themselves.** Tier criteria counted only customers of the partner itself, and a distributor
  has none, so every distributor stayed on the lowest tier and lost a better one after two reviews. Its resellers'
  customers count now, in reviews and in *Next tier*.
- Search works on MySQL. It failed there with an SQL error, in affiliates and partners.

## [v0.7.0] - 2026-12-23

### Changed
- **Breaking for apps:** requires golaravel v1.45.0, whose module path is now `github.com/hmmdlthf/golaravel`, and gofilament v1.93.0. Change `github.com/golaravel/golaravel` to the new path in your imports and remove its `replace` line from `go.mod`.

## [v0.6.0] - 2026-12-15

### Added
- **Onboarding.** Invitations carry a personal note (`InviteRequest.Note`) and the offer in words (`OfferText`, `RuleText`; `Event.Offer`), shown on the join page with the expiry date. `ResendInvite` renews one; `Invite.State` reports expired ones. `InviteLink` and `InviteToken` build the join link.
- **Applications noticed:** `Program.NotifyEmails`, sent on the pending event as `Event.Notify`. `RejectWith(..., tell)` sets `Event.ShareReason`.
- **Terms:** `Program.Terms` (Markdown with variables), versioned when the text changes. `TermsFor`, `NeedsTerms`, `AcceptTerms` (an `Acceptance` with the text, SHA-256, IP and browser), `Acceptances`, `EventTermsAccepted`. An affiliate who never accepted them earns, but their commissions stay pending until they do.
- `Steps` (getting started), `NeedsAttention`, `Timeline`, and `SendReminders` (`EventRemindInvite`, `EventRemindApplication`, `EventRemindTerms`, each once).
- **Screens:** `AdminResources.Invitations` (resend, cancel), `AdminResources.Attention` ("Needs attention"), a note on the invite form, "Tell them why" when rejecting, terms and staff emails in Program settings, the timeline and terms state on an affiliate. `PortalResources.GettingStarted` and `PortalResources.Terms` ("I accept").
- `Manager.Now`.

### Changed
- An affiliate who becomes active (approved, invitation accepted, reactivated) gets a referral code when they have none; the active event carries it (`Event.Code`, `Event.Link`).

## [v0.5.0] - 2026-12-14

### Added
- **Products and sales kits.** `SaveProduct`, `Product`, `Products` and `DeleteProduct` keep what the tenant's affiliates sell, each with its assets: presentations, web pages, downloads and texts to reuse. `SalesKit(ctx, affiliateID, code)` makes them ready for one affiliate: presentation and web page links carry their code (`?ref=CODE`, `Options.AssetRefParam`, which GoFilament presentations read), and `{link}` / `{code}` in a text become their referral link and code. `Options.Assets` lets the app add assets with nothing to enter, e.g. every deck of a GoFilament presentations library for the product.
- **Screens:** `AdminResources.Products` ("Products & sales kit", assets in a repeater) and `PortalResources.SalesKit` ("Sales kit": every asset with the affiliate's link or text to copy, an Open button, and search to pick a product).

## [v0.4.0] - 2026-12-07

### Added
- **AI tools** for gofilament's AI connector (`Panel.MCP`): `AdminResources.MCP` (`affiliates_list`, `affiliate_payouts_list`, read-only, behind `Options.AIPermission`, default `affiliates.view`, and the screens' `CanViewAny`) and `PortalResources.MCP` (`links_list`, `referrals_list`, `earnings_summary`, and `link_create` with `mcp.ConfirmByClient`). Every tool names its permission and its area (the screens' navigation group); lists page with `limit`/`cursor`.
- `PortalResources.User` loads a signed-in affiliate (for `MCPOptions.User`); portal users are `*panels.AffiliateUser`, which holds the portal's permissions (`PermLinksView`, `PermLinksCreate`, `PermReferralsView`, `PermEarningsView`) and implements `filament.AIPermissionUser`.

### Changed
- Requires golaravel v1.33.0 and gofilament v1.68.0.

## [v0.2.0] - 2026-12-02

### Added
- **The business's screens** (`panels.Admin(panel, m)`), for a panel with tenancy (or `Options.TenantOf`): Affiliates (applications, invite, approve, reject, suspend, reactivate, terminate, with owed, on-hold and paid balances), Referral codes, Commissions (make payable now, claw back), Payouts (record a payout), Commission plans (rules in a repeater: percent or fixed, per sale or unit, everything, categories or products, first purchase, N months or lifetime), Program settings, and a dashboard of what is owed.
- **The affiliates' portal** (`panels.Portal(panel, m, PortalOptions)`): signs affiliates in with the module's credentials (email and password; token API, and golaravel sessions with `PortalOptions.Sessions`), with profile, change password, forgot password (`SendResetLink`) and sign-up (`Registration`, applications wait for approval). Screens: a dashboard of balances with the referral links (copy, share, QR), My details with payout details, Referral codes, Customers (names masked as the program says), Commissions, Payouts and Statement. An affiliate sees only their own records, and a token works only on its own tenant's host. Suspended affiliates are locked out at once.
- **Public routes** (`Manager.Routes`): `/r/:code` counts the click, sets the signed referral cookie and redirects to the landing page (`?to=/path` stays on the app); `/join` is the invitation page and, for open programs, the sign-up form. `ReferralLink`, `ReferralCookie`, and options `ReferralPath`, `LandingURL`, `CookieName`, `PortalURL`, `Scope` (puts a request in its tenant's scope, from the host).
- `AccessToken` and `AffiliateByToken` (portal tokens, signed with `LinkKey`, `TokenHours`), `PasswordHash` and `SetPasswordHash`, and `ApplyRequest.PasswordHash` (a panel's sign-up gives a hash).
- The screens are ordinary resources and widgets, so the Flutter admin shows them with no new widget.

### Changed
- Requires gofilament v1.62.0.

## [v0.1.1] - 2026-12-02

### Added
- `AffiliateBalances` lists affiliates with their balances for a screen of the whole program, reading every balance in one ledger query (golaravel `BalancesByPrefix`).

### Changed
- `New` refuses a `Ledger` built without `Tenancy` (golaravel `Ledger.Tenancy`).
- The tenant scope now uses golaravel's public `pkg/tenantscope`.
- Requires golaravel v1.28.0.

## [v0.1.0] - 2026-12-02

### Added
- **The engine** (`affiliates`): a multi-tenant, source-agnostic affiliate program for golaravel and GoFilament apps.
- **Tenant scope** from the context (`ForTenant`, `ForPlatform`, `privacy.WithTenantID`, `privacy.WithBypassTenancy` for reads), failing closed. Every record carries a `TenantID`; a record of another tenant is `ErrNotFound`.
- **Stores:** `SQLStore` (SQLite, MySQL and Postgres, optional table prefix, repeatable `Migrate`) and `MemoryStore`.
- **Programs and plans:** per-tenant currency, join mode (invite, open, both), hold days, payout threshold, coupon discount, customer name masking, when a credit sale earns, first or last touch and the attribution window. Plans of commission rules: percent (basis points) or fixed per sale or per unit; for all lines, a category or products; for the first purchase, N months or for life; and a default plan.
- **Affiliates:** applications, invitations with signed token links, approve, reject, suspend, reactivate and terminate with a status history, a profile and payout details, and credentials (email and a golaravel `hash` password, `CheckCredentials`, password reset tokens).
- **Codes and attribution:** codes unique per tenant with click and signup counts, `Attribute` and `AttributeFromCookie` with a signed referral cookie, first or last touch, an attribution window, customers who keep their affiliate unless staff move them, and self-referral refused through the `IsSelf` hook (and the affiliate's own email).
- **Sales pushed by the app:** `RecordSale` (idempotent per `Ref`; a code, then the customer's link, then the agent), `SalePaid` for credit sales, `RecordRefund` (partial or full, by line) and `VoidSale`.
- **Commissions:** pending (on hold), payable through `RunDue`, then paid; refunds reverse proportionally, clawbacks may take the payable balance negative and it is carried forward.
- **Money** in golaravel `ledger` with tenancy and idempotent keys: `affiliate:{id}:hold`, `:payable`, `:in_transit`, `:paid`. `Balances`, `Statement` and `RepairLedger`.
- **Payouts:** `RecordPayout` for payments outside the engine, and `CreatePayoutBatches`, `SendPayoutBatch` and `CancelPayoutBatch` through golaravel payout drivers in the tenant's scope, settled from payout events.
- **Events:** `affiliates.commission.created`, `.payable`, `.reversed`, `affiliates.payout.recorded`, `.payout.updated`, `affiliates.affiliate.<status>` and `affiliates.invited`.
- The **orders hook** interface (`Catalog`, `PlaceOrder`, `Orders`), declared for later phases.

[Unreleased]: https://github.com/hmmdlthf/gofilament-affiliates/compare/v0.2.0...HEAD
[v0.2.0]: https://github.com/hmmdlthf/gofilament-affiliates/releases/tag/v0.2.0
[v0.1.1]: https://github.com/hmmdlthf/gofilament-affiliates/releases/tag/v0.1.1
[v0.1.0]: https://github.com/hmmdlthf/gofilament-affiliates/releases/tag/v0.1.0
