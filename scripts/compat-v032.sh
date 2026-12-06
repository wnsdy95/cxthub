#!/usr/bin/env bash
# Prove that computers running cxt 0.3.2 install the next release, and that
# the release they install installs the one after it, each started the way
# such a computer starts it. Runnable on any Linux computer and in CI (the
# v032-accepts-snapshot job):
#
#   scripts/compat-v032.sh [--source DIR] [--version X.Y.Z] [--keep]
#
# Every computer that installed v0.3.2 updates itself with 0.3.2's own code,
# so every later release must stay installable by it, and each release it
# installs must itself install the next one: one broken updater strands
# every computer that installed it. This script runs the real programs, as
# release builds, against a release served from a local fake GitHub:
#
#   1. it builds cxt from tag v0.3.2 (commit b0f41df) with the release
#      flags, checks that the build is byte-identical to the program v0.3.2
#      published (by its signed statement, cli/internal/domain/testdata/v0.3.2),
#      then builds it again with only release_signers.pub changed to a
#      throwaway key;
#   2. it builds release N and release N+1 from DIR (default: this working
#      tree) as scripts/sign-release.sh rebuilds a release, which the
#      release-reproducibility jobs show is byte for byte what the Release
#      workflow's goreleaser builds, with the same throwaway key. It does not
#      run goreleaser: it refuses unless the builds and archives sections of
#      DIR's .goreleaser.yaml are the ones it repeats, and packs the four
#      cxt_<platform>.tar.gz archives and the Windows cxt_windows_<arch>.zip
#      archives with the names and files that section gives them, checked by
#      sign-release.sh's own check of a draft's archives. It writes
#      checksums.txt, cxt-release.txt and cxt-release-2.txt with
#      sign-release.sh's write_statement and write_statement_v2, each signed
#      with the throwaway key, their auto-after two days ago. Every asset a
#      release publishes is served, Windows ones included, and the check
#      fails if a cxt asks for one besides what it installs from;
#   3. it serves them from scripts/compat/fakegh.go, a fake github.com behind
#      HTTPS_PROXY, and runs two computers, each with a home folder of its
#      own. No update check is started by hand: each is started by what
#      starts it on a computer, and the step waits until what that started
#      in the background has ended.
#        Computer A, where nobody runs a cxt command and the collector that
#        hooks wake checks once a day (`cxt git-hook segment-collect`, each
#        run in its own scratch repository that 0.3.2's `cxt init` set up):
#          hop 1: 0.3.2 `cxt update auto on`; 0.3.2's collector installs N;
#          hop 2: a day passes; N's collector finds N up to date, on the
#                 state 0.3.2's automatic install left (its notice not yet
#                 shown); N+1 is published; a day passes; N's collector
#                 installs N+1.
#        Computer B, where no collector runs and a command a person runs
#        starts the check in the background once it is due (`cxt remote`):
#          hop 1: 0.3.2 `cxt update auto on`; 0.3.2's next command starts
#                 the check that installs N; N's `cxt update --undo` puts
#                 0.3.2 back; 0.3.2's `cxt update` installs N again;
#          hop 2: N+1 is published; two days pass; N's command starts the
#                 check that installs N+1; N+1's `cxt update --undo` puts N
#                 back; N's `cxt update` installs N+1; N+1's
#                 `cxt update --check` reads the result.
#      Each install runs that cxt's own checks: the signature, both sha256s
#      and the smoke test of the new program, then the swap. After each
#      step the file is checked to be exactly the program expected, and
#      each automatic step to have run an update check.
#
# N defaults to the patch after the highest stable tag of this clone, and
# N+1 to the patch after N; --version sets N. The programs never trust a
# real release key and are deleted at the end (--keep keeps them and says
# where). The release private keys are never needed.
#
#   --source DIR       the tree to build N and N+1 from: a checkout, or a
#                      folder with cli/, NOTICE, THIRD_PARTY_NOTICES.md and
#                      .goreleaser.yaml (scripts/test-compat-v032.sh passes
#                      broken copies)
#   --version X.Y.Z    release N; it must be above 0.3.2
#   --keep             keep the scratch folder
#
# CXT_COMPAT_GOCACHE=DIR shares a Go build cache between runs (CI and
# scripts/test-compat-v032.sh set it); otherwise every run starts a fresh
# one. Needs Linux (Go reads SSL_CERT_FILE only there, and the wait for
# background work reads /proc), a user other than root (cxt never updates
# itself automatically as root), bash, git (with the v0.3.2 tag), go, tar,
# unzip, ssh-keygen, sha256sum and python3. Network: only what Go needs to build
# (the pinned toolchain, from the Go module proxy).
set -euo pipefail

