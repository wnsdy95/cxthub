# GitHub connections

Implementation tracking: [#266](https://github.com/wnsdy95/cxthub/issues/266).

## Contract

GitHub sign-in identifies a person. GitHub App installation authorizes server
access to selected repositories. Neither grants CXTHub membership by itself.
Existing Firebase UIDs, repository IDs, stored sessions and manual access
grants remain unchanged.

The first release targets GitHub.com personal accounts and organizations.
Teams are mapped within an organization installation. Enterprise displays its
organizations' connections without gaining implicit repository access.
Enterprise-level API operations, SCIM/SSO, GHES, and GitHub role mirroring are
separate extensions. Connecting a GitHub repository does not make its CXTHub
repository public.

## Implementation sequence

Each phase must pass its focused checks before proceeding to the dependent phase.
Shared regression checks run after integration. Production registration and real
provider verification are reported separately from code completion.

### 1. Sign-in and account linking — implemented

- Add Firebase GitHub sign-in with identity-only scopes.
- Keep existing Google and email/password sign-in.
- Link a pending GitHub credential only after authentication to the matching
  existing account; never merge accounts from email text alone.
- Keep pending credentials in memory with an expiry, never in application logs
  or durable browser storage.
- Handle missing/unverified email, verification resend and return, cancelled
  popups, and credential collisions without weakening the backend verifier.
- Preserve the current UID and profile when providers are linked.
- Validate the workflow with synthetic provider fixtures and browser tests.

### 2. Installation and repository binding — implemented

- Add external identity, installation, connection request, and repository binding
  domain records and PostgreSQL/FS storage adapters.
- Bind state to the CXTHub actor, selected owner, expiry and one-time callback.
- Verify GitHub identity, installation association, and external/local management
  authority server-side; an installation_id query parameter is not proof.
- Store immutable GitHub account/repository IDs; GitHub.com is the explicit host boundary.
- Expose backend-derived connection status and selected repositories in personal
  and organization settings. New repositories are candidates, not auto-created.
- Validate spoofed/replayed callbacks, cross-owner binding, renamed repositories,
  duplicate connections, and revoked administration during a request.

### 3. Server authentication and events — implemented

- Generate and refresh installation tokens only on the server.
- Scope token caches, request limits and backoff to installations.
- Persist signed events before acknowledging them; reconcile missed changes.
- Handle installation suspension/removal and repository selection changes.
- On a branch push, record in the branch ledger that the branch name is alive
  or gone, and ask for a read of the remote. On a pull-request event, ask for
  that read.
- Read the hosting provider with the installation's token for a repository
  that is bound to a connection.
- Recheck the current binding before committing results from external requests.
- Validate expiry, concurrent refresh, duplicate/out-of-order delivery, restart
  and revocation during work.

### 4. Team connections — implemented

- Explicitly map an authorized GitHub team to a CXTHub team.
- Membership synchronization is opt-in; repository roles remain CXTHub policy.
- Track synchronized membership independently from manually assigned membership.
- Only match users through verified external identity; unresolved members do not
  silently become active CXTHub accounts.
- Removing a GitHub-derived grant does not remove an independent manual grant.
- A person unlinks their verified account themselves. That ends the grants
  derived from it at once, and a synchronization under way does not write them
  again. Manual grants, installations they connected and signing in with GitHub
  stay. The GitHub account can then be verified by another CXTHub account.
- `team_access_at` of a verified account is when the person agreed that GitHub
  teams may make them a member of an organization without an invitation.
  Connecting an installation verifies the account too, but does not agree to
  this.
- An owner of an Enterprise and of its organization can map a GitHub team to the
  organization, and to one of its teams (`identity_group_github.go`). The people
  in it who verified their account and agreed become members, never more. They
  are told by e-mail. The form is in the Enterprise's settings, under Access by
  groups.
  - Only mapped teams are read: every five minutes, and at once after a webhook.
    Only a complete read changes anything, and a person loses access only when
    two reads in a row miss them.
  - Teams that cannot be read (disconnected, connected to another GitHub
    organization, the App removed, suspended or refused, or no answer for a day)
    keep what they gave for seven days. The Enterprise's owners and admins are
    told at once. Then it ends, as a change that an owner can undo for 30 days.
    It comes back by itself when the teams can be read again, but while the
    Enterprise has a SCIM token only for people the provider has named; an
    owner's undo restores the others too.
  - A team deleted on GitHub ends its access at once, with the same undo.
  - A person can leave the organization by themselves. That is remembered for
    that organization: the team does not add them again until they accept an
    invitation or return. What a group of an identity provider gives cannot be
    left: there the company decides. The button is on the organization's page, for
    owners in its danger zone; coming back is under My organizations.
  - While the Enterprise has a SCIM token, a GitHub team adds only people whom
    the provider named. Who had access before keeps it until the provider names
    them; the Enterprise's groups list them (`unprovisioned`).
- Validate offboarding, nested teams, missing external identities, manual grants,
  permission changes and synchronization failures.

### 5. Enterprise connection management — implemented

- Show connection health for organizations belonging to the Enterprise.
- Enforce Enterprise visibility and organization connection-management permissions
  separately. Enterprise membership is not repository read access.
- Allow navigation to each organization's connection setup and repair flow.
- Validate unrelated organizations and member/admin/owner boundaries.

## Architecture and persistence

The application/domain owns connection authorization and synchronization policy.
GitHub HTTP, signatures and token exchange live in adapters behind outbound
ports. PostgreSQL persists connections and jobs; production transaction checks
include concurrent authority changes. Web keeps selection/dialog state and renders
server decisions. FS remains a single-process development adapter; no unsupported
multi-file crash rollback guarantee is implied.

Stored sessions are not migrated or changed by this feature. Installation
removal stops external synchronization and invalidates its derived authority;
it does not erase stored sessions.

## Verification and rollout

- Focused backend domain/application/adapter tests, including a fake GitHub server.
- Real PostgreSQL migration, isolation, rollback and revocation tests.
- Frontend unit, i18n, architecture, typecheck, build and browser E2E checks.
- Existing session, secrets and account login regressions.
- Signed commit and PR checks, then install the exact merged binaries for dogfood.
- Real GitHub/Firebase verification requires configured registrations, callback
  URLs, App credentials and a reachable signed HTTPS webhook receiver. Do not
  label fixture-only verification as a completed live integration.

## Provider configuration

There are two independent registrations. The Firebase OAuth App signs a person
in; the server GitHub App reads selected repository data. Do not reuse their
client secrets or imply that signing in installs the server App.

### Firebase login

1. Register an OAuth App in GitHub for Firebase authentication. Copy the exact
   authorization callback URL shown by Firebase's GitHub provider configuration
   (normally `https://<auth-domain>/__/auth/handler`).
2. Enable GitHub in Firebase Authentication and enter that OAuth client ID and
   secret. Keep one account per email enabled, and configure authorized domains
   and verification-email action URLs for the actual frontend origin.
3. Keep the existing Firebase frontend/server settings. Set
   `VITE_GITHUB_LOGIN=true` and rebuild the frontend only after the provider is
   configured. The default is `false`; there is no dead sign-in button by default.
4. Validate new sign-in, existing Google/email account linking, popup cancellation,
   email verification and a subsequent sign-in to the same Firebase UID.
   The backend still rejects an unverified email. Credentials waiting to link
   expire in page memory after ten minutes; refreshing starts the flow again.

### Server GitHub App

Register an App installable by the intended personal and organization accounts.
The three URLs do not all use the same origin:

- Callback URL: `<CXT_PUBLIC_URL>/api/v1/github/callback`. The server sends
  GitHub exactly this address as the OAuth `redirect_uri` (`CXT_PUBLIC_URL`
  followed by the path), so the registered one must match it. The callback reads
  the person's CXTHub session cookie, so it must be on the origin the browser
  signed in on: the web origin, which forwards `/api/` to the API.
- Setup URL: `<CXT_PUBLIC_URL>/api/v1/github/setup`. The server does not build
  this one; GitHub sends the browser here after an installation. It also reads
  the session cookie and starts the authorization that returns to the callback,
  so it uses the same origin as the callback.
- Webhook URL: `<API origin>/api/v1/github/webhook`, with a strong webhook
  secret. GitHub calls it from its own servers, signed with the secret and
  without a cookie, so it can point at the API service directly.

When the API is not on an origin of its own, all three use `CXT_PUBLIC_URL`.
After the callback or setup, the server sends the browser to
`<CXT_WEB_URL>/connect/github`, or to `<CXT_PUBLIC_URL>/connect/github` when
`CXT_WEB_URL` is not set.

In production, `CXT_PUBLIC_URL` is the web origin `https://cxthub.io`, and the
API has its own origin, `https://api.cxthub.io`:

| URL | Production value |
| --- | --- |
| Callback URL | `https://cxthub.io/api/v1/github/callback` |
| Setup URL | `https://cxthub.io/api/v1/github/setup` |
| Webhook URL | `https://api.cxthub.io/api/v1/github/webhook` |

- Leave **Request user authorization (OAuth) during installation** disabled. The
  setup endpoint starts a separate PKCE authorization flow after installation.
- **Redirect on update** is optional: adding repositories works without it.
  Turn it on only once a server with the update handling described in
  [Adding repositories](#adding-repositories) is deployed; a server from
  before answers that return as a failed connection.
- Repository permissions: Metadata read, Contents read, Pull requests read.
  Grant nothing else: no write access, and no Workflows. Every installation
  token the server asks for is read-only and limited to Metadata, Contents,
  Pull requests and organization Members, whatever the App holds. A token
  GitHub issues with more than read access is refused.
- Organization Members read is required to verify an organization administrator
  during organization connection and to read its teams. Personal installations
  do not require this organization permission. If it is later withdrawn, team
  grants stop; already connected repository operations remain independent.
- Subscribe to Pull request, Push, Membership, Team and Member changes; process
  the automatically delivered Installation and Installation repositories events.
- Generate an RSA private key; the server accepts PEM with actual newlines or
  literal `\n` line separators. Never place it in a `VITE_` variable.

Set all six server variables together; partial configuration stops startup:

| Variable | Value |
| --- | --- |
| `CXT_GITHUB_APP_ID` | Numeric GitHub App ID |
| `CXT_GITHUB_APP_CLIENT_ID` | GitHub App OAuth client ID |
| `CXT_GITHUB_APP_CLIENT_SECRET` | GitHub App OAuth client secret |
| `CXT_GITHUB_APP_PRIVATE_KEY` | GitHub App RSA PEM private key |
| `CXT_GITHUB_APP_SLUG` | App slug used in its installation URL |
| `CXT_GITHUB_APP_WEBHOOK_SECRET` | The exact webhook signing secret |

`CXT_PUBLIC_URL` is the externally reachable backend origin. `CXT_WEB_URL`, when
set, is the frontend origin used after authorization; otherwise the public origin
is used. Only HTTPS origins (or loopback HTTP for development) are accepted.
Use the same hostname for development login and callback so the authenticated
session cookie is available; ports can differ. An HTTPS tunnel is needed for
GitHub to deliver webhooks to a local backend. Do not point production callbacks
at the local fixture server.

Cloud Run's optional `github_app` Terraform input takes the public App fields and
three existing Secret Manager secret IDs. The runtime service account receives
access only to those secrets. Secrets are referenced by ID, not copied into
Terraform variables or source. This change validates configuration but does not
create an App, issue credentials, or run `terraform apply`.

### Connecting data

1. Open **GitHub connections** from account or organization settings.
2. Verify the external identity, or connect an installation (which also verifies
   that identity). Firebase provider linking and this external-ID proof are
   separate; no GitHub account is inferred from an email or display name.
3. The actor must administer the CXTHub owner and prove GitHub account ownership
   or GitHub organization administrator membership. Pending organization approval
   grants nothing; after approval, restart Connect from this page.
4. Select an installed GitHub repository and an existing CXTHub repository
   with the same Git origin. Binding requires that you maintain the CXTHub
   repository, as a maintainer or an owner. The repository can be in another
   owner space than the installation: the code of a repository often lies in
   the GitHub account of a collaborator, who then connects it through their
   own installation. Organization owners inherit the owner role; organization
   administrators do not. Connection management never reveals another private
   repository's metadata.
5. Optionally map teams and explicitly enable **Sync members**. Both verified
   GitHub identity and current CXTHub organization membership are required. The
   workflow does not create accounts, invite outsiders, mirror GitHub roles or
   change repository visibility.
6. Enterprise's Organizations view reports connection status and links to setup
   only where the actor has local organization management authority. Enterprise
   membership does not grant repository access.

## Adding repositories

An installation set to "Only select repositories" reads only the repositories
picked on GitHub. GitHub gives the App no way to add one from CXTHub without
the installation-repositories write permission, which the App does not ask
for: it stays read-only. GitHub's settings page cannot be framed
(`x-frame-options: deny`), so the connections page opens it in a new tab and
picks up the result when the person comes back:

1. For each connection in use, the page lists by name the CXTHub
   repositories the person maintains (those set up with `cxt setup`), not
   paired in any connection, whose Git remote (`git_remote_url`) is a
   GitHub.com repository in the installation's account that is not among the
   installation's repositories. Remotes in another account are not listed:
   this installation cannot be given them. GitHub itself does not list
   private repositories the installation was not granted; the list comes
   from CXTHub's own remotes.
2. The installation's settings on GitHub (`/settings/installations/{id}` or
   `/organizations/{login}/settings/installations/{id}`) open in a new tab
   from the **Add repository…** item at the end of the GitHub repository
   menu, from **Add on GitHub** under that list, and from "Missing a
   repository?". The menu is a menu button, not a native select, so that its
   last item can be a link: it works with the keyboard (arrow keys, Home, End,
   Enter, Space, Escape) and screen readers, and on phones. Choosing **Add
   repository…** or closing the menu keeps the repository already chosen, and
   the item is there even when nothing is left to pair.
3. A click on any of these three links starts reading the connections every
   5 seconds for 2 minutes at once: a tab opened in the background, or a
   window side by side, never hides the connections page. When the
   connections tab is seen again (`visibilitychange`), or its window takes the
   focus (`focus`), it reads the connections at once, and if GitHub was opened
   from it, the 2 minutes of 5-second reads start again. Then it reads every
   30 seconds while a connection is pending or due. GitHub's `installation_repositories` webhook marks the connection
   pending, and the worker reads the installation again within about 20
   seconds. This works with **Redirect on update** off.
4. Each GitHub repository not paired yet, with exactly one unpaired CXTHub
   repository of the same Git remote, is offered under **Ready to pair** with
   a **Pair** button. Choosing a GitHub repository in the pairing form also
   preselects that CXTHub repository. Nothing is paired without the click.

With **Redirect on update** on, GitHub also sends the new tab to the setup URL
after the save, with `setup_action=update`, an `installation_id` and no
`state`. The server changes nothing for it, signed in or not, does not use the
`installation_id` (it can be forged), and sends the browser to
`/connect/github?result=updated`. That address shows only "Saved on GitHub.
You can close this tab." with a link to the connections page, signed in or
not, instead of a second copy of the page. Someone who changed the App from
GitHub's own settings follows the link, signing in first if needed.

Before the App is installed, the page says that choosing "All repositories"
means nothing has to be added later, but lets the App read every repository of
that account. `setup_action=request` (organization approval pending) is
answered as before with `result=approval-required`.

## What readers of a repository are told

`GET /api/v1/repos/{repoID}/github-connection` answers, to whoever may view the
repository, one of three states.

| State | Meaning |
| --- | --- |
| `connected` | an installation in use was told to read this repository: the server reads it on GitHub with that installation |
| `not_connected` | no installation in use was told to read this repository |
| `not_configured` | this server has no GitHub App |

An installation is in use while it is enabled, not suspended, and GitHub
answered for it within the last ten minutes. The answer is made by the rule
that gives the reader of GitHub its credential, so a repository is told as
connected exactly while the server reads it with the installation.

Except on a server without a GitHub App the answer carries `connect_url`, the
GitHub connections page, where the repository is paired through an
installation the person manages. While the repository is connected, a
maintainer of it is also told `github_repository` (the repository on GitHub it
is read from) and `connected_through` (the slug of the CXTHub owner space,
a person or an organization, whose connection pairs it); anyone else, and a
server from before, gets neither. Settings shows them in its GitHub section.

A repository is paired per person: whoever pairs it does so under their own
connection, where their installation reaches the repository on GitHub. An
organization without an installation of its own needs none for that, and the
connections page says so on its row, pointing to the person's own connection.
An installation set to "Only select repositories" offers only those. A GitHub
repository created later, or left out, is not in the GitHub list until it is
added in the installation's settings on GitHub; the page says so when the list
is empty and links there (`/settings/installations/{id}` for a personal
account, `/organizations/{login}/settings/installations/{id}` for an
organization), and a "Missing a repository?" link under the list goes there
too, as does the **Add repository…** item of the GitHub repository menu; each
opens in a new tab (see [Adding repositories](#adding-repositories)). While
the connection is being checked the lists are hidden; the page reads it again
every 30 seconds, at once when the tab is seen again or its window takes the
focus, and every 5 seconds for 2 minutes after a link to GitHub is clicked and
again after the person comes back from GitHub.

Until `cxt setup` has run once in a clone, the repository is not offered for
pairing; the page and Settings show the order instead: clone, `cxt setup`
(which registers the repository and ends as not connected), pair it, run
`cxt setup` again, and make the repository public in Settings if wanted (new
repositories start private).

A repository that is not connected is said in four places:

- the Sessions tab shows a member a notice with a link to that page; one who
  only views the repository is not told, and is not asked for;
- `cxt setup` prints the line with the address and ends as not complete, with
  exit status 1, after it set up everything on the computer;
- `cxt doctor` reports the problem `github-not-connected` with the address;
- the repository's Settings show the steps and a link to the page.

A server without a GitHub App says nothing in those places: it reads GitHub as
the next section describes. A server from before this route answers 404, which
cxt and the web read as a server that does not say.

The server reads a repository only through the installation it is bound to.
A repository that no connection was told to read is not read, whether or not
its owner has installed the App, and is told as `not_connected`. A repository
that was bound through the installation of another owner space is read
through that installation. No operator token stands in for an installation.

## How GitHub tells the server

Only through the GitHub App: GitHub sends the events of every repository of an
installation to `/api/v1/github/webhook`, signed with
`CXT_GITHUB_APP_WEBHOOK_SECRET`, and the server reads the installed
repositories with the installation's token, private ones too. An event only
tells: what the server stores of commits, branches and pull requests it reads
from GitHub itself.

The repository webhook of earlier releases (`/api/v1/hooks/github`, secret
`CXT_GITHUB_WEBHOOK_SECRET`, set up by `scripts/github-webhook.sh`) and the
operator token `CXT_GITHUB_TOKEN` are removed. The route answers 404; delete
such a webhook from the GitHub repository's settings. A server without a
GitHub App reads public repositories without a credential: GitHub allows 60
requests an hour for each address the server sends from, and the first read
of a repository with a few hundred pull requests needs several hundred.

## Operational behavior and limits

- One installation is linked to one CXTHub owner namespace. Multiple repository
  bindings share that installation; an external repository is bound once within
  it, and a CXTHub repository in at most one connection. A binding ends when a
  maintainer of the repository who manages the connection removes it, when the
  connection is disconnected, or when the GitHub repository leaves the
  installation. An unrelated GitHub account cannot replace an installation
  through a reconnect.
- Source repository and account IDs survive GitHub renames. Verified API requests
  use the new name while the stored origin remains unchanged. Transfers
  to another GitHub owner require new authorized installation and binding.
- Webhooks persist before acknowledgement. Duplicate delivery IDs must have the
  same event kind and content hash. Completed payloads are discarded while the
  idempotency proof remains. PostgreSQL transactions and leases allow multiple
  workers and restarts; applying a delivery rechecks the connection and its
  binding inside the repository transaction.
- Installation/member changes immediately suspend imported grants until an
  authoritative REST refresh. Reconciliation runs every five minutes; imported
  grants expire after ten minutes without refresh. Remote failures narrow access
  and retry. Disconnect and organization offboarding remove derived grants;
  independent manual memberships remain.
- Team members returned by GitHub include child-team membership according to the
  GitHub API. This does not create or mirror a nested CXTHub team hierarchy.
- A push or pull-request delivery only asks for a read of the remote; the
  remote Git reader reads branch heads, commits and pull requests from GitHub,
  at once: it hears from the store that a read was asked for. A second read of the same
  repository starts no sooner than ten seconds after the first, so a pull
  request opened right after its push is read up to ten seconds later. A read
  with nothing new costs three requests; one after a push of up to a hundred
  commits costs four. The first read of a repository goes through every pull
  request, forty requests at a time with a minute between: a repository with
  a few hundred pull requests takes about ten minutes.
  The reader also reads without being asked, every six hours, which makes up
  for a delivery that never arrived; a member's cxt asks for a read after it
  pushed or fetched, and so does a look at the Sessions tab once the last read
  started five minutes ago or more. That look is what reads a push made where
  no delivery arrives and no cxt runs. No session is moved or merged by a
  delivery, and nothing is inferred from a pull request's title or a
  repository URL.
- No operator token: a repository is read only through the installation it is
  bound to, and a server without a GitHub App reads public repositories
  without a credential.
- GitHub.com only. GHES, direct Enterprise installations/API operations, SCIM/SSO,
  automatic role mirroring, billing and provider-user-token storage are excluded.
- Durable request/idempotency metadata has no retention sweep in this release;
  completed webhook bodies are cleared and PostgreSQL workers query only due jobs.
  Retention can be added without changing the external access contract.

## Validation status

Code and synthetic/local verification are complete before live rollout:

- Backend full test/vet, focused GitHub OAuth/token/webhook tests with race detector.
- PostgreSQL 16 migration and three repeated race runs of transaction, permissions,
  rollback and source-aware team/offboarding contracts.
- Frontend unit, i18n, dependency-boundary, typecheck and production build checks.
- Full browser E2E at the time, including MCP and authorization regressions;
  GitHub connection selection/generation and mobile layout covered.
- Terraform initialization without backend state and validation; no cloud apply.

Still required in the operator environment: create/configure both registrations,
set real secrets and callback domains, verify real personal and organization
installations, sign-in/account-linking, signed webhook delivery, team removal and
reconnect. Fixture tests do not certify those live operations. Keep
`VITE_GITHUB_LOGIN=false` and the server App variables unset until configured.


Firebase GitHub login uses an OAuth registration configured in Firebase. Server
repository access uses a GitHub App; its private key and webhook secret never
reach the browser. Development/staging and production use separate callbacks and
credentials. No user needs to supply a PAT for the normal installation flow.

## Research basis (checked 2026-09-25)

- [Firebase GitHub authentication](https://firebase.google.com/docs/auth/web/github-auth)
- [Email trust and linking](https://docs.cloud.google.com/identity-platform/docs/concepts-manage-users)
- [Installation callback verification](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/about-the-setup-url)
- [Installation authentication](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-as-a-github-app-installation)
- [GitHub team members](https://docs.github.com/en/rest/teams/members#list-team-members)
- [Enterprise installation limitations](https://docs.github.com/en/enterprise-cloud@latest/apps/using-github-apps/installing-a-github-app-on-your-enterprise)
- [Webhook failure recovery](https://docs.github.com/en/webhooks/using-webhooks/handling-failed-webhook-deliveries)
