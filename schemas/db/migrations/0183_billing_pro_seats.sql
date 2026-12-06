-- 0183: Pro is sold for each writer of a space (user decision, 2026-12-05).
--
-- Pro was one price for an organization with 100 GiB; it is now $8 a month
-- for each seat of a space (a personal space or an organization), with 10 GiB
-- for each seat, shared by the space's repositories. Basic, for one
-- repository, is sold no more. Billing puts Pro's storage on a space through
-- cxt_billing_put_policy (0175), which accepted Pro at 100 GiB only; it now
-- accepts Pro at any whole number of seats from 1 to 1,000 (10 GiB to
-- 10,000 GiB), and no longer Basic. Everything else about the function is
-- 0175's: it runs with the rights of the account that applied the migrations,
-- leaves a plan the operator provisioned (team, enterprise) as it is, changes
-- nothing on a space already on the requested policy, writes a change to the
-- storage ledger with reason 'policy.billing', and only the accounts that
-- schemas/db/runtime_rights/0175.sql named may execute it. CREATE OR REPLACE
-- keeps its owner and those rights, so 0178 needs no rights script.
--
-- A subscription to Basic or Pro at the earlier prices that is still live
-- would no longer be followed by the server (its provider plan is none of the
-- new ones) and would keep a space at an amount of storage nobody pays for.
-- 0183 stops, changing nothing, while one is: active, approved, suspended,
-- cancelled with paid time left, or awaiting approval since less than three
-- days (the server follows a pending subscription that long). A subscription
-- an enterprise's Enterprise plan ended (ended_at, 0182) is not live
-- whatever its provider says, and does not stop it. End the others first;
-- docs/DATABASE_MIGRATIONS.md (Upgrading to 0183) says how.
--
-- The launch promotion is once for each account that pays and once for each
-- PayPal payer (user decision, 2026-12-05). billing_subscriptions keeps the
-- PayPal payer of a subscription (payer_id, from the subscriber PayPal
-- answers once it is approved; never shown or logged), and a unique index
-- lets one payer have at most one activated promotion subscription, so two
-- approvals at the same moment cannot both have it. Rows already stored have
-- no payer, so the index holds on any data. The runtime accounts' rights on
-- the table cover the new column.
--
-- Basic was also a repository's plan (0179): a repository's storage plan is
-- now Free's 1 GiB, or none where its space's plan covers it. Billing never
-- put Basic on a repository before 0183, since 0179 to 0183 ship in one
-- window, and the guard above refuses a live Basic subscription; a
-- repository account on Basic all the same is put back on Free. The checks
-- of storage_repository_accounts and cxt_billing_put_repository_policy take
-- Free only. CREATE OR REPLACE keeps the function's owner and the rights
-- runtime_rights/0179.sql gave.
--
-- It changes no row but such a repository account, and destroys nothing.
-- The new column is nullable
-- (catalog only); the index is built under a SHARE lock on
-- billing_subscriptions, which holds one row per subscription.
DO $check$
BEGIN
  IF EXISTS (
    SELECT 1 FROM billing_subscriptions
     WHERE tier IN ('basic', 'pro')
       AND ended_at IS NULL
       AND (status IN ('APPROVED', 'ACTIVE', 'SUSPENDED')
            OR (status = 'APPROVAL_PENDING' AND created_at > now() - interval '3 days')
            OR (status = 'CANCELLED' AND current_period_end > now()))) THEN
    RAISE EXCEPTION USING ERRCODE = '55000',
      MESSAGE = 'a Basic or Pro subscription at the earlier prices is still live: end it before 0183';
  END IF;
END
$check$;

CREATE OR REPLACE FUNCTION cxt_billing_put_policy(ns text, new_plan text, new_included bigint) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_accounts;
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
  IF a.plan IS NOT DISTINCT FROM new_plan AND a.included_bytes = new_included AND NOT a.payg
     AND a.max_bytes IS NULL AND a.grace_bytes = 0 AND a.grace_until IS NULL THEN
    RETURN false;
  END IF;
  UPDATE storage_accounts
     SET plan = new_plan, included_bytes = new_included, payg = false, max_bytes = NULL,
         grace_bytes = 0, grace_until = NULL, policy_revision = policy_revision + 1, changed_at = clock_timestamp()
   WHERE namespace_id = ns;
  INSERT INTO storage_usage_ledger(namespace_id, delta_bytes, bytes_after, included_bytes, payg, plan, reason, occurred_at)
  SELECT namespace_id, 0, current_bytes, included_bytes, payg, plan, 'policy.billing', changed_at
    FROM storage_accounts WHERE namespace_id = ns;
  RETURN true;
END
$$;

REVOKE ALL ON FUNCTION cxt_billing_put_policy(text, text, bigint) FROM PUBLIC;

ALTER TABLE billing_subscriptions ADD COLUMN payer_id TEXT CHECK (payer_id ~ '^[A-Za-z0-9]{1,64}$');
CREATE UNIQUE INDEX billing_subscriptions_promo_payer ON billing_subscriptions (provider, payer_id)
  WHERE promo AND activated_at IS NOT NULL AND payer_id IS NOT NULL;

-- A repository's plan is Free's 1 GiB or none (see above).
UPDATE storage_repository_accounts SET plan = 'free', included_bytes = 1073741824 WHERE plan = 'basic';
DO $checks$
DECLARE name text;
BEGIN
  FOR name IN SELECT conname FROM pg_constraint
                WHERE conrelid = 'public.storage_repository_accounts'::regclass AND contype = 'c'
                  AND pg_get_constraintdef(oid) LIKE '%basic%' LOOP
    EXECUTE format('ALTER TABLE storage_repository_accounts DROP CONSTRAINT %I', name);
  END LOOP;
END
$checks$;
ALTER TABLE storage_repository_accounts
  ADD CONSTRAINT storage_repository_accounts_free_plan CHECK ((plan IS NULL AND included_bytes = 0) OR (plan = 'free' AND included_bytes = 1073741824));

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
