#!/usr/bin/env bash
# Tests scripts/sign-release.sh without the network, GitHub, a Go toolchain or
# the owner's key. gh and go are stubs; Git, tar, ssh-keygen and the hashing
# are real. Every key is a throwaway key made in a temporary directory, and
# the release tags of a scratch repository are signed with another one, so
# that `git verify-tag` really runs.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
T="$(mktemp -d "${TMPDIR:-/tmp}/cxt-test-sign-release.XXXXXX")"
T="$(cd "$T" && pwd -P)"
trap 'rm -rf "$T"' EXIT

failures=0
pass() { printf 'ok   %s\n' "$1"; }
fail() {
  printf 'FAIL %s\n' "$1" >&2
  if [ -n "${2:-}" ] && [ -f "$2" ]; then sed 's/^/     | /' "$2" >&2; fi
  failures=$((failures + 1))
}
check() { # check NAME LOG COMMAND...: COMMAND must succeed
  local name="$1" log="$2"
  shift 2
  if "$@"; then pass "$name"; else fail "$name" "$log"; fi
}

for tool in git ssh-keygen tar zip unzip cmp; do
  command -v "$tool" >/dev/null 2>&1 || { echo "test-sign-release: $tool is required" >&2; exit 1; }
done
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum <"$1" | cut -d' ' -f1; else shasum -a 256 <"$1" | cut -d' ' -f1; fi
}

# --- isolation -------------------------------------------------------------
export HOME="$T/home"
mkdir -p "$HOME" "$T/bin" "$T/keys"
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL="$T/gitconfig"
unset GIT_DIR GIT_WORK_TREE SSH_AUTH_SOCK
export LC_ALL=C TZ=UTC
# macOS tar would add ._ files for extended attributes to the test archives.
export COPYFILE_DISABLE=1

# --- throwaway keys --------------------------------------------------------
for name in release1 release2 release3 tagger; do
  ssh-keygen -q -t ed25519 -N '' -C "cxt release test key $name" -f "$T/keys/$name"
done
printf 'tagger@example.invalid namespaces="git" %s\n' "$(cat "$T/keys/tagger.pub")" >"$T/keys/git_allowed_signers"
cat >"$GIT_CONFIG_GLOBAL" <<EOF
[user]
	name = Release Test
	email = tagger@example.invalid
	signingkey = $T/keys/tagger
[gpg]
	format = ssh
[gpg "ssh"]
	allowedSignersFile = $T/keys/git_allowed_signers
[init]
	defaultBranch = main
[advice]
	detachedHead = false
EOF
signer_line() { printf 'cxt-release namespaces="cxt-release" %s\n' "$(cat "$T/keys/$1.pub")"; }

# --- stubs -----------------------------------------------------------------
# go: logs each call; `build` writes a small shell program whose bytes depend
# only on GOOS, GOARCH and the version, and that logs the path it runs from.
cat >"$T/bin/go" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "go $* | cwd=${PWD##*/} GOENV=${GOENV-unset} GOWORK=${GOWORK-unset} GOFLAGS=[${GOFLAGS-unset}] GOTOOLCHAIN=${GOTOOLCHAIN-unset} CGO_ENABLED=${CGO_ENABLED-unset} GOOS=${GOOS-unset} GOARCH=${GOARCH-unset} GOAMD64=${GOAMD64-unset} GOARM64=${GOARM64-unset} GOEXPERIMENT=${GOEXPERIMENT-unset}" >>"$GO_LOG"
case "$1" in
  env) [ "$2" = GOVERSION ] && printf '%s\n' "$GOTOOLCHAIN" ;;
  version) [ "${2:-}" = -m ] && { printf '%s: go1.26.12 (stub)\n' "$3"; sed -n 2p "$3"; } ;;
  build)
    out="" version=""
    while [ $# -gt 0 ]; do
      case "$1" in
        -o) out="$2"; shift ;;
        -ldflags=*) version="${1##*main.version=}" ;;
      esac
      shift
    done
    printf '#!/bin/sh\n# cxt %s %s %s\nprintf "%%s\\n" "$0" >>"${CXT_TEST_RUN_LOG:-/dev/null}"\n[ "$1" = version ] && echo "cxt %s"\nexit 0\n' \
      "$GOOS" "$GOARCH" "$version" "$version" >"$out"
    chmod 0755 "$out"
    ;;
  *) exit 2 ;;
esac
EOF
# gh: serves releases from $GH_STATE/releases/<tag>/{draft,assets/}, the
# latest release from $GH_STATE/latest, the published stable releases from
# $GH_STATE/published ("<tag> <published at>" lines, as the script's --jq
# prints them), tag objects from $GH_STATE/tags/<tag> and the CI check runs
# of every commit from $GH_STATE/checks ("<name><TAB><conclusion>" lines);
# logs each call to $GH_STATE/calls. After an upload it runs
# $GH_STATE/after-upload when there is one: what someone with write access
# could do to the draft while the script runs. Asset listings give each
# asset's size and sha256 digest, or none with $GH_STATE/no-digest, as an
# older gh does.
cat >"$T/bin/gh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "gh $*" >>"$GH_STATE/calls"
fail() { printf '%s\n' "$1" >&2; exit 1; }
if [ "$1" = release ]; then
  case "$*" in *" --repo wnsdy95/cxthub"*) ;; *) fail "stub: no --repo wnsdy95/cxthub" ;; esac
fi
case "$1 $2" in
  "api repos/wnsdy95/cxthub/git/ref/tags/"*)
    tag="${2##*/}"
    [ -f "$GH_STATE/tags/$tag" ] || fail "gh: Not Found (HTTP 404)"
    cat "$GH_STATE/tags/$tag" ;;
  "api repos/wnsdy95/cxthub/commits/"*"/check-runs"*)
    if [ -f "$GH_STATE/checks" ]; then cat "$GH_STATE/checks"; fi ;;
  "release list")
    case "$*" in *"--exclude-drafts --exclude-pre-releases"*) ;; *) fail "stub: release list without --exclude-drafts --exclude-pre-releases" ;; esac
    if [ -f "$GH_STATE/published" ]; then cat "$GH_STATE/published"; fi
    ;;
  "release view")
    if [ "${3#--}" != "$3" ]; then
      [ -f "$GH_STATE/latest" ] || fail "release not found"
      cat "$GH_STATE/latest"
      exit 0
    fi
    dir="$GH_STATE/releases/$3"
    [ -d "$dir" ] || fail "release not found"
    case "$*" in
      *"--json assets "*)
        for asset in "$dir/assets"/*; do
          [ -e "$asset" ] || continue
          digest=-
          if [ ! -f "$GH_STATE/no-digest" ]; then
            if command -v sha256sum >/dev/null 2>&1; then digest="$(sha256sum <"$asset")"; else digest="$(shasum -a 256 <"$asset")"; fi
            digest="sha256:${digest%% *}"
          fi
          printf '%s %s %s\n' "${asset##*/}" "$(wc -c <"$asset" | tr -d ' ')" "$digest"
        done
        ;;
      *)
        printf 'draft %s\n' "$(cat "$dir/draft")"
        for asset in "$dir/assets"/*; do [ -e "$asset" ] && printf 'asset %s\n' "${asset##*/}"; done
        ;;
    esac
    ;;
  "release download")
    dir="$GH_STATE/releases/$3"
    [ -d "$dir" ] || fail "release not found"
    shift 3
    dest=""
    patterns=()
    while [ $# -gt 0 ]; do
      case "$1" in
        --dir) dest="$2"; shift ;;
        --pattern) patterns+=("$2"); shift ;;
      esac
      shift
    done
    found=0
    for asset in "$dir/assets"/*; do
      name="${asset##*/}"
      for pattern in "${patterns[@]}"; do
        # shellcheck disable=SC2254
        case "$name" in $pattern)
          [ -e "$dest/$name" ] && fail "stub: $dest/$name exists"
          cp "$asset" "$dest/$name"; found=1; break ;;
        esac
      done
    done
    [ "$found" = 1 ] || fail "no assets match the file pattern"
    ;;
  "release upload")
    dir="$GH_STATE/releases/$3"
    shift 3
    for file in "$@"; do
      case "$file" in --repo | wnsdy95/cxthub) continue ;; esac
      [ -e "$dir/assets/${file##*/}" ] && fail "stub: asset ${file##*/} exists"
      cp "$file" "$dir/assets/"
    done
    if [ -x "$GH_STATE/after-upload" ]; then "$GH_STATE/after-upload" "$dir/assets"; fi
    ;;
  "release edit")
    case "$*" in *--draft=false*) printf 'false\n' >"$GH_STATE/releases/$3/draft" ;; esac
    ;;
  *) fail "stub: unexpected gh $*" ;;
esac
EOF
chmod 0755 "$T/bin/go" "$T/bin/gh"
export PATH="$T/bin:$PATH"

