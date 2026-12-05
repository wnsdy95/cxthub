-- 0178: reconcile a space's storage with one update of its account.
--
-- 0044 applied each differing object with cxt_storage_apply, which updates
-- the space's storage_accounts row once per object. Within one transaction
-- every update leaves the earlier row version behind (it cannot be pruned
-- before the transaction ends), so each further lookup of the row walks all
-- of them: reconciling N objects took time in proportion to N squared, and the
-- deferred quota trigger queued N checks. A space that gains or loses a large
-- repository (0177's backfill, a transfer) took hours on a small database:
-- 0177 ran for well over an hour for 58,464 objects on production.
--
-- This version walks the differences once, in object-key order. It writes
-- each object by its key, adds the object's ledger row with the running total
-- kept in a variable, and updates the account row once at the end, so the
-- quota trigger checks it once. Every write is a single-row statement on a
-- key, and the comparison of the two sides is a full join, which PostgreSQL
-- runs only as a hash or merge join, so no plan can make it quadratic. (A
-- version that joined the differences to storage_usage_objects in one DELETE
-- was planned as a nested loop on stale statistics and took minutes to remove
-- 24,000 objects.)
--
-- The result is the same as before: the same storage_usage_objects rows, one
-- ledger row per changed object in object-key order with the same reason,
-- delta and running bytes_after, all stamped with the transaction's first
-- change time, the same account totals and transaction markers, the same
-- 'reconcile.balance' correction when the objects and the total disagree, and
-- the same reconciliation times.
CREATE OR REPLACE FUNCTION cxt_storage_reconcile(ns text, corrective boolean DEFAULT true) RETURNS void LANGUAGE plpgsql AS $$
DECLARE row record; a storage_accounts; actual bigint; stamp timestamptz; why text; total bigint:=0; changed bigint:=0;
BEGIN
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 SELECT * INTO a FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 why:=CASE WHEN corrective THEN 'reconcile' ELSE 'ownership.changed' END;
 FOR row IN SELECT coalesce(src.object_key,old.object_key) AS key,coalesce(src.bytes,0) AS bytes,
 coalesce(src.bytes,0)-coalesce(old.bytes,0) AS delta
 FROM (SELECT object_key,bytes FROM storage_source_objects WHERE namespace_id=ns) src
 FULL JOIN (SELECT object_key,bytes FROM storage_usage_objects WHERE namespace_id=ns) old USING(object_key)
 WHERE coalesce(src.bytes,0)<>coalesce(old.bytes,0) ORDER BY key LOOP
 IF row.bytes=0 THEN
 DELETE FROM storage_usage_objects WHERE namespace_id=ns AND object_key=row.key;
 ELSE
 INSERT INTO storage_usage_objects(namespace_id,object_key,bytes) VALUES(ns,row.key,row.bytes)
 ON CONFLICT(namespace_id,object_key) DO UPDATE SET bytes=excluded.bytes;
 END IF;
 total:=total+row.delta;
 changed:=changed+1;
 INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,object_key,occurred_at)
 VALUES(ns,row.delta,a.current_bytes+total,a.included_bytes,a.payg,a.plan,why,row.key,stamp);
 END LOOP;
 IF changed>0 THEN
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
