-- Which computer is which: what the collector of each computer said last (its
-- cxt version and the error its last run ended with, if any), and the session
-- reports and claimed pushes each computer sent. A computer is named by its
-- host name, as cxt reports it.
-- Read only, one statement per heading, errors tolerated.
--   psql "$DSN" -X -P pager=off -f collectors.sql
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
SET application_name = 'cxthub-collectors';

\echo == K1 what the collector of each computer said last
SELECT left(c.repo_id, 15) AS repo, c.machine, c.cxt_version, c.heard_at,
       CASE WHEN c.run_error = '' THEN '(ended well)' ELSE c.run_error END AS last_run
FROM reported_collectors c ORDER BY c.heard_at DESC LIMIT 50;

\echo == K2 session reports by the computer that sent them: how many, first and last change
SELECT left(s.repo_id, 15) AS repo, COALESCE(NULLIF(s.body->>'machine', ''), '(not named)') AS machine,
       count(*) AS reports, min(s.created_at) AS first_created, max(s.updated_at) AS last_changed
FROM anchored_sessions s GROUP BY 1, 2 ORDER BY 5 DESC;

\echo == K3 pushes each computer claimed: how many, the last one, and how many a run that ended well followed
SELECT left(p.repo_id, 15) AS repo, p.machine, count(*) AS pushes, max(p.pushed_at) AS last_pushed,
       count(*) FILTER (WHERE p.clean) AS clean
FROM claimed_pushes p GROUP BY 1, 2 ORDER BY 4 DESC;
