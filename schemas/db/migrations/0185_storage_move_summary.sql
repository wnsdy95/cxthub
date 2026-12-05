SET LOCAL lock_timeout='5s';

-- 0185: a repository that changes space writes one storage ledger row per
-- space, not one per object.
--
-- When a repository moves to another space (a transfer, or any change of
-- repositories.owner_namespace_id or repos.repository_id), the trigger of
-- 0044 reconciles both spaces. 0178's version, kept by 0179, still wrote each
-- changed object with its own statements and one 'ownership.changed' ledger
-- row per object. On production (0.1 CPU) a transfer of 58,470 objects took
-- about two minutes, wrote 58,471 ledger rows to each space and held both
-- storage accounts, and so every upload and cleanup of either space, for that
-- time.
--
-- Nothing reads those rows one by one. The usage report reads the latest 50
-- rows, the first time and, for byte-hours, bytes_after between changes; the
-- rows of one transaction share one time, so only the last running total of
-- a transaction counts. Billing writes its own 'policy.billing' rows and
-- reads none. Uploads and deletions keep their row per object
-- ('payload.insert', 'payload.delete', ...), and a corrective reconciliation
-- ('reconcile') keeps its row per corrected object, unchanged.
--
-- cxt_storage_move(space, subject) reconciles a space after a move:
-- - A space not yet measured (0179) is reconciled by cxt_storage_reconcile
--   as before 0185: its first reconciliation is corrective, writes a row per
--   object and measures it.
-- - Otherwise it reads the differences between storage_source_objects and
--   storage_usage_objects once, with the same full join as 0178.
-- - It deletes the objects that left with one DELETE on the space's keys
--   (= ANY of an array: an index or hashed lookup, never a nested loop over
--   a CTE), inserts the objects that arrived with one plain INSERT in
--   object-key order, and updates the rare object whose size changed by its
--   key. Every writer of a space's objects takes the space's account row
--   FOR UPDATE first, and this function holds it, so no INSERT can meet a
--   row another transaction added.
-- - It writes one 'ownership.changed' ledger row with the summed delta and
--   the new running total. object_key names what moved and how many objects
--   changed: 'repository:<repositories.id>;objects=<n>' for a repository that
--   changed space, 'repo:<repos.id>;objects=<n>' for a repo that changed
--   repository.
-- - It updates the account row once, with the same transaction markers as
--   0178, so the quota check runs once and is skipped as before (a move is
--   not a reconciliation: tx_reconcile stays false).
-- - The 'reconcile.balance' correction and the reconciliation times are as
--   in 0178 and 0179.
-- A space with nothing to change gets no row, so a second reconciliation in
-- the same or a later transaction changes nothing.
--
-- What the summary row covers:
-- - Every difference the space has at the time, not only the moved
--   repository's: an object that had drifted from its source before the move
--   is corrected by the move and counted in its row, as 0178 counted it in an
--   'ownership.changed' row of its own.
-- - If one statement moves several repositories, the first row's trigger
--   reconciles everything that differs and names its own repository; the
--   later triggers find nothing left and write no row.
--
-- The repository accounts of 0179 are reconciled as 0179 does it
-- (cxt_storage_repository_reconcile, one row per object): only a repo that
-- joins another repository changes them, which a transfer does not.
--
-- The blob parts of storage_source_objects and of 0179's
-- storage_repository_source_objects took the largest of a document's sizes
-- over every repository row that names it, so PostgreSQL sorted the joined
-- rows, bodies included, by hash: for 58,470 documents it spilled 33 MB to
-- disk. A document has one body (blobs.hash is the primary key), so the views
-- now pick the distinct hashes first and measure each body once. The rows
-- are the same; the other parts are 0179's.
--
-- Locks: CREATE OR REPLACE VIEW takes an ACCESS EXCLUSIVE lock on each view
-- until commit, so a reconciliation or an upload trigger that reads a view
-- waits for the migration (well under a second). lock_timeout makes the
-- migration fail instead of queueing behind a long reader.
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
 FROM anchored_notes s JOIN repos r ON r.id=s.repo_id JOIN repositories w ON w.id=r.repository_id WHERE w.owner_namespace_id IS NOT NULL;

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
 FROM anchored_notes s JOIN repos r ON r.id=s.repo_id WHERE r.repository_id IS NOT NULL;

CREATE FUNCTION cxt_storage_move(ns text, subject text) RETURNS void LANGUAGE plpgsql AS $$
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
 VALUES(ns,total,a.current_bytes+total,a.included_bytes,a.payg,a.plan,'ownership.changed',subject||';objects='||changed,stamp);
 UPDATE storage_accounts SET current_bytes=current_bytes+total,changed_at=stamp,last_tx=txid_current(),
 tx_start_bytes=CASE WHEN a.last_tx=txid_current() THEN a.tx_start_bytes ELSE a.current_bytes END,
 tx_reconcile=CASE WHEN a.last_tx=txid_current() THEN a.tx_reconcile ELSE false END WHERE namespace_id=ns;
 END IF;
 SELECT * INTO a FROM storage_accounts WHERE namespace_id=ns;
 SELECT coalesce(sum(bytes),0) INTO actual FROM storage_usage_objects WHERE namespace_id=ns;
 IF actual<>a.current_bytes THEN
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 UPDATE storage_accounts SET current_bytes=actual,changed_at=stamp,last_tx=txid_current(),tx_reconcile=false,
 tx_start_bytes=CASE WHEN a.last_tx=txid_current() THEN a.tx_start_bytes ELSE a.current_bytes END WHERE namespace_id=ns;
 INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,occurred_at)
 VALUES(ns,actual-a.current_bytes,actual,a.included_bytes,a.payg,a.plan,'reconcile.balance',stamp);
 END IF;
 UPDATE storage_accounts SET reconciled_at=clock_timestamp(),reconcile_after=clock_timestamp()+interval '24 hours' WHERE namespace_id=ns;
END $$;

-- 0179's trigger function with cxt_storage_move in place of
-- cxt_storage_reconcile(ns,false); the repository accounts are reconciled as
-- in 0179.
CREATE OR REPLACE FUNCTION cxt_storage_ownership_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text;
BEGIN
 IF TG_TABLE_NAME='repos' THEN
 FOR ns IN SELECT DISTINCT owner_namespace_id FROM repositories WHERE id IN (OLD.repository_id,NEW.repository_id) AND owner_namespace_id IS NOT NULL ORDER BY owner_namespace_id LOOP
 PERFORM cxt_storage_move(ns,'repo:'||NEW.id); END LOOP;
 FOR repository IN SELECT id FROM repositories WHERE id IN (OLD.repository_id,NEW.repository_id) ORDER BY id LOOP
 PERFORM cxt_storage_repository_reconcile(repository,false); END LOOP;
 ELSE
 FOR ns IN SELECT DISTINCT unnest(ARRAY[OLD.owner_namespace_id,NEW.owner_namespace_id]) AS id ORDER BY id LOOP
 IF ns IS NOT NULL THEN PERFORM cxt_storage_move(ns,'repository:'||NEW.id); END IF; END LOOP;
 END IF;
 RETURN NULL;
END $$;
