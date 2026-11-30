-- Whether the stored session reports that name no commit made none: for each
-- report, its segments (the parts linked to a commit), and the commits the
-- server read from GitHub in the same repository while the session ran. A
-- commit in that time is not proof the session made it (another session may
-- have), but a report with none tells that "No commit yet" is what happened.
-- Read only, one statement per heading, errors tolerated.
--   psql "$DSN" -X -P pager=off -f session_commits.sql
\set ON_ERROR_STOP off
SET default_transaction_read_only = on;
SET statement_timeout = '15min';
SET lock_timeout = '2s';
SET idle_in_transaction_session_timeout = '15min';
-- The database has 256 MB of memory: small work memory and no parallel
-- workers make large steps spill to disk instead of growing in memory.
SET work_mem = '4MB';
SET hash_mem_multiplier = 1;
SET max_parallel_workers_per_gather = 0;
SET application_name = 'cxthub-session-commits';

\echo == C1 reports by the format of their conversation and whether they name a commit
SELECT CASE WHEN EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array' THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
                         WHERE p.part->>'identity' = 'cxt-manifest-sha256-v1') THEN 'root' ELSE 'legacy or none' END AS conversation,
       (s.body->>'sub')::boolean AS sub,
       jsonb_array_length(COALESCE(s.body->'segments', '[]'::jsonb)) > 0 AS names_a_commit,
       count(*) AS reports
FROM anchored_sessions s GROUP BY 1, 2, 3 ORDER BY 1, 2, 3;

\echo == C2 reports naming no commit, by whether the repository has a commit authored while the session ran
WITH bare AS MATERIALIZED (
  SELECT s.repo_id, s.provider, s.session_id, (s.body->>'started_at')::timestamptz AS started, (s.body->>'ended_at')::timestamptz AS ended
  FROM anchored_sessions s WHERE jsonb_array_length(COALESCE(s.body->'segments', '[]'::jsonb)) = 0)
SELECT CASE WHEN b.started IS NULL OR b.ended IS NULL THEN 'no session times'
            WHEN EXISTS (SELECT 1 FROM remote_git_commits c WHERE c.repo_id = b.repo_id AND c.authored_at BETWEEN b.started AND b.ended) THEN 'commits while it ran'
            ELSE 'no commit while it ran' END AS while_it_ran,
       count(*) AS reports
FROM bare b GROUP BY 1 ORDER BY 1;

\echo == C3 reports naming no commit while the repository has commits authored during them (newest 200)
WITH bare AS MATERIALIZED (
  SELECT s.repo_id, s.provider, s.session_id, (s.body->>'sub')::boolean AS sub,
         (s.body->>'started_at')::timestamptz AS started, (s.body->>'ended_at')::timestamptz AS ended,
         (s.body->>'records')::int AS records, s.body #> '{uncommitted,places}' AS places
  FROM anchored_sessions s WHERE jsonb_array_length(COALESCE(s.body->'segments', '[]'::jsonb)) = 0)
SELECT b.provider, b.session_id, b.sub, b.started, b.ended, b.records, b.places,
       count(c.sha) AS commits_while_it_ran, min(left(c.sha, 7)) AS one_of_them
FROM bare b JOIN remote_git_commits c ON c.repo_id = b.repo_id AND c.authored_at BETWEEN b.started AND b.ended
GROUP BY 1, 2, 3, 4, 5, 6, 7 ORDER BY b.started DESC LIMIT 200;

\echo == C4 reports naming a commit: how many commits and segments they name
SELECT count(*) AS reports, sum(jsonb_array_length(s.body->'segments')) AS segments,
       (SELECT count(*) FROM anchored_session_commits) AS commit_links
FROM anchored_sessions s WHERE jsonb_array_length(COALESCE(s.body->'segments', '[]'::jsonb)) > 0;

\echo == C5 the commits the server read from GitHub, by repository: how many and from when to when
SELECT repo_id, count(*) AS commits, min(authored_at) AS first_authored, max(authored_at) AS last_authored
FROM remote_git_commits GROUP BY 1 ORDER BY 2 DESC LIMIT 20;
