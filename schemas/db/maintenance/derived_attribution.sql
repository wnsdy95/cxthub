-- Which documents the derived tables' bytes belong to: named by a stored
-- session report, held but named by none, held only as another kind, or held
-- by no repository. Read only, one statement per heading, errors tolerated.
-- Statements marked [owner] read a table the runtime account is known or
-- likely not to read; run the file once as the runtime and once as the
-- owner (or the migration admin) and keep the output of both.
--   psql "$DSN" -X -P pager=off -f derived_attribution.sql
-- Byte shares are proportional allocations of pg_total_relation_size by a
-- per-row weight (stored value size or row count); they are estimates.
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '15min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '15min';
SET work_mem = '64MB';
SET application_name = 'cxthub-derived-attribution';

\echo == A0 who runs this, and which rights the next statements and the delete triggers need (catalog only)
SELECT current_user, r.rolname, t.rel,
       has_table_privilege(r.oid, t.rel, 'SELECT') AS sel,
       has_table_privilege(r.oid, t.rel, 'INSERT') AS ins,
       has_table_privilege(r.oid, t.rel, 'UPDATE') AS upd,
       has_table_privilege(r.oid, t.rel, 'DELETE') AS del,
       c.relowner::regrole AS owner
FROM pg_roles r
CROSS JOIN (VALUES ('public.anchored_sessions'), ('public.repo_blobs'), ('public.blobs'), ('public.repos'),
                   ('public.repositories'), ('public.storage_accounts'), ('public.doc_finalization_jobs'),
                   ('public.doc_read_index_current'), ('public.doc_read_event_locations_current'),
                   ('public.doc_read_indexes_v2'), ('public.doc_read_events_v2'), ('public.doc_search_events_v2'),
                   ('public.doc_read_indexes_v3'), ('public.doc_read_blocks_v3'), ('public.doc_read_block_events_v3'),
                   ('public.doc_read_block_locations_v3'), ('public.doc_read_block_preparations_v3'),
                   ('public.doc_range_indexes_v1'), ('public.doc_range_pages_v1'), ('public.doc_range_generations_v2'),
                   ('public.doc_range_objects_v2'), ('public.doc_visible_generations_v1')) AS t(rel)
JOIN pg_class c ON c.oid = t.rel::regclass
WHERE r.rolname = current_user OR r.rolname ~ '^cxt_runtime'
ORDER BY 2, 3;

\echo == A1 sizes of the derived tables, and the planner row estimates (catalog only)
SELECT c.relname, c.relkind, c.relowner::regrole AS owner,
       pg_total_relation_size(c.oid) AS total_bytes, pg_relation_size(c.oid) AS heap_bytes,
       COALESCE(pg_total_relation_size(NULLIF(c.reltoastrelid, 0::oid)), 0) AS toast_bytes,
       pg_indexes_size(c.oid) AS index_bytes, c.reltuples::bigint AS estimated_rows,
       s.n_live_tup, s.n_dead_tup, s.n_tup_ins, s.n_tup_del, s.last_autovacuum, s.last_vacuum
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'public'
LEFT JOIN pg_stat_user_tables s ON s.relid = c.oid
WHERE c.relname IN ('blobs', 'repo_blobs', 'doc_read_indexes_v2', 'doc_read_events_v2', 'doc_search_events_v2',
                    'doc_read_indexes_v3', 'doc_read_blocks_v3', 'doc_read_block_events_v3',
                    'doc_read_block_locations_v3', 'doc_read_block_preparations_v3',
                    'doc_range_indexes_v1', 'doc_range_pages_v1', 'doc_range_generations_v2',
                    'doc_range_objects_v2', 'doc_visible_generations_v1')
ORDER BY 4 DESC;

\echo == A2 what could still write or pin derived rows: jobs by identity and state, root repositories, pins, owned repositories
SELECT convert_from(j.payload, 'UTF8')::jsonb->>'doc_identity' AS doc_identity, j.state,
       count(*) AS jobs, max(j.created_at) AS last_created
FROM doc_finalization_jobs j
WHERE pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')
GROUP BY 1, 2 ORDER BY 1, 2;
SELECT r.required_doc_identity, (w.owner_namespace_id IS NOT NULL) AS owned_by_namespace, count(*) AS repos
FROM repos r LEFT JOIN repositories w ON w.id = r.repository_id
GROUP BY 1, 2 ORDER BY 1, 2;
SELECT count(*) AS pins, count(DISTINCT block_hash) AS pinned_blocks, count(*) FILTER (WHERE published_doc IS NOT NULL) AS published
FROM doc_read_block_preparations_v3;

