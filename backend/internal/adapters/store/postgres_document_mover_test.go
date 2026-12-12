//go:build postgres

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// memoryBodies is an object store in memory with the port's contract: a
// write never replaces a body, a read checks the reference.
type memoryBodies struct {
	mu       sync.Mutex
	objects  map[domain.ContentHash][]byte
	reads    int
	writing  chan struct{} // when set, a write waits for it to close
	written  chan struct{} // when set, closed once a write has started
	failNext error         // the next deletion fails with it
}

var _ outbound.DocumentBodyStore = (*memoryBodies)(nil)

func newMemoryBodies() *memoryBodies {
	return &memoryBodies{objects: map[domain.ContentHash][]byte{}}
}

func (bodies *memoryBodies) WriteDocumentBody(ctx context.Context, hash domain.ContentHash, stored []byte) (domain.DocumentBodyRef, error) {
	ref, err := domain.NewDocumentBodyRef(hash, stored)
	if err != nil {
		return domain.DocumentBodyRef{}, err
	}
	bodies.mu.Lock()
	started, wait := bodies.written, bodies.writing
	bodies.written = nil
	bodies.mu.Unlock()
	if started != nil {
		close(started)
	}
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return domain.DocumentBodyRef{}, ctx.Err()
		}
	}
	bodies.mu.Lock()
	defer bodies.mu.Unlock()
	if existing, found := bodies.objects[hash]; found {
		have, _ := domain.NewDocumentBodyRef(hash, existing)
		if !have.Same(ref) {
			return have, domain.ErrConflict
		}
		return have, nil
	}
	bodies.objects[hash] = append([]byte(nil), stored...)
	return ref, nil
}

func (bodies *memoryBodies) StatDocumentBody(_ context.Context, hash domain.ContentHash) (domain.DocumentBodyRef, error) {
	bodies.mu.Lock()
	defer bodies.mu.Unlock()
	stored, found := bodies.objects[hash]
	if !found {
		return domain.DocumentBodyRef{}, domain.ErrNotFound
	}
	return domain.NewDocumentBodyRef(hash, stored)
}

func (bodies *memoryBodies) ReadDocumentBody(_ context.Context, ref domain.DocumentBodyRef, limit int64) ([]byte, error) {
	bodies.mu.Lock()
	defer bodies.mu.Unlock()
	bodies.reads++
	stored, found := bodies.objects[ref.Hash]
	if !found {
		return nil, domain.ErrNotFound
	}
	if int64(len(stored)) > limit {
		return nil, domain.ErrDocumentResourceLimit
	}
	if err := ref.Check(stored); err != nil {
		return nil, err
	}
	return append([]byte(nil), stored...), nil
}

func (bodies *memoryBodies) DeleteDocumentBody(_ context.Context, hash domain.ContentHash) error {
	bodies.mu.Lock()
	defer bodies.mu.Unlock()
	if err := bodies.failNext; err != nil {
		bodies.failNext = nil
		return err
	}
	delete(bodies.objects, hash)
	return nil
}

func (bodies *memoryBodies) holds(hash domain.ContentHash) bool {
	bodies.mu.Lock()
	defer bodies.mu.Unlock()
	_, found := bodies.objects[hash]
	return found
}

func (bodies *memoryBodies) count() (objects, reads int) {
	bodies.mu.Lock()
	defer bodies.mu.Unlock()
	return len(bodies.objects), bodies.reads
}

// moverFixture is a metered repository with one cold session and one hot
// session, each naming its own chunked conversation.
type moverFixture struct {
	*chunkSweepFixture
	bodies     *memoryBodies
	cold, hot  domain.VerifiedSessionDoc
	coldChunks []domain.ContentHash
	hotChunks  []domain.ContentHash
	repository string
}

