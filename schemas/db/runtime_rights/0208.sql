-- Rights of the server's own database accounts on what migration 0208
-- creates. The migration makes the account that applies it the owner, and
-- revokes the functions from PUBLIC. The API does not start until its account
-- is given them.
--
-- The rights follow what each account may do on public.repos, as for the
-- script of migration 0196: an account that writes repos (INSERT) may execute
-- the functions, and reads and writes deletion_emails, the e-mails about
-- deletions. An account that only reads repos gets nothing. Nobody is given a
-- right on deletions, deletion_subjects or deletion_records: the archive holds
-- members and sealed secrets, and only the functions read it. The two
-- functions that rotate the key of the sealed secrets stay with the migration
-- principal, which runs cxt-admin identity-keys. Run it once, after migrate
-- --apply, as the account that applied the migrations, with
-- psql -v ON_ERROR_STOP=1 -f. Running it again changes nothing. See
-- docs/DATABASE_MIGRATIONS.md.
BEGIN;
DO $grant$
DECLARE
  functions text[] := ARRAY['cxt_archive_deletion(text, text, text, text, text, timestamptz, text[], text[])',
    'cxt_restore_deletion(text, jsonb, text[], timestamptz)',
    'cxt_deletion_parents(text)',
    'cxt_deletion_roles(text, text)',
    'cxt_forget_archived_access(text, text)',
    'cxt_forget_archived_account(text, text)',
    'cxt_read_deletion(text)',
    'cxt_waiting_deletions(text, integer)',
    'cxt_waive_deletion_storage(text, boolean)',
    'cxt_finalize_deletion(text, text, text, timestamptz)',
    'cxt_release_deletion_holds(text, text)',
    'cxt_next_final_repository(text)',
    'cxt_finish_deletion()',
    'cxt_drop_final_audit_sinks(timestamptz)'];
  account record;
  name text;
  accounts int := 0;
BEGIN
  FOREACH name IN ARRAY functions LOOP
    IF to_regprocedure('public.' || name) IS NULL THEN
      RAISE EXCEPTION 'function public.% is missing: apply migration 0208 first', name;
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
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.deletion_emails TO %s', account.role);
    RAISE NOTICE 'account % may now execute the % deletion and restore function(s)', account.role, array_length(functions, 1);
    accounts := accounts + 1;
  END LOOP;
  IF accounts = 0 THEN
    RAISE EXCEPTION 'no account other than the owner writes public.repos: nothing was granted';
  END IF;
END
$grant$;
COMMIT;
