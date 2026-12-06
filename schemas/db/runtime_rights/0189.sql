-- Rights of the server's own database accounts on what migration 0189
-- creates and needs. The migration makes the account that applies it the
-- owner of the table collector_names; the API and worker accounts may not use
-- it until they are given rights on it, and without them the Sessions tab's
-- push origins answer "internal server error" (the server's log says
-- "permission denied for table collector_names").
--
-- The rights follow what each account may do on public.repos, as for the
-- script of migration 0187: an account that writes repos (INSERT) reads,
-- inserts, updates and deletes rows of collector_names (a member removes a
-- name by giving the empty one), and an account that only reads repos (the
-- MCP server's) gets nothing on it. The names are what members call their own
-- computers, and nothing that only reads needs them.
--
-- From 0189 the server also deletes rows of reported_collectors: a collector
-- of a short-lived computer, such as a cloud session, that has not been heard
-- from for 30 days. The script of 0161 to 0170 gave no account DELETE on that
-- table; this one gives it to each account that writes repos, and nothing
-- else on it. The columns 0189 adds to reported_collectors and repos need no
-- grant: rights on those tables are table-wide.
--
-- Nothing else is granted: no ownership and no DDL. Run it once, after
-- migrate --apply, as the account that applied the migrations, with psql -v
-- ON_ERROR_STOP=1 -f. Running it again changes nothing. See
-- docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  new_tables text[] := ARRAY['collector_names'];
  -- The tables the server deletes rows from.
  deleted_from text[] := ARRAY['collector_names'];
  -- The tables an account that only reads repos gets nothing on: all of them.
  writers_only text[] := ARRAY['collector_names'];
  -- Tables of earlier migrations the server now deletes rows from.
  later_deletes text[] := ARRAY['reported_collectors'];
  account record;
  name text;
  rights text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY new_tables || later_deletes LOOP
    IF to_regclass('public.' || quote_ident(name)) IS NULL THEN
      RAISE EXCEPTION 'table public.% is missing: apply migration 0189 first', name;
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
        CASE WHEN account.writes THEN 'INSERT, UPDATE' END,
        CASE WHEN account.writes AND name = ANY (deleted_from) THEN 'DELETE' END);
      EXECUTE format('GRANT %s ON TABLE public.%I TO %s', rights, name, account.role);
    END LOOP;
    IF account.writes THEN
      FOREACH name IN ARRAY later_deletes LOOP
        EXECUTE format('GRANT DELETE ON TABLE public.%I TO %s', name, account.role);
      END LOOP;
      RAISE NOTICE 'account % now reads and writes the % new table(s), and deletes from %', account.role, array_length(new_tables, 1), later_deletes;
    ELSE
      RAISE NOTICE 'account % only reads repos and gets nothing on the new table(s)', account.role;
    END IF;
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner has rights on public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
