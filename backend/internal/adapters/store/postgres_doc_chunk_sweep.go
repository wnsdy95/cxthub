//go:build postgres

package store

// Orphan document chunk cleanup for PostgreSQL: the counterpart of
// FSStore.repackRepo's mark and sweep.
//
// A repository owns a chunk through a repo_blobs row of kind 'chunk'. Deleting
// a document (DeleteDoc) removes the manifest only, so the chunks nothing else
// names stay behind: typically the partial tail of an earlier capture of a
// conversation that has since grown. The sweep removes those grants and then
// the chunk bodies no repository owns any more.
//
// A chunk is live while either of these names it:
//   - the stored manifest of a document the repository owns,
//   - a finalization job that is waiting, running or retrying.
//
// Learning which chunks the stored documents name means fetching and decoding
// every document object, which a large repository cannot do in one visit. So
// the sweep keeps, per repository, what it read: each document's object
// version (incarnation and source version) with the chunks that version
// names. A listing goes through all the documents the repository owns, a page
// per statement, reads only those whose current version it does not hold
// until the visit's reading budget is spent, and at its end forgets the
// documents it did not find; the rest is read by the next listing. A large
// repository's listing does not have to fit in one visit: it pauses when the
// visit's reading budget is spent and the next visit goes on from the last
// document it listed. Orphans are listed only after a listing that left no
// document unread, so they are always listed against the chunks of every
// document the repository owned when that listing reached it, including
// documents added or rewritten between visits.
//
// Before its first page a listing takes a snapshot (pg_current_snapshot()).
// Every write of a document stamps the writing transaction's identifier:
// repo_blobs.change_xid for a grant inserted or updated, blob_rewrites for an
// object rewritten in place (migration 0202). A write the snapshot sees was
// seen by every page of the listing. The check under the locks (below) reads
// only the documents whose stamp the snapshot does not see, through an index
// on (repo_id, change_xid), so its cost follows the documents written since the
// listing began, not the size of the repository. Of those it skips a document
// only when the scan holds it in the exact version that the listing used (same
// incarnation and source version), whose chunks are therefore none of the
// orphans, and reads every other one: added, rewritten, or deleted and stored
// again since. A document that existed before 0202 and was not written since
// has no stamp, and was seen by the listing like any other the snapshot sees.
//
// An upload in progress has stored chunks whose manifest does not exist yet.
// Those survive because an orphan is deleted only after this process has seen
// the same grant unreferenced for a whole grace period. The period starts when
// the grant is first seen, which is after its transaction committed. It is kept
// in memory: a restart only delays the cleanup.
//
// The period belongs to the grant row, not to an upload. An upload that relies
// on a grant which was already an orphan (the server answered "have" for it,
// or PutChunks found it stored) does not restart it. If that grant's period
// ends before the upload is finalized, the chunk is deleted, finalization is
// refused and the client sends the chunk again. No stored document is touched.
//
// Deletion runs in one repository transaction (WithinRepository), the lock
// every job enqueue and job completion takes first. Inside it the sweep pins
// the storage account the metering trigger will update, then takes the raw
// representation advisory locks of the candidate chunks, the same locks PutDoc
// and PutChunks take before they touch a chunk, and finally the rows. Writers
// that rely on a grant without that advisory lock (root publication, job
// enqueue, PutDoc adopting a stored manifest) share-lock the grant row instead.
// The lock steps never wait: a candidate another transaction is using is left
// for a later visit. With the locks held the live set is computed again, so a
// manifest or job committed in the meantime keeps its chunks.
//
// In report mode (domain.DocChunkCleanupReport) a visit does all of this up to
// the delete statements. It then counts what they would remove, rolls the
// transaction back and forgets the orphans it reported, as a deletion would
// have; the next pass sees them again and reports them after another grace
// period. A report commits nothing: no grant, body, storage account or ledger
// entry changes. Its batches are sized like a deletion's, so a report takes
// the repository lock no more often than a deletion would. The orphans it
// reported are still there, so in a repository with more orphans than this
// process tracks the next listing starts after the last one reported; the
// whole backlog is reported in turn, not the same first orphans every time.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// docChunkSweepGrace is how long a chunk must stay unreferenced before it
	// is deleted. It has to outlast the longest upload: chunks arrive first
	// and the manifest that names them last.
	docChunkSweepGrace = time.Hour
	// docChunkSweepPass spaces out full passes over the repositories. A pass
	// only discovers orphans; a repository is revisited when its own grace
	// period ends, whatever the pass is doing.
	docChunkSweepPass = time.Hour
	// docChunkSweepRevisit is the shortest time before a repository whose
	// orphans were in use is looked at again.
	docChunkSweepRevisit = time.Minute
	// One transaction deletes at most docChunkSweepBatch grants. Each grant
	// runs the metering trigger. Each body deleted is then checked against
	// every table that references blobs: repo_blobs, and through ON DELETE
	// CASCADE doc_read_indexes_v3, doc_range_indexes_v1,
	// doc_range_generations_v2, blob_source_incarnations (which holds a row
	// for every body) and blob_rewrites. All of these are index lookups, so the cost of a
	// deletion does not grow with the deployment, but it grows with the size
	// of the body and with the load on the server. On PostgreSQL 16 with
	// 200,000 stored bodies a grant cost 0.25 to 0.9 ms, so 256 grants of
	// 390 KiB bodies took about 0.25 s. The batch still starts small, because
	// the transaction holds the repository lock and the namespace's storage
	// account, and is resized from the measured cost of a deletion to keep the
	// delete statements near docChunkSweepHold. A report counts at most as
	// many grants per transaction and is resized the same way, from the
	// statement that counts what the deletes would remove; a process runs in
	// one mode, so neither sizes the other.
	docChunkSweepBatch      = 256
	docChunkSweepFirstBatch = 16
	docChunkSweepHold       = time.Second
	// Before its delete statements a transaction reads, under the repository
	// lock, the documents written since the listing began (namedDocChunks).
	// That costs the same for any batch and grows with the writes to the
	// repository since then, not with its size. Before migration 0202 it
	// listed every document, about 2.5 s for 300,000 on PostgreSQL 16, and a
	// repository of more than roughly 250,000 documents was never cleaned.
	// The batch resizer leaves it out on purpose, since smaller batches would
	// only repeat it more often. Once a transaction has held the lock for
	// docChunkSweepCheckHold, the check starts no further statement: it rolls
	// back, the visit fails, and the repository is tried again on a later
	// pass.
	docChunkSweepCheckHold = 2 * time.Second
	// A visit does not start another transaction this close to its deadline.
	docChunkSweepReserve = 5 * time.Second
	// The listing of the repository's chunk grants starts no statement after
	// its first this close to the visit's deadline, so that some time is left
	// for a deletion batch. The orphans it found are then the ones it uses.
	docChunkSweepListReserve = docChunkSweepReserve + docChunkSweepCheckHold
	// Chunk grants listed per statement.
	docChunkSweepChunkPage = 16384
	// Orphans tracked per repository and per process. Untracked orphans are
	// picked up once tracked ones have been deleted, or in report mode
	// reported.
	docChunkSweepRepoTracked = 16384
	docChunkSweepTracked     = 65536
	// A visit reads document objects until docChunkSweepReadReserve before its
	// deadline, and always at least one, so that even short visits get on; the
	// reserve is what is left for listing the orphans and deleting them once
	// the last object is read. A worker visit of 20 s thus reads for about
	// 10 s.
	docChunkSweepReadReserve = 10 * time.Second
	// Documents are listed docChunkSweepPage per statement and their objects
	// fetched at most docChunkSweepFetchDocs or docChunkSweepFetchBytes per
	// statement, so that no statement grows with the repository. This matters
	// most in the check under the locks, where every statement runs under the
	// statement timeout below. A listing that is not done when the visit's
	// reading budget is spent pauses after its current page, and the next
	// visit goes on from there; the visit's deadline therefore never cuts a
	// large repository's listing short.
	docChunkSweepPage       = 1024
	docChunkSweepFetchDocs  = 64
	docChunkSweepFetchBytes = 4 << 20
	// docChunkSweepKeptBytes roughly bounds the memory that what was read of
	// repositories other than the one being visited keeps between visits. The
	// least recently visited are dropped first, and read again when next
	// visited. What was read of a repository whose reading is not finished is
	// never dropped, so that its reading goes on where it stopped.
	docChunkSweepKeptBytes = 64 << 20
	// docChunkSweepDocBytes bounds a stored document object the sweep decodes.
	// Manifests are far smaller; a larger legacy whole-body document leaves
	// its repository unswept rather than decoded in a serving process.
	docChunkSweepDocBytes = 16 << 20
	// A lock wait in the deletion transaction means a writer is using what the
	// sweep wants: give up before the deadlock detector (deadlock_timeout, 1s
	// by default) could pick that writer as its victim. The statement timeout
	// is the hard bound on how long one statement can keep the repository
	// lock and the namespace's storage account row.
	docChunkSweepTimeouts = `SET LOCAL lock_timeout='500ms'; SET LOCAL statement_timeout='5s'`
)

