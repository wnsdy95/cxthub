-- THIS SCRIPT DESTROYS DATA when it is told to apply. Without that it only
-- counts what it would delete, in read-only transactions, and changes nothing.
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
--    names (AnchoredContentInUse, then DeleteDoc), and no server route reads a
--    document except through a report that names it. Documents stored in the
--    capture era are expected to be most of them (cleanup_measure.sql counts
--    them). A document is kept:
--    - while storage accounting recorded its grant in the last 24 hours
--      (payload.insert in the repository's or the space's ledger): cxt
--      uploads a conversation's documents, then sends the report that names
--      them in another request, and a report naming a document that is gone
--      is refused (content_not_held) until cxt's next run;
--    - with every other document of its repository when the repository has no
--      storage accounting, which is what dates a grant;
--    - while a finalization job of its repository names it that is pending or
--      was created, retried or leased in the last 7 days (a job id used again
--      keeps its first created_at);
--    - with every other document of its repository while the repository has
--      such a job that cannot be read;
--    - while a read preparation of a running job is published to it.
-- C. Search rows (doc_search_events_v2) that no event of the v3 read index
--    uses. Only after 0194: they are what the dropped v2 events used.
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
-- identity-access lock and the repository lock (WithinRepository), then the
-- raw representation lock of each body and the body rows (DeleteDoc). Report
-- writes and job enqueues take the repository lock too; claiming and finishing
-- a job do not, but neither can make a listed document named. Under those
-- locks it checks whether a report or a pending or recent job of the
-- repository changed since it listed the documents, and if one did, checks
-- each document again. The storage triggers lock the space's storage_accounts
-- row and the repository's storage_repository_accounts row until the batch
-- commits, so every upload in the same space waits for the batch; the run
-- prints its longest batch. A lock it waits for longer than lock_timeout
-- (500 ms, below the server's deadlock_timeout, so that the script and not the
-- server gives up) or a refusal of a guard trigger leaves that repository for
-- a later run; a run started again lists what is left.
--
-- Run it as the migration principal or as the account the API uses (it deletes
-- what DeleteDoc deletes), from inside the database's private network
-- (deploy/render-cleanup.yaml does). Settings, as SET commands of the session
-- before the script (psql -c, as cleanup.sh runs them; libpq ignores PGOPTIONS
-- when the address has options=, and the script then only counts):
--   cxt.cleanup_apply=on    delete; anything else only counts
--   cxt.cleanup_steps=A,B,C the steps to run (default all; C waits for 0194)
--   cxt.cleanup_batch=N     grants per batch for A and B, N*5 search rows for C
--                           (default 200; at least 1)
--   cxt.cleanup_pause=1s    a pause after each batch (default none)
--   cxt.cleanup_max_batches=N  stop each step after N batches (default 0: no
--                           limit); a run again goes on with what is left
-- First without applying, and read the counts:
--   psql "$CXT_POSTGRES_DSN" -X -v ON_ERROR_STOP=1 -f cleanup_delete.sql
-- then one step at a time, checking disk and write-ahead log between steps:
--   psql "$CXT_POSTGRES_DSN" -X -v ON_ERROR_STOP=1 -c "SET cxt.cleanup_apply = 'on'; SET cxt.cleanup_steps = 'A'" -f cleanup_delete.sql
-- Each step prints what it deleted, its longest batch and the write-ahead log
-- it wrote. To stop a run, press Ctrl-C in psql, or from another session run
-- SELECT pg_cancel_backend(pid) FROM pg_stat_activity
--  WHERE application_name = 'cxthub-cleanup-delete';
-- the batch in progress rolls back, and the committed ones stay deleted.
--
-- Deleted rows leave free space inside blobs, its TOAST table and the index
-- tables: new rows reuse it once (auto)vacuum has run, but the database does
-- not get smaller on disk until VACUUM FULL or pg_repack rewrites the table.
SET lock_timeout = '500ms';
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
  steps constant text[] := string_to_array(upper(replace(COALESCE(NULLIF(current_setting('cxt.cleanup_steps', true), ''), 'A,B,C'), ' ', '')), ',');
  pause constant interval := COALESCE(NULLIF(current_setting('cxt.cleanup_pause', true), '')::interval, interval '0');
  most constant bigint := COALESCE(NULLIF(current_setting('cxt.cleanup_max_batches', true), '')::bigint, 0);
  capped boolean := false;
  started constant timestamptz := clock_timestamp();
  wal constant pg_lsn := pg_current_wal_lsn();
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
  IF size < 1 THEN
    RAISE EXCEPTION 'cxt.cleanup_batch must be 1 or more, not %', size;
  END IF;
  IF most < 0 THEN
    RAISE EXCEPTION 'cxt.cleanup_max_batches must be 0 (no limit) or more, not %', most;
  END IF;
  IF NOT 'A' = ANY (steps) THEN
    RAISE NOTICE 'A: not among cxt.cleanup_steps';
    RETURN;
  END IF;
  IF NOT apply THEN
    SET TRANSACTION READ ONLY;
    SELECT count(*) INTO grants FROM repo_blobs WHERE kind IN ('memory', 'memory_chunk');
    SELECT count(*) INTO bodies FROM (SELECT hash FROM repo_blobs GROUP BY hash
      HAVING bool_and(kind IN ('memory', 'memory_chunk'))) only_memory;
    RAISE NOTICE 'A (dry run): would delete % memory grant(s) and % body(ies) only they hold', grants, bodies;
    RETURN;
  END IF;
  <<repos>>
  FOR repo IN SELECT DISTINCT repo_id FROM repo_blobs WHERE kind IN ('memory', 'memory_chunk') ORDER BY 1 LOOP
    LOOP
      IF most > 0 AND batches >= most THEN
        capped := true;
        EXIT repos;
      END IF;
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
      EXCEPTION WHEN lock_not_available OR deadlock_detected OR foreign_key_violation OR check_violation THEN
        skipped := skipped || repo;
        RAISE NOTICE 'A: repository % left for a later run: %', repo, SQLERRM;
        EXIT;
      END;
      COMMIT;
      batches := batches + 1;
      longest := greatest(longest, clock_timestamp() - batch_started);
      IF pause > interval '0' THEN
        PERFORM pg_sleep_for(pause);
      END IF;
    END LOOP;
    COMMIT;
  END LOOP;
  COMMIT;
  RAISE NOTICE 'A: deleted % memory grant(s) and % body(ies) in % batch(es) in %, the longest %; wrote % of write-ahead log; % repository(ies) left for a later run%',
    grants, bodies, batches, clock_timestamp() - started, longest, pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), wal)), cardinality(skipped),
    CASE WHEN capped THEN '; stopped at cxt.cleanup_max_batches: run it again for the rest' ELSE '' END;
