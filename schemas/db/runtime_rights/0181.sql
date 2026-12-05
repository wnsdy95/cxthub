-- Rights of the server's own database accounts on the table that migration
-- 0181 creates. The migration makes the account that applies it the owner of
-- the table; the API, MCP and worker accounts may not use it until they are
-- given rights on it, and without them an organization cannot join an
-- enterprise on Enterprise, and billing's periodic pass fails (the server's
-- log says "permission denied for table billing_coverage_refunds").
--
-- The rights follow what each account may do on public.repos, as for the
-- scripts of migrations 0161 to 0179: an account that reads repos reads the
-- new table; an account that writes repos (INSERT) inserts and updates rows in
-- it. The server never deletes a refund (each is the record of what a
-- subscription that ended early was paid back), so no account may delete from
-- it. The column 0181 adds to billing_subscriptions needs nothing: the
-- accounts that write billing_subscriptions update all its columns. Nothing
-- else is granted: no ownership and no DDL. Run it once, after migrate
-- --apply, as the account that applied the migrations, with psql -v
-- ON_ERROR_STOP=1 -f. Running it again changes nothing. See
-- docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  new_tables text[] := ARRAY['billing_coverage_refunds'];
  -- The tables the server deletes rows from: none.
  deleted_from text[] := ARRAY[]::text[];
  account record;
  name text;
  rights text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY new_tables LOOP
    IF to_regclass('public.' || quote_ident(name)) IS NULL THEN
      RAISE EXCEPTION 'table public.% is missing: apply migration 0181 first', name;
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
      rights := concat_ws(', ',
        CASE WHEN account.reads THEN 'SELECT' END,
        CASE WHEN account.writes THEN 'INSERT, UPDATE' END,
        CASE WHEN account.writes AND name = ANY (deleted_from) THEN 'DELETE' END);
      EXECUTE format('GRANT %s ON TABLE public.%I TO %s', rights, name, account.role);
    END LOOP;
    IF account.writes THEN
      RAISE NOTICE 'account % now reads and writes the % new table(s)', account.role, array_length(new_tables, 1);
    ELSE
      RAISE NOTICE 'account % now reads the % new table(s)', account.role, array_length(new_tables, 1);
    END IF;
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner has rights on public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
