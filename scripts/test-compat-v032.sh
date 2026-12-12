#!/usr/bin/env bash
# Negative controls for scripts/compat-v032.sh: the check must fail, at the
# step and for the reason expected, on a release that would strand
# computers. Each control is a copy of this working tree with one change
# that its own unit tests do not all catch:
#
#   wrong-version          `cxt version` prints another version: 0.3.2's
#                          smoke test refuses release N (hop 1);
#   refuses-statements     release N's parser refuses every release
#                          statement: 0.3.2 installs N, and N then installs
#                          nothing (hop 2, once N+1 is published);
#   self-identity          release N reads its own file through a no-follow
#                          open of /proc/self/exe (platform.OpenNoFollow), as
#                          a shared helper might:
#                          the selfupdate tests pass and 0.3.2 installs N,
#                          and N then refuses every later release as "no
#                          longer this program" (hop 2);
#   collector-skips-update release N's collector no longer runs its update
#                          step: on a computer where nobody runs a cxt
#                          command, N never checks again (hop 2, computer A);
#   waits-for-notice       release N installs nothing while the notice of
#                          the last automatic install is unshown: on such a
#                          computer, where 0.3.2 installed N by itself and no
#                          command ever shows that notice, N never checks
#                          again (hop 2, computer A);
#   command-starts-no-check  a command of release N starts `cxt update-check`
#                          instead of `cxt git-hook update-check`: where no
#                          collector runs, N never checks again (hop 2,
#                          computer B);
#   archive-renamed        .goreleaser.yaml names the archives with the
#                          version: 0.3.2 would find no archive for its
#                          platform in a release built from it, and the
#                          check refuses to pack other archives than the
#                          release would publish.
#
#   bash scripts/test-compat-v032.sh
#
# It runs scripts/compat-v032.sh once per control; set CXT_COMPAT_GOCACHE to
# share the Go build cache with a run of the check itself. Same needs as the
# check: Linux, not root, the v0.3.2 tag.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=compat-v032.sh
source "$ROOT/scripts/compat-v032.sh"

WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/cxt-compat-test.XXXXXX")"
trap 'chmod -R u+w "$WORKDIR" 2>/dev/null || true; rm -rf "$WORKDIR"' EXIT
export CXT_COMPAT_GOCACHE="${CXT_COMPAT_GOCACHE:-$WORKDIR/gocache}"
failures=0

# broken_tree NAME FILE OLD NEW copies this working tree to WORKDIR/NAME and
# replaces the one occurrence of OLD in FILE with NEW.
broken_tree() {
  local dir="$WORKDIR/$1"
  copy_source "$ROOT" "$dir"
  python3 -I - "$dir/$2" "$3" "$4" <<'PY'
import sys
path, old, new = sys.argv[1:4]
text = open(path).read()
if text.count(old) != 1:
    sys.exit("%s: the text this control changes occurs %d times, not once; update scripts/test-compat-v032.sh" % (path, text.count(old)))
open(path, "w").write(text.replace(old, new))
PY
}

