-- Rights of the server's own database accounts on what migration 0179
-- creates: a storage account for each repository, its objects and its
-- ledger, the view of what each repository holds, and the function through
-- which billing puts a repository's policy. Until an account of the server
-- has them, every upload that the storage triggers count fails with
-- "permission denied for table storage_repository_accounts", and billing's
-- pass with "permission denied for function cxt_billing_put_repository_policy".
--
-- The rights follow what each account may do on public.repos, as for the
-- scripts of migrations 0161 to 0176:
--
--   - An account that writes repos (INSERT) may change only what is measured
--     in a repository's account (never its policy: plan, included bytes,
--     grace, predates_limits, policy revision, measured), may write its
--     objects and append to its ledger, may read the view, and may execute
--     the policy function and the two functions that settle a first
--     measurement (which mark an account measured). It may also record the
--     storage worker's backoff after a failed first measurement
--     (measure_after, measure_failures) on both accounts.
--   - An account that only reads repos may read the three tables and the
--     view.
--
-- Nothing else is granted: no ownership, no DDL, no delete from the ledger.
-- Run it once, after migrate --apply, as the account that applied the
-- migrations, with psql -v ON_ERROR_STOP=1 -f. Running it again changes
-- nothing. See docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  new_tables text[] := ARRAY['storage_repository_accounts', 'storage_repository_objects', 'storage_repository_ledger'];
  views text[] := ARRAY['storage_repository_source_objects'];
  functions text[] := ARRAY['cxt_billing_put_repository_policy(text, text, bigint)',
    'cxt_storage_settle_space_measure(text)', 'cxt_storage_settle_repository_measure(text)'];
  account record;
  name text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY new_tables || views LOOP
    IF to_regclass('public.' || name) IS NULL THEN
      RAISE EXCEPTION 'relation public.% is missing: apply migration 0179 first', name;
    END IF;
  END LOOP;
  FOREACH name IN ARRAY functions LOOP
    IF to_regprocedure('public.' || name) IS NULL THEN
      RAISE EXCEPTION 'function public.% is missing: apply migration 0179 first', name;
    END IF;
  END LOOP;
  FOR account IN
    SELECT grant_entry.grantee::regrole AS role, bool_or(grant_entry.privilege_type = 'INSERT') AS writes
    FROM pg_class AS repos
    CROSS JOIN LATERAL aclexplode(repos.relacl) AS grant_entry
    WHERE repos.oid = 'public.repos'::regclass
      AND grant_entry.grantee <> 0
      AND grant_entry.grantee <> repos.relowner
      AND grant_entry.privilege_type IN ('SELECT', 'INSERT')
    GROUP BY grant_entry.grantee
    ORDER BY 1
  LOOP
    FOREACH name IN ARRAY new_tables || views LOOP
      EXECUTE format('GRANT SELECT ON public.%I TO %s', name, account.role);
    END LOOP;
    IF account.writes THEN
      EXECUTE format('GRANT INSERT (repository_id), UPDATE (current_bytes, changed_at, last_tx, tx_start_bytes, tx_reconcile, reconciled_at, measure_after, measure_failures) ON public.storage_repository_accounts TO %s', account.role);
      -- The storage worker's backoff after a failed first measurement.
      EXECUTE format('GRANT UPDATE (measure_after, measure_failures) ON public.storage_accounts TO %s', account.role);
      EXECUTE format('GRANT INSERT, UPDATE, DELETE ON public.storage_repository_objects TO %s', account.role);
      EXECUTE format('GRANT INSERT ON public.storage_repository_ledger TO %s', account.role);
      EXECUTE format('GRANT USAGE ON SEQUENCE public.storage_repository_ledger_seq_seq TO %s', account.role);
      FOREACH name IN ARRAY functions LOOP
        EXECUTE format('GRANT EXECUTE ON FUNCTION public.%s TO %s', name, account.role);
      END LOOP;
      RAISE NOTICE 'account % may now count storage by repository and put repository policies', account.role;
    ELSE
      RAISE NOTICE 'account % may now read storage by repository', account.role;
    END IF;
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner uses public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
