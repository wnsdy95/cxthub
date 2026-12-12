#!/usr/bin/env bash
# Sign and publish a cxt release. The OWNER runs this on the owner's own
# computer (macOS or Linux), never CI and never an agent:
#
#   scripts/sign-release.sh vX.Y.Z [--urgent] [--key PATH] [--bridge-key PATH] [--dry-run]
#
# The Release workflow leaves vX.Y.Z as a DRAFT release, which no computer
# installs. This script:
#
#   1. checks the tag: a tag object made for vX.Y.Z (its tag header), `git
#      verify-tag`, and the same tag object on GitHub;
#   2. checks the draft: above the latest release, on a commit that contains
#      the latest release's, still a draft, exactly the archives the tag's
#      build section makes (cxt_<os>_<arch>.tar.gz for macOS and Linux,
#      cxt_windows_<arch>.zip for Windows) and checksums.txt, nothing else,
#      and no release statement yet; for Windows programs, that the CI run of
#      the tagged commit passed the jobs that run them on Windows;
#   3. rebuilds the binaries in a clean git worktree of the tag, with the
#      Go toolchain that the tag's cli/go.mod pins, CGO_ENABLED=0, -trimpath,
#      -buildvcs=false and the release ldflags, exactly as .goreleaser.yaml
#      builds them;
#   4. downloads the draft's assets into an empty directory, checks
#      checksums.txt, and extracts each archive's files WITHOUT RUNNING ANY OF
#      THEM;
#   5. refuses unless every program is byte-identical to the rebuild (it
#      prints `go version -m` of both on a mismatch) and the other archive
#      files equal the tag's;
#   6. only then runs the rebuild's `cxt version`;
#   7. writes the two release statements, shows them and asks y/N once:
#      cxt-release.txt (format 1: exactly the four macOS and Linux platforms;
#      cxt 0.3.2 and every macOS and Linux cxt read it, so its form never
#      changes) and cxt-release-2.txt (format 2: every platform the tag
#      builds, Windows included, for Windows cxt to read);
#   8. signs each with `ssh-keygen -Y sign -n cxt-release` (a FIDO
#      sk-ssh-ed25519 key needs a touch per statement, a passphrase-protected
#      ssh-ed25519 key its passphrase), and verifies each signature against
#      the tag's distrib/allowed_signers, and against that of the latest
#      release and of every stable release published in the last 12 months,
#      so that computers that run any of them accept this one (the bridge
#      rule; for cxt-release-2.txt, the releases among them that read it);
#   9. uploads the statements and signatures to the draft, reads them back,
#      checks once more that the draft holds exactly the files this run
#      checked and signed, each with its size and sha256, and publishes the
#      release (--latest for vX.Y.Z, --prerelease for an rc).
#
# Computers install a published release by themselves only after its
# statement's auto-after time: the publish time + 24 hours, or the publish
# time with --urgent. `cxt update` does not wait.
#
#   --key PATH         the release key (default ~/.ssh/cxt_release_1); PATH.pub
#                      must exist. A .pub path signs with the ssh-agent's key.
#   --bridge-key PATH  second signatures, cxt-release.txt.bridge.sig and
#                      cxt-release-2.txt.bridge.sig, by another trusted key,
#                      such as the offline backup key while a key is being
#                      changed (docs/RELEASING.md).
#   --urgent           computers may install the release at once.
#   --dry-run          everything but the upload and the publish, and it signs
#                      with a throwaway key, never yours: a statement your key
#                      signed is a release statement for good. The files are
#                      kept in a directory this prints.
#
# Needs bash, git, go, gh (logged in), ssh-keygen (OpenSSH 8.2 or later; for a
# FIDO key, one built with FIDO support: on macOS, Homebrew's openssh first on
# PATH), tar, Info-ZIP's unzip (macOS has it), and sha256sum or shasum. Go
# downloads the pinned toolchain itself.
#
# The same rebuild-and-compare runs without a tag, key or gh, for a goreleaser
# snapshot of the current commit (ci.yml and release.yml use it):
#
#   scripts/sign-release.sh --check-reproducible DIST_DIR VERSION
#
# It never prints key material: only public key fingerprints.
set -euo pipefail

REPO=wnsdy95/cxthub
NAMESPACE=cxt-release
PRINCIPAL=cxt-release
# The platforms of cxt-release.txt, exactly these four in this order, for
# good: cxt 0.3.2 refuses a statement with any other platform line.
PLATFORMS=(darwin_amd64 darwin_arm64 linux_amd64 linux_arm64)
# Windows, built from the first tag whose build section has its entry. Its
# programs are listed only in cxt-release-2.txt.
WINDOWS_PLATFORMS=(windows_amd64 windows_arm64)
# Every platform the tag in hand builds: PLATFORMS, then WINDOWS_PLATFORMS
# when its build section has them (check_build_config sets it).
ALL_PLATFORMS=("${PLATFORMS[@]}")
# The files every archive holds besides the program, from the tag's tree.
ARCHIVE_EXTRA_FILES=(LICENSE NOTICE THIRD_PARTY_NOTICES.md)
# The format 2 reader. The cxt for Windows of a release whose tree has it
# reads cxt-release-2.txt (macOS and Linux keep reading cxt-release.txt), so
# from that release's publication on, the bridge rule applies to
# cxt-release-2.txt too. Until the first such release is published, no
# computer reads cxt-release-2.txt, and the rule has no release to check it
# against.
FORMAT2_READER=cli/internal/domain/release_statement_v2.go
# The frozen copy of the first format 2 reader, which every later statement
# must parse with: the first release whose cxt reads cxt-release-2.txt must
# ship exactly this reader.
FORMAT2_FROZEN=cli/internal/domain/testdata/frozen/release_statement_v2_r1.go.txt
STAGING_SECONDS=86400
# The bridge rule: computers that run any stable release published in the
# last 12 months must accept the next one.
BRIDGE_SECONDS=$((365 * 86400))
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# The builds section of .goreleaser.yaml that build_release_binaries repeats,
# without comments and blank lines. A tag whose section differs is refused,
# because the rebuild would not be the build that made the draft.
EXPECTED_BUILD_SECTION='  - id: cxt
    dir: cli
    main: ./cmd/cxt
    binary: cxt
    env: [CGO_ENABLED=0]
    goos: [darwin, linux]
    goarch: [amd64, arm64]
    flags: [-trimpath, -buildvcs=false]
    ldflags: ["-s -w -X main.version={{.Version}}"]
    mod_timestamp: "{{ .CommitTimestamp }}"'
# The Windows entry that follows it from the first tag with Windows builds.
# A script from before Windows knows only the section above and refuses such
# a tag, so no release with Windows programs is signed without
# cxt-release-2.txt.
EXPECTED_WINDOWS_BUILD_ENTRY='  - id: cxt-windows
    dir: cli
    main: ./cmd/cxt
    binary: cxt
    env: [CGO_ENABLED=0]
    goos: [windows]
    goarch: [amd64, arm64]
    flags: [-trimpath, -buildvcs=false]
    ldflags: ["-s -w -X main.version={{.Version}}"]
    mod_timestamp: "{{ .CommitTimestamp }}"'

say() { printf '%s\n' "$*" >&2; }
step() { printf '\n==> %s\n' "$*" >&2; }
die() {
  printf 'sign-release: %s\n' "$*" >&2
  exit 1
}
usage() {
  sed -n '2,/^set -euo pipefail$/{/^set -euo/d;s/^# \{0,1\}//;p;}' "${BASH_SOURCE[0]}" >&2
}
usage_error() {
  printf 'sign-release: %s\n' "$*" >&2
  printf 'usage: scripts/sign-release.sh vX.Y.Z [--urgent] [--key PATH] [--bridge-key PATH] [--dry-run]\n' >&2
  printf '       scripts/sign-release.sh --check-reproducible DIST_DIR VERSION\n' >&2
  exit 2
}

# Helpers that tests replace.
now_epoch() { date -u +%s; }
require_terminal() {
  [ -t 0 ] && [ -t 2 ] || die "run this in a terminal: it shows the release statement and asks before it signs"
}
confirm() {
  local answer=""
  printf '%s [y/N] ' "$1" >/dev/tty
  IFS= read -r answer </dev/tty || answer=""
  case "$answer" in
    y | Y | yes | Yes | YES) return 0 ;;
    *) return 1 ;;
  esac
}

