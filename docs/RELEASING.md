# Releasing CXTHub

CXTHub uses Semantic Versioning tags:

```text
vMAJOR.MINOR.PATCH
vMAJOR.MINOR.PATCH-rc.N
```

The project is currently pre-1.0. Minor versions may introduce substantial
changes, but every breaking change still requires explicit migration notes.

## Release ownership

Only maintainers may create release tags. The repository owner is the final
release authority and pushes every release tag by hand; automation and coding
agents never create, move or delete a tag. Release automation uses the
repository-scoped `GITHUB_TOKEN`. The "Mirror release tag" workflow, which
copies the owner's tag to the CLI repository, uses a short-lived token of the
repository sync App limited to `wnsdy95/cxthub-cli`. No personal access token
is required.

Service deployment and open-source releases are separate operations. Creating a
tag does not deploy a hosted CXTHub service.

## Before tagging

1. Confirm the release commit is on `main` and the working tree is clean.
2. Confirm all required GitHub checks pass for that commit.
3. Review user-visible changes and update `CHANGELOG.md`.
4. Run the local release gate:

   ```bash
   make build
   make test
   make typecheck
   make lint
   make e2e
   CXT_E2E_DSN="${DISPOSABLE_POSTGRES_DSN:?set a disposable PostgreSQL 16 DSN}" make e2e-sync
   make public-check-full
   ```

5. For persistence changes, run PostgreSQL tests and migration checks.
6. Confirm the version has not already been tagged or released.
7. Confirm the existing installer and this repository's release workflow still
   publish to `wnsdy95/cxthub`. The independent CLI module path is now
   `github.com/wnsdy95/cxthub-cli`. Its generated repository gets the same
   version tag from the "Mirror release tag" workflow, and has a separate,
   manually dispatched workflow for binary archives. Do not redirect existing
   installers until a new-repository release is verified. See
   [CLI version tags](REPOSITORY_DISTRIBUTION.md#cli-version-tags).
8. Choose the commit to tag: the one the CLI repository's `main` exports. Only
   a commit that distribution exported can get the tag on the CLI repository,
   and distribution exports only the newest `main` commit with green CI, so a
   commit it passed over can never be mirrored. This prints that commit, checks
   that the version is the next one, and prints the tag command:

   ```bash
   python3 scripts/distribute-repositories.py tag --check --tag vX.Y.Z
   ```

   The same commit, without the script:

   ```bash
   curl -fsS https://raw.githubusercontent.com/wnsdy95/cxthub-cli/main/.cxthub-source.json | jq -er .source_commit
   ```

`make e2e-sync` runs the chain a Git hook starts with the real binaries. With
`CXT_E2E_DSN` it runs against PostgreSQL; without it, against the file store.
Use only a disposable database for the release gate, never production data.

The Codex reader depends on databases Codex lays out as it likes. When a new
Codex release is out, and before a release that touches the reader, run the
check against the real program. It starts Codex with a home directory of its
own, needs no login, and compares the tables, the columns and the kinds of item
that Codex writes and publishes with what cxt reads:

```bash
CXT_CODEX_BIN="$(command -v codex)" go test ./internal/adapters/sessionrecords/ -run CodexProgram -v
```

Run it from `cli/`. Without `CXT_CODEX_BIN` the test does not run.

Use a release candidate for changes that need broader installation or
compatibility testing:

```bash
git tag -s vX.Y.Z-rc.N -m "CXTHub vX.Y.Z-rc.N" <exported commit>
git push origin vX.Y.Z-rc.N
```

## Stable release

Create a signed annotated tag on the exported `main` commit from step 8, and
push that one tag:

```bash
git tag -s vX.Y.Z -m "CXTHub vX.Y.Z" <exported commit>
git push origin vX.Y.Z
```

- Sign every release tag. The "Mirror release tag" workflow mirrors only a tag
  whose signature GitHub verified and whose tagger is the owner's GitHub
  identity. Use a signing key that needs you present for each signature, such
  as a FIDO security key (`sk-ssh-ed25519`) or an agent key added with
  `ssh-add -c`; do not set `tag.gpgSign` globally with a key an agent can use
  unattended. Check a new key with
  `gh api repos/wnsdy95/cxthub/git/tags/$(git rev-parse vX.Y.Z) --jq .verification`,
  which must show `"verified": true` and `"reason": "valid"`.
- Push one tag per push, never `git push --tags`. GitHub starts no workflow for
  a push of more than three tags, so neither the Release nor the mirror runs.
- Use the next version: the next patch, minor or major of the last release, or
  a release candidate of one of those. The last release is the CLI
  repository's highest tag, or a later tag here that the CLI repository could
  not carry, such as one on a commit distribution passed over. The mirror
  refuses a version that skips ahead, because a retraction needs a higher
  version.

The release workflow runs GoReleaser, builds macOS and Linux archives for
amd64 and arm64, produces checksums, and publishes a GitHub Release. When it
succeeds, the "Mirror release tag" workflow runs main's copy of the exporter:
it waits up to 40 minutes for the export of the tagged commit, checks the tag
and creates the same tag on the CLI repository, then asks the Go module proxy
for it. See [CLI version tags](REPOSITORY_DISTRIBUTION.md#cli-version-tags) for
what it checks and what to do when it fails.

After automation finishes:

1. Verify the workflow and GitHub Release succeeded.
2. Verify checksums and expected platform archives are attached.
3. Install one published archive in a clean temporary directory.
4. Run `cxt version` and `cxt --help`.
5. Wait until the "Mirror release tag" run is green: its plan and go-proxy
   jobs succeed, and its tag job succeeds or, when the CLI repository already
   had the tag, is skipped. Then check the Go module. An earlier request for a
   version that does not exist yet is cached as missing for up to 30 minutes.

   ```bash
   GOBIN="$(mktemp -d)" go install github.com/wnsdy95/cxthub-cli/cmd/cxt@vX.Y.Z
   ```

   The installed `cxt version` prints `vX.Y.Z`, and the default page of
   <https://pkg.go.dev/github.com/wnsdy95/cxthub-cli/cmd/cxt> shows it within
   about an hour.
6. Mark release candidates as prereleases; keep stable releases non-prerelease.
7. Announce material compatibility or migration requirements.

## Immutability and rollback

Published tags and release assets are immutable. Do not force-update a tag,
delete it to hide a defect, or replace an asset under the same version. The Go
module proxy and the checksum database keep every version of the CLI module
forever, so a mirror tag cannot be taken back either.

If a release is defective:

1. Document the impact.
2. Fix the issue on a short-lived branch.
3. Merge the fix into `main`.
4. Publish the next patch version.
5. Mark the affected GitHub Release as deprecated when appropriate.
6. If Go users must not install the defective version, add
   `retract vX.Y.Z // reason` to `cli/go.mod` in that next version. A
   retraction takes effect only through a version higher than the one it
   retracts; a commit on `main` without a new tag does not retract anything.

For a compromised release, follow the private vulnerability process in
[SECURITY.md](../SECURITY.md) before public disclosure.
