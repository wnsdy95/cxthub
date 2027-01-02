//go:build postgres

package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 0204 on a database whose space counted a public repository: the space's
// account drops what only the public repository holds, in one ledger row,
// and another space is left as it was. Made private after, the repository
// counts in its space again.
func TestPGPublicRepositoryLeavesItsSpaceAt0204(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	storage, err := NewPostgresStore(ctx, rootProjectionIsolatedDSN(test, ctx))
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	const bundle = "../../../../schemas/db/migrations"
	earlier := test.TempDir()
	entries, err := os.ReadDir(bundle)
	if err != nil {
		test.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" || entry.Name() >= "0204" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(bundle, entry.Name()))
		if err != nil {
			test.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(earlier, entry.Name()), raw, 0600); err != nil {
			test.Fatal(err)
		}
	}
	if n, err := storage.ApplyMigrations(ctx, earlier); err != nil || n != 202 {
		test.Fatal("migrate a fresh database to 0203", n, err)
	}
	exec := func(statement string, arguments ...any) {
		test.Helper()
		if _, err := storage.pool.Exec(ctx, statement, arguments...); err != nil {
			test.Fatal(statement, err)
		}
	}
	number := func(query string, arguments ...any) int64 {
		test.Helper()
		var n int64
		if err := storage.pool.QueryRow(ctx, query, arguments...).Scan(&n); err != nil {
			test.Fatal(query, err)
		}
		return n
	}
	space := func(ns string) int64 {
		return number(`SELECT current_bytes FROM storage_accounts WHERE namespace_id=$1`, ns)
	}
	open, home := rootPGRepo(test, ctx, storage)
	kept, away := rootPGRepo(test, ctx, storage)
	exec(`INSERT INTO blobs(hash,bytes) SELECT 'sha256:'||encode(sha256(convert_to('public0204'||i,'UTF8')),'hex'),convert_to(repeat('p',100*i),'UTF8') FROM generate_series(1,3) i`)
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) SELECT $1,'doc','sha256:'||encode(sha256(convert_to('public0204'||i,'UTF8')),'hex') FROM generate_series(1,2) i`, string(open))
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) SELECT $1,'doc','sha256:'||encode(sha256(convert_to('public0204'||i,'UTF8')),'hex') FROM generate_series(3,3) i`, string(kept))
	// Before 0204 a public repository counts in its space.
	exec(`UPDATE repositories SET visibility='public' WHERE id=(SELECT repository_id FROM repos WHERE id=$1)`, string(open))
	if space(home) != 300 || space(away) != 300 {
		test.Fatalf("before 0204: home %d, away %d", space(home), space(away))
	}

	// 0204 and every later migration (0205 adds the computer-name setting, 0206
	// the identity provider groups, 0207 what they give access to, 0208 the archive
	// of deletions, 0209 what became of e-mails, 0210 the packs of the session
	// search, 0211 the plans deletions paused, 0212 GitHub teams as groups,
	// 0213 how reading GitHub teams goes, 0214 the end of deleted audit logs, 0215 the names of what is deleted for good,
	// 0216 the trials, 0217 who shows what is not pushed).
	if n, err := storage.ApplyMigrations(ctx, bundle); err != nil || n != 14 {
		test.Fatal("apply 0204 to 0217", n, err)
	}
	if err := storage.VerifyMigrations(ctx, bundle); err != nil {
		test.Fatal(err)
	}
	if space(home) != 0 || space(away) != 300 {
		test.Fatalf("after 0204: home %d (want 0), away %d (want 300)", space(home), space(away))
	}
	if rows := number(`SELECT count(*) FROM storage_usage_ledger WHERE namespace_id=$1 AND reason='visibility.changed' AND object_key='migration:0204;objects=2' AND delta_bytes=-300`, home); rows != 1 {
		test.Fatal("the ledger rows of 0204 for the space", rows)
	}
	if rows := number(`SELECT count(*) FROM storage_usage_ledger WHERE namespace_id=$1 AND reason='visibility.changed'`, away); rows != 0 {
		test.Fatal("0204 wrote to a space without a public repository", rows)
	}
	if held := number(`SELECT current_bytes FROM storage_repository_accounts WHERE repository_id=(SELECT repository_id FROM repos WHERE id=$1)`, string(open)); held != 300 {
		test.Fatal("the public repository's own account", held)
	}
	exec(`UPDATE repositories SET visibility='private' WHERE id=(SELECT repository_id FROM repos WHERE id=$1)`, string(open))
	if space(home) != 300 {
		test.Fatal("made private after 0204", space(home))
	}
}
