#!/bin/sh
# The job of render-content-measure.yaml: psql runs the read-only measurement
# of how much space conversation content takes, as the account in
# CXT_POSTGRES_DSN. Where PGPASSWORD is set, it is that account's password, and
# the one in the address is left out.
set -eu
dsn=$CXT_POSTGRES_DSN
if [ -n "${PGPASSWORD:-}" ]; then
  dsn=$(printf '%s' "$dsn" | sed -E 's#^([a-z]+://[^:/@]+):[^@]*@#\1@#')
fi
# The server's address can carry settings of its Go connection pool
# (pool_max_conns and the like), which psql refuses; they are left out.
case $dsn in
  *\?*)
    base=${dsn%%\?*}
    query=$(printf '%s' "${dsn#*\?}" | awk -v RS='&' '
      $0 != "" && $0 !~ /^(pool_[a-z_]+|statement_cache_capacity|description_cache_capacity|default_query_exec_mode)=/ {
        printf "%s%s", (n++ ? "&" : ""), $0
      }')
    dsn=$base${query:+?$query}
    ;;
esac
exec psql "$dsn" -X -P pager=off -f /measure/content_measure.sql