# --- a scratch release repository -----------------------------------------
# main: A (v0.3.1, before signed releases: no allowed_signers)
#       B (keys 1 and 2: v0.3.2, v0.3.3-rc.1, v0.3.3, and v0.3.8, a signed
#          tag of older code than v0.3.4; unsigned tag v0.4.0)
#       C (keys 3 and 2, key 1 retired: v0.3.4)
#       D (an empty key list, as the production list starts: v0.3.5)
#       E (a changed build section: v0.3.6)
#       F (keys 3 and 2 again: v0.3.7)
#       G (a cxt that reads cxt-release-2.txt, the frozen first reader:
#          v0.3.10)
#       H (the build section from before Windows: v0.3.11)
#       I (a format 2 reader that is not the frozen copy: v0.3.12)
# From B on, the tree has distrib/install.ps1, which the Windows install
# lines run.
REPO_DIR="$T/repo"
git init -q "$REPO_DIR"
(
  cd "$REPO_DIR"
  mkdir -p cli/cmd/cxt scripts distrib
  printf 'module github.com/wnsdy95/cxthub-cli\n\ngo 1.26.12\n' >cli/go.mod
  printf 'package main\n\nfunc main() {}\n' >cli/cmd/cxt/main.go
  cp "$ROOT/.goreleaser.yaml" .goreleaser.yaml
  cp "$ROOT/LICENSE" "$ROOT/NOTICE" "$ROOT/THIRD_PARTY_NOTICES.md" .
  cp "$ROOT/cli/LICENSE" cli/LICENSE
  cp "$ROOT/scripts/sign-release.sh" scripts/sign-release.sh
  git add -A && git commit -qm A && git tag -s -m "CXTHub v0.3.1" v0.3.1
  { echo "# test keys"; signer_line release1; signer_line release2; } >distrib/allowed_signers
  printf '# the Windows install script\n' >distrib/install.ps1
  git add -A && git commit -qm B
  for tag in v0.3.2 v0.3.3-rc.1 v0.3.3 v0.3.8; do git tag -s -m "CXTHub $tag" "$tag"; done
  git -c tag.gpgSign=false tag -a -m "CXTHub v0.4.0" v0.4.0
  { echo "# test keys"; signer_line release3; signer_line release2; } >distrib/allowed_signers
  git add -A && git commit -qm C && git tag -s -m "CXTHub v0.3.4" v0.3.4
  # Comments only, never a copy of the real list: the real one gets the
  # owner's keys before v0.3.2.
  printf '# no release keys yet\n' >distrib/allowed_signers
  git add -A && git commit -qm D && git tag -s -m "CXTHub v0.3.5" v0.3.5
  sed 's/^    flags: \[-trimpath, -buildvcs=false\]$/    flags: [-trimpath]/' "$ROOT/.goreleaser.yaml" >.goreleaser.yaml
  git add -A && git commit -qm E && git tag -s -m "CXTHub v0.3.6" v0.3.6
  cp "$ROOT/.goreleaser.yaml" .goreleaser.yaml
  { echo "# test keys"; signer_line release3; signer_line release2; } >distrib/allowed_signers
  git add -A && git commit -qm F && git tag -s -m "CXTHub v0.3.7" v0.3.7
  mkdir -p cli/internal/domain/testdata/frozen
  printf 'package domain\n' >cli/internal/domain/release_statement_v2.go
  cp cli/internal/domain/release_statement_v2.go cli/internal/domain/testdata/frozen/release_statement_v2_r1.go.txt
  git add -A && git commit -qm G && git tag -s -m "CXTHub v0.3.10" v0.3.10
  # The build entry and archive entry of Windows taken out again.
  awk '/^  - id: cxt-windows$/ { skip = 1; next } skip && /^    / { next } { skip = 0; print }' "$ROOT/.goreleaser.yaml" >.goreleaser.yaml
  git add -A && git commit -qm H && git tag -s -m "CXTHub v0.3.11" v0.3.11
  printf 'package domain\n\n// changed after it was frozen\n' >cli/internal/domain/release_statement_v2.go
  git add -A && git commit -qm I && git tag -s -m "CXTHub v0.3.12" v0.3.12
  git checkout -q v0.3.3
)
# The platforms of cxt-release.txt, and every platform a release builds.
PLATFORMS="darwin_amd64 darwin_arm64 linux_amd64 linux_arm64"
ALL_PLATFORMS="$PLATFORMS windows_amd64 windows_arm64"
archive_of() { case "$1" in windows_*) printf 'cxt_%s.zip\n' "$1" ;; *) printf 'cxt_%s.tar.gz\n' "$1" ;; esac; }
program_of() { case "$1" in windows_*) printf 'cxt.exe\n' ;; *) printf 'cxt\n' ;; esac; }
# program_in ARCHIVE DEST extracts the program of a release archive to DEST.
program_in() {
  case "$1" in
    *.zip) unzip -p "$1" cxt.exe >"$2" ;;
    *) rm -rf "$T/x" && mkdir -p "$T/x" && tar -xzf "$1" -C "$T/x" cxt && mv "$T/x/cxt" "$2" ;;
  esac
}

# make_assets VERSION DIR [PLATFORM [LICENSE]]: the goreleaser assets of
# VERSION for each platform of $ASSET_PLATFORMS (default: all six), built by
# the go stub as the script builds them; PLATFORM gets a different program,
# and LICENSE, when given, is packaged as the archives' LICENSE instead of
# cli/LICENSE.
make_assets() {
  local version="$1" dir="$2" odd="${3:-}" license="${4:-$REPO_DIR/cli/LICENSE}" platform work program
  mkdir -p "$dir"
  for platform in ${ASSET_PLATFORMS:-$ALL_PLATFORMS}; do
    work="$T/stage/$version/$platform"
    program="$(program_of "$platform")"
    rm -rf "$work" && mkdir -p "$work"
    (cd "$T" && GO_LOG=/dev/null GOOS="${platform%_*}" GOARCH="${platform#*_}" go build "-ldflags=-s -w -X main.version=$version" -o "$work/$program" ./cmd/cxt)
    if [ "$platform" = "$odd" ]; then printf '# not the same program\n' >>"$work/$program"; fi
    # As .goreleaser.yaml packages them: the CLI's own license as LICENSE.
    cp "$license" "$work/LICENSE"
    cp "$REPO_DIR/NOTICE" "$REPO_DIR/THIRD_PARTY_NOTICES.md" "$work/"
    case "$platform" in
      windows_*) (cd "$work" && zip -qX "$dir/cxt_$platform.zip" cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md) ;;
      *) tar -czf "$dir/cxt_$platform.tar.gz" -C "$work" cxt LICENSE NOTICE THIRD_PARTY_NOTICES.md ;;
    esac
  done
  (cd "$dir" && for platform in ${ASSET_PLATFORMS:-$ALL_PLATFORMS}; do printf '%s  %s\n' "$(sha256 "$(archive_of "$platform")")" "$(archive_of "$platform")"; done) >"$dir/checksums.txt"
}

# new_state TAG VERSION LATEST [PLATFORM]: a fresh fake GitHub with a draft of
# TAG, the latest release LATEST (or none for "-"), and TAG pushed.
new_state() {
  local tag="$1" version="$2" latest="$3" odd="${4:-}"
  export GH_STATE="$T/state/$tag.$RANDOM$RANDOM"
  export GO_LOG="$GH_STATE/go.log" CXT_TEST_RUN_LOG="$GH_STATE/run.log"
  mkdir -p "$GH_STATE/releases/$tag/assets" "$GH_STATE/tags"
  : >"$GH_STATE/calls" && : >"$GO_LOG" && : >"$CXT_TEST_RUN_LOG"
  printf 'true\n' >"$GH_STATE/releases/$tag/draft"
  make_assets "$version" "$GH_STATE/releases/$tag/assets" "$odd"
  git -C "$REPO_DIR" rev-parse "refs/tags/$tag" >"$GH_STATE/tags/$tag" 2>/dev/null || true
  # The CI run of the tagged commit passed the Windows jobs.
  printf '%s\tsuccess\n' cli 'cli-windows (windows-latest)' 'cli-windows (windows-11-arm)' \
    'release-windows-snapshot (amd64)' 'release-windows-snapshot (arm64)' >"$GH_STATE/checks"
  if [ "$latest" != - ]; then printf '%s\n' "$latest" >"$GH_STATE/latest"; fi
  ASSETS="$GH_STATE/releases/$tag/assets"
}