# tag_version vX.Y.Z prints X.Y.Z; only vX.Y.Z and vX.Y.Z-rc.N are releases.
tag_version() {
  local pattern='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.(0|[1-9][0-9]*))?$'
  [[ "$1" =~ $pattern ]] || return 1
  printf '%s\n' "${1#v}"
}

is_rc() { case "$1" in *-rc.*) return 0 ;; *) return 1 ;; esac; }

is_windows() { case "$1" in windows_*) return 0 ;; *) return 1 ;; esac; }

# archive_name PLATFORM prints the name of its archive: cxt_<platform>.zip on
# Windows, cxt_<platform>.tar.gz elsewhere.
archive_name() {
  if is_windows "$1"; then printf 'cxt_%s.zip\n' "$1"; else printf 'cxt_%s.tar.gz\n' "$1"; fi
}

# program_name PLATFORM prints the name of the program in its archive.
program_name() {
  if is_windows "$1"; then printf 'cxt.exe\n'; else printf 'cxt\n'; fi
}

# has_windows succeeds when the tag in hand builds Windows programs.
has_windows() { [ "${#ALL_PLATFORMS[@]}" -gt "${#PLATFORMS[@]}" ]; }

# version_key X.Y.Z[-rc.N] prints a key that sorts like the versions do:
# 0.3.2-rc.1 < 0.3.2 < 0.3.3-rc.1.
version_key() {
  local core="${1%%-rc.*}" rc=999999 major minor patch
  if is_rc "$1"; then rc="${1##*-rc.}"; fi
  IFS=. read -r major minor patch <<EOF
$core
EOF
  printf '%06d%06d%06d%06d\n' "$major" "$minor" "$patch" "$rc"
}

# version_above A B succeeds when version A is above version B.
version_above() { [[ "$(version_key "$1")" > "$(version_key "$2")" ]]; }

sha256_of() {
  local line
  if command -v sha256sum >/dev/null 2>&1; then
    line="$(sha256sum <"$1")" || return 1
  else
    line="$(shasum -a 256 <"$1")" || return 1
  fi
  line="${line%% *}"
  [[ "$line" =~ ^[0-9a-f]{64}$ ]] || return 1
  printf '%s\n' "$line"
}

utc_time() {
  date -u -d "@$1" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$1" +%Y-%m-%dT%H:%M:%SZ
}

# pinned_toolchain cli/go.mod prints goX.Y.Z: the toolchain line, else the go
# line, as actions/setup-go reads go-version-file for the Release workflow.
pinned_toolchain() {
  local value
  value="$(sed -n 's/^toolchain[[:space:]][[:space:]]*\(go[^[:space:]]*\)[[:space:]]*$/\1/p' "$1")"
  if [ -z "$value" ]; then
    value="$(sed -n 's/^go[[:space:]][[:space:]]*\([^[:space:]]*\)[[:space:]]*$/go\1/p' "$1")"
  fi
  [[ "$value" =~ ^go[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 1
  printf '%s\n' "$value"
}

# build_section .goreleaser.yaml prints its builds section without comments
# and blank lines.
build_section() {
  awk '
    /^builds:[[:space:]]*$/ { inside = 1; next }
    inside && /^[^[:space:]#]/ { inside = 0 }
    inside && !/^[[:space:]]*(#.*)?$/ { print }
  ' "$1"
}

# check_build_config .goreleaser.yaml refuses a builds section this script
# does not repeat, and sets ALL_PLATFORMS to the platforms it builds.
check_build_config() {
  local section
  section="$(build_section "$1")"
  if [ "$section" = "$EXPECTED_BUILD_SECTION" ]; then
    ALL_PLATFORMS=("${PLATFORMS[@]}")
  elif [ "$section" = "$EXPECTED_BUILD_SECTION
$EXPECTED_WINDOWS_BUILD_ENTRY" ]; then
    ALL_PLATFORMS=("${PLATFORMS[@]}" "${WINDOWS_PLATFORMS[@]}")
  else
    say "The builds section of $1 is:"
    say "$section"
    say "This script rebuilds only this one:"
    say "$EXPECTED_BUILD_SECTION"
    say "or that one followed by:"
    say "$EXPECTED_WINDOWS_BUILD_ENTRY"
    die "the release build changed, so a rebuild by this script would not be the build that made the draft; change build_release_binaries, EXPECTED_BUILD_SECTION and EXPECTED_WINDOWS_BUILD_ENTRY in scripts/sign-release.sh together with .goreleaser.yaml"
  fi
}

# release_go DIR GOOS GOARCH ARGS... runs the pinned go in DIR with only the
# settings the Release workflow's goreleaser build has: none of the caller's
# GOFLAGS, GOEXPERIMENT, go env file or go.work.
release_go() {
  local dir="$1" goos="$2" goarch="$3"
  shift 3
  (
    cd "$dir"
    unset GOFLAGS GOEXPERIMENT GOROOT GOAMD64 GOARM64 GOARM GO386 GOMIPS GOMIPS64 GOPPC64 GORISCV64 GOWASM GODEBUG
    export GOENV=off GOWORK=off GOFLAGS='' GOTOOLCHAIN="$TOOLCHAIN" CGO_ENABLED=0 GOCACHE="$GO_CACHE" GOOS="$goos" GOARCH="$goarch"
    case "$goarch" in
      amd64) export GOAMD64=v1 ;;
      arm64) export GOARM64=v8.0 ;;
    esac
    exec go "$@"
  )
}

# build_release_binaries SRC VERSION OUT builds OUT/<os>_<arch>/cxt (cxt.exe
# on Windows) for each of ALL_PLATFORMS from SRC/cli as .goreleaser.yaml
# does.
build_release_binaries() {
  local src="$1" version="$2" out="$3" platform goos goarch got
  TOOLCHAIN="$(pinned_toolchain "$src/cli/go.mod")" ||
    die "cli/go.mod does not pin a full Go version (go X.Y.Z or toolchain goX.Y.Z), so a rebuild cannot use the Release workflow's toolchain"
  GO_CACHE="$WORK/gocache"
  mkdir -p "$GO_CACHE"
  say "Go toolchain: $TOOLCHAIN (from cli/go.mod; Go downloads it if needed)"
  got="$(release_go "$src/cli" linux amd64 env GOVERSION)" || die "cannot run Go $TOOLCHAIN"
  [ "$got" = "$TOOLCHAIN" ] || die "Go reports $got, not $TOOLCHAIN"
  for platform in "${ALL_PLATFORMS[@]}"; do
    goos="${platform%_*}"
    goarch="${platform#*_}"
    mkdir -p "$out/$platform"
    say "building $platform"
    release_go "$src/cli" "$goos" "$goarch" build -trimpath -buildvcs=false \
      "-ldflags=-s -w -X main.version=$version" -o "$out/$platform/$(program_name "$platform")" ./cmd/cxt ||
      die "the rebuild for $platform failed"
  done
}

# extract_archive ARCHIVE DEST extracts the archive's files into the empty
# directory DEST. It refuses unless the archive holds exactly cxt and
# ARCHIVE_EXTRA_FILES, each once and each a regular file. Nothing is run. A
# .zip is a Windows archive (extract_zip_archive).
extract_archive() {
  local archive="$1" dest="$2" members expected name
  case "$archive" in
    *.zip)
      extract_zip_archive "$archive" "$dest"
      return
      ;;
  esac
  members="$(tar -tzf "$archive" | LC_ALL=C sort)" || die "$(basename "$archive") is not a readable tar.gz archive"
  expected="$(printf '%s\n' cxt "${ARCHIVE_EXTRA_FILES[@]}" | LC_ALL=C sort)"
  if [ "$members" != "$expected" ]; then
    say "$(basename "$archive") holds:"
    say "$members"
    die "$(basename "$archive") does not hold exactly: cxt ${ARCHIVE_EXTRA_FILES[*]}"
  fi
  mkdir -p "$dest"
  for name in cxt "${ARCHIVE_EXTRA_FILES[@]}"; do
    tar -xzf "$archive" -C "$dest" "$name" || die "cannot extract $name from $(basename "$archive")"
    [ -f "$dest/$name" ] && [ ! -L "$dest/$name" ] || die "$name in $(basename "$archive") is not a regular file"
  done
}

# extract_zip_archive ARCHIVE DEST extracts a Windows archive's files into the
# empty directory DEST. It refuses unless the zip holds exactly cxt.exe and
# ARCHIVE_EXTRA_FILES at its top, each once (names compared exactly, so not
# CXT.EXE, bin/cxt.exe or cxt.exe:stream), each a regular file, unencrypted,
# stored or deflated, and unless unzip's own test of every entry's CRC
# passes. It reads the zip with Info-ZIP's unzip and its zipinfo mode
# (unzip -Z), as macOS and Linux have them. Nothing is run.
extract_zip_archive() {
  local archive="$1" dest="$2" members expected name line perms kind method
  check_zip_layout "$archive"
  members="$(unzip -Z1 "$archive" 2>/dev/null | LC_ALL=C sort)" || die "$(basename "$archive") is not a readable zip archive"
  expected="$(printf '%s\n' cxt.exe "${ARCHIVE_EXTRA_FILES[@]}" | LC_ALL=C sort)"
  if [ "$members" != "$expected" ]; then
    say "$(basename "$archive") holds:"
    say "$members"
    die "$(basename "$archive") does not hold exactly: cxt.exe ${ARCHIVE_EXTRA_FILES[*]}"
  fi
  for name in cxt.exe "${ARCHIVE_EXTRA_FILES[@]}"; do
    # zipinfo's short line: permissions, version, system, size, kind (t or
    # b, upper case when the entry is encrypted, then the extra field
    # flags), method, date, time, name.
    line="$(unzip -Z -s "$archive" "$name" 2>/dev/null)" || die "cannot read the entry $name of $(basename "$archive")"
    perms="$(printf '%s\n' "$line" | awk '{ print $1 }')"
    kind="$(printf '%s\n' "$line" | awk '{ print $5 }')"
    method="$(printf '%s\n' "$line" | awk '{ print $6 }')"
    case "$perms" in
      -*) ;;
      *) die "$name in $(basename "$archive") is not a regular file ($perms)" ;;
    esac
    case "$kind" in
      t* | b*) ;;
      *) die "$name in $(basename "$archive") is encrypted ($kind)" ;;
    esac
    case "$method" in
      stor | def?) ;;
      *) die "$name in $(basename "$archive") is compressed with $method, not stored or deflated" ;;
    esac
  done
  unzip -tqq "$archive" >/dev/null 2>&1 </dev/null || die "$(basename "$archive") fails unzip's test of its entries"
  mkdir -p "$dest"
  for name in cxt.exe "${ARCHIVE_EXTRA_FILES[@]}"; do
    unzip -p "$archive" "$name" >"$dest/$name" </dev/null || die "cannot extract $name from $(basename "$archive")"
  done
}