var _ outbound.DocChunkMaintenance = (*PostgresStore)(nil)

// docChunkSweepSource identifies the exact bytes of a stored document object:
// an update advances the version, delete and re-insert changes the incarnation.
type docChunkSweepSource struct {
	hash        domain.ContentHash
	incarnation string
	version     int64
}

// docChunkSweepDoc is what was read of one stored document: the version of its
// object and the live ids of the chunks that version names.
type docChunkSweepDoc struct {
	source docChunkSweepSource
	ids    []uint64
	seen   uint64 // the last listing that found the document in the repository
}

// docChunkSweepScan is what visits read of one repository's stored documents.
type docChunkSweepScan struct {
	docs map[domain.ContentHash]*docChunkSweepDoc
	// live counts, for each chunk, the documents read that name it.
	live map[uint64]int32
	refs int // chunk references held in docs
	// listing numbers the listings of the repository's documents.
	listing uint64
	// unread counts the documents the last listing found and could not read.
	// reading is set until a listing gets through with none left unread;
	// only then do the documents read name every live chunk.
	unread  int
	reading bool
	used    uint64 // the visit that last used it, for docChunkSweepKeptBytes
	// open is set while a listing is under way: it has listed the documents
	// up to cursor, listed of them, since the snapshot pending.
	open    bool
	cursor  domain.ContentHash
	listed  int
	pending string
	// mark is the snapshot taken before the last listing that left nothing
	// unread: the check under the locks reads the documents written since.
	mark string
}

func newDocChunkSweepScan() *docChunkSweepScan {
	return &docChunkSweepScan{docs: make(map[domain.ContentHash]*docChunkSweepDoc), live: make(map[uint64]int32), reading: true}
}

// holds reports whether the scan read the document in the version listed. An
// object without an incarnation cannot be told from one stored again under
// the same hash, so it is never taken as read.
func (scan *docChunkSweepScan) holds(source docChunkSweepSource) bool {
	if scan == nil || source.incarnation == "" {
		return false
	}
	doc := scan.docs[source.hash]
	return doc != nil && doc.source == source
}

// put records what a version of a document names, in place of what an earlier
// version named.
func (scan *docChunkSweepScan) put(source docChunkSweepSource, ids []uint64) {
	scan.drop(source.hash)
	for _, id := range ids {
		scan.live[id]++
	}
	scan.refs += len(ids)
	scan.docs[source.hash] = &docChunkSweepDoc{source: source, ids: ids, seen: scan.listing}
}

func (scan *docChunkSweepScan) drop(hash domain.ContentHash) {
	doc := scan.docs[hash]
	if doc == nil {
		return
	}
	for _, id := range doc.ids {
		if scan.live[id]--; scan.live[id] <= 0 {
			delete(scan.live, id)
		}
	}
	scan.refs -= len(doc.ids)
	delete(scan.docs, hash)
}

// bytes estimates the memory the scan holds: about 8 bytes per chunk
// reference, 192 per document and 32 per live chunk.
func (scan *docChunkSweepScan) bytes() int {
	return 8*scan.refs + 192*len(scan.docs) + 32*len(scan.live)
}

type docChunkObservation struct {
	xmin  uint32
	first time.Time
}

type docChunkSweepRepo struct {
	chunks  map[domain.ContentHash]docChunkObservation
	visit   time.Time
	strikes int // consecutive visits cut short by their deadline
}

type docChunkSweeper struct {
	run       sync.Mutex
	now       func() time.Time
	grace     time.Duration
	perRepo   int
	cursor    string
	passAfter time.Time
	repos     map[domain.ContentHash]*docChunkSweepRepo
	tracked   int
	// scans holds what visits read of each repository's documents; visits
	// numbers the visits, to drop the least recently used first.
	scans  map[domain.ContentHash]*docChunkSweepScan
	visits uint64
	// Tests shrink these: the document objects one visit reads (0: as many
	// as its reading budget allows), the documents one statement lists, the
	// memory kept for repositories other than the one visited, and how long
	// the check under the locks may hold them (0: docChunkSweepCheckHold).
	readLimit int
	page      int
	keep      int
	checkHold time.Duration
	batch     int
	chunkPage int // chunk grants one statement lists (0: docChunkSweepChunkPage)
	// reportFrom holds, for a repository with more orphans than this process
	// tracks, the last orphan a report reached. A report deletes nothing, so
	// without it every report would list the same first orphans again. Delete
	// mode needs none: what it deleted is not listed again.
	reportFrom map[domain.ContentHash]domain.ContentHash
	// passTurn alternates the pass with due repositories when both have work,
	// so that neither a backlog nor a long pass starves the other.
	passTurn bool
	// interrupted is the repository the pass retried after a deadline cut its
	// visit short; a second cut moves the pass on.
	interrupted string
}

func (sweeper *docChunkSweeper) clock() time.Time {
	if sweeper.now != nil {
		return sweeper.now()
	}
	return time.Now()
}

func (sweeper *docChunkSweeper) gracePeriod() time.Duration {
	if sweeper.grace > 0 {
		return sweeper.grace
	}
	return docChunkSweepGrace
}

func (sweeper *docChunkSweeper) repoLimit() int {
	if sweeper.perRepo > 0 {
		return sweeper.perRepo
	}
	return docChunkSweepRepoTracked
}

func (sweeper *docChunkSweeper) pageSize() int {
	if sweeper.page > 0 {
		return sweeper.page
	}
	return docChunkSweepPage
}

