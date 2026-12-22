-- The right of the server's own database accounts to delete from
-- github_identities, a table of migration 0062: a person unlinks the GitHub
-- account they verified. No server deleted from it before, so an account set
-- up by hand may lack the right. Without it only unlinking fails ("internal
-- server error") and changes nothing; the API does not check it at start.
--
-- The right goes to each account that writes public.repos (INSERT), as in the
-- other scripts of this directory; an account that only reads repos (the MCP
-- server's) gets nothing. Nothing else is granted: no ownership and no DDL.
-- No migration comes with it: run it at any time before the release that
-- unlinks accounts, as the account that applied the migrations, with
-- psql -v ON_ERROR_STOP=1 -f. Running it again changes nothing. See
-- docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  account record;
  accounts int := 0;
BEGIN
  IF to_regclass('public.github_identities') IS NULL THEN
    RAISE EXCEPTION 'table public.github_identities is missing: apply migration 0062 first';
  END IF;
  FOR account IN
    SELECT DISTINCT grant_entry.grantee::regrole AS role
    FROM pg_class AS repos
    CROSS JOIN LATERAL aclexplode(repos.relacl) AS grant_entry
    WHERE repos.oid = 'public.repos'::regclass
      AND grant_entry.grantee <> 0
      AND grant_entry.grantee <> repos.relowner
      AND grant_entry.privilege_type = 'INSERT'
    ORDER BY 1
  LOOP
    EXECUTE format('GRANT DELETE ON TABLE public.github_identities TO %s', account.role);
    RAISE NOTICE 'account % now deletes from github_identities', account.role;
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner writes public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
