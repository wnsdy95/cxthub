# Pricing status and draft plans

## Current decision — 2026-12-01

CXTHub sells four plans through PayPal subscriptions, in US dollars. How the
server keeps them is in [BILLING.md](BILLING.md).

| Plan | Monthly | Annual | People | Storage |
|---|---|---|---|---|
| Free | $0 | – | no limit | 1 GiB |
| Basic | $12, each extra person $8 | $120, each extra person $80 | up to 5 | 10 GiB |
| Pro | $24 for 3 people, each extra person $12 | $240, each extra person $120 | no limit | 100 GiB |
| Unlimited | $97 per 10 people | $970 per 10 people | no limit | 1 TiB fair use per 10 people |

A person counts when they can write to a repository of a space the account
owns (its own, and the organizations it owns); people who only read do not.
Free has no limit on people, only its 1 GiB a space (user decision,
2026-12-02).
Storage is the plan's for each owned space, whatever the number of people;
Unlimited adds 1 TiB of fair use with every bundle of ten, and the operator is
told about any space past 300 GiB.

Launch promotion, for checkouts until `BILLING_PROMO_UNTIL`
(2026-12-31T23:59:59Z), an account's first paid subscription only: the first
month of a monthly plan is free, extra people included; the first year of an
annual plan is 30% off for Basic ($84, 1 person) and 40% off for Pro ($144,
3 people) and Unlimited ($582 per bundle). People added to a Basic or Pro
first-year offer are covered at once at no further charge for the rest of
the first year, up to 5 (Basic) or 10 (Pro) people; from the renewal everyone
is charged at the regular price, and the discount does not come back (user
decision, 2026-12-02). The annual prices and the discounts are defaults that
can be changed.

Comparison by people, monthly: Pro costs less than Unlimited up to 17 people
(17: $192 against two bundles at $194); from 18 people Unlimited costs less
(18: $204 against $194).

### Why these numbers

- Fixed cost at launch is about $100 a month (larger Render API, MCP and
  database plans, Vercel Pro).
- After PayPal's fee (about 4.4% + $0.49), Basic monthly leaves about $11 and
  Pro monthly about $22.5; five to ten paying accounts cover the fixed cost.
  The annual promotion leaves about $6.6 (Basic) and $11.4 (Pro) a month.
- Storage costs about $0.30 per GB a month in the database: a full Basic
  space about $3. A full Pro space (about $30) loses money on its own, which
  is accepted because most spaces hold a few GiB.
- One Unlimited bundle leaves about $92 after fees and about $60 to $70
  after the load of ten people and object storage. Held in the database, it
  loses money from 300 GiB, hence the 1 TiB fair use and the operator alert
  at 300 GiB until conversation documents move to object storage (a later,
  separate change), where 1 TiB costs about $25 a month.
- Extra people cost under $1 a month each, so about 90% of their price
  remains.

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
plan).

## Reviewing the prices

Review retained-byte growth and deduplication, active repositories,
collaboration patterns, read and search cost, and direct customer feedback,
separating ordinary use from short test spikes. Prefer aggregate operational
measurements over collecting conversation content; billing adds no tracking
SDK or analytics collection. Prices change by creating new PayPal plans and
pointing the `PAYPAL_PLAN_*` variables at them, with the expected prices in
`domain.BillingPlanKey.Schedule` changed in the same release: existing
subscriptions stay on the plans they were bought on.
