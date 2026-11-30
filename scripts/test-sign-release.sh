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

for tool in git ssh-keygen tar cmp; do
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
  version) [ "${2:-}" = -m ] && { printf '%s: go1.26.11 (stub)\n' "$3"; sed -n 2p "$3"; } ;;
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
# prints them) and tag objects from $GH_STATE/tags/<tag>; logs each call to
# $GH_STATE/calls.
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
    printf 'draft %s\n' "$(cat "$dir/draft")"
    for asset in "$dir/assets"/*; do [ -e "$asset" ] && printf 'asset %s\n' "${asset##*/}"; done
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
REPO_DIR="$T/repo"
git init -q "$REPO_DIR"
(
  cd "$REPO_DIR"
  mkdir -p cli/cmd/cxt scripts distrib
  printf 'module github.com/wnsdy95/cxthub-cli\n\ngo 1.26.11\n' >cli/go.mod
  printf 'package main\n\nfunc main() {}\n' >cli/cmd/cxt/main.go
  cp "$ROOT/.goreleaser.yaml" .goreleaser.yaml
  cp "$ROOT/LICENSE" "$ROOT/NOTICE" "$ROOT/THIRD_PARTY_NOTICES.md" .
  cp "$ROOT/cli/LICENSE" cli/LICENSE
  cp "$ROOT/scripts/sign-release.sh" scripts/sign-release.sh
  git add -A && git commit -qm A && git tag -s -m "CXTHub v0.3.1" v0.3.1
  { echo "# test keys"; signer_line release1; signer_line release2; } >distrib/allowed_signers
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
  git checkout -q v0.3.3
)
PLATFORMS="darwin_amd64 darwin_arm64 linux_amd64 linux_arm64"

