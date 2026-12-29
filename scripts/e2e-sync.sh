#!/usr/bin/env bash
# cxthub hook-to-server E2E — real cxtd and cxt binaries, real Git hooks.
#
# What a hook does is wake a detached collector, which reads the session
# records of the agent tools and Git and uploads what changed. This suite runs
# that whole chain, and nothing in it calls the collector directly:
#
#   A. cxt setup            → the mark, five Git hooks, agent hooks, a registered repository, automatic upload said on
#   B. git commit           → post-commit hook → collector → the session is on the server
#   C. a session goes on    → an agent hook wakes the collector → the report grows
#   D. a linked worktree    → its commit is collected through the shared hooks
#   E. hooks of an earlier version → replaced the first time one runs; Git is never stopped
#   F. segments.auto off    → nothing is sent, cxt doctor says why, and setup says it is off
#   G. a folder not set up  → hooks leave it alone
#   H. removed commands     → unknown commands, not silent successes
#   I. a server with a GitHub App → setup and cxt doctor say that the repository is not connected
#   J. a repository stored under another address than the server's → an operator moves it there, and setup follows
#
# Run with isolated TMP, HOME, and a randomized port; no local state is retained.
# CXT_E2E_DSN=<disposable PostgreSQL DSN> exercises production storage instead of FS.
set -u

# A fixture must not claim the host desktop app's real command session.
unset CODEX_THREAD_ID CODEX_SESSION_ID

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
. "$ROOT/scripts/e2e-isolate.sh"
TMP="$(e2e_temp_dir)" || { echo "no temporary folder"; exit 1; }
PORT=$((19100 + RANDOM % 800))
B="http://127.0.0.1:$PORT/api/v1"
ORIGIN="http://127.0.0.1:$PORT"
FAIL=0
SRV_PID=""
SRV2_PID=""
LPID=""

# BEGIN fixture job cleanup (also exercised without launching cxt).
fixture_job_active() {
  local wanted="$1" candidate
  for candidate in $(jobs -pr; jobs -ps); do
    [ "$candidate" = "$wanted" ] && return 0
  done
  return 1
}
# Only a running job started by this shell may be signalled. Never trust PID files.
finish_fixture_job() {
  local owned_pid="$1" running end=$((SECONDS + 30))
  [ -n "$owned_pid" ] || return 0
  case " ${CLEANUP_UNFINISHED:-} " in *" $owned_pid "*) return 1;; esac
  for running in $(jobs -pr); do
    if [ "$running" = "$owned_pid" ]; then kill -TERM "$owned_pid" 2>/dev/null || true; fi
  done
  while fixture_job_active "$owned_pid"; do
    if [ "$SECONDS" -ge "$end" ]; then
      echo "fixture cleanup incomplete: owned pid=$owned_pid did not exit" >>"$TMP/fixture-cleanup.out"
      CLEANUP_UNFINISHED="${CLEANUP_UNFINISHED:-} $owned_pid"
      FAIL=1; CXT_E2E_KEEP_TMP=1; return 1
    fi
    sleep 0.05
  done
  wait "$owned_pid" 2>/dev/null || true
}
# END fixture job cleanup.
# Reap the server immediately after killing it to avoid shell "Terminated" noise.
# Preserve the isolated fixture on demand so hook diagnostics are still
# inspectable after the script exits.
cleanup() {
  local test_status=$?
  if ! finish_fixture_job "$LPID"; then
    [ "$test_status" -ne 0 ] || test_status=1
  fi
  if [ "$FAIL" -ne 0 ] && [ "$test_status" -eq 0 ]; then test_status=1; fi
  if [ "$test_status" -ne 0 ] || [ "$FAIL" -ne 0 ]; then CXT_E2E_KEEP_TMP=1; fi
  if { [ "$test_status" -ne 0 ] || [ "$FAIL" -ne 0 ]; } && [ -n "${CXT_E2E_DIAGNOSTICS_DIR:-}" ]; then
    python3 "$ROOT/scripts/e2e-collect-diagnostics.py" "$TMP" "$CXT_E2E_DIAGNOSTICS_DIR" || echo "Could not collect E2E failure diagnostics" >&2
  fi
  [ -n "$SRV_PID" ] && kill "$SRV_PID" 2>/dev/null && wait "$SRV_PID" 2>/dev/null
  [ -n "${SRV2_PID:-}" ] && kill "$SRV2_PID" 2>/dev/null && wait "$SRV2_PID" 2>/dev/null
  if [ "${CXT_E2E_KEEP_TMP:-0}" = 1 ]; then
    echo "SYNC E2E fixture preserved: $TMP"
  else
    rm -rf "$TMP"
  fi
  exit "$test_status"
}
trap cleanup EXIT

expect() { # expect <description> <actual> <expected>
  if [ "$#" -ne 3 ]; then echo "  ✗ ${1:-unnamed assertion}: expected 3 arguments, got $#"; FAIL=1; return; fi
  if [ "$2" = "$3" ]; then echo "  ✓ $1"; else echo "  ✗ $1  (got=$2 want=$3)"; FAIL=1; fi
}
jget() { python3 -c "import json,sys;print(json.load(sys.stdin)$1)"; }
ccurl() { command curl -H "Origin: $ORIGIN" -H 'X-Cxt-CSRF: 1' "$@"; }

# until_true <seconds> <command...> — poll instead of sleeping a fixed time: the
# collector is detached from the hook that woke it.
until_true() {
  local end=$((SECONDS + $1)); shift
  while [ "$SECONDS" -lt "$end" ]; do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 0.2
  done
  return 1
}

echo "── build(isolated bin) · server start :$PORT"
server_build=(go build -o "$TMP/bin/cxtd")
if [ -n "${CXT_E2E_DSN:-}" ]; then server_build+=(-tags postgres); fi
( cd "$ROOT/backend" && "${server_build[@]}" ./cmd/cxtd ) || { echo "cxtd build failed"; exit 1; }
if [ -n "${CXT_E2E_DSN:-}" ]; then
  ( cd "$ROOT/backend" && go build -tags postgres -o "$TMP/bin/cxt-admin" ./cmd/cxt-admin ) || { echo "cxt-admin build failed"; exit 1; }
fi
( cd "$ROOT/cli" && go build -o "$TMP/bin/cxt" ./cmd/cxt ) || { echo "cxt build failed"; exit 1; }
PATH="$(e2e_path "$TMP/bin" "$TMP/path")" || { echo "PATH without another cxt failed"; exit 1; }
export PATH
export HOME="$TMP/home"; mkdir -p "$HOME"
export XDG_CACHE_HOME="$HOME/.cache"
unset CXT_REMOTE CXT_TOKEN
git config --global user.email e2e@test.local
git config --global user.name E2E
git config --global init.defaultBranch main

