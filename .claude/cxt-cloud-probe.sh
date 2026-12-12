#!/bin/bash
# Probe for a cloud session: what a session in a default environment has.
# Writes only to /tmp/cxt-cloud-probe.txt. Sends nothing anywhere but GET
# requests whose status codes it records.
out=/tmp/cxt-cloud-probe.txt
{
  echo "probe at $(date -u +%FT%TZ)"
  echo "CLAUDE_CODE_REMOTE=${CLAUDE_CODE_REMOTE:-unset}"
  [ -n "${CLAUDE_CODE_REMOTE_SESSION_ID:-}" ] && echo "CLAUDE_CODE_REMOTE_SESSION_ID=set" || echo "CLAUDE_CODE_REMOTE_SESSION_ID=unset"
  echo "CLAUDE_PROJECT_DIR=${CLAUDE_PROJECT_DIR:-unset}"
  echo "cxt on PATH: $(command -v cxt || echo none)"
  echo "gh on PATH: $(command -v gh || echo none)"
  for u in https://cxthub.io/ https://api.cxthub.io/ https://mcp.cxthub.io/ https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install https://github.com/wnsdy95/cxthub/releases/latest https://api.github.com/repos/wnsdy95/cxthub; do
    code=$(curl -s -o /dev/null -m 15 -w '%{http_code}' "$u" 2>/dev/null || true)
    echo "GET $u -> ${code:-error}"
  done
} >"$out" 2>&1
echo "cxt cloud probe ran; results in $out"
