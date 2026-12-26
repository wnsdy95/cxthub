#!/bin/sh
# The job of render-content-measure.yaml and render-activation-funnel.yaml:
# psql runs the read-only measurements of schemas/db/maintenance as the account in
# CXT_POSTGRES_DSN. Where PGPASSWORD is set, it is that account's password, and
# the one in the address is left out.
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
# MEASURE_EXCLUDED_ACCOUNTS (usernames or account IDs separated by spaces):
# accounts activation_funnel.sql leaves out. They become a setting of each
# session, so only the characters of a username or an ID are taken, each name
# is quoted (PostgreSQL would read a bare null as no value), and they are never
# printed.
excluded=
for name in ${MEASURE_EXCLUDED_ACCOUNTS:-}; do
  case $name in
    *[!A-Za-z0-9_-]*)
      echo "MEASURE_EXCLUDED_ACCOUNTS: give usernames or account IDs separated by spaces" >&2
      exit 1
      ;;
  esac
  excluded=$excluded${excluded:+,}\"$name\"
done
# Every measurement runs, one after another, each in its own session; with
# MEASURE_FILES set (names separated by spaces), only those, in that order.
files=/measure/*.sql
if [ -n "${MEASURE_FILES:-}" ]; then
  files=$(for name in $MEASURE_FILES; do printf '/measure/%s ' "$name"; done)
fi
for file in $files; do
  echo "=== $(basename "$file")"
  psql "$dsn" -X -P pager=off -c "SET cxthub.excluded_accounts = '{$excluded}'" -f "$file" || echo "=== $(basename "$file") ended with status $?"
done
