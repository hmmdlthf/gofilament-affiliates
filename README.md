# gofilament-affiliates

A multi-tenant, source-agnostic **affiliate engine** for [golaravel](https://github.com/hmmdlthf/golaravel) and [GoFilament](https://github.com/hmmdlthf/gofilament) apps.

Each tenant (a shop on your SaaS, or the app itself) runs its own affiliate program. People refer customers or take orders and earn commission on the sales **your app pushes in**. The engine does not know what a sale is made of: a POS, a web shop and a booking system can all feed it.

- **Tenant scope** from the context, like golaravel `payment` and `ledger`. Every record has a `TenantID`, and it fails closed.
- **Programs and plans:** currency, join mode, hold days, payout threshold, coupon discount and name masking per tenant; commission rules (percent or fixed, per sale or per unit, for everything, a category or chosen products, for the first purchase, N months or for life).
- **Affiliates:** applications, signed invitation links, approve, reject, suspend, reactivate and terminate with a status history, a profile with payout details, and their own sign-in (an email and a golaravel `hash` password, plus a reset token), so your app needs no user table for them.
- **Codes and attribution:** codes unique per tenant with click and signup counts, a signed referral cookie, first or last touch, an attribution window, and a self-referral hook.
- **Commissions** on hold, then payable, then paid. Refunds and voids reverse them in proportion, and a negative balance is carried forward.
- **Money in golaravel `ledger`,** per tenant, with idempotent keys: `affiliate:{id}:hold`, `:payable`, `:in_transit` and `:paid`.
- **Payouts:** record cash, bank or credit payouts, or send batches through golaravel payout drivers (Stripe Connect, PayPal, `manual_payout`) in the tenant's own payment scope.
- **Events** for your own books. The engine never touches your tables.
- **SQL store** (SQLite, MySQL, Postgres, with an optional table prefix) or a **memory store**.

The engine is `affiliates`. `panels` has the GoFilament screens: `Admin` for the business and `Portal` for its affiliates.

## Partner programs

The module also runs the programs of a **platform's own partners**: agents, resellers and distributors who bring or
serve the platform's subscribers.

| Package | What it is |
|---|---|
| `partners` | the programs: applications, onboarding, agreements, tiers, commissions, margins, price lists, statements, payouts, transfers, delegated access, white-label. See [docs/partners.md](docs/partners.md) |
| `partnerpanels` | their screens for the platform, each kind of partner and the customer, and their [AI tools](docs/partner-ai-tools.md) |
| `billing` | what the programs need from the app's recurring billing. [gofilament-saas](https://github.com/hmmdlthf/gofilament-saas) provides it as it is; other billing can implement `billing.Service` |
| `treebill` | accounts in a tree bill the accounts directly below them. See [docs/tree-billing.md](docs/tree-billing.md) |

Which one to use: `affiliates` when each shop runs a program of its own on sales the app pushes in, `partners` when the
platform pays or bills partners on its subscriptions, or when each shop has resellers who buy its products at a discount. An app can use both. They keep separate records and calculate
commissions separately. This module never imports gofilament-saas.

## Install

```bash
go get github.com/golaravel/gofilament-affiliates
```

The module needs golaravel newer than `v1.45.0` (`github.com/hmmdlthf/golaravel`, no `replace` needed). gofilament is served from the `hmmdlthf` repositories, so add its replace directive to your `go.mod`:

```
replace github.com/golaravel/gofilament => github.com/hmmdlthf/gofilament v1.95.0
```

## Wiring

```go
db, _ := sql.Open("pgx", dsn)
store, _ := affiliates.NewSQLStore(db, database.Postgres, "platform_") // table platform_affiliate_docs
_ = store.Migrate(ctx)                                                 // or create the table in your own migration

m, err := affiliates.New(affiliates.Options{
	Store: store,
	// Money lives in golaravel's ledger, which must have Tenancy so each tenant has its own books.
	Ledger: ledger.New(ledger.Options{Store: ledgerStore, Tenancy: true}),
	// Optional: payout batches through golaravel's payout drivers, and the
	// dispatcher both share (the engine listens for payout events on it).
	Payments: payments,
	Events:   dispatcher,
	// Signs invitation links and referral cookies.
	LinkKey: []byte(os.Getenv("AFFILIATE_LINK_KEY")),
	BaseURL: "https://shop.example.com",
	// Optional: each tenant's own site, when tenants have their own hosts.
	// Affiliates then share links to their shop, not to BaseURL.
	SiteURL: func(tenantID string) string { return "https://" + slugOf(tenantID) + ".example.com" },
	// Optional: refuse an affiliate's own purchases.
	IsSelf: func(ctx context.Context, a *affiliates.Affiliate, customerRef, email string) bool {
		return customers.IsStaffOrOwner(ctx, a.Email, customerRef)
	},
})
```

Call `m.RunDue(ctx)` from a scheduler every few minutes to release commissions whose hold ended. Pass `privacy.WithBypassTenancy(ctx)` to do every tenant at once.

## The tenant scope

```go
ctx = affiliates.ForTenant(ctx, "pudding")   // one tenant's program
ctx = affiliates.ForPlatform(ctx)            // the app's own program (TenantID "")
ctx = privacy.WithTenantID(ctx, "pudding")   // the same as ForTenant
ctx = privacy.WithBypassTenancy(ctx)         // reads see every tenant; writes need one of the above
```

Without any of them every call returns `privacy.ErrTenantMissing`. A record of another tenant answers `ErrNotFound`, so ids cannot be probed. Events and background work take the scope from the record they touch.

## A program

```go
m.SaveProgram(ctx, affiliates.Program{
	Name: "Pudding Pals", Currency: "USD",
	JoinMode: affiliates.JoinBoth, // invite, open or both
	HoldDays: 14, PayoutThreshold: 2500,
	Coupon:   affiliates.Discount{Type: affiliates.DiscountPercent, Value: 500}, // 5% off with a code
	MaskCustomerNames: true,
	EarnOn:     affiliates.EarnOnPayment, // a credit sale earns when paid (or EarnOnBilled)
	Touch:      affiliates.FirstTouch,    // or LastTouch
	WindowDays: 30,                       // 0 never expires
})

m.SavePlan(ctx, affiliates.Plan{Name: "Standard", Default: true, Rules: []affiliates.Rule{
	{Type: affiliates.Percent, Rate: 1000},                                               // 10% of the net
	{Type: affiliates.Percent, Rate: 2000, Match: affiliates.MatchCategory, Refs: []string{"drinks"}},
	{Type: affiliates.Fixed, Amount: 100, Per: affiliates.PerUnit, Match: affiliates.MatchProduct, Refs: []string{"gift-box"}},
	{Type: affiliates.Fixed, Amount: 500, Duration: affiliates.FirstPurchase},            // 5.00 on a customer's first purchase
}})
```

For each line the most specific percent or per-unit rule wins (product, then category, then everything). A fixed amount per sale is earned once, by the most specific matching rule, and spread over its lines by net. Rates are basis points, amounts are minor units. Fixed amounts are in the program's currency. A rule can earn on the customer's first purchase only (`FirstPurchase`), for `Months` months after it (`ForMonths`), or for life (the default).

An affiliate has their own plan (`SetPlan`), or the default one.

## Affiliates

```go
// by invitation: mail m.InviteURL(token); the invitee accepts and is active at once
inv, token, _ := m.Invite(ctx, affiliates.InviteRequest{Email: "ann@example.com", Name: "Ann", By: "owner"})
a, _ := m.AcceptInvite(ctx, token, affiliates.AcceptRequest{Password: "a long password"})

// or by application (the program must be open): pending until staff approve
a, _ = m.Apply(ctx, affiliates.ApplyRequest{Name: "Bob", Email: "bob@example.com"})
m.Approve(ctx, a.ID, "owner")      // or Reject, Suspend, Reactivate, Terminate (each with a status history)

// a portal's sign-in
a, err := m.CheckCredentials(ctx, email, password)  // ErrCredentials, or ErrStatus when not active
resetToken, _ := m.RequestPasswordReset(ctx, email) // mail it; one hour
m.ResetPassword(ctx, resetToken, newPassword)
```

Passwords are golaravel `hash` hashes kept apart from the affiliate. Only active affiliates sign in, create codes or earn on new sales; a suspended or terminated affiliate keeps what they earned.

## Onboarding

```go
// the offer: a plan, a personal note; the join page and EventInvited show what they'd earn
inv, _, _ = m.Invite(ctx, affiliates.InviteRequest{Email: "cy@example.com", PlanID: plan.ID, Note: "Loved your cake blog!"})
m.OfferText(ctx, plan.ID)              // "10% on everything"
m.ResendInvite(ctx, inv.ID, "owner")   // new expiry, sent again; RevokeInvite cancels
m.RejectWith(ctx, a.ID, "owner", "No website yet", true) // true: the email may give the reason

// terms (Program.Terms, Markdown; m.TermsVariables(ctx) lists its {{names}}, affiliates.StarterTerms() is a ready text)
text, version, _ := m.TermsFor(ctx, a)
m.AcceptTerms(ctx, a.ID, version, ip, userAgent) // keeps the text, its SHA-256, the time, IP and browser

m.Steps(ctx, a.ID)        // getting started: terms, payout details, share your link, first referral
m.NeedsAttention(ctx)     // applications waiting, invitations expiring, set-up not done after a week
m.Timeline(ctx, a.ID)     // invited, joined, terms accepted, first referral, payouts, status changes
m.SendReminders(ctx)      // run daily: unused invitations (3 days), waiting applications (2), terms (3)
```

When the program has terms, an affiliate who never accepted them still gets their sales credited, but the commissions stay pending until they accept. Changing the text makes a new version: affiliates are asked again and keep earning meanwhile. 

### Signing the agreement

With `Options.Signing` the terms are an agreement that affiliates read, print and sign at `/join/sign` (mounted by `Routes`):

```go
m, _ := affiliates.New(affiliates.Options{ /* ... */
	Signing:   &affiliates.SigningOptions{Disk: "local"}, // a private disk, for photos and scans of signed papers
	TermsVars: func(ctx context.Context) map[string]string { return map[string]string{"shop_address": addressOf(ctx)} },
})
link := m.AgreementLink(ctx, a) // for that affiliate only: whoever has it can sign, for 12 hours
```

`Program.TermsSigning` says how: on the screen, on paper, or as the affiliate likes (empty). A signature on the screen counts at once. One on paper waits for staff (`ConfirmPaper`, `ReturnPaper`), and the earnings wait with it. `Countersign` adds the business's signature. Terms that name the `{{commission}}` can be read but not signed while there is no commission plan. Let requests of `m.SigningBody()` bytes reach `m.SigningPath()`.

Applications go to `Program.NotifyEmails` (the pending event's `Notify`); the active event carries the affiliate's referral `Code` and `Link` (a code is made when they have none).

## Codes and attribution

```go
c, _ := m.CreateCode(ctx, a.ID, "ANN10", "flyer") // empty code: made from the name; unique per tenant
cp, _ := m.Coupon(ctx, "ann10")                   // the till: the discount the program gives for a code

cookie, _ := m.Click(ctx, "ANN10")                // /r/<code>: counts a click, returns the signed cookie to set
link, err := m.AttributeFromCookie(ctx, customerRef, cookie)
link, err = m.Attribute(ctx, customerRef, "ANN10")
link, err = m.AttributeWith(ctx, affiliates.AttributeRequest{CustomerRef: ref, Code: "ANN10", Name: "Jane Doe", Email: "jane@example.com"})
```

- **First touch** keeps the customer's first affiliate. **Last touch** moves a customer who has not bought yet to the newest. Either way, a customer's first credited purchase **locks** the link: after that only staff move them (`MoveCustomer`, `ReleaseCustomer`).
- **The window** (`Program.WindowDays`) is how old a referral cookie may be, and how long a customer who has not bought stays linked. A purchase ends the window.
- **Self-referral** is refused (`ErrSelfReferral`) when the customer's email is the affiliate's or `Options.IsSelf` says so. A sale earns nothing in that case.
- `Customers(ctx, affiliateID, ...)` lists an affiliate's customers with sales and earnings, names masked when the program says so.

## Feeding sales

```go
c, err := m.RecordSale(ctx, affiliates.Sale{
	Ref: "bill-1042", CustomerRef: "cust-7", Code: "ANN10", Currency: "USD", At: time.Now(),
	Lines: []affiliates.SaleLine{{Ref: "1", ProductRef: "pud-caramel", CategoryRef: "puddings", Qty: 2, Net: 7000}},
})

m.RecordRefund(ctx, affiliates.Refund{SaleRef: "bill-1042", Ref: "return-9",
	Lines: []affiliates.RefundLine{{LineRef: "1", Qty: 1, Net: 3500}}}) // no lines: the whole sale
m.VoidSale(ctx, "bill-1042")
m.SalePaid(ctx, "inv-12") // a Sale{Credit: true} earns when paid (EarnOnPayment)
```

The engine credits the affiliate in this order: **a code on the sale**, then **the customer's link**, then **the agent who placed the order** (`Sale.AgentID`). It then finds the plan and its rules and earns the commission. `RecordSale` returns `nil` when nothing was earned; `SaleByRef` says why.

All three are **idempotent**: `RecordSale` per `Ref`, `RecordRefund` per refund `Ref`, `VoidSale` per sale. A replay returns the same result and changes nothing, and finishes a sale a crash left half done.

## Commissions and money

A commission is `pending` (on hold) for the program's hold days, becomes `payable` in `RunDue`, and `paid` once payouts cover it (oldest first). A refund or void during the hold lowers what will become payable; after it, it is a **clawback** against the payable balance. The balance may go **negative**, and later commissions pay it off first; nobody is paid while it is negative.

| Ledger account | Meaning |
|---|---|
| `affiliates:commission_expense` | what the program has earned in total (an expense), per tenant |
| `affiliate:{id}:hold` | commission in its hold period |
| `affiliate:{id}:payable` | what is owed (negative after a clawback) |
| `affiliate:{id}:in_transit` | in payout batches sent and not yet paid |
| `affiliate:{id}:paid` | paid out so far |

`Balances(ctx, affiliateID)` returns them per currency, `AffiliateBalances` every affiliate's in one ledger read, `Statement(ctx, affiliateID, "USD", from, to)` the payable account's lines with opening and closing balances, and `RepairLedger` re-posts anything a crash left out (every key is derived from the record, so reposting is safe).

## Payouts

```go
// paid outside the engine: cash, bank, credit against what they owe the shop
m.RecordPayout(ctx, affiliates.PayoutRequest{AffiliateID: a.ID, Amount: 2500, Currency: "USD", Method: "cash", By: "owner", Key: "drawer-17"})

// through golaravel payout drivers, in the tenant's payment scope
m.SetUpPayoutAccount(ctx, a.ID, gatewayID, "USD", map[string]string{"account_holder": "Ann Lee", "account_number": "…"})
batches, skipped, _ := m.CreatePayoutBatches(ctx, "January", "owner") // one draft batch per gateway; amounts move to in_transit
m.SendPayoutBatch(ctx, batches[0].Batch.ID, "owner")                  // or CancelPayoutBatch: the money returns to payable
```

Batches include every affiliate owed at least `Program.PayoutThreshold` who has an active payout account; the rest are returned as `skipped`. Payout events (`payout.updated`) then settle the ledger: paid goes to `paid`, failed or canceled goes back to `payable`, returned after paying goes back to `payable`. With golaravel's `manual_payout` driver staff mark each payout paid.

## Sales kit

A product is something the tenant's affiliates sell, with what they need to sell it: presentations, web pages, downloads and texts to reuse (an email, a message, a call script).

```go
m.SaveProduct(ctx, affiliates.Product{Name: "University Revenue", Summary: "Revenue intelligence for universities", Ref: "unirev",
	Assets: []affiliates.Asset{
		{Kind: affiliates.AssetPresentation, Title: "Pitch deck", URL: "https://sales.example.com/p/university-revenue", Note: "Show it before the demo"},
		{Kind: affiliates.AssetText, Title: "First email", Text: "Here is a short presentation: {link}"},
	}})

kit, _ := m.SalesKit(ctx, affiliateID, "") // the affiliate's oldest active code
// kit.Products[0].Assets[0].Share == "https://sales.example.com/p/university-revenue?ref=KASUN"
```

Presentation and web page links get the affiliate's code as `?ref=CODE` (`Options.AssetRefParam`); in a text, `{link}` becomes their referral link and `{code}` their code. Files stay as they are.

**Presentations with nothing to enter.** With GoFilament's `pkg/presentations` (in the first GoFilament release after v1.80.0), every deck is a JSON file served at `/p/<slug>`, and a deck reads `?ref=CODE` into its own buttons. Feed the library to the kit and each new deck appears in every affiliate's kit, already carrying their code:

```go
decks, _ := presentations.Load(os.DirFS("presentations"))
m, _ := affiliates.New(affiliates.Options{
	// ...
	Assets: func(ctx context.Context, p *affiliates.Product) []affiliates.Asset {
		var out []affiliates.Asset
		for _, l := range decks.Links("https://sales.example.com", "/p") {
			if l.Product == p.Name {
				out = append(out, affiliates.Asset{Kind: affiliates.AssetPresentation, Title: l.Title, URL: l.URL, Note: l.Description})
			}
		}
		return out
	},
})
```

To keep the sale attributed after the deck, point the deck's buttons at the referral path with `{ref}`, e.g. `"url": "https://sales.example.com/r/{ref}?to=/demo"`.

The business edits products in **Products & sales kit**; affiliates see theirs in **Sales kit**, with a copy button on every link and text, an Open button, and search to pick a product.

## Events

Dispatched on the `Options.Events` dispatcher (default the global one) with an `affiliates.Event` payload (`TenantID`, `Affiliate`, `Commission`, `Payout`, `Invite`, `Amount`, `Currency`, `Reason`, `At`, and for onboarding `Notify`, `Offer`, `Code`, `Link`, `ShareReason`, `Acceptance`). Post into your own books from them.

| Event | When | `Amount` |
|---|---|---|
| `affiliates.commission.created` | a sale earned a commission | the commission |
| `affiliates.commission.payable` | its hold ended | what became payable |
| `affiliates.commission.reversed` | a refund, void or clawback took some back | the part taken back |
| `affiliates.payout.recorded` | `RecordPayout` | the payout |
| `affiliates.payout.updated` | a batched payout changed status | the payout |
| `affiliates.affiliate.<status>` | `pending`, `active`, `rejected`, `suspended`, `terminated` | |
| `affiliates.invited` | an invitation was made or resent (`Offer`, `Reason` "resent") | |
| `affiliates.terms.accepted` | an affiliate accepted the terms (`Acceptance`) | |
| `affiliates.terms.paper_sent` | they signed it on paper and sent it (`Paper`, `Notify`): staff check it | |
| `affiliates.terms.paper_returned` | staff sent the paper back (`Paper`, `Reason`) | |
| `affiliates.remind.invite` / `.application` / `.terms` | `SendReminders` | |

## Screens

```go
// the business's panel (a tenant panel: the tenant is the panel's tenant)
panels.Admin(app, m)

// the affiliates' panel, on the tenant's host, in the tenant's brand
portal := filament.NewPanel("affiliate").Path("/affiliate").Tenancy(tenancy).BrandUsing(brandOfTenant)
panels.Portal(portal, m, panels.PortalOptions{
	Registration:  true,                                  // a sign-up screen (applications wait for approval)
	SendResetLink: func(ctx *filament.Context, a *affiliates.Affiliate, link string) error { return mailer.Send(a.Email, link) },
	Sessions:      sessionManager,                        // optional: web sign-in on golaravel sessions
})

// public routes: /r/:code and /join (the request must be in a tenant's scope: Options.Scope)
m.Routes(router)
```

- **Admin:** Affiliates (invite, approve, reject, suspend, reactivate, terminate, with balances), Referral codes, Commissions (make payable now, claw back), Payouts (record a payout), Commission plans, Program settings, Agreement (the terms, with a ready text to start from) with the signed agreements and the ones signed on paper, and a dashboard.
- **Portal:** affiliates sign in with the email and password the module keeps, so the app needs no user table for them. They get a dashboard with balances and their referral links (copy, share, QR), their details and payout details, codes, customers (names masked when the program says so), commissions, payouts and a statement. They see only their own records, and a token works only on its own tenant's host.
- **Complete your profile:** with `PortalOptions.ProfileSteps` the portal asks for a phone number, an address, how they are paid and the agreement, one step at a time, in place of the *Getting started* list. The Flutter client needs the page: `AdminPage(id: 'affiliate-profile', serverControlled: true, builder: (context, admin) => SetupChecklistPage(admin: admin, id: 'affiliate-profile'))`.
- At signup in your app read the cookie back: `m.AttributeFromCookie(ctx, customerRef, m.ReferralCookie(r))`.
- The screens are ordinary resources and widgets, so the Flutter admin renders them with no new widget.

## Toolkit

`panels.Toolkit` gives affiliates what they work with besides their codes: leads, a day plan, their own page, training and more.
The engines are golaravel's and the screens gofilament's, the same ones partners have. Leave an engine out and that tool isn't there.

```go
kit, err := panels.NewToolkit(m, panels.ToolkitOptions{
	Leads: leads, Messages: true, Plan: plan, Kit: kit, Training: training, Lessons: lessons, Campaigns: campaigns,
	HandURL: handURL, // a signed address that opens WhatsApp for one lead
})
panels.Admin(office, m, panels.Options{Toolkit: kit})
panels.Portal(portal, m, panels.PortalOptions{Options: panels.Options{Toolkit: kit}})
```

Everything an affiliate writes is kept by `panels.Owner(affiliate)`. The business chooses the tools in *What affiliates can use*;
messages to many leads are off until it does. It sees how many leads somebody has, never who they are.

The app does the rest:

| What | Call |
|---|---|
| Serve an affiliate's page at `/a/{code}` and `/a/{code}/{campaign}` | `Visit`, `Opened`, and `Wrote` for its form |
| Close the lead of somebody who became a customer | `Won`, on `affiliates.EventCustomerLinked` |
| Every few minutes | `SendLeadMessages`, `RemindLeads`, `RunWeekly` |
| Every hour | `Manager.CountRewards`, and `RemindPlan` from the morning on |
| Email affiliates | listen to `EventNewsSent`, `EventRewardOffered`, `EventRewardReached` and `EventRewardGiven` |

Give each message to a lead a way to say no, which calls `Leads.StopMail`. The calls that go over every business need a context
with `privacy.WithBypassTenancy`.

## AI tools

Both screen sets bring tools for gofilament's AI connector (`Panel.MCP`); pass them as providers:

```go
admin := panels.Admin(app, m, panels.Options{AIPermission: "affiliates.view"}) // default
app.MCP(filament.MCPOptions{..., Providers: []mcp.Provider{admin.MCP}})

r := panels.Portal(portal, m, opts)
portal.MCP(filament.MCPOptions{..., User: r.User, Providers: []mcp.Provider{r.MCP}})
```

| Panel | Tool | | Permission (`Tool.Ability`) |
|---|---|---|---|
| admin | `affiliates_list` (status, search, balances; no phone or invite link) | read | `Options.AIPermission`, and the Affiliates screen's `CanViewAny` |
| admin | `affiliate_payouts_list` (optionally one affiliate's) | read | `Options.AIPermission`, and the Payouts screen's `CanViewAny` |
| portal | `links_list`, `referrals_list` (names masked like the screen), `earnings_summary` (owed, on hold, paid per currency, as decimals) | read | `PermLinksView`, `PermReferralsView`, `PermEarningsView` |
| portal | `link_create` (`mcp.ConfirmByClient`) | change | `PermLinksCreate` |

Each tool's area (`Tool.Group`) is its screens' navigation group. Lists take `limit` (up to 50) and `cursor` and return
`{items, next_cursor, total}`. Portal users are `*panels.AffiliateUser`: affiliates have no roles, so they hold the
portal's permissions for AI read and change; the connection's scopes and areas narrow them. Pending affiliates get
an error until approved; suspended ones are refused on the next call. Payout requests are not offered to AI apps.

## Orders hook

`affiliates.Orders` (`Catalog`, `PlaceOrder`, `Orders`) is the interface your app implements so a portal's *Orders* screen can be generic while the order lives in your app. It is declared in v0.1 (`Options.Orders`, `Manager.OrdersHook`) and not used yet. An agent's orders reach the engine like any sale, with `Sale.AgentID`.

## Storage

`NewSQLStore(db, dialect, prefix)` keeps every record in one table, `{prefix}affiliate_docs`, on SQLite, MySQL and Postgres; `Migrate` creates it (and may be run again). `Table()` gives its name for your own migrations. `NewMemoryStore()` is for tests and demos.

## Tests

```bash
go test ./...
TEST_PG_URL='postgres://user@127.0.0.1:5432/db?sslmode=disable' go test ./...   # adds Postgres
TEST_MYSQL_DSN='user:pass@tcp(127.0.0.1:3306)/db' go test ./...                 # adds MySQL
```

For local work on golaravel or gofilament together with this module, add a `go.work` with `use . ../golaravel ../gofilament` (it is not committed).

## License

MIT
