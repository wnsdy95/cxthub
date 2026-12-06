-- 0189: drop the v2 read index.
--
-- THIS MIGRATION DESTROYS DATA. What goes: doc_read_indexes_v2 and
-- doc_read_events_v2, the read index of documents indexed before 0066. No
-- server source writes them; they were read only through the views
-- doc_read_index_current and doc_read_event_locations_current, for a
-- document that has no v3 index. It cannot be brought back from this
-- database. No document is deleted.
--
-- After this migration the two views read the v3 index alone. A document that
-- only the v2 index covered has no index, as a document stored before any
-- index had. It stays readable: every read builds its index in memory (the
-- API and MCP read in a read-only snapshot, which does not keep it), and text
-- search keeps it among the candidates (MatchingDocHashes). `cxtd index`
-- stores the v3 index of every held document that has none; run it once after
-- this migration so that reads stop rebuilding them.
--
-- doc_search_events_v2 stays: despite its name it holds the search text of the
-- v3 index. The trigger that deleted a search row with its last v2 event goes
-- with its table, and prune_doc_search_events_v2, which the v3 trigger also
-- runs, no longer looks at the v2 events. Search rows that only v2 events used
-- stay behind, used by nothing; schemas/db/cleanup/cleanup_delete.sql
-- deletes them in bounded batches after this migration, with the same row
-- locks as the trigger.
--
-- The views keep their names, columns and rights, so no runtime right
-- changes; the rights on the dropped tables go with them. Nothing is dropped
-- with CASCADE: if anything that stays still depended on these tables, the
-- migration fails instead of removing it.

CREATE OR REPLACE VIEW doc_read_index_current AS
 SELECT doc_read_indexes_v3.hash,
    doc_read_indexes_v3.version,
    doc_read_indexes_v3.envelope,
    doc_read_indexes_v3.event_count
   FROM doc_read_indexes_v3;

CREATE OR REPLACE VIEW doc_read_event_locations_current AS
 SELECT l.doc_hash,
    l.first_event + e.ordinal AS ordinal,
    l.byte_offset + e.byte_offset AS byte_offset,
    e.byte_length,
    e.event_hash,
    e.seq,
    e.role
   FROM doc_read_block_locations_v3 l
     JOIN doc_read_block_events_v3 e ON e.block_hash = l.block_hash;

CREATE OR REPLACE FUNCTION prune_doc_search_events_v2() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  -- Serialize ownership decisions, then use a fresh READ COMMITTED statement.
  -- Otherwise two concurrent last-owner deletions can each see the other's
  -- uncommitted reference and both leave an unowned search row behind.
  PERFORM t.hash FROM doc_search_events_v2 t
    WHERE t.hash IN (SELECT event_hash FROM removed_events)
    ORDER BY t.hash FOR UPDATE;
  DELETE FROM doc_search_events_v2 t WHERE t.hash IN (SELECT event_hash FROM removed_events)
    AND NOT EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash=t.hash);
  RETURN NULL;
END;
$$;

DROP TABLE doc_read_events_v2;
DROP TABLE doc_read_indexes_v2;
