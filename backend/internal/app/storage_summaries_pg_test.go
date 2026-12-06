//go:build postgres

package app

import (
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Since 0189 a session's summaries and the reports the server keeps after a
// replacement count in the repository's account and its space's, as session
// reports and notes do: an upload and a change of the body count at once,
// a delete (also with the session) stops counting, and a reconciliation
// agrees with what was counted. What was stored before 0189 counts from the
// account's next reconciliation. Past Free's limit, a summary and a kept
// report are refused like any other upload.
func TestPGStorageCountsSummariesAndKeptReports(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	owner, personal := billingStoreUser(t, f.ids, "summaries")
	x, err := f.ids.CreateRepository(ctx, owner, "summaries-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	a := f.bind(x.ID)
	size := func(table, where string, args ...any) int64 {
		t.Helper()
		return f.bytes(`SELECT coalesce(sum(octet_length(body::text)),0) FROM `+table+` WHERE `+where, args...)
	}
	session := func(id string) {
		t.Helper()
		f.must(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
			VALUES ($1,'claude',$2,$3,$4::jsonb,$5,2,now(),now())`, string(a), id, owner.ID, repositoryStorageSession, "sha256:"+strings.Repeat("a", 64))
	}
	summary := func(id, commit, text string) error {
		return f.exec(`INSERT INTO anchored_session_summaries(repo_id,provider,session_id,commit_sha,body,body_hash,created_at,updated_at)
			VALUES ($1,'claude',$2,$3,jsonb_build_object('done',$4::text),$5,now(),now())
			ON CONFLICT (repo_id,provider,session_id,commit_sha) DO UPDATE SET body=EXCLUDED.body`, string(a), id, commit, text, "sha256:"+strings.Repeat("b", 64))
	}
	kept := func(id string, revision int, text string) error {
		return f.exec(`INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
			VALUES ($1,'claude',$2,$3::bigint,$4,jsonb_build_object('records',$5::text),$6,now(),now(),now(),$3::bigint+1)`, string(a), id, revision, owner.ID, text, "sha256:"+strings.Repeat("c", 64))
	}
	counts := func() [2]int64 { return [2]int64{f.repository(x.ID), f.space(personal.ID)} }
	same := func(what string, want int64) {
		t.Helper()
		if got := counts(); got != [2]int64{want, want} {
			t.Fatalf("%s: repository and space %v, want %d each", what, got, want)
		}
	}

	session("s-summarized")
	reports := size("anchored_sessions", "repo_id=$1", string(a))
	same("a session report", reports)
	for _, commit := range []string{strings.Repeat("1", 40), strings.Repeat("2", 40)} {
		if err := summary("s-summarized", commit, "what was done at "+commit); err != nil {
			t.Fatal(err)
		}
	}
	if err := kept("s-summarized", 1, strings.Repeat("r", 300)); err != nil {
		t.Fatal(err)
	}
	summaries := size("anchored_session_summaries", "repo_id=$1", string(a))
	keptBytes := size("anchored_session_replaced_reports", "repo_id=$1", string(a))
	if summaries == 0 || keptBytes < 300 {
		t.Fatalf("the fixture stored %d and %d bytes", summaries, keptBytes)
	}
	same("summaries and a kept report", reports+summaries+keptBytes)
	for _, key := range []string{"summary:" + string(a) + ":claude:s-summarized:" + strings.Repeat("1", 40), "kept:" + string(a) + ":claude:s-summarized:1"} {
		if v := f.bytes(`SELECT (SELECT count(*) FROM storage_repository_objects WHERE repository_id=$1 AND object_key=$3)
			+(SELECT count(*) FROM storage_usage_objects WHERE namespace_id=$2 AND object_key=$3)`, x.ID, personal.ID, key); v != 2 {
			t.Fatalf("object %s is in %d of the two accounts", key, v)
		}
	}
	// A summary written again counts its new size.
	if err := summary("s-summarized", strings.Repeat("1", 40), strings.Repeat("longer ", 40)); err != nil {
		t.Fatal(err)
	}
	summaries = size("anchored_session_summaries", "repo_id=$1", string(a))
	same("a longer summary", reports+summaries+keptBytes)

	// A reconciliation agrees with what was counted.
	f.must(`SELECT cxt_storage_reconcile($1)`, personal.ID)
	f.must(`SELECT cxt_storage_repository_reconcile($1)`, x.ID)
	same("after a reconciliation", reports+summaries+keptBytes)

	// What was stored before 0189 is counted by the next reconciliation.
	f.must(`SELECT cxt_storage_apply($1,$2,0,'test')`, personal.ID, "summary:"+string(a)+":claude:s-summarized:"+strings.Repeat("2", 40))
	f.must(`SELECT cxt_storage_repository_apply($1,$2,0,'test')`, x.ID, "summary:"+string(a)+":claude:s-summarized:"+strings.Repeat("2", 40))
	if got := counts(); got[0] >= reports+summaries+keptBytes || got[0] != got[1] {
		t.Fatalf("the fixture did not uncount a summary: %v", got)
	}
	f.must(`SELECT cxt_storage_reconcile($1)`, personal.ID)
	f.must(`SELECT cxt_storage_repository_reconcile($1)`, x.ID)
	same("a summary stored before 0189, reconciled", reports+summaries+keptBytes)

	// The session's removal takes its summaries; a kept report goes when it
	// is forgotten.
	f.must(`DELETE FROM anchored_sessions WHERE repo_id=$1`, string(a))
	same("without the session", keptBytes)
	f.must(`DELETE FROM anchored_session_replaced_reports WHERE repo_id=$1`, string(a))
	same("without the kept report", 0)

	// Past Free's 1 GiB a summary and a kept report are refused when they
	// commit, as any upload is, and what is stored can still be removed.
	f.must(`SELECT cxt_billing_put_repository_policy($1,'free',$2)`, x.ID, domain.GiB)
	session("s-full")
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:fill',$2,'test')`, x.ID, domain.GiB-f.repository(x.ID)-64)
	if err := summary("s-full", strings.Repeat("3", 40), strings.Repeat("x", 200)); err == nil || !strings.Contains(err.Error(), "repository storage limit reached") {
		t.Fatalf("a summary past Free: %v", err)
	}
	if err := kept("s-full", 1, strings.Repeat("x", 200)); err == nil || !strings.Contains(err.Error(), "repository storage limit reached") {
		t.Fatalf("a kept report past Free: %v", err)
	}
	if err := summary("s-full", strings.Repeat("3", 40), "ok"); err != nil {
		t.Fatalf("a summary within Free: %v", err)
	}
	f.must(`DELETE FROM anchored_sessions WHERE repo_id=$1`, string(a))
}