\echo == A3 held documents by class and repository: job rows, manifest encoding, read index
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.hash, bool_or(rb.kind = 'doc' AND n.hash IS NOT NULL) AS named, bool_or(rb.kind = 'doc') AS doc,
         bool_or(rb.kind <> 'doc') AS other
  FROM repo_blobs rb LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash),
jobdoc AS MATERIALIZED (
  SELECT DISTINCT j.repo_id, convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash FROM doc_finalization_jobs j
  WHERE j.state <> 'rejected' AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb'))
SELECT CASE WHEN g.named THEN '1 named' WHEN g.other THEN '2b unnamed, hash also held as another kind'
            ELSE '2 unnamed' END AS class,
       rb.repo_id,
       count(*) AS doc_grants,
       count(*) FILTER (WHERE jd.hash IS NOT NULL) AS with_job_row,
       count(*) FILTER (WHERE substring(b.bytes FROM 1 FOR 4) = '\x28b52ffd'::bytea) AS zstd_manifest,
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM doc_read_indexes_v3 x WHERE x.hash = rb.hash)) AS v3_indexed,
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM doc_read_index_current x WHERE x.hash = rb.hash)) AS indexed_v3_or_v2,
       sum(pg_column_size(b.bytes)) AS manifest_disk_bytes
FROM repo_blobs rb JOIN blobs b ON b.hash = rb.hash JOIN grants g ON g.hash = rb.hash
LEFT JOIN jobdoc jd ON jd.repo_id = rb.repo_id AND jd.hash = rb.hash
WHERE rb.kind = 'doc'
GROUP BY 1, 2 ORDER BY 1, 2;

\echo == A4 blobs by what holds them (disk bytes are the stored, possibly compressed, values)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.hash, bool_or(rb.kind = 'doc' AND n.hash IS NOT NULL) AS named, bool_or(rb.kind = 'doc') AS doc,
         bool_or(rb.kind = 'chunk') AS chunk, bool_or(rb.kind IN ('memory', 'memory_chunk')) AS memory,
         count(DISTINCT rb.repo_id) AS repos
  FROM repo_blobs rb LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash)
SELECT CASE WHEN g.hash IS NULL THEN '5 held by no repository'
            WHEN g.named THEN '1 named document'
            WHEN g.doc THEN '2 unnamed document'
            WHEN g.chunk AND g.memory THEN '3b chunk, also memory'
            WHEN g.chunk THEN '3 chunk'
            ELSE '4 memory or memory_chunk only' END AS holder,
       count(*) AS blobs, count(*) FILTER (WHERE g.repos > 1) AS held_by_several_repos,
       sum(pg_column_size(b.bytes)) AS disk_bytes,
       round(pg_total_relation_size('public.blobs'::regclass) * sum(pg_column_size(b.bytes))
             / NULLIF(sum(sum(pg_column_size(b.bytes))) OVER (), 0))::bigint AS share_of_blobs_bytes
FROM blobs b LEFT JOIN grants g ON g.hash = b.hash
GROUP BY 1 ORDER BY 1;

\echo == A5 read index v3 and its locations by document class (locations exact, from a grouped scan)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.hash, bool_or(rb.kind = 'doc' AND n.hash IS NOT NULL) AS named, bool_or(rb.kind = 'doc') AS doc
  FROM repo_blobs rb LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash),
locs AS MATERIALIZED (SELECT doc_hash, count(*) AS rows FROM doc_read_block_locations_v3 GROUP BY doc_hash),
per AS (
  SELECT CASE WHEN g.named THEN '1 named' WHEN g.doc THEN '2 unnamed' WHEN g.hash IS NOT NULL THEN '3 held only as another kind'
              ELSE '4 held by no repository' END AS class,
         i.event_count, pg_column_size(i.envelope) AS envelope_bytes, COALESCE(l.rows, 0) AS location_rows
  FROM doc_read_indexes_v3 i LEFT JOIN grants g ON g.hash = i.hash LEFT JOIN locs l ON l.doc_hash = i.hash)
SELECT class, count(*) AS docs, sum(event_count) AS events, sum(location_rows) AS location_rows,
       round(pg_total_relation_size('public.doc_read_indexes_v3'::regclass) * sum(envelope_bytes)
             / NULLIF(sum(sum(envelope_bytes)) OVER (), 0))::bigint AS share_of_indexes_v3_bytes,
       round(pg_total_relation_size('public.doc_read_block_locations_v3'::regclass) * sum(location_rows)
             / NULLIF(sum(sum(location_rows)) OVER (), 0))::bigint AS share_of_locations_bytes