func newMoverFixture(t *testing.T) *moverFixture {
	t.Helper()
	fixture := &moverFixture{chunkSweepFixture: newChunkSweepFixture(t), bodies: newMemoryBodies()}
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	fixture.cold, fixture.hot = fixture.conversation(t, "cold "+t.Name(), 30), fixture.conversation(t, "hot "+t.Name(), 30)
	fixture.coldChunks, fixture.hotChunks = fixture.plan(t, fixture.cold).Order, fixture.plan(t, fixture.hot).Order
	for _, doc := range []domain.VerifiedSessionDoc{fixture.cold, fixture.hot} {
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
	}
	var uploader string
	if err := st.pool.QueryRow(ctx, `SELECT r.repository_id, n.user_id FROM repos r JOIN namespaces n ON n.id=$2 WHERE r.id=$1`, string(repo), fixture.namespace).Scan(&fixture.repository, &uploader); err != nil {
		t.Fatal(err)
	}
	for _, session := range []struct {
		id      string
		doc     domain.VerifiedSessionDoc
		updated string
	}{{"cold-session", fixture.cold, "now()-interval '60 days'"}, {"hot-session", fixture.hot, "now()"}} {
		raw, err := json.Marshal(map[string]any{"content": map[string]any{"parts": []map[string]string{{"doc": string(session.doc.Hash())}}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.pool.Exec(ctx, `INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
 VALUES ($1,'claude',$2,$3,$4::jsonb,$5,1,`+session.updated+`,`+session.updated+`)`, string(repo), session.id, uploader, string(raw), "sha256:"+strings.Repeat("d", 64)); err != nil {
			t.Fatal(err)
		}
	}
	st.UseDocumentBodyStore(fixture.bodies)
	t.Cleanup(func() { st.UseDocumentBodyStore(nil) })
	return fixture
}

func (fixture *moverFixture) move(t *testing.T, dryRun bool) DocumentMoveReport {
	t.Helper()
	report, err := fixture.store.MoveColdDocumentBodies(fixture.ctx, DocumentMoveOptions{
		ColdBefore: time.Now().Add(-30 * 24 * time.Hour), Limit: 1000, DryRun: dryRun, RepoID: fixture.repo})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func (fixture *moverFixture) moveWith(t *testing.T, options DocumentMoveOptions) DocumentMoveReport {
	t.Helper()
	if options.ColdBefore.IsZero() {
		options.ColdBefore = time.Now().Add(-30 * 24 * time.Hour)
	}
	report, err := fixture.store.MoveColdDocumentBodies(fixture.ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func (fixture *moverFixture) storedLength(t *testing.T, hash domain.ContentHash) int64 {
	t.Helper()
	var n int64
	if err := fixture.store.pool.QueryRow(fixture.ctx, `SELECT octet_length(bytes) FROM blobs WHERE hash=$1`, string(hash)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (fixture *moverFixture) totals(t *testing.T) [2]int64 {
	t.Helper()
	var space, own int64
	if err := fixture.store.pool.QueryRow(fixture.ctx, `SELECT (SELECT current_bytes FROM storage_accounts WHERE namespace_id=$1),
 (SELECT current_bytes FROM storage_repository_accounts WHERE repository_id=$2)`, fixture.namespace, fixture.repository).Scan(&space, &own); err != nil {
		t.Fatal(err)
	}
	return [2]int64{space, own}
}

func (fixture *moverFixture) reconcile(t *testing.T) {
	t.Helper()
	for _, query := range []string{`SELECT cxt_storage_reconcile($1)`, `SELECT cxt_storage_repository_reconcile($1)`} {
		arg := fixture.namespace
		if strings.Contains(query, "repository") {
			arg = fixture.repository
		}
		if _, err := fixture.store.pool.Exec(fixture.ctx, query, arg); err != nil {
			t.Fatal(err)
		}
	}
}

// A pass moves the chunk bodies of a cold session: its manifest and the
// chunks of the session updated within the cold period stay. A dry run counts the same
// bodies and changes nothing. The space and the repository count the same
// bytes before and after, with no ledger entry, also after a reconciliation.
// Every read site reads a moved body back, a second pass moves nothing, and a
// writer that uploads a moved chunk again is accepted without a read of the
// object store.
func TestPGDocumentMoverMovesTheChunkBodiesOfColdSessions(t *testing.T) {
	fixture := newMoverFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	before := fixture.accounting(t)
	totals := fixture.totals(t)
	lengths := map[domain.ContentHash]int64{}
	var coldBytes int64
	for _, chunk := range fixture.coldChunks {
		lengths[chunk] = fixture.storedLength(t, chunk)
		coldBytes += lengths[chunk]
	}

	dry := fixture.move(t, true)
	if !dry.DryRun || dry.Bodies != len(fixture.coldChunks) || dry.Bytes != coldBytes || dry.Moved != 0 || dry.Kept != len(fixture.hotChunks) ||
		dry.RecentSessions < 1 || dry.RecentChunks < len(fixture.hotChunks) || dry.More || dry.Next != "" {
		t.Fatalf("dry run %+v, want %d bodies of %d bytes", dry, len(fixture.coldChunks), coldBytes)
	}
	if objects, _ := fixture.bodies.count(); objects != 0 {
		t.Fatal("a dry run wrote to the object store")
	}
	for chunk, length := range lengths {
		if fixture.storedLength(t, chunk) != length {
			t.Fatal("a dry run changed a body")
		}
	}

	moved := fixture.move(t, false)
	if moved.Moved != len(fixture.coldChunks) || moved.MovedBytes != coldBytes || moved.Skipped != 0 {
		t.Fatalf("pass %+v, want %d bodies of %d bytes moved", moved, len(fixture.coldChunks), coldBytes)
	}
	for _, chunk := range fixture.coldChunks {
		var storedBytes int64
		if err := st.pool.QueryRow(ctx, `SELECT stored_bytes FROM blob_remote_bodies WHERE hash=$1`, string(chunk)).Scan(&storedBytes); err != nil || storedBytes != lengths[chunk] {
			t.Fatalf("chunk %s is listed with %d bytes, want %d: %v", chunk, storedBytes, lengths[chunk], err)
		}
		if fixture.storedLength(t, chunk) != 0 || !fixture.bodies.holds(chunk) {
			t.Fatalf("chunk %s was not moved", chunk)
		}
	}
	if fixture.storedLength(t, fixture.cold.Hash()) == 0 {
		t.Fatal("the cold session's manifest was moved")
	}
	for _, chunk := range fixture.hotChunks {
		if fixture.storedLength(t, chunk) == 0 || fixture.bodies.holds(chunk) {
			t.Fatalf("the hot session's chunk %s was moved", chunk)
		}
	}
	after := fixture.accounting(t)
	if after != before || fixture.totals(t) != totals {
		t.Fatalf("moving changed the accounting:\n%+v\n%+v\n%v %v", before, after, totals, fixture.totals(t))
	}
	fixture.reconcile(t)
	if fixture.totals(t) != totals {
		t.Fatalf("a reconciliation counts %v after the move, %v before", fixture.totals(t), totals)
	}

	// Every read site.
	if err := fixture.readsBack(repo, fixture.cold); err != nil {
		t.Fatal("the cold conversation does not read back", err)
	}
	for _, chunk := range fixture.coldChunks {
		body, err := st.GetChunk(ctx, repo, chunk)
		if err != nil || domain.HashContent(body) != chunk {
			t.Fatal("GetChunk of a moved body", err)
		}
		raw, err := st.readOwnedDocObject(ctx, repo, "chunk", chunk)
		if err != nil || int64(len(raw)) != lengths[chunk] {
			t.Fatal("the owned chunk reader of a moved body", len(raw), err)
		}
	}
	window := st.ownedDocChunkReader(repo, fixture.coldChunks)
	for _, chunk := range fixture.coldChunks {
		raw, err := window(ctx, chunk)
		if err != nil || int64(len(raw)) != lengths[chunk] {
			t.Fatal("the window reader of a moved body", len(raw), err)
		}
	}
	if _, err := st.DocumentBodies().StatDocumentBody(ctx, fixture.coldChunks[0]); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("PostgreSQL's tier describes a moved body", err)
	}

	again := fixture.move(t, false)
	if again.Bodies != 0 || again.Moved != 0 {
		t.Fatalf("a second pass found %+v", again)
	}

	// Writers accept a moved body by its hash.
	_, readsBefore := fixture.bodies.count()
	plan := fixture.plan(t, fixture.cold)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{fixture.coldChunks[0]: plan.Bodies[fixture.coldChunks[0]]}); err != nil {
		t.Fatal("uploading a moved chunk again", err)
	}
	if _, err := st.PutVerifiedDoc(ctx, repo, fixture.cold); err != nil {
		t.Fatal("uploading the cold conversation again", err)
	}
	if _, readsAfter := fixture.bodies.count(); readsAfter != readsBefore {
		t.Fatalf("a writer read the object store %d times", readsAfter-readsBefore)
	}
	if fixture.storedLength(t, fixture.coldChunks[0]) != 0 {
		t.Fatal("a writer put a moved body back")
	}
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{fixture.coldChunks[0]: []byte("not the chunk")}); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatal("a body of another hash was accepted for a moved chunk", err)
	}
	if got := fixture.accounting(t); got.objects != before.objects || got.objectBytes != before.objectBytes || got.entries != before.entries || fixture.totals(t) != totals {
		t.Fatalf("uploading moved chunks again changed the accounting\n%+v\n%+v", before, got)
	}

	// Without the object store, a moved body is an error, never empty data.
	st.UseDocumentBodyStore(nil)
	if _, err := st.GetChunk(ctx, repo, fixture.coldChunks[0]); !errors.Is(err, errRemoteBodyUnavailable) {
		t.Fatal("a moved body was read without the object store", err)
	}
	if _, err := st.MoveColdDocumentBodies(ctx, DocumentMoveOptions{ColdBefore: time.Now(), Limit: 1, RepoID: repo}); !errors.Is(err, errRemoteBodyUnavailable) {
		t.Fatal("the mover ran without the object store", err)
	}
	if _, err := st.MoveColdDocumentBodies(ctx, DocumentMoveOptions{ColdBefore: time.Now(), Limit: 1, RepoID: repo, DryRun: true}); err != nil {
		t.Fatal("a dry run needs no object store", err)
	}
}

// Every body that only chunk grants name moves unless the current report of
// a recent session names it: the chunks of a document no report names move,
// and a chunk a cold report and a recent report both name stays. A pass for
// one repository leaves the bodies only another repository holds.
func TestPGDocumentMoverMovesWhatNoRecentReportNames(t *testing.T) {
	fixture := newMoverFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	loose := fixture.conversation(t, "loose "+t.Name(), 20)
	if _, err := st.PutVerifiedDoc(ctx, repo, loose); err != nil {
		t.Fatal(err)
	}
	other := fixture.addRepo(t, "second")
	elsewhere := fixture.conversation(t, "elsewhere "+t.Name(), 20)
	if _, err := st.PutVerifiedDoc(ctx, other, elsewhere); err != nil {
		t.Fatal(err)
	}
	// The recent session's report also names the cold conversation.
	if _, err := st.pool.Exec(ctx, `UPDATE anchored_sessions SET body=jsonb_set(body,'{content,parts}',body->'content'->'parts' || jsonb_build_array(jsonb_build_object('doc',$2::text)))
 WHERE repo_id=$1 AND session_id='hot-session'`, string(repo), string(fixture.cold.Hash())); err != nil {
		t.Fatal(err)
	}
	looseChunks, elsewhereChunks := fixture.plan(t, loose).Order, fixture.plan(t, elsewhere).Order

	moved := fixture.moveWith(t, DocumentMoveOptions{Limit: 1000, RepoID: repo})
	if moved.Moved != len(looseChunks) || moved.Kept != len(fixture.coldChunks)+len(fixture.hotChunks) || moved.More {
		t.Fatalf("pass %+v, want the %d chunks of the loose conversation moved", moved, len(looseChunks))
	}
	for _, chunk := range looseChunks {
		if fixture.storedLength(t, chunk) != 0 || !fixture.bodies.holds(chunk) {
			t.Fatalf("chunk %s of a conversation no report names was not moved", chunk)
		}
	}
	for _, chunk := range append(append([]domain.ContentHash{}, fixture.coldChunks...), fixture.hotChunks...) {
		if fixture.storedLength(t, chunk) == 0 {
			t.Fatalf("chunk %s a recent report names was moved", chunk)
		}
	}
	for _, chunk := range elsewhereChunks {
		if fixture.storedLength(t, chunk) == 0 {
			t.Fatalf("a pass for one repository moved chunk %s of another", chunk)
		}
	}
	if err := fixture.readsBack(repo, loose); err != nil {
		t.Fatal("the moved conversation does not read back", err)
	}

	// 0 days: no session is recent, and the cold conversation's chunks move.
	all := fixture.moveWith(t, DocumentMoveOptions{ColdBefore: time.Now(), Limit: 1000, RepoID: repo})
	if all.Moved != len(fixture.coldChunks)+len(fixture.hotChunks) || all.Kept != 0 {
		t.Fatalf("a pass that keeps nothing did %+v", all)
	}
	if other := fixture.moveWith(t, DocumentMoveOptions{ColdBefore: time.Now(), Limit: 1000, RepoID: other}); other.Moved != len(elsewhereChunks) {
		t.Fatalf("the other repository's pass did %+v", other)
	}
}

// A pass that stops at its limit names where the next one resumes, and the
// passes that follow it move each body once. A record kept across passes
// adds a session that became recent after it was filled, so its chunks stop
// moving at the next pass.
func TestPGDocumentMoverResumesAndRefreshesItsRecord(t *testing.T) {
	fixture := newMoverFixture(t)
	passes, moved := 0, map[domain.ContentHash]bool{}
	var after domain.ContentHash
	for {
		report := fixture.moveWith(t, DocumentMoveOptions{Limit: 2, RepoID: fixture.repo, After: after})
		passes++
		if report.Moved > 2 || report.Skipped != 0 || passes > len(fixture.coldChunks) {
			t.Fatalf("pass %d did %+v", passes, report)
		}
		for _, chunk := range fixture.coldChunks {
			if fixture.storedLength(t, chunk) == 0 && !moved[chunk] {
				moved[chunk] = true
			}
		}
		if !report.More {
			if report.Next != "" {
				t.Fatalf("a finished pass names %q", report.Next)
			}
			break
		}
		if report.Next <= after {
			t.Fatalf("pass %d resumes at %q after %q", passes, report.Next, after)
		}
		after = report.Next
	}
	if len(moved) != len(fixture.coldChunks) || passes != (len(fixture.coldChunks)+1)/2 {
		t.Fatalf("%d passes moved %d of %d chunks", passes, len(moved), len(fixture.coldChunks))
	}

	again := newMoverFixture(t)
	recent := NewDocumentRecentChunks()
	first := again.moveWith(t, DocumentMoveOptions{Limit: 1, RepoID: again.repo, Recent: recent})
	if first.Moved != 1 || !first.More || len(recent.chunks) < len(again.hotChunks) {
		t.Fatalf("the first pass did %+v", first)
	}
	if _, err := again.store.pool.Exec(again.ctx, `UPDATE anchored_sessions SET updated_at=now() WHERE repo_id=$1 AND session_id='cold-session'`, string(again.repo)); err != nil {
		t.Fatal(err)
	}
	second := again.moveWith(t, DocumentMoveOptions{Limit: 1000, RepoID: again.repo, Recent: recent, After: first.Next})
	if second.Moved != 0 || second.More {
		t.Fatalf("after the cold session became recent, the next pass did %+v", second)
	}
	stored := 0
	for _, chunk := range again.coldChunks {
		if _, named := recent.chunks[chunk]; !named {
			t.Fatalf("the record misses chunk %s of the session that became recent", chunk)
		}
		if again.storedLength(t, chunk) > 0 {
			stored++
		}
	}
	if stored != len(again.coldChunks)-1 {
		t.Fatalf("%d of %d chunks stayed", stored, len(again.coldChunks))
	}
}

// A read checks the object store's bytes against the length and SHA-256 the
// database keeps, and then against the content hash: a mismatch is an
// error, never returned data.
func TestPGDocumentMoverReadRefusesABodyThatDoesNotMatch(t *testing.T) {
	fixture := newMoverFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	fixture.move(t, false)
	chunk, other := fixture.coldChunks[0], fixture.coldChunks[1]
	fixture.bodies.mu.Lock()
	original := fixture.bodies.objects[chunk]
	flipped := append([]byte(nil), original...)
	flipped[len(flipped)-1] ^= 1
	fixture.bodies.objects[chunk] = flipped
	fixture.bodies.mu.Unlock()
	if _, err := st.GetChunk(ctx, repo, chunk); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatal("a changed object was returned", err)
	}
	// The object and the database agree on another chunk's bytes: the
	// content hash refuses them.
	fixture.bodies.mu.Lock()
	otherBytes := fixture.bodies.objects[other]
	fixture.bodies.objects[chunk] = otherBytes
	fixture.bodies.mu.Unlock()
	if _, err := st.pool.Exec(ctx, `UPDATE blob_remote_bodies SET stored_bytes=(SELECT stored_bytes FROM blob_remote_bodies WHERE hash=$2),
 stored_sha256=(SELECT stored_sha256 FROM blob_remote_bodies WHERE hash=$2) WHERE hash=$1`, string(chunk), string(other)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetChunk(ctx, repo, chunk); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatal("another chunk's body was returned", err)
	}
	if err := fixture.readsBack(repo, fixture.cold); err == nil {
		t.Fatal("a conversation with a wrong chunk read back")
	}
	// A missing object is an integrity fault.
	fixture.bodies.mu.Lock()
	delete(fixture.bodies.objects, other)
	fixture.bodies.mu.Unlock()
	if _, err := st.GetChunk(ctx, repo, other); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatal("a missing object was not an integrity fault", err)
	}
}

// A body whose advisory lock a writer or the chunk cleanup holds, or whose
// row a reader holds, is skipped; the next pass moves it. A writer that
// comes while a body moves waits for the move and then accepts the moved
// body, and the cleanup skips it.
func TestPGDocumentMoverWaitsForNoneAndIsWaitedFor(t *testing.T) {
	fixture := newMoverFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	locked, rowLocked := fixture.coldChunks[0], fixture.coldChunks[1]
	holder, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1,$2)`, rawRepresentationLockSpace, rawRepresentationLockKey(locked)); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT 1 FROM blobs WHERE hash=$1 FOR SHARE`, string(rowLocked)); err != nil {
		t.Fatal(err)
	}
	first := fixture.move(t, false)
	if first.Skipped != 2 || first.Moved != len(fixture.coldChunks)-2 {
		t.Fatalf("with two bodies held, the pass did %+v", first)
	}
	if fixture.storedLength(t, locked) == 0 || fixture.storedLength(t, rowLocked) == 0 {
		t.Fatal("a held body was moved")
	}
	if err := holder.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if second := fixture.move(t, false); second.Moved != 2 {
		t.Fatalf("the next pass did %+v", second)
	}

	// A writer and the cleanup against a move in flight.
	extra := fixture.conversation(t, "extra "+t.Name(), 30)
	if _, err := st.PutVerifiedDoc(ctx, repo, extra); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE anchored_sessions SET body=jsonb_set(body,'{content,parts}',body->'content'->'parts' || jsonb_build_array(jsonb_build_object('doc',$2::text)))
 WHERE repo_id=$1 AND session_id='cold-session'`, string(repo), string(extra.Hash())); err != nil {
		t.Fatal(err)
	}
	plan := fixture.plan(t, extra)
	started, release := make(chan struct{}), make(chan struct{})
	fixture.bodies.mu.Lock()
	fixture.bodies.written, fixture.bodies.writing = started, release
	fixture.bodies.mu.Unlock()
	moving := make(chan DocumentMoveReport, 1)
	go func() {
		report, err := st.MoveColdDocumentBodies(ctx, DocumentMoveOptions{ColdBefore: time.Now().Add(-24 * time.Hour), Limit: 1, RepoID: repo})
		if err != nil {
			t.Error(err)
		}
		moving <- report
	}()
	<-started
	fixture.bodies.mu.Lock()
	fixture.bodies.writing = nil
	fixture.bodies.mu.Unlock()
	var inFlight domain.ContentHash
	for _, chunk := range plan.Order {
		probe, err := st.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var free bool
		err = probe.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, rawRepresentationLockSpace, rawRepresentationLockKey(chunk)).Scan(&free)
		_ = probe.Rollback(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !free {
			inFlight = chunk
			break
		}
	}
	if inFlight == "" {
		t.Fatal("no body was locked while it moved")
	}
	writer := make(chan error, 1)
	go func() {
		_, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{inFlight: plan.Bodies[inFlight]})
		writer <- err
	}()
	select {
	case err := <-writer:
		t.Fatal("a writer did not wait for the move", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	report := <-moving
	if report.Moved != 1 {
		t.Fatalf("the move in flight did %+v", report)
	}
	if err := <-writer; err != nil {
		t.Fatal("the writer after the move", err)
	}
	if fixture.storedLength(t, inFlight) != 0 {
		t.Fatal("the writer put the moved body back")
	}
	if err := fixture.readsBack(repo, extra); err != nil {
		t.Fatal(err)
	}
}

// Deleting a moved body (here by the orphan chunk cleanup) counts its stored
// bytes out of the accounts and queues its object; the worker deletes the
// object. A deletion that fails is kept and tried later; a queued deletion of
// a body that was moved again keeps the object. Writing bytes back into a
// listed body takes it out of the object store's list.
func TestPGDocumentMoverDeletesThroughTheOutbox(t *testing.T) {
	fixture := newMoverFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	var coldBytes int64
	for _, chunk := range fixture.coldChunks {
		coldBytes += fixture.storedLength(t, chunk)
	}
	fixture.move(t, false)
	totals := fixture.totals(t)
	// The worker takes every due deletion of the database; earlier tests'
	// are not this test's.
	if _, err := st.pool.Exec(ctx, `DELETE FROM blob_remote_deletions`); err != nil {
		t.Fatal(err)
	}

	// The cold session goes, and its conversation with it.
	if _, err := st.pool.Exec(ctx, `DELETE FROM anchored_sessions WHERE repo_id=$1 AND session_id='cold-session'`, string(repo)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=$2`, string(repo), string(fixture.cold.Hash())); err != nil {
		t.Fatal(err)
	}
	afterDoc := fixture.totals(t)
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	swept := fixture.sweep(t, repo)
	if swept.Bodies != len(fixture.coldChunks) || swept.Bytes != coldBytes {
		t.Fatalf("the cleanup freed %+v, want %d bodies of %d bytes", swept, len(fixture.coldChunks), coldBytes)
	}
	if got := fixture.totals(t); got != [2]int64{afterDoc[0] - coldBytes, afterDoc[1] - coldBytes} || afterDoc[0] >= totals[0] {
		t.Fatalf("after the cleanup the accounts hold %v, %v before it", got, afterDoc)
	}
	var queued int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM blob_remote_deletions WHERE hash=ANY($1::text[])`, strs(fixture.coldChunks)).Scan(&queued); err != nil || queued != len(fixture.coldChunks) {
		t.Fatal("queued deletions", queued, err)
	}
	for _, chunk := range fixture.coldChunks {
		if !fixture.bodies.holds(chunk) {
			t.Fatal("an object was deleted before the worker ran")
		}
	}

	fixture.bodies.mu.Lock()
	fixture.bodies.failNext = errors.New("s3 delete: HTTP 503 SlowDown")
	fixture.bodies.mu.Unlock()
	report, err := st.DeleteQueuedDocumentBodies(ctx, 1000)
	if err != nil || report.Failed != 1 {
		t.Fatalf("the deletion pass did %+v: %v", report, err)
	}
	// The database may hold other tests' queued deletions: the one that
	// failed is whichever the worker took first.
	var failed domain.ContentHash
	if err := st.pool.QueryRow(ctx, `SELECT hash FROM blob_remote_deletions WHERE attempts=1 AND last_error LIKE '%SlowDown%' AND next_attempt_at>now()+interval '30 seconds'`).Scan(&failed); err != nil {
		t.Fatal("the failed deletion is not kept for later", err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE blob_remote_deletions SET next_attempt_at=now() WHERE hash=$1`, string(failed)); err != nil {
		t.Fatal(err)
	}
	if report, err := st.DeleteQueuedDocumentBodies(ctx, 1000); err != nil || report.Failed != 0 {
		t.Fatalf("the retry did %+v: %v", report, err)
	}
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM blob_remote_deletions WHERE hash=ANY($1::text[])`, strs(fixture.coldChunks)).Scan(&queued); err != nil || queued != 0 {
		t.Fatal("queued deletions after the worker", queued, err)
	}
	for _, chunk := range fixture.coldChunks {
		if fixture.bodies.holds(chunk) {
			t.Fatalf("object %s was not deleted", chunk)
		}
	}

	// A deletion queued for a body that was moved again keeps the object.
	hot := fixture.hotChunks[0]
	if _, err := st.pool.Exec(ctx, `UPDATE anchored_sessions SET updated_at=now()-interval '60 days' WHERE repo_id=$1 AND session_id='hot-session'`, string(repo)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO blob_remote_deletions(hash,layout) VALUES($1,'v1/chunk')`, string(hot)); err != nil {
		t.Fatal(err)
	}
	if moved := fixture.move(t, false); moved.Moved != len(fixture.hotChunks) {
		t.Fatalf("moving the hot session's chunks did %+v", moved)
	}
	var stale bool
	if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM blob_remote_deletions WHERE hash=$1)`, string(hot)).Scan(&stale); err != nil || stale {
		t.Fatal("a move left a queued deletion of its body", stale, err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO blob_remote_deletions(hash,layout) VALUES($1,'v1/chunk')`, string(hot)); err != nil {
		t.Fatal(err)
	}
	if report, err := st.DeleteQueuedDocumentBodies(ctx, 1000); err != nil || report.Kept != 1 || !fixture.bodies.holds(hot) {
		t.Fatalf("a queued deletion of a named body did %+v: %v", report, err)
	}

	// Bytes written back into a listed body leave the list and queue the
	// object; the accounts do not change.
	before := fixture.totals(t)
	plan := fixture.plan(t, fixture.hot)
	if _, err := st.pool.Exec(ctx, `UPDATE blobs SET bytes=$2 WHERE hash=$1`, string(hot), docCompress(plan.Bodies[hot])); err != nil {
		t.Fatal(err)
	}
	var listed, queuedAgain bool
	if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM blob_remote_bodies WHERE hash=$1), EXISTS (SELECT 1 FROM blob_remote_deletions WHERE hash=$1)`, string(hot)).Scan(&listed, &queuedAgain); err != nil || listed || !queuedAgain {
		t.Fatal("a body written back is still listed", listed, queuedAgain, err)
	}
	if fixture.totals(t) != before {
		t.Fatalf("writing a moved body back counts %v, %v before", fixture.totals(t), before)
	}
	body, err := st.GetChunk(ctx, repo, hot)
	if err != nil || !bytes.Equal(body, plan.Bodies[hot]) {
		t.Fatal("the body written back does not read", err)
	}
}
