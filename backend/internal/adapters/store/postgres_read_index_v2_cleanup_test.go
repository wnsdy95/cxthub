//go:build postgres

package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const cleanupDeleteScript = "../../../../schemas/db/cleanup/cleanup_delete.sql"

// cleanupDeleteSteps splits cleanup_delete.sql as psql runs it: the settings
// before the first step, then each DO block, each sent alone so that it may
// commit between its batches.
func cleanupDeleteSteps(t *testing.T) (string, []string) {
	t.Helper()
	raw, err := os.ReadFile(cleanupDeleteScript)
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	first := strings.Index(script, "\nDO $step$")
	steps := regexp.MustCompile(`(?s)DO \$step\$.*?\$step\$;`).FindAllString(script, -1)
	if first < 0 || len(steps) != 3 {
		t.Fatalf("cleanup_delete.sql has %d steps", len(steps))
	}
	return script[:first], steps
}

// runCleanupDelete runs cleanup_delete.sql as psql runs it, with the session
// settings given (such as cxt.cleanup_apply=on, as cleanup.sh sets them),
// and returns the error of the first step that fails.
func runCleanupDelete(t *testing.T, ctx context.Context, dsn string, settings map[string]string) error {
	t.Helper()
	preamble, steps := cleanupDeleteSteps(t)
	connection, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close(context.Background())
	if _, err := connection.Exec(ctx, preamble); err != nil {
		t.Fatal(err)
	}
	for name, value := range settings {
		if _, err := connection.Exec(ctx, `SELECT set_config($1, $2, false)`, name, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range steps {
		if _, err := connection.Exec(ctx, step); err != nil {
			return err
		}
	}
	return nil
}

// The measurement runs on the schema of this release in read-only
// transactions, as TestPGContentMeasureRunsReadOnlyOnThisSchema checks the
// measurements of schemas/db/maintenance: a table 0194 dropped, or a column
// another migration renames, fails here and not on the real database.
func TestPGCleanupMeasureRunsReadOnlyOnThisSchema(test *testing.T) {
	storage, _ := readBlockStore(test)
	ctx := context.Background()
	statements := contentMeasureStatements(test, "../../../../schemas/db/cleanup/cleanup_measure.sql")
	if len(statements) < 10 {
		test.Fatalf("read %d statements", len(statements))
	}
	for _, statement := range statements {
		transaction, err := storage.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			test.Fatal(err)
		}
		rows, err := transaction.Query(ctx, statement)
		if err == nil {
			for rows.Next() {
			}
			rows.Close()
			err = rows.Err()
		}
		_ = transaction.Rollback(ctx)
		if err != nil {
			test.Errorf("%v\n%s", err, statement)
		}
	}
}

// The Render jobs: the cleanup measures, then runs the cleanup, and deletes
// only when it is told to (its blueprint ships counting); the read index job
// runs cxtd index of this release.
func TestCleanupJobMeasuresThenCountsUnlessToldToApply(test *testing.T) {
	read := func(path string) string {
		test.Helper()
		raw, err := os.ReadFile("../../../../" + path)
		if err != nil {
			test.Fatal(err)
		}
		return string(raw)
	}
	image := read("deploy/cleanup.Dockerfile")
	for _, line := range []string{"COPY schemas/db/cleanup/ /cleanup/", "COPY deploy/cleanup.sh /cleanup/run.sh"} {
		if !strings.Contains(image, line) {
			test.Errorf("the image does not %s", line)
		}
	}
	job := read("deploy/cleanup.sh")
	measure, delete := strings.Index(job, `-f "$dir/cleanup_measure.sql"`), strings.Index(job, `-f "$dir/cleanup_delete.sql"`)
	if measure < 0 || delete < 0 || measure > delete {
		test.Error("the job does not measure before it runs the cleanup")
	}
	if !strings.Contains(job, `true) settings="SET cxt.cleanup_apply = 'on';" ;;`) {
		test.Error("the job does not apply only on CLEANUP_APPLY=true")
	}
	// libpq ignores PGOPTIONS when the address has options=, so the settings
	// are SET commands of the session the script runs in.
	if !strings.Contains(job, `-c "$settings $show" -c "$guard" -f "$dir/cleanup_delete.sql"`) || strings.Contains(job, `PGOPTIONS="`) {
		test.Error("the job does not set the cleanup settings in the script's session")
	}
	blueprint := read("deploy/render-cleanup.yaml")
	if !strings.Contains(blueprint, "- key: CLEANUP_APPLY\n        value: \"false\"") {
		test.Error("the blueprint does not ship CLEANUP_APPLY=false")
	}
	// The read index job is the server's binary with the command that
	// indexes what has no index, with the migrations it verifies first.
	if !strings.Contains(blueprint, "dockerfilePath: ./deploy/read-index.Dockerfile") {
		test.Error("the blueprint has no read index job")
	}
	index := read("deploy/read-index.Dockerfile")
	for _, line := range []string{`ENTRYPOINT ["/app/cxtd", "index"]`, "COPY schemas/db/migrations/ /app/migrations/", "ENV CXT_MIGRATIONS_DIR=/app/migrations"} {
		if !strings.Contains(index, line) {
			test.Errorf("the read index image lacks %s", line)
		}
	}
}

// The batched cleanup takes the locks the server takes for the same change:
// the repository lock of WithinRepository (lockRepoGraph) and the raw
// representation lock of each body, with the same keys.
func TestPGCleanupDeleteTakesTheServerLocks(test *testing.T) {
	ctx := context.Background()
	storage, _ := readBlockStore(test)
	raw, err := os.ReadFile(cleanupDeleteScript)
	if err != nil {
		test.Fatal(err)
	}
	script := string(raw)
	if !strings.Contains(script, fmt.Sprintf("pg_advisory_xact_lock(%d, lock_key)", rawRepresentationLockSpace)) {
		test.Fatal("the script does not lock bodies in the raw representation lock space")
	}
	store, err := os.ReadFile("postgres_store.go")
	if err != nil {
		test.Fatal(err)
	}
	repository := regexp.MustCompile(`pg_advisory_xact_lock\(hashtext\(\$1\), ([0-9]+)\)`).FindSubmatch(store)
	if repository == nil || !strings.Contains(script, "pg_advisory_xact_lock(hashtext(repo), "+string(repository[1])+")") {
		test.Fatal("the script does not take the repository lock of lockRepoGraph")
	}
	keyExpression := regexp.MustCompile(`SELECT DISTINCT (\('x' \|\| substr\(encode\(sha256\(convert_to\(h, 'UTF8'\)\), 'hex'\), 1, 8\)\)::bit\(32\)::integer)`).FindStringSubmatch(script)
	if keyExpression == nil {
		test.Fatal("the script computes lock keys another way")
	}
	for index := 0; index < 64; index++ {
		bytes := make([]byte, 32)
		if _, err := rand.Read(bytes); err != nil {
			test.Fatal(err)
		}
		hash := domain.ContentHash("sha256:" + hex.EncodeToString(bytes))
		var key int32
		if err := storage.pool.QueryRow(ctx, `SELECT `+keyExpression[1]+` FROM (SELECT $1::text AS h) one`, string(hash)).Scan(&key); err != nil {
			test.Fatal(err)
		}
		if key != rawRepresentationLockKey(hash) {
			test.Fatalf("lock key of %s: the script takes %d, the server %d", hash, key, rawRepresentationLockKey(hash))
		}
	}
}

// 0194 drops the v2 read index; cleanup_delete.sql then deletes what nothing
// uses (memory grants, documents no report names, search rows no event uses)
// and nothing else, with the server's storage accounting.
func TestPGDropReadIndexV2AndDeleteWhatNothingUses(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dsn := rootProjectionIsolatedDSN(test, ctx)
	storage, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	const bundle = "../../../../schemas/db/migrations"
	earlier := test.TempDir()
	entries, err := os.ReadDir(bundle)
	if err != nil {
		test.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" || entry.Name() >= "0194" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(bundle, entry.Name()))
		if err != nil {
			test.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(earlier, entry.Name()), raw, 0600); err != nil {
			test.Fatal(err)
		}
	}
	if n, err := storage.ApplyMigrations(ctx, earlier); err != nil || n != 192 {
		test.Fatal("migrate a fresh database to 0193", n, err)
	}
	exec := func(statement string, arguments ...any) {
		test.Helper()
		if _, err := storage.pool.Exec(ctx, statement, arguments...); err != nil {
			test.Fatal(statement, err)
		}
	}
	text := func(query string, arguments ...any) string {
		test.Helper()
		var value string
		if err := storage.pool.QueryRow(ctx, query, arguments...).Scan(&value); err != nil {
			test.Fatal(query, err)
		}
		return value
	}
	held := func(repo domain.ContentHash, kind string, hash domain.ContentHash) bool {
		test.Helper()
		return text(`SELECT EXISTS(SELECT 1 FROM repo_blobs WHERE repo_id=$1 AND kind=$2 AND hash=$3)::text`, repo, kind, hash) == "true"
	}
	stored := func(hash domain.ContentHash) bool {
		test.Helper()
		return text(`SELECT EXISTS(SELECT 1 FROM blobs WHERE hash=$1)::text`, hash) == "true"
	}
	report := func(table string, repo domain.ContentHash, session string, docs ...domain.VerifiedSessionDoc) {
		test.Helper()
		var parts []string
		for _, doc := range docs {
			parts = append(parts, fmt.Sprintf(`{"doc":%q,"events":1}`, doc.Hash()))
		}
		body := `{"content":{"events":1,"parts":[` + strings.Join(parts, ",") + `]}}`
		bodyHash := domain.HashContent([]byte(body))
		if table == "anchored_sessions" {
			exec(`INSERT INTO anchored_sessions(repo_id,provider,session_id,uploader,body,body_hash,revision,created_at,updated_at)
 VALUES($1,'claude',$2,'dev:uploader',$3,$4,1,now(),now())`, repo, session, body, bodyHash)
			return
		}
		exec(`INSERT INTO anchored_session_replaced_reports(repo_id,provider,session_id,revision,uploader,body,body_hash,created_at,updated_at,replaced_at,replaced_by)
 VALUES($1,'claude',$2,1,'dev:uploader',$3,$4,now(),now(),now(),2)`, repo, session, body, bodyHash)
	}
	body := func(repo domain.ContentHash, kinds ...string) domain.ContentHash {
		test.Helper()
		bytes := make([]byte, 4096)
		if _, err := rand.Read(bytes); err != nil {
			test.Fatal(err)
		}
		hash := domain.HashContent(bytes)
		exec(`INSERT INTO blobs(hash,bytes) VALUES($1,$2)`, hash, bytes)
		for _, kind := range kinds {
			exec(`INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,$2,$3)`, repo, kind, hash)
		}
		return hash
	}

	repo, _ := rootPGRepo(test, ctx, storage)
	other, _ := rootPGRepo(test, ctx, storage)
	put := func(repo domain.ContentHash, doc domain.VerifiedSessionDoc) {
		test.Helper()
		if _, err := storage.PutVerifiedDoc(ctx, repo, doc); err != nil {
			test.Fatal(err)
		}
	}
	named := readBlockDoc(test, "named", "", 3)
	v2only := readBlockDoc(test, string(repo), "", 257)
	unnamed := readBlockDoc(test, "unnamed", "", 3)
	oldJob := readBlockDoc(test, "old job", "", 3)
	inFlight := readBlockDoc(test, "in flight", "", 3)
	pending := readBlockDoc(test, "pending", "", 3)
	keptReport := readBlockDoc(test, "kept report", "", 3)
	shared := readBlockDoc(test, "shared", "", 3)
	reused := readBlockDoc(test, "reused job", "", 3)
	fresh := readBlockDoc(test, "fresh upload", "", 3)
	staged := readBlockDoc(test, "staged", "", 3)
	for _, doc := range []domain.VerifiedSessionDoc{named, v2only, unnamed, oldJob, inFlight, pending, keptReport, shared, reused, fresh, staged} {
		put(repo, doc)
	}
	put(other, shared)
	report("anchored_sessions", repo, "named", named, v2only)
	report("anchored_session_replaced_reports", repo, "replaced", keptReport)
	report("anchored_sessions", other, "shared", shared)
	// A job is dated by the latest of when it was created, last retried and
	// last leased: a job id used again keeps its first created_at.
	job := func(id string, doc domain.VerifiedSessionDoc, state, created, touched string) {
		test.Helper()
		exec(`INSERT INTO doc_finalization_jobs(repo_id,id,payload,state,created_at,next_attempt,lease_until)
 VALUES($1,$2,convert_to(jsonb_build_object('doc_hash',$3::text)::text,'UTF8'),$4,now()-$5::interval,now()-$6::interval,now()-$6::interval)`,
			repo, id, doc.Hash(), state, created, touched)
	}
	job("recent", inFlight, "completed", "1 day", "1 day")
	job("pending", pending, "waiting", "30 days", "30 days")
	job("old", oldJob, "completed", "30 days", "30 days")
	job("reused", reused, "completed", "30 days", "1 hour")
	// A capture-era document that the legacy byte normalization staged and
	// that has range rows: its stage, usage and range rows go with it.
	staging, err := storage.pool.Begin(ctx)
	if err != nil {
		test.Fatal(err)
	}
	for _, statement := range []string{
		`SET LOCAL cxt.legacy_byte_stage_protocol='1'`,
		`SET LOCAL cxt.legacy_byte_checkpoint_protocol='1'`,
		`INSERT INTO doc_legacy_byte_stages_v1(doc_hash,source_id,source_version,next_block,complete)
 SELECT source.hash,incarnation.incarnation,source.doc_range_source_version,0,false
 FROM blobs source JOIN blob_source_incarnations incarnation ON incarnation.hash=source.hash WHERE source.hash='` + string(staged.Hash()) + `'`,
	} {
		if _, err := staging.Exec(ctx, statement); err != nil {
			test.Fatal(statement, err)
		}
	}
	if err := staging.Commit(ctx); err != nil {
		test.Fatal(err)
	}
	exec(`INSERT INTO doc_range_indexes_v1(hash,header) VALUES($1,'\x00')`, staged.Hash())
	exec(`INSERT INTO doc_range_pages_v1(doc_hash,ordinal,bytes) VALUES($1,0,'\x00')`, staged.Hash())
	exec(`INSERT INTO doc_range_generations_v2(doc_hash,source_version,generation_hash,descriptor) VALUES($1,0,$2,'\x00')`, staged.Hash(), domain.HashContent([]byte("generation")))
	exec(`INSERT INTO doc_range_objects_v2(doc_hash,hash,bytes) VALUES($1,$2,'\x00')`, staged.Hash(), domain.HashContent([]byte("range object")))
	derived := func() string {
		test.Helper()
		return text(`SELECT (SELECT count(*) FROM doc_legacy_byte_stages_v1 WHERE doc_hash=$1)||' '||(SELECT count(*) FROM doc_legacy_byte_usage_v1 WHERE doc_hash=$1)
 ||' '||(SELECT count(*) FROM doc_range_indexes_v1 WHERE hash=$1)||' '||(SELECT count(*) FROM doc_range_pages_v1 WHERE doc_hash=$1)
 ||' '||(SELECT count(*) FROM doc_range_generations_v2 WHERE doc_hash=$1)||' '||(SELECT count(*) FROM doc_range_objects_v2 WHERE doc_hash=$1)`, staged.Hash())
	}
	if seeded := derived(); seeded != "1 1 1 1 1 1" {
		test.Fatal("the staged document's derived rows", seeded)
	}
	memory := body(repo, "memory")
	memoryChunk := body(repo, "memory_chunk")
	alsoChunk := body(repo, "memory_chunk", "chunk")
	// The v2 index of a document indexed before 0066, as an older replica left
	// it: its v3 index is gone, and its search rows are used by v2 events only.
	exec(`INSERT INTO doc_read_indexes_v2 SELECT * FROM doc_read_indexes_v3 WHERE hash=$1`, v2only.Hash())
	exec(`INSERT INTO doc_read_events_v2 SELECT doc_hash,ordinal,byte_offset,byte_length,event_hash,seq,role FROM doc_read_event_locations_current WHERE doc_hash=$1`, v2only.Hash())
	exec(`DELETE FROM doc_read_indexes_v3 WHERE hash=$1`, v2only.Hash())
	plan, err := v2only.PlanReadIndex()
	if err != nil {
		test.Fatal(err)
	}
	v2Text := plan.EventHashes()[0]
	if text(`SELECT count(*)::text FROM doc_search_events_v2 WHERE hash=$1`, v2Text) != "1" {
		test.Fatal("the v2 events lost their search row")
	}
	// Everything was stored long ago, except the fresh upload, which its
	// report has not named yet: storage accounting dates the grants.
	exec(`ALTER TABLE storage_usage_ledger DISABLE TRIGGER immutable_storage_ledger`)
	exec(`ALTER TABLE storage_repository_ledger DISABLE TRIGGER storage_repository_ledger_immutable`)
	exec(`UPDATE storage_usage_ledger SET occurred_at=occurred_at-interval '2 days' WHERE object_key<>'blob:'||$1`, fresh.Hash())
	exec(`UPDATE storage_repository_ledger SET occurred_at=occurred_at-interval '2 days' WHERE object_key<>'blob:'||$1`, fresh.Hash())
	exec(`ALTER TABLE storage_usage_ledger ENABLE TRIGGER immutable_storage_ledger`)
	exec(`ALTER TABLE storage_repository_ledger ENABLE TRIGGER storage_repository_ledger_immutable`)
	grants := func() string {
		return text(`SELECT string_agg(kind||' '||n, ', ' ORDER BY kind) FROM (SELECT kind, count(*)::text AS n FROM repo_blobs GROUP BY kind) k`)
	}
	before := grants()

	// Counting changes nothing, and neither does a run that cannot take the
	// repository lock (an upload holds it): it leaves the repository for a
	// later run.
	if err := runCleanupDelete(test, ctx, dsn, nil); err != nil {
		test.Fatal(err)
	}
	if after := grants(); after != before {
		test.Fatal("a dry run changed the grants", before, after)
	}
	// A batch of no grants is refused before anything is touched; it would
	// loop forever.
	if err := runCleanupDelete(test, ctx, dsn, map[string]string{"cxt.cleanup_apply": "on", "cxt.cleanup_batch": "0"}); err == nil ||
		!strings.Contains(err.Error(), "cxt.cleanup_batch must be 1 or more") {
		test.Fatal("a batch of 0 was not refused", err)
	}
	if after := grants(); after != before {
		test.Fatal("a refused run changed the grants", before, after)
	}
	holder, err := storage.pool.Begin(ctx)
	if err != nil {
		test.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), 1735289201)`, repo); err != nil {
		test.Fatal(err)
	}
	if err := runCleanupDelete(test, ctx, dsn, map[string]string{"cxt.cleanup_apply": "on", "lock_timeout": "100ms"}); err != nil {
		test.Fatal(err)
	}
	if err := holder.Rollback(ctx); err != nil {
		test.Fatal(err)
	}
	if !held(repo, "memory", memory) || !held(repo, "doc", unnamed.Hash()) {
		test.Fatal("a run deleted from a repository whose lock it could not take")
	}
	if held(other, "doc", shared.Hash()) != true {
		test.Fatal("the other repository lost a named document")
	}
	// A run can be told to take one step only, and to stop that step after a
	// number of batches, so that the write-ahead log of each run stays small.
	memoryGrants := func() string {
		return text(`SELECT count(*)::text FROM repo_blobs WHERE kind IN ('memory','memory_chunk')`)
	}
	if left := memoryGrants(); left != "3" {
		test.Fatal("memory grants before the cleanup", left)
	}
	if err := runCleanupDelete(test, ctx, dsn, map[string]string{"cxt.cleanup_apply": "on", "cxt.cleanup_steps": "A",
		"cxt.cleanup_batch": "1", "cxt.cleanup_max_batches": "1"}); err != nil {
		test.Fatal(err)
	}
	if left := memoryGrants(); left != "2" || !held(repo, "doc", unnamed.Hash()) {
		test.Fatal("a run of one batch of step A deleted more than one grant", left)
	}

	// 0194: the views read v3 alone; the v2 tables are gone. The rest of
	// the bundle (0195, 0196, 0197 and 0201) comes with it.
	if n, err := storage.ApplyMigrations(ctx, bundle); err != nil || n != 5 {
		test.Fatal("apply 0194 to 0201", n, err)
	}
	if left := text(`SELECT concat_ws(',', to_regclass('public.doc_read_indexes_v2'), to_regclass('public.doc_read_events_v2'))`); left != "" {
		test.Fatal("0194 left", left)
	}
	if indexed := text(`SELECT EXISTS(SELECT 1 FROM doc_read_index_current WHERE hash=$1)::text`, v2only.Hash()); indexed != "false" {
		test.Fatal("the view still reads the v2 index", indexed)
	}
	if err := storage.VerifyMigrations(ctx, bundle); err != nil {
		test.Fatal(err)
	}

	if err := runCleanupDelete(test, ctx, dsn, map[string]string{"cxt.cleanup_apply": "on"}); err != nil {
		test.Fatal(err)
	}

	// What a report names, what is in flight or was uploaded a moment ago, and
	// what a chunk grant holds stay.
	for name, doc := range map[string]domain.VerifiedSessionDoc{"named": named, "v2-only": v2only, "in flight": inFlight, "pending": pending,
		"kept report": keptReport, "reused job": reused, "fresh upload": fresh} {
		if !held(repo, "doc", doc.Hash()) || !stored(doc.Hash()) {
			test.Fatalf("the %s document was deleted", name)
		}
	}
	if !held(other, "doc", shared.Hash()) || !stored(shared.Hash()) {
		test.Fatal("the document another repository names was deleted")
	}
	if !held(repo, "chunk", alsoChunk) || !stored(alsoChunk) {
		test.Fatal("the body held as a chunk too was deleted")
	}
	// What nothing uses is gone, with its bodies.
	for name, doc := range map[string]domain.VerifiedSessionDoc{"unnamed": unnamed, "old job": oldJob, "staged": staged} {
		if held(repo, "doc", doc.Hash()) || stored(doc.Hash()) {
			test.Fatalf("the %s document is still held", name)
		}
	}
	if left := derived(); left != "0 0 0 0 0 0" {
		test.Fatal("the staged document's derived rows are left", left)
	}
	if held(repo, "doc", shared.Hash()) {
		test.Fatal("the grant no report of its repository names is still there")
	}
	if left := text(`SELECT count(*)::text FROM repo_blobs WHERE kind IN ('memory','memory_chunk')`); left != "0" || stored(memory) || stored(memoryChunk) {
		test.Fatal("memory grants are left", left)
	}
	if left := text(`SELECT count(*)::text FROM doc_search_events_v2 t WHERE NOT EXISTS (SELECT 1 FROM doc_read_block_events_v3 e WHERE e.event_hash=t.hash)`); left != "0" {
		test.Fatal("search rows no event uses are left", left)
	}
	if left := text(`SELECT count(*)::text FROM blobs b WHERE NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=b.hash)`); left != "0" {
		test.Fatal("bodies no repository holds are left", left)
	}

	// Storage accounting released what went, through its own triggers.
	if drift := text(`SELECT (
 (SELECT count(*) FROM storage_accounts a WHERE a.current_bytes <> (SELECT COALESCE(sum(bytes),0) FROM storage_usage_objects o WHERE o.namespace_id=a.namespace_id))
 + (SELECT count(*) FROM (SELECT namespace_id,object_key,bytes FROM storage_usage_objects EXCEPT SELECT namespace_id,object_key,bytes FROM storage_source_objects) d)
 + (SELECT count(*) FROM (SELECT namespace_id,object_key,bytes FROM storage_source_objects EXCEPT SELECT namespace_id,object_key,bytes FROM storage_usage_objects) d)
 + (SELECT count(*) FROM storage_repository_accounts a WHERE a.current_bytes <> (SELECT COALESCE(sum(bytes),0) FROM storage_repository_objects o WHERE o.repository_id=a.repository_id))
 + (SELECT count(*) FROM (SELECT repository_id,object_key,bytes FROM storage_repository_objects EXCEPT SELECT repository_id,object_key,bytes FROM storage_repository_source_objects) d)
 + (SELECT count(*) FROM (SELECT repository_id,object_key,bytes FROM storage_repository_source_objects EXCEPT SELECT repository_id,object_key,bytes FROM storage_repository_objects) d))::text`); drift != "0" {
		test.Fatal("storage accounting does not match what is held", drift)
	}
	if released := text(`SELECT count(*)::text FROM storage_usage_ledger WHERE reason='payload.delete' AND object_key = ANY($1::text[])`,
		[]string{"blob:" + string(unnamed.Hash()), "blob:" + string(oldJob.Hash()), "blob:" + string(staged.Hash()), "blob:" + string(memory), "blob:" + string(memoryChunk)}); released != "5" {
		test.Fatal("the released bodies are not in the ledger", released)
	}

	// The document only the v2 index covered is read and found, and a read
	// outside a read-only snapshot, as cxtd index reads, indexes it again.
	assertBlockRead(test, storage, repo, v2only)
	if indexed := text(`SELECT EXISTS(SELECT 1 FROM doc_read_index_current WHERE hash=$1)::text`, v2only.Hash()); indexed != "true" {
		test.Fatal("the read did not index the document again", indexed)
	}

	// A second run finds nothing more.
	before = grants()
	if err := runCleanupDelete(test, ctx, dsn, map[string]string{"cxt.cleanup_apply": "on"}); err != nil {
		test.Fatal(err)
	}
	if after := grants(); after != before {
		test.Fatal("a second run deleted more", before, after)
	}
	if n, err := strconv.Atoi(text(`SELECT count(*)::text FROM repo_blobs WHERE kind='doc' AND repo_id=$1`, repo)); err != nil || n != 7 {
		test.Fatal("documents held after the cleanup", n, err)
	}
}

// cxtd index on PostgreSQL goes on past a document it cannot index (here one
// whose stored body was damaged), indexes the others, and names the one it
// could not; running it again tries only that one.
func TestPGReadIndexBackfillGoesOnPastADocumentItCannotIndex(test *testing.T) {
	storage, ctx := rootProjectionIsolatedPG(test)
	repo, _ := rootPGRepo(test, ctx, storage)
	readable, damaged := readBlockDoc(test, "readable", "", 3), readBlockDoc(test, "damaged", "", 3)
	for _, doc := range []domain.VerifiedSessionDoc{readable, damaged} {
		if _, err := storage.PutVerifiedDoc(ctx, repo, doc); err != nil {
			test.Fatal(err)
		}
		if _, err := storage.pool.Exec(ctx, `DELETE FROM doc_read_indexes_v3 WHERE hash=$1`, doc.Hash()); err != nil {
			test.Fatal(err)
		}
	}
	if _, err := storage.pool.Exec(ctx, `UPDATE blobs SET bytes='not a document' WHERE hash=$1`, damaged.Hash()); err != nil {
		test.Fatal(err)
	}
	checked := 0
	err := storage.BackfillReadIndexes(ctx, func(n int) { checked = n })
	if err == nil || !strings.Contains(err.Error(), "1 document(s) could not be indexed") ||
		!strings.Contains(err.Error(), string(damaged.Hash())) || strings.Contains(err.Error(), string(readable.Hash())) || checked != 2 {
		test.Fatalf("backfill: checked %d, %v", checked, err)
	}
	var indexed bool
	if err := storage.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM doc_read_index_current WHERE hash=$1)`, readable.Hash()).Scan(&indexed); err != nil || !indexed {
		test.Fatal("the readable document was not indexed", indexed, err)
	}
	checked = 0
	if err := storage.BackfillReadIndexes(ctx, func(n int) { checked = n }); err == nil || checked != 1 {
		test.Fatal("a second run did not try only the damaged document", checked, err)
	}
}
