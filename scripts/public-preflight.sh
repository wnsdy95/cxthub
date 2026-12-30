#!/usr/bin/env bash
# Fail-closed checks for the file set that will become the public repository.
set -euo pipefail

if ! command -v rg >/dev/null 2>&1; then
  echo "[public-check] required dependency is missing: rg (ripgrep)" >&2
  exit 1
fi

# rg exits 0 when it finds something, 1 when it finds nothing and 2 when it could
# not search. The checks below fail only when something is found, so reading 2 as
# "nothing found" would pass a check that never looked. search stops instead.
search() {
  local status=0
  rg "$@" || status=$?
  if [ "$status" -gt 1 ]; then
    echo "[public-check] rg could not search (exit $status), so nothing was checked." >&2
    exit 1
  fi
  return "$status"
}

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MODE="${1:-tree}"
cd "$ROOT"

case "$MODE" in
  tree|full) ;;
  *) echo "Usage: $0 {tree|full}" >&2; exit 2 ;;
esac

required=(
  LICENSE LICENSING.md NOTICE THIRD_PARTY_NOTICES.md README.md
  LICENSES/Apache-2.0.txt LICENSES/PolyForm-Small-Business-1.0.0.md
  LICENSES/PolyForm-Noncommercial-1.0.0.md
  SECURITY.md CONTRIBUTING.md CODE_OF_CONDUCT.md GOVERNANCE.md SUPPORT.md
  TRADEMARKS.md CHANGELOG.md docs/BRANCHING.md docs/CLI.md
  docs/INSTALLATION.md docs/RELEASING.md
  .github/workflows/ci.yml .github/workflows/release.yml
)
for file in "${required[@]}"; do
  if [ ! -f "$file" ]; then
    echo "[public-check] required file is missing: $file" >&2
    exit 1
  fi
done

# The root LICENSE is a map; see LICENSING.md. Every directory that ships on
# its own carries the full text of its license, and the copies must not drift.
for copy in cli/LICENSE schemas/LICENSE distrib/LICENSE; do
  if ! cmp -s LICENSES/Apache-2.0.txt "$copy"; then
    echo "[public-check] $copy differs from LICENSES/Apache-2.0.txt." >&2
    exit 1
  fi
done
for copy in frontend/LICENSE frontend/web/LICENSE deploy/LICENSE; do
  if ! cmp -s backend/LICENSE "$copy"; then
    echo "[public-check] $copy differs from backend/LICENSE." >&2
    exit 1
  fi
done
if ! grep -q '^Required Notice: Copyright (c) [0-9]* wnsdy95 (https://github.com/wnsdy95/cxthub)$' backend/LICENSE; then
  echo "[public-check] backend/LICENSE lacks the required attribution notice." >&2
  exit 1
fi
if ! python3 - <<'PY'
import pathlib, sys
server = pathlib.Path("backend/LICENSE").read_text()
for name in ("PolyForm-Small-Business-1.0.0.md", "PolyForm-Noncommercial-1.0.0.md"):
    if pathlib.Path("LICENSES", name).read_text() not in server:
        sys.exit(1)
PY
then
  echo "[public-check] backend/LICENSE does not embed the PolyForm texts in LICENSES/ verbatim." >&2
  exit 1
fi
if grep -q 'TERMS AND CONDITIONS' LICENSE || ! grep -q 'LICENSING.md' LICENSE; then
  echo "[public-check] root LICENSE must stay the licensing map, not a license text." >&2
  exit 1
fi

# Lock the highest-risk ignore decisions so a later .gitignore cleanup cannot
# silently reopen the public export boundary.
for path in \
  .claude/settings.json .codex/config.toml .agents/settings.json .mcp.json \
  frontend/web/.env.production deploy/terraform/prod.tfvars private.pem \
  data.sqlite coverage.out cxt-data/refs.json nested/.cxt/HEAD \
  frontend/web/playwright-report/index.html frontend/web/node_modules/pkg/index.js \
  docs/internal/notes.md docs/PRIVATE.md
do
  if ! git check-ignore -q --no-index "$path"; then
    echo "[public-check] required ignore rule is missing for: $path" >&2
    exit 1
  fi
done
for path in \
  frontend/web/.env.example deploy/terraform/terraform.tfvars.example \
  frontend/web/package-lock.json deploy/terraform/.terraform.lock.hcl \
  docs/BRANCHING.md docs/CLI.md docs/INSTALLATION.md docs/RELEASING.md