NOW=1796115600 # 2026-12-01T09:00:00Z
# run_sign LOG ARGS...: runs main with a terminal, the y answer and the clock
# replaced; nothing else of the script changes.
run_sign() {
  local log="$1"
  shift
  local status=0
  (cd "$REPO_DIR" && bash -c '
    source scripts/sign-release.sh
    require_terminal() { :; }
    confirm() { printf "%s [y/N] y (test)\n" "$1" >&2; }
    now_epoch() { printf "%s\n" "'"$NOW"'"; }
    main "$@"' sign-release "$@") >"$log" 2>&1 || status=$?
  return "$status"
}

expected_statement() { # expected_statement VERSION TAG AUTO_AFTER ASSETS
  local platform
  printf 'cxt-release 1\nversion %s\ntag %s\nauto-after %s\n' "$1" "$2" "$3"
  for platform in $PLATFORMS; do printf 'archive %s  cxt_%s.tar.gz\n' "$(sha256 "$4/cxt_$platform.tar.gz")" "$platform"; done
  for platform in $PLATFORMS; do
    program_in "$4/cxt_$platform.tar.gz" "$T/program"
    printf 'binary %s  cxt_%s\n' "$(sha256 "$T/program")" "$platform"
  done
}

# expected_statement2 VERSION TAG AUTO_AFTER ASSETS [PLATFORMS]: format 2,
# for all six platforms unless PLATFORMS says which.
expected_statement2() {
  local platform archive
  printf 'cxt-release 2\nversion %s\ntag %s\nauto-after %s\n' "$1" "$2" "$3"
  for platform in ${5:-$ALL_PLATFORMS}; do
    archive="$(archive_of "$platform")"
    program_in "$4/$archive" "$T/program"
    printf 'platform %s %s %s %s %s\n' "$platform" "$archive" "$(sha256 "$4/$archive")" "$(program_of "$platform")" "$(sha256 "$T/program")"
  done
}

verifies() { # verifies ALLOWED SIGNATURE STATEMENT
  ssh-keygen -Y verify -f "$1" -I cxt-release -n cxt-release -s "$2" <"$3" >/dev/null 2>&1
}
allowed_at() { # allowed_at TAG FILE
  git -C "$REPO_DIR" show "$1:distrib/allowed_signers" >"$2"
}
contains() { grep -Fq -- "$2" "$1"; }
lacks() { ! grep -Fq -- "$2" "$1"; }
no_statement_uploaded() { ! ls "$ASSETS" | grep -q '^cxt-release'; }
not_published() { lacks "$GH_STATE/calls" "release edit" && [ "$(cat "$GH_STATE/releases/$1/draft")" = true ]; }
nothing_built() { lacks "$GO_LOG" "go build"; }

# --- 1. a stable release, signed and published -----------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then pass "stable release: signs and publishes"; else fail "stable release: signs and publishes" "$log"; fi
expected_statement 0.3.2 v0.3.2 2026-12-02T09:00:00Z "$ASSETS" >"$T/expected"
check "stable release: the statement is exactly the expected bytes" "$log" cmp -s "$T/expected" "$ASSETS/cxt-release.txt"
check "stable release: auto-after is the publish time + 24 h" "$log" contains "$ASSETS/cxt-release.txt" "auto-after 2026-12-02T09:00:00Z"
expected_statement2 0.3.2 v0.3.2 2026-12-02T09:00:00Z "$ASSETS" >"$T/expected2"
check "stable release: cxt-release-2.txt is exactly the expected bytes, Windows included" "$log" cmp -s "$T/expected2" "$ASSETS/cxt-release-2.txt"
allowed_at v0.3.2 "$T/allowed-v0.3.2"
check "stable release: the signature verifies with ssh-keygen -Y verify" "$log" verifies "$T/allowed-v0.3.2" "$ASSETS/cxt-release.txt.sig" "$ASSETS/cxt-release.txt"
check "stable release: the signature of cxt-release-2.txt verifies in the same namespace" "$log" verifies "$T/allowed-v0.3.2" "$ASSETS/cxt-release-2.txt.sig" "$ASSETS/cxt-release-2.txt"
check "stable release: no bridge signature without --bridge-key" "$log" bash -c '[ ! -e "$1/cxt-release.txt.bridge.sig" ] && [ ! -e "$1/cxt-release-2.txt.bridge.sig" ]' _ "$ASSETS"
check "stable release: says no release computers run reads cxt-release-2.txt yet" "$log" contains "$log" "no release computers run reads cxt-release-2.txt yet"
check "stable release: reads both statements back" "$GH_STATE/calls" contains "$GH_STATE/calls" "--pattern cxt-release.txt* --pattern cxt-release-2.txt*"
check "stable release: downloads the Windows zips" "$GH_STATE/calls" contains "$GH_STATE/calls" "--pattern cxt_*.zip"
check "stable release: reads the Windows jobs of the tagged commit's CI run" "$log" contains "$log" "passed the Windows jobs of"
check "stable release: checks the draft's assets again before publishing" "$log" contains "$log" "the draft holds exactly the files this run checked and signed"
check "stable release: compares the sha256 GitHub gives, so says nothing about sizes only" "$log" lacks "$log" "only their sizes were compared"
check "stable release: published as the latest release" "$GH_STATE/calls" contains "$GH_STATE/calls" "gh release edit v0.3.2 --repo wnsdy95/cxthub --draft=false --latest"
check "stable release: the draft is published" "$log" test "$(cat "$GH_STATE/releases/v0.3.2/draft")" = false
check "stable release: notes that v0.3.1 trusts no release key" "$log" contains "$log" "v0.3.1 trusts no release key"
# The first signed release: no computer runs a cxt that can verify it, so the
# script says to install it by hand, not to run `cxt update` as a canary.
check "first signed release: says to install it by hand on every computer" "$log" contains "$log" "Install v0.3.2 by hand on every computer, with the line for its platform"
# Each line is pinned to the program the statement signed, so an archive
# swapped on the published release is refused by the install script.
for platform in $PLATFORMS; do
  rm -rf "$T/x" && mkdir -p "$T/x" && tar -xzf "$ASSETS/cxt_$platform.tar.gz" -C "$T/x" cxt
  check "first signed release: the $platform line is pinned to its program" "$log" contains "$log" \
    "  $platform: curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | CXT_VERSION=v0.3.2 CXT_SHA256=$(sha256 "$T/x/cxt") sh"
done
check "first signed release: no install line without CXT_SHA256" "$log" lacks "$log" "CXT_VERSION=v0.3.2 sh"
check "first signed release: no canary with cxt update" "$log" lacks "$log" "Canary"
# Windows computers never install a release by themselves yet: each line is
# pinned to the program cxt-release-2.txt signed.
check "Windows: says to install it by hand on each Windows computer" "$log" contains "$log" "Windows computers do not install v0.3.2 by themselves. Install it on each, in PowerShell, with the line for its platform:"
for platform in windows_amd64 windows_arm64; do
  program_in "$ASSETS/cxt_$platform.zip" "$T/program"
  check "Windows: the $platform line is pinned to its program" "$log" contains "$log" \
    "  $platform: \$env:CXT_VERSION='v0.3.2'; \$env:CXT_SHA256='$(sha256 "$T/program")'; irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex"
done
want_builds=""
for platform in $ALL_PLATFORMS; do
  goos="${platform%_*}" goarch="${platform#*_}"
  amd64=unset arm64=unset
  if [ "$goarch" = amd64 ]; then amd64=v1; else arm64=v8.0; fi
  want_builds="${want_builds}go build -trimpath -buildvcs=false -ldflags=-s -w -X main.version=0.3.2 -o OUT/$platform/$(program_of "$platform") ./cmd/cxt | cwd=cli GOENV=off GOWORK=off GOFLAGS=[] GOTOOLCHAIN=go1.26.12 CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch GOAMD64=$amd64 GOARM64=$arm64 GOEXPERIMENT=unset
"
done
grep '^go build' "$GO_LOG" | sed 's# -o [^ ]*/local/# -o OUT/#' >"$T/builds"
printf '%s' "$want_builds" >"$T/want-builds"
check "stable release: six builds, Windows as cxt.exe, with the pinned toolchain, CGO off, -trimpath, -buildvcs=false and the release ldflags" "$T/builds" cmp -s "$T/want-builds" "$T/builds"
check "stable release: runs only the rebuild, once (cxt version), never a downloaded file" "$CXT_TEST_RUN_LOG" \
  test "$(wc -l <"$CXT_TEST_RUN_LOG" | tr -d ' ')" = 1 -a -n "$(grep '/local/[a-z]*_[a-z0-9]*/cxt$' "$CXT_TEST_RUN_LOG" || true)"
check "stable release: the worktree is removed" "$log" test "$(git -C "$REPO_DIR" worktree list | wc -l | tr -d ' ')" = 1

# --- 2. --urgent ---------------------------------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --urgent --key "$T/keys/release1"; then pass "--urgent: signs and publishes"; else fail "--urgent: signs and publishes" "$log"; fi
expected_statement 0.3.2 v0.3.2 2026-12-01T09:00:00Z "$ASSETS" >"$T/expected"
check "--urgent: auto-after is the publish time, the rest unchanged" "$log" cmp -s "$T/expected" "$ASSETS/cxt-release.txt"
expected_statement2 0.3.2 v0.3.2 2026-12-01T09:00:00Z "$ASSETS" >"$T/expected2"
check "--urgent: the same auto-after in cxt-release-2.txt" "$log" cmp -s "$T/expected2" "$ASSETS/cxt-release-2.txt"

# --- 3. a program that differs from the rebuild ---------------------------
new_state v0.3.2 0.3.2 v0.3.1 linux_arm64
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "binary mismatch: refused" "$log"; else pass "binary mismatch: refused"; fi
check "binary mismatch: names the platform" "$log" contains "$log" "linux_arm64: DIFFERENT"
check "binary mismatch: prints go version -m of both" "$log" test "$(grep -c 'go1.26.12 (stub)' "$log")" = 2
check "binary mismatch: says not to sign" "$log" contains "$log" "the rebuild does not match the draft for: linux_arm64. Do not sign"
check "binary mismatch: nothing uploaded" "$log" no_statement_uploaded
check "binary mismatch: not published" "$log" not_published v0.3.2
check "binary mismatch: no downloaded file was run" "$CXT_TEST_RUN_LOG" test ! -s "$CXT_TEST_RUN_LOG"

# --- 3b. a Windows program that differs from the rebuild ------------------
new_state v0.3.2 0.3.2 v0.3.1 windows_amd64
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "Windows binary mismatch: refused" "$log"; else pass "Windows binary mismatch: refused"; fi
check "Windows binary mismatch: names the platform" "$log" contains "$log" "windows_amd64: DIFFERENT"
check "Windows binary mismatch: says not to sign" "$log" contains "$log" "the rebuild does not match the draft for: windows_amd64. Do not sign"
check "Windows binary mismatch: nothing uploaded" "$log" no_statement_uploaded
check "Windows binary mismatch: no downloaded file was run" "$CXT_TEST_RUN_LOG" test ! -s "$CXT_TEST_RUN_LOG"

# --- 4. checksums.txt that does not match ---------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
sed "1s/^[0-9a-f]*/$(printf '%064d' 0)/" "$ASSETS/checksums.txt" >"$T/checksums" && mv "$T/checksums" "$ASSETS/checksums.txt"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "checksum mismatch: refused" "$log"; else pass "checksum mismatch: refused"; fi
check "checksum mismatch: says so" "$log" contains "$log" "but checksums.txt says"
check "checksum mismatch: nothing built, uploaded or published" "$log" nothing_built
check "checksum mismatch: not published" "$log" not_published v0.3.2

# --- 5. a missing archive -------------------------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
rm "$ASSETS/cxt_darwin_amd64.tar.gz"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "missing archive: refused" "$log"; else pass "missing archive: refused"; fi
check "missing archive: names it" "$log" contains "$log" "the draft of v0.3.2 has no cxt_darwin_amd64.tar.gz"
check "missing archive: nothing built" "$log" nothing_built
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
rm "$ASSETS/cxt_windows_arm64.zip"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "missing Windows zip: refused" "$log"; else pass "missing Windows zip: refused"; fi
check "missing Windows zip: names it" "$log" contains "$log" "the draft of v0.3.2 has no cxt_windows_arm64.zip"
check "missing Windows zip: nothing built" "$log" nothing_built

# --- 6. a release that is already published -------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
printf 'false\n' >"$GH_STATE/releases/v0.3.2/draft"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "published release: refused" "$log"; else pass "published release: refused"; fi
check "published release: says it is not a draft" "$log" contains "$log" "v0.3.2 is already published, not a draft"
check "published release: nothing built or uploaded" "$log" nothing_built
check "published release: nothing uploaded" "$log" no_statement_uploaded

# --- 7. a draft that already has a statement ------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
printf 'old\n' >"$ASSETS/cxt-release.txt"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "existing statement: refused" "$log"; else pass "existing statement: refused"; fi
check "existing statement: says how to go on" "$log" contains "$log" "already has a release statement"
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
printf 'cxt-release 2\n' >"$ASSETS/cxt-release-2.txt"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "planted cxt-release-2.txt: refused" "$log"; else pass "planted cxt-release-2.txt: refused"; fi
check "planted cxt-release-2.txt: says the draft has a statement" "$log" contains "$log" "already has a release statement"
check "planted cxt-release-2.txt: nothing built" "$log" nothing_built
check "planted cxt-release-2.txt: not published" "$log" not_published v0.3.2

# --- 7a. the Windows jobs of the tagged commit's CI run --------------------------
# They have continue-on-error, so CI is green without them: the script
# reads them, and refuses a Windows platform whose jobs did not pass.
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
printf '%s\tsuccess\n' cli 'cli-windows (windows-latest)' 'release-windows-snapshot (amd64)' 'release-windows-snapshot (arm64)' >"$GH_STATE/checks"
printf 'cli-windows (windows-11-arm)\tfailure\n' >>"$GH_STATE/checks"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "a failed Windows job: refused" "$log"; else pass "a failed Windows job: refused"; fi
check "a failed Windows job: names it" "$log" contains "$log" "cli-windows (windows-11-arm): failure;"
check "a failed Windows job: refused before the rebuild" "$log" nothing_built
check "a failed Windows job: not published" "$log" not_published v0.3.2
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
printf 'cli\tsuccess\n' >"$GH_STATE/checks"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "Windows jobs that did not run: refused" "$log"; else pass "Windows jobs that did not run: refused"; fi
check "Windows jobs that did not run: names them" "$log" contains "$log" "release-windows-snapshot (amd64): not run;"
check "Windows jobs that did not run: refused before the rebuild" "$log" nothing_built

# --- 7b. an asset that no release has ----------------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
printf 'MZ\n' >"$ASSETS/version.dll"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "extra asset: refused" "$log"; else pass "extra asset: refused"; fi
check "extra asset: names it" "$log" contains "$log" "the draft of v0.3.2 has assets that no release has: version.dll"
check "extra asset: nothing built" "$log" nothing_built
check "extra asset: nothing uploaded" "$log" no_statement_uploaded

# --- 7c. a Windows zip with another entry ------------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
printf 'MZ\n' >"$T/version.dll"
(cd "$T" && zip -qX "$ASSETS/cxt_windows_amd64.zip" version.dll)
(cd "$ASSETS" && for platform in $ALL_PLATFORMS; do printf '%s  %s\n' "$(sha256 "$(archive_of "$platform")")" "$(archive_of "$platform")"; done) >"$ASSETS/checksums.txt"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "zip with another entry: refused" "$log"; else pass "zip with another entry: refused"; fi
check "zip with another entry: says what it must hold" "$log" contains "$log" "cxt_windows_amd64.zip does not hold exactly: cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md"
check "zip with another entry: nothing built" "$log" nothing_built
check "zip with another entry: nothing uploaded" "$log" no_statement_uploaded

# --- 7d. the draft changed while the script ran ---------------------------------
# Someone with write access adds an asset, or replaces one with
# `gh release upload --clobber`, after the first check: the script lists the
# assets again just before it publishes.
after_upload() { # after_upload SHELL-CODE: what happens to the draft right after the upload; $1 is its folder
  printf '#!/bin/sh\nset -e\n%s\n' "$1" >"$GH_STATE/after-upload"
  chmod 0755 "$GH_STATE/after-upload"
}
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
after_upload 'printf "MZ\n" >"$1/version.dll"'
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "an asset added meanwhile: refused" "$log"; else pass "an asset added meanwhile: refused"; fi
check "an asset added meanwhile: says the draft changed" "$log" contains "$log" "the draft's assets changed while this script ran"
check "an asset added meanwhile: not published" "$log" not_published v0.3.2
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
# The same size, other bytes: only the sha256 tells.
after_upload 'printf X | dd of="$1/cxt_windows_amd64.zip" bs=1 seek=40 conv=notrunc 2>/dev/null'
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "a zip replaced meanwhile: refused" "$log"; else pass "a zip replaced meanwhile: refused"; fi
check "a zip replaced meanwhile: names it and its sha256" "$log" contains "$log" "the draft's cxt_windows_amd64.zip changed while this script ran: GitHub gives it sha256:"
check "a zip replaced meanwhile: not published" "$log" not_published v0.3.2
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
: >"$GH_STATE/no-digest"
after_upload 'printf "longer" >>"$1/checksums.txt"'
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "without digests, a file replaced meanwhile: refused by its size" "$log"; else pass "without digests, a file replaced meanwhile: refused by its size"; fi
check "without digests: names the file and its size" "$log" contains "$log" "the draft's checksums.txt changed while this script ran: it has"
check "without digests: not published" "$log" not_published v0.3.2
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
: >"$GH_STATE/no-digest"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then pass "without digests: signs and publishes"; else fail "without digests: signs and publishes" "$log"; fi
check "without digests: says only sizes were compared" "$log" contains "$log" "only their sizes were compared; a newer gh gives it"

# --- 8. the empty production key list --------------------------------------
new_state v0.3.5 0.3.5 v0.3.3
log="$GH_STATE/out"
if run_sign "$log" v0.3.5 --key "$T/keys/release1"; then fail "empty key list: refused" "$log"; else pass "empty key list: refused"; fi
check "empty key list: says so" "$log" contains "$log" "distrib/allowed_signers of v0.3.5 lists no release key"
check "empty key list: nothing built" "$log" nothing_built

# --- 9. a key the tag does not list ---------------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --key "$T/keys/release3"; then fail "unlisted key: refused" "$log"; else pass "unlisted key: refused"; fi
check "unlisted key: says so" "$log" contains "$log" "release3.pub is not in distrib/allowed_signers of v0.3.2"

# --- 10. a tag whose signature does not verify ----------------------------
new_state v0.4.0 0.4.0 v0.3.3
log="$GH_STATE/out"
if run_sign "$log" v0.4.0 --key "$T/keys/release1"; then fail "unsigned tag: refused" "$log"; else pass "unsigned tag: refused"; fi
check "unsigned tag: git verify-tag failed" "$log" contains "$log" "git verify-tag v0.4.0 failed"
check "unsigned tag: nothing built" "$log" nothing_built

# --- 11. a tag on GitHub that is not the local tag ------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
moved="$(printf '%040d' 7)"
printf '%s\n' "$moved" >"$GH_STATE/tags/v0.3.2"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "moved tag: refused" "$log"; else pass "moved tag: refused"; fi
check "moved tag: says so" "$log" contains "$log" "on GitHub ($moved) is not your local tag"

# --- 11b. a ref moved to the signed tag object of an older release -------
# Git verifies the signature of a tag object, not the ref name it is under:
# refs/tags/v0.3.9 on the owner's real, signed tag object of v0.3.3 passes
# `git verify-tag`, and a draft rebuilt from that old commit matches.
git -C "$REPO_DIR" update-ref refs/tags/v0.3.9 "$(git -C "$REPO_DIR" rev-parse refs/tags/v0.3.3)"
new_state v0.3.9 0.3.9 v0.3.4
log="$GH_STATE/out"
if run_sign "$log" v0.3.9 --key "$T/keys/release2"; then fail "moved ref: refused" "$log"; else pass "moved ref: refused"; fi
check "moved ref: names the tag the object was made for" "$log" contains "$log" "refs/tags/v0.3.9 is the tag object of v0.3.3"
check "moved ref: nothing built" "$log" nothing_built
check "moved ref: not published" "$log" not_published v0.3.9
git -C "$REPO_DIR" update-ref -d refs/tags/v0.3.9

# --- 11c. a signed tag of older code than the latest release ---------------
# v0.3.8 is a real, signed tag, but on commit B, older than v0.3.4 (commit C):
# computers would take older code for a newer version.
new_state v0.3.8 0.3.8 v0.3.4
log="$GH_STATE/out"
if run_sign "$log" v0.3.8 --key "$T/keys/release2"; then fail "older code: refused" "$log"; else pass "older code: refused"; fi
check "older code: says the commit does not contain the latest release" "$log" contains "$log" "does not contain the commit of the latest release, v0.3.4"
check "older code: nothing built" "$log" nothing_built

# --- 12. a version that is not above the latest release -------------------
new_state v0.3.2 0.3.2 v0.3.3
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "older version: refused" "$log"; else pass "older version: refused"; fi
check "older version: says so" "$log" contains "$log" "v0.3.2 is not above the latest release, v0.3.3"

# --- 13. a release candidate ----------------------------------------------
new_state v0.3.3-rc.1 0.3.3-rc.1 v0.3.2
log="$GH_STATE/out"
if run_sign "$log" v0.3.3-rc.1 --key "$T/keys/release1"; then pass "release candidate: signs and publishes"; else fail "release candidate: signs and publishes" "$log"; fi
check "release candidate: published as a prerelease, never latest" "$GH_STATE/calls" contains "$GH_STATE/calls" "gh release edit v0.3.3-rc.1 --repo wnsdy95/cxthub --draft=false --prerelease --latest=false"
check "release candidate: computers that run v0.3.2 accept it" "$log" contains "$log" "computers that run v0.3.2 accept this release"
new_state v0.3.3 0.3.3 v0.3.2
log="$GH_STATE/out"
if run_sign "$log" v0.3.3 --key "$T/keys/release1"; then pass "a later signed release: signs and publishes"; else fail "a later signed release: signs and publishes" "$log"; fi
check "a later signed release: the canary text" "$log" contains "$log" "Canary: on one computer, run cxt update now"

# --- 14. a key change needs a bridge signature ----------------------------
new_state v0.3.4 0.3.4 v0.3.3
log="$GH_STATE/out"
if run_sign "$log" v0.3.4 --key "$T/keys/release3"; then fail "key change without a bridge: refused" "$log"; else pass "key change without a bridge: refused"; fi
check "key change without a bridge: refused before the rebuild" "$log" nothing_built
check "key change without a bridge: names the fix" "$log" contains "$log" "add --bridge-key with a key that distrib/allowed_signers of v0.3.3 lists"
new_state v0.3.4 0.3.4 v0.3.3
log="$GH_STATE/out"
if run_sign "$log" v0.3.4 --key "$T/keys/release3" --bridge-key "$T/keys/release2"; then pass "key change with a bridge: signs and publishes"; else fail "key change with a bridge: signs and publishes" "$log"; fi
allowed_at v0.3.4 "$T/allowed-v0.3.4"
allowed_at v0.3.3 "$T/allowed-v0.3.3"
check "key change with a bridge: .sig verifies with the new keys" "$log" verifies "$T/allowed-v0.3.4" "$ASSETS/cxt-release.txt.sig" "$ASSETS/cxt-release.txt"
check "key change with a bridge: .sig does not verify with the old keys" "$log" bash -c '! ssh-keygen -Y verify -f "$1" -I cxt-release -n cxt-release -s "$2" <"$3" >/dev/null 2>&1' _ "$T/allowed-v0.3.3" "$ASSETS/cxt-release.txt.sig" "$ASSETS/cxt-release.txt"
check "key change with a bridge: .bridge.sig verifies with the old keys" "$log" verifies "$T/allowed-v0.3.3" "$ASSETS/cxt-release.txt.bridge.sig" "$ASSETS/cxt-release.txt"
check "key change with a bridge: cxt-release-2.txt.sig verifies with the new keys" "$log" verifies "$T/allowed-v0.3.4" "$ASSETS/cxt-release-2.txt.sig" "$ASSETS/cxt-release-2.txt"
check "key change with a bridge: cxt-release-2.txt.bridge.sig verifies with the old keys" "$log" verifies "$T/allowed-v0.3.3" "$ASSETS/cxt-release-2.txt.bridge.sig" "$ASSETS/cxt-release-2.txt"

# --- 15. a changed build section -------------------------------------------
new_state v0.3.6 0.3.6 v0.3.3
log="$GH_STATE/out"
if run_sign "$log" v0.3.6 --key "$T/keys/release2"; then fail "changed build section: refused" "$log"; else pass "changed build section: refused"; fi
check "changed build section: says so before building" "$log" contains "$log" "the release build changed"
check "changed build section: nothing built" "$log" nothing_built

# --- 16. --dry-run ---------------------------------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
if TMPDIR="$GH_STATE" run_sign "$log" v0.3.2 --dry-run --key "$T/keys/release1" --bridge-key "$T/keys/release2"; then pass "--dry-run: signs"; else fail "--dry-run: signs" "$log"; fi
check "--dry-run: no upload and no publish" "$GH_STATE/calls" bash -c '! grep -Eq "release (upload|edit)" "$1"' _ "$GH_STATE/calls"
kept="$(sed -n 's/^Dry run: the statements and their signatures by a throwaway key, which no cxt accepts, are in \(.*\)\. Nothing was uploaded or published\.$/\1/p' "$log")"
check "--dry-run: keeps a statement that verifies with the throwaway key" "$log" verifies "$kept/allowed_signers" "$kept/cxt-release.txt.sig" "$kept/cxt-release.txt"
check "--dry-run: keeps cxt-release-2.txt, which verifies with the throwaway key" "$log" verifies "$kept/allowed_signers" "$kept/cxt-release-2.txt.sig" "$kept/cxt-release-2.txt"
# A statement the release key signed would be a release statement for good,
# which anyone able to publish a release could publish: a dry run never signs
# with the release keys.
for sig in cxt-release.txt.sig cxt-release.txt.bridge.sig cxt-release-2.txt.sig cxt-release-2.txt.bridge.sig; do
  check "--dry-run: $sig is not by a release key" "$log" bash -c '[ -f "$2/$3" ] && ! ssh-keygen -Y verify -f "$1" -I cxt-release -n cxt-release -s "$2/$3" <"$2/${3%%.sig}" >/dev/null 2>&1' _ "$T/allowed-v0.3.2" "$kept" "$sig"
done

# --- 16b. the bridge rule: every release of the last 12 months --------------
utc() { date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ; }
# v0.3.3 (keys 1 and 2) was published three months ago and v0.3.4 (keys 3 and
# 2) ten days ago, and is the latest. A computer still on v0.3.3 must accept
# v0.3.7, although the latest release trusts key 3.
new_state v0.3.7 0.3.7 v0.3.4
printf 'v0.3.4 %s\nv0.3.3 %s\nv0.3.1 %s\n' "$(utc $((NOW - 10 * 86400)))" "$(utc $((NOW - 90 * 86400)))" "$(utc $((NOW - 200 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.7 --key "$T/keys/release3"; then fail "bridge rule: key 3 alone refused" "$log"; else pass "bridge rule: key 3 alone refused"; fi
check "bridge rule: names the release of the last 12 months" "$log" contains "$log" "computers that run v0.3.3 trust neither --key nor --bridge-key"
check "bridge rule: refused before the rebuild" "$log" nothing_built
new_state v0.3.7 0.3.7 v0.3.4
printf 'v0.3.4 %s\nv0.3.3 %s\nv0.3.1 %s\n' "$(utc $((NOW - 10 * 86400)))" "$(utc $((NOW - 90 * 86400)))" "$(utc $((NOW - 200 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.7 --key "$T/keys/release3" --bridge-key "$T/keys/release2"; then pass "bridge rule: with the bridge key, signs"; else fail "bridge rule: with the bridge key, signs" "$log"; fi
for release in v0.3.4 v0.3.3; do
  check "bridge rule: computers that run $release accept it" "$log" contains "$log" "computers that run $release accept this release"
done
check "bridge rule: a release that trusts no key is noted" "$log" contains "$log" "v0.3.1 trusts no release key"
# A release published more than 12 months ago does not count.
new_state v0.3.7 0.3.7 v0.3.4
printf 'v0.3.4 %s\nv0.3.3 %s\n' "$(utc $((NOW - 10 * 86400)))" "$(utc $((NOW - 400 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.7 --key "$T/keys/release3"; then pass "bridge rule: a release older than 12 months does not count"; else fail "bridge rule: a release older than 12 months does not count" "$log"; fi
check "bridge rule: only the latest is checked then" "$log" lacks "$log" "computers that run v0.3.3"
# A bridge release's ref moved to another release's tag object would make
# the script read the keys of the wrong commit.
real_v033="$(git -C "$REPO_DIR" rev-parse refs/tags/v0.3.3)"
git -C "$REPO_DIR" update-ref refs/tags/v0.3.3 "$(git -C "$REPO_DIR" rev-parse refs/tags/v0.3.2)"
new_state v0.3.7 0.3.7 v0.3.4
printf 'v0.3.4 %s\nv0.3.3 %s\n' "$(utc $((NOW - 10 * 86400)))" "$(utc $((NOW - 90 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.7 --key "$T/keys/release3" --bridge-key "$T/keys/release2"; then fail "bridge rule: a moved bridge ref is refused" "$log"; else pass "bridge rule: a moved bridge ref is refused"; fi
check "bridge rule: names the moved ref" "$log" contains "$log" "refs/tags/v0.3.3 is the tag object of v0.3.2"
check "bridge rule: a moved bridge ref is refused before the rebuild" "$log" nothing_built
git -C "$REPO_DIR" update-ref refs/tags/v0.3.3 "$real_v033"
# A bridge release whose tree lists keys is read only from a tag that verifies.
new_state v0.3.7 0.3.7 v0.3.4
printf 'v0.3.4 %s\nv0.4.0 %s\n' "$(utc $((NOW - 10 * 86400)))" "$(utc $((NOW - 20 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.7 --key "$T/keys/release3" --bridge-key "$T/keys/release2"; then fail "bridge rule: an unsigned bridge tag is refused" "$log"; else pass "bridge rule: an unsigned bridge tag is refused"; fi
check "bridge rule: says the bridge tag does not verify" "$log" contains "$log" "git verify-tag v0.4.0 failed, so the release keys of v0.4.0 cannot be read"

# --- 16c. a release computers run that reads cxt-release-2.txt --------------
# v0.3.10's tree has the format 2 reader, so computers that run it check
# cxt-release-2.txt, and the bridge rule applies to it. v0.3.11 has the build
# section from before Windows: four archives, and cxt-release-2.txt lists the
# four platforms.
ASSET_PLATFORMS="$PLATFORMS" new_state v0.3.11 0.3.11 v0.3.10
printf 'v0.3.10 %s\n' "$(utc $((NOW - 10 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.11 --key "$T/keys/release3"; then pass "format 2 reader: signs and publishes"; else fail "format 2 reader: signs and publishes" "$log"; fi
check "format 2 reader: computers that run v0.3.10 accept cxt-release-2.txt" "$log" contains "$log" "computers that run v0.3.10 accept this release's cxt-release-2.txt"
check "format 2 reader: computers that run v0.3.10 accept cxt-release.txt" "$log" contains "$log" "computers that run v0.3.10 accept this release"
expected_statement2 0.3.11 v0.3.11 2026-12-02T09:00:00Z "$ASSETS" "$PLATFORMS" >"$T/expected2"
check "build section from before Windows: cxt-release-2.txt lists the four platforms" "$log" cmp -s "$T/expected2" "$ASSETS/cxt-release-2.txt"
check "build section from before Windows: four builds" "$GO_LOG" test "$(grep -c '^go build' "$GO_LOG")" = 4
check "build section from before Windows: no Windows install line" "$log" lacks "$log" "PowerShell"
check "build section from before Windows: reads no Windows CI result" "$GH_STATE/calls" lacks "$GH_STATE/calls" "check-runs"
ASSET_PLATFORMS="$PLATFORMS" new_state v0.3.11 0.3.11 v0.3.10
make_assets 0.3.11 "$ASSETS"
log="$GH_STATE/out"
if run_sign "$log" v0.3.11 --key "$T/keys/release3"; then fail "Windows zips without a Windows build: refused" "$log"; else pass "Windows zips without a Windows build: refused"; fi
check "Windows zips without a Windows build: names them" "$log" contains "$log" "has assets that no release has: cxt_windows_amd64.zip cxt_windows_arm64.zip"
check "Windows zips without a Windows build: nothing built" "$log" nothing_built

# --- 16d. the first release that reads cxt-release-2.txt -------------------
# While no release computers run reads cxt-release-2.txt, a tag that has the
# format 2 reader is the first one: it must ship the frozen first reader.
new_state v0.3.10 0.3.10 v0.3.7
printf 'v0.3.7 %s\n' "$(utc $((NOW - 10 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.10 --key "$T/keys/release3"; then pass "first format 2 reader, frozen: signs and publishes"; else fail "first format 2 reader, frozen: signs and publishes" "$log"; fi
check "first format 2 reader, frozen: says so" "$log" contains "$log" "v0.3.10 is the first release whose cxt reads cxt-release-2.txt, and its reader is the frozen first one"
ASSET_PLATFORMS="$PLATFORMS" new_state v0.3.12 0.3.12 v0.3.7
printf 'v0.3.7 %s\n' "$(utc $((NOW - 10 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.12 --key "$T/keys/release3"; then fail "first format 2 reader, not frozen: refused" "$log"; else pass "first format 2 reader, not frozen: refused"; fi
check "first format 2 reader, not frozen: says why" "$log" contains "$log" "v0.3.12 is the first release whose cxt reads cxt-release-2.txt, but its cli/internal/domain/release_statement_v2.go is not cli/internal/domain/testdata/frozen/release_statement_v2_r1.go.txt"
check "first format 2 reader, not frozen: nothing built" "$log" nothing_built
check "first format 2 reader, not frozen: not published" "$log" not_published v0.3.12
# Once a release computers run reads it, the reader may change.
ASSET_PLATFORMS="$PLATFORMS" new_state v0.3.12 0.3.12 v0.3.10
printf 'v0.3.10 %s\n' "$(utc $((NOW - 10 * 86400)))" >"$GH_STATE/published"
log="$GH_STATE/out"
if run_sign "$log" v0.3.12 --key "$T/keys/release3"; then pass "a later format 2 reader: signs and publishes"; else fail "a later format 2 reader: signs and publishes" "$log"; fi
check "a later format 2 reader: no frozen check" "$log" lacks "$log" "is the first release whose cxt reads cxt-release-2.txt"

# --- 17. --check-reproducible ----------------------------------------------
export GO_LOG="$T/check-go.log" CXT_TEST_RUN_LOG="$T/check-run.log"
: >"$GO_LOG" && : >"$CXT_TEST_RUN_LOG"
make_assets 0.3.4-SNAPSHOT-abc1234 "$T/dist-same"
make_assets 0.3.4-SNAPSHOT-abc1234 "$T/dist-odd" darwin_arm64
log="$T/check.out"
if (cd "$REPO_DIR" && bash scripts/sign-release.sh --check-reproducible "$T/dist-same" 0.3.4-SNAPSHOT-abc1234) >"$log" 2>&1; then
  pass "--check-reproducible: accepts identical builds"
else
  fail "--check-reproducible: accepts identical builds" "$log"
fi
check "--check-reproducible: says so" "$log" contains "$log" "is byte-identical to $T/dist-same for all 6 platforms: $ALL_PLATFORMS."
log="$T/check-odd.out"
if (cd "$REPO_DIR" && bash scripts/sign-release.sh --check-reproducible "$T/dist-odd" 0.3.4-SNAPSHOT-abc1234) >"$log" 2>&1; then
  fail "--check-reproducible: refuses a different program" "$log"
else
  pass "--check-reproducible: refuses a different program"
fi
check "--check-reproducible: names the platform" "$log" contains "$log" "darwin_arm64: DIFFERENT"
check "--check-reproducible: runs nothing" "$CXT_TEST_RUN_LOG" test ! -s "$CXT_TEST_RUN_LOG"
make_assets 0.3.4-SNAPSHOT-abc1234 "$T/dist-odd-windows" windows_arm64
log="$T/check-odd-windows.out"
if (cd "$REPO_DIR" && bash scripts/sign-release.sh --check-reproducible "$T/dist-odd-windows" 0.3.4-SNAPSHOT-abc1234) >"$log" 2>&1; then
  fail "--check-reproducible: refuses a different Windows program" "$log"
else
  pass "--check-reproducible: refuses a different Windows program"
fi
check "--check-reproducible: names the Windows platform" "$log" contains "$log" "windows_arm64: DIFFERENT"
mkdir -p "$T/dist-no-zip" && cp "$T/dist-same"/cxt_*.tar.gz "$T/dist-no-zip/"
log="$T/check-no-zip.out"
if (cd "$REPO_DIR" && bash scripts/sign-release.sh --check-reproducible "$T/dist-no-zip" 0.3.4-SNAPSHOT-abc1234) >"$log" 2>&1; then
  fail "--check-reproducible: refuses a snapshot without the Windows zips" "$log"
else
  pass "--check-reproducible: refuses a snapshot without the Windows zips"
fi
check "--check-reproducible: names the missing zip" "$log" contains "$log" "has no cxt_windows_amd64.zip"
make_assets 0.3.4-SNAPSHOT-abc1234 "$T/dist-rootlicense" "" "$REPO_DIR/LICENSE"
log="$T/check-rootlicense.out"
if (cd "$REPO_DIR" && bash scripts/sign-release.sh --check-reproducible "$T/dist-rootlicense" 0.3.4-SNAPSHOT-abc1234) >"$log" 2>&1; then
  fail "--check-reproducible: refuses archives that package the root LICENSE map" "$log"
else
  pass "--check-reproducible: refuses archives that package the root LICENSE map"
fi
check "--check-reproducible: names cli/LICENSE" "$log" contains "$log" "LICENSE in the archive differs from the tag's cli/LICENSE"
printf 'change\n' >>"$REPO_DIR/NOTICE"
log="$T/check-dirty.out"
if (cd "$REPO_DIR" && bash scripts/sign-release.sh --check-reproducible "$T/dist-same" 0.3.4-SNAPSHOT-abc1234) >"$log" 2>&1; then
  fail "--check-reproducible: refuses a changed working tree" "$log"
else
  pass "--check-reproducible: refuses a changed working tree"
fi
git -C "$REPO_DIR" checkout -q -- NOTICE

# --- 18. arguments ---------------------------------------------------------
for args in "" "0.3.2" "v0.3.2 --sign" "v0.3.2 v0.3.3" "v0.3.02" "v0.3.2-beta.1" "v0.3.2 --key" "--check-reproducible dist"; do
  status=0
  # shellcheck disable=SC2086
  (cd "$REPO_DIR" && bash scripts/sign-release.sh $args) >"$T/args.out" 2>&1 || status=$?
  check "arguments '$args': usage error (exit 2)" "$T/args.out" test "$status" = 2
done

# --- 19. the pieces, and the real configuration ----------------------------
# fn FUNCTION ARGS... runs one function of the real script.
fn() { bash -c 'source "$1"; shift; "$@"' fn "$ROOT/scripts/sign-release.sh" "$@"; }
not_fn() { ! fn "$@" >/dev/null 2>&1; }
check "the real .goreleaser.yaml has the build section the script repeats" /dev/null fn check_build_config "$ROOT/.goreleaser.yaml"
check "the real .goreleaser.yaml builds the four platforms and Windows" /dev/null bash -c 'source "$1"; check_build_config "$2"; [ "${ALL_PLATFORMS[*]}" = "$3" ]' _ "$ROOT/scripts/sign-release.sh" "$ROOT/.goreleaser.yaml" "$ALL_PLATFORMS"
check "cxt-release.txt keeps exactly the four platforms" /dev/null bash -c 'source "$1"; [ "${PLATFORMS[*]}" = "$2" ]' _ "$ROOT/scripts/sign-release.sh" "$PLATFORMS"
# has_line finds a line that is there however large the text: at the start
# of a text larger than a pipe holds, `printf | grep -q` under pipefail
# failed (printf: write error: Broken pipe).
# The text is read from a file: it is larger than one argument may be.
{ echo 'draft true'; awk 'BEGIN { for (i = 0; i < 20000; i++) print "asset filler-" i }'; echo 'asset checksums.txt'; } >"$T/big.txt"
has_line_in() { bash -c 'source "$1"; has_line "$2" "$(cat "$3")"' _ "$ROOT/scripts/sign-release.sh" "$1" "$T/big.txt"; }
check "has_line finds the first line of a large text" /dev/null has_line_in 'draft true'
check "has_line finds the last line of a large text" /dev/null has_line_in 'asset checksums.txt'
lacks_line_in() { ! has_line_in "$1"; }
check "has_line refuses a line that is not there" /dev/null lacks_line_in 'asset cxt-release.txt'
check "has_line matches whole lines only" /dev/null not_fn has_line 'asset filler-1' 'asset filler-10'
# The bridge rule applies to cxt-release-2.txt for the releases whose tree
# has FORMAT2_READER: the reader must stay at that path.
check "the real tree has the format 2 reader the script looks for" /dev/null bash -c 'source "$1"; [ -f "$2/$FORMAT2_READER" ] && grep -q "^func ParseReleaseStatementV2(" "$2/$FORMAT2_READER"' _ "$ROOT/scripts/sign-release.sh" "$ROOT"
check "the real tree has the frozen first format 2 reader" /dev/null bash -c 'source "$1"; [ -f "$2/$FORMAT2_FROZEN" ]' _ "$ROOT/scripts/sign-release.sh" "$ROOT"
# The Windows zip check, on zips made by hand. Each must be refused before
# anything in it is extracted or run.
zip_case() { # zip_case NAME: a directory $T/zips/NAME with the four files
  rm -rf "$T/zips/$1" && mkdir -p "$T/zips/$1"
  printf 'MZ program\n' >"$T/zips/$1/cxt.exe"
  printf 'license\n' >"$T/zips/$1/LICENSE"
  printf 'notice\n' >"$T/zips/$1/NOTICE"
  printf 'third party\n' >"$T/zips/$1/THIRD_PARTY_NOTICES.md"
}
zip_refused() { # zip_refused NAME SAYS
  local out="$T/zips/$1.out"
  if fn extract_zip_archive "$T/zips/$1.zip" "$T/zips/$1.dest" >"$out" 2>&1; then
    fail "zip check: refuses $1" "$out"
  else
    check "zip check: refuses $1 ($2)" "$out" contains "$out" "$2"
  fi
  check "zip check: $1 left nothing extracted" "$out" test ! -e "$T/zips/$1.dest"
}
mkdir -p "$T/zips"
zip_case good && (cd "$T/zips/good" && zip -qX ../good.zip cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md)
check "zip check: accepts exactly cxt.exe and the three files" /dev/null fn extract_zip_archive "$T/zips/good.zip" "$T/zips/good.dest"
check "zip check: extracts cxt.exe as it was" /dev/null cmp -s "$T/zips/good/cxt.exe" "$T/zips/good.dest/cxt.exe"
zip_case upper && mv "$T/zips/upper/cxt.exe" "$T/zips/upper/CXT.EXE" && (cd "$T/zips/upper" && zip -qX ../upper.zip CXT.EXE LICENSE NOTICE THIRD_PARTY_NOTICES.md)
zip_refused upper "does not hold exactly"
zip_case nested && mkdir -p "$T/zips/nested/bin" && mv "$T/zips/nested/cxt.exe" "$T/zips/nested/bin/" && (cd "$T/zips/nested" && zip -qX ../nested.zip bin/cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md)
zip_refused nested "does not hold exactly"
zip_case dir && (cd "$T/zips/dir" && mkdir -p sub && zip -qX ../dir.zip cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md sub)
zip_refused dir "does not hold exactly"
zip_case link && (cd "$T/zips/link" && rm cxt.exe && ln -s /bin/sh cxt.exe && zip -qX -y ../link.zip cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md)
zip_refused link "is not a regular file"
zip_case secret && (cd "$T/zips/secret" && zip -qX -P secret ../secret.zip cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md)
zip_refused secret "is encrypted"
zip_case crc && (cd "$T/zips/crc" && zip -qX -0 ../crc.zip cxt.exe LICENSE NOTICE THIRD_PARTY_NOTICES.md)
# Change a byte of cxt.exe's stored data, so that its CRC no longer matches.
offset="$(grep -abo 'MZ program' "$T/zips/crc.zip" | head -n 1 | cut -d: -f1)"
printf 'X' | dd of="$T/zips/crc.zip" bs=1 seek="$offset" conv=notrunc 2>/dev/null
zip_refused crc "fails unzip's test of its entries"
# A cxt.exe hidden ahead of the entries, with the offsets adjusted (zip -A)
# so that unzip itself passes the zip; bytes after the end record; a zip
# comment.
zip_case evil && (cd "$T/zips/evil" && printf 'MZ another program\n' >cxt.exe && zip -qX ../evil.zip cxt.exe)
evil_size="$(wc -c <"$T/zips/evil.zip" | tr -d ' ')"
head -c $((evil_size - 22 - 46 - 7)) "$T/zips/evil.zip" >"$T/zips/hidden.zip"
cat "$T/zips/good.zip" >>"$T/zips/hidden.zip"
zip -qA "$T/zips/hidden.zip"
check "zip check: unzip itself passes the zip with a hidden entry" /dev/null unzip -tqq "$T/zips/hidden.zip"
zip_refused hidden "has bytes before or between its entries: entry 1 starts at byte"
cp "$T/zips/good.zip" "$T/zips/trailing.zip" && printf 'more' >>"$T/zips/trailing.zip"
zip_refused trailing "does not end with a zip end record without a comment"
cp "$T/zips/good.zip" "$T/zips/comment.zip" && printf 'a comment\n' | zip -qz "$T/zips/comment.zip"
zip_refused comment "does not end with a zip end record without a comment"
# Statements that disagree are refused before anything is signed.
digest() { printf '%064d' "$1"; }
{
  printf 'cxt-release 1\nversion 0.4.0\ntag v0.4.0\nauto-after 2026-12-02T09:00:00Z\n'
  n=0; for platform in $PLATFORMS; do n=$((n + 1)); printf 'archive %s  cxt_%s.tar.gz\n' "$(digest "$n")" "$platform"; done
  n=0; for platform in $PLATFORMS; do n=$((n + 1)); printf 'binary %s  cxt_%s\n' "$(digest "$((n + 10))")" "$platform"; done
} >"$T/v1"
{
  printf 'cxt-release 2\nversion 0.4.0\ntag v0.4.0\nauto-after 2026-12-02T09:00:00Z\n'
  n=0; for platform in $ALL_PLATFORMS; do n=$((n + 1)); printf 'platform %s %s %s %s %s\n' "$platform" "$(archive_of "$platform")" "$(digest "$n")" "$(program_of "$platform")" "$(digest "$((n + 10))")"; done
} >"$T/v2"
agree() { bash -c 'source "$1"; ALL_PLATFORMS=("${PLATFORMS[@]}" "${WINDOWS_PLATFORMS[@]}"); statements_agree "$2" "$3"' _ "$ROOT/scripts/sign-release.sh" "$@"; }
disagree() { # disagree NAME SED SAYS: cxt-release-2.txt changed by SED is refused
  local out="$T/agree-$1.out"
  sed "$2" "$T/v2" >"$T/v2-$1"
  if agree "$T/v1" "$T/v2-$1" >"$out" 2>&1; then fail "statements_agree: refuses $1" "$out"; else check "statements_agree: refuses $1" "$out" contains "$out" "$3"; fi
}
check "statements_agree: accepts statements that agree" /dev/null agree "$T/v1" "$T/v2"
disagree "another version" 's/^version 0.4.0$/version 0.4.1/' "differ in version, tag or auto-after"
disagree "another auto-after" 's/^auto-after .*/auto-after 2026-12-03T09:00:00Z/' "differ in version, tag or auto-after"
disagree "another archive sha256" "s/^platform darwin_arm64 cxt_darwin_arm64.tar.gz $(digest 2)/platform darwin_arm64 cxt_darwin_arm64.tar.gz $(digest 9)/" "give darwin_arm64 different sha256s"
disagree "another program sha256" "s/ cxt $(digest 13)\$/ cxt $(digest 19)/" "give linux_amd64 different sha256s"
disagree "a missing Windows line" '/^platform windows_arm64 /d' "does not have exactly one line per platform"
disagree "a platform twice" 's/^platform windows_arm64 /platform windows_amd64 /' "does not list windows_amd64 once"
# The PowerShell lines are printed only from a tree that has the script they run.
mkdir -p "$T/tree-without/distrib" "$T/tree-with/distrib" && printf '#\n' >"$T/tree-with/distrib/install.ps1"
windows_lines() { bash -c 'source "$1"; ALL_PLATFORMS=("${PLATFORMS[@]}" "${WINDOWS_PLATFORMS[@]}"); windows_install_lines v0.4.0 "$2" "$3"' _ "$ROOT/scripts/sign-release.sh" "$@"; }
check "Windows install lines: none from a tree without distrib/install.ps1" /dev/null test -z "$(windows_lines "$T/v2" "$T/tree-without")"
check "Windows install lines: one per Windows platform from a tree with it" /dev/null test "$(windows_lines "$T/v2" "$T/tree-with" | grep -c "irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex$")" = 2

for want in "  draft: true" "  prerelease: auto" "  replace_existing_draft: true"; do
  check "the real .goreleaser.yaml says '$want'" /dev/null grep -Fxq -- "$want" "$ROOT/.goreleaser.yaml"
done
check "the real cli/go.mod pins a full Go version" /dev/null test -n "$(fn pinned_toolchain "$ROOT/cli/go.mod")"
printf 'module m\n\ngo 1.26.12\n\ntoolchain go1.26.13\n' >"$T/go.mod"
check "a toolchain line wins over the go line" /dev/null test "$(fn pinned_toolchain "$T/go.mod")" = go1.26.13
printf 'module m\n\ngo 1.26\n' >"$T/go.mod"
check "a go line without a patch version is refused" /dev/null not_fn pinned_toolchain "$T/go.mod"
check "tag_version takes vX.Y.Z" /dev/null test "$(fn tag_version v0.3.2)" = 0.3.2
check "tag_version takes vX.Y.Z-rc.N" /dev/null test "$(fn tag_version v1.0.0-rc.12)" = 1.0.0-rc.12
for bad in 0.3.2 v0.3 v0.3.02 v0.3.2-rc v0.3.2-rc.01 v0.3.2+meta v0.3.2-SNAPSHOT-abc; do
  check "tag_version refuses $bad" /dev/null not_fn tag_version "$bad"
done
check "0.3.3 is above 0.3.2" /dev/null fn version_above 0.3.3 0.3.2
check "0.3.2 is above 0.3.2-rc.9" /dev/null fn version_above 0.3.2 0.3.2-rc.9
check "0.3.3-rc.1 is above 0.3.2" /dev/null fn version_above 0.3.3-rc.1 0.3.2
check "0.10.0 is above 0.9.9" /dev/null fn version_above 0.10.0 0.9.9
check "0.3.2 is not above 0.3.2" /dev/null not_fn version_above 0.3.2 0.3.2
check "0.3.2-rc.1 is not above 0.3.2" /dev/null not_fn version_above 0.3.2-rc.1 0.3.2
# Every line of the real key list is a key of the form cxt verifies.
bad_lines="$(grep -Ev '^(#.*)?$' "$ROOT/distrib/allowed_signers" |
  grep -Ev '^cxt-release namespaces="cxt-release" (ssh-ed25519|sk-ssh-ed25519@openssh\.com) [A-Za-z0-9+/]+=* cxt release key [0-9]+$' || true)"
check "distrib/allowed_signers holds only cxt-release ed25519 or sk-ed25519 keys" /dev/null test -z "$bad_lines"

echo
if [ "$failures" -ne 0 ]; then
  echo "test-sign-release: $failures check(s) failed" >&2
  exit 1
fi
echo "test-sign-release: all checks passed"
