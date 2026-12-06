-- THIS SCRIPT DESTROYS DATA when it is told to apply. Without that it only
-- counts what it would delete, and changes nothing.
--
-- It deletes, in bounded batches that each commit on their own, rows that no
-- server source reads and that the server's own rules would not keep:
--
-- A. Grants of the kinds memory and memory_chunk, the memory digests of the
--    capture approach that 0169 removed. No server source writes them; the
--    only read left is a check that a body held as memory_chunk is not
--    re-encoded (preserveRawBlobPG), which has nothing to protect once they
--    are gone.
-- B. Grants of documents that no session report of the same repository names,
--    neither a stored one (anchored_sessions) nor one kept after a
--    replacement (anchored_session_replaced_reports). That is the rule by
--    which the server itself deletes a document a replaced report no longer
--    names (AnchoredContentInUse, then DeleteDoc). Documents stored in the
--    capture era, which no report names, are expected to be most of them
--    (cleanup_measure.sql counts them). A document is kept while a finalization job of its repository that is
--    pending or was created in the last 7 days names it (an upload in
--    flight), while a repository has such a job that cannot be read, and
--    while a read preparation of a running job is published to it.
-- C. Search rows (doc_search_events_v2) that no event of the v3 read index
--    uses. Only after 0189: they are what the dropped v2 events used.
--
-- In A and B a body (blobs) is deleted with its last grant, as DeleteDoc
-- deletes it; its read index, range rows and legacy byte stages go with it
-- through ON DELETE CASCADE, and storage accounting releases its bytes
-- through its own triggers (one payload.delete ledger row per object). The
-- chunks of a deleted document stay: they become orphans, which the orphan
-- chunk cleanup (CXT_CHUNK_CLEANUP) reports or removes after its grace
-- period, since only it can read which chunks a manifest names.
--
-- Each batch is one transaction of one repository, which takes the locks the
-- server takes for the same change, in the same order: the shared
-- identity-access lock and the repository lock that every upload, report and
-- job of the repository takes first (WithinRepository), then the raw
-- representation lock of each body and the body rows (DeleteDoc). It checks
-- again under those locks whether a report names a document. A lock it waits
-- for longer than lock_timeout (2 s) makes it leave that repository for a
-- later run; a run started again continues where it stopped. It can run while
-- the server serves; a CLI that uploaded a document just before it was
-- deleted and names it afterwards is answered content_not_held and sends the
-- conversation again.
--
-- Run it as the migration principal, from inside the database's private
-- network. First without applying, and read the counts:
--   psql "$CXT_POSTGRES_DSN" -X -v ON_ERROR_STOP=1 -f cleanup_delete.sql
-- then applying:
--   PGOPTIONS='-c cxt.cleanup_apply=on' psql "$CXT_POSTGRES_DSN" -X -v ON_ERROR_STOP=1 -f cleanup_delete.sql
-- Batch sizes can be changed with -c cxt.cleanup_batch=N (default 200 grants
-- for A and B, five times as many rows for C).
--
-- Deleted rows leave free space inside blobs, its TOAST table and the index
-- tables: new rows reuse it once (auto)vacuum has run, but the database does
-- not get smaller on disk until VACUUM FULL or pg_repack rewrites the table.
SET lock_timeout = '2s';
SET statement_timeout = 0;
SET idle_in_transaction_session_timeout = '15min';
-- The database has 256 MB of memory: small work memory and no parallel
-- workers make large steps spill to disk instead of growing in memory.
SET work_mem = '4MB';
SET hash_mem_multiplier = 1;
SET max_parallel_workers_per_gather = 0;
SET application_name = 'cxthub-cleanup-delete';

-- A. memory and memory_chunk grants, and the bodies only they held.
DO $step$
DECLARE
  apply constant boolean := COALESCE(current_setting('cxt.cleanup_apply', true), '') IN ('on', 'true', '1');
  size constant integer := COALESCE(NULLIF(current_setting('cxt.cleanup_batch', true), '')::integer, 200);
  started constant timestamptz := clock_timestamp();
  batch_started timestamptz;
  longest interval := interval '0';
  repo text;
  hashes text[];
  lock_key integer;
  changed bigint;
  grants bigint := 0;
  bodies bigint := 0;
  batches bigint := 0;
  skipped text[] := '{}';