# control NAME FAIL_RE [PASS_RE...]: the check, run on WORKDIR/NAME, exits 1
# with a line "FAIL <FAIL_RE>", and the steps of the hops it passed before
# are exactly PASS_RE..., in this order: each "PASS hop ..." line matches
# "PASS <PASS_RE>".
control() {
  local name="$1" fail_re="$2" log="$WORKDIR/$1.log" status=0 problem="" i=0 pass_re
  shift 2
  bash "$ROOT/scripts/compat-v032.sh" --source "$WORKDIR/$name" >"$log" 2>&1 || status=$?
  local passed=()
  mapfile -t passed < <(grep -E '^PASS hop ' "$log" || true)
  if [ "$status" -ne 1 ]; then
    problem="exited with status $status, not 1"
  elif ! grep -Eq "^FAIL $fail_re" "$log"; then
    problem="did not fail with: FAIL $fail_re"
  elif [ "${#passed[@]}" -ne $# ]; then
    problem="passed ${#passed[@]} steps of the hops before it failed, not $#"
  else
    for pass_re in "$@"; do
      if ! printf '%s\n' "${passed[$i]}" | grep -Eq "^PASS $pass_re"; then
        problem="passed '${passed[$i]}' where it should pass: $pass_re"
        break
      fi
      i=$((i + 1))
    done
  fi
  if [ -n "$problem" ]; then
    failures=$((failures + 1))
    printf 'not ok - %s: the check %s\n' "$name" "$problem"
    sed 's/^/    /' "$log"
  else
    printf 'ok - %s: %s\n' "$name" "$(grep -E '^FAIL ' "$log" | head -n 1)"
  fi
  # Each run's own scratch folder is gone; the copy of the tree goes too.
  chmod -R u+w "${WORKDIR:?}/$name" 2>/dev/null || true
  rm -rf "${WORKDIR:?}/$name"
}

# The steps of the check, as its PASS and FAIL lines name them.
hop1='hop 1 \([0-9.]+ -> [0-9.]+\)'
hop2='hop 2 \([0-9.]+ -> [0-9.]+\)'
a_installs_n="$hop1, computer A: 0\.3\.2's collector verified"
a_finds_n_newest="$hop2, computer A: a day later [0-9.]+'s collector checked, on the state 0\.3\.2's automatic install left, and found [0-9.]+ up to date"
a_installs_n1="$hop2, computer A: a day after [0-9.]+ was published, [0-9.]+'s collector installed it"
b_command_installs_n="$hop1, computer B: the check 0\.3\.2's next command started installed"
b_undo_to_032="$hop1, computer B: [0-9.]+'s cxt update --undo put 0\.3\.2 back"
b_update_installs_n="$hop1, computer B: 0\.3\.2's cxt update installed"

broken_tree wrong-version cli/cmd/cxt/main.go \
  'fmt.Println("cxt", versionOf(version, info, ok))' \
  'fmt.Println("cxt", versionOf(version, info, ok)+".1")'
control wrong-version \
  "$hop1, computer A, 0\.3\.2's collector: the automatic update check ended with: verification-failed .*cxt version.* printed .*\.1"

broken_tree refuses-statements cli/internal/domain/release_statement.go \
  '	if len(text) == 0 || len(text) > ReleaseStatementLimit {' \
  '	if len(text) > 0 {
		return fail("deliberately broken: this cxt refuses every statement")
	}
	if len(text) == 0 || len(text) > ReleaseStatementLimit {'
# While N is the newest release, N's check reads no statement.
control refuses-statements \
  "$hop2, computer A, [0-9.]+'s collector a day after [0-9.]+ was published: the automatic update check ended with: verification-failed .*deliberately broken" \
  "$a_installs_n" "$a_finds_n_newest"

broken_tree self-identity cli/internal/adapters/selfupdate/install.go \
  '	info, err := os.Stat(name)
	if err != nil {
		return Identity{}
	}
	return identityAt(name, info)' \
  '	f, err := platform.OpenNoFollow(name, os.O_RDONLY, 0)
	if err != nil {
		return Identity{}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Identity{}
	}
	return identityAt(name, info)'
control self-identity \
  "$hop2, computer A, [0-9.]+'s collector a day after [0-9.]+ was published: the automatic update check ended with: no-longer-this-program " \
  "$a_installs_n" "$a_finds_n_newest"

broken_tree collector-skips-update cli/cmd/cxt/main.go \
  '		clictr.AutoUpdate = func(ctx context.Context) bool { return lazyUpdater().Automatic(ctx) }
' ''
control collector-skips-update \
  "$hop2, computer A, [0-9.]+'s collector a day later: no update check ran" \
  "$a_installs_n"

broken_tree waits-for-notice cli/internal/app/self_update.go \
  '	now := s.now()
	if state := s.store.Load(); !s.rollbackDue(mode, state, now) && !checkDue(sw, state, now) {' \
  '	now := s.now()
	if state := s.store.Load(); state.Notice != nil && state.Notice.Kind == "installed" {
		return false
	}
	if state := s.store.Load(); !s.rollbackDue(mode, state, now) && !checkDue(sw, state, now) {'
control waits-for-notice \
  "$hop2, computer A, [0-9.]+'s collector a day later: no update check ran" \
  "$a_installs_n"

broken_tree command-starts-no-check cli/internal/adapters/delivery/cli/update.go \
  'spawnDetached(updateCheckDir, "git-hook", UpdateCheckHook)' \
  'spawnDetached(updateCheckDir, UpdateCheckHook)'
control command-starts-no-check \
  "$hop2, computer B, [0-9.]+'s cxt remote two days after the last check: no update check ran" \
  "$a_installs_n" "$a_finds_n_newest" "$a_installs_n1" "$b_command_installs_n" "$b_undo_to_032" "$b_update_installs_n"

broken_tree archive-renamed .goreleaser.yaml \
  'formats: [tar.gz]
    name_template: "cxt_{{ .Os }}_{{ .Arch }}"' \
  'formats: [tar.gz]
    name_template: "cxt_{{ .Version }}_{{ .Os }}_{{ .Arch }}"'
control archive-renamed \
  "the archives section of \.goreleaser\.yaml is not the one this check packs"

if [ "$failures" -ne 0 ]; then
  printf '%d negative control(s) of scripts/compat-v032.sh did not fail as they must\n' "$failures"
  exit 1
fi
printf 'all negative controls of scripts/compat-v032.sh fail as they must\n'
