//go:build postgres

package store

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func (fixture *chunkSweepFixture) changedSince(t *testing.T, snapshot string) []domain.ContentHash {
	t.Helper()
	rows, err := listChangedDocChunkSources(fixture.ctx, fixture.store.pool, fixture.repo, snapshot, "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	var hashes []domain.ContentHash
	for _, row := range rows {
		hashes = append(hashes, row.source.hash)
	}
	return hashes
}

// The documents written since a snapshot are those whose grant was inserted
// or updated, or whose object was rewritten in place, by a transaction the
// snapshot does not see. That includes a transaction that was running when
// the snapshot was taken and commits after it, even though its identifier is
// older than the snapshot's newest: a change sequence would miss it.
func TestPGDocChunkChangesAreThoseTheSnapshotDoesNotSee(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	var docs []domain.VerifiedSessionDoc
	for index := 0; index < 4; index++ {
		doc := fixture.conversation(t, fmt.Sprint("doc", index), 20)
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
		docs = append(docs, doc)
	}
	var stamped int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM repo_blobs WHERE repo_id=$1 AND change_xid IS NOT NULL`, string(repo)).Scan(&stamped); err != nil {
		t.Fatal(err)
	}
	if stamped == 0 {
		t.Fatal("stored grants carry no change stamp")
	}

	// A transaction that writes a grant and commits after the snapshot.
	late := fixture.conversation(t, "late", 20)
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, string(late.Hash()), docCompress(late.Bytes())); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, string(repo), string(late.Hash())); err != nil {
		t.Fatal(err)
	}
	snapshot, err := docChunkSnapshot(ctx, st.pool)
	if err != nil {
		t.Fatal(err)
	}
	if changed := fixture.changedSince(t, snapshot); len(changed) != 0 {
		t.Fatal("documents committed before the snapshot listed as changed", changed)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// An object rewritten in place, a grant updated, another repository's
	// document rewritten, and an object rewritten to empty bytes (as a body
	// moved to the object store is), which names nothing.
	if _, err := st.pool.Exec(ctx, `UPDATE blobs SET bytes=bytes WHERE hash=$1`, string(docs[0].Hash())); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE repo_blobs SET kind='doc' WHERE repo_id=$1 AND kind='doc' AND hash=$2`, string(repo), string(docs[1].Hash())); err != nil {
		t.Fatal(err)
	}
	other := fixture.addRepo(t, "other")
	shared := fixture.conversation(t, "shared", 20)
	if _, err := st.PutVerifiedDoc(ctx, other, shared); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE blobs SET bytes=bytes WHERE hash=$1`, string(shared.Hash())); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE blobs SET bytes='' WHERE hash=$1`, string(docs[2].Hash())); err != nil {
		t.Fatal(err)
	}
	var rewrites int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM blob_rewrites WHERE hash=$1`, string(docs[2].Hash())).Scan(&rewrites); err != nil || rewrites != 0 {
		t.Fatal("a rewrite to empty bytes was recorded", rewrites, err)
	}
	want := []domain.ContentHash{docs[0].Hash(), docs[1].Hash(), late.Hash()}
	sort.Slice(want, func(left, right int) bool { return want[left] < want[right] })
	if changed := fixture.changedSince(t, snapshot); fmt.Sprint(changed) != fmt.Sprint(want) {
		t.Fatalf("changed since the snapshot: %v, want %v (another repository's document is not this one's)", changed, want)
	}
	// A later snapshot sees all of it.
	later, err := docChunkSnapshot(ctx, st.pool)
	if err != nil {
		t.Fatal(err)
	}
	if changed := fixture.changedSince(t, later); len(changed) != 0 {
		t.Fatal("changes the snapshot sees listed", changed)
	}
	// A blob's record goes with the blob.
	if _, err := st.pool.Exec(ctx, `DELETE FROM repo_blobs WHERE hash=$1`, string(shared.Hash())); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `DELETE FROM blobs WHERE hash=$1`, string(shared.Hash())); err != nil {
		t.Fatal(err)
	}
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM blob_rewrites WHERE hash=$1`, string(shared.Hash())).Scan(&rewrites); err != nil || rewrites != 0 {
		t.Fatal("a deleted blob kept its record", rewrites, err)
	}
}

