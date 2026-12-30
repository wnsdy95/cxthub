# Render deployment

The web in front of the services runs on [Cloudflare Workers](CLOUDFLARE.md) in
production. Where this guide says Vercel, the other host the web can run on, the
same holds for the Worker unless [its guide](CLOUDFLARE.md) says otherwise.

## Services and ownership

```text
Browser / CLI / MCP client
           |
  Web host, public origin
           |
           +-- /api/* ---------------------------> Render API: cxtd :8907
           |                                         |
           +-- /api/v1/oauth/requests/* ----+          |
           +-- /mcp, /oauth/*, /.well-known/*          |
                                          |          |
                               Render MCP: cxt-mcp :8908
                                          |          |
                                          +----------+
                                           PostgreSQL
```

The consent-specific API rule precedes `/api/*`. `/connect/mcp` is a frontend
route. Browsers use the public origin of the web throughout login and consent.
MCP clients connect directly to `https://mcp.cxthub.io/mcp` when the independent
MCP public origin is configured; discovery leads them back to the web for OAuth.
The API still validates that browser Origin behind the proxy: the Blueprint
sets `CXT_CORS_ORIGINS` from API's own `CXT_PUBLIC_URL` and fixes
`CXT_COOKIE_SECURE=1`. Keep SameSite=Lax and leave the cookie domain unset.

- `cxtd`: REST, sessions, uploads, GitHub callbacks/webhooks and all background
  workers (the read of the Git hosting provider, GitHub App work, document
  finalization, email, notifications, maintenance).
- `cxt-mcp`: MCP queries and OAuth registration, consent, token exchange and
  revocation. No GitHub credentials or email configuration are loaded.
- Shared application/domain code and PostgreSQL are the consistency boundary;
  the services do not replicate business rules or communicate over a private
  REST hop. Each has its own connection pool and shutdown lifecycle.
- OAuth/rate-limit records are writable operational data. Read-only MCP tools
  do not imply a read-only database account. Schema startup is verification-only;
  DDL belongs to the separate operator migration image and credential.

Before starting API, MCP, or worker processes, follow the
[explicit migration procedure](../docs/DATABASE_MIGRATIONS.md): drain the old
release, review the backup and compatible image/schema pair, apply with the
operator image using `--apply`, give the runtime accounts their rights on the
tables of this release (`schemas/db/runtime_rights/0062.sql`,
`schemas/db/runtime_rights/0161_0170.sql`,
`schemas/db/runtime_rights/0172.sql`, `schemas/db/runtime_rights/0173.sql`,
`schemas/db/runtime_rights/0175.sql`,
`schemas/db/runtime_rights/0176.sql`,
`schemas/db/runtime_rights/0179.sql`,
`schemas/db/runtime_rights/0180.sql`,
`schemas/db/runtime_rights/0181.sql`,
`schemas/db/runtime_rights/0182.sql`,
`schemas/db/runtime_rights/0184.sql`,
`schemas/db/runtime_rights/0187.sql`,
`schemas/db/runtime_rights/0189.sql`,
`schemas/db/runtime_rights/0190.sql`,
`schemas/db/runtime_rights/0192.sql`,
`schemas/db/runtime_rights/0193.sql`,
`schemas/db/runtime_rights/0195.sql`,
`schemas/db/runtime_rights/0196.sql`,
`schemas/db/runtime_rights/0197.sql`,
`schemas/db/runtime_rights/0198.sql`,
`schemas/db/runtime_rights/0199.sql`,
`schemas/db/runtime_rights/0200.sql`,
`schemas/db/runtime_rights/0201.sql`,
`schemas/db/runtime_rights/0202.sql`,
`schemas/db/runtime_rights/0206.sql`,
`schemas/db/runtime_rights/0207.sql`,
`schemas/db/runtime_rights/0208.sql`,
`schemas/db/runtime_rights/0209.sql`,
`schemas/db/runtime_rights/0210.sql`,
`schemas/db/runtime_rights/0211.sql`,
`schemas/db/runtime_rights/0212.sql`,
`schemas/db/runtime_rights/0213.sql`,
`schemas/db/runtime_rights/0214.sql`,
`schemas/db/runtime_rights/0216.sql` and
`schemas/db/runtime_rights/0217.sql`), verify,
then start runtime services with their separate DML credentials. On Render,
[`render-runtime-rights.yaml`](render-runtime-rights.yaml) gives those rights
from inside the database's private network, with the IP allow list closed:
create a Blueprint from it, run its one cron job once, read the job's `NOTICE`
lines, then delete the job. An unprepared or mismatched schema refuses startup.
This is a release requirement, not an automatically provisioned Render service
or pre-deploy hook. No new resources or credential grants are activated here.

