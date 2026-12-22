//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The content of a deleted repository stays, whole, until somebody deletes it
// for good: the purge does not begin before, and no other maintenance deletes
// from it, fails on it or lets it hold up the repositories after it.
func TestPGDeletedRepositoryKeepsItsContentThroughTheGrace(t *testing.T) {
	f := newChunkSweepFixture(t)
	st, ctx := f.store, f.ctx
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := st.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	var repository string
	if err := st.pool.QueryRow(ctx, `SELECT repository_id FROM repos WHERE id=$1`, f.repo).Scan(&repository); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE repositories SET replaced_report_retention_days=1 WHERE id=$1`, repository)
	for i, name := range []string{"chunk", "doc"} {
		body := []byte(fmt.Sprint(f.repo, i))
		hash := domain.HashContent(body)
		exec(`INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, string(hash), body)
		exec(`INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,$2,$3)`, f.repo, name, string(hash))
	}
	exec(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
		VALUES($1,'claude','kept','u_grace','{}','sha256:'||repeat('0',64),3,now(),now())`, f.repo)
	// More sessions to settle than one tick of the maintenance takes, each
	// with a kept report past the repository's retention.
	exec(`INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
		SELECT $1,'claude','kept-'||n,1,'u_grace','{}','sha256:'||repeat('0',64),now(),now(),now()-interval '30 days',2 FROM generate_series(1,20) n`, f.repo)
	job, _, _ := docJobFixture(t, f.repo, string(f.repo))
	if _, err := st.EnqueueDocJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := st.WithinIdentity(ctx, func(ctx context.Context) error {
		return st.DeleteRepositoryRecord(ctx, repository, "u_grace", time.Now().UTC())
	}); err != nil {
		t.Fatal(err)
	}
	content := func() string {
		t.Helper()
		var held string
		if err := st.pool.QueryRow(ctx, `SELECT concat_ws(' ', (SELECT count(*) FROM repo_blobs WHERE repo_id=$1), (SELECT count(*) FROM anchored_sessions WHERE repo_id=$1),
			(SELECT string_agg(md5(k::text),'' ORDER BY session_id) FROM anchored_session_replaced_reports k WHERE repo_id=$1), (SELECT md5(j::text) FROM doc_finalization_jobs j WHERE repo_id=$1))`, f.repo).Scan(&held); err != nil {
			t.Fatal(err)
		}
		return held
	}
	before := content()

	// What walks over all repositories does not meet it.
	repos, err := st.ListRepos(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	for _, listed := range repos {
		if listed.ID == f.repo {
			t.Error("the list of repositories names the deleted one")
		}
	}

	// Just before each of them in its order, so that what other tests left
	// in the database is not visited first.
	justBefore := repository[:len(repository)-1]
	earlier := f.repo[:len(f.repo)-2] + "00"

	if purge, err := st.PurgeNextReplacedAnchoredReports(ctx, time.Now().UTC(), earlier); err != nil && strings.Contains(err.Error(), string(f.repo)) || purge.Repo == f.repo {
		t.Errorf("the retention of kept reports visited the deleted repository: %+v %v", purge, err)
	}
	if _, err := st.SettleNextKeptStorage(ctx, 1000); err != nil && strings.Contains(err.Error(), string(f.repo)) {
		t.Errorf("settling kept reports fails on the deleted repository: %v", err)
	}
	if claimed, err := st.ClaimDocJob(ctx, f.repo, time.Now().UTC().Add(time.Second), time.Minute); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a document job of the deleted repository was claimed: %+v %v", claimed, err)
	}
	st.chunkSweep.cursor = string(f.repo[:len(f.repo)-1])
	if sweep, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete); sweep.Repo == f.repo {
		t.Errorf("the chunk cleanup visited the deleted repository: %+v %v", sweep, err)
	}

	// Time alone deletes nothing, and a legal hold refuses the decision.
	exec(`UPDATE repositories SET deleted_at=now()-interval '2 years' WHERE id=$1`, repository)
	deletion := "del_" + repository
	exec(`INSERT INTO deletions(id,kind,subject_id,name,deleted_by,deleted_at,state_at) VALUES($1,'repository',$2,'kept','u_grace',now()-interval '2 years',now())`, deletion, repository)
	exec(`INSERT INTO deletion_subjects(deletion_id,kind,subject_id) VALUES($1,'repository',$2)`, deletion, repository)
	finalize := func() error {
		return st.WithinIdentity(ctx, func(ctx context.Context) error {
			return st.FinalizeDeletion(ctx, deletion, domain.DeletionRequested, "u_grace", time.Now())
		})
	}
	if purge, err := st.PurgeNextDeletedRepository(ctx, justBefore); err != nil || purge.Repository == repository {
		t.Fatalf("the purge of a deletion nobody decided about: %+v %v", purge, err)
	}
	enterprise := domain.NewID("ent_")
	exec(`INSERT INTO enterprises(id,slug,record,deleted_at) VALUES($1,'deleted-'||$1,jsonb_build_object('id',$1::text),now())`, enterprise)
	exec(`INSERT INTO repository_legal_holds(repository_id,enterprise_id,held_by,held_at) VALUES($1,$2,'u_grace',now())`, repository, enterprise)
	if err := finalize(); !errors.Is(err, domain.ErrDeletionHeld) {
		t.Fatalf("decided under a legal hold: %v", err)
	}
	if purge, err := st.PurgeNextDeletedRepository(ctx, justBefore); err != nil || purge.Repository == repository {
		t.Fatalf("the purge under a legal hold: %+v %v", purge, err)
	}
	if now := content(); now != before {
		t.Fatalf("the content changed before it was decided:\n%s\n%s", before, now)
	}
	exec(`DELETE FROM repository_legal_holds WHERE repository_id=$1`, repository)
	if err := finalize(); err != nil {
		t.Fatal(err)
	}
	if err := finalize(); !errors.Is(err, domain.ErrDeletionDecided) {
		t.Fatalf("decided twice: %v", err)
	}
	for batch := 0; ; batch++ {
		purge, err := st.PurgeNextDeletedRepository(ctx, justBefore)
		if err != nil || purge.Repository != repository || batch > 50 {
			t.Fatalf("the purge once it was decided: %+v %v", purge, err)
		}
		if purge.Purged {
			break
		}
	}
	if now := content(); now != "0 0" {
		t.Fatalf("left after the purge: %s", now)
	}
}