COMPAT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# The commit of tag v0.3.2, the code 0.3.2 computers run.
V032_COMMIT=b0f41df3fa4b81c493a127a7801aa55976b5cafc
V032_VERSION=0.3.2
V032_DATA="$COMPAT_ROOT/cli/internal/domain/testdata/v0.3.2"
SIGNERS_FILE=cli/internal/adapters/selfupdate/release_signers.pub
# The server of computer A's repositories: an address where nothing
# answers. The collector has nothing to upload there; its update step runs
# after its uploads whether they worked or not.
NO_SERVER=http://127.0.0.1:9
# How long what a step started in the background may run: more than the
# five minutes that bound the collector's update step and the check a
# command starts, and the collector's pause before a run.
BACKGROUND_SECONDS=400

# The archives section of .goreleaser.yaml that make_release packs, without
# comments and blank lines. v0.3.2 downloads cxt_<os>_<arch>.tar.gz for its
# platform and installs the one regular file named exactly cxt at its top
# (b0f41df cli/internal/adapters/selfupdate/archive.go), so the name, the
# format and where the program lies in it must not change. The second entry
# packs the Windows programs, which 0.3.2 never asks for.
EXPECTED_ARCHIVES_SECTION='  - ids: [cxt]
    formats: [tar.gz]
    name_template: "cxt_{{ .Os }}_{{ .Arch }}"
    builds_info:
      mode: 0755
      mtime: "{{ .CommitDate }}"
    files:
      - src: cli/LICENSE
        strip_parent: true
        info:
          mode: 0644
          mtime: "{{ .CommitDate }}"
      - src: NOTICE
        info:
          mode: 0644
          mtime: "{{ .CommitDate }}"
      - src: THIRD_PARTY_NOTICES.md
        info:
          mode: 0644
          mtime: "{{ .CommitDate }}"
  - id: cxt-windows
    ids: [cxt-windows]
    formats: [zip]
    name_template: "cxt_{{ .Os }}_{{ .Arch }}"
    builds_info:
      mode: 0755
      mtime: "{{ .CommitDate }}"
    files:
      - src: cli/LICENSE
        strip_parent: true
        info:
          mode: 0644
          mtime: "{{ .CommitDate }}"
      - src: NOTICE
        info:
          mode: 0644
          mtime: "{{ .CommitDate }}"
      - src: THIRD_PARTY_NOTICES.md
        info:
          mode: 0644
          mtime: "{{ .CommitDate }}"'

# shellcheck source=sign-release.sh
source "$COMPAT_ROOT/scripts/sign-release.sh"

# sign-release.sh's helpers end with die; here it says which check failed.
die() {
  printf 'compat-v032: %s\n' "$*" >&2
  exit 1
}
compat_usage_error() {
  printf 'compat-v032: %s\n' "$*" >&2
  printf 'usage: scripts/compat-v032.sh [--source DIR] [--version X.Y.Z] [--keep]\n' >&2
  exit 2
}
pass() { printf 'PASS %s\n' "$*" >&2; }

# A failed step: what it printed, the update state, what the fake GitHub
# was asked, then FAIL and the reason.
fail_step() {
  local what="$1" log="${2:-}"
  if [ -n "$log" ] && [ -s "$log" ]; then
    say "--- what cxt printed:"
    sed 's/^/    /' "$log" >&2
  fi
  if [ -n "${C:-}" ] && [ -f "$C/home/.cxt/update/update.json" ]; then
    say "--- ~/.cxt/update/update.json:"
    sed 's/^/    /' "$C/home/.cxt/update/update.json" >&2
    say ""
  fi
  if [ -n "${T:-}" ] && [ -s "$T/requests.log" ]; then
    say "--- the last requests to the fake GitHub:"
    tail -n 12 "$T/requests.log" | sed 's/^/    /' >&2
  fi
  printf 'FAIL %s\n' "$what" >&2
  exit 1
}

compat_cleanup() {
  local status=$?
  if [ -n "${T:-}" ] && [ -d "$T" ]; then
    # What a cxt of these computers started in the background, when a step
    # failed while it ran.
    stop_background
  fi
  if [ -n "${FAKEGH_PID:-}" ]; then
    kill "$FAKEGH_PID" 2>/dev/null || true
    wait "$FAKEGH_PID" 2>/dev/null || true
  fi
  if [ -n "${T:-}" ] && [ -d "$T" ]; then
    if [ "$KEEP" = true ]; then
      say "kept: $T"
    else
      chmod -R u+w "$T" 2>/dev/null || true
      rm -rf "$T"
    fi
  fi
  return "$status"
}

