-- Which documents the range tables' bytes belong to: documents a stored
-- session report names (with the identity the report gives them), or others.
-- The range tables serve conversations stored with the manifest-root identity,
-- which cxthub.io uses, so they are not assumed to be dead. Read only, one
-- statement per heading, errors tolerated.
--   psql "$DSN" -X -P pager=off -f range_attribution.sql
-- Byte shares are proportional allocations of pg_total_relation_size by a
-- per-row weight (stored value size or row count); they are estimates.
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
SET application_name = 'cxthub-range-attribution';

\echo == A10a named documents by the identity their report gives them
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash, COALESCE(p.part->>'identity', '') AS identity FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT identity, count(*) AS named_docs FROM named GROUP BY 1 ORDER BY 1;

\echo == A10 doc_range_indexes_v1: rows of documents a stored report names, and of the others (stored value sizes; no value is fetched)
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash, COALESCE(p.part->>'identity', '') AS identity FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT CASE WHEN n.hash IS NOT NULL THEN '1 named (' || n.identity || ')' ELSE '2 not named' END AS class,
       count(DISTINCT t.hash) AS docs, count(*) AS rows, sum(pg_column_size(t.header)) AS value_bytes,
       round(pg_total_relation_size('public.doc_range_indexes_v1'::regclass) * sum(pg_column_size(t.header))
             / NULLIF(sum(sum(pg_column_size(t.header))) OVER (), 0))::bigint AS share_of_table_bytes
FROM doc_range_indexes_v1 t LEFT JOIN named n ON n.hash = t.hash
GROUP BY 1 ORDER BY 1;

\echo == A10 doc_range_pages_v1: rows of documents a stored report names, and of the others (stored value sizes; no value is fetched)
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash, COALESCE(p.part->>'identity', '') AS identity FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT CASE WHEN n.hash IS NOT NULL THEN '1 named (' || n.identity || ')' ELSE '2 not named' END AS class,
       count(DISTINCT t.doc_hash) AS docs, count(*) AS rows, sum(pg_column_size(t.bytes)) AS value_bytes,
       round(pg_total_relation_size('public.doc_range_pages_v1'::regclass) * sum(pg_column_size(t.bytes))
             / NULLIF(sum(sum(pg_column_size(t.bytes))) OVER (), 0))::bigint AS share_of_table_bytes
FROM doc_range_pages_v1 t LEFT JOIN named n ON n.hash = t.doc_hash
GROUP BY 1 ORDER BY 1;

\echo == A10 doc_range_generations_v2: rows of documents a stored report names, and of the others (stored value sizes; no value is fetched)
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash, COALESCE(p.part->>'identity', '') AS identity FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT CASE WHEN n.hash IS NOT NULL THEN '1 named (' || n.identity || ')' ELSE '2 not named' END AS class,
       count(DISTINCT t.doc_hash) AS docs, count(*) AS rows, sum(pg_column_size(t.descriptor)) AS value_bytes,
       round(pg_total_relation_size('public.doc_range_generations_v2'::regclass) * sum(pg_column_size(t.descriptor))
             / NULLIF(sum(sum(pg_column_size(t.descriptor))) OVER (), 0))::bigint AS share_of_table_bytes
FROM doc_range_generations_v2 t LEFT JOIN named n ON n.hash = t.doc_hash
GROUP BY 1 ORDER BY 1;

\echo == A10 doc_range_objects_v2: rows of documents a stored report names, and of the others (stored value sizes; no value is fetched)
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash, COALESCE(p.part->>'identity', '') AS identity FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT CASE WHEN n.hash IS NOT NULL THEN '1 named (' || n.identity || ')' ELSE '2 not named' END AS class,
       count(DISTINCT t.doc_hash) AS docs, count(*) AS rows, sum(pg_column_size(t.bytes)) AS value_bytes,
       round(pg_total_relation_size('public.doc_range_objects_v2'::regclass) * sum(pg_column_size(t.bytes))
             / NULLIF(sum(sum(pg_column_size(t.bytes))) OVER (), 0))::bigint AS share_of_table_bytes
FROM doc_range_objects_v2 t LEFT JOIN named n ON n.hash = t.doc_hash
GROUP BY 1 ORDER BY 1;

\echo == A10 doc_visible_generations_v1: rows of documents a stored report names, and of the others (stored value sizes; no value is fetched)
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash, COALESCE(p.part->>'identity', '') AS identity FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT CASE WHEN n.hash IS NOT NULL THEN '1 named (' || n.identity || ')' ELSE '2 not named' END AS class,
       count(DISTINCT t.doc_hash) AS docs, count(*) AS rows, sum(pg_column_size(t.descriptor)) AS value_bytes,
       round(pg_total_relation_size('public.doc_visible_generations_v1'::regclass) * sum(pg_column_size(t.descriptor))
             / NULLIF(sum(sum(pg_column_size(t.descriptor))) OVER (), 0))::bigint AS share_of_table_bytes
FROM doc_visible_generations_v1 t LEFT JOIN named n ON n.hash = t.doc_hash
GROUP BY 1 ORDER BY 1;

\echo == A10b range layouts of generations, named or not
WITH named AS MATERIALIZED (
  SELECT DISTINCT p.part->>'doc' AS hash, COALESCE(p.part->>'identity', '') AS identity FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL)
SELECT g.range_layout_version AS layout, (n.hash IS NOT NULL) AS named, count(*) AS generations, count(DISTINCT g.doc_hash) AS docs
FROM doc_range_generations_v2 g LEFT JOIN named n ON n.hash = g.doc_hash
GROUP BY 1, 2 ORDER BY 1, 2;

\echo == done
