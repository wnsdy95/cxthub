SET LOCAL lock_timeout='5s';

-- 0204: a public repository leaves its space's shared storage sum.
--
-- A public repository is free with no storage limit (owner's decision of
-- 2026-12-13); #735 took its own limit away. A space's account
-- (storage_accounts) still counted what it holds, so on Pro a public
-- repository used the space's shared 10 GiB a seat. From here a space's
-- account counts only the repositories that are not public: the view of
-- what a space holds, the function that counts one object of a space, and
-- the trigger of session reports and notes leave public repositories out.
-- An object that a public and a private repository of one space both hold
-- still counts once, for the private one. A repository's own account
-- (storage_repository_accounts) is unchanged: it counts what it holds,
-- public or not.
--
-- A repository made public or private changes its space's sum in the same
-- transaction (meter_repository_visibility), with one summary row in the
-- space's ledger ('visibility.changed'). It is written as a reconciliation,
-- so the space's limit never refuses it: a repository made private is never
-- kept public for storage (the GitHub sync must be able to follow GitHub).
-- A space past its limit after it takes no upload that grows it until it
-- holds less, as before.
--
-- Last, every measured space with a public repository is counted again once
-- here, with the same summary row. A space not measured yet is counted by
-- its first measurement. Rights: nothing new is granted. The new function
-- is executable by every account, as cxt_storage_move is, and it writes
-- what that function writes.

-- 0197's view, without public repositories.
CREATE OR REPLACE VIEW storage_source_objects AS
 SELECT d.namespace_id, 'blob:'||b.hash AS object_key, coalesce(m.stored_bytes, octet_length(b.bytes))::bigint AS bytes
 FROM (SELECT DISTINCT w.owner_namespace_id AS namespace_id, rb.hash
 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash)) d
 JOIN blobs b ON b.hash=d.hash
 LEFT JOIN blob_remote_bodies m ON m.hash=b.hash
 UNION ALL
 SELECT w.owner_namespace_id,'secrets:'||s.repo_id,octet_length(s.data::text)::bigint
 FROM repo_secrets s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'
 UNION ALL
 SELECT w.owner_namespace_id,'defaults:'||s.repo_id||':'||s.kind,octet_length(s.data::text)::bigint
 FROM repo_settings s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'
 UNION ALL
 SELECT w.owner_namespace_id,'session:'||s.repo_id||':'||s.provider||':'||s.session_id,octet_length(s.body::text)::bigint
 FROM anchored_sessions s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public'
 UNION ALL
 SELECT w.owner_namespace_id,'note:'||s.repo_id||':'||s.id,octet_length(s.body::text)::bigint
 FROM anchored_notes s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL AND w.visibility IS DISTINCT FROM 'public';

-- 0197's function, without public repositories.
CREATE OR REPLACE FUNCTION cxt_storage_refresh_key(ns text, obj text, why text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE size bigint;
BEGIN
 IF ns IS NULL THEN RETURN; END IF;
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 PERFORM 1 FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 IF obj LIKE 'blob:%' THEN
 SELECT coalesce((SELECT m.stored_bytes FROM blob_remote_bodies m WHERE m.hash=b.hash), octet_length(b.bytes)) INTO size
 FROM blobs b WHERE b.hash=substr(obj,6) AND EXISTS (SELECT 1 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id WHERE rb.hash=b.hash AND w.owner_namespace_id=ns
   AND w.visibility IS DISTINCT FROM 'public'
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash));
 ELSIF obj LIKE 'defaults:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_settings s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE s.repo_id=substr(obj,10,71) AND s.kind=split_part(obj,':',4) AND w.owner_namespace_id=ns
   AND w.visibility IS DISTINCT FROM 'public';
 ELSE SELECT octet_length(s.data::text) INTO size FROM repo_secrets s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE s.repo_id=substr(obj,9) AND w.owner_namespace_id=ns
   AND w.visibility IS DISTINCT FROM 'public';
 END IF;
 size:=coalesce(size,0);
 -- Re-encoding an already owned immutable object must not disable reads.
 PERFORM cxt_storage_apply(ns,obj,size,why,why='payload.representation');
END $$;

