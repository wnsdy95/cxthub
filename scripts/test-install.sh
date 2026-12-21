#!/usr/bin/env bash
# Tests distrib/install without the network: curl is a stub that serves a
# fake release from a temporary directory. The installed "cxt" is a small
# shell program that prints its version.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
T="$(mktemp -d "${TMPDIR:-/tmp}/cxt-test-install.XXXXXX")"
T="$(cd "$T" && pwd -P)"
trap 'rm -rf "$T"' EXIT

failures=0
pass() { printf 'ok   %s\n' "$1"; }
fail() {
  printf 'FAIL %s\n' "$1" >&2
  if [ -n "${2:-}" ] && [ -f "$2" ]; then sed 's/^/     | /' "$2" >&2; fi
  failures=$((failures + 1))
}
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum <"$1" | cut -d' ' -f1; else shasum -a 256 <"$1" | cut -d' ' -f1; fi
}

case "$(uname -s)" in Darwin) os=darwin ;; *) os=linux ;; esac
case "$(uname -m)" in arm64 | aarch64) arch=arm64 ;; *) arch=amd64 ;; esac
asset="cxt_${os}_${arch}.tar.gz"
export COPYFILE_DISABLE=1

# A fake release: the archive, and checksums.txt that matches it.
mkdir -p "$T/release/stage" "$T/bin"
printf '#!/bin/sh\n[ "$1" = --version ] && echo "cxt 0.3.1"\nexit 0\n' >"$T/release/stage/cxt"
chmod 0755 "$T/release/stage/cxt"
tar -czf "$T/release/$asset" -C "$T/release/stage" cxt
printf '%s  %s\n' "$(sha256 "$T/release/$asset")" "$asset" >"$T/release/checksums.txt"
program_sha="$(sha256 "$T/release/stage/cxt")"

# curl -fsSL -o FILE URL: serves the file named by the URL's last part, and
# logs the URL.
cat >"$T/bin/curl" <<'STUB'
#!/bin/sh
out="" url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift ;;
    -*) ;;
    *) url="$1" ;;
  esac
  shift
done
printf '%s\n' "$url" >>"$CURL_LOG"
cp "$RELEASE_DIR/${url##*/}" "$out"
STUB
chmod 0755 "$T/bin/curl"

# run NAME ENV...: runs the install script into a fresh folder.
run() {
  local name="$1"
  shift
  RUN="$T/run/$name"
  mkdir -p "$RUN/home" "$RUN/dir"
  : >"$RUN/curl.log"
  status=0
  env -i PATH="$T/bin:/usr/bin:/bin" HOME="$RUN/home" SHELL=/bin/sh CURL_LOG="$RUN/curl.log" RELEASE_DIR="$T/release" \
    CXT_INSTALL_DIR="$RUN/dir" "$@" sh "$ROOT/distrib/install" >"$RUN/out" 2>&1 </dev/null || status=$?
}
installed() { [ -x "$RUN/dir/cxt" ]; }

run plain
if [ "$status" = 0 ] && installed; then pass "installs without CXT_SHA256"; else fail "installs without CXT_SHA256" "$RUN/out"; fi
if grep -Fq "/releases/latest/download/$asset" "$RUN/curl.log"; then pass "downloads the latest release"; else fail "downloads the latest release" "$RUN/curl.log"; fi

run pinned CXT_VERSION=v0.3.1 CXT_SHA256="$program_sha"
if [ "$status" = 0 ] && installed && grep -Fq "sha256 is CXT_SHA256" "$RUN/out"; then pass "installs a program whose sha256 is CXT_SHA256"; else fail "installs a program whose sha256 is CXT_SHA256" "$RUN/out"; fi
if grep -Fq "/releases/download/v0.3.1/$asset" "$RUN/curl.log" && ! grep -Fq latest "$RUN/curl.log"; then pass "CXT_VERSION pins the tag"; else fail "CXT_VERSION pins the tag" "$RUN/curl.log"; fi