if [ -n "${CXT_E2E_DSN:-}" ]; then
  CXT_ENV_FILE=/dev/null CXT_POSTGRES_DSN="$CXT_E2E_DSN" \
    CXT_MIGRATIONS_DIR="$ROOT/schemas/db/migrations" \
    "$TMP/bin/cxt-admin" migrate --apply || { echo "fixture migration setup failed" >&2; exit 1; }
fi

fixture_server=(env CXT_ENV_FILE=/dev/null CXT_AUTH=dev CXT_POSTGRES_DSN="${CXT_E2E_DSN:-}" \
  CXT_MIGRATIONS_DIR="$ROOT/schemas/db/migrations" CXT_PUBLIC_URL="$ORIGIN" \
  CXT_COOKIE_SECURE=0 CXT_COOKIE_DOMAIN= CXT_CORS_ORIGINS="$ORIGIN" \
  RESEND_API_KEY= \
  "$TMP/bin/cxtd" serve --addr 127.0.0.1:$PORT --data "$TMP/data")
"${fixture_server[@]}" >"$TMP/srv.log" 2>&1 &
SRV_PID=$!
SERVER_READY=0
for i in $(seq 1 30); do
  kill -0 "$SRV_PID" 2>/dev/null || break
  if curl -sf -o /dev/null "$B/repos"; then SERVER_READY=1; break; fi
  sleep 0.3
done
if [ "$SERVER_READY" != 1 ]; then
  echo "fixture server did not become ready; authentication was not attempted" >&2
  tail -20 "$TMP/srv.log" >&2
  exit 1
fi

J="$TMP/a.jar"
SUFFIX="$(date +%s)$RANDOM"
ccurl -s -c "$J" -X POST "$B/auth/session" -H "Authorization: Bearer dev:sync$SUFFIX@t.io:Sync" >/dev/null
SLUG=$(ccurl -sb "$J" -X POST "$B/repositories" -H 'Content-Type: application/json' -d "{\"name\":\"Sync$SUFFIX\"}" | jget "['slug']")
OWN=$(curl -sb "$J" "$B/me" | jget "['username']")
REMOTE="$ORIGIN/$OWN/$SLUG"
git init -q --bare "$TMP/bare.git"

project_dir() { echo "$HOME/.claude/projects/$(python3 -c "import re,sys;print(re.sub(r'[^A-Za-z0-9]','-',sys.argv[1]))" "$1")"; }
# at <minutes> — a moment that many minutes after an hour from now. The hour keeps the synthetic sessions away
# from the commits the suite makes at the clock's own time, however slowly it runs: a commit made while a
# session's command ran in the same folder is that session's.
at() { python3 -c 'import datetime,sys;print((datetime.datetime.now(datetime.timezone.utc).replace(microsecond=0)+datetime.timedelta(hours=1,minutes=int(sys.argv[1]))).strftime("%Y-%m-%dT%H:%M:%SZ"))' "$1"; }
# commit_at <moment> <message> — a commit made at that moment, through the real hooks.
commit_at() { GIT_AUTHOR_DATE="$1" GIT_COMMITTER_DATE="$1" git commit -q --allow-empty -m "$2"; }
# claude_session <cwd> <session> <branch> <commit> <moment of the commit> — a
# synthetic Claude Code session whose command ran while that commit was made
# and printed its number.
claude_session() {
  mkdir -p "$(project_dir "$1")"
  python3 - "$1" "$2" "$3" "$4" "$5" >"$(project_dir "$1")/$2.jsonl" <<'PYSESSION'
import datetime, json, sys
cwd, session, branch, sha, committed = sys.argv[1:6]
start = datetime.datetime.strptime(committed, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc) - datetime.timedelta(seconds=5)
def line(kind, uuid, second, content, prompt=None):
    at = (start + datetime.timedelta(seconds=second)).strftime("%Y-%m-%dT%H:%M:%S.000Z")
    entry = {"type": kind, "uuid": uuid, "sessionId": session, "timestamp": at, "cwd": cwd, "gitBranch": branch, "message": {"content": content}}
    if prompt:
        entry["promptId"] = prompt
    print(json.dumps(entry))
# Records are told apart by their identifiers: a record with an identifier
# another session already holds is a copy, and counts for that session only.
line("user", session + "-m1", 0, "commit it", session + "-p1")
line("assistant", session + "-m2", 1, [{"type": "tool_use", "id": session + "-call-1", "name": "Bash"}])
line("user", session + "-m3", 6, [{"type": "tool_result", "tool_use_id": session + "-call-1", "content": "[%s %s] synthetic commit" % (branch, sha[:7])}], session + "-p1")
line("assistant", session + "-m4", 7, [{"type": "text", "text": "committed"}])
PYSESSION
}
# session_goes_on <cwd> <session> <branch> <uuid> <moment> — one more prompt in a session.
session_goes_on() {
  printf '%s\n' '{"type":"user","uuid":"'"$4"'","sessionId":"'"$2"'","timestamp":"'"$5"'","cwd":"'"$1"'","gitBranch":"'"$3"'","promptId":"'"$4"'","message":{"content":"one more thing"}}' >>"$(project_dir "$1")/$2.jsonl"
}
on_server() { curl -fsSb "$J" "$B/repos/$RID/anchored-sessions/claude/$1"; }
revision() { on_server "$1" | jget "['revision']"; }
revision_is() { [ "$(revision "$1" 2>/dev/null)" = "$2" ]; }
# The collector spaces its runs at least ten seconds apart. The suite moves the last run
# back instead of waiting.
STATE=""
rewind() {
  [ -f "$STATE" ] && python3 - "$STATE" <<'PYREWIND'
import json, sys
state = json.load(open(sys.argv[1]))
if state.get("last_run"):
    state["last_run"]["at"] = "2026-01-01T00:00:00Z"
    json.dump(state, open(sys.argv[1], "w"))
PYREWIND
  return 0
}
collector_idle() { ! pgrep -f "git-hook segment-collect" >/dev/null 2>&1; }
# quiet — wait until no collector runs or waits, then let the next wake run at
# once. A wake that arrives while a collector runs is answered by one more run
# after the pause between runs, so the suite wakes one collector at a time.
quiet() { until_true 150 collector_idle; rewind; }

