# Pricing status and plans

## Public repositories are free — 2026-12-13

A public CXTHub repository is free and has no storage limit, so open-source
repositories cost nothing (the owner's decision of 2026-12-13). The defaults
chosen with it, which the owner may change later:

- **Public** is the CXTHub repository's visibility. With GitHub sync on it
  follows the GitHub repository's.
- **Unlimited** is the repository's total storage. The size limit of one
  upload stays.
- **Fair use, no blocking.** Nothing is refused for a public repository's
  size. The existing operator alert watches it: a space that pays nothing
  whose Free and public repositories hold more than 10 GiB together is
  reported to the operator (at most once a day for each space).
- **Made private again**, a repository has its plan's limit again (Free's
  1 GiB, Basic's 10 GiB): reads keep working, and past the limit only new
  uploads are refused (with the grace below when it is first past it). The
  repository settings warn before the change.
- **Basic** is not sold for a public repository (409, with a message that it
  is already free). A Basic bought while it was private keeps its renewal;
  its owners may cancel it.
- **Pro and Enterprise seats** leave out a person whose only write access is
  to public repositories. An organization's owners (and its members, when
  its default role writes) are left out only while every repository of the
  organization is public; an organization without repositories still counts
  its owners. Basic still counts every writer of its one repository.
- A visibility change puts the repository's new limit in the same
  transaction, from the settings or from the GitHub sync; billing's periodic
  pass corrects anything missed.