# zip_le FILE OFFSET COUNT prints the little-endian number of the COUNT bytes
# at OFFSET of FILE, and fails when the file ends first.
zip_le() {
  local value=0 factor=1 count=0 byte
  for byte in $(od -An -v -tu1 -j "$2" -N "$3" "$1"); do
    value=$((value + byte * factor))
    factor=$((factor * 256))
    count=$((count + 1))
  done
  [ "$count" = "$3" ] || return 1
  printf '%s\n' "$value"
}

# zip_hex FILE OFFSET COUNT prints the COUNT bytes at OFFSET of FILE in hex.
zip_hex() {
  od -An -v -tx1 -j "$2" -N "$3" "$1" | tr -d ' \n'
}

# check_zip_layout ARCHIVE refuses a zip whose bytes hold anything besides
# its entries, one after another from the first byte, then its central
# directory, then an end record without a comment that ends the file. Data
# before, between or after them is where a second cxt.exe could hide from
# the central directory unzip lists, for a reader that reads the local
# headers instead. Each entry's local name must be its name in the central
# directory. A zip64 or multi-disk archive is refused too: a release's zips
# need neither.
check_zip_layout() {
  local archive="$1" name size eocd entries cd_size cd_offset at expected i flags csize nlen elen clen offset lname lextra end cdname
  name="$(basename "$archive")"
  size="$(wc -c <"$archive" | tr -d ' ')"
  [ "$size" -ge 22 ] || die "$name is not a zip archive"
  eocd=$((size - 22))
  # The end record: signature 0x06054b50, disks 0, the entries, the central
  # directory's size and offset, a comment length of 0.
  [ "$(zip_le "$archive" "$eocd" 4)" = 101010256 ] && [ "$(zip_le "$archive" $((eocd + 20)) 2)" = 0 ] ||
    die "$name does not end with a zip end record without a comment: it has a comment or bytes after its end"
  [ "$(zip_le "$archive" $((eocd + 4)) 2)" = 0 ] && [ "$(zip_le "$archive" $((eocd + 6)) 2)" = 0 ] ||
    die "$name is a zip archive split over disks"
  entries="$(zip_le "$archive" $((eocd + 10)) 2)"
  [ "$(zip_le "$archive" $((eocd + 8)) 2)" = "$entries" ] || die "$name is a zip archive split over disks"
  cd_size="$(zip_le "$archive" $((eocd + 12)) 4)"
  cd_offset="$(zip_le "$archive" $((eocd + 16)) 4)"
  [ $((cd_offset + cd_size)) = "$eocd" ] || die "$name has bytes between its central directory and its end record"
  at="$cd_offset"
  expected=0
  i=0
  while [ "$i" -lt "$entries" ]; do
    i=$((i + 1))
    # A central directory entry: signature 0x02014b50, flags at 8,
    # compressed size at 20, name, extra and comment lengths at 28, 30
    # and 32, the local header's offset at 42, the name at 46.
    [ "$(zip_le "$archive" "$at" 4)" = 33639248 ] || die "$name: entry $i of its central directory is damaged"
    flags="$(zip_le "$archive" $((at + 8)) 2)"
    csize="$(zip_le "$archive" $((at + 20)) 4)"
    nlen="$(zip_le "$archive" $((at + 28)) 2)"
    elen="$(zip_le "$archive" $((at + 30)) 2)"
    clen="$(zip_le "$archive" $((at + 32)) 2)"
    offset="$(zip_le "$archive" $((at + 42)) 4)"
    [ "$csize" != 4294967295 ] && [ "$offset" != 4294967295 ] || die "$name is a zip64 archive"
    cdname="$(zip_hex "$archive" $((at + 46)) "$nlen")"
    [ "$offset" = "$expected" ] ||
      die "$name has bytes before or between its entries: entry $i starts at byte $offset, not $expected"
    # Its local header: signature 0x04034b50, name and extra lengths at 26
    # and 28, the name at 30.
    [ "$(zip_le "$archive" "$offset" 4)" = 67324752 ] || die "$name: the local header of entry $i is damaged"
    lname="$(zip_le "$archive" $((offset + 26)) 2)"
    lextra="$(zip_le "$archive" $((offset + 28)) 2)"
    [ "$(zip_hex "$archive" $((offset + 30)) "$lname")" = "$cdname" ] ||
      die "$name: entry $i has another name in its local header than in the central directory"
    end=$((offset + 30 + lname + lextra + csize))
    # A data descriptor follows the data when flag 8 is set, with or
    # without its signature 0x08074b50.
    if [ $((flags & 8)) -ne 0 ]; then
      if [ "$(zip_le "$archive" "$end" 4)" = 134695760 ]; then end=$((end + 16)); else end=$((end + 12)); fi
    fi
    expected="$end"
    at=$((at + 46 + nlen + elen + clen))
  done
  [ "$expected" = "$cd_offset" ] || die "$name has bytes between its last entry and its central directory"
  [ "$at" = "$eocd" ] || die "$name: its central directory holds more than its entries"
}

# go_version_m FILE prints the build information Go recorded in FILE. It reads
# the file and never runs it.
go_version_m() {
  (cd "$WORK" && GOENV=off GOTOOLCHAIN=local go version -m "$1") >&2 2>&1 || say "(go version -m cannot read $1)"
}

# archive_source SRC NAME prints the file of the tree SRC that the archive's
# NAME is a copy of. The archive's LICENSE is the CLI's own license,
# cli/LICENSE, since the repository root LICENSE became a map of the licenses
# by directory; a tree from before that has no cli/LICENSE and packaged the
# root LICENSE. .goreleaser.yaml names the same files.
archive_source() {
  if [ "$2" = LICENSE ] && [ -f "$1/cli/LICENSE" ]; then
    printf '%s\n' "$1/cli/LICENSE"
  else
    printf '%s\n' "$1/$2"
  fi
}

