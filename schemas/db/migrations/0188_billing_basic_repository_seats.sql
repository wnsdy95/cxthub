-- 0188: Basic is sold again, for one repository, by seat (user decision,
-- 2026-12-06).
--
-- 0183 took Basic off a repository's storage plans when Pro moved to seats.
-- Basic is now $6 a month for each person with write access to one
-- repository, with 10 GiB for that repository whatever its seats. Billing
-- puts a repository's storage through cxt_billing_put_repository_policy
-- (0179, 0183), which since 0183 takes Free's 1 GiB or none; it takes
-- Basic's 10 GiB again. Everything else about the function is 0183's: it
-- runs with the rights of the account that applied the migrations, writes a
-- change to the repository's storage ledger with reason 'policy.billing',
-- and gives a repository that held more than Free includes when the limits
-- began its seven days of grace only when it is put on Free. CREATE OR
-- REPLACE keeps its owner and the rights runtime_rights/0179.sql gave, so
-- 0188 needs no rights script.
--
-- storage_repository_accounts' check (storage_repository_accounts_free_plan,
-- 0183) is replaced by one that also takes Basic at 10 GiB
-- (storage_repository_accounts_plan). A subscription to Basic for a
-- repository is already allowed by billing_subscriptions_unit (0174), and
-- the space's function (cxt_billing_put_policy) is unchanged: Basic limits
-- the repository, never its space.
--
-- It changes no row and destroys nothing. Replacing the check takes an
-- ACCESS EXCLUSIVE lock on storage_repository_accounts while it reads the
-- table once (one row per repository); no other table is locked.
ALTER TABLE storage_repository_accounts DROP CONSTRAINT storage_repository_accounts_free_plan;
ALTER TABLE storage_repository_accounts
  ADD CONSTRAINT storage_repository_accounts_plan CHECK ((plan IS NULL AND included_bytes = 0)
    OR (plan = 'free' AND included_bytes = 1073741824)
    OR (plan = 'basic' AND included_bytes = 10737418240));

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
  -- A repository that held more than Free includes when the limits began may
  -- grow to 10 GiB for 7 days. Until it is measured, what it holds is not
  -- known: cxt_storage_repository_reconcile decides then.
  IF a.measured AND a.predates_limits AND new_plan = 'free' AND a.current_bytes > new_included THEN
    grace := 10737418240 - new_included;
    grace_end := clock_timestamp() + interval '7 days';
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
