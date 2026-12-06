-- Rights of the server's own database accounts on the tables that migration
-- 0192 creates. The migration makes the account that applies it, the
-- migration principal, the owner of the tables, and the operator records
-- contracts with that principal's credential (cxt-admin billing-contract with
-- CXT_POSTGRES_DSN, as for billing-grant and the rights scripts): only it
-- writes them. The server only reads contracts and invoices: the billing page
-- of an enterprise on a contract, the settings gate of an enterprise with an
-- unpaid invoice, and the billing pass's alerts.
--
-- An account that writes repos (INSERT; the API's) may read
-- billing_contracts and billing_contract_invoices, and nothing more: no
-- insert, update or delete. An account that only reads repos (the MCP
-- server's) gets nothing. billing_contract_events, the contracts' history,
-- is read by the operator alone: no account gets anything on it. The rights
-- scripts tell accounts apart by their rights on repos only, so a separate
-- worker account that writes repos would read the two tables too; the Render
-- deployment has none. Without this script, billing's periodic pass logs
-- "permission denied for table billing_contracts" at its storage-alert step
-- on every pass (its other steps still run), every enterprise's billing page
-- fails, and so does a change to the settings of an enterprise on Enterprise.
-- Nothing else is affected and no data is at risk. Nothing else is granted: no
-- ownership and no DDL. Run it once, after migrate --apply, as the account
-- that applied the migrations, with psql -v ON_ERROR_STOP=1 -f. Running it
-- again changes nothing. See docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  new_tables text[] := ARRAY['billing_contracts', 'billing_contract_invoices', 'billing_contract_events'];
  -- The tables the server deletes rows from: none.
  deleted_from text[] := ARRAY[]::text[];
  -- The tables an account that only reads repos gets nothing on: all of them.
  writers_only text[] := ARRAY['billing_contracts', 'billing_contract_invoices', 'billing_contract_events'];
  -- The tables the server only reads, and those it does not touch.
  read_only text[] := ARRAY['billing_contracts', 'billing_contract_invoices'];
  account record;
  name text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY new_tables LOOP
    IF to_regclass('public.' || quote_ident(name)) IS NULL THEN
      RAISE EXCEPTION 'table public.% is missing: apply migration 0192 first', name;
    END IF;
  END LOOP;
  FOR account IN
    SELECT grant_entry.grantee::regrole AS role,
           bool_or(grant_entry.privilege_type = 'SELECT') AS reads,
           bool_or(grant_entry.privilege_type = 'INSERT') AS writes
    FROM pg_class AS repos
    CROSS JOIN LATERAL aclexplode(repos.relacl) AS grant_entry
    WHERE repos.oid = 'public.repos'::regclass
      AND grant_entry.grantee <> 0
      AND grant_entry.grantee <> repos.relowner
      AND grant_entry.privilege_type IN ('SELECT', 'INSERT')
    GROUP BY grant_entry.grantee
    ORDER BY 1
  LOOP
    IF account.writes THEN
      FOREACH name IN ARRAY read_only LOOP
        EXECUTE format('GRANT SELECT ON TABLE public.%I TO %s', name, account.role);
      END LOOP;
      RAISE NOTICE 'account % now reads the % contract table(s)', account.role, array_length(read_only, 1);
    ELSE
      RAISE NOTICE 'account % only reads repos and gets nothing on the contract tables', account.role;
    END IF;
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner has rights on public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
