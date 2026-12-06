-- What the cleanup of 0192 would remove, measured before it runs: the v2 read
-- index that 0192 drops, and the rows schemas/db/cleanup/cleanup_delete.sql
-- deletes in bounded batches (memory grants, documents no session report
-- names, search rows no event uses). Also measured, and kept: the range
-- tables, the legacy byte stages, chunk grants and bodies no repository holds
-- (see "kept" below).
-- Read only, one statement per heading, errors tolerated. Nothing is written
-- and no conversation text or document body is read: sizes come from stored
-- value headers (pg_column_size) and from the storage accounting tables.
--
-- Run it as the migration principal or the account the API uses, from inside
-- the database's private network, before the cleanup and after each step
-- (deploy/render-cleanup.yaml runs it before cleanup_delete.sql):
--   psql "$CXT_POSTGRES_DSN" -X -P pager=off -f cleanup_measure.sql
-- A statement on a table the account may not read prints its error and the
-- others still run. It applies the rules of cleanup_delete.sql as they are
-- when it runs; the script checks them again under its locks.
--
-- Bytes: total_bytes = heap + TOAST + indexes of a table, as on disk now.
-- Dropping a table returns all of its total_bytes to the file system at once.
-- Deleting rows does not: the space is free for new rows of the same table
-- once (auto)vacuum has run, but the database stays as large on disk until
-- VACUUM FULL (or pg_repack) rewrites the table. Share columns are
-- proportional estimates of a table's total_bytes by a per-row weight.
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '15min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '15min';
-- The database has 256 MB of memory: a query that builds large hash tables in
-- memory can be killed, which makes the database restart. Small work memory and
-- no parallel workers make large steps spill to disk instead.
SET work_mem = '4MB';
SET hash_mem_multiplier = 1;
SET max_parallel_workers_per_gather = 0;
SET application_name = 'cxthub-cleanup-measure';

\echo == R0 when, as whom, how large the database is, and which cleanup steps already ran
SELECT now() AS measured_at, current_user, current_setting('server_version') AS server_version,
       pg_database_size(current_database()) AS database_bytes,
       pg_size_pretty(pg_database_size(current_database())) AS database,
       to_regclass('public.doc_read_events_v2') IS NULL AS v2_dropped_by_0192,
       (SELECT count(*) FROM schema_migrations WHERE version = '0192_drop_read_index_v2.sql') AS migration_0192;