FROM per GROUP BY 1 ORDER BY 1;

\echo == A6 blocks and block events by the best class of the documents that locate them (block events weighted by event_count)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.hash, bool_or(rb.kind = 'doc' AND n.hash IS NOT NULL) AS named, bool_or(rb.kind = 'doc') AS doc
  FROM repo_blobs rb LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash),
docclass AS MATERIALIZED (
  SELECT i.hash, CASE WHEN g.named THEN 1 WHEN g.doc THEN 2 WHEN g.hash IS NOT NULL THEN 3 ELSE 4 END AS rank
  FROM doc_read_indexes_v3 i LEFT JOIN grants g ON g.hash = i.hash),
blockclass AS MATERIALIZED (
  SELECT l.block_hash, min(d.rank) AS rank FROM doc_read_block_locations_v3 l JOIN docclass d ON d.hash = l.doc_hash
  GROUP BY l.block_hash),
pinned AS MATERIALIZED (SELECT DISTINCT block_hash FROM doc_read_block_preparations_v3),
per AS (
  SELECT CASE bc.rank WHEN 1 THEN '1 used by a named document' WHEN 2 THEN '2 used only by unnamed documents'
                      WHEN 3 THEN '3 used only by documents held as another kind' WHEN 4 THEN '4 used only by documents held by no repository'
                      ELSE CASE WHEN p.block_hash IS NOT NULL THEN '5 pinned by a job only' ELSE '6 no location, no pin' END END AS class,
         b.event_count
  FROM doc_read_blocks_v3 b LEFT JOIN blockclass bc ON bc.block_hash = b.hash LEFT JOIN pinned p ON p.block_hash = b.hash)
SELECT class, count(*) AS blocks, sum(event_count) AS block_event_rows,
       round(pg_total_relation_size('public.doc_read_blocks_v3'::regclass) * count(*)
             / NULLIF(sum(count(*)) OVER (), 0))::bigint AS share_of_blocks_bytes,
       round(pg_total_relation_size('public.doc_read_block_events_v3'::regclass) * sum(event_count)
             / NULLIF(sum(sum(event_count)) OVER (), 0))::bigint AS share_of_block_events_bytes
FROM per GROUP BY 1 ORDER BY 1;

\echo == A7 documents readable only through the v2 part of the views (runtime can run this; v2-only means no v3 row)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.hash, bool_or(rb.kind = 'doc' AND n.hash IS NOT NULL) AS named, bool_or(rb.kind = 'doc') AS doc
  FROM repo_blobs rb LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash),
v2only AS MATERIALIZED (
  SELECT v.hash, v.event_count FROM doc_read_index_current v
  WHERE NOT EXISTS (SELECT 1 FROM doc_read_indexes_v3 x WHERE x.hash = v.hash))
SELECT CASE WHEN g.named THEN '1 named' WHEN g.doc THEN '2 unnamed' WHEN g.hash IS NOT NULL THEN '3 held only as another kind'
            ELSE '4 held by no repository' END AS class,
       count(*) AS v2_only_docs, sum(o.event_count) AS events, max(o.event_count) AS largest_doc_events
FROM v2only o LEFT JOIN grants g ON g.hash = o.hash
GROUP BY 1 ORDER BY 1;

\echo == A8 [owner] the whole v2 pair by class, including documents a v3 row already shadows (events weighted by event_count)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.hash, bool_or(rb.kind = 'doc' AND n.hash IS NOT NULL) AS named, bool_or(rb.kind = 'doc') AS doc
  FROM repo_blobs rb LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash),
per AS (
  SELECT CASE WHEN g.named THEN '1 named' WHEN g.doc THEN '2 unnamed' WHEN g.hash IS NOT NULL THEN '3 held only as another kind'
              ELSE '4 held by no repository' END AS class,
         EXISTS (SELECT 1 FROM doc_read_indexes_v3 x WHERE x.hash = i.hash) AS shadowed_by_v3, i.event_count
  FROM doc_read_indexes_v2 i LEFT JOIN grants g ON g.hash = i.hash)
SELECT class, shadowed_by_v3, count(*) AS docs, sum(event_count) AS event_rows_expected,
       round(pg_total_relation_size('public.doc_read_events_v2'::regclass) * sum(event_count)
             / NULLIF(sum(sum(event_count)) OVER (), 0))::bigint AS share_of_events_v2_bytes
FROM per GROUP BY 1, 2 ORDER BY 1, 2;