// The check under the locks reads only the documents written since the
// listing began, whatever the size of the repository. Here the recording of
// rewrites is switched off and a document is made unreadable behind the
// check's back: listing every document again fails on it, the check does not
// see it.
func TestPGDocChunkSweepCheckReadsOnlyDocumentsWrittenSinceTheListing(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	st.chunkSweep.page = 1
	var docs []domain.VerifiedSessionDoc
	for index := 0; index < 5; index++ {
		doc := fixture.conversation(t, fmt.Sprint("doc", index), 20)
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
		docs = append(docs, doc)
	}
	body := []byte(t.Name() + string(repo))
	orphan := domain.HashContent(body)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{orphan: body}); err != nil {
		t.Fatal(err)
	}
	if result := fixture.report(t, repo); result.Orphans != 1 || result.Read != len(docs) {
		t.Fatalf("listing: %+v", result)
	}
	scan := st.chunkSweep.scans[repo]
	if scan == nil || scan.mark == "" || scan.open {
		t.Fatal("a listing that read everything left no mark", scan)
	}
	due := make([]docChunkOrphan, 0, 1)
	for hash, seen := range st.chunkSweep.repos[repo].chunks {
		due = append(due, docChunkOrphan{hash: hash, xmin: seen.xmin})
	}
	if _, err := st.pool.Exec(ctx, `ALTER TABLE blobs DISABLE TRIGGER record_blob_rewrite`); err != nil {
		t.Fatal(err)
	}
	_, err := st.pool.Exec(ctx, `UPDATE blobs SET bytes=$2 WHERE hash=$1`, string(docs[0].Hash()), docCompress([]byte("not a document")))
	if _, enable := st.pool.Exec(ctx, `ALTER TABLE blobs ENABLE TRIGGER record_blob_rewrite`); err != nil || enable != nil {
		t.Fatal(err, enable)
	}
	outcome, err := st.removeOrphanDocChunks(ctx, repo, scan, due, domain.DocChunkCleanupReport)
	if err != nil || len(outcome.removed) != 1 || outcome.removed[0] != orphan {
		t.Fatal("check with the mark", outcome, err)
	}
	// Without a mark the check lists every document, reaches the one made
	// unreadable and fails, reporting nothing.
	scan.mark = ""
	if outcome, err := st.removeOrphanDocChunks(ctx, repo, scan, due, domain.DocChunkCleanupReport); err == nil || len(outcome.removed) != 0 {
		t.Fatal("check without the mark", outcome, err)
	}
}

