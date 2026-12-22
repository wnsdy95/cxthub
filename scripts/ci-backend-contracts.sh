#!/usr/bin/env bash
# PostgreSQL contract lanes shared by CI (required PR tier) and CI heavy (post-merge tier).
#
# Usage (from backend/): bash ../scripts/ci-backend-contracts.sh {store|app|transports}
#   TIER=fast   (default) every test not in scripts/ci-heavy-tests.txt, once, no race detector.
#               This is the required tier on every pull request and main push.
#   TIER=heavy  store: the listed heavy tests; app and transports: every test under the race
#               detector, repeated COUNT times, plus the race-only restart and admission checks.
#               Runs on main pushes, nightly, and pull requests labelled ci:full.
#   WORKERS=N   run N batches at once; each worker gets its own freshly created database
#               derived from CXT_TEST_DSN (<database>_w1 .. <database>_wN).
#   SHARD=I/N   optional; split the ordered selection across jobs (fast store and app, heavy app).
#   COUNT=N     repetitions for the race-checked heavy lanes (default 1).
#
# --first-test order matters: the slowest tests are listed first so they start first.
set -euo pipefail
# ${array[@]+"${array[@]}"} keeps empty arrays safe under set -u on bash 3.2 as well.

LANE="${1:-}"
TIER="${TIER:-fast}"
COUNT="${COUNT:-1}"
WORKERS="${WORKERS:-1}"
RUNNER=../scripts/test-go-batches.py
HEAVY=../scripts/ci-heavy-tests.txt

case "$LANE" in
  store|app|transports) ;;
  *) echo "Usage: $0 {store|app|transports}" >&2; exit 2 ;;
esac
case "$TIER" in
  fast|heavy) ;;
  *) echo "[contracts] TIER must be fast or heavy" >&2; exit 2 ;;
esac
for value in "$COUNT" "$WORKERS"; do
  if [[ ! "$value" =~ ^[1-9][0-9]*$ ]]; then
    echo "[contracts] COUNT and WORKERS must be positive integers" >&2
    exit 2
  fi
done
if [ "$TIER" = fast ] && [ "$COUNT" != 1 ]; then
  echo "[contracts] the fast tier runs every test once" >&2
  exit 2
fi
shard_args=()
if [ -n "${SHARD:-}" ]; then
  if [[ ! "$SHARD" =~ ^[1-9][0-9]*/[1-9][0-9]*$ ]]; then
    echo "[contracts] SHARD must be INDEX/TOTAL" >&2
    exit 2
  fi
  shard_args=(--shard "$SHARD")
fi
last_shard=true
if [ -n "${SHARD:-}" ] && [ "${SHARD#*/}" != "${SHARD%/*}" ]; then
  last_shard=false
fi

# Per-worker databases: tests that read database-wide counters or claim leftover jobs must
# not see another worker's rows, so every worker starts from its own empty database.
worker_args=()
if [ "$WORKERS" -gt 1 ]; then
  : "${CXT_TEST_DSN:?CXT_TEST_DSN is required for parallel workers}"
  prefix="${CXT_TEST_DSN%%\?*}"
  query="${CXT_TEST_DSN#"$prefix"}"
  database="${prefix##*/}"
  if [[ ! "$database" =~ ^[a-z_][a-z0-9_]*$ ]]; then
    echo "[contracts] CXT_TEST_DSN must name a plain lowercase database" >&2
    exit 2
  fi
  for worker in $(seq 1 "$WORKERS"); do
    psql "$CXT_TEST_DSN" -v ON_ERROR_STOP=1 -q \
      -c "DROP DATABASE IF EXISTS ${database}_w${worker}" -c "CREATE DATABASE ${database}_w${worker}"
  done
  worker_args=(--workers "$WORKERS" --worker-env "CXT_TEST_DSN=${prefix%/*}/${database}_w{worker}${query}")
fi

if [ "$TIER" = fast ]; then
  race=()
  selection=(--heavy-list "$HEAVY" --tier fast)
else
  race=(--race)
  selection=(--heavy-list "$HEAVY" --tier all)
fi

