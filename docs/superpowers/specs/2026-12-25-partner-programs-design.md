# Partner programs in gofilament-affiliates

## Why

Partners, resellers and distributors belong in the affiliates plugin, and gofilament-saas and GoPOS should use them
from there. Until now they were part of gofilament-saas, so an app could only have them together with its billing.

## Goals

- One plugin holds everyone who earns from bringing or serving customers: shops' affiliates, and the platform's
  agents, resellers and distributors.
- An app without gofilament-saas can run partner programs on its own billing.
- Nothing changes for people who use GoPOS: same data, addresses, screens and AI tools.

Not goals: merging the two commission engines (below), accounting, platform employees.

## Approaches

1. **Move the code and turn the dependency around (chosen).** `partners` called gofilament-saas's billing. It now calls
   an interface in a small package, `billing`, which also holds the types both sides share. gofilament-saas implements
   it and re-exports the types as aliases, so billing code in apps compiles unchanged.
2. **Rebuild the programs on the `affiliates` engine.** One way to calculate commission, but live commission, payout and
   ledger records would need converting, and that engine has no statements, price lists or tiers. Possible later, as
   its own step.
3. **A third plugin for partners.** Another module to release, with the same dependency problem to solve.

## Layout

| Package | From |
|---|---|
| `billing` | new: `Service` and the shared types |
| `partners` | gofilament-saas `partners` |
| `partnerpanels` | the partner screens, menus and AI tools of gofilament-saas `panels` |
| `treebill` | gofilament-saas `treebill` (it uses the `partners` store) |

`affiliates` and `panels` are unchanged. gofilament-saas depends on this module; this module never imports
gofilament-saas, and CI checks it.

## What must not change

These are stored in live databases, or read by other modules such as accounting. `partners/standalone_test.go` spells
them out.

- Ledger accounts: `partners:commission_expense`, `partners:collections`, `partners:payout_cash`,
  `partners:prepaid_receipts`, `partners:statement_income`, and `partner:<id>:pending`, `:payable`, `:in_transit`,
  `:prepaid`.
- Transaction keys: `commission:`, `payout:`, `topup:`, `prepaid:`. Metadata: `partner`, `commission`.
- Invoice metadata: `partner_statement`, `partner`, `seller`, `partner_topup`, `partner_customer_invoice`,
  `saas_customer`, `saas_subscription`; payment metadata: `saas_invoice`.
- Tables, screen slugs, AI tool names and event names (`saas.subscription.*`, `partners.*`).

## Tests

- The programs' full tests need real billing, so they stay in gofilament-saas (`tests/partners`,
  `tests/partnerpanels`) and run against this module.
- Here, `standalone_test.go` runs an agent and a reseller on a small in-memory `billing.Service`.
