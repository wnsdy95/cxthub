-- How much of the database conversation content takes, and how much of it no
-- stored session report or pending upload still needs. Read only: every
-- statement runs in its own read-only transaction, nothing is written, and no
-- conversation text or chunk body is read or printed (sizes come from the
-- stored values' headers). A statement the account may not run prints its
-- error and the rest still run.
--
-- Run as the account the server uses, from inside the database's private
-- network (deploy/render-content-measure.yaml):
--   psql "$CXT_POSTGRES_DSN" -X -P pager=off -f content_measure.sql
--
-- The estimates of what a sweep would free (M9) follow the manifests that
-- finalization jobs recorded; M9b says how many held documents have no such
-- job and so make M9 an upper bound. They are estimates for a decision, never
-- a list to delete by.
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '10min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '15min';
SET work_mem = '4MB';
SET hash_mem_multiplier = 1;
SET max_parallel_workers_per_gather = 0;
SET application_name = 'cxthub-content-measure';

\echo == M0 when and as whom
SELECT now() AS measured_at, current_user, current_setting('server_version') AS server_version;

\echo == M1 bytes per table (largest 40)
SELECT c.relname,
       pg_size_pretty(pg_total_relation_size(c.oid)) AS total,
       pg_total_relation_size(c.oid) AS total_bytes,
       pg_relation_size(c.oid) AS heap_bytes,
       COALESCE(pg_total_relation_size(NULLIF(c.reltoastrelid, 0::oid)), 0) AS toast_bytes,
       pg_indexes_size(c.oid) AS index_bytes,
       c.reltuples::bigint AS estimated_rows,
       s.n_live_tup, s.n_dead_tup, s.last_autovacuum
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'public'
LEFT JOIN pg_stat_user_tables s ON s.relid = c.oid
WHERE c.relkind = 'r'
ORDER BY pg_total_relation_size(c.oid) DESC
LIMIT 40;

\echo == M2 database, write-ahead log and settings
SELECT pg_size_pretty(pg_database_size(current_database())) AS database, pg_database_size(current_database()) AS database_bytes;
SELECT slot_name, slot_type, active, pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn) AS retained_wal_bytes FROM pg_replication_slots;
SELECT count(*) AS wal_files, sum(size) AS wal_bytes FROM pg_ls_waldir();
SELECT temp_files, temp_bytes FROM pg_stat_database WHERE datname = current_database();
SELECT name, setting, unit FROM pg_settings
WHERE name IN ('max_wal_size','min_wal_size','wal_keep_size','archive_mode','checkpoint_timeout',
               'shared_buffers','work_mem','maintenance_work_mem','autovacuum','autovacuum_vacuum_cost_limit','temp_file_limit')
ORDER BY name;

\echo == M3 rights of the server accounts on the content tables, and who is connected
SELECT r.rolname, t.tbl,
       has_table_privilege(r.oid, t.tbl, 'SELECT') AS can_select,
       has_table_privilege(r.oid, t.tbl, 'UPDATE') AS can_update,
       has_table_privilege(r.oid, t.tbl, 'DELETE') AS can_delete
FROM pg_roles r
CROSS JOIN (VALUES ('public.repo_blobs'), ('public.blobs'), ('public.storage_usage_objects'),
                   ('public.storage_accounts'), ('public.doc_finalization_jobs'),
                   ('public.anchored_sessions'), ('public.doc_legacy_byte_usage_v1')) AS t(tbl)
WHERE r.rolname = current_user OR r.rolname ~ '^cxt_(runtime|migration)'
ORDER BY 1, 2;
SELECT c.relname, c.relowner::regrole AS owner, c.relacl FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'public'
WHERE c.relname IN ('repo_blobs', 'blobs', 'storage_usage_objects', 'storage_accounts', 'storage_usage_ledger')
ORDER BY 1;
SELECT usename, application_name, state, count(*) FROM pg_stat_activity
WHERE datname = current_database() GROUP BY 1, 2, 3 ORDER BY 1, 2, 3;

\echo == M4 session reports, removals and finalization jobs
SELECT count(*) AS sessions,
       count(*) FILTER (WHERE revision > 1) AS replaced_at_least_once,
       count(*) FILTER (WHERE updated_at >= timestamptz '2026-11-29') AS changed_since_0_3_0,
       count(*) FILTER (WHERE archived_at IS NOT NULL) AS archived,
       sum(pg_column_size(body)) AS body_bytes,
       max(updated_at) AS last_change
