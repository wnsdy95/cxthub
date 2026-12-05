-- 0179: storage is counted by repository as well as by space.
--
-- Free includes 1 GiB for each repository and Basic 10 GiB for one
-- repository; Pro's 100 GiB is shared by an organization and Enterprise has
-- no limit. A space's account (storage_accounts, 0044) keeps counting what
-- the space holds once, for Pro. This migration adds an account for each
-- repository, which counts everything the repository holds, an object shared
-- with another repository of the space included, for Free and Basic.
--
-- What is counted, in both accounts: the conversation documents (blob keys),
-- secrets and settings, as before, and now the bodies of session reports
-- (anchored_sessions) and of notes (anchored_notes), which users upload and
-- can delete. What the server derives (the Git host's records, read indexes,
-- usage counters) is not counted.
--
-- A repository's policy is written by billing only, through
-- cxt_billing_put_repository_policy: no limit (the repository's space has
-- Pro, an Enterprise enterprise or a plan the operator provisioned), Free
-- (1 GiB) or Basic (10 GiB). A repository that existed before this migration
-- and holds more than Free's 1 GiB when billing first puts Free on it may
-- grow to 10 GiB for 7 days; then it takes no new upload until it holds
-- less or has Basic. Nothing stored is deleted, and past a limit everything
-- stays readable.
--
-- It also corrects cxt_billing_put_policy (0175), which let a policy with no
-- plan but with included bytes through.
--
-- The migration creates the tables, views, functions and triggers and
-- measures nothing, so it takes seconds whatever the database holds. Every
-- space and repository that exists starts unmeasured (measured false), and
-- the storage worker (cxt-worker, or the API without external workers)
-- measures them one at a time in the background, each in its own short
-- transaction with the single-pass reconcile of 0178; the flag is its
-- progress, so a restart resumes where it stopped. Until a space or a
-- repository is measured, no limit refuses its uploads. A space or
-- repository made later holds nothing when its account is made, and starts
-- measured. It destroys nothing.

CREATE TABLE storage_repository_accounts (
 repository_id text PRIMARY KEY REFERENCES repositories(id),
 plan text CHECK (plan IN ('free', 'basic')),
 included_bytes bigint NOT NULL DEFAULT 0 CHECK (included_bytes >= 0),
 grace_bytes bigint NOT NULL DEFAULT 0 CHECK (grace_bytes >= 0),
 grace_until timestamptz,
 predates_limits boolean NOT NULL DEFAULT false,
 measured boolean NOT NULL DEFAULT true,
 measure_after timestamptz,
 measure_failures integer NOT NULL DEFAULT 0 CHECK (measure_failures >= 0),
 reconciled_at timestamptz,
 current_bytes bigint NOT NULL DEFAULT 0 CHECK (current_bytes >= 0),
 policy_revision bigint NOT NULL DEFAULT 0,
 changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 last_tx bigint NOT NULL DEFAULT 0,
 tx_start_bytes bigint NOT NULL DEFAULT 0,
 tx_reconcile boolean NOT NULL DEFAULT false,
 CHECK ((plan IS NULL AND included_bytes = 0)
     OR (plan = 'free' AND included_bytes = 1073741824)
     OR (plan = 'basic' AND included_bytes = 10737418240))
);

CREATE TABLE storage_repository_objects (
 repository_id text NOT NULL REFERENCES storage_repository_accounts(repository_id),
 object_key text NOT NULL,
 bytes bigint NOT NULL CHECK (bytes > 0),
 PRIMARY KEY (repository_id, object_key)
);

CREATE TABLE storage_repository_ledger (
 seq bigserial PRIMARY KEY,
 repository_id text NOT NULL REFERENCES storage_repository_accounts(repository_id),
 delta_bytes bigint NOT NULL,
 bytes_after bigint NOT NULL,
 included_bytes bigint NOT NULL,
 plan text,
 reason text NOT NULL,
 object_key text NOT NULL DEFAULT '',
 occurred_at timestamptz NOT NULL
);
CREATE INDEX storage_repository_ledger_time ON storage_repository_ledger(repository_id, occurred_at, seq);