\echo == R1 the tables involved: exact rows, heap, TOAST, indexes (exact counts scan each heap once; TOAST is not read)
SELECT c.relname,
       (xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM %s', c.oid::regclass), false, true, '')))[1]::text::bigint AS rows,
       pg_relation_size(c.oid) AS heap_bytes,
       COALESCE(pg_total_relation_size(NULLIF(c.reltoastrelid, 0::oid)), 0) AS toast_bytes,
       pg_indexes_size(c.oid) AS index_bytes,
       pg_total_relation_size(c.oid) AS total_bytes,
       pg_size_pretty(pg_total_relation_size(c.oid)) AS total
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'public'
WHERE c.relkind = 'r'
  AND c.relname IN ('blobs', 'repo_blobs', 'blob_source_incarnations',
                    'doc_read_indexes_v2', 'doc_read_events_v2', 'doc_search_events_v2',
                    'doc_read_indexes_v3', 'doc_read_blocks_v3', 'doc_read_block_events_v3',
                    'doc_read_block_locations_v3', 'doc_read_block_preparations_v3',
                    'doc_range_indexes_v1', 'doc_range_pages_v1', 'doc_range_generations_v2',
                    'doc_range_objects_v2', 'doc_visible_generations_v1',
                    'doc_legacy_byte_stages_v1', 'doc_legacy_byte_stage_objects_v1', 'doc_legacy_byte_stage_parts_v1',
                    'doc_legacy_byte_stage_headers_v1', 'doc_legacy_byte_usage_v1', 'doc_finalization_jobs',
                    'anchored_sessions', 'anchored_session_replaced_reports')
ORDER BY total_bytes DESC;

\echo == R2 grants by kind (memory and memory_chunk are what step A of cleanup_delete.sql removes)
SELECT rb.kind, count(*) AS grants, count(DISTINCT rb.repo_id) AS repos, count(DISTINCT rb.hash) AS bodies
FROM repo_blobs rb GROUP BY 1 ORDER BY 1;

\echo == R3 [0192] the v2 read index: what the drop returns at once (exact, from the catalog)
SELECT c.relname, pg_total_relation_size(c.oid) AS total_bytes, pg_size_pretty(pg_total_relation_size(c.oid)) AS total
FROM pg_class c WHERE c.oid IN (to_regclass('public.doc_read_indexes_v2'), to_regclass('public.doc_read_events_v2'))
UNION ALL
SELECT 'both', sum(pg_total_relation_size(c.oid)), pg_size_pretty(sum(pg_total_relation_size(c.oid)))
FROM pg_class c WHERE c.oid IN (to_regclass('public.doc_read_indexes_v2'), to_regclass('public.doc_read_events_v2'));

\echo == R3b [0192] held documents only the v2 index covers: after 0192 each read builds their index in memory until cxtd index stores a v3 one
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM (SELECT repo_id, body FROM anchored_sessions UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE jsonb_typeof(p.part->'doc') = 'string'),
-- Before 0192 the view lists the v2 index of a document that has no v3 one;
-- after it, nothing (so this also runs on the schema of this release).
v2only AS MATERIALIZED (
  SELECT i.hash, i.event_count FROM doc_read_index_current i
  WHERE NOT EXISTS (SELECT 1 FROM doc_read_indexes_v3 x WHERE x.hash = i.hash))
SELECT CASE WHEN EXISTS (SELECT 1 FROM repo_blobs rb JOIN named n ON n.repo_id = rb.repo_id AND n.hash = rb.hash
                         WHERE rb.kind = 'doc' AND rb.hash = o.hash) THEN '1 named: cxtd index stores its v3 index'
            WHEN EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.kind = 'doc' AND rb.hash = o.hash) THEN '2 held, named by no report: step B deletes most'
            ELSE '3 held as no document: nothing reads it' END AS class,
       count(*) AS v2_only_docs, sum(o.event_count) AS events, max(o.event_count) AS largest_doc_events
FROM v2only o GROUP BY 1 ORDER BY 1;

\echo == R4 [step C, after 0192] search rows no event uses once the v2 events are gone (one index probe per row)
SELECT CASE WHEN EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash = t.hash) THEN '1 kept: used by a v3 block'
            ELSE '2 deleted by step C: used by no v3 block' END AS use,
       count(*) AS rows,
       sum(pg_column_size(t.search_text) + pg_column_size(t.search_lower)) AS value_bytes,
       round(pg_total_relation_size('public.doc_search_events_v2'::regclass)::numeric
             * sum(pg_column_size(t.search_text) + pg_column_size(t.search_lower))
             / NULLIF(sum(sum(pg_column_size(t.search_text) + pg_column_size(t.search_lower))) OVER (), 0))::bigint AS share_of_table_bytes
FROM doc_search_events_v2 t
GROUP BY 1 ORDER BY 1;