BEGIN
  IF NOT apply THEN
    SELECT count(*) INTO grants FROM repo_blobs WHERE kind IN ('memory', 'memory_chunk');
    SELECT count(*) INTO bodies FROM (SELECT hash FROM repo_blobs GROUP BY hash
      HAVING bool_and(kind IN ('memory', 'memory_chunk'))) only_memory;
    RAISE NOTICE 'A (dry run): would delete % memory grant(s) and % body(ies) only they hold', grants, bodies;
    RETURN;
  END IF;
  FOR repo IN SELECT DISTINCT repo_id FROM repo_blobs WHERE kind IN ('memory', 'memory_chunk') ORDER BY 1 LOOP
    LOOP
      batch_started := clock_timestamp();
      BEGIN
        PERFORM pg_advisory_xact_lock_shared(hashtextextended('cxt-identity-access', 0));
        PERFORM pg_advisory_xact_lock(hashtext(repo), 1735289201);
        PERFORM 1 FROM repos WHERE id = repo FOR SHARE;
        PERFORM 1 FROM repositories WHERE id = (SELECT repository_id FROM repos WHERE id = repo) FOR SHARE;
        SELECT array_agg(hash ORDER BY hash) INTO hashes FROM (
          SELECT DISTINCT hash FROM repo_blobs WHERE repo_id = repo AND kind IN ('memory', 'memory_chunk')
          ORDER BY hash LIMIT size) batch;
        IF hashes IS NULL THEN
          EXIT;
        END IF;
        FOR lock_key IN SELECT DISTINCT ('x' || substr(encode(sha256(convert_to(h, 'UTF8')), 'hex'), 1, 8))::bit(32)::integer
                        FROM unnest(hashes) AS h ORDER BY 1 LOOP
          PERFORM pg_advisory_xact_lock(1129861712, lock_key);
        END LOOP;
        PERFORM 1 FROM blobs WHERE hash = ANY (hashes) ORDER BY hash FOR UPDATE;
        DELETE FROM repo_blobs WHERE repo_id = repo AND kind IN ('memory', 'memory_chunk') AND hash = ANY (hashes);
        GET DIAGNOSTICS changed = ROW_COUNT;
        grants := grants + changed;
        DELETE FROM blobs b WHERE b.hash = ANY (hashes) AND NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash = b.hash);
        GET DIAGNOSTICS changed = ROW_COUNT;
        bodies := bodies + changed;
      EXCEPTION WHEN lock_not_available OR deadlock_detected OR foreign_key_violation THEN
        skipped := skipped || repo;
        RAISE NOTICE 'A: repository % left for a later run: %', repo, SQLERRM;
        EXIT;
      END;
      COMMIT;
      batches := batches + 1;
      longest := greatest(longest, clock_timestamp() - batch_started);
    END LOOP;
    COMMIT;
  END LOOP;
  RAISE NOTICE 'A: deleted % memory grant(s) and % body(ies) in % batch(es) in %, the longest %; % repository(ies) left for a later run',
    grants, bodies, batches, clock_timestamp() - started, longest, cardinality(skipped);
END
$step$;

-- B. documents no session report of their repository names.
DO $step$
DECLARE
  apply constant boolean := COALESCE(current_setting('cxt.cleanup_apply', true), '') IN ('on', 'true', '1');
  size constant integer := COALESCE(NULLIF(current_setting('cxt.cleanup_batch', true), '')::integer, 200);
  started constant timestamptz := clock_timestamp();
  batch_started timestamptz;
  longest interval := interval '0';
  -- A job created after this, or still pending, is an upload that may be in
  -- flight: the documents it names are kept. Fixed for the whole run, so that
  -- a job does not leave the window while a repository is worked on.
  cutoff constant timestamptz := now() - interval '7 days';
  repo text;
  fingerprint text;
  current_print text;
  stale boolean;
  candidates text[];
  hashes text[];
  position integer;
  lock_key integer;
  changed bigint;
  grants bigint := 0;
  bodies bigint := 0;
  batches bigint := 0;
  kept bigint := 0;
  skipped text[] := '{}';