CREATE FUNCTION cxt_storage_repository_ledger_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'storage repository ledger is append-only'; END $$;
CREATE TRIGGER storage_repository_ledger_immutable BEFORE UPDATE OR DELETE ON storage_repository_ledger
 FOR EACH ROW EXECUTE FUNCTION cxt_storage_repository_ledger_immutable();
CREATE INDEX storage_repository_accounts_unmeasured ON storage_repository_accounts(repository_id) WHERE NOT measured;

-- A space's account counts session reports and notes from this migration on,
-- so every space that exists is unmeasured until the worker measures it.
-- Adding the column with the default false and then changing the default
-- changes only the catalog: existing rows read false, new rows get true.
ALTER TABLE storage_accounts ADD COLUMN measured boolean NOT NULL DEFAULT false,
 ADD COLUMN measure_after timestamptz,
 ADD COLUMN measure_failures integer NOT NULL DEFAULT 0 CHECK (measure_failures >= 0);
ALTER TABLE storage_accounts ALTER COLUMN measured SET DEFAULT true;
CREATE INDEX storage_accounts_unmeasured ON storage_accounts(namespace_id) WHERE NOT measured;

-- cxt_storage_check (0044) with one more exemption: an unmeasured space.
-- Replacing it keeps the constraint trigger that calls it.
CREATE OR REPLACE FUNCTION cxt_storage_check() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE a storage_accounts; cap bigint;
BEGIN
 SELECT * INTO a FROM storage_accounts WHERE namespace_id=NEW.namespace_id;
 IF a.plan IS NULL OR NOT a.measured OR a.tx_reconcile OR a.current_bytes<=a.tx_start_bytes THEN RETURN NULL; END IF;
 cap:=CASE WHEN a.payg THEN a.max_bytes ELSE least(a.included_bytes,coalesce(a.max_bytes,a.included_bytes)) END;
 IF cap IS NULL THEN RETURN NULL; END IF;
 IF a.grace_until>clock_timestamp() THEN cap:=cap+a.grace_bytes; END IF;
 IF a.current_bytes>cap THEN RAISE EXCEPTION USING ERRCODE='CXT01', MESSAGE='storage limit reached; existing context remains readable'; END IF;
 RETURN NULL;
END $$;

-- What each space holds, counted once: as before, plus session reports and notes.
CREATE OR REPLACE VIEW storage_source_objects AS
 SELECT w.owner_namespace_id AS namespace_id, 'blob:'||b.hash AS object_key, max(octet_length(b.bytes))::bigint AS bytes
 FROM repo_blobs rb JOIN blobs b ON b.hash=rb.hash JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL GROUP BY w.owner_namespace_id,b.hash
 UNION ALL
 SELECT w.owner_namespace_id,'secrets:'||s.repo_id,octet_length(s.data::text)::bigint
 FROM repo_secrets s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL
 UNION ALL
 SELECT w.owner_namespace_id,'defaults:'||s.repo_id||':'||s.kind,octet_length(s.data::text)::bigint
 FROM repo_settings s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL
 UNION ALL
 SELECT w.owner_namespace_id,'session:'||s.repo_id||':'||s.provider||':'||s.session_id,octet_length(s.body::text)::bigint
 FROM anchored_sessions s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL
 UNION ALL
 SELECT w.owner_namespace_id,'note:'||s.repo_id||':'||s.id,octet_length(s.body::text)::bigint
 FROM anchored_notes s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL;

-- What each repository holds, an object shared with another repository included.
CREATE VIEW storage_repository_source_objects AS
 SELECT r.repository_id, 'blob:'||b.hash AS object_key, max(octet_length(b.bytes))::bigint AS bytes
 FROM repo_blobs rb JOIN blobs b ON b.hash=rb.hash JOIN repos r ON r.id=rb.repo_id
 WHERE r.repository_id IS NOT NULL GROUP BY r.repository_id,b.hash
 UNION ALL
 SELECT r.repository_id,'secrets:'||s.repo_id,octet_length(s.data::text)::bigint
 FROM repo_secrets s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL
 UNION ALL
 SELECT r.repository_id,'defaults:'||s.repo_id||':'||s.kind,octet_length(s.data::text)::bigint
 FROM repo_settings s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL
 UNION ALL
 SELECT r.repository_id,'session:'||s.repo_id||':'||s.provider||':'||s.session_id,octet_length(s.body::text)::bigint
 FROM anchored_sessions s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL
 UNION ALL
 SELECT r.repository_id,'note:'||s.repo_id||':'||s.id,octet_length(s.body::text)::bigint
 FROM anchored_notes s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL;