# CXT_INSTALL_DIR may name a folder that does not exist yet: it is created.
run missing-dir CXT_INSTALL_DIR="$T/run/missing-dir/not/yet/there"
if [ "$status" = 0 ] && [ -x "$T/run/missing-dir/not/yet/there/cxt" ] && grep -Fq "Installed: $T/run/missing-dir/not/yet/there/cxt" "$RUN/out"; then
  pass "creates a CXT_INSTALL_DIR that does not exist"
else
  fail "creates a CXT_INSTALL_DIR that does not exist" "$RUN/out"
fi

other="$(printf '%064d' 0)"
run other CXT_VERSION=v0.3.1 CXT_SHA256="$other"
if [ "$status" = 1 ] && ! installed && grep -Fq "not CXT_SHA256 $other. Nothing was installed." "$RUN/out"; then
  pass "refuses a program whose sha256 is not CXT_SHA256"
else
  fail "refuses a program whose sha256 is not CXT_SHA256" "$RUN/out"
fi

for bad in "$(printf '%s' "$program_sha" | tr 'a-f' 'A-F')" "${program_sha%?}" "${program_sha}0" "not-a-sha"; do
  run malformed CXT_SHA256="$bad"
  if [ "$status" = 1 ] && ! installed && [ ! -s "$RUN/curl.log" ] && grep -Fq "CXT_SHA256 must be" "$RUN/out"; then
    pass "refuses CXT_SHA256 '$bad' before downloading"
  else
    fail "refuses CXT_SHA256 '$bad' before downloading" "$RUN/out"
  fi
done

# Git Bash on Windows: the script points to install.ps1 and downloads
# nothing.
mkdir -p "$T/windows-bin"
printf '#!/bin/sh\n[ "$1" = -s ] && echo MINGW64_NT-10.0-19045 && exit 0\necho x86_64\n' >"$T/windows-bin/uname"
chmod 0755 "$T/windows-bin/uname"
RUN="$T/run/windows"
mkdir -p "$RUN/home" "$RUN/dir"
: >"$RUN/curl.log"
status=0
env -i PATH="$T/windows-bin:$T/bin:/usr/bin:/bin" HOME="$RUN/home" SHELL=/bin/sh CURL_LOG="$RUN/curl.log" RELEASE_DIR="$T/release" \
  CXT_INSTALL_DIR="$RUN/dir" sh "$ROOT/distrib/install" >"$RUN/out" 2>&1 </dev/null || status=$?
if [ "$status" = 1 ] && ! installed && [ ! -s "$RUN/curl.log" ] &&
  grep -Fq "irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex" "$RUN/out"; then
  pass "on Windows, points to install.ps1 and downloads nothing"
else
  fail "on Windows, points to install.ps1 and downloads nothing" "$RUN/out"
fi

# install.ps1 verifies a release against the release keys it holds, which
# must be those of distrib/allowed_signers.
grep -v -e '^#' -e '^$' "$ROOT/distrib/allowed_signers" >"$T/signers.listed"
awk '/^function Get-CxtReleaseSigners/ { f = 1; next } f && /^[ \t]*@'"'"'$/ { s = 1; next } s && /^'"'"'@$/ { exit } s { print }' \
  "$ROOT/distrib/install.ps1" | tr -d '\r' >"$T/signers.embedded"
if [ -s "$T/signers.listed" ] && cmp -s "$T/signers.listed" "$T/signers.embedded"; then
  pass "install.ps1 trusts the keys of distrib/allowed_signers"
else
  diff "$T/signers.listed" "$T/signers.embedded" >"$T/signers.diff" 2>&1 || true
  fail "install.ps1 trusts the keys of distrib/allowed_signers" "$T/signers.diff"
fi

echo
if [ "$failures" -ne 0 ]; then
  echo "test-install: $failures check(s) failed" >&2
  exit 1
fi
echo "test-install: all checks passed"