Use the complete bundle of the release you deploy, with the number of migrations
and the digest that the
[current release catalog](../docs/DATABASE_MIGRATIONS.md#current-release-catalog)
names.
Bounded API, MCP, and worker roles use process admission **protocol 7**. The
historical schema-152 and protocol-v2/v3 qualifications are not current release
identities or evidence of production compatibility.

### Announcing a window to readers

Before any window, name it in `frontend/web/public/maintenance.json` and deploy
the web: `{ "origin": "https://cxthub.example", "windows": [{ "start":
"2031-01-02T13:00:00Z", "end": "2031-01-02T13:30:00Z" }] }`. `origin` is the
address of your web app; a site at another address shows nothing of the file.
Times are UTC and a window is at most a day long.

- From seven days before the start until the end, every page says at its top when
  the maintenance is, in the reader's own time zone, until the reader closes it.
  A page that is open reads the file again about once an hour.
- While the server does not answer, readers see when it is planned to be back.

If a window is moved or cancelled, change the file and deploy the web again: until
then it is still announced. An entry of the past shows nothing.

### Upgrading a 0170 database to 0171

Migration 0171 drops the tables of the capture approach and destroys their data
(see the [current release catalog](../docs/DATABASE_MIGRATIONS.md#current-release-catalog)).
The deployed release does not start on a database with 0171, and this release
does not start without it, so the services are stopped for the window:

1. Before the window, build the operator image of this release
   (`deploy/Dockerfile.migrate`), and check that automatic deploys of
   `cxthub-api` and `cxthub-mcp` are off, as
   [`render-repositories.yaml`](render-repositories.yaml) sets them
   (`autoDeployTrigger: "off"`), so that this release is not deployed before
   0171 is applied.
2. Suspend `cxthub-api` and `cxthub-mcp` and keep them suspended. A free
   instance that is only asleep wakes on the next request and would start the
   previous release.
3. Take a backup. Allow external access to the database from the operator's IP
   only, run `pg_dump --format=custom --file=before-0171.dump` with the
   operator connection string, and check it with `pg_restore --list`. Keep the
   file until this release has run well.
   - The connection string the dashboard shows carries the password Render
     first gave the account. If the password was changed since, the database
     refuses it (`password authentication failed`); give the current password
     as `PGPASSWORD` instead.
   - The dashboard's export (the database's Recovery page, Create export) holds
     no rights: its table of contents has no `ACL` entry. If you keep that
     export instead of a `pg_dump` of your own, also take
     `pg_dump --schema-only --format=custom --file=before-0171-schema.dump`
     before step 4, and check that `pg_restore --list` shows `ACL` entries in
     it. On the 0171 window of cxthub.io the export took about seven hours
     (7.2 GB compressed); the schema-only dump took seconds.
4. From the same machine, run the operator image of this release with
   `--apply`; it prints `{"mode":"apply","applied":1,"verified":true}`. Then
   run it without arguments; it prints `"verified":true`. 0171 needs no new
   runtime rights, so the rights job need not run again.
5. Restore `ipAllowList: []`. When the last entry is removed, the dashboard
   asks for the phrase `block all internet traffic to PostgreSQL` first.
6. Deploy this release to both services and resume them. Each log shows
   `schema: verified`; then open a repository's Sessions tab. Resuming a
   service can itself deploy the newest commit of its branch (on cxthub.io
   `cxthub-api` did, `cxthub-mcp` kept its earlier deploy), so check which
   commit each service is live on and deploy the one that is not on this
   release.
7. Leave automatic deploys off: each release is deployed by hand, as
   [repository distribution](../docs/REPOSITORY_DISTRIBUTION.md) requires.

0171 cannot be undone from the database. To go back, suspend both services,
restore `before-0171.dump` into a new, empty database with its owners and
rights (not with `--no-acl`); from the dashboard's export, restore it and then
the `ACL` entries of `before-0171-schema.dump` (list them with
`pg_restore --list`, keep the `ACL` lines, and give that list to
`pg_restore --use-list`). Then run `SELECT cxt_reset_catalog(id) FROM repos
ORDER BY id;` on it in one transaction as the operator, and deploy the previous
release against it. What was written after the backup is lost.

### Upgrading a 0171 database to 0172

Migration 0172 adds the token usage of sessions and the profile setting that
hides it (see the [current release catalog](../docs/DATABASE_MIGRATIONS.md#current-release-catalog)).
It destroys nothing, but the deployed release does not start on a database
with 0172 and this release does not start without it, so the window is the
same as for 0171, with one step more, the rights:

1. Before the window, build the operator image of this release, and check
   that automatic deploys of `cxthub-api` and `cxthub-mcp` are off.
2. Suspend `cxthub-api` and `cxthub-mcp`.
3. Take a backup, as for 0171.
4. Run the operator image of this release with `--apply`; it prints
   `{"mode":"apply","applied":1,"verified":true}`.
5. Give the runtime account its rights on the new table: from the operator's
   machine, `psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f
   schemas/db/runtime_rights/0172.sql`, or run the job of
   [`render-runtime-rights.yaml`](render-runtime-rights.yaml) from a Blueprint
   of this release's commit, which runs `0161_0170.sql` (changing nothing) and
   then `0172.sql`. Read the `NOTICE` lines.
6. Run the operator image without arguments; it prints `"verified":true`.
   Restore `ipAllowList: []` if it was opened.
7. Deploy this release to both services and resume them; check the commit
   each is live on, as for 0171. Each log shows `schema: verified`. On
   2026-12-01 `cxthub-mcp` came back on its earlier image and refused the
   database; deploy it by hand to its mirror's commit of the same release as
   `cxthub-api` (see step 7 of
   [Upgrading to 0172](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0172)).
8. Open a profile: `/api/v1/public/users/<handle>/token-activity` answers
   200. Leave automatic deploys off.

### Upgrading a 0172 database to 0173, and billing

Migration 0173 adds billing's tables. The window is the one for 0172, with
`schemas/db/runtime_rights/0173.sql` as the rights script (the rights job runs
every script). See
[Upgrading to 0173](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0173).

Billing is configured on `cxthub-api` only, in the dashboard: `PAYPAL_ENV`,
`PAYPAL_CLIENT_ID`, `PAYPAL_CLIENT_SECRET`, `PAYPAL_WEBHOOK_ID`, the eight
`PAYPAL_PLAN_{PRO,ENTERPRISE}_{MONTHLY,ANNUAL}_{PROMO,REGULAR}` and,
optionally, the four `PAYPAL_PLAN_BASIC_{MONTHLY,ANNUAL}_{PROMO,REGULAR}`
(without them only Basic is not sold), `BILLING_PROMO_UNTIL`,
`BILLING_ENTERPRISE_GRACE_DAYS` and, to open the [free
trials](../docs/PRICING.md#trials) at another time or not at all,
`BILLING_TRIALS_FROM`. Before
setting them, give the operator's own spaces Pro and enterprises Enterprise
(or a repository Basic) with `cxt-admin billing-grant`, so that Free's 1 GiB does not stop their
uploads. `scripts/paypal-billing-setup.sh` creates
the plans and the webhook and prints the values that are not secret. The
webhook points at `https://api.cxthub.io/api/v1/billing/paypal/webhook`, the
API's own domain, not the web host's `/api` rewrite; editing a webhook's URL
in PayPal keeps its ID, so `PAYPAL_WEBHOOK_ID` stays the same. Without
every required variable the API logs `billing: off: set ...` and answers 503 on the
billing routes; `cxthub-mcp` needs none of them. After a deploy, the API log
shows `billing: on (PayPal live)`, and any plan whose prices differ from the
server's in `billing: plans refused for checkout ...`. See
[pricing](../docs/PRICING.md).

### Upgrading a 0173 database to 0174

Migration 0174 changes only billing constraints (a subscription may name a
repository). The window is the one for 0173 without the rights step; see
[Upgrading to 0174](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0174). Build
the operator image from the release (`git archive <commit> | docker build -f
deploy/Dockerfile.migrate -t cxt-admin:0174 -`), apply, check, deploy
`cxthub-api`, and deploy `cxthub-mcp` by hand after it is resumed.

### Upgrading a 0174 database to 0175

Migration 0175 adds the function through which billing puts a space's
storage policy; without it, billing on `cxthub-api` logs `permission denied
for table storage_accounts` on every pass. The window is the one for 0174 plus
the rights step: after `--apply`, run `schemas/db/runtime_rights/0175.sql` as
the migration principal (or the rights job, which runs every script). See
[Upgrading to 0175](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0175). Keep
`PAYPAL_ENV` empty until both services of this release log `schema:
verified`.

### Upgrading a 0175 database to 0176

Migration 0176 adds the table of repository transfer requests. The window is
the one for 0175 with this release's rights step: after `--apply`, run
`schemas/db/runtime_rights/0176.sql` as the migration principal (or the rights
job, which runs every script). See
[Upgrading to 0176](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0176).

### Upgrading a 0182 database to 0183

Migration 0183 lets billing put Pro on a space for each seat (10 GiB a seat)
and no longer Basic; it stops, changing nothing, while a Basic or Pro
subscription at the earlier prices is live (one an enterprise's Enterprise
plan ended does not count). Run the read-only check in
[Upgrading to 0183](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0183) first,
end what it finds, and set the four `PAYPAL_PLAN_PRO_*` variables of
`cxthub-api` to the new Pro plans (`TIERS=PRO
scripts/paypal-billing-setup.sh`). It needs no rights script; 0179 to 0183
ship in one window.

### Upgrading a 0181 database to 0182

Migration 0182 ends an organization's own plan when its enterprise's
Enterprise plan covers it, and keeps the refunds of the rest of its period. The
window is the one for 0179 with this release's rights step: after `--apply`,
run `schemas/db/runtime_rights/0182.sql` as the migration principal (or the
rights job, which runs every script). When 0177 to 0182 ship together, one
window applies them all. See
[Upgrading to 0182](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0182).

### Upgrading a 0180 database to 0181

Migration 0181 adds the function through which a repository takes over the
old address of another. The window is the one for 0179 with this release's
rights step: after `--apply`, run `schemas/db/runtime_rights/0181.sql` as the
migration principal (or the rights job, which runs every script). When 0177
to 0181 ship together, one window applies them all. See
[Upgrading to 0181](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0181).

### Upgrading a 0179 database to 0180

Migration 0180 adds the table of enterprise join requests. The window is the
one for 0179 with this release's rights step: after `--apply`, run
`schemas/db/runtime_rights/0180.sql` as the migration principal (or the rights
job, which runs every script). When 0177 to 0180 ship together, one
window applies them all. See
[Upgrading to 0180](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0180).

### Upgrading a 0178 database to 0179

Migration 0179 counts storage by repository (Free's 1 GiB),
and session reports and notes in every account. The window is the one for
0177 with this release's rights step: after `--apply`, run
`schemas/db/runtime_rights/0179.sql` as the migration principal (or the rights
job, which runs every script). The migration measures nothing and takes under
a second; the storage worker then measures every space and repository in the
background, one per short transaction, and logs `storage: first measurement
done` when it has. Until then no limit refuses an upload. See
[Upgrading to 0179](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0179).

### Upgrading a 0176 database to 0177

Migration 0177 gives every repository without a space the personal space of
the user its address names, so storage, plans and billing count it. Run the
read-only check in
[Upgrading to 0177](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0177) first.
The window is the one for 0176 without a rights step.

### Upgrading a 0183 database to 0184

Migration 0184 adds the table where the server keeps a session report that a
report dropping records replaced, with its conversation, and the column
`repositories.replaced_report_retention_days`. Kept reports stay with no time
limit unless a manager of the repository sets a retention period in days in
its settings. The window is the one for 0176 with this release's rights step: after `--apply`,
run `schemas/db/runtime_rights/0184.sql` as the migration principal (or the
rights job, which runs every script). See
[Upgrading to 0184](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0184).

### Upgrading a 0185 database to 0187

Migration 0187 adds the tables of setting change requests. The window is the
one for 0176 with this release's rights step: after `--apply`, run
`schemas/db/runtime_rights/0187.sql` as the migration principal (or the rights
job, which runs every script). See
[Upgrading to 0187](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0187).

### Upgrading a 0188 database to 0189

Migration 0189 adds what decides how long a push without a session waits for
its collectors, and the table of collector names. The
window is the one for 0187 with this release's rights step: after `--apply`,
run `schemas/db/runtime_rights/0189.sql` as the migration principal (or the
rights job, which runs every script). It takes well under a second. See
[Upgrading to 0189](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0189).

### Upgrading a 0191 database to 0192

Migration 0192 adds the tables of custom contracts (an enterprise's
Enterprise plan paid by invoice), which the operator writes with
`cxt-admin billing-contract` and the API only reads. The window is the one for
0187, with `schemas/db/runtime_rights/0192.sql` as the rights script (or the
rights job, which runs every script): it gives the API's account `SELECT` on
two of the tables and nothing more. Until it has run, billing's pass logs
`permission denied for table billing_contracts`, every enterprise's billing
page fails, and so does a change to the settings of an enterprise on
Enterprise; nothing else changes. Run `cxt-admin billing-contract` from the
operator's machine with the migration principal's `CXT_POSTGRES_DSN`, as for
`billing-grant`. See
[Upgrading to 0192](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0192) and
[custom contracts](../docs/PRICING.md#custom-contracts).

### Upgrading a 0192 database to 0193

Migration 0193 adds the tables of enterprises' audit sinks (delivery of the
audit log to a SIEM). The window is the one for 0187, with
`schemas/db/runtime_rights/0193.sql` as the rights script (or the rights job,
which runs every script). The API of this release checks those rights at
start and does not start without them (its log names the script): recording
any enterprise audit event, SSO sign-ins included, reads the sinks. Run the
rights step before starting it. Delivery runs in the API, which already holds
`CXT_IDENTITY_ENCRYPTION_KEY`; nothing new is configured. See
[Upgrading to 0193](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0193) and
[audit log delivery](../docs/ENTERPRISE_IDENTITY.md#audit-log-delivery).

### Upgrading a 0187 database to 0188

Migration 0188 lets billing put Basic's 10 GiB on a repository again: Basic
is sold for one repository, by seat. The window is the one for 0187 without
the rights step; it takes milliseconds. Before it, create the four Basic
plans (`TIERS=BASIC scripts/paypal-billing-setup.sh`, with `PRODUCT_ID` of the
existing product) and set the four `PAYPAL_PLAN_BASIC_*` variables of
`cxthub-api` to them. Until they are set, or while they still name the
fixed-price Basic plans, billing stays on and only Basic's checkout is
refused. See
[Upgrading to 0188](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0188).

### Upgrading a 0189 database to 0190

Migration 0190 adds the table of upload tokens. The window is the one for
0187 with this release's rights step: after `--apply`, run
`schemas/db/runtime_rights/0190.sql` as the migration principal (or the
rights job, which runs every script). See
[Upgrading to 0190](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0190).

### Upgrading a 0195 database to 0196

Migration 0196 lets owners delete repositories, organizations and
enterprises. The window is the one for 0187 with this release's rights step:
after `--apply`, run `schemas/db/runtime_rights/0196.sql` as the migration
principal (or the rights job, which runs every script). The migration changes
no row and took about 50 ms on a database with 200,000 repositories. Until
the rights step has run, every deletion answers "internal server error" and
deletes nothing (the log says `permission denied for function
cxt_release_deleted_repository`); nothing else changes. Nothing new is
configured: a deletion cancels PayPal subscriptions with the credentials
`cxthub-api` already has, and refuses (503) while billing is off and a
subscription is live.

`cxthub-api` then purges the content of deleted repositories in the
background (`deleted-repository-maintenance`): once a minute, at most 45 s,
batches of 200 rows with `lock_timeout` 500 ms and a 250 ms pause. Watch its
log for `deleted repositories: repository ws_..., holds nothing any more`,
and for `deleted repository purge failed` (taken again a minute later).
Deleted content cannot be recovered except from a backup taken before its
purge (from 0208 on, before that it can be restored in the product); Render's point-in-time recovery restores the whole database. See
[Upgrading to 0196](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0196).

### Upgrading a 0216 database to 0217

Migration 0217 adds one empty table, five triggers and a column of
`anchored_sessions` for showing teammates what is not pushed yet. After `--apply`, run `schemas/db/runtime_rights/0217.sql` as
the migration principal (or the rights job, which runs every script), check the
rights, then start the services. **Neither the API nor MCP starts without
them**, so give the rights before either is started. See
[Upgrading to 0217](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0217).

### Upgrading a 0215 database to 0216

Migration 0216 adds two empty tables and indexes for free trials. It shares the
window of 0215: after `--apply`, run `schemas/db/runtime_rights/0216.sql` as the
migration principal (or the rights job, which runs every script), check the
rights, then start the services: the API does not start without them. Trials open
on 2027-01-07, or as `BILLING_TRIALS_FROM` says on `cxthub-api`. See
[Upgrading to 0216](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0216).

### Upgrading a 0214 database to 0215

Migration 0215 blanks the display names and settings of what was deleted for good,
also of what was before it. It has no rights script. See [Upgrading to
0215](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0215).

### Upgrading a 0213 database to 0214

Migration 0214 adds one function, with which `cxthub-api` erases the audit log
of an organization or enterprise one year after it was deleted for good. After
`--apply`, run `schemas/db/runtime_rights/0214.sql` as the migration principal
(or the rights job), then start the services; the API does not start without
it. What it erased can only come back from a backup. See
[Upgrading to 0214](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0214).

### Upgrading a 0212 database to 0213

Migration 0213 adds one empty table for reading GitHub teams. It shares the
window of 0212: after `--apply`, run `schemas/db/runtime_rights/0212.sql` and
`schemas/db/runtime_rights/0213.sql` as the migration principal (or the rights
job, which runs every script), then start the services; the API does not start
without them. `cxthub-api` then reads the mapped GitHub teams every five
minutes; watch its log for `GitHub teams:`. See
[Upgrading to 0213](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0213).

### Upgrading a 0211 database to 0212

Migration 0212 prepares the tables of groups for GitHub teams; it changes
nobody's access. After `--apply`, run `schemas/db/runtime_rights/0212.sql` as
the migration principal (or the rights job, which runs every script), then
start the services; the API does not start without it. See
[Upgrading to 0212](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0212).

### Upgrading a database to 0211

Migration 0211 adds one empty table for the plans that a deletion pauses.
After `--apply`, run `schemas/db/runtime_rights/0211.sql` as the migration
principal (or the rights job, which runs every script), then start the
services; the API does not start without it. Watch the log of `cxthub-api` for
`billing: operator alert:`. See
[Upgrading to 0211](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0211).

### Upgrading a 0209 database to 0210

Migration 0210 adds the tables of the session search's word index; it changes
no row. The window is the one for 0202 with this release's rights step: after
`--apply`, run `schemas/db/runtime_rights/0210.sql` as the migration principal
(or the rights job, which runs every script), then start the services. Without
the rights step nothing fails: the search works as before, and the log says
once which script is missing. Nothing new is configured. The `search-packs`
worker runs where the other maintenance workers run (`cxthub-api` without
external workers, else `cxt-worker`) and fills the tables in the first minutes
after the start; watch for `search packs: repository ...`. Plan for about 45 MB
of database disk for each 100,000 messages. See
[Upgrading to 0210](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0210).

### Upgrading a 0208 database to 0209

Migration 0209 adds two empty tables for what became of e-mails and for
notices. After `--apply`, run `schemas/db/runtime_rights/0209.sql` as the
migration principal (or the rights job, which runs every script), then start
the services; the API does not start without it. Set up [Resend's
webhook](../docs/INSTALLATION.md#what-became-of-an-e-mail) afterwards, any day:
its address is `https://api.cxthub.io/api/v1/email/resend/webhook`, the API's
own domain, and `RESEND_WEBHOOK_SECRET` belongs to `cxthub-api` only. See
[Upgrading to 0209](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0209).

### Upgrading a 0207 database to 0208

Migration 0208 keeps what a deletion takes away, so that it can be restored.
After `--apply`, run `schemas/db/runtime_rights/0208.sql` as the migration
principal (or the rights job, which runs every script), then start the
services; the API does not start without it. Watch the log of `cxthub-api` for
`deletions:`. Delete the backup taken by hand for the window within 30 days.
See [Upgrading to 0208](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0208).

### Upgrading a 0206 database to 0207

Migration 0207 adds what an identity provider's groups give access to; it
changes no row. It shares the window of 0206: after `--apply`, run `schemas/db/runtime_rights/0206.sql` and
`schemas/db/runtime_rights/0207.sql` as the migration principal (or the rights
job, which runs every script), then start the services. The API does not start
without them. `cxthub-api` then works off large group changes in the background
(every 10 s, at most 5 s each time); watch its log for `identity groups:`. See
[Upgrading to 0207](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0207) and
[What a group gives access to](../docs/ENTERPRISE_IDENTITY.md#what-a-group-gives-access-to).

### Upgrading a 0205 database to 0206

Migration 0206 adds the tables of SCIM Groups (an identity provider's groups
and who is in them); it changes no row. The window is the one for 0200 with
this release's rights step: after `--apply`, run
`schemas/db/runtime_rights/0206.sql` as the migration principal (or the rights
job, which runs every script), then start the services. The API checks those
rights at start and does not start without them (its log names the script).
Nothing new is configured. See
[Upgrading to 0206](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0206) and
[SCIM Groups](../docs/ENTERPRISE_IDENTITY.md#scim-groups).

### Upgrading a 0203 database to 0204

Migration 0204 takes public repositories out of their space's shared storage
sum: the space accounts stop counting them, a repository made public or
private counts its space again in the same transaction, and the migration
counts every measured space with a public repository again once. It deletes
nothing and needs no rights step: the window is backup, `--apply`, then start
the services. It can share a window with 0202 and 0203. See
[Upgrading to 0204](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0204).

### Upgrading a 0202 database to 0203

Migration 0203 lets a session report link a commit by the files the session
wrote (`holds-written-files`): it replaces the check on
`anchored_session_commits.rule` and changes no row. It needs no rights step:
the window is backup, `--apply`, then start the services. Validating the new
check reads `anchored_session_commits` once while reads and writes go on.
Deploy the server before the cxt release that sends the rule; until then an
older server refuses such a report and cxt sends it without these links. See
[Upgrading to 0203](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0203).

### Upgrading a 0201 database to 0202

Migration 0202 lets the orphan chunk cleanup check, under the repository
lock, only the documents written since it listed them; it adds a column and
an index to `repo_blobs` and the empty table `blob_rewrites`, and changes no
row. The window is the one for 0201 with this release's rights step: after
`--apply`, run `schemas/db/runtime_rights/0202.sql` as the migration principal
(or the rights job, which runs every script), then start the services. The
index reads all of `repo_blobs` once while its writes wait, so keep the
services stopped until `--apply` has finished. Until the rights step has run,
the cleanup logs `chunk cleanup failed: ... permission denied for table
blob_rewrites` and does nothing else; uploads and reads are not affected.
`CXT_CHUNK_CLEANUP` keeps its value (`report` deletes nothing). See
[Upgrading to 0202](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0202).

### Upgrading a 0200 database to 0201

Migration 0201 adds the tables of enterprise retention periods and legal
holds; it changes no row. The window is the one for 0200 with this release's
rights step: after `--apply`, run `schemas/db/runtime_rights/0201.sql` as the
migration principal (or the rights job, which runs every script). Until it has
run, removing a session and the retention of replaced reports answer
"internal server error" (the log says `permission denied for table
repository_legal_holds`). No environment variable is needed: the
`enterprise-retention` worker runs where the other maintenance workers run
(`cxthub-api` without external workers, else `cxt-worker`), and nothing is deleted until an Enterprise owner saves a period, and then not
for seven days. See
[Upgrading to 0201](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0201).
### Upgrading a 0199 database to 0200

Migration 0200 adds the tables of SCIM provisioning (identity provider tokens
and provisioned identities). The window is the one for 0187, with
`schemas/db/runtime_rights/0200.sql` as the rights script (or the rights job,
which runs every script). The API of this release checks those rights at
start and does not start without them (its log names the script): completing
an OIDC or SAML verification reads the provisioned identities. Run the rights
step before starting it. Nothing new is configured. See
[Upgrading to 0200](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0200) and
[SCIM provisioning](../docs/ENTERPRISE_IDENTITY.md#scim-provisioning).

### Upgrading a 0198 database to 0199

Migration 0199 adds enterprises' IP allowlists. The window is the one for 0187
with this release's rights step: after `--apply`, run
`schemas/db/runtime_rights/0199.sql` as the migration principal (or the rights
job, which runs every script). Both `cxthub-api` and `cxthub-mcp` check their
account's rights at start and do not start without them (the log names the
script): both read the lists on every repository request.

An IP allowlist cannot be used until the servers know each client's own address.
Until then they answer that it cannot be determined, and a list that is on
refuses everyone. Follow [Setting the client address for IP
allowlists](#setting-the-client-address-for-ip-allowlists) before any enterprise
turns a list on. See
[Upgrading to 0199](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0199) and
[IP allowlist](../docs/ENTERPRISE_IDENTITY.md#ip-allowlist).

### Upgrading a 0197 database to 0198

Migration 0198 adds the Enterprise access policy (Require SSO, Require MFA).
The window is the one for 0187 with this release's rights step: after
`--apply`, run `schemas/db/runtime_rights/0198.sql` as the migration
principal (or the rights job, which runs every script). The migration changes
no row: it adds two empty tables. Until the rights step has run, every
request to a repository of an organization answers "internal server error",
as repository authorization reads the new policy table (the log says
`permission denied for table enterprise_access_policies`); run it right after
`--apply`. No environment variable changes: `cxthub-mcp` refuses under the
policy as `cxthub-api` does, and only the API audits refusals. See
[Upgrading to 0198](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0198).

### Upgrading a 0196 database to 0197

Migration 0197 lets cold conversation chunk bodies be kept in the S3 bucket of
`CXT_DOCUMENT_STORAGE=s3`. The window is the one for 0187 with this release's
rights step: after `--apply`, run `schemas/db/runtime_rights/0197.sql` as the
migration principal (or the rights job, which runs every script). The
migration changes no row: it adds two empty tables and replaces the storage
views and the two functions that count a blob, so that a moved body keeps
counting its bytes. Until the rights step has run, every upload and every
read of a conversation answers "internal server error", as the counting
functions and the chunk reads look at the new table (the log says
`permission denied for table blob_remote_bodies`); run it right after
`--apply`.

Nothing moves on its own. With `CXT_DOCUMENT_STORAGE` unset or `postgres`, the
services behave as before and send nothing to S3. With `s3` on `cxthub-api`,
`cxthub-mcp` and the worker (the same `CXT_DOCUMENT_S3_*` settings on each),
moved bodies are read from the bucket and the worker deletes the objects of
deleted ones. Bodies move only when the operator runs `cxt-admin
document-move` (first with `--dry-run`, which counts the bodies and bytes
that would move and writes nothing) or sets `CXT_DOCUMENT_MOVER=on` on the
worker, which then walks the bodies once a day, at most 500 a pass, 30 s
apart, and moves every chunk body that no session updated within 30 days
names (`CXT_DOCUMENT_MOVER_COLD_DAYS`, 0 to 3650, sets the days; 0 keeps
none). Setting it back to `off` stops moving; moved bodies stay in the bucket and keep being
read from it, so `s3` must stay on every service from the first move on.
`cxt-admin document-orphans` compares the rows with the bucket, read only,
and needs `s3:ListBucket` on the prefix. See
[Upgrading to 0197](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0197).

### Deploying the release that stops opening by branch push

This release no longer opens the part of a session after its last commit when
a branch it passed through is pushed, and hides what that opened before (see
[Ranges a branch push opened](../docs/DATABASE_MIGRATIONS.md#ranges-a-branch-push-opened)).
It needs no migration, and the services keep serving. On this deployment
`cxtd` itself reads the Git hosting provider, so there is no `cxt-worker` to
deploy with it.

1. Deploy this release by hand to `cxthub-api` and to `cxthub-mcp`, each to
   its mirror's commit exported from the same source commit, and check the
   commit each is live on. One left on the previous release keeps serving
   what is now hidden, and `cxthub-api` left on it keeps opening parts by
   branch push.
2. Create a Blueprint from [`render-publications.yaml`](render-publications.yaml)
   of this release's commit and run its one cron job as it is. It runs
   `cxt-admin publications --by branch-push` as the account `cxthub-api`
   uses, from inside the database's private network, and changes nothing.
   Its log holds a summary of the audit as text, at most about 500 lines
   whatever the data: per repository the sessions that hide records or
   events, the spawned sessions grouped by parent, the pushes per branch, and
   the totals. Keep it. The log's last line is `publications: finished: N
   repositories listed; nothing was changed`; a log without it was cut by
   Render's log rate limit, so run the job again. Leave
   `PUBLICATIONS_JSON=false` and `PUBLICATIONS_DETAIL=false`: the summary as
   JSON takes about ten times the lines, and the whole audit of a repository
   with many sub-sessions runs to thousands of lines, of which Render drops
   what comes after the first few thousand.
3. Set `PUBLICATIONS_REOPEN=true` and `PUBLICATIONS_REFRESH_USAGE=true` on the
   job, run it again, and set both back to `false`: the job keeps a yearly
   schedule until it is deleted. Its summary then says how many sessions each
   repository had reopened, and its last line is `publications: finished: N
   repositories listed; reopened M sessions; usage open flags computed
   again`. The run writes as the API's own workers do, to repositories whose
   documents were published as manifest roots too. It writes the
   repositories one at a time, in identifier order: a run that stops with an
   error has reopened and refreshed those listed before the one it names, and
   may have reopened that one. The job of the release before stopped that
   way, with `document identity upgrade required`, at the first repository
   whose documents were published as manifest roots. Running it again is
   safe, as the rule only adds, but its count leaves out the sessions the run
   that stopped reopened.
4. Remove the job's `CXT_POSTGRES_DSN`, then delete the job and its Blueprint.

## Provision

### Initial budget deployment

Use `deploy/render-repositories.yaml` for the approved initial deployment from
the private backend and MCP repositories. Do not import the root `render.yaml`
for this budget: it remains the larger, paid-service reference profile.

| Resource | Initial plan |
|---|---|
| API | Free, 512 MB |
| Independent MCP | Free, 512 MB |
| PostgreSQL 16 | `0.1c-256mb`, 20 GB storage |
| Storage autoscaling | Disabled; increases require separate approval |

As of 2026-10-12, budget approximately $12/month for database compute and storage,
excluding tax, overage and Vercel charges. Keep the Render workspace on Hobby;
adding a payment method does not require a workspace upgrade. Review the current
price in the creation screen before applying.

This is a limited validation deployment, not an always-on production capacity
claim. Free API/MCP instances sleep after 15 minutes without inbound traffic,
share 750 free instance hours per workspace each month, and can take about a
minute to wake. API retry and maintenance workers stop while the API sleeps.
Do not use artificial keepalive traffic to work around these limits. The prior
large-document rehearsal exceeded 512 MB; validate actual uploads, cold reads,
OAuth and database restore under the smaller limits before accepting customers.
Do not silently upgrade a service when a test fails.

The API and MCP Docker images default to `GOMEMLIMIT=400MiB`. This is a Go
runtime soft target, leaving part of a 512 MiB container for memory outside the
Go heap; it is not a hard per-request limit or an OOM guarantee. Keep this default
for the initial tier. A Render environment override takes precedence and must be
revalidated with that service's actual workload. Do not set it to `off` merely
because the platform already has a container limit: the local 310 MiB mixed-load
negative control still OOM-killed without the soft target, even after streaming
publication was implemented.

Keep the source database and its verified backup intact. Restore a fresh,
consistent dump to the new cloud database before starting application writers.
Verify migrations, record counts and document references before
cutover. The earlier rehearsal dump is not a final cutover snapshot if local
writes continued. Allow external database access only from the migration
operator's IP for the transfer, then restore `ipAllowList: []`; never expose it
to all IPs. Database storage cannot be shrunk after allocation.

References: [Render free limits](https://render.com/docs/free),
[current pricing](https://render.com/pricing), and
[PostgreSQL storage](https://render.com/docs/postgresql-creating-connecting).

### Shared configuration and paid reference profile

1. Import the root `render.yaml` as a Render Blueprint. It declares two paid
   web services (`pro`: API 4 GB; `standard`: MCP 2 GB) and a PostgreSQL 16
   `0.1c-256mb` instance in Oregon.
   Review current plans before provisioning; these are starting sizes, not a
   production load guarantee. Use the same region for services and database.
2. Enter `CXT_FIREBASE_PROJECT` and `CXT_PUBLIC_URL` on the API service. The latter
   is the HTTPS **Vercel frontend/custom domain**, without a path, not a Render
   service origin. MCP references these values from API; both must stay equal.
   After changing the public URL, sync the Blueprint so both MCP and the API's
   trusted Origin reference update. References refresh on Blueprint sync, not
   immediately when a source environment value changes. Do not replace the
   exact Origin with a wildcard or disable CSRF validation.
   On MCP only, set `CXT_MCP_PUBLIC_URL=https://mcp.cxthub.io` (origin only, no
   `/mcp` suffix). This sets the canonical protected resource and its discovery
   URL, not the issuer, consent page or browser CSRF origin. The issuer remains
   `CXT_PUBLIC_URL=https://cxthub.io` on both services. If omitted, MCP retains
   the single-origin configuration for existing deployments. Configure clients
   with the canonical resource URL; changing it requires reconnecting clients.
   Before directing clients to this resource, add `mcp.cxthub.io` to the MCP
   service's Custom Domains, add its DNS CNAME to the service's actual
   `onrender.com` hostname, and wait for domain verification and a valid TLS
   certificate. Do the same for `api.cxthub.io` on the API service. Do not
   bypass certificate validation or point both domains at one service. Verify
   public DNS, HTTPS readiness and discovery before allowing client cutover.
   CLI data uses `https://api.cxthub.io/api/v1` directly. Device login returns
   the approval URL on `CXT_PUBLIC_URL`, while polling and token storage stay
   bound to the API hostname. For an existing localhost repository, use the
   [verified transport migration](../cli/TRANSPORT_MIGRATION.md), not remote URL
   replacement or database identity rewrites.
3. The Blueprint injects the same internal PostgreSQL connection string into
   both services. External DB access is disabled (`ipAllowList: []`). Docker
   images enforce PostgreSQL and bundle the exact release migration directory.
   Startup performs read-only schema verification under the existing PostgreSQL
   advisory lock; it never applies migrations. Complete the explicit operator
   application and verification above before starting services with runtime DML
   credentials, not the operator credential.
4. Add GitHub App secrets and optional Resend settings **only to API**, following
   [GitHub connections](../docs/GITHUB_CONNECTIONS.md) and `.env.example`. Empty
   integration settings leave those optional features disabled. Server workers
   do not read a developer's `gh` credentials.
5. Import `frontend/web` in Vercel as Vite, or build it for [Cloudflare
   Workers](CLOUDFLARE.md), which takes the same variables. Set:

   | Variable | Value |
   |---|---|
   | `CXT_API_ORIGIN` | API service HTTPS origin, e.g. `https://your-api.onrender.com` |
   | `CXT_MCP_ORIGIN` | Different MCP service HTTPS origin, e.g. `https://your-mcp.onrender.com` |
   | `CXT_WEB_PROXY_SECRET` | Optional, a secret, for Production only. Proves to the servers that a request came through the web; see [client address](#setting-the-client-address-for-ip-allowlists). Do not prefix it with `VITE_` |
   | `VITE_FIREBASE_API_KEY` | Firebase web application API key |
   | `VITE_FIREBASE_AUTH_DOMAIN` | Firebase authorized auth domain |
   | `VITE_FIREBASE_PROJECT_ID` | Same Firebase project as both servers |
   | `VITE_BILLING_TERMS_URL` | Where the terms of service are published; with billing on, checkout is offered only when this and the next are set. cxthub.io publishes its own at `https://cxthub.io/legal/terms`; when this names this build's `/legal/terms`, the marketing footer also shows the operator's business details |
   | `VITE_BILLING_REFUND_URL` | Where the refund and automatic renewal policy is published; cxthub.io's is `https://cxthub.io/legal/refund` |
   | `VITE_BILLING_CONTACT_URL` | Where to ask for a custom contract (an `https:` or `mailto:` address); until it is set, a build that publishes its own `/legal/terms` links the enquiry to the operator's contact address (the one its footer shows), and any other build names the enquiry without a link |
   | `VITE_SENTRY_DSN` | Optional. Where the page reports errors and timings; unset, the Sentry code is not in the build. Its origin is added to the CSP's `connect-src`. See [telemetry](../docs/TELEMETRY.md) |
   | `VITE_SENTRY_ENVIRONMENT` | Optional. `production` on the hosted site |
   | `SENTRY_AUTH_TOKEN` | Optional, a secret. Lets the build upload source maps to the `cxthub-frontend` project; they are deleted from the build, never served. Do not prefix it with `VITE_` |
   | `VITE_POSTHOG_KEY` | Optional. The PostHog project key for page-view analytics; used only with the next |
   | `VITE_POSTHOG_HOST` | Optional. The PostHog host as an HTTPS origin, such as `https://us.i.posthog.com`; analytics is on only when this and the key are set. Its origin is added to the CSP's `connect-src` |

   Do not set `VITE_API_BASE` for this same-origin deployment. Vercel rejects
   missing or identical API/MCP origins. Add the public domain to Firebase's
   authorized domains and configure GitHub provider callbacks separately.
   Then let the links of Firebase's own e-mails (a forgotten password, a new
   address) open this site: under Authentication > Templates, edit one template,
   choose "Customize action URL" and enter `https://<your domain>/login/email`.
   It holds for every template. Set it only once this version of the web is
   live. Without it the links open Firebase's own page, which works too.
   The production CSP must also allow Firebase popup authentication's Google
   API bootstrap (`https://apis.google.com/js/api.js`) and iframe module path
   (`https://apis.google.com/_/scs/abc-static/`). The Vercel configuration permits
   only those external script paths; do not add wildcard script hosts,
   `unsafe-inline` or `unsafe-eval`. Keep Firebase/Google iframe permissions and
   the other security directives intact. Run `npm run check:vercel` and the
   Firebase CSP browser regression, then verify Google sign-in on the deployed
   origin: local Vite does not exercise production response headers, and mocked
   scripts do not verify provider configuration or real login.
   Error and performance reporting is optional and off unless these are set; on
   Render the same applies to `SENTRY_DSN` and `SENTRY_ENVIRONMENT` (`production`),
   set in the dashboard of the API, MCP and worker services, not in the
   Blueprint. What is sent, and what is not, is in
   [telemetry](../docs/TELEMETRY.md).
6. Wait for `/healthz` on both Render services to return 200. Each checks its
   own database pool, with 503 on database failure. Redeploy Vercel so rewrites
   contain the real Render origins. Connect clients to
   `https://mcp.cxthub.io/mcp` when `CXT_MCP_PUBLIC_URL` is set, or
   `https://<public>/mcp` for the single-origin configuration. Verify that
   `/.well-known/oauth-protected-resource/mcp` returns that exact resource URL;
   the OAuth issuer and consent page must still use the frontend origin.

The single public issuer preserves existing MCP registrations when moving an
existing deployment **with its existing database**. Access and refresh tokens
must also have a stored grant bound to the exact canonical MCP resource. Older
grants without resource evidence, or grants issued for a different resource,
require fresh browser approval; they are not silently rebound during migration.
Changing the
public domain/resource requires reconnecting clients. Do not point MCP at an
empty database or a different Firebase project.

## Migrating from combined cxtd

Deploy the new MCP service against the existing PostgreSQL database first.
Verify discovery and readiness directly, then deploy the Vercel routing split.
Only then replace the API image with the version that removes MCP/OAuth routes.
This order avoids an OAuth outage. Upgrade both images from the same revision;
roll out backward-compatible schema changes before removing old application
versions. To roll back, restore the old combined API and then revert the proxy.
That rollback has a floor: once a CLI that sends `spawn.call_id` has uploaded,
do not roll back below the release that accepts it (see
[Rolling back below the release that accepts `spawn.call_id`](#rolling-back-below-the-release-that-accepts-spawncall_id)).

A local development FS store is not a shared production database. This change
neither migrates nor deletes existing FS data, and no tool moves that dataset to
PostgreSQL: sessions are uploaded again by the CLI with `cxt segments push`.
Never run two processes against the same FS store. A standalone MCP server
refuses startup without PostgreSQL even locally.

## Rolling back below the release that accepts `spawn.call_id`

The release whose API accepts `spawn.call_id` in a session report is a floor
for rollbacks. Once a CLI that sends `spawn.call_id` has uploaded a report to a
deployment, do not roll the API or the MCP service back below that release,
and do not downgrade a self-hosted server below it. Release such a CLI only
after the API that accepts the field has held.

An older build does not know the field. It drops `call_id` as it reads the
stored report, hashes the body it is left with, finds that the hash is not the
`body_hash` stored with the report, and refuses the report as an integrity
failure (`anchored session body hash mismatch`). Those builds fail the whole
session list of every repository that holds such a report, not only that
session: the Sessions tab, search, the agent hooks' anchored-memory and the
MCP session tools all answer with an error.

From this release on, a list of a repository's sessions leaves out a report
the server cannot accept and logs the repository, the report's provider and
session id and the check it failed, never its content (`anchored sessions of
repository …: the claude session "…" is left out of the list: …`); reading
that one session still fails. A field that a later release adds to the report
body therefore costs a server rolled back below that release only the reports
that carry the field, not a repository's whole list. Those reports stay stored
and are listed again once a build that knows the field is deployed. Builds
released before this one are not protected this way, so the floor above still
holds.

## Local verification

Use a disposable PostgreSQL database and build both binaries with `postgres`:

```bash
go build -C backend -tags postgres -o ../bin/cxtd ./cmd/cxtd
go build -C backend -tags postgres -o ../bin/cxt-mcp ./cmd/cxt-mcp
export CXT_POSTGRES_DSN='<disposable local database DSN>'
export CXT_AUTH=dev CXT_PUBLIC_URL=http://localhost:5173
export CXT_MIGRATIONS_DIR="$PWD/schemas/db/migrations"
bin/cxtd serve --addr 127.0.0.1:8907
# In a second terminal with the same variables:
bin/cxt-mcp serve --addr 127.0.0.1:8908
```

Vite defaults to API :8907 and MCP :8908. For browser tests, the harness builds
the web app and both real executables and starts them on isolated ports. Use an
empty test database; fixtures are written and retained:

```bash
cd frontend/web
CXT_E2E_FULLSTACK=1 CXT_E2E_DSN='<test DSN>' npm run test:e2e
```

The browser test covers API login,
MCP OAuth consent, PKCE, read-only calls and account-screen disconnection.

## Operations

The API budget leaves room for publication/indexing and
other requests; the MCP budget covers cold index reads after data transfer.
These are initial validation budgets, not concurrency/load guarantees. Measure
representative concurrent traffic in staging before launch. Separating
services does not remove per-request allocation costs.

Render's current equivalent plan IDs are `2c-4g` and `1c-2g`; legacy names remain
supported. As of 2026-09-28, these service plans list at $85 and $25/month, plus
the separate PostgreSQL plan (currently $6/month), storage, traffic and any Vercel
charges. Review pricing before importing the paid Blueprint. Editing this file
does not provision resources. See [compute specifications](https://render.com/docs/compute-plans),
[plan naming compatibility](https://render.com/docs/compute-plans-update), and
[current pricing](https://render.com/pricing).

Continuous API worker progress needs an always-running service; the root
Blueprint uses paid services for that purpose. The initial budget profile does
not provide continuous progress while its free API sleeps. After a separately
approved production upgrade, keep at least one API instance alive for
retry/maintenance progress. An awake MCP remains readable during an API restart, but new
web logins and background processing wait for API availability. A database
outage affects both services and fails readiness/authorization closed.

The API runs the orphan conversation chunk cleanup. Neither Blueprint sets
`CXT_CHUNK_CLEANUP`, so it starts in `report` mode and deletes nothing. After a
deploy, read its `chunk cleanup report:` lines in the API logs for at least two
hours; then set `CXT_CHUNK_CLEANUP=delete` on the API service and let it
restart with the new value. No new build or code deploy is needed, and setting
`off` (or `report`) the same way stops deletion again. See
[orphan chunk cleanup](../docs/CONVERSATION_MEMORY_STORAGE.md#orphan-chunk-cleanup-on-postgresql).

Budget database connections across **both** pools and all replicas. pgx accepts
`pool_max_conns` and `connect_timeout` in each DSN; configure per-service limits
when scaling. Use direct Postgres connections for startup advisory locks and
transactions; do not put migration sessions behind transaction-mode pooling.

Validate large uploads, MCP paging and
cold-start latency through the deployed Vercel proxy. Gateway limits are not
removed by separating servers; a local test is not a cloud load measurement.
Preserve the public domain when reconnecting a custom domain or rolling back.

References: [Render Blueprint specification](https://render.com/docs/blueprint-spec),
[Render health checks](https://render.com/docs/health-checks),
[Vercel external rewrites](https://vercel.com/docs/routing/rewrites).

### Setting the client address for IP allowlists

This section speaks of Vercel. On [Cloudflare Workers](CLOUDFLARE.md) the Worker
does the same: it sends the secret and the visitor's address, and `X-CXT-Web-Proxy`
as well as `X-Forwarded-For` of a visitor's own never arrive. The rules, the
measurement and the order below hold for it, with two differences. There is no
preview deployment: the Worker's `workers.dev` address takes its place in step 1,
and in step 3 as one more web address. And **the Worker must always keep its
secret**: without one it forwards nothing, and every request to the servers
answers 503. So never take it away from the Worker, neither to undo step 1 nor to
turn this off. Servers without a secret of their own ignore the header.

Enterprise IP allowlists compare the address of the client, which the servers
read from `X-Forwarded-For` by counting proxies from the right. The web reaches
them through Vercel and Render, while `cxt`, MCP clients and webhooks reach them
through Render alone, also at their `*.onrender.com` names. So there are two
counts, and Vercel proves with a secret which requests are the web's. The rule is
in [Which address counts](../docs/ENTERPRISE_IDENTITY.md#which-address-counts).

What the providers say, as of December 2026: Vercel overwrites an
`X-Forwarded-For` that a client sends and forwards the header to the origin of
an external rewrite, and it documents [a secret request header on a
rewrite](https://vercel.com/docs/routing/rewrites) for this purpose. Render's
articles and forum say that its proxies append to the header and keep what the
client sent, so the leftmost entry proves nothing. Neither says how many entries
a request arrives with. That number, and whether it is the same on both services,
is measured below.

Do the steps in this order. No list may be on before step 6; until then the
servers read too little and refuse, never too much.

1. **Vercel.** With `CXT_WEB_PROXY_SECRET` set, the build writes Vercel's `routes`
   in place of `rewrites`, `redirects` and `headers`, with the same rules and the
   secret's header. Try that on a preview deployment first: make a secret with
   `openssl rand -hex 32 | tr -d '\n'` (the build refuses a line break at its
   end), set it for the Preview environment only, deploy a preview and compare it
   with production. A preview asks for a Vercel sign-in, so read its answers with
   `fetch` in the console of a signed-in browser where `curl` gets a redirect:
   - `/` and a deep link such as a repository page load, also after a reload;
   - `curl -sI` of `/` shows the same `Content-Security-Policy`,
     `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy` and
     `Permissions-Policy`;
   - `curl -sI` of a file the page loads from `/assets/` shows
     `Cache-Control: public, max-age=31536000, immutable`, and a made-up name
     there answers 404, not the page;
   - `/install` and `/install.ps1` answer 307 to the files in `distrib/`;
   - `/api/v1/health` and `/.well-known/oauth-protected-resource/mcp` answer JSON;
   - letter case does not matter: `/API/v1/health`, `/MCP` and `/Install` answer
     like their lower-case names, and `/Assets/` with a made-up name answers 404.

   The preview's `connect-src` lacks the origins whose variables are set for
   Production only, and Vercel adds `X-Robots-Tag` to it: neither comes from this
   form.

   Then remove the preview's value, set a new one for the Production environment
   only, redeploy, and check the same and sign-in there. If anything differs,
   unset the variable and redeploy: that is the earlier configuration. The
   servers take the header off and ignore it until step 2.
2. **Render.** On `cxthub-api` and `cxthub-mcp` set `CXT_WEB_PROXY_SECRET` to the
   same value, and `CXT_PROXY_PROBE_TOKEN` to a second value made the same way.
   Leave both counts unset, and deploy. The token answers the measurement below
   and nothing else; while it is set, each server says so in its log at start.
3. **Measure.** From one computer, with the probe token in a file that only you
   can read, send each service a request on each path, with a made-up entry:

   ```bash
   umask 077; probe=$(mktemp)
   read -rs token   # paste the probe token, then press Enter
   printf 'X-CXT-Proxy-Probe: %s\nX-Forwarded-For: 192.0.2.1\n' "$token" > "$probe"
   for url in https://api.cxthub.io/api/v1/health https://cxthub.io/api/v1/health \
              https://mcp.cxthub.io/mcp https://cxthub.io/mcp; do
     echo "$url"; curl -4 -sS -H "@$probe" "$url"
   done
   ```

   Add the two `*.onrender.com` names to the list as well. Each answer describes
   that request alone: `path` (`direct`, `web` or `unproven`), whether the
   connecting address is a trusted proxy (`trusted_peer`), and the
   `forwarded_for` entries, each with the count (`hops`) under which it would be
   read. The server uses none of it.
   - The direct names must say `direct` and the web's must say `web`.
     `unproven` means that the secrets differ or that Vercel does not send its
     own.
   - `trusted_peer` must be `true`; otherwise set `CXT_TRUSTED_PROXY_CIDRS` to the
     networks Render's proxy connects from.
   - On a direct path your own address is the entry just right of the made-up
     `192.0.2.1`. Its `hops` is the direct count. If `192.0.2.1` is missing,
     take the entry that is your public address.
   - On the web path find that same address; its `hops` is the web count.
   - Entries whose address no client of the public service has are marked
     `private`. Counted from `hops` 1 up to the first one that is not, they are
     the service's private proxies: the same number on both paths, often 0.
   - Repeat a few times. If a count varies between requests, between the two
     direct names of a service or between the services in a way that one value
     per service cannot express, stop: leave the counts unset and no list on.
4. **Set the counts** on each service: `CXT_TRUSTED_PROXY_HOPS` (direct),
   `CXT_WEB_PROXY_HOPS` (web, always the greater) and `CXT_PRIVATE_PROXY_HOPS`
   (the private proxies, also when it is 0), and deploy. A service with an
   invalid setting does not start. With the last one, lists refuse when Render
   adds or removes an inner proxy, instead of reading a wrong entry. Compare the
   line `client addresses: ...` in each start log with what you set: a misspelled
   name is ignored, and there its setting reads `unset`, or 0 for the direct
   count. A missing `CXT_PRIVATE_PROXY_HOPS` does not show in step 5.
5. **Verify** by sending the requests of step 3 again, a minute after the deploy
   is live: until then the old instance may still answer. On every path
   `client_address` must be your own address, and never `192.0.2.1`, which
   would mean that a count is too high. Send them once more from another
   network, such as a phone's, and see its address instead.
6. **Finish.** Remove `CXT_PROXY_PROBE_TOKEN` from both services, deploy, and
   delete the file (`rm "$probe"`). The start log no longer says that the probe is
   on. Enterprises may now turn a list on; **Settings
   → IP allowlist** shows each owner the address the server sees.

Before a proxy is added or removed, for example a CDN in front of either name,
unset both counts, so that lists refuse instead of reading a wrong entry. Then
measure again (steps 2 to 6). Do the same when lists suddenly refuse everyone,
with an address that is `unknown` in the audit log: Render has changed its
proxies.

**Rotating the secret** leaves no gap in this order: set both services to
`<old>,<new>` and deploy; set the web (Vercel or the Worker) to `<new>` and
redeploy; then set both services to `<new>` and deploy. An older deployment of the
web that still sends the old secret, one you roll back to included, is refused by
lists from then on. After a leak do the same at once: whoever knows the secret and
calls a server directly can choose the address it reads until the old value is gone.

**Turning it off:** first have every list turned off, then remove the counts and
the secret from the services, and last the secret from Vercel. On Cloudflare the
secret stays in the Worker.

### Measuring MCP use

Render keeps no request log and no request counts for `cxthub-mcp`, so
`cxt-mcp` writes one `mcp_call` line to its application log for each tool
call: the tool, whether it answered, how long it took, how old the record it
read was, and, when `CXT_MCP_USAGE_LOG_KEY` is set, a caller pseudonym that
changes every UTC day. It never names an account, a repository, an argument or
an answer. The fields are described in
[the MCP guide](../docs/MCP.md#usage-log).

The lines are there with no setting. To count distinct callers per day, set
`CXT_MCP_USAGE_LOG_KEY` in the MCP service's dashboard (not in the Blueprint)
to a random secret of at least 32 characters, such as the output of
`openssl rand -hex 32`, and let the service restart; a shorter value stops
startup. Keep the same key for as long as a measurement runs.

Render keeps application logs for about 7 days. To measure over a longer
period, collect the lines before they expire: search the MCP service's logs
for `mcp_call` and save the results at least weekly, or send the service's
logs to storage you control with a Render log stream. Either way, the
collected lines are as private as the service's logs.

### Conversation documents in S3

The server can keep the stored bodies of cold conversation chunks in an S3
bucket. `CXT_DOCUMENT_STORAGE` unset or `postgres` keeps every body in
PostgreSQL and sends nothing to S3. `s3` checks the `CXT_DOCUMENT_S3_*`
settings at startup, logs `document storage: s3 (...)`, reads moved bodies
from the bucket, and lets the worker delete the objects of deleted ones. Bodies
move only with `cxt-admin document-move` or `CXT_DOCUMENT_MOVER=on` on the
worker: every chunk body that the report of no session updated within 30
days (`CXT_DOCUMENT_MOVER_COLD_DAYS`) names, and only bodies every grant names as a chunk. Manifests, memory,
session reports, summaries and the search, read and range indexes stay in
PostgreSQL, and a moved body keeps counting toward storage.
`cxt-admin document-storage-check` checks a bucket and its credentials from
the operator's machine, and `cxt-admin document-orphans` compares the bucket
with the database, read only.

### Measuring what conversation content takes

When a session's conversation is uploaded again, the server keeps the new
document and drops the one it replaces, but on PostgreSQL the 512 KiB chunks
of the replaced document stay: nothing deletes them yet. To see how much space
that is, [`render-content-measure.yaml`](render-content-measure.yaml) runs
[`content_measure.sql`](../schemas/db/maintenance/content_measure.sql) from
inside the database's private network, as the account `cxthub-api` uses, with
the IP allow list closed. It is read only: each statement runs in a read-only
transaction and prints sizes and counts, never conversation text. Create a
Blueprint from the file, run its one cron job, read its output in the job's
logs, remove the job's `CXT_POSTGRES_DSN`, then delete the job. The services
keep running while it measures; on the `0.1c-256mb` database the reads slow
other requests for the minutes it takes.

[`unnamed_documents.sql`](../schemas/db/maintenance/unnamed_documents.sql)
counts the conversation documents no session report names, by their likely
cause: uploaded before 2026-11-28 (capture era); after, with no stored report
of the session, with a later report of it that was taken, or with a report not
changed since; and how many each session left. Run it the same way, on a
read-only connection (`psql "$CXT_POSTGRES_DSN" -X -P pager=off -f
unnamed_documents.sql`). It writes nothing and deletes nothing, and its counts
are estimates for a decision, never a list to delete by.

### Converting the earlier conversation documents

Conversations uploaded while the server published the manifest-root format
(`cxt-manifest-sha256-v1`) are kept as documents of that format, which the
server no longer reads: their sessions are listed, and opening one answers
`unsupported document identity`. Such a document is made of the same 512 KiB
chunks as the document the server reads of the same conversation, so it is
converted without uploading anything: `cxt-admin convert-root-docs` reads its
chunks, checking each, publishes the document the server reads through the job
an upload uses, points every session report that names it at the new document,
and deletes it, in one repository transaction per document. A report keeps
everything else: its events, times, archive mark and commit links. The server
refuses a report that names a document of that format, so a cxt that still
remembers one cannot point a converted report back at it.

[`render-convert-root-docs.yaml`](render-convert-root-docs.yaml) runs it as
the account `cxthub-api` uses, from inside the database's private network,
while the services keep running. It prints one JSON line per document, with
hashes and counts only, and a summary.

1. Create a Blueprint from the file and run the job once as it is
   (`CONVERT_APPLY=false`): nothing is changed. Every line should say
   `would-convert`. Each line names the reports that name the document, as
   `named` (`codex:<session id>`), and gives its largest event
   (`max_event_bytes`). The summary gives the documents, their bytes and
   events, the largest event, those whose text holds the NUL character
   (search leaves it out of the text it keeps), and any right the account
   lacks. A document with an event the job that publishes documents cannot
   take (32 MiB or more) is `failed:event-too-large` and is left for a
   person.
2. Pick a session you know from step 1's `named` (the one you saw answer
   `unsupported document identity`, for one), set `CONVERT_ONLY` to that
   line's `repo:root`, set `CONVERT_APPLY=true`, run the job, then set
   `CONVERT_APPLY=false` again. Open the session on the web: it reads to its
   end, and search finds it. Do the same with `CONVERT_LIMIT=3` and no
   `CONVERT_ONLY`; each converted line names the sessions to open.
3. Before each apply run, look at the database's disk on Render (the
   metric counts the write-ahead log too) and run only with 2 GB or more
   free. Set `CONVERT_ONLY` and `CONVERT_LIMIT` empty or `0`,
   `CONVERT_APPLY=true`, and run it; it converts what is left, one document
   at a time, `CONVERT_PAUSE` (1s) apart, and stops before a document once
   the database is `CONVERT_MAX_DB_BYTES` (18 GB), with an error and the
   `next_cursor` to go on from (`CONVERT_AFTER`). A document it leaves as it
   was says why (`skip:` to try again, `failed:` for a person to look at),
   and the job then ends with an error. Running it again converts only what
   is left. Set `CONVERT_APPLY=false` again afterwards: the job keeps a
   yearly schedule until it is deleted.
4. Remove the job's `CXT_POSTGRES_DSN`, then delete the job and its Blueprint.

### Deleting what no server source reads

[`render-cleanup.yaml`](render-cleanup.yaml) holds two one-off jobs for the
cleanup that comes with migration 0194: `cxthub-cleanup` measures, read only,
then deletes in bounded batches the memory grants of the capture approach,
the documents no session report names, and the search rows no event uses
([`schemas/db/cleanup/`](../schemas/db/cleanup/)); `cxthub-read-index` runs
`cxtd index` once 0194 is applied. Both run from inside the database's
private network, as the account `cxthub-api` uses, while the services keep
running. `cxthub-cleanup` only measures and counts until `CLEANUP_APPLY=true`,
and destroys data then: it needs the owner's approval, a rehearsal and the
backups of [Upgrading to 0194](../docs/DATABASE_MIGRATIONS.md#upgrading-to-0194),
which gives the order of the runs and how to watch the disk between them.

### Recovering a replaced session report

A session report that the server replaced and whose conversation it deleted
is recovered from a point-in-time copy of `cxthub-db`, made within the plan's
recovery window, as a new database that allows connections only from the IP
address of the computer that runs the export. `cxt-admin
export-anchored-session` reads it from there as an account that may only
read, and `cxt segments resend` sends it to the API as a new session. Delete
the copy afterwards. A report replaced by one that dropped records is kept by
`cxthub-db` itself, with no time limit unless a manager of the repository set
a retention period in days (the API logs `... drops records; revision N is
kept ...`): a copy made at any time while it is kept holds it, and the export reads it with `--replaced-revision N`.
See
[Recovering a replaced session report](../docs/DATABASE_MIGRATIONS.md#recovering-a-replaced-session-report).

## Before provisioning

Create a local virtual environment, install `deploy/requirements-preflight.txt`,
and set `CXT_PREFLIGHT_PYTHON` to that environment's Python executable.
Run `scripts/deploy-preflight.sh full` from the repository root. It checks the
Render contract, frontend routes, Go tests, real PostgreSQL migrations, both
Docker images, route isolation, independent API shutdown, and database failure
and recovery.
It creates only disposable local containers; it never pushes an image or creates
cloud resources. CI also exercises the two real Docker images.

With planned deployment values exported, run `scripts/deploy-preflight.sh config`.
It checks the two service origins, public origin and matching Firebase project
without printing credentials. Service URLs assigned during provisioning can be
validated again then. The legacy GCP checks are explicitly named
`cloudrun-accounts` and `cloudrun-ready`; they do not gate Render preparation.
