# Affiliate onboarding Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give shop affiliate programs an onboarding: the offer in invitations, applications noticed, terms to accept (earnings held until then), getting started, needs-attention, timeline, reminders.

**Architecture:** New engine code in `affiliates/` (invites.go additions, `terms.go`, `onboarding.go`); records stay docs in the Store. Events carry what the app needs to write emails; the app sends them. Panels get the screens.

**Tech Stack:** Go, golaravel filament panels, the package's Store.

**Spec:** `docs/superpowers/specs/2026-12-15-affiliate-onboarding-design.md`

## Global Constraints

- All new JSON fields `omitempty`/`omitzero`: stored records load unchanged.
- No terms written (`Program.TermsVersion == 0`): nothing is held or asked.
- Held commissions are never voided; they stay `pending`.
- No password or token in any event field except the invite token the app already mails.
- Test command: `GOWORK=off GOTMPDIR=$HOME/.cache/gotmp GOMAXPROCS=2 go test -count=1 -p 1 ./...`

## Review Focus

1. Terms saved with unchanged text must not bump `TermsVersion` (else everyone is asked again) — test in Task 2.
2. An affiliate who accepted v1 when v2 is published keeps earnings flowing — test in Task 2.
3. `AcceptTerms` with a stale version (the shop changed terms while the page was open) is refused with `ErrStatus` — test in Task 2.
4. Resending an expired invitation works; resending an accepted one is `ErrStatus` — test in Task 1.
5. `SendReminders` run twice sends each reminder once — test in Task 3.

---

### Task 1: Invitations, offer, notify, rejection reason

**Files:** Modify `affiliates/types.go`, `affiliates/affiliates.go`, `affiliates/manager.go`, `affiliates/web.go`; move `ruleText` from `panels/setup.go` to `affiliates` as `RuleText`. Test `affiliates/onboarding_test.go`.

