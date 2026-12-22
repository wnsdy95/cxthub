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

// The content of a deleted repository stays, whole, until the grace period
// ends: the purge does not begin before, and no other maintenance deletes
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

	// deletedAgo dates the deletion so that its grace ends in left.
	graceEndsIn := func(left time.Duration) {
		t.Helper()
		ends := time.Now().UTC().Add(left)
		deleted := ends.AddDate(0, -domain.DeletionGraceMonths, 0)
		for ; domain.DeletionGraceEnds(deleted).After(ends); deleted = deleted.Add(-time.Hour) {
		}
		for ; domain.DeletionGraceEnds(deleted).Before(ends); deleted = deleted.Add(time.Minute) {
		}
		exec(`UPDATE repositories SET deleted_at=$2 WHERE id=$1`, repository, deleted)
	}
	graceEndsIn(24 * time.Hour)
	if purge, err := st.PurgeNextDeletedRepository(ctx, justBefore); err != nil || purge.Repository == repository {
		t.Fatalf("the purge a day before the grace ends: %+v %v", purge, err)
	}
	if now := content(); now != before {
		t.Fatalf("the content changed during the grace:\n%s\n%s", before, now)
	}
	graceEndsIn(-2 * time.Minute)
	// A legal hold keeps the content past the grace, also when the
	// enterprise that placed it is deleted, until the hold is released.
	enterprise := domain.NewID("ent_")
	exec(`INSERT INTO enterprises(id,slug,record,deleted_at) VALUES($1,'deleted-'||$1,jsonb_build_object('id',$1::text),now())`, enterprise)
	exec(`INSERT INTO repository_legal_holds(repository_id,enterprise_id,held_by,held_at) VALUES($1,$2,'u_grace',now())`, repository, enterprise)
	if purge, err := st.PurgeNextDeletedRepository(ctx, justBefore); err != nil || purge.Repository == repository {
		t.Fatalf("the purge under a legal hold: %+v %v", purge, err)
	}
	if now := content(); now != before {
		t.Fatalf("the content changed under a legal hold:\n%s\n%s", before, now)
	}
	exec(`DELETE FROM repository_legal_holds WHERE repository_id=$1`, repository)
	for batch := 0; ; batch++ {
		purge, err := st.PurgeNextDeletedRepository(ctx, justBefore)
		if err != nil || purge.Repository != repository || batch > 50 {
			t.Fatalf("the purge once the grace ended: %+v %v", purge, err)
		}
		if purge.Purged {
			break
		}
	}
	if now := content(); now != "0 0" {
		t.Fatalf("left after the purge: %s", now)
	}
}

// The purge decides in SQL when a grace ends, everything else with
// domain.DeletionGraceEnds: both name the same instant, whatever time zone
// the connection has.
func TestPGDeletionGraceEndsAsTheDomainSays(t *testing.T) {
	f := newChunkSweepFixture(t)
	conn, err := f.store.pool.Acquire(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(f.ctx, `SET TIME ZONE 'Asia/Seoul'`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(f.ctx, `RESET TIME ZONE`)
	rows, err := conn.Query(f.ctx, `SELECT deleted_at, `+deletionGraceEnds+` FROM (
		SELECT timestamptz '2026-10-01 14:59:59.5+00' + n * interval '10 hours' AS deleted_at FROM generate_series(1,1500) n) d`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	compared := 0
	for ; rows.Next(); compared++ {
		var deleted, ends time.Time
		if err := rows.Scan(&deleted, &ends); err != nil {
			t.Fatal(err)
		}
		if want := domain.DeletionGraceEnds(deleted); !ends.Equal(want) {
			t.Fatalf("deleted %s: PostgreSQL says %s, the domain %s", deleted.UTC(), ends.UTC(), want)
		}
	}
	if err := rows.Err(); err != nil || compared != 1500 {
		t.Fatal(compared, err)
	}
}
