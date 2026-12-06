//go:build postgres

package store

import (
	"crypto/sha256"
	"fmt"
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

// S5 of storage_over_limit.sql measures the documents that only kept
// replaced reports name, with their chunks by the finalization jobs'
// manifests: a document a stored report also names is not among them, nor
// a chunk such a document needs too.
func TestPGStorageOverLimitMeasuresDocumentsOnlyKeptReportsName(t *testing.T) {
	st, ctx := chunkReusePG(t)
	repo, _ := rootPGRepo(t, ctx, st)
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
	hash := func(name string) string {
		return "sha256:" + fmt.Sprintf("%x", sha256.Sum256([]byte(t.Name()+name)))
	}
	bodies := map[string]string{"live": strings.Repeat("a", 100), "kept": strings.Repeat("b", 300), "kept-chunk": strings.Repeat("c", 700), "shared-chunk": strings.Repeat("d", 1100)}
	for name, body := range bodies {
		kind := "doc"
		if strings.HasSuffix(name, "chunk") {
			kind = "chunk"
		}
		exec(`INSERT INTO blobs(hash,bytes) VALUES($1,$2) ON CONFLICT DO NOTHING`, hash(name), []byte(body))
		exec(`INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,$2,$3)`, string(repo), kind, hash(name))
	}
	parts := func(names ...string) string {
		var list []string
		for _, name := range names {
			list = append(list, `{"doc":"`+hash(name)+`"}`)
		}
		return `{"content":{"parts":[` + strings.Join(list, ",") + `]}}`
	}
	exec(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
		VALUES($1,'claude','kept-only','dev:kept-only',$2::jsonb,'sha256:'||repeat('a',64),2,now(),now())`, string(repo), parts("live"))
	exec(`INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
		VALUES($1,'claude','kept-only',1,'dev:kept-only',$2::jsonb,'sha256:'||repeat('b',64),now(),now(),now(),2)`, string(repo), parts("live", "kept"))
	for i, job := range []struct{ doc, chunks string }{{"live", `["` + hash("shared-chunk") + `"]`}, {"kept", `["` + hash("kept-chunk") + `","` + hash("shared-chunk") + `"]`}} {
		exec(`INSERT INTO doc_finalization_jobs(repo_id,id,payload,state,created_at,next_attempt,lease_until) VALUES($1,$2,convert_to($3,'UTF8'),'completed',now(),now(),now())`,
			string(repo), fmt.Sprintf("job-%d", i), `{"doc_hash":"`+hash(job.doc)+`","manifest":{"chunks":`+job.chunks+`}}`)
	}
	t.Cleanup(func() {
		_, _ = st.pool.Exec(ctx, `DELETE FROM doc_finalization_jobs WHERE repo_id=$1`, string(repo))
		_, _ = st.pool.Exec(ctx, `DELETE FROM anchored_session_replaced_reports WHERE repo_id=$1`, string(repo))
		_, _ = st.pool.Exec(ctx, `DELETE FROM anchored_sessions WHERE repo_id=$1`, string(repo))
		_, _ = st.pool.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1`, string(repo))
	})

	for _, statement := range contentMeasureStatements(t, filepath.Join(contentMeasureDir, "storage_over_limit.sql")) {
		if !strings.Contains(statement, "FROM per_repository ORDER BY bytes DESC") {
			continue
		}
		tx, err := st.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		var documents, documentBytes, chunkBytes, bytes int64
		err = tx.QueryRow(ctx, `SELECT documents, document_bytes, chunk_bytes, bytes FROM (`+statement+`) s WHERE repository_id=$1`, repository).Scan(&documents, &documentBytes, &chunkBytes, &bytes)
		if err != nil {
			t.Fatal(err)
		}
		if documents != 1 || documentBytes != int64(len(bodies["kept"])) || chunkBytes != int64(len(bodies["kept-chunk"])) || bytes != documentBytes+chunkBytes {
			t.Fatalf("kept only: %d documents, %d document bytes, %d chunk bytes, %d in all", documents, documentBytes, chunkBytes, bytes)
		}
		return
	}
	t.Fatal("the script lists no repositories for documents only kept reports name")
}