END
$step$;

-- B. documents no session report of their repository names.
DO $step$
DECLARE
  apply constant boolean := COALESCE(current_setting('cxt.cleanup_apply', true), '') IN ('on', 'true', '1');
  size constant integer := COALESCE(NULLIF(current_setting('cxt.cleanup_batch', true), '')::integer, 200);
  steps constant text[] := string_to_array(upper(replace(COALESCE(NULLIF(current_setting('cxt.cleanup_steps', true), ''), 'A,B,C'), ' ', '')), ',');
  pause constant interval := COALESCE(NULLIF(current_setting('cxt.cleanup_pause', true), '')::interval, interval '0');
  most constant bigint := COALESCE(NULLIF(current_setting('cxt.cleanup_max_batches', true), '')::bigint, 0);
  capped boolean := false;
  started constant timestamptz := clock_timestamp();
  wal constant pg_lsn := pg_current_wal_lsn();
  -- A job pending, or created, retried or leased after this, is an upload
  -- that may be in flight; a grant accounted after inserted is one whose
  -- report may still be on its way. Both are fixed for the whole run.
  cutoff constant timestamptz := now() - interval '7 days';
  inserted constant timestamptz := now() - interval '24 hours';
  batch_started timestamptz;
  longest interval := interval '0';
  repo text;
  repository text;
  space text;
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
  undated bigint := 0;
  skipped text[] := '{}';
