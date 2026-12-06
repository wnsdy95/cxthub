#!/bin/sh
# The job of render-cleanup.yaml (DATABASE_MIGRATIONS.md, "Upgrading to 0192"):
# psql runs schemas/db/cleanup/cleanup_measure.sql, read only, then
# cleanup_delete.sql, as the account in CXT_POSTGRES_DSN. cleanup_delete.sql
# only counts unless CLEANUP_APPLY is true; then it deletes. Where PGPASSWORD
# is set, it is that account's password, and the one in the address is left
# out.
#   CLEANUP_APPLY    true deletes; anything else only counts (default false)
#   CLEANUP_STEPS    the steps to run, such as A or A,B (default A,B,C)
#   CLEANUP_BATCH    grants per batch (default 200)
#   CLEANUP_PAUSE    a pause after each batch, such as 500ms or 2s (default none)
#   CLEANUP_MAX_BATCHES  stop each step after this many batches (default 0: no limit)
#   CLEANUP_MEASURE  false leaves the measurement out (default true)
#   CLEANUP_DIR      where the scripts are (default /cleanup)
set -eu
dsn=$CXT_POSTGRES_DSN
if [ -n "${PGPASSWORD:-}" ]; then
  dsn=$(printf '%s' "$dsn" | sed -E 's#^([a-z]+://[^:/@]+):[^@]*@#\1@#')
fi
# The server's address is read by Go's pgx, not by libpq: it can carry the
# settings of its connection pool (pool_max_conns and the like), which are left
# out, and settings of the database session (search_path and the like), which
# libpq takes only through options. What libpq knows is kept as it is.
case $dsn in
  *\?*)
    base=${dsn%%\?*}
    query=$(printf '%s' "${dsn#*\?}" | awk -v RS='&' '
      function keep(p) { out = out (out == "" ? "" : "&") p }
      {
        sub(/\n$/, "")
        if ($0 == "") next
        key = $0; sub(/=.*/, "", key)
        value = $0; sub(/^[^=]*=/, "", value)
        if (key ~ /^pool_/ || key ~ /^(statement_cache_capacity|description_cache_capacity|default_query_exec_mode|min_read_buffer_size)$/) next
        if (key ~ /^(host|hostaddr|port|dbname|user|password|passfile|require_auth|channel_binding|connect_timeout|client_encoding|application_name|fallback_application_name|keepalives|keepalives_idle|keepalives_interval|keepalives_count|tcp_user_timeout|replication|gssencmode|sslmode|requiressl|sslcompression|sslcert|sslkey|sslpassword|sslcertmode|sslrootcert|sslcrl|sslcrldir|sslsni|requirepeer|ssl_min_protocol_version|ssl_max_protocol_version|krbsrvname|gsslib|gssdelegation|service|target_session_attrs|load_balance_hosts)$/) { keep($0); next }
        if (key == "options") { opts = opts (opts == "" ? "" : "%20") value; next }
        opts = opts (opts == "" ? "" : "%20") "-c%20" key "%3D" value
      }
      END { if (opts != "") keep("options=" opts); printf "%s", out }')
    dsn=$base${query:+?$query}
    ;;
esac
dir=${CLEANUP_DIR:-/cleanup}
# The settings become -c options of the script's session, so each is checked
# to be what it says before it is passed on.
options=""
case ${CLEANUP_APPLY:-false} in
  true) options="-c cxt.cleanup_apply=on" ;;
  false | "") ;;
  *) echo "CLEANUP_APPLY must be true or false" >&2; exit 2 ;;
esac
if [ -n "${CLEANUP_STEPS:-}" ]; then
  printf '%s' "$CLEANUP_STEPS" | grep -Eqx '[ABCabc](,[ABCabc])*' || { echo "CLEANUP_STEPS must be steps such as A,B,C" >&2; exit 2; }
  options="$options -c cxt.cleanup_steps=$CLEANUP_STEPS"
fi
if [ -n "${CLEANUP_BATCH:-}" ]; then
  printf '%s' "$CLEANUP_BATCH" | grep -Eqx '[1-9][0-9]{0,5}' || { echo "CLEANUP_BATCH must be a whole number from 1" >&2; exit 2; }
  options="$options -c cxt.cleanup_batch=$CLEANUP_BATCH"
fi
if [ -n "${CLEANUP_PAUSE:-}" ] && [ "$CLEANUP_PAUSE" != 0 ]; then
  printf '%s' "$CLEANUP_PAUSE" | grep -Eqx '[0-9]{1,6}(ms|s)' || { echo "CLEANUP_PAUSE must be such as 500ms or 2s" >&2; exit 2; }
  options="$options -c cxt.cleanup_pause=$CLEANUP_PAUSE"
fi
if [ -n "${CLEANUP_MAX_BATCHES:-}" ] && [ "$CLEANUP_MAX_BATCHES" != 0 ]; then
  printf '%s' "$CLEANUP_MAX_BATCHES" | grep -Eqx '[1-9][0-9]{0,6}' || { echo "CLEANUP_MAX_BATCHES must be a whole number" >&2; exit 2; }
  options="$options -c cxt.cleanup_max_batches=$CLEANUP_MAX_BATCHES"
fi
if [ "${CLEANUP_MEASURE:-true}" != false ]; then
  echo "=== cleanup_measure.sql"
  psql "$dsn" -X -P pager=off -f "$dir/cleanup_measure.sql" || echo "=== cleanup_measure.sql ended with status $?"
fi
echo "=== cleanup_delete.sql (${CLEANUP_APPLY:-false}: ${options:-only counting})"
PGOPTIONS="${PGOPTIONS:-} $options" psql "$dsn" -X -v ON_ERROR_STOP=1 -f "$dir/cleanup_delete.sql"
