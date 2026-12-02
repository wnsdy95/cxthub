# Pricing status and plans

## Current decision — 2026-12-02

CXTHub sells its plans through PayPal subscriptions, in US dollars. No plan
limits the people with write access.

| Plan | Monthly | Annual | Storage | Bought for |
|---|---|---|---|---|
| Free | $0 | – | 1 GiB | – |
| Basic | $12 | $120 | 10 GiB | a personal space or an organization |
| Pro | $24 | $240 | 100 GiB | a personal space or an organization |
| Enterprise | $190 per 10 people ($19 a person) | $1,900 per 10 people | 1 TiB fair use per 10 people, shared by the enterprise's organizations | an enterprise account |

Past 1 TiB a bundle, or for invoices and contracts, a custom contract applies
(contact).

**Plans belong to spaces, not to the person who pays.** A personal space and
each organization have their own subscription; a personal subscription is not
an organization's. Any owner of an organization manages its plan. If the
owner who paid stops being an owner, the subscription stays with the
organization and its other owners are told, on the billing page, to replace
the payment (PayPal cannot move a subscription to another payer: a new
checkout after the old one is cancelled does that). An Enterprise
subscription belongs to the enterprise account; its organizations share
bundles × 1 TiB.

**Storage.** A space past its plan takes no new uploads (402
`storage_limit`); nothing is deleted and everything stays readable. The
operator is told about any space past 300 GiB.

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
own organizations and enterprises a plan without payment, so that Free's
1 GiB does not stop their uploads. A grant follows the billing units, as a
checkout does (user decision, 2026-12-02): an organization is given Pro, an
enterprise account Enterprise; a personal space is given nothing (Basic is
for one of its repositories, Pro for an organization). Another tier, or a
personal space, is refused already in the dry run.

```bash
cxt-admin billing-grant --space ORG_SLUG --actor NAME            # dry run
cxt-admin billing-grant --space ORG_SLUG --actor NAME --apply    # Pro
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
  takes a space, a tier, an interval and (Enterprise) bundles, never an
  amount.
- `billing_subscriptions` holds what PayPal last said about each
  subscription, by subject (`namespace:ID` or `enterprise:ID`, which is also
  PayPal's `custom_id`); one active subscription per subject. A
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
  1 TiB would lose money from about 300 GiB, hence the fair use and the
  operator alert at 300 GiB until conversation documents move to object
  storage (a later, separate change), where 1 TiB costs about $25 a month.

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