# copy_source SRC DEST copies what a release is built from: cli/, NOTICE,
# THIRD_PARTY_NOTICES.md and .goreleaser.yaml. From a Git checkout it takes
# the files Git would commit (tracked, or new and not ignored), as they are
# in the working tree.
copy_source() {
  local src="$1" dest="$2" top="" paths=(cli NOTICE THIRD_PARTY_NOTICES.md .goreleaser.yaml) path
  mkdir -p "$dest"
  top="$(git -C "$src" rev-parse --show-toplevel 2>/dev/null)" || top=""
  if [ -n "$top" ] && [ "$(cd "$top" && pwd -P)" = "$(cd "$src" && pwd -P)" ]; then
    (
      cd "$src"
      git ls-files -z --cached --others --exclude-standard -- "${paths[@]}" |
        while IFS= read -r -d '' path; do
          if [ -f "$path" ] && [ ! -L "$path" ]; then printf '%s\0' "$path"; fi
        done | tar --null -T - -cf -
    ) | tar -xf - -C "$dest"
  else
    for path in "${paths[@]}"; do
      [ -e "$src/$path" ] || die "$src has no $path"
      cp -R "$src/$path" "$dest/"
    done
  fi
}

# goreleaser_section NAME FILE prints the top-level section NAME of a
# goreleaser configuration without comments and blank lines, as
# build_section of sign-release.sh prints the builds section.
goreleaser_section() {
  awk -v start="^$1:[[:space:]]*$" '
    $0 ~ start { inside = 1; next }
    inside && /^[^[:space:]#]/ { inside = 0 }
    inside && !/^[[:space:]]*(#.*)?$/ { print }
  ' "$2"
}

# check_archive_config FILE refuses a .goreleaser.yaml whose archives are
# not the ones make_release packs: its archives would then not be the ones
# this check shows 0.3.2 installs.
check_archive_config() {
  local section
  section="$(goreleaser_section archives "$1")"
  if [ "$section" != "$EXPECTED_ARCHIVES_SECTION" ]; then
    say "The archives section of $1 is:"
    say "$section"
    say "This check packs only these archives:"
    say "$EXPECTED_ARCHIVES_SECTION"
    fail_step "the archives section of .goreleaser.yaml is not the one this check packs, so the check would not test the archives a release publishes. v0.3.2 downloads cxt_<os>_<arch>.tar.gz and installs the one file named cxt at its top: keep that, and change make_release and EXPECTED_ARCHIVES_SECTION in scripts/compat-v032.sh together with .goreleaser.yaml"
  fi
}

# trust_only_throwaway_key TREE makes the cxt of TREE trust only the
# throwaway key.
trust_only_throwaway_key() {
  [ -f "$1/$SIGNERS_FILE" ] || die "$1 has no $SIGNERS_FILE"
  {
    printf '# The throwaway key of scripts/compat-v032.sh; never a release key.\n'
    cat "$T/keys/key.pub"
  } >"$1/$SIGNERS_FILE"
}

# default_version prints the patch after the highest stable tag.
default_version() {
  local tag version best=0.0.0 major minor patch
  while IFS= read -r tag; do
    version="$(tag_version "$tag")" || continue
    is_rc "$version" && continue
    if version_above "$version" "$best"; then best="$version"; fi
  done < <(git -C "$COMPAT_ROOT" tag -l 'v*')
  IFS=. read -r major minor patch <<EOF
$best
EOF
  printf '%s.%s.%s\n' "$major" "$minor" "$((patch + 1))"
}

next_patch() {
  local major minor patch
  IFS=. read -r major minor patch <<EOF
$1
EOF
  printf '%s.%s.%s\n' "$major" "$minor" "$((patch + 1))"
}

# make_release SRC LOCAL VERSION OUT packs LOCAL/<platform>/cxt (cxt.exe on
# Windows) with the files of SRC into OUT with the names and files the
# archives section gives them (check_archive_config), and writes
# checksums.txt and the two signed statements.
make_release() {
  local src="$1" local_dir="$2" version="$3" out="$4" platform stage name program archive
  mkdir -p "$out"
  for platform in "${ALL_PLATFORMS[@]}"; do
    stage="$T/stage/$version/$platform"
    program="$(program_name "$platform")"
    archive="$(archive_name "$platform")"
    mkdir -p "$stage"
    cp "$local_dir/$platform/$program" "$stage/$program"
    chmod 0755 "$stage/$program"
    for name in "${ARCHIVE_EXTRA_FILES[@]}"; do
      cp "$(archive_source "$src" "$name")" "$stage/$name"
      chmod 0644 "$stage/$name"
    done
    if is_windows "$platform"; then
      # A zip as goreleaser makes it: the four files at its top, deflated,
      # with their Unix modes.
      python3 -I -c '
import os, sys, zipfile
stage, out, names = sys.argv[1], sys.argv[2], sys.argv[3:]
with zipfile.ZipFile(out, "w") as archive:
    for name in names:
        info = zipfile.ZipInfo(name, (2026, 1, 1, 0, 0, 0))
        info.create_system = 3
        info.external_attr = (os.stat(os.path.join(stage, name)).st_mode & 0xFFFF) << 16
        info.compress_type = zipfile.ZIP_DEFLATED
        with open(os.path.join(stage, name), "rb") as f:
            archive.writestr(info, f.read())
' "$stage" "$out/$archive" "$program" "${ARCHIVE_EXTRA_FILES[@]}" || die "cannot pack $archive"
    else
      tar -czf "$out/$archive" -C "$stage" "$program" "${ARCHIVE_EXTRA_FILES[@]}"
    fi
    # The owner's check of the draft accepts it.
    extract_archive "$out/$archive" "$T/check/$version/$platform"
  done
  (cd "$out" && for platform in "${ALL_PLATFORMS[@]}"; do printf '%s  %s\n' "$(sha256_of "$(archive_name "$platform")")" "$(archive_name "$platform")"; done) >"$out/checksums.txt"
  check_checksums "$out"
  write_statement "$version" "v$version" "$AUTO_AFTER" "$out" "$local_dir" "$out/cxt-release.txt"
  write_statement_v2 "$version" "v$version" "$AUTO_AFTER" "$out" "$local_dir" "$out/cxt-release-2.txt"
  statements_agree "$out/cxt-release.txt" "$out/cxt-release-2.txt"
  for name in cxt-release.txt cxt-release-2.txt; do
    (sign_statement "$T/keys/key" "$out/$name" "$out/$name.sig") 2>"$T/logs/sign-$version.log" ||
      die "cannot sign $name of $version with the throwaway key: $(cat "$T/logs/sign-$version.log")"
    verify_signature "$T/keys/allowed_signers" "$out/$name.sig" "$out/$name" >/dev/null 2>&1 ||
      die "the throwaway signature of $name of $version does not verify: $VERIFY_OUTPUT"
  done
}

# publish VERSION makes release VERSION the latest on the fake GitHub.
publish() { printf 'v%s\n' "$1" >"$T/site/latest"; }

# computer NAME starts computer NAME, the one the next steps run on: a home
# folder, a working folder and bin/cxt of its own, with 0.3.2 installed.
# COMPUTER_ENV is what else its environment holds.
computer() {
  C="$T/computer-$1"
  mkdir -p "$C/bin" "$C/home" "$C/work"
  install -m 0755 "$T/programs/v032" "$C/bin/cxt"
}

# run_cxt_in DIR LOG ARGS... runs this computer's cxt in DIR as the
# computer would: a clean environment, its home folder, and GitHub reached
# only through fakegh.
run_cxt_in() {
  local dir="$1" log="$2"
  shift 2
  (cd "$dir" && env -i PATH="$RUN_PATH" HOME="$C/home" TMPDIR="$T/tmp" LANG=C ${COMPUTER_ENV[@]+"${COMPUTER_ENV[@]}"} \
    HTTPS_PROXY="http://$FAKEGH_ADDR" SSL_CERT_FILE="$T/ca.pem" "$C/bin/cxt" "$@" </dev/null) >"$log" 2>&1
}

# run_cxt LOG ARGS... runs this computer's cxt in its working folder, which
# is not a repository.
run_cxt() {
  local log="$1"
  shift
  run_cxt_in "$C/work" "$log" "$@"
}

# setup_repository DIR makes DIR a Git repository that 0.3.2's `cxt init`
# set up, as on a computer where cxt was set up before it updated itself.
# The command runs with a home folder of its own and automatic updates off,
# so that it leaves this computer's update state alone, and installs no Git
# hooks: only the steps here start the collector.
setup_repository() {
  local dir="$1" log="$T/logs/setup-${1##*/}.log"
  mkdir -p "$dir" "$T/setup-home"
  (cd "$dir" && env -i PATH="$RUN_PATH" HOME="$T/setup-home" LANG=C git init -q . &&
    env -i PATH="$RUN_PATH" HOME="$T/setup-home" TMPDIR="$T/tmp" LANG=C CXT_AUTO_UPDATE=off \
      "$T/programs/v032" init --no-hooks </dev/null) >"$log" 2>&1 ||
    die "cannot set up $dir with 0.3.2's cxt init: $(cat "$log")"
  [ -f "$dir/.cxt/HEAD" ] || die "0.3.2's cxt init made no $dir/.cxt/HEAD: $(cat "$log")"
}

# background_cxt reports whether a program that this computer's bin/cxt
# started by itself still runs: the check a command started, or the
# collector an install woke. Each is bin/cxt started again by its path.
background_cxt() {
  local f argv0
  for f in /proc/[0-9]*/cmdline; do
    argv0=""
    { IFS= read -r -d '' argv0 <"$f"; } 2>/dev/null || true
    [ "$argv0" = "$C/bin/cxt" ] && return 0
  done
  return 1
}

# wait_for_background LABEL LOG waits until nothing started by this
# computer's cxt runs any more.
wait_for_background() {
  local deadline=$((SECONDS + BACKGROUND_SECONDS))
  while background_cxt; do
    [ "$SECONDS" -lt "$deadline" ] ||
      fail_step "$1: what cxt started in the background still runs after $BACKGROUND_SECONDS seconds" "${2:-}"
    sleep 0.2
  done
}

# stop_background stops what a cxt of any computer here started in the
# background.
stop_background() {
  local f argv0 pid
  for f in /proc/[0-9]*/cmdline; do
    argv0=""
    { IFS= read -r -d '' argv0 <"$f"; } 2>/dev/null || true
    case "$argv0" in
      "$T"/computer-*/bin/cxt)
        pid="${f#/proc/}"
        kill "${pid%/cmdline}" 2>/dev/null || true
        ;;
    esac
  done
}

# installed_is LABEL VERSION PROGRAM: the file at bin/cxt is PROGRAM and
# says it is VERSION.
installed_is() {
  local what="$1" version="$2" program="$3" log="$T/logs/version.log" printed
  if ! cmp -s "$C/bin/cxt" "$program"; then
    fail_step "$what: $C/bin/cxt is not the program of $version (sha256 $(sha256_of "$C/bin/cxt"), want $(sha256_of "$program"))" "${4:-}"
  fi
  run_cxt "$log" version || fail_step "$what: cxt version failed" "$log"
  printed="$(cat "$log")"
  [ "$printed" = "cxt $version" ] || fail_step "$what: cxt version printed '$printed', not 'cxt $version'" "$log"
}

# last_outcome prints how the last update check ended, as update.json keeps
# it; last_check when it began.
last_outcome() {
  python3 -I -c '
import json, sys
try:
    state = json.load(open(sys.argv[1]))
except (OSError, ValueError):
    print("none")
else:
    print(state.get("last_outcome") or "none", state.get("last_reason") or "")' "$C/home/.cxt/update/update.json"
}
last_check() {
  python3 -I -c '
import json, sys
try:
    print(json.load(open(sys.argv[1])).get("last_check") or "never")
except (OSError, ValueError, AttributeError):
    print("never")' "$C/home/.cxt/update/update.json"
}

# checked_since EPOCH reports whether the last update check began at EPOCH
# or later (update.json keeps whole seconds).
checked_since() {
  python3 -I -c '
import datetime, json, sys
try:
    last = json.load(open(sys.argv[1]))["last_check"]
    when = datetime.datetime.fromisoformat(last.replace("Z", "+00:00"))
except (OSError, ValueError, KeyError, TypeError, AttributeError):
    sys.exit(1)
sys.exit(0 if when.timestamp() >= int(sys.argv[2]) - 1 else 1)' "$C/home/.cxt/update/update.json" "$1"
}

# time_passes HOURS moves the last check HOURS back and the next one
# HOURS - 24 back, as that long without a check would; nothing else in
# update.json changes.
time_passes() {
  python3 -I -c '
import datetime, json, sys
path, hours = sys.argv[1], int(sys.argv[2])
state = json.load(open(path))
now = datetime.datetime.now(datetime.timezone.utc).replace(microsecond=0)
fmt = lambda t: t.strftime("%Y-%m-%dT%H:%M:%SZ")
state["last_check"] = fmt(now - datetime.timedelta(hours=hours))
state["next_check"] = fmt(now - datetime.timedelta(hours=hours - 24))
open(path, "w").write(json.dumps(state, indent=2) + "\n")' "$C/home/.cxt/update/update.json" "$1"
}

# step_ok N LABEL ARGS... runs this computer's cxt, its output in
# logs/N.log; a nonzero exit fails the step.
step_ok() {
  local n="$1" what="$2" log="$T/logs/$1.log"
  shift 2
  run_cxt "$log" "$@" || fail_step "$what: cxt $* exited with status $?" "$log"
  LAST_LOG="$log"
}

# automatic_step N LABEL OUTCOME VERSION PROGRAM DIR ARGS... runs this
# computer's cxt in DIR with ARGS, which start an update check as on a
# computer, and waits until what it started in the background has ended.
# An update check must have run meanwhile and ended with OUTCOME, and
# PROGRAM, of VERSION, must be at bin/cxt.
automatic_step() {
  local n="$1" what="$2" want="$3" version="$4" program="$5" dir="$6" start outcome
  shift 6
  LAST_LOG="$T/logs/$n.log"
  start="$(now_epoch)"
  run_cxt_in "$dir" "$LAST_LOG" "$@" || fail_step "$what: cxt $* exited with status $?" "$LAST_LOG"
  wait_for_background "$what" "$LAST_LOG"
  checked_since "$start" ||
    fail_step "$what: no update check ran; the last one began $(last_check) and ended with: $(last_outcome)" "$LAST_LOG"
  outcome="$(last_outcome)"
  case "$outcome" in
    "$want "*) ;;
    *) fail_step "$what: the automatic update check ended with: $outcome" "$LAST_LOG" ;;
  esac
  installed_is "$what" "$version" "$program" "$LAST_LOG"
}

