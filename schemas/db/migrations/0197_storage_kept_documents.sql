SET LOCAL lock_timeout='5s';

-- 0197: the conversation documents that only kept replaced reports name no
-- longer count toward storage (the owner's decision of 2026-12-06).
--
-- A report that drops records keeps the report it replaces (0184), and every
-- document that report names stays held until the repository's retention
-- period ends or the session is removed. That is the server's safety net, not
-- something the user chose, so what only it holds is not counted: neither
-- such a document nor the chunks only it names. A document that a stored
-- report also names counts, as before.
--
-- storage_kept_blobs lists, per context repository, the documents and chunks
-- held only for kept reports. The server fills it in the repository's
-- transaction when a report replaces another and keeps it, and empties it of
-- what a stored report names again (store.SettleKeptStorage); the maintenance
-- settles the reports kept before this migration, a few sessions a minute. A
-- row goes with the repo_blobs row it names (the foreign key), so a document
-- or chunk deleted later leaves no row behind.
--
-- Counting: the views the reconciliations read and the functions that count
-- one object again leave out a blob that a repository holds only through
-- rows listed here; another repository of the same space that holds the blob
-- without such a row still counts it, once, as before. A row added or
-- removed counts the blob again at once (meter_storage_kept_blobs). Nothing
-- else changes: session reports, notes, secrets and settings count as they
-- did.
--
-- anchored_session_replaced_reports.storage_settled says whether a kept
-- report's documents have been looked at; every report kept before this
-- migration starts false, and the maintenance finds them by the partial
-- index.
--
-- Locks: the foreign key takes a SHARE ROW EXCLUSIVE lock on repo_blobs (its
-- writes wait; reads do not) and checks nothing, as the new table is empty.
-- Adding a column with a constant default rewrites no row but takes the
-- ACCESS EXCLUSIVE lock of anchored_session_replaced_reports until commit;
-- the index reads that table once. CREATE OR REPLACE VIEW takes the view's
-- ACCESS EXCLUSIVE lock. Each wait is bounded by lock_timeout.
CREATE TABLE storage_kept_blobs (
    repo_id TEXT NOT NULL,
    kind    TEXT NOT NULL CHECK (kind IN ('doc', 'chunk')),
    hash    TEXT NOT NULL,
    PRIMARY KEY (repo_id, kind, hash),
    FOREIGN KEY (repo_id, kind, hash) REFERENCES repo_blobs (repo_id, kind, hash) ON DELETE CASCADE
);

ALTER TABLE anchored_session_replaced_reports ADD COLUMN storage_settled BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX anchored_session_replaced_reports_unsettled ON anchored_session_replaced_reports (repo_id, provider, session_id)
    WHERE NOT storage_settled;

-- 0185's views, with the blob parts leaving out what a repository holds only
-- for kept reports.
CREATE OR REPLACE VIEW storage_source_objects AS
 SELECT d.namespace_id, 'blob:'||b.hash AS object_key, octet_length(b.bytes)::bigint AS bytes
 FROM (SELECT DISTINCT w.owner_namespace_id AS namespace_id, rb.hash
 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash)) d
 JOIN blobs b ON b.hash=d.hash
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

CREATE OR REPLACE VIEW storage_repository_source_objects AS
 SELECT d.repository_id, 'blob:'||b.hash AS object_key, octet_length(b.bytes)::bigint AS bytes
 FROM (SELECT DISTINCT r.repository_id, rb.hash
 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id
 WHERE r.repository_id IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash)) d
 JOIN blobs b ON b.hash=d.hash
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

-- 0171's cxt_storage_refresh_key and 0179's cxt_storage_repository_refresh_key,
-- with the same condition on a blob.
CREATE OR REPLACE FUNCTION cxt_storage_refresh_key(ns text, obj text, why text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE size bigint;
BEGIN
 IF ns IS NULL THEN RETURN; END IF;
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 PERFORM 1 FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 IF obj LIKE 'blob:%' THEN
 SELECT octet_length(b.bytes) INTO size FROM blobs b WHERE b.hash=substr(obj,6) AND EXISTS (SELECT 1 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id WHERE rb.hash=b.hash AND w.owner_namespace_id=ns
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash));
 ELSIF obj LIKE 'defaults:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_settings s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE s.repo_id=substr(obj,10,71) AND s.kind=split_part(obj,':',4) AND w.owner_namespace_id=ns;
 ELSE SELECT octet_length(s.data::text) INTO size FROM repo_secrets s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE s.repo_id=substr(obj,9) AND w.owner_namespace_id=ns;
 END IF;
 size:=coalesce(size,0);
 -- Re-encoding an already owned immutable object must not disable reads.
 PERFORM cxt_storage_apply(ns,obj,size,why,why='payload.representation');
END $$;

CREATE OR REPLACE FUNCTION cxt_storage_repository_refresh_key(repository text, obj text, why text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE size bigint;
BEGIN
 IF repository IS NULL THEN RETURN; END IF;
 INSERT INTO storage_repository_accounts(repository_id) VALUES(repository) ON CONFLICT DO NOTHING;
 PERFORM 1 FROM storage_repository_accounts WHERE repository_id=repository FOR UPDATE;
 IF obj LIKE 'blob:%' THEN
 SELECT octet_length(b.bytes) INTO size FROM blobs b WHERE b.hash=substr(obj,6) AND EXISTS (SELECT 1 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id WHERE rb.hash=b.hash AND r.repository_id=repository
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash));
 ELSIF obj LIKE 'defaults:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_settings s JOIN repos r ON r.id=s.repo_id WHERE s.repo_id=substr(obj,10,71) AND s.kind=split_part(obj,':',4) AND r.repository_id=repository;
 ELSIF obj LIKE 'secrets:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_secrets s JOIN repos r ON r.id=s.repo_id WHERE s.repo_id=substr(obj,9) AND r.repository_id=repository;
 ELSE RETURN;
 END IF;
 PERFORM cxt_storage_repository_apply(repository,obj,coalesce(size,0),why,why='payload.representation');
END $$;

-- A row added or removed counts its blob again in the space's account, then
-- the repository's (the order of cxt_storage_payload_change).
CREATE FUNCTION cxt_storage_kept_blob_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text; rid text; obj text; why text;
BEGIN
 rid:=CASE WHEN TG_OP='DELETE' THEN OLD.repo_id ELSE NEW.repo_id END;
 obj:='blob:'||CASE WHEN TG_OP='DELETE' THEN OLD.hash ELSE NEW.hash END;
 why:=CASE WHEN TG_OP='DELETE' THEN 'payload.unkept' ELSE 'payload.kept' END;
 SELECT w.owner_namespace_id, w.id INTO ns, repository FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=rid FOR SHARE OF r,w;
 PERFORM cxt_storage_refresh_key(ns,obj,why);
 PERFORM cxt_storage_repository_refresh_key(repository,obj,why);
 RETURN NULL;
END $$;
CREATE TRIGGER meter_storage_kept_blobs AFTER INSERT OR DELETE ON storage_kept_blobs FOR EACH ROW EXECUTE FUNCTION cxt_storage_kept_blob_change();