-- cxt_storage_apply for a repository's account.
CREATE FUNCTION cxt_storage_repository_apply(repository text, obj text, amount bigint, why text, reconcile boolean DEFAULT false) RETURNS void LANGUAGE plpgsql AS $$
DECLARE a storage_repository_accounts; old_bytes bigint; delta bigint; stamp timestamptz;
BEGIN
 IF repository IS NULL THEN RETURN; END IF;
 INSERT INTO storage_repository_accounts(repository_id) VALUES(repository) ON CONFLICT DO NOTHING;
 SELECT * INTO a FROM storage_repository_accounts WHERE repository_id=repository FOR UPDATE;
 SELECT bytes INTO old_bytes FROM storage_repository_objects WHERE repository_id=repository AND object_key=obj;
 delta:=amount-coalesce(old_bytes,0);
 IF delta=0 THEN RETURN; END IF;
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 UPDATE storage_repository_accounts SET current_bytes=current_bytes+delta,changed_at=stamp,last_tx=txid_current(),
 tx_start_bytes=CASE WHEN a.last_tx=txid_current() THEN a.tx_start_bytes ELSE a.current_bytes END,
 tx_reconcile=CASE WHEN a.last_tx=txid_current() THEN a.tx_reconcile OR reconcile ELSE reconcile END WHERE repository_id=repository;
 IF amount=0 THEN DELETE FROM storage_repository_objects WHERE repository_id=repository AND object_key=obj;
 ELSE INSERT INTO storage_repository_objects VALUES(repository,obj,amount) ON CONFLICT(repository_id,object_key) DO UPDATE SET bytes=excluded.bytes; END IF;
 INSERT INTO storage_repository_ledger(repository_id,delta_bytes,bytes_after,included_bytes,plan,reason,object_key,occurred_at)
 VALUES(repository,delta,a.current_bytes+delta,a.included_bytes,a.plan,why,obj,stamp);
END $$;

-- cxt_storage_check for a repository's account: the committed net growth past
-- its plan (and grace, while it lasts) is refused.
CREATE FUNCTION cxt_storage_repository_check() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE a storage_repository_accounts; cap bigint;
BEGIN
 SELECT * INTO a FROM storage_repository_accounts WHERE repository_id=NEW.repository_id;
 IF a.plan IS NULL OR NOT a.measured OR a.tx_reconcile OR a.current_bytes<=a.tx_start_bytes THEN RETURN NULL; END IF;
 cap:=a.included_bytes;
 IF a.grace_until>clock_timestamp() THEN cap:=cap+a.grace_bytes; END IF;
 IF a.current_bytes>cap THEN RAISE EXCEPTION USING ERRCODE='CXT01', MESSAGE='repository storage limit reached; existing context remains readable'; END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER storage_repository_quota AFTER UPDATE ON storage_repository_accounts DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
 WHEN (NEW.current_bytes IS DISTINCT FROM OLD.current_bytes) EXECUTE FUNCTION cxt_storage_repository_check();

