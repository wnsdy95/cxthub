-- Conversation documents that no session report names, counted by their
-- likely cause. Read only: every statement runs in a read-only transaction,
-- nothing is written, and no conversation text is read or printed (sizes come
-- from the stored values' headers). A statement the account may not run
-- prints its error and the rest still run.
--
-- Run on a read-only connection, as the account the server uses or one with
-- SELECT on the tables below, from inside the database's private network:
--   psql "$CXT_POSTGRES_DSN" -X -P pager=off -f unnamed_documents.sql
--
-- A document is "named" when a stored session report (anchored_sessions) or a
-- replaced report the server keeps for recovery
-- (anchored_session_replaced_reports) lists it among its content parts. The
-- rest are counted here. The server records no refused report, so a refusal
-- is inferred: the time and the session of a document come from its
-- finalization job (doc_finalization_jobs: created_at, and the envelope's
-- source_provider and session_origin_id), and the session's stored report,
-- if any, says whether a report of that session was taken after the document
-- went up. The causes this is meant to tell apart:
--   C1  the capture era, before 2026-11-28: documents uploaded with no
--       session report at all. No longer made.
--   C2  cxt uploaded the documents, then the server refused the report (422
--       over a limit, 413 over 4 MiB, 409 another account or removed), on
--       every turn: many unnamed documents per session, and the session has
--       no stored report, or one not changed since. cxt from this change on
--       stops uploading such a session (docs/CLI.md, "refused report").
--   C3  the run was cut between the documents and the report: about one
--       unnamed document per run, the open last part, usually followed by a
--       later report of the same session that names a newer last part.
-- These are estimates for a decision, never a list to delete by.
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '10min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '15min';
SET work_mem = '4MB';
SET max_parallel_workers_per_gather = 0;
SET application_name = 'cxthub-unnamed-documents';

\echo == U0 when and as whom
SELECT now() AS measured_at, current_user, current_setting('transaction_read_only') AS read_only;

\echo == U1 unnamed documents by likely cause
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM (SELECT repo_id, body FROM anchored_sessions
        UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
jobs AS MATERIALIZED (
  SELECT j.repo_id, j.state, j.created_at, x.p->>'doc_hash' AS hash,
         COALESCE(x.p #>> '{manifest,envelope,source_provider}', x.p #>> '{root_manifest,envelope,source_provider}') AS provider,
         COALESCE(x.p #>> '{manifest,envelope,session_origin_id}', x.p #>> '{root_manifest,envelope,session_origin_id}') AS session_id
  FROM doc_finalization_jobs j
  CROSS JOIN LATERAL (SELECT convert_from(j.payload, 'UTF8')::jsonb AS p OFFSET 0) AS x
  WHERE j.state <> 'rejected' AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')),
docjob AS MATERIALIZED (
  SELECT repo_id, hash, min(created_at) AS uploaded_at, min(provider) AS provider, min(session_id) AS session_id,
         bool_or(state IN ('waiting', 'running', 'retrying')) AS pending
  FROM jobs GROUP BY 1, 2),
unnamed AS MATERIALIZED (
  SELECT rb.repo_id, rb.hash, jd.uploaded_at, jd.provider, jd.session_id, COALESCE(jd.pending, false) AS pending,
         jd.hash IS NOT NULL AS has_job
  FROM repo_blobs rb
  LEFT JOIN named n ON n.repo_id = rb.repo_id AND n.hash = rb.hash
  LEFT JOIN docjob jd ON jd.repo_id = rb.repo_id AND jd.hash = rb.hash
  WHERE rb.kind = 'doc' AND n.hash IS NULL),
classed AS MATERIALIZED (
  SELECT u.*,
         CASE WHEN NOT u.has_job THEN '0 no finalization job: time and session unknown'
              WHEN u.pending THEN '1 job still pending: in flight'
              WHEN u.uploaded_at < timestamptz '2026-11-28' THEN '2 C1 before 2026-11-28 (capture era)'
              WHEN u.session_id IS NULL THEN '3 after 2026-11-28, no session in the envelope'
              WHEN r.repo_id IS NOT NULL AND s.repo_id IS NULL THEN '4 after, session removed from the server (409)'
              WHEN s.repo_id IS NULL THEN '5 after, no stored report of the session (C2 refused, or C3 cut before its first report)'
              WHEN s.updated_at > u.uploaded_at THEN '6 after, a later report of the session was taken and does not name it (C3, or C2 then fixed)'
              ELSE '7 after, the session''s report is not changed since (C2 refused since, or C3 cut at the end)' END AS cause
  FROM unnamed u
  LEFT JOIN anchored_sessions s ON s.repo_id = u.repo_id AND s.provider = u.provider AND s.session_id = u.session_id
  LEFT JOIN anchored_session_removals r ON r.repo_id = u.repo_id AND r.provider = u.provider AND r.session_id = u.session_id)
SELECT c.cause, count(*) AS docs, count(DISTINCT c.repo_id) AS repos,
       count(DISTINCT (c.repo_id, c.provider, c.session_id)) AS sessions,
       min(c.uploaded_at) AS first_uploaded, max(c.uploaded_at) AS last_uploaded,
       sum(octet_length(b.bytes)) AS counted_bytes, sum(pg_column_size(b.bytes)) AS disk_bytes
FROM classed c JOIN blobs b ON b.hash = c.hash
GROUP BY 1 ORDER BY 1;

\echo == U2 after 2026-11-28: sessions by how many unnamed documents each left (C3 leaves about one per run; C2 one per turn)
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM (SELECT repo_id, body FROM anchored_sessions
        UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
docjob AS MATERIALIZED (
  SELECT j.repo_id, x.p->>'doc_hash' AS hash, min(j.created_at) AS uploaded_at,
         min(COALESCE(x.p #>> '{manifest,envelope,source_provider}', x.p #>> '{root_manifest,envelope,source_provider}')) AS provider,
         min(COALESCE(x.p #>> '{manifest,envelope,session_origin_id}', x.p #>> '{root_manifest,envelope,session_origin_id}')) AS session_id
  FROM doc_finalization_jobs j
  CROSS JOIN LATERAL (SELECT convert_from(j.payload, 'UTF8')::jsonb AS p OFFSET 0) AS x
  WHERE j.state = 'completed' AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')
  GROUP BY 1, 2),
per_session AS MATERIALIZED (
  SELECT jd.repo_id, jd.provider, jd.session_id, count(*) AS docs,
         max(jd.uploaded_at) - min(jd.uploaded_at) AS span,
         bool_or(s.repo_id IS NOT NULL) AS has_report
  FROM repo_blobs rb
  JOIN docjob jd ON jd.repo_id = rb.repo_id AND jd.hash = rb.hash
  LEFT JOIN named n ON n.repo_id = rb.repo_id AND n.hash = rb.hash
  LEFT JOIN anchored_sessions s ON s.repo_id = jd.repo_id AND s.provider = jd.provider AND s.session_id = jd.session_id
  WHERE rb.kind = 'doc' AND n.hash IS NULL AND jd.uploaded_at >= timestamptz '2026-11-28' AND jd.session_id IS NOT NULL
  GROUP BY 1, 2, 3)
SELECT CASE WHEN docs = 1 THEN 'a: 1' WHEN docs <= 3 THEN 'b: 2-3' WHEN docs <= 10 THEN 'c: 4-10'
            WHEN docs <= 100 THEN 'd: 11-100' ELSE 'e: more than 100' END AS unnamed_per_session,
       has_report, count(*) AS sessions, sum(docs) AS docs, max(span) AS longest_span
FROM per_session GROUP BY 1, 2 ORDER BY 1, 2;

\echo == U3 after 2026-11-28: unnamed documents by day
WITH named AS MATERIALIZED (
  SELECT DISTINCT s.repo_id, p.part->>'doc' AS hash
  FROM (SELECT repo_id, body FROM anchored_sessions
        UNION ALL SELECT repo_id, body FROM anchored_session_replaced_reports) s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                               THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
  WHERE p.part->>'doc' IS NOT NULL),
docjob AS MATERIALIZED (
  SELECT j.repo_id, convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash, min(j.created_at) AS uploaded_at
  FROM doc_finalization_jobs j
  WHERE j.state = 'completed' AND pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')
  GROUP BY 1, 2)
SELECT date_trunc('day', jd.uploaded_at) AS day, count(*) AS docs, count(DISTINCT rb.repo_id) AS repos
FROM repo_blobs rb
JOIN docjob jd ON jd.repo_id = rb.repo_id AND jd.hash = rb.hash
LEFT JOIN named n ON n.repo_id = rb.repo_id AND n.hash = rb.hash
WHERE rb.kind = 'doc' AND n.hash IS NULL AND jd.uploaded_at >= timestamptz '2026-11-28'
GROUP BY 1 ORDER BY 1;

\echo == done