FROM anchored_sessions;
SELECT count(*) AS removals, max(removed_at) AS last_removal FROM anchored_session_removals;
SELECT state, count(*) AS jobs, sum(pg_column_size(payload)) AS payload_bytes,
       count(*) FILTER (WHERE NOT pg_input_is_valid(convert_from(payload, 'UTF8'), 'jsonb')) AS unreadable,
       min(created_at) AS first_created, max(created_at) AS last_created
FROM doc_finalization_jobs GROUP BY state ORDER BY state;

\echo == M5 content by grant kind, blobs no repository holds, how documents are stored
SELECT rb.kind, count(*) AS grants, count(DISTINCT rb.hash) AS hashes,
       sum(octet_length(b.bytes)) AS counted_bytes_per_grant,
       sum(pg_column_size(b.bytes)) AS disk_bytes_per_grant
FROM repo_blobs rb JOIN blobs b ON b.hash = rb.hash
GROUP BY rb.kind ORDER BY rb.kind;
SELECT count(*) AS blobs,
       sum(octet_length(b.bytes)) AS counted_bytes,
       sum(pg_column_size(b.bytes)) AS disk_bytes,
       count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash = b.hash)) AS unowned_blobs,
       sum(pg_column_size(b.bytes)) FILTER (WHERE NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash = b.hash)) AS unowned_disk_bytes
FROM blobs b;
SELECT CASE WHEN substring(b.bytes FROM 1 FOR 4) = '\x28b52ffd'::bytea THEN 'zstd: manifest, root or monolithic'
            WHEN substring(b.bytes FROM 1 FOR 10) = convert_to('{"format":', 'UTF8') THEN 'raw chunk manifest'
            WHEN substring(b.bytes FROM 1 FOR 12) = convert_to('{"envelope":', 'UTF8') THEN 'raw monolithic document'
            ELSE 'raw, other' END AS representation,
       CASE WHEN octet_length(b.bytes) < 65536 THEN 'a: under 64 KiB'
            WHEN octet_length(b.bytes) < 1048576 THEN 'b: under 1 MiB'
            ELSE 'c: 1 MiB or more' END AS size,
       count(*) AS docs, sum(octet_length(b.bytes)) AS counted_bytes, sum(pg_column_size(b.bytes)) AS disk_bytes
FROM blobs b
WHERE EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash = b.hash AND rb.kind = 'doc')
GROUP BY 1, 2 ORDER BY 1, 2;

\echo == M6 did replaced documents ever get deleted? (payload.delete rows on blob keys)
SELECT date_trunc('day', u.occurred_at) AS day, u.reason, count(*) AS changes, sum(u.delta_bytes) AS delta_bytes
FROM storage_usage_ledger u
WHERE u.occurred_at >= timestamptz '2026-11-01' AND u.object_key LIKE 'blob:%'
GROUP BY 1, 2 ORDER BY 1, 2;

\echo == M7 held documents, named by a stored report or not
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
jobs AS MATERIALIZED (
  SELECT j.repo_id, j.state, convert_from(j.payload, 'UTF8')::jsonb AS p
  FROM doc_finalization_jobs j
  WHERE pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
jobdoc AS MATERIALIZED (
  SELECT repo_id, p->>'doc_hash' AS hash,
         bool_or(state IN ('waiting', 'running', 'retrying')) AS pending,
         max((p->>'updated_at')::timestamptz) FILTER (WHERE state = 'completed') AS finished_at
  FROM jobs GROUP BY 1, 2)
SELECT CASE WHEN n.hash IS NOT NULL THEN '1 named by a stored report'
            WHEN jd.pending THEN '2 unnamed, job pending'
            WHEN jd.finished_at > now() - interval '7 days' THEN '3 unnamed, finished in the last 7 days'
            WHEN jd.finished_at IS NOT NULL THEN '4 unnamed, finished earlier'
            ELSE '5 unnamed, no completed job row' END AS class,
       count(*) AS docs, count(DISTINCT rb.repo_id) AS repos,
       sum(octet_length(b.bytes)) AS counted_bytes, sum(pg_column_size(b.bytes)) AS disk_bytes
FROM repo_blobs rb
JOIN blobs b ON b.hash = rb.hash
LEFT JOIN named n ON n.repo_id = rb.repo_id AND n.hash = rb.hash
LEFT JOIN jobdoc jd ON jd.repo_id = rb.repo_id AND jd.hash = rb.hash
WHERE rb.kind = 'doc'
GROUP BY 1 ORDER BY 1;
\echo == M7b documents a stored report names that the repository does not hold (should be 0)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT count(*) AS named_but_not_held FROM named n
WHERE NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.repo_id = n.repo_id AND rb.kind = 'doc' AND rb.hash = n.hash);

