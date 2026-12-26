-- From sign-up to a first upload, coming back and a paid plan, counted in our
-- own database (docs/TELEMETRY.md, "Activation funnel"). Nothing about these
-- steps is sent to an analytics service. Read only: every statement runs in
-- its own read-only transaction and prints only counts, shares and medians by
-- day or week, never an account, repository, session, subscription or
-- installation ID, a name or an e-mail address. Days and weeks are Seoul's. A
-- statement the account may not run prints its error and the rest still run.
--
-- Run as the account the server uses, from inside the database's private
-- network (deploy/render-activation-funnel.yaml):
--   psql "$CXT_POSTGRES_DSN" -X -P pager=off -f activation_funnel.sql
-- To leave accounts out (the operator's own, test accounts), name their
-- usernames or account IDs first, in the same session:
--   psql "$CXT_POSTGRES_DSN" -X -P pager=off \
--     -c "SET cxthub.excluded_accounts = '{alex,sam-test}'" -f activation_funnel.sql
--
-- F5 and F6 count plans bought through PayPal live. A plan made in PayPal's
-- sandbox, one the operator granted and a custom contract are not counted.
-- The server keeps no list of payments: "first payment" is when the first one
-- fell due while the plan was running. A monthly plan of the launch promotion
-- has its first month free, so its first payment is a month after it started,
-- and shows once that month is over and PayPal gives a billing date past the
-- second month's start.
-- What PayPal took is in PayPal's own reports.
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
SET application_name = 'cxthub-activation-funnel';

\echo == F0 when, and how many accounts are left out
WITH listed AS (
  SELECT name FROM unnest(COALESCE(NULLIF(current_setting('cxthub.excluded_accounts', true), ''), '{}')::text[]) AS name
  WHERE name IS NOT NULL
)
SELECT now() AS measured_at,
       (SELECT count(*) FROM listed) AS names_listed,
       (SELECT count(*) FROM users u WHERE u.id IN (SELECT name FROM listed) OR u.username IN (SELECT name FROM listed)) AS accounts_left_out;

\echo == F1 accounts whose first upload happened each day (last 90 days), and how long after sign-up it came
WITH listed AS (
  SELECT name FROM unnest(COALESCE(NULLIF(current_setting('cxthub.excluded_accounts', true), ''), '{}')::text[]) AS name
  WHERE name IS NOT NULL
),
excluded AS (
  SELECT name AS id FROM listed UNION SELECT u.id FROM users u WHERE u.username IN (SELECT name FROM listed)
),
first_upload AS (
  SELECT uploader, min(created_at) AS at
  FROM anchored_sessions
  WHERE uploader NOT IN (SELECT id FROM excluded)
  GROUP BY uploader
)
SELECT (f.at AT TIME ZONE 'Asia/Seoul')::date AS day,
       count(*) AS accounts,
       count(*) FILTER (WHERE f.at < u.created_at + interval '1 day') AS within_1_day,
       count(*) FILTER (WHERE f.at < u.created_at + interval '7 days') AS within_7_days,
       round((percentile_cont(0.5) WITHIN GROUP (
         ORDER BY extract(epoch FROM f.at - u.created_at)) / 3600)::numeric, 1) AS median_hours_after_sign_up
FROM first_upload f
JOIN users u ON u.id = f.uploader
WHERE f.at >= now() - interval '90 days'
GROUP BY day
ORDER BY day;

\echo == F2 of the accounts created each week (last 90 days), how many uploaded within seven days
WITH listed AS (
  SELECT name FROM unnest(COALESCE(NULLIF(current_setting('cxthub.excluded_accounts', true), ''), '{}')::text[]) AS name
  WHERE name IS NOT NULL
),
excluded AS (
  SELECT name AS id FROM listed UNION SELECT u.id FROM users u WHERE u.username IN (SELECT name FROM listed)
),
first_upload AS (
  SELECT uploader, min(created_at) AS at
  FROM anchored_sessions
  GROUP BY uploader
)
SELECT date_trunc('week', u.created_at AT TIME ZONE 'Asia/Seoul')::date AS sign_up_week,
       count(*) AS accounts,
       count(*) FILTER (WHERE f.at < u.created_at + interval '7 days') AS uploaded_within_7_days
FROM users u
LEFT JOIN first_upload f ON f.uploader = u.id
WHERE u.created_at >= now() - interval '90 days'
  AND u.id NOT IN (SELECT id FROM excluded)
GROUP BY sign_up_week
ORDER BY sign_up_week;

\echo == F3 repositories whose first upload happened each day (last 90 days), and how long after creation it came
WITH listed AS (
  SELECT name FROM unnest(COALESCE(NULLIF(current_setting('cxthub.excluded_accounts', true), ''), '{}')::text[]) AS name
  WHERE name IS NOT NULL
),
excluded AS (
  SELECT name AS id FROM listed UNION SELECT u.id FROM users u WHERE u.username IN (SELECT name FROM listed)
),
first_upload AS (
  SELECT DISTINCT ON (repo_id) repo_id, uploader, created_at AS at
  FROM anchored_sessions
  ORDER BY repo_id, created_at, uploader
)
SELECT (f.at AT TIME ZONE 'Asia/Seoul')::date AS day,
       count(*) AS repositories,
       count(*) FILTER (WHERE f.at < r.created_at + interval '1 day') AS within_1_day,
       round((percentile_cont(0.5) WITHIN GROUP (
         ORDER BY extract(epoch FROM f.at - r.created_at)) / 3600)::numeric, 1) AS median_hours_after_creation
FROM first_upload f
JOIN repos r ON r.id = f.repo_id
WHERE f.at >= now() - interval '90 days'
  AND f.uploader NOT IN (SELECT id FROM excluded)
GROUP BY day
ORDER BY day;

\echo == F4 the sign-up funnel: of the accounts created each week (last 12 weeks), how many reached each step within seven days, in any order
WITH listed AS (
  SELECT name FROM unnest(COALESCE(NULLIF(current_setting('cxthub.excluded_accounts', true), ''), '{}')::text[]) AS name
  WHERE name IS NOT NULL
),
excluded AS (
  SELECT name AS id FROM listed UNION SELECT u.id FROM users u WHERE u.username IN (SELECT name FROM listed)
),
cohort AS (
  SELECT u.id, u.created_at AS signed_up,
         date_trunc('week', u.created_at AT TIME ZONE 'Asia/Seoul')::date AS week
  FROM users u
  WHERE u.created_at >= (date_trunc('week', now() AT TIME ZONE 'Asia/Seoul')
                         - interval '11 weeks') AT TIME ZONE 'Asia/Seoul'
    AND u.id NOT IN (SELECT id FROM excluded)
),
first_upload AS (
  SELECT uploader AS id, min(created_at) AS at
  FROM anchored_sessions
  GROUP BY uploader
),
later_upload AS (
  SELECT a.uploader AS id, min(a.created_at) AS at
  FROM anchored_sessions a
  JOIN first_upload f ON f.id = a.uploader
  WHERE (a.created_at AT TIME ZONE 'Asia/Seoul')::date > (f.at AT TIME ZONE 'Asia/Seoul')::date
  GROUP BY a.uploader
),
steps AS (
  SELECT c.id, c.week, c.signed_up, s.step, s.name, s.at
  FROM cohort c
  CROSS JOIN LATERAL (VALUES
    (1, 'signed_up', c.signed_up),
    (2, 'connected_github', (
      SELECT min((r.body->>'ExpiresAt')::timestamptz - interval '10 minutes')
      FROM github_requests r
      WHERE r.body->>'ActorID' = c.id AND (r.body->>'Consumed')::boolean)),
    (3, 'joined_repository', (
      SELECT min(m.created_at) FROM memberships m WHERE m.user_id = c.id)),
    (4, 'set_up_cxt', LEAST(
      (SELECT min(s.created_at) FROM sessions s WHERE s.user_id = c.id AND s.kind = 'cli'),
      (SELECT min(t.created_at) FROM upload_tokens t WHERE t.user_id = c.id))),
    (5, 'first_upload', (SELECT f.at FROM first_upload f WHERE f.id = c.id)),
    (6, 'came_back', (SELECT l.at FROM later_upload l WHERE l.id = c.id)),
    (7, 'started_plan', (
      SELECT min(b.activated_at)
      FROM billing_subscriptions b
      WHERE b.created_by = c.id AND b.provider = 'paypal' AND b.paypal_env = 'live'))
  ) AS s(step, name, at)
),
reached AS (
  SELECT week, step, name,
         at IS NOT NULL AND at < signed_up + interval '7 days' AS reached,
         extract(epoch FROM at - signed_up) / 3600 AS hours
  FROM steps
)
SELECT week AS sign_up_week, step, name,
       count(*) FILTER (WHERE reached) AS accounts,
       round(100.0 * count(*) FILTER (WHERE reached) / count(*), 1) AS percent_of_sign_ups,
       round((percentile_cont(0.5) WITHIN GROUP (ORDER BY hours)
              FILTER (WHERE reached))::numeric, 1) AS median_hours
FROM reached
GROUP BY week, step, name
ORDER BY week, step;

\echo == F5 from sign-up to a payment: of the accounts created each week (last 12 weeks), how many have reached each step by now
WITH listed AS (
  SELECT name FROM unnest(COALESCE(NULLIF(current_setting('cxthub.excluded_accounts', true), ''), '{}')::text[]) AS name
  WHERE name IS NOT NULL
),
excluded AS (
  SELECT name AS id FROM listed UNION SELECT u.id FROM users u WHERE u.username IN (SELECT name FROM listed)
),
cohort AS (
  SELECT u.id, u.created_at AS signed_up,
         date_trunc('week', u.created_at AT TIME ZONE 'Asia/Seoul')::date AS week
  FROM users u
  WHERE u.created_at >= (date_trunc('week', now() AT TIME ZONE 'Asia/Seoul')
                         - interval '11 weeks') AT TIME ZONE 'Asia/Seoul'
    AND u.id NOT IN (SELECT id FROM excluded)
),
plans AS (
  SELECT b.created_by AS id, b.created_at, b.activated_at,
         CASE WHEN NOT (b.promo AND b.billing_interval = 'monthly') THEN b.activated_at
              WHEN now() >= b.activated_at + interval '1 month'
               AND b.current_period_end > b.activated_at + interval '45 days' THEN b.activated_at + interval '1 month'
         END AS first_payment_at
  FROM billing_subscriptions b
  WHERE b.provider = 'paypal' AND b.paypal_env = 'live'
),
buyers AS (
  SELECT id, min(created_at) AS checkout_at, min(activated_at) AS started_at, min(first_payment_at) AS paid_at
  FROM plans
  GROUP BY id
)
SELECT c.week AS sign_up_week,
       count(*) AS accounts,
       count(b.checkout_at) AS opened_checkout,
       count(b.started_at) AS started_plan,
       count(b.paid_at) AS reached_first_payment,
       round(100.0 * count(b.paid_at) / count(*), 1) AS percent_reaching_payment,
       round((percentile_cont(0.5) WITHIN GROUP (
         ORDER BY extract(epoch FROM b.started_at - c.signed_up)) / 86400)::numeric, 1) AS median_days_to_plan
FROM cohort c
LEFT JOIN buyers b ON b.id = c.id
GROUP BY c.week
ORDER BY c.week;

\echo == F6 checkouts opened each week (last 12 weeks) by plan, and what became of them
WITH listed AS (
  SELECT name FROM unnest(COALESCE(NULLIF(current_setting('cxthub.excluded_accounts', true), ''), '{}')::text[]) AS name
  WHERE name IS NOT NULL
),
excluded AS (
  SELECT name AS id FROM listed UNION SELECT u.id FROM users u WHERE u.username IN (SELECT name FROM listed)
),
plans AS (
  SELECT date_trunc('week', b.created_at AT TIME ZONE 'Asia/Seoul')::date AS week,
         b.tier, b.billing_interval, b.created_by, b.status, b.activated_at, b.ended_at,
         b.promo AND b.billing_interval = 'monthly' AS free_month,
         CASE WHEN NOT (b.promo AND b.billing_interval = 'monthly') THEN b.activated_at
              WHEN now() >= b.activated_at + interval '1 month'
               AND b.current_period_end > b.activated_at + interval '45 days' THEN b.activated_at + interval '1 month'
         END AS first_payment_at
  FROM billing_subscriptions b
  WHERE b.provider = 'paypal' AND b.paypal_env = 'live'
    AND b.created_by NOT IN (SELECT id FROM excluded)
    AND b.created_at >= (date_trunc('week', now() AT TIME ZONE 'Asia/Seoul')
                         - interval '11 weeks') AT TIME ZONE 'Asia/Seoul'
)
SELECT week AS checkout_week, tier, billing_interval,
       count(*) AS checkouts,
       count(DISTINCT created_by) AS accounts,
       count(activated_at) AS started_plan,
       count(activated_at) FILTER (WHERE free_month) AS with_free_month,
       count(first_payment_at) AS reached_first_payment,
       count(activated_at) FILTER (WHERE status IN ('CANCELLED', 'EXPIRED')) AS cancelled_since,
       count(activated_at) FILTER (WHERE status = 'ACTIVE' AND ended_at IS NULL) AS running_now,
       count(activated_at) FILTER (WHERE status NOT IN ('CANCELLED', 'EXPIRED')
                                     AND NOT (status = 'ACTIVE' AND ended_at IS NULL)) AS on_hold_now
FROM plans
GROUP BY week, tier, billing_interval
ORDER BY week, tier, billing_interval;

\echo == done
