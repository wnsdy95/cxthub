//go:build postgres

package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// storage_newly_over.sql finds a repository that holds no more than Free's
// 1 GiB as counted today and more once its summaries and kept reports count:
// here a summary stored before 0189 (taken out of the accounts as 0189 found
// it), in a repository filled to just under its limit. What an account
// already counts is not added again. (TestPGContentMeasureRunsReadOnlyOnThisSchema
// runs every statement of the script read-only.)
func TestPGStorageNewlyOverFindsWhatWouldGoOver(t *testing.T) {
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
	exec(`SELECT cxt_billing_put_repository_policy($1,'free',$2)`, repository, domain.GiB)
	exec(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
		VALUES($1,'claude','newly-over','dev:newly-over','{"records":1}','sha256:'||repeat('a',64),1,now(),now())`, string(repo))
	exec(`INSERT INTO anchored_session_summaries(repo_id,provider,session_id,commit_sha,body,body_hash,created_at,updated_at)
		VALUES($1,'claude','newly-over',repeat('1',40),jsonb_build_object('done',repeat('x',500)),'sha256:'||repeat('b',64),now(),now())`, string(repo))
	key := "summary:" + string(repo) + ":claude:newly-over:" + strings.Repeat("1", 40)
	exec(`SELECT cxt_storage_repository_apply($1,$2,0,'test')`, repository, key)
	exec(`SELECT cxt_storage_apply($1,$2,0,'test')`, namespace, key)
	exec(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2-(SELECT current_bytes FROM storage_repository_accounts WHERE repository_id=$1)-100,'test')`, repository, domain.GiB)

	statements := contentMeasureStatements(t, filepath.Join(contentMeasureDir, "storage_newly_over.sql"))
	listed := func() bool {
		t.Helper()
		for _, statement := range statements {
			if !strings.Contains(statement, "SELECT a.repository_id, w.owner_namespace_id") {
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
			found := false
			for rows.Next() {
				values, err := rows.Values()
				if err != nil {
					t.Fatal(err)
				}
				if values[0] == repository {
					found = true
				}
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			return found
		}
		t.Fatal("the script lists no repositories")
		return false
	}
	if !listed() {
		t.Fatal("a repository that the summary takes past Free is not listed")
	}
	// Counted, the summary is not added again: the repository is over, not
	// newly over.
	exec(`SELECT cxt_storage_repository_apply($1,$2,(SELECT octet_length(body::text) FROM anchored_session_summaries WHERE repo_id=$3),'test',true)`, repository, key, string(repo))
	if listed() {
		t.Fatal("a summary already counted is counted again")
	}
	exec(`DELETE FROM anchored_sessions WHERE repo_id=$1`, string(repo))
}