BEGIN
  IF size < 1 THEN
    RAISE EXCEPTION 'cxt.cleanup_batch must be 1 or more, not %', size;
  END IF;
  IF most < 0 THEN
    RAISE EXCEPTION 'cxt.cleanup_max_batches must be 0 (no limit) or more, not %', most;
  END IF;
  IF NOT 'B' = ANY (steps) THEN
    RAISE NOTICE 'B: not among cxt.cleanup_steps';
    RETURN;
  END IF;
  IF NOT apply THEN
    SET TRANSACTION READ ONLY;
  END IF;
  <<repos>>
  FOR repo IN SELECT DISTINCT repo_id FROM repo_blobs WHERE kind = 'doc' ORDER BY 1 LOOP
    -- A pending or recent job that cannot be read may name any document of
    -- its repository: the repository is left alone.
    IF EXISTS (SELECT 1 FROM doc_finalization_jobs j WHERE j.repo_id = repo
               AND (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > cutoff)
               AND NOT pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')) THEN
      skipped := skipped || repo;
      RAISE NOTICE 'B: repository % left alone: it has a pending or recent document job that cannot be read', repo;
      CONTINUE;
    END IF;
    -- Storage accounting dates a grant; without it nothing tells whether a
    -- document was uploaded a moment ago, and the repository is left alone.
    SELECT r.repository_id, w.owner_namespace_id INTO repository, space
    FROM repos r LEFT JOIN repositories w ON w.id = r.repository_id WHERE r.id = repo;
    IF repository IS NULL AND space IS NULL THEN
      SELECT count(*) INTO changed FROM repo_blobs WHERE repo_id = repo AND kind = 'doc';
      undated := undated + changed;
      CONTINUE;
    END IF;
    -- What changes whether a listed document is named or in flight: the
    -- repository's reports (every change of a body changes its revision or
    -- body_hash) and its pending or recent jobs. Report writes and job
    -- enqueues take the repository lock; a job claimed or finished meanwhile
    -- only stays in flight or leaves it, and a finished job's document was
    -- held already or is not listed.
    SELECT md5(COALESCE(string_agg(k, ',' ORDER BY k), '')) INTO fingerprint FROM (
      SELECT 's:' || provider || ':' || session_id || ':' || revision || ':' || body_hash AS k FROM anchored_sessions WHERE repo_id = repo
      UNION ALL
      SELECT 'r:' || provider || ':' || session_id || ':' || revision || ':' || body_hash FROM anchored_session_replaced_reports WHERE repo_id = repo
      UNION ALL
      SELECT 'j:' || id FROM doc_finalization_jobs WHERE repo_id = repo
        AND (state IN ('waiting', 'running', 'retrying') OR greatest(created_at, next_attempt, lease_until) > cutoff)) parts;
    WITH named AS MATERIALIZED (
      SELECT DISTINCT p.part->>'doc' AS hash
      FROM (SELECT body FROM anchored_sessions WHERE repo_id = repo
            UNION ALL SELECT body FROM anchored_session_replaced_reports WHERE repo_id = repo) s
      CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                                   THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
      WHERE jsonb_typeof(p.part->'doc') = 'string'),
    flight AS MATERIALIZED (
      SELECT DISTINCT convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash FROM doc_finalization_jobs j
      WHERE j.repo_id = repo AND (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > cutoff)),
    fresh AS MATERIALIZED (
      SELECT substr(l.object_key, 6) AS hash FROM storage_repository_ledger l
      WHERE l.repository_id = repository AND l.occurred_at > inserted AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'
      UNION
      SELECT substr(l.object_key, 6) FROM storage_usage_ledger l
      WHERE l.namespace_id = space AND l.occurred_at > inserted AND l.reason = 'payload.insert' AND l.object_key LIKE 'blob:%'),
    unnamed AS MATERIALIZED (
      SELECT rb.hash,
             EXISTS (SELECT 1 FROM flight f WHERE f.hash = rb.hash)
             OR EXISTS (SELECT 1 FROM fresh f WHERE f.hash = rb.hash)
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
      IF most > 0 AND batches >= most THEN
        capped := true;
        EXIT repos;
      END IF;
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
            SELECT 'j:' || id FROM doc_finalization_jobs WHERE repo_id = repo
              AND (state IN ('waiting', 'running', 'retrying') OR greatest(created_at, next_attempt, lease_until) > cutoff)) parts;
          stale := current_print <> fingerprint;
        END IF;
        IF stale AND EXISTS (SELECT 1 FROM doc_finalization_jobs j WHERE j.repo_id = repo
                             AND (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > cutoff)
                             AND NOT pg_input_is_valid(convert_from(j.payload, 'UTF8'), 'jsonb')) THEN
          RAISE EXCEPTION 'a pending or recent document job cannot be read' USING ERRCODE = 'lock_not_available';
        END IF;
        -- The batch: still held as a document, not pinned by a published read
        -- preparation; and, when a report or job of the repository changed
        -- since the listing, named by no report and in flight in no job now.
        WITH named AS MATERIALIZED (
          SELECT DISTINCT p.part->>'doc' AS hash
          FROM (SELECT body FROM anchored_sessions WHERE stale AND repo_id = repo
                UNION ALL SELECT body FROM anchored_session_replaced_reports WHERE stale AND repo_id = repo) s
          CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body #> '{content,parts}') = 'array'
                                                       THEN s.body #> '{content,parts}' ELSE '[]'::jsonb END) AS p(part)
          WHERE jsonb_typeof(p.part->'doc') = 'string'),
        flight AS MATERIALIZED (
          SELECT DISTINCT convert_from(j.payload, 'UTF8')::jsonb->>'doc_hash' AS hash FROM doc_finalization_jobs j
          WHERE stale AND j.repo_id = repo
            AND (j.state IN ('waiting', 'running', 'retrying') OR greatest(j.created_at, j.next_attempt, j.lease_until) > cutoff))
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
      EXCEPTION WHEN lock_not_available OR deadlock_detected OR foreign_key_violation OR check_violation THEN
        skipped := skipped || repo;
        RAISE NOTICE 'B: repository % left for a later run: %', repo, SQLERRM;
        EXIT;
      END;
      COMMIT;
      batches := batches + 1;
      longest := greatest(longest, clock_timestamp() - batch_started);
      IF pause > interval '0' THEN
        PERFORM pg_sleep_for(pause);
      END IF;
    END LOOP;
  END LOOP;
  IF apply THEN
    COMMIT;
    RAISE NOTICE 'B: deleted % document grant(s) and % body(ies) in % batch(es) in %, the longest %; wrote % of write-ahead log; kept % unnamed (recent upload, in flight, pinned, or named since) and % of repositories without storage accounting; % repository(ies) left for a later run%',
      grants, bodies, batches, clock_timestamp() - started, longest, pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), wal)), kept, undated, cardinality(skipped),
      CASE WHEN capped THEN '; stopped at cxt.cleanup_max_batches: run it again for the rest' ELSE '' END;
  ELSE
    RAISE NOTICE 'B (dry run): would delete % document grant(s) no report names; would keep % unnamed (recent upload, in flight or pinned) and % of repositories without storage accounting; % repository(ies) left alone',
      grants, kept, undated, cardinality(skipped);
  END IF;
