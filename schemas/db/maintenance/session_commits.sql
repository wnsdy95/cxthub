-- Whether the stored session reports that name no commit made none: for each
-- report, its segments (the parts linked to a commit), and the commits the
-- server read from GitHub in the same repository while the session ran. A
-- commit in that time is not proof the session made it (another session may
-- have), but a report with none tells that "No commit yet" is what happened.
-- A report whose segments are not a list (damaged, or written by a newer
-- server) has no count of segments: C1 shows it apart, the others leave it
-- out, as the server's list of sessions does.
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
       CASE COALESCE(jsonb_typeof(s.body->'segments'), 'null') WHEN 'array' THEN jsonb_array_length(s.body->'segments') WHEN 'null' THEN 0 END > 0 AS names_a_commit,
       count(*) AS reports
FROM anchored_sessions s GROUP BY 1, 2, 3 ORDER BY 1, 2, 3;

\echo == C2 reports naming no commit, by whether the repository has a commit authored while the session ran
WITH bare AS MATERIALIZED (
  SELECT s.repo_id, s.provider, s.session_id, (s.body->>'started_at')::timestamptz AS started, (s.body->>'ended_at')::timestamptz AS ended
  FROM anchored_sessions s WHERE CASE COALESCE(jsonb_typeof(s.body->'segments'), 'null') WHEN 'array' THEN jsonb_array_length(s.body->'segments') WHEN 'null' THEN 0 END = 0)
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
  FROM anchored_sessions s WHERE CASE COALESCE(jsonb_typeof(s.body->'segments'), 'null') WHEN 'array' THEN jsonb_array_length(s.body->'segments') WHEN 'null' THEN 0 END = 0)
SELECT b.provider, b.session_id, b.sub, b.started, b.ended, b.records, b.places,
       count(c.sha) AS commits_while_it_ran, min(left(c.sha, 7)) AS one_of_them
FROM bare b JOIN remote_git_commits c ON c.repo_id = b.repo_id AND c.authored_at BETWEEN b.started AND b.ended
GROUP BY 1, 2, 3, 4, 5, 6, 7 ORDER BY b.started DESC LIMIT 200;

\echo == C4 reports naming a commit: how many commits and segments they name
SELECT count(*) AS reports, sum(CASE COALESCE(jsonb_typeof(s.body->'segments'), 'null') WHEN 'array' THEN jsonb_array_length(s.body->'segments') WHEN 'null' THEN 0 END) AS segments,
       (SELECT count(*) FROM anchored_session_commits) AS commit_links
FROM anchored_sessions s WHERE CASE COALESCE(jsonb_typeof(s.body->'segments'), 'null') WHEN 'array' THEN jsonb_array_length(s.body->'segments') WHEN 'null' THEN 0 END > 0;

\echo == C5 the commits the server read from GitHub, by repository: how many and from when to when
SELECT repo_id, count(*) AS commits, min(authored_at) AS first_authored, max(authored_at) AS last_authored
FROM remote_git_commits GROUP BY 1 ORDER BY 2 DESC LIMIT 20;

\echo == C6 among them, whose conversation (messages, readable now) names a commit authored while it ran, or "git commit"; tool output is not searched
WITH bare AS MATERIALIZED (
  SELECT s.repo_id, s.provider, s.session_id, (s.body->>'started_at')::timestamptz AS started, (s.body->>'ended_at')::timestamptz AS ended, s.body #> '{content,parts}' AS parts
  FROM anchored_sessions s WHERE CASE COALESCE(jsonb_typeof(s.body->'segments'), 'null') WHEN 'array' THEN jsonb_array_length(s.body->'segments') WHEN 'null' THEN 0 END = 0
    AND EXISTS (SELECT 1 FROM remote_git_commits c WHERE c.repo_id = s.repo_id AND c.authored_at BETWEEN (s.body->>'started_at')::timestamptz AND (s.body->>'ended_at')::timestamptz)),
docs AS MATERIALIZED (
  SELECT b.repo_id, b.provider, b.session_id, b.started, b.ended, p.part->>'doc' AS doc
  FROM bare b CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(b.parts) = 'array' THEN b.parts ELSE '[]'::jsonb END) AS p(part)
  WHERE COALESCE(p.part->>'identity', '') = '' AND EXISTS (SELECT 1 FROM doc_read_indexes_v3 i WHERE i.hash = p.part->>'doc')),
texts AS MATERIALIZED (
  SELECT d.repo_id, d.provider, d.session_id, d.started, d.ended, e.role, t.search_lower
  FROM docs d JOIN doc_read_block_locations_v3 l ON l.doc_hash = d.doc
  JOIN doc_read_block_events_v3 e ON e.block_hash = l.block_hash
  JOIN doc_search_events_v2 t ON t.hash = e.event_hash)
SELECT x.provider, x.session_id, count(*) AS events_read,
       count(*) FILTER (WHERE x.search_lower LIKE '%git commit%') AS events_saying_git_commit,
       (SELECT string_agg(DISTINCT left(c.sha, 7), ' ') FROM remote_git_commits c
         WHERE c.repo_id = x.repo_id AND c.authored_at BETWEEN x.started AND x.ended
           AND EXISTS (SELECT 1 FROM texts y WHERE y.session_id = x.session_id AND y.provider = x.provider AND y.search_lower LIKE '%' || left(c.sha, 7) || '%')) AS commits_its_messages_name
FROM texts x GROUP BY x.repo_id, x.provider, x.session_id, x.started, x.ended ORDER BY x.started DESC LIMIT 200;

\echo == C7 each commit authored while a report naming no commit ran: those reports, and the reports that do name the commit
WITH bare AS MATERIALIZED (
  SELECT s.repo_id, s.provider, s.session_id, (s.body->>'started_at')::timestamptz AS started, (s.body->>'ended_at')::timestamptz AS ended
  FROM anchored_sessions s WHERE CASE COALESCE(jsonb_typeof(s.body->'segments'), 'null') WHEN 'array' THEN jsonb_array_length(s.body->'segments') WHEN 'null' THEN 0 END = 0),
during AS MATERIALIZED (
  SELECT c.repo_id, c.sha, c.authored_at, string_agg(DISTINCT b.provider || ':' || b.session_id, ' ') AS running
  FROM bare b JOIN remote_git_commits c ON c.repo_id = b.repo_id AND c.authored_at BETWEEN b.started AND b.ended
  GROUP BY c.repo_id, c.sha, c.authored_at)
SELECT left(d.sha, 7) AS commit, d.authored_at, d.running AS running_without_naming_a_commit,
       COALESCE((SELECT string_agg(DISTINCT l.provider || ':' || l.session_id || CASE WHEN (o.body->>'sub')::boolean THEN ' (sub)' ELSE '' END, ' ')
                 FROM anchored_session_commits l JOIN anchored_sessions o ON o.repo_id = l.repo_id AND o.provider = l.provider AND o.session_id = l.session_id
                 WHERE l.repo_id = d.repo_id AND l.commit_sha = d.sha), '(no report names it)') AS named_by
FROM during d ORDER BY d.authored_at DESC LIMIT 2000;
