-- Rights of the server's own database accounts on the table that migration
-- 0202 creates. The migration makes the account that applies it the owner of
-- blob_rewrites, which only a trigger on blobs writes, with the owner's
-- rights; the orphan chunk cleanup reads it. Until they are given rights on
-- it, the cleanup fails on every repository that has a document (the
-- server's log says "chunk cleanup failed: ... permission denied for table
-- blob_rewrites") and deletes and reports nothing. Uploads, reads and every
-- other request keep working.
--
-- Each account that reads or writes public.repos may read the new table.
-- No account may insert, update or delete in it: the trigger writes it, and a
-- row goes with its blob through the foreign key, which runs as the table's
-- owner. Nothing else is granted: no ownership and no DDL. The column 0202
-- adds to repo_blobs needs nothing, since the rights on repo_blobs are given
-- on the whole table. Run it once, after migrate --apply, as the account that
-- applied the migrations, with psql -v ON_ERROR_STOP=1 -f. Running it again
-- changes nothing. See docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  new_tables text[] := ARRAY['blob_rewrites'];
  -- The tables the server deletes rows from: none.
  deleted_from text[] := ARRAY[]::text[];
  account record;
  name text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY new_tables LOOP
    IF to_regclass('public.' || quote_ident(name)) IS NULL THEN
      RAISE EXCEPTION 'table public.% is missing: apply migration 0202 first', name;
    END IF;
  END LOOP;
  FOR account IN
    SELECT grant_entry.grantee::regrole AS role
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
      EXECUTE format('GRANT SELECT ON TABLE public.%I TO %s', name, account.role);
    END LOOP;
    RAISE NOTICE 'account % now reads the % new table(s)', account.role, array_length(new_tables, 1);
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner has rights on public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
