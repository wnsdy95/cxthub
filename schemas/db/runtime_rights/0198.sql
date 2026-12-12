-- Rights of the server's own database accounts on the tables that migration
-- 0198 creates. The migration makes the account that applies it the owner of
-- the tables; until the API and MCP accounts are given rights on them, every
-- request to a repository of an organization fails, because repository
-- authorization reads enterprise_access_policies (the server's log says
-- "permission denied for table enterprise_access_policies").
--
-- The rights follow what each account may do on public.repos, as for the
-- script of migration 0193: an account that writes repos (INSERT) reads,
-- inserts and updates rows in both tables; an account that only reads repos
-- (the MCP server's) reads enterprise_access_policies, which its repository
-- authorization needs, and gets nothing on enterprise_access_denials: the MCP
-- server records no enterprise audit event. The server deletes no row of
-- either table (rows go with their Enterprise through the foreign key), so
-- no account may delete from them. Nothing else is granted: no ownership and no DDL.
-- Run it once, after migrate --apply, as the account that applied the
-- migrations, with psql -v ON_ERROR_STOP=1 -f. Running it again changes
-- nothing. See docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  new_tables text[] := ARRAY['enterprise_access_policies', 'enterprise_access_denials'];
  -- The tables an account that only reads repos gets nothing on.
  writers_only text[] := ARRAY['enterprise_access_denials'];
  account record;
  name text;
  rights text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY new_tables LOOP
    IF to_regclass('public.' || quote_ident(name)) IS NULL THEN
      RAISE EXCEPTION 'table public.% is missing: apply migration 0198 first', name;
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
    FOREACH name IN ARRAY new_tables LOOP
      CONTINUE WHEN NOT account.writes AND name = ANY (writers_only);
      rights := concat_ws(', ',
        CASE WHEN account.reads THEN 'SELECT' END,
        CASE WHEN account.writes THEN 'INSERT, UPDATE' END);
      CONTINUE WHEN rights = '';
      EXECUTE format('GRANT %s ON TABLE public.%I TO %s', rights, name, account.role);
    END LOOP;
    IF account.writes THEN
      RAISE NOTICE 'account % now reads and writes the % new table(s)', account.role, array_length(new_tables, 1);
    ELSE
      RAISE NOTICE 'account % now reads enterprise_access_policies', account.role;
    END IF;
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner has rights on public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
