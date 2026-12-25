# AI connector tools of the partner programs

`partnerpanels` gives AI apps connected to a partner's panel (gofilament `Panel.MCP`, golaravel `pkg/mcp`)
read-only tools over what its screens show. Nothing here changes data.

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
| `ResellerDelegate` | `clients_list`, `client_<tool>` | client workspaces with active access, and their panel's tools (gofilament `MCPDelegate`) |
| `DistributorTools` | `resellers_list`, `resellers_get` | the distributor's resellers: tier, status, billing, customers |
| | `statements_list` | statements the distributor got, or with `issued` the ones it sent its resellers; `status`, paging |
| `AgentTools` | `referrals_list` | referred customers, with only what the partner may see |
| | `commissions_summary` | balances (owed, on hold, in transit), customers, tier, next tier's criteria |
| | `commissions_list`, `payouts_list` | the agent's commissions (`status`, `search`) and payouts, as its screens |

Lists take `limit` (1–50, default 20) and `cursor` and return `{items, next_cursor, total}`. Money is a decimal
string next to its currency.

## Permissions

Every tool names a permission and an area, so gofilament's AI permissions (role AI read, workspace switches,
connection areas) apply:

- `ToolOptions.Ability` is the permission of every tool in the set; default each tool's screen permission
  (`partner-customers.viewAny`, `partner-commissions.viewAny`, `partner-payouts.viewAny`, `my-resellers.viewAny`,
  `referred-customers.viewAny`, `partner-statements.viewAny`).
- `ToolOptions.Group` is the area; default `AgentOptions.NavigationGroup`.
- Tools also check that the request's organisation is a partner of the right kind.

## Privacy

Tools leave out contact details (email, address, phone), tax ids, saved cards and signed pay, card and
delegation links: what an AI reads leaves the system.

## Client workspaces

`ResellerDelegate` fills `filament.MCPDelegate.Grants` with `partners.Manager.Delegations`: the reseller's active,
unexpired grants whose customer it still looks after (what `VerifyDelegation` accepts), for the signed-in partner
user. Calls run in the customers' panel as the delegate with the grant's role and refused screens; an ended grant
removes the tools on the next call. Apps that resolve the workspace by host set `Prepare` on the result.
