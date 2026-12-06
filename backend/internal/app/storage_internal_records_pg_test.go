//go:build postgres

package app

import (
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Storage counts what users store: conversation documents, session report
// bodies, notes, secrets and settings. A session's summaries and the reports
// the server keeps after a replacement are internal records (the owner's
// decision of 2026-12-03): they count in neither the repository's account nor
// its space's, as written or after a reconciliation.
func TestPGStorageLeavesSummariesAndKeptReportsOut(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	owner, personal := billingStoreUser(t, f.ids, "internal-records")
	x, err := f.ids.CreateRepository(ctx, owner, "records-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	a := f.bind(x.ID)
	f.must(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
		VALUES ($1,'claude','s-records',$2,$3::jsonb,$4,2,now(),now())`, string(a), owner.ID, repositoryStorageSession, "sha256:"+strings.Repeat("a", 64))
	report := f.bytes(`SELECT octet_length(body::text) FROM anchored_sessions WHERE repo_id=$1`, string(a))
	f.must(`INSERT INTO anchored_session_summaries(repo_id,provider,session_id,commit_sha,body,body_hash,created_at,updated_at)
		VALUES ($1,'claude','s-records',$2,jsonb_build_object('done',$3::text),$4,now(),now())`, string(a), strings.Repeat("1", 40), strings.Repeat("x", 500), "sha256:"+strings.Repeat("b", 64))
	f.must(`INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
		VALUES ($1,'claude','s-records',1,$2,jsonb_build_object('records',$3::text),$4,now(),now(),now(),2)`, string(a), owner.ID, strings.Repeat("r", 500), "sha256:"+strings.Repeat("c", 64))
	check := func(when string) {
		t.Helper()
		if got := [2]int64{f.repository(x.ID), f.space(personal.ID)}; got != [2]int64{report, report} {
			t.Fatalf("%s: repository and space %v, want the report's %d each", when, got, report)
		}
	}
	check("as written")
	f.must(`SELECT cxt_storage_reconcile($1)`, personal.ID)
	f.must(`SELECT cxt_storage_repository_reconcile($1)`, x.ID)
	check("after a reconciliation")
	if n := f.bytes(`SELECT count(*) FROM storage_repository_source_objects WHERE repository_id=$1 AND (object_key LIKE 'summary:%' OR object_key LIKE 'kept:%')`, x.ID); n != 0 {
		t.Fatalf("the repository's sources name %d summaries or kept reports", n)
	}
	f.must(`DELETE FROM anchored_session_replaced_reports WHERE repo_id=$1`, string(a))
	f.must(`DELETE FROM anchored_sessions WHERE repo_id=$1`, string(a))
}
