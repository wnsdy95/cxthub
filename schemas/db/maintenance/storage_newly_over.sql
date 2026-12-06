-- Which repositories and spaces go over their storage limit once session
-- summaries and kept replaced reports count (migration 0189). Read only:
-- every statement runs in its own read-only transaction, nothing is written,
-- and no conversation text is read or printed (only sizes, IDs and plan
-- names).
--
-- Run it before deploying 0189, to see what would change, or after it, to see
-- what each account's next daily reconciliation still has to count: what an
-- account already counts (storage_repository_objects, storage_usage_objects)
-- is never added twice. Run it as the account the server uses or the one that
-- applied the migrations:
--   psql "$CXT_POSTGRES_DSN" -X -P pager=off -f storage_newly_over.sql
--
-- A limit is what the server enforces (cxt_storage_check and
-- cxt_storage_repository_check): a repository's Free (1 GiB) or Basic
-- (10 GiB), plus its grace while it lasts; a space's plan (Pro's seats, or
-- one the operator provisioned), plus its grace. A repository of a space on
-- Pro, of an enterprise on Enterprise or of a space with an operator's plan
-- has no plan of its own and no limit of its own. An account not measured
-- yet (0179) has no limit until the storage worker measures it, and that
-- first measurement counts everything; S4 counts those.
--
-- already_over holds more than its limit today. newly_over holds no more than
-- its limit today and more once the summaries and kept reports are counted:
-- from its next reconciliation it takes no new upload that grows it, until
-- it holds less; nothing is deleted and everything stays readable.
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '10min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '15min';
SET application_name = 'cxthub-storage-newly-over';

\echo == S0 when and as whom
SELECT now() AS measured_at, current_user, current_setting('server_version') AS server_version;

\echo == S1 repositories by plan: what is not counted yet, and who goes over
WITH documents AS (
  SELECT r.repository_id,
         'summary:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.commit_sha AS object_key,
         octet_length(s.body::text)::bigint AS bytes
  FROM anchored_session_summaries s JOIN repos r ON r.id = s.repo_id
  UNION ALL
  SELECT r.repository_id,
         'kept:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.revision,
         octet_length(s.body::text)::bigint
  FROM anchored_session_replaced_reports s JOIN repos r ON r.id = s.repo_id
),
added AS (
  SELECT d.repository_id, sum(d.bytes)::bigint AS bytes FROM documents d
  WHERE NOT EXISTS (SELECT 1 FROM storage_repository_objects o WHERE o.repository_id = d.repository_id AND o.object_key = d.object_key)
  GROUP BY d.repository_id
),
accounts AS (
  SELECT coalesce(a.plan, '') AS plan, a.measured, a.current_bytes, coalesce(x.bytes, 0) AS added,
         CASE WHEN a.plan IS NULL THEN NULL
              ELSE a.included_bytes + CASE WHEN a.grace_until > clock_timestamp() THEN a.grace_bytes ELSE 0 END END AS limit_bytes
  FROM storage_repository_accounts a LEFT JOIN added x ON x.repository_id = a.repository_id
)
SELECT plan,
       count(*) AS repositories,
       count(*) FILTER (WHERE added > 0) AS with_uncounted,
       coalesce(sum(added), 0) AS uncounted_bytes,
       count(*) FILTER (WHERE measured AND current_bytes > limit_bytes) AS already_over,
       count(*) FILTER (WHERE measured AND current_bytes <= limit_bytes AND current_bytes + added > limit_bytes) AS newly_over
FROM accounts GROUP BY plan ORDER BY plan;

\echo == S2 spaces by plan: what is not counted yet, and who goes over
WITH documents AS (
  SELECT w.owner_namespace_id AS namespace_id,
         'summary:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.commit_sha AS object_key,
         octet_length(s.body::text)::bigint AS bytes
  FROM anchored_session_summaries s JOIN repos r ON r.id = s.repo_id JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL
  UNION ALL
  SELECT w.owner_namespace_id,
         'kept:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.revision,
         octet_length(s.body::text)::bigint
  FROM anchored_session_replaced_reports s JOIN repos r ON r.id = s.repo_id JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL
),
added AS (
  SELECT d.namespace_id, sum(d.bytes)::bigint AS bytes FROM documents d
  WHERE NOT EXISTS (SELECT 1 FROM storage_usage_objects o WHERE o.namespace_id = d.namespace_id AND o.object_key = d.object_key)
  GROUP BY d.namespace_id
),
accounts AS (
  SELECT coalesce(a.plan, '') AS plan, a.measured, a.current_bytes, coalesce(x.bytes, 0) AS added,
         CASE WHEN a.plan IS NULL OR (a.payg AND a.max_bytes IS NULL) THEN NULL
              ELSE (CASE WHEN a.payg THEN a.max_bytes ELSE least(a.included_bytes, coalesce(a.max_bytes, a.included_bytes)) END)
                   + CASE WHEN a.grace_until > clock_timestamp() THEN a.grace_bytes ELSE 0 END END AS limit_bytes
  FROM storage_accounts a LEFT JOIN added x ON x.namespace_id = a.namespace_id
)
SELECT plan,
       count(*) AS spaces,
       count(*) FILTER (WHERE added > 0) AS with_uncounted,
       coalesce(sum(added), 0) AS uncounted_bytes,
       count(*) FILTER (WHERE measured AND current_bytes > limit_bytes) AS already_over,
       count(*) FILTER (WHERE measured AND current_bytes <= limit_bytes AND current_bytes + added > limit_bytes) AS newly_over