do
  if git check-ignore -q --no-index "$path"; then
    echo "[public-check] reproducible source file is incorrectly ignored: $path" >&2
    exit 1
  fi
done

# Ignore rules are part of the public-tree contract. A tracked ignored path
# would still be included by git archive, so reject that state explicitly.
tracked_ignored="$(git ls-files -ci --exclude-standard)"
if [ -n "$tracked_ignored" ]; then
  echo "[public-check] tracked paths conflict with .gitignore:" >&2
  printf '  %s\n' "$tracked_ignored" >&2
  exit 1
fi

candidate_list="$(mktemp)"
english_list="$(mktemp)"
cleanup() {
  unlink "$candidate_list" 2>/dev/null || true
  unlink "$english_list" 2>/dev/null || true
}
trap cleanup EXIT
while IFS= read -r -d '' file; do
  # git ls-files --cached still reports tracked paths deleted in the working
  # tree. A public export represents the current tree, so omit those paths
  # while retaining real files and symlinks (which are rejected below).
  if [ -e "$file" ] || [ -L "$file" ]; then
    printf '%s\0' "$file"
  fi
done < <(git ls-files --cached --others --exclude-standard -z) >"$candidate_list"

while IFS= read -r -d '' file; do
  case "$file" in
    .git/*|.cxt/*|*/.cxt/*|.cxt-daemon/*|*/.cxt-daemon/*|cxt-data/*|*/cxt-data/*|\
    .claude/*|.codex/*|.agents/*|.cursor/*|.windsurf/*|.mcp.json|\
    bin/*|build/*|dist/*|node_modules/*|*/dist/*|*/build/*|*/node_modules/*|\
    .terraform/*|*/.terraform/*|.cache/*|.vite/*|.turbo/*|.parcel-cache/*|\
    */.cache/*|*/.vite/*|*/.turbo/*|*/.parcel-cache/*|\
    coverage/*|playwright-report/*|blob-report/*|test-results/*|\
    */playwright-report/*|*/blob-report/*|*/test-results/*)
      echo "[public-check] local data or build output included: $file" >&2
      exit 1
      ;;
  esac

  case "$file" in
    *.env.example|*.tfvars.example)
      ;;
    .DS_Store|*/.DS_Store|.env|*/.env|.env.*|*/.env.*|*.env|*.env.*|\
    *.secret|*.secrets|.secrets*|*/.secrets*|secrets/*|*/secrets/*|\
    credentials.json|*/credentials.json|auth.json|*/auth.json|\
    client_secret*.json|*/client_secret*.json|application_default_credentials.json|\
    */application_default_credentials.json|serviceAccount*.json|*/serviceAccount*.json|\
    *-firebase-adminsdk-*.json|firebase-service-account.json|*/firebase-service-account.json|\
    .npmrc|*/.npmrc|.netrc|*/.netrc|.pypirc|*/.pypirc|\
    *.pem|*.key|*.p12|*.pfx|*.jks|*.keystore|*.kdbx|id_rsa|*/id_rsa|id_ed25519|*/id_ed25519|\
    *.tfstate|*.tfstate.*|*.tfplan|*.tfvars|*.tfvars.json|\
    *settings.local.json|.cxtsecrets|*/.cxtsecrets)
      echo "[public-check] private configuration file included: $file" >&2
      exit 1
      ;;
  esac

  case "$file" in
    *.db|*.db-*|*.sqlite|*.sqlite-*|*.sqlite3|*.sqlite3-*|*.bolt|*.bbolt|\
    *.pid|*.sock|*.log|*.tmp|*.bak|*.test|*.prof|*.pprof|*.coverprofile|\
    coverage.out|*/coverage.out|coverage.html|*/coverage.html|*.tsbuildinfo|\
    .eslintcache|*/.eslintcache|.stylelintcache|*/.stylelintcache|\
    .nyc_output/*|*/.nyc_output/*|__pycache__/*|*/__pycache__/*)
      echo "[public-check] generated runtime or test artifact included: $file" >&2
      exit 1
      ;;
  esac

  if [ -L "$file" ]; then
    echo "[public-check] symbolic links are not allowed in the public export: $file" >&2
    exit 1
  fi
  if [ -f "$file" ] && [ "$file" != "frontend/web/src/i18n/locales/ko.ts" ] &&
    [ "$file" != "frontend/web/src/i18n/locales/ko.legal.ts" ] &&
    [ "$file" != "frontend/web/src/i18n/locales/ko.privacy-2027-01-01.ts" ] &&
    [ "$file" != "frontend/web/src/i18n/locales/ko.trial.ts" ] &&
    [ "$file" != "frontend/web/src/i18n/locales/guide.ko.ts" ] &&
    [ "$file" != "frontend/web/src/i18n/locales/guideList.ko.ts" ]; then
    printf '%s\0' "$file" >&3
  fi
done <"$candidate_list" 3>"$english_list"

if ! python3 - "$candidate_list" <<'PY'
import os, sys
names = [name for name in open(sys.argv[1], "rb").read().split(b"\0") if name]
large = [name for name in names if os.path.isfile(name) and os.path.getsize(name) > 2097152]
for name in large:
    print("[public-check] files larger than 2 MiB require explicit review:", os.fsdecode(name), file=sys.stderr)
sys.exit(1 if large or not names else 0)
PY
then
  echo "[public-check] the file sizes did not pass." >&2
  exit 1
fi

# Korean is intentionally retained only in the product's Korean locale: its
# texts, its legal documents and its texts about trials beside them, and the
# Korean text of the guide and of its list, which are read with its pages.
# Reject CJK scripts elsewhere so accidental untranslated or machine-generated
# fragments cannot enter the English-only public source tree. grep names the
# text files, and rg searches those. xargs exits the same way when one call
# found nothing and when one could not look, so each call keeps "found nothing"
# as success and turns "could not look" into 255, which stops xargs with a
# failure.
if ! cjk="$(LC_ALL=C xargs -0 sh -c 'grep -Il --null . -- "$@"; status=$?; [ "$status" -le 1 ] || exit 255' grep <"$english_list" |
    xargs -0 sh -c 'rg -l "[\p{Hangul}\p{Han}\p{Hiragana}\p{Katakana}]" -- "$@"; status=$?; [ "$status" -le 1 ] || exit 255' rg)"; then
  echo "[public-check] could not look for text that is not English, so nothing was checked." >&2
  exit 1
fi
if [ -n "$cjk" ]; then
  echo "[public-check] non-English CJK text outside the Korean locale files:" >&2
  printf '%s\n' "$cjk" >&2
  exit 1
fi

if git ls-files -s | awk '$1 == "160000" {found=1} END {exit !found}'; then
  echo "[public-check] submodules are not allowed in the public export." >&2
  exit 1
fi

# A lockfile integrity value is random base64, so a case-insensitive term can occur
# inside one by chance; a Dependabot package-lock.json sha512 once did. Matching
# lines that consist only of such a value are not text and are ignored; every other
# match still fails. The matches go in as a here-string, not through a pipe, so the
# search runs in this shell (where search can stop the check) and an early match
# cannot end the pipe's writer with SIGPIPE, which pipefail would read as no match.
integrity_only='^[[:space:]]*"integrity":[[:space:]]*"sha(256|384|512)-[A-Za-z0-9+/]+=*",?[[:space:]]*$'
has_text_match() {
  [ -n "$1" ] && search -v -q -e "$integrity_only" <<<"$1"
}

# xargs exits the same way when one rg call found nothing and when one could not
# search, so each call keeps "found nothing" as success and turns "could not
# search" into 255, which stops xargs with a failure.
for term in 's''wyg' 'rii''do' 'team-context-save-''fork' 'jy''min'; do
  if ! matches="$(xargs -0 sh -c 'rg "$@"; status=$?; [ "$status" -le 1 ] || exit 255' rg \
      -i --no-filename --no-line-number -- "$term" <"$candidate_list")"; then
    echo "[public-check] rg could not search for a forbidden identifier, so nothing was checked." >&2
    exit 1
  fi
  if has_text_match "$matches"; then
    echo "[public-check] forbidden legacy identifier found: $term" >&2
    exit 1
  fi
done

if search -q 'RELEASE_TOKEN|secrets\.RELEASE_TOKEN' .github .goreleaser.yaml; then
  echo "[public-check] a cross-repository release PAT reference remains." >&2
  exit 1
fi

git diff --check
git diff --cached --check
bash scripts/secret-scan.sh tree

if [ "$MODE" = full ]; then
  bash scripts/secret-scan.sh history
  python3 scripts/check-public-git-metadata.py
  python3 scripts/check-public-git-blobs.py
fi

echo "[public-check] passed: $MODE"
