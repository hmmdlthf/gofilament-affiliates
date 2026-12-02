# Changelog

All notable changes to **gofilament-affiliates** are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.0.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added
- **Screens, first slice (`panels`):** `panels.Admin(panel, m)` adds the business's Affiliates (applications, invite, approve, reject, suspend, reactivate, terminate, with owed, on-hold and paid balances), Commissions (make payable now, claw back) and Payouts (record a payout) screens and a dashboard of what is owed. The tenant comes from the panel's tenant, or `Options.TenantOf`.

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

[Unreleased]: https://github.com/hmmdlthf/gofilament-affiliates/compare/v0.1.1...HEAD
[v0.1.1]: https://github.com/hmmdlthf/gofilament-affiliates/releases/tag/v0.1.1
[v0.1.0]: https://github.com/hmmdlthf/gofilament-affiliates/releases/tag/v0.1.0
