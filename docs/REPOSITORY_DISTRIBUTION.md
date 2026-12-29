# Generated repository distribution

## Ownership and boundaries

The public [`wnsdy95/cxthub`](https://github.com/wnsdy95/cxthub) monorepo remains
the single source of truth. Development, reviews, integration tests, schema
changes, and release decisions stay here under [CONTRIBUTING](../CONTRIBUTING.md)
and [BRANCHING](BRANCHING.md). Component repositories are generated deployment
or distribution artifacts, not independent development trunks. Never edit a
mirror, merge a mirror-only fix, or synchronize changes back into the monorepo.

| Component | Destination | Visibility | Export layout |
|---|---|---|---|
| CLI | `wnsdy95/cxthub-cli` | Public | `cli/` flattened to the root; module `github.com/wnsdy95/cxthub-cli`; binary `cxt` |
| API backend | `wnsdy95/cxthub-backend` | Private | Complete `backend/` and `schemas/` at their original paths; `deploy/Dockerfile` mapped to root `Dockerfile` |
| Web frontend | `wnsdy95/cxthub-frontend` | Private | `frontend/web/` flattened to the root, including unchanged `vercel.mjs` |
| MCP service | `wnsdy95/cxthub-mcp` | Private | Complete `backend/` and `schemas/` at their original paths; `deploy/Dockerfile.mcp` mapped to root `Dockerfile` |

Private mirrors are an operational access boundary, not a claim that their
source is secret: the originating monorepo is public. The API and MCP mirrors
intentionally share the full backend module, whose existing module path stays
`github.com/wnsdy95/cxthub/backend`. They are different executable/container
distributions, not a new Go package split.

The CLI additionally includes `docs/CLI.md`, `integrations/**` including tracked
dotfiles, `schemas/cir.schema.json`, `schemas/fixtures/harness-text-v1.json` and
`scripts/test-go-batches.py` at those root-relative paths. Help and integration
tests require the CLI reference and integration assets; preserve their paths
and dotfiles rather than copying only visible directory entries. `NOTICE`
and third-party notices are shared. License files follow
[LICENSING.md](../LICENSING.md): the CLI mirror's root `LICENSE` is the Apache
License 2.0 from `cli/LICENSE`, the frontend mirror's is the server license
from `frontend/web/LICENSE`, and the API and MCP mirrors carry the source root
`LICENSE` map with `backend/LICENSE` and `schemas/LICENSE` at their paths. All
of them come from the source; do not maintain mirror copies by hand.
`distrib/repository-templates/{cli,backend,frontend,mcp}/` supplies
each generated README and workflow. CLI release templates live there too. The
source allowlist in `distrib/repositories.json` also copies the source root
`.gitignore`; it is not a separately maintained component configuration.

PostgreSQL is the existing shared **resource**, not another source repository.
Both services use the same database and migrations. There is no fifth export,
database provisioning, data migration, or cloud resource creation in repository
distribution.

## Exact-commit export contract

- Resolve one full source commit SHA, and use it for every component in a
  release set. Read only the explicit tracked-file allowlist from that commit,
  including the templates; never export a dirty worktree or a moving branch.
- Copy snapshots, not source Git history. Do not use a fork, subtree history,
  or mirror push of the source repository. Initial component heads start new
  histories; later generated commits may retain their own export history.
- Record the source SHA and the component identity in `.cxthub-source.json`.
  It also records the source tree and exported file modes and SHA-256 hashes.
  Retain a release-set record mapping that SHA to all four destination commit
  SHAs and the verified exported trees. A component commit SHA is not the
  source commit SHA and need not match another component SHA.
- Fail closed on unexpected paths, credentials, missing inputs, or independent
  mirror edits. Do not overwrite drift or force-push to make a check pass.
- The publisher must never call a cloud deploy hook or API. The owner-approved
  Cloudflare Git integration deploys frontend mirror pushes automatically. Render
  API/MCP deployment and database operations remain manual.

The source monorepo maintains `distrib/repositories.json`,
`scripts/distribute-repositories.py`, provenance/release-set verification, and
the gated synchronization workflow. This runbook describes the maintainer
handoff, not a claim that publishing or cloud setup has already happened.
Do not substitute a broad recursive copy or an ad hoc push script.

## Checks before initial publication

1. Complete and review the source changes, including export tests and generated
   layouts. Follow the ordinary short-lived source branch and PR process.
2. Run the monorepo's required checks and applicable development tests, including
   CLI tests, backend tests, cross-module parity, PostgreSQL contracts, frontend
   unit/build checks, and full-stack E2E against a disposable database. Consult
   [CONTRIBUTING](../CONTRIBUTING.md) and source CI for the complete commands.
3. Merge the source PR only after those checks pass. Export validation before
   merge is a rehearsal, not permission to publish initial component heads.
4. Select the exact current source `main` commit, verify its latest push CI
   succeeded, and generate all four exports from that single SHA. Confirm the
   source commit contains the reviewed exporter/configuration and templates.
5. Check the generated repository layouts and run their packaging checks before
   authorizing the first publication. Do not treat an unmerged feature-branch
   SHA or successful partial component tests as the release gate.

### Generated CI is deliberately narrower

| Mirror | Checks | Limitation |
|---|---|---|
| CLI (public) | Build, vet, ordinary package tests, bounded delivery/CLI test batches | No sibling backend; cross-module parity and integration stay in the monorepo |
| Backend | Default and `postgres` builds/vet, `cxtd` build, root Docker build | Full backend/cross-module/PostgreSQL test execution stays in the monorepo |
| Frontend | `test:unit`, architecture, locale, Vercel checks, typecheck/build | Full-stack Playwright remains mandatory in monorepo CI |
| MCP | Default and `postgres` builds/vet, `cxt-mcp` build, root Docker build | Full backend/cross-module/OAuth/PostgreSQL test execution stays in the monorepo |

These checks validate distribution packaging; they do not replace source CI.
Source CI runs them for every component, on the exported source and before
anything is published: `cli` and `web` for the CLI and the frontend,
`backend-checks` for the builds and vets of the servers, and `docker` for their
images, built from the exported roots. A failure there stops the distribution.
The CLI mirror runs its own again for each push. The three private mirrors run
theirs only for a pull request or when started by hand, since the Actions
minutes of a private repository are limited.
Backend and MCP keep test files but do not pretend their complete test suites
can run without monorepo-only peers. Their READMEs explicitly explain this.

Backend and MCP vet steps serialize package compilation (`-p 1`) and set
`GOMEMLIMIT=4GiB` for that step only. Cold PostgreSQL test-package compilation
otherwise exhausted a private runner's RAM and swap before vet completed.
This is a soft Go runtime memory budget, not a process RSS cap. All packages,
test files, and default vet analyzers remain included; optimized production
builds, Docker builds, and the 20-minute packaging job limits are unchanged.
Do not replace this with skipped checks or a timeout increase.

## Authentication and owner bootstrap

The dedicated `cxthub-mirror-sync` GitHub App is installed on the four target
repositories. Its App ID and private key are configured only in the source
repository, and `REPOSITORY_SYNC_ENABLED=true` enables the gated workflow.
Do not repurpose the product's GitHub integration App or copy an owner's PAT
into Actions. These are separate integrations.

For persistent synchronization, the owner must:

1. Register a dedicated GitHub App and install it on **only these four target
   repositories**, not every repository owned by the account.
2. Request repository **Contents: read and write** and **Workflows: write**.
   Workflows write is needed because the generated payload contains
   `.github/workflows/**`; it is not permission to administer Actions, secrets,
   or infrastructure. Metadata read access is implicit. Do not request unrelated
   repository, organization, or account permissions. GitHub documents the
   [Contents/Workflows permissions for Git refs](https://docs.github.com/en/rest/git/refs#create-a-reference).
3. Store `REPOSITORY_SYNC_APP_ID` as an Actions **variable** and
   `REPOSITORY_SYNC_APP_PRIVATE_KEY` as a **secret of the Actions environment
   `repository-sync`**, in the **source monorepo only**. The environment
   deploys only from `main`, so only the jobs of main's reviewed workflows
   that name it, `synchronize` in "Distribute repositories" and `tag` in
   "Mirror release tag", can read the key; a workflow on another branch, a
   tag or a pull request cannot. Do not keep a repository secret of that
   name: every workflow of every branch can read a repository secret. Never
   place them in the four mirrors, source files, export artifacts,
   command-line arguments, logs, or plaintext handoff notes. The setting is
   described under [owner steps for version tags](#owner-steps-for-version-tags).
4. Set source Actions variable `REPOSITORY_SYNC_ENABLED=true` only after review;
   the source workflow is disabled by default without that opt-in.
   It must obtain
   a short-lived installation token restricted to the four repositories and
   the necessary permissions, and use source `GITHUB_TOKEN` only for source
   access. Do not grant the sync App source write access. Keep the gate closed
   until the App and required source settings are present. Publishing needs no
   target Actions permission. The separate `verify` command reads target CI and
   therefore needs Actions read access if authenticated as an App. Keep this
   dedicated sync App's requested permissions unchanged: run final verification
   using the authorized owner's existing `gh` authentication instead. Do not
   silently add Actions read or a copied PAT to the persistent sync setup.
5. Configure target rulesets so only the approved generated-publication path
   can update `main`, while preventing deletion/force-push and protecting
   immutable release tags; the tag rulesets are listed under
   [owner steps for version tags](#owner-steps-for-version-tags). Do not weaken
   the source PR rules for mirror sync.

Generated commits use the installation's real `<app-slug>[bot]` identity and
numeric bot-ID noreply email, as documented by
[create-github-app-token](https://github.com/actions/create-github-app-token#configure-git-cli-for-an-apps-bot-user).
Do not use an unregistered placeholder author or impersonate the owner's account.
The CLI mirror has deletion/non-fast-forward protection. Private mirror
rulesets are unavailable on the current GitHub plan; exporter drift and
expected-head checks still apply, but are not server-enforced branch protection.

An explicitly authorized owner bootstrap using existing owner authentication is
allowed before App registration, after source tests and merge. Use the same
exact-commit exporter and verification; never copy the owner's credential into
workflow secrets, a URL, or an export. Do not print token/key contents. Bootstrap
does not establish unattended sync and does not authorize deployment. Empty
repository creation or ownership changes require a separate owner action. The
owner created and published all four repositories with the visibility listed
above and `main` as their default branch. Initial publication used owner
authentication; subsequent synchronization uses the dedicated App. The frontend
is connected to Cloudflare with automatic Git deployment approved by the owner.

## Exporter commands

Run these from the source monorepo. Use a full, reviewed source SHA in
`SOURCE_SHA`. Local `export` is a read-only preparation step and may validate a
committed candidate before merge; **publishing initial heads still requires
the source PR to be merged and current source `main` push CI to pass**.

```bash
python3 scripts/distribute-repositories.py export \
  --ref "${SOURCE_SHA:?set the full source commit SHA}" \
  --component cli --output "../repository-exports/$SOURCE_SHA/cli"
```

Repeat with `--component backend`, `frontend`, and `mcp` and a matching output
path. Each output directory must be **new**. Export reads the selected commit,
not uncommitted edits. Check `.cxthub-source.json` in each output.

Before publication, install the required local tools, including `gitleaks` on
`PATH`, and use existing authorized owner `gh` authentication or the gated
App workflow. HTTPS Git credentials are supplied through `gh auth git-credential`:
the App workflow uses its short-lived `GH_TOKEN`; owner bootstrap falls back
to local `gh` authentication. Never copy a token into a remote URL or this
documentation. The workflow handles credentials; do not print or paste them.

After the source merge/check gate and explicit publication authorization:

```bash
python3 scripts/distribute-repositories.py publish \
  --ref "${SOURCE_SHA:?set the current verified source main SHA}" \
  > ../repository-publication-receipt.json
```

`publish` checks current source `main` and its latest successful push CI,
destination visibility, provenance, drift, and stale heads. It scans exports
with `gitleaks`, refuses non-fast-forward updates, and emits a JSON publication receipt on
stdout. This receipt is **not deployment-ready**; target CI is still a separate
gate. Only retain a receipt as successful if the command exits successfully.

The publisher constructs each commit with the exact observed target head as
its parent, checks ancestry, then uses an explicit expected-head Git lease.
The `--force-with-lease=refs/heads/main:<expected>` flag serves only as a
compare-and-swap fence: it cannot authorize rewriting history in this path.
An intervening forward edit, reset, deletion, or concurrent initial creation
fails instead of being overwritten. Source eligibility is checked again before
each write and before certification. Four repositories still do not form one
cross-repository transaction; a superseded source can leave an incomplete set.

CI completion events are wakeups, not publication revisions. The gated workflow
always reads protected `main` after obtaining its execution slot and requires
successful CI for that exact current revision. Thus a delayed old completion
cannot replace a queued new publication with a permanently stale revision.
When `main` has moved past the commit whose CI run woke the workflow, the run
ends green without publishing: the CI run of the newer commit wakes its own.

After all four target push CI runs finish, the authorized owner verifies with
local `gh` authentication that can read all four repositories' Actions results.
Do not run this step under the limited sync App token:

```bash
env -u GH_TOKEN -u GITHUB_TOKEN \
  python3 scripts/distribute-repositories.py verify \
  --ref "${SOURCE_SHA:?set the published source commit SHA}" \
  > ../repository-deployment-ready-receipt.json
```

`verify` requires all four remote `main` exports to match exactly and their
latest **push CI** runs to succeed. It emits the deployment-ready JSON receipt
containing immutable component commit SHAs. These are pinned commit identities,
not a claim that the local receipt file is tamper-proof; retain it in the
operator's controlled release record. Neither command deploys cloud services.

## Publish and verify one release set

The four pushes are **not atomic**. Even a successful source workflow step or
three successful pushes is not a completed release set.

1. Confirm automatic Render deployments and Blueprint synchronization remain
   disabled. Cloudflare Git deployment is enabled for the frontend by explicit owner
   approval; a frontend push may deploy before the remaining mirror checks finish.
2. Publish the four generated heads using the approved owner bootstrap or the
   gated source App workflow. Record each destination's actual commit SHA.
3. After **all four pushes**, fetch each remote `main` and verify its tree and
   provenance against the export for the same selected source SHA. Use the
   exporter's release-set verification, not commit messages alone. Confirm the
   repository identity, public/private visibility, expected files, and absence
   of source history or extra payloads.
4. Wait for the CI of the CLI mirror on that exact exported commit, and retain
   the source CI evidence and complete release-set verification record. No
   result is not a success. Verification requires the push-triggered CI of the
   source commit, which checked all four exports, and that of the CLI mirror; a
   manually dispatched run does not substitute for either. Restore the correct
   push trigger or resolve the failed run without editing a mirror.
5. Only then hand the verified source SHA, four destination SHAs, check results,
   and rollback reference to the person responsible for manual Render deployment.
   Re-check remote heads immediately before handoff; use the recorded exact
   commits rather than resolving a later moving `main` at deploy time.

If any push, verification, or check fails, mark the entire set incomplete and
do not manually deploy Render services. Cloudflare may already have deployed the
frontend: inspect its exact commit and review rollback if compatibility is broken.
Automatic frontend deployment is not an atomic four-service release. Investigate drift,
retry only through the exporter using the same source SHA where appropriate,
then repeat verification of **all four** heads. If a new source fix is required,
merge it normally and publish a new complete set. Never repair a mirror by hand
or roll its branch back with a force-push. Retain the previous verified set for
an explicitly reviewed runtime rollback, including schema compatibility.

## Deployment handoff

This section is an operator plan, not authorization to create resources or
change a service now. No cloud credentials or deploy hooks belong in generated
CI or repository-sync automation.

### Render API and MCP

[`deploy/render-repositories.yaml`](../deploy/render-repositories.yaml) is the
repository-based, initial budget handoff alternative to the root `render.yaml`.
It uses free API/MCP services and a PostgreSQL 16 `0.1c-256mb` database with 20 GB
storage and storage autoscaling disabled. The root file retains the larger paid
service profile; do not import it for the budget deployment. Both preserve
service names, region, health checks, ports, environment values/references, and
database identity and network isolation. Repository/branch, root Dockerfile
paths, and manual deployment policy also differ. See the
[budget limits and migration checks](../deploy/RENDER.md#initial-budget-deployment).

Render's [Blueprint specification](https://render.com/docs/blueprint-spec)
supports explicit service `repo` URLs, root-relative `dockerfilePath` and
`dockerContext`, and `autoDeployTrigger: off`. The private repository connection
must have access to both backend and MCP targets. The quoted `"off"` value in
the YAML is intentional: it is a string, not a YAML 1.1 boolean.

- API source: `https://github.com/wnsdy95/cxthub-backend`, branch `main`,
  Dockerfile `./Dockerfile`, context `.`.
- MCP source: `https://github.com/wnsdy95/cxthub-mcp`, branch `main`,
  Dockerfile `./Dockerfile`, context `.`.
- Keep the existing `cxthub-postgres` PostgreSQL 16 resource and both DSN
  references unchanged. Preserve the existing Firebase project and public
  frontend/custom-domain origin, API secure-cookie setting, and exact CORS
  origin reference. Keep existing secrets in their service settings.

Service auto-deploy settings do **not** disable Blueprint automatic sync. Set
the existing Blueprint's **Auto Sync to No** separately. Do not import a second
Blueprint for the same resources or click a creation/deployment confirmation as
a validation step. The owner must review a single existing Blueprint's source
path transition and every proposed change; stop if it would create or replace
services or the database. See Render's
[Blueprint ownership and manual sync guidance](https://render.com/docs/infrastructure-as-code).

After the full release set passes verification and an operator approves the
handoff, manually deploy each recorded component SHA using Render's **Deploy a
specific commit**, not **Deploy latest commit**. Check both `/healthz` endpoints
and shared-database readiness before the frontend cutover. The deployment
operator must review migration/backward compatibility and the rollout order;
for the combined-API-to-MCP split, follow the specific ordering in
[deploy/RENDER.md](../deploy/RENDER.md#migrating-from-combined-cxtd).
See [Render's manual deployment documentation](https://render.com/docs/deploys#manual-deploys).

### Cloudflare frontend

A Worker connected to `wnsdy95/cxthub-frontend` builds each generated push to
`main` by itself, with the owner's approval; the mirror's CI and the publisher have
no deployment step and no Cloudflare token. It does not wait for the other mirrors:
keep frontend changes compatible with the deployed API and MCP. The source PR and a
successful CI run on the source's `main` remain the publication gates. For a manual
retry, build the recorded new `cxthub-frontend` commit, not a failed build of an
older one. See [the web on Cloudflare Workers](../deploy/CLOUDFLARE.md).
`cloudflare/site.json` is written by that build and is not in the mirror.

### Vercel, the other possible host

Vercel served the web until December 27, 2026. Its project is not connected to the
mirror any more and no domain points to it, so it builds nothing. The mirror still
carries what a build there needs. To use Vercel again:

1. Connect the project to `wnsdy95/cxthub-frontend`: production branch `main`,
   repository root `.`, `npm run build`, output `dist`. A push then builds there too.
2. Set the values of [deploy/RENDER.md](../deploy/RENDER.md): distinct
   `CXT_API_ORIGIN` and `CXT_MCP_ORIGIN`, the three Firebase web settings, and no
   `VITE_API_BASE` override for the same-origin setup. Never store service secrets
   in browser-exposed `VITE_*` variables. The public frontend origin, Firebase's
   authorized domains and the API's and MCP's identity must stay consistent.
3. Check the new build, and only then point the domain's records to it.

Preserve the root `vercel.mjs` byte-for-byte from `frontend/web/vercel.mjs`,
including rewrite order and security headers: the build for Cloudflare reads the
same file.

Keep environment-dependent configuration behind the `createVercelConfig()`
factory rather than an exported object literal containing computed destinations.
The exported literal was rejected by Git import before the build with a missing
rewrite destination. Local static-parser checks reject its template expressions;
the factory avoids partial extraction and keeps the configuration together for
build-time evaluation. The hosted Git-import parser is not part of the local test.
`npm run check:vercel` guards the dynamic export boundary, bundles and evaluates
the configuration in a separate Node process, and checks that every serialized
rewrite retains its destination. Missing deployment variables still fail closed.
Consent rewrites must precede the general API proxy.
A local configuration check does not replace an owner-approved Git import and
deployment check on Vercel.

### CLI compatibility

The existing `distrib/install`, its monorepo URLs and the source release
workflow still publish the CLI's binary releases from this repository. Since
signed releases, the source `.goreleaser.yaml` makes a draft release that the
owner publishes with `scripts/sign-release.sh` ([RELEASING](RELEASING.md#signing-and-publishing)).
Do not redirect old install paths: cxt's automatic updates read
`wnsdy95/cxthub` releases too. The CLI repository's README starts with
`go install` and a source build.

The generated root `goreleaser.yaml` builds `./cmd/cxt` as `cxt`. Its release
workflow is manual, uses only that repository's `GITHUB_TOKEN`, validates a
`vX.Y.Z` tag reachable from exported `main`, reruns CLI checks, and refuses an
existing release. The owner may dispatch it from `main` with a tag that the
"Mirror release tag" workflow created. Failed or published releases must not
be repaired by replacing a tag or overwriting assets; use a new patch tag. No
cloud deployment follows a CLI release.

## CLI version tags

The CLI repository carries the owner's release tags, so that
`go install github.com/wnsdy95/cxthub-cli/cmd/cxt@vX.Y.Z` and `@latest` install
a release and pkg.go.dev shows it. Its tags are made only by the
`.github/workflows/release-tag.yml` workflow ("Mirror release tag") of this
repository, with the sync App's token limited to `wnsdy95/cxthub-cli`. Nobody
tags the CLI repository by hand, and no agent ever pushes a tag. Two settings
enforce this: the CLI repository lets only the sync App create a `v*` tag,
and the App's key is a secret of the `repository-sync` environment, which
only main's reviewed workflows can use (owner steps 2 and 3 below).

### How a tag is mirrored

1. The owner pushes a signed `vX.Y.Z` tag on the exported `main` commit, one
   tag per push, as [RELEASING](RELEASING.md#stable-release) describes.
2. The Release workflow of that tag builds the archives into a draft release,
   which the owner publishes later with `scripts/sign-release.sh`.
3. When the Release run succeeds, "Mirror release tag" starts from its
   `workflow_run` event. GitHub runs that workflow file as it is on the default
   branch, so a tag on any commit runs main's reviewed copy. It reads the tag
   name from the run's `head_branch` and the commit from its `head_sha`, and
   checks out `main`, never the tagged commit. It runs only for a successful
   push run of this repository whose actor is the owner, and only while the
   variables `REPOSITORY_SYNC_ENABLED` and `CLI_RELEASE_TAGS_ENABLED` are
   `true`.
4. In the `plan` job, with no write token, `distribute-repositories.py tag
   --tag vX.Y.Z --expect-commit <head_sha> --wait 2400` reads the tag with
   `git ls-remote` and refuses it at once unless:
   - it still points at the commit the Release run built;
   - it is annotated, named `vX.Y.Z` or `vX.Y.Z-rc.N` with major version 0 or
     1, and its tagger is `63093692+wnsdy95@users.noreply.github.com` or
     `wnsdy95@users.noreply.github.com`;
   - GitHub verified its signature (`verified: true`, reason `valid`), and
     GitHub's tag object has the same name and commit;
   - its commit is on `main`;
   - the CLI repository has no tag of that name at another commit;
   - the version is above the CLI repository's highest tag and is the next
     one: the next patch, minor or major, an rc of one of those, or the
     release of an rc. The version before it is the CLI repository's highest
     tag, or a later release tag of this repository that was itself the next
     one, such as a release whose commit distribution passed over. A tag that
     skipped ahead never counts, so a typo such as v0.30.0 is refused, and so
     is v0.31.0 after it.

   It then reads the CLI repository's `main` anonymously every 30 seconds, for
   up to 40 minutes, until a commit's `.cxthub-source.json` names the tagged
   commit, and reads the tag again each time. That commit's files must equal
   a fresh export of the tagged commit.
5. Only when the plan is ready does the `tag` job, in the `repository-sync`
   environment, mint the App token, scoped to `cxthub-cli` with Contents and
   Workflows write; Workflows write is kept because the tagged commit
   contains `.github/workflows/**`, and the App already holds both. The script
   checks everything again, reads the tag once more, creates an annotated tag
   whose message names the source tag object and commit, and pushes it
   without force. A tag that already exists is never changed.
6. The `go-proxy` job, with no permissions, asks proxy.golang.org for
   `@v/vX.Y.Z.info` until it names the tagged commit, for up to 35 minutes,
   and waits for `@v/list` to list the version. It then checks, as a warning
   only that never fails the run, that pkg.go.dev's `/v1/module` API shows
   the version as the latest. It also runs when the plan found the tag
   already there.

Monorepo CI is the evidence for the tagged code. A mirror commit exists only
after source CI passed on that exact source commit, and that CI built, vetted
and tested the same exported bytes. The mirror's own CI is not waited for.

The mirror reads only the tag, never the GitHub Release, so it does not wait
for the owner to publish the draft, and `go install ...@vX.Y.Z` can work before
the binary release is published. A draft that is never published (for example
because its rebuild did not match) leaves the CLI repository with that tag;
the next version follows it as usual.

### When the workflow fails

The run is red and the CLI repository is unchanged unless the log says
`created`. GitHub emails the owner about failed runs when Actions failure
notifications are on.

| Failure | Meaning | What to do |
|---|---|---|
| `is pending` | The tagged commit was not exported within 40 minutes, usually because CI on `main` was still running or failed. | Once the CLI repository's `main` exports the commit, re-run the failed run. |
| `passed over without exporting` | `main` moved on before distribution exported the tagged commit, so the CLI repository can never carry this tag. | Tag the commit the CLI repository's `main` exports with the next version (`tag --check` prints it). |
| `tags are immutable` | The CLI repository already has this tag at another commit. | Investigate; never move or delete the tag. Publish the next version, with `retract` in `go.mod` if the existing one must not be used. |
| `points at ..., not at ...` | The tag moved after its Release run. | Investigate; a moved tag is never mirrored. |
| `skips versions` or `is not above` | The version is not the next one. | Tag the exported commit with one of the versions the message names. |
| A signature or tagger refusal | The tag is not a release the workflow may mirror. | Push a correct tag for the next version. Only v0.2.0 and v0.3.0, made before signing was required, can be back-filled without a signature (below). |
| `go-proxy` fails | The tag exists, but the proxy does not serve it as expected yet. | Re-run the `go-proxy` job; it only reads. |

The log of every run also lists, as warnings, existing CLI repository tags
whose message or manifest does not name the source tag and commit. Such a
warning never fails the run.

To see what to tag before tagging, run the read-only check from an up-to-date
clone. It prints the commit the CLI repository's `main` exports, the highest
tag there, and the tag command, and refuses a version that skips ahead:

```bash
git fetch origin main
python3 scripts/distribute-repositories.py tag --check --tag vX.Y.Z
```

### Back-filling an existing tag

The owner can run "Mirror release tag" by hand from `main` (Actions, "Mirror
release tag", "Run workflow") with an existing tag. Only the owner's manual
run may set `allow_unsigned`, which waives the signature check for the
monorepo tags v0.2.0 and v0.3.0 and nothing else. They are the tags made
before signing was required, and the script names their tag objects
(`UNSIGNED_BACKFILL` in `scripts/distribute-repositories.py`), so another
unsigned tag, or another tag object under either name, is refused; making an
exception needs a reviewed change on `main`. The tagger, `main`, the export,
its bytes and the version step are still checked, and the tag message records
that the source tag was not signed. The exports of v0.2.0 and v0.3.0 are the
CLI repository commits `129ba9c8` and `4679345d`. Because of the version step,
back-fill v0.2.0 before v0.3.0 if both are wanted. A coding agent never starts
this workflow.

A back-filled tag carries the source as it was released. v0.3.0 predates the
generated package comment, so its pkg.go.dev page shows the comment it was
released with. The default page shows the generated one from the first
release tagged after this change, and `cmd/cxt@main` shows it from the first
export after the merge. v0.2.0 and v0.3.0 also predate printing the module
version: installed with `go install`, their `cxt version` prints `cxt dev`,
and so does `@latest` until a release after v0.3.0 is mirrored.

### Go module proxy and pkg.go.dev

After every synchronization, the `go-proxy` job of "Distribute repositories"
asks proxy.golang.org for the exported CLI commit (`@v/<commit>.info`), and
checks that the answer names that commit. pkg.go.dev reads the proxy's index,
so it lists the new pseudo-version within minutes, and
`https://pkg.go.dev/github.com/wnsdy95/cxthub-cli/cmd/cxt@main` shows the
newest export with its generated package comment. That job only warns, since
the proxy is outside this repository.

The default page, without `@main`, shows the newest version tag once the CLI
repository has one, and moves only when a new tag is mirrored. Before the first
tag it stays on whatever pseudo-version pkg.go.dev first saw. It shows the
package comment of that tag's source, so a back-filled v0.3.0 still shows the
old comment until the next release is mirrored. To check:

```bash
curl -fsS https://proxy.golang.org/github.com/wnsdy95/cxthub-cli/@v/list
curl -fsS https://pkg.go.dev/v1/module/github.com/wnsdy95/cxthub-cli
```

### Owner steps for version tags

These are one-time settings that only the owner can make. Do steps 1 to 5
before step 6, which turns the mirror on.

1. On this repository, split the existing "Protect release tags" ruleset for
   `refs/tags/v*`: keep *Restrict creations* with the owner's bypass, and move
   *Restrict updates* and *Restrict deletions* to a second ruleset with no
   bypass. Then even the owner's credentials, or an agent using them, cannot
   move or delete a release tag.
2. On `wnsdy95/cxthub-cli`, add two tag rulesets for `v*`: "immutable", with
   *Restrict updates* and *Restrict deletions* and no bypass; and "creation",
   with *Restrict creations* and only the sync App `cxthub-mirror-sync` in
   its bypass list. Check them with
   `gh api repos/wnsdy95/cxthub-cli/rulesets`.
3. On this repository, limit the sync App's key to main's reviewed workflows,
   since with step 2 the key alone can create a CLI repository tag:
   - In Settings, Environments, open `repository-sync` (the first run of
     either workflow after this change creates it) or create it. Under
     *Deployment branches and tags* choose *Selected branches and tags* and
     add only the branch `main`: no tag rule, and no required reviewers,
     which would stop the unattended runs.
   - Add `REPOSITORY_SYNC_APP_PRIVATE_KEY` there as an environment secret,
     then delete the repository secret of that name. Until then the jobs keep
     reading the repository secret, so distribution never stops.
   - Check with `gh api repos/wnsdy95/cxthub/environments/repository-sync
     --jq .deployment_branch_policy`, which must show
     `"custom_branch_policies": true`;
     `gh api repos/wnsdy95/cxthub/environments/repository-sync/deployment-branch-policies --jq '.branch_policies[] | [.type, .name]'`,
     which must list only `["branch","main"]`; and
     `gh secret list --repo wnsdy95/cxthub`, which must no longer list the key.
4. Register a signing key that needs the owner present for each signature (a
   FIDO `sk-ssh-ed25519` key, or an agent key added with `ssh-add -c`) as a
   *Signing Key* on GitHub. Do not rely on a global `tag.gpgSign` with an
   unlocked agent key. Confirm it by pushing a signed release candidate and
   checking that `gh api repos/wnsdy95/cxthub/git/tags/<tag object> --jq
   .verification` shows `"verified": true`; its Release run makes a draft
   prerelease, which `scripts/sign-release.sh` publishes.
5. Turn on GitHub's notifications for failed Actions runs.
6. Set the variable:
   `gh variable set CLI_RELEASE_TAGS_ENABLED --body true --repo wnsdy95/cxthub`.
7. Back-fill v0.3.0 (and first v0.2.0, if wanted) by a manual run with
   `allow_unsigned`, as above. This moves the default pkg.go.dev page from the
   old pseudo-version to v0.3.0, which still shows the package comment
   v0.3.0 was released with, and makes v0.3.0 `@latest`, whose `cxt version`
   prints `cxt dev`. The generated comment reaches the default page, and
   `@latest` prints its version, with the next release, v0.3.1 or later, so
   tag one soon after the merge.

## Handoff checklist

Prepared source artifacts and confirmed repository setup; not evidence of a
live rollout:

- [x] Document four repository boundaries and single-source ownership.
- [x] Add per-component README and CI templates with explicit test limitations.
- [x] Prepare root CLI release templates without changing legacy install paths.
- [x] Prepare manual-only Render repository mapping with the same DB/env contract.
- [x] Verify Render field semantics and manual-sync behavior against official docs.
- [x] Owner created all four repositories with the specified visibility and
  default branch `main`; initial publication and target CI passed.
- [x] Dedicated App installed with access to only the four target repositories;
  source-only App settings registered and automatic synchronization enabled.
- [x] Owner approved automatic Git deployment of the frontend (Vercel at first, now
  Cloudflare).

PR #500 merged after source CI passed, and its initial four-repository release
set was verified. Each later source revision must pass the same source and
target checks; earlier success does not certify a new deployment.

Release gates and remaining deployment work:

- [x] Review the source exporter, allowlist, provenance verification, and gated
  synchronization workflow; validate a committed rehearsal export without pushing.
- [x] Pass initial monorepo CI and merge the source PR before initial publication.
- [ ] Owner confirms deployment/verification access and target rulesets.
- [x] Dedicated App installation, source-only credentials, and synchronization
  opt-in configured after owner approval.
- [ ] Keep Render Auto-Deploy Off and Blueprint Auto Sync No when provisioning;
  the frontend's Git deployment is separately authorized and enabled.
- [x] Publish and verify the initial four heads; repeat verification for every
  new release set and collect CI on each exact destination commit.
- [ ] Owner approves the manual service/repository handoff without creating or
  replacing any resource; verify health, routing, and rollback readiness.
- [ ] Separately approve any first CLI binary release on the CLI repository.
- [ ] Owner splits the monorepo tag ruleset, adds the CLI repository's tag
  rulesets, moves the sync App's key into the `repository-sync` environment
  limited to `main`, registers a signing key that needs the owner present, and
  sets `CLI_RELEASE_TAGS_ENABLED`; see
  [owner steps for version tags](#owner-steps-for-version-tags).
- [ ] Owner back-fills the v0.3.0 tag of the CLI repository by a manual run of
  "Mirror release tag", then tags the next release so that the default
  pkg.go.dev page shows the generated package comment.