// A listing too long for one visit pauses when the visit's reading budget is
// spent and goes on in the next visit from the last document it listed, so
// that the visit's deadline never cuts it short. A document stored behind the
// listing's position while it is under way is not listed, but the check under
// the locks reads it, because the snapshot taken before the first page does
// not see it: the chunks it names are kept.
func TestPGDocChunkSweepListsALargeRepositoryOverSeveralVisits(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	st.chunkSweep.page = 2
	var docs []domain.VerifiedSessionDoc
	for index := 0; index < 7; index++ {
		doc := fixture.conversation(t, fmt.Sprint("doc", index), 20)
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
		docs = append(docs, doc)
	}
	sort.Slice(docs, func(left, right int) bool { return docs[left].Hash() < docs[right].Hash() })
	// A conversation that sorts before every stored document, whose chunks
	// are uploaded now and whose manifest is stored while the listing is
	// under way, behind its position.
	var behind domain.VerifiedSessionDoc
	for attempt := 0; ; attempt++ {
		if behind = fixture.conversation(t, fmt.Sprint("behind", attempt), 20); behind.Hash() < docs[0].Hash() {
			break
		}
	}
	plan := fixture.plan(t, behind)
	if _, _, err := st.PutChunks(ctx, repo, plan.Bodies); err != nil {
		t.Fatal(err)
	}
	// A visit without a short deadline reads every document; the chunks of
	// the conversation not stored yet are orphans.
	if result := fixture.report(t, repo); result.Read != len(docs) || result.Listing || result.Orphans != len(plan.Bodies) {
		t.Fatalf("first listing: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)

	// Short visits: their reading budget is spent before they start, so each
	// lists one page and pauses.
	short := func() domain.DocChunkSweep {
		t.Helper()
		visit, cancel := context.WithTimeout(ctx, docChunkSweepReadReserve-time.Second)
		defer cancel()
		result, err := st.SweepOrphanDocChunks(visit, repo, domain.DocChunkCleanupReport)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := short()
	if !result.Listing || result.Listed != 2 || result.Read != 0 || result.Orphans != 0 || result.WouldRemove != 0 {
		t.Fatalf("first short visit: %+v", result)
	}
	if len(fixture.tracked(repo)) != len(plan.Bodies) {
		t.Fatal("a visit whose listing is under way dropped the tracked orphans")
	}
	if _, err := st.PutVerifiedDoc(ctx, repo, behind); err != nil {
		t.Fatal(err)
	}
	visits := 1
	for result.Listing {
		fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
		previous := result.Listed
		result = short()
		visits++
		if result.Listing && result.Listed != previous+2 {
			t.Fatalf("visit %d did not go on from the last document listed: %+v", visits, result)
		}
	}
	if visits != 4 || result.Read != 0 || result.Unread != 0 {
		t.Fatalf("the listing took %d visits, want 4: %+v", visits, result)
	}
	// The listing did not reach the conversation stored behind it, so its
	// chunks were listed as orphans, due by now; the check kept them all.
	if result.Orphans != len(plan.Bodies) || result.WouldRemove != 0 || result.Deferred != len(plan.Bodies) {
		t.Fatalf("report at the end of the listing: %+v", result)
	}
	scan := st.chunkSweep.scans[repo]
	due := make([]docChunkOrphan, 0, len(plan.Bodies))
	for hash, seen := range st.chunkSweep.repos[repo].chunks {
		due = append(due, docChunkOrphan{hash: hash, xmin: seen.xmin})
	}
	if outcome, err := st.removeOrphanDocChunks(ctx, repo, scan, due, domain.DocChunkCleanupDelete); err != nil || len(outcome.removed) != 0 {
		t.Fatal("deleted chunks of a document stored during the listing", outcome, err)
	}
	if err := fixture.readsBack(repo, behind); err != nil {
		t.Fatal(err)
	}
	// The next listing reads it and finds nothing left.
	fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	if result := fixture.report(t, repo); result.Read != 1 || result.Orphans != 0 {
		t.Fatalf("listing after: %+v", result)
	}
}

// The listing of the chunk grants starts no statement after its first once
// less than docChunkSweepListReserve is left: the orphans it found are the
// ones the visit uses, and a report goes on after them next time.
func TestPGDocChunkSweepListsChunkGrantsWithinTheVisit(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	// No document, so that every grant is an orphan, whichever comes first.
	st.chunkSweep.chunkPage = 1
	chunks := make(map[domain.ContentHash][]byte)
	for index := 0; index < 3; index++ {
		body := []byte(fmt.Sprint(t.Name(), repo, index))
		chunks[domain.HashContent(body)] = body
	}
	if _, _, err := st.PutChunks(ctx, repo, chunks); err != nil {
		t.Fatal(err)
	}
	visit := func() domain.DocChunkSweep {
		t.Helper()
		short, cancel := context.WithTimeout(ctx, docChunkSweepListReserve-time.Second)
		defer cancel()
		result, err := st.SweepOrphanDocChunks(short, repo, domain.DocChunkCleanupReport)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := visit(); result.Orphans != 1 || len(fixture.tracked(repo)) != 1 {
		t.Fatalf("short visit: %+v", result)
	}
	reported := map[domain.ContentHash]bool{}
	for turn := 0; turn < len(chunks); turn++ {
		fixture.clock = fixture.clock.Add(docChunkSweepGrace)
		tracked := fixture.tracked(repo)
		result := visit()
		if result.WouldRemove != 1 || len(tracked) != 1 {
			t.Fatalf("turn %d: %+v", turn, result)
		}
		for hash := range tracked {
			reported[hash] = true
		}
		fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
		visit()
	}
	if len(reported) != len(chunks) {
		t.Fatal("reports did not go on after the orphans reported", len(reported))
	}
	// Without a short deadline every grant is listed, a page per statement.
	if result := fixture.report(t, repo); result.Orphans != len(chunks) {
		t.Fatalf("whole listing: %+v", result)
	}
}
