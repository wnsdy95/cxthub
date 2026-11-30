-- Whether computers still upload: when each repository's session reports last
-- changed, and the document jobs of the last three days by the format they
-- name and how they ended. A job naming the manifest-root format is one a CLI
-- of v0.3.0 or earlier sent; the server rejects it and refuses the report
-- that names it, so that computer's new sessions do not arrive.
-- Read only, one statement per heading, errors tolerated.
--   psql "$DSN" -X -P pager=off -f upload_activity.sql
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '5min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '5min';
-- The database has 256 MB of memory: small work memory and no parallel
-- workers make large steps spill to disk instead of growing in memory.
SET work_mem = '4MB';
SET hash_mem_multiplier = 1;
SET max_parallel_workers_per_gather = 0;
SET application_name = 'cxthub-upload-activity';

\echo == U1 session reports by repository: how many, the last change, and how many changed in the last 6 and 24 hours
SELECT left(s.repo_id, 15) AS repo, r.required_doc_identity AS requires, count(*) AS reports,
       max(s.updated_at) AS last_changed,
       count(*) FILTER (WHERE s.updated_at > now() - interval '6 hours') AS changed_6h,
       count(*) FILTER (WHERE s.updated_at > now() - interval '24 hours') AS changed_24h,
       count(*) FILTER (WHERE s.created_at > now() - interval '24 hours') AS new_24h
FROM anchored_sessions s JOIN repos r ON r.id = s.repo_id
GROUP BY 1, 2 ORDER BY 4 DESC;

\echo == U2 document jobs created in the last 3 days, by repository, the format they name and their state
SELECT left(j.repo_id, 15) AS repo,
       COALESCE(NULLIF(convert_from(j.payload, 'UTF8')::jsonb->>'doc_identity', ''), 'legacy') AS format,
       j.state, count(*) AS jobs, min(j.created_at) AS first_created, max(j.created_at) AS last_created
FROM doc_finalization_jobs j
WHERE j.created_at > now() - interval '3 days'
GROUP BY 1, 2, 3 ORDER BY 6 DESC;

\echo == U3 document jobs by hour of creation over the last 2 days, by format and state
SELECT date_trunc('hour', j.created_at) AS hour,
       COALESCE(NULLIF(convert_from(j.payload, 'UTF8')::jsonb->>'doc_identity', ''), 'legacy') AS format,
       j.state, count(*) AS jobs
FROM doc_finalization_jobs j
WHERE j.created_at > now() - interval '2 days'
GROUP BY 1, 2, 3 ORDER BY 1 DESC, 2, 3 LIMIT 200;

\echo == U4 the 30 session reports changed last: when, revision, and the formats of the documents they name
SELECT left(s.repo_id, 15) AS repo, s.provider, left(s.session_id, 13) AS session, s.updated_at, s.revision,
       (s.body->>'sub')::boolean AS sub,
       (SELECT string_agg(DISTINCT COALESCE(NULLIF(p.part->>'identity', ''), 'legacy'), ' ')
          FROM jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array' THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)) AS formats
FROM anchored_sessions s ORDER BY s.updated_at DESC LIMIT 30;
