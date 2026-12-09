SET LOCAL lock_timeout='5s';

-- 0197: the stored bodies of cold conversation chunks can be kept in the S3
-- bucket of CXT_DOCUMENT_STORAGE=s3 instead of in their blobs row.
--
-- blob_remote_bodies lists the bodies kept in the bucket. A listed body keeps
-- its blobs row, which stays the authority for the hash: the repo_blobs
-- grants, the locks and the ownership checks are the ones of today. Only its
-- bytes are emptied (''), in the transaction that inserts the row here, after
-- the body was written to the bucket under the key
-- "<prefix>/<layout>/<first two hex digits>/<64 hex digits>". stored_bytes
-- and stored_sha256 are the length and SHA-256 of the stored bytes (the zstd
-- frame the blobs row held); a read checks them, and the content hash, before
-- returning a body. Only a body that every grant names as a chunk is moved
-- (cxt-admin document-move and the mover of the worker); manifests, memory,
-- session reports and the indexes stay in PostgreSQL.
--
-- Accounting: a moved body counts as before. The storage views and the
-- functions that count one blob again read coalesce(stored_bytes,
-- octet_length(bytes)), so emptying the bytes of a listed body changes no
-- account and writes no ledger row. The row is inserted before the bytes are
-- emptied, in the same transaction.
--
-- Deletion: the row goes with its blobs row (the foreign key). Removing a row
-- queues the key in blob_remote_deletions, and the worker deletes the object
-- later, under the body's advisory lock, unless the body was moved again in
-- the meantime. The bucket keeps a deleted object as a noncurrent version
-- for its lifecycle period; the server never deletes a version.
--
-- Emptying the bytes advances the body's doc_range_source_version, as any
-- update of a blobs row does (0095): a derived range that names the chunk is
-- built again from the moved body when it is next needed. A write that puts
-- bytes back into a listed body (none of today's does for a chunk) removes
-- its row, and the object is queued for deletion.
--
-- Locks: the foreign key takes a SHARE ROW EXCLUSIVE lock on blobs (its
-- writes wait; reads do not) and checks nothing, as the new table is empty.
-- CREATE OR REPLACE VIEW takes the view's ACCESS EXCLUSIVE lock; replacing a
-- function and creating a trigger on blobs take short locks. Each wait is
-- bounded by lock_timeout.
CREATE TABLE blob_remote_bodies (
    hash          TEXT PRIMARY KEY REFERENCES blobs (hash) ON DELETE CASCADE,
    layout        TEXT NOT NULL CHECK (layout = 'v1/chunk'),
    stored_bytes  BIGINT NOT NULL CHECK (stored_bytes > 0),
    stored_sha256 BYTEA NOT NULL CHECK (octet_length(stored_sha256) = 32),
    moved_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE blob_remote_deletions (
    hash            TEXT PRIMARY KEY,
    layout          TEXT NOT NULL CHECK (layout = 'v1/chunk'),
    queued_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    attempts        INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX blob_remote_deletions_due ON blob_remote_deletions (next_attempt_at);

CREATE FUNCTION cxt_queue_blob_remote_deletion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO blob_remote_deletions(hash,layout) VALUES(OLD.hash,OLD.layout)
 ON CONFLICT (hash) DO UPDATE SET queued_at=now(), next_attempt_at=now(), attempts=0, last_error='';
 RETURN NULL;
END $$;
CREATE TRIGGER queue_blob_remote_deletion AFTER DELETE ON blob_remote_bodies FOR EACH ROW EXECUTE FUNCTION cxt_queue_blob_remote_deletion();

-- A listed body whose bytes are written again is kept in PostgreSQL from then
-- on. The trigger's name sorts before meter_blob_reencoding, so the account
-- is counted again with the row gone.
CREATE FUNCTION cxt_keep_blob_remote_body() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF octet_length(NEW.bytes) > 0 THEN
  DELETE FROM blob_remote_bodies WHERE hash=NEW.hash;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER keep_blob_remote_body AFTER UPDATE OF bytes ON blobs FOR EACH ROW
 WHEN (octet_length(OLD.bytes) = 0) EXECUTE FUNCTION cxt_keep_blob_remote_body();

-- 0195's views and counting functions, with a blob's size read as
-- coalesce(stored_bytes, octet_length(bytes)).
CREATE OR REPLACE VIEW storage_source_objects AS
 SELECT d.namespace_id, 'blob:'||b.hash AS object_key, coalesce(m.stored_bytes, octet_length(b.bytes))::bigint AS bytes
 FROM (SELECT DISTINCT w.owner_namespace_id AS namespace_id, rb.hash
 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash)) d
 JOIN blobs b ON b.hash=d.hash
 LEFT JOIN blob_remote_bodies m ON m.hash=b.hash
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
 SELECT d.repository_id, 'blob:'||b.hash AS object_key, coalesce(m.stored_bytes, octet_length(b.bytes))::bigint AS bytes
 FROM (SELECT DISTINCT r.repository_id, rb.hash
 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id
 WHERE r.repository_id IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash)) d
 JOIN blobs b ON b.hash=d.hash
 LEFT JOIN blob_remote_bodies m ON m.hash=b.hash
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

CREATE OR REPLACE FUNCTION cxt_storage_refresh_key(ns text, obj text, why text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE size bigint;
BEGIN
 IF ns IS NULL THEN RETURN; END IF;
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 PERFORM 1 FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 IF obj LIKE 'blob:%' THEN
 SELECT coalesce((SELECT m.stored_bytes FROM blob_remote_bodies m WHERE m.hash=b.hash), octet_length(b.bytes)) INTO size
 FROM blobs b WHERE b.hash=substr(obj,6) AND EXISTS (SELECT 1 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id WHERE rb.hash=b.hash AND w.owner_namespace_id=ns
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
 SELECT coalesce((SELECT m.stored_bytes FROM blob_remote_bodies m WHERE m.hash=b.hash), octet_length(b.bytes)) INTO size
 FROM blobs b WHERE b.hash=substr(obj,6) AND EXISTS (SELECT 1 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id WHERE rb.hash=b.hash AND r.repository_id=repository
   AND NOT EXISTS (SELECT 1 FROM storage_kept_blobs k WHERE k.repo_id=rb.repo_id AND k.kind=rb.kind AND k.hash=rb.hash));
 ELSIF obj LIKE 'defaults:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_settings s JOIN repos r ON r.id=s.repo_id WHERE s.repo_id=substr(obj,10,71) AND s.kind=split_part(obj,':',4) AND r.repository_id=repository;
 ELSIF obj LIKE 'secrets:%' THEN
 SELECT octet_length(s.data::text) INTO size FROM repo_secrets s JOIN repos r ON r.id=s.repo_id WHERE s.repo_id=substr(obj,9) AND r.repository_id=repository;
 ELSE RETURN;
 END IF;
 PERFORM cxt_storage_repository_apply(repository,obj,coalesce(size,0),why,why='payload.representation');
END $$;