func (sweeper *docChunkSweeper) checkLimit() time.Duration {
	if sweeper.checkHold > 0 {
		return sweeper.checkHold
	}
	return docChunkSweepCheckHold
}

// scanFor returns what was read of the repository's documents. When what is
// kept for the other repositories exceeds docChunkSweepKeptBytes, it first
// drops the least recently visited of them whose reading is finished.
func (sweeper *docChunkSweeper) scanFor(repo domain.ContentHash) *docChunkSweepScan {
	if sweeper.scans == nil {
		sweeper.scans = make(map[domain.ContentHash]*docChunkSweepScan)
	}
	sweeper.visits++
	scan := sweeper.scans[repo]
	if scan == nil {
		scan = newDocChunkSweepScan()
		sweeper.scans[repo] = scan
	}
	scan.used = sweeper.visits
	limit := docChunkSweepKeptBytes
	if sweeper.keep > 0 {
		limit = sweeper.keep
	}
	kept := 0
	var finished []domain.ContentHash
	for other, held := range sweeper.scans {
		if other == repo {
			continue
		}
		kept += held.bytes()
		if !held.reading {
			finished = append(finished, other)
		}
	}
	if kept <= limit {
		return scan
	}
	sort.Slice(finished, func(left, right int) bool {
		return sweeper.scans[finished[left]].used < sweeper.scans[finished[right]].used
	})
	for _, other := range finished {
		if kept <= limit {
			break
		}
		kept -= sweeper.scans[other].bytes()
		delete(sweeper.scans, other)
	}
	return scan
}

// docChunkLiveID is the first 64 bits of a chunk digest. The live set holds
// these instead of whole hashes; two chunks sharing a prefix can only keep an
// orphan, never delete a live chunk.
func docChunkLiveID(hash domain.ContentHash) (uint64, error) {
	if err := validateHash(hash); err != nil {
		return 0, fmt.Errorf("%w: invalid chunk reference", domain.ErrIntegrity)
	}
	var prefix [8]byte
	if _, err := hex.Decode(prefix[:], []byte(hexOf(hash)[:16])); err != nil {
		return 0, fmt.Errorf("%w: invalid chunk reference", domain.ErrIntegrity)
	}
	return binary.BigEndian.Uint64(prefix[:]), nil
}

// docChunkDependencies returns the chunks a stored document object names. It
// classifies the object the way readers do and refuses anything it cannot
// account for completely: an unknown descriptor may depend on chunks without
// this code knowing how it names them.
func docChunkDependencies(ctx context.Context, hash domain.ContentHash, raw []byte) ([]domain.ContentHash, error) {
	root, recognized, err := storedConversationManifest(ctx, raw)
	if err != nil {
		return nil, err
	}
	if recognized {
		want, err := domain.ConversationManifestHash(root)
		if err != nil || want != hash {
			return nil, fmt.Errorf("%w: stored conversation root does not match its hash", domain.ErrIntegrity)
		}
		return conversationChunkOrder(root), nil
	}
	body, err := boundedLegacyObject(ctx, raw, docChunkSweepDocBytes)
	if err != nil {
		return nil, err
	}
	if manifest, chunked := domain.ParseDocChunkManifest(body); chunked {
		return manifest.Chunks, nil
	}
	// A whole-body document names no chunks, but only a body that decodes as
	// exactly one CIR document and hashes to its name is known to be one.
	var document domain.CIRDocument
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("%w: stored document is not a known representation", domain.ErrIntegrity)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%w: stored document is not a known representation", domain.ErrIntegrity)
	}
	if domain.HashContent(body) != hash {
		canonical, err := domain.CanonicalBytes(document)
		if err != nil || domain.HashContent(canonical) != hash {
			return nil, fmt.Errorf("%w: stored document does not match its hash", domain.ErrIntegrity)
		}
	}
	return nil, ctx.Err()
}

// pendingDocChunks calls name for every chunk a pending finalization job of
// the repository names.
func pendingDocChunks(ctx context.Context, db pgDatabase, repo domain.ContentHash, name func(uint64)) error {
	rows, err := db.Query(ctx, `SELECT payload FROM doc_finalization_jobs
 WHERE repo_id=$1 AND state IN ('waiting','running','retrying')`, string(repo))
	if err != nil {
		return err
	}
	var payloads [][]byte
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			rows.Close()
			return err
		}
		payloads = append(payloads, payload)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, payload := range payloads {
		var job domain.DocFinalizationJob
		if err := json.Unmarshal(payload, &job); err != nil {
			return fmt.Errorf("%w: pending finalization job is unreadable", domain.ErrIntegrity)
		}
		chunks, err := publicationJobChunks(job)
		if err != nil {
			return fmt.Errorf("pending finalization job %s: %w", job.ID, err)
		}
		for _, chunk := range chunks {
			id, err := docChunkLiveID(chunk)
			if err != nil {
				return err
			}
			name(id)
		}
	}
	return nil
}

// docChunkSweepRow is a stored document as a listing finds it: the version of
// its object and the object's stored size.
type docChunkSweepRow struct {
	source docChunkSweepSource
	size   int64
}

