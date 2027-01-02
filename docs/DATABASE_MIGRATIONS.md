# Database migrations: operator ownership and verify-only startup

This is the MIG-1 release contract. The migration image, operator command, store
verification, and production startup changes must be integrated and validated
together before use. Adding this packaging does not establish that those changes
are already implemented or that a deployment has been performed.

## Runtime contract

All production PostgreSQL roots verify the schema before serving traffic or
starting background work: API, MCP, and every worker, not only bounded execution
profiles. They call `Store.VerifyMigrations(ctx context.Context, directory string)
error`, never runtime `ApplyMigrations`. There is no runtime environment-variable
fallback that enables migration application or automatic DDL. A fresh database
must be migrated explicitly before any production root starts.

Verify-only startup is not a read-only application: authorized business DML
continues under the existing rules. Local filesystem development remains
unchanged; filesystem migration verification is a no-op, not a substitute for
production PostgreSQL verification.

`CXT_MIGRATIONS_DIR` identifies the release's migration bundle. Verification must:

- Match the compiled release catalog before opening a database transaction.
  Matching an old database to an old directory is not enough for a newer binary.
  Both verification and public operator apply enforce this check; changing an
  environment variable cannot disable it.
- Read the exact, nonempty, complete bundle and compare every SQL filename and
  SHA-256 checksum with `public.schema_migrations`, not merely the highest version.
- Reject absent or unreadable files, empty or incomplete bundles, missing history
  or migrations, unknown history entries including newer versions, blank stored
  checksums, and checksum mismatches. A matching version count is insufficient.
- Require the supported `public` namespace. A custom schema or shadow relations
  selected through `search_path` cannot stand in for the public relations.
- Verify the original `repository-ownership-v1` receipt in
  `public.ownership_migrations` and the existing accounting security boundary;
  SQL history alone is not proof that these obligations were completed.
- Use the existing `cxt-schema-migrations` advisory lock in a read-only transaction,
  sharing the migration serialization boundary with operator application. Do not
  introduce a second lock or repair anything during verification.

Schema incompatibility is reported through `store.ErrSchemaMismatch` and prevents
startup. Connection, file-access, lock, or cancellation failures also prevent
startup; none authorizes continuing or applying migrations. Verification does not
create history, backfill checksums, manufacture an ownership receipt, or repair
accounting objects.

The catalog digest hashes the sorted sequence of each SQL filename, a NUL byte,
its lowercase hexadecimal SHA-256 content checksum, and a newline. When adding a
reviewed migration, update the compiled catalog digest and its release test in
the same change, and ship the identical bundle in every release image. Do not
update the digest merely to accept an unexplained bundle or history mismatch.
The private historical migration helper is only for isolated migration fixtures
and offline tooling; production roots do not receive its apply capability.

## Current release catalog

This source release requires the complete 216-file SQL bundle, from
`0001_init.sql` through `0217_rest_shares.sql` (0186 is not used).
Its catalog digest is
`f74f620d94800d1a70242fb1d3696a1271e82f1c7ca12fbb868a48a3298fb33c`, matching
`releasedMigrationCatalogSHA256` in
`backend/internal/adapters/store/migration_manifest.go`. Ship that exact bundle
with the corresponding API, MCP, worker and operator artifacts. The current
bounded process admission protocol is **7**, as described below.

The historical schema-152 and protocol-v2/v3 qualifications below do not identify
the current release or qualify its production rollout. The full offline sequence
still applies: operator application and verification must precede verify-only
runtime startup. A current binary rejects an incomplete or different catalog,
even if that catalog was valid for an earlier release.

**`0169_drop_capture_tables.sql` destroys data.** It drops 66 tables, one view
and 42 functions of the earlier capture approach: the memory digests of
captures and what was derived from captures (prepared documents, graph and
pending projections, prepared memory, Git scans, PR promotion jobs). It cannot
be undone from the database. Before applying it, run `cxt push` on every
computer whose sessions should be on the server, and take the backup the
sequence below requires. The captures themselves (`snapshots`, `refs`,
`context_history` and the tables around them) stayed: functions that stayed
still named them. 0171 drops them. Nothing is dropped with `CASCADE`, so the
migration fails instead of removing an object that something which stays still
depends on.

**`0171_drop_capture_leftovers.sql` destroys data.** It drops the 34 tables
that 0169 had to leave although no server source reads or writes them: the
captures (`snapshots`, `refs`, `context_history`, `pending_contexts`,
`unsync_contexts`, `session_archives`, `reflog`, `settings_objects`), the Git
evidence and pull request tables of captures, the change journals and wakes
the triggers kept for them, and the checkpoints of the legacy document
normalization. With them go two views over the journals, 58 functions that no
trigger, function or server source calls any more, ten triggers whose only work
was for these tables, four sequences, and the foreign key
`legacy_checkpoint_current_root`. What stays keeps its live work, rewritten
without the part that named the dropped tables:

- The trigger `catalog_protocol` on `repos` still creates the
  `repository_catalog_state` row of a new repository, whose epoch fences the
  repository's document jobs. It no longer writes a change journal.
- `cxt_reset_catalog(repo)` still rotates a repository's epoch, under a lock on
  `repos`, as a restore needs. It no longer reseeds journals.
  `cxt_prune_catalog` is gone: there is no journal left to prune.
- A new blob still gets its source incarnation; `TRUNCATE` stays refused on
  `repos`, `repo_blobs` and `repository_revisions`.
- Storage accounting no longer counts settings objects. The migration deletes
  them first, so their bytes are released through the accounting trigger: a
  workspace's usage drops by the size of the settings objects its captures
  held, and the ledger records each as `payload.delete`.
- The legacy byte stages lose their checkpoint roots, and the checkpoint
  objects are deleted through their own guard and accounting triggers, so that
  `doc_legacy_byte_usage_v1` no longer counts them.

Two groups that no server source names stay, because something live reads
them: `storage_usage_objects` (storage accounting) and `doc_read_events_v2`
with `doc_read_indexes_v2` (the views `doc_read_index_current` and
`doc_read_event_locations_current` still read them for documents indexed
before 0066; 0194 drops these two). 0171 creates no table, so it needs no
new runtime rights; the rights the runtime principals had on the dropped
tables go with the tables.

