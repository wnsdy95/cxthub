//go:build postgres

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type chunkSweepFixture struct {
	store     *PostgresStore
	ctx       context.Context
	repo      domain.ContentHash
	namespace string
	clock     time.Time
}

// The repository belongs to a namespace so that the storage account is metered.
func newChunkSweepFixture(t *testing.T) *chunkSweepFixture {
	t.Helper()
	st, ctx := chunkReusePG(t)
	fixture := &chunkSweepFixture{store: st, ctx: ctx, clock: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	st.chunkSweep.now = func() time.Time { return fixture.clock }
	now := time.Now().UTC()
	owner := domain.NewID("sweep")
	user := domain.User{ID: owner, Username: owner, Name: "Sweep", Email: owner + "@example.test"}
	if err := st.UpsertUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	fixture.namespace = domain.NewID("ns_")
	if err := st.CreateNamespace(ctx, domain.Namespace{ID: fixture.namespace, Slug: owner, Kind: domain.NamespaceUser, UserID: user.ID, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	fixture.repo = fixture.addRepo(t, "first")
	return fixture
}

func (fixture *chunkSweepFixture) addRepo(t *testing.T, name string) domain.ContentHash {
	t.Helper()
	st, ctx := fixture.store, fixture.ctx
	var owner, username string
	if err := st.pool.QueryRow(ctx, `SELECT user_id,slug FROM namespaces WHERE id=$1`, fixture.namespace).Scan(&owner, &username); err != nil {
		t.Fatal(err)
	}
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: name, Slug: name, OwnerID: owner, OwnerUsername: username, OwnerNamespaceID: fixture.namespace, CreatedAt: time.Now().UTC()}
	if err := st.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	repo := domain.Repo{ID: domain.HashContent([]byte(repository.ID)), RepositoryID: repository.ID, RemoteURL: "https://example.test/" + repository.ID, DefaultBranch: "main"}
	if _, err := st.PutRepo(ctx, repo); err != nil {
		t.Fatal(err)
	}
	return repo.ID
}

// A conversation of n 40 KiB events, unique to this fixture so that no other
// test's chunks are shared.
func (fixture *chunkSweepFixture) conversation(t *testing.T, label string, n int) domain.VerifiedSessionDoc {
	t.Helper()
	cir := chunkBigDoc(n)
	for i := range cir.Events {
		cir.Events[i].Blocks[0].Text = string(fixture.repo) + label + cir.Events[i].Blocks[0].Text
	}
	raw, err := domain.CanonicalBytes(cir)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := domain.VerifySessionDoc(domain.SessionDoc{Hash: domain.HashContent(raw), CIR: cir})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// conversations makes count conversations and returns them in the order the
// sweep lists them in, by hash. One that must sort before or after the others
// is taken from an end: making new ones until a hash falls there has no upper
// bound, and once took longer than the test may.
func (fixture *chunkSweepFixture) conversations(t *testing.T, count int) []domain.VerifiedSessionDoc {
	t.Helper()
	docs := make([]domain.VerifiedSessionDoc, count)
	for index := range docs {
		docs[index] = fixture.conversation(t, fmt.Sprint("doc", index), 20)
	}
	sort.Slice(docs, func(left, right int) bool { return docs[left].Hash() < docs[right].Hash() })
	return docs
}

func (fixture *chunkSweepFixture) plan(t *testing.T, doc domain.VerifiedSessionDoc) domain.DocChunkPlan {
	t.Helper()
	plan, chunked := domain.PlanDocChunks(doc.Bytes())
	if !chunked || len(plan.Order) < 2 {
		t.Fatal("fixture must span several chunks", len(plan.Order))
	}
	return plan
}

// sweep visits the repository in delete mode.
func (fixture *chunkSweepFixture) sweep(t *testing.T, repo domain.ContentHash) domain.DocChunkSweep {
	t.Helper()
	result, err := fixture.store.SweepOrphanDocChunks(fixture.ctx, repo, domain.DocChunkCleanupDelete)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// report visits the repository in report mode, which must not delete.
func (fixture *chunkSweepFixture) report(t *testing.T, repo domain.ContentHash) domain.DocChunkSweep {
	t.Helper()
	result, err := fixture.store.SweepOrphanDocChunks(fixture.ctx, repo, domain.DocChunkCleanupReport)
	if err != nil {
		t.Fatal(err)
	}
	if result.Removed != 0 || result.Bodies != 0 || result.Bytes != 0 {
		t.Fatalf("report deleted: %+v", result)
	}
	return result
}

// chunkSweepAccounting is everything about the namespace's storage that a
// deletion changes: its account row, its metered objects and its ledger.
type chunkSweepAccounting struct {
	account     string
	objects     int
	objectBytes int64
	entries     int
	lastEntry   int64
}

func (fixture *chunkSweepFixture) accounting(t *testing.T) chunkSweepAccounting {
	t.Helper()
	var accounting chunkSweepAccounting
	if err := fixture.store.pool.QueryRow(fixture.ctx, `SELECT
 COALESCE((SELECT row_to_json(a)::text FROM storage_accounts a WHERE namespace_id=$1),''),
 (SELECT count(*) FROM storage_usage_objects WHERE namespace_id=$1),
 (SELECT COALESCE(sum(bytes),0) FROM storage_usage_objects WHERE namespace_id=$1),
 (SELECT count(*) FROM storage_usage_ledger WHERE namespace_id=$1),
 (SELECT COALESCE(max(seq),0) FROM storage_usage_ledger WHERE namespace_id=$1)`, fixture.namespace).Scan(
		&accounting.account, &accounting.objects, &accounting.objectBytes, &accounting.entries, &accounting.lastEntry); err != nil {
		t.Fatal(err)
	}
	if accounting.account == "" || accounting.objects == 0 {
		t.Fatal("fixture namespace is not metered")
	}
	return accounting
}

func (fixture *chunkSweepFixture) owned(t *testing.T, repo domain.ContentHash, chunks []domain.ContentHash) map[domain.ContentHash]bool {
	t.Helper()
	have, err := fixture.store.HasChunks(fixture.ctx, repo, chunks)
	if err != nil {
		t.Fatal(err)
	}
	owned := make(map[domain.ContentHash]bool, len(have))
	for _, hash := range have {
		owned[hash] = true
	}
	return owned
}

func (fixture *chunkSweepFixture) stored(t *testing.T, hash domain.ContentHash) bool {
	t.Helper()
	var present bool
	if err := fixture.store.pool.QueryRow(fixture.ctx, `SELECT EXISTS(SELECT 1 FROM blobs WHERE hash=$1)`, string(hash)).Scan(&present); err != nil {
		t.Fatal(err)
	}
	return present
}

// readsBack reads the stored document through the repository's own chunks and
// compares it, byte for byte in canonical form, with the document it was
// stored from. It also runs the stored-document verifier.
func (fixture *chunkSweepFixture) readsBack(repo domain.ContentHash, want domain.VerifiedSessionDoc) error {
	got, err := fixture.store.GetDoc(fixture.ctx, repo, want.Hash())
	if err != nil {
		return err
	}
	if err := domain.ValidateSessionDocHash(got); err != nil {
		return err
	}
	canonical, err := domain.CanonicalBytes(got.CIR)
	if err != nil {
		return err
	}
	if got.Hash != want.Hash() || !bytes.Equal(canonical, want.Bytes()) {
		return fmt.Errorf("stored document %s differs from the one that was stored", want.Hash())
	}
	_, err = fixture.store.VerifyStoredDoc(fixture.ctx, repo, want.Hash())
	return err
}

func (fixture *chunkSweepFixture) usage(t *testing.T) domain.StorageUsage {
	t.Helper()
	usage, err := fixture.store.ReadStorageUsage(fixture.ctx, fixture.namespace, time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return usage
}

// The case the cleanup exists for: a conversation is captured, grows, is
// captured again, and the first capture is deleted. Its partial tail chunk is
// then named by nothing.
func TestPGDocChunkSweepRemovesSupersededTailAndKeepsGrownDocument(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	first, grown := fixture.conversation(t, "", 30), fixture.conversation(t, "", 45)
	firstPlan, grownPlan := fixture.plan(t, first), fixture.plan(t, grown)
	tail := firstPlan.Order[len(firstPlan.Order)-1]
	if _, shared := grownPlan.Bodies[tail]; shared {
		t.Fatal("fixture: the first capture's tail chunk must not survive growth")
	}
	for _, chunk := range firstPlan.Order[:len(firstPlan.Order)-1] {
		if _, shared := grownPlan.Bodies[chunk]; !shared {
			t.Fatal("fixture: closed chunks must be a prefix of the grown capture")
		}
	}
	for _, doc := range []domain.VerifiedSessionDoc{first, grown} {
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
	}
	// While both manifests are stored every chunk is live.
	if result := fixture.sweep(t, repo); result.Orphans != 0 || result.Removed != 0 {
		t.Fatalf("live chunks reported as orphans: %+v", result)
	}
	if err := st.DeleteDoc(ctx, repo, first.Hash()); err != nil {
		t.Fatal(err)
	}
	before := fixture.usage(t)
	every := append(append([]domain.ContentHash(nil), firstPlan.Order...), grownPlan.Order...)

	// First sighting starts the grace period; nothing is deleted before it ends.
	if result := fixture.sweep(t, repo); result.Orphans != 1 || result.Waiting != 1 || result.Removed != 0 {
		t.Fatalf("first sighting: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace - time.Second)
	if result := fixture.sweep(t, repo); result.Orphans != 1 || result.Removed != 0 {
		t.Fatalf("inside the grace period: %+v", result)
	}
	if !fixture.owned(t, repo, every)[tail] || !fixture.stored(t, tail) {
		t.Fatal("tail chunk deleted inside the grace period")
	}

	fixture.clock = fixture.clock.Add(time.Second)
	result := fixture.sweep(t, repo)
	tailBytes := int64(len(docCompress(firstPlan.Bodies[tail])))
	if result.Orphans != 1 || result.Removed != 1 || result.Bodies != 1 || result.Bytes != tailBytes || result.Deferred != 0 {
		t.Fatalf("after the grace period: %+v, tail is %d stored bytes", result, tailBytes)
	}
	owned := fixture.owned(t, repo, every)
	if owned[tail] || fixture.stored(t, tail) {
		t.Fatal("superseded tail chunk survived the cleanup")
	}
	for _, chunk := range grownPlan.Order {
		if !owned[chunk] || !fixture.stored(t, chunk) {
			t.Fatal("cleanup removed a chunk of the grown document", chunk)
		}
		body, err := st.GetChunk(ctx, repo, chunk)
		if err != nil || !bytes.Equal(body, grownPlan.Bodies[chunk]) {
			t.Fatal("chunk of the grown document changed", chunk, err)
		}
	}
	if len(owned) != len(grownPlan.Bodies) {
		t.Fatal("repository owns chunks no manifest names", len(owned), len(grownPlan.Bodies))
	}

	// The grown document still reads back and verifies from its stored chunks.
	if err := fixture.readsBack(repo, grown); err != nil {
		t.Fatal("grown document no longer reads back", err)
	}
	if _, err := st.VerifyStoredDoc(ctx, repo, grown.Hash()); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetDoc(ctx, repo, grown.Hash())
	if err != nil {
		t.Fatal(err)
	}
	if err := domain.ValidateSessionDocHash(got); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetDoc(ctx, repo, first.Hash()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("deleted capture is readable again", err)
	}

	// The namespace is charged exactly the tail's stored bytes less, through
	// the ordinary metering trigger, and reconciliation finds nothing to fix.
	after := fixture.usage(t)
	if before.CurrentBytes-after.CurrentBytes != tailBytes {
		t.Fatalf("storage account moved by %d, want %d", before.CurrentBytes-after.CurrentBytes, tailBytes)
	}
	var reason string
	var delta int64
	if err := st.pool.QueryRow(ctx, `SELECT reason,delta_bytes FROM storage_usage_ledger WHERE namespace_id=$1 AND object_key=$2 ORDER BY seq DESC LIMIT 1`,
		fixture.namespace, "blob:"+string(tail)).Scan(&reason, &delta); err != nil || reason != "payload.delete" || delta != -tailBytes {
		t.Fatal("tail deletion was not metered", reason, delta, err)
	}
	if err := st.ReconcileStorageUsage(ctx, fixture.namespace); err != nil {
		t.Fatal(err)
	}
	reconciled := fixture.usage(t)
	if reconciled.CurrentBytes != after.CurrentBytes {
		t.Fatalf("cleanup left the storage account off by %d bytes", reconciled.CurrentBytes-after.CurrentBytes)
	}
	var corrections int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM storage_usage_ledger WHERE namespace_id=$1 AND reason LIKE 'reconcile%'`, fixture.namespace).Scan(&corrections); err != nil || corrections != 0 {
		t.Fatal("reconciliation had to correct the account after the cleanup", corrections, err)
	}

	// Storing the deleted capture again brings its tail back intact.
	if _, err := st.PutVerifiedDoc(ctx, repo, first); err != nil {
		t.Fatal(err)
	}
	if err := fixture.readsBack(repo, first); err != nil {
		t.Fatal("first capture could not be stored again after its tail was cleaned up", err)
	}
	if result := fixture.sweep(t, repo); result.Orphans != 0 {
		t.Fatalf("restored capture's chunks reported as orphans: %+v", result)
	}
}

// An upload stores its chunks before the manifest that names them exists.
// Chunks inside the grace period stay, and so do chunks a pending
// finalization job names, however old they are.
func TestPGDocChunkSweepKeepsUploadsInProgress(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	abandoned, pending := fixture.conversation(t, "abandoned", 20), fixture.conversation(t, "pending", 20)
	abandonedPlan, pendingPlan := fixture.plan(t, abandoned), fixture.plan(t, pending)
	for _, plan := range []domain.DocChunkPlan{abandonedPlan, pendingPlan} {
		if _, _, err := st.PutChunks(ctx, repo, plan.Bodies); err != nil {
			t.Fatal(err)
		}
	}
	job, err := domain.NewDocFinalizationJob(repo, pending.Hash(), pendingPlan.Manifest, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if job, err = st.EnqueueDocJob(ctx, job); err != nil || job.State != "waiting" {
		t.Fatal("finalization job was not accepted", job.State, err)
	}
	every := append(append([]domain.ContentHash(nil), abandonedPlan.Order...), pendingPlan.Order...)
	intact := func(when string, plans ...domain.DocChunkPlan) {
		t.Helper()
		owned := fixture.owned(t, repo, every)
		for _, plan := range plans {
			for _, chunk := range plan.Order {
				if !owned[chunk] || !fixture.stored(t, chunk) {
					t.Fatal("chunk of an upload in progress was deleted", when, chunk)
				}
			}
		}
	}

	// No manifest yet: only the job's chunks are named by anything.
	if result := fixture.sweep(t, repo); result.Orphans != len(abandonedPlan.Bodies) || result.Removed != 0 {
		t.Fatalf("first sighting: %+v", result)
	}
	intact("at first sighting", abandonedPlan, pendingPlan)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace - time.Second)
	if result := fixture.sweep(t, repo); result.Removed != 0 || result.Waiting != len(abandonedPlan.Bodies) {
		t.Fatalf("inside the grace period: %+v", result)
	}
	intact("inside the grace period", abandonedPlan, pendingPlan)

	// Long after the grace period the pending job still keeps its chunks,
	// while the upload nobody finished is cleaned up.
	fixture.clock = fixture.clock.Add(48 * time.Hour)
	result := fixture.sweep(t, repo)
	if result.Orphans != len(abandonedPlan.Bodies) || result.Removed != len(abandonedPlan.Bodies) || result.Deferred != 0 {
		t.Fatalf("after the grace period: %+v", result)
	}
	intact("named by a pending job", pendingPlan)
	if owned := fixture.owned(t, repo, abandonedPlan.Order); len(owned) != 0 {
		t.Fatal("abandoned upload survived the grace period", len(owned))
	}
	if result := fixture.sweep(t, repo); result.Orphans != 0 || result.Removed != 0 {
		t.Fatalf("pending job's chunks reported as orphans: %+v", result)
	}

	// The job can still be completed from the chunks that were kept.
	if _, err := st.ClaimDocJob(ctx, repo, time.Now().UTC(), time.Minute); err != nil {
		t.Fatal(err)
	}
	claimed, err := st.GetDocJob(ctx, repo, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteDocJob(ctx, claimed, pending, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := fixture.readsBack(repo, pending); err != nil {
		t.Fatal("document finalized after the cleanup does not read back", err)
	}
	if result := fixture.sweep(t, repo); result.Orphans != 0 {
		t.Fatalf("finalized document's chunks reported as orphans: %+v", result)
	}
}

// A writer holds the advisory lock of every chunk it stores until it commits.
// The cleanup must skip such a chunk without waiting, and a chunk stored again
// after it was first seen must get a new grace period.
func TestPGDocChunkSweepSkipsChunksInUseAndRestartsGraceForNewGrants(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	body := []byte(t.Name() + string(repo))
	chunk := domain.HashContent(body)
	upload := func() {
		t.Helper()
		if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{chunk: body}); err != nil {
			t.Fatal(err)
		}
	}
	upload()
	if result := fixture.sweep(t, repo); result.Orphans != 1 || result.Removed != 0 {
		t.Fatalf("first sighting: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)

	// An upload of the same chunk is in flight: its transaction has taken the
	// chunk's lock (as PutChunks does) and has not committed.
	writer, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(context.Background())
	if err := (&rawRepresentationAttempt{}).lock(ctx, writer, "", []domain.ContentHash{chunk}); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	result := fixture.sweep(t, repo)
	if result.Removed != 0 || result.Deferred != 1 {
		t.Fatalf("chunk locked by a writer: %+v", result)
	}
	if waited := time.Since(started); waited > 5*time.Second {
		t.Fatal("cleanup waited for the writer", waited)
	}
	if !fixture.owned(t, repo, []domain.ContentHash{chunk})[chunk] || !fixture.stored(t, chunk) {
		t.Fatal("chunk in use was deleted")
	}
	// A reader that share-locks the body is respected the same way.
	if err := writer.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	reader, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback(context.Background())
	if _, err := reader.Exec(ctx, `SELECT 1 FROM blobs WHERE hash=$1 FOR SHARE`, string(chunk)); err != nil {
		t.Fatal(err)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	if result := fixture.sweep(t, repo); result.Removed != 0 || result.Deferred != 1 || !fixture.stored(t, chunk) {
		t.Fatalf("chunk body locked by a reader: %+v", result)
	}
	if err := reader.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// So is a writer that share-locks the grant it relies on, as job enqueue,
	// root publication and PutDoc adopting a stored manifest do.
	holder, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(context.Background())
	if err := retainDocChunkGrantsPG(ctx, holder, repo, []domain.ContentHash{chunk}); err != nil {
		t.Fatal(err)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	if result := fixture.sweep(t, repo); result.Removed != 0 || result.Deferred != 1 || !fixture.owned(t, repo, []domain.ContentHash{chunk})[chunk] {
		t.Fatalf("grant held by a writer: %+v", result)
	}
	if err := holder.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// The grant is deleted and uploaded again: a new upload in progress.
	if _, err := st.pool.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='chunk' AND hash=$2`, string(repo), string(chunk)); err != nil {
		t.Fatal(err)
	}
	upload()
	if result := fixture.sweep(t, repo); result.Orphans != 1 || result.Removed != 0 || result.Waiting != 1 {
		t.Fatalf("new grant inherited the old grant's age: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if result := fixture.sweep(t, repo); result.Removed != 1 || result.Bodies != 1 {
		t.Fatalf("unlocked orphan after its own grace period: %+v", result)
	}
	if fixture.stored(t, chunk) {
		t.Fatal("orphan chunk body survived")
	}
}

// Between the first read and the deletion a writer may commit a manifest or a
// job that names an orphan. The deletion transaction looks again once it holds
// its locks, and it never trusts a grant that is not the row it observed.
func TestPGDocChunkSweepRechecksReferencesUnderItsLocks(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	observe := func(plan domain.DocChunkPlan) []docChunkOrphan {
		t.Helper()
		if _, _, err := st.PutChunks(ctx, repo, plan.Bodies); err != nil {
			t.Fatal(err)
		}
		grants, err := lockedDocChunkRows(ctx, st.pool, `SELECT hash,xmin::text FROM repo_blobs WHERE repo_id=$1 AND kind='chunk' AND hash=ANY($2::text[])`, string(repo), strs(plan.Order))
		if err != nil || len(grants) != len(plan.Bodies) {
			t.Fatal("uploaded chunks are not owned", len(grants), err)
		}
		orphans := make([]docChunkOrphan, 0, len(grants))
		for hash, xmin := range grants {
			orphans = append(orphans, docChunkOrphan{hash: hash, xmin: xmin})
		}
		return orphans
	}
	kept := func(when string, plan domain.DocChunkPlan, orphans []docChunkOrphan) {
		t.Helper()
		// A report runs the same checks, so it must not count these either.
		for _, cleanup := range []domain.DocChunkCleanup{domain.DocChunkCleanupReport, domain.DocChunkCleanupDelete} {
			outcome, err := st.removeOrphanDocChunks(ctx, repo, nil, orphans, cleanup)
			if err != nil || len(outcome.removed) != 0 || outcome.bodies != 0 || outcome.busy || outcome.slow {
				t.Fatal("stale orphan list deleted or reported chunks", when, cleanup, outcome, err)
			}
		}
		if owned := fixture.owned(t, repo, plan.Order); len(owned) != len(plan.Bodies) {
			t.Fatal("chunks lost", when, len(owned))
		}
	}

	// A manifest committed after the orphans were listed.
	published := fixture.conversation(t, "published", 20)
	publishedPlan := fixture.plan(t, published)
	stale := observe(publishedPlan)
	if _, err := st.PutVerifiedDoc(ctx, repo, published); err != nil {
		t.Fatal(err)
	}
	kept("named by a new manifest", publishedPlan, stale)
	if err := fixture.readsBack(repo, published); err != nil {
		t.Fatal("document published during the sweep does not read back", err)
	}

	// A job enqueued after the orphans were listed.
	queued := fixture.conversation(t, "queued", 20)
	queuedPlan := fixture.plan(t, queued)
	stale = observe(queuedPlan)
	job, err := domain.NewDocFinalizationJob(repo, queued.Hash(), queuedPlan.Manifest, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueDocJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	kept("named by a new job", queuedPlan, stale)

	// A grant that was deleted and stored again is not the row that was seen.
	reuploaded := fixture.conversation(t, "reuploaded", 20)
	reuploadedPlan := fixture.plan(t, reuploaded)
	stale = observe(reuploadedPlan)
	if _, err := st.pool.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='chunk' AND hash=ANY($2::text[])`, string(repo), strs(reuploadedPlan.Order)); err != nil {
		t.Fatal(err)
	}
	fresh := observe(reuploadedPlan)
	kept("stored again", reuploadedPlan, stale)

	// The same list is reported, and then deleted, once it describes the
	// current, unnamed rows. The report counts what the deletion removes.
	reported, err := st.removeOrphanDocChunks(ctx, repo, nil, fresh, domain.DocChunkCleanupReport)
	if err != nil || len(reported.removed) != len(reuploadedPlan.Bodies) || reported.bodies != len(reuploadedPlan.Bodies) || reported.bytes <= 0 {
		t.Fatal("current orphans were not reported", reported, err)
	}
	if owned := fixture.owned(t, repo, reuploadedPlan.Order); len(owned) != len(reuploadedPlan.Bodies) {
		t.Fatal("report deleted chunks", len(owned))
	}
	outcome, err := st.removeOrphanDocChunks(ctx, repo, nil, fresh, domain.DocChunkCleanupDelete)
	if err != nil || len(outcome.removed) != len(reuploadedPlan.Bodies) || outcome.bodies != len(reuploadedPlan.Bodies) {
		t.Fatal("current orphans were not deleted", outcome, err)
	}
	if outcome.bytes != reported.bytes {
		t.Fatal("report and deletion disagree on the freed bytes", reported.bytes, outcome.bytes)
	}
}

// A writer that names a chunk while the cleanup is deleting it waits for the
// cleanup's lock and then stores the chunk again; its document is complete.
func TestPGDocChunkSweepWriterWaitsThenStoresChunksAgain(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	doc := fixture.conversation(t, "", 20)
	plan := fixture.plan(t, doc)
	if _, _, err := st.PutChunks(ctx, repo, plan.Bodies); err != nil {
		t.Fatal(err)
	}
	// The cleanup's deletion transaction, stopped before it commits.
	cleanup, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Rollback(context.Background())
	for _, chunk := range plan.Order {
		var locked bool
		if err := cleanup.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, rawRepresentationLockSpace, rawRepresentationLockKey(chunk)).Scan(&locked); err != nil || !locked {
			t.Fatal("cleanup could not lock an idle chunk", locked, err)
		}
	}
	if _, err := cleanup.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='chunk' AND hash=ANY($2::text[])`, string(repo), strs(plan.Order)); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanup.Exec(ctx, `DELETE FROM blobs WHERE hash=ANY($1::text[])`, strs(plan.Order)); err != nil {
		t.Fatal(err)
	}
	stored := make(chan error, 1)
	go func() {
		_, err := st.PutVerifiedDoc(ctx, repo, doc)
		stored <- err
	}()
	select {
	case err := <-stored:
		t.Fatal("writer did not wait for the cleanup's chunk locks", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := cleanup.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stored:
		if err != nil {
			t.Fatal("writer failed after the cleanup committed", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("writer still blocked after the cleanup committed")
	}
	if err := fixture.readsBack(repo, doc); err != nil {
		t.Fatal("document stored across the cleanup is incomplete", err)
	}
	if result := fixture.sweep(t, repo); result.Orphans != 0 {
		t.Fatalf("stored document's chunks reported as orphans: %+v", result)
	}
}

// A visit deletes in several short transactions and stops starting new ones
// when its deadline is near; what is left stays due for the next visit.
func TestPGDocChunkSweepWorksInBoundedTransactions(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	chunks := make(map[domain.ContentHash][]byte)
	for index := 0; index < 5; index++ {
		body := []byte(fmt.Sprint(t.Name(), repo, index))
		chunks[domain.HashContent(body)] = body
	}
	if _, _, err := st.PutChunks(ctx, repo, chunks); err != nil {
		t.Fatal(err)
	}
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)

	// Too close to the deadline to start a transaction: nothing is deleted
	// and nothing is reported as an error.
	short, cancel := context.WithTimeout(ctx, docChunkSweepReserve-time.Second)
	result, err := st.SweepOrphanDocChunks(short, repo, domain.DocChunkCleanupDelete)
	cancel()
	if err != nil || result.Removed != 0 || result.Deferred != len(chunks) {
		t.Fatal("visit started a deletion it had no time for", result, err)
	}

	// One grant per transaction still clears the whole backlog in one visit,
	// and fast transactions let the batch grow again.
	st.chunkSweep.batch = 1
	fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	if result := fixture.sweep(t, repo); result.Removed != len(chunks) || result.Bodies != len(chunks) || result.Deferred != 0 {
		t.Fatalf("backlog larger than one transaction: %+v", result)
	}
	if st.chunkSweep.batch <= 1 || st.chunkSweep.batch > docChunkSweepBatch {
		t.Fatal("batch size did not adapt within its bounds", st.chunkSweep.batch)
	}
	if owned := fixture.owned(t, repo, mapKeys(chunks)); len(owned) != 0 {
		t.Fatal("orphans survived", len(owned))
	}
}

// More orphans than the worker tracks are worked off in turns. Every orphan
// still waits for its own grace period, counted from when it was first tracked.
func TestPGDocChunkSweepWorksOffABacklogLargerThanItTracks(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	st.chunkSweep.perRepo = 2
	chunks := make(map[domain.ContentHash][]byte)
	for index := 0; index < 5; index++ {
		body := []byte(fmt.Sprint(t.Name(), repo, index))
		chunks[domain.HashContent(body)] = body
	}
	if _, _, err := st.PutChunks(ctx, repo, chunks); err != nil {
		t.Fatal(err)
	}
	remaining := len(chunks)
	for turn := 0; remaining > 0; turn++ {
		if turn > len(chunks) {
			t.Fatal("backlog is not shrinking", remaining)
		}
		// First sighting of the next orphans: nothing is deleted, whatever
		// age the orphans tracked before them had reached.
		tracked := min(remaining, 2)
		if result := fixture.sweep(t, repo); result.Orphans != remaining || result.Removed != 0 || result.Waiting != remaining || result.Untracked != remaining-tracked {
			t.Fatalf("turn %d, first sighting: %+v", turn, result)
		}
		fixture.clock = fixture.clock.Add(docChunkSweepGrace)
		result := fixture.sweep(t, repo)
		if result.Orphans != remaining || result.Removed != tracked || result.Waiting != remaining-tracked || result.Untracked != remaining-tracked {
			t.Fatalf("turn %d, after the grace period: %+v", turn, result)
		}
		remaining -= tracked
		if owned := fixture.owned(t, repo, mapKeys(chunks)); len(owned) != remaining {
			t.Fatal("orphans the worker was not tracking were deleted", len(owned), remaining)
		}
		// With orphans left the repository is due again on the next tick.
		state, queued := st.chunkSweep.repos[repo]
		if queued != (remaining > 0) || (queued && !state.visit.Equal(fixture.clock.Add(docChunkSweepRevisit))) {
			t.Fatal("remaining backlog was not scheduled", queued, remaining)
		}
		fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	}
	if st.chunkSweep.tracked != 0 {
		t.Fatal("tracking count drifted", st.chunkSweep.tracked)
	}
}

// A report runs every lock step a deletion runs, under the repository lock, so
// it must not take that lock more often than a deletion would: its batches
// grow from the measured cost of its count as a deletion's grow from the cost
// of its delete statements.
func TestPGDocChunkSweepReportBatchesGrowLikeADeletion(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	chunks := make(map[domain.ContentHash][]byte)
	for index := 0; index < 300; index++ {
		body := []byte(fmt.Sprint(t.Name(), repo, index))
		chunks[domain.HashContent(body)] = body
	}
	if _, _, err := st.PutChunks(ctx, repo, chunks); err != nil {
		t.Fatal(err)
	}
	fixture.report(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	st.chunkSweep.batch = 0
	if result := fixture.report(t, repo); result.WouldRemove != len(chunks) || result.WouldFreeBodies != len(chunks) || result.Deferred != 0 {
		t.Fatalf("report of a backlog larger than one transaction: %+v", result)
	}
	// 16, 32, 64 and 128 grants leave 60 for a fifth transaction; batches
	// that stayed at the first size would have needed nineteen.
	if st.chunkSweep.batch <= docChunkSweepFirstBatch || st.chunkSweep.batch > docChunkSweepBatch {
		t.Fatal("report batches did not grow within their bounds", st.chunkSweep.batch)
	}
	if owned := fixture.owned(t, repo, mapKeys(chunks)); len(owned) != len(chunks) {
		t.Fatal("report removed grants", len(owned))
	}
}

// A report deletes nothing, so what it reported is listed again. In a
// repository with more orphans than the worker tracks it goes on after the
// last orphan it reported, so that every orphan is reported in turn before
// the first ones are reported again, instead of the same first ones forever.
func TestPGDocChunkSweepReportCoversABacklogLargerThanItTracks(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	// Two grants per statement, so the listing after the last orphan reported
	// and its wrap to the first span several statements.
	st.chunkSweep.perRepo, st.chunkSweep.chunkPage = 2, 2
	chunks := make(map[domain.ContentHash][]byte)
	for index := 0; index < 5; index++ {
		body := []byte(fmt.Sprint(t.Name(), repo, index))
		chunks[domain.HashContent(body)] = body
	}
	if _, _, err := st.PutChunks(ctx, repo, chunks); err != nil {
		t.Fatal(err)
	}
	reported := make(map[domain.ContentHash]int)
	for turn, distinct := range []int{2, 4, 5, 5} {
		if result := fixture.report(t, repo); result.Orphans != len(chunks) || result.WouldRemove != 0 || result.Waiting != len(chunks) || result.Untracked != len(chunks)-2 {
			t.Fatalf("turn %d, first sighting: %+v", turn, result)
		}
		state := st.chunkSweep.repos[repo]
		if state == nil || len(state.chunks) != 2 {
			t.Fatal("turn", turn, "did not track the next orphans", state)
		}
		tracked := make([]domain.ContentHash, 0, len(state.chunks))
		for hash := range state.chunks {
			tracked = append(tracked, hash)
		}
		fixture.clock = fixture.clock.Add(docChunkSweepGrace)
		result := fixture.report(t, repo)
		if result.WouldRemove != len(tracked) || result.Waiting != len(chunks)-len(tracked) || result.Untracked != len(chunks)-len(tracked) {
			t.Fatalf("turn %d, after the grace period: %+v", turn, result)
		}
		for _, hash := range tracked {
			reported[hash]++
		}
		if len(reported) != distinct {
			t.Fatalf("turn %d: %d distinct orphans reported, want %d", turn, len(reported), distinct)
		}
		// The rest is sighted on the next tick, not on the next pass.
		if next, queued := st.chunkSweep.repos[repo]; !queued || len(next.chunks) != 0 || !next.visit.Equal(fixture.clock.Add(docChunkSweepRevisit)) {
			t.Fatal("turn", turn, "did not come back for the rest of the backlog", next)
		}
		fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	}
	for hash, times := range reported {
		if times > 2 {
			t.Fatal("an orphan was reported again before every other one was reported", hash, times)
		}
	}
	if owned := fixture.owned(t, repo, mapKeys(chunks)); len(owned) != len(chunks) {
		t.Fatal("report removed grants", len(owned))
	}
	// Once every orphan fits, the listing starts from the first again and
	// nothing is kept for the repository.
	st.chunkSweep.perRepo = 0
	if result := fixture.report(t, repo); result.Orphans != len(chunks) || result.Untracked != 0 || len(st.chunkSweep.repos[repo].chunks) != len(chunks) {
		t.Fatalf("whole backlog: %+v", result)
	}
	if _, kept := st.chunkSweep.reportFrom[repo]; kept {
		t.Fatal("report kept its place in a backlog that fits")
	}
}

// Every metered write of a namespace holds its storage account row until it
// commits. A visit that finds the row taken gives up after one short wait and
// leaves the rest for a later tick, instead of waiting again for every batch
// while it holds the repository lock.
func TestPGDocChunkSweepYieldsToABusyNamespace(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	chunks := make(map[domain.ContentHash][]byte)
	for index := 0; index < 6; index++ {
		body := []byte(fmt.Sprint(t.Name(), repo, index))
		chunks[domain.HashContent(body)] = body
	}
	if _, _, err := st.PutChunks(ctx, repo, chunks); err != nil {
		t.Fatal(err)
	}
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	writer, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(context.Background())
	if _, err := writer.Exec(ctx, `SELECT 1 FROM storage_accounts WHERE namespace_id=$1 FOR UPDATE`, fixture.namespace); err != nil {
		t.Fatal(err)
	}
	// One grant per transaction would mean six waits of half a second.
	st.chunkSweep.batch = 1
	started := time.Now()
	result := fixture.sweep(t, repo)
	if result.Removed != 0 || result.Deferred != len(chunks) {
		t.Fatalf("busy namespace: %+v", result)
	}
	if waited := time.Since(started); waited > 2*time.Second {
		t.Fatal("visit kept waiting for a busy namespace", waited)
	}
	if st.chunkSweep.batch != 1 {
		t.Fatal("a busy namespace is not a reason to resize", st.chunkSweep.batch)
	}
	if state := st.chunkSweep.repos[repo]; state == nil || !state.visit.Equal(fixture.clock.Add(docChunkSweepRevisit)) {
		t.Fatal("deferred repository was not scheduled for the next tick")
	}
	if err := writer.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	if result := fixture.sweep(t, repo); result.Removed != len(chunks) || result.Deferred != 0 {
		t.Fatalf("after the writer finished: %+v", result)
	}
}

// A visit cut short by its deadline says nothing about the repository: what is
// tracked stays tracked, the visit is repeated with growing pauses, and the
// pass gives the repository one more turn before it moves on.
func TestPGDocChunkSweepRepeatsVisitsCutShortByTheDeadline(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	body := []byte(t.Name() + string(repo))
	chunk := domain.HashContent(body)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{chunk: body}); err != nil {
		t.Fatal(err)
	}
	// The deadline passes after the visit started: the clock is read once
	// when a repository is chosen and once when its visit begins.
	interrupt := func(reads int) (context.Context, context.CancelFunc) {
		interrupted, cancel := context.WithCancel(ctx)
		st.chunkSweep.now = func() time.Time {
			if reads--; reads == 0 {
				cancel()
			}
			return fixture.clock
		}
		return interrupted, cancel
	}
	before := string(repo[:len(repo)-1])
	st.chunkSweep.cursor = before
	for attempt, want := range []string{before, string(repo)} {
		interrupted, cancel := interrupt(2)
		result, err := st.SweepNextDocChunks(interrupted, domain.DocChunkCleanupDelete)
		cancel()
		if !errors.Is(err, context.Canceled) || result.Repo != repo || result.Removed != 0 {
			t.Fatal("interrupted pass visit", attempt, result, err)
		}
		if st.chunkSweep.cursor != want {
			t.Fatal("pass retried the repository more or less than once", attempt, st.chunkSweep.cursor)
		}
		// Each call flips whose turn it is; keep the pass first.
		st.chunkSweep.passTurn = false
	}
	st.chunkSweep.now = func() time.Time { return fixture.clock }

	// A tracked repository keeps its sightings and backs off.
	if result := fixture.sweep(t, repo); result.Orphans != 1 || result.Waiting != 1 {
		t.Fatalf("first sighting: %+v", result)
	}
	first := st.chunkSweep.repos[repo].chunks[chunk]
	for strike, pause := range []time.Duration{2 * docChunkSweepRevisit, 4 * docChunkSweepRevisit} {
		interrupted, cancel := interrupt(1)
		_, err := st.SweepOrphanDocChunks(interrupted, repo, domain.DocChunkCleanupDelete)
		cancel()
		state := st.chunkSweep.repos[repo]
		if !errors.Is(err, context.Canceled) || state == nil || state.chunks[chunk] != first || st.chunkSweep.tracked != 1 {
			t.Fatal("interrupted visit lost its sightings", strike, err)
		}
		if !state.visit.Equal(fixture.clock.Add(pause)) {
			t.Fatal("interrupted visit was not rescheduled with a growing pause", strike, state.visit.Sub(fixture.clock))
		}
	}
	st.chunkSweep.now = func() time.Time { return fixture.clock }
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if result := fixture.sweep(t, repo); result.Removed != 1 {
		t.Fatalf("grace period counted from the first sighting: %+v", result)
	}
}

// With due repositories and a pass in progress, neither waits for the other to
// run out of work.
func TestPGDocChunkSweepAlternatesDueRepositoriesWithThePass(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	second, unvisited := fixture.addRepo(t, "second"), fixture.addRepo(t, "third")
	for _, id := range []domain.ContentHash{repo, second, unvisited} {
		body := []byte(t.Name() + string(id))
		if _, _, err := st.PutChunks(ctx, id, map[domain.ContentHash][]byte{domain.HashContent(body): body}); err != nil {
			t.Fatal(err)
		}
	}
	// Two repositories are tracked and due; the pass stands right before a
	// third one. Two calls are not enough for both due repositories.
	fixture.sweep(t, repo)
	fixture.sweep(t, second)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	visited := map[domain.ContentHash]int{}
	for call := 0; call < 2; call++ {
		st.chunkSweep.cursor = string(unvisited[:len(unvisited)-1])
		result, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete)
		if err != nil {
			t.Fatal(err)
		}
		visited[result.Repo]++
	}
	if visited[unvisited] != 1 || visited[repo]+visited[second] != 1 {
		t.Fatal("due repositories and the pass did not take turns", visited)
	}
}

func TestDocChunkSweepResizeFollowsTheMeasuredCost(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		batch   int
		removed int
		spent   time.Duration
		want    int
	}{
		{name: "nothing deleted keeps the size", batch: 16, removed: 0, spent: 3 * time.Second, want: 16},
		{name: "cheap deletions double", batch: 16, removed: 16, spent: 16 * time.Millisecond, want: 32},
		{name: "free deletions double", batch: 16, removed: 16, spent: 0, want: 32},
		{name: "growth stops at the limit", batch: 200, removed: 200, spent: 200 * time.Millisecond, want: docChunkSweepBatch},
		{name: "costly deletions shrink to what fits", batch: 64, removed: 64, spent: 6400 * time.Millisecond, want: 10},
		{name: "one deletion slower than the target", batch: 4, removed: 4, spent: 12 * time.Second, want: 1},
		{name: "few deletions out of a large batch", batch: 256, removed: 2, spent: 100 * time.Millisecond, want: 20},
	} {
		if got := docChunkSweepResize(fixture.batch, fixture.removed, fixture.spent); got != fixture.want {
			t.Error(fixture.name, got, fixture.want)
		}
	}
}

func mapKeys(chunks map[domain.ContentHash][]byte) []domain.ContentHash {
	keys := make([]domain.ContentHash, 0, len(chunks))
	for hash := range chunks {
		keys = append(keys, hash)
	}
	return keys
}

// A stored manifest can cut a document differently from the writer's plan, for
// example one written by another implementation. PutDoc then adopts the stored
// manifest and relies on the repository's existing grants for its chunks, which
// the writer's own chunk locks do not cover. It must hold those grants until
// the document commits, or the cleanup deletes a chunk the document names.
func TestPGDocChunkSweepKeepsChunksOfAStoredManifestBeingAdopted(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx := fixture.store, fixture.ctx
	// Repositories outside any namespace: no storage account row serializes
	// the writer and the cleanup here, so only the chunk locks can.
	repo := domain.HashContent([]byte(t.Name() + "adopter" + string(fixture.repo)))
	other := domain.HashContent([]byte(t.Name() + "owner" + string(fixture.repo)))
	for _, id := range []domain.ContentHash{repo, other} {
		if _, err := st.PutRepo(ctx, domain.Repo{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	doc := fixture.conversation(t, "", 20)
	plan := fixture.plan(t, doc)
	// The same stream, cut once more inside the first chunk.
	first := plan.Bodies[plan.Order[0]]
	left, right := first[:len(first)/2], first[len(first)/2:]
	halves := []domain.ContentHash{domain.HashContent(left), domain.HashContent(right)}
	foreign := domain.DocChunkManifest{Format: plan.Manifest.Format, Envelope: plan.Manifest.Envelope,
		Chunks: append(append([]domain.ContentHash(nil), halves...), plan.Manifest.Chunks[1:]...)}
	bodies := map[domain.ContentHash][]byte{halves[0]: left, halves[1]: right}
	for _, chunk := range plan.Order[1:] {
		bodies[chunk] = plan.Bodies[chunk]
	}
	// Another repository owns the document in that representation.
	if _, _, err := st.PutChunks(ctx, other, bodies); err != nil {
		t.Fatal(err)
	}
	stored, err := json.Marshal(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, string(doc.Hash()), docCompress(stored)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, string(other), string(doc.Hash())); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetDoc(ctx, other, doc.Hash()); err != nil || domain.ValidateSessionDocHash(got) != nil {
		t.Fatal("fixture: the differently cut manifest must be a readable representation", err)
	}
	// This repository already holds every chunk either cut needs, all of them
	// unreferenced and past their grace period.
	for _, upload := range []map[domain.ContentHash][]byte{bodies, plan.Bodies} {
		if _, _, err := st.PutChunks(ctx, repo, upload); err != nil {
			t.Fatal(err)
		}
	}
	every := append(append([]domain.ContentHash(nil), halves...), plan.Order...)
	if result := fixture.sweep(t, repo); result.Orphans != len(every) {
		t.Fatalf("fixture: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)

	// The writer has passed every chunk and inserted its document grant, and
	// has not committed: the cleanup cannot see the document yet.
	prepared, err := prepareVerifiedDocPG(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(context.Background())
	if created, err := st.putPreparedDocInRawTransaction(ctx, writer, repo, prepared, &rawRepresentationAttempt{}); err != nil || created {
		t.Fatal("writer did not adopt the stored manifest", created, err)
	}

	// The writer's own cut is protected by its chunk locks. The halves are
	// not: only the grants the writer holds keep them.
	if result := fixture.sweep(t, repo); result.Removed != 0 || result.Deferred != len(every) {
		t.Fatalf("cleanup deleted chunks an uncommitted document relies on: %+v", result)
	}
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetDoc(ctx, repo, doc.Hash())
	if err != nil {
		t.Fatal("document committed across the cleanup is missing chunks", err)
	}
	if err := domain.ValidateSessionDocHash(got); err != nil {
		t.Fatal(err)
	}
	if owned := fixture.owned(t, repo, halves); len(owned) != 2 {
		t.Fatal("repository lost chunks its document names", len(owned))
	}
	// The stored manifest's chunks are named now; only the first chunk of the
	// writer's own cut is left over.
	fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	if result := fixture.sweep(t, repo); result.Orphans != 1 || result.Removed != 1 {
		t.Fatalf("after the document committed: %+v", result)
	}
	if owned := fixture.owned(t, repo, foreign.Chunks); len(owned) != len(foreign.Chunks) {
		t.Fatal("cleanup removed chunks of the committed document", len(owned))
	}
}

// Chunk bodies are shared between repositories. Removing one repository's
// grant must leave the body, the other repository's access and the shared
// namespace's storage account alone.
func TestPGDocChunkSweepKeepsBodiesAnotherRepositoryOwns(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	other := fixture.addRepo(t, "second")
	doc := fixture.conversation(t, "", 20)
	plan := fixture.plan(t, doc)
	if _, err := st.PutVerifiedDoc(ctx, other, doc); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutChunks(ctx, repo, plan.Bodies); err != nil {
		t.Fatal(err)
	}
	before := fixture.usage(t)
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	result := fixture.sweep(t, repo)
	if result.Removed != len(plan.Bodies) || result.Bodies != 0 || result.Bytes != 0 {
		t.Fatalf("shared bodies: %+v", result)
	}
	if owned := fixture.owned(t, repo, plan.Order); len(owned) != 0 {
		t.Fatal("orphan grants survived", len(owned))
	}
	if owned := fixture.owned(t, other, plan.Order); len(owned) != len(plan.Bodies) {
		t.Fatal("cleanup of one repository removed another repository's chunks")
	}
	if err := fixture.readsBack(other, doc); err != nil {
		t.Fatal("other repository's document no longer reads back", err)
	}
	// The other repository's sweep sees its own manifest and removes nothing.
	fixture.sweep(t, other)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if result := fixture.sweep(t, other); result.Orphans != 0 || result.Removed != 0 {
		t.Fatalf("owning repository: %+v", result)
	}
	if after := fixture.usage(t); after.CurrentBytes != before.CurrentBytes {
		t.Fatalf("namespace still owns every body but was charged %d bytes differently", after.CurrentBytes-before.CurrentBytes)
	}
}

// A document object the cleanup cannot account for completely leaves its
// repository untouched: an unknown representation may name chunks in a way
// this code does not understand.
func TestPGDocChunkSweepRefusesRepositoriesItCannotClassify(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	body := []byte(t.Name() + string(repo))
	chunk := domain.HashContent(body)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{chunk: body}); err != nil {
		t.Fatal(err)
	}
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	unknown := []byte(`{"descriptor":"future","parts":["` + string(chunk) + `"]}`)
	hash := domain.HashContent(unknown)
	if _, err := st.pool.Exec(ctx, `INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, string(hash), docCompress(unknown)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, string(repo), string(hash)); err != nil {
		t.Fatal(err)
	}
	if result, err := st.SweepOrphanDocChunks(ctx, repo, domain.DocChunkCleanupDelete); !errors.Is(err, domain.ErrIntegrity) || result.Removed != 0 {
		t.Fatal("repository with an unknown document representation was swept", result, err)
	}
	if !fixture.owned(t, repo, []domain.ContentHash{chunk})[chunk] || !fixture.stored(t, chunk) {
		t.Fatal("chunk deleted beside an unknown document representation")
	}
	// A repository that cannot be swept gives its tracking budget back, and
	// the memory of what was read of it.
	if len(st.chunkSweep.repos) != 0 || st.chunkSweep.tracked != 0 || len(st.chunkSweep.scans) != 0 {
		t.Fatal("unsweepable repository kept its tracking budget", len(st.chunkSweep.repos), st.chunkSweep.tracked, len(st.chunkSweep.scans))
	}
	// Once the unknown object is gone the repository is swept as usual, with
	// a new grace period for what it finds.
	if _, err := st.pool.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=$2`, string(repo), string(hash)); err != nil {
		t.Fatal(err)
	}
	if result := fixture.sweep(t, repo); result.Orphans != 1 || result.Removed != 0 || result.Waiting != 1 {
		t.Fatalf("first sighting after the unknown object was removed: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if result := fixture.sweep(t, repo); result.Removed != 1 {
		t.Fatalf("after the unknown object was removed: %+v", result)
	}
}

// The worker entry point walks repositories that own chunks, comes back to a
// repository when its orphans are due, and reports when a pass is finished.
func TestPGDocChunkSweepNextVisitsDueRepositoriesAndEndsPasses(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	body := []byte(t.Name() + string(repo))
	chunk := domain.HashContent(body)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{chunk: body}); err != nil {
		t.Fatal(err)
	}
	// Start the pass immediately before this repository; the test database
	// holds the repositories of every other test as well.
	st.chunkSweep.cursor = string(repo[:len(repo)-1])
	first, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete)
	if err != nil || first.Repo != repo || first.Orphans != 1 || first.Removed != 0 {
		t.Fatal("pass did not visit the repository", first, err)
	}
	if st.chunkSweep.cursor != string(repo) {
		t.Fatal("pass did not advance", st.chunkSweep.cursor)
	}
	// End the pass: nothing is visited until the next one is due, except a
	// repository whose tracked orphans reach the end of their grace period.
	st.chunkSweep.cursor = "sha256:" + strings.Repeat("g", 64)
	if idle, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete); err != nil || idle.Repo != "" {
		t.Fatal("pass did not end", idle, err)
	}
	if st.chunkSweep.cursor != "" || !st.chunkSweep.passAfter.Equal(fixture.clock.Add(docChunkSweepPass)) {
		t.Fatal("next pass was not scheduled", st.chunkSweep.cursor, st.chunkSweep.passAfter)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepPass - time.Second)
	if idle, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete); err != nil || idle.Repo != "" {
		t.Fatal("pass restarted early or revisited a repository before its grace period", idle, err)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace - docChunkSweepPass + time.Second)
	st.chunkSweep.passAfter = fixture.clock.Add(time.Hour)
	due, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete)
	if err != nil || due.Repo != repo || due.Removed != 1 || due.Bodies != 1 {
		t.Fatal("due repository was not revisited", due, err)
	}
	if len(st.chunkSweep.repos) != 0 || st.chunkSweep.tracked != 0 {
		t.Fatal("cleaned repository is still tracked", len(st.chunkSweep.repos), st.chunkSweep.tracked)
	}
	if idle, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete); err != nil || idle.Repo != "" {
		t.Fatal("nothing was left to visit", idle, err)
	}
	// A caller's transaction cannot host the sweep's own lock order.
	err = st.WithinRepository(ctx, repo, func(ctx context.Context) error {
		_, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupDelete)
		return err
	})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatal("sweep ran inside a caller's transaction", err)
	}
}

func TestDocChunkDependenciesClassifiesStoredDocuments(t *testing.T) {
	ctx := context.Background()
	cir := chunkBigDoc(20)
	canonical, err := domain.CanonicalBytes(cir)
	if err != nil {
		t.Fatal(err)
	}
	hash := domain.HashContent(canonical)
	plan, chunked := domain.PlanDocChunks(canonical)
	if !chunked {
		t.Fatal("fixture must be chunked")
	}
	manifest, err := json.Marshal(plan.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	same := func(got, want []domain.ContentHash) bool {
		return fmt.Sprint(got) == fmt.Sprint(want)
	}

	// A chunk manifest names its chunks, compressed or not.
	for _, stored := range [][]byte{docCompress(manifest), manifest} {
		if chunks, err := docChunkDependencies(ctx, hash, stored); err != nil || !same(chunks, plan.Manifest.Chunks) {
			t.Fatal("chunk manifest", len(chunks), err)
		}
	}
	// A conversation root names the chunks of its manifest.
	root, _, err := domain.ConversationManifestForCIR(cir)
	if err != nil {
		t.Fatal(err)
	}
	rootBytes, err := domain.CanonicalConversationManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	rootHash, err := domain.ConversationManifestHash(root)
	if err != nil {
		t.Fatal(err)
	}
	if chunks, err := docChunkDependencies(ctx, rootHash, docCompress(rootBytes)); err != nil || !same(chunks, conversationChunkOrder(root)) || len(chunks) == 0 {
		t.Fatal("conversation root", len(chunks), err)
	}
	if _, err := docChunkDependencies(ctx, hash, docCompress(rootBytes)); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatal("conversation root stored under another hash was accepted", err)
	}
	// A whole-body document names nothing, in canonical or legacy spelling.
	if chunks, err := docChunkDependencies(ctx, hash, docCompress(canonical)); err != nil || len(chunks) != 0 {
		t.Fatal("canonical whole body", len(chunks), err)
	}
	legacy, err := json.MarshalIndent(cir, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if chunks, err := docChunkDependencies(ctx, hash, docCompress(legacy)); err != nil || len(chunks) != 0 {
		t.Fatal("legacy whole body", len(chunks), err)
	}
	// Anything else is refused: wrong hash, unknown fields, trailing data,
	// undecodable bytes, or a body too large to decode here.
	for name, stored := range map[string][]byte{
		"another document's body": docCompress(bytes.Replace(canonical, []byte(`"claude"`), []byte(`"codex"`), 1)),
		"unknown descriptor":      docCompress([]byte(`{"descriptor":"future","parts":[]}`)),
		"trailing value":          docCompress(append(append([]byte(nil), canonical...), []byte(`{}`)...)),
		"corrupt frame":           {0x28, 0xb5, 0x2f, 0xfd, 0xff, 0xff},
	} {
		if _, err := docChunkDependencies(ctx, hash, stored); !errors.Is(err, domain.ErrIntegrity) {
			t.Fatal(name, "was classified", err)
		}
	}
	oversized := docCompress(bytes.Repeat([]byte(" "), docChunkSweepDocBytes+1))
	if _, err := docChunkDependencies(ctx, hash, oversized); !errors.Is(err, domain.ErrDocumentResourceLimit) {
		t.Fatal("oversized body was decoded", err)
	}
}

// Report mode runs a visit up to the delete statements and rolls back. It
// counts exactly what delete mode then removes, changes no grant, body,
// storage account or ledger entry, and reports a set again only after it has
// been seen for another grace period.
func TestPGDocChunkSweepReportDeletesNothingAndCountsWhatDeleteRemoves(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	other := fixture.addRepo(t, "second")
	// The superseded tail of a grown capture: its body only this repository
	// owns. And an upload nobody finished whose bodies the other repository
	// of the namespace owns: those grants go, the bodies stay.
	first, grown := fixture.conversation(t, "", 30), fixture.conversation(t, "", 45)
	firstPlan, grownPlan := fixture.plan(t, first), fixture.plan(t, grown)
	tail := firstPlan.Order[len(firstPlan.Order)-1]
	for _, doc := range []domain.VerifiedSessionDoc{first, grown} {
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DeleteDoc(ctx, repo, first.Hash()); err != nil {
		t.Fatal(err)
	}
	shared := fixture.conversation(t, "shared", 20)
	sharedPlan := fixture.plan(t, shared)
	if _, err := st.PutVerifiedDoc(ctx, other, shared); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutChunks(ctx, repo, sharedPlan.Bodies); err != nil {
		t.Fatal(err)
	}
	orphans := 1 + len(sharedPlan.Bodies)
	tailBytes := int64(len(docCompress(firstPlan.Bodies[tail])))
	every := append(append(append([]domain.ContentHash(nil), firstPlan.Order...), grownPlan.Order...), sharedPlan.Order...)
	owned := len(fixture.owned(t, repo, every))
	before := fixture.accounting(t)
	untouched := func(when string) {
		t.Helper()
		if got := len(fixture.owned(t, repo, every)); got != owned {
			t.Fatal("report removed grants", when, got, owned)
		}
		if !fixture.stored(t, tail) {
			t.Fatal("report removed the tail body", when)
		}
		if after := fixture.accounting(t); after != before {
			t.Fatalf("report changed the storage accounting %s: %+v, was %+v", when, after, before)
		}
		for _, check := range []struct {
			repo domain.ContentHash
			doc  domain.VerifiedSessionDoc
		}{{repo, grown}, {other, shared}} {
			if err := fixture.readsBack(check.repo, check.doc); err != nil {
				t.Fatal("document no longer reads back", when, err)
			}
		}
	}

	if result := fixture.report(t, repo); result.Orphans != orphans || result.Waiting != orphans || result.WouldRemove != 0 {
		t.Fatalf("first sighting: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	reported := fixture.report(t, repo)
	if reported.Orphans != orphans || reported.WouldRemove != orphans || reported.WouldFreeBodies != 1 || reported.WouldFreeBytes != tailBytes || reported.Deferred != 0 || reported.Waiting != 0 {
		t.Fatalf("after the grace period: %+v, tail is %d stored bytes", reported, tailBytes)
	}
	untouched("after the report")
	// What was reported is forgotten as if it had been deleted: the next
	// visit starts its grace period again instead of reporting it each tick.
	if len(st.chunkSweep.repos) != 0 || st.chunkSweep.tracked != 0 {
		t.Fatal("reported orphans are still tracked", len(st.chunkSweep.repos), st.chunkSweep.tracked)
	}
	if again := fixture.report(t, repo); again.WouldRemove != 0 || again.Waiting != orphans {
		t.Fatalf("report repeated before another grace period: %+v", again)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if again := fixture.report(t, repo); again.WouldRemove != reported.WouldRemove || again.WouldFreeBodies != reported.WouldFreeBodies || again.WouldFreeBytes != reported.WouldFreeBytes {
		t.Fatalf("second report differs: %+v, first %+v", again, reported)
	}
	untouched("after two reports")

	// Delete mode removes exactly what was reported.
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	removed := fixture.sweep(t, repo)
	if removed.Removed != reported.WouldRemove || removed.Bodies != reported.WouldFreeBodies || removed.Bytes != reported.WouldFreeBytes || removed.WouldRemove != 0 {
		t.Fatalf("deletion %+v differs from the report %+v", removed, reported)
	}
	if fixture.stored(t, tail) || fixture.owned(t, repo, []domain.ContentHash{tail})[tail] {
		t.Fatal("tail survived the deletion")
	}
	if after := fixture.accounting(t); before.objectBytes-after.objectBytes != tailBytes || after.entries != before.entries+1 {
		t.Fatalf("deletion metered %d bytes in %d entries, want %d in one", before.objectBytes-after.objectBytes, after.entries-before.entries, tailBytes)
	}
	if err := fixture.readsBack(other, shared); err != nil {
		t.Fatal("other repository's document no longer reads back", err)
	}
}

// Every statement a visit runs, in both modes, against a database migrated to
// the head of the bundled migrations. A migration that drops or renames
// something the sweep reads fails here, not in production.
func TestPGDocChunkSweepVisitsADatabaseMigratedToHead(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	if err := st.VerifyMigrations(ctx, "../../../../schemas/db/migrations"); err != nil {
		t.Fatal("test database is not at the head of the bundled migrations", err)
	}
	// A stored manifest, a pending job and an orphan: every query of the
	// live set and of the deletion has rows to read.
	stored, pending := fixture.conversation(t, "stored", 20), fixture.conversation(t, "pending", 20)
	if _, err := st.PutVerifiedDoc(ctx, repo, stored); err != nil {
		t.Fatal(err)
	}
	pendingPlan := fixture.plan(t, pending)
	if _, _, err := st.PutChunks(ctx, repo, pendingPlan.Bodies); err != nil {
		t.Fatal(err)
	}
	job, err := domain.NewDocFinalizationJob(repo, pending.Hash(), pendingPlan.Manifest, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueDocJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	body := []byte(t.Name() + string(repo))
	orphan := domain.HashContent(body)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{orphan: body}); err != nil {
		t.Fatal(err)
	}
	st.chunkSweep.cursor = string(repo[:len(repo)-1])
	first, err := st.SweepNextDocChunks(ctx, domain.DocChunkCleanupReport)
	if err != nil || first.Repo != repo || first.Orphans != 1 || first.Waiting != 1 {
		t.Fatal("pass visit on the migrated schema", first, err)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if result := fixture.report(t, repo); result.WouldRemove != 1 || result.WouldFreeBodies != 1 {
		t.Fatalf("report on the migrated schema: %+v", result)
	}
	fixture.sweep(t, repo)
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	if result := fixture.sweep(t, repo); result.Removed != 1 || result.Bodies != 1 || result.Bytes <= 0 {
		t.Fatalf("deletion on the migrated schema: %+v", result)
	}
	if err := fixture.readsBack(repo, stored); err != nil {
		t.Fatal(err)
	}
	if owned := fixture.owned(t, repo, pendingPlan.Order); len(owned) != len(pendingPlan.Bodies) {
		t.Fatal("pending job lost chunks", len(owned))
	}
	// Off is not a visit, and no other value may reach the deletion.
	for _, cleanup := range []domain.DocChunkCleanup{domain.DocChunkCleanupOff, "", "Delete"} {
		if _, err := st.SweepOrphanDocChunks(ctx, repo, cleanup); !errors.Is(err, domain.ErrValidation) {
			t.Fatal("sweep accepted a mode that does not visit", cleanup, err)
		}
		if _, err := st.SweepNextDocChunks(ctx, cleanup); !errors.Is(err, domain.ErrValidation) {
			t.Fatal("pass accepted a mode that does not visit", cleanup, err)
		}
	}
}

// tracked returns the orphans the worker tracks in the repository.
func (fixture *chunkSweepFixture) tracked(repo domain.ContentHash) map[domain.ContentHash]bool {
	tracked := make(map[domain.ContentHash]bool)
	if state := fixture.store.chunkSweep.repos[repo]; state != nil {
		for hash := range state.chunks {
			tracked[hash] = true
		}
	}
	return tracked
}

// A repository with more documents than one visit can read is read over
// several visits, and its orphans are listed only once every document is read.
// The listing is made against the documents as they are then: one stored
// between visits keeps its chunks even where it sorts before the documents
// already read, one rewritten between visits counts in its new version, and
// one deleted between visits no longer keeps anything. Delete mode then removes
// exactly the true orphans, and the check under the locks still catches a
// document committed after the listing.
func TestPGDocChunkSweepReadsALargeRepositoryOverSeveralVisits(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	// Two document objects per visit, listed two per statement.
	st.chunkSweep.readLimit, st.chunkSweep.page = 2, 2

	docs := fixture.conversations(t, 7)
	added, stored, abandoned := docs[0], docs[1:6], docs[6]
	for _, doc := range stored {
		if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
			t.Fatal(err)
		}
	}
	// The first visit reads the two documents that sort first: one is then
	// deleted and the other rewritten.
	removed, rewritten := stored[0], stored[1]
	removedPlan, rewrittenPlan := fixture.plan(t, removed), fixture.plan(t, rewritten)

	// The rewritten document's object is cut once more inside its first chunk,
	// as another implementation may store it. The two halves are uploaded now
	// and named only once the object is rewritten.
	first := rewrittenPlan.Bodies[rewrittenPlan.Order[0]]
	left, right := first[:len(first)/2], first[len(first)/2:]
	halves := []domain.ContentHash{domain.HashContent(left), domain.HashContent(right)}
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{halves[0]: left, halves[1]: right}); err != nil {
		t.Fatal(err)
	}
	recut := domain.DocChunkManifest{Format: rewrittenPlan.Manifest.Format, Envelope: rewrittenPlan.Manifest.Envelope,
		Chunks: append(append([]domain.ContentHash(nil), halves...), rewrittenPlan.Manifest.Chunks[1:]...)}
	recutBytes, err := json.Marshal(recut)
	if err != nil {
		t.Fatal(err)
	}

	// The chunks of the document that sorts first are uploaded now; its
	// manifest is stored between visits, before what the first visit read.
	addedPlan := fixture.plan(t, added)
	// And an upload nobody finished. It sorts after every stored document, so
	// that once its manifest is committed the check under the locks reaches it
	// only on its third page, whatever the hashes of this run.
	abandonedPlan := fixture.plan(t, abandoned)
	for _, plan := range []domain.DocChunkPlan{addedPlan, abandonedPlan} {
		if _, _, err := st.PutChunks(ctx, repo, plan.Bodies); err != nil {
			t.Fatal(err)
		}
	}

	// The first visit reads two documents and lists nothing.
	result := fixture.report(t, repo)
	if result.Read != 2 || result.Unread != len(stored)-2 || result.Orphans != 0 || result.Waiting != 0 || len(fixture.tracked(repo)) != 0 {
		t.Fatalf("first visit: %+v", result)
	}
	if state := st.chunkSweep.repos[repo]; state == nil || !state.visit.Equal(fixture.clock.Add(docChunkSweepRevisit)) {
		t.Fatal("repository left unread was not scheduled for the next tick")
	}

	// Between visits: one document is deleted, one rewritten, one stored.
	if err := st.DeleteDoc(ctx, repo, removed.Hash()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE blobs SET bytes=$2 WHERE hash=$1`, string(rewritten.Hash()), docCompress(recutBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutVerifiedDoc(ctx, repo, added); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetDoc(ctx, repo, rewritten.Hash()); err != nil || domain.ValidateSessionDocHash(got) != nil {
		t.Fatal("fixture: the rewritten object must still read back", err)
	}

	// The remaining visits read on: the stored and the rewritten document
	// first, as they are now, and then the rest.
	visits := 1
	for unread := result.Unread; ; {
		fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
		result = fixture.report(t, repo)
		visits++
		if result.Read == 0 || result.Read > 2 || result.Unread > unread {
			t.Fatalf("visit %d did not read on: %+v", visits, result)
		}
		if result.Unread == 0 {
			break
		}
		if result.Orphans != 0 || len(fixture.tracked(repo)) != 0 {
			t.Fatalf("visit %d listed orphans before every document was read: %+v", visits, result)
		}
		unread = result.Unread
	}
	if visits < 4 {
		t.Fatal("repository was read in fewer visits than its documents need", visits)
	}

	// The orphans: the deleted document's chunks, the first chunk of the
	// rewritten document's earlier cut and the unfinished upload.
	want := map[domain.ContentHash]bool{rewrittenPlan.Order[0]: true}
	for _, chunk := range append(append([]domain.ContentHash(nil), removedPlan.Order...), abandonedPlan.Order...) {
		want[chunk] = true
	}
	if result.Orphans != len(want) || result.Waiting != len(want) || result.WouldRemove != 0 {
		t.Fatalf("listing after the last document was read: %+v, want %d orphans", result, len(want))
	}
	if got := fixture.tracked(repo); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("tracked %v, want %v", got, want)
	}
	scan := st.chunkSweep.scans[repo]
	if scan == nil || scan.reading || scan.docs[removed.Hash()] != nil || len(scan.docs) != len(stored) {
		t.Fatal("what was read does not match the stored documents", scan)
	}

	// Once read, a visit reads only what changed and lists at once.
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	reported := fixture.report(t, repo)
	if reported.Read != 0 || reported.Unread != 0 || reported.WouldRemove != len(want) || reported.WouldFreeBodies != len(want) || reported.Deferred != 0 {
		t.Fatalf("report after the grace period: %+v", reported)
	}

	// Delete mode: first sighting, then the grace period.
	if result := fixture.sweep(t, repo); result.Orphans != len(want) || result.Removed != 0 || result.Read != 0 {
		t.Fatalf("first sighting in delete mode: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	var due []docChunkOrphan
	for hash, seen := range st.chunkSweep.repos[repo].chunks {
		due = append(due, docChunkOrphan{hash: hash, xmin: seen.xmin})
	}
	// Someone finishes the abandoned upload after the listing, without
	// touching its chunk grants: only the check under the locks can see it.
	manifest, err := json.Marshal(abandonedPlan.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, string(abandoned.Hash()), docCompress(manifest)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, string(repo), string(abandoned.Hash())); err != nil {
		t.Fatal(err)
	}
	if first, err := listDocChunkSources(ctx, st.pool, repo, "", st.chunkSweep.pageSize()); err != nil || len(first) != 2 || first[1].source.hash >= abandoned.Hash() {
		t.Fatal("fixture: the finished upload must not be on the first page of the check", first, err)
	}
	outcome, err := st.removeOrphanDocChunks(ctx, repo, scan, due, domain.DocChunkCleanupDelete)
	if err != nil || len(outcome.removed) != len(want)-len(abandonedPlan.Bodies) || outcome.bodies != len(outcome.removed) {
		t.Fatal("deletion under the locks", outcome, err)
	}
	for _, hash := range outcome.removed {
		if _, finished := abandonedPlan.Bodies[hash]; finished || !want[hash] {
			t.Fatal("deleted a chunk a stored document names", hash)
		}
	}
	every := append(append(append([]domain.ContentHash(nil), halves...), addedPlan.Order...), abandonedPlan.Order...)
	for _, doc := range stored {
		every = append(every, fixture.plan(t, doc).Order...)
	}
	owned := fixture.owned(t, repo, every)
	for _, chunk := range every {
		if _, finished := abandonedPlan.Bodies[chunk]; owned[chunk] != (!want[chunk] || finished) {
			t.Fatal("chunk ownership after the deletion", chunk, owned[chunk])
		}
	}
	// Every stored document reads back from the chunks that are left.
	for _, doc := range append(append([]domain.VerifiedSessionDoc(nil), stored[2:]...), added, abandoned) {
		if err := fixture.readsBack(repo, doc); err != nil {
			t.Fatal("document no longer reads back", err)
		}
	}
	if got, err := st.GetDoc(ctx, repo, rewritten.Hash()); err != nil || domain.ValidateSessionDocHash(got) != nil {
		t.Fatal("rewritten document no longer reads back", err)
	}
	// Nothing is left to remove.
	fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
	if result := fixture.sweep(t, repo); result.Orphans != 0 || result.Removed != 0 || result.Read != 1 {
		t.Fatalf("after the deletion: %+v", result)
	}
}

// A visit close to its deadline still reads one document object, so that a
// repository is read even when every visit is short, and leaves the rest for
// later visits.
func TestPGDocChunkSweepReadsAtLeastOneDocumentPerVisit(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	for index := 0; index < 3; index++ {
		if _, err := st.PutVerifiedDoc(ctx, repo, fixture.conversation(t, fmt.Sprint(index), 20)); err != nil {
			t.Fatal(err)
		}
	}
	body := []byte(t.Name() + string(repo))
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{domain.HashContent(body): body}); err != nil {
		t.Fatal(err)
	}
	for unread := 2; unread >= 0; unread-- {
		short, cancel := context.WithTimeout(ctx, docChunkSweepReadReserve-time.Second)
		result, err := st.SweepOrphanDocChunks(short, repo, domain.DocChunkCleanupReport)
		cancel()
		if err != nil || result.Read != 1 || result.Unread != unread || (result.Orphans == 1) != (unread == 0) {
			t.Fatal("short visit", unread, result, err)
		}
	}
}

// What was read of a repository is kept for its next visits, within a memory
// bound for the repositories not being visited: the least recently visited go
// first, and a repository still being read is never dropped.
func TestDocChunkSweepKeepsWhatItReadWithinItsBound(t *testing.T) {
	sweeper := &docChunkSweeper{}
	held := func(refs int, reading bool) *docChunkSweepScan {
		scan := newDocChunkSweepScan()
		ids := make([]uint64, refs)
		for index := range ids {
			ids[index] = uint64(index)
		}
		scan.put(docChunkSweepSource{hash: domain.HashContent([]byte(fmt.Sprint(refs))), incarnation: "1"}, ids)
		scan.reading = reading
		return scan
	}
	repo := func(name string) domain.ContentHash { return domain.HashContent([]byte(name)) }
	sweeper.scanFor(repo("old"))
	sweeper.scans[repo("old")] = held(100, false)
	sweeper.scanFor(repo("reading"))
	sweeper.scans[repo("reading")] = held(100, true)
	sweeper.scanFor(repo("recent"))
	sweeper.scans[repo("recent")] = held(100, false)
	size := sweeper.scans[repo("old")].bytes()
	for name, scan := range map[string]*docChunkSweepScan{"old": sweeper.scans[repo("old")], "reading": sweeper.scans[repo("reading")], "recent": sweeper.scans[repo("recent")]} {
		scan.used = map[string]uint64{"old": 1, "reading": 0, "recent": 3}[name]
	}
	// Within the bound nothing is dropped.
	sweeper.keep = 3 * size
	if sweeper.scanFor(repo("visited")); len(sweeper.scans) != 4 {
		t.Fatal("dropped what was read within the bound", len(sweeper.scans))
	}
	// Over it the least recently visited finished one goes first.
	sweeper.keep = 2 * size
	sweeper.scanFor(repo("visited"))
	if _, kept := sweeper.scans[repo("old")]; kept || len(sweeper.scans) != 3 {
		t.Fatal("did not drop the least recently visited", len(sweeper.scans))
	}
	// Never the one being read, nor the one visited.
	sweeper.keep = 1
	visited := sweeper.scanFor(repo("visited"))
	if _, kept := sweeper.scans[repo("reading")]; !kept || sweeper.scans[repo("visited")] != visited || len(sweeper.scans) != 2 {
		t.Fatal("dropped a repository still being read, or the visited one", len(sweeper.scans))
	}
	// A dropped document gives its references back.
	scan := held(3, false)
	scan.drop(domain.HashContent([]byte("3")))
	if scan.refs != 0 || len(scan.live) != 0 || len(scan.docs) != 0 {
		t.Fatal("dropping a document left references behind", scan.refs, len(scan.live), len(scan.docs))
	}
}

// The check under the locks skips a stored document only when the scan holds
// it in the version the listing used, which names none of the orphans. A
// document whose object changed after the listing is read again, whether it
// was rewritten in place (a new source version) or deleted and stored again
// under the same hash (a new incarnation), so the chunks its new version names
// are kept. The changed document sorts last and the check lists one document
// per statement, so it is reached only on the last page.
func TestPGDocChunkSweepRechecksDocumentsChangedSinceTheListing(t *testing.T) {
	for _, change := range []string{"rewritten", "stored again"} {
		t.Run(change, func(t *testing.T) {
			fixture := newChunkSweepFixture(t)
			st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
			st.chunkSweep.page = 1
			var docs []domain.VerifiedSessionDoc
			for index := 0; index < 3; index++ {
				doc := fixture.conversation(t, fmt.Sprint(change, index), 20)
				if _, err := st.PutVerifiedDoc(ctx, repo, doc); err != nil {
					t.Fatal(err)
				}
				docs = append(docs, doc)
			}
			sort.Slice(docs, func(left, right int) bool { return docs[left].Hash() < docs[right].Hash() })
			doc := docs[len(docs)-1]
			plan := fixture.plan(t, doc)
			// Its first chunk cut in two, uploaded now and named only once the
			// object changes.
			first := plan.Bodies[plan.Order[0]]
			left, right := first[:len(first)/2], first[len(first)/2:]
			halves := []domain.ContentHash{domain.HashContent(left), domain.HashContent(right)}
			if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{halves[0]: left, halves[1]: right}); err != nil {
				t.Fatal(err)
			}
			recut, err := json.Marshal(domain.DocChunkManifest{Format: plan.Manifest.Format, Envelope: plan.Manifest.Envelope,
				Chunks: append(append([]domain.ContentHash(nil), halves...), plan.Manifest.Chunks[1:]...)})
			if err != nil {
				t.Fatal(err)
			}

			// The listing finds the halves unnamed.
			if result := fixture.report(t, repo); result.Read != len(docs) || result.Unread != 0 || result.Orphans != len(halves) {
				t.Fatalf("listing: %+v", result)
			}
			scan := st.chunkSweep.scans[repo]
			if scan == nil || scan.reading || scan.docs[doc.Hash()] == nil {
				t.Fatal("the listing did not read every document", scan)
			}
			listed := scan.docs[doc.Hash()].source
			var due []docChunkOrphan
			for hash, seen := range st.chunkSweep.repos[repo].chunks {
				due = append(due, docChunkOrphan{hash: hash, xmin: seen.xmin})
			}

			switch change {
			case "rewritten":
				if _, err := st.pool.Exec(ctx, `UPDATE blobs SET bytes=$2 WHERE hash=$1`, string(doc.Hash()), docCompress(recut)); err != nil {
					t.Fatal(err)
				}
			case "stored again":
				hash := string(doc.Hash())
				for _, statement := range []struct {
					sql       string
					arguments []any
				}{
					{`DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=$2`, []any{string(repo), hash}},
					{`DELETE FROM blobs WHERE hash=$1`, []any{hash}},
					{`INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, []any{hash, docCompress(recut)}},
					{`INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'doc',$2)`, []any{string(repo), hash}},
				} {
					if _, err := st.pool.Exec(ctx, statement.sql, statement.arguments...); err != nil {
						t.Fatal(err)
					}
				}
			}
			// The object is now another version of the same document, told
			// from the one listed by its source version alone, or by its
			// incarnation alone.
			rows, err := listDocChunkSources(ctx, st.pool, repo, "", len(docs))
			if err != nil {
				t.Fatal(err)
			}
			var current docChunkSweepSource
			for _, row := range rows {
				if row.source.hash == doc.Hash() {
					current = row.source
				}
			}
			sameIncarnation, sameVersion := current.incarnation == listed.incarnation, current.version == listed.version
			if current.hash != doc.Hash() || scan.holds(current) || sameIncarnation != (change == "rewritten") || sameVersion != (change == "stored again") {
				t.Fatal("fixture: the changed object", listed, current)
			}

			// A report runs the same check as a deletion; neither may count
			// the halves.
			for _, cleanup := range []domain.DocChunkCleanup{domain.DocChunkCleanupReport, domain.DocChunkCleanupDelete} {
				outcome, err := st.removeOrphanDocChunks(ctx, repo, scan, due, cleanup)
				if err != nil || len(outcome.removed) != 0 || outcome.bodies != 0 || outcome.busy || outcome.slow {
					t.Fatal("deleted or reported chunks the changed document names", cleanup, outcome, err)
				}
			}
			if owned := fixture.owned(t, repo, halves); len(owned) != len(halves) || !fixture.stored(t, halves[0]) || !fixture.stored(t, halves[1]) {
				t.Fatal("chunks the changed document names are gone", owned)
			}
			if err := fixture.readsBack(repo, doc); err != nil {
				t.Fatal("changed document no longer reads back", err)
			}

			// The next visit reads the new version alone: the chunk only the
			// earlier cut named is the orphan now.
			fixture.clock = fixture.clock.Add(docChunkSweepRevisit)
			if result := fixture.report(t, repo); result.Read != 1 || result.Orphans != 1 || !fixture.tracked(repo)[plan.Order[0]] {
				t.Fatalf("visit after the change: %+v", result)
			}
		})
	}
}

// The check under the locks holds the repository lock for at most its limit.
// A check that runs past it starts no further statement and rolls back:
// nothing is removed or reported, the orphans stay tracked with their grace
// period, the visit fails and the repository waits for a later pass.
func TestPGDocChunkSweepBoundsHowLongTheCheckHoldsTheRepositoryLock(t *testing.T) {
	fixture := newChunkSweepFixture(t)
	st, ctx, repo := fixture.store, fixture.ctx, fixture.repo
	if _, err := st.PutVerifiedDoc(ctx, repo, fixture.conversation(t, "stored", 20)); err != nil {
		t.Fatal(err)
	}
	body := []byte(t.Name() + string(repo))
	orphan := domain.HashContent(body)
	if _, _, err := st.PutChunks(ctx, repo, map[domain.ContentHash][]byte{orphan: body}); err != nil {
		t.Fatal(err)
	}
	if result := fixture.report(t, repo); result.Orphans != 1 {
		t.Fatalf("listing: %+v", result)
	}
	fixture.clock = fixture.clock.Add(docChunkSweepGrace)
	before := fixture.accounting(t)

	// Every check now runs out of time before it lists the first document.
	st.chunkSweep.checkHold = time.Nanosecond
	for _, cleanup := range []domain.DocChunkCleanup{domain.DocChunkCleanupReport, domain.DocChunkCleanupDelete} {
		result, err := st.SweepOrphanDocChunks(ctx, repo, cleanup)
		if !errors.Is(err, errDocChunkCheckTooLong) || !strings.Contains(err.Error(), "nothing was removed or reported") ||
			result.Removed != 0 || result.WouldRemove != 0 || result.Deferred != 1 {
			t.Fatal("check past its limit", cleanup, result, err)
		}
		state := st.chunkSweep.repos[repo]
		if state == nil || !fixture.tracked(repo)[orphan] || !state.visit.Equal(fixture.clock.Add(docChunkSweepPass)) {
			t.Fatal("orphan not kept for a later pass", cleanup, state)
		}
		if !fixture.owned(t, repo, []domain.ContentHash{orphan})[orphan] || !fixture.stored(t, orphan) {
			t.Fatal("check past its limit deleted the orphan", cleanup)
		}
	}
	if after := fixture.accounting(t); after != before {
		t.Fatal("check past its limit changed the storage accounting", before, after)
	}

	// Within the limit the same orphan is removed: it kept its grace period.
	st.chunkSweep.checkHold = 0
	if result := fixture.sweep(t, repo); result.Removed != 1 || result.Bodies != 1 {
		t.Fatalf("visit within the limit: %+v", result)
	}
}
