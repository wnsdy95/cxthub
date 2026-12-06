//go:build postgres

package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// storage_over_limit.sql recounts what each account holds from what is
// stored, not from what its account counts, and lists the accounts past
// their limit: here a space whose plan includes 100 bytes and that holds a
// session report, and not its repository, which is within Free. An object
// the account counts that nothing stores (a stale count) is not in the
// recount. (TestPGContentMeasureRunsReadOnlyOnThisSchema runs every statement
// of the script read-only.)
func TestPGStorageOverLimitRecountsFromWhatIsStored(t *testing.T) {
	st, ctx := chunkReusePG(t)
	repo, namespace := rootPGRepo(t, ctx, st)
	var repository string
	if err := st.pool.QueryRow(ctx, `SELECT repository_id FROM repos WHERE id=$1`, string(repo)).Scan(&repository); err != nil {
		t.Fatal(err)
	}
	exec := func(statement string, arguments ...any) {
		t.Helper()
		if _, err := st.pool.Exec(ctx, statement, arguments...); err != nil {
			t.Fatal(statement, err)
		}
	}
	exec(`SELECT cxt_billing_put_repository_policy($1,'free',1073741824)`, repository)
	exec(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
		VALUES($1,'claude','over-limit','dev:over-limit',jsonb_build_object('records',repeat('r',300)),'sha256:'||repeat('a',64),1,now(),now())`, string(repo))
	var report int64
	if err := st.pool.QueryRow(ctx, `SELECT octet_length(body::text) FROM anchored_sessions WHERE repo_id=$1`, string(repo)).Scan(&report); err != nil {
		t.Fatal(err)
	}
	// A stale count the recount leaves out, and a plan of 100 bytes.
	exec(`SELECT cxt_storage_apply($1,'blob:stale',5000,'test',true)`, namespace)
	exec(`UPDATE storage_accounts SET plan='free', included_bytes=100 WHERE namespace_id=$1`, namespace)
	t.Cleanup(func() {
		_, _ = st.pool.Exec(ctx, `UPDATE storage_accounts SET plan=NULL, included_bytes=0 WHERE namespace_id=$1`, namespace)
		_, _ = st.pool.Exec(ctx, `SELECT cxt_storage_apply($1,'blob:stale',0,'test',true)`, namespace)
		_, _ = st.pool.Exec(ctx, `DELETE FROM anchored_sessions WHERE repo_id=$1`, string(repo))
	})

	statements := contentMeasureStatements(t, filepath.Join(contentMeasureDir, "storage_over_limit.sql"))
	listed := func(marker string) map[string][]any {
		t.Helper()
		for _, statement := range statements {
			if !strings.Contains(statement, marker) {
				continue
			}
			tx, err := st.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			rows, err := tx.Query(ctx, statement)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string][]any{}
			for rows.Next() {
				values, err := rows.Values()
				if err != nil {
					t.Fatal(err)
				}
				out[values[0].(string)] = values
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			return out
		}
		t.Fatalf("the script has no statement with %q", marker)
		return nil
	}
	spaces := listed("SELECT namespace_id, plan, counted, recounted")
	row, ok := spaces[namespace]
	if !ok {
		t.Fatalf("a space past its 100 bytes is not listed: %v", spaces)
	}
	if counted, recounted := row[2].(int64), row[3].(int64); recounted != report || counted <= recounted {
		t.Fatalf("the space: counted %d, recounted %d, want the report's %d recounted and the stale count left out", counted, recounted, report)
	}
	if _, ok := listed("SELECT repository_id, owner_namespace_id, plan")[repository]; ok {
		t.Fatal("a repository within Free is listed")
	}
}