echo "── A. cxt setup: the mark, the hooks and a registered repository"
mkdir -p "$TMP/repo"; cd "$TMP/repo" || exit 1
git init -q; git remote add origin "$TMP/bare.git"
git commit -q --allow-empty -m "before cxt"
CXT_NO_BROWSER=1 cxt login --server "$ORIGIN" >"$TMP/login.out" 2>&1 &
LPID=$!
DCODE=""
for i in $(seq 1 40); do
  DCODE=$(grep -o '[B-Z2-9]\{3\}-[B-Z2-9]\{3\}' "$TMP/login.out" 2>/dev/null | head -1)
  [ -n "$DCODE" ] && break; sleep 0.25
done
expect "device flow code output" "$([ -n "$DCODE" ] && echo yes)" yes
ccurl -sb "$J" -X POST "$B/auth/device/approve" -H 'Content-Type: application/json' -d "{\"code\":\"$DCODE\"}" >/dev/null
wait "$LPID"; LPID=""
mkdir -p "$HOME/.codex" "$HOME/.claude"
printf '%s\n' '{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"my-custom-hook","timeout":5}]}]}}' > "$HOME/.codex/hooks.json"
printf '#!/bin/sh\necho user-hook-ran >> "%s"\n' "$TMP/user-hook.log" > .git/hooks/post-commit; chmod +x .git/hooks/post-commit
cxt setup "$REMOTE" --no-login >"$TMP/setup.out" 2>&1
expect "setup succeeds" "$?" 0
expect "setup writes the mark" "$([ -f .cxt/HEAD ] && echo yes)" yes
expect "setup registers the remote" "$(grep -c 'origin' .cxt/config)" 1
expect "setup installs five Git hooks, each of which only wakes" "$(cat .git/hooks/post-commit .git/hooks/post-checkout .git/hooks/post-merge .git/hooks/post-rewrite .git/hooks/pre-push 2>/dev/null | grep -cF 'git-hook wake "${0##*/}" "$PPID" </dev/null')" 5
expect "setup installs no reference-transaction hook" "$([ ! -e .git/hooks/reference-transaction ] && echo yes)" yes
expect "setup keeps the user's own hook for chaining" "$(grep -c user-hook-ran .git/hooks/post-commit.pre-cxt)" 1
expect "setup merges the Claude hooks" "$(grep -c 'cxt hook --provider claude --event UserPromptSubmit' .claude/settings.json 2>/dev/null)" 1
expect "setup merges the Codex hooks and keeps the user's" "$(grep -c 'cxt hook --provider codex --event Stop' "$HOME/.codex/hooks.json") $(grep -c 'my-custom-hook' "$HOME/.codex/hooks.json")" "1 1"
expect "setup says that automatic upload is on, and how to stop it" "$(grep -cF '✓ automatic upload on: ' "$TMP/setup.out") $(grep -cF '(to stop it: cxt config segments.auto off)' "$TMP/setup.out")" "1 1"
RID="$(curl -fsSb "$J" "$B/repos?repository=$(curl -fsSb "$J" "$B/repositories" | jget "[0]['id']")" | jget "[0]['id']")"
expect "the repository is registered on the server" "$([ -n "$RID" ] && echo yes)" yes
expect "setup uploads nothing by itself" "$(curl -fsSb "$J" "$B/repos/$RID/anchored-sessions" | python3 -c 'import json,sys;print(len(json.load(sys.stdin) or []))')" 0
expect "setup adds the user-level Claude hooks and lists the repository" "$(grep -c 'cxt hook --provider claude --event Stop@user' "$HOME/.claude/settings.json") $(grep -cF "\"$(cd "$PWD" && pwd -P)\"" "$HOME/.cxt/repositories.json")" "1 1"
H1=$(cat "$HOME/.codex/hooks.json" "$HOME/.claude/settings.json" .claude/settings.json .git/hooks/post-commit | shasum)
cxt setup --no-login >"$TMP/setup2.out" 2>&1
expect "setup again changes nothing and says so" "$(cat "$HOME/.codex/hooks.json" "$HOME/.claude/settings.json" .claude/settings.json .git/hooks/post-commit | shasum) $(grep -c 'already registered' "$TMP/setup2.out")" "$H1 3"
STATE="$(git rev-parse --absolute-git-dir)/cxt/collector-v1.json"

echo "── B. git commit: the hook wakes the collector, and the session is on the server"
# The session below is recorded after automatic reading begins, which is now.
T1="$(at 2)"
commit_at "$T1" "first with cxt"
until_true 20 test -f "$STATE"
expect "the commit ran the user's hook and then woke the collector" "$(grep -c user-hook-ran "$TMP/user-hook.log") $([ -f "$STATE" ] && echo woke)" "1 woke"
SHA1="$(git rev-parse HEAD)"
claude_session "$PWD" sync-one main "$SHA1" "$T1"
quiet
git commit -q --allow-empty -m "second with cxt"
expect "a session recorded after setup is uploaded without being asked" "$(until_true 30 on_server sync-one && on_server sync-one | python3 -c 'import json,sys;r=json.load(sys.stdin);b=r["body"];print(r["revision"],len(b["segments"]),b["segments"][0]["commits"][0]["rule"],bool(b.get("content")))')" "1 1 printed-number True"
expect "the commit leads to the session" "$(curl -fsSb "$J" "$B/repos/$RID/anchored-commits/$SHA1" | python3 -c 'import json,sys;r=json.load(sys.stdin);print(len(r),r[0]["session_id"])')" "1 sync-one"
# The conversation that was uploaded is read back and searched through the
# server, with nothing but the worker that finishes an upload running.
expect "the uploaded conversation is read back through the session" "$(curl -fsSb "$J" "$B/repos/$RID/anchored-sessions/claude/sync-one/events?offset=0" | python3 -c 'import json,sys;r=json.load(sys.stdin);t=json.dumps(r["events"]);print(len(r["events"])>0, "commit it" in t, "committed" in t)')" "True True True"
expect "a word of the conversation is found by the search" "$(until_true 20 sh -c 'curl -fsSb "$0" "$1/repos/$2/anchored-search?q=committed" | grep -q "\"segment\"" ' "$J" "$B" "$RID"; curl -fsSb "$J" "$B/repos/$RID/anchored-search?q=committed" | python3 -c 'import json,sys;r=json.load(sys.stdin);print(len([h for h in r["hits"] if h["kind"]=="segment"])>0)')" "True"
quiet
expect "a copy of what was sent is kept under .cxt/sessions, marked automatic" "$(cxt log claude sync-one --json | python3 -c 'import json,sys;l=json.load(sys.stdin)["sessions"][0]["log"];print(len(l)>0, all(e.get("automatic") for e in l))')" "True True"
expect "the diagnosis finds nothing that does not fit" "$(cxt doctor --json | python3 -c 'import json,sys;print(len([f for f in json.load(sys.stdin).get("findings") or [] if f["code"]!="codex-hooks-not-run"]))')" 0