BEGIN
  FOR repo IN SELECT DISTINCT repo_id FROM repo_blobs WHERE kind = 'doc' ORDER BY 1 LOOP
    -- A pending or recent job that cannot be read may name any document of
    -- its repository: the repository is left alone.
    IF EXISTS (SELECT 1 FROM doc_finalization_jobs j WHERE j.repo_id = repo
               AND (j.state IN ('waiting', 'running', 'retrying') OR j.created_at > cutoff)
               AND NOT pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')) THEN
      skipped := skipped || repo;
      RAISE NOTICE 'B: repository % left alone: it has a pending or recent document job that cannot be read', repo;
      CONTINUE;
    END IF;
    -- What changes whether a document is named or in flight: the repository's
    -- reports (every change of a body changes its revision or body_hash) and
    -- its pending or recent jobs. Every writer of either takes the repository
    -- lock, so under that lock an unchanged fingerprint means the candidates
    -- listed below, without locks, are still named by nothing.
    SELECT md5(COALESCE(string_agg(k, ',' ORDER BY k), '')) INTO fingerprint FROM (
      SELECT 's:' || provider || ':' || session_id || ':' || revision || ':' || body_hash AS k FROM anchored_sessions WHERE repo_id = repo
      UNION ALL
      SELECT 'r:' || provider || ':' || session_id || ':' || revision || ':' || body_hash FROM anchored_session_replaced_reports WHERE repo_id = repo
      UNION ALL
      SELECT 'j:' || id FROM doc_finalization_jobs WHERE repo_id = repo AND (state IN ('waiting', 'running', 'retrying') OR created_at > cutoff)) parts;
    WITH named AS MATERIALIZED (
      SELECT DISTINCT p.part->>'doc' AS hash
      FROM (SELECT body FROM anchored_sessions WHERE repo_id = repo
            UNION ALL SELECT body FROM anchored_session_replaced_reports WHERE repo_id = repo) s
      CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                                   THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
      WHERE jsonb_typeof(p.part->'doc') = 'string'),
    flight AS MATERIALIZED (
      SELECT DISTINCT convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash FROM doc_finalization_jobs j
      WHERE j.repo_id = repo AND (j.state IN ('waiting', 'running', 'retrying') OR j.created_at > cutoff)),
    unnamed AS MATERIALIZED (
      SELECT rb.hash,
             EXISTS (SELECT 1 FROM flight f WHERE f.hash = rb.hash)
             OR EXISTS (SELECT 1 FROM doc_read_block_preparations_v3 p WHERE p.published_doc = rb.hash) AS keep
      FROM repo_blobs rb
      WHERE rb.repo_id = repo AND rb.kind = 'doc' AND NOT EXISTS (SELECT 1 FROM named n WHERE n.hash = rb.hash))
    SELECT COALESCE(array_agg(u.hash ORDER BY u.hash) FILTER (WHERE NOT u.keep), '{}'), count(*) FILTER (WHERE u.keep)
    INTO candidates, changed
    FROM unnamed u;
    kept := kept + changed;
    IF NOT apply THEN
      grants := grants + cardinality(candidates);
      CONTINUE;
    END IF;
    COMMIT;
    stale := false;
    position := 1;
    WHILE position <= cardinality(candidates) LOOP
      batch_started := clock_timestamp();
      BEGIN
        PERFORM pg_advisory_xact_lock_shared(hashtextextended('cxt-identity-access', 0));
        PERFORM pg_advisory_xact_lock(hashtext(repo), 1735289201);
        PERFORM 1 FROM repos WHERE id = repo FOR SHARE;
        PERFORM 1 FROM repositories WHERE id = (SELECT repository_id FROM repos WHERE id = repo) FOR SHARE;
        IF NOT stale THEN
          SELECT md5(COALESCE(string_agg(k, ',' ORDER BY k), '')) INTO current_print FROM (
            SELECT 's:' || provider || ':' || session_id || ':' || revision || ':' || body_hash AS k FROM anchored_sessions WHERE repo_id = repo
            UNION ALL
            SELECT 'r:' || provider || ':' || session_id || ':' || revision || ':' || body_hash FROM anchored_session_replaced_reports WHERE repo_id = repo
            UNION ALL
            SELECT 'j:' || id FROM doc_finalization_jobs WHERE repo_id = repo AND (state IN ('waiting', 'running', 'retrying') OR created_at > cutoff)) parts;
          stale := current_print <> fingerprint;
        END IF;
        IF stale AND EXISTS (SELECT 1 FROM doc_finalization_jobs j WHERE j.repo_id = repo
                             AND (j.state IN ('waiting', 'running', 'retrying') OR j.created_at > cutoff)
                             AND NOT pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')) THEN
          RAISE EXCEPTION 'a pending or recent document job cannot be read' USING ERRCODE = 'lock_not_available';
        END IF;
        -- The batch: still held as a document, not pinned by a published read
        -- preparation, not in flight; and, when a report or job of the
        -- repository changed since the listing, named by no report now.
        WITH named AS MATERIALIZED (
          SELECT DISTINCT p.part->>'doc' AS hash
          FROM (SELECT body FROM anchored_sessions WHERE stale AND repo_id = repo
                UNION ALL SELECT body FROM anchored_session_replaced_reports WHERE stale AND repo_id = repo) s
          CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                                       THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
          WHERE jsonb_typeof(p.part->'doc') = 'string'),
        flight AS MATERIALIZED (
          SELECT DISTINCT convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash FROM doc_finalization_jobs j
          WHERE stale AND j.repo_id = repo AND (j.state IN ('waiting', 'running', 'retrying') OR j.created_at > cutoff))
        SELECT array_agg(c.hash ORDER BY c.hash) INTO hashes
        FROM unnest(candidates[position:position + size - 1]) AS c(hash)
        WHERE EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.repo_id = repo AND rb.kind = 'doc' AND rb.hash = c.hash)
          AND NOT EXISTS (SELECT 1 FROM doc_read_block_preparations_v3 p WHERE p.published_doc = c.hash)
          AND NOT EXISTS (SELECT 1 FROM named n WHERE n.hash = c.hash)
          AND NOT EXISTS (SELECT 1 FROM flight f WHERE f.hash = c.hash);
        kept := kept + least(size, cardinality(candidates) - position + 1) - COALESCE(cardinality(hashes), 0);
        position := position + size;
        IF hashes IS NOT NULL THEN
          FOR lock_key IN SELECT DISTINCT ('x' || substr(encode(sha256(convert_to(h, 'UTF8')), 'hex'), 1, 8))::bit(32)::integer
                          FROM unnest(hashes) AS h ORDER BY 1 LOOP
            PERFORM pg_advisory_xact_lock(1129861712, lock_key);
          END LOOP;
          PERFORM 1 FROM blobs WHERE hash = ANY (hashes) ORDER BY hash FOR UPDATE;
          DELETE FROM repo_blobs WHERE repo_id = repo AND kind = 'doc' AND hash = ANY (hashes);
          GET DIAGNOSTICS changed = ROW_COUNT;
          grants := grants + changed;
          DELETE FROM blobs b WHERE b.hash = ANY (hashes) AND NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash = b.hash);
          GET DIAGNOSTICS changed = ROW_COUNT;
          bodies := bodies + changed;
        END IF;
      EXCEPTION WHEN lock_not_available OR deadlock_detected OR foreign_key_violation THEN
        skipped := skipped || repo;
        RAISE NOTICE 'B: repository % left for a later run: %', repo, SQLERRM;
        EXIT;
      END;
      COMMIT;
      batches := batches + 1;
      longest := greatest(longest, clock_timestamp() - batch_started);
    END LOOP;
  END LOOP;
  IF apply THEN
    RAISE NOTICE 'B: deleted % document grant(s) and % body(ies) in % batch(es) in %, the longest %; % unnamed kept (upload in flight, pinned, or named since); % repository(ies) left for a later run',
      grants, bodies, batches, clock_timestamp() - started, longest, kept, cardinality(skipped);
  ELSE
    RAISE NOTICE 'B (dry run): would delete % document grant(s) no report names; would keep % unnamed (upload in flight or pinned); % repository(ies) left alone',
      grants, kept, cardinality(skipped);
  END IF;