-- cxt_storage_refresh_key for a repository: a blob counts while any context
-- repository of the repository holds it.
CREATE FUNCTION cxt_storage_repository_refresh_key(repository text, obj text, why text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE size bigint;
BEGIN
 IF repository IS NULL THEN RETURN; END IF;
 INSERT INTO storage_repository_accounts(repository_id) VALUES(repository) ON CONFLICT DO NOTHING;
 PERFORM 1 FROM storage_repository_accounts WHERE repository_id=repository FOR UPDATE;
 IF obj LIKE 'blob:%' THEN
 SELECT octet_length(b.bytes) INTO size FROM blobs b WHERE b.hash=substr(obj,6) AND EXISTS (SELECT 1 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id WHERE rb.hash=b.hash AND r.repository_id=repository);
 ELSIF obj LIKE 'defaults:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_settings s JOIN repos r ON r.id=s.repo_id WHERE s.repo_id=substr(obj,10,71) AND s.kind=split_part(obj,':',4) AND r.repository_id=repository;
 ELSIF obj LIKE 'secrets:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_secrets s JOIN repos r ON r.id=s.repo_id WHERE s.repo_id=substr(obj,9) AND r.repository_id=repository;
 ELSE RETURN;
 END IF;
 PERFORM cxt_storage_repository_apply(repository,obj,coalesce(size,0),why,why='payload.representation');
END $$;

-- Blobs, settings and secrets: the space's account, then the repository's
-- (always in that order, so that two writers lock the same way).
CREATE OR REPLACE FUNCTION cxt_storage_payload_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text; obj text; rid text;
BEGIN
 rid:=CASE WHEN TG_OP='DELETE' THEN OLD.repo_id ELSE NEW.repo_id END;
 SELECT w.owner_namespace_id, w.id INTO ns, repository FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=rid FOR SHARE OF r,w;
 IF TG_TABLE_NAME='repo_blobs' THEN obj:='blob:'||CASE WHEN TG_OP='DELETE' THEN OLD.hash ELSE NEW.hash END;
 ELSIF TG_TABLE_NAME='repo_settings' THEN obj:='defaults:'||rid||':'||CASE WHEN TG_OP='DELETE' THEN OLD.kind ELSE NEW.kind END;
 ELSE obj:='secrets:'||rid; END IF;
 PERFORM cxt_storage_refresh_key(ns,obj,'payload.'||lower(TG_OP));
 PERFORM cxt_storage_repository_refresh_key(repository,obj,'payload.'||lower(TG_OP));
 RETURN NULL;
END $$;

-- A re-encoded blob changes size in every space and repository that holds it.
CREATE OR REPLACE FUNCTION cxt_storage_blob_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text;
BEGIN
 FOR ns IN SELECT namespace_id FROM storage_usage_objects WHERE object_key='blob:'||NEW.hash ORDER BY namespace_id LOOP
 PERFORM cxt_storage_refresh_key(ns,'blob:'||NEW.hash,'payload.raw-binding'); END LOOP;
 FOR repository IN SELECT repository_id FROM storage_repository_objects WHERE object_key='blob:'||NEW.hash ORDER BY repository_id LOOP
 PERFORM cxt_storage_repository_refresh_key(repository,'blob:'||NEW.hash,'payload.raw-binding'); END LOOP;
 RETURN NULL;
END $$;
CREATE INDEX storage_repository_objects_key ON storage_repository_objects(object_key);

-- Session reports and notes belong to one context repository each: their
-- size is the stored body.
CREATE FUNCTION cxt_storage_document_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text; rid text; obj text; size bigint; why text;
BEGIN
 rid:=CASE WHEN TG_OP='DELETE' THEN OLD.repo_id ELSE NEW.repo_id END;
 SELECT w.owner_namespace_id, w.id INTO ns, repository FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=rid FOR SHARE OF r,w;
 IF TG_TABLE_NAME='anchored_sessions' THEN
 obj:='session:'||rid||':'||CASE WHEN TG_OP='DELETE' THEN OLD.provider||':'||OLD.session_id ELSE NEW.provider||':'||NEW.session_id END;
 ELSE
 obj:='note:'||rid||':'||CASE WHEN TG_OP='DELETE' THEN OLD.id ELSE NEW.id END;
 END IF;
 size:=CASE WHEN TG_OP='DELETE' THEN 0 ELSE octet_length(NEW.body::text) END;
 why:='payload.'||lower(TG_OP);
 IF ns IS NOT NULL THEN PERFORM cxt_storage_apply(ns,obj,size,why); END IF;
 IF repository IS NOT NULL THEN PERFORM cxt_storage_repository_apply(repository,obj,size,why); END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER meter_anchored_sessions AFTER INSERT OR UPDATE OF body OR DELETE ON anchored_sessions FOR EACH ROW EXECUTE FUNCTION cxt_storage_document_change();
CREATE TRIGGER meter_anchored_notes AFTER INSERT OR UPDATE OF body OR DELETE ON anchored_notes FOR EACH ROW EXECUTE FUNCTION cxt_storage_document_change();

-- The first measurement of an account is settled by these two functions,
-- which run with the rights of the account that applied the migrations:
-- the server's runtime account may change only what is measured, never
-- measured itself or a repository's policy (predates_limits, the grace).
-- Each settles an account once, when it is still unmeasured, from what the
-- account holds; the reconciliations below call them right after they
-- measured it, in the same transaction. Only the accounts that
-- runtime_rights/0179.sql names may execute them.
CREATE FUNCTION cxt_storage_settle_space_measure(ns text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE storage_accounts SET measured = true, measure_after = NULL, measure_failures = 0
   WHERE namespace_id = ns AND NOT measured;
  RETURN FOUND;
END
$$;
REVOKE ALL ON FUNCTION cxt_storage_settle_space_measure(text) FROM PUBLIC;

-- A repository that predates the limits and has a policy is settled as
-- billing's first policy would have been: one holding more than Free
-- includes may grow to 10 GiB for 7 days from now.
CREATE FUNCTION cxt_storage_settle_repository_measure(repository text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_repository_accounts;
  grace bigint := 0;
  grace_end timestamptz;
BEGIN
  SELECT * INTO a FROM storage_repository_accounts WHERE repository_id = repository FOR UPDATE;
  IF NOT FOUND OR a.measured THEN
    RETURN false;
  END IF;
  IF a.predates_limits AND a.plan IS NOT NULL THEN
    IF a.plan = 'free' AND a.current_bytes > a.included_bytes THEN
      grace := 10737418240 - a.included_bytes;
      grace_end := clock_timestamp() + interval '7 days';
    END IF;
    UPDATE storage_repository_accounts SET predates_limits = false, grace_bytes = grace, grace_until = grace_end
     WHERE repository_id = repository;
  END IF;
  UPDATE storage_repository_accounts SET measured = true, measure_after = NULL, measure_failures = 0
   WHERE repository_id = repository;
  RETURN true;
END
$$;
REVOKE ALL ON FUNCTION cxt_storage_settle_repository_measure(text) FROM PUBLIC;

-- cxt_storage_reconcile (0178) for a repository's account: one pass over the
-- differences in object-key order, each object written by its key with its
-- ledger row, and the account row updated once at the end, so the time is in
-- proportion to the objects and the quota trigger checks once.
--
-- The first reconciliation of an account measures it. It is always
-- corrective, so no limit refuses it, and cxt_storage_settle_repository_measure
-- then marks the account measured and settles what billing left for it. An
-- account already measured writes only what the runtime account may.
CREATE FUNCTION cxt_storage_repository_reconcile(repository text, corrective boolean DEFAULT true) RETURNS void LANGUAGE plpgsql AS $$
DECLARE row record; a storage_repository_accounts; actual bigint; stamp timestamptz; why text; total bigint:=0; changed bigint:=0;
 first boolean;
BEGIN
 INSERT INTO storage_repository_accounts(repository_id) VALUES(repository) ON CONFLICT DO NOTHING;
 SELECT * INTO a FROM storage_repository_accounts WHERE repository_id=repository FOR UPDATE;
 first:=NOT a.measured;
 corrective:=corrective OR first;
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 why:=CASE WHEN corrective THEN 'reconcile' ELSE 'ownership.changed' END;
 FOR row IN SELECT coalesce(src.object_key,old.object_key) AS key,coalesce(src.bytes,0) AS bytes,
 coalesce(src.bytes,0)-coalesce(old.bytes,0) AS delta
 FROM (SELECT object_key,bytes FROM storage_repository_source_objects WHERE repository_id=repository) src
 FULL JOIN (SELECT object_key,bytes FROM storage_repository_objects WHERE repository_id=repository) old USING(object_key)
 WHERE coalesce(src.bytes,0)<>coalesce(old.bytes,0) ORDER BY key LOOP
 IF row.bytes=0 THEN
 DELETE FROM storage_repository_objects WHERE repository_id=repository AND object_key=row.key;
 ELSE
 INSERT INTO storage_repository_objects(repository_id,object_key,bytes) VALUES(repository,row.key,row.bytes)
 ON CONFLICT(repository_id,object_key) DO UPDATE SET bytes=excluded.bytes;
 END IF;
 total:=total+row.delta;
 changed:=changed+1;
 INSERT INTO storage_repository_ledger(repository_id,delta_bytes,bytes_after,included_bytes,plan,reason,object_key,occurred_at)
 VALUES(repository,row.delta,a.current_bytes+total,a.included_bytes,a.plan,why,row.key,stamp);
 END LOOP;
 IF changed>0 THEN
 UPDATE storage_repository_accounts SET current_bytes=current_bytes+total,changed_at=stamp,last_tx=txid_current(),
 tx_start_bytes=CASE WHEN a.last_tx=txid_current() THEN a.tx_start_bytes ELSE a.current_bytes END,
 tx_reconcile=CASE WHEN a.last_tx=txid_current() THEN a.tx_reconcile OR corrective ELSE corrective END WHERE repository_id=repository;
 END IF;
 SELECT * INTO a FROM storage_repository_accounts WHERE repository_id=repository;
 SELECT coalesce(sum(bytes),0) INTO actual FROM storage_repository_objects WHERE repository_id=repository;
 IF actual<>a.current_bytes THEN
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 UPDATE storage_repository_accounts SET current_bytes=actual,changed_at=stamp,last_tx=txid_current(),tx_reconcile=corrective,
 tx_start_bytes=CASE WHEN a.last_tx=txid_current() THEN a.tx_start_bytes ELSE a.current_bytes END WHERE repository_id=repository;
 INSERT INTO storage_repository_ledger(repository_id,delta_bytes,bytes_after,included_bytes,plan,reason,occurred_at)
 VALUES(repository,actual-a.current_bytes,actual,a.included_bytes,a.plan,'reconcile.balance',stamp);
 END IF;
 UPDATE storage_repository_accounts SET reconciled_at=clock_timestamp() WHERE repository_id=repository;
 IF first THEN PERFORM cxt_storage_settle_repository_measure(repository); END IF;
END $$;

-- cxt_storage_reconcile as 0178 wrote it, and the first reconciliation of a
-- space measures it, is always corrective, and has
-- cxt_storage_settle_space_measure mark the space measured. It reconciles
-- the space only: a repository's account does not depend on its space, and
-- the storage worker reconciles each repository in its own transaction.
CREATE OR REPLACE FUNCTION cxt_storage_reconcile(ns text, corrective boolean DEFAULT true) RETURNS void LANGUAGE plpgsql AS $$
DECLARE row record; a storage_accounts; actual bigint; stamp timestamptz; why text; total bigint:=0; changed bigint:=0; first boolean;
BEGIN
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 SELECT * INTO a FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 first:=NOT a.measured;
 corrective:=corrective OR first;
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 why:=CASE WHEN corrective THEN 'reconcile' ELSE 'ownership.changed' END;
 FOR row IN SELECT coalesce(src.object_key,old.object_key) AS key,coalesce(src.bytes,0) AS bytes,
 coalesce(src.bytes,0)-coalesce(old.bytes,0) AS delta
 FROM (SELECT object_key,bytes FROM storage_source_objects WHERE namespace_id=ns) src
 FULL JOIN (SELECT object_key,bytes FROM storage_usage_objects WHERE namespace_id=ns) old USING(object_key)
 WHERE coalesce(src.bytes,0)<>coalesce(old.bytes,0) ORDER BY key LOOP
 IF row.bytes=0 THEN
 DELETE FROM storage_usage_objects WHERE namespace_id=ns AND object_key=row.key;
 ELSE
 INSERT INTO storage_usage_objects(namespace_id,object_key,bytes) VALUES(ns,row.key,row.bytes)
 ON CONFLICT(namespace_id,object_key) DO UPDATE SET bytes=excluded.bytes;
 END IF;
 total:=total+row.delta;
 changed:=changed+1;
 INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,object_key,occurred_at)
 VALUES(ns,row.delta,a.current_bytes+total,a.included_bytes,a.payg,a.plan,why,row.key,stamp);
 END LOOP;
 IF changed>0 THEN
 UPDATE storage_accounts SET current_bytes=current_bytes+total,changed_at=stamp,last_tx=txid_current(),
 tx_start_bytes=CASE WHEN a.last_tx=txid_current() THEN a.tx_start_bytes ELSE a.current_bytes END,
 tx_reconcile=CASE WHEN a.last_tx=txid_current() THEN a.tx_reconcile OR corrective ELSE corrective END WHERE namespace_id=ns;
 END IF;
 SELECT * INTO a FROM storage_accounts WHERE namespace_id=ns;
 SELECT coalesce(sum(bytes),0) INTO actual FROM storage_usage_objects WHERE namespace_id=ns;
 IF actual<>a.current_bytes THEN
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 UPDATE storage_accounts SET current_bytes=actual,changed_at=stamp,last_tx=txid_current(),tx_reconcile=corrective,
 tx_start_bytes=CASE WHEN a.last_tx=txid_current() THEN a.tx_start_bytes ELSE a.current_bytes END WHERE namespace_id=ns;
 INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,occurred_at)
 VALUES(ns,actual-a.current_bytes,actual,a.included_bytes,a.payg,a.plan,'reconcile.balance',stamp);
 END IF;
 UPDATE storage_accounts SET reconciled_at=clock_timestamp(),reconcile_after=clock_timestamp()+interval '24 hours' WHERE namespace_id=ns;
 IF first THEN PERFORM cxt_storage_settle_space_measure(ns); END IF;
END $$;

-- A context repository attached to another repository moves what it holds
-- between the two repositories' accounts: the spaces first, then the two
-- repositories (the same lock order as an upload). A repository moved to
-- another space keeps its own account; the two spaces are reconciled.
CREATE OR REPLACE FUNCTION cxt_storage_ownership_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text;
BEGIN
 IF TG_TABLE_NAME='repos' THEN
 FOR ns IN SELECT DISTINCT owner_namespace_id FROM repositories WHERE id IN (OLD.repository_id,NEW.repository_id) AND owner_namespace_id IS NOT NULL ORDER BY owner_namespace_id LOOP
 PERFORM cxt_storage_reconcile(ns,false); END LOOP;
 FOR repository IN SELECT id FROM repositories WHERE id IN (OLD.repository_id,NEW.repository_id) ORDER BY id LOOP
 PERFORM cxt_storage_repository_reconcile(repository,false); END LOOP;
 ELSE
 FOR ns IN SELECT DISTINCT unnest(ARRAY[OLD.owner_namespace_id,NEW.owner_namespace_id]) AS id ORDER BY id LOOP
 IF ns IS NOT NULL THEN PERFORM cxt_storage_reconcile(ns,false); END IF; END LOOP;
 END IF;
 RETURN NULL;
END $$;

-- Billing puts a repository's policy through this function only, as it does a
-- space's (0175). The runtime accounts may change only what is measured.
CREATE FUNCTION cxt_billing_put_repository_policy(repository text, new_plan text, new_included bigint) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_repository_accounts;
  grace bigint := 0;
  grace_end timestamptz;
BEGIN
  -- A CASE, not ORs of equalities: a NULL plan compared with a name is
  -- NULL, which IF NOT would let through.
  IF new_included IS NULL OR NOT (CASE
       WHEN new_plan IS NULL THEN new_included = 0
       WHEN new_plan = 'free' THEN new_included = 1073741824
       WHEN new_plan = 'basic' THEN new_included = 10737418240
       ELSE false END) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'billing puts no such storage policy on a repository';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM repositories WHERE id = repository) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'no such repository';
  END IF;
  INSERT INTO storage_repository_accounts(repository_id) VALUES (repository) ON CONFLICT DO NOTHING;
  SELECT * INTO a FROM storage_repository_accounts WHERE repository_id = repository FOR UPDATE;
  IF a.plan IS NOT DISTINCT FROM new_plan AND a.included_bytes = new_included THEN
    -- Only the first policy on a measured repository decides whether it
    -- predates the limits; an unmeasured one is decided when it is measured.
    IF a.predates_limits AND a.measured THEN
      UPDATE storage_repository_accounts SET predates_limits = false WHERE repository_id = repository;
    END IF;
    RETURN false;
  END IF;
  -- A repository that held more than Free includes when the limits began may
  -- grow to 10 GiB for 7 days. Until it is measured, what it holds is not
  -- known: cxt_storage_repository_reconcile decides then.
  IF a.measured AND a.predates_limits AND new_plan = 'free' AND a.current_bytes > new_included THEN
    grace := 10737418240 - new_included;
    grace_end := clock_timestamp() + interval '7 days';
  END IF;
  UPDATE storage_repository_accounts
     SET plan = new_plan, included_bytes = new_included, grace_bytes = grace, grace_until = grace_end,
         predates_limits = a.predates_limits AND NOT a.measured, policy_revision = policy_revision + 1, changed_at = clock_timestamp()
   WHERE repository_id = repository;
  INSERT INTO storage_repository_ledger(repository_id, delta_bytes, bytes_after, included_bytes, plan, reason, occurred_at)
  SELECT repository_id, 0, current_bytes, included_bytes, plan, 'policy.billing', changed_at
    FROM storage_repository_accounts WHERE repository_id = repository;
  RETURN true;
