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

func runCleanupDelete(t *testing.T, ctx context.Context, dsn string, apply bool, lockTimeout string) {
	t.Helper()
	settings, steps := cleanupDeleteSteps(t)
	connection, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close(context.Background())
	if _, err := connection.Exec(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if lockTimeout != "" {
		if _, err := connection.Exec(ctx, "SET lock_timeout = '"+lockTimeout+"'"); err != nil {
			t.Fatal(err)
		}
	}
	if apply {
		if _, err := connection.Exec(ctx, "SET cxt.cleanup_apply = 'on'"); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range steps {
		if _, err := connection.Exec(ctx, step); err != nil {
			t.Fatal(err)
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

// 0189 drops the v2 read index; cleanup_delete.sql then deletes what nothing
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
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" || entry.Name() >= "0189" {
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
	if n, err := storage.ApplyMigrations(ctx, earlier); err != nil || n != 187 {
		test.Fatal("migrate a fresh database to 0188", n, err)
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
	for _, doc := range []domain.VerifiedSessionDoc{named, v2only, unnamed, oldJob, inFlight, pending, keptReport, shared} {
		put(repo, doc)
	}
	put(other, shared)
	report("anchored_sessions", repo, "named", named, v2only)
	report("anchored_session_replaced_reports", repo, "replaced", keptReport)
	report("anchored_sessions", other, "shared", shared)
	job := func(id string, doc domain.VerifiedSessionDoc, state, age string) {
		test.Helper()
		exec(`INSERT INTO doc_finalization_jobs(repo_id,id,payload,state,created_at,next_attempt,lease_until)
 VALUES($1,$2,convert_to(jsonb_build_object('doc_hash',$3::text)::text,'UTF8'),$4,now()-$5::interval,now(),now())`, repo, id, doc.Hash(), state, age)
	}
	job("recent", inFlight, "completed", "1 day")
	job("pending", pending, "waiting", "30 days")
	job("old", oldJob, "completed", "30 days")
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
	grants := func() string {
		return text(`SELECT string_agg(kind||' '||n, ', ' ORDER BY kind) FROM (SELECT kind, count(*)::text AS n FROM repo_blobs GROUP BY kind) k`)
	}
	before := grants()

	// Counting changes nothing, and neither does a run that cannot take the
	// repository lock (an upload holds it): it leaves the repository for a
	// later run.
	runCleanupDelete(test, ctx, dsn, false, "")
	if after := grants(); after != before {
		test.Fatal("a dry run changed the grants", before, after)
	}
	holder, err := storage.pool.Begin(ctx)
	if err != nil {
		test.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), 1735289201)`, repo); err != nil {
		test.Fatal(err)
	}
	runCleanupDelete(test, ctx, dsn, true, "100ms")
	if err := holder.Rollback(ctx); err != nil {
		test.Fatal(err)
	}
	if !held(repo, "memory", memory) || !held(repo, "doc", unnamed.Hash()) {
		test.Fatal("a run deleted from a repository whose lock it could not take")
	}
	if held(other, "doc", shared.Hash()) != true {
		test.Fatal("the other repository lost a named document")
	}

	// 0189: the views read v3 alone; the v2 tables are gone.
	if n, err := storage.ApplyMigrations(ctx, bundle); err != nil || n != 1 {
		test.Fatal("apply 0189", n, err)
	}
	if left := text(`SELECT concat_ws(',', to_regclass('public.doc_read_indexes_v2'), to_regclass('public.doc_read_events_v2'))`); left != "" {
		test.Fatal("0189 left", left)
	}
	if indexed := text(`SELECT EXISTS(SELECT 1 FROM doc_read_index_current WHERE hash=$1)::text`, v2only.Hash()); indexed != "false" {
		test.Fatal("the view still reads the v2 index", indexed)
	}
	if err := storage.VerifyMigrations(ctx, bundle); err != nil {
		test.Fatal(err)
	}

	runCleanupDelete(test, ctx, dsn, true, "")

	// What a report names, what is in flight, and what a chunk grant holds stay.
	for name, doc := range map[string]domain.VerifiedSessionDoc{"named": named, "v2-only": v2only, "in flight": inFlight, "pending": pending, "kept report": keptReport} {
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
	for name, doc := range map[string]domain.VerifiedSessionDoc{"unnamed": unnamed, "old job": oldJob} {
		if held(repo, "doc", doc.Hash()) || stored(doc.Hash()) {
			test.Fatalf("the %s document is still held", name)
		}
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
		[]string{"blob:" + string(unnamed.Hash()), "blob:" + string(oldJob.Hash()), "blob:" + string(memory), "blob:" + string(memoryChunk)}); released != "4" {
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
	runCleanupDelete(test, ctx, dsn, true, "")
	if after := grants(); after != before {
		test.Fatal("a second run deleted more", before, after)
	}
	if n, err := strconv.Atoi(text(`SELECT count(*)::text FROM repo_blobs WHERE kind='doc' AND repo_id=$1`, repo)); err != nil || n != 5 {
		test.Fatal("documents held after the cleanup", n, err)
	}
}