END
$step$;

-- C. search rows no v3 event uses, once 0189 dropped the v2 events.
DO $step$
DECLARE
  apply constant boolean := COALESCE(current_setting('cxt.cleanup_apply', true), '') IN ('on', 'true', '1');
  size constant integer := 5 * COALESCE(NULLIF(current_setting('cxt.cleanup_batch', true), '')::integer, 200);
  started constant timestamptz := clock_timestamp();
  batch_started timestamptz;
  longest interval := interval '0';
  after text := '';
  hashes text[];
  locked text[];
  changed bigint;
  deleted bigint := 0;
  batches bigint := 0;
  busy bigint := 0;
BEGIN
  IF to_regclass('public.doc_read_events_v2') IS NOT NULL THEN
    RAISE NOTICE 'C: skipped: the v2 read events are still there; run this again after 0189';
    RETURN;
  END IF;
  IF NOT apply THEN
    SELECT count(*) INTO deleted FROM doc_search_events_v2 t
    WHERE NOT EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash = t.hash);
    RAISE NOTICE 'C (dry run): would delete % search row(s) no event uses', deleted;
    RETURN;
  END IF;
  LOOP
    batch_started := clock_timestamp();
    SELECT array_agg(hash ORDER BY hash) INTO hashes FROM (
      SELECT t.hash FROM doc_search_events_v2 t
      WHERE t.hash > after AND NOT EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash = t.hash)
      ORDER BY t.hash LIMIT size) batch;
    EXIT WHEN hashes IS NULL;
    after := hashes[cardinality(hashes)];
    -- As the trigger that prunes them: lock the rows, then decide in a new
    -- statement. A row a writer holds (it is about to use it) is left alone.
    SELECT array_agg(hash ORDER BY hash) INTO locked FROM (
      SELECT t.hash FROM doc_search_events_v2 t WHERE t.hash = ANY (hashes) ORDER BY t.hash FOR UPDATE SKIP LOCKED) batch;
    busy := busy + cardinality(hashes) - COALESCE(cardinality(locked), 0);
    DELETE FROM doc_search_events_v2 t WHERE t.hash = ANY (locked)
      AND NOT EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash = t.hash);
    GET DIAGNOSTICS changed = ROW_COUNT;
    deleted := deleted + changed;
    COMMIT;
    batches := batches + 1;
    longest := greatest(longest, clock_timestamp() - batch_started);
  END LOOP;
  RAISE NOTICE 'C: deleted % search row(s) in % batch(es) in %, the longest %; % in use by a writer, left for a later run',
    deleted, batches, clock_timestamp() - started, longest, busy;
END
$step$;
