SET LOCAL lock_timeout='5s';

-- 0202: the orphan chunk cleanup can find the documents of a repository that
-- changed since it listed them, without listing them all again.
--
-- The cleanup lists a repository's documents without locks, then takes the
-- repository lock and checks that no document stored or changed since then
-- names the orphans it is about to delete. Until 0202 that check listed every
-- document of the repository again, under the lock, so it grew with the
-- repository: one of more than about 250,000 documents was never cleaned.
--
-- A document changes in two ways:
--   - its grant (repo_blobs, kind 'doc') is inserted, or updated: a new
--     document, or one deleted and stored again (a blob can be deleted only
--     after every grant of it, so a new incarnation always comes with a new
--     grant);
--   - its object (blobs.bytes) is rewritten in place, which advances
--     blobs.doc_range_source_version.
--
-- Each is stamped with the writing transaction's identifier
-- (pg_current_xact_id(), a 64-bit xid8 that never wraps), not a number from a
-- sequence: transactions commit in another order than they draw numbers, so
-- "greater than the highest number listed" can miss a write that drew a
-- smaller number and committed after the listing. The cleanup instead keeps
-- the snapshot (pg_current_snapshot()) it took before listing, and under the
-- lock reads only the documents whose stamp is not visible in that snapshot:
-- the stamp is at least the snapshot's xmin, and pg_visible_in_snapshot is
-- false. A write visible in the snapshot was seen by every page of the
-- listing, which all run later.
--
-- repo_blobs.change_xid is NULL in every row that exists when 0202 is applied
-- and is not filled: such a row was written before any listing a 0202 server
-- takes, which therefore sees it. The column has no default, so adding it is a
-- catalog change only and rewrites nothing. The trigger stamps every row
-- inserted or updated from now on, whatever its kind.
--
-- blob_rewrites holds, for each blob whose bytes were rewritten in place, the
-- last transaction that did it; a trigger on blobs keeps it. A rewrite to
-- empty bytes is not recorded: an empty object names no chunk, and that is
-- what a body moved to the object store (0197) is left with. Its rows go with
-- their blob through the foreign key. The rewrites that matter are those of
-- PutDoc storing a document again whose object is in an older representation:
-- a whole body becomes a manifest that names chunks.
--
-- Locks and duration: ADD COLUMN and the triggers take short ACCESS EXCLUSIVE
-- locks on repo_blobs and blobs, bounded by lock_timeout. The index on
-- repo_blobs is partial on change_xid IS NOT NULL, so it holds no row of
-- today's table, but building it reads the whole table once under a SHARE
-- lock: writes to repo_blobs wait for it, reads do not. Apply it in the
-- maintenance window with the services stopped. On PostgreSQL 16 the index
-- took 0.25 s for 3 million repo_blobs rows already in memory; a table read
-- from disk adds the time of one sequential read of repo_blobs. No row is
-- written, and blob_rewrites starts empty.

ALTER TABLE repo_blobs ADD COLUMN change_xid xid8;

CREATE FUNCTION cxt_stamp_repo_blob_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  NEW.change_xid := pg_current_xact_id();
  RETURN NEW;
END;
$$;

CREATE TRIGGER stamp_repo_blob_change
  BEFORE INSERT OR UPDATE ON repo_blobs
  FOR EACH ROW EXECUTE FUNCTION cxt_stamp_repo_blob_change();

CREATE INDEX repo_blobs_doc_change_idx ON repo_blobs (repo_id, change_xid)
  WHERE kind = 'doc' AND change_xid IS NOT NULL;

CREATE TABLE blob_rewrites (
  hash text PRIMARY KEY REFERENCES blobs (hash) ON DELETE CASCADE,
  change_xid xid8 NOT NULL
);

CREATE INDEX blob_rewrites_change_idx ON blob_rewrites (change_xid);

-- The trigger writes blob_rewrites with the rights of the account that applies
-- this migration (SECURITY DEFINER, with a fixed search_path), so that no
-- runtime account needs, or gets, the right to write it: a rewrite of a blob
-- never fails for want of it. The runtime accounts only read the table
-- (schemas/db/runtime_rights/0202.sql).
CREATE FUNCTION cxt_record_blob_rewrite() RETURNS trigger LANGUAGE plpgsql
SECURITY DEFINER SET search_path = pg_catalog, public AS $$
BEGIN
  INSERT INTO public.blob_rewrites (hash, change_xid) VALUES (NEW.hash, pg_current_xact_id())
  ON CONFLICT (hash) DO UPDATE SET change_xid = EXCLUDED.change_xid;
  RETURN NULL;
END;
$$;

CREATE TRIGGER record_blob_rewrite
  AFTER UPDATE OF bytes ON blobs
  FOR EACH ROW WHEN (octet_length(NEW.bytes) > 0)
  EXECUTE FUNCTION cxt_record_blob_rewrite();
