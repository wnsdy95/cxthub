#!/usr/bin/env bash
# Runs every agent hook command that this cxt writes against older cxt
# releases, and checks that each exits 0 and prints nothing.
#
# A hook command is written into the user's home folder (~/.claude/settings.json,
# ~/.codex/hooks.json), which dotfiles carry to other computers and which a
# desktop app may run with an older cxt first on its PATH. Claude Code reads
# exit status 2 from a prompt hook as "block this prompt" and from a Stop hook
# as "do not stop", so an older cxt must take what this one writes as nothing
# to do.
#
# Usage: scripts/test-hook-compat.sh <tag>...   (e.g. v0.3.0 v0.3.1)
set -euo pipefail

if [ "$#" -eq 0 ]; then
  echo "usage: $0 <tag>..." >&2
  exit 2
fi
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# This cxt, and the commands it writes.
(cd "$ROOT/cli" && go build -o "$TMP/cxt-new" ./cmd/cxt)
HOME_NEW="$TMP/home-new"
mkdir -p "$HOME_NEW/.claude" "$HOME_NEW/.codex"
HOME="$HOME_NEW" USERPROFILE="$HOME_NEW" "$TMP/cxt-new" hooks install --user >/dev/null
python3 - "$HOME_NEW/.claude/settings.json" "$HOME_NEW/.codex/hooks.json" >"$TMP/commands" <<'PY'
import json, sys
for path in sys.argv[1:]:
    for entries in json.load(open(path))["hooks"].values():
        for entry in entries:
            for hook in entry["hooks"]:
                command = hook["command"]
                # The home folder's commands run the installed cxt by its
                # path and fall back to "exec cxt hook ..." from PATH, which
                # is what an older cxt first on PATH runs.
                if " exec cxt hook " in command:
                    command = command[command.rindex(" exec cxt hook ") + len(" exec "):]
                if command.startswith("cxt hook "):
                    print(command)
PY
count="$(wc -l <"$TMP/commands" | tr -d ' ')"
if [ "$count" != 8 ]; then
  echo "expected 8 hook commands, found $count:" >&2
  cat "$TMP/commands" >&2
  exit 1
fi

failed=0
run_all() { # <label> <binary>
  local label="$1" binary="$2" home="$TMP/home-$1" folder="$TMP/folder-$1"
  mkdir -p "$home" "$folder"
  while IFS= read -r command; do
    # shellcheck disable=SC2086 # the command is split into its arguments
    set -- ${command#cxt }
    local out="$TMP/out" err="$TMP/err" code=0
    printf '{"session_id":"11111111-1111-4111-8111-111111111111","cwd":"%s","prompt":"hello"}' "$folder" |
      (cd "$folder" && HOME="$home" USERPROFILE="$home" CXT_AUTO_UPDATE=off "$binary" "$@") >"$out" 2>"$err" || code=$?
    if [ "$code" != 0 ] || [ -s "$out" ]; then
      echo "✗ $label: '$command' exited $code, stdout $(wc -c <"$out") bytes: $(head -c 200 "$err")"
      failed=1
    else
      echo "✓ $label: $command"
    fi
  done <"$TMP/commands"
}

run_all new "$TMP/cxt-new"
for tag in "$@"; do
  if ! git -C "$ROOT" rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
    git -C "$ROOT" fetch -q --no-tags --depth=1 origin "refs/tags/$tag:refs/tags/$tag"
  fi
  mkdir -p "$TMP/src-$tag"
  git -C "$ROOT" archive "$tag" cli | tar -x -C "$TMP/src-$tag"
  (cd "$TMP/src-$tag/cli" && go build -o "$TMP/cxt-$tag" ./cmd/cxt)
  run_all "$tag" "$TMP/cxt-$tag"
done
if [ "$failed" != 0 ]; then
  echo "HOOK COMPATIBILITY: FAILED ✗"
  exit 1
fi
echo "HOOK COMPATIBILITY: PASSED ✓"
