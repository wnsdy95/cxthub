-- Rights of the server's own database accounts on the function that
-- migration 0181 creates. The migration makes the account that applies it the
-- owner of cxt_release_repository_path and revokes its execution from PUBLIC;
-- until an account of the server is given it, creating or renaming a
-- repository at the old address of a repository that moved fails with
-- "permission denied for function cxt_release_repository_path".
--
-- The right follows what each account may do on public.repos, as for the
-- scripts of migrations 0161 to 0180: an account that writes repos (INSERT)
-- may execute the function. An account that only reads repos gets nothing.
-- Nothing else is granted: no rights on repository_path_aliases, no ownership
-- and no DDL. Run it once, after migrate --apply, as the account that applied
-- the migrations, with psql -v ON_ERROR_STOP=1 -f. Running it again changes
-- nothing. See docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  functions text[] := ARRAY['cxt_release_repository_path(text[], text)'];
  account record;
  name text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY functions LOOP
    IF to_regprocedure('public.' || name) IS NULL THEN
      RAISE EXCEPTION 'function public.% is missing: apply migration 0181 first', name;
    END IF;
  END LOOP;
  FOR account IN
    SELECT grant_entry.grantee::regrole AS role
    FROM pg_class AS repos
    CROSS JOIN LATERAL aclexplode(repos.relacl) AS grant_entry
    WHERE repos.oid = 'public.repos'::regclass
      AND grant_entry.grantee <> 0
      AND grant_entry.grantee <> repos.relowner
      AND grant_entry.privilege_type = 'INSERT'
    GROUP BY grant_entry.grantee
    ORDER BY 1
  LOOP
    FOREACH name IN ARRAY functions LOOP
      EXECUTE format('GRANT EXECUTE ON FUNCTION public.%s TO %s', name, account.role);
    END LOOP;
    RAISE NOTICE 'account % may now execute the % address function(s)', account.role, array_length(functions, 1);
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner writes public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
