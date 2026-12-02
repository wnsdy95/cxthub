-- 0175: billing puts a space's storage policy through one function.
--
-- The server's runtime account may change only the measured columns of
-- storage_accounts (current_bytes and the reconciliation and transaction
-- columns), never the policy (plan, included_bytes, payg, max_bytes,
-- grace_bytes, grace_until, policy_revision): an operator sets a policy.
-- Billing must still put its plan on a space (Pro's cap, or measurement only),
-- so it calls cxt_billing_put_policy, which runs with the rights of the account
-- that applied this migration and accepts only billing's own policies:
--
--   - measurement only: no plan, nothing included;
--   - Pro: 100 GiB, capped, nothing metered;
--   - Basic: 10 GiB, capped, nothing metered (no longer written on a space;
--     kept so that a space 0173 gave Basic can be put back).
--
-- A space whose plan the operator provisioned (team, enterprise) is left as
-- it is; so is a space already on the requested policy. A change is written to
-- the storage ledger with reason 'policy.billing'. The function answers whether
-- it changed the space. No other caller is allowed: execution is revoked from
-- PUBLIC, and schemas/db/runtime_rights/0175.sql grants it to the accounts that
-- write repos.
--
-- It changes no row and destroys nothing.
CREATE FUNCTION cxt_billing_put_policy(ns text, new_plan text, new_included bigint) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_accounts;
BEGIN
  IF NOT ((new_plan IS NULL AND new_included = 0)
       OR (new_plan = 'pro' AND new_included = 107374182400)
       OR (new_plan = 'basic' AND new_included = 10737418240)) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'billing puts no such storage policy on a space';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM namespaces WHERE id = ns) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'no such space';
  END IF;
  INSERT INTO storage_accounts(namespace_id) VALUES (ns) ON CONFLICT DO NOTHING;
  SELECT * INTO a FROM storage_accounts WHERE namespace_id = ns FOR UPDATE;
  -- A plan the operator provisioned stays.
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
