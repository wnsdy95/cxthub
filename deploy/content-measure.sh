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
exec psql "$dsn" -X -P pager=off -f /measure/content_measure.sql