-- 0179's function: a report or note of a public repository counts nothing
-- in its space (only in its repository's account).
CREATE OR REPLACE FUNCTION cxt_storage_document_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text; rid text; obj text; size bigint; why text; open boolean;
BEGIN
 rid:=CASE WHEN TG_OP='DELETE' THEN OLD.repo_id ELSE NEW.repo_id END;
 SELECT w.owner_namespace_id, w.id, w.visibility='public' INTO ns, repository, open FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=rid FOR SHARE OF r,w;
 IF TG_TABLE_NAME='anchored_sessions' THEN
 obj:='session:'||rid||':'||CASE WHEN TG_OP='DELETE' THEN OLD.provider||':'||OLD.session_id ELSE NEW.provider||':'||NEW.session_id END;
 ELSE
 obj:='note:'||rid||':'||CASE WHEN TG_OP='DELETE' THEN OLD.id ELSE NEW.id END;
 END IF;
 size:=CASE WHEN TG_OP='DELETE' THEN 0 ELSE octet_length(NEW.body::text) END;
 why:='payload.'||lower(TG_OP);
 IF ns IS NOT NULL THEN PERFORM cxt_storage_apply(ns,obj,CASE WHEN open THEN 0 ELSE size END,why); END IF;
 IF repository IS NOT NULL THEN PERFORM cxt_storage_repository_apply(repository,obj,size,why); END IF;
 RETURN NULL;
END $$;

-- 0185's cxt_storage_move, with the ledger reason and whether the write is a
-- reconciliation (which the space's limit does not refuse) given: one
-- summary row for everything that changed, not one row for each object.
CREATE FUNCTION cxt_storage_recount(ns text, subject text, why text, corrective boolean) RETURNS void LANGUAGE plpgsql AS $$
DECLARE a storage_accounts; actual bigint; stamp timestamptz; total bigint; changed bigint;
 gone text[]; added text[]; added_bytes bigint[]; resized text[]; resized_bytes bigint[]; i int;
BEGIN
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 SELECT * INTO a FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 IF NOT a.measured THEN
 PERFORM cxt_storage_reconcile(ns,true);
 RETURN;
 END IF;
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 SELECT count(*),coalesce(sum(d.delta),0),
 coalesce(array_agg(d.key) FILTER (WHERE d.bytes=0),'{}'),
 coalesce(array_agg(d.key) FILTER (WHERE d.held=0 AND d.bytes<>0),'{}'),
 coalesce(array_agg(d.bytes) FILTER (WHERE d.held=0 AND d.bytes<>0),'{}'),
 coalesce(array_agg(d.key) FILTER (WHERE d.held<>0 AND d.bytes<>0),'{}'),
 coalesce(array_agg(d.bytes) FILTER (WHERE d.held<>0 AND d.bytes<>0),'{}')
 INTO changed,total,gone,added,added_bytes,resized,resized_bytes
 FROM (SELECT coalesce(src.object_key,old.object_key) AS key,coalesce(src.bytes,0) AS bytes,
 coalesce(old.bytes,0) AS held,coalesce(src.bytes,0)-coalesce(old.bytes,0) AS delta
 FROM (SELECT object_key,bytes FROM storage_source_objects WHERE namespace_id=ns) src
 FULL JOIN (SELECT object_key,bytes FROM storage_usage_objects WHERE namespace_id=ns) old USING(object_key)
 WHERE coalesce(src.bytes,0)<>coalesce(old.bytes,0)) d;
 IF changed>0 THEN
 IF cardinality(gone)>0 THEN
 DELETE FROM storage_usage_objects WHERE namespace_id=ns AND object_key=ANY(gone);
 END IF;
 IF cardinality(added)>0 THEN
 INSERT INTO storage_usage_objects(namespace_id,object_key,bytes)
 SELECT ns,u.key,u.bytes FROM unnest(added,added_bytes) AS u(key,bytes) ORDER BY u.key;
 END IF;
 FOR i IN 1..coalesce(cardinality(resized),0) LOOP
 UPDATE storage_usage_objects SET bytes=resized_bytes[i] WHERE namespace_id=ns AND object_key=resized[i];
 END LOOP;
 INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,object_key,occurred_at)
 VALUES(ns,total,a.current_bytes+total,a.included_bytes,a.payg,a.plan,why,subject||';objects='||changed,stamp);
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
END $$;

-- 0185's function, unchanged in what it does.
CREATE OR REPLACE FUNCTION cxt_storage_move(ns text, subject text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM cxt_storage_recount(ns,subject,'ownership.changed',false);
END $$;

-- A repository made public or private: its space counts it again. A
-- repository that also moves to another space in the same update is counted
-- by meter_workspace_owner, which counts both spaces.
CREATE FUNCTION cxt_storage_visibility_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM cxt_storage_recount(NEW.owner_namespace_id,'repository:'||NEW.id,'visibility.changed',true);
 RETURN NULL;
END $$;
CREATE TRIGGER meter_repository_visibility AFTER UPDATE OF visibility ON repositories FOR EACH ROW
 WHEN ((OLD.visibility = 'public') IS DISTINCT FROM (NEW.visibility = 'public')
   AND OLD.owner_namespace_id IS NOT DISTINCT FROM NEW.owner_namespace_id AND NEW.owner_namespace_id IS NOT NULL)
 EXECUTE FUNCTION cxt_storage_visibility_change();

-- Every measured space with a public repository, counted again once.
DO $recount$
DECLARE ns text;
BEGIN
 FOR ns IN SELECT a.namespace_id FROM storage_accounts a
   WHERE a.measured AND EXISTS (SELECT 1 FROM repositories w WHERE w.owner_namespace_id=a.namespace_id AND w.visibility='public')
   ORDER BY a.namespace_id LOOP
 PERFORM cxt_storage_recount(ns,'migration:0204','visibility.changed',true);
 END LOOP;
END
$recount$;
