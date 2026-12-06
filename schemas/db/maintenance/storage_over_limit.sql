-- What every repository and space holds, recounted from what is stored, and
-- which of them are past their storage limit. Read only: every statement runs
-- in its own read-only transaction, nothing is written, and no conversation
-- text is printed (only sizes, IDs and plan names).
--
-- Run it before the counting of 0179 (conversation documents, session report
-- bodies, notes, secrets and settings) holds anyone to a limit, and again
-- whenever the numbers are in doubt, as the account the server uses or the
-- one that applied the migrations:
--   psql "$CXT_POSTGRES_DSN" -X -P pager=off -f storage_over_limit.sql
--
-- recounted is what each account holds by the views its reconciliation reads
-- (storage_repository_source_objects, storage_source_objects): what it will
-- count once the storage worker has reconciled it, whatever it counts now
-- (counted). A session's summaries, kept replaced reports, usage counts and
-- indexes are not counted.
--
-- The limit is the one the server holds the account to: a repository's own
-- Free (1 GiB) or Basic (10 GiB); a space's plan (Pro's seats, or one the
-- operator provisioned). A repository with no plan of its own in a space with
-- no plan (a server whose billing is off, or not yet on) is shown as
-- "free (first limit)", against the Free it would get when billing puts its
-- first limit on it. A repository with no plan of its own in an organization
-- of an enterprise is shown as "enterprise or free": on Enterprise it has no
-- limit, without it it gets Free.
--
-- past_limit holds more than its limit. Of those:
-- - first_grace will get 7 days at up to 10 times its limit when its first
--   limit or its first measurement comes (0190), and takes uploads until then;
-- - past_ten_times holds more than even that grace takes: it takes no upload
--   that grows it from its first limit on;
-- - limited_now already has its limit and has been measured: it takes no
--   upload that grows it now, unless in_grace_now.
-- Nothing is deleted and everything stays readable in every case.
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '15min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '20min';
SET application_name = 'cxthub-storage-over-limit';

\echo == S0 when and as whom
SELECT now() AS measured_at, current_user, current_setting('server_version') AS server_version;

\echo == S1 repositories by plan
WITH held AS (
  SELECT repository_id, sum(bytes)::bigint AS bytes FROM storage_repository_source_objects GROUP BY repository_id
),
r AS (
  SELECT w.id,
         CASE WHEN ra.plan IS NOT NULL THEN ra.plan
              WHEN sa.plan IS NOT NULL THEN 'covered by the space (' || sa.plan || ')'
              WHEN eo.enterprise_id IS NOT NULL THEN 'enterprise or free'
              ELSE 'free (first limit)' END AS plan,
         CASE WHEN ra.plan IS NOT NULL THEN ra.included_bytes
              WHEN sa.plan IS NULL THEN 1073741824 END AS limit_bytes,
         ra.plan IS NOT NULL AND coalesce(ra.measured, true) AS limited,
         coalesce(ra.grace_until > clock_timestamp(), false) AS in_grace,
         coalesce(ra.measured, true) AS measured,
         coalesce(ra.current_bytes, 0) AS counted, coalesce(h.bytes, 0) AS recounted
  FROM repositories w
  LEFT JOIN storage_repository_accounts ra ON ra.repository_id = w.id
  LEFT JOIN storage_accounts sa ON sa.namespace_id = w.owner_namespace_id
  LEFT JOIN namespaces n ON n.id = w.owner_namespace_id
  LEFT JOIN enterprise_organizations eo ON n.kind = 'organization' AND eo.organization_id = n.organization_id
  LEFT JOIN held h ON h.repository_id = w.id
)
SELECT plan,
       count(*) AS repositories,
       sum(recounted) AS recounted_bytes,
       count(*) FILTER (WHERE recounted <> counted) AS recount_differs,
       count(*) FILTER (WHERE NOT measured) AS not_measured_yet,
       count(*) FILTER (WHERE recounted > limit_bytes) AS past_limit,
       count(*) FILTER (WHERE recounted > limit_bytes AND NOT limited AND recounted <= 10 * limit_bytes) AS first_grace,
       count(*) FILTER (WHERE recounted > 10 * limit_bytes) AS past_ten_times,
       count(*) FILTER (WHERE recounted > limit_bytes AND limited) AS limited_now,
       count(*) FILTER (WHERE in_grace) AS in_grace_now
FROM r GROUP BY plan ORDER BY plan;

