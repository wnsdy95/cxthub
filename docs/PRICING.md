# Pricing status and plans

## Current decision — 2026-12-02 (units)

CXTHub sells its plans through PayPal subscriptions, in US dollars. No plan
limits the people with write access. Each plan is bought for one unit, never
for the person who pays:

| Plan | Monthly | Annual | Bought for | Storage |
|---|---|---|---|---|
| Free | $0 | – | – | 1 GiB for each repository; any number of repositories, private ones included; no limit for a space as a whole |
| Basic | $12 | $120 | one repository | 10 GiB for that repository |
| Pro | $24 | $240 | one organization | any number of repositories sharing 100 GiB |
| Enterprise | $190 per 10 people ($19 a person) | $1,900 per 10 people | one enterprise account | several organizations (teams), any number of repositories, no storage limit |

A personal space cannot buy Pro: the billing page points to creating an
organization. Enterprise counts people once across the enterprise, however
many of its organizations they belong to. For invoices and contracts, a
custom contract applies (contact).

**Who manages a plan.** Basic: the owners of the repository's space (the
user of a personal space). Pro: the organization's owners. Enterprise: the
enterprise's owners. If the owner who paid stops being an owner, the
subscription stays and the other owners are told, on the billing page, to
replace the payment (PayPal cannot move a subscription to another payer: a
new checkout after the old one is cancelled does that).

**Coverage.** A plan covers what is below it: a repository of an
organization on Pro, and an organization or repository of an enterprise on
Enterprise, buy nothing of their own (409).

**Storage.** Past its limit a unit takes no new uploads (402
`storage_limit`); nothing is deleted and everything stays readable.

- Free (1 GiB) and Basic (10 GiB) limit one repository. A repository counts
  everything it holds, a document it shares with another repository of its
  space included.
- Pro's 100 GiB is shared by an organization's repositories, and a document
  they share counts once. A repository of a Pro organization, of an
  enterprise on Enterprise, or of a space with a plan the operator
  provisioned has no limit of its own.
- Counted: conversation documents, secrets and settings, session reports and
  notes, which users upload and can delete. Not counted: what the server
  derives, such as the Git host's commits, branches and pull requests, read
  indexes and usage counters.
- A repository that held more than 1 GiB when the limits began may hold up to
  10 GiB for 7 days from the first billing pass that puts Free on it; then,
  past 1 GiB, it takes no new upload until it holds less or has Basic.
- Before a repository moves to another space, the request shows what it
  holds; the side that answers sees whether it fits its space, and a move
  past the destination's limit is refused (402).
- A repository has its limit from the moment it is created or moved to
  another space (in the same transaction), not from billing's next pass.
  When an organization joins or leaves an enterprise, or a subscription
  ends, the limits of its repositories follow within five minutes.
- One account creates at most 20 repositories an hour, personal and
  organization repositories together (429 past it), since Free includes
  1 GiB for each.

**Operator alerts** (not limits; nothing is refused): a space without a paid
plan past 10 GiB, and an enterprise past 1 TiB for each bundle (to offer a
custom contract), are written to the API log as `billing: operator alert`.

**Launch promotion**, for checkouts until `BILLING_PROMO_UNTIL`
(default 2026-12-31T23:59:59Z), once a space: every monthly plan's first
month is free; an annual plan's first year is 30% off for Basic ($84), 40%
off for Pro ($144) and 40% off for Enterprise ($1,140 a bundle). From the
renewal the regular price applies.

**Enterprise people.** The people of an enterprise are those with write
access in its organizations. People past the bundles are let in at once.
The billing page asks the enterprise's owners to approve more bundles at
PayPal; an approved change is charged from the next payment. If the bundles
still do not cover the people when that payment is due, only the
enterprise's settings stop changing; sign-ins, accounts and data are
untouched.

**Enterprise structure.** An organization joins an enterprise only with
both sides' consent (one side's owner asks, an owner of the other accepts
within seven days); only the enterprise's owners and admins remove one,
which then has its own plan (Free without one). An organization is shown
only to its members; the enterprise's owners and admins see each
organization's name, members, repositories and storage (view only) and
assign the enterprise's members to its organizations; an owner of the
enterprise may join any of them, which is recorded.

An organization on Pro that joins an enterprise on Enterprise (or whose
enterprise starts Enterprise) is on Enterprise at once: its own plan ends
there and then, and is never brought back by PayPal's later answers. Billing's
periodic pass cancels it at PayPal and refunds the share of its last payment
for the days left: a day begun counts as used, the payment is divided by the
days of its actual billing period (28 to 31, or 365 and 366), and fractions of
a cent are dropped (ten days used of thirty, twenty refunded). A free first
month, or a grant, has nothing to refund. PayPal refunds a payment for 180
days; past that, or when it refuses, the operator is told (`billing: operator
alert: refund by hand`) and refunds directly. An organization removed from the
enterprise is on Free at once. The billing page shows the organization the
refund. Basic of a repository that a Pro organization or an enterprise on
Enterprise comes to cover stops renewing at PayPal instead, and stays until
the period paid for ends; nothing of it is refunded.

