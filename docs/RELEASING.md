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

The Release workflow only makes a **draft** release. The owner publishes it
from the owner's own computer with `scripts/sign-release.sh`, which rebuilds
the tag, checks that the rebuilt programs are byte-identical to the draft's,
and signs a release statement with the owner's release key. No signing key is
ever in CI, and no agent signs or publishes a release. cxt installs a
published release by itself only when that signature verifies with a key it
trusts (see [Automatic updates](#automatic-updates-and-the-release-statement)).

Service deployment and open-source releases are separate operations. Creating a
tag does not deploy a hosted CXTHub service.

## Before tagging

1. Confirm the release commit is on `main` and the working tree is clean.
2. Confirm all required GitHub checks pass for that commit, including:
   - `release-reproducibility`, which shows that the release build still
     rebuilds byte for byte on Linux;
   - `release-reproducibility-macos` of the workflow **Release checks on
     macOS**, which shows the same on macOS and rebuilds a Linux goreleaser
     snapshot there: the pairing you sign, a draft built on Linux and your
     rebuild on a Mac. It is not part of CI and does not run for every commit,
     so a green CI run does not say that it passed: [run it for the commit you
     tag](#the-macos-check). **Do not tag a commit it failed for or has not
     passed for**;
   - `v032-accepts-snapshot`, which shows that computers running v0.3.2
     install a release of that commit and that this release installs the next
     one ([Compatibility with v0.3.2](#compatibility-with-v032)), and
     `v032-check-controls`, which shows that this check fails when it must.
     **Do not tag a commit for which one of the two failed on `main`**, and do
     not re-run it until it passes by chance: find out why it failed first.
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
   bash scripts/test-sign-release.sh
   bash scripts/test-install.sh
   ```

   On a Linux computer, as a user other than root and with the v0.3.2 tag
   fetched (`git fetch origin tag v0.3.2`), also run the check of
   `v032-accepts-snapshot` and its own test (`v032-check-controls`):

   ```bash
   bash scripts/compat-v032.sh
   bash scripts/test-compat-v032.sh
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

9. Confirm that `distrib/allowed_signers` and
   `cli/internal/adapters/selfupdate/release_signers.pub` of that commit list
   the release keys ([Release keys](#release-keys)). With no key listed,
   `scripts/sign-release.sh` refuses to sign, and the release stays a draft.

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

To check the release build on your own computer before tagging, with
goreleaser installed, from a clean checkout of the commit. goreleaser builds
with your own `go`, and Go switches to the version `cli/go.mod` pins only when
yours is older, so pin it, as the Release workflow's `setup-go` does;
otherwise a newer local Go gives a false mismatch on every platform:

```bash
GOTOOLCHAIN="go$(sed -n 's/^go //p' cli/go.mod)" goreleaser release --snapshot --clean
bash scripts/sign-release.sh --check-reproducible dist "$(jq -er .version dist/metadata.json)"
```

Use a release candidate for changes that need broader installation or
compatibility testing:

```bash
git tag -s vX.Y.Z-rc.N -m "CXTHub vX.Y.Z-rc.N" <exported commit>
git push origin vX.Y.Z-rc.N
```

### The macOS check

The workflow **Release checks on macOS** runs for pull requests that change how
a release is built, and once a day for `main` if anything a release holds
changed. For the commit you are going to tag, start it while that commit is the
newest on `main`:

```bash
gh workflow run release-macos.yml --repo wnsdy95/cxthub --ref main
```

GitHub cancels a job for which it has no macOS runner in 15 minutes. The
workflow then starts it again by itself, up to eight times. If no runner came,
or you do not want to wait, make the same comparison on a Mac, with the snapshot
that run built on Linux. In a clean checkout of the commit:

```bash
RUN=$(gh run list --repo wnsdy95/cxthub --workflow release-macos.yml --commit "$(git rev-parse HEAD)" --json databaseId --jq '.[0].databaseId')
DIST=$(mktemp -d)
gh run download "$RUN" --repo wnsdy95/cxthub --name release-snapshot-linux --dir "$DIST"
bash scripts/sign-release.sh --check-reproducible "$DIST" "$(jq -er .version "$DIST/metadata.json")"
bash scripts/test-sign-release.sh
```

That counts as passed for this commit when both scripts succeed. GitHub keeps
the snapshot for three days.

## Stable release

Create a signed annotated tag on the exported `main` commit from step 8, and
push that one tag:

```bash
git tag -s vX.Y.Z -m "CXTHub vX.Y.Z" <exported commit>
git push origin vX.Y.Z
```

- Sign every release tag. The "Mirror release tag" workflow mirrors only a tag
  whose signature GitHub verified and whose tagger is the owner's GitHub
  identity, and `scripts/sign-release.sh` runs `git verify-tag` before it
  signs. Use a signing key that needs you present for each signature, such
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

The release workflow runs GoReleaser, builds macOS and Linux archives
(`cxt_<os>_<arch>.tar.gz`) and Windows archives (`cxt_windows_<arch>.zip`)
for amd64 and arm64, produces checksums, and uploads them to a **draft**
GitHub Release (a prerelease for `-rc.N`). A draft reaches no computer: the
installer, `releases/latest` and cxt's automatic updates see only published
releases, so until the owner publishes it they keep serving the previous
release. The run then rebuilds the six programs as `scripts/sign-release.sh`
does and reports in its summary whether they match the draft byte for byte;
that check is an early warning only and never fails the run.

When the Release run succeeds, the "Mirror release tag" workflow runs main's
copy of the exporter: it waits up to 40 minutes for the export of the tagged
commit, checks the tag and creates the same tag on the CLI repository, then
asks the Go module proxy for it. It reads only the tag, never the GitHub
Release, so it works while the release is still a draft, and `go install
...@vX.Y.Z` can work before the binary release is published. See
[CLI version tags](REPOSITORY_DISTRIBUTION.md#cli-version-tags) for what it
checks and what to do when it fails.

After automation finishes:

1. Verify the Release run succeeded and its summary says the rebuild matched
   the draft. Verify that the draft has the four `.tar.gz` archives, the two
   Windows `.zip` archives and `checksums.txt`, and nothing else. Verify that
   the CI run of the tagged commit on `main` passed `cli-windows` and
   `release-windows-snapshot`, on `amd64` and on Windows on Arm. They gate CI
   now and every run on `main` includes them, but a pull request's run can be
   green without them (skipped when nothing a release is made of changed),
   and `release-windows-snapshot` is the job that unpacks the release's
   Windows zips on Windows and runs their `cxt.exe`. The signing script
   refuses otherwise.
2. Wait until the "Mirror release tag" run is green: its plan and go-proxy
   jobs succeed, and its tag job succeeds or, when the CLI repository already
   had the tag, is skipped. Then check the Go module. An earlier request for a
   version that does not exist yet is cached as missing for up to 30 minutes.

   ```bash
   GOBIN="$(mktemp -d)" go install github.com/wnsdy95/cxthub-cli/cmd/cxt@vX.Y.Z
   ```

   The installed `cxt version` prints `vX.Y.Z`, and the default page of
   <https://pkg.go.dev/github.com/wnsdy95/cxthub-cli/cmd/cxt> shows it within
   about an hour. If it does not, see
   [The module tag and pkg.go.dev](#the-module-tag-and-pkggodev).
3. Sign and publish the release from a terminal on your own computer
   ([Signing and publishing](#signing-and-publishing)):

   ```bash
   scripts/sign-release.sh vX.Y.Z
   ```

4. Canary: on one of your own computers, run `cxt update` right away. It
   installs the new release without waiting for auto-after. If it still
   names the release before, GitHub has not passed the new one on yet: run
   it again after a minute or two. Check
   `cxt version`, `cxt update --check` and one agent turn. Leave your other
   computers alone; they update by themselves after auto-after.

   For the first signed release (v0.3.2), there is no canary step: every
   computer runs v0.3.1 or earlier, which has no `cxt update` and no updater,
   and no computer installs it by itself. Install it by hand on every
   computer and answer its question about automatic updates. When the latest
   release trusts no release key, the script prints one install line per
   platform, pinned to the tag and to the sha256 the statement you just
   signed gives for that platform's program; the install script refuses any
   other program, also one swapped on the published release later. Use the
   line of the computer's platform (`uname -sm`):

   ```bash
   curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | CXT_VERSION=v0.3.2 CXT_SHA256=<the sha256 the script printed for this platform> sh
   ```

   Then check `cxt update --check` on each: "this cxt can replace it" and
   "automatic updates: on". From the next release on, the canary step above
   applies.
5. Install one published archive in a clean temporary directory, and run
   `cxt version` and `cxt --help`.
6. Windows canary. cxt does not install releases by itself on Windows yet,
   so on one Windows computer, in a PowerShell that does not run as
   administrator: run `cxt update` while the collector runs (right after a
   commit), which must replace `cxt.exe` and leave the old one aside as
   `.cxt-old-*.exe`; for the first Windows release, which no Windows cxt
   can update to, install with the pinned PowerShell line the script printed
   for its platform instead, and run that line again while the collector
   runs. Then run `cxt setup` in a repository; let one Claude Code turn end;
   make one commit and push it; run `cxt doctor`. Note anything Microsoft
   Defender or Smart App Control showed.
7. Announce material compatibility or migration requirements.

A tag on a commit from before signed releases (v0.3.1 and earlier) is built
with that commit's own `.goreleaser.yaml`, which publishes the release
directly, without a draft or a statement; such releases have no updater and
are installed by hand.

### The module tag and pkg.go.dev

pkg.go.dev shows the versions of the Go module `github.com/wnsdy95/cxthub-cli`
(the `module` line of `cli/go.mod`) that it finds as Git tags of the CLI
repository, where that module's `go.mod` is at the root. So its tag is the
plain `vX.Y.Z` (or `vX.Y.Z-rc.N`), and the owner makes no other tag for it:

- Never create a `cli/vX.Y.Z` tag. Go looks for a prefix like `cli/` only for a
  module that sits in a subdirectory of the repository carrying the tag, and
  only when the module path ends with it. The CLI module is the root of its
  own repository, and this repository's `cli/go.mod` declares another path
  than the one such a tag would be fetched under, so Go would refuse it, and
  pkg.go.dev would show nothing for it.
- Do not tag the CLI repository by hand and do not add a tag to the release
  script. The tag the owner pushes here ([Stable release](#stable-release)) is
  the only tag step: "Mirror release tag" creates the same `vX.Y.Z` on the CLI
  repository and asks the Go module proxy for it. Check what to tag first with
  `python3 scripts/distribute-repositories.py tag --check --tag vX.Y.Z`.
- Until the CLI repository has a version tag, pkg.go.dev shows a
  pseudo-version of its newest export. The default page then changes only when
  a new tag is mirrored, and it shows the package comment of that tag's source.
  The package comment (`cli/cmd/cxt/doc.go`) is generated from the command
  catalog, and a test fails while it is stale (`cd cli && go generate
  ./cmd/cxt`), so a release never carries a stale one.

How pkg.go.dev learns of a new version: the proxy, `proxy.golang.org`, fetches a
version from the CLI repository the first time anyone asks for it and adds it
to its index (`index.golang.org`), which pkg.go.dev reads on its own schedule,
so the page follows the tag within about an hour. The `go-proxy` job of "Mirror
release tag" is the first such request. When the page still shows the old
version after an hour:

```bash
# The proxy serves the tag, at the commit the CLI repository's tag points at.
curl -fsS https://proxy.golang.org/github.com/wnsdy95/cxthub-cli/@v/vX.Y.Z.info
curl -fsS https://proxy.golang.org/github.com/wnsdy95/cxthub-cli/@v/list
# What pkg.go.dev shows: "version" is the newest version, "isLatest" is true.
curl -fsS https://pkg.go.dev/v1/module/github.com/wnsdy95/cxthub-cli
```

If the proxy answers, open
<https://pkg.go.dev/github.com/wnsdy95/cxthub-cli/cmd/cxt@vX.Y.Z> in a
browser; when that page says it does not have the version, its Request button
asks pkg.go.dev to fetch it. If the proxy does not answer, the tag is not on
the CLI repository yet: read the "Mirror release tag" run
([When the workflow fails](REPOSITORY_DISTRIBUTION.md#when-the-workflow-fails)).
The proxy remembers a version it did not find for up to 30 minutes, so ask
again only after that. A release candidate is listed by pkg.go.dev but never
becomes its default version.

## Signing and publishing

`scripts/sign-release.sh vX.Y.Z` runs on the owner's own computer, macOS or
Linux, in a terminal, from an up-to-date clone of this repository. It needs
bash, Git, Go (it fetches the toolchain the tag's `cli/go.mod` pins), `gh`
logged in as the owner (a version with `gh release list --json`), `ssh-keygen`
(OpenSSH 8.2 or later; for a FIDO key, one built with FIDO support, see
[Release keys](#release-keys)), tar, Info-ZIP's `unzip` (macOS and most Linux
systems have it), and `sha256sum` or `shasum`. It reads the
tags of the releases it checks the keys of (below), so fetch them first:
`git fetch origin --tags`. Git must be able to verify your tag: for an
SSH-signed tag, set `gpg.ssh.allowedSignersFile` to a file that lists your
tag-signing key (`git config --global gpg.ssh.allowedSignersFile
~/.ssh/allowed_signers`, with a line `<your tagger email> namespaces="git"
<the key's .pub line>`).

It refuses, and changes nothing, unless every step holds:

1. `refs/tags/vX.Y.Z` is an annotated tag object made for vX.Y.Z (its `tag`
   header names it), `git verify-tag` succeeds, and the tag on GitHub is the
   same tag object as yours. Git checks the signature of a tag object, not
   the name of the ref it is under, so a ref someone moved to the signed tag
   object of an older release would otherwise pass as this one. The script
   prints the tagged commit's date and subject.
2. The release is above the latest published release, its commit contains
   the commit of the latest release (a newer version is never older code),
   it is still a draft, and has no release statement yet (no asset whose
   name starts with `cxt-release`).
3. The tag's `.goreleaser.yaml` has exactly a build section the script
   repeats: the macOS and Linux build alone, as before Windows, or followed by
   the Windows build. That decides which archives the draft must have:
   `checksums.txt`, the four `.tar.gz` and, with the Windows build, the two
   `.zip`, and nothing else; an asset the Release workflow does not upload is
   refused. With the Windows build, the CI run of the tagged commit
   (`gh api repos/wnsdy95/cxthub/commits/<commit>/check-runs`) passed
   `cli-windows` and `release-windows-snapshot` for each Windows platform:
   `cli-windows (windows-latest)` and `release-windows-snapshot (amd64)` for
   `windows_amd64`, `cli-windows (windows-11-arm)` and
   `release-windows-snapshot (arm64)` for `windows_arm64`. When one did not,
   re-run it on `main`, or take the platform out of the build (below) and tag
   again; there is no option to sign without them. The tag's
   `distrib/allowed_signers` lists your release key.
   For the latest release and for every stable release published in the last
   12 months (`gh release list`) that lists release keys, one of the
   signatures must be by one of its keys, so computers that run any of them
   accept the new release, also one that was offline for a while. Each of
   those keys lists is read from that release's own tag object, which must
   verify with `git verify-tag`: keep earlier tag-signing keys in
   `gpg.ssh.allowedSignersFile` when you change yours.
4. `checksums.txt` matches the downloaded archives, each `.tar.gz` holds
   exactly `cxt`, `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES.md`, and each
   `.zip` exactly `cxt.exe` and the same three files, at its top, each a
   regular file, unencrypted, stored or deflated, and passing `unzip -t`. A
   zip's bytes must be its entries one after another from the first byte,
   then its central directory and an end record without a comment that ends
   the file, so that no other `cxt.exe` hides before, between or after them.
   They are extracted into an empty directory and **never run**.
5. Its own rebuild, in a clean git worktree of the tag, with the pinned
   toolchain, `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false` and the release
   ldflags, gives programs byte-identical to the draft's, Windows' included,
   and the other archive files equal the tag's. On a mismatch it prints
   `go version -m` of both programs.
6. Only then does it run its own rebuild's `cxt version`, which must print
   `cxt X.Y.Z`.

It then writes the two release statements, `cxt-release.txt` and
`cxt-release-2.txt` ([below](#cxt-release-2txt-every-platform)), checks that
they give the same version, tag, auto-after and sha256s, shows both and asks
`y/N` once. On `y` it signs each with `ssh-keygen -Y sign -n cxt-release` (a
FIDO key asks for a touch per statement, so two, or four with
`--bridge-key`; a key file asks for its passphrase), verifies each signature
with `ssh-keygen -Y verify`, uploads both statements and their signatures to
the draft, and reads them back. Right before it publishes, it lists the
draft's assets once more: they must be exactly the archives,
`checksums.txt` and the uploaded files, each with the size and the sha256
(the `digest` GitHub gives) of the file it checked or signed, so that an
asset added or replaced meanwhile by anyone who can write releases is
refused. With a `gh` too old to give the sha256, it compares the sizes and
says so. Then it publishes: `--latest` for vX.Y.Z, `--prerelease` (never
latest) for an rc.

After publishing a release with Windows programs, it prints one PowerShell
install line per Windows platform, pinned to the tag and to the sha256
`cxt-release-2.txt` gives for that program, once the tag has
`distrib/install.ps1`: cxt does not install releases by itself on Windows
yet.

| Option | Use |
|---|---|
| `--key PATH` | The release key; default `~/.ssh/cxt_release_1`. `PATH.pub` must exist. A `.pub` path signs with the key in your ssh-agent. |
| `--bridge-key PATH` | Adds `cxt-release.txt.bridge.sig` and `cxt-release-2.txt.bridge.sig`, second signatures by another trusted key, such as the offline backup key ([Changing a key](#changing-a-key)). |
| `--urgent` | Sets auto-after to the publish time, so computers install at their next daily check. Only for a fix the server needs now. |
| `--dry-run` | Everything except the upload and the publish, and it signs with a throwaway key, never yours: a statement your release key signed is a release statement for good, which anyone who can publish a release could publish. The statements and the throwaway signatures are kept in a directory it prints. |

To try your release key itself, sign anything in another namespace, which no
cxt accepts: `echo test | ssh-keygen -Y sign -f ~/.ssh/cxt_release_1 -n cxt-release-test`.

### Staging: auto-after

The statement's `auto-after` is the publish time plus 24 hours. Computers with
automatic updates on check about once a day and install a newer signed release
only after that time, so a bad release has a day in which only the canary
runs it. `cxt update` ignores auto-after. `--urgent` sets auto-after to the
publish time, for a release the server cannot wait for.

### When the rebuild does not match

Do not sign, and do not publish the draft by hand. A draft reaches no
computer, so nothing is lost by waiting.

1. Compare the two `go version -m` outputs the script printed, the Go version
   first: a different Go version explains every mismatch. Then `-trimpath`,
   `-ldflags` and the `GOAMD64` or `GOARM64` line. Read the Release run's log
   for the GoReleaser version and its build lines.
2. Run the same comparison on a snapshot of the tagged commit, as in
   [Before tagging](#before-tagging), with `GOTOOLCHAIN` pinned as shown
   there; without it, a newer local Go differs on every platform. If that
   also differs, the build itself stopped being reproducible, which
   `release-reproducibility` and `release-reproducibility-macos` should have
   caught; fix it on `main`.
3. Delete the draft (`gh release delete vX.Y.Z --repo wnsdy95/cxthub`; a draft
   was never published), keep the tag, and release the next patch version.
4. If no innocent cause shows, treat it as a possible compromise of the build
   and follow [SECURITY.md](../SECURITY.md) privately before anything else.

If an earlier run uploaded the statements but stopped before publishing,
delete the draft's `cxt-release.txt*` and `cxt-release-2.txt*` assets with
`gh release delete-asset` and run the script again.

## Automatic updates and the release statement

From v0.3.2, cxt installs updates by itself once a person agreed to it. It
installs only the latest published stable release, and only when all of these
hold: `cxt-release.txt.sig` or `cxt-release.txt.bridge.sig` verifies with a
key in `cli/internal/adapters/selfupdate/release_signers.pub` of the running
cxt, the statement names that version and tag, its auto-after has passed, and
the archive's and the program's sha256 match the statement. docs/CLI.md
describes what users see.

`cxt-release.txt` is ASCII with LF line endings, exactly in this order:

```text
cxt-release 1
version 0.3.3
tag v0.3.3
auto-after 2026-12-03T09:00:00Z
archive <sha256>  cxt_darwin_amd64.tar.gz
archive <sha256>  cxt_darwin_arm64.tar.gz
archive <sha256>  cxt_linux_amd64.tar.gz
archive <sha256>  cxt_linux_arm64.tar.gz
binary <sha256>  cxt_darwin_amd64
binary <sha256>  cxt_darwin_arm64
binary <sha256>  cxt_linux_amd64
binary <sha256>  cxt_linux_arm64
```

`binary` is the sha256 of the `cxt` program inside the archive, which is the
owner's own rebuild. The signatures are OpenSSH signatures (`ssh-keygen -Y
sign`) in the namespace `cxt-release`. Releases before v0.3.2 carry no
statement.

### `cxt-release-2.txt`: every platform

Every release signed with this script carries a second statement,
`cxt-release-2.txt`, with `cxt-release-2.txt.sig` (and
`cxt-release-2.txt.bridge.sig` with `--bridge-key`), signed by the same keys
in the same namespace. It lists every platform the release builds, Windows
included from v0.3.5 on (a tag without the Windows build lists the four
macOS and Linux platforms); `cxt-release.txt` keeps exactly the four macOS and Linux platforms,
because v0.3.2 refuses any other line ([below](#compatibility-with-v032)).
Fields are separated by one space:

```text
cxt-release 2
version 0.4.0
tag v0.4.0
auto-after 2026-12-10T09:00:00Z
platform darwin_amd64 cxt_darwin_amd64.tar.gz <sha256> cxt <sha256>
platform darwin_arm64 cxt_darwin_arm64.tar.gz <sha256> cxt <sha256>
platform linux_amd64 cxt_linux_amd64.tar.gz <sha256> cxt <sha256>
platform linux_arm64 cxt_linux_arm64.tar.gz <sha256> cxt <sha256>
platform windows_amd64 cxt_windows_amd64.zip <sha256> cxt.exe <sha256>
platform windows_arm64 cxt_windows_arm64.zip <sha256> cxt.exe <sha256>
```

The first sha256 of a line is the archive's, the second the program's inside
it. A cxt for Windows reads this statement when it checks for an update
(`cli/internal/domain/release_statement_v2.go`); macOS and Linux cxt keep
reading `cxt-release.txt`, and neither falls back to the other. It is also
what a person checks a Windows program against
([SECURITY.md](../SECURITY.md#release-keys)).

Its rules are frozen. A reader checks only its own platform's line, strictly
(six fields, the archive and program names of its platform, lower-case
sha256s, at most once), skips other platforms' lines and keywords it does not
know, and refuses a `require <feature>` line it does not know (none is known
yet). So a new platform is a new `platform` line, a new archive format for a
platform is a new keyword next to the old line, and a platform line never
gains a field. A release that needs a `require` line strands every reader
that does not know it, and falls under the bridge rule like a change of key.
`cli/internal/domain/testdata/frozen/release_statement_v2_r1.go.txt` is the
first reader, never edited; a test builds it and checks that every statement
this script writes parses with it (`release_statement_v2_shell_test.go`).
Until the first release with a format 2 reader is tagged, the same test
requires the tree's reader to be that copy byte for byte, and
`scripts/sign-release.sh` refuses to sign the first such tag unless its
reader is the frozen copy. After tagging it, set `firstFormat2ReaderTag` in
`release_statement_v2_shell_test.go` to that tag: the frozen copy is then
compared with the tag's file, and the tree's reader may change.

A signed statement that requires a feature the reader does not know is no
alarm: `cxt update` says the release cannot be installed by that cxt and is
installed by hand with the install script.
Every release carries both statements. There is never a Windows-only
release: every release has the four `.tar.gz` and `cxt-release.txt`.

The bridge rule applies to `cxt-release-2.txt` for the releases computers
run whose cxt reads it (`scripts/sign-release.sh` looks for
`cli/internal/domain/release_statement_v2.go` in their tag); until one is
published there is none, and the script says so.

A release has a `windows_arm64` program only while the `cli-windows` and
`release-windows-snapshot` CI jobs pass on Windows on Arm (`windows-11-arm`);
`scripts/sign-release.sh` refuses a tag whose CI run did not pass them. To
stop building it, take
`arm64` out of the `cxt-windows` build of `.goreleaser.yaml`, of
`EXPECTED_WINDOWS_BUILD_ENTRY` and `WINDOWS_PLATFORMS` of
`scripts/sign-release.sh`, and of the Windows archive section of
`scripts/compat-v032.sh`, together.

## Compatibility with v0.3.2

Every computer that installed v0.3.2 updates itself with v0.3.2's own code,
not with the code of the release it installs. That code reads only
`releases/latest`, `cxt-release.txt` with its two signatures, and
`cxt_<os>_<arch>.tar.gz` for its own platform. It parses the statement
strictly: exactly the twelve lines above, for exactly the four darwin and
linux platforms. And each release it installs updates the computer from then
on, so it too must install the release after it. A release that v0.3.2
refuses never reaches those computers, and a statement format it refuses
would keep every later release from them. A release whose own updater is
broken is worse: v0.3.2 installs it, and from then on those computers never
install anything again; each needs a manual install with the install script.

So `cxt-release.txt` stays in this format and the four archives keep their
names and contents, in every release: v0.3.2 installs the one regular file
named exactly `cxt` at the top of `cxt_<os>_<arch>.tar.gz`. Anything new a
release needs to say goes into another file, which v0.3.2 never reads.
These checks hold this:

- `cli/internal/domain/release_contract_test.go` pins the format: the asset
  names, the namespace, the size limits, the four platforms in their order,
  the exact bytes `FormatReleaseStatement` writes
  (`testdata/release-statement-v1.golden`), the published statement of
  v0.3.2, and a table of texts that v0.3.2 accepts and refuses. A change to
  the statement's writer or parser that v0.3.2 would refuse fails it. Never
  change its expectations to make it pass.
- `cli/internal/domain/release_statement_shell_test.go` (build tag
  `monorepo`) builds v0.3.2's own parser from a frozen copy,
  `testdata/v0.3.2/*.go.txt`, which it compares with the tag's code. It
  checks that this parser gives the table's verdicts, and that it accepts
  what `write_statement` of `scripts/sign-release.sh` writes.
- The `v032-accepts-snapshot` CI job runs `scripts/compat-v032.sh`, and
  `v032-check-controls` its own test, `scripts/test-compat-v032.sh`. They run
  on `main` and on every pull request that changes what a release is made of
  or checked with: `cli/`, `distrib/`, `.goreleaser.yaml`, `NOTICE`,
  `THIRD_PARTY_NOTICES.md`, `scripts/sign-release.sh`, the release and CI
  workflows, or the checks themselves. The check does not run goreleaser:
  it packs archives of its own, and refuses unless the `builds` and
  `archives` sections of `.goreleaser.yaml` are the ones it repeats, so that
  its archives have the names and files a release's have. It serves every
  asset a release has, the Windows zips and `cxt-release-2.txt` included,
  and fails if a cxt asks for one besides `releases/latest`,
  `cxt-release.txt`, its signatures and its own platform's `.tar.gz`.
- `release-reproducibility` in CI and `release-reproducibility-macos` in
  **Release checks on macOS** (`release-macos.yml`, daily on `main` and on
  pull requests that change how a release is built) check
  goreleaser's own archives: that
  each of the four `cxt_<os>_<arch>.tar.gz` is there and holds exactly
  `cxt`, `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES.md`, and each
  `cxt_windows_<arch>.zip` exactly `cxt.exe` and the same three files
  (`check_reproducible` and `extract_archive` of `scripts/sign-release.sh`),
  and that each program is the rebuild byte for byte, on Linux and macOS.
  The `release-windows-snapshot` jobs unpack the Windows zips on Windows
  (amd64, and arm64 on Windows on Arm) and run v0.3.2's smoke test of a new
  program against `cxt.exe` (`scripts/windows-smoke.ps1`).

`scripts/compat-v032.sh` runs the real programs, release builds, in scratch
home folders, against a local fake GitHub (`scripts/compat/fakegh.go`, an
HTTPS proxy for `github.com` that redirects downloads as GitHub does):

1. It builds v0.3.2 from its tag, whose commit it checks (b0f41df), and
   refuses unless the build is byte-identical to the linux program the
   signed v0.3.2 statement lists. It then builds v0.3.2 again with only
   `release_signers.pub` changed, to trust a throwaway key.
2. It builds releases N and N+1 of the commit (by default, the next two
   patch versions), with the same throwaway key, as `scripts/sign-release.sh`
   rebuilds a release: the build the `release-reproducibility` jobs show is
   byte-identical to the Release workflow's. It packs the four `.tar.gz` and
   the Windows `.zip` archives with the names and files of the `archives`
   section of `.goreleaser.yaml`, checks them with the script's own check of
   a draft, writes `checksums.txt`, writes `cxt-release.txt` with
   `write_statement` and `cxt-release-2.txt` with `write_statement_v2`, and
   signs both with the throwaway key, auto-after two days ago.
3. It runs two computers, each with a home folder of its own. No update
   check is typed by hand: each is started by what starts it on such a
   computer, and each step waits until what it started in the background
   has ended and requires that an update check ran.
   - Computer A, where nobody runs a cxt command, so that the collector the
     hooks wake (`cxt git-hook segment-collect`, in a scratch repository
     that v0.3.2's `cxt init` set up) checks once a day. Hop 1: v0.3.2 runs
     `cxt update auto on`, and v0.3.2's collector installs N. Hop 2: a day
     passes, and N's collector finds N up to date; this runs on the state
     v0.3.2's automatic install left, its notice not yet shown, as on a
     computer where nobody saw it. N+1 is published, a day passes, and N's
     collector installs N+1.
   - Computer B, where no collector runs, so that a command a person runs
     (`cxt remote`) starts the check in the background once it is due.
     Hop 1: v0.3.2 runs `cxt update auto on`; the check its next command
     starts installs N; N's `cxt update --undo` puts v0.3.2 back; v0.3.2's
     `cxt update` installs N again. Hop 2: N+1 is published and two days
     pass; the check N's next command starts installs N+1; N+1's
     `cxt update --undo` puts N back; N's `cxt update` installs N+1.

   Each install is the installing program's own: the signature, both
   sha256s, the smoke test of the new program, and the replacement. After
   each step the installed file must be exactly the program expected.

`scripts/test-compat-v032.sh` shows that the check fails when it must, at
the step expected, each time for a copy of the tree with one change:

- a release whose `cxt version` prints another version: v0.3.2's smoke test
  refuses it in hop 1;
- a release whose parser refuses every statement, and one that reads its own
  file's identity through a link it does not follow, whose selfupdate tests
  pass: v0.3.2 installs them, and in hop 2 they install nothing;
- a release whose collector no longer runs its update step, and one that
  installs nothing while the notice of the last automatic install is
  unshown: on computer A they never check again, and all Go tests pass;
- a release whose commands start `cxt update-check` instead of
  `cxt git-hook update-check`: on computer B it never checks again, and all
  Go tests pass;
- a `.goreleaser.yaml` that names the archives with the version: v0.3.2
  would find no archive for its platform, and the check refuses to pack
  other archives than a release would publish.

What it does not prove: that the real release keys sign (the bridge check of
`scripts/sign-release.sh` and `TestReleaseSignersMatchAllowedSigners` cover
that), that GitHub itself serves the assets as the fake does, that the Git
and agent hooks wake the collector (the scratch repositories have no hooks;
a step starts the collector as a hook does), that the collector's uploads
work (its server answers nothing), and anything on macOS or linux_arm64: it
runs on the CI runner's linux_amd64 only. It starts from v0.3.2 only; a
later release is checked as hop 2 while it is the commit under test.

When `v032-accepts-snapshot` fails, the commit would strand computers. Do
not tag it, and do not tag any later commit until the job passes on `main`
again. Its log names the hop, the step and the reason, with what cxt printed,
`~/.cxt/update/update.json`, and what the fake GitHub was asked. Reproduce
it on Linux with `bash scripts/compat-v032.sh --keep`, which keeps the scratch
folder.

## Release keys

The release keys are SSH keys that only the owner holds: a FIDO security key
(`sk-ssh-ed25519`, a touch for each signature) if you have one, otherwise an
`ssh-ed25519` key file protected by a passphrase. cxt accepts both types; a
FIDO key needs a touch but no PIN. Keep two: key 1 for releases, and key 2 as
an offline backup that bridges a change of key.

Make them on your own computer; an agent cannot. On macOS, a FIDO key needs
an `ssh-keygen` with FIDO support, which the one macOS ships lacks: install
Homebrew's OpenSSH (`brew install openssh`) and put it first on `PATH`
(`export PATH="$(brew --prefix openssh)/bin:$PATH"`) for making the key,
signing tags with it and running `scripts/sign-release.sh`; the script warns
when it would use macOS's own. With a FIDO security key:

```bash
ssh-keygen -t ed25519-sk -O resident -O application=ssh:cxt-release -C "cxt release key 1" -f ~/.ssh/cxt_release_1
```

`-O resident` keeps the key on the device, so `ssh-keygen -K` recovers it on
another computer; check that it does. `ssh-keygen -K` writes the key files
into the folder it runs in, named `id_ed25519_sk_rk_cxt-release` and
`id_ed25519_sk_rk_cxt-release.pub` for both keys, so run it with one device
plugged in, in an empty folder, and then either pass
`--key <folder>/id_ed25519_sk_rk_cxt-release` to the script or rename the two
files to `~/.ssh/cxt_release_1` and `~/.ssh/cxt_release_1.pub`. Some devices
store a resident key only with a PIN; without one, leave out `-O resident` and
keep a copy of `~/.ssh/cxt_release_1`, which is useless without the device.
Without a FIDO key:

```bash
ssh-keygen -t ed25519 -C "cxt release key 1" -f ~/.ssh/cxt_release_1
```

and give it a strong passphrase when asked. Make key 2 the same way, on a
second device or onto offline storage, with its own comment and file, and keep
it offline:

```bash
ssh-keygen -t ed25519-sk -O resident -O application=ssh:cxt-release -C "cxt release key 2" -f ~/.ssh/cxt_release_2
```

(or `ssh-keygen -t ed25519 -C "cxt release key 2" -f ~/.ssh/cxt_release_2`).
Keep these exact comments: the default `user@host` comment would put your
account and computer names into the public tree.

Then, in one reviewed change:

1. Add each `.pub` line as it is to
   `cli/internal/adapters/selfupdate/release_signers.pub`.
2. Add the same lines to `distrib/allowed_signers` with
   `cxt-release namespaces="cxt-release" ` in front.
3. Copy the key lines of `distrib/allowed_signers` into
   `Get-CxtReleaseSigners` of `distrib/install.ps1`, which verifies Windows
   installs against them.
4. Add the fingerprints, `ssh-keygen -lf ~/.ssh/cxt_release_1.pub`, to the
   table in [SECURITY.md](../SECURITY.md#release-keys).

The monorepo test `TestReleaseSignersMatchAllowedSigners` keeps the two lists
equal, `scripts/test-install.sh` keeps `distrib/install.ps1`'s equal to
`distrib/allowed_signers`, and `scripts/test-sign-release.sh` checks the form of
`distrib/allowed_signers` and works the same with or without keys in it. The lists are public keys, never secret. Tag the
release only after this change is on `main`.

### Changing a key

A cxt trusts only the keys it was built with, and it looks only at the latest
release. Every release must therefore carry a signature by a key that every
release of the last 12 months trusts, and `scripts/sign-release.sh` refuses a
release that computers on the latest release, or on any stable release
published in the last 12 months, would not accept.

- To replace key 1 with key 3: release a version that adds key 3 to both
  lists and is still signed by key 1. Keep key 1 in the lists for 12 months;
  while a release of the last 12 months does not list key 3, sign with
  `--key` key 3 and `--bridge-key` key 2 (the offline backup). The script
  names the release whose computers would not accept a signature.
- If a key is lost: sign with key 2, add a new key the same way, and remove
  the lost key from both lists.
- If a key is compromised: publish a release signed by the other key that
  removes it, and publish a security advisory.
- If every trusted key is lost, no computer can verify a new release: each
  needs one manual install with the install script.

## Server changes and collector state

- Before deploying a server change that refuses something a released cxt
  sends, publish and sign the cxt release that stops sending it, with
  `--urgent` when needed, and deploy only when `reported_collectors` (heard
  in the last 30 days) shows every recently heard computer on it.
- Never bump `domain.CollectorStateVersion` without migrating the old state:
  a rolled-back or older cxt must still read it.

## Immutability and rollback

Published tags and release assets are immutable. Do not force-update a tag,
delete it to hide a defect, or replace an asset under the same version. A
draft is editable until it is published, which is when the statement is
uploaded. Re-running the Release workflow of a draft replaces the draft, and
any statement uploaded to it, with a new draft; never re-run it for a
published release. The Go module proxy and the checksum database keep every version of
the CLI module forever, so a mirror tag cannot be taken back either.

A signed release cannot be withdrawn. Its statement has no expiry, and cxt
reads no list of withdrawn releases: deleting a published release, or turning
it back into a draft before its auto-after, does not stop it, because anyone
who can publish releases of this repository (a stolen `GITHUB_TOKEN` is
enough) can publish it again from its public assets, or keep `latest` on it,
and computers then install it once its auto-after has passed. The only answer
is a higher release. This is also why `--dry-run` never signs with a release
key.

If a release is defective:

1. Document the impact.
2. Fix the issue on a short-lived branch.
3. Merge the fix into `main`.
4. Publish the next patch version. Computers that have not installed the
   defective one go straight to the newest, because only the latest release
   is ever considered; computers that did install it move forward at their
   next daily check after its auto-after. Within the first 24 hours, use
   `--urgent` only when the fix cannot wait. Do not delete the defective
   release to stop it; that stops nothing (above).
5. Mark the affected GitHub Release as deprecated when appropriate.
6. If Go users must not install the defective version, add
   `retract vX.Y.Z // reason` to `cli/go.mod` in that next version. A
   retraction takes effect only through a version higher than the one it
   retracts; a commit on `main` without a new tag does not retract anything.

For a compromised release, follow the private vulnerability process in
[SECURITY.md](../SECURITY.md) before public disclosure.