case "$LANE" in
  store)
    # The store lane has never used the race detector; its heavy tier is the listed tests.
    [ "$TIER" = heavy ] && selection=(--heavy-list "$HEAVY" --tier heavy)
    python3 "$RUNNER" ./internal/adapters/store/ --tags postgres --batch-size 1 \
      "${selection[@]}" ${worker_args[@]+"${worker_args[@]}"} ${shard_args[@]+"${shard_args[@]}"} \
      --allow-skip TestLegacyProofStreamAllocationQualification \
      --allow-skip TestLegacyStreamingPGMemoryQualification \
      --allow-skip TestPGDocSearchStageQualification \
      --allow-skip TestRootReaderLegacyClassificationCost \
      --allow-skip TestStoredConversationReferencePerformance
    ;;

  app)
    python3 "$RUNNER" ./internal/app/ --tags postgres ${race[@]+"${race[@]}"} --run '^TestPG' --count "$COUNT" --batch-size 1 \
      "${selection[@]}" ${worker_args[@]+"${worker_args[@]}"} ${shard_args[@]+"${shard_args[@]}"} \
      --first-test TestPGInvitationEmailWorkerDirectClaimAndCompletionRollback \
      --first-test TestPGWave41NotificationFactoryDurableRetryRestartAndStableEventID \
      --first-test TestPGWave41NotificationFactoryFencesStaleLeaseAndCurrentPolicy
    # Single-run app contracts outside the TestPG selection (on the last shard when sharded).
    if [ "$last_shard" = true ]; then
      go test -tags postgres ./internal/app/ ${race[@]+"${race[@]}"} -run '^Test(P[69]PG|RootStartupPG|PostgresCatalogVersion)' -count=1 -timeout=120s -v
    fi
    ;;

  transports)
    python3 "$RUNNER" ./internal/adapters/delivery/http/ --tags postgres ${race[@]+"${race[@]}"} --run '^TestPG' --count "$COUNT" --batch-size 1 \
      "${selection[@]}" ${worker_args[@]+"${worker_args[@]}"}
    go test -tags postgres ./internal/adapters/federation/ ${race[@]+"${race[@]}"} -run '^TestPG' -count="$COUNT" -timeout=120s -v
    go test -tags postgres ./internal/mcpserver/ ${race[@]+"${race[@]}"} -run '^TestPG' -timeout=120s -v
    python3 "$RUNNER" ./internal/serverruntime/ --tags postgres ${race[@]+"${race[@]}"} "${selection[@]}" \
      --run '^Test(ExecutionProfilePostgres|BoundedExecutionProcessesPG|InfrastructurePostgres|RuntimePostgresCallersReuseInfrastructurePool)'
    python3 "$RUNNER" ./cmd/cxtd/ --tags postgres ${race[@]+"${race[@]}"} "${selection[@]}" --run '^TestServerLifecyclePGProcess(SIGTERM|BindFailure)'
    python3 "$RUNNER" ./internal/adapters/delivery/mcp/ --tags postgres ${race[@]+"${race[@]}"} "${selection[@]}" --run '^(TestPGMCPResourceCutover|TestPGDeletedRepositoryIsOutOfReachOfMCP)$'
    python3 "$RUNNER" ./cmd/cxt-admin/ --tags postgres ${race[@]+"${race[@]}"} "${selection[@]}" --run '^(TestIdentityKeyCommandRejectsSecretsWithoutEchoingConfiguration|TestParseConvertRootDocsOptions|TestConvertRootDocsDSNTakesTheConversionsSettings|TestConvertRootDocsPGCommandLooksConvertsAndFindsNothingLeft|TestParsePublicationsOptions|TestPublicationsNeedsTheDatabaseBeforeOpeningIt|TestPublicationAuditIsPrintedForAReader|TestPublicationSummaryIsPrintedForAReader|TestPublicationSummaryHasABoundWhateverTheData|TestPublicationsFinishedSaysWhatWasChanged|TestPublicationsPGCommandListsReopensAndRefreshes|TestPublicationsPGCommandWritesToARepositoryThatRequiresRootDocuments|TestPublicationsPGCommandWritesRepositoriesOneByOneInIdentifierOrder|TestPublicationsTakesItsOptionsFromTheJobsVariables|TestPublicationsJobRunsTheCommandAsTheAPIsAccount|TestThePublicationsRunbookDeploysEveryProcessThatOpensFirst|TestThePublicationsRunbooksSayWhatARunThatStoppedWrote|TestRepoAddressPGCommandListsLooksAndMoves|TestParseDeletionOptions|TestParseExportAnchoredSessionOptions|TestExportAnchoredSessionDSNIsReadOnly|TestSessionCopyFolderNeverWritesIntoAFolderThatExists|TestSessionCopyDocumentIsWhatCxtWrites|TestSessionCopyFilesReadBackAsTheStoredReport|TestExportedSessionIsPrintedForAReader|TestExportAnchoredSessionPGRecoversAReplacedReportThroughResend|TestExportAnchoredSessionPGRefusesAnIdentifierTheDatabaseHolds)$'

    if [ "$TIER" = heavy ]; then
      # Race-only check: admission progress on one CPU (backend-checks runs it without the race detector).
      GOMAXPROCS=1 go test -race ./internal/app -run '^TestResourceAdmissionDispatchReservesBothClasses$' -count=3 -timeout=120s
    fi
    ;;
esac