# compare_release SRC LOCAL DRAFT refuses unless each program
# DRAFT/<platform>/cxt (cxt.exe on Windows) is byte-identical to the one in
# LOCAL/<platform> and each extra archive file to the file of SRC it is a
# copy of (archive_source).
compare_release() {
  local src="$1" local_dir="$2" draft_dir="$3" platform name program mismatched=""
  for platform in "${ALL_PLATFORMS[@]}"; do
    program="$(program_name "$platform")"
    if cmp -s "$local_dir/$platform/$program" "$draft_dir/$platform/$program"; then
      say "$platform: identical ($(sha256_of "$local_dir/$platform/$program"))"
    else
      mismatched="$mismatched $platform"
      say ""
      say "$platform: DIFFERENT"
      say "  your rebuild: sha256 $(sha256_of "$local_dir/$platform/$program"), $(wc -c <"$local_dir/$platform/$program" | tr -d ' ') bytes"
      say "  the draft:    sha256 $(sha256_of "$draft_dir/$platform/$program"), $(wc -c <"$draft_dir/$platform/$program" | tr -d ' ') bytes"
      say "--- go version -m of your rebuild:"
      go_version_m "$local_dir/$platform/$program"
      say "--- go version -m of the draft's program (read, not run):"
      go_version_m "$draft_dir/$platform/$program"
    fi
    for name in "${ARCHIVE_EXTRA_FILES[@]}"; do
      if ! cmp -s "$(archive_source "$src" "$name")" "$draft_dir/$platform/$name"; then
        mismatched="$mismatched $platform/$name"
        say "$platform: $name in the archive differs from the tag's $(archive_source "$src" "$name" | sed "s|^$src/||")"
      fi
    done
  done
  if [ -n "$mismatched" ]; then
    die "the rebuild does not match the draft for:$mismatched. Do not sign or publish this release; docs/RELEASING.md says what to do when the rebuild does not match."
  fi
}

# check_checksums ASSETS refuses unless ASSETS/checksums.txt lists the sha256
# of each archive of ALL_PLATFORMS once, and it matches.
check_checksums() {
  local dir="$1" platform archive want got count
  [ -f "$dir/checksums.txt" ] || die "the draft has no checksums.txt"
  for platform in "${ALL_PLATFORMS[@]}"; do
    archive="$(archive_name "$platform")"
    [ -f "$dir/$archive" ] || die "the draft has no $archive"
    count="$(awk -v name="$archive" '$2 == name { n++ } END { print n + 0 }' "$dir/checksums.txt")"
    [ "$count" = 1 ] || die "checksums.txt lists $archive $count times"
    want="$(awk -v name="$archive" '$2 == name { print $1 }' "$dir/checksums.txt")"
    got="$(sha256_of "$dir/$archive")"
    [ "$want" = "$got" ] || die "$archive has sha256 $got, but checksums.txt says $want"
  done
}

# host_platform prints the <os>_<arch> of this computer.
host_platform() {
  local os arch
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) die "this computer is neither macOS nor Linux" ;;
  esac
  case "$(uname -m)" in
    arm64 | aarch64) arch=arm64 ;;
    x86_64 | amd64) arch=amd64 ;;
    *) die "this computer is neither arm64 nor amd64" ;;
  esac
  printf '%s_%s\n' "$os" "$arch"
}

# run_rebuild_version LOCAL VERSION runs the rebuild's own `cxt version` (the
# rebuild only, never a downloaded file) with a scratch HOME.
run_rebuild_version() {
  local program got
  program="$1/$(host_platform)/cxt"
  mkdir -p "$WORK/home"
  got="$(cd "$WORK" && HOME="$WORK/home" CXT_AUTO_UPDATE=off "$program" version)" || die "the rebuild's cxt version failed"
  [ "$got" = "cxt $2" ] || die "the rebuild's cxt version printed '$got', not 'cxt $2'"
  say "the rebuild prints: $got"
}

# write_statement VERSION TAG AUTO_AFTER ASSETS LOCAL OUT writes the release
# statement in its exact form: ASCII, LF line endings, in this order.
write_statement() {
  local version="$1" tag="$2" auto_after="$3" assets="$4" local_dir="$5" out="$6" platform digest
  local lines
  [[ "$auto_after" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || die "auto-after $auto_after is not an RFC 3339 time in UTC"
  lines="cxt-release 1
version $version
tag $tag
auto-after $auto_after"
  for platform in "${PLATFORMS[@]}"; do
    digest="$(sha256_of "$assets/cxt_$platform.tar.gz")" || die "cannot hash cxt_$platform.tar.gz"
    lines="$lines
archive $digest  cxt_$platform.tar.gz"
  done
  for platform in "${PLATFORMS[@]}"; do
    digest="$(sha256_of "$local_dir/$platform/cxt")" || die "cannot hash the $platform program"
    lines="$lines
binary $digest  cxt_$platform"
  done
  printf '%s\n' "$lines" >"$out"
}

# write_statement_v2 VERSION TAG AUTO_AFTER ASSETS LOCAL OUT writes the
# format 2 release statement, cxt-release-2.txt: ASCII, LF line endings,
# fields separated by one space, the first four lines of format 1 but for
# `cxt-release 2`, then one line per platform of ALL_PLATFORMS in that
# order: platform <os>_<arch> <archive> <sha256> <program> <sha256>. A
# platform line never gains a field: anything new gets a keyword of its own,
# which readers that do not know it skip.
write_statement_v2() {
  local version="$1" tag="$2" auto_after="$3" assets="$4" local_dir="$5" out="$6"
  local platform archive program archive_digest program_digest lines
  [[ "$auto_after" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || die "auto-after $auto_after is not an RFC 3339 time in UTC"
  lines="cxt-release 2
version $version
tag $tag
auto-after $auto_after"
  for platform in "${ALL_PLATFORMS[@]}"; do
    archive="$(archive_name "$platform")"
    program="$(program_name "$platform")"
    archive_digest="$(sha256_of "$assets/$archive")" || die "cannot hash $archive"
    program_digest="$(sha256_of "$local_dir/$platform/$program")" || die "cannot hash the $platform program"
    lines="$lines
platform $platform $archive $archive_digest $program $program_digest"
  done
  printf '%s\n' "$lines" >"$out"
}

# statements_agree V1 V2 refuses unless the two statements give the same
# version, tag and auto-after and the same sha256s for the archive and the
# program of each of PLATFORMS, and V2 lists each of ALL_PLATFORMS once and
# nothing else.
statements_agree() {
  local v1="$1" v2="$2" platform want got
  [ "$(sed -n '2,4p' "$v1")" = "$(sed -n '2,4p' "$v2")" ] ||
    die "cxt-release.txt and cxt-release-2.txt differ in version, tag or auto-after"
  [ "$(wc -l <"$v2" | tr -d ' ')" = $((4 + ${#ALL_PLATFORMS[@]})) ] ||
    die "cxt-release-2.txt does not have exactly one line per platform"
  for platform in "${ALL_PLATFORMS[@]}"; do
    [ "$(awk -v p="$platform" '$1 == "platform" && $2 == p' "$v2" | wc -l | tr -d ' ')" = 1 ] ||
      die "cxt-release-2.txt does not list $platform once"
  done
  for platform in "${PLATFORMS[@]}"; do
    want="$(awk -v name="cxt_$platform.tar.gz" '$1 == "archive" && $3 == name { print $2 }' "$v1")"
    want="$want $(awk -v name="cxt_$platform" '$1 == "binary" && $3 == name { print $2 }' "$v1")"
    got="$(awk -v p="$platform" '$1 == "platform" && $2 == p { print $4, $6 }' "$v2")"
    [ "$want" = "$got" ] || die "cxt-release.txt and cxt-release-2.txt give $platform different sha256s"
  done
}

# pinned_install_lines TAG STATEMENT prints, for each platform, the install
# command pinned to TAG and to the sha256 the signed STATEMENT gives for that
# platform's program; the install script refuses any other program.
pinned_install_lines() {
  local tag="$1" statement="$2" platform digest
  for platform in "${PLATFORMS[@]}"; do
    digest="$(awk -v name="cxt_$platform" '$1 == "binary" && $3 == name { print $2 }' "$statement")"
    [[ "$digest" =~ ^[0-9a-f]{64}$ ]] || die "the statement has no binary line for $platform"
    printf '  %s: curl -fsSL https://raw.githubusercontent.com/%s/main/distrib/install | CXT_VERSION=%s CXT_SHA256=%s sh\n' \
      "$platform" "$REPO" "$tag" "$digest"
  done
}

# public_key PATH prints the .pub file of a --key or --bridge-key argument.
public_key() {
  local key="$1" pub
  case "$key" in
    *.pub) pub="$key" ;;
    *) pub="$key.pub" ;;
  esac
  [ -f "$pub" ] || die "$pub does not exist: --key names the release key file, whose .pub file must be next to it (a key recovered with ssh-keygen -K is id_ed25519_sk_rk_cxt-release in the folder it ran in)"
  case "$key" in
    *.pub) ;;
    *) [ -f "$key" ] || die "$key does not exist" ;;
  esac
  printf '%s\n' "$pub"
}

# key_blob PUB prints the key type and base64 blob of a .pub file, and
# refuses a type that cxt does not verify.
key_blob() {
  local type blob rest
  read -r type blob rest <"$1" || true
  case "$type" in
    ssh-ed25519 | sk-ssh-ed25519@openssh.com) ;;
    *) die "$1 is a $type key; cxt verifies only ssh-ed25519 and sk-ssh-ed25519@openssh.com release keys" ;;
  esac
  printf '%s %s\n' "$type" "$blob"
}

# listed_keys ALLOWED_SIGNERS prints "type blob" of each key the file lists.
listed_keys() {
  [ -f "$1" ] || return 0
  awk '
    /^[[:space:]]*(#|$)/ { next }
    { for (i = 1; i < NF; i++) if ($i == "ssh-ed25519" || $i == "sk-ssh-ed25519@openssh.com") { print $i, $(i + 1); break } }
  ' "$1"
}

# has_line LINE TEXT succeeds when TEXT has the line LINE. grep reads TEXT
# from a here-string, never from a pipe: under pipefail, `printf | grep -q`
# fails whenever grep exits at its match before printf has written all of
# TEXT (printf: write error: Broken pipe), which turned a line that is there
# into one that is not.
has_line() { grep -Fxq -- "$1" <<<"$2"; }

is_listed() {
  local keys
  keys="$(listed_keys "$2")" || return 1
  has_line "$1" "$keys"
}

# verify_signature ALLOWED SIG STATEMENT checks one signature, prints
# ssh-keygen's "Good ... signature" line when it verifies, and leaves
# ssh-keygen's answer in VERIFY_OUTPUT either way.
VERIFY_OUTPUT=""
verify_signature() {
  VERIFY_OUTPUT="$(ssh-keygen -Y verify -f "$1" -I "$PRINCIPAL" -n "$NAMESPACE" -s "$2" <"$3" 2>&1)" || return 1
  say "$VERIFY_OUTPUT"
}

# fido_hint PUB prints why a FIDO key may not sign here, or nothing.
fido_hint() {
  case "$(cut -d' ' -f1 <"$1")" in
    sk-*) ;;
    *) return 0 ;;
  esac
  if [ "$(uname -s)" = Darwin ] && [ "$(command -v ssh-keygen)" = /usr/bin/ssh-keygen ] && [ -z "${SSH_SK_PROVIDER:-}" ]; then
    printf '%s\n' "macOS's own ssh-keygen has no FIDO support; put Homebrew's OpenSSH first on PATH (brew install openssh) for FIDO keys"
  fi
}

# sign_statement KEY STATEMENT OUT signs STATEMENT in the namespace
# cxt-release and writes the signature to OUT.
sign_statement() {
  local key="$1" statement="$2" out="$3" dir hint name
  name="$(basename "$statement")"
  dir="$(mktemp -d "$WORK/sign.XXXXXX")"
  cp "$statement" "$dir/$name"
  say "signing $name with $(ssh-keygen -lf "$(public_key "$key")")"
  if ! ssh-keygen -Y sign -f "$key" -n "$NAMESPACE" "$dir/$name" >&2; then
    hint="$(fido_hint "$(public_key "$key")")"
    die "ssh-keygen could not sign with $key${hint:+; $hint}"
  fi
  mv "$dir/$name.sig" "$out"
}

# throwaway_signer DIR NAME makes a throwaway key DIR/NAME for --dry-run and
# adds it to DIR/allowed_signers.
throwaway_signer() {
  ssh-keygen -q -t ed25519 -N '' -C "cxt dry run throwaway key" -f "$1/$2" || die "cannot make a throwaway key"
  printf '%s namespaces="%s" %s\n' "$PRINCIPAL" "$NAMESPACE" "$(cat "$1/$2.pub")" >>"$1/allowed_signers"
}

require_tools() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
  done
  command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 || die "sha256sum or shasum is required"
}

