SET LOCAL lock_timeout='5s';

-- 0189: storage counts session summaries and kept replaced reports.
--
-- Since 0179 a space's account (storage_accounts, for Pro) and a
-- repository's account (storage_repository_accounts, for Free and Basic)
-- count the conversation documents (blob keys), secrets, settings, session
-- reports (anchored_sessions) and notes (anchored_notes). Two kinds of what
-- users upload were left out:
--
-- - The summary a CLI writes of a session at each commit
--   (anchored_session_summaries, 0166). It is kept apart from the report so
--   that the report stays small, and it goes with its session.
-- - A session report that a report dropping records replaced, which the
--   server keeps (anchored_session_replaced_reports, 0184) until the
--   repository's retention period ends or the session is removed. The
--   documents it names already count (they stay in repo_blobs); its own body
--   did not.
--
-- Both now count in both accounts, by the size of the stored body as text,
-- as session reports and notes do (octet_length(body::text)), under the keys
-- 'summary:<repo>:<provider>:<session>:<commit>' and
-- 'kept:<repo>:<provider>:<session>:<revision>'. What the server derives (the
-- usage counters of anchored_session_usage, which sessions are open, the Git
-- host's records, read indexes) and what it holds only while it works (the
-- finalization queue) still do not count.
--
-- How: the two views that list what a space and a repository hold
-- (storage_source_objects, storage_repository_source_objects, 0185) get one
-- part for each table, and the trigger function of session reports and notes
-- (cxt_storage_document_change, 0179) names the two tables' keys and is put
-- on them. An insert, an update of the body and a delete each change both
-- accounts in the writer's transaction, as an upload of a report does, and
-- the quota check (0044, 0179) refuses at commit a write that takes an
-- account past its limit (402 storage_limit). A summary or a kept report
-- deleted with its session (the foreign keys' cascade) leaves both accounts.
--
-- What is already stored is counted by each account's next reconciliation,
-- not by this migration: the storage worker reconciles every space and its
-- repositories once a day (cxt_storage_reconcile and
-- cxt_storage_repository_reconcile, which read the two views), and
-- POST /api/v1/me/storage/reconcile and
-- POST /api/v1/namespaces/{id}/storage/reconcile do it at once. Such a
-- reconciliation is corrective: it never refuses, so an account it takes
-- past its limit takes no growing upload afterwards until it holds less.
-- Until then a summary or kept report stored before this migration counts
-- from its first update; one deleted before it was counted changes nothing.
--
-- A space's reconciliation reads each part of storage_source_objects by the
-- space's repositories, and nothing indexed repositories by space: every
-- part that starts from a table of session data scanned all of repositories
-- (about 10 ms each with 200,000 repositories), and two more parts would
-- have made a daily reconciliation of a space about three times as slow.
-- repositories_owner_namespace indexes them; with it a space's
-- reconciliation reads only its own repositories (about 1 ms instead of
-- 15 ms with 200,000 repositories, before as after this migration). Billing's
-- and the storage worker's lookups of a space's repositories use it too.
--
-- It changes no row and adds no table. Locks: CREATE INDEX takes a SHARE lock
-- on repositories while it reads the table once (writes to repositories
-- wait; reads do not), CREATE OR REPLACE VIEW an ACCESS EXCLUSIVE lock on
-- each of the two views, and CREATE TRIGGER a SHARE ROW EXCLUSIVE lock on
-- each of the two tables, until the migration commits. lock_timeout makes
-- it fail, changing nothing, rather than queue behind a long reader. The
-- trigger function and the views run as before, with the rights the
-- server's accounts already have (no rights step).
CREATE INDEX repositories_owner_namespace ON repositories (owner_namespace_id) WHERE owner_namespace_id IS NOT NULL;

CREATE OR REPLACE VIEW storage_source_objects AS
 SELECT d.namespace_id, 'blob:'||b.hash AS object_key, octet_length(b.bytes)::bigint AS bytes
 FROM (SELECT DISTINCT w.owner_namespace_id AS namespace_id, rb.hash
 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id JOIN repositories w ON w.id=r.repository_id
 WHERE w.owner_namespace_id IS NOT NULL) d JOIN blobs b ON b.hash=d.hash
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
 FROM anchored_notes s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL
 UNION ALL
 SELECT w.owner_namespace_id,'summary:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.commit_sha,octet_length(s.body::text)::bigint
 FROM anchored_session_summaries s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL
 UNION ALL
 SELECT w.owner_namespace_id,'kept:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.revision,octet_length(s.body::text)::bigint
 FROM anchored_session_replaced_reports s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL;

CREATE OR REPLACE VIEW storage_repository_source_objects AS
 SELECT d.repository_id, 'blob:'||b.hash AS object_key, octet_length(b.bytes)::bigint AS bytes
 FROM (SELECT DISTINCT r.repository_id, rb.hash
 FROM repo_blobs rb JOIN repos r ON r.id=rb.repo_id
 WHERE r.repository_id IS NOT NULL) d JOIN blobs b ON b.hash=d.hash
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
 FROM anchored_notes s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL
 UNION ALL
 SELECT r.repository_id,'summary:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.commit_sha,octet_length(s.body::text)::bigint
 FROM anchored_session_summaries s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL
 UNION ALL
 SELECT r.repository_id,'kept:'||s.repo_id||':'||s.provider||':'||s.session_id||':'||s.revision,octet_length(s.body::text)::bigint
 FROM anchored_session_replaced_reports s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL;

-- 0179's function, with the keys of summaries and kept reports. Each row
-- belongs to one context repository; its size is the stored body.
CREATE OR REPLACE FUNCTION cxt_storage_document_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text; rid text; obj text; size bigint; why text; row_data record;
BEGIN
 IF TG_OP='DELETE' THEN row_data:=OLD; ELSE row_data:=NEW; END IF;
 rid:=row_data.repo_id;
 SELECT w.owner_namespace_id, w.id INTO ns, repository FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=rid FOR SHARE OF r,w;
 IF TG_TABLE_NAME='anchored_sessions' THEN
 obj:='session:'||rid||':'||row_data.provider||':'||row_data.session_id;
 ELSIF TG_TABLE_NAME='anchored_session_summaries' THEN
 obj:='summary:'||rid||':'||row_data.provider||':'||row_data.session_id||':'||row_data.commit_sha;
 ELSIF TG_TABLE_NAME='anchored_session_replaced_reports' THEN
 obj:='kept:'||rid||':'||row_data.provider||':'||row_data.session_id||':'||row_data.revision;
 ELSE
 obj:='note:'||rid||':'||row_data.id;
 END IF;
 size:=CASE WHEN TG_OP='DELETE' THEN 0 ELSE octet_length(NEW.body::text) END;
 why:='payload.'||lower(TG_OP);
 IF ns IS NOT NULL THEN PERFORM cxt_storage_apply(ns,obj,size,why); END IF;
 IF repository IS NOT NULL THEN PERFORM cxt_storage_repository_apply(repository,obj,size,why); END IF;
 RETURN NULL;
END $$;

CREATE TRIGGER meter_anchored_session_summaries AFTER INSERT OR UPDATE OF body OR DELETE ON anchored_session_summaries
 FOR EACH ROW EXECUTE FUNCTION cxt_storage_document_change();
CREATE TRIGGER meter_anchored_session_replaced_reports AFTER INSERT OR UPDATE OF body OR DELETE ON anchored_session_replaced_reports
 FOR EACH ROW EXECUTE FUNCTION cxt_storage_document_change();