echo "── C. an agent hook wakes the collector too"
session_goes_on "$PWD" sync-one main m5 "$(at 3)"
quiet
printf '%s' "{\"session_id\":\"sync-one\",\"cwd\":\"$PWD\"}" | cxt hook --provider claude --event Stop
expect "the agent hook succeeds" "$?" 0
expect "the session that went on is uploaded again" "$(until_true 30 revision_is sync-one 2 && revision sync-one)" 2

echo "── C2. a push wakes the collector when it has ended, and that run asks the server about the Git host"
# Git runs pre-push before the push and has no hook after it. The hook names the Git process that runs it, the one
# that pushes, and the collector is woken when that process has ended: its run then finds origin's branches changed
# in this clone, and asks the server to read the Git host. Without being asked the server reads it only every few
# hours. The origin here takes three seconds to receive a push, and no collector runs in that time. This server
# knows no Git host for the repository and says so; the collector remembers the branches it asked about either way.
# The commit pushed is no session's, so nothing else changes.
asked_remote_read() { python3 -c 'import json,sys;sys.exit(0 if json.load(open(sys.argv[1])).get("origin_branches") else 1)' "$STATE" 2>/dev/null; }
last_run_at() { python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["last_run"]["at"])' "$STATE" 2>/dev/null; }
printf '#!/bin/sh\nsleep 3\n' > "$TMP/bare.git/hooks/pre-receive"; chmod +x "$TMP/bare.git/hooks/pre-receive"
PROBE="$(git commit-tree "$(git rev-parse 'HEAD^{tree}')" -m "no session made this" </dev/null)"
quiet
REWOUND="$(last_run_at)"
expect "before any push the server was not asked" "$(asked_remote_read && echo asked || echo not asked)" "not asked"
git push -q origin "$PROBE:refs/heads/probe" 2>"$TMP/push.err" &
PUSHPID=$!
sleep 1.5
expect "while the push goes on no collector runs" "$([ -n "$REWOUND" ] && [ "$(last_run_at)" = "$REWOUND" ] && echo did not run) $(asked_remote_read && echo asked || echo not asked)" "did not run not asked"
wait "$PUSHPID"
expect "the push goes through the hook" "$?" 0
expect "when the push has ended the collector runs and asks the server about the Git host" "$(until_true 40 asked_remote_read && echo asked) $([ "$(last_run_at)" != "$REWOUND" ] && echo ran)" "asked ran"
rm -f "$TMP/bare.git/hooks/pre-receive"