END
$step$;

-- C. search rows no v3 event uses, once 0194 dropped the v2 events.
DO $step$
DECLARE
  apply constant boolean := COALESCE(current_setting('cxt.cleanup_apply', true), '') IN ('on', 'true', '1');
  size constant integer := COALESCE(NULLIF(current_setting('cxt.cleanup_batch', true), '')::integer, 200);
  steps constant text[] := string_to_array(upper(replace(COALESCE(NULLIF(current_setting('cxt.cleanup_steps', true), ''), 'A,B,C'), ' ', '')), ',');
  pause constant interval := COALESCE(NULLIF(current_setting('cxt.cleanup_pause', true), '')::interval, interval '0');
  most constant bigint := COALESCE(NULLIF(current_setting('cxt.cleanup_max_batches', true), '')::bigint, 0);
  capped boolean := false;
  started constant timestamptz := clock_timestamp();
  wal constant pg_lsn := pg_current_wal_lsn();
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
  IF size < 1 THEN
    RAISE EXCEPTION 'cxt.cleanup_batch must be 1 or more, not %', size;
  END IF;
  IF most < 0 THEN
    RAISE EXCEPTION 'cxt.cleanup_max_batches must be 0 (no limit) or more, not %', most;
  END IF;
  IF NOT 'C' = ANY (steps) THEN
    RAISE NOTICE 'C: not among cxt.cleanup_steps';
    RETURN;
  END IF;
  IF to_regclass('public.doc_read_events_v2') IS NOT NULL THEN
    RAISE NOTICE 'C: skipped: the v2 read events are still there; run this again after 0194';
    RETURN;
  END IF;
  IF NOT apply THEN
    SET TRANSACTION READ ONLY;
    SELECT count(*) INTO deleted FROM doc_search_events_v2 t
    WHERE NOT EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash = t.hash);
    RAISE NOTICE 'C (dry run): would delete % search row(s) no event uses', deleted;
    RETURN;
  END IF;
  LOOP
    IF most > 0 AND batches >= most THEN
      capped := true;
      EXIT;
    END IF;
    batch_started := clock_timestamp();
    SELECT array_agg(hash ORDER BY hash) INTO hashes FROM (
      SELECT t.hash FROM doc_search_events_v2 t
      WHERE t.hash > after AND NOT EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash = t.hash)
      ORDER BY t.hash LIMIT 5 * size) batch;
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
    IF pause > interval '0' THEN
      PERFORM pg_sleep_for(pause);
    END IF;
  END LOOP;
  RAISE NOTICE 'C: deleted % search row(s) in % batch(es) in %, the longest %; wrote % of write-ahead log; % in use by a writer, left for a later run%',
    deleted, batches, clock_timestamp() - started, longest, pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), wal)), busy,
    CASE WHEN capped THEN '; stopped at cxt.cleanup_max_batches: run it again for the rest' ELSE '' END;
END
$step$;