// listDocChunkSources lists at most limit of the repository's stored
// documents, in hash order after the given hash. The page is taken from the
// primary key of repo_blobs first and each of its documents then looked up by
// hash: joined directly, the planner may walk blobs and its incarnations in
// hash order from the first hash of the deployment (a merge join) or read them
// whole (a hash join), and either grows with every repository's data.
func listDocChunkSources(ctx context.Context, db pgDatabase, repo, after domain.ContentHash, limit int) ([]docChunkSweepRow, error) {
	rows, err := db.Query(ctx, `SELECT r.hash,COALESCE(i.incarnation::text,''),b.doc_range_source_version,b.size
 FROM (SELECT hash FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash>$2 ORDER BY hash LIMIT $3) r
 CROSS JOIN LATERAL (SELECT doc_range_source_version,octet_length(bytes) AS size FROM blobs WHERE hash=r.hash LIMIT 1) b
 LEFT JOIN LATERAL (SELECT incarnation FROM blob_source_incarnations WHERE hash=r.hash LIMIT 1) i ON true
 ORDER BY r.hash`, string(repo), string(after), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var listed []docChunkSweepRow
	for rows.Next() {
		var row docChunkSweepRow
		if err := rows.Scan(&row.source.hash, &row.source.incarnation, &row.source.version, &row.size); err != nil {
			return nil, err
		}
		listed = append(listed, row)
	}
	return listed, rows.Err()
}

// docChunkSnapshot returns the current snapshot, in its text form. Taken
// before a listing's first page, it sees every write that page and the later
// ones see, and possibly some more recent ones: what it does not see, the
// check under the locks reads.
func docChunkSnapshot(ctx context.Context, db pgDatabase) (string, error) {
	var snapshot string
	err := db.QueryRow(ctx, `SELECT pg_current_snapshot()::text`).Scan(&snapshot)
	return snapshot, err
}

// listChangedDocChunkSources lists, like listDocChunkSources, the
// repository's stored documents written by a transaction the snapshot does
// not see: a grant inserted or updated, or an object rewritten in place.
// Both stamps are read from indexes ordered by transaction, from the
// snapshot's xmin on, so the statement grows with the writes since the
// snapshot and not with the repository.
func listChangedDocChunkSources(ctx context.Context, db pgDatabase, repo domain.ContentHash, snapshot string, after domain.ContentHash, limit int) ([]docChunkSweepRow, error) {
	// Both branches range over a change_xid index from the snapshot's xmin:
	// the grants through (repo_id, change_xid), the rewrites through
	// change_xid, materialized first and each looked up by its grant (the
	// LIMIT keeps the lookup a lateral one), so that they are never reached
	// through every document of the repository.
	rows, err := db.Query(ctx, `WITH rewritten AS MATERIALIZED (SELECT hash FROM blob_rewrites
  WHERE change_xid>=pg_snapshot_xmin($2::pg_snapshot) AND NOT pg_visible_in_snapshot(change_xid,$2::pg_snapshot) AND hash>$3)
SELECT c.hash,COALESCE(i.incarnation::text,''),b.doc_range_source_version,b.size
 FROM (SELECT hash FROM repo_blobs
   WHERE repo_id=$1 AND kind='doc' AND change_xid>=pg_snapshot_xmin($2::pg_snapshot) AND NOT pg_visible_in_snapshot(change_xid,$2::pg_snapshot) AND hash>$3
  UNION
  SELECT w.hash FROM rewritten w CROSS JOIN LATERAL (SELECT 1 FROM repo_blobs WHERE repo_id=$1 AND kind='doc' AND hash=w.hash LIMIT 1) g
  ORDER BY 1 LIMIT $4) c
 CROSS JOIN LATERAL (SELECT doc_range_source_version,octet_length(bytes) AS size FROM blobs WHERE hash=c.hash LIMIT 1) b
 LEFT JOIN LATERAL (SELECT incarnation FROM blob_source_incarnations WHERE hash=c.hash LIMIT 1) i ON true
 ORDER BY c.hash`, string(repo), snapshot, string(after), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var listed []docChunkSweepRow
	for rows.Next() {
		var row docChunkSweepRow
		if err := rows.Scan(&row.source.hash, &row.source.incarnation, &row.source.version, &row.size); err != nil {
			return nil, err
		}
		listed = append(listed, row)
	}
	return listed, rows.Err()
}

// docChunkLister lists at most limit stored documents after the given hash,
// in hash order.
type docChunkLister func(ctx context.Context, db pgDatabase, after domain.ContentHash, limit int) ([]docChunkSweepRow, error)

// allDocChunks lists every stored document of the repository.
func allDocChunks(repo domain.ContentHash) docChunkLister {
	return func(ctx context.Context, db pgDatabase, after domain.ContentHash, limit int) ([]docChunkSweepRow, error) {
		return listDocChunkSources(ctx, db, repo, after, limit)
	}
}

// changedDocChunks lists the stored documents of the repository written by a
// transaction the snapshot does not see.
func changedDocChunks(repo domain.ContentHash, snapshot string) docChunkLister {
	return func(ctx context.Context, db pgDatabase, after domain.ContentHash, limit int) ([]docChunkSweepRow, error) {
		return listChangedDocChunkSources(ctx, db, repo, snapshot, after, limit)
	}
}

// readDocChunkObjects lists the stored documents list returns after from, a
// page per statement, and reads the objects of the documents pick selects, a
// bounded batch per statement. pick is told how many objects already wait in
// the batch. got receives each object read, in its version at the time it was
// read, with the live ids of the chunks it names; a document deleted since it
// was listed is not read and names nothing. Any object that cannot be
// accounted for completely fails the walk. With until set, the walk starts no
// statement after that time and fails with errDocChunkCheckTooLong. With pause
// set, the walk asks it before every page but the first; when it says so, the
// walk reads the objects already picked and stops, returning the last
// document it listed and done false. Every document up to that one has then
// been either read or passed over by pick.
func (s *PostgresStore) readDocChunkObjects(ctx context.Context, db pgDatabase, list docChunkLister, from domain.ContentHash, until time.Time, pause func() bool,
	pick func(row docChunkSweepRow, waiting int) bool, got func(source docChunkSweepSource, ids []uint64)) (domain.ContentHash, bool, error) {
	late := func() error {
		if !until.IsZero() && !time.Now().Before(until) {
			return errDocChunkCheckTooLong
		}
		return ctx.Err()
	}
	var batch []string
	var batchBytes int64
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := late(); err != nil {
			return err
		}
		rows, err := db.Query(ctx, `SELECT b.hash,COALESCE(i.incarnation::text,''),b.doc_range_source_version,b.bytes
 FROM blobs b LEFT JOIN blob_source_incarnations i ON i.hash=b.hash
 WHERE b.hash=ANY($1::text[])`, batch)
		batch, batchBytes = batch[:0], 0
		if err != nil {
			return err
		}
		type object struct {
			source docChunkSweepSource
			raw    []byte
		}
		var objects []object
		for rows.Next() {
			var next object
			if err := rows.Scan(&next.source.hash, &next.source.incarnation, &next.source.version, &next.raw); err != nil {
				rows.Close()
				return err
			}
			objects = append(objects, next)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, object := range objects {
			chunks, err := docChunkDependencies(ctx, object.source.hash, object.raw)
			if err != nil {
				return fmt.Errorf("document %s: %w", object.source.hash, err)
			}
			ids := make([]uint64, 0, len(chunks))
			for _, chunk := range chunks {
				id, err := docChunkLiveID(chunk)
				if err != nil {
					return fmt.Errorf("document %s: %w", object.source.hash, err)
				}
				ids = append(ids, id)
			}
			got(object.source, ids)
		}
		return nil
	}
	page := s.chunkSweep.pageSize()
	after := from
	for first := true; ; first = false {
		if !first && pause != nil && pause() {
			if err := flush(); err != nil {
				return from, false, err
			}
			return after, false, ctx.Err()
		}
		if err := late(); err != nil {
			return from, false, err
		}
		rows, err := list(ctx, db, after, page)
		if err != nil {
			return from, false, err
		}
		for _, row := range rows {
			if !pick(row, len(batch)) {
				continue
			}
			if row.size > 2*docChunkSweepDocBytes {
				return from, false, fmt.Errorf("document %s: %w", row.source.hash, domain.ErrDocumentResourceLimit)
			}
			if len(batch) >= docChunkSweepFetchDocs || batchBytes+row.size > docChunkSweepFetchBytes {
				if err := flush(); err != nil {
					return from, false, err
				}
			}
			batch = append(batch, string(row.source.hash))
			batchBytes += row.size
		}
		if len(rows) < page {
			break
		}
		after = rows[len(rows)-1].source.hash
	}
	if err := flush(); err != nil {
		return from, false, err
	}
	return "", true, ctx.Err()
}

// readDocChunkScan brings what was read of the repository's documents up to
// date. It goes on with the listing under way, or starts one, and reads the
// documents the scan does not hold in their current version until the visit's
// reading budget is spent: an object a visit has no time for is counted in
// scan.unread and read by a later listing, while an older version of it, if
// read, stays live. Once the budget is spent the listing pauses after its
// current page and the next visit goes on from there. A listing that reaches
// the end forgets the documents it did not find, and when it left nothing
// unread its snapshot becomes the scan's mark. It returns how many objects it
// read.
func (s *PostgresStore) readDocChunkScan(ctx context.Context, repo domain.ContentHash, scan *docChunkSweepScan) (int, error) {
	limit := s.chunkSweep.readLimit
	until, bounded := ctx.Deadline()
	until = until.Add(-docChunkSweepReadReserve)
	if !scan.open {
		// The snapshot comes before the first page, so it sees no write
		// that a page does not.
		snapshot, err := docChunkSnapshot(ctx, s.pool)
		if err != nil {
			return 0, err
		}
		scan.listing++
		scan.open, scan.cursor, scan.listed, scan.pending = true, "", 0, snapshot
		scan.unread, scan.reading = 0, true
	}
	read := 0
	spentBudget := func() bool { return bounded && !time.Now().Before(until) }
	pick := func(row docChunkSweepRow, waiting int) bool {
		scan.listed++
		doc := scan.docs[row.source.hash]
		if scan.holds(row.source) {
			doc.seen = scan.listing
			return false
		}
		// The first object is always read, so that every visit gets on.
		spent := limit > 0 && read+waiting >= limit
		if !spent && read+waiting > 0 {
			spent = spentBudget()
		}
		if !spent {
			return true
		}
		if doc != nil {
			doc.seen = scan.listing
		}
		scan.unread++
		return false
	}
	got := func(source docChunkSweepSource, ids []uint64) {
		scan.put(source, ids)
		read++
	}
	next, done, err := s.readDocChunkObjects(ctx, s.pool, allDocChunks(repo), scan.cursor, time.Time{}, spentBudget, pick, got)
	if err != nil {
		// Start the listing again next time: pick may have counted documents
		// of the page that failed.
		scan.open = false
		return read, err
	}
	if !done {
		scan.cursor = next
		return read, nil
	}
	scan.open, scan.cursor = false, ""
	for hash, doc := range scan.docs {
		if doc.seen != scan.listing {
			scan.drop(hash)
		}
	}
	scan.reading = scan.unread > 0
	if !scan.reading {
		scan.mark = scan.pending
	}
	return read, nil
}

// namedDocChunks returns the asked chunks that a pending finalization job or a
// stored document of the repository names now. The orphans were listed
// against the versions the scan read, which therefore name none of them, so
// it reads only the documents written since the scan's mark that the scan
// does not hold in their current version. With no scan, or one without a
// mark, it lists and reads every document. It starts no statement after
// until.
func (s *PostgresStore) namedDocChunks(ctx context.Context, db pgDatabase, repo domain.ContentHash, scan *docChunkSweepScan, asked map[uint64]struct{}, until time.Time) (map[uint64]struct{}, error) {
	named := make(map[uint64]struct{})
	name := func(id uint64) {
		if _, ok := asked[id]; ok {
			named[id] = struct{}{}
		}
	}
	if err := pendingDocChunks(ctx, db, repo, name); err != nil {
		return nil, err
	}
	list := allDocChunks(repo)
	if scan != nil && scan.mark != "" {
		list = changedDocChunks(repo, scan.mark)
	}
	pick := func(row docChunkSweepRow, _ int) bool { return !scan.holds(row.source) }
	got := func(_ docChunkSweepSource, ids []uint64) {
		for _, id := range ids {
			name(id)
		}
	}
	if _, _, err := s.readDocChunkObjects(ctx, db, list, "", until, nil, pick, got); err != nil {
		return nil, err
	}
	return named, nil
}

// SweepOrphanDocChunks visits one repository: it records the chunk grants no
// manifest or pending job names, and deletes the ones this process has now
// seen unreferenced for the whole grace period. With
// domain.DocChunkCleanupReport it only reports them.
func (s *PostgresStore) SweepOrphanDocChunks(ctx context.Context, repo domain.ContentHash, cleanup domain.DocChunkCleanup) (domain.DocChunkSweep, error) {
	if err := validateHash(repo); err != nil {
		return domain.DocChunkSweep{}, err
	}
	if err := validDocChunkSweep(cleanup); err != nil {
		return domain.DocChunkSweep{}, err
	}
	if s.InTransaction(ctx) {
		// The sweep owns its transactions and their lock order.
		return domain.DocChunkSweep{}, domain.ErrConflict
	}
	s.chunkSweep.run.Lock()
	defer s.chunkSweep.run.Unlock()
	return s.sweepOrphanDocChunks(ctx, repo, cleanup)
}

// validDocChunkSweep accepts the two modes that visit repositories. Off is not
// a visit, and an unknown mode must not fall through to deleting.
func validDocChunkSweep(cleanup domain.DocChunkCleanup) error {
	if cleanup != domain.DocChunkCleanupReport && cleanup != domain.DocChunkCleanupDelete {
		return fmt.Errorf("%w: chunk cleanup mode %q does not sweep", domain.ErrValidation, cleanup)
	}
	return nil
}

// SweepNextDocChunks visits the next repository that needs it: one whose
// tracked orphans have reached the end of their grace period, or the next
// repository of the pass over all repositories that own chunks. When both have
// work they take turns. A zero Repo means there is nothing to visit until the
// next pass is due.
func (s *PostgresStore) SweepNextDocChunks(ctx context.Context, cleanup domain.DocChunkCleanup) (domain.DocChunkSweep, error) {
	if err := validDocChunkSweep(cleanup); err != nil {
		return domain.DocChunkSweep{}, err
	}
	if s.InTransaction(ctx) {
		return domain.DocChunkSweep{}, domain.ErrConflict
	}
	sweeper := &s.chunkSweep
	sweeper.run.Lock()
	defer sweeper.run.Unlock()
	now := sweeper.clock()
	var due domain.ContentHash
	var dueAt time.Time
	for repo, state := range sweeper.repos {
		if state.visit.After(now) {
			continue
		}
		if due == "" || state.visit.Before(dueAt) || (state.visit.Equal(dueAt) && repo < due) {
			due, dueAt = repo, state.visit
		}
	}
	passReady := !now.Before(sweeper.passAfter)
	sweeper.passTurn = !sweeper.passTurn
	if due != "" && !(passReady && sweeper.passTurn) {
		return s.sweepOrphanDocChunks(ctx, due, cleanup)
	}
	if passReady {
		next, err := s.nextChunkSweepRepo(ctx, sweeper.cursor)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			sweeper.cursor, sweeper.interrupted, sweeper.passAfter = "", "", now.Add(docChunkSweepPass)
		case err != nil:
			return domain.DocChunkSweep{}, err
		default:
			// Advance first: a repository that cannot be swept must not stop
			// the pass.
			previous := sweeper.cursor
			sweeper.cursor = next
			result, err := s.sweepOrphanDocChunks(ctx, domain.ContentHash(next), cleanup)
			if err != nil && ctx.Err() != nil && sweeper.interrupted != next {
				// The visit ran out of time, which says nothing about the
				// repository. Give it one more turn before moving on.
				sweeper.cursor, sweeper.interrupted = previous, next
			}
			return result, err
		}
	}
	if due != "" {
		return s.sweepOrphanDocChunks(ctx, due, cleanup)
	}
	return domain.DocChunkSweep{}, nil
}

// nextChunkSweepRepo is the first repository after after, in identifier
// order, that owns chunks and is not deleted: a deleted one's content stays as
// it is until its grace ends.
func (s *PostgresStore) nextChunkSweepRepo(ctx context.Context, after string) (string, error) {
	for {
		var next string
		var deleted bool
		if err := s.pool.QueryRow(ctx, `SELECT c.repo_id, EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=c.repo_id AND w.deleted_at IS NOT NULL)
 FROM (SELECT repo_id FROM repo_blobs WHERE kind='chunk' AND repo_id>$1 ORDER BY repo_id LIMIT 1) c`, after).Scan(&next, &deleted); err != nil {
			return "", err
		}
		if !deleted {
			return next, nil
		}
		after = next
	}
}

// docChunkSweepResize picks the next batch size from what the last deletion
// cost: as many grants as fit docChunkSweepHold, at most twice the last batch.
func docChunkSweepResize(batch, removed int, spent time.Duration) int {
	if removed <= 0 {
		return batch
	}
	next := batch * 2
	if each := spent / time.Duration(removed); each > 0 {
		next = min(next, int(docChunkSweepHold/each))
	}
	return min(max(next, 1), docChunkSweepBatch)
}

type docChunkOrphan struct {
	hash domain.ContentHash
	xmin uint32
}

func (s *PostgresStore) sweepOrphanDocChunks(ctx context.Context, repo domain.ContentHash, cleanup domain.DocChunkCleanup) (domain.DocChunkSweep, error) {
	sweeper := &s.chunkSweep
	result := domain.DocChunkSweep{Repo: repo}
	if sweeper.repos == nil {
		sweeper.repos = make(map[domain.ContentHash]*docChunkSweepRepo)
	}
	// Nothing is dropped from the scan during the visit, so the check under the
	// locks knows every version the listing used.
	scan := sweeper.scanFor(repo)
	now := sweeper.clock()
	report := cleanup == domain.DocChunkCleanupReport
	var from domain.ContentHash
	if report {
		from = sweeper.reportFrom[repo]
	}
	orphans, total, read, partial, err := s.listOrphanDocChunks(ctx, repo, from, scan)
	result.Orphans, result.Read, result.Unread = total, read, scan.unread
	result.Listing, result.Listed = scan.open, scan.listed
	if err != nil {
		if ctx.Err() == nil {
			// What was read stays valid, but a repository that cannot be swept
			// as it is gives its memory back too.
			delete(sweeper.scans, repo)
		}
		if state := sweeper.repos[repo]; state != nil {
			if ctx.Err() != nil {
				// Cut short by the deadline: keep what is tracked and come
				// back, later each time so one slow repository cannot use up
				// every tick.
				state.strikes++
				state.visit = now.Add(min(docChunkSweepRevisit<<min(state.strikes, 6), docChunkSweepPass))
			} else {
				// It cannot be swept as it is. Release its share of the
				// tracking budget; the next pass looks at it again.
				sweeper.tracked -= len(state.chunks)
				delete(sweeper.repos, repo)
			}
		}
		return result, fmt.Errorf("repository %s: %w", repo, err)
	}
	if scan.reading {
		// Documents are left unread, or the listing is not done, so nothing
		// is listed: the tracked orphans keep their sightings, and the next
		// visit reads on.
		state := sweeper.repos[repo]
		if state == nil {
			state = &docChunkSweepRepo{chunks: make(map[domain.ContentHash]docChunkObservation)}
			sweeper.repos[repo] = state
		}
		state.strikes = 0
		state.visit = now.Add(docChunkSweepRevisit)
		return result, nil
	}
	if len(scan.docs) == 0 {
		// Nothing to keep. The check under the locks still lists the
		// documents, and reads any stored meanwhile.
		delete(sweeper.scans, repo)
	}

	// Keep the first sighting of a grant that is still the same row; a grant
	// deleted and stored again is a new upload and starts a new grace period.
	previous := sweeper.repos[repo]
	state := &docChunkSweepRepo{chunks: make(map[domain.ContentHash]docChunkObservation, len(orphans))}
	if previous != nil {
		sweeper.tracked -= len(previous.chunks)
	}
	grace := sweeper.gracePeriod()
	var due []docChunkOrphan
	for _, orphan := range orphans {
		seen := docChunkObservation{xmin: orphan.xmin, first: now}
		if previous != nil {
			if earlier, ok := previous.chunks[orphan.hash]; ok && earlier.xmin == orphan.xmin {
				seen = earlier
			}
		}
		if seen.first.Equal(now) && sweeper.tracked+len(state.chunks) >= docChunkSweepTracked {
			continue
		}
		state.chunks[orphan.hash] = seen
		if now.Sub(seen.first) >= grace {
			due = append(due, orphan)
		}
	}
	sweeper.tracked += len(state.chunks)
	result.Untracked = total - len(state.chunks)
	delete(sweeper.repos, repo)
	if len(state.chunks) > 0 {
		sweeper.repos[repo] = state
	}
	// reached counts the due orphans whose batches ran to their end. A report
	// lists from the last of them next time when not every orphan could be
	// tracked, or the listing of the grants ran out of time; an orphan it had
	// to skip there is reported in a later round.
	reached := 0
	moveReportOn := func() {
		switch {
		case !report:
		case result.Untracked == 0 && !partial:
			delete(sweeper.reportFrom, repo)
		case reached > 0:
			if sweeper.reportFrom == nil {
				sweeper.reportFrom = make(map[domain.ContentHash]domain.ContentHash)
			}
			sweeper.reportFrom[repo] = due[reached-1].hash
		}
	}

	if sweeper.batch < 1 {
		sweeper.batch = docChunkSweepFirstBatch
	}
	for start := 0; start < len(due); {
		if ctx.Err() != nil {
			break
		}
		if deadline, bounded := ctx.Deadline(); bounded && time.Until(deadline) < docChunkSweepReserve {
			break // The rest stays due and is deleted on the next visit.
		}
		batch := due[start:min(start+sweeper.batch, len(due))]
		start += len(batch)
		outcome, err := s.removeOrphanDocChunks(ctx, repo, scan, batch, cleanup)
		// A reported orphan is forgotten as a removed one is, so that it is
		// reported again only after the next pass has seen it for another
		// grace period, not on every tick.
		for _, hash := range outcome.removed {
			if _, ok := state.chunks[hash]; ok {
				delete(state.chunks, hash)
				sweeper.tracked--
			}
		}
		if report {
			result.WouldRemove += len(outcome.removed)
			result.WouldFreeBodies += outcome.bodies
			result.WouldFreeBytes += outcome.bytes
		} else {
			result.Removed += len(outcome.removed)
			result.Bodies += outcome.bodies
			result.Bytes += outcome.bytes
		}
		if err != nil {
			// An interrupted visit continues on the next tick; any other
			// failure is not repeated before the next pass would be.
			state.visit = now.Add(docChunkSweepPass)
			if ctx.Err() != nil {
				state.visit = now.Add(docChunkSweepRevisit)
			}
			if len(state.chunks) == 0 {
				delete(sweeper.repos, repo)
			}
			result.Deferred = len(due) - result.Removed - result.WouldRemove
			result.Waiting = result.Orphans - len(due)
			moveReportOn()
			return result, fmt.Errorf("repository %s: %w", repo, err)
		}
		if outcome.slow {
			sweeper.batch = max(sweeper.batch/2, 1)
		}
		if outcome.slow || outcome.busy {
			// A writer of this namespace is in the way, or a statement hit
			// its limit. Trying the next batch now would only wait again
			// under the repository lock; the rest is retried on a later tick.
			break
		}
		reached = start
		sweeper.batch = docChunkSweepResize(sweeper.batch, len(outcome.removed), outcome.spent)
	}
	result.Deferred = len(due) - result.Removed - result.WouldRemove
	result.Waiting = result.Orphans - len(due)
	moveReportOn()
	if len(state.chunks) == 0 {
		delete(sweeper.repos, repo)
		if handled := result.Removed + result.WouldRemove; handled > 0 && result.Orphans > handled {
			// Tracking was full. This visit made room, so start the grace
			// period of the remaining orphans on the next tick instead of
			// waiting for the next pass.
			state.visit = now.Add(docChunkSweepRevisit)
			sweeper.repos[repo] = state
		}
		return result, nil
	}
	// Come back when the earliest tracked orphan is due; orphans left in use
	// by a writer are retried after a short pause instead of in a loop.
	state.visit = now.Add(docChunkSweepRevisit)
	if result.Deferred == 0 {
		earliest := now
		for _, seen := range state.chunks {
			if seen.first.Before(earliest) {
				earliest = seen.first
			}
		}
		if at := earliest.Add(grace); at.After(state.visit) {
			state.visit = at
		}
	}
	return result, nil
}

// listOrphanDocChunks reads the repository without locks: the chunk grants no
// stored manifest or pending job names, up to the tracking limit, and how many
// there are in all. They come in hash order, starting after from; when the
// ones after it do not reach the limit, the listing goes on from the first.
// An empty from lists from the first. It first brings the scan up to date and
// returns how many document objects that read; while the scan is still
// reading, it lists nothing. The grants are listed docChunkSweepChunkPage per
// statement; once less than docChunkSweepListReserve is left before the
// visit's deadline it starts no further page, and partial says that the
// orphans and their count cover only the grants listed. Every orphan is
// checked again under the locks, so a partial listing deletes nothing a full
// one would keep.
func (s *PostgresStore) listOrphanDocChunks(ctx context.Context, repo, from domain.ContentHash, scan *docChunkSweepScan) (orphans []docChunkOrphan, total, read int, partial bool, err error) {
	limit := s.chunkSweep.repoLimit()
	// Jobs first: a job that completes meanwhile is then seen either pending
	// or as the document it stored.
	pending := make(map[uint64]struct{})
	if err := pendingDocChunks(ctx, s.pool, repo, func(id uint64) { pending[id] = struct{}{} }); err != nil {
		return nil, 0, 0, false, err
	}
	read, err = s.readDocChunkScan(ctx, repo, scan)
	if err != nil || scan.reading {
		return nil, 0, read, false, err
	}
	page := s.chunkSweep.chunkPage
	if page <= 0 {
		page = docChunkSweepChunkPage
	}
	deadline, bounded := ctx.Deadline()
	stop := deadline.Add(-docChunkSweepListReserve)
	var before []docChunkOrphan
	pages := 0
	// The grants after from, then those up to it.
	spans := []struct{ after, through domain.ContentHash }{{from, ""}}
	if from != "" {
		spans = append(spans, struct{ after, through domain.ContentHash }{"", from})
	}
	for _, span := range spans {
		after := span.after
		for {
			if pages > 0 && bounded && !time.Now().Before(stop) {
				partial = true
				break
			}
			pages++
			rows, err := s.pool.Query(ctx, `SELECT hash,xmin::text FROM repo_blobs
 WHERE repo_id=$1 AND kind='chunk' AND hash>$2 AND ($3='' OR hash<=$3) ORDER BY hash LIMIT $4`, string(repo), string(after), string(span.through), page)
			if err != nil {
				return nil, 0, read, false, err
			}
			listed := 0
			for rows.Next() {
				var hash domain.ContentHash
				var inserted string
				if err := rows.Scan(&hash, &inserted); err != nil {
					rows.Close()
					return nil, 0, read, false, err
				}
				listed++
				after = hash
				id, err := docChunkLiveID(hash)
				if err != nil {
					continue // Not a chunk any manifest can name; leave it alone.
				}
				if _, referenced := pending[id]; referenced || scan.live[id] > 0 {
					continue
				}
				total++
				list := &orphans
				if hash <= from {
					list = &before
				}
				if len(*list) < limit {
					xmin, err := strconv.ParseUint(inserted, 10, 32)
					if err != nil {
						rows.Close()
						return nil, 0, read, false, fmt.Errorf("%w: unreadable row version", domain.ErrIntegrity)
					}
					*list = append(*list, docChunkOrphan{hash: hash, xmin: uint32(xmin)})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, 0, read, false, err
			}
			if listed < page {
				break
			}
		}
		if partial {
			break
		}
	}
	return append(orphans, before[:min(len(before), limit-len(orphans))]...), total, read, partial, nil
}

// docChunkRemoval is what one deletion transaction did, or in report mode what
// it would have deleted. busy means a lock was not available in time and slow
// that a statement reached its limit; in both cases nothing was deleted and
// nothing is wrong.
type docChunkRemoval struct {
	removed []domain.ContentHash
	bodies  int
	bytes   int64
	spent   time.Duration // in the delete statements, or the count standing in for them
	busy    bool
	slow    bool
}

// errDocChunkReport rolls back a report transaction once it has counted what
// it would delete.
var errDocChunkReport = errors.New("chunk cleanup report: rolled back")

// errDocChunkCheckTooLong rolls back a transaction whose check under the locks
// has held the repository lock for docChunkSweepCheckHold.
var errDocChunkCheckTooLong = errors.New("the check under the repository lock ran out of time listing the repository's documents again")

// removeOrphanDocChunks deletes the repository's grants for the given orphans
// and the chunk bodies that are left without any grant. The orphans it does
// not report as removed were in use or named again, and stay. In report mode
// it stops before the delete statements, counts what they would remove and
// rolls back. scan is what the orphans were listed against; with none, the
// check under the locks reads every document. A check that holds the
// repository lock for docChunkSweepCheckHold rolls back and fails with
// errDocChunkCheckTooLong.
func (s *PostgresStore) removeOrphanDocChunks(ctx context.Context, repo domain.ContentHash, scan *docChunkSweepScan, orphans []docChunkOrphan, cleanup domain.DocChunkCleanup) (docChunkRemoval, error) {
	report := cleanup == domain.DocChunkCleanupReport
	limit := s.chunkSweep.checkLimit()
	var outcome docChunkRemoval
	remove := func(ctx context.Context) error {
		outcome = docChunkRemoval{}
		// From here on this transaction holds the repository lock, so it must
		// neither wait nor run long.
		until := time.Now().Add(limit)
		tx := s.db(ctx)
		if _, err := tx.Exec(ctx, docChunkSweepTimeouts); err != nil {
			return err
		}
		// Deleting a grant updates the owning namespace's storage account.
		// Take that row now, in the order writers reach it (repository rows,
		// then the account), so the sweep never waits for it while it holds
		// the chunk locks a metered writer may be waiting for.
		var namespace *string
		if err := tx.QueryRow(ctx, `SELECT w.owner_namespace_id FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=$1`, string(repo)).Scan(&namespace); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if namespace != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO storage_accounts(namespace_id) VALUES($1) ON CONFLICT DO NOTHING`, *namespace); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SELECT 1 FROM storage_accounts WHERE namespace_id=$1 FOR UPDATE`, *namespace); err != nil {
				return err
			}
		}

		// A writer holds the advisory lock of every chunk it stores or names
		// until it commits. Taking it exclusively without waiting skips the
		// chunks of writes in flight and makes later writers wait for this
		// transaction; they then store the chunk again.
		keys := make([]int32, 0, len(orphans))
		wanted := make(map[int32]bool, len(orphans))
		for _, orphan := range orphans {
			if key := rawRepresentationLockKey(orphan.hash); !wanted[key] {
				wanted[key] = true
				keys = append(keys, key)
			}
		}
		sort.Slice(keys, func(left, right int) bool { return keys[left] < keys[right] })
		rows, err := tx.Query(ctx, `SELECT wanted.key,pg_try_advisory_xact_lock($1,wanted.key) FROM unnest($2::int4[]) AS wanted(key)`, rawRepresentationLockSpace, keys)
		if err != nil {
			return err
		}
		free := make(map[int32]bool, len(keys))
		for rows.Next() {
			var key int32
			var acquired bool
			if err := rows.Scan(&key, &acquired); err != nil {
				rows.Close()
				return err
			}
			free[key] = acquired
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		expected := make(map[domain.ContentHash]uint32, len(orphans))
		var candidates []string
		for _, orphan := range orphans {
			if free[rawRepresentationLockKey(orphan.hash)] {
				expected[orphan.hash] = orphan.xmin
				candidates = append(candidates, string(orphan.hash))
			}
		}
		if len(candidates) == 0 {
			return nil
		}

		// The body row lock excludes every new reference to the body: a grant
		// insert has to key-share lock it. A body someone holds is
		// skipped together with its grant, so no grant is removed while its
		// body cannot be judged in the same transaction.
		stored, err := lockedDocChunkRows(ctx, tx, `SELECT hash,'0' FROM blobs WHERE hash=ANY($1::text[]) ORDER BY hash FOR UPDATE SKIP LOCKED`, candidates)
		if err != nil {
			return err
		}
		candidates = candidates[:0]
		for hash := range stored {
			candidates = append(candidates, string(hash))
		}
		// Root publication and job enqueue share-lock the grants they rely on.
		grants, err := lockedDocChunkRows(ctx, tx, `SELECT hash,xmin::text FROM repo_blobs
 WHERE repo_id=$1 AND kind='chunk' AND hash=ANY($2::text[]) ORDER BY hash FOR UPDATE SKIP LOCKED`, string(repo), candidates)
		if err != nil {
			return err
		}
		// Every committed manifest and job is visible now, and none can be
		// added for these chunks until this transaction ends, so the pages of
		// the listing below may come from different statements. Only the
		// grants that are still the rows first seen are asked about.
		asked := make(map[uint64]struct{}, len(grants))
		for hash, xmin := range grants {
			if id, err := docChunkLiveID(hash); err == nil && xmin == expected[hash] {
				asked[id] = struct{}{}
			}
		}
		live, err := s.namedDocChunks(ctx, tx, repo, scan, asked, until)
		if err != nil {
			return err
		}
		candidates = candidates[:0]
		for hash, xmin := range grants {
			id, err := docChunkLiveID(hash)
			if err != nil {
				continue
			}
			if _, referenced := live[id]; referenced || xmin != expected[hash] {
				continue
			}
			candidates = append(candidates, string(hash))
		}
		if len(candidates) == 0 {
			return nil
		}
		sort.Strings(candidates)
		if report {
			// Everything a deletion checks has been checked. Count what the
			// two statements below would remove, without running them: each
			// candidate grant, and each body no other grant names once the
			// candidates are gone. The count stands in for them when the
			// batch is resized.
			counting := time.Now()
			if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(sum(`+storedSizeSQL+`),0) FROM blobs b WHERE b.hash=ANY($2::text[])
 AND NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=b.hash AND NOT (rb.repo_id=$1 AND rb.kind='chunk'))`, string(repo), candidates).Scan(&outcome.bodies, &outcome.bytes); err != nil {
				return err
			}
			outcome.spent = time.Since(counting)
			for _, hash := range candidates {
				outcome.removed = append(outcome.removed, domain.ContentHash(hash))
			}
			return nil
		}
		deleting := time.Now()
		defer func() { outcome.spent = time.Since(deleting) }()
		// Grants first: the metering trigger then sees whether the namespace
		// still owns the body and adjusts its storage account.
		if _, err := tx.Exec(ctx, `DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='chunk' AND hash=ANY($2::text[])`, string(repo), candidates); err != nil {
			return err
		}
		// A body another repository still owns is left, not failed on.
		freed, err := tx.Query(ctx, `DELETE FROM blobs b WHERE b.hash=ANY($1::text[])
 AND NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=b.hash)
 RETURNING `+storedSizeSQL, candidates)
		if err != nil {
			return err
		}
		for freed.Next() {
			var length int64
			if err := freed.Scan(&length); err != nil {
				freed.Close()
				return err
			}
			outcome.bodies++
			outcome.bytes += length
		}
		freed.Close()
		if err := freed.Err(); err != nil {
			return err
		}
		for _, hash := range candidates {
			outcome.removed = append(outcome.removed, domain.ContentHash(hash))
		}
		return ctx.Err()
	}
	err := s.WithinRepository(ctx, repo, func(ctx context.Context) error {
		if err := remove(ctx); err != nil || !report {
			return err
		}
		// A report never commits, not even the storage account row the
		// transaction may have created to lock it.
		return errDocChunkReport
	})
	if err == nil {
		return outcome, nil
	}
	if errors.Is(err, errDocChunkReport) {
		// Rolled back on purpose. Like an interrupted deletion, a report the
		// deadline overtook reports nothing.
		if ctx.Err() != nil {
			return docChunkRemoval{}, ctx.Err()
		}
		return outcome, nil
	}
	// The transaction rolled back: nothing was deleted.
	outcome = docChunkRemoval{}
	if errors.Is(err, errDocChunkCheckTooLong) && ctx.Err() == nil {
		// Every batch would list the same documents again, so the visit stops
		// here and the repository waits for a later pass.
		return outcome, fmt.Errorf("%w (limit %v): the batch was rolled back, nothing was removed or reported, and the repository is tried again on a later pass", err, limit)
	}
	var failure *pgconn.PgError
	if ctx.Err() == nil && errors.As(err, &failure) {
		switch failure.Code {
		case "55P03": // lock_not_available: a writer got there first.
			outcome.busy = true
			return outcome, nil
		case "57014": // query_canceled by the statement timeout above.
			outcome.slow = true
			return outcome, nil
		}
	}
	return outcome, err
}

func lockedDocChunkRows(ctx context.Context, tx pgDatabase, query string, arguments ...any) (map[domain.ContentHash]uint32, error) {
	rows, err := tx.Query(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	locked := make(map[domain.ContentHash]uint32)
	for rows.Next() {
		var hash domain.ContentHash
		var inserted string
		if err := rows.Scan(&hash, &inserted); err != nil {
			return nil, err
		}
		xmin, err := strconv.ParseUint(inserted, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%w: unreadable row version", domain.ErrIntegrity)
		}
		locked[hash] = uint32(xmin)
	}
	return locked, rows.Err()
}
