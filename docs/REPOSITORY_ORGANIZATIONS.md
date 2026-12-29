# Repository, Organization, Team, and Enterprise ownership

This document records the accepted replacement for the former
Namespace -> Workspace -> Repository product model. [Issue #251](https://github.com/wnsdy95/cxthub/issues/251) tracks delivery.

## Product contract

- A Repository corresponds to one code repository and owns its sessions,
  visibility, collaborators, settings, and secrets.
- A User or Organization directly owns a Repository at `/{owner}/{repository}`.
- An Organization owns repositories, members, Teams, policies, and its audit log.
- A Team groups members of exactly one Organization and receives explicit roles
  on that Organization's repositories. Outside collaborators cannot join teams.
- An Enterprise groups Organizations and applies parent policy. It does not own
  repositories or implicitly grant access to private sessions.
- Pricing remains documentation-only; the migration must not activate billing.

The terminology follows the official GitHub documentation for
[organizations](https://docs.github.com/en/organizations/collaborating-with-groups-in-organizations/about-organizations),
[teams](https://docs.github.com/en/organizations/organizing-members-into-teams/about-teams),
and [enterprise accounts](https://docs.github.com/en/enterprise-cloud@latest/admin/concepts/enterprise-fundamentals/enterprise-accounts).
Repository roles remain unchanged. The September 23 owner-access decision
explicitly gives every current Organization Owner the owner role on all of that
Organization's existing and future repositories. This is derived authority, not
a migration that copies direct memberships.

## Migration invariants

1. Preserve every content repository ID. Do not hash the new display URL to
   replace a pre-existing repository ID. The keys of stored objects and jobs
   remain untouched.
2. Flatten each existing Workspace into one independent Repository per contained
   code repository. An empty Workspace becomes an unconnected Repository.
3. Copy visibility, policies, archive state, owner, and direct collaborator roles
   to each resulting Repository. Repository assets already stored by content
   repository ID stay in place. Existing invite tokens retain their exact
   original target set; new invitations target one Repository.
4. Keep exact legacy connection paths as aliases to the original immutable ID.
   Ambiguous former container paths must not select a random child repository.
   Authenticate and authorize aliases exactly like canonical addresses.
5. Resolve canonical-name collisions deterministically before writing any data.
   Reserve established two-segment repository paths first. Prefer the former
   child repository name; use the former container name and a stable suffix on
   collision. Emit a migration report showing each mapping.
6. Migrate the old company-space Enterprise to Organization, preserving its
   namespace, administration memberships, policies, logo, and audit history.
   Do not invent an upper Enterprise or duplicate authority during migration.
7. PostgreSQL migration is transactional and serialized across server instances.
   The development filesystem adapter uses a durable migration journal and
   refuses startup if it cannot finish or validate recovery. Preserve the source
   metadata for recovery; never modify transcript objects as part of this move.
8. Historical schema migrations and explicit legacy decoders keep their original
   vocabulary. Active models, ports, adapters, API contracts, UI, and current
   documentation use the new terms.

## Access and concurrency

Repository access combines direct collaborator grants, valid team grants, and
current Organization Owner authority.
Each team grant requires current membership in both the Team and its owning
Organization, and the target repository must belong to that Organization.
An Organization Owner receives the repository owner role even with no direct or
team grant. Use the highest valid role, then apply archive state and
repository/organization/enterprise restrictions. Organization Admin, Member, and
Enterprise Owner roles alone do not grant private repository access. Public baseline
access remains explicit. Removing or demoting an Organization Owner immediately
removes inherited authority; independent direct/team grants still apply.
Organization Owners can change the primary owner (the human ownership anchor,
the one owner nobody can remove or demote) without changing the Organization
namespace. A personal repository's primary owner is its creator, the user whose
name is in its address; it changes only when the repository moves to another
creator, by a transfer request the destination accepts. When a repository
moves, a primary owner who speaks for the destination stays; otherwise the
person who accepted becomes it, and the previous one keeps an ordinary owner
membership the destination may change or remove.

Organization Owner demotion, membership removal, team deletion, and grant revocation must take effect on REST,
MCP, lists, and repository writes through the same application policy. Writers lock
the governing records in a consistent order and recheck access inside the write
transaction; a revoked grant cannot authorize a later write. The final owner
cannot be removed, including concurrent demotions. Team roles cannot be used to
modify their own grant or acquire organization administration privileges.

## API and UI contract

- Repository pages have no fixed left repository list. The repository name in
  the header opens a searchable switcher with the current selection, owner,
  visibility, and keyboard navigation. Creation is separate: the authenticated
  header's plus menu links to new repository, Organization, and Enterprise pages.
  Personal repositories are created at `/settings/repositories/new`, including
  for accounts with no repositories. This page uses the existing creation API;
  organization-owned repository creation stays with the Organization's controls.
- Repository details (About, team defaults, and secrets) live in a separate
  collapsible right panel. Its visibility is a local UI preference; hiding it
  changes nothing on the server. Asset access still follows
  repository roles and policies, including public read-only restrictions.
- The profile menu links to the personal profile, My organizations at
  `/settings/organizations`, My enterprises at `/settings/enterprises`, and
  Account settings at `/settings/account`. These are independent pages, not
  dialogs. Organization and Enterprise creation use the corresponding `/new`
  child pages; the personal profile contains neither directory nor creation
  form. These management pages require login and retain their URL through login.
- A profile address (`/<name>`) is read with
  `GET /api/v1/public/namespaces/{slug}`: the Organization with that name as
  `GET /api/v1/public/organizations/{slug}` answers it, else the person as
  `GET /api/v1/public/users/{username}` answers them to the same caller, with
  `kind` (`organization` or `user`) saying which, and 404 when neither has the
  name. It tells no caller more than those two reads do, and both stay. The
  page asks it, and a person's token activity, without waiting for
  `GET /api/v1/me`, and draws once the name is answered.
- `GET/POST /api/v1/repositories` manages repositories; `repos/{contentID}`
  remains the content-sync API. The two IDs have distinct purposes, not a
  parent/child product hierarchy. Each repository has at most one content ID.
- `GET /api/v1/repository-connections?remote_url=...` resolves a display address
  or a legacy address to a repository and its content ID, which never changes
  when the repository moves. A cxt that keeps the ID it is given (it sends
  `X-Cxt-Repo-Id-Source: server`) is answered with the repository's address now
  and keeps the ID in `.cxt/config` (`repo_ids`) when that address does not
  derive it. An earlier cxt derives the ID from the address: it is answered
  with the address the repository was first connected at, while that address
  still names the repository, and `409 client_update_required` otherwise. The
  CLI authenticates and verifies this response before persisting a new
  connection. Existing `.cxt` remotes and offline operations remain usable.
- `GET /api/v1/repository-connections/by-git-origin?git_origin=...` lists the
  repositories a signed-in person can write to (member or higher, not
  archived) whose connected Git origin is the one given, compared after Git
  origin normalization, as `{"connections": [{repository_id, repo_id,
  canonical_path}]}`. A repository no clone has connected yet is not listed,
  and nothing is created. cxt asks it to connect another clone of a
  repository that is already on CXTHub, and connects only when exactly one
  repository is listed. Upload tokens are not accepted on it.
- A repository's old address leads to it until another repository of the
  namespace takes the address over. Creating a repository, or renaming one, to
  the old address of a repository that moved away answers `409
  repository_address_in_use`; the web warns and asks, and sends
  `take_over_address` to take it over. Only an owner of the namespace (the
  person of a personal account, an owner of an organization) takes an address
  over: it may lead to a repository others in the namespace have no role on. The old address then leads to the new
  repository (as on GitHub), and the moved repository keeps its content ID and
  everything it holds. Requests to `repos/{contentID}` are held to the address
  the clone is connected through: cxt sends it in `X-Cxt-Repo-Origin`, and an
  earlier cxt is held to the repository's first address. A clone whose address
  now names another repository is refused with `409 repo_address_taken`, which
  names the repository's address now to a caller who may see it; `cxt setup`
  with that address moves the clone there. A new repository whose address
  hashes to the moved repository's ID gets a content ID of its own from the
  server, which only a cxt that keeps it can use. The web sends
  `X-Cxt-Repo-Id-Source: server` and is not held to an address. Migration 0181
  adds `cxt_release_repository_path`, through which the runtime account
  releases an old address, never one a repository has now.
- `/organizations/{id}/teams` and the corresponding members/repositories
  resources manage team membership and repository grants. Team management and
  repository-owner authority are both required to change a team grant.
- `/enterprises/{id}` manages the upper Enterprise. An Organization belongs to
  at most one Enterprise and joins it only with both sides' consent: an owner
  of one side asks (`POST /enterprises/{id}/join-requests` with an
  organization's slug, or `POST /organizations/{id}/join-requests` with an
  enterprise's slug), and an owner of the other side accepts or declines
  within seven days; the side that asked may cancel. An owner of both joins at
  once. Only an Enterprise owner or admin removes an Organization, which then
  has its own plan (Free without one).
- An Organization's profile address and `GET /public/organizations/{slug}`
  show anyone who is not a member, signed in or not, its name, its address and
  its public repositories, and nothing else: not its members or its private
  repositories, nor how many there are, not its teams, its logo, its plan or its
  Enterprise. An Organization without a public repository is not found, exactly
  like an address nobody has. Its members always see the page, with everything
  their role gives. In an Enterprise, the members of one Organization do not see
  the others in its list; the Enterprise's owners and admins see each Organization's name,
  members, repositories and storage (`GET /enterprises/{id}/organization-usage`)
  and assign the Enterprise's members to its Organizations as members
  (`PUT`/`DELETE /enterprises/{id}/organizations/{organization}/members/{user}`),
  never its repositories or sessions. As on GitHub, an Enterprise owner may
  join any of its Organizations as an owner or a member
  (`POST /enterprises/{id}/organizations/{organization}/join`), which shows in
  the Organization's member list and both audit logs; until then they see no
  content. Enterprise admins cannot join this way, nor assign themselves or
  another owner or admin: an Organization adds them itself. An Organization's owners and admins stay
  its own to change. Enterprise administration does not grant repository
  access.
- Web addresses are `/{user-or-organization}/{repository}` and
  `/enterprises/{enterprise}`. Exact legacy three-segment repository aliases
  redirect to the canonical page. Retired `/-/` routes remain unavailable.
- Repository lists project `effective_role` from the server. REST, MCP and CLI
  connections apply the same direct/team/Organization Owner access policy. MCP lists the canonical
  address and accepts authorized historical aliases or immutable IDs.

Organization removal requires an explicit `repository_access=revoke|retain`
choice. Both remove all team memberships. `revoke` also removes direct grants;
repositories for which that person remains the ownership anchor must first be
transferred. `retain` keeps direct grants as outside collaboration. Rejoining an
Organization does not silently restore old team memberships. The UI asks for
this choice and the audit records it.

The production identity transaction takes an exclusive PostgreSQL advisory
lock. Repository writes take its shared counterpart before repository locks and
revalidate access. This deliberately favors correctness: unrelated identity
mutations serialize, and slow repository transactions can delay revocation. Network
calls are outside the identity transaction. Narrower lock domains require a
separate, measured design; the filesystem development adapter does not promise
cross-process transactional rollback.

## Upgrade and recovery

This is a coordinated schema cutover, not a mixed-version rolling deployment.

1. Stop old backend instances and workers. Save a complete database backup and
   the old application image. For the local filesystem adapter, stop the daemon
   and copy the entire data directory, preserving permissions. Protect backups
   as production data; they contain identity and access records.
2. Test the new server against a restored copy first. Inventory content IDs,
   their original remote URLs, boundary memberships/policies, Organization
   records, and content objects. Review the deterministic alias mapping.
3. Start the new backend with migrations enabled. SQL `0052`–`0055` renames the
   active metadata schema and adds Teams/Enterprise. A serialized application
   transaction then splits legacy containers, copies grants/invites, records
   aliases and enforces the one-to-one binding. The marker in
   `ownership_migrations` stores the original-boundary-to-repository mapping.
   Server startup fails if planning or persistence fails; a subsequent startup
   resumes from committed schema versions and retries the data transaction.
4. The filesystem adapter records `ownership-migration-v1.json` before writing.
   On restart it accepts only the recorded before/after contents and refuses
   conflicting edits, path traversal or symlinks. The completed journal is
   retained as `ownership-migration-v1.complete.json`; original legacy directories
   are retained. Stored objects are not rewritten.
5. Verify exact content IDs, original remote URLs, content integrity, member roles,
   both canonical and legacy access, CLI upload, and public/private behavior.
   Release the matching frontend and CLI. Existing CLI remotes remain valid;
   older management clients must use the new `/repositories` and
   `/organizations` API contracts.
6. Roll back only while writes remain paused, by restoring the complete pre-cutover
   database/data-directory backup and old binary. Do not run the old binary on
   migrated data or reverse only table names. If new writes have been accepted,
   preserve a second full backup and plan their recovery before restoring.

A malformed source or ambiguous alias is reported as an integrity failure;
never guess ownership or silently select one repository. Historical SQL files,
opaque `ws_`/`ent_` IDs, stored audit descriptions and explicit legacy JSON
readers retain historical vocabulary. New upper Enterprises use `ep_` IDs.
No migration creates billable accounts, charges customers, or enables SSO/SCIM.
Pricing and billing are documented separately in
[PRICING.md](PRICING.md).

## Delivery checklist

- [x] Deterministic migration planner and collision/integrity tests
- [x] PostgreSQL migration, restart/idempotency tests, and filesystem recovery
- [x] Active repository and organization terminology across implementation
- [x] Canonical and legacy path resolution with stable CLI repository IDs
- [x] Organization Teams, memberships, repository grants, and revocation
- [x] Enterprise-to-Organizations administration and enforced policy composition
- [x] Repository/organization/team/enterprise UI with Korean and English parity
- [x] REST/OpenAPI and MCP authorization/query consistency
- [x] Real PostgreSQL concurrency and tenant-isolation verification
- [x] Browser E2E and full regression coverage for ownership and compatibility

Release CI, merge and live cutover evidence are recorded in the pull request
linked to issue #251. The upgrade sequence above is required for every existing
deployment; the filesystem development adapter is not a production substitute.

## Collaboration administration

Organization Owners can set a base repository role (`none`, `viewer`, `puller`,
`member`, `maintainer`, or `owner`). It applies to current organization members
and existing/future repositories. Direct and Team grants can increase it. Removing
membership or lowering the baseline takes effect at the application transaction
boundary; it does not remove independent direct grants. Owners always inherit
repository owner access. Enterprise administration remains separate.

Organization and Enterprise invitations appear in the recipient's profile inbox
and at `/invite/ci_…`. Creating an invitation never creates membership. Acceptance
requires the authenticated recipient's verified email; an `@username` invitation
also binds the account ID. IDs locate invitations and are not bearer credentials.
The issuer's current authority is rechecked when accepting. Invitations expire
(default seven days), may be cancelled or renewed, and a consumed link cannot
restore a subsequently removed member. Renewal replaces the old link. Optional Resend
delivery is enabled by a backend `RESEND_API_KEY`; see [installation](INSTALLATION.md#invitation-email-with-resend). Email never substitutes for recipient consent.

Team maintainers and organization administrators can edit the Team display name
and description using an exact editing baseline. A stale edit returns conflict;
the UI retains the draft and offers an explicit reload. Team IDs, slugs, members
and repository grants are unchanged.

Only a space Owner can rename its namespace. Only an Owner of both source and
destination namespaces can move a repository. A personal destination must belong
to the actor. Repository IDs and stored sessions are retained;
old URLs remain reserved aliases until an owner of the namespace gives one to
another repository. Direct collaborators remain. Organization-wide
access follows the destination, and old Team grants are removed so moving back
cannot silently revive them. The destination's visibility policy applies. Slug
collisions and stale expected namespaces/slugs fail without overwriting data.

These commands and audit records commit together in PostgreSQL. Migrations
`0056`–`0060` add the default role, invitations, Enterprise URL aliases, account
OAuth audit and organization audit pagination. Stop old backend instances before
using the new contracts; an older server would ignore the new access baseline.
Use the backup/restore procedure above for a coordinated rollback.

Moving a repository into an Organization preserves its recorded creator and
existing direct grants. The operator does not receive a new direct Owner grant
just because they performed the move; demoting an inherited Organization Owner
therefore still withdraws their inherited repository access. Moving into a
personal namespace makes that namespace owner the repository owner.

## Deleting and restoring

Deleting a repository, organization or enterprise takes it out of everybody's
reach at once and frees its name. An organization goes with its repositories,
an enterprise with its organizations and theirs, as one deletion. In the web app
all of the following is under Settings > Deleted (`/settings/deletions`), where
the e-mails about a deletion link to.

- **Restoring.** Whoever could delete it sees it in `GET /api/v1/deletions` and
  can restore it as long as it is there (`POST /api/v1/deletions/{id}/restore`),
  also after three months. Everybody who had access and still has an account
  comes back, except those the person who restores it takes out; one owner must
  come back. If the creator of an organization's repository does not, another of
  its owners, or else the organization's first owner, takes their place. A name another took is replaced by one they choose. Enterprise
  groups give and end access again by what the identity provider says then.
- **What does not come back:** sign-in tokens of the identity
  provider (SCIM), break-glass grants, invitations, join requests, pending
  transfers, sign-in attempts and unsaved recovery codes. A repository whose
  visibility follows GitHub is private until the next sync. A domain that
  another enterprise verified meanwhile must be verified again.
- **The plan.** A deletion suspends the payments at PayPal: nothing is charged
  while it is deleted, and nothing is refunded. Restored before the period paid
  for ends, the plan goes on until that same day, and the automatic payment
  with it, if the account that paid still has access (below). `plans` in the
  list says what comes back, until when, and whether it renews. A grant of the
  operator comes back until its own end.
- **Whose payments go on.** Decided once, at the moment of the restore, about the
  account that bought the plan, not the name on the PayPal account. It has access
  when it holds a role, any role, in the restored repository, organization or
  enterprise, directly, through a team, or through the space above it: as owner of
  the repository's organization, as a member of one that gives its members a role
  in every repository, or as a member of the organization's enterprise.

  | The account that paid | Its automatic payment |
  |---|---|
  | comes back with the restore, also with a smaller role than before | goes on |
  | is left out, but holds a role through the space above | goes on |
  | is left out by the person who restores | stays stopped |
  | was removed before the deletion, or while it was deleted | stays stopped |
  | does not exist any more | stays stopped |

  Reading it because it is public is no access. An account its company deactivated
  at the identity provider lost its roles there, so it has none, unless it kept
  one as the last owner or as a repository's creator; one that has not passed a
  required sign-in still holds its role, so it has. If the roles cannot
  be read, nothing is restored. A payment that stays stopped is cancelled at
  PayPal, and the plan stays until the period paid for ends. The account that paid
  is told by e-mail in both cases, and also that it has no access any more if
  that is so when the payment is cancelled. Whoever leaves later is as before.
- **What the owners are told.** The e-mail about a deletion names the plan of what
  was deleted, and the date and hour (UTC) before which a restore lets it go on, if
  it is paid by PayPal, would renew, and its next payment is more than an hour away.
  When an organization or a repository in it has such a plan, the e-mail says that
  there is one; which, and until when, is only on the page of deletions.
- **Never after the next payment was due.** From an hour before the date on which
  the next payment would have been, a restored plan's payments are not started
  again but cancelled at PayPal: a payment that falls due while it is suspended is
  skipped, and not charged later either (tried in PayPal's sandbox with daily plans,
  December 2026), so the plan would go on for a period nobody paid for. When PayPal
  does not answer, the plan
  is kept for up to 72 hours after that date, only to learn whether a start that
  was sent in time arrived; an answer that the payments are still suspended cancels
  them at once. When the deletion itself failed, the plan and its payments go on
  also after that date, because nothing was deleted; PayPal skips the payment that
  fell due, and the operator is told.
- **Cancelling while it is deleted.** Nobody manages what is deleted, and PayPal's
  own page has no button to cancel a suspended subscription. The account that pays
  sees such a plan in `paused` of `GET /api/v1/billing` (Settings > Billing), until
  the period paid for ends, and only that account can cancel it there. A restore
  within the period then brings the plan back until the period ends, and nothing
  more is charged. One PayPal had suspended before the deletion is listed too
  (`suspended_before`): a restore brings it back like that.
- **Without a plan.** Once the period paid for is over, the subscription is
  cancelled at PayPal, and it comes back as after its plan ended: everything
  can be read, and a space above the limits of Free takes no new uploads until
  it has a plan again. What is deleted for good is cancelled at PayPal before
  its content goes.
- **Deleting for good.** From three calendar months after the deletion on,
  `DELETE /api/v1/deletions/{id}` with the name typed, by whoever could have
  deleted it: for a repository also an admin of the organization or enterprise
  above, for an organization or enterprise only an owner. One person's decision
  is enough; the owners are told by e-mail. The content then goes in the
  background and cannot be restored. Earlier only the operator can do it, for an
  owner who asks and after an online meeting ([how](DATABASE_MIGRATIONS.md#upgrading-to-0208)).
- **After a year.** What nobody decided about is deleted for good twelve
  calendar months after the deletion, but never less than a month after an
  owner was told by e-mail. An e-mail that is known not to have arrived does
  not count; its address gets no other, and `email_refused` tells its owner in
  the list. If no account of an owner is left, nobody is told.
  A legal hold stops this and its e-mails; the month begins after the release.
- **Inside a deleted space.** A repository deleted before its organization waits
  with it, whatever its own dates: it can be restored after the organization
  is, or goes for good with it. The same holds for an organization in an
  enterprise.
- **Leaving.** Who is removed from the organization with
  `repository_access=revoke`, or deprovisioned by SCIM, loses the access in what
  was deleted there too, and does not come back with a restore. A
  repository they created goes to another of its owners at once, or else to the
  organization's first owner, for a deleted one cannot be transferred. With
  SCIM the last owner of an organization stays, as in what is there.
- **Access policy and IP allowlist** of the enterprise apply to its deleted
  repositories as to the others. A credential they refuse still sees that the
  deletion exists (`access_refused`), not who had access.
- **Legal holds** stop every final deletion, not a restore. An owner of the
  enterprise that placed one releases it
  (`DELETE /api/v1/deletions/{id}/legal-holds`), also when that enterprise is
  deleted itself.
- **Storage.** The content of a deleted repository does not count toward its
  space for the three months. From then on it does, until it is restored or
  deleted for good. The content of a deleted space counts nowhere.
- **Audit.** `<kind>.deleted`, `<kind>.restored` and `<kind>.deleted_for_good`,
  with who did it, or `system` for the end of the year and `operator`. The
  e-mails, which name what was deleted, are not kept: they are removed with the
  restore, or once it is deleted for good and the last one is sent. The audit
  log of an organization or enterprise is erased one year after it was deleted
  for good. A legal hold keeps it, as it keeps the rest. What the log of an
  organization or enterprise that is still there says about something deleted
  stays, and so does what was delivered to an enterprise's own log service.
- **What stays after the end.** A row without a name for what was deleted, with
  its identifiers, its dates and who created, owned and deleted it, for the
  billing rows and logs that point at it.