cleanup() {
  local status=$?
  if [ -n "${WORKTREE:-}" ]; then
    git -C "$ROOT" worktree remove --force "$WORKTREE" >/dev/null 2>&1 || true
    git -C "$ROOT" worktree prune >/dev/null 2>&1 || true
  fi
  if [ -n "${WORK:-}" ] && [ -d "$WORK" ]; then
    chmod -R u+w "$WORK" 2>/dev/null || true
    rm -rf "$WORK"
  fi
  return "$status"
}

start_work() {
  WORK="$(mktemp -d "${TMPDIR:-/tmp}/cxt-sign-release.XXXXXX")"
  WORK="$(cd "$WORK" && pwd -P)"
  trap cleanup EXIT
  trap 'exit 130' INT TERM
}

# add_worktree COMMIT checks COMMIT out, clean, into $WORK/src without
# running any Git hook, and refuses a build section this script does not
# repeat.
add_worktree() {
  WORKTREE="$WORK/src"
  git -C "$ROOT" -c core.hooksPath=/dev/null -c core.autocrlf=false worktree add --detach --quiet "$WORKTREE" "$1" ||
    die "cannot check out $1 into a worktree"
  check_build_config "$WORKTREE/.goreleaser.yaml"
}

# rebuild_and_compare VERSION ASSETS rebuilds from $WORKTREE, extracts the
# archives in ASSETS and compares.
rebuild_and_compare() {
  local version="$1" assets="$2" platform
  step "Extracting the archives (nothing in them is run)"
  for platform in "${ALL_PLATFORMS[@]}"; do
    extract_archive "$assets/$(archive_name "$platform")" "$WORK/draft/$platform"
  done
  step "Rebuilding the ${#ALL_PLATFORMS[@]} binaries from the tag's source"
  build_release_binaries "$WORKTREE" "$version" "$WORK/local"
  step "Comparing the rebuild with the draft, byte for byte"
  compare_release "$WORKTREE" "$WORK/local" "$WORK/draft"
}

check_reproducible() {
  local dist="$1" version="$2" platform
  require_tools git go tar unzip cmp
  [[ "$version" =~ ^[0-9][0-9A-Za-z.+-]*$ ]] || usage_error "$version is not a version"
  dist="$(cd "$dist" && pwd -P)" || die "$1 is not a directory"
  [ -z "$(git -C "$ROOT" status --porcelain)" ] ||
    die "the working tree has changes; goreleaser builds them, but this rebuild builds the commit only"
  start_work
  add_worktree HEAD
  for platform in "${ALL_PLATFORMS[@]}"; do
    [ -f "$dist/$(archive_name "$platform")" ] || die "$dist has no $(archive_name "$platform")"
  done
  rebuild_and_compare "$version" "$dist"
  say ""
  say "The rebuild of $(git -C "$ROOT" rev-parse HEAD) is byte-identical to $dist for all ${#ALL_PLATFORMS[@]} platforms: ${ALL_PLATFORMS[*]}."
}

# latest_release prints the tag of the latest published release, or nothing
# when there is none.
latest_release() {
  local output
  if output="$(gh release view --repo "$REPO" --json tagName --jq .tagName 2>&1)"; then
    printf '%s\n' "$output"
  elif grep -qi -- 'release not found' <<<"$output"; then
    return 0
  else
    say "$output"
    die "cannot read the latest release of $REPO"
  fi
}

# bridge_releases LATEST prints the published releases whose computers must
# accept the new one: LATEST, and every stable release published in the last
# 12 months, since a computer that was offline may still run one of them and
# looks only at the latest release when it comes back.
bridge_releases() {
  local latest="$1" since listed
  since="$(utc_time $(($(now_epoch) - BRIDGE_SECONDS)))"
  listed="$(gh release list --repo "$REPO" --exclude-drafts --exclude-pre-releases --limit 200 --json tagName,publishedAt \
    --jq '.[] | .tagName + " " + .publishedAt')" || die "cannot list the releases of $REPO"
  {
    if [ -n "$latest" ]; then printf '%s\n' "$latest"; fi
    printf '%s\n' "$listed" | awk -v since="$since" 'NF == 2 && $2 >= since { print $1 }'
  } | awk 'NF && !seen[$0]++' | while IFS= read -r tag; do
    if tag_version "$tag" >/dev/null; then printf '%s\n' "$tag"; fi
  done
}