\echo == R5 [step B] documents by why they stay or go (named = a stored or kept replaced report of the same repository names it)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM (SELECT repo_id, body FROM anchored_sessions UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE jsonb_typeof(p.part->'doc') = 'string'),
recent AS MATERIALIZED (
  SELECT DISTINCT j.repo_id, convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash
  FROM doc_finalization_jobs j
  WHERE (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > now() - interval '7 days')
    AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
unreadable AS MATERIALIZED (
  SELECT DISTINCT j.repo_id FROM doc_finalization_jobs j
  WHERE (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > now() - interval '7 days')
    AND NOT pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
accounted AS MATERIALIZED (
  SELECT r.id AS repo_id, r.repository_id, w.owner_namespace_id AS namespace_id
  FROM repos r LEFT JOIN repositories w ON w.id = r.repository_id),
fresh AS MATERIALIZED (
  SELECT a.repo_id, substr(l.object_key, 6) AS hash FROM accounted a
  JOIN storage_repository_ledger l ON l.repository_id = a.repository_id
  WHERE l.occurred_at > now() - interval '24 hours' AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'
  UNION
  SELECT a.repo_id, substr(l.object_key, 6) FROM accounted a
  JOIN storage_usage_ledger l ON l.namespace_id = a.namespace_id
  WHERE l.occurred_at > now() - interval '24 hours' AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'),
pinned AS MATERIALIZED (
  SELECT DISTINCT published_doc AS hash FROM doc_read_block_preparations_v3 WHERE published_doc IS NOT NULL),
classed AS MATERIALIZED (
  SELECT rb.repo_id, rb.kind, rb.hash,
         CASE WHEN rb.kind IN ('memory', 'memory_chunk') THEN 'A'
              WHEN rb.kind <> 'doc' THEN 'kept'
              WHEN EXISTS (SELECT 1 FROM named n WHERE n.repo_id = rb.repo_id AND n.hash = rb.hash) THEN '1 kept: named by a report'
              WHEN EXISTS (SELECT 1 FROM unreadable u WHERE u.repo_id = rb.repo_id) THEN '2 kept: its repository has a pending or recent job that cannot be read'
              WHEN NOT EXISTS (SELECT 1 FROM accounted a WHERE a.repo_id = rb.repo_id AND (a.repository_id IS NOT NULL OR a.namespace_id IS NOT NULL))
                THEN '3 kept: its repository has no storage accounting to date it'
              WHEN EXISTS (SELECT 1 FROM recent x WHERE x.repo_id = rb.repo_id AND x.hash = rb.hash)
                THEN '4 kept: a job pending, or created, retried or leased in the last 7 days names it'
              WHEN EXISTS (SELECT 1 FROM fresh f WHERE f.repo_id = rb.repo_id AND f.hash = rb.hash)
                THEN '5 kept: uploaded in the last 24 hours (its report may be on its way)'
              WHEN EXISTS (SELECT 1 FROM pinned p WHERE p.hash = rb.hash) THEN '6 kept: a read preparation is published to it'
              ELSE 'B' END AS class
  FROM repo_blobs rb)
SELECT CASE c.class WHEN 'B' THEN '7 deleted by step B: named by no report' ELSE c.class END AS class,
       count(*) AS doc_grants, count(DISTINCT c.repo_id) AS repos,
       sum(pg_column_size(b.bytes)) AS disk_bytes_per_grant
FROM classed c JOIN blobs b ON b.hash = c.hash
WHERE c.kind = 'doc'
GROUP BY 1 ORDER BY 1;

\echo == R6 [steps A and B] bodies freed (every grant of the body goes), and the derived rows that go with them through ON DELETE CASCADE
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM (SELECT repo_id, body FROM anchored_sessions UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE jsonb_typeof(p.part->'doc') = 'string'),
recent AS MATERIALIZED (
  SELECT DISTINCT j.repo_id, convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash
  FROM doc_finalization_jobs j
  WHERE (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > now() - interval '7 days')
    AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
unreadable AS MATERIALIZED (
  SELECT DISTINCT j.repo_id FROM doc_finalization_jobs j
  WHERE (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > now() - interval '7 days')
    AND NOT pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
accounted AS MATERIALIZED (
  SELECT r.id AS repo_id, r.repository_id, w.owner_namespace_id AS namespace_id
  FROM repos r LEFT JOIN repositories w ON w.id = r.repository_id),
fresh AS MATERIALIZED (
  SELECT a.repo_id, substr(l.object_key, 6) AS hash FROM accounted a
  JOIN storage_repository_ledger l ON l.repository_id = a.repository_id
  WHERE l.occurred_at > now() - interval '24 hours' AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'
  UNION
  SELECT a.repo_id, substr(l.object_key, 6) FROM accounted a
  JOIN storage_usage_ledger l ON l.namespace_id = a.namespace_id
  WHERE l.occurred_at > now() - interval '24 hours' AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'),
pinned AS MATERIALIZED (
  SELECT DISTINCT published_doc AS hash FROM doc_read_block_preparations_v3 WHERE published_doc IS NOT NULL),
classed AS MATERIALIZED (
  SELECT rb.repo_id, rb.kind, rb.hash,
         CASE WHEN rb.kind IN ('memory', 'memory_chunk') THEN 'A'
              WHEN rb.kind <> 'doc' THEN 'kept'
              WHEN EXISTS (SELECT 1 FROM named n WHERE n.repo_id = rb.repo_id AND n.hash = rb.hash) THEN '1 kept: named by a report'
              WHEN EXISTS (SELECT 1 FROM unreadable u WHERE u.repo_id = rb.repo_id) THEN '2 kept: its repository has a pending or recent job that cannot be read'
              WHEN NOT EXISTS (SELECT 1 FROM accounted a WHERE a.repo_id = rb.repo_id AND (a.repository_id IS NOT NULL OR a.namespace_id IS NOT NULL))
                THEN '3 kept: its repository has no storage accounting to date it'
              WHEN EXISTS (SELECT 1 FROM recent x WHERE x.repo_id = rb.repo_id AND x.hash = rb.hash)
                THEN '4 kept: a job pending, or created, retried or leased in the last 7 days names it'
              WHEN EXISTS (SELECT 1 FROM fresh f WHERE f.repo_id = rb.repo_id AND f.hash = rb.hash)
                THEN '5 kept: uploaded in the last 24 hours (its report may be on its way)'
              WHEN EXISTS (SELECT 1 FROM pinned p WHERE p.hash = rb.hash) THEN '6 kept: a read preparation is published to it'
              ELSE 'B' END AS class
  FROM repo_blobs rb),
gone AS MATERIALIZED (SELECT repo_id, kind, hash FROM classed WHERE class IN ('A', 'B')),
freed AS MATERIALIZED (
  SELECT g.hash, bool_or(g.kind = 'doc') AS doc FROM gone g
  WHERE NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash = g.hash
                    AND NOT EXISTS (SELECT 1 FROM gone x WHERE x.repo_id = rb.repo_id AND x.kind = rb.kind AND x.hash = rb.hash))
  GROUP BY g.hash)
SELECT 'blobs (bodies)' AS rel, count(*) AS rows, sum(pg_column_size(b.bytes)) AS stored_bytes,
       round(pg_total_relation_size('public.blobs'::regclass)::numeric * sum(pg_column_size(b.bytes))
             / NULLIF((SELECT sum(pg_column_size(x.bytes)) FROM blobs x), 0))::bigint AS share_of_table_bytes
FROM freed f JOIN blobs b ON b.hash = f.hash
UNION ALL SELECT 'blobs of documents (step B)', count(*), sum(pg_column_size(b.bytes)), NULL FROM freed f JOIN blobs b ON b.hash = f.hash WHERE f.doc
UNION ALL SELECT 'blobs of memory grants only (step A)', count(*), sum(pg_column_size(b.bytes)), NULL FROM freed f JOIN blobs b ON b.hash = f.hash WHERE NOT f.doc
UNION ALL SELECT 'doc_read_indexes_v3', count(*), sum(pg_column_size(i.envelope)),
       round(pg_total_relation_size('public.doc_read_indexes_v3'::regclass)::numeric * count(*) / NULLIF((SELECT count(*) FROM doc_read_indexes_v3), 0))::bigint
FROM freed f JOIN doc_read_indexes_v3 i ON i.hash = f.hash
UNION ALL SELECT 'doc_read_block_locations_v3', count(*), NULL,
       round(pg_total_relation_size('public.doc_read_block_locations_v3'::regclass)::numeric * count(*) / NULLIF((SELECT count(*) FROM doc_read_block_locations_v3), 0))::bigint
FROM freed f JOIN doc_read_block_locations_v3 l ON l.doc_hash = f.hash
UNION ALL SELECT 'doc_range_indexes_v1', count(*), sum(pg_column_size(t.header)),
       round(pg_total_relation_size('public.doc_range_indexes_v1'::regclass)::numeric * count(*) / NULLIF((SELECT count(*) FROM doc_range_indexes_v1), 0))::bigint
FROM freed f JOIN doc_range_indexes_v1 t ON t.hash = f.hash
UNION ALL SELECT 'doc_range_pages_v1', count(*), sum(pg_column_size(t.bytes)),
       round(pg_total_relation_size('public.doc_range_pages_v1'::regclass)::numeric * sum(pg_column_size(t.bytes))
             / NULLIF((SELECT sum(pg_column_size(x.bytes)) FROM doc_range_pages_v1 x), 0))::bigint
FROM freed f JOIN doc_range_pages_v1 t ON t.doc_hash = f.hash
UNION ALL SELECT 'doc_range_generations_v2', count(*), sum(pg_column_size(t.descriptor)),
       round(pg_total_relation_size('public.doc_range_generations_v2'::regclass)::numeric * count(*) / NULLIF((SELECT count(*) FROM doc_range_generations_v2), 0))::bigint
FROM freed f JOIN doc_range_generations_v2 t ON t.doc_hash = f.hash
UNION ALL SELECT 'doc_range_objects_v2', count(*), sum(pg_column_size(t.bytes)),
       round(pg_total_relation_size('public.doc_range_objects_v2'::regclass)::numeric * sum(pg_column_size(t.bytes))
             / NULLIF((SELECT sum(pg_column_size(x.bytes)) FROM doc_range_objects_v2 x), 0))::bigint
FROM freed f JOIN doc_range_objects_v2 t ON t.doc_hash = f.hash
UNION ALL SELECT 'doc_visible_generations_v1', count(*), sum(pg_column_size(t.descriptor)),
       round(pg_total_relation_size('public.doc_visible_generations_v1'::regclass)::numeric * count(*) / NULLIF((SELECT count(*) FROM doc_visible_generations_v1), 0))::bigint
FROM freed f JOIN doc_visible_generations_v1 t ON t.doc_hash = f.hash
UNION ALL SELECT 'doc_legacy_byte_stages_v1', count(*), NULL,
       round(pg_total_relation_size('public.doc_legacy_byte_stages_v1'::regclass)::numeric * count(*) / NULLIF((SELECT count(*) FROM doc_legacy_byte_stages_v1), 0))::bigint
FROM freed f JOIN doc_legacy_byte_stages_v1 t ON t.doc_hash = f.hash;

\echo == R7 [steps A and B] counted storage each space and repository gives back (from the accounting objects, largest 20 each)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM (SELECT repo_id, body FROM anchored_sessions UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE jsonb_typeof(p.part->'doc') = 'string'),
recent AS MATERIALIZED (
  SELECT DISTINCT j.repo_id, convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash
  FROM doc_finalization_jobs j
  WHERE (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > now() - interval '7 days')
    AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
unreadable AS MATERIALIZED (
  SELECT DISTINCT j.repo_id FROM doc_finalization_jobs j
  WHERE (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > now() - interval '7 days')
    AND NOT pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
accounted AS MATERIALIZED (
  SELECT r.id AS repo_id, r.repository_id, w.owner_namespace_id AS namespace_id
  FROM repos r LEFT JOIN repositories w ON w.id = r.repository_id),
fresh AS MATERIALIZED (
  SELECT a.repo_id, substr(l.object_key, 6) AS hash FROM accounted a
  JOIN storage_repository_ledger l ON l.repository_id = a.repository_id
  WHERE l.occurred_at > now() - interval '24 hours' AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'
  UNION
  SELECT a.repo_id, substr(l.object_key, 6) FROM accounted a
  JOIN storage_usage_ledger l ON l.namespace_id = a.namespace_id
  WHERE l.occurred_at > now() - interval '24 hours' AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'),
pinned AS MATERIALIZED (
  SELECT DISTINCT published_doc AS hash FROM doc_read_block_preparations_v3 WHERE published_doc IS NOT NULL),
classed AS MATERIALIZED (
  SELECT rb.repo_id, rb.kind, rb.hash,
         CASE WHEN rb.kind IN ('memory', 'memory_chunk') THEN 'A'
              WHEN rb.kind <> 'doc' THEN 'kept'
              WHEN EXISTS (SELECT 1 FROM named n WHERE n.repo_id = rb.repo_id AND n.hash = rb.hash) THEN '1 kept: named by a report'
              WHEN EXISTS (SELECT 1 FROM unreadable u WHERE u.repo_id = rb.repo_id) THEN '2 kept: its repository has a pending or recent job that cannot be read'
              WHEN NOT EXISTS (SELECT 1 FROM accounted a WHERE a.repo_id = rb.repo_id AND (a.repository_id IS NOT NULL OR a.namespace_id IS NOT NULL))
                THEN '3 kept: its repository has no storage accounting to date it'
              WHEN EXISTS (SELECT 1 FROM recent x WHERE x.repo_id = rb.repo_id AND x.hash = rb.hash)
                THEN '4 kept: a job pending, or created, retried or leased in the last 7 days names it'
              WHEN EXISTS (SELECT 1 FROM fresh f WHERE f.repo_id = rb.repo_id AND f.hash = rb.hash)
                THEN '5 kept: uploaded in the last 24 hours (its report may be on its way)'
              WHEN EXISTS (SELECT 1 FROM pinned p WHERE p.hash = rb.hash) THEN '6 kept: a read preparation is published to it'
              ELSE 'B' END AS class
  FROM repo_blobs rb),
held AS MATERIALIZED (
  SELECT c.repo_id, c.hash, a.repository_id, a.namespace_id, c.class IN ('A', 'B') AS goes
  FROM classed c JOIN accounted a ON a.repo_id = c.repo_id),
space AS (
  SELECT namespace_id, hash FROM held WHERE namespace_id IS NOT NULL GROUP BY 1, 2 HAVING bool_and(goes)),
repository AS (
  SELECT repository_id, hash FROM held WHERE repository_id IS NOT NULL GROUP BY 1, 2 HAVING bool_and(goes))
(SELECT 'space' AS account, s.namespace_id AS id, count(*) AS objects, sum(o.bytes) AS counted_bytes_released,
        (SELECT a.current_bytes FROM storage_accounts a WHERE a.namespace_id = s.namespace_id) AS counted_bytes_now
 FROM space s JOIN storage_usage_objects o ON o.namespace_id = s.namespace_id AND o.object_key = 'blob:' || s.hash
 GROUP BY s.namespace_id ORDER BY 4 DESC NULLS LAST LIMIT 20)
UNION ALL
(SELECT 'repository', s.repository_id, count(*), sum(o.bytes),
        (SELECT a.current_bytes FROM storage_repository_accounts a WHERE a.repository_id = s.repository_id)
 FROM repository s JOIN storage_repository_objects o ON o.repository_id = s.repository_id AND o.object_key = 'blob:' || s.hash
 GROUP BY s.repository_id ORDER BY 4 DESC NULLS LAST LIMIT 20);

\echo == K1 [kept] range tables: rows by whether a report names their document (nothing in the server reads them; root publication writes them)
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash
  FROM (SELECT body FROM anchored_sessions UNION ALL SELECT body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE jsonb_typeof(p.part->'doc') = 'string')
SELECT 'doc_range_generations_v2' AS rel, (n.hash IS NOT NULL) AS named, count(*) AS rows, count(DISTINCT g.doc_hash) AS docs
FROM doc_range_generations_v2 g LEFT JOIN named n ON n.hash = g.doc_hash GROUP BY 1, 2
UNION ALL
SELECT 'doc_range_indexes_v1', (n.hash IS NOT NULL), count(*), count(DISTINCT t.hash)
FROM doc_range_indexes_v1 t LEFT JOIN named n ON n.hash = t.hash GROUP BY 1, 2
ORDER BY 1, 2;

\echo == K2 [kept] bodies held by no repository (no grant of any kind; nothing in this cleanup deletes them)
SELECT count(*) AS bodies, sum(pg_column_size(b.bytes)) AS stored_bytes
FROM blobs b WHERE NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash = b.hash);

\echo == K3 [kept] chunk grants (the orphan chunk cleanup, CXT_CHUNK_CLEANUP, decides which are unused; its report is in the API log)
SELECT count(*) AS chunk_grants, count(DISTINCT rb.hash) AS chunk_bodies, count(DISTINCT rb.repo_id) AS repos
FROM repo_blobs rb WHERE rb.kind = 'chunk';

\echo == done
