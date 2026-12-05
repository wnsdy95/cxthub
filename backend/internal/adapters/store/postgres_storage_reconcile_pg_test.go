//go:build postgres

package store

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// storageReconcilePerObjectPG is cxt_storage_reconcile as 0044 defined it: one
// cxt_storage_apply per differing object. It is the reference 0178's version
// must match.
const storageReconcilePerObjectPG = `CREATE OR REPLACE FUNCTION cxt_storage_reconcile(ns text, corrective boolean DEFAULT true) RETURNS void LANGUAGE plpgsql AS $$
DECLARE row record; a storage_accounts; actual bigint; stamp timestamptz;
BEGIN
 INSERT INTO storage_accounts(namespace_id) VALUES(ns) ON CONFLICT DO NOTHING;
 PERFORM 1 FROM storage_accounts WHERE namespace_id=ns FOR UPDATE;
 FOR row IN SELECT coalesce(src.object_key,old.object_key) AS key,coalesce(src.bytes,0) AS bytes
 FROM (SELECT object_key,bytes FROM storage_source_objects WHERE namespace_id=ns) src
 FULL JOIN (SELECT object_key,bytes FROM storage_usage_objects WHERE namespace_id=ns) old USING(object_key)
 WHERE src.bytes IS DISTINCT FROM old.bytes ORDER BY key LOOP
 PERFORM cxt_storage_apply(ns,row.key,row.bytes,CASE WHEN corrective THEN 'reconcile' ELSE 'ownership.changed' END,corrective);
 END LOOP;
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
END $$`

// storageOwnershipChangeReconcilePG is the ownership trigger function as 0179
// left it, before 0185: it reconciled both spaces with cxt_storage_reconcile,
// which writes one 'ownership.changed' ledger row per object.
const storageOwnershipChangeReconcilePG = `CREATE OR REPLACE FUNCTION cxt_storage_ownership_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ns text; repository text;
BEGIN
 IF TG_TABLE_NAME='repos' THEN
 FOR ns IN SELECT DISTINCT owner_namespace_id FROM repositories WHERE id IN (OLD.repository_id,NEW.repository_id) AND owner_namespace_id IS NOT NULL ORDER BY owner_namespace_id LOOP
 PERFORM cxt_storage_reconcile(ns,false); END LOOP;
 FOR repository IN SELECT id FROM repositories WHERE id IN (OLD.repository_id,NEW.repository_id) ORDER BY id LOOP
 PERFORM cxt_storage_repository_reconcile(repository,false); END LOOP;
 ELSE
 FOR ns IN SELECT DISTINCT unnest(ARRAY[OLD.owner_namespace_id,NEW.owner_namespace_id]) AS id ORDER BY id LOOP
 IF ns IS NOT NULL THEN PERFORM cxt_storage_reconcile(ns,false); END IF; END LOOP;
 END IF;
 RETURN NULL;
END $$`