# tag_object_of TAG prints the object id of the annotated tag refs/tags/TAG.
# It refuses a ref that is missing, a lightweight tag, and a tag object made
# for another tag: Git checks the signature of a tag object, not the name of
# the ref it is under, so a ref moved to the signed tag object of an older
# release, by anyone who can push refs to GitHub, would otherwise pass
# `git verify-tag` as this release.
tag_object_of() {
  local object name
  object="$(git -C "$ROOT" rev-parse -q --verify "refs/tags/$1")" || die "there is no tag $1 here; run git fetch origin tag $1"
  [ "$(git -C "$ROOT" cat-file -t "$object")" = tag ] || die "$1 is a lightweight tag; releases are signed annotated tags"
  # The header ends at the first empty line; the message may say anything.
  name="$(git -C "$ROOT" cat-file tag "$object" | sed -n '/^$/q;s/^tag //p')"
  [ "$name" = "$1" ] ||
    die "refs/tags/$1 is the tag object of ${name:-no tag} ($object), not of $1: someone moved the ref. Do not sign it; delete your local tag (git tag -d $1) and find out who pushed it (docs/RELEASING.md)"
  printf '%s\n' "$object"
}

# previous_signers TAG FILE writes distrib/allowed_signers of the published
# release TAG to FILE: the keys that computers running TAG trust. It is empty
# for a release from before signed releases. The tag must be the tag object
# of TAG, and a tag whose tree lists keys must verify, so that a moved ref
# cannot name the keys of another commit.
previous_signers() {
  local object
  object="$(tag_object_of "$1")" || exit 1
  if git -C "$ROOT" cat-file -e "$object:distrib/allowed_signers" 2>/dev/null; then
    git -C "$ROOT" show "$object:distrib/allowed_signers" >"$2"
  else
    : >"$2"
  fi
  if [ -n "$(listed_keys "$2")" ]; then
    git -C "$ROOT" verify-tag "$object" >/dev/null 2>&1 ||
      die "git verify-tag $1 failed, so the release keys of $1 cannot be read from it (docs/RELEASING.md: keep earlier tag-signing keys in gpg.ssh.allowedSignersFile)"
  fi
}

# release_assets prints the assets a draft of the tag in hand has, one per
# line: checksums.txt and the archive of each of ALL_PLATFORMS.
release_assets() {
  local platform
  printf 'checksums.txt\n'
  for platform in "${ALL_PLATFORMS[@]}"; do archive_name "$platform"; done
}

# windows_ci_jobs PLATFORM prints, one per line, the check runs of ci.yml that
# run PLATFORM's program on Windows. A CI run can be green without them
# (they are skipped when no Go file changed, and did not gate CI at first),
# so this script reads them before it signs.
windows_ci_jobs() {
  case "$1" in
    windows_amd64) printf '%s\n' 'cli-windows (windows-latest)' 'release-windows-snapshot (amd64)' ;;
    windows_arm64) printf '%s\n' 'cli-windows (windows-11-arm)' 'release-windows-snapshot (arm64)' ;;
    *) return 1 ;;
  esac
}

# check_windows_ci COMMIT refuses unless the CI run of COMMIT passed every job
# of windows_ci_jobs for each Windows platform the tag builds: a release has
# a program for a Windows platform only while it passes there
# (docs/RELEASING.md).
check_windows_ci() {
  local commit="$1" runs platform job conclusion failed=""
  runs="$(gh api "repos/$REPO/commits/$commit/check-runs?per_page=100" --jq '.check_runs[] | .name + "\t" + (.conclusion // .status)')" ||
    die "cannot read the CI results of $commit on GitHub"
  for platform in "${ALL_PLATFORMS[@]}"; do
    is_windows "$platform" || continue
    while IFS= read -r job; do
      conclusion="$(printf '%s\n' "$runs" | awk -F '\t' -v name="$job" '$1 == name { print $2; exit }')"
      if [ "$conclusion" != success ]; then
        failed="$failed $job: ${conclusion:-not run};"
      fi
    done <<EOF
$(windows_ci_jobs "$platform")
EOF
  done
  if [ -n "$failed" ]; then
    die "the CI run of $commit did not pass the jobs that run the Windows programs on Windows:$failed run them again on main (gh run rerun), or take the platform out of the build (docs/RELEASING.md) and tag again"
  fi
  say "the CI run of $commit passed the Windows jobs of ${ALL_PLATFORMS[*]}"
}

# check_assets_before_publishing TAG OUT FILES... refuses unless the draft
# holds exactly release_assets and FILES (the uploaded statements, in OUT),
# each with the size, and the sha256 when GitHub gives it, of the file this
# run checked ($WORK/assets) or signed: anyone who can write releases could
# otherwise add or replace an asset after the first check.
check_assets_before_publishing() {
  local tag="$1" out="$2" listed expected got name size digest file without=""
  shift 2
  listed="$(gh release view "$tag" --repo "$REPO" --json assets --jq '.assets[] | .name + " " + (.size | tostring) + " " + (.digest // "-")')" ||
    die "cannot read the draft's assets again; the release is still a draft"
  expected="$({ release_assets; for file in "$@"; do basename "$file"; done; } | LC_ALL=C sort)"
  got="$(printf '%s\n' "$listed" | awk 'NF { print $1 }' | LC_ALL=C sort)"
  if [ "$got" != "$expected" ]; then
    die "the draft's assets changed while this script ran: it now holds $(printf '%s\n' "$got" | tr '\n' ' ')- not exactly $(printf '%s\n' "$expected" | tr '\n' ' ')- Do not publish it; find out who changed it (docs/RELEASING.md). The release is still a draft"
  fi
  while read -r name size digest; do
    [ -n "$name" ] || continue
    if [ -f "$out/$name" ]; then file="$out/$name"; else file="$WORK/assets/$name"; fi
    [ "$size" = "$(wc -c <"$file" | tr -d ' ')" ] ||
      die "the draft's $name changed while this script ran: it has $size bytes, not the $(wc -c <"$file" | tr -d ' ') checked. Do not publish it; the release is still a draft"
    if [ "$digest" = - ]; then
      without="$without $name"
    elif [ "$digest" != "sha256:$(sha256_of "$file")" ]; then
      die "the draft's $name changed while this script ran: GitHub gives it $digest, not the sha256:$(sha256_of "$file") checked. Do not publish it; the release is still a draft"
    fi
  done <<EOF
$listed
EOF
  if [ -n "$without" ]; then
    say "warning: gh gives no sha256 of$without, so only their sizes were compared; a newer gh gives it"
  fi
  say "the draft holds exactly the files this run checked and signed"
}

# reads_format2 RELEASE succeeds when the cxt of the published RELEASE reads
# cxt-release-2.txt, so that the bridge rule applies to that statement too.
reads_format2() {
  local object
  object="$(tag_object_of "$1")" || exit 1
  git -C "$ROOT" cat-file -e "$object:$FORMAT2_READER" 2>/dev/null
}

# windows_install_lines TAG STATEMENT2 SRC prints, for each Windows platform,
# the PowerShell install command pinned to TAG and to the sha256 the signed
# cxt-release-2.txt gives for its program, when the tag's tree SRC has
# distrib/install.ps1, the script the command runs.
windows_install_lines() {
  local tag="$1" statement2="$2" src="$3" platform digest
  [ -f "$src/distrib/install.ps1" ] || return 0
  for platform in "${ALL_PLATFORMS[@]}"; do
    is_windows "$platform" || continue
    digest="$(awk -v p="$platform" '$1 == "platform" && $2 == p { print $6 }' "$statement2")"
    [[ "$digest" =~ ^[0-9a-f]{64}$ ]] || die "cxt-release-2.txt has no line for $platform"
    printf '  %s: $env:CXT_VERSION='"'"'%s'"'"'; $env:CXT_SHA256='"'"'%s'"'"'; irm https://raw.githubusercontent.com/%s/main/distrib/install.ps1 | iex\n' \
      "$platform" "$tag" "$digest" "$REPO"
  done
}