0171 cannot be undone from the database. Follow
[Upgrading to 0171](#upgrading-to-0171) below.

**`0172_anchored_session_usage.sql` only adds; it destroys nothing.** It
creates `anchored_session_usage`, the token usage of each session in
15-minute UTC slots as its uploader's CLI counted it, with an index on
`(uploader, repo_id, slot)`, and adds `users.show_token_activity`
(`BOOLEAN NOT NULL DEFAULT true`), whether other viewers see a person's token
activity on their profile. A session's usage rows are replaced whole on each
upload and go with the session through the foreign key, as its commit links
and open ranges do. The column's default is the one the server's code assumes
(`domain.DefaultShowTokenActivity`); change both together, before the
migration is released. The new table needs runtime rights of its own:
`schemas/db/runtime_rights/0172.sql` gives them, as
[Rights on the tables of this release](#rights-on-the-tables-of-this-release)
describes. The new column needs none, because the rights on `users` are given
on the whole table. Follow [Upgrading to 0172](#upgrading-to-0172) below.

**`0184_anchored_session_replaced_reports.sql` only adds; it destroys
nothing.** It creates `anchored_session_replaced_reports`, where the server
keeps a session report that a report dropping records replaced, with the
revision that replaced it and when, with an index on `(repo_id, replaced_at)`.
It also adds `repositories.replaced_report_retention_days`, NULL in every
row: the retention period a manager of the CXTHub repository may set in its
settings, a whole number of days from 1 to 3650. While a row names a
conversation document, no replacement or removal deletes that document. A row
is kept with no time limit unless its repository has a period; then the API's
maintenance deletes the row once it was replaced longer ago than the period,
and then each document only it named. Rows go with their repository through
the foreign key. The table needs runtime rights of its own:
`schemas/db/runtime_rights/0184.sql` gives them; the new column needs none,
because the rights on `repositories` are given on the whole table. Follow
[Upgrading to 0184](#upgrading-to-0184) below, and see
[Recovering a replaced session report](#recovering-a-replaced-session-report)
for what it keeps and how to read it.

**`0194_drop_read_index_v2.sql` destroys data.** It drops
`doc_read_indexes_v2` and `doc_read_events_v2`, the read index of documents
indexed before 0066, which no server source writes. The views
`doc_read_index_current` and `doc_read_event_locations_current` keep their
names, columns and rights and read the v3 index alone, and the trigger
function `prune_doc_search_events_v2` no longer looks at the v2 events. A
held document only the v2 index covered has no index after it, as a document
stored before any index: it stays readable, but every read builds its index
in memory (reads run in a read-only snapshot, which does not keep it) until
`cxtd index`, run once after the migration, stores its v3 index; text search
keeps it among the candidates meanwhile. No document is deleted. With it comes
`schemas/db/cleanup/cleanup_delete.sql`, which deletes in bounded batches
what no server source reads and the server's own rules would not keep: the
memory grants of the capture approach, documents no session report of their
repository names, and search rows no event uses.
`schemas/db/cleanup/cleanup_measure.sql` measures both beforehand, read
only. Follow [Upgrading to 0194](#upgrading-to-0194).

**`0196_delete_spaces.sql` deletes nothing itself, but from this release the
server deletes data when an owner asks.** The migration adds tombstone
columns (`deleted_at` on `repositories`, `organizations`, `enterprises` and
`namespaces`; `deleted_by` and `purged_at` on `repositories`), NULL in every
row, and the functions the deletion and the purge go through. A deleted
repository, organization or enterprise keeps its row, answered 404 from then
on, and what granted something on it is deleted in the same transaction; the
content of a deleted repository (its content stores and every document,
session, Git record, secret and setting they hold) is then deleted by the
API's maintenance, a batch at a time. A blob another repository still holds
stays. There is no undo: a deleted repository's content comes back only from
a backup taken before its purge. Follow
[Upgrading to 0196](#upgrading-to-0196).

**`0197_blob_remote_bodies.sql` moves nothing itself; from this release an
operator can move the stored bodies of cold conversation chunks to the S3
bucket of `CXT_DOCUMENT_STORAGE=s3`.** The migration adds the empty tables
`blob_remote_bodies` and `blob_remote_deletions` and replaces the storage
views and counting functions so that a moved body counts as before. A moved
body keeps its `blobs` row, grants and ownership checks; only its bytes are
emptied, after the body was written to the bucket. Its runtime rights script
must run right after `--apply`. Follow [Upgrading to 0197](#upgrading-to-0197).

**`0198_enterprise_access_policies.sql` only adds; it destroys nothing.** It
creates `enterprise_access_policies`, an Enterprise's Require SSO / Require
MFA policy, and `enterprise_access_denials`, when a person's refusal under it
was last audited. Every repository request of an organization reads the
first table, so its runtime rights script must run right after `--apply`.
Follow [Upgrading to 0198](#upgrading-to-0198).

**`0202_doc_change_xids.sql` only adds; it destroys nothing and changes no
row.** It adds the column `repo_blobs.change_xid` (NULL in every existing row,
no rewrite) with a trigger that stamps each grant inserted or updated with its
transaction, a partial index on `(repo_id, change_xid)` for documents, and the
empty table `blob_rewrites` that a trigger on `blobs` keeps for objects
rewritten in place. The orphan chunk cleanup uses them to read, under the
repository lock, only the documents written since it listed them. Building
the index reads `repo_blobs` once under a lock that makes its writes wait.
Follow [Upgrading to 0202](#upgrading-to-0202).

**`0203_anchored_held_work_rule.sql` destroys nothing and changes no row.** It
replaces the check on `anchored_session_commits.rule` with one that also takes
`holds-written-files`, the rule by which cxt links a commit that no session
made to the session whose written files it holds. Every row the old check took
is taken by the new one. Follow [Upgrading to 0203](#upgrading-to-0203).

**`0204_public_storage_out_of_space.sql` destroys nothing; it changes only
storage counts.** A space's storage account (`storage_accounts`) stops
counting its public repositories: the view `storage_source_objects`, the
function that counts one object of a space and the trigger of session reports
and notes leave them out, and a new trigger on `repositories.visibility`
counts a space again when one of its repositories is made public or private.
A repository's own account is unchanged. Last, every measured space with a
public repository is counted again once (one `visibility.changed` row in its
ledger). Follow [Upgrading to 0204](#upgrading-to-0204).

**`0205_computer_name_setting.sql` only adds; it destroys nothing and changes
no stored report.** It adds three columns to `users`: `show_computer_name`
(`false` in every row), `computer_key` (a random UUID in each row) and
`computer_numbers` (the number of each computer the person already uploaded
from, filled by the migration). With them, the server tells other readers a
person's computer names only when that person shows them, and "alex's
computer 2" otherwise. Because the key's default is volatile, adding it
rewrites `users` once under the lock `ALTER TABLE` takes. Follow
[Upgrading to 0205](#upgrading-to-0205).

**`0206_identity_groups.sql` only adds; it destroys nothing and changes no
existing row.** It creates two empty tables, `identity_groups` and
`identity_group_members`: the groups an Enterprise's identity provider sends
over SCIM and who is in them. The tables need
runtime rights of their own: `schemas/db/runtime_rights/0206.sql` gives them,
and the API of this release does not start without them. Follow
[Upgrading to 0206](#upgrading-to-0206).

**`0207_identity_group_access.sql` only adds; it destroys nothing and changes no
existing row.** It creates five empty tables, `identity_group_mappings`,
`identity_group_grants`, `identity_group_changes`, `identity_group_ended` and
`identity_group_pending`, for what those groups give access to, and an index of
the owners in `organization_memberships`. The tables need
`schemas/db/runtime_rights/0207.sql`, and the API of this release does not
start without it. Follow [Upgrading to 0207](#upgrading-to-0207).

**`0208_deletion_restore.sql` destroys nothing.** It creates `deletions`,
`deletion_subjects`, `deletion_records` and `deletion_emails`: what a deletion
of a repository, organization or enterprise takes away is kept there until it
is restored or deleted for good. It lists what earlier releases deleted, as
far as its content is still there. The API of this release does not start
without `schemas/db/runtime_rights/0208.sql`. Follow [Upgrading to
0208](#upgrading-to-0208).

**`0209_email_outcomes.sql` only adds; it destroys nothing.** It creates two
empty tables, `email_outcomes` and `notice_emails`, and adds five columns with
defaults to `deletion_emails`. The API of this release does not start without
`schemas/db/runtime_rights/0209.sql`. Follow [Upgrading to
0209](#upgrading-to-0209).

**`0210_search_packs.sql` only adds; it destroys nothing and changes no row.**
It adds three empty tables, `search_packs`, `search_pack_groups` and
`search_repositories`, that the API fills in the background: an index of the
words of current conversations, with which the session search answers from a
few rows. It holds only what other tables also hold, and may be emptied at any
time. A trigger on `repositories.deleted_at` deletes a repository's rows as
soon as the repository is deleted; after a restore they are filled again.
Follow [Upgrading to 0210](#upgrading-to-0210).

**`0211_billing_pauses.sql` only adds; it destroys nothing.** It creates one
empty table, `billing_pauses`, with a trigger on `deletions`, and replaces two
functions of 0208. The API of this release does not start without
`schemas/db/runtime_rights/0211.sql`. Follow [Upgrading to
0211](#upgrading-to-0211).

**`0212_github_groups.sql` only adds; it destroys nothing.** It creates one
empty table, `identity_group_leavers`, adds the column `source` to
`identity_group_changes`, allows two more causes there, and replaces one
function of 0208. The API of this release does not start without
`schemas/db/runtime_rights/0212.sql`. Follow [Upgrading to
0212](#upgrading-to-0212).

**`0213_github_group_sources.sql` only adds; it destroys nothing.** It creates
one empty table, `identity_group_sources`, and replaces one function of 0208.
The API of this release does not start without
`schemas/db/runtime_rights/0213.sql`. Follow [Upgrading to
0213](#upgrading-to-0213).

**`0214_deleted_audit_retention.sql` only adds; applying it destroys nothing.**
It creates one function. From then on the API of this release erases the audit
log of what was deleted for good more than a year ago, and does not start
without `schemas/db/runtime_rights/0214.sql`. Follow [Upgrading to
0214](#upgrading-to-0214).

**`0215_blank_deleted_names.sql` removes data.** It blanks the display names of
what was deleted for good, with their logos, the policies of those enterprises
and the settings of those repositories. Nothing the product offers can
bring any of it back; only a backup holds it. Follow [Upgrading to
0215](#upgrading-to-0215).

**`0216_billing_trials.sql` only adds; it destroys nothing.** It creates two
empty tables, `billing_trial_answers` and `marketing_consents`, and three
indexes for free trials. The API of this release does not start without
`schemas/db/runtime_rights/0216.sql`. Follow [Upgrading to
0216](#upgrading-to-0216).

**`0217_rest_shares.sql` only adds; it destroys nothing.** It creates one empty
table, `rest_shares`, an index and six triggers: who shows teammates what is not
pushed yet, and what ends it. `anchored_sessions` gets the column
`clock_ahead_ns`, 0 in every row. The API and MCP of this release do not start without
`schemas/db/runtime_rights/0217.sql`. Follow [Upgrading to
0217](#upgrading-to-0217).

There is no automatic destructive schema downgrade. Do not remove Codex
settings, edit migration receipts, rewrite historical SQL, or point an old
binary at a substitute bundle to force startup. Recovery requires an artifact
compatible with the actual database catalog (172 after this release's upgrade),
or a separately verified pre-upgrade backup recovery that explicitly accounts
for writes after the backup. Local fixture tests are not evidence that a
production backup or recovery has been tested.

## Historical settings schema release 152

Migration `0152_settings_codex.sql` expands the existing validated
`repo_settings_kind_check` from `claude/agents` to `claude/agents/codex`, matching
the existing domain contract. Unknown kinds remain rejected. The historical
151 SQL files, checksums, applied timestamps, settings objects and repository
ownership receipts must remain unchanged. The migration's constraint DDL and
its own history receipt commit together; cancellation or receipt failure must
leave the previous constraint intact.

The historical 152-file catalog digest was
`42c721b3d691c2ff3f2b6d717da9a879246fe031ae464885a317c3ec14937f5b`.
That bundle belongs only to the corresponding historical artifacts, not the
current 171-file release. Current verify-only startup still checks the public
table and its validated, local, exact kind constraint. A receipt without the
expected DDL, a missing or unvalidated constraint, or an expanded unknown kind
is not a compatible schema. Verification does not repair these conditions.

The historical 151-to-152 upgrade required the full offline sequence below.
A historical 152 binary must not serve a 151 database, and a historical 151
binary must not serve a 152 database. That was a schema transition, not the
historical same-catalog protocol handoff. Reusing protocol 3 did not make those
catalogs compatible: the control identity already bound the compiled catalog.
This historical qualification does not establish compatibility with the current
catalog or protocol 7.

## Bounded process control compatibility

Canonical budget equality alone is not release compatibility.
`Budget.Fingerprint()` and `ProcessAdmissionConfig.BudgetFingerprint` remain the
unchanged raw budget fingerprint. `store.ProcessAdmissionFingerprint` derives the
runtime control identity as the 43-character, unpadded base64url SHA-256 of
`fmt.Sprintf("cxthub/process-admission/v%d\x00%s\x00%s", 7, releasedMigrationCatalogSHA256, budgetFingerprint)`.
The protocol value is the compiled `processAdmissionProtocolVersion` in
`backend/internal/adapters/store/process_admission_protocol.go`.
The separators are actual NUL bytes; the budget input is its canonical,
unpadded base64url string encoding of a 32-byte hash, not the decoded bytes.
Invalid or noncanonical budget hashes are rejected. The catalog input is the
existing compiled released SQL catalog digest described above, not an operator
override. `OpenProcessAdmission` uses this bound identity for its control session
and controller fingerprint; it does not replace the raw budget fingerprint.

Every bounded API, MCP, and worker must match that protocol-v7/catalog/budget
identity for the cohort to become ready. No environment override, new ledger,
or additional admission gate is introduced. Existing role singleton locks,
namespaces, prefixes, pools, and gates remain unchanged: one process per role,
four active operations (API two, MCP one, worker one), two shared bulk slots with
the existing worker reserve, and the original connection/reserve and spool caps.
Budgets, leases, and safety checks are not relaxed.

Historically, protocol 3 introduced repository-policy pinning for context writes
and first registration while direct repository metadata commands use target-local
authority locks. Protocol 2 writers do not provide all these policy pins and
must not be mixed with protocol 3 writers even when the SQL catalog and budget
are identical. The exact local v2/v3 executable handoff qualification recorded
in the incremental publication plan's R4-A-1 evidence is historical only. It
does not qualify a protocol-7 handoff, authorize an arbitrary old image, or
permit skipping the full drain below.

Before switching protocols or releases, even without SQL changes, explicitly
drain and stop **all** API, MCP, and worker roles, including old replicas and
unmanaged binaries; prevent automatic restarts. Follow the offline sequence
below: require the exact release's operator schema check and runtime-principal
verification, then start only a matching cohort. Observe readiness and useful
API, MCP, and worker operations before resuming traffic. Mixed old/new
same-budget cooperating peers are intentionally unready; there is no promise of
zero-downtime rolling upgrades, automatic downgrade, or history rewriting.

Any local compatibility result covers only the exact old/new binary pair
actually tested, not arbitrary old binaries. Image, container, and deployment
qualification, detection of noncooperating processes, and the embedded/default
transition remain open. Source-specific local execution evidence is recorded in
the incremental publication plan's SET-1 section. This operator contract does
not qualify a production image, deployment, or backup recovery.

## Separate database principals

The operator uses a privileged migration principal through `CXT_POSTGRES_DSN`.
It must have the reviewed ownership and DDL authority required by the existing
migrations and repository-ownership conversion. Keep this credential out of API,
MCP, and worker environments. Operator-only describes the credential and release
procedure; the image is not a replacement for database access control.

Runtime principals use separate, least-privileged DML credentials. Allow the
reads needed to verify public migration history, ownership receipts, and security
metadata, alongside the existing business permissions. Do not grant runtime
principals migration-history writes, schema/object ownership, DDL or `CREATE` in
`public`, or membership that permits assuming the migration/accounting owner.

Preserve the original repository-ownership semantics and receipt. Keep the
accounting tables, triggers, trusted owners, `SECURITY DEFINER`/`SECURITY INVOKER`
modes, fixed function `search_path`, and existing revocations intact. In
particular, do not grant runtime code direct mutation authority over protected
legacy-byte usage accounting or bypass its trusted trigger path. This separation
does not change limits, authentication/authorization, hashes, leases, current
authority, accounting semantics, or other existing security rules.

### Rights on the tables of this release

Migrations 0161 to 0170 create 17 tables. The principal that applies them owns
them, and the runtime principals may not use them until they are given rights
on them. Without those rights the Sessions tab, session uploads, notes and the
reading of the Git host fail: the API answers "internal server error", and its
log says `permission denied for table anchored_sessions` and the like. After
`--apply`, and before the runtime services start, run as the migration
principal:

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0161_0170.sql
```

The rights follow what each runtime principal may do on `public.repos`. A
principal that reads `repos` reads the new tables. A principal that writes
`repos` (`INSERT`) inserts and updates rows in them, and deletes from the nine
the server deletes from: `anchored_sessions`, `anchored_session_commits`,
`anchored_notes`, `anchored_session_removals`, and `remote_git_commits`,
`remote_git_branches`, `remote_git_pulls`, `remote_git_pull_commits` and
`remote_git_pushes`. Nothing else is granted: no ownership, no DDL. A `NOTICE`
line names each principal and what it may now do. The script grants nothing and
stops when the tables are missing or when no principal but the owner has rights
on `repos`. Running it again changes nothing. Migration 0171 creates no table
and needs no rights of its own.

Migration 0172 creates one table, `anchored_session_usage`, with a script of its
own that follows the same rule: a principal that reads `repos` reads it, and a
principal that writes `repos` inserts, updates and deletes in it (a session's
usage is replaced whole). Run it after `--apply`, as the migration principal:

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0172.sql
```

Without it every upload of a session's usage, every report upload or read of
the Git host that opens a part of a session (the open parts of its usage are
updated with it) and every profile's token activity answers "internal server
error", and the log says `permission denied for table anchored_session_usage`. Both runtime
services need it: the API writes usage and publications, and the MCP service's
principal is given the same rights so that what either may do stays the same.
Migration 0173 creates three tables, `billing_subscriptions`,
`billing_events` and `billing_state`, with a script of its own that follows
the same rule: a principal that reads `repos` reads them, and a principal that
writes `repos` inserts and updates in all three and deletes from
`billing_events` (processed
events are deleted once PayPal no longer delivers them again). Run it after
`--apply`, as the migration principal:

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0173.sql
```

Without it every billing request answers "internal server error" (the log says
`permission denied for table billing_subscriptions`), while the rest of the
server keeps working.

Migration 0175 creates no table. It creates `cxt_billing_put_policy`, the one
function through which billing puts its policy on a space: the runtime
principals may change only what is measured in `storage_accounts`, never a
policy, and the function runs with the rights of the migration principal and
takes only billing's own policies (measured only, or Pro's storage: 100 GiB
in 0175, 10 GiB for each of 1 to 1,000 seats since 0178). 0175 takes
its execution away from `PUBLIC`; its script gives it to each principal that
writes `repos`, and grants nothing else:

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0175.sql
```

Without it, with billing on, billing's periodic pass, its confirmations and its
webhooks fail (the log says `permission denied for function
cxt_billing_put_policy`).

Migration 0176 creates one table, `repository_transfers`, the requests to move
a repository to another creator. Its script follows the same rule: a
principal that reads `repos` reads it, and a principal that writes `repos`
inserts and updates in it. No principal may delete from it: the server keeps
an answered request as the record of who asked and who answered.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0176.sql
```

Without it every transfer request, every list of requests and every
repository settings page answers "internal server error" (the log says
`permission denied for table repository_transfers`).

Migration 0179 creates three tables, `storage_repository_accounts`,
`storage_repository_objects` and `storage_repository_ledger`: storage counted
by repository (Free's 1 GiB is a repository's limit). Its
script follows the rule for `storage_accounts`: a principal that writes `repos`
may change only what is measured in a repository's account (never the plan,
the bytes included, the grace or the policy revision), writes its objects,
appends to its ledger, reads the view `storage_repository_source_objects`, and
may execute `cxt_billing_put_repository_policy`, through which billing puts a
repository's policy, and the two functions that settle a first measurement
(`cxt_storage_settle_space_measure`, `cxt_storage_settle_repository_measure`,
which mark an account measured: the principal may not write `measured`
itself), and records the storage worker's backoff after a failed first
measurement (`measure_after`, `measure_failures` on both accounts). A
principal that only reads `repos` reads the three tables and the view.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0179.sql
```

Without it every upload the storage triggers count (documents, settings,
secrets, session reports and notes) fails (the log says `permission denied for
table storage_repository_accounts`). The one-off Render job
(`deploy/render-runtime-rights.yaml`) runs every script in order.

Migration 0180 creates one table, `enterprise_join_requests`, the requests for
an organization to join an enterprise. Its script is the one for 0176: a
principal that reads `repos` reads it, a principal that writes `repos`
inserts and updates in it, and none may delete from it (an answered request
is the record of who asked and who answered).

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0180.sql
```

Without it every join request and every list of them answers "internal server
error" (the log says `permission denied for table enterprise_join_requests`).

Migration 0181 creates one function, `cxt_release_repository_path`, through
which the server releases the old address of a repository that moved away
when another repository takes it over. It runs with the rights of the
principal that applied the migration and deletes only old addresses, never the
one a repository has now; its execution is revoked from `PUBLIC`. Its script
gives a principal that writes `repos` the right to execute it, and nothing on
`repository_path_aliases`:

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0181.sql
```

Without it creating or renaming a repository at an old address of another
answers "internal server error" (the log says `permission denied for function
cxt_release_repository_path`); every other request works.

Migration 0182 creates one table, `billing_coverage_refunds`, the refunds of
organizations' own plans that ended when their enterprise's Enterprise plan
began to cover them. Its script is the one for 0176: a principal that reads
`repos` reads it, a principal that writes `repos` inserts and updates in it,
and none may delete from it. The column it adds to `billing_subscriptions`
needs no script: the principals that write that table update all its columns.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0182.sql
```

Without it an organization cannot join an enterprise on Enterprise and the
billing pass fails (the log says `permission denied for table
billing_coverage_refunds`).

Migration 0184 creates one table, `anchored_session_replaced_reports`, the
session reports kept after a replacement that dropped records. Its script
gives rights only to a principal that writes `repos`: it reads, inserts,
updates and deletes in it (a kept report is deleted when its repository's
retention period ends or its session is removed). A principal that only reads
`repos`, such as a read-only MCP account, gets nothing and loses any right it
had on the table, since no reader is given a kept report. The column 0184
adds to `repositories` needs nothing.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0184.sql
```

Without it every session report that replaces another, every removal of a
session and every pass of the replaced report cleanup answers "internal
server error" or logs the error (the log says `permission denied for table
anchored_session_replaced_reports`). The one-off Render job
(`deploy/render-runtime-rights.yaml`) runs every script in order.

Migration 0187 creates two tables, `setting_change_requests` and
`setting_change_emails`, the requests to change a setting and the e-mail that
tells each recipient. Its script gives a principal that writes `repos` the
same rights as the earlier scripts, and a principal that only reads `repos`
(the MCP server's) nothing: the tables hold the requesters' notes and the
recipients' addresses. No principal may delete from them: a request stays as
the record of who asked what. Nothing removes old rows yet; the migration
principal can delete them by hand (`setting_change_emails` first).

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0187.sql
```

Migration 0189 creates one table, `collector_names`, the names members give
their collectors. Its script, like the one of 0187, gives a principal that
writes `repos` SELECT, INSERT, UPDATE and DELETE on it (a member removes a
name by giving the empty one), and a principal that only reads `repos` (the
MCP server's) nothing. It also gives each principal that writes `repos`
DELETE on `reported_collectors`: from 0189 the server deletes the collector of
a short-lived computer, such as a cloud session, not heard from for 30 days.
The columns 0189 adds to `reported_collectors` and `repos` need no grant.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0189.sql
```

Migration 0190 creates one table, `upload_tokens`: the upload tokens accounts
make for computers that cannot sign in. Its script gives a principal that
writes `repos` read, insert and update, and a principal that only reads
`repos` (the MCP server's) nothing: the table holds the hashes of the tokens'
secrets. No principal may delete from it: a revoked token keeps its row.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0190.sql
```

Migration 0192 creates three tables, `billing_contracts`,
`billing_contract_invoices` and `billing_contract_events`: an enterprise's
custom contracts, the invoices the operator sent for them, and their
history. The operator writes them, as their owner, with the migration
principal's credential (`cxt-admin billing-contract`); the server only reads
the first two. Its script gives a principal that writes `repos` (the API's)
`SELECT` on `billing_contracts` and `billing_contract_invoices` and nothing
else, and a principal that only reads `repos` (the MCP server's) nothing; no
principal gets anything on `billing_contract_events`. The scripts tell
principals apart by their rights on `repos`, so a separate worker principal
that writes `repos` would read the two tables too (the Render deployment has
none).

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0192.sql
```

Migration 0193 creates two tables, `enterprise_audit_sinks` and
`enterprise_audit_outbox`, an enterprise's audit sink and the events still to
deliver to it. Its script gives a principal that writes `repos` read, insert,
update and delete rights (the server deletes a removed sink and the outbox rows
of delivered, skipped or dropped events), and a principal that only reads
`repos` (the MCP server's) nothing: the sinks hold sealed credentials, and the
MCP server records no enterprise audit event. The API checks these rights at
start and refuses to start without them, naming this script: recording any
enterprise audit event, SSO sign-ins included, reads the sinks.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0193.sql
```

Migration 0194 creates no table and needs no rights script: the two views it
replaces and the trigger function it changes keep their rights, and the
rights on the two tables it drops go with them.

Migration 0195 creates one table, `storage_kept_blobs`: the conversation
documents and chunks a context repository holds only for kept replaced
reports, which storage does not count. Its script, like the one of 0184,
gives a principal that writes `repos` SELECT, INSERT, UPDATE and DELETE on it
(a row goes when a stored report names its document again), and a principal
that only reads `repos` nothing. The column 0195 adds to
`anchored_session_replaced_reports` needs no grant.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0195.sql
```

Without it every session upload in a repository with a kept report answers
"internal server error" (the log says `permission denied for table
storage_kept_blobs`).

Migration 0196 creates no table. It creates five functions through which the
server deletes what a deleted repository, organization or enterprise granted,
and then the content of a deleted repository:
`cxt_release_deleted_repository`, `cxt_release_deleted_organization`,
`cxt_release_deleted_enterprise`, `cxt_purge_deleted_repo_rows` and
`cxt_purge_deleted_repo`. Like 0181's, they run with the rights of the
principal that applied the migration, each refuses what is not marked
deleted, and their execution is revoked from `PUBLIC`. Its script gives a
principal that writes `repos` the right to execute them and nothing on the
tables they delete from; a principal that only reads `repos` (the MCP
server's) gets nothing. The columns 0196 adds need no grant.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0196.sql
```

Without it every deletion answers "internal server error" and deletes
nothing (the log says `permission denied for function
cxt_release_deleted_repository`, or the organization's or enterprise's);
every other request works.

Migration 0198 creates two tables, `enterprise_access_policies` and
`enterprise_access_denials`. Its script gives a principal that writes `repos`
read, insert and update rights on both, and a principal that only reads
`repos` (the MCP server's) read rights on `enterprise_access_policies`
alone: its repository authorization reads the policy, and it records no
enterprise audit event. No principal gets `DELETE`: rows go with their
Enterprise through the foreign key.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0198.sql
```

Without it every request to a repository of an organization answers
"internal server error" (the log says `permission denied for table
enterprise_access_policies`); personal repositories keep working.

Migration 0200 creates two tables, `enterprise_scim_tokens` and
`enterprise_scim_users`: the tokens an enterprise's identity provider uses for
SCIM (only their hashes) and the identities it provisioned. Its script gives a
principal that writes `repos` read, insert and update rights on both and
delete on `enterprise_scim_users` (the identity provider deletes identities;
tokens are revoked, never deleted), and a principal that only reads `repos`
(the MCP server's) nothing. The API checks these rights at start and refuses
to start without them, naming this script: every OIDC or SAML verification
reads the provisioned identities.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0200.sql
```

Migration 0202 creates one table, `blob_rewrites`, which only a trigger on
`blobs` writes, with the rights of the principal that applied the migration.
Its script gives every principal that reads or writes `repos` `SELECT` on it
and nothing else: no principal may insert, update or delete, and a row goes
with its blob through the foreign key. The column 0202 adds to `repo_blobs`
needs no grant.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0202.sql
```

Without it the orphan chunk cleanup fails on every repository that has a
document (the log says `chunk cleanup failed: ... permission denied for table
blob_rewrites`) and removes and reports nothing; every request works.

Migration 0206 creates two tables, `identity_groups` and
`identity_group_members`: the groups of an Enterprise's identity provider and
who is in them. Its script gives a principal that writes `repos` read, insert,
update and delete rights on both (the identity provider deletes groups and
members), and a principal that only reads `repos` (the MCP server's) nothing:
access is decided by the memberships. The API checks these rights at start and refuses to
start without them, naming this script: deleting a provisioned identity takes
it out of its groups.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0206.sql
```

Migration 0207 creates five tables: what the groups give access to, and what
their changes did. Its script gives the same rights to the same principals on
all five. The API checks them at start too: every change of an organization's or
a team's members marks the membership a group gave.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0207.sql
```

Migration 0208 creates the archive of deletions. Its script lets a principal
that writes `repos` execute the functions that archive, restore and end a
deletion, and gives it read, insert, update and delete rights on
`deletion_emails`. It gives nobody a right on `deletions`,
`deletion_subjects` and `deletion_records`: the archive holds members and
sealed secrets, and only the functions reach it. The two functions that rotate
the key of those secrets stay with the migration principal, which runs
`cxt-admin identity-keys`. The API checks these rights at start.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0208.sql
```

Migration 0209 creates two tables: what became of the e-mails the provider
accepted, and a queue of notices. Its script gives a principal that writes
`repos` read, insert, update and delete rights on both, and a principal that
only reads `repos` nothing. The API checks these rights at start.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0209.sql
```

Migration 0210 creates three tables, `search_packs`, `search_pack_groups` and
`search_repositories`. Its script gives a principal that writes `repos` read,
insert and update rights on them and delete on `search_packs` (packs are put
together and replaced, and their groups go with them), and a principal that
only reads `repos` (the MCP server's) `SELECT` on all three.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0210.sql
```

Without it nothing fails: the session search answers as before 0210, the API
does not fill the tables, and each server's log says so once and names this
script. Rights are read when a server starts, so run it before starting them.

Both also call `pg_control_system()`, to tell stored row versions of this
database server from those of another. PostgreSQL lets everyone execute it. On
a server where that was revoked they do without the tables in the same way, and
the log names the function. No script can give the right back but one that a
superuser runs. To see it, as the server's account:

```sql
SELECT has_function_privilege('pg_control_system()', 'EXECUTE');
```

Migration 0211 creates one table: the plans that deletions paused. Its script
gives a principal that writes `repos` read, insert and update rights on it, and
a principal that only reads `repos` nothing. The API checks these rights at
start.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0211.sql
```

Migration 0212 creates one table: who left an organization that GitHub teams
give access to. Its script gives a principal that writes `repos` read, insert,
update and delete rights on it, and a principal that only reads `repos`
nothing. The API checks these rights at start.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0212.sql
```

Migration 0213 creates one table: how reading the GitHub teams of an
organization goes. Its script gives a principal that writes `repos` read,
insert, update and delete rights on it, and a principal that only reads `repos`
nothing. The API checks these rights at start.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0213.sql
```

Migration 0214 creates one function, which erases the audit log of an
organization or enterprise a year after it was deleted for good. Its script
lets a principal that writes `repos` execute it, and gives a principal that
only reads `repos` nothing. Nobody gets the right to delete audit events
otherwise. The API checks this right at start.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0214.sql
```

Migration 0216 creates two tables: what people answered when they started a
free trial, and their consent to advertising by e-mail. Its script gives a
principal that writes `repos` read, insert, update and delete rights on them,
and a principal that only reads `repos` nothing. The API does not start without
these rights, whether trials are open or not.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0216.sql
```

Migration 0217 creates one table: who shows teammates, in which repository, what
is said in their sessions before it is pushed. Its script gives a principal that
writes `repos` read, insert, update and delete rights on it, and a principal
that only reads `repos` the read right: the MCP server decides with it what a
teammate reads. Neither the API nor MCP starts without these rights.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0217.sql
```

One script comes without a migration: `schemas/db/runtime_rights/0062.sql` lets
a principal that writes `repos` delete from `github_identities`. Run it before
the release in which a person can unlink their GitHub account; without it only
that fails.

```sh
psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0062.sql
```

## Operator image and invocation

`deploy/Dockerfile.migrate` builds only the PostgreSQL-tagged `cxt-admin` executable
using the same pinned Go builder and distroless runtime as `deploy/Dockerfile`.
It bundles the repository's exact `schemas/db/migrations/` directory at
`/app/migrations` and runs as `nonroot:nonroot`. It contains no server or worker
executable, exposes no port, and starts no listener or background worker. There
are no credential build arguments or embedded database credentials.

Build context must be the source repository root, not `deploy/` or `backend/`:

```sh
docker build -f deploy/Dockerfile.migrate -t cxt-admin:reviewed-release .
```

This is an operator instruction, not evidence of a successful build. Prepare and
review artifacts separately from the offline database window. Use an immutable
image reference for the approved release, supplied as `CXT_MIGRATE_IMAGE`, and
inject `CXT_POSTGRES_DSN` privately at execution time. Do not put credentials in
image layers, build arguments, command-line DSN literals, or source control. Do
not replace the bundled migrations with a host directory or another release's
bundle.

The entrypoint is `[/app/cxt-admin, migrate]`. With no arguments it is check-only:

```sh
docker run --rm --read-only --env CXT_POSTGRES_DSN "$CXT_MIGRATE_IMAGE"
```

Application requires the explicit operator flag:

```sh
docker run --rm --read-only --env CXT_POSTGRES_DSN "$CXT_MIGRATE_IMAGE" --apply
```

Do not append another `migrate` subcommand: it is already in the entrypoint. The
image sets `CXT_MIGRATIONS_DIR=/app/migrations`; changing that directory does not
authorize runtime application. Check-only on a fresh or not-yet-upgraded database
must fail rather than initialize it. Reviewed apply may advance valid history
with missing migrations through the existing guarded owner path; it is not a way
to accept unknown versions, rewritten files, or blank/mismatched checksums.

## Offline deployment sequence

Offline means application traffic and background processing are stopped; the
authorized operator still needs controlled database connectivity. This procedure
does not provision a database, database roles, a cloud service, or a deployment.

1. Review the exact SQL bundle, ownership/accounting changes, compatible API/MCP/
   worker artifacts, credentials, and recovery plan. Keep their migration bundles
   identical. Arrange explicit operator approval; do not attach apply to service
   startup, a Render `preDeploy` command, or an automatically activated job.
2. Drain and stop **all** API, MCP, and worker processes that can reach the
   database, including old replicas and unmanaged binaries. Let in-flight work
   finish under the existing lease rules; do not bypass leases or authority
   checks. Prevent supervisors from restarting old processes during the window.
3. Take a recoverable backup of the quiesced database and preserve the required
   role/ownership configuration and matching release artifacts. Confirm the
   restore plan before applying. The advisory lock coordinates migrations, not
   arbitrary application traffic, so it does not replace draining.
4. With the reviewed privileged migration principal injected as
   `CXT_POSTGRES_DSN`, run the approved image with `--apply`. Inspect completion
   and retain its outcome without credentials. Stop on any error or uncertain
   outcome; do not start services or rewrite history to force progress. Existing
   per-migration transactions do not make the entire bundle one atomic operation.
   Then, with the same principal, give the runtime principals their rights on
   the tables this release creates, as
   [Rights on the tables of this release](#rights-on-the-tables-of-this-release)
   describes.
5. Run the same image without arguments to check the complete result, including
   the ownership receipt and accounting boundary. Then check with the intended
   runtime DML principal(s) to confirm they can verify without owner privileges.
   Require success before starting production roots. Do not cure a permission
   failure by giving runtime processes the operator credential.
6. Start only the reviewed compatible API, MCP, and worker artifacts with runtime
   credentials, as a matching control cohort for bounded profiles. Every
   PostgreSQL root must pass its own verify-only startup before resuming its
   normal work. Observe readiness and useful operations across all roles before
   resuming traffic; keep migration credentials out of these environments.
   Check which release each service runs once it is back: a platform that
   resumes a stopped service can bring it back on the image it ran before (see
   step 7 of [Upgrading to 0172](#upgrading-to-0172)).

Uncontrolled old binaries continuing to run against the migrated database remain
unproven. A successful new startup check does not validate old-process behavior,
rolling upgrades, or arbitrary mixed-version operation.

### Upgrading to 0171

A database that already holds 0170 needs only 0171, but 0171 destroys data
(see [Current release catalog](#current-release-catalog)) and the two releases
do not share a database:

- A server of the previous release does not start on a database with 0171.
  Its startup check says `database contains migration
  "0171_drop_capture_leftovers.sql" absent from this image`. One that is still
  running when 0171 is applied keeps serving only until it restarts, and a free
  Render instance restarts after 15 minutes without traffic.
- A server of this release does not start before 0171 is applied. Its startup
  check says `migration "0171_drop_capture_leftovers.sql" is not applied`.
- The operator image of the previous release cannot apply 0171: its compiled
  catalog refuses the 171-file bundle. Use the operator image of this release.

So the only order is: stop the previous release, take a backup, apply 0171,
then start this release. There is no rolling upgrade. In the sequence above:

1. Build the operator image of this release and the API and MCP images of this
   release before the window.
2. Stop the API, MCP and worker of the previous release and keep them stopped.
3. Take a backup of the whole database, with its owners and rights, for
   example `pg_dump --format=custom --file=before-0171.dump "$CXT_POSTGRES_DSN"`,
   and check that it reads back (`pg_restore --list before-0171.dump`).
4. Apply with the operator image of this release:
   `docker run --rm --read-only --env CXT_POSTGRES_DSN "$CXT_MIGRATE_IMAGE" --apply`
   prints `{"mode":"apply","applied":1,"verified":true}`. 0171 creates no table:
   there are no new runtime rights to give.
5. Check without `--apply`, as the operator and as each runtime principal; it
   prints `{"mode":"check","applied":0,"verified":true}`.
6. Start the API, MCP and worker of this release. Each logs `schema: verified`.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0171_drop_capture_leftovers.sql';
SELECT to_regclass('public.snapshots'), to_regclass('public.settings_objects'),
       to_regclass('public.repository_catalog_changes');   -- all three are NULL
SELECT count(*) FROM storage_usage_objects WHERE object_key LIKE 'settings:%';  -- 0
```

Then open the Sessions tab of a repository and read a session: what the server
serves comes from tables that stay.

0171 cannot be undone from the database: the dropped rows are not kept
anywhere else. To go back, stop this release, restore the backup of step 3
into an empty database, keeping its owners and rights (a restore with
`--no-acl` loses the revoked rights of the accounting functions, and startup
verification then refuses the database), and rotate the epoch of every
restored repository before anything serves it, as
[catalog restore](CATALOG_SYNC.md#maintenance-and-restore) requires. As the
operator, in one transaction:

```sql
BEGIN;
SELECT cxt_reset_catalog(id) FROM repos ORDER BY id;
COMMIT;
```

Then point the previous release at it and start it. What was written after the
backup is lost.

### Upgrading to 0172

A database that holds 0171 needs only 0172. It adds a table and a column and
destroys nothing, but the two releases still do not share a database:

- A server of the previous release does not start on a database with 0172:
  `database contains migration "0172_anchored_session_usage.sql" absent from
  this image`. One that is still running when 0172 is applied keeps serving
  until it restarts; it never reads the new table.
- A server of this release does not start before 0172 is applied:
  `migration "0172_anchored_session_usage.sql" is not applied`.
- The operator image of the previous release cannot apply 0172: its compiled
  catalog refuses the 172-file bundle.

So, in a window:

1. Build the operator image and the API and MCP images of this release before
   the window, and keep automatic deploys of both services off.
2. Stop the API, MCP and worker of the previous release.
3. Take a backup of the whole database, with its owners and rights, and check
   that it reads back (`pg_restore --list`). 0172 destroys nothing, but the
   backup is the only way back (see below).
4. Apply with the operator image of this release: `--apply` prints
   `{"mode":"apply","applied":1,"verified":true}`.
5. Give the runtime principals their rights on the new table:
   `psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0172.sql`.
   Its `NOTICE` lines name each principal.
6. Check without `--apply`, as the operator and as each runtime principal.
7. Start the API, MCP and worker of this release. Each logs `schema: verified`.
   On Render, after resuming `cxthub-api` and `cxthub-mcp`, check that each
   started a new deploy of this release: resuming a suspended service can bring
   it back on the image it last ran. On 2026-12-01 `cxthub-mcp` resumed on its
   previous image, whose startup check refused the database (`database contains
   migration "0172_anchored_session_usage.sql" absent from this image`), and it
   had to be deployed by hand. If `cxthub-mcp` shows no new deploy after it is
   resumed, deploy it by hand to the same mirror commit as `cxthub-api`: the
   commit of its mirror exported from the same source commit (see
   [repository distribution](REPOSITORY_DISTRIBUTION.md)).

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0172_anchored_session_usage.sql';
SELECT grantee, string_agg(privilege_type, ', ' ORDER BY privilege_type)
  FROM information_schema.role_table_grants
 WHERE table_name = 'anchored_session_usage' GROUP BY grantee;
SELECT count(*), bool_and(show_token_activity) FROM users;   -- every user shown
```

Then open a profile page: `GET /api/v1/public/users/<handle>/token-activity`
answers 200 with empty days until a cxt that sends usage uploads.

0172 is not undone by editing the migration history. Since it only adds, a
fault in this release is fixed forward. If the previous release must run
again, stop this release, restore the backup of step 3 into an empty database
with its owners and rights, rotate the epoch of every restored repository as
for [Upgrading to 0171](#upgrading-to-0171), and start the previous release
against it. What was written after the backup is lost; the usage comes back
when each cxt uploads its sessions again.

### Upgrading to 0217

It is for people who [show teammates what is not pushed
yet](ARCHITECTURE.md#showing-teammates-what-is-not-pushed). It creates one empty
table, `rest_shares`, one index, and six triggers with their functions. Five end
a person's choice when the repository becomes public, is archived, deleted or
moved, and when the person leaves it, its organization or a team. The sixth then
moves the mark that open pages follow, so that what is closed leaves them within
seconds. It also adds
`clock_ahead_ns` to `anchored_sessions`: by how much the clock behind a session's
times was seen to run ahead, which the server fills in from then on. No row is
read or changed. `repositories`, `memberships`, `organization_memberships`,
`team_memberships` and `team_repository_grants` are locked against writes, and
`anchored_sessions` against reads too, for the moment it takes. `lock_timeout` is 5 s, after which it stops and
changes nothing.

After `--apply`, run `schemas/db/runtime_rights/0217.sql` as the migration
principal, check without `--apply`, and start this release's API, MCP and
workers. **Without the rights step neither the API nor MCP starts**; each names
the rights it lacks. A server of a release before 0217 refuses to start once it is
applied (`schema mismatch`); prefer to fix forward. Nobody has it on until they
turn it on, so the first start of this release shows nobody anything new.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0217_rest_shares.sql';
SELECT count(*) FROM pg_trigger WHERE tgname LIKE '%rest_shares%';  -- 6
SELECT count(*) FROM rest_shares;  -- 0 right after it
SELECT r.rolname, has_table_privilege(r.oid, 'public.rest_shares', 'SELECT') AS reads,  -- true for the API's account and for MCP's
       has_table_privilege(r.oid, 'public.rest_shares', 'DELETE') AS writes            -- true for the API's account, false for MCP's
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0216

It is for free trials of the paid plans. It
creates two empty tables, `billing_trial_answers` and `marketing_consents`, and
two unique indexes on `billing_subscriptions`: one trial for each repository,
space or enterprise, and one of each plan for each account. No row is changed.
`billing_subscriptions` is locked against writes while its indexes are built,
which takes milliseconds: it holds one row for each subscription or grant there
ever was. `lock_timeout` is 5 s, after which it stops and changes nothing.

A database that holds 0214 applies 0215 and 0216 in one window. After
`--apply`, run `schemas/db/runtime_rights/0216.sql` as the migration principal,
check without `--apply`, and start this release's API, MCP and workers. MCP
needs no new right. **Without the rights step the API does not start** and names
the rights it lacks. The first release with 0216 did start without them and did
not mention it, so a database that holds 0216 already is checked with the
queries below before it gets this release. A server of a release before 0216
refuses to start once it is applied (`schema mismatch`); prefer to fix forward.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0216_billing_trials.sql';
SELECT count(*) FROM pg_indexes WHERE indexname LIKE 'billing_subscriptions_one_trial_per_%';  -- 2
SELECT (SELECT count(*) FROM billing_trial_answers) + (SELECT count(*) FROM marketing_consents);  -- 0 right after it
SELECT r.rolname, has_table_privilege(r.oid, 'public.billing_trial_answers', 'DELETE') AND has_table_privilege(r.oid, 'public.marketing_consents', 'DELETE')  -- true for the API's account, false for MCP's
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0215

What is deleted for good keeps its row, because billing rows and audit logs
point at it. With 0215 that row keeps the identifiers, the dates and who
created, owned and deleted it, but no display name, no logo, no policies of an
enterprise and no settings of a repository: its visibility becomes `private`,
the rest their defaults. It creates `cxt_blank_final_names`, replaces
`cxt_finish_deletion`, which calls it, and blanks what was deleted for good
before. What waits for a restore, or was restored, keeps everything. It locks
only the rows it changes, and the storage account of a repository that was
public, whose usage is counted once more.

It has no rights script: the API may execute `cxt_finish_deletion` since 0208,
and nobody else needs the new function. After `--apply`, check without
`--apply` and start this release's API, MCP and workers. A server of the
previous release refuses to start once 0215 is applied (`schema mismatch`);
prefer to fix forward. To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0215_blank_deleted_names.sql';
SELECT (SELECT count(*) FROM repositories WHERE purged_at IS NOT NULL AND name <> '')
     + (SELECT count(*) FROM deletions d JOIN deletion_subjects s ON s.deletion_id = d.id JOIN organizations o ON s.kind = 'organization' AND o.id = s.subject_id WHERE d.state = 'final' AND o.name <> '')
     + (SELECT count(*) FROM deletions d JOIN deletion_subjects s ON s.deletion_id = d.id JOIN enterprises e ON s.kind = 'enterprise' AND e.id = s.subject_id WHERE d.state = 'final' AND e.record ->> 'name' <> '');  -- 0
```

### Upgrading to 0214

With it the audit log of an organization or enterprise goes [one year after it
was deleted for good](REPOSITORY_ORGANIZATIONS.md#deleting-and-restoring). It
creates one function, `cxt_erase_final_audit`, and reads, changes and locks no
table. The year is part of the function, so the API's account can erase nothing
sooner.

After `--apply`, run `schemas/db/runtime_rights/0214.sql` as the migration
principal, check without `--apply`, and start this release's API, MCP and
workers. **Without the rights step the API does not start** and names the
script. MCP needs no new right. A server of the previous release refuses to
start once 0214 is applied (`schema mismatch`); prefer to fix forward.

The API's maintenance of deleted repositories does the rest, once a minute and
at most 20 batches of 500 events of each log. It logs `deleted organizations
and enterprises: erased N audit event(s), a year after they were deleted for
good`, without naming them. What it erased comes back only from a backup. Until
the first deletion for good is a year old it erases nothing. To see that it
worked, and what it will erase, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0214_deleted_audit_retention.sql';
SELECT r.rolname, has_function_privilege(r.oid, 'public.cxt_erase_final_audit(integer)', 'EXECUTE')  -- true for the API's account, false for MCP's
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
SELECT kind, state_at + interval '1 year' AS erased_from FROM deletions WHERE state = 'final' AND kind <> 'repository' ORDER BY state_at LIMIT 10;
```

### Upgrading to 0213

With it an owner can map a [GitHub team](GITHUB_CONNECTIONS.md#4-team-connections--implemented)
to an organization. It creates one empty table, `identity_group_sources`: for
each organization with a mapped GitHub team, when its teams were read, when
they are read next, and since when they cannot be read. It replaces
`cxt_finish_deletion` once more, so that this row goes with an organization
deleted for good. It reads no table; the foreign key takes a `SHARE ROW
EXCLUSIVE` lock on `organizations` for milliseconds. `lock_timeout` is 5 s,
after which it stops and changes nothing.

A database that holds 0211 applies 0212 and 0213 in one window. After
`--apply`, run `schemas/db/runtime_rights/0212.sql` and then
`schemas/db/runtime_rights/0213.sql` as the migration principal, check without
`--apply`, and start this release's API, MCP and workers. **Without the rights
step the API does not start** and names the scripts. MCP needs no new right. A
server of the previous release refuses to start once 0213 is applied (`schema
mismatch`); prefer to fix forward.

Nobody's access changes until an owner maps a GitHub team. That needs the
GitHub App, with the organization permission **Members: read** and its events
([setup](GITHUB_CONNECTIONS.md)); without the App nothing is read. The API then
reads the mapped teams of each organization every five minutes, a few requests
each time, and at once after a webhook. Watch its log for `GitHub teams:`.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0213_github_group_sources.sql';
SELECT count(*) FROM identity_group_sources;  -- 0
SELECT r.rolname, has_table_privilege(r.oid, 'public.identity_group_sources', 'DELETE')  -- true for the API's account, false for MCP's
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0212

It prepares the tables of [groups that give
access](ENTERPRISE_IDENTITY.md#what-a-group-gives-access-to) for GitHub teams.
It creates one empty table, `identity_group_leavers`: who left an organization
by themselves, so that its GitHub teams do not add them again. Each row of
`identity_group_changes` gets a `source`, which is `scim` for what is there,
and `cxt_finish_deletion` is replaced: an organization deleted for good takes
its GitHub teams, their changes and that list with it. A restore leaves the
list as it is. Nobody's access changes.

The table's foreign keys take a `SHARE ROW EXCLUSIVE` lock on `organizations`
and `users`, and `identity_group_changes`, which holds the changes of 30 days,
is locked while its rows are read once. That takes milliseconds;
`lock_timeout` is 5 s, after which it stops and changes nothing.

After `--apply`, run `schemas/db/runtime_rights/0212.sql` as the migration
principal, check without `--apply`, and start this release's API, MCP and
workers. **Without the rights step the API does not start** and names the
script. MCP needs no new right, and nothing has to be configured. A server of
the previous release refuses to start once 0212 is applied (`schema
mismatch`); prefer to fix forward.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0212_github_groups.sql';
SELECT count(*) FROM identity_group_changes WHERE source <> 'scim';  -- 0
SELECT r.rolname, has_table_privilege(r.oid, 'public.identity_group_leavers', 'DELETE')  -- true for the API's account, false for MCP's
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0211

It creates one empty table, `billing_pauses`: each paid plan that a deletion
stopped, from before PayPal is asked until nothing is left to do about it. It
adds a trigger to `deletions`, for which it takes a `SHARE ROW EXCLUSIVE` lock,
and replaces `cxt_next_final_repository` and `cxt_finish_deletion`: the content
of what is deleted for good stays until its payments are cancelled. It reads no
table and takes milliseconds at any size; `lock_timeout` is 5 s, after which it
stops and changes nothing.

From this release on a deletion suspends the payments at PayPal instead of
cancelling them, and a restore within the period paid for lets the plan and its
payments go on ([Deleting and
restoring](REPOSITORY_ORGANIZATIONS.md#deleting-and-restoring)). What was
deleted before has no row: its plans were cancelled, and it comes back without
them.

After `--apply`, run `schemas/db/runtime_rights/0211.sql` as the migration
principal, check without `--apply`, and start this release's API, MCP and
workers. **Without the rights step the API does not start** and names the
script. MCP needs no new right, and nothing has to be configured. A server of
the previous release refuses to start once 0211 is applied (`schema
mismatch`); prefer to fix forward. Payments suspended at PayPal stay suspended
while the API is stopped: nothing is charged for what is deleted.

The API's worker looks every minute at what is due and tries again what PayPal
did not take, after a minute at first and then up to every hour. It writes
`billing: operator alert:` lines when PayPal has not taken something for about
an hour (then daily), when a restored plan's period ended and PayPal has not
said whether its payments go on (it keeps the plan and asks for 72 hours, then
cancels), when a restored plan's payments could not go on before the next one
was due (it cancels them: from an hour before that date it never activates
them, because PayPal skips a payment that falls due while it is suspended, and
the plan would go on unpaid), when something deleted was active at PayPal, when
PayPal reports a payment of something deleted, and when PayPal would
charge a restored plan before the period paid for ends. In the last case it
suspends the payments again and waits for a decision, repeating the line daily;
without one it cancels when the period ends:

```sh
cxt-admin billing-pause --list
cxt-admin billing-pause --id bps_... --activate --apply   # take the date PayPal gives
cxt-admin billing-pause --id bps_... --cancel --apply     # end the payments
```

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0211_billing_pauses.sql';
SELECT count(*) FROM billing_pauses;  -- 0
SELECT r.rolname, has_table_privilege(r.oid, 'public.billing_pauses', 'UPDATE')  -- true for the API's account, false for MCP's
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0210

The session search finds every message that holds a query anywhere in it, also
inside a word. Until 0210 it asked the trigram index of all texts of the
server for that, which took a small database (a tenth of a CPU) up to several
seconds. 0210 adds the tables of an index made for this search
([Session search](ARCHITECTURE.md#session-search)):

- `search_packs` and `search_pack_groups`: the words of a repository's current
  conversations, each once, with the messages that hold it;
- `search_repositories`: how far each repository is indexed, and its session
  reports as a search reads them, for a server that has just started.

The migration creates them empty, with a trigger on `repositories` and foreign
keys to `repos` (a short `SHARE ROW EXCLUSIVE` lock on each, bounded by
`lock_timeout`, 5 s). It reads and writes no row. In order, in the maintenance
window with every API, MCP and worker process stopped (the offline sequence
above):

1. Take the backup the offline sequence requires, and delete it within 30 days
   as [0208](#upgrading-to-0208) says.
2. Apply the migrations with this release's operator image
   (`cxt-admin migrate --apply`, as the migration principal).
3. Run `schemas/db/runtime_rights/0210.sql` as the migration principal (or the
   rights job, which runs every script).
4. Start this release's API, MCP and worker. Each verifies the whole
   catalog, and a server of the previous release refuses the database.

The process that runs the background maintenance then fills the tables
(`search-packs`): one repository after another, in pieces, resting four times
as long as each piece took. Nothing needs to be started or configured, and a
restart goes on where it stopped. In a test with 227,000 messages in 2,700
sessions, on a tenth of a CPU for the database, it took under two minutes and
7 seconds of database CPU. Until a conversation is indexed, a search looks in
it as before. The log has a line for each repository it indexed
(`search packs: repository ...: ... documents of ... events in ... packs`).

Expect about 45 MB of disk for each 100,000 messages of current conversations
(15 MB in 0.6.0 and before), and about 2 KB for each session. To see how far it is:

```sql
SELECT count(*) AS packs, sum(events) AS messages,
       pg_size_pretty(pg_total_relation_size('search_packs')
         + pg_total_relation_size('search_pack_groups')
         + pg_total_relation_size('search_repositories')) AS size
FROM search_packs;
```

The rows of a repository are deleted with it, in the transaction that deletes
it, and are not kept while its deletion can still be undone; a restored
repository is indexed again within minutes. Words that only a replaced or
removed session held stay in the tables for up to about six hours. No reader is
shown them: a search decides on the stored report what the reader may see, and
shows text only from a document the repository still holds.

If the tables should ever be suspected, empty them as the migration principal
and the API fills them again, while searches go on as before 0210:

```sql
BEGIN;
DELETE FROM search_packs;
DELETE FROM search_repositories;
COMMIT;
```

0210 is not undone by editing the migration history. Since it only adds, a
fault in this release is fixed forward. If the previous release must run
again, restore the backup of step 1 as for earlier releases.

### Upgrading to 0209

A database that holds 0208 needs only 0209; one that holds 0207 applies both in
the same window. It creates two empty tables:

- `email_outcomes`: what the provider says became of an e-mail it accepted
  (delivered, bounced, complained, suppressed or failed), by the provider's ID.
  No address.
- `notice_emails`: the queue of the e-mails that an audit sink was suspended
  and that a change of a group ended many people's access. Until now each was
  sent once, and lost when the provider refused it.

It also adds five columns with constant defaults to `deletion_emails`, which
takes its `ACCESS EXCLUSIVE` lock without rewriting it. It reads no table that
grows with the content and takes milliseconds at any size; `lock_timeout` is
5 s, after which it stops and changes nothing.

The last notice of a deletion now counts only if the provider did not tell that
it failed to arrive. An address that refused it gets no other; a corrected one
does at once. A notice that never went out is sent again after 30 days (7
before).

The window is the one for [0208](#upgrading-to-0208): apply
(`{"mode":"apply","applied":1,"verified":true}` from 0208, `"applied":2` from
0207), run `schemas/db/runtime_rights/0209.sql` as the migration principal
(after 0208's), check without `--apply`, and start this release's API, MCP and
workers. **Without the rights step the API does not start** and names the
script. MCP needs no new right. Nothing has to be configured:
`RESEND_WEBHOOK_SECRET` is optional and can come later, see [What became of an
e-mail](INSTALLATION.md#what-became-of-an-e-mail).

A server of the previous release refuses to start once 0209 is applied
(`schema mismatch`), so going back means restoring the backup taken before
`--apply`; prefer to fix forward. To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0209_email_outcomes.sql';
SELECT (SELECT count(*) FROM email_outcomes), (SELECT count(*) FROM notice_emails);  -- 0, 0
SELECT r.rolname, has_table_privilege(r.oid, 'public.email_outcomes', 'INSERT'),
       has_table_privilege(r.oid, 'public.notice_emails', 'DELETE')  -- true twice for the API's account, false for MCP's
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0208

A database that holds 0207 needs only 0208. From this release whoever could
delete a repository, organization or enterprise can restore it
(`GET /api/v1/deletions`), and nothing is deleted for good three months after a
deletion any more: somebody decides it, or a year passes. What that means for
people is in [Deleting and
restoring](REPOSITORY_ORGANIZATIONS.md#deleting-and-restoring).

**Apply it less than three months after the release that began to keep deleted
content (0196, "Changed") was deployed.** That release deletes the content for
good after three months by itself; the API of this release does not.

The migration creates four tables and the functions of the rights step, adds
`repositories.storage_waived` (false for every row that exists), and
replaces the view `storage_source_objects` and the function
`cxt_storage_refresh_key`, so that a waived repository is not counted. It drops
the foreign keys from `organization_audit_events` to the account that acted,
because the operator and the end of the year act too, and no account did. It
then lists every deletion of an earlier release whose content is still there,
marked `bare`: its members and settings were not kept, so the account that
deleted it can restore it, as its owner; the creator of a repository comes back
with it. For a repository, the live owners of its organization, or the user of
its personal space, can too, and they get the e-mails. Only a deletion that
nobody who can decide is left for ends its year without a notice. `ALTER TABLE`
takes the
`ACCESS EXCLUSIVE` lock of `repositories`, `organization_audit_events` and
`users` (whose foreign key goes) without rewriting them; `lock_timeout` is 5 s.

The window is the one for [0206](#upgrading-to-0206): apply, run
`schemas/db/runtime_rights/0208.sql` as the migration principal, check without
`--apply`, and start this release's API, MCP and workers. **Without the rights
step the API does not start** and names the script. Nothing new is configured.
Its owners are told by e-mail through the provider of invitation e-mails
(`RESEND_API_KEY`). **Without a provider nothing is deleted for good by
itself**: the API logs once a day `deletions: del_... is not deleted for good
by itself: ...`.

**Backups.** What is deleted for good must be gone from backups at the latest
30 days later. Delete every backup taken by hand for a maintenance window,
this one included, within 30 days, and keep the provider's retention at or
under 30 days.

**Deleting earlier, on request.** Nobody can do this in the product. After an
online meeting that confirmed who is asking, that they own what was deleted,
and that no other owner objects, the operator runs, as the migration
principal:

```sh
cxt-admin deletion --list
cxt-admin deletion --id del_...
cxt-admin deletion --id del_... --confirm NAME --meeting 2026-12-31 --asked-by u_... --apply
```

The second command prints what the third deletes for good. The account that
asked must be one that could decide itself. A legal hold refuses it;
`--release-holds` with the same arguments releases the holds of an enterprise
nobody owns any more, and deletes nothing. The audit log says that the
operator did it, who asked and the day of the meeting.

**The archive in later migrations.** `deletion_records` holds rows as JSON, by
table and column name, and a restore inserts them again. A migration that
renames or drops a column of an archived table, or adds one without a default
that must not be NULL, changes `deletion_records` in the same way. A test
fails for every new table that belongs to a repository, organization or
enterprise until it is decided what a deletion does with it.

A server of the previous release refuses to start once 0208 is applied
(`schema mismatch`), so going back means restoring the backup taken before
`--apply`; prefer to fix forward. To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0208_deletion_restore.sql';
SELECT state, bare, count(*) FROM deletions GROUP BY 1, 2;
SELECT r.rolname, has_function_privilege(r.oid, 'public.cxt_read_deletion(text)', 'EXECUTE'),
       has_table_privilege(r.oid, 'public.deletion_records', 'SELECT')  -- true, then false
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0207

A database that holds 0206 needs only 0207; one that holds 0205 applies both in
the same window. It adds five empty tables for [groups that give
access](ENTERPRISE_IDENTITY.md#what-a-group-gives-access-to) and an index of the
owners in `organization_memberships`, and changes no row.

The tables' foreign keys take a `SHARE ROW EXCLUSIVE` lock on `enterprises`,
`organizations`, `organization_memberships`, `team_memberships` and `users`
until the migration commits: reads go on, writes to those tables wait.
It waits at most 5 s for a lock (`lock_timeout`) and otherwise stops and
changes nothing. Only the index reads existing rows, once for every
organization member.

The window is the one for [0206](#upgrading-to-0206), and one window serves
both: apply (`{"mode":"apply","applied":2,"verified":true}` from 0205), run
`schemas/db/runtime_rights/0206.sql` and then
`schemas/db/runtime_rights/0207.sql` as the migration principal, check without
`--apply`, and start this release's API, MCP and workers. **Without the rights
step the API does not start**: it stops with `the API's database account lacks
SELECT on identity_group_mappings, ...` and names both scripts. MCP needs no
new right. Nothing new is configured, and nobody's access changes until an
owner maps a group.

A server of the previous release refuses to start once 0207 is applied
(`schema mismatch`), so going back means restoring the backup taken before
`--apply`; prefer to fix forward. One that is still running would keep
serving, but it must not: a role it changes by hand would not be marked, and a
person it adds to an organization by hand could later lose the membership with
their group. The offline sequence rules that state out.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0207_identity_group_access.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.identity_group_mappings', 'SELECT'),
       has_table_privilege(r.oid, 'public.identity_group_pending', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0206

A database that holds 0205 needs only 0206. It adds two empty tables,
`identity_groups` and `identity_group_members`, for [SCIM
Groups](ENTERPRISE_IDENTITY.md#scim-groups), and changes no row. The tables'
foreign keys take a `SHARE ROW EXCLUSIVE` lock on `enterprises` and
`organizations` until the migration commits: reads go on, and a write to one
of those two tables waits. The migration waits at most 5 s for that lock
(`lock_timeout`) and otherwise stops and changes nothing; it reads no existing
row, so it takes the same few milliseconds at any database size.

The window is the one for [0200](#upgrading-to-0200) with this release's
rights step: stop the API, MCP and workers of the previous release, take the
backup the offline sequence requires, apply with the operator image of this
release (`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0206.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and start this
release's API, MCP and workers. **Without the rights step the API of this
release does not start**: it stops with `the API's database account lacks
SELECT on identity_groups, ...: run schemas/db/runtime_rights/0206.sql`. Run
the script, then start the API again. MCP needs no new right. Nothing new is
configured.

A server of the previous release refuses to start once 0206 is applied (the
database holds a migration its image does not know: `schema mismatch`), so
going back means restoring the backup taken before `--apply`; prefer to fix
forward. One that is still running does not use the two tables and would keep
serving until it restarts, but that is the mixed-version state the offline
sequence rules out. What it would do wrong: an identity it deletes stays named
in its groups.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0206_identity_groups.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.identity_groups', 'SELECT'),
       has_table_privilege(r.oid, 'public.identity_group_members', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

### Upgrading to 0205

A database that holds 0204 needs only 0205. cxt sends the name of the computer
it runs on (the machine label) with each session, worktree list and collector
report, and that name often holds its owner's real name. From this release the
server tells it to other readers only while its uploader's new account setting
**Show my computer's name on my sessions** is on. It is off by default. Other
readers are told a keyed identifier instead (`computer-`, the computer's
number and a dash, and 12 hexadecimal digits made with the uploader's
`computer_key`), which the web app shows as "alex's computer" or "alex's
computer 2". A collector's `id` is keyed the same way. What 0205 does:

- `users.show_computer_name BOOLEAN NOT NULL DEFAULT false`: every existing
  person starts hidden, which is the new default;
- `users.computer_key UUID NOT NULL DEFAULT gen_random_uuid()`: each existing
  row is given its own random key. The default is volatile, so `ALTER TABLE`
  rewrites `users` once under an `ACCESS EXCLUSIVE` lock bounded by
  `lock_timeout` (5 s). To estimate it beforehand:
  `SELECT pg_size_pretty(pg_total_relation_size('users')), count(*) FROM users;`
- `users.computer_numbers JSONB NOT NULL DEFAULT '{}'`: for each person, the
  keyed digest of each computer (never its name) and its number, 1 for the
  first one the server saw. The migration numbers the computers already
  known, in the order of the first session uploaded from each and the first
  report of each collector (cloud sessions are not counted), with
  `hmac()` of `pgcrypto`, which `0001` installs. It reads `anchored_sessions`
  and `reported_collectors` once, under the same lock. The server numbers a
  new computer when it is first uploaded from, and never renumbers one.

No stored report, worktree list, collector, name or audit entry is changed:
the setting applies when the data is read. It needs no runtime rights script,
because rights on `users` are given on the whole table. In order, in the
maintenance window with every API, MCP and worker process stopped (the
offline sequence above):

1. Take the backup the offline sequence requires.
2. Apply the migrations with this release's operator image
   (`cxt-admin migrate --apply`, as the migration principal).
3. Start this release's API, MCP and worker. Each verifies the 204-file
   catalog, and a server of the previous release refuses the database.

The web app can go first. The new web app on an older server shows no
setting, because the server does not send `show_computer_name`, names people
by their username where the server sends no `uploader_display_name` or
`by_name`, and shows what the older server sends: no computer on another
person's session, and the collectors' names as before, until this release's
API is running. An older web app on this server shows the hidden identifier
(`computer-1-…`) where a name was, so do not leave the old web app in front of
this release's API.

An API, MCP or worker of the previous release refuses to start once 0205 is
applied (the database holds a migration its image does not know). One that is
already running keeps running until it restarts, but that is the unproven
mixed-version state the offline sequence rules out, and a platform restart
would then leave the service down. Stop them before step 1, as above.
Rolling back to the previous release's API after 0205 is therefore not a
redeploy: fix forward, or restore the backup of step 1 with the previous
release (see [Failure and rollback](#failure-and-rollback)). No cxt release is needed: every cxt keeps
sending the machine label. Collector IDs change once with this release, and a
web page left open over the deploy reads them again on its next refresh. To
check afterwards:

```sql
SELECT version FROM schema_migrations WHERE version = '0205_computer_name_setting.sql';
SELECT count(*), count(*) FILTER (WHERE show_computer_name), count(DISTINCT computer_key),
       count(*) FILTER (WHERE computer_numbers <> '{}') FROM users;
```

The second query shows every user, 0 shown, as many distinct keys as users,
and the number of people who uploaded from a computer.

0205 is not undone by editing the migration history. Since it only adds, a
fault in this release is fixed forward. If the previous release must run
again, restore the backup of step 1 as for earlier releases. The settings
people changed after the backup are lost.

### Upgrading to 0204

A database that holds 0203 needs only 0204. A public repository is free with
no storage limit; from 0204 it no longer counts toward its space's shared
storage either (Pro's 10 GiB a seat, or a plan the operator provisioned). What
0204 does:

- `storage_source_objects`, `cxt_storage_refresh_key` and
  `cxt_storage_document_change` leave out the repositories whose
  `visibility` is `public`; an object that a public and a private repository
  of one space both hold still counts once;
- `cxt_storage_recount` is 0185's `cxt_storage_move` with the ledger reason
  and the kind of write given, and `cxt_storage_move` calls it unchanged;
- the trigger `meter_repository_visibility` counts a space again, in the same
  transaction, when one of its repositories is made public or private, with
  one `visibility.changed` row in its ledger. It is written as a
  reconciliation, so the space's limit never refuses making a repository
  private (the GitHub sync must follow GitHub); a space past its limit after
  takes no upload that grows it until it holds less, as before;
- every measured space with a public repository is counted again once. Each
  reads what its space holds once, as the daily reconciliation does, under a
  lock on that space's account row only. To see which spaces beforehand:
  `SELECT count(DISTINCT w.owner_namespace_id) FROM repositories w JOIN storage_accounts a ON a.namespace_id=w.owner_namespace_id WHERE a.measured AND w.visibility='public';`

It needs no runtime rights script: the new functions are executable by every
account, as `cxt_storage_move` is, and write only what it writes. In order, in
the maintenance window with every API, MCP and worker process stopped (the
offline sequence above):

1. Take the backup the offline sequence requires.
2. Apply the migrations with this release's operator image
   (`cxt-admin migrate --apply`, as the migration principal).
3. Start this release's API, MCP and worker. Each verifies the 203-file
   catalog; one of the previous release refuses the database.

This release's server also stops holding a public repository's uploads to
its space's limit, shows a public repository's own count with no limit in its
settings, and keeps watching public repositories in the operator alert for
Free spaces from the repositories' own accounts. To check afterwards:

```sql
SELECT version FROM schema_migrations WHERE version = '0204_public_storage_out_of_space.sql';
SELECT count(*) FROM storage_accounts a
 WHERE a.current_bytes <> (SELECT coalesce(sum(bytes),0) FROM storage_usage_objects u WHERE u.namespace_id=a.namespace_id);
SELECT count(*) FROM storage_usage_ledger WHERE reason = 'visibility.changed' AND object_key LIKE 'migration:0204;%';
```

The second query shows 0; the third, how many spaces 0204 counted again.

### Upgrading to 0203

A database that holds 0202 needs only 0203. It lets a session report name a
commit linked by the files the session wrote (`holds-written-files`): cxt
links a commit that no session made, and that changed every file of the
repository a session's writing calls named since the session's last link, to
the end of that session's last such turn. A server from before 0203 refuses
such a report with `validation` ("names a commit without a full number or a
known rule"); cxt then sends the report without such links (see [cxt
segments](CLI.md#cxt-segments)). 0203 changes no row:

- the check `anchored_session_commits_rule_check` is dropped and added again
  with the three rules, `NOT VALID`, under a short `ACCESS EXCLUSIVE` lock on
  `anchored_session_commits` bounded by `lock_timeout` (5 s);
- `VALIDATE CONSTRAINT` then reads the table once under a `SHARE UPDATE
  EXCLUSIVE` lock, which lets reads and writes go on. To estimate it
  beforehand: `SELECT pg_size_pretty(pg_relation_size('anchored_session_commits')), count(*) FROM anchored_session_commits;`

It needs no runtime rights script. In order, in the maintenance window with
every API, MCP and worker process stopped (the offline sequence above):

1. Take the backup the offline sequence requires.
2. Apply the migrations with this release's operator image
   (`cxt-admin migrate --apply`, as the migration principal).
3. Start this release's API, MCP and worker. Each verifies the catalog;
   one of the previous release refuses the database.

Deploy the server before the cxt release that sends the rule. To check
afterwards:

```sql
SELECT version FROM schema_migrations WHERE version = '0203_anchored_held_work_rule.sql';
SELECT convalidated, pg_get_constraintdef(oid) FROM pg_constraint
 WHERE conname = 'anchored_session_commits_rule_check';
```

The second query shows `t` and the three rules.

### Upgrading to 0202

A database that holds 0201 needs only 0202. It lets the orphan chunk cleanup
find the documents of a repository written since it listed them without
listing them all again under the repository lock, which a repository of more
than roughly 250,000 documents never finished (see [Orphan chunk cleanup on
PostgreSQL](CONVERSATION_MEMORY_STORAGE.md#repository-size)). 0202 changes no
row:

- `repo_blobs.change_xid` (`xid8`, NULL) is added without a default, so the
  table is not rewritten. Existing rows stay NULL and are not filled: they
  were written before any listing a 0202 server makes, which therefore sees
  them. The trigger `stamp_repo_blob_change` sets it to the writing
  transaction (`pg_current_xact_id()`) on every insert and update from then
  on.
- `repo_blobs_doc_change_idx` on `(repo_id, change_xid)` where `kind = 'doc'`
  and `change_xid IS NOT NULL` holds no row of the existing table, but
  building it reads all of `repo_blobs` once under a `SHARE` lock: writes to
  `repo_blobs` wait for it, reads do not. On PostgreSQL 16 it took 0.25 s for
  3 million rows already in memory; a table read from disk adds one sequential
  read of `repo_blobs`. To estimate it beforehand:
  `SELECT pg_size_pretty(pg_relation_size('repo_blobs')), count(*) FROM repo_blobs;`
- `blob_rewrites` (`hash`, `change_xid`) starts empty. The trigger
  `record_blob_rewrite` on `blobs` records the transaction that rewrote a
  blob's bytes in place, except a rewrite to empty bytes (a body moved to the
  object store), with the rights of the account that applied the migration.

`ADD COLUMN` and the two triggers take short `ACCESS EXCLUSIVE` locks on
`repo_blobs` and `blobs`, bounded by `lock_timeout` (5 s).

In order, in the maintenance window with every API, MCP and worker process
stopped (the offline sequence above):

1. Take the backup the offline sequence requires.
2. Apply the migrations with this release's operator image
   (`cxt-admin migrate --apply`, as the migration principal).
3. Run `schemas/db/runtime_rights/0202.sql` as the same principal (or the
   rights job, which runs every script); it prints one `NOTICE` per account.
4. Start this release's API, MCP and worker. Each verifies the 201-file
   catalog; one of the previous release refuses the database.

Until step 3 has run, the cleanup fails on every repository with `permission
denied for table blob_rewrites`; uploads and reads are not affected, since
the triggers write with the owner's rights. To check afterwards:

```sql
SELECT version FROM schema_migrations WHERE version = '0202_doc_change_xids.sql';
SELECT count(*) FROM repo_blobs WHERE change_xid IS NOT NULL;  -- grows with new writes
SELECT count(*) FROM blob_rewrites;
```

After the deploy the cleanup's first visit of each repository lists it again
(a restart forgets what was read). A repository whose listing takes more than
one visit logs `chunk cleanup: repository <id>: listed N stored document(s) so
far and read M; the listing goes on in the next visit ...` until it is done.
The `chunk cleanup failed: ... (limit 2s)` lines for large repositories should
stop; with `CXT_CHUNK_CLEANUP=report` the cleanup still deletes nothing and
logs `chunk cleanup report:` lines for them instead.

0202 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0202 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0201

A database that holds 0200 needs only 0201. It lets an Enterprise owner set a
retention period for session content and place legal holds on repositories
(see [Retention policy](ENTERPRISE_IDENTITY.md#retention-policy)). 0201 changes
no row. It adds two empty tables:

- `enterprise_retention_policies`, at most one row per enterprise: the period
  in days (30 to 3650), the period that still applies during the seven-day
  grace (`previous_days`), when the period takes effect (`effective_at`),
  who saved it, and the worker's schedule, lease and last run.
- `repository_legal_holds`, one row per held repository, naming the
  enterprise that placed the hold.

Creating them takes short locks on `enterprises` and `repositories` (their
writes wait; reads do not), bounded by `lock_timeout`.

Apply it in a maintenance window as for 0200, then run
`schemas/db/runtime_rights/0201.sql` as the account that applied the
migrations (or the rights job, which runs every script). Until the rights step
has run, the removal of a session and the retention of replaced reports fail
with `permission denied for table repository_legal_holds`, as both read the
legal holds, and so do the enterprise's retention settings; run it right after
`--apply`.

Nothing is deleted until an owner saves a period, and then not for seven days.
The `enterprise-retention` worker runs in the API process without external
workers, and in `cxt-worker` with them; it logs each run that deleted or
failed something as `enterprise retention: enterprise <id>, <days> days:
removed ...`. To see the periods and holds, as the account that applied the
migrations:

```sql
SELECT enterprise_id, retention_days, previous_days, effective_at, next_run_at, lease_until,
       last_run_at, last_run_sessions, last_run_reports, last_run_failed
  FROM enterprise_retention_policies;
SELECT repository_id, enterprise_id, held_by, held_at FROM repository_legal_holds;
```

To stop deletion at once without the web app, delete the enterprise's row of
`enterprise_retention_policies` (an owner's removal does the same and is
audited). A removed session can be recovered only from a backup taken before
its removal, as for any removal from the server.
### Upgrading to 0200

A database that holds 0199 needs only 0200. It adds two empty tables, `enterprise_scim_tokens` and
`enterprise_scim_users`, and changes no row; from this release completing an
OIDC or SAML verification also reads `enterprise_scim_users` (see [SCIM
provisioning](ENTERPRISE_IDENTITY.md#scim-provisioning)). Creating two empty
tables takes no lock on an existing table and runs in milliseconds at any
database size, so the window is short, but it is a window: the API and MCP
are stopped from before `--apply` until the rights step has run.

The window is the one for [0187](#upgrading-to-0187) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0200.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and deploy
both services of this release. **Without the rights step the API of this
release does not start**: it checks its account's rights on both tables at
start and stops with `the API's database account lacks SELECT on
enterprise_scim_tokens, ...: run schemas/db/runtime_rights/0200.sql`. Were it
to run without them, no OIDC or SAML verification would complete. Run the
script, then start the API again. SCIM needs no new configuration.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0200_enterprise_scim.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.enterprise_scim_users', 'SELECT'),
       has_table_privilege(r.oid, 'public.enterprise_scim_users', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0200 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0200 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0199

A database that holds 0198 needs only 0199. It adds two empty tables,
`enterprise_ip_policies` (each enterprise's IP allowlist) and
`enterprise_ip_denials` (when a refusal of one account and address was last
recorded in the audit log), and changes no row. From this release the API and
the MCP server read `enterprise_ip_policies` on every repository request (see
[IP allowlist](ENTERPRISE_IDENTITY.md#ip-allowlist)). Creating two empty
tables takes no lock on an existing table and runs in milliseconds, but the
window is the one for [0187](#upgrading-to-0187): the API and MCP are stopped
from before `--apply` until the rights step has run.

Apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0199.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and deploy the
API and MCP of this release. The script gives an account that writes `repos`
(the API's, the worker's) `SELECT, INSERT, UPDATE` on both tables and `DELETE`
on `enterprise_ip_denials`; an account that only reads `repos` (the MCP
server's) `SELECT` on `enterprise_ip_policies` alone. **Without the rights
step neither service starts**: the API stops with `the API's database account
lacks SELECT on enterprise_ip_policies, ...: run
schemas/db/runtime_rights/0199.sql`, the MCP server with the same sentence
about its own account. Were they to run without them, every repository request
would fail.

No enterprise has a list after the migration, so nothing is restricted until
an owner turns one on. Before anyone does, set the proxy counts on both
services (see [the trusted-proxy
rule](ENTERPRISE_IDENTITY.md#which-address-counts) and the [operator's
steps](../deploy/RENDER.md#setting-the-client-address-for-ip-allowlists)): until
they match, the servers see every client at a proxy's private address, answer
that the address cannot be determined, and an enabled list refuses every
repository request to the enterprise.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0199_enterprise_ip_allowlists.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.enterprise_ip_policies', 'SELECT'),
       has_table_privilege(r.oid, 'public.enterprise_ip_denials', 'INSERT')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0199 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0199 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`; the lists saved meanwhile are lost with it.

### Upgrading to 0198

A database that holds 0197 needs only 0198. From this release an Enterprise
owner can turn on **Require SSO** (and **Require MFA**) under Enterprise
Identity; see [Enterprise identity](ENTERPRISE_IDENTITY.md#require-sso-and-require-mfa).
0198 changes no row. It adds:

- `enterprise_access_policies(enterprise_id, require_sso, record)`, one row
  per Enterprise that saved a policy, with a foreign key to `enterprises`
  (`ON DELETE CASCADE`) and a partial index on the rows with `require_sso`.
  An Enterprise without a row enforces nothing.
- `enterprise_access_denials(enterprise_id, user_id, reason, recorded_at)`,
  so that a person's refusals are audited at most once an hour per reason
  across API replicas.

Run `schemas/db/runtime_rights/0198.sql` as the migration principal right
after `--apply` (one `NOTICE` per principal with rights on `repos`). Until it
has run, every request to a repository of an organization fails with
`permission denied for table enterprise_access_policies`. Locks: the foreign
keys take `SHARE ROW EXCLUSIVE` locks on `enterprises` and `users` for the
moment of `CREATE TABLE`; nothing is scanned. To see that it worked:

```sql
SELECT version FROM schema_migrations WHERE version = '0198_enterprise_access_policies.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.enterprise_access_policies', 'SELECT')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
SELECT count(*) FILTER (WHERE require_sso) FROM enterprise_access_policies;  -- Enterprises enforcing Require SSO
```

0198 cannot be rolled back by deploying the previous release (`schema
mismatch`). Before any owner has turned the policy on, going back means
restoring the backup taken before `--apply`. Once a policy is on, an earlier
release does not enforce it: turn it off first (as an owner, from a verified
browser), so that nobody believes it is still enforced.

### Upgrading to 0197

A database that holds 0196 needs only 0197. From this release the stored
bodies of conversation chunks can be kept in the S3 bucket of
`CXT_DOCUMENT_STORAGE=s3` instead of in PostgreSQL. The chunks that the
current report of a session updated within the last 30 days names stay in
PostgreSQL (`--cold-days` of `cxt-admin document-move`). Every other chunk
body can move: the chunks of sessions whose report has not changed for 30
days, and those of documents no stored report names any more (the tails of
earlier captures, documents kept for replaced reports). A body moves only
when every grant of it in `repo_blobs` is a `chunk` grant: manifests, memory,
session reports, summaries and the search, read and range indexes stay in
PostgreSQL. A chunk that an upload in progress stored before its report
exists can move too; it is read back from the bucket like any moved body.

0197 changes no row. It adds:

- `blob_remote_bodies(hash, layout, stored_bytes, stored_sha256, moved_at)`,
  one row per moved body, with a foreign key to `blobs` (`ON DELETE
  CASCADE`). The object's key is `<prefix>/v1/chunk/<first two hex
  digits>/<64 hex digits>` of the content hash; the object holds the stored
  (zstd) bytes the `blobs` row held, whose length and SHA-256 the row keeps.
- `blob_remote_deletions`, the queue of objects to delete. Removing a row of
  `blob_remote_bodies` (with its `blobs` row) queues its key through the
  trigger `queue_blob_remote_deletion`.
- the trigger `keep_blob_remote_body` on `blobs`: bytes written back into a
  moved body take it off the list and queue its object.
- `storage_source_objects`, `storage_repository_source_objects`,
  `cxt_storage_refresh_key` and `cxt_storage_repository_refresh_key`, as
  0195 left them, with a blob's size read as `coalesce(stored_bytes,
  octet_length(bytes))`: a moved body counts the same bytes, toward the
  space's and the repository's storage and their quotas, and moving one
  writes no ledger entry.

What the server does with each value of `CXT_DOCUMENT_STORAGE`:

- **unset or `postgres`:** as before. Nothing is sent to S3 and nothing moves.
  A read that finds a moved body (one moved while `s3` was set) fails with
  `document body is kept in the object store, which needs
  CXT_DOCUMENT_STORAGE=s3`; it never answers empty data.
- **`s3`:** a chunk read whose `blobs` row holds no bytes reads the body from
  the bucket and checks S3's SHA-256 of it, then the length and SHA-256 in
  `blob_remote_bodies`, then the chunk's content hash; any mismatch, or a
  missing object, is an integrity error. Ownership and permission are decided
  in SQL first, as before. A writer that uploads a chunk that was moved
  accepts it by its hash and reads nothing from S3. The worker deletes the
  queued objects (at most 200 a minute, each under the body's advisory lock;
  a failure waits one minute, then twice as long each time, and is logged).
  A deleted object stays in the bucket as a noncurrent version for the
  bucket's lifecycle period; the server cannot delete a version.
- **`s3` and `CXT_DOCUMENT_MOVER=on`** (on the process that runs the worker;
  `on` without `s3` stops startup): the worker walks the stored bodies in
  hash order once a day, at most 500 bodies a pass and 30 s between passes.
  A cycle starts by reading the manifests of the sessions updated within 30
  days (`CXT_DOCUMENT_MOVER_COLD_DAYS`, a whole number from 0 to 3650, checked
  at startup even with the mover off; 0 keeps no chunk); each later pass of the cycle reads only the sessions updated since
  the pass before, and no pass decodes the manifest of a cold session. A
  finished cycle waits a day; a restart starts the next cycle from the first
  body. A body is moved once, so after the first cycle a cycle moves only
  what turned cold since. Without it nothing moves unless the operator runs
  `cxt-admin document-move`.

The worker of moved bodies runs where the other workers do: in `cxt-worker` in
the bounded workers profile, and otherwise in `cxtd serve` itself, as on a
deployment of `cxtd` and `cxt-mcp` alone. `cxt-mcp` never runs it, so
`CXT_DOCUMENT_MOVER` belongs on the API (or on `cxt-worker`), not on MCP.

One body moves in one transaction, under the advisory lock that every writer
of the body and the orphan chunk cleanup take, and under its row lock, both
taken without waiting: a body in use is skipped and tried on the next pass.
The body is checked against its content hash, written to the bucket (never
over an existing object, `If-None-Match: *`, with its SHA-256), and then the
transaction inserts its `blob_remote_bodies` row, drops any queued deletion
of the same key, and empties its bytes; the row is in place before the bytes
are emptied, so the counts stay equal. Emptying the bytes advances the body's
`doc_range_source_version`, as any update of a `blobs` row does, so a derived
range that names the chunk is built again from the moved body when next
needed. A move that does not commit leaves an object no row names; the next
pass writes the same bytes again (accepted), and `cxt-admin
document-orphans` lists it.

`cxt-admin document-move [--dry-run] [--limit N] [--cold-days N] [--repo ID]
[--after HASH]` (defaults: 100 bodies, 30 days; `--cold-days 0` keeps no
session's chunks) needs `CXT_POSTGRES_DSN` and, except with `--dry-run`,
`CXT_DOCUMENT_STORAGE=s3` and the bucket settings. `--repo` limits the run to
the chunks of one context repository. It prints one JSON line:
`recent_sessions` and `recent_chunks` (the sessions updated within the period
and the chunks their reports name), `kept` (bodies the run came to that a
recent report names), `bodies`, `bytes`, `moved`, `moved_bytes`, `skipped`,
and, when the run stopped at its limit, `"more": true` with `next`, which
`--after` takes to resume there. `--dry-run` counts and writes nothing
anywhere. `cxt-admin document-orphans` compares
`blob_remote_bodies` with the bucket, read only, and needs `s3:ListBucket` on
the prefix: it reports rows with no object or another size (and then exits
with an error), objects with no row, objects whose deletion is queued, and
keys outside the layout.

Run `schemas/db/runtime_rights/0197.sql` as the migration principal right
after `--apply` (one `NOTICE` per principal with rights on `repos`): a
principal that reads `repos` reads both tables, one that writes it also
inserts and updates in them and deletes from `blob_remote_deletions`. Until
it has run, uploads and conversation reads fail with `permission denied for
table blob_remote_bodies`. Locks: the foreign key takes a `SHARE ROW
EXCLUSIVE` lock on `blobs` and checks nothing (the table is empty); the views
take their `ACCESS EXCLUSIVE` locks; `lock_timeout` is 5 s. To see that it
worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0197_blob_remote_bodies.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.blob_remote_bodies', 'SELECT')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
SELECT count(*), coalesce(sum(stored_bytes), 0) FROM blob_remote_bodies;   -- moved bodies and their bytes
SELECT count(*) FROM blob_remote_deletions;                                -- objects left to delete
```

0197 cannot be rolled back by deploying the previous release (`schema
mismatch`). Before any body has moved, going back means restoring the backup
taken before `--apply`. After a move, an earlier release cannot read the
moved bodies at all: keep this release, and `CXT_DOCUMENT_STORAGE=s3` on
every service, from the first move on.

### Upgrading to 0196

A database that holds 0195 needs only 0196. From this release an owner can
delete a repository, an organization or an enterprise
(`DELETE /api/v1/repositories/{id}`, `/api/v1/organizations/{id}` and
`/api/v1/enterprises/{id}`, with the name typed back as `confirm`; the
responses say who may in `can_delete`). Who may: for a personal repository,
its user; for an organization's repository, someone who belongs to the
organization or to the repository and is its owner, an owner or admin of the
organization, or an owner or admin of the organization's enterprise (an
admin may delete a private repository they cannot read); for an
organization, its owners, or, when it is in an enterprise, the enterprise's
owners alone; for an enterprise, its owners. The server decides again inside
the deletion transaction.

0196 changes no row. It adds `repositories.deleted_at`, `deleted_by` and
`purged_at` and `deleted_at` on `organizations`, `enterprises` and
`namespaces`, all NULL; the partial index `repositories_unpurged_tombstones`;
the five functions of the rights step; and replaces the last-owner functions
`cxt_require_organization_owner` and `cxt_require_enterprise_account_owner`
so that they let the memberships of a deleted organization or enterprise go.

What one deletion does, in one transaction under the identity lock:

- **At most 500 repositories.** A deletion of an organization or enterprise
  with more is refused with 409 (`too many repositories to delete at once;
  delete some repositories first`) before anything is stopped at PayPal, since every
  upload waits for the identity lock meanwhile.
- **Billing first.** A live operator contract (`cxt-admin billing-contract`)
  refuses the deletion with 409 until the operator ends it. A live PayPal
  subscription of what is deleted is suspended before the transaction (reason
  `Deleted on CXTHub`; before 0211 it was cancelled), and `billing_pauses` says
  so first; one never approved is cancelled, and one PayPal already cancelled
  counts as done.
  Any other PayPal failure refuses the deletion (502, or 503 without billing)
  and nothing is deleted. A subscription that became live meanwhile refuses
  it with 409. When the transaction fails after a suspension, the payments are
  activated again, by the worker if PayPal does not answer or the process
  stopped. The subscription rows stay, marked ended; a checkout
  approved later for a deleted subject is refused at activation.
- **The tombstone.** The row stays with `deleted_at` (and `deleted_by` for a
  repository). Its name is scrubbed: an organization's, namespace's or
  enterprise's slug becomes `deleted-<id>`, which no slug can be; a
  repository's slug, owner handle and webhook URL become empty. Its old
  addresses and slug aliases are deleted, and so are the old addresses that
  repositories which moved out of a deleted organization left under its
  namespace and slugs. The name and every old address can be taken again at
  once.
- **What granted something on it** is deleted: memberships, teams and their
  grants, policies, invitations and invites (an invite to several
  repositories moves to another of them), break-glass grants, GitHub
  bindings and the organization's GitHub connection, the enterprise's
  organization links, join requests, domains, OIDC, SAML and federation
  configuration and their sealed secrets, owner recovery and assurances.
  Pending repository transfers are cancelled.
- **What stays as history:** audit events (`repository.deleted`,
  `organization.deleted`, `enterprise.deleted`, in the organization's and the
  enterprise's logs; from 0214 on the logs of a deleted organization or
  enterprise go a year after it was deleted for good), billing rows and the storage ledgers. An enterprise's
  audit sink stays until its outbox is delivered.
- An organization is deleted with its repositories, an enterprise with its
  organizations and theirs.

What was deleted waits, with its content, until somebody restores it or
deletes it for good: see [Deleting and
restoring](REPOSITORY_ORGANIZATIONS.md#deleting-and-restoring) and [Upgrading
to 0208](#upgrading-to-0208). The other maintenance leaves the content alone
meanwhile: the retention of kept reports, the storage count of kept reports,
waiting document jobs, the orphan chunk cleanup and the Git reads skip a
deleted repository.

**Deploy the MCP server first** when the running one is of a release before
the content was kept: such an MCP server answers no list and no tool call, for
any account, while a deleted repository still has content.

Once it is deleted for good, the API's maintenance
(`deleted-repository-maintenance`, once a minute for at most 45 s) deletes
it: per content store, its blob grants (each blob no repository holds any
more goes with them; a blob another repository holds stays), then its
sessions, notes, reports, document jobs, Git records, secrets and settings,
children first, then the content store itself. Each batch deletes at most 200
rows in its own transaction with `lock_timeout` 500 ms, and the worker pauses
250 ms after each, so uploads to the same space never wait long on its
storage row. It logs `deleted repositories: repository ws_..., deleted
<time>, holds nothing any more` and sets `purged_at` per repository, and
`deleted enterprises: dropped N audit sink(s) and their secrets once their
outbox was delivered` (a suspended sink goes at once). A batch that fails is
logged and taken again on the next tick. Until a repository is purged, a new
repository at the same address gets a content ID of its own. A clone that was
connected to the deleted one uploads nothing to either: `cxt doctor` shows the
server's answer, which says to run `cxt remote remove origin` and then
`cxt setup <address>` (`cxt setup` alone keeps the old connection). The
sessions recorded meanwhile are uploaded then.

Run `schemas/db/runtime_rights/0196.sql` as the migration principal after
`--apply` (one `NOTICE` per principal with rights on `repos`). Locks: each
`ALTER TABLE` takes its table's `ACCESS EXCLUSIVE` lock to add a nullable
column without a default (no rewrite), and the index reads `repositories`
once; `lock_timeout` is 5 s. On local PostgreSQL 16 with a 96 MB database
(200,000 repositories, 70,000 namespaces, 20,000 organizations), 0196 alone
took 50 to 54 ms in three runs from fresh copies. To see that it worked, as
the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0196_delete_spaces.sql';
SELECT r.rolname, has_function_privilege(r.oid, 'public.cxt_purge_deleted_repo_rows(text, integer)', 'EXECUTE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
SELECT count(*) FROM repositories WHERE deleted_at IS NOT NULL AND purged_at IS NULL;  -- content still kept
```

0196 cannot be rolled back by deploying the previous release (`schema
mismatch`); going back means restoring the backup taken before `--apply`,
which also brings back everything deleted since.

### Upgrading to 0195

A database that holds 0194 needs only 0195. From
this release the conversation documents that only kept replaced reports name
(0184), and the chunks only they name, no longer count toward storage (the
owner's decision of 2026-12-06): that retention is the server's safety net,
not something the user chose. A document a stored report also names counts as
before.

0195 adds the empty table `storage_kept_blobs`, which lists, per context
repository, what is held only for kept reports; the storage views and the
functions that count one object again (`cxt_storage_refresh_key`,
`cxt_storage_repository_refresh_key`) leave it out, and a trigger counts a
blob again when a row is added or removed. A row goes with the document or
chunk it names (foreign key to `repo_blobs`, `ON DELETE CASCADE`). It also
adds `anchored_session_replaced_reports.storage_settled` (false for every
report kept until now) and a partial index on the reports not settled.

The server fills the table in the repository's transaction when a report
replaces another and keeps it, and empties it of what a stored report names
again. The replaced-report maintenance settles the reports kept before 0195,
16 sessions a minute, and logs `what only the kept reports of N session(s)
hold no longer counts toward storage`; until a session is settled its kept
documents count as before. Chunks are compared within the session: a chunk a
document of the session's stored report also names keeps counting.

Run `schemas/db/runtime_rights/0195.sql` as the migration principal after
`--apply` (one `NOTICE` per account). Locks: the foreign key takes a `SHARE ROW
EXCLUSIVE` lock on `repo_blobs` (writes wait, reads do not) and checks
nothing, as the table is empty; the new column takes the `ACCESS EXCLUSIVE`
lock of `anchored_session_replaced_reports` without rewriting it, and its
index reads that table once; `lock_timeout` is 5 s. On local PostgreSQL 16
with a 700 MB database (200,000 repositories, 50,000 sessions, 5,000 kept
reports), `cxt-admin migrate --apply` of 0195 alone took 46 to 55 ms in three
runs from fresh copies. To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0195_storage_kept_documents.sql';
SELECT count(*) FROM anchored_session_replaced_reports WHERE NOT storage_settled;  -- falls to 0
SELECT kind, count(*) FROM storage_kept_blobs GROUP BY kind;
```

0195 cannot be rolled back by deploying the previous release (`schema
mismatch`); going back means restoring the backup taken before `--apply`.

### Upgrading to 0194

A database that holds 0193 needs only 0194. 0194 and the cleanup script
`schemas/db/cleanup/cleanup_delete.sql` destroy data that no server source
reads. Get the owner's approval for both, rehearse on a point-in-time copy,
and take the backups below before either runs on production.

What goes:

- **0194** drops `doc_read_indexes_v2` and `doc_read_events_v2` (see
  [Current release catalog](#current-release-catalog)). Their bytes go back
  to the file system at once.
- **`cleanup_delete.sql`** deletes, in batches that each commit:
  - A. the grants of the kinds `memory` and `memory_chunk`, the memory digests
    of the capture approach. No server source writes them.
  - B. the grants of documents that no session report of the same repository
    names, stored (`anchored_sessions`) or kept after a replacement
    (`anchored_session_replaced_reports`): the rule by which the server itself
    deletes a document a replaced report no longer names. No server route
    reads a document except through a report that names it, but such a
    document can hold the only copy of a conversation: messages no document
    of a current report holds, from a session whose report was replaced
    before 0184 kept replaced reports or was never stored, and which the
    machine that uploaded it may no longer have. Before B runs, compare what
    it would delete with the documents current reports name, read only, and
    leave B out of `CLEANUP_STEPS` (all of A, B and C when unset) until the
    owner has decided what to keep. B keeps:
    - a document whose grant storage accounting recorded in the last 24 hours
      (`payload.insert` in the repository's or the space's ledger). cxt
      uploads a conversation's documents and sends the report that names them
      in another request; a report naming a document that is gone is refused
      (`content_not_held`), and cxt sends the conversation again only on its
      next run, which an ephemeral or cloud session may not have;
    - every document of a repository without storage accounting, which is
      what dates a grant;
    - a document a finalization job names that is pending, or was created,
      retried or leased in the last 7 days (a job id used again keeps its
      first `created_at`), and every document of a repository with such a
      job that cannot be read;
    - a document a read preparation of a running job is published to.
  - C. once 0194 has run, the search rows (`doc_search_events_v2`) no event of
    the v3 index uses: those only the dropped v2 events used.

  In A and B a body (`blobs`) goes with its last grant, as `DeleteDoc` deletes
  it: its read index, range rows and legacy byte stages go with it through
  `ON DELETE CASCADE`, and storage accounting releases its bytes through its
  own triggers (a `payload.delete` ledger row per object, for the space and for
  the repository). A guard trigger that refuses a deletion leaves its
  repository for a later run instead of stopping the run.

What stays, although nothing in the server reads part of it:

- The range tables (`doc_range_indexes_v1`, `doc_range_pages_v1`,
  `doc_range_generations_v2`, `doc_range_objects_v2`,
  `doc_visible_generations_v1`). No server source reads them, but root
  publication (`CXT_CONVERSATION_ROOT_PUBLICATION`) still writes them, and the
  legacy byte stages hold `doc_range_generations_v2` rows through a foreign
  key. Dropping them needs those writers removed first. The rows of a
  document B deletes go with it.
- The legacy byte stages (`doc_legacy_byte_*`). No server source writes them,
  but startup verification checks their accounting triggers.
- Chunk grants. Which chunks a document uses is in its compressed manifest,
  which SQL cannot read: the orphan chunk cleanup removes the unused ones
  once `CXT_CHUNK_CLEANUP=delete` is set (see
  [conversation storage](CONVERSATION_MEMORY_STORAGE.md#orphan-chunk-cleanup-on-postgresql)).
  The chunks of the documents B deletes become such orphans.
- Bodies no repository holds (`K2` of the measurement).

#### Where it runs, and what it does to the service

[`deploy/render-cleanup.yaml`](../deploy/render-cleanup.yaml) holds two
one-off jobs that run from inside the database's private network, as the
account `cxthub-api` uses, so the IP allow list stays closed:

- `cxthub-cleanup` runs `cleanup_measure.sql`, read only, then
  `cleanup_delete.sql`, which only counts unless `CLEANUP_APPLY=true`.
  `CLEANUP_STEPS` (`A`, `B`, `C` or a list), `CLEANUP_BATCH` (grants per batch,
  200; C takes five times as many search rows), `CLEANUP_PAUSE` (such as
  `500ms`, after each batch), `CLEANUP_MAX_BATCHES` (stop each step after that
  many batches; 0, the default, does not) and `CLEANUP_MEASURE=false` (leave
  the measurement out) are passed on as the script's `cxt.cleanup_` settings.
  Its log prints the measurement, then one line per step: what it deleted, in
  how many batches, its longest batch, the write-ahead log it wrote, and the
  repositories it left for a later run.
- `cxthub-read-index` runs `cxtd index` of this release (see [MCP](MCP.md)).
  It verifies the schema first, so it refuses to run before 0194.

Create a Blueprint from the file; each job changes nothing until it is run by
hand. From a shell inside the private network, the same is
`psql "$CXT_POSTGRES_DSN" -X -v ON_ERROR_STOP=1 -c "SET cxt.cleanup_apply = 'on'; SET cxt.cleanup_steps = 'A'" -f schemas/db/cleanup/cleanup_delete.sql`.
The settings go in as SET commands of the same session, not as `PGOPTIONS`:
libpq ignores `PGOPTIONS` when the address has `options=`, and the script then
only counts. Before it deletes anything, the job prints the settings its
session runs with, and it stops if `CLEANUP_APPLY=true` did not reach them.

Each batch is one transaction of one repository, which takes the locks the
server takes for the same change, in the same order: the shared
identity-access lock and the repository lock, then the raw representation
lock of each body and the body rows. Report writes and job enqueues take the
repository lock too; claiming and finishing a job do not, but neither can make
a listed document named. Under those locks the script checks whether a report
or a pending or recent job of the repository changed since it listed the
documents, and if one did, checks each document again. While a batch runs:

- uploads, reports and jobs of that repository wait for it, and so does
  every upload in the same space, because the storage triggers hold the
  space's `storage_accounts` row and the repository's
  `storage_repository_accounts` row until the batch commits. A batch took
  about a second at most locally (below); `CLEANUP_BATCH` makes it shorter.
- a lock the script waits for longer than `lock_timeout` (500 ms, below the
  server's `deadlock_timeout` of 1 s) makes the script, not the server, give
  up: it leaves that repository for a later run.

To stop a run, cancel the job's run on Render, or press Ctrl-C in `psql`, or
from another session run
`SELECT pg_cancel_backend(pid) FROM pg_stat_activity WHERE application_name = 'cxthub-cleanup-delete'`.
The batch in progress rolls back; the committed ones stay deleted, and a run
started again lists what is left.

#### Disk and write-ahead log

The database used about 15.7 of its 20 GB on 2026-12-01, and point-in-time
recovery archives every write-ahead log segment, which the disk holds until
it is archived. Deleting writes about as much log as it deletes, or more:
locally A wrote 482 MB for 0.44 GB of bodies, B 3.7 GB for 2.6 GB of bodies
(with the v2 events of the documents only v2 indexed), and C 78 MB. Run after
0194 instead, B wrote 2.8 GB and C 754 MB (the search rows the v2 events had
kept): about as much in all, so running A and B first, while the server can
still be rolled back, costs little more log. So:

- run one step at a time (`CLEANUP_STEPS=A`, then `B`, then `C`), and split
  a large step with `CLEANUP_MAX_BATCHES`, which stops it after that many
  batches; the next run goes on with what is left. Locally one batch of B
  wrote about 40 MB of log, so `CLEANUP_MAX_BATCHES=25` keeps a run near
  1 GB; `R5` and `R6` of the measurement say how much a step will delete;
- between runs, check the database's disk and write-ahead log on its Render
  metrics page, and wait until the log is back to its usual size;
- keep at least twice a run's log free; with less, give the runs a pause
  (`CLEANUP_PAUSE=1s`) and fewer batches, or stop and free space first;
- deleted rows only become free space inside their tables (see below): the
  disk does not get emptier until `VACUUM FULL`, whose rule is below.

#### Backups

1. Write down the time, and check that the database's point-in-time recovery
   reaches back to it (on Render, the production database's point-in-time
   recovery, as for [a replaced session report](#recovering-from-a-point-in-time-copy)).
   That is the first way back, for as long as the recovery window lasts.
2. For afterwards, take a full dump of that moment from a point-in-time copy,
   not from production: recover the copy as a new database, allow only the
   operator computer's public IP address in the copy's access control, and on
   that computer, on an encrypted disk with at least 20 GB free, run
   `pg_dump --format=custom --file=before-0194.dump "$COPY_EXTERNAL_URL"`.
   Expect about the database's size (around 16 GB): conversation bodies are
   compressed already.
3. Test the dump by restoring it into a scratch PostgreSQL 16 on that
   computer:
   `createdb before0194 && pg_restore --no-owner --no-acl --exit-on-error -d before0194 before-0194.dump`,
   then compare `SELECT count(*)` of `blobs`, `repo_blobs` and
   `anchored_sessions` with the copy. Drop the scratch database afterwards.
   A schema-only dump is not enough: the rows are what goes.
4. Keep the dump until the owner confirms the cleanup, then delete it: it
   holds every conversation. Delete the copy once the dump has been tested.

#### Rehearsal

Rehearse the whole sequence on another point-in-time copy, recovered as a new
database with only the operator computer's IP address allowed, before
production. The owner runs it; nothing in it touches production.

1. Against the copy, from the operator's computer: measure and count
   (`psql "$COPY_EXTERNAL_URL" -X -P pager=off -f schemas/db/cleanup/cleanup_measure.sql`,
   and `cleanup_delete.sql` without applying), then apply A and B
   (`-c "SET cxt.cleanup_apply = 'on'; SET cxt.cleanup_steps = 'A,B'"`).
2. Apply 0194 to it with the operator image of this release, then C
   (`SET cxt.cleanup_steps = 'C'`).
3. Index what only v2 indexed: build `cxtd` of this release
   (`cd backend && go build -tags postgres -o "$HOME/cxtd" ./cmd/cxtd`) and run
   `CXT_POSTGRES_DSN="$COPY_EXTERNAL_URL" "$HOME/cxtd" index --migrations schemas/db/migrations`.
   It must end without naming a document it could not index.
4. Check every named document: none is missing, and every one has an index,
   which a read of it reads (an index is stored only for a body `cxtd index`
   or the upload read and verified in full). Both counts must be 0:

   ```sql
   WITH named AS (
     SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
     FROM (SELECT repo_id, body FROM anchored_sessions
           UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
     CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                                  THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
     WHERE jsonb_typeof(p.part->'doc') = 'string')
   SELECT count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM repo_blobs rb
                                             WHERE rb.repo_id = n.repo_id AND rb.kind = 'doc' AND rb.hash = n.hash)) AS not_held,
          count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM doc_read_index_current i WHERE i.hash = n.hash)) AS not_indexed
   FROM named n;
   ```

5. Write down how long each step took and the log it wrote: the copy has
   production's data, which the local times below do not. Then delete the
   copy.

#### Order on production

A and B change no schema and run with the release that serves now: until 0194
is applied, the server can still be rolled back by deploying an earlier
release. So:

1. Take the backups above.
2. Run `cxthub-cleanup` as it ships: it measures and counts. Keep the log.
3. Set `CLEANUP_APPLY=true` and `CLEANUP_STEPS=A`, run it, and check disk and
   log. Then `CLEANUP_STEPS=B`; run it again until no repository is left for
   a later run. Set `CLEANUP_APPLY=false`.
4. The window for 0194, as for [0188](#upgrading-to-0188): stop the API and
   MCP of the previous release, apply with the operator image of this release
   (`--apply` prints `{"mode":"apply","applied":1,"verified":true}`; 0194 takes
   an `ACCESS EXCLUSIVE` lock on the two tables it drops and the two views it
   replaces, and briefly locks `blobs` and `doc_search_events_v2`, whose
   foreign key triggers go with the tables; there is no rights step), check
   without `--apply`, and deploy both services of this release (each logs
   `schema: verified`).
5. Run `cxthub-cleanup` with `CLEANUP_APPLY=true` and `CLEANUP_STEPS=C`, then
   set `CLEANUP_APPLY=false`.
6. Run `cxthub-read-index` once. Until it has run, every read of a document
   only v2 indexed builds its index in memory, since reads run in a read-only
   snapshot. A document it names as one it could not index cannot be read by
   the server either: tell the owner.
7. Run `cxthub-cleanup` as it ships to measure again: `R2` lists no memory
   kind, and `R4` and `R5` delete nothing more. Remove both jobs'
   `CXT_POSTGRES_DSN` and delete the jobs.

On local PostgreSQL 16 (128 MB of shared buffers), with an 8.27 GB database
of 45,900 bodies (5.28 GB), 46,200 grants, 1.72 million search rows and
819,000 v2 events, in this order: the measurement and the dry run took
9.5 s; A 6.9 s (15,900 grants, 15,600 bodies; longest batch 0.11 s; 482 MB of log);
B 49 s (14,191 documents, 2.6 GB of bodies; longest batch 1.25 s; 3.7 GB of log); `--apply` of 0194
0.8 s (193 kB of log; the database went from 8.27 GB to
7.77 GB); C 11.8 s (92,702 search rows; longest batch 0.36 s; 78 MB of log).
Production has less memory and slower disks; the counts of the measurement
scale these times, and the rehearsal measures them.

Deleted rows are free space inside their tables, which new rows reuse once
(auto)vacuum has run; the database does not get smaller on disk. Locally the
size stayed 7.76 GB after `VACUUM` (which wrote 430 MB of log). To give the space back to the file
system, `VACUUM FULL doc_search_events_v2` and then `VACUUM FULL blobs`
rewrite the two tables (locally 25 s and 14 s, writing 1.0 GB
and 2.5 GB of log, to 4.03 GB in all). Each takes an
`ACCESS EXCLUSIVE` lock, so run it in a window with the services stopped.
Start one only when the disk has free space for the new copy of the table and
its indexes (`R1`'s `total_bytes` less what went) plus the log it writes,
about as much again, and rewrite the smaller table first.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0194_drop_read_index_v2.sql';
SELECT to_regclass('public.doc_read_indexes_v2'), to_regclass('public.doc_read_events_v2');  -- both NULL
SELECT count(*) FROM repo_blobs WHERE kind IN ('memory', 'memory_chunk');                    -- 0 after step 3
SELECT count(*) FROM storage_accounts a
 WHERE a.current_bytes <> (SELECT COALESCE(sum(bytes), 0) FROM storage_usage_objects o WHERE o.namespace_id = a.namespace_id);  -- 0
```

Then open the Sessions tab of a repository and read and search a session.

#### Going back

Neither the script nor 0194 can be undone from the database.

- After A and B, before 0194: the server runs as before and can be rolled
  back by deploying an earlier release; the deleted rows come back only from
  a backup.
- After 0194: the previous release refuses the database (its API, MCP and
  `cxt-admin migrate` say `schema mismatch`).
- To go back entirely, stop the services, recover the database to the time of
  the backups (point-in-time recovery, as a new database), or restore
  `before-0194.dump` into an empty database keeping its owners and rights
  (not `--no-acl`), rotate the epoch of every restored repository as for
  [Upgrading to 0171](#upgrading-to-0171), and start the release that matches
  its schema. What was written after the backup is lost.
- One conversation. A deleted document was named by no report, and the server
  reads a document only through a report that names it, so nothing a reader
  could open is gone. A document matters again only for a session that should
  name it:
  - if a computer still has the session, its next cxt run uploads the
    conversation again (the server answers `content_not_held` to a report
    naming the deleted document): nothing needs restoring;
  - otherwise, from a point-in-time copy of a moment before the run: in one
    production transaction, as the migration principal, take the repository
    lock and each body's raw representation lock as `cleanup_delete.sql`
    does, then copy the document's `blobs` row and its `repo_blobs` grant of
    kind `doc`. If its body is a chunk manifest (it starts with the zstd
    bytes `28 b5 2f fd`), also copy each chunk it names, its `blobs` row and
    its `repo_blobs` grant of kind `chunk`, where production no longer has
    them (the orphan chunk cleanup may have removed them since); the copy's
    finalization job of the document lists them in its payload, under
    `manifest.chunks` or `root_manifest.chunks`. Storage accounting counts
    what comes back through its own triggers. A report must then name the
    document before the cleanup runs again, or B deletes it again, and only
    cxt stores a report; `cxtd index` indexes it.

### Upgrading to 0193

A database that holds 0192 needs only 0193. It adds two empty tables,
`enterprise_audit_sinks` and `enterprise_audit_outbox`, and changes no row;
from this release recording an enterprise audit event also reads
`enterprise_audit_sinks` (see [audit log
delivery](ENTERPRISE_IDENTITY.md#audit-log-delivery)). Creating two empty
tables takes no lock on an existing table and runs in milliseconds at any
database size, so the window is short, but it is a window: the API and MCP
are stopped from before `--apply` until the rights step has run.

The window is the one for [0187](#upgrading-to-0187) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0193.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and deploy
both services of this release. **Without the rights step the API of this
release does not start**: it checks its account's rights on both tables at
start and stops with `the API's database account lacks SELECT on
enterprise_audit_sinks, ...: run schemas/db/runtime_rights/0193.sql`. Were it
to run without them, every enterprise audit event, SSO sign-ins included,
would fail to be recorded, and members of an enterprise that requires SSO
could not sign in. Run the script, then start the API again. Delivery needs
`CXT_IDENTITY_ENCRYPTION_KEY` (or its keyring) on the API, as OIDC and SAML
do.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0193_enterprise_audit_sinks.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.enterprise_audit_sinks', 'SELECT'),
       has_table_privilege(r.oid, 'public.enterprise_audit_outbox', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0193 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0193 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0192

A database that holds 0191 needs only 0192. It adds three empty tables, `billing_contracts`, `billing_contract_invoices`
and `billing_contract_events`, and changes no row: from this release the
operator records an enterprise's custom contracts, their invoices and their
history with `cxt-admin billing-contract` (see
[pricing](PRICING.md#custom-contracts)). Creating three empty tables takes no
lock on an existing table and runs in milliseconds at any database size, so
the API is never blocked by it; no maintenance window is needed beyond the
usual restart.

The window is the one for [0187](#upgrading-to-0187) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}` for 0192 alone), run
`schemas/db/runtime_rights/0192.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and deploy
both services of this release. Until the rights step has run, billing's
periodic pass logs `permission denied for table billing_contracts` at its
storage-alert step on every pass (its other steps still run), every
enterprise's billing page fails the same way, and so does a change to the
settings of an enterprise on Enterprise. Nothing else is affected, and no data
is at risk; run the script and they work again.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0192_billing_contracts.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.billing_contracts', 'SELECT'),
       has_table_privilege(r.oid, 'public.billing_contract_invoices', 'INSERT'),
       has_table_privilege(r.oid, 'public.billing_contract_events', 'SELECT')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

The API's principal answers `true`, `false`, `false`; the MCP server's
`false`, `false`, `false`.

0192 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0192 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0191

A database that holds 0190 needs only 0191. What storage counts is
unchanged since 0179: conversation documents, session report bodies, notes,
secrets and settings (see [pricing](PRICING.md)). 0191 changes what happens
to an account past its limit, and indexes repositories by space.

**Grace.** Before, only a Free repository that existed before 0179 and held
more than 1 GiB when its limit began could grow to 10 GiB for 7 days; a
repository on Basic, a repository that got its first plan later, and a space
on Pro were refused at once, and billing's pass cleared a space's grace every
five minutes. Now:

- An account past its limit when the storage worker first measures it
  (`cxt_storage_settle_repository_measure`, `cxt_storage_settle_space_measure`),
  or when billing first gives it a limit (`cxt_billing_put_repository_policy`
  for a repository with no plan of its own or one that predates the limits;
  `cxt_billing_put_policy` for a space with no plan), may hold up to 10 times
  its limit for 7 days: `grace_bytes` is 9 times the limit and `grace_until`
  7 days on. The quota checks of 0044 and 0179 add it to the limit while it
  lasts.
- A running grace is kept, at 10 times the new limit and to the same end,
  when billing changes the limit while the account is still past the new one;
  an account within its new limit loses it. A lower plan later (Basic ending)
  gives no grace.
- `cxt_billing_put_policy` no longer rewrites a space whose plan is the same
  because it has a grace.

Nothing is deleted and everything stays readable. After its grace an account
past its limit takes no upload that grows it (402 `storage_limit`) until it
holds less or its plan includes more. The repository's page shows its owners
a banner while it or its space is past its limit, its settings and the
billing page show the grace and its end. No e-mail is sent: the server has no
e-mail path to a repository's owners for this (the notification outbox
delivers to a repository's webhook).

Before billing turns limits on, or to check the numbers at any time, the
operator recounts every repository and space from what is stored with
`schemas/db/maintenance/storage_over_limit.sql`, read only, as the account
the server uses or the one that applied the migrations:

```bash
psql "$CXT_POSTGRES_DSN" -X -P pager=off -f schemas/db/maintenance/storage_over_limit.sql
```

S1 and S2 count, by plan, the repositories and spaces, what they hold
recounted, how many differ from what their accounts count now (the next
reconciliation corrects them), how many are not measured yet, and how many
are past their limit: those that will get the grace when their first limit or
measurement comes (`first_grace`), those past even 10 times their limit
(`past_ten_times`), and those already held to it (`limited_now`, refused
unless `in_grace_now`). A repository with no plan of its own in a space with
none is counted against the Free it would get. S3a and S3b list those past
their limit. S5 and S5b measure the documents that only kept replaced
reports name (0184 keeps them held, and they count as conversation
documents until the repository's retention period ends or the session is
removed): how many, in how many repositories, and how many bytes with their
chunks (found by the finalization jobs' manifests, so a document without a
job counts without its chunks). On a local database of 700 MB (200,000
repositories, 50,000 spaces, 5,000 kept reports) the script took 3.3 s.

**Index.** A space's reconciliation reads each part of
`storage_source_objects` by the space's repositories, and nothing indexed
repositories by space: each part that starts from a table of session data
scanned all of `repositories`. With `repositories_owner_namespace` a space's
daily reconciliation reads only its own repositories: about 1 ms instead of
about 15 ms with 200,000 repositories.

It changes no row, adds no table and destroys nothing. `CREATE OR REPLACE`
keeps each function's owner and the rights 0175, 0179 and 0183 gave it, so
there is no rights step. Locks and time: `CREATE INDEX` takes a `SHARE` lock
on `repositories` while it reads the table once (writes to it wait; reads do
not), until the migration commits; the functions take the locks of `CREATE
FUNCTION` only; `lock_timeout` is 5 s. On local PostgreSQL 16 with 200,000
repositories, 50,000 spaces, 50,000 sessions and 200,000 summaries (a 700 MB
database), `migrate --apply` took 132 to 154 ms in three runs, most of it
building the index.

The window is the one for [0188](#upgrading-to-0188): stop the API and MCP
of the previous release, take a schema-only backup with rights, apply with
the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), check without `--apply`,
and deploy both services of this release (each logs `schema: verified`). To
see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0191_storage_grace_and_space_index.sql';
SELECT to_regclass('public.repositories_owner_namespace') IS NOT NULL;  -- true
SELECT pg_get_functiondef('public.cxt_billing_put_policy(text, text, bigint)'::regprocedure) LIKE '%9 * new_included%';  -- true
```

0191 cannot be rolled back by deploying the previous release: its API, MCP
and `cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0191 (`schema mismatch`). As it changes no row, a fault
is fixed forward; going back means restoring the backup taken before
`--apply`.

### Upgrading to 0190

A database that holds 0189 needs only 0190. It adds one empty table,
`upload_tokens`, and changes no row: from this release a signed-in person can
make an upload token in account settings, for a computer that cannot sign in
(see [Cloud and CI](CLOUD_AND_CI.md)). Creating an empty table and its index
takes no lock on an existing table. On local PostgreSQL 16, with 200,000
users, 1,000,000 sessions and 1,000,000 account audit rows (865 MB), and
another transaction holding a row lock on `users` at the time, the whole
migration took about 17 ms (`CREATE TABLE` 12.7 ms, the index 1.2 ms, the
commit 3.4 ms).

The window is the one for [0187](#upgrading-to-0187) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0190.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and deploy
both services of this release. Without the rights step the upload token
section of account settings, and every request that carries an upload token,
answers "internal server error" (the log says `permission denied for table
upload_tokens`). Nothing else depends on the table: signed-in uploads go on.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0190_upload_tokens.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.upload_tokens', 'INSERT'),
       has_table_privilege(r.oid, 'public.upload_tokens', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0190 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0190 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0189

A database that holds 0188 needs only 0189. From this
release a push that came without a session waits only for the collectors
heard from in the 7 days before it, and for at most the repository's wait
period (`repos.push_origin_wait_days`, 0 to 30 days, 3 by default); a member
may stop waiting for a collector, and a collector in a cloud session is told
apart by its session. 0189 adds six columns to `reported_collectors` and one
to `repos`, all with constant defaults, which rewrites no row, and the empty
table `collector_names`. The CHECKs of the new columns read every row of the
two tables under the lock the migration holds until it commits: on a local
PostgreSQL 16 with 200,000 rows in `repos` and 500,000 in
`reported_collectors` the whole migration took 0.13 s.

The window is the one for [0187](#upgrading-to-0187) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0189.sql` as the migration principal (one
`NOTICE` per principal with rights on `repos`), check without `--apply`, and
deploy both services of this release. Without the rights step the Sessions
tab's push origins answer "internal server error" (the log says `permission
denied for table collector_names`), and so do collector reports (`permission
denied for table reported_collectors`).

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0189_collector_waiting.sql';
SELECT count(*) FILTER (WHERE push_origin_wait_days = 3), count(*) FROM repos;
SELECT r.rolname, has_table_privilege(r.oid, 'public.collector_names', 'SELECT'),
       has_table_privilege(r.oid, 'public.collector_names', 'DELETE'),
       has_table_privilege(r.oid, 'public.reported_collectors', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0189 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0189 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0188

A database that holds 0187 needs only 0188. Basic is sold again, for one
repository, by seat (see [pricing](PRICING.md)): $6 a month for each person
with write access to the repository, with 10 GiB for the repository whatever
its seats. 0188 replaces the check of `storage_repository_accounts`
(`storage_repository_accounts_free_plan`, 0183) with
`storage_repository_accounts_plan`, which also takes Basic at 10 GiB, and
replaces `cxt_billing_put_repository_policy` so that it puts Basic's 10 GiB
on a repository again. `CREATE OR REPLACE` keeps the function's owner and the
rights `schemas/db/runtime_rights/0179.sql` gave, so there is no rights step.
A Basic subscription for a repository is already allowed by
`billing_subscriptions_unit` (0174), and the space's function
`cxt_billing_put_policy` is unchanged. 0188 changes no row and destroys
nothing.

Replacing the check takes an `ACCESS EXCLUSIVE` lock on
`storage_repository_accounts` while it reads the table once, one row per
repository; no other table is locked. On local PostgreSQL 16 the whole
migration took about 20 ms with 200,000 repository accounts (17 to 22 ms in
three runs; the rest of the file under 2 ms), so an upload that commits
during it waits that long.

Create the four Basic plans at PayPal before the window (`TIERS=BASIC
scripts/paypal-billing-setup.sh sandbox|live OUT_DIR`, with `PRODUCT_ID` of
the existing product) and set the four `PAYPAL_PLAN_BASIC_*` variables of
`cxthub-api` to them. They are optional: without them, or while they still
name the fixed-price Basic plans of 2026-12-02, billing stays on, Pro and
Enterprise are sold, and only Basic's checkout is refused (`503
billing_plan_unverified`, and `billing: plans refused for checkout until they
match the server's prices: PAYPAL_PLAN_BASIC_... (quantity not supported)` in
the API log on each pass, or `billing: Basic is not sold until ... are set`
at start).

The window is the one for [0187](#upgrading-to-0187) without the rights step:
stop the API and MCP of the previous release, take a schema-only backup with
rights, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), check without `--apply`,
and deploy both services of this release (each logs `schema: verified`). To
see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0188_billing_basic_repository_seats.sql';
SELECT pg_get_constraintdef(oid) FROM pg_constraint
 WHERE conrelid = 'public.storage_repository_accounts'::regclass AND conname = 'storage_repository_accounts_plan';
SELECT pg_get_functiondef('public.cxt_billing_put_repository_policy(text, text, bigint)'::regprocedure) LIKE '%''basic'' THEN new_included = 10737418240%';  -- true
```

0188 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0188 (`schema mismatch`). As it changes no row, a fault
is fixed forward; going back means restoring the backup taken before
`--apply`.

### Upgrading to 0187

A database that holds 0185 needs only 0187. It adds two empty tables,
`setting_change_requests` and `setting_change_emails`, and changes no row:
from this release a member who may not change a setting of a repository or an
organization can ask, by e-mail, the people who may. Creating two empty
tables takes no lock on an existing table and runs in milliseconds at any
database size, so the API is never blocked by it.

The window is the one for [0176](#upgrading-to-0176) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0187.sql` as the migration principal (one
`NOTICE` per principal with rights on `repos`), check without `--apply`, and
deploy both services of this release. Without the rights step every request
answers "internal server error" (the log says `permission denied for table
setting_change_requests`). The requests are sent through the invitation
e-mail configuration (`RESEND_API_KEY`, `RESEND_FROM`, `CXT_WEB_URL`); a
server without it answers them `503 email_unavailable`.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0187_setting_change_requests.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.setting_change_requests', 'INSERT'),
       has_table_privilege(r.oid, 'public.setting_change_emails', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0187 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0187 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0185

A database that holds 0184 needs only 0185. It adds the function
`cxt_storage_move`, points the trigger function
`cxt_storage_ownership_change` at it, and rewrites the blob part of the views
`storage_source_objects` and `storage_repository_source_objects` (0179); it
changes no row and adds no table.

When a repository changes space (a transfer, or a repo that joins a
repository of another space), each space's storage is reconciled as before,
but the space gets one `ownership.changed` ledger row instead of one per
object. Its `delta_bytes` is the sum of the changes and its `bytes_after` the
new total. Its `object_key` names what moved and how many objects changed:
`repository:<repository id>;objects=<n>`, or `repo:<repo id>;objects=<n>`.
The objects are written with one `DELETE` and one `INSERT` per space.

- The row covers every difference the space has at that moment: an object
  that had drifted from its source before the move is corrected by it and
  counted in its row, as 0178 counted it in an `ownership.changed` row of its
  own.
- If one statement moves several repositories, the row names the first
  repository whose trigger ran; the others find nothing left to change and
  write no row.
- A space that 0179 has not measured yet is reconciled as before 0185: its
  first reconciliation is corrective, writes a row per object and measures
  it.
- The repository accounts of 0179 are reconciled as 0179 does it. A transfer
  does not change them; a repo that joins another repository moves what it
  holds between the two repositories' accounts.

The two views measured each document once per repository row that names it
and sorted the joined rows, bodies included: 33 MB spilled to disk for
58,470 documents. They now pick the distinct documents first and measure each
once. Their rows are the same.

With 0178 the first transfer on production (58,470 objects, 0.1 CPU) took
about two minutes and wrote 58,471 ledger rows to each space; uploads and
cleanups of both spaces waited for it. Measured locally on one core limited
to 0.1 CPU, the same move of 58,470 documents took 23 to 28 s with 0178 and
wrote 116,942 ledger rows, and took 8 to 9 s with 0185 and wrote 2. Most of
what is left is inserting the objects into the new space (each insert checks
the space's account row through its foreign key) and reading the space's
documents once.

The ledger rows the product reads are unchanged in meaning: the usage report
shows the move as one change of the summed size, and the byte-hours of a
pay-as-you-go space are the same, since all rows of one transaction share one
time and only the last running total of a transaction counts. Uploads,
deletions and a corrective reconciliation (`cxt_storage_reconcile`, the
"reconcile" button and the storage worker) still write one row per object.
Rows written before 0185 stay as they are.

The function runs with the caller's rights, as 0044's storage functions do,
and writes only columns the runtime role may already write, and `CREATE OR
REPLACE` keeps owners and grants, so there is no rights step. The window is
the one for [0179](#upgrading-to-0179), and 0185 needs nothing after
`--apply`. When it ships with 0179 to 0184, apply them in the same window; the
rights scripts of those migrations run as their sections say.

Locks: `CREATE OR REPLACE VIEW` takes an `ACCESS EXCLUSIVE` lock on each of
the two views until the migration commits, so any reconciliation or upload
trigger that reads them waits for it; the function changes take the locks of
`CREATE FUNCTION` only. The migration runs in well under a second whatever the
size of the tables. It sets `lock_timeout` to 5 s, so it fails, changing
nothing, rather than queue behind a long reader; with the services stopped
nothing should be reading. To see that it worked:

```sql
SELECT pg_get_functiondef('cxt_storage_ownership_change()'::regprocedure) LIKE '%cxt_storage_move%';  -- true
```

0185 is fixed forward: a previous release reads the ledger the same way.

### Upgrading to 0184

A database that holds 0183 needs only 0184. It adds the empty table
`anchored_session_replaced_reports` and the column
`repositories.replaced_report_retention_days`, NULL in every row, and changes
no row. Adding a column with no default rewrites no row, but it holds the
`ACCESS EXCLUSIVE` lock on `repositories` until the migration commits, and
its `CHECK` reads every row of the table under that lock (about 15 ms for
400,000 rows). The API and MCP are stopped during the window anyway, so no
request waits on it. From this release a session report that leaves out records
the stored one held is still taken, but the report it replaces is kept with
its conversation, with no time limit unless a manager of the repository sets
a retention period, instead of the conversation being deleted at once; see
[Recovering a replaced session report](#recovering-a-replaced-session-report).

The window is the one for [0176](#upgrading-to-0176) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights and check it reads back, apply with the operator image of
this release (`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0184.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and deploy
both services of this release (each logs `schema: verified`).

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0184_anchored_session_replaced_reports.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.anchored_session_replaced_reports', 'INSERT'),
       has_table_privilege(r.oid, 'public.anchored_session_replaced_reports', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0184 is fixed forward.

### Upgrading to 0183

A database that holds 0182 needs only 0183. Pro is now sold for each writer
of a space, with 10 GiB for each seat, and Basic is sold no more (see
[pricing](PRICING.md)). 0183 replaces `cxt_billing_put_policy` so that it
puts Pro on a space for any whole number of seats from 1 to 1,000, and no
longer Basic, and makes a repository's plan Free's 1 GiB or none
(`storage_repository_accounts` and `cxt_billing_put_repository_policy` no
longer take Basic; a repository account on Basic, which no release put there,
is put back on Free). It also keeps each subscription's PayPal payer, with a
unique index that lets one payer have the launch promotion once. `CREATE OR
REPLACE` keeps the functions' owners and the rights
`schemas/db/runtime_rights/0175.sql` and `0179.sql` gave, so there is no
rights step. It changes no other row.

A Basic or Pro subscription bought at the earlier prices would no longer be
followed by this release: its PayPal plan is none of the new ones, and the
space would keep storage nobody pays for. 0183 stops, changing nothing, with
`a Basic or Pro subscription at the earlier prices is still live: end it
before 0183`, while one is active, approved, suspended, cancelled with paid
time left, or awaiting approval since less than three days. A subscription
an enterprise's Enterprise plan ended (`ended_at`, 0182) is not live, whatever
PayPal says, and does not stop it. Before the
window, look, as the operator (read only):

```sql
SELECT provider, tier, status, count(*), max(current_period_end) AS paid_until, max(created_at) AS latest
  FROM billing_subscriptions
 GROUP BY provider, tier, status
 ORDER BY provider, tier, status;
```

Only `enterprise` rows, or `basic` and `pro` rows that ended, may remain. End
an operator grant with `cxt-admin billing-grant --revoke GRANT_ID --actor NAME
--apply` and give it again with this release (`--space SLUG`, at least the
seats its writers need). Cancel a PayPal one at PayPal and refund what is
owed; with billing off, as before this release, there is none.

Create the four Pro plans at PayPal before the window (`TIERS=PRO
scripts/paypal-billing-setup.sh sandbox|live OUT_DIR`, with `PRODUCT_ID` of
the existing product) and set the four `PAYPAL_PLAN_PRO_*` variables of
`cxthub-api` to them; the `PAYPAL_PLAN_BASIC_*` variables are read no more
and may be deleted. A plan the server does not find at PayPal at the new
prices refuses checkout and is logged (`billing: plans refused for checkout
...`); billing stays off while `PAYPAL_ENV` is empty.

The window is the one for [0182](#upgrading-to-0182), and 0179 to 0183 ship
together in one: stop the API and MCP,
take a schema-only backup with rights, apply with the operator image of this
release (`{"mode":"apply","applied":1,"verified":true}`), check without
`--apply`, and deploy both services of this release (each logs `schema:
verified`). To see that it worked:

```sql
SELECT version FROM schema_migrations WHERE version = '0183_billing_pro_seats.sql';
SELECT pg_get_functiondef('public.cxt_billing_put_policy(text, text, bigint)'::regprocedure) LIKE '%10737418240000%';  -- true
```

0183 is fixed forward.

### Upgrading to 0182

A database that holds 0181 needs only 0182. It adds the column `ended_at` to
`billing_subscriptions` and the empty table `billing_coverage_refunds`, lets
`billing_state` also keep when the operator was last told about each space or
enterprise (so an operator alert repeats at most once a day, across restarts),
adds `billing_subscriptions.paypal_env` (the PayPal environment a subscription
was made in) and `billing_coverage_refunds.claimed_until` (a pass claims a
refund before settling it, so two processes never settle one), and changes no
row. Billing records the environment of each subscription it stores from
then on. The subscriptions stored before have none, and nothing guesses it:
before switching to live, in the window, record them as the sandbox ones they
are, once, as the operator:

```sql
UPDATE billing_subscriptions SET paypal_env = 'sandbox' WHERE provider = 'paypal' AND paypal_env IS NULL;
```

Billing that runs in live then ends a subscription recorded as made in the
sandbox, but only once live PayPal answers that it does not know it (it no
longer entitles; there is nothing to cancel or refund), and settles its
coverage refund with nothing to refund. Billing that runs in sandbox never
ends a subscription or gives up a refund for its environment, so a server set
to sandbox by mistake changes no live subscription: a refund PayPal does not
know then goes to the operator (`billing: operator alert: refund by hand`). A
subscription with no recorded environment is never ended for it. From this release an organization that joins an enterprise
on Enterprise is on Enterprise at once: its own plan ends there and then, the
days of its period left are refunded from its last payment, and it is on Free
should it leave the enterprise.

The window is the one for [0179](#upgrading-to-0179) with this release's
rights step: run `schemas/db/runtime_rights/0182.sql` after `--apply` (one
`NOTICE` per principal with rights on `repos`). When 0177 to 0182 ship
together, apply them in the same window and run their scripts in order. With
billing on, the first pass after the deploy ends the own plans of
organizations their enterprises already cover, and refunds them; the log says
`billing: refunded` for each, and `billing: operator alert: refund by hand` for
a payment PayPal no longer refunds.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0182_billing_coverage_refunds.sql';
SELECT state, count(*), sum(refund_cents) FROM billing_coverage_refunds GROUP BY state;
```

0182 is fixed forward: a previous release ignores the column and the table,
and would let an ended plan entitle again until its period ends.

### Upgrading to 0181

A database that holds 0180 needs only 0181. It adds the function
`cxt_release_repository_path` and changes no row. From this release an owner
of a namespace can give a repository's old address to another repository of
the namespace, and cxt keeps the content ID the server gives it.

The window is the one for [0179](#upgrading-to-0179) with this release's
rights step: run `schemas/db/runtime_rights/0181.sql` after `--apply` (one
`NOTICE` per principal with rights on `repos`). When 0177 to 0181 ship
together, apply them in the same window and run their scripts in order.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0181_repository_path_release.sql';
SELECT r.rolname, has_function_privilege(r.oid, 'public.cxt_release_repository_path(text[], text)', 'EXECUTE'),
       has_table_privilege(r.oid, 'public.repository_path_aliases', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0181 is fixed forward: a previous release does not call the function, and a
repository that took over an old address keeps it.

### Upgrading to 0180

A database that holds 0179 needs only 0180. It adds the empty table
`enterprise_join_requests` and changes no row. From this release an
organization joins an enterprise by request and acceptance (an owner of both
still joins at once), only the enterprise's owners and admins remove one, an
organization is shown only to its members.

The window is the one for [0179](#upgrading-to-0179) with this release's
rights step: run `schemas/db/runtime_rights/0180.sql` after `--apply` (one
`NOTICE` per principal with rights on `repos`). When 0177 to 0180 ship
together, apply them in the same window and run the scripts in order.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0180_enterprise_join_requests.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.enterprise_join_requests', 'INSERT'),
       has_table_privilege(r.oid, 'public.enterprise_join_requests', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0180 is fixed forward: a previous release ignores the table.

### Upgrading to 0179

A database that holds 0178 needs only 0179. It counts storage by repository as
well as by space:

- Each repository gets a storage account that counts everything it holds,
  including a document it shares with another repository of its space
  (Free's 1 GiB limits one repository). A space's account still counts what
  the space holds once (Pro's storage is shared by the space's
  repositories).
- Both accounts now also count the bodies of session reports and of notes,
  which users upload and can delete. What the server derives (the Git host's
  records, read indexes, usage counters) is not counted.
- Billing puts a repository's policy through `cxt_billing_put_repository_policy`
  only: Free's 1 GiB, or none where its space's Pro, its enterprise's
  Enterprise or a plan the operator provisioned covers it. A repository that
  existed before 0179 and holds more than 1 GiB when billing first puts Free
  on it may hold up to 10 GiB for 7 days; then, past 1 GiB, it takes no new
  upload until it holds less or its space has Pro. Nothing is deleted, and
  everything stays readable.
- It corrects `cxt_billing_put_policy` (0175), which let a policy with no plan
  but with bytes included through, and keeps the rights 0175.sql gave it.
  0183 then puts Pro by seat and takes Basic away, from spaces and from
  repositories.

0179 measures nothing itself: it creates the tables, views, functions and
triggers, adds the column `measured` to `storage_accounts`, and gives every
space and every repository that exists an unmeasured account, one row each.
It takes well under a second whatever the database holds (47 ms on 58,464
objects in one space) and holds its locks only that long: `ACCESS EXCLUSIVE`
on `storage_accounts` for the new column and its default (both change only
the catalog), `SHARE ROW EXCLUSIVE` on `anchored_sessions` and
`anchored_notes` for their new triggers, and the replaced views.

The storage worker (in `cxt-worker`, or in the API without external workers)
then measures each space and repository once, in the background, with the
single-pass reconcile of 0178: one at a time, each in its own transaction,
with a pause between them and at most 20 s of each minute, spaces first. The
flag `measured` is its progress, so a restart resumes where it stopped. It
logs `storage: first measurement: N spaces and repositories to measure`, then
what each minute measured and how many are left, and
`storage: first measurement done: every space and repository is measured`.
A space or repository whose measurement fails waits before it is tried
again (from a minute, doubling, up to six hours, in `measure_after`), and the
others go on; at five failures the log says `storage: operator alert: the
first measurement of ... failed 5 times`. When every space or repository due
is locked by uploads, the worker waits for the oldest, at most two seconds,
so none is passed over for good. The daily reconciliation waits while the
first measurement has work to do, and goes on once what is left only waits
after failures. Until a space or repository is measured no limit refuses its uploads, and the billing page shows it as
metering; a repository that predates the limits gets its 7 days' grace when
it is measured, if billing put Free on it before. A space or repository made
after 0179 starts measured. While the worker measures a space or repository,
an upload to it waits for that transaction: on 58,464 objects in one space
on one CPU, 0.4 s for the space and 1.8 s for its repository, which holds
every object anew (a review measured 0.9 s and 2.8 s on one core); the other
600 took 1.2 s in all. On production's 0.1-CPU database expect roughly ten
times that: an upload to the space or repository being measured may wait
20 to 30 seconds, once, while its first measurement runs.

A previous release does not start on a database with 0179, and this release
does not start before 0179 is applied, so the window is the one for
[0176](#upgrading-to-0176) with this release's rights step:
stop the API and MCP of the previous release, take a schema-only backup with
rights and check it reads back, apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0179.sql` as the migration principal (one `NOTICE`
per principal with rights on `repos`), check without `--apply`, and deploy
both services of this release (each logs `schema: verified`). With billing on,
the first pass after the deploy puts each repository's policy within five
minutes.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0179_repository_storage.sql';
SELECT (SELECT count(*) FROM storage_repository_accounts) AS accounts, (SELECT count(*) FROM repositories) AS repositories,
       (SELECT count(*) FROM storage_repository_accounts WHERE current_bytes > 1073741824) AS over_free;
-- What the worker has left to measure: 0 once it logs that it is done.
SELECT (SELECT count(*) FROM storage_accounts WHERE NOT measured) AS spaces,
       (SELECT count(*) FROM storage_repository_accounts WHERE NOT measured) AS repositories;
SELECT r.rolname, has_column_privilege(r.oid, 'public.storage_repository_accounts', 'current_bytes', 'UPDATE') AS measures,
       has_column_privilege(r.oid, 'public.storage_repository_accounts', 'plan', 'UPDATE') AS writes_plan,
       has_function_privilege(r.oid, 'public.cxt_billing_put_repository_policy(text, text, bigint)', 'EXECUTE') AS puts_policy
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0179 is fixed forward.

### Upgrading to 0178

A database that holds 0177 needs only 0178. It replaces the function
`cxt_storage_reconcile` and changes no row. The version of 0044 applied each
object of a space with its own update of the space's `storage_accounts` row;
within one transaction every update leaves the earlier row version behind, so
reconciling N objects took time in proportion to N squared, and the deferred
quota check ran once per object at commit. 0177 ran for well over an hour on
production for 58,464 objects, and a transfer of a large repository would take
as long (both its spaces are reconciled), longer than a web request lasts. The
new version walks the differences once, writes each object by its key, and
updates the account row once at the end, with the same objects, ledger rows
and totals. On one CPU, a space gaining 24,000 objects took 62 s before and 1 s
after, and moving them to another space 115 s before and 2 s after.

Apply it before moving a large repository to another space. `CREATE OR
REPLACE` keeps the function's owner and grants, so there is no rights step.
The window is the one for [0177](#upgrading-to-0177): stop the API and MCP,
take a schema-only backup with rights, apply with the operator image of this
release (`{"mode":"apply","applied":1,"verified":true}`), check without
`--apply`, and deploy both services of this release. To see that it worked:

```sql
SELECT pg_get_functiondef('cxt_storage_reconcile(text,boolean)'::regprocedure) NOT LIKE '%cxt_storage_apply%';  -- true
```

0178 is fixed forward: a previous release calls the function the same way.

### Upgrading to 0177

A database that holds 0176 needs only 0177. It gives every repository without
a space (`owner_namespace_id` NULL, made before spaces existed) the personal
space of the user its address names (`owner_username`). Such repositories
were found by their address alone, and everything per space skipped them:
storage accounting, the plan of the space and its limit, the billing page and
repository transfers. The address stays and keeps resolving. The trigger of
0044 reconciles each space a repository joins in the same transaction, so its
storage counts from the commit.

Before the window, look at what it will do, as the operator (read only):

```sql
SELECT r.owner_username || '/' || r.slug AS address, u.id AS user_id, n.id AS space,
       (SELECT kind FROM namespaces WHERE slug = r.owner_username) AS name_held_by
  FROM repositories r
  LEFT JOIN users u ON u.username = r.owner_username
  LEFT JOIN namespaces n ON n.kind = 'user' AND n.user_id = u.id
 WHERE NULLIF(r.owner_namespace_id, '') IS NULL;
```

A user named so who has no personal space yet gets one, as 0037 gave every
user of its time (`ns_` and the md5 of `user:` and the user id). A row whose
address names no user, or a name another space already holds, stops 0177 with
`repositories without a space name no user with a personal space`, and nothing
changes: settle that address and run the window again. A repository that
joins a Free space is held to Free's limit from the commit; give it a plan, or
move it, in the same window if it holds more.

The window is the one for [0176](#upgrading-to-0176) without a rights step (0177
adds no table): stop the API and MCP, take a schema-only backup with rights,
apply with the operator image of this release
(`{"mode":"apply","applied":1,"verified":true}`), check without `--apply`, and
deploy both services of this release. To see that it worked:

```sql
SELECT count(*) FROM repositories WHERE NULLIF(owner_namespace_id, '') IS NULL;  -- 0
```

0177 is fixed forward: a previous release reads the spaces it set.

### Upgrading to 0176

A database that holds 0175 needs only 0176. It adds the empty table
`repository_transfers` and changes no row. Before it, moving a repository to
another creator happened at once and needed authority over both spaces; from
this release the creator side asks, the destination accepts or declines, and
only an acceptance moves the repository (the old address keeps resolving).
The previous release's immediate route
(`POST /api/v1/repositories/{id}/transfer-namespace`) is gone.

The window is the one for [0175](#upgrading-to-0175) with this release's
rights step: stop the API and MCP of the previous release, take a schema-only
backup with rights and check it reads back, apply with the operator image of
this release (`{"mode":"apply","applied":1,"verified":true}`), run
`schemas/db/runtime_rights/0176.sql` as the migration principal (one
`NOTICE` per principal with rights on `repos`), check without `--apply`, and
deploy both services of this release (each logs `schema: verified`).

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0176_repository_transfers.sql';
SELECT r.rolname, has_table_privilege(r.oid, 'public.repository_transfers', 'INSERT'),
       has_table_privilege(r.oid, 'public.repository_transfers', 'DELETE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0176 cannot be rolled back by deploying the previous release: its API, MCP and
`cxt-admin migrate` verify the migration catalog at start and refuse a
database that holds 0176 (`schema mismatch`). Going back means restoring the
backup taken before `--apply`.

### Upgrading to 0175

A database that holds 0174 needs only 0175. Before it, billing could not put
its policies on a space in production: the runtime principal may not write
the policy columns of `storage_accounts`, and with billing on every pass
logged `billing: periodic pass: ERROR: permission denied for table
storage_accounts (SQLSTATE 42501)`. 0175 adds the function
`cxt_billing_put_policy` (see [separate database principals](#separate-database-principals)) and changes no
row, table or constraint. It accepts only billing's own policies, leaves a
plan the operator provisioned (`team`, `enterprise`) as it is, and writes each
change to the storage ledger with reason `policy.billing`.

The two releases do not share a database, so the window is the one for
[0174](#upgrading-to-0174) with a rights step: stop the API and MCP of the
previous release, take a schema-only backup with rights and check it reads
back, apply with the operator image of this release (`{"mode":"apply",
"applied":1,"verified":true}`), run `schemas/db/runtime_rights/0175.sql` as
the migration principal (one `NOTICE` per principal that writes `repos`),
check without `--apply`, and deploy both services of this release (each logs
`schema: verified`). Billing may stay off throughout; once it is on, each
space's policy follows the rules within five minutes.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0175_billing_policy_function.sql';
SELECT r.rolname, has_function_privilege(r.oid, 'public.cxt_billing_put_policy(text, text, bigint)', 'EXECUTE')
  FROM pg_roles r
 WHERE r.oid IN (SELECT (aclexplode(c.relacl)).grantee FROM pg_class c WHERE c.oid = 'public.repos'::regclass);
```

0175 is fixed forward.

### Upgrading to 0174

A database that holds 0173 needs only 0174. It changes two constraints of
`billing_subscriptions`: `subject_kind` may be `repository`, and a live
subscription (pending, approved, active or suspended) must follow the units
(Basic on a repository, Pro on a namespace, Enterprise on an enterprise); an
ended one keeps what it was. It changes no row, creates no table and needs no
rights script. A live operator grant that breaks the units (Enterprise on a
namespace, say) makes it fail: end such a grant first with `cxt-admin
billing-grant --revoke`.

The two releases do not share a database, so the window is the one for
[0173](#upgrading-to-0173) without step 5 (the rights): stop the API and MCP
of the previous release, take a schema-only backup with rights and check it
reads back, apply with the operator image of this release (`{"mode":"apply",
"applied":1,"verified":true}`), check without `--apply`, and deploy both
services of this release (each logs `schema: verified`). With billing off
nothing else changes. With billing on, each space's policy follows the new
rules within five minutes: a space without Pro is measured only (the Free
plan's 1 GiB cap that 0173 put on spaces is taken off), and the
organizations of an enterprise on Enterprise have no limit.

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0174_billing_units.sql';
SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint
 WHERE conrelid = 'billing_subscriptions'::regclass
   AND conname IN ('billing_subscriptions_subject_kind_check', 'billing_subscriptions_unit');
```

0174 is fixed forward.

### Upgrading to 0173

A database that holds 0172 needs only 0173. It adds the three billing tables
(see [pricing](PRICING.md)) and lets `storage_accounts.plan` hold `basic`,
`pro` and `enterprise_pool`; it changes no row and destroys nothing. The two releases
still do not share a database:

- A server of the previous release does not start on a database with 0173:
  `database contains migration "0173_billing.sql" absent from this image`.
- A server of this release does not start before 0173 is applied:
  `migration "0173_billing.sql" is not applied`.
- The operator image of the previous release cannot apply 0173.

So, in a window, as for [0172](#upgrading-to-0172):

1. Build the operator image and the API and MCP images of this release before
   the window, and keep automatic deploys of both services off.
2. Stop the API, MCP and worker of the previous release.
3. Take a backup with owners and rights, and check that it reads back.
4. Apply with the operator image of this release: `--apply` prints
   `{"mode":"apply","applied":1,"verified":true}`.
5. Give the runtime principals their rights on the new tables:
   `psql "$CXT_POSTGRES_DSN" -v ON_ERROR_STOP=1 -f schemas/db/runtime_rights/0173.sql`.
6. Check without `--apply`.
7. Start the API, MCP and worker of this release; each logs `schema: verified`.
   On Render, check that `cxthub-mcp` started a new deploy of this release
   after it was resumed, as for 0172.

Billing stays off until its variables are set (`deploy/RENDER.md`). Once it
is on, every space without an operator-provisioned plan gets the plan of its
own subscription (or of its enterprise's Enterprise), Free (1 GiB) without
one, within five minutes: before turning billing on, give the operator's own
spaces and enterprises Enterprise with `cxt-admin billing-grant`, and check
that no other space you mean to keep writable holds more than its plan (`SELECT namespace_id, current_bytes FROM storage_accounts
ORDER BY current_bytes DESC`).

To see that it worked, as the operator:

```sql
SELECT version FROM schema_migrations WHERE version = '0173_billing.sql';
SELECT grantee, table_name, string_agg(privilege_type, ', ' ORDER BY privilege_type)
  FROM information_schema.role_table_grants
 WHERE table_name IN ('billing_subscriptions', 'billing_events', 'billing_state') GROUP BY 1, 2;
```

0173 is fixed forward. If the previous release must run again, restore the
backup of step 3 as for 0172.

## Moving a repository to another address

A repository is stored under the hash of the address it was first connected
with. One connected against a development server keeps that address when its
database is served elsewhere: its clones reach the server through a
[transport endpoint](../cli/TRANSPORT_MIGRATION.md), and a clone set up with the
server's own address is refused. `cxt-admin repo-address` gives the stored
repository the address its workspace is reached at now. It runs on PostgreSQL,
against a database of exactly this release (run `migrate --apply` first), with
the operator credential in `CXT_POSTGRES_DSN`:

```sh
cxt-admin repo-address --list
cxt-admin repo-address --from http://localhost:5173/acme/project --to https://cxthub.io/acme/project
cxt-admin repo-address --from http://localhost:5173/acme/project --to https://cxthub.io/acme/project --apply
```

The operator image runs `migrate` by default; name the executable instead:
`docker run --rm --read-only --env CXT_POSTGRES_DSN --entrypoint /app/cxt-admin "$CXT_MIGRATE_IMAGE" repo-address --list`.

- `--list` prints each stored repository's identifier, address and workspace.
- Without `--apply` the move runs in a transaction that is rolled back and
  prints what it would change (`changed`), what it leaves (`kept`) and how many
  finished document jobs it removes. With `--apply` the same transaction
  commits.
- The new address must name the workspace the stored repository belongs to,
  and nothing may be stored under it yet.
- Every column that names the old identifier is given the new one in one
  statement, with the tables' own triggers off, and nothing outside what is
  left may name the old identifier at the end. Storage is counted by owner and
  content hash, which a move does not change.
- Left as they are: conversation content (what was said, addressed by its
  hash) and what records what happened (migration, ownership, storage ledger
  and audit records).
- A document of the repository that is still being finished stops the move;
  finished document jobs are removed, since their identifiers are computed from
  the repository's.
- Stop the API, MCP and worker processes and take a backup first, as for a
  migration. The command waits at most 15 seconds for locks, and a running
  process keeps what it read in memory.

Then, on each computer with a clone, run `cxt setup <new address>`: it moves the
clone's origin when its endpoint pins the workspace the server names under the
new address.

## Ranges a branch push opened

The server no longer opens the part of a session after its last commit when a
branch it passed through is pushed, and what it opened that way before is kept
as stored but counts for nobody but the uploader (see "Who reads what" in
[ARCHITECTURE.md](ARCHITECTURE.md#who-reads-what)). That needs no migration,
and the services need not be stopped, but every process of this release that
reads or writes publications must still be deployed in the same window, and
the audit command run after them:

1. Deploy the API (`cxtd`, `cxthub-api` on Render) and the MCP server
   (`cxt-mcp`, `cxthub-mcp`) of this release, each by hand to its mirror's
   commit exported from the same source commit. Each reads publications
   through the same rule, and one left on the previous release keeps serving
   what is now hidden, the API on the web and the MCP server to teammates' AI
   tools.
2. Where the bounded workers profile runs
   (`CXT_EXECUTION_PROFILE=bounded-workers-v1`), deploy the worker
   (`cxt-worker`) of the same commit in the same window. The publication rule
   runs on each upload, in the API, and on each read of the Git hosting
   provider, which `cxt-worker` runs in that profile and `cxtd` runs
   otherwise, as on Render. A worker or an API left on the previous release
   keeps opening parts by branch push, their token counts open, and a
   `--refresh-usage` run before it is gone does not reach what it opens
   after.
3. Check that each process is live on that commit, `cxthub-mcp` in particular
   (see step 7 of [Upgrading to 0172](#upgrading-to-0172)), and deploy by hand
   the one that is not.
4. Only then run, on PostgreSQL, as the API's account, while they serve:

   ```sh
   cxt-admin publications --by branch-push
   cxt-admin publications --by branch-push --reopen --refresh-usage
   ```

   The operator image runs `migrate` by default; name the executable, as for
   `repo-address`: `docker run --rm --read-only --env CXT_POSTGRES_DSN
   --entrypoint /app/cxt-admin "$CXT_MIGRATE_IMAGE" publications --by
   branch-push`. On Render the database takes no connection from
   outside (`ipAllowList: []`): the job of `deploy/render-publications.yaml`
   runs the command from inside its network with the connection string of
   `cxthub-api`, its options given as `PUBLICATIONS_` variables (see
   "Deploying the release that stops opening by branch push" in
   `deploy/RENDER.md`).

- Without `--reopen` or `--refresh-usage` nothing is written. Per repository
  (`--repo ID` for one) the audit lists each session with a range a branch
  push opened (uploader, records and events, when, branch), the records and
  events of it no range that counts covers any more, the sub-sessions spawned
  where only such a range opened, or in a parent another account reported, of
  which something is hidden (`spawn_stored` is false when nothing stored of
  the parent covers the spawn point, as when the parent was removed), and the
  push records of those branches: `seen_at`, when the server's read saw the
  branch move, beside `committed_at` of the commit it moved to.
- By default the command prints a summary of the audit whose size has a
  bound whatever the data (as text, at most about 500 lines), so that a job
  log holds all of it: per repository the sessions that hide records or events
  with their hidden record and event counts, the sub-sessions grouped by
  parent (how many, what they hide, the parent's records they were spawned
  at, a few of their identifiers), and the push records per branch (how
  many, first and last seen, the last commit), each list its largest entries
  first and the rest counted, then the totals. A sub-session with a
  branch-push range of its own is counted in both lists. `--json` prints the
  summary as JSON, with the same bound on its entries but about ten times the
  lines: give a job log the text.
- `--detail` (`PUBLICATIONS_DETAIL=true`) prints the whole audit instead,
  every session, range, sub-session and push, as text or with `--json` as
  JSON. A repository with many sub-sessions makes that thousands of lines,
  which a job log may cut: Render's log rate limit drops what comes after
  the first few thousand. Read the detail where the whole output is kept,
  such as a file the command's output is redirected to, not in a job log.
- The last line, on standard error, says the run finished and what it
  changed: `publications: finished: N repositories listed; nothing was
  changed`, or `...; reopened M sessions; usage open flags computed again`.
  An output without it was cut, or the run failed with the error printed
  instead.
- `--reopen` runs the publication rule once for each repository listed and
  says which sessions it added to. It only adds what commits and spawn points
  open now: a sub-session that a run met before its parent, whose only stored
  range is therefore a branch push, gets back the spawned range its parent's
  pushed commit grants. What it lists as hidden is read after that run.
- `--refresh-usage` computes the open flags of the token counts of the
  sessions listed again, from what counts; until then a profile can count
  their hidden slots for other readers. It writes nothing else and moves no
  repository revision.
- Both switches write through the service as the server's own workers do,
  declaring the document identities this server knows, so a repository that
  requires manifest-root documents (`cxt-manifest-sha256-v1`) takes their
  writes. The command writes the repositories it lists one at a time, in
  identifier order, each in transactions of its own: a run that stops with
  an error keeps what it wrote to every repository listed before the one it
  names, and may have reopened that one. The release before stopped that way
  at the first repository that requires manifest-root documents, with
  `document identity upgrade required`, having reopened and refreshed those
  before it. Running it again is safe, as the rule only adds, but its count
  leaves out the sessions the run that stopped reopened: it counts only what
  it adds itself. `--detail` lists the repositories in identifier order, so
  those it lists before the one an error named are the ones that run may
  have written.
- Undo: the ranges are still stored. Counting them again, or those stored
  before a date, is a change of `AnchoredPublishedRange.Honoured` alone.

## Recovering a replaced session report

A session report replaced by one that no longer names the earlier
conversation (a reading of the tool's records that lacked them) takes that
conversation out of the session: the uploader's own copy under
`.cxt/sessions` is replaced too, and before migration 0184 the documents the
earlier report named were deleted with the replacement when no other report
named them. A point-in-time copy of the database from before the replacement
still holds both.
`cxt-admin export-anchored-session` reads the report and its conversation from
that copy and writes them as cxt keeps a session it sent, under a new session
identifier; `cxt segments resend` then sends that copy to the server as a
session of its own, beside the one the server holds, which is left as it is.

### What the server keeps after a replacement that drops records

From migration 0184, when a report replaces one whose records it does not
all hold, the server still stores the new report, but keeps the one it
replaces as it was stored (archive mark included), with every conversation
document it names. It keeps them with no time limit by default. A manager of
the CXTHub repository may set a retention period on the repository's settings
page ("Keep replaced session reports"), a whole number of days from 1 to
3650; it is stored in `repositories.replaced_report_retention_days`, and each
change writes the audit entry `repository.replaced_report_retention.updated`
in an organization's repository. A report drops records when it holds fewer
records than the stored one, or when a record that ends one of the stored
report's ranges is named at an earlier position, or another record is named
in its place (`domain.AnchoredRecordsDropped`; a tool that began the
session's file anew sends such a report even when it is longer). A
replacement that drops nothing deletes, as before, the documents it no longer
names. The API logs each report it keeps:

```text
session report <repo> claude <id>: revision 60 (5 records) replaces revision 59 (100 records) and drops records; revision 59 is kept with its 3 conversation document(s) for the repository's retention period, with no time limit unless one is set
```

Nothing reads a kept report: the Sessions tab, the session's conversation,
search and MCP read the stored report, and no route serves a
document by its hash. Its documents stay in `repo_blobs`, so they keep
counting toward the space's storage until they are deleted, as they did
before the replacement. Once a minute the API's `replaced-report-maintenance`
worker reads each repository's period and deletes each kept report replaced
longer ago than it, then each document it named that no stored report and no
other kept report names, and logs
`replaced session reports: repository <repo>: deleted ...`. Removing the
session from the server deletes its kept reports, and the documents only they
named, at once. A repository with no period, and a session of a `repos` row
that belongs to no CXTHub repository, keep their reports until the session is
removed. A change of the period applies at the next run: shortening it
deletes, within a minute, the kept reports already older than the new period.
A repository under a legal hold of its enterprise (migration 0201) keeps its
kept reports whatever its period. An enterprise's retention period also
deletes the kept reports of its organizations' repositories that were
replaced longer ago than that period, whichever period is shorter.

To find what the server keeps, as the account that applied the migrations
(no account that only reads `repos` may read the table) or the server's
writing account:

```sql
SELECT k.repo_id, k.provider, k.session_id, k.revision, k.replaced_by, k.replaced_at,
       w.replaced_report_retention_days AS retention_days, (k.body->>'records')::int AS records, k.body_hash, k.archived_at,
       k.uploader, s.revision AS stored_revision, (s.body->>'records')::int AS stored_records
  FROM anchored_session_replaced_reports k
  JOIN repos r ON r.id = k.repo_id
  LEFT JOIN repositories w ON w.id = r.repository_id
  LEFT JOIN anchored_sessions s USING (repo_id, provider, session_id)
 WHERE k.provider = 'claude' AND k.session_id = '<id>'
 ORDER BY k.revision;
```

To keep one longer while it is looked at, ask a manager of the repository to
clear the retention period (empty field) or set a longer one before the next
run; the period applies to every kept report of the repository's sessions.

A kept report is recovered with the steps below, with two differences. The
copy of step 1 may be made at any moment while the server keeps it, also
after the replacement, which extends recovery past the plan's point-in-time
window. Step 3 adds `--replaced-revision <revision>`: the export then reads
that kept revision instead of the stored report, with the same checks, and
its output adds `replaced_by` and `replaced_at`. A revision
the server does not keep is refused, with the query that lists what it keeps.

### Recovering from a point-in-time copy

1. Make the copy: on Render, the production database's point-in-time
   recovery, to a moment before the replacement, as a new database. The
   session's `.cxt/sessions/<tool>/<id>/log.jsonl` says when each report was
   sent and its `server_hash`. In the copy's access control allow only the
   public IP address of the computer that runs the export. Production keeps
   taking no connection from outside.
2. As the copy's own user (`psql` with its external URL), check that it holds
   the report meant, and whether it was archived, then make an account that
   may only read:

   ```sql
   SELECT s.repo_id, s.revision, s.body_hash, s.updated_at, s.archived_at,
          s.uploader, u.username,
          jsonb_array_length(s.body->'content'->'parts') AS parts
     FROM anchored_sessions s LEFT JOIN users u ON u.id = s.uploader
    WHERE s.provider = 'claude' AND s.session_id = '<id>';
   CREATE ROLE cxt_export LOGIN PASSWORD '<new password>';
   GRANT CONNECT ON DATABASE <database> TO cxt_export;
   GRANT USAGE ON SCHEMA public TO cxt_export;
   GRANT SELECT ON ALL TABLES IN SCHEMA public TO cxt_export;
   ALTER DATABASE <database> SET default_transaction_read_only = on;
   ```

   If the copy takes no other role, use its own user. The export's
   connections are read-only by default whoever connects, and its reads run in
   one read-only transaction.
3. Build the command of this release and export into the clone, as that
   account:

   ```sh
   (cd backend && go build -tags postgres -o "$HOME/cxt-admin" ./cmd/cxt-admin)
   CXT_POSTGRES_DSN='postgres://cxt_export:<password>@<host>/<database>?sslmode=require' \
     "$HOME/cxt-admin" export-anchored-session --repo <repo_id> --provider claude \
     --session <id> --as <id>.r<revision> --out <clone> \
     --expect-revision <revision> --expect-body-hash <body_hash> --json
   ```

   It neither checks nor migrates the schema, so a copy of an earlier release
   (one this release's server would refuse to serve) is read as it is. It
   writes `<clone>/.cxt/sessions/<tool>/<new id>/`: `report.json` holds the
   stored report under the new identifier (times as the server stores them,
   which it reads as the same report), `conversation/<hex>.json.gz` holds each
   document in the encoding cxt writes, and `log.jsonl` has one line saying
   where the copy came from. Each document is reassembled from its stored
   chunks and checked against its hash. A missing or mismatched document or
   chunk writes nothing and is listed, and so is a report other than the one
   `--expect-revision` and `--expect-body-hash` name. A folder that exists is
   never written into. `--as` must name no session the copy holds, of any
   account, and none it records as removed: the server replaces the report of
   a session it holds with a copy sent under its identifier and deletes the
   conversation that report named, so such an export writes nothing. The
   output gives the uploader (`uploader`, and `uploader_username`, the name
   `cxt login` prints), the commit links, the spawn point and the commit
   summaries the copy holds: resend writes its own summaries again from the
   conversation and cannot send those. For an archived session it gives
   `archived_at` and, as `archive`, the command of step 5.
4. On the computer that sends the copy, in that clone, check two things, and
   stop if either fails. If the export ran elsewhere, move the folder into the
   clone's `.cxt/sessions/<tool>/` first.
   - The account. `cxt login` signs in again and prints `Logged in to <host>
     as <username>`: that must be the `uploader_username` the export printed.
     The server stores a new session as the account that sends it, so a copy
     sent from another account becomes that account's session, and its
     uploader then cannot replace it ("already reported by another account").
   - The identifier. `cxt segments doctor --json` must list a finding with
     the code `only-in-copy` for the session `<id>.r<revision>` exactly, and
     the fix `cxt segments resend claude <id>.r<revision>`. The export checked
     the copy, which is the database at a point in time; doctor checks the
     server as it is now. Without that finding do not send it: the server
     took a session of yours under the identifier since, which a resend would
     replace, the identifier was removed, or doctor could not read the
     server. In the first two cases, export again under another `--as`.

   Then send it:

   ```sh
   cxt segments resend claude <id>.r<revision> --json
   ```

   It sends each document, then the report. The server holds the report
   under the new identifier with the same body hash, commit links, spawn
   point and documents, and the session cxt keeps is that copy from then on.
   A copy whose document is not the one its report names sends nothing.
5. If the session was archived (the export printed `archived_at`), archive
   the new one with the command it printed as `archive`:

   ```sh
   cxt segments archive claude <id>.r<revision>
   ```

   The archive mark is not part of the report, so resend sends the session
   unarchived, and until then it is listed, searched and summarized again
   like any other.
6. Delete the copy database, which also ends its access-control entry, and
   the export's output. Also delete the exported folder unless the clone is
   to keep it as cxt's copy of the new session; without it `cxt segments
   doctor` only notes that no copy is kept.

## Failure and rollback

The exact file/checksum/unknown-newer guard intentionally fails closed when an
older image sees a newer schema. Reverting an image is therefore not an arbitrary
schema downgrade and may prevent startup. Check-only never reverses migrations;
`--apply` is not a downgrade command either.

On failure, keep roots stopped and review the actual committed history with the
operator. Recover only through an approved compatible release/forward repair or
a coordinated restore of database, roles, and matching images from the reviewed
backup. Do not delete history rows, fill blank checksums by hand, edit released
SQL, forge ownership receipts, relax accounting security, or disable verification
to make an older image start. A forward repair still requires an approved bundle
and a compatible image/schema pair.

## Validation and release boundary

The backend distribution exports `Dockerfile.migrate` and this runbook alongside
the unchanged backend source and complete SQL bundle. The API and MCP images
remain service-only; only the separate operator image provides the migration
entrypoint. Export wiring or a successful build is not deployment approval.

Before release, validate the actual operator command, restricted runtime startup,
missing/mismatched schema refusal, current schema checksums and ownership,
original accounting guards, cancellation, and the existing service lifecycle
and historical migration tests. Container readiness must be tested only after
an explicit operator application; a fresh database must not be initialized by
starting API or MCP.

No Blueprint, cloud resource, credential grant or pre-deploy activation is
performed by these source changes. Image/schema compatibility, production
credential separation, backups, coordinated drain and rollback require a
reviewed release procedure. Do not infer arbitrary old-binary compatibility,
cloud readiness or full physical-resource capacity from local tests.
