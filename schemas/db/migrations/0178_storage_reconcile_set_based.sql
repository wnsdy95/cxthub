-- 0178: reconcile a space's storage in one pass.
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
-- This version computes the differences once and writes them in one
-- statement. The result is the same as before: the same storage_usage_objects
-- rows, one ledger row per changed object in object-key order with the same
-- reason, delta and running bytes_after, all stamped with the transaction's
-- first change time, the same account totals and transaction markers, the same
-- 'reconcile.balance' correction when the objects and the total disagree, and
-- the same reconciliation times. The account row is updated once for all the
-- objects, so the quota trigger checks it once.
CREATE OR REPLACE FUNCTION cxt_storage_reconcile(ns text, corrective boolean DEFAULT true) RETURNS void LANGUAGE plpgsql AS $$
DECLARE a storage_accounts; actual bigint; stamp timestamptz; total bigint; changed bigint;
BEGIN
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 SELECT * INTO a FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 stamp:=CASE WHEN a.last_tx=txid_current() THEN a.changed_at ELSE clock_timestamp() END;
 WITH diff AS MATERIALIZED (
 SELECT coalesce(src.object_key,old.object_key) AS object_key,coalesce(src.bytes,0) AS bytes,
 coalesce(src.bytes,0)-coalesce(old.bytes,0) AS delta
 FROM (SELECT object_key,bytes FROM storage_source_objects WHERE namespace_id=ns) src
 FULL JOIN (SELECT object_key,bytes FROM storage_usage_objects WHERE namespace_id=ns) old USING(object_key)
 WHERE coalesce(src.bytes,0)<>coalesce(old.bytes,0)
 ), removed AS (
 DELETE FROM storage_usage_objects u USING diff d
 WHERE u.namespace_id=ns AND u.object_key=d.object_key AND d.bytes=0
 ), kept AS (
 INSERT INTO storage_usage_objects(namespace_id,object_key,bytes)
 SELECT ns,object_key,bytes FROM diff WHERE bytes<>0
 ON CONFLICT(namespace_id,object_key) DO UPDATE SET bytes=excluded.bytes
 ), ledger AS (
 INSERT INTO storage_usage_ledger(namespace_id,delta_bytes,bytes_after,included_bytes,payg,plan,reason,object_key,occurred_at)
 SELECT ns,delta,a.current_bytes+sum(delta) OVER (ORDER BY object_key ROWS UNBOUNDED PRECEDING),a.included_bytes,a.payg,a.plan,
 CASE WHEN corrective THEN 'reconcile' ELSE 'ownership.changed' END,object_key,stamp
 FROM diff ORDER BY object_key
 )
 SELECT count(*),coalesce(sum(delta),0) INTO changed,total FROM diff;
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