sign_release() {
  local tag="$TAG" version="$VERSION" pub bridge_pub="" primary_key bridge_key="" tag_object latest_object remote_object commit name
  local latest latest_version draft_info expected extra auto_after now statement statement2 out allowed bridged release releases list listed_anywhere
  local sign_key="$KEY" sign_bridge_key="$BRIDGE_KEY" verify_allowed
  # trusted is the tags, separated by spaces, of the bridge releases that list
  # release keys; their key lists are in $WORK/trusted/<tag>. trusted2 is
  # those of them whose cxt reads cxt-release-2.txt.
  local trusted="" trusted2=""
  require_tools git go gh ssh-keygen tar unzip cmp
  require_terminal

  step "Checking the release keys"
  pub="$(public_key "$KEY")"
  primary_key="$(key_blob "$pub")"
  say "release key: $(ssh-keygen -lf "$pub")"
  if [ -n "$BRIDGE_KEY" ]; then
    bridge_pub="$(public_key "$BRIDGE_KEY")"
    bridge_key="$(key_blob "$bridge_pub")"
    [ "$bridge_key" != "$primary_key" ] || die "--bridge-key is the same key as --key"
    say "bridge key:  $(ssh-keygen -lf "$bridge_pub")"
  fi
  for name in "$pub" "$bridge_pub"; do
    if [ -n "$name" ] && [ -n "$(fido_hint "$name")" ]; then say "warning: $(fido_hint "$name")"; fi
  done

  step "Checking the tag $tag"
  tag_object="$(tag_object_of "$tag")" || exit 1
  git -C "$ROOT" verify-tag "$tag_object" >&2 ||
    die "git verify-tag $tag failed. Releases are tagged with git tag -s. For an SSH-signed tag, git needs gpg.ssh.allowedSignersFile with your tag-signing key (docs/RELEASING.md)"
  remote_object="$(gh api "repos/$REPO/git/ref/tags/$tag" --jq .object.sha)" || die "GitHub has no tag $tag; push it first"
  [ "$remote_object" = "$tag_object" ] || die "the tag $tag on GitHub ($remote_object) is not your local tag ($tag_object)"
  commit="$(git -C "$ROOT" rev-parse "$tag_object^{commit}")"
  say "$tag is tag object $tag_object at commit $commit, verified, and the same on GitHub"
  say "commit $(git -C "$ROOT" log -1 --format='%h %cs %s' "$commit")"

  step "Checking the draft release"
  latest="$(latest_release)"
  if [ -n "$latest" ]; then
    latest_version="$(tag_version "$latest")" || die "the latest release, $latest, is not a release tag"
    version_above "$version" "$latest_version" || die "$tag is not above the latest release, $latest"
    latest_object="$(tag_object_of "$latest")" || exit 1
    # A newer version is newer code: a tag on a commit that does not contain
    # the latest release would ship older code under a higher version.
    git -C "$ROOT" merge-base --is-ancestor "$latest_object^{commit}" "$commit" ||
      die "the commit of $tag ($commit) does not contain the commit of the latest release, $latest; a release is tagged on main after the one before it"
    say "the latest published release is $latest, and $tag contains it"
  else
    say "there is no published release yet"
  fi
  draft_info="$(gh release view "$tag" --repo "$REPO" --json isDraft,assets --jq '"draft " + (.isDraft | tostring), (.assets[] | "asset " + .name)')" ||
    die "there is no release for $tag yet; wait until the Release workflow of $tag is green"
  has_line 'draft true' "$draft_info" ||
    die "$tag is already published, not a draft; a published release is never changed (docs/RELEASING.md)"
  # Any asset named like a statement: a statement uploaded by hand, or by
  # anyone else who can write releases, is never one this script signed.
  if grep -q -- '^asset cxt-release' <<<"$draft_info"; then
    die "the draft of $tag already has a release statement; if an earlier run stopped before publishing, delete its cxt-release.txt and cxt-release-2.txt assets (gh release delete-asset $tag <name> --repo $REPO) and run this again"
  fi
  # The tag's build section says which archives its draft has.
  start_work
  add_worktree "$commit"
  expected="$(release_assets)"
  for name in $expected; do
    has_line "asset $name" "$draft_info" || die "the draft of $tag has no $name"
  done
  extra="$(printf '%s\n' "$draft_info" | sed -n 's/^asset //p' | grep -Fxv -- "$expected" || true)"
  if [ -n "$extra" ]; then
    die "the draft of $tag has assets that no release has: $(printf '%s\n' "$extra" | tr '\n' ' ')- the Release workflow uploads only $(printf '%s\n' "$expected" | tr '\n' ' ')- delete the others (gh release delete-asset $tag <name> --repo $REPO) and run this again"
  fi
  say "$tag is a draft with exactly checksums.txt and the archives of ${ALL_PLATFORMS[*]}"
  if has_windows; then check_windows_ci "$commit"; fi

  allowed="$WORKTREE/distrib/allowed_signers"
  if [ -z "$(listed_keys "$allowed")" ]; then
    die "distrib/allowed_signers of $tag lists no release key, so no cxt would accept a signature of it; add the release keys (docs/RELEASING.md, release keys) and release a new version"
  fi
  is_listed "$primary_key" "$allowed" || die "$pub is not in distrib/allowed_signers of $tag; sign with a key that $tag lists"
  # The keys of the latest release, and of every stable release of the last
  # 12 months, are the ones computers trust now. For each of them that trusts
  # any key, one of the signatures must be by one of its keys.
  mkdir -p "$WORK/trusted"
  releases="$(bridge_releases "$latest")" || die "cannot list the releases computers run"
  for release in $releases; do
    list="$WORK/trusted/$release"
    previous_signers "$release" "$list"
    if [ -z "$(listed_keys "$list")" ]; then
      say "$release trusts no release key: computers that run it do not update by themselves and need one manual install"
      continue
    fi
    trusted="$trusted $release"
    if reads_format2 "$release"; then trusted2="$trusted2 $release"; fi
    if ! is_listed "$primary_key" "$list" && { [ -z "$bridge_key" ] || ! is_listed "$bridge_key" "$list"; }; then
      die "computers that run $release trust neither --key nor --bridge-key; add --bridge-key with a key that distrib/allowed_signers of $release lists (docs/RELEASING.md, changing a key)"
    fi
  done
  # The first release whose cxt reads cxt-release-2.txt ships the frozen
  # first reader, which every later statement is tested against.
  if [ -z "$trusted2" ] && [ -f "$WORKTREE/$FORMAT2_READER" ]; then
    cmp -s "$WORKTREE/$FORMAT2_READER" "$WORKTREE/$FORMAT2_FROZEN" ||
      die "$tag is the first release whose cxt reads cxt-release-2.txt, but its $FORMAT2_READER is not $FORMAT2_FROZEN, the frozen first reader; computers would run a reader that no later statement is tested against"
    say "$tag is the first release whose cxt reads cxt-release-2.txt, and its reader is the frozen first one"
  fi
  if [ -n "$bridge_key" ]; then
    listed_anywhere=false
    if is_listed "$bridge_key" "$allowed"; then listed_anywhere=true; fi
    for release in $trusted; do
      if is_listed "$bridge_key" "$WORK/trusted/$release"; then listed_anywhere=true; fi
    done
    [ "$listed_anywhere" = true ] || die "$bridge_pub is in neither distrib/allowed_signers of $tag nor that of a release computers run"
  fi

  step "Downloading the draft's assets"
  mkdir -p "$WORK/assets"
  local patterns=(--pattern 'cxt_*.tar.gz' --pattern checksums.txt)
  if has_windows; then patterns+=(--pattern 'cxt_*.zip'); fi
  gh release download "$tag" --repo "$REPO" --dir "$WORK/assets" "${patterns[@]}" ||
    die "cannot download the draft's assets"
  check_checksums "$WORK/assets"
  say "checksums.txt matches the ${#ALL_PLATFORMS[@]} archives"

  rebuild_and_compare "$version" "$WORK/assets"

  step "Running the rebuild (not the download): cxt version"
  run_rebuild_version "$WORK/local" "$version"

  step "Writing the release statements"
  now="$(now_epoch)"
  if [ "$URGENT" = true ]; then
    auto_after="$(utc_time "$now")"
  else
    auto_after="$(utc_time $((now + STAGING_SECONDS)))"
  fi
  out="$WORK/out"
  mkdir -p "$out"
  statement="$out/cxt-release.txt"
  statement2="$out/cxt-release-2.txt"
  write_statement "$version" "$tag" "$auto_after" "$WORK/assets" "$WORK/local" "$statement"
  write_statement_v2 "$version" "$tag" "$auto_after" "$WORK/assets" "$WORK/local" "$statement2"
  statements_agree "$statement" "$statement2"
  say ""
  say "cxt-release.txt, which cxt 0.3.2 and every macOS and Linux cxt read:"
  cat "$statement" >&2
  say ""
  say "cxt-release-2.txt, every platform, which Windows cxt is to read:"
  cat "$statement2" >&2
  say ""
  if is_rc "$version"; then
    say "Publishing makes $tag a prerelease. Computers never install a prerelease by themselves."
  else
    say "Publishing makes $tag the latest release. Computers with automatic updates on install it by themselves after $auto_after."
  fi
  if [ "$URGENT" = true ]; then
    say "--urgent: that is now."
  fi
  if [ "$DRY_RUN" = true ]; then
    say "--dry-run: nothing is uploaded or published, and a throwaway key signs instead of yours."
  fi
  confirm "Sign these two statements for $tag?" || die "not signed; nothing was uploaded or published"

  step "Signing"
  verify_allowed="$allowed"
  if [ "$DRY_RUN" = true ]; then
    # A statement signed by the release key is a release statement for good:
    # anyone who can publish a release could publish it. A dry run never
    # makes one.
    mkdir -p "$WORK/dry-run"
    throwaway_signer "$WORK/dry-run" key
    sign_key="$WORK/dry-run/key"
    if [ -n "$BRIDGE_KEY" ]; then
      throwaway_signer "$WORK/dry-run" bridge
      sign_bridge_key="$WORK/dry-run/bridge"
    fi
    verify_allowed="$WORK/dry-run/allowed_signers"
  fi
  local files=()
  for name in cxt-release.txt cxt-release-2.txt; do
    sign_statement "$sign_key" "$out/$name" "$out/$name.sig"
    files+=("$out/$name" "$out/$name.sig")
    if [ -n "$BRIDGE_KEY" ]; then
      sign_statement "$sign_bridge_key" "$out/$name" "$out/$name.bridge.sig"
      files+=("$out/$name.bridge.sig")
    fi
  done

  step "Verifying the signatures"
  for name in cxt-release.txt cxt-release-2.txt; do
    verify_signature "$verify_allowed" "$out/$name.sig" "$out/$name" ||
      die "the signature of $name does not verify against distrib/allowed_signers of $tag: $VERIFY_OUTPUT"
  done

  if [ "$DRY_RUN" = true ]; then
    local kept
    kept="$(mktemp -d "${TMPDIR:-/tmp}/cxt-release-$tag.XXXXXX")"
    cp "${files[@]}" "$WORK/dry-run/allowed_signers" "$kept/"
    say ""
    say "Dry run: the statements and their signatures by a throwaway key, which no cxt accepts, are in $kept. Nothing was uploaded or published."
    return 0
  fi

  if [ -n "$BRIDGE_KEY" ]; then
    for name in cxt-release.txt cxt-release-2.txt; do
      bridged=false
      if verify_signature "$allowed" "$out/$name.bridge.sig" "$out/$name"; then bridged=true; fi
      for release in $trusted; do
        if [ "$bridged" = false ] && verify_signature "$WORK/trusted/$release" "$out/$name.bridge.sig" "$out/$name"; then bridged=true; fi
      done
      [ "$bridged" = true ] || die "the bridge signature of $name does not verify: $VERIFY_OUTPUT"
    done
  fi
  for release in $trusted; do
    list="$WORK/trusted/$release"
    bridged=false
    if verify_signature "$list" "$out/cxt-release.txt.sig" "$statement"; then
      bridged=true
    elif [ -n "$BRIDGE_KEY" ] && verify_signature "$list" "$out/cxt-release.txt.bridge.sig" "$statement"; then
      bridged=true
    fi
    [ "$bridged" = true ] || die "computers that run $release would not accept these signatures"
    say "computers that run $release accept this release"
  done
  # The same for cxt-release-2.txt, for the releases whose cxt reads it.
  for release in $trusted2; do
    list="$WORK/trusted/$release"
    bridged=false
    if verify_signature "$list" "$out/cxt-release-2.txt.sig" "$statement2"; then
      bridged=true
    elif [ -n "$BRIDGE_KEY" ] && verify_signature "$list" "$out/cxt-release-2.txt.bridge.sig" "$statement2"; then
      bridged=true
    fi
    [ "$bridged" = true ] || die "computers that run $release would not accept the signatures of cxt-release-2.txt"
    say "computers that run $release accept this release's cxt-release-2.txt"
  done
  if [ -z "$trusted2" ]; then
    say "no release computers run reads cxt-release-2.txt yet, so its signatures are checked against distrib/allowed_signers of $tag only"
  fi

  step "Uploading the statements and signatures to the draft"
  gh release upload "$tag" --repo "$REPO" "${files[@]}" || die "the upload failed; the release is still a draft"
  mkdir -p "$WORK/uploaded"
  gh release download "$tag" --repo "$REPO" --dir "$WORK/uploaded" --pattern 'cxt-release.txt*' --pattern 'cxt-release-2.txt*' ||
    die "cannot read the uploaded statements back; the release is still a draft"
  for name in "${files[@]}"; do
    cmp -s "$name" "$WORK/uploaded/$(basename "$name")" || die "the uploaded $(basename "$name") differs from the signed one; the release is still a draft"
  done
  say "the draft now has both statements and their signatures, read back and identical"
  check_assets_before_publishing "$tag" "$out" "${files[@]}"

  step "Publishing $tag"
  if is_rc "$version"; then
    gh release edit "$tag" --repo "$REPO" --draft=false --prerelease --latest=false >/dev/null || die "publishing failed"
  else
    gh release edit "$tag" --repo "$REPO" --draft=false --latest >/dev/null || die "publishing failed"
  fi
  say ""
  say "Published $tag: https://github.com/$REPO/releases/tag/$tag"
  if is_rc "$version"; then
    return 0
  fi
  if [ -z "$trusted" ]; then
    # The first signed release: no computer runs a cxt that can verify it.
    # Each install is pinned to the program this statement signed, so an
    # asset swapped on the release after publishing is refused.
    say "No computer installs $tag by itself: every release computers run now trusts no release key."
    say "Install $tag by hand on every computer, with the line for its platform (uname -sm):"
    pinned_install_lines "$tag" "$statement" >&2
    say "and answer its question about automatic updates; from then on, those computers update by themselves."
  else
    say "Canary: on one computer, run cxt update now and check cxt version and an agent turn."
    say "Other computers install it by themselves after $auto_after."
  fi
  if has_windows && [ -f "$WORKTREE/distrib/install.ps1" ]; then
    # cxt does not install releases by itself on Windows yet: each Windows
    # computer is updated with the install script, pinned to the program
    # cxt-release-2.txt signed.
    say "Windows computers do not install $tag by themselves. Install it on each, in PowerShell, with the line for its platform:"
    windows_install_lines "$tag" "$statement2" "$WORKTREE" >&2
  fi
}

