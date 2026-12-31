# Partner programs (`partners`, `partnerpanels`)

See it working in the [live demo](https://github.com/hmmdlthf/gofilament-saas/blob/main/demo/README.md).

Partner programs on top of the app's recurring billing (gofilament-saas, or any `billing.Service`; see [Billing](#1a-billing)): **distributors**, **resellers** and **agents** (referral partners). It covers:

- **the lifecycle every partner goes through:** applications, review, onboarding, agreements and tiers;
- **the agent program:** referral links, attribution, commissions with a hold period and clawback, manual payouts and statements;
- **resellers where the platform bills** (`platform_bills`): customer invitations and consent, customers the reseller creates, ordering for customers, and margin by tier;
- **resellers who bill their own customers** (`partner_bills`) **and distributors:**
  - price lists and partner cost;
  - monthly consolidated statements, credit limits, and suspension when a statement is overdue;
  - moving customers to direct billing;
  - the reseller's own prices, invoices and payment gateway;
- **changing partner:** transfers with the customer's consent, disputes, and effective dates;
- **delegated admin access:** a partner works in its customer's panel with an approved role, for a limited time;
- **white-label:** partners show their own brand to their customers, on their own domain, in emails and on their invoices.

Money is recorded in golaravel's double-entry ledger (`pkg/ledger`). Commissions come from paid subscription invoices.

---

## 1. Wiring

```go
store, _ := partners.NewSQLStore(db, database.Postgres) // or MySQL, SQLite
_ = store.Migrate(ctx)

m, _ := partners.New(partners.Options{
	Store:   store,
	Config:  partners.Config{Agents: true, Resellers: true}, // kinds the app supports; others aren't mounted
	Billing: billing,                                        // a billing.Service, such as *saas.Billing, whose paid invoices earn commission
	Ledger:  ledger.New(ledger.Options{Store: ledgerStore}),
	Events:  ev,                                             // the dispatcher billing uses
	BaseURL: "https://app.example.com",
	// create the partner org's tenant (and its first user) on approval
	ProvisionTenant: func(ctx context.Context, p *partners.Partner) (string, error) { return createOrg(ctx, p) },
	// let resellers create customers: make the tenant and its first user
	ProvisionCustomer: func(ctx context.Context, p *partners.Partner, c partners.NewCustomer) (string, error) { return createTenant(ctx, c) },
	// the link in a reseller's invitation: the customer's "Your partner" page
	CustomerURL: func(i *partners.CustomerInvite) string { return base + "/app/billing-partner" },
	// signs the pay links of partner-billed resellers' invoices to their customers,
	// and the links where partners save a card
	LinkKey: []byte(appKey),
	// optional: how custom domains are checked (default: the system DNS resolver)
	LookupTXT: net.DefaultResolver.LookupTXT,
	// serve partners' verified domains on your hosting: Goplesk aliases with the app's domain token
	Domains:      partners.GopleskDomains{BaseURL: "https://cp.example.com:8443", App: "saas", Token: os.Getenv("GOPLESK_DOMAIN_TOKEN")},
	DomainTarget: "app.example.com", // what partners point a CNAME at (default: BaseURL's host)
	BrandDisk:    "public",          // the golaravel storage disk brand images are uploaded to
	// the roles of the customers' panel partners may ask for
	AccessRoles: map[string]string{"support": "Support", "billing": "Billing admin"},
	// optional: tax on the platform's statements to a partner
	StatementTax: func(ctx context.Context, buyer *partners.Partner) *invoice.Tax { return vatFor(buyer.Country) },
	// optional: tax on a reseller's invoice to its customer (default: the reseller's own Partner.Tax)
	CustomerTax: func(ctx context.Context, p *partners.Partner, c *billing.Customer) *invoice.Tax { return p.Tax },
	// optional: keep a copy (a PDF) of every accepted agreement
	Archive: func(ctx context.Context, a *partners.Acceptance) (string, error) { return savePDF(ctx, a) },
	// the page where agreements are read, printed and signed (it needs LinkKey)
	Signing: partners.SigningOptions{
		From: func(context.Context) (string, string) { return "Example Ltd", "#4f46e5" },
		Zone: func(context.Context) *time.Location { return colombo },
		Disk: "local", // private: photos and scans of signed papers
	},
	// optional: more {{names}} for the agreements' texts
	AgreementVars: func(context.Context) map[string]string { return map[string]string{"company.name": "Example Ltd"} },
	// optional: "Change with AI" under an agreement's text
	AgreementAI: claude,
})
m.Routes(app.Router)            // /r/:code and the public application form
app.Router.Use(m.TrackReferrals) // ?ref=CODE on any page sets the cookie

partnerpanels.PartnersAdmin(central, m)   // super admin screens
partnerpanels.Agent(agentPanel, m)        // an agent org's own panel (a tenant panel)
partnerpanels.Reseller(resellerPanel, m)  // a reseller org's own panel
partnerpanels.CustomerPartner(appPanel, m) // "Your partner" in the customers' panel: accept or decline resellers
partnerpanels.Distributor(distPanel, m)   // a distributor org's own panel

// delegated access: partners open the customers' panel (which needs Roles and Sessions)
open := partnerpanels.DelegatedAccess(appPanel, m, partnerpanels.DelegatedAccessOptions{ReturnURL: "/reseller"})
partnerpanels.Reseller(resellerPanel, m, partnerpanels.AgentOptions{OpenCustomer: open})

// white-label: partners' brands on the customers' panel and on their own panels
partnerpanels.WhiteLabel(appPanel, m)
partnerpanels.WhiteLabel(resellerPanel, m, partnerpanels.WhiteLabelOptions{Partners: true})

// every few minutes, next to billing.RunDue:
m.RunDue(ctx) // approves commissions whose hold ended, runs the tier review when due
```

At signup, once the customer's tenant exists:

```go
// a code typed in the form ("referral_code") wins over the cookie
if _, err := m.AttributeHTTP(ctx, r, tenantID, ownerEmail); err != nil && !errors.Is(err, partners.ErrNotFound) {
	log.Info("referral not attributed", "error", err) // self-referral, expired click, paused program ...
}
```

Mail is sent from events, the same way as the rest of the app. The module fires events and the app's listeners send the emails:

| Event | When |
|---|---|
| `partners.invited` | staff invited someone (`Event.Link` is the application link) |
| `partners.partner.<status>` | applied, under_review, rejected, onboarding (approved), active, suspended, terminated |
| `partners.agreement.accepted` | a partner accepted an agreement version (signed it, or pressed Accept) |
| `partners.agreement.paper_sent` | a partner signed on paper and sent photos or a scan (`Event.Paper`): staff check it |
| `partners.agreement.paper_returned` | staff sent the paper back, with `Event.Reason` |
| `partners.tier.changed`, `partners.tier.warning` | a tier changed, or the partner missed its criteria at a review |
| `partners.attribution.created` / `.ended` / `.refused` | a customer was attributed, moved, or refused (self-referral, already attributed) |
| `partners.commission.created` / `.approved` / `.reversed` | a commission was earned, approved, or partly taken back |
| `partners.payout.recorded` | staff recorded a payout |
| `partners.payout.updated` | a sent payout changed status: paid, failed, canceled, returned (`Event.Payout`) |
| `partners.payout_account.ready` | a partner's payout account became active |
| `partners.customer.invited` / `.accepted` / `.declined` | a reseller invited a customer (`Event.Link` is the customer's page), and the answer |
| `partners.order` | a reseller ordered, changed, canceled or resumed a customer's subscription (`Event.Reason` says which) |
| `partners.statement.issued` / `.paid` | a partner's monthly statement was issued (`Event.Link` is the pay link of a platform statement), or paid |
| `partners.customer.invoiced` | a partner-billed reseller invoiced its customer (`Event.Link` is the customer's pay link) |
| `partners.card.saved` | a partner saved a card for its statements |
| `partners.statement.charge_failed` | charging a statement to the partner's card failed (`Event.Reason`) |
| `partners.prepaid.topped_up` | a prepaid partner's balance was topped up |
| `partners.transfer.requested` / `.scheduled` / `.disputed` / `.completed` / `.declined` / `.canceled` | a change of partner (`Event.Transfer`) |
| `partners.access.requested` / `.approved` / `.ended` | delegated access asked for, approved, or ended (declined, revoked or expired) (`Event.Access`) |
| `partners.brand.updated` / `.domain_verified` | a partner changed its brand, or its custom domain was verified |
| `partners.customers.at_risk` | a partner suspended for an overdue statement is still suspended after the customer grace period: move its customers (`MoveToDirect`) |

---

## 1a. Billing

`Options.Billing` is a `billing.Service`: plans, prices, customers, subscriptions, and the payment and invoice
managers they use.

- **With gofilament-saas**, pass its `*saas.Billing` as it is. `saas.Price`, `saas.Customer`, `saas.Subscription`
  and the rest are the types of package `billing`.
- **With other billing**, implement `billing.Service`. `partners/standalone_test.go` has a small one. It must:
  - put `billing.MetaCustomer` and `billing.MetaSubscription` on its invoices and `billing.MetaInvoice` on the
    payments for them, and send golaravel's invoice and payment events to the same dispatcher. A paid invoice earns
    the partner its share;
  - bill at the price of the function given to `UsePricer`, and run the functions given to `BeforeRenewal` before
    each renewal;
  - for subscriptions with `BilledTo` set, invoice nobody and fire `billing.EventPeriodStarted` and
    `billing.EventPlanChanged` with a `billing.Event`;
  - return errors that wrap `billing.ErrNotFound`, `billing.ErrInvalid` or `billing.ErrStatus`.

A billing with add-ons may also implement `billing.Addons`, so partner screens can name them.

## 2. Applications

- **How partners join** is set per kind in *Program settings*:
  - invitation only (the default);
  - open sign-up through `/partners/apply/{kind}`;
  - or both.
- **Invitations** (`InviteWith`, or the *Invitations* screen) make a link with a token. An invitation can carry an
  **offer** (`Offer`): a starting tier, fixed rates or tier terms, a reseller's billing mode, an agent's program, and a
  personal note. `OfferText` says it in words ("You'd earn 40% of setup fees and 20% of monthly fees ..."). The
  *Invitations* screen shows each one's state (`InviteState`: sent, applied, approved, rejected, expired, canceled),
  and can *Resend* it (a new expiry, `Sends` counts) or *Cancel* it.
- **The application page** shows the offer and note, what happens next, and fixes the email to the invited one.
  `Options.RenderApply` renders it in the app's own look from an `ApplyPage`; the form posts back to the same address.
- **The form** asks for the company (optional for agents, who may apply under their own name), contact, email, phone, country, website and tax ID, plus extra fields per kind (*Program settings → Extra application fields*). It also accepts JSON (`POST /partners/apply/agent` with `Content-Type: application/json`).
- **The review queue** (*Applications*) lists the oldest first, with how long each has waited, and shows:
  - the applicant's answers, and the invitation's offer and note;
  - possible duplicates: the same email domain (free mail domains ignored), tax ID or payout account as an existing partner.
- **Staff actions:** *Start review*, *Approve* or *Reject*.
  - *Approve*: blank fields keep the invitation's offer; whatever differs from it is recorded in
    `Partner.OfferChanges` ("Monthly rate: 20% → 18%") for the approval email. Without an invitation, blank means the
    kind's lowest tier and the default program.
  - *Reject* needs a reason; *Show the reason to the applicant* sets `Partner.RejectShared` (`RejectWith`).
- **Partner team emails** (*Program settings → Onboarding*, `Settings.NotifyEmails`) are where the app sends new
  applications. The applied event carries the invitation (`Event.Invite`).
- **After a rejection** the same email can apply again after *reapply days* (default 30).
- **Statuses:** `applied → under_review → onboarding → active`, or `rejected`. Later a partner can be `suspended` (and reactivated) or `terminated`.

## 3. Onboarding

After approval the partner works through a checklist. *Program settings → Onboarding steps* overrides the default steps per kind:

| Step | Done when |
|---|---|
| `agreement` | every current agreement is accepted (automatic) |
| `profile` | name (the company's, or an agent's own), email, country and address are filled in (plus the tax ID for resellers and distributors) (automatic) |
| `payout_account` | the linked golaravel payout account is `active`. For manual bank details, staff mark the step done. |
| `billing`, `gateway`, `training` | staff mark them done; with `AgentOptions.Training`, finishing the lessons does `training` too |
| `first_customer` | the partner has a customer (automatic) |

While onboarding, the partner panel's dashboard opens on **Getting started**: each step with its state and a link to
the screen it is done on (training links to *Program settings → Training link*, or to the lessons without one), and a bar of the required steps done.
It disappears once the partner is active.

When every required step is done, the partner becomes `active`. Only active partners take new referrals. Payouts need the payout account step.

### Reminders and the overview

`RunDue` also calls `SendReminders`, which fires one event per reminder; the app writes the emails:

| Event | When (defaults, `Settings.Reminders`) | To |
|---|---|---|
| `EventInviteReminder` | an invitation unused after 3 days; 1 day before it expires (again after a resend) | the invitee (`Event.Link`) |
| `EventReviewReminder` | an application waiting 2 working days | the partner team |
| `EventOnboardingReminder` | onboarding unfinished 3 and 7 days after approval (`Reminder.Steps` are what's left); 14 days (`Reminder.Staff`) | the partner; the partner team |
| `EventAgreementReminder` | a required agreement not accepted 7 and 1 days before its deadline | the partner |

Each reminder is recorded on the invitation or partner (`Reminded`) and goes once. One whose moment passed more than
two days ago is skipped, so turning reminders on doesn't send old ones. `Reminders.Off` stops them all.

`Funnel(since)` counts invited, applied, approved and active per kind; `NeedsAttention` lists applications and
onboarding past those times, invitations expiring within two days, agreements past their deadline and negative
balances; `Timeline(partner)` is how a partner joined. The program dashboard shows the funnel (90 days) and Needs
attention, and each partner's page its timeline.

## 3a. Customer onboarding

Agents and resellers follow each customer from signing up to working on their own, and distributors each reseller from
the invitation to its first customer. `partnerpanels` adds *Customer onboarding* (`customer-onboarding`) or *Reseller
onboarding* (`reseller-onboarding`) and, on the dashboard, the ones that need them.

| Steps | Where they come from |
|---|---|
| Signed up, Plan active | this package |
| what the app knows of a customer, such as *Products added* | `Options.CustomerSteps` and `Options.CustomerProgress` |
| a reseller's: invited, applied, approved, agreement, account, prices, first customer | this package |
| the partner's own, ticked by hand | *My steps* on the screen; `Options.OwnSteps` are the starters of each kind |

```go
CustomerSteps: []partners.CustomerStep{
	{Key: "products", Label: "Products added", Next: "Add products", Message: "Hi {{customer}}, shall I help you add your products?"},
},
// when each tenant did each step; leave out the steps it hasn't done
CustomerProgress: func(ctx context.Context, tenantIDs []string) (map[string]map[string]time.Time, error) { … },
```

Give dates only: a partner sees that a step is done and when, never the customer's figures. Agents see the masked name,
as everywhere else. The customer is told so when it accepts a reseller.

- `Journeys(ctx, partnerID)` returns everyone, the ones needing attention first. Someone needs attention after
  `Settings.CustomerStuckDays` days without a step (*Program settings*, default 5), or on their follow-up date. A
  follow-up date in the future means they aren't stuck, and neither is one waiting for the platform's review.
- `UpdateJourney` keeps the partner's ticks, follow-up date, note and who looks after them, and marks a customer
  finished or stopped. With every step done they finish by themselves. Own steps left unticked stop mattering 30 days
  after the last automatic one.
- `RunDue` calls `RemindJourneys` at most once an hour. It fires `EventJourneysWaiting` with `Event.Partner` and
  `Event.Journeys`, one event per partner, once for each stop or follow-up; the app writes the email.
  `Reminders.Off` stops it.

Nothing needs a migration: the partner's part is kept as documents in `partners.Store`.

## 3b. Customer health

*Customer health* (`customer-health`) says which customers may leave, and why, in time to call them. A distributor sees
its resellers' customers. Everything is worked out from dates; there is nothing to fill in.

| Status | When | To call |
|---|---|---|
| Bill not paid | the subscription is past due | yes |
| Not using it | not used for `Settings.CustomerQuietDays` days (default 7), once the app's first steps are done | yes |
| Canceled | the plan is canceled and still runs | yes |
| Trial ends | within 7 days | yes |
| Plan ended | it had a plan and has none now | for 30 days |
| Renews soon | the plan renews within 7 days | no |
| Doing well, Setting up | anything else | no |

```go
// when each tenant was last used; leave out the ones never used
CustomerUsed: func(ctx context.Context, tenantIDs []string) (map[string]time.Time, error) { … },
```

Without it nobody is *Not using it*. As with onboarding, give dates only, and tell customers what their partner sees.

- `CustomerHealth(ctx, partnerID)` returns everyone, the ones to call first, each with a message to send. Agents see the
  masked name, and so does a distributor, whose message is for the reseller.
- *I spoke with them* (`LookAgain`) takes a customer off the list until the chosen day, and writes what they said on top
  of the note that the onboarding shows too. Distributors can only look.
- `RunDue` calls `RemindHealth` at most once a day. It fires `EventHealthWaiting` with `Event.Partner` and `Event.Health`
  for agents and resellers, once per customer and reason; the app writes the email. `Reminders.Off` stops it.
- On the dashboard: *Customers to call*. For AI apps: `health_list`. In *My team*: the area `customers`.

## 3b. The weekly summary

`partnerpanels.RunWeekly` gives the app, once a week per partner, a `Week`: what changed last week (customers, earnings,
leads, payments on the partner's own invoices, a distributor's resellers) and what to do now, each line with the slug of
its screen. Call it every few minutes and write the email from it:

```go
partnerpanels.RunWeekly(ctx, m, partnerpanels.WeeklyOptions{Leads: leads, Sales: sales, Location: loc, Hour: 7}, func(w *partnerpanels.Week) { email(w) })
```

It goes out from Monday at `Hour`, until Wednesday when the app was down. Nobody gets an empty one. Names are masked as on the
screens, and a distributor gets only numbers of its resellers' customers. Send it to the partner itself, not to employees: its
earnings are in it. With `AgentOptions.Weekly`, partners can switch theirs off in their profile (`Partner.NoWeekly`);
`Reminders.Off` stops them all.

## 3b. My team

A partner's own employees sign in to its panel with their own account, and the owner decides what each may use. The app
keeps the users; this package keeps the decisions (`Manager.Member`, `Members`, `SaveMember`) and applies them.

```go
team, err := partnerpanels.NewTeam(m, partnerpanels.TeamOptions{
	Users:     …, // the workspace's users
	Add:       …, // makes one with no rights outside the partner panel; returns the id
	Update:    …, // name and email
	SetActive: …, // may they sign in; end their sessions
	SendLink:  …, // emails a link to choose a password; nil: the owner types one
	IsOwner:   …, // the only ones who see and change My team
	Areas:     []partnerpanels.TeamArea{{Key: "books", Label: "Accounting", Slugs: []string{"books-journal"}}}, // the app's own screens
})
partnerpanels.Reseller(panel, m, partnerpanels.AgentOptions{Team: team})
```

| Area | Screens |
|---|---|
| `leads` (with `Leads`) | leads and messages to them: only the ones they are in charge of |
| `questions` (resellers, with `Questions`) | what customers ask in the help chat; who may change it answers |
| `sales-kit` (with `SalesKit`) | the sales kit; who may change it writes the partner's own messages |
| `customers` | customers or resellers, onboarding, customer health, invitations, transfers, referral links |
| `shops` (resellers) | opening customers' own panels: yes or no |
| `prices` (resellers, distributors) | prices, customer invoices, price lists, resellers' statements |
| `earnings` | commissions, payouts, statements, bills, payment details |
| `program` | details, agreements, brand, themes |
| `sales` (with `Sales`) | the partner's own quotes, invoices, payments and price list |
| `devices` (with `Devices`, resellers and distributors) | printers, scanners and tills: in stock, at which customer, warranties |
| `costs` (with `Costs`) | what the partner spends, its suppliers and their bills; everyone else has only *Costs I paid* |
| `salaries` (with `Salaries`, `Goals` or `Plan`) | goals and commission, leave, salaries, payslips, advances, contributions and tax, yearly lists, gratuity |
| `papers` (with `Studio`) | business papers and the details on them |
| `seals` (with `Studio`) | seals and stamps |
| `marketing` (with `Marketing` or `Studio.Items`) | the page and campaigns, leaflets, posters, posts and banners |

- Each area is *Not shown*, *Can see* or *Can see and change*. The panel applies it to screens with gofilament's
  `Panel.ScreenAccess`, and so do the dashboard's widgets, `AgentTools`, `ResellerTools`, `DistributorTools` and
  delegated access: a session in a customer's panel ends when its owner takes `shops` away.
- Users nobody decided about may use every screen but My team, as before. `Team.Limited` tells them apart, for an app
  whose own screens had a rule before.
- `salaries` is private (`TeamArea.Private`): users nobody decided about don't have it either. Everyone on the payroll
  has *My payslips*, with only their own, whatever else they may use.
- In the brand studio the owner's choice replaces `brandstudio.Access` for limited members; it stays for everyone else.
- A screen in no area is hidden from limited members. Give every screen you add to the panel an area. Screens that show
  people only what is theirs are for everyone: my payslips, my goal, costs I paid, training, day plan and my leave.
- People are never deleted: *Stop access* ends their sign-in, and what they did stays.
- With a team, *In charge* on the onboarding screen is a list of its people.
- Nothing needs a migration.

### Only their own customers

*They see* on *My team* is *All customers* or *Only their own customers*: those they are in charge of (`Member.OwnOnly`); for a
distributor it is resellers, and their customers with them.

- **Who is in charge** is on the customer's card (`JourneyCard.UserID`). Who adds or invites a customer, or won its lead,
  is, unless someone was chosen before (`PutFirstInCharge`). People who see everyone change it with *Put in charge* on the
  lists or on the onboarding screen; an employee who sees only their own can't.
- **Where it holds:** customers or resellers, onboarding, health, results, invitations (the ones they sent, or for
  resellers the ones they are in charge of), prices, invoices to customers, themes, questions, access and the
  customers' own panels, the choices in quotes and leads, and all AI tools. Screens about everyone at once are hidden:
  transfers, news for resellers, resellers' statements and price lists.
- **Where it doesn't:** earnings, and the partner's own quotes, invoices, costs and books. Leave those areas out for
  someone who shouldn't see them. Leads are always only their own for an employee with limits.
- **When someone leaves or is away:** *Hand over customers* gives all theirs, and their open leads, to someone else.
- Customers used to have only a name in *In charge*. When *Only their own* is switched on, those with exactly that
  person's name become theirs, unless two people in the team share it (`Claim`).

A new screen or tool that shows customers must ask too: `AgentOptions.care(ctx).Has(id)` inside the package,
`Manager.CareOf(ctx, partnerID, userID)` outside. It takes an attribution, a tenant, a reseller or its invitation, and
is nil, which has everyone, for whoever sees all.

## 4. Agreements

- **Versions.** Each kind has its documents (`key`: `partner` is the one needed for onboarding; add `dpa`, `brand` ... as you like). Publishing makes a new version, and versions are never edited: *Edit* on the newest one opens its text and saves the next version.
- **Who gets which.** A version can be for everybody of a kind, or only for a tier, a way of billing (`Mode`: such as agents
  who set their own price), a commission program (`ProgramID`, agents) or one partner. A partner gets the closest one: its
  own, then its program's, its way of billing, its tier's, then the kind's. *Start from an agreement you have* fills in a text.
- **Changing the text with AI.** With `Options.AgreementAI` staff say what to change and the new text goes into the form, to
  read before saving. *Copy a prompt for your own AI* works without it.
- **Reading, printing and signing** happen on a page of golaravel's `pkg/signing`, opened from the panels with a link that
  works for 12 hours. A version's `Signing` rule says how it may be signed: the partner chooses, only on the screen (drawn or
  typed), only drawn, or only on paper. Without a rule an *Accept* button is enough.
  - Signed on the screen, the agreement is accepted at once.
  - On paper, the partner prints it, signs by hand and sends photos or a scan. It waits in *Signed papers*, where staff
    compare it with the text (each printed page carries a code of the text) and press *It is right* or *Send back* with a
    reason. While it waits, the partner isn't restricted.
  - Staff countersign with their name and, if they like, a drawn signature. The page then shows both.
  - The app has to let `Manager.SigningBody()` bytes reach `Manager.SigningPath()`.
- **Variables** in the Markdown text:
  - `{{partner.name}}`, `{{partner.kind}}`;
  - `{{tier.name}}`, `{{tier.discount}}`;
  - `{{commission.rate}}` (the monthly rate the agent actually earns);
  - `{{terms.setup_rate}}`, `{{terms.monthly_rate}}`, `{{terms.kind}}` (`tier` or `fixed`), `{{terms.tier_clause}}`
    ("These rates follow your tier…", empty on fixed terms) and `{{terms.rates_table}}` (a Plan | Setup | Monthly
    table when an agent's program pays differently per plan);
  - for the clauses of a full agreement: `{{partner.place}}` (address and country), `{{terms.billing_clause}}` (who bills the
    customers), `{{terms.duration}}` ("for 12 months", "on its first payment only", "for as long as it pays us"),
    `{{terms.hold_days}}`, `{{terms.attribution_days}}`, `{{terms.payout_minimum}}` (or "none"), `{{terms.rate_notice_days}}`,
    `{{terms.price_notice_days}}`, `{{terms.grace_days}}`; the form lists all of them (`Manager.AgreementVariables`);
  - the app's own (`Options.AgreementVars`). While `Options.AgreementMissing` names one of them, an agreement that uses it can be
    read but not signed, and staff see what to fill in;
  - `{{payment_terms}}`, `{{date}}`;
  - extra variables set on the version.
- **Custom terms.**
  - A version can be for one partner. It then replaces the kind's version for that partner.
  - A partner's own *agreement variables* (e.g. `commission.rate → 30%`) override the defaults.
- **Required versions with a deadline.** Partners who accepted an earlier version must accept this one too. After the deadline they are restricted (no new referrals or orders) until they accept. A version that isn't required doesn't ask partners who already accepted that document again.
- **The acceptance record** (clickwrap) keeps:
  - the text exactly as rendered for the partner, and its SHA-256 (`Acceptance.Verify()` checks it);
  - the user, time, IP address and user agent;
  - the signature (`Signature`: how, name, position, drawing or files, the sentence they agreed to), and who checked a paper;
  - the path of a stored copy, when `Options.Archive` is set.
  
  Records are never deleted. Staff can countersign.
- **Re-signing changed terms.** When staff change the fixed rates (`SetTerms`) or billing mode (`SetBillingMode`) of a
  partner that has accepted an agreement, the change becomes a `Partner.Proposal`: a required copy of the partner's
  agreement, for that partner only and rendered with the new rates, to accept within *Days to accept changed terms*
  (`Settings.ResignDays`, default 30). `EventTermsProposed` carries it for the app to email. Accepting applies the
  change; after the deadline the partner is restricted until it does. *Withdraw proposed terms*
  (`WithdrawProposal`) drops it. Partners that haven't signed anything get the change at once.

## 5. Tiers

- **Benefits:**
  - monthly commission rate (for agents) and discount (for resellers: their margin), paid on everything but setup fees;
  - setup fee rate, paid on setup fees (`Price.SetupFee`, see [billing](https://github.com/hmmdlthf/gofilament-saas/blob/main/docs/billing.md));
  - credit limit and payment terms;
  - free deal registrations, support level, badge.
- **Criteria**, all of them or any one:

  | Metric | Measures |
  |---|---|
  | `revenue_12m` | paid revenue of the partner's customers over 12 months, in a currency. Test-mode payments don't count. |
  | `new_revenue_quarter` | paid revenue from customers won in the last 3 months |
  | `active_customers` | customers with a live subscription |
  | `new_customers` | customers won in the last 3 months |
  | `certified` | the training step is done |
  | `months_in_program` | whole months since activation |

  A distributor has no customers of its own, so its resellers' customers count for it (a customer that moves between
  them isn't new). Its revenue is what the platform collected for it from `partner_price` resellers; what `partner_bills`
  resellers owe it isn't counted, so prefer customer counts for distributors.

- **The review** runs monthly or quarterly from `RunDue`, or on demand (*Review tier*):
  - upgrades apply at once;
  - missing the current tier's criteria is a warning, and *downgrade after* misses in a row (default 2) downgrades;
  - changes apply to invoices issued from then on and are never back-dated: commissions already earned keep their rate.
- **Changing a tier's rates** doesn't apply at once: the new rates wait in `Tier.Pending` until the first of a month
  after the notice period (`Settings.RateNoticeDays`, default 30), and `EventTierRatesChanged` lists the partners on
  the tier's rates so the app can email them. Invoices keep the rates of their issue date. *Cancel rate change* drops
  a waiting change.
- **Fixed terms** (`SetTerms`, the partner's *Rates* section): a partner's own setup and monthly rates, above its tier
  and its program rules (the program's earning window still applies). Tier changes don't move them. `RatesAt` says
  what a partner earns on a plan at a date; `VarsMismatch` flags agreement variables that no longer match it.
- **A pin** keeps a partner on a tier, with a reason and an optional end date. When the end date passes, the next review evaluates the partner again.
- **Progress** (`Progress`, the *Next tier* widget) shows the partner, for example "USD 8,200.00 of USD 10,000.00" or "3 of 5".

## 6. Agents

### Links and attribution

- **Codes.** Each agent gets a code on approval and can add more (*Referral links*). The link is `/r/{code}`, and `?ref={code}` works on any page once `TrackReferrals` is installed.
- **The cookie** (`partner_ref`) keeps the code and the click time for the program's attribution window (default 60 days). By default the last click wins; with first touch, the first click is kept.
- **At signup** the attribution is fixed:
  - **Refused:** inactive codes or partners, paused programs, clicks older than the window, and self-referrals (the partner's own tenant or email).
  - **Flagged:** customers sharing the partner's email domain (free domains ignored). Their commissions are not approved automatically: staff approve or void them.
- **One partner of record per customer.** A customer that already has a partner keeps it, except that a reseller replaces an agent (logged). An agent can't take a reseller's customer.
- **Terminating a partner** ends its attributions.

### Commissions

- **Programs** hold the rules, the attribution window, the hold period (default 30 days) and the smallest payout per currency. The default program applies to agents that have none.
- **Rules** are a percent (blank uses the tier's rate) or a flat amount in a currency. Each earns:
  - on the first payment;
  - recurring for N months from the first commission;
  - or for the customer's lifetime.

  A rule can be limited to a plan and/or a tier, and the most specific matching rule wins.
- **Each paid invoice** of an attributed customer earns one commission:
  - it is on the paid amount before tax;
  - it starts `pending` until its hold ends, when `RunDue` approves it;
  - replayed events earn nothing more.
- **Refunds and credit notes** take back their share:
  - during the hold, the pending amount goes down, and the commission is voided at zero;
  - after approval it is a clawback on the payable balance, which may go negative and is carried forward. Nothing is clawed back below zero.

  Staff can also approve early, void, or claw back an amount (a chargeback, say). If your app both refunds a payment and issues a credit note for it, the same money is taken back twice: do one or the other.

### Agents who set their price

Two types of agent bring customers to the platform. A **regular** agent's customers pay the platform's price. A **custom**
agent (`Partner.OwnPrices()`, billing mode `partner_price`) chooses what its customers pay, from the platform's price up.
Everything after the payment is the same: the earning window, the hold, clawbacks and payouts.

- **What it earns.** The platform always keeps its own price less the regular commission on it. The agent earns the rest,
  at most a share of its price (the cap). Example: with a price of 2,500 and a 20% commission the platform keeps 2,000, so
  a price of 10,000 would earn 8,000. A cap of 65% makes it 6,500 and the platform keeps 3,500. At the platform's own
  price it earns what a regular agent does.
- **The cap** is *Partners → Settings → Custom partners* (`Settings.CustomAgentCap`, 65% to start with), and each agent
  can have its own (`Partner.MaxRate`, `SetAgentMaxRate`). It applies from the next payment.
- **What the platform keeps is never shown to a partner**, nor in what is sent to its browser: *Your prices* shows the
  platform's price, the agent's price and what it earns. Your own pages must do the same (`CustomAgentEarns` and
  `AgentEarns` do the sum on the server).
- **Who becomes one.** Staff choose the type when they approve or invite, or later with *Partner type* (`SetBillingMode`).
  People can apply for it themselves only while `Settings.CustomAgentPublic` is on.
- **Which customers pay the agent's price:** those that came by its link or code, on plans it priced above the platform's.
  Set `AttributeRequest.OurPrices` when your sign-up didn't show the agent's price: that customer then pays the platform's.
  `Referrer` and `AgentPrice` tell a sign-up page whose prices to show. Customers that staff assign, and those an agent had
  before it became a custom one, keep the platform's price.
- **Price changes** reach existing customers after the notice period, from the next bill (`EventPriceChanged`), as for
  resellers. A limited-time offer a customer holds runs its months first. 
- **The setup fee** is the platform's, and the agent earns its setup rate of it. An agent whose setup rate is 100% (fixed
  rates, or its tier's or program's) keeps it whole, so it sets it too, in *Your prices* (`SetAgentPrice`,
  `SetsSetupFee`): any amount, 0 for none, blank for the platform's. `AgentSetupFee` tells a sign-up page what to show. A
  customer pays the fee that stood when it signed up, and an upgrade the difference; one set or raised later is only for
  new customers. When the rate drops below 100%, the platform's fee applies again.

### Ledger

| Account (platform scope) | Type | Holds |
|---|---|---|
| `partners:commission_expense` | expense | every commission, less reversals |
| `partner:{id}:pending` | liability | commissions in their hold |
| `partner:{id}:payable` | liability | approved commissions, less clawbacks and payouts |
| `partners:payout_cash` | asset | money paid out |

- Every posting has a key derived from the commission, so `RepairLedger` can repost after a failure without doubling anything.
- `Balances` reads a partner's pending and payable balances.
- `Statement` gives the payable account's lines with opening and closing balances, for a period.

### Payouts

Agents and platform-billed resellers are paid in one of two ways.

**Through a payout gateway** (golaravel's payout drivers: Stripe Connect, PayPal Payouts, or manual transfer):

- **Setting up.** The partner sets up its account in *Payout account* (`SetUpPayoutAccount`):
  - it picks one of the platform's payout gateways (`PayoutGateways`);
  - it fills in what that gateway asks for (`PayoutFields`): bank details for manual transfers, an email for PayPal, nothing for Stripe.
- **Stripe onboarding.** For Stripe, the partner finishes on Stripe's pages (*Finish at the gateway*, `PayoutOnboardingLink`).
- **Account status.** The gateway's webhooks keep the account's status up to date, or the partner can ask with *Check status* (`SyncPayoutAccount`). An active account completes the *payout account* onboarding step, and `partners.payout_account.ready` fires.
- **Batches.** Staff create batches (*Partner payout batches → New*, `CreatePayoutBatches`):
  - Each run makes one draft per gateway, of every partner owed at least its program's threshold with an active account.
  - Partners who can't be paid are listed with the reason; record a manual payout for them.
  - The amounts move from each payable balance to *in transit* (`partner:{id}:in_transit`) at once, so they are never paid twice.
- **Sending.** Staff review a draft, then *Approve and send* it (`SendPayoutBatch`, recording who approved) or *Cancel* it (`CancelPayoutBatch`, which returns the amounts).
- **Payout events update the ledger** (`partners.payout.updated` fires):
  - paid: the money goes out to cash;
  - failed or canceled: it returns to the payable balance (a retry that succeeds takes it out again);
  - returned (a bounced transfer): it is owed again.

  Manual transfers wait for staff to mark them paid in gofilament's *Payouts* screens.
- **Balances.** `Balances` shows pending, payable and in-transit amounts. Statements show each payout.

**Recorded by hand.** Staff record a payout they made outside the system (*Partners → Record payout*, `RecordPayout`). It comes off the payable balance, needs the payout account step done, and can't be more than the balance.

`DuePayouts` lists partners at or over their program's threshold.

---

### An earnings calculator

`Manager.Earnings(ctx, kind)` has the numbers a public page needs to show what a new partner earns, one entry per tier
with the lowest first. Each plan's monthly price comes with:

- `Monthly` and `Setup`: the share of an agent, or of a reseller whose customers the platform bills;
- `Cost`: what a reseller that bills its customers itself, or a distributor, pays the platform;
- `Wholesale`: what the platform keeps when it bills at a reseller's own price, for prices on `Settings.WholesaleListID`.

They come from the program, tiers and price lists as they are now, so cache the result for a few minutes. Publishing them
shows everyone your margins.

## 7. Resellers (`platform_bills`)

The platform bills the customer at list price. The reseller manages the customer and earns its tier's discount as margin. Microsoft CSP and similar programs work the same way.

  - `platform_bills` (the default): the platform bills the customer;
  - `platform_bills` is the default and is available now;
  - `partner_bills`: the reseller buys and bills its customers itself (section 8).
- **Tiers** set the reseller's **discount**, which is its margin. The agreement can quote it with `{{tier.discount}}`.

### Getting customers

- **Inviting an existing customer** (*Invitations*, `InviteCustomer`):
  - The customer sees the invitation in *Your partner* in its own panel, matched by its tenant or by its billing or user email. It accepts or declines there.
  - Until it accepts, the reseller can't see the customer or order for it.
  - Accepting makes the reseller its partner of record. A reseller replaces an agent, and a customer that already has a reseller is refused. To take over another reseller's customer, use a transfer (section 9).
- **Creating a customer** (*Customers → New*, `CreateCustomer`):
  - Your `Options.ProvisionCustomer` makes the tenant and its first user. With `partnerpanels.AgentOptions.Setups` the
    form also asks for a ready-made setup, such as the kind of shop, and passes its key as `NewCustomer.Setup`.
  - The module adds the billing customer, and the reseller becomes its partner right away.

### Ordering

`Order`, `ChangeOrder`, `CancelOrder` and `ResumeOrder` (*Customers*: Order, Change plan, Cancel, Keep) work on billing subscriptions:

- only for the reseller's current customers;
- only while the reseller is active and not restricted.

Invoices go to the customer from the platform, at list price. *Pay link* gives the link of an open invoice, for the reseller to forward.

### Margin

- **What it earns.** Every paid invoice of a reseller's customer earns a `margin` record: the tier discount (at the invoice's issue date) of the paid amount before tax, and the tier's setup rate of its setup fee (fixed terms replace both).
- **How it's handled.** Margin goes through the same machinery as commissions:
  - a hold period (*reseller hold days*, default 30);
  - reversal and clawback on refunds and credit notes;
  - the same ledger accounts, payouts and statements.
- **Tier reviews.** Margin records count as the reseller's revenue at tier reviews, so its discount grows with its sales.

## 7a. Resellers who set their prices (`partner_price`)

Resellers can sell at **their own prices** while the platform invoices and collects. Staff choose the mode in the
offer, at approval or with `SetBillingMode`; a distributor chooses it when it invites a reseller
(`InviteResellerAs`); customers attributed while a reseller is in it
(`Attribution.Mode`) stay on it, and later customers follow a change of mode.

- **Wholesale.** Each such reseller has its own price list (`PriceList.PartnerID`), copied from
  `Settings.WholesaleListID` when it moves to the mode. `Wholesale` is what the platform keeps per unit and period; a
  price that isn't on the list can't be sold at the reseller's prices. Tiers don't move it. A distributor's reseller
  has no list of its own: its wholesale amount is what it pays its distributor (`Cost`, the distributor's price
  lists), which can't be below what the distributor pays the platform.
- **Prices.** `SetSellPrice(partner, price, amount, setupFee, by)` sets what customers pay before tax, never below
  wholesale. `Partner.SellPrices` keeps the history; the first one marks the "Your prices" onboarding step done.
- **Prices per customer.** `SetCustomerPrice(partner, tenant, CustomerPriceRequest{PriceID, Amount, SetupFee, By})`
  sets one customer's own amount and/or setup fee (nil: the reseller's default; both nil clears), kept on
  `Attribution.Prices`. Each amount is taken from the customer, then the reseller's default, then the list price. The
  amount can't be below wholesale and follows the same notice rule; a setup fee applies at once (charged on a first
  invoice). `OrderRequest.Amount` and `.SetupFee` set them while ordering; `CustomerPrices(partner)` lists them, and
  a wholesale rise raises customer amounts too. Resellers manage them on the *Customer prices* screen.
- **Invoices.** The billing's `UsePricer` (registered by `New`) bills those customers at the reseller's price (and
  setup fee), at least wholesale, tags each priced line with its cost (`billing.LineCost`) and notes "Billed on behalf
  of …" on the invoice. Gateway-run prices can't be resold.
- **Notice.** A change reaches an existing customer from its first renewal at least `Settings.PriceNoticeDays`
  (default 14) later; `EventPriceChanged` fires once per customer with `Event.PriceChange` (old and new price, the
  renewal it starts from). New customers pay the current price at once. A wholesale rise above a reseller's price
  raises it to wholesale (`EventFloorRaised` for staff, and the customer notices).
- **Collections.** A paid invoice earns a `collection` (`Commission.Kind`): the priced lines less their cost, plus the
  whole setup fee, less the card and gateway fee (`Settings.CollectionFeeRate` and `CollectionFeeFixed`). It is held
  for `ResellerHoldDays` and paid out like a margin, posting from the "Collected for partners" account. Refunds and
  credits take back from the reseller first (before tax), up to what it got. `OwedToPartners` totals what is held
  for all partners.
- **Distributors' resellers.** Their priced lines also carry the distributor's own cost (`billing.LineUpstream`). A
  paid invoice then earns the distributor a `supply` ("From your resellers"): the reseller's wholesale amount less
  the distributor's cost, held like the reseller's collection. Fees and credits stay with the reseller; refunds take
  back the distributor's share in proportion. Distributors get Earnings, Payouts and Payout account screens for it.
- **Downgrade credit.** When a plan change leaves the customer credit (`Customer.Credit`), the credit remembers the
  cost in it (`Customer.CreditCosts`); the invoice it comes off tags the credit line with that cost, so the reseller
  gives back its part of the credit and the platform only its wholesale part.
- **Screens.** The reseller gets Your prices and Money (collected, on hold, available, paid out, per customer); staff
  get the Partner's prices settings and "Owed to partners" on the program dashboard.

## 8. Resellers who bill (`partner_bills`) and distributors

In this mode the partner buys from its seller and bills its own customers. Microsoft CSP (indirect) and 3CX work the same way. The seller is:

- the platform, for a reseller with no distributor and for a distributor;
- the distributor, for a reseller it brought in (`Partner.ParentID`).

### Partner-billed subscriptions

- **Who pays.** A partner-billed reseller's orders create billing subscriptions with `BilledTo` set to the reseller. The platform never invoices the customer, but the customer gets its plan's features as usual.
- **Billing events.** Billing fires `saas.subscription.period_started` for every paid period: on ordering, at the end of a trial, and at each renewal. Plan changes fire `saas.subscription.plan_changed`, with what the plan moved from and the old period.
- **Accepting an invitation.** When a customer accepts a partner-billed reseller's invitation, its existing subscription is billed to the reseller from the next renewal.

### Cost and price lists

- **Cost** (`Cost`) is what a partner pays per unit and period. It comes from the most specific matching price list owned by its seller:
  1. a list for the partner;
  2. a list for its tier;
  3. a list for everyone;
  4. otherwise, the list price less its tier's discount.
- **Who writes the lists.** Staff write the platform's lists (*Price lists*). A distributor writes the lists it sells to its resellers at, in its own panel.

### Charges and statements

- **Charges.**
  - Each period becomes a `Charge` at cost for the reseller.
  - When the reseller belongs to a distributor, the distributor also gets a charge at its own cost from the platform.
  - A plan change mid-period credits what's left of the old price and charges the rest at the new one. A change of interval credits the rest and starts a new full period.
- **Statements.** In the first `RunDue` of each month, last month's charges go onto one statement per seller, buyer and currency. Each statement is a consolidated invoice with a line per subscription:
  - the platform's issuer issues it to a partner;
  - the distributor's own issuer (in its tenant scope) issues it to the distributor's resellers.

  A total of zero or less is carried to the next month.
- **Due dates and payment.**
  - A statement is due after the buyer's tier payment terms. The statement record keeps this due date; the invoice shows the issuer's terms.
  - Platform statements can be paid through billing's pay link (`StatementPayLink`).
  - A distributor records its resellers' payments in its panel. Staff can record any payment (*Partner statements → Record payment*).

### Paying statements: invoice, card or prepaid

A partner chooses how it pays the platform's statements (`Partner.PayBy`; *Payment* in its panel, or *Pays statements* on the staff edit form):

| Pay by | How it works |
|---|---|
| `invoice` (default) | It pays by any means: the statement's pay link, or a bank transfer that staff record. |
| `card` | It saves a card through `CardLink` (*Save a card*). Saving one switches it to card. Each platform statement is charged to the card when it is issued. A failed charge fires `partners.statement.charge_failed` and is retried once a day by `RunDue`, up to 4 tries. After that the overdue rules apply. |
| `prepaid` | It tops up a balance: *Top up* issues a prepayment invoice with a pay link (`TopUp`), or staff record a transfer (`RecordTopUp`, idempotent on its reference). |

How the prepaid balance works:

- It is a ledger account (`partner:{id}:prepaid`) that can't go below zero.
- Statements are paid from it as far as it goes, when they are issued and again after each top-up.
- Orders are refused unless the balance covers what the partner already owes plus the new order.

Card and prepaid apply to the platform's statements. A distributor's statements to its resellers are settled between them.

### Tax

- **Reseller invoices to customers** carry the reseller's own tax (`Partner.Tax`: name, rate, prices inclusive or not), which it sets in *My program*. `Options.CustomerTax` can decide per customer instead (VAT by country, reverse charge).
- **The platform's statements** carry `Options.StatementTax(buyer)`.
- **A distributor's statements** to its resellers carry the distributor's own tax.

### Credit and overdue

- **Credit limits.** A credit limit per currency, set on the partner or on its tier, caps what it may owe: open statements plus unbilled charges.
  - An order or plan change that would go past the limit is refused with `ErrCreditLimit`.
  - A distributor's own limit is checked too.
  - No limit set means no limit.
- **Overdue statements.** A statement unpaid *partner grace days* (default 7) after its due date suspends the partner, so it can't take new orders.
- **Customers at risk.** Its customers keep service. After *customer grace days* (default 14), `partners.customers.at_risk` fires.
- **Moving customers.** *Move customers to direct billing* (`MoveToDirect`) stops billing a reseller's customers to it: the platform invoices them from their next renewal, and the reseller stops being their partner.
- **Paying up.** Paying the overdue statements lifts the suspension automatically.

### The reseller's own invoices

- **Invoicing.** For each period, and for each mid-period change that costs more, the reseller invoices its customer:
  - at its own prices (*My prices*; the list price when not set);
  - from its own invoice issuer, which is created with its company details;
  - numbered in its own sequence.
- **Payment.** `CustomerPayLink` is a signed link (`Options.LinkKey`). The customer pays through the reseller's own gateway (`Partner.GatewayID`, in the reseller's tenant scope), and the payment is recorded on the reseller's invoice.

### Distributors

- **Inviting resellers.** A distributor invites resellers from its panel (`InviteReseller`). They apply through the link and staff approve them.
- **Buying from the distributor.** These resellers are partner-billed, buy from the distributor, and are listed under *Resellers*.
- **Onboarding.** Distributors, and resellers who pay, have *billing setup* in their checklist instead of a payout account.

#### Results, targets and news

*Results and targets* lists a distributor's approved resellers, the one with the most new customers first
(`ResellerResults`, `ResellerResult`). For this month and the five before it, each has:

- **New customers:** those who became its customer in the month.
- **Lost customers:** those who left the reseller, and those whose plan ended. `Options.PlansEnded` tells the last one;
  leave it out and only customers who left count.
- **Bought from you:** its charges, or for a reseller who sets its own prices the wholesale part of what its customers
  paid, before tax.
- **Target:** new customers, an amount, or both (`SetTarget`). It counts from the current month until it is changed;
  past months keep theirs. The reseller sees it on its dashboard.

A reseller needs its distributor when it has gone quiet (`QuietDays`, 45 days without a new customer), when 80% of its
credit limit is used (`CreditWarning`), or when a statement is late. The distributor sees numbers only, never who the
customers are.

`RunDue` calls `RemindCredit` at most once an hour. It fires `EventCreditWarning` with `Event.Partner`, `Event.Credit`
and `Event.Distributor` (nil when the partner buys from the platform) at 80% of a limit and again at the limit, once
each until the partner owes less. Distributors near their own limit get it too. `Reminders.Off` stops it.

*News and material* sends a title, a text and a link to all resellers, or to some (`SendNews`). `EventNewsSent` has
`Event.News` and `Event.Partners`, who get it; the app writes the email. Resellers read it in *From your distributor*,
and the distributor sees who opened it and when. Taking it back (`RemoveNews`) removes it from the panel, not from
anyone's inbox. In *My team* the reseller's screen belongs to *Sales kit*, or to *Customers* without one.

#### Extra rewards, areas and registered leads

*Extra rewards* promises resellers something for reaching a goal between two days (`OfferReward`): new customers (all, or
only those whose plan runs and isn't a trial), an amount they buy, or both. Each reseller sees it in *Extra rewards* and
on its dashboard, with how far it is. `RunDue` calls `CountRewards` at most once an hour. It fires `EventRewardReached`
once for each reseller who gets there, and keeps counting for two days after the last day (`PayingGrace`, 30 days, when
only customers who pay count). The distributor hands the reward over itself and says so (`GiveReward`,
`EventRewardGiven`); no money moves in the ledger. `EventRewardOffered` has who can get it in `Event.Partners`.

*Areas* are the towns or districts a reseller works in (`SetAreas`, on *Results and targets*). They block nothing: they
show when the distributor passes a shop lead on, and when a reseller registers a lead in an area that is only another's.

*Registered leads* protect a reseller's lead from the distributor's other resellers (`ClaimLead`, for 60 days and at most
50 at once unless the distributor changes its `ClaimRules` or switches them off):

- With `AgentOptions.Leads`, an open lead has *Register with your distributor*. It needs a phone number or email address.
- While it is protected, the other resellers of that distributor can't register, invite or create that business. The
  refusal doesn't say who has it. A business that signs up by itself isn't stopped.
- The distributor sees the name and the place, never the phone number or email address, nor who became a customer. It can
  give more time (`ExtendClaim`) or let the lead go (`EndClaim`, which fires `EventLeadReleased`).
- `partnerpanels.WinLead` ends it when the business becomes the reseller's customer (`WonClaims`).

## 9. Changing partner

Changing partner follows Microsoft CSP partner transfers.

- **Who can ask** (`RequestTransfer`):
  - the customer, to go direct (*Leave this partner* in *Your partner*);
  - a reseller, to take over a customer of another partner or a direct one (*Transfers → New*, by the customer's billing email);
  - staff, for one customer or all of a partner's (*Move all customers*, `TransferAll`).
- **Consent.** A reseller's request waits for the customer to accept or decline it in *Your partner*. The customer's own requests and staff moves are consented already. There is one open transfer per customer.
- **The old partner** is told. It can **dispute** a transfer (*Dispute*, with a reason), which holds it for staff to *Let it go ahead* or *Decline it*. It can't block the move itself.
- **When it happens.**
  - By default, at the end of the current period. Billing runs a hook just before the renewal (`Billing.BeforeRenewal`), so the new period is already billed to the new partner, or to the customer.
  - With no live subscription, it happens at once.
  - Staff can make a transfer immediate (*Move now*, or an immediate staff move). Setting *Allow immediate transfers* lets customers and partners ask for that themselves. A partner-billed period is then split: the old partner is credited for what is left and the new partner charged for it.
- **On completion:**
  - the old partner-of-record period ends and a new one starts (`Source` *transfer*), so commissions and margin follow;
  - the subscription is billed to the new partner if it bills its customers, or else to the customer, from its next renewal;
  - the old partner's delegated access ends;
  - invoices already issued stay with whoever issued them.
- **Records.** Every step is in the transfer's history, which the customer, both partners and staff can see.

## 10. Delegated admin access

Delegated access follows Microsoft's GDAP.

- **Asking and approving.**
  - A reseller asks for a role in its customer's panel for some days (*Customers → Ask for access*, `RequestAccess`). Roles come from `Options.AccessRoles`, and the length is capped by *Longest delegated access* (default 90 days).
  - `Options.NewCustomerAccess` gives the reseller that creates a customer one role in its panel from the start, for some days, to set it up: nobody is there yet to approve a request. The customer sees it on *Your partner* and can end it.
  - The customer approves or declines in *Your partner*, and can revoke at any time.
- **When access ends.** Access ends when it expires (`RunDue`), when the customer changes partner, and when the partner is terminated. While the partner is suspended, the access is paused.
- **Opening the panel.** The reseller's *Open their panel* link carries a signed token (`DelegationToken`, valid 12 hours and never past the grant).
- **What gofilament checks on every request** (`Panel.DelegatedAccess`, through `VerifyDelegation`): the grant is active, the partner is live, and it is still the customer's partner.
- **What the partner user can do.**
  - They act as themselves, in that tenant only, with the role's permissions. Role management and account pages are never included.
  - A banner says who is acting for whom.
  - The activity log records the user and the partner.
  - *Your partner* is hidden from a delegate, so a partner can't approve its own access.
- **Requirements.**
  - The customer panel needs `Roles`, and `Sessions` for the web.
  - API and Flutter requests send the token in `X-Delegation-Token`.
  - It needs gofilament v1.58.0 or later.

## 11. White-label

Resellers and distributors can replace the platform's brand with their own (*Brand* in their panel, `SaveBrand`).

- **What a brand holds:**
  - name and tagline;
  - logo, dark-mode logo and favicon: each either uploaded or given as an `https://` address (the address wins when both are set);
  - main and accent colours (hex);
  - font;
  - support email and phone;
  - the email sender;
  - an invoice footer;
  - *hide "Powered by"*;
  - a custom domain.
- **Who may use one.** Staff decide: every partner (*Program settings → White-label*), or only partners on tiers with *Own brand* (`Tier.WhiteLabel`). Staff can *Block brand* with a reason, which partners can't lift, and *Allow* it again. A suspended or terminated partner's brand is not shown.
- **Where it shows** (`partnerpanels.WhiteLabel`, on gofilament's `Panel.BrandUsing`, so the web pages and the Flutter client both use it):
  - **The customers' panel:** the brand of the customer's partner of record (`BrandForTenant`). Agents never brand the product. A reseller without a brand shows its distributor's.
  - **The partner's own panel:** `WhiteLabelOptions{Partners: true}` (`BrandForPartnerTenant`).
  - **Its custom domain:** on any panel served there, including the login page before anyone signs in (`BrandForHost`).
- **Uploaded images:**
  - Logos and favicons are uploaded through gofilament's upload fields onto a golaravel storage disk (`Options.BrandDisk`, default `public`; local or S3). The upload base is golaravel's `pkg/storage`.
  - Logos take PNG, JPEG or WebP up to 1 MB; favicons PNG or ICO up to 256 KB.
  - SVG is refused, because a stored SVG can run scripts on the app's own domain.
  - The brand keeps the stored path (`LogoPath` ...) and resolves it to the disk's URL. On invoices the URL is made absolute with `BaseURL`.
- **Custom domains** are used only once verified:
  - Setting one gives a token. The partner adds a TXT record `_gofilament-verify.<domain>` holding it, then *Verify domain* (`VerifyDomain`).
  - A domain belongs to one partner only.
  - The *Brand* screen's View lists the records to create with copy buttons (`DomainRecords`): the TXT record, and a CNAME to `DomainTarget` (address records for a domain without a subdomain).
- **Serving custom domains** (`Options.Domains`, a `DomainProvisioner`):
  - Once a domain is verified, the module asks the hosting to serve it (`ServeDomain`):
    - `partners.GopleskDomains` adds it as an alias of the app on Goplesk (v1.6.0 or later);
    - Goplesk routes it to the app, and gets it a Let's Encrypt certificate at the first visit, once its DNS reaches the server.
  - Goplesk is called with the app's **domain token**, which can only manage that app's domains. Create it once with `POST /api/v1/apps/<app>/domain-token`.
  - A failure is shown on the *Brand* screen, retried every hour by `RunDue`, and can be retried with *Try again*.
  - Changing the domain stops serving the old one, and so does terminating the partner.
  - Without `Domains`, routing the domain is up to your deployment.
- **Emails.** `EmailSender(ctx, tenantID)` gives the sender name and address for a customer's emails when its partner set one. Your mailer must be allowed to send for that domain.
- **Invoices.** The invoices a partner issues carry its brand name, logo and invoice footer: partner-billed resellers' invoices to their customers, and distributors' statements. These are updated when the brand changes, is blocked or is allowed.
- **Requirements:** gofilament v1.59.0 or later, which brands the web pages per request.

### Themes

Partners can also choose how panels look: colours, dark mode, font, corners and spacing (gofilament's `pkg/panelthemes`).

```go
opts := partnerpanels.AgentOptions{Themes: &partnerpanels.ThemeOptions{Themes: themes, CanManage: isOwner, Write: writeWithAI, Changed: dropCachedBrands}}
partnerpanels.Reseller(resellerPanel, m, opts)       // Themes, and Customer themes
partnerpanels.Distributor(distributorPanel, m, opts) // Themes, and Reseller themes
partnerpanels.Agent(agentPanel, m, opts)             // Themes, for the agent's own panel only

partnerpanels.WhiteLabel(appPanel, m, partnerpanels.WhiteLabelOptions{Themes: themes, OwnTheme: planHasOwnColours})
```

- A customer's panel uses its own choice, else its reseller's, else the distributor's. A reseller's panel uses its own, else its distributor's.
- `ThemeOptions.Seasons` adds *Seasonal looks*: a reseller decorates its customers' panels, a distributor its resellers' and their customers', one by one and for some days. The nearest one's look wins. The app decides who sees it with `Seasons.WornBy` on each panel (see gofilament's documentation).
- Themes need no white-label tier: they change colours, not the platform's name. A suspended or terminated partner's choices, and those of one whose brand is blocked, reach nobody.
- An app with its own `Panel.BrandUsing` asks `themes.Resolve(ctx, tenant, m.AccountsAbove(ctx, tenant)...)`.

### Brand studio

Partners can make seals, business cards, letterheads, envelopes and email signatures for their own business (gofilament's `pkg/brandstudio`).

```go
opts := partnerpanels.AgentOptions{Studio: &brandstudio.Config{Store: designs, Key: []byte(secret), FilesURL: "/brand-files",
    Business: businessOf, SaveBusiness: saveBusiness, Seals: brandstudio.Access{CanView: isOwner, CanManage: isOwner}}}
r := partnerpanels.Reseller(resellerPanel, m, opts) // also Distributor and Agent
mux.Handle("GET /brand-files", r.Studio.Files)      // the downloads
```

- Without `Business`, the details come from the partner's record (`StudioBusiness`), without its logo file.
- `Studio.Items` adds *Leaflets & banners*: what partners sell the platform with. `SellingItems` builds it from the app's own subjects:

```go
opts.Studio.Items = partnerpanels.SellingItems(m, partnerpanels.SellingOptions{
    Subjects: func(ctx context.Context, s partnerpanels.Seller) ([]partnerpanels.Subject, error) {
        sub := partnerpanels.Subject{ID: "restaurants", Name: "Acme for restaurants", Text: "Orders from the table to the kitchen.", Photo: photoOf("table")}
        if o, ok := s.Cheapest(); ok { sub.Price = "From " + money(o.Amount, o.Price.Currency) + " a month" }
        return []partnerpanels.Subject{sub}, nil
    }})
```

  - `Seller.Offers` (`Manager.PlanOffers`) has the public plans with what the partner's own customers pay: a reseller's prices where it sets them, never its cost. A distributor has none: give it subjects that find resellers.
  - `Seller.Brand` is the white-label brand; write its name instead of the platform's.
  - The QR code is an agent's oldest active referral link, or a reseller's own site. Without one there is no code, and it never leads a reseller's customer to the platform.
  - When a price changes, the designs with the old one say so. A suspended partner's designs say they are no longer available.
- One handler can serve several panels and the app's own customers, when they share `Store`, `Key`, `FilesURL` and `Business`.

### Leads

`AgentOptions.Leads` adds who may become a customer of the partner (gofilament's `pkg/leads`), first in its menu.

```go
l, err := leads.New(leads.Options{Store: store}) // golaravel's pkg/leads
opts := partnerpanels.AgentOptions{Team: team, Leads: &screens.Config{Leads: l, CountryCode: "94", OnPass: tellReseller}}

// a customer or reseller joined: their lead is won
win := func(payload any) error { _, err := partnerpanels.WinLead(ctx, m, l, payload.(partners.Event)); return err }
events.Listen(partners.EventAttributed, win)
events.Listen("partners.partner.onboarding", win)

// every hour or so: each follow-up is given once
err = partnerpanels.RemindLeads(ctx, m, l, func(p *partners.Partner, due []*leads.Lead) { /* email Lead.UserID, or the partner */ })
```

- The owner is the partner's org (`TenantID`). The platform doesn't see a partner's leads in its panel.
- With a team, a member the owner limited sees only the leads they are in charge of; the owner and members nobody limited
  see all, and give leads to others.
- **Resellers** choose an offer from the plans at their own prices. It is written down and becomes the WhatsApp message.
- **Distributors** have two lists: `reseller-leads` (*Future resellers*) and `leads` (*Shop leads*), whose leads they pass
  on to their resellers. The reseller gets who it is, not the notes, and the distributor sees the stage it reaches.
- `WinLead` finds the lead by email address, for resellers also by phone. A shop that signs up with another address is
  marked by hand.

### Sales kit

`AgentOptions.SalesKit` adds what partners sell with, next to the leaflets of the brand studio (gofilament's `pkg/saleskit`): messages to copy or send with WhatsApp, presentations, price sheets.

```go
selling := partnerpanels.SellingOptions{Website: siteOf} // the same as the leaflets'
opts.SalesKit = &partnerpanels.SalesKitOptions{
    Selling: selling, Kit: saleskit.New(store), // golaravel's pkg/saleskit: the partner's own messages
    Ready: func(ctx context.Context, s partnerpanels.Seller) ([]screens.Item, error) {
        return []screens.Item{
            {ID: "hello", Kind: screens.KindMessage, Title: "First hello", Text: "Hello! I'm {name}. Prices start at {price}.\n{link}"},
            {ID: "deck", Kind: "Presentation", Title: "For shops", Link: deckOf(s.Partner)},
        }, nil
    },
    Values: func(ctx context.Context, s partnerpanels.Seller) map[string]string { return map[string]string{"price": lowest(s)} },
}
```

- `{link}` is an agent's referral link or a reseller's own site, `{name}` the partner. Without a link, the line it is in is left out: a reseller's customer is never sent to the platform.
- Everything is made when it is used, so a new price or brand reaches it at once. For a public page such as a presentation, `SellingOptions.Seller(ctx, m, org)` gives the seller again; `partners.ErrNotFound` means they no longer sell, so show nothing.
- A partner who is suspended or terminated has no kit.

### Campaigns and the partner's page

`AgentOptions.Marketing` gives each partner a page of its own where businesses leave their details, and campaigns: a link to that page for each post, ad or leaflet (gofilament's `pkg/campaigns`). It needs `Leads`.

```go
marketing, err := partnerpanels.NewMarketing(m, partnerpanels.MarketingOptions{
	Campaigns: campaigns.New(store), Leads: l, // golaravel's pkg/campaigns and pkg/leads
	Address:   func(ctx context.Context, p *partners.Partner) (string, error) { return "https://" + hostOf(p) + "/start", nil },
	Selling:   selling, // the same as the leaflets': what a page can be about
})
opts.Marketing = marketing

// GET /start and /start/{code} on the partner's host
v, err := marketing.Visit(ctx, org, code) // partners.ErrNotFound: 404
if !visits.IsBot(r.UserAgent()) && r.FormValue("look") == "" {
	err = marketing.Opened(ctx, v)
}
// what the visitor wrote
lead, isNew, err := marketing.Wrote(ctx, v, leads.Lead{Name: name, Phone: phone}, message)
```

- golaravel's `pkg/landing` draws the page and checks its form.
- The page is off until the partner switches it on or makes its first campaign, and gone while the partner is suspended.
- A lead knows its campaign. A customer counts when the lead is won. An agent's campaign also has a referral code of its own (`Visit.Start`), so a customer who signs up without leaving details counts too, once.
- `MarketingOptions.Pages` adds looks to choose from, photos and languages to *My page*, and the screen *Pages from my AI*:

```go
Pages: &partnerpanels.PageOptions{
	Brief:     briefOf,    // what the prompts say about a partner (golaravel's landing.Brief)
	Look:      signedLook, // an address to look at a page nobody else sees; serve it with marketing.Preview
	Picture:   pictureOf,  // of a look, for the choice
	Languages: languages, PromptLanguages: languages, Disk: "public", Directory: "partner-pages",
	Front:     ownDomainOf, // "" without a domain of its own; serve "/" there with marketing.Front
	TakenDown: tellThePartner,
}
```

  `Visit.Own` is then the HTML to show instead of the ready-made page (run it through `landing.Check`), and `Visit.Usual` says that the partner's own words belong to this visit. The partner's own page is for its page and for campaigns about the same thing. A distributor doesn't get the look with the prices.
- `marketing.Review(canSee, canEdit)` is the staff's list of partners' own pages. Put it in your platform's panel.
- A connected AI app can read the rules (`own_pages_prompt`), put a draft in place (`own_pages_draft`) and list the pages (`own_pages_list`). It can't publish.
- A subject with `Resellers` is for companies that may become resellers: who writes there goes to the distributor's *Future resellers*.

### Messages to many leads

`AgentOptions.LeadMessages` lets a partner write one message to many leads. The texts to start from are the messages of the sales kit.

```go
opts.LeadMessages = &partnerpanels.LeadMessageOptions{HandURL: signedAddress}
// every few minutes
err = partnerpanels.SendLeadMessages(ctx, m, l, *opts.LeadMessages, func(ctx context.Context, p *partners.Partner, msg *leads.Mailing, to *leads.Lead) error {
	return mail(to.Email, msg.Subject, msg.TextFor(to), replyTo(p), sayNoAddress(p, to))
})
```

- Emails wait ten minutes, so a mistake can be stopped, and at most `PerDay` go out in a day for one partner.
- Give every email a way to say no, and call `leads.Leads.StopMail` when it is used. That lead gets no more of them.
- WhatsApp is never sent by the app: `HandURL` marks the message as sent and goes on to WhatsApp, where the partner sends it.
- A limited employee writes only to the leads they are in charge of.
- Distributors write to future resellers. A shop is written to by the reseller who gets it.

#### Training

`AgentOptions.Training` adds short lessons about your product and how to sell it (gofilament's `pkg/training`), with questions at the end of each.

```go
opts.Training = &partnerpanels.TrainingOptions{
	Training: training.New(store),                                        // golaravel's pkg/training
	Lessons:  func(kind partners.Kind) []training.Lesson { return ... }, // none: no screen for that kind
	Values:   func(ctx context.Context, p *partners.Partner) map[string]string { return map[string]string{"app": "Acme"} },
}
```

- Everyone in the partner's team has the screen, also employees who may see nothing else. *My team* shows how far each one is.
- `{name}` and your `Values` are filled in where lessons say so, except in questions.
- The first person who finishes every lesson that isn't `Optional` completes the partner's `training` step, which counts as `certified` for tiers. A lesson you add later doesn't undo it.
- A distributor sees on *Results and targets* when a reseller finished.

#### Customer questions

`AgentOptions.Questions` lets resellers answer their customers' help chat before you do (gofilament's `support.Inbox`). It is off for each reseller until its owner turns it on, with **Who answers first?** on the screen.

```go
questions, err := partnerpanels.NewQuestions(m, partnerpanels.QuestionOptions{
	Service: chat, Panels: []string{"app"},        // golaravel's pkg/support, and the panels customers ask from
	PassTo:  "platform", PassName: "Acme",         // who gets what a reseller passes on
	Customer: workspaceName, OnNew: emailReseller, // names, and how a reseller hears of a new question
})
opts.Questions = questions
// once every panel is registered
questions.Attach(filament.SupportParent)
go questions.Run(ctx)
```

- Only conversations the assistant handed to a person, asked after it was turned on, by a customer of an active reseller. The customer reads "Kandy Computers will answer here."
- **Pass to Acme** moves one to you, with a note only you see. One that waited a day (`Wait`) moves by itself, and so do those of a reseller who turned it off, isn't active any more, or lost the customer.
- `Skip` keeps questions away from the reseller, such as those its own people asked while they worked in a customer's workspace.
- In *My team* it is an area of its own. Turning it on or off needs *My program*.

#### Demo shops

`SalesKitOptions.Demos` adds a screen with workspaces full of examples, one of each kind the app has, that the partner makes itself and shows to customers. It opens them, or sends the address, username and password with WhatsApp.

```go
opts.SalesKit.Demos = &partnerpanels.DemoOptions{
    List: demos.List, // every kind for this partner: made or not, its address and sign-in
    Make: demos.Make, // starts making one, in place of the one before; List says DemoMaking until it is there
}
```

- `Make` returns at once and does its work in the background. The screen looks again every ten seconds.
- Partners pass the sign-in on, so give it few rights: a manager of the demo, not its owner.
- It belongs to the *Sales kit* area of *My team*: who may change that area makes demos. AI apps get `demo_shops_list` and `demo_shops_make`.
- Keep demos out of your bills, commissions and statistics, and remove them after a while: the sales in them get old.

### Quotes and invoices

`AgentOptions.Sales` adds what a partner writes for its own work, such as setup, training or a printer (gofilament's `pkg/sales`). It is apart from the platform's own bills and from a reseller's customer invoices.

```go
site, err := papers.NewSite(papers.SiteOptions{Sales: engine, Key: key, Path: "/papers", // golaravel's pkg/sales
	OnAnswer: func(ctx context.Context, org string, q *papers.Quote) {
		partnerpanels.QuoteOnLead(ctx, l, org, q)
		// tell the partner
	}})
opts.Sales = &sales.Config{Sales: engine, Site: site, Books: books, Base: addressOf, Send: email, Key: key, WhatsAppURL: "/papers-whatsapp"}
r := partnerpanels.Agent(panel, m, opts)
mux.Handle("/papers/", site)
mux.Handle("GET /papers-whatsapp", r.Sales)
```

- The owner is the partner's org (`TenantID`), and the business on the papers is the partner's.
- **Who can be chosen:** a reseller's customers, a distributor's resellers, and open leads. An agent's customers aren't there, because an agent doesn't see their names. Anyone can be typed.
- **A plan can come with a quote** as a line of text at the partner's own price. It isn't part of the total: the plan is billed as always.
- A quote for a lead moves the lead on to *offer*, and the answer is written on it.
- Call `partnerpanels.RunSales(ctx, m, engine, made)` every hour: it writes the repeating invoices of every partner whose day has come and catches up with the books. `made` gets the new drafts, to tell the partner.

### Devices

`AgentOptions.Devices` adds the equipment a reseller or distributor sells or lends (gofilament's `pkg/devices`), in the *My sales* menu. Agents don't get it, because they see no customers' names.

```go
engine, err := things.New(things.Options{Store: store}) // golaravel's pkg/devices
opts.Devices = &devices.Config{Devices: engine}
```

- The owner is the partner's org (`TenantID`). Customers of a reseller and resellers of a distributor can be chosen, and any other name typed.
- An employee who sees only their own customers sees the stock, the devices of those customers, and what they gave to a typed name.
- No money is written: buying is in *My costs* and selling in *My sales*.

### Costs and supplier bills

`AgentOptions.Costs` adds what a partner spends (gofilament's `pkg/costs`), in a *My costs* menu.

```go
engine, err := spending.New(spending.Options{Store: store, Books: books, Currency: currencyOf}) // golaravel's pkg/costs
opts.Costs = &costs.Config{Costs: engine, Disk: "private", OnClaim: tellThem}
```

- The owner is the partner's org (`TenantID`). Every cost and payment goes into the books of that org.
- **Employees hand in what they paid themselves** in *Costs I paid*, and see only their own. It needs a `Team`, and no area: like payslips, everyone who works for the partner has it. Who may change the `costs` area says yes or no and pays them back.
- `Disk` keeps the photos of receipts. Use a private one.
- Call `partnerpanels.RunCosts(ctx, m, engine, made)` every hour: it writes the repeating costs of every partner as bills to pay, and catches up with the books. `made` gets the new bills, to tell the partner.

### Goals and commission

`AgentOptions.Goals` gives a partner's employees a goal for each month and works out their commission (gofilament's
`pkg/goals`), in the *My team* menu. It needs a `Team`.

```go
engine, err := selling.New(selling.Options{Store: store, Sales: selling.WonLeads(leads, colombo)}) // golaravel's pkg/goals
opts.Goals = &goals.Config{Goals: engine, Currency: currencyOf}
pr, err := payroll.New(payroll.Options{Store: store, Earned: engine.Earned}) // the payroll of opts.Salaries
```

- A sale is a lead that was won, and counts for who looks after it. The screen says of each whether the customer signed up,
  or somebody marked it as won by hand: the partner pays, so the partner should look.
- The commission is on the payslip of the month by itself, when the employee is on the payroll with their sign-in. The
  screen says so if not.
- The area `salaries` decides who sees everyone's goals. Employees see only their own. AI apps don't have them.

### Day plan and leave

`AgentOptions.Plan` gives everyone in the partner's team a plan of their days, and their leave (gofilament's `pkg/planner`).

```go
engine, err := days.New(days.Options{Store: store, Location: colombo, Also: partnerpanels.PlanSources(m, leads)}) // golaravel's pkg/planner
opts.Plan = &planner.Config{Planner: engine, OnLeave: tellThem, OnGiven: tellThem}
pr, err := payroll.New(payroll.Options{Store: store, Unpaid: engine.UnpaidDays}) // the payroll of opts.Salaries
```

- *Day plan* has the tasks, visits and calls somebody planned, and the leads and customers (a distributor's: resellers) with
  a follow-up day. What is written down about those is kept on the lead or in the customer's onboarding note.
- **Everyone has it, whatever else they may use**, like *My leave*. A limited member sees only what they do themselves, and
  leads and customers only with those areas. The owner, and users nobody limited, see everyone's and give tasks.
- *Leave* is for the owner and who has the area `salaries`: say yes or no, write down leave that was agreed on, and choose
  how many days there are in a year. The law is not checked.
- *Hand over* on *My team* gives open tasks to someone else too.
- Call `partnerpanels.RemindPlan(ctx, m, engine, send)` from the time in the morning when each one's day should go out. It
  is given once a day, without leads and customers: those have reminders of their own.
- AI apps have the plan (`plan_list`, `plan_add`, `plan_done`, `plan_move`), but not leave.

### Salaries

`AgentOptions.Salaries` adds the salaries of a partner's own employees (gofilament's `pkg/payroll`) to its *My team* menu.

```go
opts := partnerpanels.AgentOptions{Team: team, Salaries: &payroll.Config{Payroll: pr, Books: books, Key: []byte(secret), FilesURL: "/payslips"}}
r := partnerpanels.Reseller(resellerPanel, m, opts) // also Distributor and Agent
mux.Handle("GET /payslips", r.Salaries)             // the payslips as PDFs
```

- The owner is the partner's org (`TenantID`). Add `payroll.Accounts()` to the chart of its books.
- Only the partner's owner sees salaries, and members the owner gave the area `salaries`. AI apps don't have them.
- Employees sign in as people of *My team*; someone who never signs in can be paid too.
- Whoever may see the partner's accounting sees salary payments there, by name.
- One handler can serve several panels, when they share `Payroll`, `Key`, `FilesURL` and `Business`.

## 12. Screens

**Super admin** (`partnerpanels.PartnersAdmin`), group *Partners*:

| Screen | What it does |
|---|---|
| Applications | the review queue (a badge counts waiting applications): answers, duplicates, review, approve, reject |
| Partners | profile, checklist, tier and pin, balances, history. Actions: mark a step, pin or unpin a tier, review the tier, record a payout, suspend, reactivate, terminate. |
| Invitations | invite by email; copy the link |
| Tiers | benefits and criteria |
| Agreements | write and change them, also with AI; for whom, how to sign, required with a deadline; read and print |
| Signed papers | copies signed by hand: open the pages, say they are right or send them back |
| Acceptances | the records, with an integrity check, the signed document to print, and countersigning |
| Commission programs | rules, window, hold, payout threshold (agents only) |
| Commissions | filter by status; approve, void, claw back |
| Partner payouts | every payout, recorded or sent, with its status |
| Partner payout batches | make draft batches of what is due; review, approve and send, or cancel (with agents or resellers) |
| Program settings | join mode and pause per kind, reapply days, tier review, downgrade after, reseller hold and grace days, extra application fields, onboarding steps |
| Price lists | the platform's partner costs, for everyone, a tier or a partner (with resellers or distributors) |
| Partner statements | every statement, with its lines; record a payment; pay link (with resellers or distributors) |

The Partners screen also edits a partner's:

- billing mode;
- distributor;
- credit limit.

It also has *Move customers to direct billing* and *Record top-up*. The edit form sets how the partner pays and its tax, and the partner view shows its prepaid balance.

A dashboard widget shows:

- waiting applications;
- active and onboarding partners;
- commissions on hold;
- payouts due.

**A reseller's own panel** (`partnerpanels.Reseller`) has the same program, agreements, payouts and statement screens as an agent's. It adds:

| Screen | What it does |
|---|---|
| Customer onboarding | the step each customer is at, who is stuck, follow-ups, and a message to send (section 3a) |
| Customers | its customers with full billing details, plan, status and renewal. Actions: create a customer, order, change plan, cancel, keep, pay link. |
| Invitations | invite an existing customer by email; see the answers; withdraw |
| From your distributor | news, material and lessons its distributor sent (resellers with a distributor) |
| Earnings | its margin per invoice (platform-billed resellers) |
| My prices | list price, its cost and its own price per plan; edit its price (partner-billed) |
| Bills | its statements, with a pay link for the platform's (partner-billed) |
| Customer invoices | the invoices it issued its customers, with pay links (partner-billed) |
| Payment | how it pays statements (invoice, card, prepaid), its card, prepaid balance and what it owes. Actions: save a card, change how it pays, top up, pay a top-up. Partner-billed resellers and distributors. |

Partner-billed resellers also choose the gateway their customers pay through, in *My program*. Platform-billed resellers don't see the partner-billed screens, and partner-billed ones don't see Earnings, Payouts or Statement.

**A distributor's own panel** (`partnerpanels.Distributor`): program and agreements, *Resellers* (invite one), *Reseller onboarding* (section 3a), *Results and targets* and *News and material* (section 8), *Price lists* (what its resellers pay), *Statements* (from the platform), and *Reseller statements* (what it issued; record payments).

**The customer's panel** (`partnerpanels.CustomerPartner`): *Your partner* shows:

- the reseller looking after it, with *Leave this partner*;
- reseller invitations and transfer requests, with Accept and Decline;
- access requests, with Approve and Decline;
- active access, with Revoke.

A reseller's panel also has:

- *Transfers*: take over a customer; see customers coming and leaving; dispute; withdraw.
- *Customer access*: its grants, with *Open their panel* and *Give up*.

On *Customers* it also gets *Ask for access* and *Open their panel*.

Resellers and distributors also get *Brand*: their brand (with logo and favicon uploads), the CNAME and TXT records to add for their domain, *Verify domain*, the serving state, and *Try again*. Staff can *Block brand* and *Allow brand* on a partner, set a tier's *Own brand*, and turn on white-label for everyone in settings.

Staff get *Transfers* (with a badge for disputes; let a transfer go ahead, decline it, move now, cancel), *Delegated access* (revoke), and *Move all customers* on a reseller.

**An agent's own panel** (`partnerpanels.Agent`): a tenant panel whose tenant is the partner org (`Partner.TenantID`), or set `AgentOptions.PartnerOf`. Each screen shows only that partner's records:

| Screen | What it does |
|---|---|
| My program | status, tier, what to do next, the onboarding checklist; edit the company profile |
| Agreements | read the version rendered for them; print it; sign it on the screen or on paper, or accept it (recorded with the user, IP and browser) |
| Referral links | share links, clicks and sign-ups; add a code; turn one off (agents) |
| Customer onboarding | the step each referred customer is at, who is stuck, follow-ups (section 3a) |
| Customers | referred customers with a masked name ("A*** L***"), plan and status; never their details |
| Commissions, Payouts, Statement | their money: owed, on hold, paid, and each payout's status |
| Payout account | set up how it is paid (gateway and details); finish at the gateway (a new tab, or the browser in the apps; the screen reloads when they come back); check status |

Widgets: what they are owed, what's on hold, customers and tier, progress to the next tier, and (agents) **Your referral links**: each active link with *Copy link*, *Share* (the system share sheet, with `AgentOptions.ShareMessage` as its text) and a QR code to scan, on the web and in the Flutter app. `AgentOptions.ShareText` replaces the widget's description.

---

## 12a. A business's own resellers (Trade)

Everything above sells **your app's plans**. A tenant of your app (a shop on a SaaS) can also have resellers and
distributors **of its own**: they buy its products at a discount and sell on, at their own prices. The same manager keeps
them; two options say so:

```go
shops, err := partners.New(partners.Options{
	Store:  store, Config: partners.Config{Resellers: true, Distributors: true},
	Scope:  partnerpanels.PanelScope, // which tenant a request is for: each has its own programs
	Trade:  myTrade{},                // what a reseller buys, and on which account
	Events: events.NewDispatcher(),   // not the one of your own partners: the events have the same names
	SiteURL: siteOf, Prefix: "/resellers", PortalURL: "/trade", LinkKey: key,
})
partnerpanels.TradeAdmin(shopPanel, shops, partnerpanels.TradeOptions{Can: can})
partnerpanels.TradePortal(resellerPanel, shops, partnerpanels.TradePortalOptions{SendResetLink: mail})
shops.Routes(router) // the application form, at /resellers/apply/{reseller,distributor}
```

- `Trade` is implemented by the app. `Open` gives a partner an account to buy on at its discount, and is called again
  when the discount changes; `Close` takes the discount away; `Prices`, `Bills` and `Owed` are for their panel. A call
  that fails is shown to staff and tried again by `RunDue`.
- `Scope` keeps the tenants apart in one store. A context without a tenant fails with `ErrScope`. In a schedule, use
  `partners.ForScope(ctx, tenantID)`; every `Event` says its `Scope`.
- No workspace is made for them. They choose a password when they join and sign in to `TradePortal`: prices, purchases,
  what they owe, agreements, and for a distributor its resellers.
- Whom staff invite can buy at once, after accepting a required agreement. Someone who applies, or whom a distributor
  invites, waits for a yes.
- The discount comes from the level (`Tier`), or from their own terms. There are no commissions, statements or payouts.
- `Trade` can't be combined with `Billing` or agents. For people who earn commission use `affiliates`.
- `panels.Start` is a screen for a tenant whose affiliate programs are off: what they are, and a button that turns them on.

---

## 13. Storage

`partners.Store` keeps every record as a JSON document with a few indexed lookup columns, in one table (`partner_docs`, with an optional prefix) on SQLite, MySQL or Postgres (`NewSQLStore`). `NewMemoryStore` is for tests. Updates are optimistic (a version per record), and every manager method retries on conflicts.

## 14. Not in this release

Each of these is either for the app to do or comes in a later phase:

- **Emails:** send them from the events.
- **PDF copies** of agreements and statements: use `Options.Archive` and `Statement`.
- **Document uploads** on the application form.
- **EU VAT number (VIES) validation.**
- **Prices a platform-billed reseller may set within limits:** later.
