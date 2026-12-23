SET LOCAL lock_timeout='5s';

-- 0210: an index of the words of current conversations, for the session
-- search.
--
-- A search finds every message that holds a query anywhere in it. Until 0210
-- it read the newest texts and asked the trigram index of
-- doc_search_events_v2 for the rest, which is as large as the texts and does
-- not say which repository or session a text belongs to. A pack holds the
-- words of the current conversation documents of one repository instead, each
-- once, with the messages that have it, and who spoke in each message and
-- when. It is a seventh of the size of the texts, and the server reads all it
-- needs of it for a query in a few rows.
--
-- The packs only propose. What a reader is shown is still decided on the
-- stored report when the search runs, and the text shown is read from the
-- document the repository holds, so a pack that is out of date or missing
-- changes how long a search takes and never what a reader may see. A document
-- that no pack holds yet is searched as before.
--
-- search_packs holds one row per pack, which is never updated: docs names the
-- documents (32 bytes of hash, the number of events), words the list of words
-- and starts where each 32 of them begin. search_pack_groups holds the lists
-- of messages (kind 1, 32 words each) and the marks (kind 2, 256 messages
-- each) of a pack. search_repositories holds, for each repository, the
-- revision of the repository the packs were last brought up to, when to look
-- again although nothing changed (again_at), and the session reports as a
-- search reads them, so that a server that has just started does not read
-- each report.
-- Nothing in them is not also in other tables: they may be emptied at any
-- time, and are filled again.
--
-- The API fills them in the background, a bounded piece at a time, for what
-- is stored already and after each upload. Uploads do not touch them.
--
-- The rows go with their repository (repos) through the foreign keys, and
-- also as soon as its repository is deleted, although it may be restored:
-- a trigger on repositories.deleted_at deletes them in the same transaction.
-- After a restore they are filled again.
--
-- The bodies are compact and are stored without compression, which would
-- cost each search more than it saves (STORAGE EXTERNAL).
--
-- Locks: three new tables and one trigger on repositories, a short SHARE ROW
-- EXCLUSIVE lock. No row is read or written.

CREATE TABLE search_packs (
    pack    BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    events  INTEGER NOT NULL CHECK (events > 0),
    docs    BYTEA NOT NULL,
    words   BYTEA NOT NULL,
    starts  BYTEA NOT NULL,
    made_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX search_packs_repo ON search_packs (repo_id);
ALTER TABLE search_packs
    ALTER COLUMN docs SET STORAGE EXTERNAL,
    ALTER COLUMN words SET STORAGE EXTERNAL,
    ALTER COLUMN starts SET STORAGE EXTERNAL;

CREATE TABLE search_pack_groups (
    pack  BIGINT NOT NULL REFERENCES search_packs(pack) ON DELETE CASCADE,
    kind  SMALLINT NOT NULL CHECK (kind IN (1, 2)),
    place INTEGER NOT NULL CHECK (place >= 0),
    body  BYTEA NOT NULL,
    PRIMARY KEY (pack, kind, place)
);
ALTER TABLE search_pack_groups ALTER COLUMN body SET STORAGE EXTERNAL;

CREATE TABLE search_repositories (
    repo_id    TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE,
    graph      BIGINT NOT NULL,
    pending    BIGINT NOT NULL,
    evidence   BIGINT NOT NULL,
    checked_at TIMESTAMPTZ NOT NULL,
    again_at   TIMESTAMPTZ,
    reports    BYTEA,
    reports_at TIMESTAMPTZ,
    -- The database server the marks in reports are of
    -- (pg_control_system()): they name row versions, which mean nothing in a
    -- database restored from a dump.
    reports_of BIGINT,
    CHECK ((reports IS NULL) = (reports_at IS NULL) AND (reports IS NULL) = (reports_of IS NULL))
);
ALTER TABLE search_repositories ALTER COLUMN reports SET STORAGE EXTERNAL;

-- The rights of the account that deletes a repository do not matter here: the
-- function runs with those of the account that applied the migration.
CREATE FUNCTION cxt_drop_search_of_deleted_repository() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  DELETE FROM search_packs WHERE repo_id IN (SELECT id FROM repos WHERE repository_id = NEW.id);
  DELETE FROM search_repositories WHERE repo_id IN (SELECT id FROM repos WHERE repository_id = NEW.id);
  RETURN NULL;
END
$$;
REVOKE ALL ON FUNCTION cxt_drop_search_of_deleted_repository() FROM PUBLIC;

CREATE TRIGGER drop_search_of_deleted_repository
    AFTER UPDATE OF deleted_at ON repositories
    FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
    EXECUTE FUNCTION cxt_drop_search_of_deleted_repository();
