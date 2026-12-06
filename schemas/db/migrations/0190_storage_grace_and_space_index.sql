SET LOCAL lock_timeout='5s';

-- 0190: an account that its first measurement or its first plan finds past
-- its limit gets a grace, not an immediate refusal; and repositories are
-- indexed by space.
--
-- What storage counts is unchanged (0179): conversation documents, session
-- report bodies, notes, secrets and settings. A session's summaries, the
-- reports the server keeps after a replacement, token counts, which sessions
-- are open, search and read indexes and what is read from the Git host are
-- internal records and are not counted.
--
-- The grace. Until now only a Free repository that existed before 0179 and
-- held more than 1 GiB when its limit began could grow to 10 GiB for 7 days;
-- a repository on Basic, a repository that got its first plan later, and a
-- space on Pro were refused at once. Now, everywhere:
--
-- - An account that is past its limit when the storage worker first
--   measures it (cxt_storage_settle_repository_measure,
--   cxt_storage_settle_space_measure), or when billing first gives it a
--   limit (a repository or a space without a plan of its own, such as one
--   whose space's Pro ended, or every repository when billing is turned on),
--   may hold up to 10 times its limit for 7 days: Free's 1 GiB up to 10 GiB,
--   Basic's 10 GiB up to 100 GiB, Pro's seats' storage up to 10 times. The
--   grace is grace_bytes (9 times the limit) and grace_until, which the quota
--   checks of 0044 and 0179 already add to the limit while it lasts. Past
--   it, or after it, the account takes no upload that grows it until it holds
--   less; nothing is deleted and everything stays readable.
-- - A grace that is running is kept when billing changes the limit while the
--   account is still past the new one (say a repository on Free that buys
--   Basic): it ends when it would have, at 10 times the new limit. One past
--   no limit any more loses it.
-- - A change from one plan to a lower one (Basic to Free when Basic ends)
--   gives no grace, as before.
-- - Billing's periodic pass no longer clears a space's grace: before, any
--   grace on a space with billing's plan made cxt_billing_put_policy write
--   the plan again with no grace, every five minutes.
--
-- The repository's settings, its page (to its owners) and the billing page
-- show the grace and when it ends (the web app reads grace_until through
-- GET /api/v1/repositories/{id}/storage and GET /api/v1/billing).
--
-- The index. A space's reconciliation reads each part of
-- storage_source_objects by the space's repositories, and nothing indexed
-- repositories by space: each part that starts from a table of session data
-- scanned all of repositories (about 10 ms each with 200,000 repositories).
-- With repositories_owner_namespace a space's daily reconciliation reads only
-- its own repositories, about 1 ms instead of 15 ms with 200,000 repositories.
-- Billing's and the storage worker's lookups of a space's repositories use it
-- too.
--
-- It changes no row and destroys nothing. CREATE OR REPLACE keeps each
-- function's owner and the rights 0175, 0179 and 0183 gave it, so there is no
-- rights step. Locks: CREATE INDEX takes a SHARE lock on repositories while it
-- reads the table once (writes to it wait; reads do not), until the migration
-- commits; the functions take the locks of CREATE FUNCTION only. lock_timeout
-- makes it fail, changing nothing, rather than queue behind a long writer.
CREATE INDEX repositories_owner_namespace ON repositories (owner_namespace_id) WHERE owner_namespace_id IS NOT NULL;

-- 0179's first measurement of a repository: one with a plan that it finds
-- past its limit may hold up to 10 times the limit for 7 days, whether it
-- predates the limits or not.
CREATE OR REPLACE FUNCTION cxt_storage_settle_repository_measure(repository text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_repository_accounts;
BEGIN
  SELECT * INTO a FROM storage_repository_accounts WHERE repository_id = repository FOR UPDATE;
  IF NOT FOUND OR a.measured THEN
    RETURN false;
  END IF;
  IF a.plan IS NOT NULL THEN
    UPDATE storage_repository_accounts SET predates_limits = false WHERE repository_id = repository;
    IF a.current_bytes > a.included_bytes AND coalesce(a.grace_until <= clock_timestamp(), true) THEN
      UPDATE storage_repository_accounts SET grace_bytes = 9 * a.included_bytes, grace_until = clock_timestamp() + interval '7 days'
       WHERE repository_id = repository;
    END IF;
  END IF;
  UPDATE storage_repository_accounts SET measured = true, measure_after = NULL, measure_failures = 0
   WHERE repository_id = repository;
  RETURN true;
END
$$;
REVOKE ALL ON FUNCTION cxt_storage_settle_repository_measure(text) FROM PUBLIC;

-- 0179's first measurement of a space: one with a plan that limits it, past
-- the limit, may hold up to 10 times the limit for 7 days, unless a grace is
-- running already.
CREATE OR REPLACE FUNCTION cxt_storage_settle_space_measure(ns text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_accounts;
  cap bigint;
BEGIN
  SELECT * INTO a FROM storage_accounts WHERE namespace_id = ns FOR UPDATE;
  IF NOT FOUND OR a.measured THEN
    RETURN false;
  END IF;
  cap := CASE WHEN a.plan IS NULL THEN NULL
              WHEN a.payg THEN a.max_bytes
              ELSE least(a.included_bytes, coalesce(a.max_bytes, a.included_bytes)) END;
  IF cap IS NOT NULL AND a.current_bytes > cap AND coalesce(a.grace_until <= clock_timestamp(), true) THEN
    UPDATE storage_accounts SET grace_bytes = 9 * cap, grace_until = clock_timestamp() + interval '7 days'
     WHERE namespace_id = ns;
  END IF;
  UPDATE storage_accounts SET measured = true, measure_after = NULL, measure_failures = 0
   WHERE namespace_id = ns;
  RETURN true;
END
$$;
REVOKE ALL ON FUNCTION cxt_storage_settle_space_measure(text) FROM PUBLIC;

-- 0188's function, with the grace above: billing's first limit on a measured
-- repository (it had no plan of its own, or it predates the limits) that
-- finds it past the limit, and a running grace kept while it is still past.
CREATE OR REPLACE FUNCTION cxt_billing_put_repository_policy(repository text, new_plan text, new_included bigint) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_repository_accounts;
  grace bigint := 0;
  grace_end timestamptz;
BEGIN
  -- A CASE, not ORs of equalities: a NULL plan compared with a name is
  -- NULL, which IF NOT would let through.
  IF new_included IS NULL OR NOT (CASE
       WHEN new_plan IS NULL THEN new_included = 0
       WHEN new_plan = 'free' THEN new_included = 1073741824
       WHEN new_plan = 'basic' THEN new_included = 10737418240
       ELSE false END) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'billing puts no such storage policy on a repository';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM repositories WHERE id = repository) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'no such repository';
  END IF;
  INSERT INTO storage_repository_accounts(repository_id) VALUES (repository) ON CONFLICT DO NOTHING;
  SELECT * INTO a FROM storage_repository_accounts WHERE repository_id = repository FOR UPDATE;
  IF a.plan IS NOT DISTINCT FROM new_plan AND a.included_bytes = new_included THEN
    -- Only the first policy on a measured repository decides whether it
    -- predates the limits; an unmeasured one is decided when it is measured.
    IF a.predates_limits AND a.measured THEN
      UPDATE storage_repository_accounts SET predates_limits = false WHERE repository_id = repository;
    END IF;
    RETURN false;
  END IF;
  -- Until it is measured, what it holds is not known:
  -- cxt_storage_settle_repository_measure decides then.
  IF a.measured AND new_plan IS NOT NULL AND a.current_bytes > new_included THEN
    IF a.grace_until > clock_timestamp() THEN
      grace := 9 * new_included;
      grace_end := a.grace_until;
    ELSIF a.plan IS NULL OR a.predates_limits THEN
      grace := 9 * new_included;
      grace_end := clock_timestamp() + interval '7 days';
    END IF;
  END IF;
  UPDATE storage_repository_accounts
     SET plan = new_plan, included_bytes = new_included, grace_bytes = grace, grace_until = grace_end,
         predates_limits = a.predates_limits AND NOT a.measured, policy_revision = policy_revision + 1, changed_at = clock_timestamp()
   WHERE repository_id = repository;
  INSERT INTO storage_repository_ledger(repository_id, delta_bytes, bytes_after, included_bytes, plan, reason, occurred_at)
  SELECT repository_id, 0, current_bytes, included_bytes, plan, 'policy.billing', changed_at
    FROM storage_repository_accounts WHERE repository_id = repository;
  RETURN true;
END
$$;
REVOKE ALL ON FUNCTION cxt_billing_put_repository_policy(text, text, bigint) FROM PUBLIC;

-- 0183's function, with the grace above for a space: billing's first limit
-- on a measured space past it (Pro bought with fewer seats than what it
-- holds), a running grace kept while it is still past, and a grace no longer
-- cleared by a pass that changes nothing.
CREATE OR REPLACE FUNCTION cxt_billing_put_policy(ns text, new_plan text, new_included bigint) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_accounts;
  grace bigint := 0;
  grace_end timestamptz;
BEGIN
  -- Measurement only, or Pro: 10 GiB (10737418240 bytes) for each of 1 to
  -- 1,000 seats. A CASE, as 0179 wrote it, not ORs of equalities: a NULL
  -- plan compared with a name is NULL, which IF NOT would let through.
  IF new_included IS NULL OR NOT (CASE
       WHEN new_plan IS NULL THEN new_included = 0
       WHEN new_plan = 'pro' THEN new_included BETWEEN 10737418240 AND 10737418240000
                                  AND new_included % 10737418240 = 0
       ELSE false END) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'billing puts no such storage policy on a space';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM namespaces WHERE id = ns) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'no such space';
  END IF;
  INSERT INTO storage_accounts(namespace_id) VALUES (ns) ON CONFLICT DO NOTHING;
  SELECT * INTO a FROM storage_accounts WHERE namespace_id = ns FOR UPDATE;
  -- A plan the operator provisioned stays. Billing's own plans, including
  -- the basic and enterprise_pool it writes no more, are replaced.
  IF a.plan IS NOT NULL AND a.plan NOT IN ('free', 'basic', 'pro', 'enterprise_pool') THEN
    RETURN false;
  END IF;
  -- The same plan again changes nothing, a grace included.
  IF a.plan IS NOT DISTINCT FROM new_plan AND a.included_bytes = new_included AND NOT a.payg AND a.max_bytes IS NULL THEN
    RETURN false;
  END IF;
  IF a.measured AND new_plan IS NOT NULL AND a.current_bytes > new_included THEN
    IF a.grace_until > clock_timestamp() THEN
      grace := 9 * new_included;
      grace_end := a.grace_until;
    ELSIF a.plan IS NULL THEN
      grace := 9 * new_included;
      grace_end := clock_timestamp() + interval '7 days';
    END IF;
  END IF;
  UPDATE storage_accounts
     SET plan = new_plan, included_bytes = new_included, payg = false, max_bytes = NULL,
         grace_bytes = grace, grace_until = grace_end, policy_revision = policy_revision + 1, changed_at = clock_timestamp()
   WHERE namespace_id = ns;
  INSERT INTO storage_usage_ledger(namespace_id, delta_bytes, bytes_after, included_bytes, payg, plan, reason, occurred_at)
  SELECT namespace_id, 0, current_bytes, included_bytes, payg, plan, 'policy.billing', changed_at
    FROM storage_accounts WHERE namespace_id = ns;
  RETURN true;
END
$$;
REVOKE ALL ON FUNCTION cxt_billing_put_policy(text, text, bigint) FROM PUBLIC;