**Enterprise features** need an Enterprise subscription to be created or
changed: domain verification, OIDC and SAML connections, SAML signing key
rollovers, the CLI and MCP access approval policy, and owner recovery.
Without one (never had, lapsed, or bundles past due) only creating and
changing these is refused (402 `enterprise_subscription_required`); what is
in place keeps working: SSO sign-ins, the renewal of a domain the enterprise
holds, access approvals, and turning a connection off. An enterprise that
existed before billing started keeps its settings open for
`BILLING_ENTERPRISE_GRACE_DAYS` (default 30). Required SSO, SCIM, MFA and IP
policy enforcement, retention and external audit export are not built yet:
the pricing page shows them as coming, and claims nothing the server does
not enforce (see COMPLETION_PLAN.md).

**Operator accounts.** Before billing is turned on, the operator gives its
own units a plan without payment. A grant follows the billing units, as a
checkout does: a repository is given Basic, an organization Pro, an
enterprise account Enterprise; a personal space is given nothing, and
neither is a unit a plan already covers. Another tier, a personal space or
a covered unit is refused already in the dry run.

```bash
cxt-admin billing-grant --space ORG_SLUG --actor NAME            # dry run
cxt-admin billing-grant --space ORG_SLUG --actor NAME --apply    # Pro
cxt-admin billing-grant --repository OWNER/SLUG --actor NAME --apply   # Basic
cxt-admin billing-grant --enterprise SLUG --bundles 2 --actor NAME --apply
cxt-admin billing-grant --space SLUG --list
cxt-admin billing-grant --revoke GRANT_ID --actor NAME --apply
```

A grant is the subject's one active subscription: a checkout is refused
while it lasts, and it ends at `--until` or when revoked.

### How the server keeps it

- Twelve PayPal plans, named by `PAYPAL_PLAN_{BASIC|PRO|ENTERPRISE}_{MONTHLY|ANNUAL}_{PROMO|REGULAR}`.
  Basic and Pro are fixed-price plans without a quantity; Enterprise plans
  take the number of bundles as quantity, at a fixed price each. Promotion
  plans have one trial cycle (the free month, or the discounted year) and
  then the regular cycle. PayPal takes no tiered price in a trial cycle,
  which is why no plan is tiered.
- The server reads every plan back and refuses checkout on a plan whose
  cycles or prices differ from `domain.BillingPlanKey.Schedule`. A checkout
  takes a subject, a tier, an interval and (Enterprise) bundles, never an
  amount.
- `billing_subscriptions` holds what PayPal last said about each
  subscription, by subject (`repository:ID`, `namespace:ID` or
  `enterprise:ID`, which is also PayPal's `custom_id`); one active
  subscription per subject. Since 0174 a live row follows the units in the
  database too (Basic on a repository, Pro on a namespace, Enterprise on an
  enterprise). A
  confirmation, a verified webhook and a periodic refresh read the
  subscription again from PayPal; a second subscription that activates for
  the same space, or a second use of the promotion, is cancelled at PayPal
  and grants nothing (the operator is told to refund a first payment).
- Billing is off unless every `PAYPAL_*` variable is set; then every billing
  route answers 503 and nothing else changes (self-hosted servers).
- Keys, webhook signatures and buyer details are never logged.

### Why these numbers

- Fixed cost at launch is about $100 a month (larger Render API, MCP and
  database plans, Vercel Pro).
- After PayPal's fee (about 4.4% + $0.49), Basic monthly leaves about $11 and
  Pro monthly about $22.5; five to ten paying spaces cover the fixed cost.
- Storage costs about $0.30 per GB a month in the database: a full Basic
  space about $3. A full Pro space (about $30) loses money on its own, which
  is accepted because most spaces hold a few GiB.
- One Enterprise bundle leaves about $181 after fees. Held in the database,
  1 TiB would lose money from about 300 GiB; Enterprise has no limit, and
  the operator is told past 1 TiB a bundle to offer a custom contract, until
  conversation documents move to object storage (a later, separate change),
  where 1 TiB costs about $25 a month.

Namespaces of a server without billing stay in the **metering** state (empty
`StoragePolicy.Plan`), as before.

## Earlier drafts — superseded

Kept as design history. On 2026-09-16 CXTHub decided to operate free during its
initial phase, with the plan names **Free**, **Team** and **Enterprise** and
prices to be decided after observing real use. Earlier proposals were
storage-based pricing rather than charging for AI agent seats; 10 GiB included
and USD 0.07 per additional GiB-month (withdrawn); and Enterprise with 50 GiB
included and metered excess, which the operator can still provision with
`cxt-admin --namespace … --policy …` (billing never changes a `team` or `enterprise`
plan). A 2026-12-01 draft priced Basic and Pro by the person, with seat
limits, and an "Unlimited" plan at $97 per ten people; it was replaced by the
decision above before it was turned on.

## Reviewing the prices

Review retained-byte growth and deduplication, active repositories,
collaboration patterns, read and search cost, and direct customer feedback,
separating ordinary use from short test spikes. Prefer aggregate operational
measurements over collecting conversation content; billing adds no tracking
SDK or analytics collection. Prices change by creating new PayPal plans and
pointing the `PAYPAL_PLAN_*` variables at them, with the expected prices in
`domain.BillingPlanKey.Schedule` changed in the same release: existing
subscriptions stay on the plans they were bought on.
