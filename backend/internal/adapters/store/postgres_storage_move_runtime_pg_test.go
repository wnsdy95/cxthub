//go:build postgres

package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// runtimeStorageRightsPG are the rights the server's runtime account holds on
// the space storage tables in production (as the billing runtime test of the
// app package states them): it may change only what is measured.
var runtimeStorageRightsPG = []string{
	"GRANT INSERT (namespace_id) ON storage_accounts TO %s",
	"GRANT UPDATE (reconciled_at, reconcile_after, current_bytes, changed_at, last_tx, tx_start_bytes, tx_reconcile) ON storage_accounts TO %s",
	"GRANT INSERT, UPDATE, DELETE ON storage_usage_objects TO %s",
	"GRANT INSERT (namespace_id, delta_bytes, bytes_after, included_bytes, payg, plan, reason, object_key, occurred_at) ON storage_usage_ledger TO %s",
	"GRANT USAGE ON SEQUENCE storage_usage_ledger_seq_seq TO %s",
}

// A repository moves to another space, and a repo to a repository of another
// space, as the server's runtime account: with the rights production gives it
// on the storage tables and what the rights scripts of 0175 and 0179 to 0182
// add, and nothing more on them. The account may write every other table, so
// only the storage rights decide. A move into a space not yet measured is the
// space's first, corrective reconciliation. Then the repository is made
// public and private again, which counts its space again (0204).
func TestPGStorageMoveAsTheRuntimeAccount(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	storage, err := NewPostgresStore(ctx, rootProjectionIsolatedDSN(test, ctx))
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	if _, err := storage.ApplyMigrations(ctx, migrationVerificationBundlePG); err != nil {
		test.Fatal(err)
	}
	exec := func(statement string, arguments ...any) {
		test.Helper()
		if _, err := storage.pool.Exec(ctx, statement, arguments...); err != nil {
			test.Fatal(statement, err)
		}
	}

	role := domain.NewID("cxt_runtime_move_")
	quoted := pgx.Identifier{role}.Sanitize()
	exec("CREATE ROLE " + quoted + " NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE")
	test.Cleanup(func() {
		_, _ = storage.pool.Exec(context.Background(), "DROP OWNED BY "+quoted)
		_, _ = storage.pool.Exec(context.Background(), "DROP ROLE "+quoted)
	})
	exec("GRANT USAGE ON SCHEMA public TO " + quoted)
	exec("GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO " + quoted)
	exec("GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO " + quoted)
	exec("REVOKE ALL ON storage_accounts, storage_usage_objects, storage_usage_ledger, storage_repository_accounts, storage_repository_objects, storage_repository_ledger FROM " + quoted)
	exec("GRANT SELECT ON storage_accounts, storage_usage_objects, storage_usage_ledger TO " + quoted)
	for _, grant := range runtimeStorageRightsPG {
		exec(strings.ReplaceAll(grant, "%s", quoted))
	}
	for _, path := range []string{runtimeRights0175, runtimeRights0179, runtimeRights0180, runtimeRights0181, runtimeRights0182} {
		script, err := os.ReadFile(path)
		if err != nil {
			test.Fatal(err)
		}
		exec(string(script))
	}

	repo, home := rootPGRepo(test, ctx, storage)
	_, away := rootPGRepo(test, ctx, storage)
	var repository string
	if err := storage.pool.QueryRow(ctx, `SELECT repository_id FROM repos WHERE id=$1`, string(repo)).Scan(&repository); err != nil {
		test.Fatal(err)
	}
	exec(`UPDATE repositories SET slug='runtime-mover' WHERE id=$1`, repository)
	exec(`INSERT INTO blobs(hash,bytes) SELECT 'sha256:'||encode(sha256(convert_to('runtime'||i,'UTF8')),'hex'),convert_to(repeat('z',1+i%97),'UTF8') FROM generate_series(1,40) i`)
	exec(`INSERT INTO repo_blobs(repo_id,kind,hash) SELECT $1,'doc','sha256:'||encode(sha256(convert_to('runtime'||i,'UTF8')),'hex') FROM generate_series(1,40) i`, string(repo))
	spare := domain.Repository{ID: domain.NewID("ws_"), OwnerNamespaceID: away, Name: "spare", Slug: "runtime-spare", CreatedAt: time.Now().UTC()}
	if err := storage.pool.QueryRow(ctx, `SELECT user_id,slug FROM namespaces WHERE id=$1`, away).Scan(&spare.OwnerID, &spare.OwnerUsername); err != nil {
		test.Fatal(err)
	}
	if err := storage.CreateRepository(ctx, spare); err != nil {
		test.Fatal(err)
	}

	asRuntime := func(statement string, arguments ...any) error {
		test.Helper()
		tx, err := storage.pool.Begin(ctx)
		if err != nil {
			test.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+quoted); err != nil {
			test.Fatal(err)
		}
		if _, err := tx.Exec(ctx, statement, arguments...); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	balanced := func(step string) {
		test.Helper()
		var off int64
		if err := storage.pool.QueryRow(ctx, `SELECT count(*) FROM storage_accounts a WHERE a.namespace_id IN ($1,$2)
 AND a.current_bytes<>(SELECT coalesce(sum(bytes),0) FROM storage_usage_objects u WHERE u.namespace_id=a.namespace_id)`, home, away).Scan(&off); err != nil || off != 0 {
			test.Fatalf("%s: %d spaces whose account is not the sum of their objects (%v)", step, off, err)
		}
	}
	denied := func(err error) bool {
		var pgErr *pgconn.PgError
		return errors.As(err, &pgErr) && pgErr.Code == "42501"
	}
	run := func(step, statement string, arguments ...any) {
		test.Helper()
		if err := asRuntime(statement, arguments...); err != nil {
			if denied(err) {
				var pgErr *pgconn.PgError
				errors.As(err, &pgErr)
				test.Fatalf("%s as the runtime account: permission denied: %v (in %s)", step, err, pgErr.Where)
			}
			test.Fatalf("%s as the runtime account: %v", step, err)
		}
		balanced(step)
	}

	run("a transfer between measured spaces", `UPDATE repositories SET owner_namespace_id=$1 WHERE id=$2`, away, repository)
	run("a transfer back", `UPDATE repositories SET owner_namespace_id=$1, slug='runtime-mover-back' WHERE id=$2`, home, repository)
	run("a repo that joins a repository of another space", `UPDATE repos SET repository_id=$1 WHERE id=$2`, spare.ID, string(repo))
	run("the repo back", `UPDATE repos SET repository_id=$1 WHERE id=$2`, repository, string(repo))
	exec(`UPDATE storage_accounts SET measured=false WHERE namespace_id=$1`, away)
	run("a transfer into a space not yet measured", `UPDATE repositories SET owner_namespace_id=$1, slug='runtime-mover-unmeasured' WHERE id=$2`, away, repository)

	// Made public, the repository leaves its space's sum; private, it comes
	// back (0204).
	held := func() int64 {
		test.Helper()
		var n int64
		if err := storage.pool.QueryRow(ctx, `SELECT current_bytes FROM storage_accounts WHERE namespace_id=$1`, away).Scan(&n); err != nil {
			test.Fatal(err)
		}
		return n
	}
	before := held()
	run("a repository made public", `UPDATE repositories SET visibility='public' WHERE id=$1`, repository)
	if held() >= before {
		test.Fatalf("made public: the space holds %d, before %d", held(), before)
	}
	run("a repository made private", `UPDATE repositories SET visibility='private' WHERE id=$1`, repository)
	if held() != before {
		test.Fatalf("made private: the space holds %d, before %d", held(), before)
	}
}
