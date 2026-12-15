# Affiliate onboarding — design

Status: draft, 15 Dec 2026

## Why

Shops on any GoFilament app (a GoPOS cake shop, say) run their own affiliate
program with this library. Joining today is bare: an invitation that doesn't
say what you'd earn, no word to the shop when someone applies, no terms, and
one-line emails. gofilament-saas partners got a full onboarding in Parts A–D;
shop affiliates should get the parts that fit them, built here so every app
gets them. GoPOS then only writes the emails and its look.

Setup fees don't apply: a shop's sales have no setup fee.

## Goals

1. **The offer in the invitation.** An invitation carries a commission plan
   and an optional personal note. `OfferText(plan)` says what they'd earn in
   plain words ("10% of every order from customers you bring"). The sign-up
   page and the email show it, with the expiry date. Staff can resend an
   invitation (new link, new expiry) or cancel it; the list shows pending,
   accepted, cancelled and expired.
2. **Applications noticed.** Apply already fires `affiliates.affiliate.pending`.
   The program gets `NotifyEmails` (the shop staff who review applications);
   the event says who to tell, and the app sends a "we have your application"
   email to the applicant and a "review it" email to staff.
3. **Clearer emails.** The approval event carries the affiliate's referral
   link and code so the email can include them. Rejecting takes a reason and
   a "tell them why" choice; the event carries the reason only when chosen.
4. **Terms, required.** The shop writes its affiliate terms (Markdown) on the
   program, with variables filled in: `{{shop}}`, `{{name}}`, `{{commission}}`
   (the plan's offer text), `{{hold_days}}`, `{{payout_threshold}}`, `{{date}}`.
   Each save is a new version. An affiliate accepts on first sign-in; we keep
   an `Acceptance` with the rendered text, its SHA-256, version, time, IP and
   browser, as partners do.
   - Until they accept, sales are still credited to them but their
     commissions stay pending and never become payable.
     Accepting releases the held ones on the normal hold schedule.
   - New terms version: affiliates who accepted an older one are asked to
     accept again on sign-in; their earnings keep flowing meanwhile.
   - No terms written: nothing is required (programs that exist today keep
     working).
5. **Getting started in the portal.** A checklist with live state: accept the
   terms, add payout details, share your link (a click recorded), first
   referral (a credited sale). Done steps tick themselves.
6. **For the shop.** `NeedsAttention`: applications waiting, invitations
   expiring within 2 days, affiliates active for 7+ days who haven't accepted
   the terms or added payout details. `Timeline(affiliateID)`: invited,
   applied, approved/rejected (with reason), terms accepted, first click,
   first sale, payouts, suspended. Both shown on the affiliates admin panel.
7. **Reminders.** `SendReminders(ctx)` fires once each: an invitation unused
   after 3 days, an application waiting more than 2 days (to staff), terms
   not accepted 3 days after joining. The app runs it daily and sends the
   emails. Each is recorded so it goes once.

## Non-goals

- Setup fees, prices per customer, distributors: partners only.
- Countersigning, PDF copies of the terms, application form fields per
  program, training steps: partners have them; shops don't need them yet.
- Moving gofilament-saas partners onto this library: later, as agreed.

## Anti-goals

- No password in any email. Applicants set theirs at sign-up; invitees on
  the invitation page.
- An affiliate never loses a sale because of terms: it waits, it isn't voided.

## Approaches

- **Add the parts here, shaped like partners' (picked).** Fast, every app
  gets it, and the shapes match partners so a later move is easy.
- **Move partners onto affiliates first, then add onboarding once.** Right
  long-term, but much bigger; you asked to do it later.
- **Build it in GoPOS.** Breaks the rule that shared pieces live in the
  libraries.

## The how, as decided

- Library: gofilament-affiliates, one PR, released as v0.6.0. New fields are
  optional so stored programs, invites and affiliates load as before.
- GoPOS: a second PR — emails for each event in `app/affiliate/portal.go`,
  the daily reminder job, move to v0.6.0.

## Left to the builder

Exact names of new event constants, panel layout of the checklist and
timeline, the wording of `OfferText` for each rule type (percent, fixed per
order, fixed per item, with duration).