echo "── C3. the collector tells the server which pushes this clone made, and the server says where a push came from"
# Git records in the clone each push the clone made. The run after the push reads that record and tells the server,
# with the collector's own state: the server can then say of a push that came without a session that it was made on
# a computer where cxt runs, and that the cxt there ended its run well. The commit pushed above is no session's.
origin_of() { curl -fsSb "$J" "$B/repos/$RID/push-origins" | python3 -c '
import json, sys
view = json.load(sys.stdin)
push = next((p for p in view["pushes"] if p["sha"] == sys.argv[1] and p["branch"] == sys.argv[2]), None)
if push is None:
    sys.exit(1)
collector = view["collectors"][push["collector"]] if "collector" in push else {}
print(push["state"], "claimed" if "claimed_at" in push else "unclaimed", "own" if collector.get("own") else "other", "failing" if collector.get("failing") else "well")' "$1" "$2" 2>/dev/null; }
expect "the push is said to come from a computer where cxt runs and ended its run well" "$(until_true 40 origin_of "$PROBE" probe >/dev/null && origin_of "$PROBE" probe)" "cxt claimed own well"
heard_at() { curl -fsSb "$J" "$B/repos/$RID/push-origins" | python3 -c 'import json,sys;print(next(c["heard_at"] for c in json.load(sys.stdin)["collectors"] if c["own"]))' 2>/dev/null; }
HEARD="$(heard_at)"
quiet
REWOUND="$(last_run_at)"
ran_again() { [ "$(last_run_at)" != "$REWOUND" ]; }
cxt git-hook wake post-commit </dev/null >/dev/null 2>&1
expect "a run with nothing new tells the server nothing more" "$(until_true 40 ran_again && echo ran) $([ -n "$HEARD" ] && [ "$(heard_at)" = "$HEARD" ] && echo not told)" "ran not told"

echo "── C5. a push is read at once, however long the collector's pause is"
# The collector pauses six times as long as its last run took, up to ten minutes: a long session costs a long run.
# A push of this clone ends that pause, because what was pushed is what the team is shown. The last run is
# recorded here as one that began just now and took a minute and a half, which makes the pause nine minutes.
quiet
python3 -c 'import json, sys, datetime
state = json.load(open(sys.argv[1]))
state["last_run"]["at"] = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
state["last_run"]["millis"] = 90000
json.dump(state, open(sys.argv[1], "w"))' "$STATE"
LONG="$(last_run_at)"
ran_after_long() { [ "$(last_run_at)" != "$LONG" ]; }
PROBE2="$(git commit-tree "$(git rev-parse 'HEAD^{tree}')" -m "no session made this either" </dev/null)"
git push -q origin "$PROBE2:refs/heads/probe2" 2>"$TMP/push2.err"
expect "the collector runs within seconds of the push although its pause is nine minutes" "$(until_true 30 ran_after_long && echo ran)" "ran"
expect "that run tells the server of the push" "$(until_true 30 origin_of "$PROBE2" probe2 >/dev/null && origin_of "$PROBE2" probe2)" "cxt claimed own well"

echo "── C6. a long session is kept in several documents, and going on leaves the earlier ones as they are"
# A conversation is uploaded in parts: a part is sealed where the records of it reach four megabytes. This session
# is a prompt and four answers of two and a half megabytes each, which is two sealed parts. When it goes on, the two
# documents stay the documents they were and a third holds what follows them.
python3 - "$(project_dir "$PWD")/sync-long.jsonl" "$PWD" "$(at 6)" <<'PYLONG'
import json, sys
path, cwd, moment = sys.argv[1:4]
def record(kind, uuid, content, **more):
    return json.dumps(dict({"type": kind, "uuid": uuid, "sessionId": "sync-long", "timestamp": moment, "cwd": cwd, "gitBranch": "main", "message": {"role": kind, "content": content}}, **more)) + "\n"
with open(path, "w") as out:
    out.write(record("user", "l0", "write four long answers", promptId="lp0"))
    for index in range(1, 5):
        out.write(record("assistant", "l%d" % index, [{"type": "text", "text": ("long answer %d " % index) * 180000}]))
PYLONG
parts_of() { on_server "$1" | python3 -c 'import json,sys;print(" ".join(p["doc"][7:19]+":"+str(p["events"]) for p in json.load(sys.stdin)["body"]["content"]["parts"]))'; }
quiet
printf '%s' "{\"session_id\":\"sync-long\",\"cwd\":\"$PWD\"}" | cxt hook --provider claude --event Stop
until_true 90 on_server sync-long
LONG1="$(parts_of sync-long)"
expect "the long session is uploaded in two documents, of three and of two events" "$(echo "$LONG1" | wc -w | tr -d ' ') $(echo "$LONG1" | sed 's/[0-9a-f]*://g')" "2 3 2"
session_goes_on "$PWD" sync-long main l5 "$(at 7)"
quiet
printf '%s' "{\"session_id\":\"sync-long\",\"cwd\":\"$PWD\"}" | cxt hook --provider claude --event Stop
until_true 90 revision_is sync-long 2
LONG2="$(parts_of sync-long)"
expect "after it went on the two documents are the same and a third holds what was added" "$(echo "$LONG2" | wc -w | tr -d ' ') $([ "${LONG2#"$LONG1" }" != "$LONG2" ] && echo same) ${LONG2##*:}" "3 same 1"
expect "a page of the conversation ends where its document ends and goes on in the next" "$(for offset in 0 3 5; do curl -fsSb "$J" "$B/repos/$RID/anchored-sessions/claude/sync-long/events?offset=$offset&limit=20" | python3 -c 'import json,sys;p=json.load(sys.stdin);print(len(p["events"]),p["events"][0]["event_index"],p["next"],end=" / ")'; done)" "3 0 3 / 2 3 5 / 1 5 -1 / "
# The server holds the report before the copy is whole: the collector writes the documents, then the report that
# names them, after the server took it. The copy is looked at when that run has ended.
quiet
expect "the copy on this computer is the three documents" "$(ls .cxt/sessions/claude/sync-long/conversation | wc -l | tr -d ' ') $(cxt segments log claude sync-long --json | python3 -c 'import json,sys;s=json.load(sys.stdin)["sessions"][0];print(s["conversation_kept"],s["parts"],s["events"])')" "3 True 3 6"

echo "── C4. the Git remote cxt follows need not be named origin"
# What cxt reads of a Git remote is read of one remote: origin, unless setup is told another name or the repository
# has no origin and exactly one remote. Nothing here talks to the server, and nothing here is committed: these are
# other repositories than the suite's, and no collector is woken in them.
( mkdir -p "$TMP/named" && cd "$TMP/named" && git init -q && git remote add upstream "$TMP/bare.git"
  cxt setup --no-login >"$TMP/named.out" 2>&1 )
expect "setup follows the repository's only remote" "$(grep -c 'Git remote upstream' "$TMP/named.out") $(git -C "$TMP/named" config --get cxt.gitremote)" "1 upstream"
( cd "$TMP/named" && git remote add mirror "$TMP/bare.git" && cxt setup --git-remote mirror --no-login >"$TMP/named2.out" 2>&1 )
expect "setup follows the remote it is told" "$(grep -c 'Git remote mirror' "$TMP/named2.out") $(git -C "$TMP/named" config --get cxt.gitremote)" "1 mirror"
( cd "$TMP/named" && cxt setup --git-remote nowhere --no-login >"$TMP/named3.out" 2>&1 ); NAMED=$?
expect "a name that is no remote of the repository stops setup and names the remotes" "$([ "$NAMED" -ne 0 ] && echo stopped) $(grep -c 'upstream' "$TMP/named3.out") $(git -C "$TMP/named" config --get cxt.gitremote)" "stopped 1 mirror"
( mkdir -p "$TMP/two" && cd "$TMP/two" && git init -q && git remote add alpha "$TMP/bare.git" && git remote add beta "$TMP/bare.git"
  cxt setup --no-login >"$TMP/two.out" 2>&1 )
expect "with two remotes and no origin setup chooses none and says how to choose" "$(grep -c 'no Git remote named origin' "$TMP/two.out") $(grep -c -- '--git-remote' "$TMP/two.out") $(git -C "$TMP/two" config --get cxt.gitremote || echo unset)" "1 1 unset"

echo "── D. a linked worktree shares the hooks"
quiet
git worktree add -q "$TMP/linked" -b topic
T2="$(at 4)"
quiet
( cd "$TMP/linked" && commit_at "$T2" "in the worktree" )
SHA2="$(git -C "$TMP/linked" rev-parse HEAD)"
claude_session "$TMP/linked" sync-two topic "$SHA2" "$T2"
quiet
( cd "$TMP/linked" && git commit -q --allow-empty -m "again in the worktree" )
expect "a session of the linked worktree is uploaded" "$(until_true 30 on_server sync-two && on_server sync-two | python3 -c 'import json,sys;b=json.load(sys.stdin)["body"];print(len(b["segments"]),b["segments"][0]["commits"][0]["sha"]=="'"$SHA2"'")')" "1 True"
expect "nothing of cxt is written into the linked worktree" "$([ ! -e "$TMP/linked/.cxt" ] && echo yes)" yes

echo "── E. hooks of an earlier version are replaced, and Git is never stopped"
# What an earlier version installed: a reference-transaction hook that refused
# to create a branch when its cxt call failed, calling a command that is gone.
{
  printf '%s\n' '#!/bin/sh' "# cxt-hook v1 (managed by cxt — remove with 'cxt hooks uninstall')" 'input=$(cat)' 'case "$input" in' '*refs/heads/*)'
  printf '  printf '"'"'%%s\\n'"'"' "$input" | "%s" git-hook branch-transaction "$1" "$PPID"\n' "$TMP/bin/cxt"
  printf '%s\n' '  cxt_status=$?' '  if [ "$1" = "prepared" ] && [ "$cxt_status" -ne 0 ]; then exit "$cxt_status"; fi ;;' 'esac' 'exit 0'
} > .git/hooks/reference-transaction
chmod +x .git/hooks/reference-transaction
printf '#!/bin/sh\n# cxt-hook v1 (managed by cxt)\n"%s" git-hook post-checkout "$@" || true\n' "$TMP/bin/cxt" > .git/hooks/post-checkout
expect "the earlier hook is valid shell" "$(sh -n .git/hooks/reference-transaction 2>&1; echo $?)" 0
quiet
git branch from-earlier-hooks >"$TMP/earlier-branch.out" 2>&1
expect "a branch is created through the earlier hook" "$? $(git show-ref --verify --quiet refs/heads/from-earlier-hooks && echo exists)" "0 exists"
expect "the earlier reference-transaction hook is gone after its first run" "$([ ! -e .git/hooks/reference-transaction ] && echo yes)" yes
expect "the earlier post-checkout hook became this version's" "$(grep -cF 'git-hook wake "${0##*/}" "$PPID" </dev/null' .git/hooks/post-checkout)" 1
# The earlier hook woke cxt more than once for one branch, so one more run follows after the pause between runs.
quiet
git checkout -q from-earlier-hooks
quiet
git checkout -q main
expect "switching branches works with the replaced hooks" "$(git symbolic-ref --short HEAD)" main
quiet
# Without any cxt to run, Git still goes on and the user's hook still runs.
USER_HOOK_RUNS="$(grep -c user-hook-ran "$TMP/user-hook.log")"
mv "$TMP/bin/cxt" "$TMP/bin/cxt.away"
sed -i.bak "s#^CXT=.*#CXT='$TMP/bin/missing'#" .git/hooks/post-commit && rm -f .git/hooks/post-commit.bak
git commit -q --allow-empty -m "without cxt" 2>"$TMP/without-cxt.err"
expect "a commit succeeds when cxt cannot be run, and the user's hook still runs" "$? $(($(grep -c user-hook-ran "$TMP/user-hook.log") - USER_HOOK_RUNS))" "0 1"
mv "$TMP/bin/cxt.away" "$TMP/bin/cxt"
cxt hooks install >/dev/null 2>&1
expect "installing again puts this version's hook back" "$(grep -c "^CXT='$TMP/bin/cxt'" .git/hooks/post-commit)" 1

echo "── F. turned off: nothing is sent, and the diagnosis says why"
quiet
cxt config segments.auto off >/dev/null 2>&1
session_goes_on "$PWD" sync-one main m6 "$(at 5)"
git commit -q --allow-empty -m "while turned off"
sleep 2
expect "turned off, a commit starts no collector and uploads nothing" "$(collector_idle && revision sync-one)" 2
expect "the diagnosis names the collector that is off and the session the server is behind on" "$(cxt doctor --json | python3 -c 'import json,sys;c=sorted({f["code"] for f in json.load(sys.stdin)["findings"]} - {"codex-hooks-not-run"});print(" ".join(c))')" "collector-off server-behind"
expect "asked for, the upload still works" "$(cxt push claude sync-one --json | python3 -c 'import json,sys;r=json.load(sys.stdin);print(r["stored"])') $(revision sync-one)" "1 3"
cxt setup --no-login >"$TMP/setup-off.out" 2>&1
expect "setup again says that automatic upload is off here, and leaves it off" "$(grep -cF '⚠ automatic upload off in this repository: ' "$TMP/setup-off.out") $(cxt config segments.auto)" "1 segments.auto = off"
cxt config segments.auto on >/dev/null 2>&1

echo "── G. a folder that was not set up is left alone"
mkdir -p "$TMP/unconnected"; cd "$TMP/unconnected" || exit 1; git init -q
printf '%s' "{\"session_id\":\"unconnected\",\"cwd\":\"$TMP/unconnected\",\"prompt\":\"continue\"}" | cxt hook --provider codex --event UserPromptSubmit
expect "an agent hook does not create .cxt where cxt was not set up" "$([ ! -e .cxt ] && echo yes)" yes
cxt git-hook post-commit; cxt git-hook segment-collect
expect "a Git hook does not create .cxt either, and nothing is collected" "$([ ! -e .cxt ] && [ ! -e .git/cxt ] && echo yes)" yes
mkdir -p "$TMP/residue"; cd "$TMP/residue" || exit 1; git init -q; mkdir -p .cxt/capture
printf '%s' "{\"session_id\":\"residue\",\"cwd\":\"$TMP/residue\",\"prompt\":\"continue\"}" | cxt hook --provider codex --event UserPromptSubmit
expect "Codex's hook, which runs in every folder, writes nothing there" "$([ ! -e .gitignore ] && echo yes)" yes
printf '%s' "{\"session_id\":\"residue\",\"cwd\":\"$TMP/residue\",\"prompt\":\"continue\"}" | cxt hook --provider claude --event UserPromptSubmit
expect "a leftover .cxt directory is not a mark" "$([ ! -e .cxt/HEAD ] && echo yes)" yes
expect "a leftover .cxt directory is kept out of Git" "$(grep -c '^\.cxt/$' .gitignore 2>/dev/null) $(git check-ignore .cxt/probe 2>/dev/null | grep -c '^\.cxt/probe$')" "1 1"
expect "nothing is written into a leftover .cxt directory" "$(find .cxt -type f | wc -l | tr -d ' ')" 0
expect "hooks cannot be installed where cxt was not set up" "$(cxt hooks install >/dev/null 2>&1; echo $?)" 1

echo "── H. commands of the capture approach are gone"
cd "$TMP/repo" || exit 1
for removed in save status checkout pull commit stash load claude codex mcp capture sync branch tag fsck repair; do
  cxt "$removed" >"$TMP/removed.out" 2>&1
  expect "cxt $removed is an unknown command" "$? $(grep -c 'unknown command' "$TMP/removed.out")" "2 1"
done
expect "this computer keeps the mark, the connection, its lock and the copies of what was sent" "$(ls .cxt | LC_ALL=C sort | tr '\n' ' ')" "HEAD config locks sessions "
if [ -z "${CXT_E2E_DSN:-}" ]; then
  expect "the server has no routes that take or list captures" "$(curl -sb "$J" -o /dev/null -w '%{http_code}' "$B/repos/$RID/snapshots") $(curl -sb "$J" -o /dev/null -w '%{http_code}' "$B/repos/$RID/refs")" "404 404"
fi

echo "── I. a server with a GitHub App: setup and the diagnosis say that the repository is not connected"
# The suite's server has no GitHub App, and says nothing of GitHub. This is a second server that has one, with a key
# made here and thrown away. Nothing of it talks to GitHub: no owner installed the App, so every repository is not
# connected. Nothing is committed in the folder set up here, and no collector is woken in it.
expect "a server without a GitHub App says nothing of GitHub in setup" "$(grep -c 'GitHub' "$TMP/setup.out")" 0
PORT2=$((PORT + 900))
ORIGIN2="http://127.0.0.1:$PORT2"
B2="$ORIGIN2/api/v1"
openssl genrsa -out "$TMP/app.pem" 2048 2>/dev/null
env CXT_ENV_FILE=/dev/null CXT_AUTH=dev CXT_POSTGRES_DSN="${CXT_E2E_DSN:-}" \
  CXT_MIGRATIONS_DIR="$ROOT/schemas/db/migrations" CXT_PUBLIC_URL="$ORIGIN2" \
  CXT_COOKIE_SECURE=0 CXT_COOKIE_DOMAIN= CXT_CORS_ORIGINS="$ORIGIN2" \
  RESEND_API_KEY= \
  CXT_GITHUB_APP_ID=1 CXT_GITHUB_APP_CLIENT_ID=fixture CXT_GITHUB_APP_CLIENT_SECRET=fixture \
  CXT_GITHUB_APP_SLUG=fixture CXT_GITHUB_APP_WEBHOOK_SECRET=fixture CXT_GITHUB_APP_PRIVATE_KEY="$(cat "$TMP/app.pem")" \
  "$TMP/bin/cxtd" serve --addr 127.0.0.1:$PORT2 --data "$TMP/data2" >"$TMP/srv2.log" 2>&1 &
SRV2_PID=$!
until_true 15 curl -sf -o /dev/null "$B2/repos"
curl2() { command curl -H "Origin: $ORIGIN2" -H 'X-Cxt-CSRF: 1' "$@"; }
J2="$TMP/b.jar"
curl2 -s -c "$J2" -X POST "$B2/auth/session" -H "Authorization: Bearer dev:hub$SUFFIX@t.io:Hub" >/dev/null
SLUG2=$(curl2 -sb "$J2" -X POST "$B2/repositories" -H 'Content-Type: application/json' -d "{\"name\":\"Hub$SUFFIX\"}" | jget "['slug']")
OWN2=$(curl -sb "$J2" "$B2/me" | jget "['username']")
expect "the second server answers and holds a repository" "$([ -n "$SLUG2" ] && [ -n "$OWN2" ] && echo yes)" yes
git init -q --bare "$TMP/hub.git"
mkdir -p "$TMP/hub"; cd "$TMP/hub" || exit 1
git init -q; git remote add origin "$TMP/hub.git"
CXT_NO_BROWSER=1 cxt login --server "$ORIGIN2" >"$TMP/login2.out" 2>&1 &
LPID=$!
DCODE2=""
for i in $(seq 1 40); do
  DCODE2=$(grep -o '[B-Z2-9]\{3\}-[B-Z2-9]\{3\}' "$TMP/login2.out" 2>/dev/null | head -1)
  [ -n "$DCODE2" ] && break; sleep 0.25
done
curl2 -sb "$J2" -X POST "$B2/auth/device/approve" -H 'Content-Type: application/json' -d "{\"code\":\"$DCODE2\"}" >/dev/null
wait "$LPID"; LPID=""
cxt setup "$ORIGIN2/$OWN2/$SLUG2" --no-login >"$TMP/hub-setup.out" 2>&1; HUB=$?
expect "setup ends as not complete and says where to pair the repository, then to run setup again" \
  "$([ "$HUB" -ne 0 ] && echo stopped) $(grep -c "✗ GitHub is not connected — the repository is registered on the server; open $ORIGIN2/connect/github, pair the repository there (under your own GitHub connection), then run cxt setup again$" "$TMP/hub-setup.out") $(grep -c '^Complete' "$TMP/hub-setup.out") $(grep -c "not complete: this repository is not connected to GitHub — open $ORIGIN2/connect/github, pair the repository there, then run cxt setup again;" "$TMP/hub-setup.out")" "stopped 1 0 1"
expect "everything on this computer is set up all the same" "$([ -f .cxt/HEAD ] && echo mark) $(grep -cF 'git-hook wake' .git/hooks/pre-push 2>/dev/null)" "mark 1"
RID2="$(curl -fsSb "$J2" "$B2/repos?repository=$(curl -fsSb "$J2" "$B2/repositories" | jget "[0]['id']")" | jget "[0]['id']")"
expect "the server says the same to whoever may view the repository" "$(curl -sb "$J2" "$B2/repos/$RID2/github-connection" | python3 -c 'import json,sys;v=json.load(sys.stdin);print(v["state"], v["connect_url"] == sys.argv[1])' "$ORIGIN2/connect/github")" "not_connected True"
expect "the diagnosis names the connection that is missing, with where to connect" "$(cxt doctor --json | python3 -c 'import json,sys
d = json.load(sys.stdin)
found = [f for f in d["findings"] if f["code"] == "github-not-connected"]
print("github-connection" in d["checked"], len(found), found and found[0]["problem"], found and found[0]["fix"] == "pair the repository at " + sys.argv[1] + ", then run cxt setup again; if the repository is not in the list there, add it to the repository access of the GitHub App on GitHub")' "$ORIGIN2/connect/github")" "True 1 True True"
cd "$TMP/repo" || exit 1

echo "── J. a repository stored under another address than the server's is moved there, and setup follows it"
# A repository can be stored under an address its server is not reached at: one made against a development server
# whose database was then served elsewhere. The clone's origin is the old address, and a transport endpoint points it
# at the server. An operator gives the stored repository the address its workspace is reached at now, in the
# database and with the server stopped; cxt setup with that address then moves the clone's origin to it. What the
# repository held reads under the new address, and what follows is uploaded there. Here the old address is this
# server under another name. Only the PostgreSQL store can be moved.
if [ -z "${CXT_E2E_DSN:-}" ]; then
  echo "  (PostgreSQL only: the operator command moves a repository in the database)"
else
  SLUG3=$(ccurl -sb "$J" -X POST "$B/repositories" -H 'Content-Type: application/json' -d "{\"name\":\"Moved$SUFFIX\"}" | jget "['slug']")
  WS3=$(curl -fsSb "$J" "$B/repositories" | python3 -c 'import json,sys;print(next(r["id"] for r in json.load(sys.stdin) if r["slug"] == sys.argv[1]))' "$SLUG3")
  OLD3="http://localhost:$PORT/$OWN/$SLUG3"
  NEW3="$ORIGIN/$OWN/$SLUG3"
  stored3() { curl -fsSb "$J" "$B/repos?repository=$WS3" | python3 -c 'import json,sys;print(" ".join(r["id"] for r in json.load(sys.stdin)))'; }
  origin3() { python3 -c 'import json;print(json.load(open(".cxt/config"))["remotes"].get("origin", "none"))'; }
  on3() { curl -fsSb "$J" "$B/repos/$1/anchored-sessions/claude/sync-moved"; }
  rev3() { on3 "$1" | jget "['revision']"; }
  admin3() { CXT_ENV_FILE=/dev/null CXT_POSTGRES_DSN="$CXT_E2E_DSN" CXT_MIGRATIONS_DIR="$ROOT/schemas/db/migrations" "$TMP/bin/cxt-admin" repo-address "$@"; }
  git init -q --bare "$TMP/moved.git"
  mkdir -p "$TMP/moved"; cd "$TMP/moved" || exit 1
  git init -q; git remote add origin "$TMP/moved.git"
  git commit -q --allow-empty -m "before cxt"
  # The old address has a login of its own, as the development server had.
  CXT_NO_BROWSER=1 cxt login --server "http://localhost:$PORT" >"$TMP/login3.out" 2>&1 &
  LPID=$!
  DCODE3=""
  for i in $(seq 1 40); do
    DCODE3=$(grep -o '[B-Z2-9]\{3\}-[B-Z2-9]\{3\}' "$TMP/login3.out" 2>/dev/null | head -1)
    [ -n "$DCODE3" ] && break; sleep 0.25
  done
  ccurl -sb "$J" -X POST "$B/auth/device/approve" -H 'Content-Type: application/json' -d "{\"code\":\"$DCODE3\"}" >/dev/null
  wait "$LPID"; LPID=""
  cxt setup "$OLD3" --no-login >"$TMP/moved-setup.out" 2>&1; SET3=$?
  cxt remote set-endpoint origin "$B" >"$TMP/moved-endpoint.out" 2>&1; ENDPOINT3=$?
  OLDID3="$(stored3)"
  expect "a clone is connected under the old address, and an endpoint points it at the server" "$SET3 $ENDPOINT3 $(origin3) $([ -n "$OLDID3" ] && echo stored)" "0 0 $OLD3 stored"
  STATE="$(git rev-parse --absolute-git-dir)/cxt/collector-v1.json"
  T3="$(at 8)"
  commit_at "$T3" "first moved"
  until_true 20 test -f "$STATE"
  claude_session "$PWD" sync-moved main "$(git rev-parse HEAD)" "$T3"
  quiet
  git commit -q --allow-empty -m "second moved"
  expect "a session is uploaded under the old address" "$(until_true 30 on3 "$OLDID3" && rev3 "$OLDID3")" 1
  quiet
  cxt setup "$NEW3" --no-login >"$TMP/moved-early.out" 2>&1; EARLY3=$?
  expect "before the move, setup with the new address says where the repository is kept, and changes nothing" "$([ "$EARLY3" -ne 0 ] && echo stopped) $(grep -cF "the server keeps this repository under $OLD3, the address this clone is connected to" "$TMP/moved-early.out") $(origin3)" "stopped 1 $OLD3"

  kill "$SRV_PID" 2>/dev/null; wait "$SRV_PID" 2>/dev/null; SRV_PID=""
  expect "the operator finds the repository stored under the old address" "$(admin3 --list | python3 -c 'import json,sys;e=next(e for e in json.load(sys.stdin) if e["id"] == sys.argv[1]);print(e["address"] == sys.argv[2], e["path"] == sys.argv[3])' "$OLDID3" "$OLD3" "$OWN/$SLUG3")" "True True"
  admin3 --from "$OLD3" --to "$NEW3" >"$TMP/move-preview.json" 2>"$TMP/move-preview.err"; LOOK3=$?
  expect "looking at the move says what it would change, and changes nothing" "$LOOK3 $(python3 -c 'import json,sys;m=json.load(open(sys.argv[1]));print(m["applied"], {"table": "anchored_sessions", "column": "repo_id", "rows": 1} in m["changed"])' "$TMP/move-preview.json") $(grep -c 'nothing was changed' "$TMP/move-preview.err")" "0 False True 1"
  admin3 --from "$OLD3" --to "$NEW3" --apply >"$TMP/move.json" 2>"$TMP/move.err"; MOVE3=$?
  expect "the move is applied, and says to run setup with the new address" "$MOVE3 $(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["applied"])' "$TMP/move.json") $(grep -cF "cxt setup $NEW3" "$TMP/move.err")" "0 True 1"
  "${fixture_server[@]}" >"$TMP/srv-moved.log" 2>&1 &
  SRV_PID=$!
  until_true 15 curl -sf -o /dev/null "$B/repos"

  cxt setup "$NEW3" --no-login >"$TMP/moved-setup2.out" 2>&1; SET4=$?
  NEWID3="$(stored3)"
  expect "setup with the new address moves the origin of the clone" "$SET4 $(grep -cF "remote origin moved from $OLD3" "$TMP/moved-setup2.out") $(origin3)" "0 1 $NEW3"
  expect "the server keeps the repository under the new address only" "$([ -n "$NEWID3" ] && [ "$NEWID3" != "$OLDID3" ] && echo moved) $(curl -sb "$J" -o /dev/null -w '%{http_code}' "$B/repos/$OLDID3/anchored-sessions/claude/sync-moved")" "moved 404"
  expect "what was uploaded reads under the new address" "$(rev3 "$NEWID3")" 1
  quiet
  REWOUND="$(last_run_at)"
  git commit -q --allow-empty -m "after the move"
  expect "after the move a commit wakes the collector, and the session it reads again is unchanged" "$(until_true 40 ran_again && echo ran) $(rev3 "$NEWID3")" "ran 1"
  session_goes_on "$PWD" sync-moved main mm5 "$(at 9)"
  quiet
  printf '%s' "{\"session_id\":\"sync-moved\",\"cwd\":\"$PWD\"}" | cxt hook --provider claude --event Stop
  rev3_is() { [ "$(rev3 "$NEWID3" 2>/dev/null)" = "$1" ]; }
  expect "the session that went on is uploaded under the new address" "$(until_true 30 rev3_is 2 && rev3 "$NEWID3")" 2
  # The report is on the server before the collector has written its own log and copy.
  quiet
  expect "the diagnosis finds nothing that does not fit" "$(cxt doctor --json | python3 -c 'import json,sys;print(len([f for f in json.load(sys.stdin).get("findings") or [] if f["code"]!="codex-hooks-not-run"]))')" 0
  cd "$TMP/repo" || exit 1
fi

echo
if [ "$FAIL" = 0 ]; then echo "SYNC E2E: all passed ✓"; else echo "SYNC E2E: FAILED ✗"; fi
exit "$FAIL"