\echo == A8b [owner] check that event_count matches the stored event rows (one index probe per v2 document)
SELECT count(*) AS docs, sum(i.event_count) AS sum_event_count, sum(e.rows) AS stored_rows,
       count(*) FILTER (WHERE e.rows <> i.event_count) AS docs_differing
FROM doc_read_indexes_v2 i
CROSS JOIN LATERAL (SELECT count(*) AS rows FROM doc_read_events_v2 x WHERE x.doc_hash = i.hash) e;

\echo == A9 [owner for the v2 probe] search rows by what still uses them (one index probe per row)
SELECT CASE WHEN EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash = t.hash) THEN '1 used by a v3 block'
            WHEN EXISTS (SELECT 1 FROM doc_read_events_v2 e WHERE e.event_hash = t.hash) THEN '2 used only by v2 events'
            ELSE '3 used by nothing' END AS use,
       count(*) AS rows, sum(pg_column_size(t.search_text) + pg_column_size(t.search_lower)) AS value_bytes,
       round(pg_total_relation_size('public.doc_search_events_v2'::regclass)
             * sum(pg_column_size(t.search_text) + pg_column_size(t.search_lower))
             / NULLIF(sum(sum(pg_column_size(t.search_text) + pg_column_size(t.search_lower))) OVER (), 0))::bigint AS share_of_search_bytes
FROM doc_search_events_v2 t
GROUP BY 1 ORDER BY 1;

\echo == A10 [maybe owner] the five range tables by document class and layout (stored value sizes; no TOAST value is fetched)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
grants AS MATERIALIZED (
  SELECT rb.hash, bool_or(rb.kind = 'doc' AND n.hash IS NOT NULL) AS named, bool_or(rb.kind = 'doc') AS doc
  FROM repo_blobs rb LEFT JOIN named n ON rb.kind = 'doc' AND n.repo_id = rb.repo_id AND n.hash = rb.hash
  GROUP BY rb.hash),
rows AS (
  SELECT 'doc_range_indexes_v1' AS rel, hash, pg_column_size(header) AS w FROM doc_range_indexes_v1
  UNION ALL SELECT 'doc_range_pages_v1', doc_hash, pg_column_size(bytes) FROM doc_range_pages_v1
  UNION ALL SELECT 'doc_range_generations_v2', doc_hash, pg_column_size(descriptor) FROM doc_range_generations_v2
  UNION ALL SELECT 'doc_range_objects_v2', doc_hash, pg_column_size(bytes) FROM doc_range_objects_v2
  UNION ALL SELECT 'doc_visible_generations_v1', doc_hash, pg_column_size(descriptor) FROM doc_visible_generations_v1),
layout AS MATERIALIZED (SELECT doc_hash, max(range_layout_version) AS v FROM doc_range_generations_v2 GROUP BY doc_hash),
per AS (
  SELECT r.rel,
         CASE WHEN g.named THEN '1 named' WHEN g.doc THEN '2 unnamed' WHEN g.hash IS NOT NULL THEN '3 held only as another kind'
              ELSE '4 held by no repository' END AS class,
         CASE WHEN l.v = 2 THEN 'root' WHEN l.v BETWEEN 3 AND 6 THEN 'legacy' WHEN l.doc_hash IS NULL THEN 'no generation'
              ELSE 'layout ' || l.v END AS layout,
         r.hash, r.w
  FROM rows r LEFT JOIN grants g ON g.hash = r.hash LEFT JOIN layout l ON l.doc_hash = r.hash)
SELECT rel, class, layout, count(DISTINCT hash) AS docs, count(*) AS rows, sum(w) AS value_bytes,
       round(pg_total_relation_size(('public.' || rel)::regclass) * sum(w)
             / NULLIF(sum(sum(w)) OVER (PARTITION BY rel), 0))::bigint AS share_of_table_bytes
FROM per GROUP BY 1, 2, 3 ORDER BY 1, 2, 3;

\echo == A11 named documents: how each would be read today (the cost of losing an index)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT CASE WHEN NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.repo_id = n.repo_id AND rb.kind = 'doc' AND rb.hash = n.hash) THEN '0 not held (report refused or content gone)'
            WHEN EXISTS (SELECT 1 FROM doc_read_indexes_v3 x WHERE x.hash = n.hash) THEN '1 v3 index'
            WHEN EXISTS (SELECT 1 FROM doc_read_index_current v WHERE v.hash = n.hash) THEN '2 v2 index only'
            ELSE '3 no index: rebuilt in memory on every read' END AS read_path,
       count(*) AS named_docs, count(DISTINCT n.repo_id) AS repos
FROM named n GROUP BY 1 ORDER BY 1;

\echo == done