# make_assets VERSION DIR [PLATFORM [LICENSE]]: the goreleaser assets of
# VERSION, built by the go stub as the script builds them; PLATFORM gets a
# different program, and LICENSE, when given, is packaged as the archives'
# LICENSE instead of cli/LICENSE.
make_assets() {
  local version="$1" dir="$2" odd="${3:-}" license="${4:-$REPO_DIR/cli/LICENSE}" platform work
  mkdir -p "$dir"
  for platform in $PLATFORMS; do
    work="$T/stage/$version/$platform"
    rm -rf "$work" && mkdir -p "$work"
    (cd "$T" && GO_LOG=/dev/null GOOS="${platform%_*}" GOARCH="${platform#*_}" go build "-ldflags=-s -w -X main.version=$version" -o "$work/cxt" ./cmd/cxt)
    if [ "$platform" = "$odd" ]; then printf '# not the same program\n' >>"$work/cxt"; fi
    # As .goreleaser.yaml packages them: the CLI's own license as LICENSE.
    cp "$license" "$work/LICENSE"
    cp "$REPO_DIR/NOTICE" "$REPO_DIR/THIRD_PARTY_NOTICES.md" "$work/"
    tar -czf "$dir/cxt_$platform.tar.gz" -C "$work" cxt LICENSE NOTICE THIRD_PARTY_NOTICES.md
  done
  (cd "$dir" && for platform in $PLATFORMS; do printf '%s  %s\n' "$(sha256 "cxt_$platform.tar.gz")" "cxt_$platform.tar.gz"; done) >"$dir/checksums.txt"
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
    rm -rf "$T/x" && mkdir -p "$T/x" && tar -xzf "$4/cxt_$platform.tar.gz" -C "$T/x" cxt
    printf 'binary %s  cxt_%s\n' "$(sha256 "$T/x/cxt")" "$platform"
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
no_statement_uploaded() { [ ! -e "$ASSETS/cxt-release.txt" ] && [ ! -e "$ASSETS/cxt-release.txt.sig" ]; }
not_published() { lacks "$GH_STATE/calls" "release edit" && [ "$(cat "$GH_STATE/releases/$1/draft")" = true ]; }
nothing_built() { lacks "$GO_LOG" "go build"; }

# --- 1. a stable release, signed and published -----------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then pass "stable release: signs and publishes"; else fail "stable release: signs and publishes" "$log"; fi
expected_statement 0.3.2 v0.3.2 2026-12-02T09:00:00Z "$ASSETS" >"$T/expected"
check "stable release: the statement is exactly the expected bytes" "$log" cmp -s "$T/expected" "$ASSETS/cxt-release.txt"
check "stable release: auto-after is the publish time + 24 h" "$log" contains "$ASSETS/cxt-release.txt" "auto-after 2026-12-02T09:00:00Z"
allowed_at v0.3.2 "$T/allowed-v0.3.2"
check "stable release: the signature verifies with ssh-keygen -Y verify" "$log" verifies "$T/allowed-v0.3.2" "$ASSETS/cxt-release.txt.sig" "$ASSETS/cxt-release.txt"
check "stable release: no bridge signature without --bridge-key" "$log" test ! -e "$ASSETS/cxt-release.txt.bridge.sig"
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
want_builds=""
for platform in $PLATFORMS; do
  goos="${platform%_*}" goarch="${platform#*_}"
  amd64=unset arm64=unset
  if [ "$goarch" = amd64 ]; then amd64=v1; else arm64=v8.0; fi
  want_builds="${want_builds}go build -trimpath -buildvcs=false -ldflags=-s -w -X main.version=0.3.2 -o OUT/$platform/cxt ./cmd/cxt | cwd=cli GOENV=off GOWORK=off GOFLAGS=[] GOTOOLCHAIN=go1.26.11 CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch GOAMD64=$amd64 GOARM64=$arm64 GOEXPERIMENT=unset
"
done
grep '^go build' "$GO_LOG" | sed 's# -o [^ ]*/local/# -o OUT/#' >"$T/builds"
printf '%s' "$want_builds" >"$T/want-builds"
check "stable release: four builds with the pinned toolchain, CGO off, -trimpath, -buildvcs=false and the release ldflags" "$T/builds" cmp -s "$T/want-builds" "$T/builds"
check "stable release: runs only the rebuild, once (cxt version), never a downloaded file" "$CXT_TEST_RUN_LOG" \
  test "$(wc -l <"$CXT_TEST_RUN_LOG" | tr -d ' ')" = 1 -a -n "$(grep '/local/[a-z]*_[a-z0-9]*/cxt$' "$CXT_TEST_RUN_LOG" || true)"
check "stable release: the worktree is removed" "$log" test "$(git -C "$REPO_DIR" worktree list | wc -l | tr -d ' ')" = 1

# --- 2. --urgent ---------------------------------------------------------
new_state v0.3.2 0.3.2 v0.3.1
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --urgent --key "$T/keys/release1"; then pass "--urgent: signs and publishes"; else fail "--urgent: signs and publishes" "$log"; fi
expected_statement 0.3.2 v0.3.2 2026-12-01T09:00:00Z "$ASSETS" >"$T/expected"
check "--urgent: auto-after is the publish time, the rest unchanged" "$log" cmp -s "$T/expected" "$ASSETS/cxt-release.txt"

# --- 3. a program that differs from the rebuild ---------------------------
new_state v0.3.2 0.3.2 v0.3.1 linux_arm64
log="$GH_STATE/out"
if run_sign "$log" v0.3.2 --key "$T/keys/release1"; then fail "binary mismatch: refused" "$log"; else pass "binary mismatch: refused"; fi
check "binary mismatch: names the platform" "$log" contains "$log" "linux_arm64: DIFFERENT"
check "binary mismatch: prints go version -m of both" "$log" test "$(grep -c 'go1.26.11 (stub)' "$log")" = 2
check "binary mismatch: says not to sign" "$log" contains "$log" "the rebuild does not match the draft for: linux_arm64. Do not sign"
check "binary mismatch: nothing uploaded" "$log" no_statement_uploaded
check "binary mismatch: not published" "$log" not_published v0.3.2
check "binary mismatch: no downloaded file was run" "$CXT_TEST_RUN_LOG" test ! -s "$CXT_TEST_RUN_LOG"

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
kept="$(sed -n 's/^Dry run: the statement and its signature(s) by a throwaway key, which no cxt accepts, are in \(.*\)\. Nothing was uploaded or published\.$/\1/p' "$log")"
check "--dry-run: keeps a statement that verifies with the throwaway key" "$log" verifies "$kept/allowed_signers" "$kept/cxt-release.txt.sig" "$kept/cxt-release.txt"
# A statement the release key signed would be a release statement for good,
# which anyone able to publish a release could publish: a dry run never signs
# with the release keys.
for sig in cxt-release.txt.sig cxt-release.txt.bridge.sig; do
  check "--dry-run: $sig is not by a release key" "$log" bash -c '[ -f "$2/$3" ] && ! ssh-keygen -Y verify -f "$1" -I cxt-release -n cxt-release -s "$2/$3" <"$2/cxt-release.txt" >/dev/null 2>&1' _ "$T/allowed-v0.3.2" "$kept" "$sig"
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
check "--check-reproducible: says so" "$log" contains "$log" "is byte-identical to $T/dist-same for all four platforms"
log="$T/check-odd.out"
if (cd "$REPO_DIR" && bash scripts/sign-release.sh --check-reproducible "$T/dist-odd" 0.3.4-SNAPSHOT-abc1234) >"$log" 2>&1; then
  fail "--check-reproducible: refuses a different program" "$log"
else
  pass "--check-reproducible: refuses a different program"
fi
check "--check-reproducible: names the platform" "$log" contains "$log" "darwin_arm64: DIFFERENT"
check "--check-reproducible: runs nothing" "$CXT_TEST_RUN_LOG" test ! -s "$CXT_TEST_RUN_LOG"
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
for want in "  draft: true" "  prerelease: auto" "  replace_existing_draft: true"; do
  check "the real .goreleaser.yaml says '$want'" /dev/null grep -Fxq -- "$want" "$ROOT/.goreleaser.yaml"
done
check "the real cli/go.mod pins a full Go version" /dev/null test -n "$(fn pinned_toolchain "$ROOT/cli/go.mod")"
printf 'module m\n\ngo 1.26.11\n\ntoolchain go1.26.12\n' >"$T/go.mod"
check "a toolchain line wins over the go line" /dev/null test "$(fn pinned_toolchain "$T/go.mod")" = go1.26.12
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
