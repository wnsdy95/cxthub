-- Rights of the server's own database accounts on the function that migration
-- 0214 creates. The migration makes the account that applies it the owner, and
-- revokes the function from PUBLIC. Without the right the audit log of what
-- was deleted for good would stay beyond its year, so the API refuses to start
-- until it is given (its log names this script).
--
-- The right follows what each account may do on public.repos, as for the
-- script of migration 0196: an account that writes repos (INSERT) may execute
-- the function. An account that only reads repos gets nothing. Nothing else is
-- granted: no right to delete audit events, no ownership and no DDL. Run it
-- once, after migrate --apply, as the account that applied the migrations,
-- with psql -v ON_ERROR_STOP=1 -f. Running it again changes nothing. See
-- docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  functions text[] := ARRAY['cxt_erase_final_audit(integer)'];
  account record;
  name text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY functions LOOP
    IF to_regprocedure('public.' || name) IS NULL THEN
      RAISE EXCEPTION 'function public.% is missing: apply migration 0214 first', name;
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
    RAISE NOTICE 'account % may now execute the % function(s) that erase old audit logs', account.role, array_length(functions, 1);
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner writes public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