compat_main() {
  SOURCE="$COMPAT_ROOT" VERSION_N="" KEEP=false T="" C="" FAKEGH_PID="" COMPUTER_ENV=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --source | --version)
        [ $# -ge 2 ] && [ -n "$2" ] || compat_usage_error "$1 takes a value"
        if [ "$1" = --source ]; then SOURCE="$2"; else VERSION_N="$2"; fi
        shift
        ;;
      --keep) KEEP=true ;;
      -h | --help)
        sed -n '2,/^set -euo pipefail$/{/^set -euo/d;s/^# \{0,1\}//;p;}' "${BASH_SOURCE[0]}" >&2
        return 0
        ;;
      *) compat_usage_error "unknown argument $1" ;;
    esac
    shift
  done

  [ "$(uname -s)" = Linux ] ||
    die "this runs on Linux only: Go reads SSL_CERT_FILE only there, so elsewhere cxt would not trust the fake GitHub without a change to the system's trusted certificates"
  if [ "$(id -u)" = 0 ]; then
    die "do not run this as root: cxt never updates itself automatically as root, so the automatic path cannot be checked. In a container that has only root: unshare --user --map-user=1000 --map-group=1000 bash scripts/compat-v032.sh"
  fi
  require_tools git go tar unzip cmp ssh-keygen python3
  SOURCE="$(cd "$SOURCE" && pwd -P)" || die "$SOURCE is not a folder"

  # The v0.3.2 that computers run: the tag, its commit, and the published
  # program it builds.
  local tagged
  tagged="$(git -C "$COMPAT_ROOT" rev-parse -q --verify "refs/tags/v$V032_VERSION^{commit}" 2>/dev/null)" ||
    die "this clone has no tag v$V032_VERSION; fetch it with: git fetch origin tag v$V032_VERSION"
  [ "$tagged" = "$V032_COMMIT" ] || die "tag v$V032_VERSION names $tagged, not $V032_COMMIT, the commit v0.3.2 computers run"
  for name in release_statement.go release_version.go; do
    git -C "$COMPAT_ROOT" show "$V032_COMMIT:cli/internal/domain/$name" | cmp -s - "$V032_DATA/$name.txt" ||
      die "cli/internal/domain/testdata/v0.3.2/$name.txt is not $name of v0.3.2; it must stay a copy of the code 0.3.2 computers run"
  done

  T="$(mktemp -d "${TMPDIR:-/tmp}/cxt-compat.XXXXXX")"
  T="$(cd "$T" && pwd -P)"
  trap compat_cleanup EXIT
  trap 'exit 130' INT TERM
  mkdir -p "$T/keys" "$T/tmp" "$T/logs" "$T/site" "$T/programs"
  # sign-release.sh keeps its Go build cache and signing files under WORK.
  WORK="$T"
  if [ -n "${CXT_COMPAT_GOCACHE:-}" ]; then
    mkdir -p "$CXT_COMPAT_GOCACHE"
    ln -s "$(cd "$CXT_COMPAT_GOCACHE" && pwd -P)" "$T/gocache"
  fi
  GO_CACHE="$T/gocache"
  RUN_PATH="$(dirname "$(command -v git)"):/usr/bin:/bin"
  local host
  host="$(host_platform)"

  step "The published v0.3.2"
  git -C "$COMPAT_ROOT" show "$V032_COMMIT:distrib/allowed_signers" >"$T/v032-allowed_signers"
  verify_signature "$T/v032-allowed_signers" "$V032_DATA/cxt-release.txt.sig" "$V032_DATA/cxt-release.txt" ||
    die "testdata/v0.3.2/cxt-release.txt is not the statement v0.3.2's keys signed: $VERIFY_OUTPUT"
  local shipped
  shipped="$(awk -v name="cxt_$host" '$1 == "binary" && $3 == name { print $2 }' "$V032_DATA/cxt-release.txt")"
  [[ "$shipped" =~ ^[0-9a-f]{64}$ ]] || die "the v0.3.2 statement has no program for $host"

  step "Building cxt $V032_VERSION from $V032_COMMIT"
  mkdir -p "$T/v032"
  git -C "$COMPAT_ROOT" archive "$V032_COMMIT" cli | tar -xf - -C "$T/v032"
  TOOLCHAIN="$(pinned_toolchain "$T/v032/cli/go.mod")" || die "v0.3.2's cli/go.mod pins no full Go version"
  mkdir -p "$GO_CACHE"
  release_go "$T/v032/cli" "${host%_*}" "${host#*_}" build -trimpath -buildvcs=false \
    "-ldflags=-s -w -X main.version=$V032_VERSION" -o "$T/programs/v032-published" ./cmd/cxt ||
    die "cannot build v0.3.2"
  [ "$(sha256_of "$T/programs/v032-published")" = "$shipped" ] ||
    die "this build of v0.3.2 for $host has sha256 $(sha256_of "$T/programs/v032-published"), not $shipped, the program v0.3.2 published; it would not test what 0.3.2 computers run"
  pass "the build of v0.3.2 for $host is the published program, sha256 $shipped"
  throwaway_signer "$T/keys" key
  trust_only_throwaway_key "$T/v032"
  release_go "$T/v032/cli" "${host%_*}" "${host#*_}" build -trimpath -buildvcs=false \
    "-ldflags=-s -w -X main.version=$V032_VERSION" -o "$T/programs/v032" ./cmd/cxt ||
    die "cannot build v0.3.2 with the throwaway key"

  VERSION_N="${VERSION_N:-$(default_version)}"
  tag_version "v$VERSION_N" >/dev/null && ! is_rc "$VERSION_N" || compat_usage_error "--version $VERSION_N is not X.Y.Z"
  version_above "$VERSION_N" "$V032_VERSION" || compat_usage_error "release N, $VERSION_N, must be above $V032_VERSION"
  VERSION_N1="$(next_patch "$VERSION_N")"

  step "Building releases $VERSION_N and $VERSION_N1 from $SOURCE"
  copy_source "$SOURCE" "$T/src"
  [ -f "$T/src/.goreleaser.yaml" ] || die "$SOURCE has no .goreleaser.yaml"
  # The rebuild is goreleaser's build only while the build section is the
  # one sign-release.sh repeats, and the archives are goreleaser's only
  # while the archives section is the one make_release packs.
  check_build_config "$T/src/.goreleaser.yaml"
  check_archive_config "$T/src/.goreleaser.yaml"
  trust_only_throwaway_key "$T/src"
  build_release_binaries "$T/src" "$VERSION_N" "$T/local/$VERSION_N"
  build_release_binaries "$T/src" "$VERSION_N1" "$T/local/$VERSION_N1"
  AUTO_AFTER="$(utc_time $(($(now_epoch) - 2 * 86400)))"
  make_release "$T/src" "$T/local/$VERSION_N" "$VERSION_N" "$T/site/v$VERSION_N"
  make_release "$T/src" "$T/local/$VERSION_N1" "$VERSION_N1" "$T/site/v$VERSION_N1"
  pass "releases $VERSION_N and $VERSION_N1: the archives of ${ALL_PLATFORMS[*]}, checksums.txt, cxt-release.txt and cxt-release-2.txt signed, auto-after $AUTO_AFTER"

  step "Starting the fake GitHub"
  release_go "$T" "${host%_*}" "${host#*_}" build -o "$T/programs/fakegh" "$COMPAT_ROOT/scripts/compat/fakegh.go" ||
    die "cannot build scripts/compat/fakegh.go"
  "$T/programs/fakegh" -root "$T/site" -ca "$T/ca.pem" -log "$T/requests.log" >"$T/fakegh.addr" 2>"$T/fakegh.err" &
  FAKEGH_PID=$!
  local i
  for i in $(seq 100); do
    [ -s "$T/fakegh.addr" ] && break
    kill -0 "$FAKEGH_PID" 2>/dev/null || die "fakegh stopped: $(cat "$T/fakegh.err")"
    sleep 0.1
  done
  FAKEGH_ADDR="$(head -n 1 "$T/fakegh.addr")"
  [ -n "$FAKEGH_ADDR" ] || die "fakegh did not start"

  local p032="$T/programs/v032" pn="$T/local/$VERSION_N/$host/cxt" pn1="$T/local/$VERSION_N1/$host/cxt"
  local hop1="hop 1 ($V032_VERSION -> $VERSION_N)" hop2="hop 2 ($VERSION_N -> $VERSION_N1)"

  # Computer A: the state N's automatic install of N+1 starts from is the
  # one 0.3.2's automatic install left, with only time passing in between:
  # no command runs there, which would show and forget its notice.
  step "Computer A: nobody runs a cxt command; the collector checks once a day"
  computer a
  COMPUTER_ENV=("CXT_REMOTE=$NO_SERVER")
  for i in 1 2 3; do setup_repository "$C/repo-$i"; done
  installed_is "computer A" "$V032_VERSION" "$p032"
  publish "$VERSION_N"
  step_ok a1 "$hop1, computer A, 0.3.2 turns automatic updates on" update auto on
  automatic_step a2 "$hop1, computer A, 0.3.2's collector" installed "$VERSION_N" "$pn" \
    "$C/repo-1" git-hook segment-collect
  pass "$hop1, computer A: 0.3.2's collector verified $VERSION_N, ran its smoke test and installed it"
  time_passes 25
  automatic_step a3 "$hop2, computer A, $VERSION_N's collector a day later" up-to-date "$VERSION_N" "$pn" \
    "$C/repo-2" git-hook segment-collect
  pass "$hop2, computer A: a day later $VERSION_N's collector checked, on the state 0.3.2's automatic install left, and found $VERSION_N up to date"
  publish "$VERSION_N1"
  time_passes 25
  automatic_step a4 "$hop2, computer A, $VERSION_N's collector a day after $VERSION_N1 was published" installed "$VERSION_N1" "$pn1" \
    "$C/repo-3" git-hook segment-collect
  pass "$hop2, computer A: a day after $VERSION_N1 was published, $VERSION_N's collector installed it"

  # Computer B: the same releases, published in turn again.
  step "Computer B: no collector runs; a command a person runs starts the check"
  computer b
  COMPUTER_ENV=()
  installed_is "computer B" "$V032_VERSION" "$p032"
  publish "$VERSION_N"
  step_ok b1 "$hop1, computer B, 0.3.2 turns automatic updates on" update auto on
  automatic_step b2 "$hop1, computer B, 0.3.2's cxt remote" installed "$VERSION_N" "$pn" "$C/work" remote
  pass "$hop1, computer B: the check 0.3.2's next command started installed $VERSION_N"
  step_ok b3 "$hop1, computer B, $VERSION_N's cxt update --undo" update --undo
  installed_is "$hop1, computer B, $VERSION_N's cxt update --undo" "$V032_VERSION" "$p032" "$LAST_LOG"
  pass "$hop1, computer B: $VERSION_N's cxt update --undo put 0.3.2 back"
  step_ok b4 "$hop1, computer B, 0.3.2's cxt update" update
  installed_is "$hop1, computer B, 0.3.2's cxt update" "$VERSION_N" "$pn" "$LAST_LOG"
  grep -qF "Installed cxt $VERSION_N over $V032_VERSION at $C/bin/cxt. " "$LAST_LOG" || fail_step "$hop1, computer B: 0.3.2's cxt update did not say it installed $VERSION_N" "$LAST_LOG"
  pass "$hop1, computer B: 0.3.2's cxt update installed $VERSION_N: $(cut -c1-120 "$LAST_LOG")..."
  publish "$VERSION_N1"
  time_passes 49
  automatic_step b5 "$hop2, computer B, $VERSION_N's cxt remote two days after the last check" installed "$VERSION_N1" "$pn1" "$C/work" remote
  pass "$hop2, computer B: two days after the last check, the check $VERSION_N's next command started installed $VERSION_N1"
  step_ok b6 "$hop2, computer B, $VERSION_N1's cxt update --undo" update --undo
  installed_is "$hop2, computer B, $VERSION_N1's cxt update --undo" "$VERSION_N" "$pn" "$LAST_LOG"
  pass "$hop2, computer B: $VERSION_N1's cxt update --undo put $VERSION_N back"
  step_ok b7 "$hop2, computer B, $VERSION_N's cxt update" update
  installed_is "$hop2, computer B, $VERSION_N's cxt update" "$VERSION_N1" "$pn1" "$LAST_LOG"
  pass "$hop2, computer B: $VERSION_N's cxt update installed $VERSION_N1"
  step_ok b8 "$hop2, computer B, $VERSION_N1's cxt update --check" update --check
  grep -qxF "cxt $VERSION_N1 at $C/bin/cxt (release archive; this cxt can replace it)" "$LAST_LOG" ||
    fail_step "$hop2, computer B: $VERSION_N1's cxt update --check does not say it is $VERSION_N1 at $C/bin/cxt and can replace it" "$LAST_LOG"
  pass "$hop2, computer B: $VERSION_N1's cxt update --check reads the result"

  step "What the fake GitHub was asked"
  sed 's/^/  /' "$T/requests.log" >&2
  # The fake GitHub serves every asset of a release; a cxt that asked for
  # cxt-release-2.txt, a Windows zip, checksums.txt or an install script
  # would read what no 0.3.2 computer reads.
  if grep -Eq '^REFUSED |/checksums\.txt |\.zip |cxt-release-2\.txt|install\.ps1 ' "$T/requests.log"; then
    fail_step "cxt asked for something besides releases/latest, the statement, its signatures and its platform's archive"
  fi
  say ""
  say "v0.3.2 installs release $VERSION_N, built from $SOURCE, and $VERSION_N installs $VERSION_N1, started by the collector and by a command."
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  compat_main "$@"
fi