\echo == M8 unnamed documents whose session report changed after they were finished
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
finished AS MATERIALIZED (
  SELECT j.repo_id, x.p->>'doc_hash' AS hash,
         COALESCE(x.p #>> '{manifest,envelope,source_provider}', x.p #>> '{root_manifest,envelope,source_provider}') AS provider,
         COALESCE(x.p #>> '{manifest,envelope,session_origin_id}', x.p #>> '{root_manifest,envelope,session_origin_id}') AS session_id,
         max((x.p->>'updated_at')::timestamptz) AS finished_at
  FROM doc_finalization_jobs j
  CROSS JOIN LATERAL (SELECT convert_from(j.payload, 'UTF8')::jsonb AS p OFFSET 0) AS x
  WHERE j.state = 'completed' AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')
  GROUP BY 1, 2, 3, 4)
SELECT CASE WHEN s.session_id IS NULL THEN 'no stored report of that session'
            WHEN s.updated_at > f.finished_at THEN 'report changed after it was finished'
            ELSE 'report unchanged since: in flight, or its upload failed' END AS class,
       count(*) AS docs, sum(octet_length(b.bytes)) AS counted_bytes, sum(pg_column_size(b.bytes)) AS disk_bytes
FROM repo_blobs rb
JOIN blobs b ON b.hash = rb.hash
JOIN finished f ON f.repo_id = rb.repo_id AND f.hash = rb.hash
LEFT JOIN named n ON n.repo_id = rb.repo_id AND n.hash = rb.hash
LEFT JOIN anchored_sessions s ON s.repo_id = rb.repo_id AND s.provider = f.provider AND s.session_id = f.session_id
WHERE rb.kind = 'doc' AND n.hash IS NULL
GROUP BY 1 ORDER BY 1;

\echo == M9 chunk grants and blobs a sweep would free (A: keep every held document; B: also drop unnamed documents)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
job_chunk AS MATERIALIZED (
  SELECT j.repo_id, j.state, x.p->>'doc_hash' AS doc_hash, c.hash
  FROM doc_finalization_jobs j
  CROSS JOIN LATERAL (SELECT convert_from(j.payload, 'UTF8')::jsonb AS p OFFSET 0) AS x
  CROSS JOIN LATERAL (
    SELECT m.h FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(x.p #> '{manifest,chunks}') = 'array'
                                                   THEN x.p #> '{manifest,chunks}' ELSE '[]'::jsonb END) AS m(h)
    UNION
    SELECT r.e->>'hash' FROM jsonb_array_elements(CASE WHEN jsonb_typeof(x.p #> '{root_manifest,chunks}') = 'array'
                                                       THEN x.p #> '{root_manifest,chunks}' ELSE '[]'::jsonb END) AS r(e)) AS c(hash)
  WHERE j.state <> 'rejected' AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
keep_a AS MATERIALIZED (
  SELECT DISTINCT jc.repo_id, jc.hash FROM job_chunk jc
  WHERE jc.state IN ('waiting', 'running', 'retrying')
     OR EXISTS (SELECT 1 FROM repo_blobs d WHERE d.repo_id = jc.repo_id AND d.kind = 'doc' AND d.hash = jc.doc_hash)),
keep_b AS MATERIALIZED (
  SELECT DISTINCT jc.repo_id, jc.hash FROM job_chunk jc
  LEFT JOIN named n ON n.repo_id = jc.repo_id AND n.hash = jc.doc_hash
  WHERE jc.state IN ('waiting', 'running', 'retrying') OR n.hash IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.repo_id, rb.hash, ka.hash IS NULL AS cand_a, kb.hash IS NULL AS cand_b
  FROM repo_blobs rb
  LEFT JOIN keep_a ka ON ka.repo_id = rb.repo_id AND ka.hash = rb.hash
  LEFT JOIN keep_b kb ON kb.repo_id = rb.repo_id AND kb.hash = rb.hash
  WHERE rb.kind = 'chunk'),
per_hash AS MATERIALIZED (
  SELECT hash, count(*) AS grants, count(*) FILTER (WHERE cand_a) AS cand_a, count(*) FILTER (WHERE cand_b) AS cand_b
  FROM grants GROUP BY hash),
other_kind AS MATERIALIZED (
  SELECT DISTINCT rb.hash FROM repo_blobs rb WHERE rb.kind <> 'chunk' AND rb.hash IN (SELECT hash FROM per_hash))
SELECT 'A: chunks only' AS variant,
       (SELECT count(*) FROM grants) AS chunk_grants,
       (SELECT count(*) FROM grants WHERE cand_a) AS grants_removed,
       count(*) FILTER (WHERE ph.cand_a = ph.grants AND o.hash IS NULL) AS blobs_freed,
       sum(octet_length(b.bytes)) FILTER (WHERE ph.cand_a = ph.grants AND o.hash IS NULL) AS counted_bytes_freed,
       sum(pg_column_size(b.bytes)) FILTER (WHERE ph.cand_a = ph.grants AND o.hash IS NULL) AS disk_bytes_freed
FROM per_hash ph JOIN blobs b ON b.hash = ph.hash LEFT JOIN other_kind o ON o.hash = ph.hash
UNION ALL
SELECT 'B: chunks and unnamed documents',
       (SELECT count(*) FROM grants),
       (SELECT count(*) FROM grants WHERE cand_b),
       count(*) FILTER (WHERE ph.cand_b = ph.grants AND o.hash IS NULL),
       sum(octet_length(b.bytes)) FILTER (WHERE ph.cand_b = ph.grants AND o.hash IS NULL),
       sum(pg_column_size(b.bytes)) FILTER (WHERE ph.cand_b = ph.grants AND o.hash IS NULL)
FROM per_hash ph JOIN blobs b ON b.hash = ph.hash LEFT JOIN other_kind o ON o.hash = ph.hash;

\echo == M9b how far M9 can be trusted: held documents with no finalization job
WITH jobdoc AS MATERIALIZED (
  SELECT DISTINCT j.repo_id, convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash
  FROM doc_finalization_jobs j
  WHERE j.state <> 'rejected' AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb'))
SELECT count(*) AS held_docs,
       count(*) FILTER (WHERE jd.hash IS NULL) AS held_docs_without_job,
       count(DISTINCT rb.repo_id) FILTER (WHERE jd.hash IS NULL) AS repos_with_such_docs
FROM repo_blobs rb
LEFT JOIN jobdoc jd ON jd.repo_id = rb.repo_id AND jd.hash = rb.hash
WHERE rb.kind = 'doc';

\echo == M10 read and search rows that would go with the unnamed documents
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
gone AS MATERIALIZED (
  SELECT rb.hash FROM repo_blobs rb
  LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash HAVING bool_and(rb.kind = 'doc' AND n.hash IS NULL))
SELECT 'document hashes losing every grant' AS rel, count(*) AS docs, NULL::bigint AS events FROM gone
UNION ALL SELECT 'doc_read_indexes_v3', count(*), sum(i.event_count)::bigint FROM doc_read_indexes_v3 i JOIN gone g ON g.hash = i.hash
UNION ALL SELECT 'doc_read_index_current (v3, or v2 where no v3)', count(*), sum(i.event_count)::bigint FROM doc_read_index_current i JOIN gone g ON g.hash = i.hash
UNION ALL SELECT 'doc_read_block_locations_v3', count(*), NULL FROM doc_read_block_locations_v3 l JOIN gone g ON g.hash = l.doc_hash;

\echo == M11 storage accounts against their objects
SELECT a.namespace_id, ns.kind, a.plan, a.current_bytes, COALESCE(o.total, 0) AS objects_sum,
       a.current_bytes - COALESCE(o.total, 0) AS drift, a.reconciled_at
FROM storage_accounts a
JOIN namespaces ns ON ns.id = a.namespace_id
LEFT JOIN (SELECT namespace_id, sum(bytes) AS total FROM storage_usage_objects GROUP BY 1) o ON o.namespace_id = a.namespace_id
ORDER BY a.current_bytes DESC
LIMIT 20;

\echo == done