\echo == S2 spaces by plan
WITH held AS (
  SELECT namespace_id, sum(bytes)::bigint AS bytes FROM storage_source_objects GROUP BY namespace_id
),
s AS (
  SELECT n.id, coalesce(a.plan, '') AS plan,
         CASE WHEN a.plan IS NULL THEN NULL
              WHEN a.payg THEN a.max_bytes
              ELSE least(a.included_bytes, coalesce(a.max_bytes, a.included_bytes)) END AS limit_bytes,
         coalesce(a.measured, true) AS measured,
         coalesce(a.grace_until > clock_timestamp(), false) AS in_grace,
         coalesce(a.current_bytes, 0) AS counted, coalesce(h.bytes, 0) AS recounted
  FROM namespaces n LEFT JOIN storage_accounts a ON a.namespace_id = n.id LEFT JOIN held h ON h.namespace_id = n.id
)
SELECT plan,
       count(*) AS spaces,
       sum(recounted) AS recounted_bytes,
       count(*) FILTER (WHERE recounted <> counted) AS recount_differs,
       count(*) FILTER (WHERE NOT measured) AS not_measured_yet,
       count(*) FILTER (WHERE recounted > limit_bytes) AS past_limit,
       count(*) FILTER (WHERE recounted > limit_bytes AND NOT measured AND recounted <= 10 * limit_bytes) AS first_grace,
       count(*) FILTER (WHERE recounted > 10 * limit_bytes) AS past_ten_times,
       count(*) FILTER (WHERE recounted > limit_bytes AND measured) AS limited_now,
       count(*) FILTER (WHERE in_grace) AS in_grace_now
FROM s GROUP BY plan ORDER BY plan;

\echo == S3a repositories past their limit, largest first (at most 200)
WITH held AS (
  SELECT repository_id, sum(bytes)::bigint AS bytes FROM storage_repository_source_objects GROUP BY repository_id
),
r AS (
  SELECT w.id AS repository_id, w.owner_namespace_id,
         CASE WHEN ra.plan IS NOT NULL THEN ra.plan
              WHEN eo.enterprise_id IS NOT NULL THEN 'enterprise or free'
              ELSE 'free (first limit)' END AS plan,
         CASE WHEN ra.plan IS NOT NULL THEN ra.included_bytes ELSE 1073741824 END AS limit_bytes,
         ra.plan IS NOT NULL AND coalesce(ra.measured, true) AS limited_now,
         coalesce(ra.current_bytes, 0) AS counted, coalesce(h.bytes, 0) AS recounted, ra.grace_until
  FROM repositories w
  LEFT JOIN storage_repository_accounts ra ON ra.repository_id = w.id
  LEFT JOIN storage_accounts sa ON sa.namespace_id = w.owner_namespace_id
  LEFT JOIN namespaces n ON n.id = w.owner_namespace_id
  LEFT JOIN enterprise_organizations eo ON n.kind = 'organization' AND eo.organization_id = n.organization_id
  LEFT JOIN held h ON h.repository_id = w.id
  WHERE ra.plan IS NOT NULL OR sa.plan IS NULL
)
SELECT repository_id, owner_namespace_id, plan, counted, recounted, limit_bytes, 10 * limit_bytes AS grace_limit_bytes,
       limited_now, grace_until
FROM r WHERE recounted > limit_bytes
ORDER BY recounted DESC, repository_id
LIMIT 200;

\echo == S3b spaces past their limit, largest first (at most 200)
WITH held AS (
  SELECT namespace_id, sum(bytes)::bigint AS bytes FROM storage_source_objects GROUP BY namespace_id
),
s AS (
  SELECT a.namespace_id, a.plan,
         CASE WHEN a.payg THEN a.max_bytes ELSE least(a.included_bytes, coalesce(a.max_bytes, a.included_bytes)) END AS limit_bytes,
         a.measured AS limited_now, a.current_bytes AS counted, coalesce(h.bytes, 0) AS recounted, a.grace_until
  FROM storage_accounts a LEFT JOIN held h ON h.namespace_id = a.namespace_id
  WHERE a.plan IS NOT NULL
)
SELECT namespace_id, plan, counted, recounted, limit_bytes, 10 * limit_bytes AS grace_limit_bytes, limited_now, grace_until
FROM s WHERE recounted > limit_bytes
ORDER BY recounted DESC, namespace_id
LIMIT 200;

\echo == S4 accounts not measured yet (no limit holds them until the storage worker measures them)
SELECT (SELECT count(*) FROM storage_repository_accounts WHERE NOT measured) AS repositories,
       (SELECT count(*) FROM storage_accounts WHERE NOT measured) AS spaces;
