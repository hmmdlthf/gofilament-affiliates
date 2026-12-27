# AI connector tools of the partner programs

`partnerpanels` gives AI apps connected to a partner's panel (gofilament `Panel.MCP`, golaravel `pkg/mcp`)
tools over what its screens show. Resellers can also manage their customers and distributors their resellers. Payouts,
invoices marked paid and approving access stay in the panels.

```go
reseller.MCP(filament.MCPOptions{...,
	Providers: []mcp.Provider{partnerpanels.ResellerTools(pm, agentOpts)},
	Delegate:  partnerpanels.ResellerDelegate(app, pm, agentOpts), // app has partnerpanels.DelegatedAccess
})
distributor.MCP(filament.MCPOptions{..., Providers: []mcp.Provider{partnerpanels.DistributorTools(pm, agentOpts)}})
agent.MCP(filament.MCPOptions{..., Providers: []mcp.Provider{partnerpanels.AgentTools(pm, agentOpts)}})
```

Pass the same `AgentOptions` the screens got.

## Tools

| Provider | Tool | Returns |
|---|---|---|
| `ResellerTools` | `customers_list`, `customers_get` | the reseller's customers: plan, status, next renewal, its access to their workspace |
| | `commissions_list`, `payouts_list` | earnings and payouts (resellers the platform pays, as their screens) |
| | `statements_list` | monthly statements (resellers a partner bills, as their Bills screen); `status`, paging |
| | `distributor_news_list` | what its distributor sent; reading it here doesn't count as opened |
| | `customers_create` | creates a customer's workspace and emails its owner; with `Options.NewCustomerAccess` the reseller can set it up at once |
| | `customers_invite`, `customers_invitations_list`, `customers_invitations_withdraw` | asks an existing customer to make it their partner |
| | `plans_list` | the prices it can order, with its cost and its own price where it sets one |
| | `customers_order`, `customers_change_plan`, `customers_cancel_plan`, `customers_keep_plan` | a customer's subscription (confirmed first, see below) |
| | `customers_request_access`, `customers_end_access` | asks to work in a customer's workspace (the customer approves), or ends it |
| `ResellerDelegate` | `clients_list`, `client_<tool>` | client workspaces with active access, and their panel's tools (gofilament `MCPDelegate`) |
| `DistributorTools` | `resellers_list`, `resellers_get` | the distributor's resellers: tier, status, billing, customers |
| | `resellers_invite`, `resellers_invitations_list`, `resellers_invitations_withdraw` | invitations to become its reseller |
| | `resellers_results` | new and lost customers, sales, target and credit of each reseller in a month, and why one needs the distributor |
| | `resellers_set_target` | a reseller's monthly target, from this month on |
| | `reseller_news_list`, `reseller_news_send` | news, material and lessons sent to the resellers, with who opened them; sends one (email and panel) |
| | `statements_list` | statements the distributor got, or with `issued` the ones it sent its resellers; `status`, paging |
| `AgentTools` | `referrals_list` | referred customers, with only what the partner may see |
| | `commissions_summary` | balances (owed, on hold, in transit), customers, tier, next tier's criteria |
| | `commissions_list`, `payouts_list` | the agent's commissions (`status`, `search`) and payouts, as its screens |
| all three | `plan_list` | the day plan: tasks, visits, calls, and the leads and customers to get back to. A limited employee gets only their own |
| all three | `plan_add`, `plan_done`, `plan_move` (change) | plan something for the user, say it is done and what came of it, or give it another day. Everyone has them |
| all three | `leads_list` | who may become a customer (a distributor's `list`: `customers` or `resellers`), the stage, the follow-up and the last notes |
| all three | `leads_add`, `leads_note` | writes down a lead, a talk, a follow-up or a new stage; sends nothing |
| all three | `sales_kit_list` | messages, presentations and price sheets with the partner's own link and prices |
| all three | `sales_kit_save` | adds or changes one of the partner's own messages; sends nothing |
| all three | `demo_shops_list` | demo shops to show: which are ready, their address and sign-in |
| all three | `demo_shops_make` | makes a demo shop, or makes it again; everything done in the old one goes |
| all three | `onboarding_list` | the step each customer (a distributor's: reseller) is at, who needs attention and why |
| all three | `health_list` | which customers (a distributor's: its resellers') may leave and why, by dates only, with a message to send; `attention` for the ones to call now |

Lists take `limit` (1–50, default 20) and `cursor` and return `{items, next_cursor, total}`. Money is a decimal
string next to its currency.

## Branding

The brand screens are marked for AI apps (gofilament `MCP()`), so with `MCPOptions.Resources: true` the connector also
has `partner_brand_*` (a reseller's or distributor's own brand) and, for distributors, `reseller_brands_*` (their
resellers' brands): `list`, `get`, `form`, `update`, and `action` with `verify` and `serve` for the custom domain.
`get` gives the DNS records the domain still needs. Images are set by address; uploading stays in the panel. Set
`AgentOptions.AI` to the same `ToolOptions` as the provider.

## Changes

- The tools that change data need AI change on `ToolOptions.Change` (default the screens' `<slug>.create` and
  `<slug>.update`). gofilament has AI change off for everyone until it is switched on for a role.
- Ordering, changing, canceling and keeping a plan are `Destructive`: the app's confirm policy (`MCPOptions.Confirm`)
  asks the person first, with what will happen.
- Every one works on the signed-in partner's own records only: a customer it is the partner of now, its own
  invitations, a reseller whose distributor it is. A suspended partner can't use them.
- With `AgentOptions.Team`, an employee whose access the owner limited has the tools of their areas only, and the ones
  that change something only where they may change it. A tool in no area is refused.
- `ToolOptions.EmailOff` lets an app without email refuse the tools that only work through one.

## Permissions

Every tool names a permission and an area, so gofilament's AI permissions (role AI read, workspace switches,
connection areas) apply:

- `ToolOptions.Ability` is the permission of every tool in the set; default each tool's screen permission
  (`partner-customers.viewAny`, `partner-commissions.viewAny`, `partner-payouts.viewAny`, `my-resellers.viewAny`,
  `referred-customers.viewAny`, `partner-statements.viewAny`). Apps with their own permissions pass theirs.
- `ToolOptions.Group` is the area; default `AgentOptions.NavigationGroup`.
- Tools also check that the request's organisation is a partner of the right kind.

## Privacy

Tools leave out contact details (email, address, phone; invitations show `o***@example.com`), tax ids, invitation links, saved cards and signed pay, card and
delegation links: what an AI reads leaves the system.

## Client workspaces

`ResellerDelegate` fills `filament.MCPDelegate.Grants` with `partners.Manager.Delegations`: the reseller's active,
unexpired grants whose customer it still looks after (what `VerifyDelegation` accepts), for the signed-in partner
user. Calls run in the customers' panel as the delegate with the grant's role and refused screens; an ended grant
removes the tools on the next call. AI apps read the tool list when they connect: set `Always` (and `AlwaysTools`) on the
result to list the tools before the first grant. Apps that resolve the workspace by host set `Prepare` on the result.