// 0178's reconciliation, which updates the account once, leaves exactly what
// the per-object one of 0044 left: the same objects, the same ledger rows in the same order with the same
// running totals, one stamp per transaction, and the same account totals and
// transaction markers. It covers a space gaining a repository (0177's
// backfill), a repository moving between two spaces (a transfer), and a
// corrective pass over stale, missing and phantom objects.
//
// Since 0185 a move writes one 'ownership.changed' row per space instead of
// one per object, so the ledger of a move is compared by its sum: the number
// of objects, the summed delta and the last running total. Everything else
// still matches row for row.
func TestPGStorageReconcileMatchesThePerObjectVersion(test *testing.T) {
	objects := 1500
	if raw := os.Getenv("CXT_TEST_RECONCILE_OBJECTS"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			test.Fatal("CXT_TEST_RECONCILE_OBJECTS", raw)
		}
		objects = parsed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	storage, err := NewPostgresStore(ctx, rootProjectionIsolatedDSN(test, ctx))
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	if _, err := storage.ApplyMigrations(ctx, migrationVerificationBundlePG); err != nil {
		test.Fatal(err)
	}
	repo, home := rootPGRepo(test, ctx, storage)
	_, away := rootPGRepo(test, ctx, storage)
	var repository string
	if err := storage.pool.QueryRow(ctx, `SELECT repository_id FROM repos WHERE id=$1`, string(repo)).Scan(&repository); err != nil {
		test.Fatal(err)
	}
	exec := func(statement string, arguments ...any) {
		test.Helper()
		if _, err := storage.pool.Exec(ctx, statement, arguments...); err != nil {
			test.Fatal(statement, err)
		}
	}
	// The repository leaves its space, gains its payloads while it has none (so
	// nothing meters them), and keeps a few settings that count too.
	exec(`UPDATE repositories SET owner_namespace_id=NULL WHERE id=$1`, repository)
	exec(`INSERT INTO blobs(hash,bytes) SELECT 'sha256:'||encode(sha256(convert_to($1||i,'UTF8')),'hex'),convert_to(repeat('x',1+i%997),'UTF8') FROM generate_series(1,$2::int) i`, repository, objects)
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) SELECT $1,'doc','sha256:'||encode(sha256(convert_to($2||i,'UTF8')),'hex') FROM generate_series(1,$3::int) i`, string(repo), repository, objects)
	exec(`INSERT INTO repo_settings(repo_id,kind,data) VALUES($1,'claude','{"note":"reconcile"}') ON CONFLICT DO NOTHING`, string(repo))

	snapshot := func(tx pgx.Tx, spaces ...string) string {
		test.Helper()
		var out string
		for _, space := range spaces {
			var objectsText, ledgerText string
			var stamps int
			var current, start int64
			var reconcile, thisTransaction, reconciled bool
			if err := tx.QueryRow(ctx, `SELECT coalesce(string_agg(object_key||'='||bytes,',' ORDER BY object_key),'') FROM storage_usage_objects WHERE namespace_id=$1`, space).Scan(&objectsText); err != nil {
				test.Fatal(err)
			}
			if err := tx.QueryRow(ctx, `WITH rows AS (SELECT * FROM storage_usage_ledger WHERE namespace_id=$1 AND seq>(SELECT coalesce(max(seq),0) FROM cxt_reconcile_ledger_floor)),
 moved AS (SELECT * FROM rows WHERE reason='ownership.changed')
 SELECT coalesce((SELECT string_agg(concat_ws('|',delta_bytes,bytes_after,included_bytes,payg,plan,reason,object_key),',' ORDER BY seq) FROM rows WHERE reason<>'ownership.changed'),'')
 ||' moved '||coalesce((SELECT concat_ws('|',sum(CASE WHEN object_key LIKE '%;objects=%' THEN split_part(object_key,';objects=',2)::bigint ELSE 1 END),sum(delta_bytes),
 (SELECT bytes_after FROM moved ORDER BY seq DESC LIMIT 1),max(included_bytes),bool_or(payg),max(plan)) FROM moved),''),
 (SELECT count(DISTINCT occurred_at) FROM rows)`, space).Scan(&ledgerText, &stamps); err != nil {
				test.Fatal(err)
			}
			if err := tx.QueryRow(ctx, `SELECT current_bytes,tx_start_bytes,tx_reconcile,last_tx=txid_current(),reconciled_at IS NOT NULL FROM storage_accounts WHERE namespace_id=$1`, space).Scan(&current, &start, &reconcile, &thisTransaction, &reconciled); err != nil {
				test.Fatal(err)
			}
			out += fmt.Sprintf("%s\nobjects %s\nledger %s\nstamps %d\naccount %d %d %t %t %t\n", space, objectsText, ledgerText, stamps, current, start, reconcile, thisTransaction, reconciled)
		}
		return out
	}
	compare := func(name, statement string, spaces ...string) {
		test.Helper()
		run := func(reference bool) (string, time.Duration) {
			tx, err := storage.pool.Begin(ctx)
			if err != nil {
				test.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if reference {
				for _, reference := range []string{storageReconcilePerObjectPG, storageOwnershipChangeReconcilePG} {
					if _, err := tx.Exec(ctx, reference); err != nil {
						test.Fatal(err)
					}
				}
			}
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE cxt_reconcile_ledger_floor ON COMMIT DROP AS SELECT max(seq) AS seq FROM storage_usage_ledger`); err != nil {
				test.Fatal(err)
			}
			started := time.Now()
			if _, err := tx.Exec(ctx, statement); err != nil {
				test.Fatal(name, err)
			}
			if _, err := tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
				test.Fatal(name, "the quota check", err)
			}
			return snapshot(tx, spaces...), time.Since(started)
		}
		got, fast := run(false)
		want, slow := run(true)
		if got != want {
			test.Fatalf("%s: the current reconciliation differs from 0044's\ncurrent:\n%.2000s\n0044:\n%.2000s", name, got, want)
		}
		test.Logf("%s, %d objects: current %v, 0044 %v", name, objects, fast, slow)
	}

	compare("a space gains a repository", fmt.Sprintf(`UPDATE repositories SET owner_namespace_id='%s' WHERE id='%s'`, home, repository), home)
	exec(`UPDATE repositories SET owner_namespace_id=$1 WHERE id=$2`, home, repository)
	compare("a repository moves to another space", fmt.Sprintf(`UPDATE repositories SET owner_namespace_id='%s', slug='moved' WHERE id='%s'`, away, repository), home, away)

	// Stale, missing and phantom objects, and a total that disagrees with them.
	exec(`UPDATE storage_usage_objects SET bytes=bytes+7 WHERE namespace_id=$1 AND object_key IN (SELECT object_key FROM storage_usage_objects WHERE namespace_id=$1 ORDER BY object_key LIMIT 5)`, home)
	exec(`DELETE FROM storage_usage_objects WHERE namespace_id=$1 AND object_key IN (SELECT object_key FROM storage_usage_objects WHERE namespace_id=$1 ORDER BY object_key DESC LIMIT 3)`, home)
	exec(`INSERT INTO storage_usage_objects(namespace_id,object_key,bytes) VALUES($1,'blob:sha256:phantom',11)`, home)
	exec(`UPDATE storage_accounts SET current_bytes=current_bytes+13 WHERE namespace_id=$1`, home)
	compare("a corrective pass", fmt.Sprintf(`SELECT cxt_storage_reconcile('%s')`, home), home)
	compare("a pass with nothing to correct after one", fmt.Sprintf(`SELECT cxt_storage_reconcile('%s'); SELECT cxt_storage_reconcile('%s')`, home, home), home)
}