- A public repository does not count toward its space's shared storage
  either (Pro's 10 GiB a seat; migration 0204): its uploads are not held by
  the space's limit. Made private, it counts in the space again at once; the
  change is never refused for storage, and a space then past its limit takes
  no upload that grows it until it holds less (no grace). The operator alert
  for Free spaces keeps counting public repositories, from their own
  accounts. An enterprise's total, which only sizes the operator's
  Enterprise alert, leaves them out like any space's sum.

## Decision — 2026-12-06 (Basic by seat)

The 2026-12-05 decision moved Pro to seats and, with it, took Basic off sale.
Taking Basic off was not the user's decision: individuals and small teams
should have a plan cheaper than Pro. On 2026-12-06 the user chose to sell
Basic again, for one repository and priced by the seat with Pro's machinery.
Everything else of 2026-12-05 stays: Free, Pro, Enterprise, the promotion
once for each account and each PayPal payer.

CXTHub sells its plans through PayPal subscriptions, in US dollars, to
customers in the United States. Basic, Pro and Enterprise are priced by the
people with write access; reading is free. No plan limits the people with
write access. Each plan is bought for a repository, a space or an
enterprise, never for the person who pays:

| Plan | Monthly | Annual | Bought for | Storage |
|---|---|---|---|---|
| Free | $0 | – | – | 1 GiB for each private repository, and no limit for a public one (fair use); any number of repositories, private ones included |
| Basic | $6 a seat | $60 a seat | one repository, one seat for each person with write access to it (at least one) | 10 GiB for the repository, whatever its seats |
| Pro | $8 a seat | $80 a seat | a personal space or an organization, one seat for each person with write access | 10 GiB for each seat, shared by the space's repositories |
| Enterprise | $190 per 10 people ($19 a person) | $1,900 per 10 people | one enterprise account | several organizations (teams), any number of repositories, no storage limit |

Enterprise counts people once across the enterprise, however many of its
organizations they belong to. More than 1,000 seats or 100 bundles, an
invoice or a contract: a custom contract applies (contact; see
[Custom contracts](#custom-contracts)).

**People with write access.** A space's people are its user (a personal
space) or its owners (an organization), and everyone who may write to its
repositories: a repository's members, maintainers and owners, the
organization's members when its default repository role writes, and teams
granted write access. A repository's people (Basic) are the same, for that
repository alone: the user of its personal space or its organization's
owners, its creator, its members, maintainers and owners, the organization's
members when the default repository role writes, and teams granted write
access to it. An enterprise's people are those of its organizations. A
checkout buys at least the seats or bundles they need, and may buy more.

**People past the seats or bundles** are let in at once. The billing page
asks the owners to approve more at PayPal; an approved change is charged
from the next payment (on an annual plan, the renewal). Until then a Pro
space keeps the storage of the seats paid for and nothing else changes; if
an enterprise's bundles still do not cover its people when that payment is
due, only the enterprise's settings stop changing (sign-ins, accounts and
data are untouched). A repository on Basic keeps its 10 GiB whatever its
seats.

**Who manages a plan.** Basic: the owners of the repository's space (the
user of a personal space, or the organization's owners), and every owner of
the repository (its creator, or the owner role), as before 2026-12-05; a
repository an account owns in a space it does not manage is listed on its
own, after its spaces. Pro: the user of a personal space, or the
organization's owners. Enterprise: the enterprise's owners. If the owner who
paid stops being an owner, the subscription stays and the other owners are
told, on the billing page, to replace the payment (PayPal cannot move a
subscription to another payer: a new checkout after the old one is
cancelled does that).

**Coverage.** An organization of an enterprise on Enterprise buys nothing of
its own (409). Nor does a repository of a space on Pro, of an organization
of an enterprise on Enterprise, or of a space with a plan the operator
provisioned. A repository on Basic whose space later buys Pro, or whose
organization joins an enterprise on Enterprise (or moves into such a space),
is held by the covering plan at once (no limit of its own); billing's
periodic pass stops its Basic's renewal at PayPal, and the Basic stays until
the end of the period paid for, with nothing refunded, as before 2026-12-05.
A Basic checkout approved at PayPal after such a plan already covers its
repository is refused when it activates: cancelled at PayPal, with no paid
period and no promotion used, and the operator is told to refund a first
payment.

**Storage.** Past its limit a unit takes no new uploads (402
`storage_limit`); nothing is deleted and everything stays readable. A
repository's settings show its owners what it uses of its limit and the plan
it comes from ("0.4 GiB of 1 GiB used · Free plan"), and whether the limit is
the repository's own (Free, Basic) or shared by its space's repositories
(Pro, with the space's total and the repository's part of it; Enterprise,
what the organization holds, with no limit). The space's numbers are shown
only to those who may read the space's storage (the user of a personal
space, an organization's owners and admins); another owner of the
repository sees that the limit is shared, the plan, the state and what the
repository holds. How to get more is shown to those who may buy it.
`GET /api/v1/repositories/{id}/storage` answers it from the storage accounts.

- Free's 1 GiB and Basic's 10 GiB limit one repository. A repository counts
  everything it holds, a document it shares with another repository of its
  space included.
- Pro's 10 GiB for each seat is shared by its space's private repositories
  (a personal space's or an organization's), and a document they share
  counts once; public repositories do not count. A repository of a space on Pro, of an organization of an enterprise
  on Enterprise, or of a space with a plan the operator provisioned has no
  limit of its own.
- Counted (the owner's decision of 2026-12-03): conversation documents,
  secrets and settings, session reports and notes (a report by its body),
  which users upload and can delete. Not counted: internal records and what
  the server derives, such as a session's summaries, the reports the server
  keeps after a replacement, token counts, which sessions are open, search
  and read indexes, and the Git host's commits, branches and pull requests.
- A grace, not an immediate refusal: a repository or a space that is past
  its limit when the storage worker first measures it, or when billing first
  gives it a limit (every repository when billing is turned on; a repository
  whose space's Pro ends; a space that buys Pro with fewer seats than what it
  holds), may hold up to 10 times its limit for 7 days (Free's 1 GiB up to
  10 GiB, Basic's 10 GiB up to 100 GiB, Pro's seats' storage up to 10 times;
  migration 0191). A grace that is running is kept, at 10 times the new
  limit, if the plan changes while the account is still past it. After the
  grace, past its limit, it takes no upload that grows it until it holds
  less or its plan includes more. A lower plan later (Basic ending) gives no
  grace. The notice: the repository's page shows its owners a banner while
  it (or its space) is past the limit, saying until when it takes uploads and
  up to how much, or that it takes none (a space's numbers and the grace's
  end only to those who may read the space's storage); its settings and the
  billing page show the same. No e-mail is sent: the server has no e-mail path to owners
  for this (the notification outbox delivers to a repository's webhook).
  `schemas/db/maintenance/storage_over_limit.sql` recounts every account from
  what is stored, read only, lists those past their limit, and measures the
  documents that only kept replaced reports name.
- The conversation documents that only kept replaced reports name, and the
  chunks only they name, do not count (decision of 2026-12-06, migration
  0195): keeping them is the server's safety net, not the user's choice. A
  document that a stored report also names counts.
- Until the storage worker has measured a space or repository once (after
  migration 0179), no limit refuses its uploads.
- Before a repository moves to another space, the request shows what it
  holds; the side that answers sees whether it fits its space, and a move
  past the destination's limit is refused (402).
- A repository has its limit from the moment it is created or moved to
  another space (in the same transaction), not from billing's next pass.
  When an organization joins or leaves an enterprise, or a subscription
  ends, the limits of its repositories follow within five minutes.
- Not a plan limit: as a guard against scripts, one account creates at most
  20 repositories an hour, personal and organization repositories together
  (429 past it). No plan limits how many repositories an account or a space
  has.

**Operator alerts** (not limits; nothing is refused, and no upload or
repository creation is blocked): a space without a paid plan whose Free
repositories hold more than 10 GiB together (each object counted once, from
the repositories' own counts; a repository on Basic, or one that holds
nothing, is left out, and so is a space with a plan the operator provisioned;
a space or Free repository the storage worker has not measured yet waits
until it is), which may be someone spreading what they store over many free
repositories, and an enterprise past 400 GiB for each bundle (to offer a
custom contract), or past the storage its contract agreed when that is more,
are written to the API log as `billing: operator alert`, at
most once a day for each.

**Launch promotion**, for checkouts until `BILLING_PROMO_UNTIL`
(default 2026-12-31T23:59:59Z), for a space's or enterprise's first
subscription, once for each CXTHub account that pays and once for each
PayPal account that pays (a second repository or space, or a new
organization, of the same payer gets the regular price; a promotion
subscription that activates for a PayPal payer who already had it is
cancelled and grants nothing): every monthly plan's first month is free; an
annual plan's first year is 30% off for Basic ($42 a seat) and Pro ($56 a
seat), and 40% off for Enterprise ($1,140 a bundle). From the renewal
the regular price applies.

**Enterprise structure.** An organization joins an enterprise only with
both sides' consent (one side's owner asks, an owner of the other accepts
within seven days); only the enterprise's owners and admins remove one,
which then has its own plan (Free without one). People who are not members of
an organization see only its name and public repositories, and nothing of one
that has none; the enterprise's owners and admins see each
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
refund.

**Enterprise features** need an Enterprise subscription to be created or
changed: domain verification, OIDC and SAML connections, SAML signing key
rollovers, the CLI and MCP access approval policy, owner recovery, and the
delivery of the audit log to an external sink. Without one (never had,
lapsed, bundles past due, or an invoice of its contracts owed more than 30
days past its due date) only creating and changing these is refused (402
`enterprise_subscription_required`); what is in place keeps working: SSO
sign-ins, the renewal of a domain the enterprise holds, access approvals,
the audit log's delivery and new credentials for its sink, and turning a
connection off or a sink off. An enterprise that existed before billing
started keeps its settings open for `BILLING_ENTERPRISE_GRACE_DAYS` (default
30). The enterprise IP allowlist is built (turning one on needs the plan;
changing or turning off one in place does not). Required SSO is
built, and so are retention periods (saving one that deletes more needs the
plan; removing or lengthening one, and legal holds, do not; a period in place
keeps deleting while the plan has lapsed). MFA enforcement is built as well:
Require MFA is enforced under Require SSO. The pricing page's "MFA enforcement" line
says so. The IP allowlist works on the hosted service, whose proxies are measured
(see [Which address counts](ENTERPRISE_IDENTITY.md#which-address-counts)). SCIM provisioning is built: creating a SCIM token needs
the subscription; tokens in place keep provisioning and deprovisioning while
it has lapsed, and revoking one is always allowed.

**Operator accounts.** Before billing is turned on, the operator gives its
own spaces a plan without payment. A grant follows the billing units, as a
checkout does: a repository is given Basic, a personal space or an
organization Pro, an enterprise account Enterprise, at least the seats or
bundles its people need; what a plan above covers is given nothing.
Another tier or a covered organization is refused already in the dry run.

```bash
cxt-admin billing-grant --space SLUG --actor NAME                   # dry run
cxt-admin billing-grant --space SLUG --actor NAME --apply           # Pro, the seats its people need
cxt-admin billing-grant --space SLUG --seats 5 --actor NAME --apply
cxt-admin billing-grant --repository OWNER/SLUG --actor NAME --apply  # Basic, the seats its writers need
cxt-admin billing-grant --enterprise SLUG --bundles 2 --actor NAME --apply
cxt-admin billing-grant --space SLUG --list
cxt-admin billing-grant --revoke GRANT_ID --actor NAME --apply
```

A grant is the subject's one active subscription: a checkout is refused
while it lasts, except for a [trial](#trials), which is stored the same way,
and it ends at `--until` or when revoked. A grant's seats are fixed when it is
given: give it again for more people. `--list` marks a trial with
`"trial": true`.

### Trials

A free trial of a paid plan, started on the web without a card (decision of
2026-12-29). **Trials open on 2027-01-07 at 00:00 in Seoul**, with the terms that
name them (decision of 2026-12-30), or when `BILLING_TRIALS_FROM` says ([opening
free trials](INSTALLATION.md#opening-free-trials)); until then the server answers
every start with 503, and nothing about trials shows.

- **What and how long:** Basic for a private repository and Pro for a personal
  space or an organization, 14 days each. A trial gives what the plan gives.
  Enterprise has no trial.
- **Who:** whoever may buy the plan. A repository or a space has one trial, and
  none once it had a plan. An account starts one trial of each plan. Where a
  plan, or a trial, from above covers something there is nothing to try, nor for
  a public repository, nor on a plan this server does not sell.
- **Seats:** everyone with write access is covered. The seats follow the people
  upwards, and a trial never leaves a space with less storage than it had.
- **Beside a Basic that is paid for or granted:** the repositories of a space
  that tries Pro share nothing while one of them has such a Basic, because the
  others could use up what it gives. Each private repository then has 10 GiB of
  its own. This follows at once when a Basic begins or ends during the trial; a
  repository that then holds more than its 10 GiB has the seven days above.
- **Buying meanwhile:** the plan can be bought at any time, and so can Basic for
  a repository of a space that tries Pro. Buying the plan that is tried ends the
  trial at that moment. A trial does not use up the launch promotion, and it
  never stops, refuses or ends a plan somebody pays for.
- **The end:** it ends by itself. Nothing is charged, and nothing is deleted
  because of it. What is then over the limit of its plan has the seven days above.
- **Reminder:** one e-mail, three days before the end, to the account that
  started the trial, while it still manages what it is for. None after the plan
  was bought, or where a plan above covers it after the end.
- **What is asked:** a name, a job level, a role, the size of the company and
  what CXTHub is for. A trial starts only when every question is answered: the
  answers decide which pages of the guide the person is shown first, and what to
  improve. The server keeps the last ones of each account for twelve months, or
  until the account is deleted or the person asks for them to be deleted, and
  writes none of them to its log.
- **Advertising by e-mail:** whoever starts a trial may also agree to it. That is
  a question of its own, and no condition: the trial is the same without it. They
  can give the consent or take it back at any time in the account settings. The
  server keeps every change, with its time and the version of the words that were
  asked with, until the account is deleted. It sends no advertising itself.
- **Deleting:** the trial of a deleted repository or organization waits with it,
  and a restore brings it back until its original end. When the account that
  started it is deleted, the trial of its own space ends; one of an organization
  runs on.

```bash
cxt-admin billing-trials             # trials with their end, whether the plan was bought, and how often each answer was given
cxt-admin billing-trials --answers   # each account's answers too: personal data
cxt-admin billing-trials --mail-list # who agreed to advertising by e-mail: address, name and answers
cxt-admin billing-trials --delete-answers NAME           # whether the account with this handle has answers
cxt-admin billing-trials --delete-answers NAME --apply   # delete them, for a person who asked for it
cxt-admin billing-grant --revoke TRIAL_ID --actor NAME --apply   # end one early
```

A trial is a row of `billing_subscriptions` with the provider `operator` and the
plan `trial`. The rows stay, so that a trial that ended still counts; unique
indexes decide between two starts at the same moment. The answers are in
`billing_trial_answers`, the consents in `marketing_consents`.

**Send advertising only to `--mail-list`**, listed anew before each mail: it holds
the accounts whose last word is yes, each with a verified address, and nobody
else; where two accounts share an address, the last word of either counts.
Without that consent the answers serve only what is written above. When the words
of the question change, change `MarketingWording` in
`backend/internal/domain/marketing_consent.go` with them.

### Custom contracts

An enterprise may pay for Enterprise by invoice instead of at PayPal (owner
decision, 2026-12-06):

- **Who:** a contract for at least 5 bundles (50 seats) paid by invoice, on
  an annual term, and at most 1,000 bundles (10,000 people; PayPal sells at
  most 100).
  Fewer bundles, or monthly, buy Enterprise at PayPal.
- **Term:** at least twelve months from its start (`--from`, default the day
  it is recorded, at most 31 days back): a term from 2026-12-01T00:00:00Z
  ends at 2027-12-01T00:00:00Z or later. It ends at most three years ahead.
  The operator renews it before it ends (`--renew`, a later end; the bundles,
  reference and agreed storage may change). A contract whose term passes
  without renewal is marked ended by the billing pass, keeping its end, and
  the enterprise is then without an Enterprise plan until a new contract is
  recorded. `--end` ends a contract early.
- **No overlap with PayPal:** a contract is refused while the enterprise has a
  PayPal subscription that is active, approved or suspended, or a checkout
  started in the last 72 hours that may still be approved: cancel it at PayPal
  first. A cancelled one still paid until a date is allowed; the dry run warns
  about the overlap. So is an older checkout, with a warning: billing no longer
  follows it, and if the payer still approves it PayPal charges it, which the
  operator refunds. A checkout is refused while the contract lasts (it is the
  enterprise's one active subscription).
- **Invoices:** the operator sends each invoice by hand, outside CXTHub, on
  net 30 terms (due 30 days after it is issued), and records it, its payment,
  or that it is owed no more (`--void`: sent in error, replaced, credited).
  An invoice is issued at most a year before its contract's term began.
  CXTHub neither sends nor collects invoices, and partial payments are not
  recorded: an invoice is owed until it is paid in full or voided. Dates are
  in UTC.
- **Overdue:** an invoice of any of the enterprise's contracts, the current or
  an earlier one, owed 30 days past its due date counts as a lapsed plan for
  the enterprise's settings: they stop changing (402
  `enterprise_subscription_required`, reason `invoice_overdue`) until it is
  paid or voided, whatever plan the enterprise has now, and in the grace of
  an enterprise from before billing too. Sign-ins with the settings in place, the organizations'
  plan, their storage and every other datum are untouched. An invoice past
  due but within the 30 days changes nothing; the billing page shows it. The
  billing pass tells the operator about each invoice past due, once a day
  (`billing: operator alert: invoice ...`).
- **Storage above 1 TiB:** Enterprise has no storage limit. The operator is
  alerted past 400 GiB for each bundle (`billing: operator alert`), which is
  when a contract with agreed storage is offered. A contract may record the
  storage agreed (`--storage-gib`, up to 1 PiB); the alert then fires only past
  the larger of the two, and asks to review the contract's storage. Price the
  agreed storage into the contract: an Enterprise bundle stops paying for
  itself at about 430 GiB held in the database (see *Why these numbers*).
- **Seen by the owners:** the billing page shows the contract's reference, the
  end of its term, and the invoices still owed of all its contracts (amount,
  due date, past due or more than 30 days past due), with no PayPal actions.
- **History:** every record, renewal, end, invoice, payment and void is kept
  in the contract's append-only history (who, when, before and after; shown
  by `--list`), and written to the enterprise's audit log as
  `enterprise.contract.*` by `operator:NAME`. A term that passes is recorded
  as ended too: by the operator who records the next contract, or by
  `system` when the billing pass marks it ended.

The process, by the operator, with the migration principal's credential in
`CXT_POSTGRES_DSN` (it owns the contract tables; the server only reads them).
Every command is a dry run without `--apply`, with the same checks:

```bash
# 1. Record the signed contract: dry run first, then --apply.
cxt-admin billing-contract --enterprise SLUG --reference C-2026-001 --from 2026-12-01T00:00:00Z --until 2027-12-01T00:00:00Z --bundles 6 --actor NAME
cxt-admin billing-contract --enterprise SLUG --reference C-2026-001 --from 2026-12-01T00:00:00Z --until 2027-12-01T00:00:00Z --bundles 6 --storage-gib 2048 --actor NAME --apply
# 2. Send the invoice by hand, then record it: due 30 days after --issued.
cxt-admin billing-contract --invoice CONTRACT_ID --reference INV-1042 --amount 11400.00 --issued 2026-12-07T00:00:00Z --actor NAME --apply
# 3. When it is paid, record the payment (--at defaults to now) ...
cxt-admin billing-contract --paid INVOICE_ID --at 2027-01-05T00:00:00Z --actor NAME --apply
#    ... or, if it is owed no more, void it.
cxt-admin billing-contract --void INVOICE_ID --actor NAME --apply
# Review: the contracts, their invoices and history, the people against the bundles.
cxt-admin billing-contract --enterprise SLUG --list
# Renew before the term ends.
cxt-admin billing-contract --renew CONTRACT_ID --until 2028-12-01T00:00:00Z --bundles 8 --actor NAME --apply
# End it early (billing-grant --revoke refuses a contract).
cxt-admin billing-contract --end CONTRACT_ID --actor NAME --apply
```

A contract holds at least the bundles the enterprise's people need when it
is recorded or renewed: one for every 10 people, past PayPal's 100 (1,500
people need 150 bundles, whatever `--bundles` says below that). An enterprise
of more than 10,000 people needs more than a contract holds, and recording or
renewing it is refused. People added later are let in, and the operator sees
them against the bundles with `--list` and invoices the difference at the
renewal. The commands above are run, as written, by
`TestBillingContractPGDocumentedProcess`. A contract is stored as an operator grant (provider `operator`, plan
`contract`, interval annual) plus migration 0192's `billing_contracts`,
`billing_contract_invoices` and `billing_contract_events`, which are never
deleted from.

### How the server keeps it

- Twelve PayPal plans, named by `PAYPAL_PLAN_{BASIC|PRO|ENTERPRISE}_{MONTHLY|ANNUAL}_{PROMO|REGULAR}`.
  Every plan takes a quantity (seats for Basic and Pro, bundles for
  Enterprise) at a fixed price each. Basic's four are optional: without
  them, or while one is refused by the plan check (the fixed-price Basic
  plans of 2026-12-02 take no quantity), billing stays on and only Basic's
  checkout is refused (503 `billing_plan_unverified`). Promotion plans have one trial cycle (the free month, or
  the discounted year) and then the regular cycle. PayPal takes no tiered
  price in a trial cycle, which is why no plan is tiered.
- The server reads every plan back and refuses checkout on a plan whose
  cycles or prices differ from `domain.BillingPlanKey.Schedule`, or that
  takes no quantity. A checkout takes a subject, a tier, an interval and a
  quantity, never an amount.
- A subscription whose plan ID no variable names any more (a variable
  removed or changed after it was bought) is still followed by the tier,
  interval and promotion it was stored with, and the operator is told
  (`billing: operator alert: subscription ... is on a plan no
  PAYPAL_PLAN_* variable names`). A tier is sold only while all four of its
  plans are verified; the catalog and checkout agree.
- `billing_subscriptions` holds what PayPal last said about each
  subscription, by subject (`repository:ID`, `namespace:ID` or
  `enterprise:ID`, which is also PayPal's `custom_id`); one active subscription per subject. A
  confirmation, a verified webhook and a periodic refresh read the
  subscription again from PayPal; a second subscription that activates for
  the same space, or a second use of the promotion by a space or a payer, is
  cancelled at PayPal and grants nothing (the operator is told to refund a
  first payment). Each pass compares every subscription's seats or bundles
  with its people.
- The earlier fixed-price Basic and Pro subscriptions stay as history;
  migration 0183 refused to run while one was live. Migration 0188 lets
  billing put Basic's 10 GiB on a repository again.
- Billing is off unless every required `PAYPAL_*` variable is set; then every billing
  route answers 503 and nothing else changes (self-hosted servers).
- Keys, webhook signatures and buyer details are never logged.

### Why these numbers

Every figure is a month, after PayPal's US fee of 3.49% + $0.49 a payment
(4.4%, for an account outside the US, moves each result by less than $0.30).
People cost about $4.41 each a month by month 12, by the ROI method this
review used ($2.20 after optimisation): about $3.17 that does not grow
(server, transfer) and about $1.24 of stored conversations. On Render the
server part is a fixed cost until several hundred people, so these figures
are conservative. 1 GiB is 1.074 GB; Render's database storage costs about
$0.30 a GB.

| Case | Revenue | Margin at $4.41 / $2.20 a person |
|---|---|---|
| Basic, 1 seat, monthly | $6 | +$0.89 / +$3.10 |
| Basic, 3 seats, monthly | $18 | +$3.65 / +$10.28 |
| Basic, 10 seats, monthly | $60 | +$13.32 / +$35.42 |
| Basic, 1 seat, annual ($60 a year) | $5.00 | +$0.37 / +$2.58 |
| Basic, 1 seat, first annual year ($42) | $3.50 | −$1.07 / +$1.14 |
| Basic, 1 seat holding its full 10 GiB in the database | $6 | −$1.09 (storage $3.22 and $3.17 of server) |
| Pro, 1 seat, monthly | $8 | +$2.82 / +$5.03 |
| Pro, 3 seats, monthly | $24 | +$9.44 / +$16.07 |
| Pro, 10 seats, monthly | $80 | +$32.62 / +$54.72 |
| Pro, 1 seat, annual ($80 a year) | $6.67 | +$1.98 / +$4.19 |
| Pro, 1 seat, first annual year ($56) | $4.67 | +$0.05 / +$2.26 |
| Pro, 1 seat holding its full 10 GiB in the database | $8 | +$0.84 (storage $3.22 and $3.17 of server) |
| Enterprise, 10 people, monthly | $190 | +$138.78 / +$160.88 |

- Two Basic cases lose money at the conservative cost: one seat whose
  repository holds its full 10 GiB in the database loses about $1.09 a
  month, and one seat in its first annual year ($42) about $1.07 a month.
  Both make money at the $2.20 cost (the 10 GiB case once conversation
  documents are in object storage). A repository's 10 GiB does not grow
  with its seats, so from about two seats even a full repository pays for
  itself (two seats, $12, with 10 GiB: about +$1.53). The first annual year
  of Pro is about break-even, which was accepted for the discount. Every
  other case makes money. The free first month costs one month's cost of
  each person.
- An Enterprise bundle stops paying for itself at about 430 GiB held in the
  database (after its ten people's cost); the operator is told at 400 GiB a
  bundle. Conversation documents in object storage (1 TiB about $25 a
  month) move every case toward the $2.20 column.
- Fixed cost is about $20 to $70 a month as run today, about $75 to $85 at
  the least to take payments (an MCP service that does not sleep, and
  Cloudflare's $5 plan for the web, whose free plan ends at 100,000 requests a
  day), and about $170 with every service on `render.yaml`'s plans. About 17 to
  28 paying writers cover $85.
- A seat added mid-period is charged from the next payment: on a monthly
  plan that leaves about half a month unpaid on average (about $2 a
  person), accepted; on an annual plan up to eleven months.

## Earlier drafts — superseded

Kept as design history. On 2026-09-16 CXTHub decided to operate free during its
initial phase, with the plan names **Free**, **Team** and **Enterprise** and
prices to be decided after observing real use. Earlier proposals were
storage-based pricing rather than charging for AI agent seats; 10 GiB included
and USD 0.07 per additional GiB-month (withdrawn); and Enterprise with 50 GiB
included and metered excess, which the operator can still provision with
`cxt-admin --namespace … --policy …` (billing never changes a `team` or `enterprise`
plan). The 2026-12-05 decision (seats) moved Pro to $8 a
seat for a personal space or an organization and took Basic off sale; the
2026-12-06 decision above brought Basic back, by seat, for one repository.
A 2026-12-01 draft priced Basic and Pro by the person, with seat
limits, and an "Unlimited" plan at $97 per ten people; it was replaced
before it was turned on. The 2026-12-02 decision sold Basic ($12 a month,
$120 a year) for one repository with 10 GiB, and Pro ($24, $240) for one
organization with 100 GiB, both at a fixed price whatever the people, with
the promotion once a space; a review by people's cost found Basic losing
money from three people, and the 2026-12-05 decision above replaced both
before billing was turned on.

## Reviewing the prices

Review retained-byte growth and deduplication, active repositories,
collaboration patterns, read and search cost, and direct customer feedback,
separating ordinary use from short test spikes. Prefer aggregate operational
measurements over collecting conversation content; billing adds no tracking
SDK or analytics collection. Prices change by creating new PayPal plans and
pointing the `PAYPAL_PLAN_*` variables at them, with the expected prices in
`domain.BillingPlanKey.Schedule` changed in the same release: existing
subscriptions stay on the plans they were bought on.