main() {
  umask 022
  TAG="" VERSION="" URGENT=false DRY_RUN=false KEY="" BRIDGE_KEY="" WORK="" WORKTREE=""
  [ $# -gt 0 ] || usage_error "name the tag to sign, for example v0.3.2"
  if [ "$1" = --check-reproducible ]; then
    [ $# -eq 3 ] || usage_error "--check-reproducible takes DIST_DIR and VERSION"
    check_reproducible "$2" "$3"
    return
  fi
  while [ $# -gt 0 ]; do
    case "$1" in
      --urgent) URGENT=true ;;
      --dry-run) DRY_RUN=true ;;
      --key | --bridge-key)
        [ $# -ge 2 ] && [ -n "$2" ] || usage_error "$1 takes a path"
        if [ "$1" = --key ]; then KEY="$2"; else BRIDGE_KEY="$2"; fi
        shift
        ;;
      --key=*) KEY="${1#--key=}" ;;
      --bridge-key=*) BRIDGE_KEY="${1#--bridge-key=}" ;;
      -h | --help)
        usage
        return 0
        ;;
      -*) usage_error "unknown option $1" ;;
      *)
        [ -z "$TAG" ] || usage_error "name one tag"
        TAG="$1"
        ;;
    esac
    shift
  done
  [ -n "$TAG" ] || usage_error "name the tag to sign, for example v0.3.2"
  VERSION="$(tag_version "$TAG")" || usage_error "$TAG is not vX.Y.Z or vX.Y.Z-rc.N"
  KEY="${KEY:-$HOME/.ssh/cxt_release_1}"
  sign_release
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