**Interfaces — Produces:**
- `Invite.Note string`, `Invite.Reminded map[string]time.Time`; `InviteRequest.Note string`.
- `func (i *Invite) State(now time.Time) InviteStatus` — `InviteExpired` ("expired") for a pending one past `ExpiresAt`.
- `func RuleText(r Rule, currency string) string` (the panel's wording, unchanged).
- `func (m *Manager) OfferText(ctx, planID string) string` — the plan (or default plan) rules joined with "; "; "" when no plan.
- `func (m *Manager) ResendInvite(ctx, id, by string) (*Invite, string, error)` — pending (expired or not): new `ExpiresAt`, emits `EventInvited` with `Reason: "resent"`; other statuses `ErrStatus`.
- `Program.NotifyEmails []string`.
- `Event` gains `Notify []string`, `Offer string`, `Code string`, `Link string`, `ShareReason bool`.
- Apply's pending event sets `Notify`; `EventInvited` sets `Offer`; the active event (Approve, AcceptInvite) ensures the affiliate has a code (`CreateCode(ctx,id,"","")` when none) and sets `Code`, `Link`.
- `func (m *Manager) RejectWith(ctx, id, by, reason string, tell bool) (*Affiliate, error)`; `Reject` = `RejectWith(..., false)`.
- Join page for an invite shows the offer, the note and "This invitation expires on 2 Jan 2027."

- [ ] Test `TestInviteOffer`: plan 10% → `OfferText` = "10% on everything"; invite with note → event `Offer` and `Invite.Note` set; join page body contains "10% on everything", the note and "expires on".
- [ ] Test `TestResendInvite`: clock past expiry → `State` = expired; `ResendInvite` → pending, later `ExpiresAt`, new token opens; after accept → `ErrStatus`.
- [ ] Test `TestJoinEvents`: Apply event `Notify` = program's emails; Approve event `Code` non-empty and `Link` = `ReferralLink(Code)`; `RejectWith(...,"no website",true)` event `ShareReason` true, `Reason` "no website".
- [ ] Implement, run tests, commit.

### Task 2: Terms and acceptance

**Files:** Create `affiliates/terms.go`; modify `types.go`, `manager.go` (kind `acceptance`, doc K1 = affiliate id), `programs.go` (SaveProgram bumps `TermsVersion` only when `Terms` text changed), `commissions.go` (`makePayable` hold). Test `affiliates/terms_test.go`.

**Interfaces — Produces:**
- `Program.Terms string`, `Program.TermsVersion int`, `Program.TermsAt time.Time`.
- `Affiliate.TermsVersion int`, `Affiliate.TermsAcceptedAt time.Time`.
- `type Acceptance struct { ID, TenantID, AffiliateID string; TermsVersion int; Text, Hash, IP, UserAgent string; AcceptedAt time.Time; Version int }`.
- `func (m *Manager) TermsFor(ctx, a *Affiliate) (text string, version int, err error)` — variables `{{shop}}` (Program.Name), `{{name}}`, `{{commission}}` (OfferText of the affiliate's plan), `{{hold_days}}`, `{{payout_threshold}}` (formatted money), `{{date}}` (2 Jan 2006).
- `func (m *Manager) NeedsTerms(ctx, a *Affiliate) bool` — program has terms and `a.TermsVersion < prog.TermsVersion`.
- `func (m *Manager) AcceptTerms(ctx, affiliateID string, version int, ip, userAgent string) (*Acceptance, error)` — version must equal current, else `ErrStatus`; Hash = SHA-256 hex of Text; emits `EventTermsAccepted = "affiliates.terms.accepted"`.
- `func (m *Manager) Acceptances(ctx, affiliateID string) ([]*Acceptance, error)`.
- `makePayable` returns `ErrStatus` ("terms not accepted") when the program has terms and `Affiliate.TermsVersion == 0`. RunDue already skips `ErrStatus`.

- [ ] Test `TestTermsHold`: terms set; sale credited → commission pending; past hold `RunDue` → still pending, `MakePayable` → `ErrStatus`; `AcceptTerms(v1)` → `RunDue` makes it payable; acceptance Text contains the affiliate's name and "10%", Hash = sha256(Text).
- [ ] Test `TestTermsVersions`: save same text → version stays 1; change text → 2; `AcceptTerms(...,1,...)` → `ErrStatus`; affiliate on v1 → `NeedsTerms` true but a new commission still becomes payable.
- [ ] Test `TestNoTerms`: no terms → `NeedsTerms` false, commissions payable as before.
- [ ] Implement, run tests, commit.

### Task 3: Getting started, needs attention, timeline, reminders

**Files:** Create `affiliates/onboarding.go`. Test `affiliates/onboarding_test.go`.

**Interfaces — Produces:**
- `type Step struct { Key, Label string; Done bool }`; keys `StepTerms="terms"` ("Accept the terms", only when the program has terms), `StepPayout="payout"` ("Add your payout details": Method or AccountID set), `StepShare="share"` ("Share your link": any code with Clicks > 0), `StepFirstSale="first_sale"` ("Your first referral": any commission).
- `func (m *Manager) Steps(ctx, affiliateID string) ([]Step, error)`.
- `type Attention struct { Kind, AffiliateID, InviteID, Name, Email, Text string; Since time.Time }`; kinds `"application"` (pending), `"invite_expiring"` (pending invite expiring within 2 days), `"terms"`, `"payout"` (active 7+ days without them).
- `func (m *Manager) NeedsAttention(ctx) ([]Attention, error)`, oldest first.
- `type TimelineEntry struct { At time.Time; Text, By string }`; `func (m *Manager) Timeline(ctx, affiliateID string) ([]TimelineEntry, error)` — invited, status history (with reason), terms accepted (v N), first sale, payouts; sorted by time.
- `Affiliate.Reminded map[string]time.Time`.
- `func (m *Manager) SendReminders(ctx) (int, error)` — events `EventRemindInvite="affiliates.remind.invite"` (pending invite 3+ days old, not expired), `EventRemindApplication="affiliates.remind.application"` (pending 2+ days, `Notify` set), `EventRemindTerms="affiliates.remind.terms"` (active 3+ days, `NeedsTerms`); each once per record (key = event name, plus terms version for terms).

- [ ] Test `TestSteps`, `TestNeedsAttention`, `TestTimeline`, `TestReminders` (run twice → second returns 0).
- [ ] Implement, run tests, commit.

### Task 4: Panels

**Files:** Modify `panels/admin.go`, `panels/setup.go`, `panels/portal.go`; create `panels/onboarding.go`. Test `panels/onboarding_test.go`.

- Admin: invite form gets `note` textarea; new `invitations` resource (email, name, plan, state, expires; actions Resend, Cancel); reject form gets `tell` toggle "Tell them why in the email"; program form gets `terms` Markdown textarea (help lists the variables) and `notify_emails`; new `attention` read-only resource "Needs attention"; affiliate view shows the timeline as a text field.
- Portal: `getting-started` resource listed first (steps with ✓); `terms` resource showing the rendered terms with an "I accept" action (IP and user agent from the request), visible while `NeedsTerms`.
- [ ] Test `TestOnboardingPanels`: POST invitation with note; GET invitations lists it; resend; portal GET getting-started shows "Accept the terms"; POST accept on terms → acceptance stored.
- [ ] Implement, run full suite, vet, gofmt, CHANGELOG Unreleased entry, README section, commit.