END
$$;
REVOKE ALL ON FUNCTION cxt_billing_put_repository_policy(text, text, bigint) FROM PUBLIC;

-- cxt_billing_put_policy (0175) let a policy without a plan but with
-- included bytes through: "new_plan = 'pro'" is NULL for a NULL plan, and so
-- was the whole condition. The same function, its check written as a CASE.
-- Replacing it keeps its owner and the rights 0175.sql gave.
CREATE OR REPLACE FUNCTION cxt_billing_put_policy(ns text, new_plan text, new_included bigint) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a storage_accounts;
BEGIN
  IF new_included IS NULL OR NOT (CASE
       WHEN new_plan IS NULL THEN new_included = 0
       WHEN new_plan = 'pro' THEN new_included = 107374182400
       WHEN new_plan = 'basic' THEN new_included = 10737418240
       ELSE false END) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'billing puts no such storage policy on a space';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM namespaces WHERE id = ns) THEN
    RAISE EXCEPTION USING ERRCODE = '22023', MESSAGE = 'no such space';
  END IF;
  INSERT INTO storage_accounts(namespace_id) VALUES (ns) ON CONFLICT DO NOTHING;
  SELECT * INTO a FROM storage_accounts WHERE namespace_id = ns FOR UPDATE;
  -- A plan the operator provisioned stays.
  IF a.plan IS NOT NULL AND a.plan NOT IN ('free', 'basic', 'pro', 'enterprise_pool') THEN
    RETURN false;
  END IF;
  IF a.plan IS NOT DISTINCT FROM new_plan AND a.included_bytes = new_included AND NOT a.payg
     AND a.max_bytes IS NULL AND a.grace_bytes = 0 AND a.grace_until IS NULL THEN
    RETURN false;
  END IF;
  UPDATE storage_accounts
     SET plan = new_plan, included_bytes = new_included, payg = false, max_bytes = NULL,
         grace_bytes = 0, grace_until = NULL, policy_revision = policy_revision + 1, changed_at = clock_timestamp()
   WHERE namespace_id = ns;
  INSERT INTO storage_usage_ledger(namespace_id, delta_bytes, bytes_after, included_bytes, payg, plan, reason, occurred_at)
  SELECT namespace_id, 0, current_bytes, included_bytes, payg, plan, 'policy.billing', changed_at
    FROM storage_accounts WHERE namespace_id = ns;
  RETURN true;
END
$$;

-- Every space and repository that exists now gets an unmeasured account
-- (one row each, no reading of what they hold); the repositories are marked
-- as predating the limits. The storage worker measures them.
INSERT INTO storage_accounts(namespace_id, measured) SELECT id, false FROM namespaces ON CONFLICT DO NOTHING;
INSERT INTO storage_repository_accounts(repository_id, measured, predates_limits) SELECT id, false, true FROM repositories;
