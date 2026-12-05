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
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A repository that changes space (0185) leaves each space's account equal to
// the sum of its objects, keeps the total of the two spaces, writes one
// 'ownership.changed' ledger row per space that names the repository, the
// number of objects and the byte delta, and leaves nothing for a second
// reconciliation to change. CXT_TEST_TRANSFER_OBJECTS sets the number of
// objects (default 2000); the test logs how long the move took with 0185 and
// with the per-object ledger of 0178, and how many ledger rows each wrote.
func TestPGStorageMoveWritesOneSummaryRowPerSpace(test *testing.T) {
	objects := 2000
	if raw := os.Getenv("CXT_TEST_TRANSFER_OBJECTS"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			test.Fatal("CXT_TEST_TRANSFER_OBJECTS", raw)
		}
		objects = parsed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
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
	// The repository gains its payloads outside any space, as 0178's test
	// does, and then joins its space.
	exec(`UPDATE repositories SET owner_namespace_id=NULL, slug='travelling' WHERE id=$1`, repository)
	exec(`INSERT INTO blobs(hash,bytes) SELECT 'sha256:'||encode(sha256(convert_to($1||i,'UTF8')),'hex'),convert_to(repeat('x',1+i%997),'UTF8') FROM generate_series(1,$2::int) i`, repository, objects)
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) SELECT $1,'doc','sha256:'||encode(sha256(convert_to($2||i,'UTF8')),'hex') FROM generate_series(1,$3::int) i`, string(repo), repository, objects)
	exec(`INSERT INTO repo_settings(repo_id,kind,data) VALUES($1,'claude','{"note":"move"}') ON CONFLICT DO NOTHING`, string(repo))
	exec(`UPDATE repositories SET owner_namespace_id=$1 WHERE id=$2`, home, repository)

	type space struct {
		current, objects, sum int64
		ledger                int64
	}
	read := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, ns string) space {
		test.Helper()
		var s space
		if err := q.QueryRow(ctx, `SELECT coalesce((SELECT current_bytes FROM storage_accounts WHERE namespace_id=$1),0),
 (SELECT count(*) FROM storage_usage_objects WHERE namespace_id=$1),(SELECT coalesce(sum(bytes),0) FROM storage_usage_objects WHERE namespace_id=$1),
 (SELECT count(*) FROM storage_usage_ledger WHERE namespace_id=$1)`, ns).Scan(&s.current, &s.objects, &s.sum, &s.ledger); err != nil {
			test.Fatal(err)
		}
		return s
	}
	matchesSource := func(ns string) {
		test.Helper()
		var differ int64
		if err := storage.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT object_key,bytes FROM storage_source_objects WHERE namespace_id=$1) src
 FULL JOIN (SELECT object_key,bytes FROM storage_usage_objects WHERE namespace_id=$1) old USING(object_key) WHERE src.bytes IS DISTINCT FROM old.bytes`, ns).Scan(&differ); err != nil || differ != 0 {
			test.Fatal("the objects of", ns, "differ from their source", differ, err)
		}
	}
	summary := func(ns string, after int64) (string, int64, int64) {
		test.Helper()
		var key string
		var delta, bytesAfter int64
		if err := storage.pool.QueryRow(ctx, `SELECT object_key,delta_bytes,bytes_after FROM storage_usage_ledger WHERE namespace_id=$1 AND seq>$2 AND reason='ownership.changed'`, ns, after).Scan(&key, &delta, &bytesAfter); err != nil {
			test.Fatal("one ownership.changed row in", ns, err)
		}
		return key, delta, bytesAfter
	}
	var floor int64
	if err := storage.pool.QueryRow(ctx, `SELECT max(seq) FROM storage_usage_ledger`).Scan(&floor); err != nil {
		test.Fatal(err)
	}
	homeBefore, awayBefore := read(storage.pool, home), read(storage.pool, away)
	if homeBefore.objects != int64(objects)+1 || homeBefore.current != homeBefore.sum {
		test.Fatalf("the space before the move: %+v", homeBefore)
	}
	moved := homeBefore.objects

	// The same move with 0178's per-object ledger, rolled back, for the time
	// and the rows it writes.
	measure := func(reference bool) (time.Duration, int64) {
		tx, err := storage.pool.Begin(ctx)
		if err != nil {
			test.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if reference {
			if _, err := tx.Exec(ctx, storageOwnershipChangeReconcilePG); err != nil {
				test.Fatal(err)
			}
		}
		started := time.Now()
		if _, err := tx.Exec(ctx, `UPDATE repositories SET owner_namespace_id=$1 WHERE id=$2`, away, repository); err != nil {
			test.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
			test.Fatal(err)
		}
		took := time.Since(started)
		var rows int64
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM storage_usage_ledger WHERE seq>$1`, floor).Scan(&rows); err != nil {
			test.Fatal(err)
		}
		return took, rows
	}
	slow, slowRows := measure(true)
	fast, fastRows := measure(false)
	test.Logf("moving %d objects: 0185 %v and %d ledger rows, 0178 %v and %d ledger rows", moved, fast, fastRows, slow, slowRows)
	if slowRows != 2*moved || fastRows != 2 {
		test.Fatalf("ledger rows of a move: 0178 %d, 0185 %d, for %d objects", slowRows, fastRows, moved)
	}

	// The move itself.
	exec(`UPDATE repositories SET owner_namespace_id=$1 WHERE id=$2`, away, repository)
	homeAfter, awayAfter := read(storage.pool, home), read(storage.pool, away)
	for name, s := range map[string]space{"old space": homeAfter, "new space": awayAfter} {
		if s.current != s.sum {
			test.Fatalf("%s: account %d, objects %d", name, s.current, s.sum)
		}
	}
	if homeAfter.current+awayAfter.current != homeBefore.current+awayBefore.current {
		test.Fatalf("the two spaces held %d and %d before, %d and %d after", homeBefore.current, awayBefore.current, homeAfter.current, awayAfter.current)
	}
	if homeAfter.objects != 0 || awayAfter.objects != awayBefore.objects+moved {
		test.Fatalf("objects after the move: old %d, new %d (was %d)", homeAfter.objects, awayAfter.objects, awayBefore.objects)
	}
	matchesSource(home)
	matchesSource(away)
	wantKey := fmt.Sprintf("repository:%s;objects=%d", repository, moved)
	if key, delta, after := summary(home, floor); key != wantKey || delta != -homeBefore.current || after != homeAfter.current {
		test.Fatalf("old space row: %s %d %d", key, delta, after)
	}
	if key, delta, after := summary(away, floor); key != wantKey || delta != homeBefore.current || after != awayAfter.current {
		test.Fatalf("new space row: %s %d %d", key, delta, after)
	}
	if homeAfter.ledger != homeBefore.ledger+1 || awayAfter.ledger != awayBefore.ledger+1 {
		test.Fatalf("ledger rows: old %d -> %d, new %d -> %d", homeBefore.ledger, homeAfter.ledger, awayBefore.ledger, awayAfter.ledger)
	}

	// A second reconciliation, of either kind, finds nothing to change.
	for _, statement := range []string{
		fmt.Sprintf(`SELECT cxt_storage_move('%s','repository:%s'), cxt_storage_move('%s','repository:%s')`, home, repository, away, repository),
		fmt.Sprintf(`SELECT cxt_storage_reconcile('%s'), cxt_storage_reconcile('%s')`, home, away),
	} {
		exec(statement)
		if h, a := read(storage.pool, home), read(storage.pool, away); h != homeAfter || a != awayAfter {
			test.Fatalf("%s changed %+v %+v into %+v %+v", statement, homeAfter, awayAfter, h, a)
		}
	}

	// A repo that joins a repository of another space is named as a repo.
	spare := domain.Repository{ID: domain.NewID("ws_"), OwnerNamespaceID: home, Name: "spare", Slug: "spare", CreatedAt: time.Now().UTC()}
	if err := storage.pool.QueryRow(ctx, `SELECT user_id,slug FROM namespaces WHERE id=$1`, home).Scan(&spare.OwnerID, &spare.OwnerUsername); err != nil {
		test.Fatal(err)
	}
	if err := storage.CreateRepository(ctx, spare); err != nil {
		test.Fatal(err)
	}
	if err := storage.pool.QueryRow(ctx, `SELECT max(seq) FROM storage_usage_ledger`).Scan(&floor); err != nil {
		test.Fatal(err)
	}
	exec(`UPDATE repos SET repository_id=$1 WHERE id=$2`, spare.ID, string(repo))
	wantKey = fmt.Sprintf("repo:%s;objects=%d", repo, moved)
	if key, delta, _ := summary(home, floor); key != wantKey || delta != homeBefore.current {
		test.Fatalf("a repo that joins a repository: %s %d", key, delta)
	}
	if key, delta, _ := summary(away, floor); key != wantKey || delta != -homeBefore.current {
		test.Fatalf("a repo that leaves a repository: %s %d", key, delta)
	}
	exec(`UPDATE repos SET repository_id=$1 WHERE id=$2`, repository, string(repo))

	// Objects another repository of the new space already holds are counted
	// there once: the move names only the objects that changed.
	spareRepo := domain.HashContent([]byte(spare.ID))
	if _, err := storage.PutRepo(ctx, domain.Repo{ID: spareRepo, RepositoryID: spare.ID}); err != nil {
		test.Fatal(err)
	}
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) SELECT $1,'doc',hash FROM repo_blobs WHERE repo_id=$2 AND kind='doc' ORDER BY hash LIMIT 3`, string(spareRepo), string(repo))
	if err := storage.pool.QueryRow(ctx, `SELECT max(seq) FROM storage_usage_ledger`).Scan(&floor); err != nil {
		test.Fatal(err)
	}
	exec(`UPDATE repositories SET owner_namespace_id=$1 WHERE id=$2`, home, repository)
	if key, _, _ := summary(home, floor); key != fmt.Sprintf("repository:%s;objects=%d", repository, moved-3) {
		test.Fatalf("a move into a space that holds 3 of its objects: %s", key)
	}
	for _, ns := range []string{home, away} {
		matchesSource(ns)
		if s := read(storage.pool, ns); s.current != s.sum {
			test.Fatalf("%s: account %d, objects %d", ns, s.current, s.sum)
		}
	}
	if a := read(storage.pool, away); a.objects != awayBefore.objects {
		test.Fatalf("the space the repository left holds %d objects, %d before it came", a.objects, awayBefore.objects)
	}
}