FROM accounts GROUP BY plan ORDER BY plan;

\echo == S3a repositories that would newly go over, largest first (at most 200)
WITH documents AS (
  SELECT r.repository_id,
         'summary:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.commit_sha AS object_key,
         octet_length(s.body::text)::bigint AS bytes
  FROM anchored_session_summaries s JOIN repos r ON r.id = s.repo_id
  UNION ALL
  SELECT r.repository_id,
         'kept:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.revision,
         octet_length(s.body::text)::bigint
  FROM anchored_session_replaced_reports s JOIN repos r ON r.id = s.repo_id
),
added AS (
  SELECT d.repository_id, sum(d.bytes)::bigint AS bytes FROM documents d
  WHERE NOT EXISTS (SELECT 1 FROM storage_repository_objects o WHERE o.repository_id = d.repository_id AND o.object_key = d.object_key)
  GROUP BY d.repository_id
)
SELECT a.repository_id, w.owner_namespace_id, a.plan, a.current_bytes, x.bytes AS uncounted_bytes,
       a.current_bytes + x.bytes AS bytes_after,
       a.included_bytes + CASE WHEN a.grace_until > clock_timestamp() THEN a.grace_bytes ELSE 0 END AS limit_bytes, a.grace_until
FROM storage_repository_accounts a JOIN added x ON x.repository_id = a.repository_id JOIN repositories w ON w.id = a.repository_id
WHERE a.plan IS NOT NULL AND a.measured
  AND a.current_bytes <= a.included_bytes + CASE WHEN a.grace_until > clock_timestamp() THEN a.grace_bytes ELSE 0 END
  AND a.current_bytes + x.bytes > a.included_bytes + CASE WHEN a.grace_until > clock_timestamp() THEN a.grace_bytes ELSE 0 END
ORDER BY a.current_bytes + x.bytes DESC, a.repository_id
LIMIT 200;

\echo == S3b spaces that would newly go over, largest first (at most 200)
WITH documents AS (
  SELECT w.owner_namespace_id AS namespace_id,
         'summary:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.commit_sha AS object_key,
         octet_length(s.body::text)::bigint AS bytes
  FROM anchored_session_summaries s JOIN repos r ON r.id = s.repo_id JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL
  UNION ALL
  SELECT w.owner_namespace_id,
         'kept:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.revision,
         octet_length(s.body::text)::bigint
  FROM anchored_session_replaced_reports s JOIN repos r ON r.id = s.repo_id JOIN repositories w ON w.id = r.repository_id
  WHERE w.owner_namespace_id IS NOT NULL
),
added AS (
  SELECT d.namespace_id, sum(d.bytes)::bigint AS bytes FROM documents d
  WHERE NOT EXISTS (SELECT 1 FROM storage_usage_objects o WHERE o.namespace_id = d.namespace_id AND o.object_key = d.object_key)
  GROUP BY d.namespace_id
),
limited AS (
  SELECT a.namespace_id, a.plan, a.measured, a.current_bytes, a.grace_until,
         (CASE WHEN a.payg THEN a.max_bytes ELSE least(a.included_bytes, coalesce(a.max_bytes, a.included_bytes)) END)
           + CASE WHEN a.grace_until > clock_timestamp() THEN a.grace_bytes ELSE 0 END AS limit_bytes
  FROM storage_accounts a
  WHERE a.plan IS NOT NULL AND NOT (a.payg AND a.max_bytes IS NULL)
)
SELECT l.namespace_id, l.plan, l.current_bytes, x.bytes AS uncounted_bytes, l.current_bytes + x.bytes AS bytes_after, l.limit_bytes, l.grace_until
FROM limited l JOIN added x ON x.namespace_id = l.namespace_id
WHERE l.measured AND l.current_bytes <= l.limit_bytes AND l.current_bytes + x.bytes > l.limit_bytes
ORDER BY l.current_bytes + x.bytes DESC, l.namespace_id
LIMIT 200;

\echo == S4 accounts not measured yet (no limit until measured; the first measurement counts everything)
SELECT (SELECT count(*) FROM storage_repository_accounts WHERE NOT measured) AS repositories,
       (SELECT count(*) FROM storage_accounts WHERE NOT measured) AS spaces;
