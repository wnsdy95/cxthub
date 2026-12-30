package sessionrecords

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testutil"
)

// codexTestDatabases is a Codex home holding the two databases, written with
// synthetic rows by the sqlite3 program. thread_items is laid out as Codex
// 0.172 creates it, with its indexes, and the history database records its
// migrations as Codex does. Items are written with the statement Codex writes
// them with.
type codexTestDatabases struct {
	t                    *testing.T
	home, state, history string
	// next is the next event ordinal of each thread: Codex numbers the
	// events of a thread's rollout, and an item takes the ordinal of the
	// event that created it and, as its update ordinal, of the latest event
	// that wrote it.
	next map[string]int64
}

func newCodexTestDatabases(t *testing.T) *codexTestDatabases {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 program not available")
	}
	home := t.TempDir()
	d := &codexTestDatabases{t: t, home: home, state: filepath.Join(home, "state_5.sqlite"), history: filepath.Join(home, "thread_history_1.sqlite"), next: map[string]int64{}}
	d.write(d.state, `PRAGMA journal_mode=WAL;
CREATE TABLE threads (id TEXT PRIMARY KEY, cwd TEXT NOT NULL, git_origin_url TEXT, created_at_ms INTEGER, history_mode TEXT NOT NULL DEFAULT 'legacy', title TEXT NOT NULL DEFAULT '');
CREATE TABLE thread_spawn_edges (parent_thread_id TEXT NOT NULL, child_thread_id TEXT NOT NULL PRIMARY KEY, status TEXT NOT NULL);`)
	var migrations strings.Builder
	for version, description := range []string{"thread history", "thread items item type", "turn rollout positions", "thread items updated at ordinal", "thread realtime items", "thread turn ends", "thread item lifecycle timestamps", "thread turn root", "realtime observation indexes"} {
		fmt.Fprintf(&migrations, "INSERT INTO _sqlx_migrations (version, description, success, checksum, execution_time) VALUES (%d, '%s', 1, X'00', 1);\n", version+1, description)
	}
	d.write(d.history, `PRAGMA journal_mode=WAL;
CREATE TABLE _sqlx_migrations (version BIGINT PRIMARY KEY, description TEXT NOT NULL, installed_on TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
 success BOOLEAN NOT NULL, checksum BLOB NOT NULL, execution_time BIGINT NOT NULL);
`+migrations.String()+`CREATE TABLE thread_items (
    thread_id TEXT NOT NULL,
    turn_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    rollout_ordinal INTEGER NOT NULL,
    created_at_ms INTEGER NOT NULL,
    item_json TEXT NOT NULL, item_type TEXT NOT NULL DEFAULT '', updated_at_ordinal INTEGER NOT NULL DEFAULT 0, started_at_ms INTEGER, completed_at_ms INTEGER,
    PRIMARY KEY (thread_id, turn_id, item_id)
);
CREATE UNIQUE INDEX idx_thread_items_page ON thread_items(thread_id, rollout_ordinal);
CREATE INDEX idx_thread_items_by_turn_page ON thread_items(thread_id, turn_id, rollout_ordinal);
CREATE INDEX idx_thread_items_user_messages ON thread_items(thread_id, rollout_ordinal) WHERE item_type = 'userMessage';
CREATE INDEX idx_thread_items_updated_page ON thread_items(thread_id, updated_at_ordinal);
CREATE INDEX idx_thread_items_by_turn_updated_page ON thread_items(thread_id, turn_id, updated_at_ordinal);
CREATE TABLE thread_history_projection_state (thread_id TEXT PRIMARY KEY, next_rollout_byte_offset INTEGER NOT NULL, next_rollout_ordinal INTEGER NOT NULL);`)
	return d
}

// write runs a script against a database. The database's files then look
// changed even when the file system's clock did not move between two writes:
// a reader takes a file with the same size and time for an unchanged one.
func (d *codexTestDatabases) write(database, script string) {
	d.t.Helper()
	before := databaseStamps(database)
	cmd := exec.Command("sqlite3", database)
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		d.t.Fatalf("sqlite3: %v\n%s", err, out)
	}
	d.untouched(database, before)
}

func (d *codexTestDatabases) untouched(database string, before []sourceStamp) {
	d.t.Helper()
	if after := databaseStamps(database); sameStamps(after, before) {
		later := time.Unix(0, before[0].ModTimeNs).Add(time.Second)
		if err := os.Chtimes(database, later, later); err != nil {
			d.t.Fatal(err)
		}
	}
}

// codexTestWriter keeps the history database open, as Codex does while it
// runs: what it commits stays in the write-ahead log.
type codexTestWriter struct {
	d     *codexTestDatabases
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines *bufio.Scanner
}

func (d *codexTestDatabases) writer() *codexTestWriter {
	d.t.Helper()
	cmd := exec.Command("sqlite3", d.history)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		d.t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		d.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		d.t.Fatal(err)
	}
	return &codexTestWriter{d: d, cmd: cmd, stdin: stdin, lines: bufio.NewScanner(stdout)}
}

// commit runs a script and returns once the writer committed it.
func (w *codexTestWriter) commit(script string) {
	w.d.t.Helper()
	before := databaseStamps(w.d.history)
	if _, err := io.WriteString(w.stdin, script+"\nSELECT 'committed';\n"); err != nil {
		w.d.t.Fatal(err)
	}
	for w.lines.Scan() {
		if strings.TrimSpace(w.lines.Text()) == "committed" {
			w.d.untouched(w.d.history, before)
			return
		}
	}
	w.d.t.Fatalf("the writer ended before it committed: %v", w.lines.Err())
}

func (w *codexTestWriter) close() {
	_ = w.stdin.Close()
	_ = w.cmd.Wait()
}

func sqlQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

func sqlValue(value any) string {
	switch v := value.(type) {
	case nil:
		return "NULL"
	case string:
		return sqlQuote(v)
	default:
		return fmt.Sprint(v)
	}
}

// threadRow is the statement that adds a thread.
func threadRow(id, cwd string, origin any, mode string) string {
	return fmt.Sprintf("INSERT INTO threads (id, cwd, git_origin_url, created_at_ms, history_mode) VALUES (%s, %s, %s, 1000, %s);\n", sqlQuote(id), sqlQuote(cwd), sqlValue(origin), sqlQuote(mode))
}

// upsert is the statement Codex writes an item with, at the thread's next
// event. A new item takes that event's ordinal as its rollout ordinal; an
// item written again keeps its own.
func (d *codexTestDatabases) upsert(thread, turn, item string, created int64, started, completed any, body map[string]any) string {
	return `INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, started_at_ms, completed_at_ms, item_type, item_json)
VALUES ` + d.values(thread, turn, item, created, started, completed, body) + `
ON CONFLICT(thread_id, turn_id, item_id) DO UPDATE SET
    updated_at_ordinal = excluded.updated_at_ordinal,
    started_at_ms = COALESCE(thread_items.started_at_ms, excluded.started_at_ms),
    completed_at_ms = COALESCE(thread_items.completed_at_ms, excluded.completed_at_ms),
    item_type = excluded.item_type,
    item_json = excluded.item_json;
`
}

// values are the values the upsert writes an item with, at the thread's next
// event.
func (d *codexTestDatabases) values(thread, turn, item string, created int64, started, completed any, body map[string]any) string {
	d.next[thread]++
	ordinal := d.next[thread]
	body["id"] = item
	raw, err := json.Marshal(body)
	if err != nil {
		d.t.Fatal(err)
	}
	return fmt.Sprintf("(%s, %s, %s, %d, %d, %d, %s, %s, json_extract(%s, '$.type'), %s)",
		sqlQuote(thread), sqlQuote(turn), sqlQuote(item), ordinal, ordinal, created, sqlValue(started), sqlValue(completed), sqlQuote(string(raw)), sqlQuote(string(raw)))
}

func commandBody(cwd, output string) map[string]any {
	return map[string]any{"type": "commandExecution", "command": "git commit", "cwd": cwd, "status": "completed", "aggregatedOutput": output, "durationMs": 120}
}

func messageBody(kind string) map[string]any {
	return map[string]any{"type": kind, "text": "synthetic text of a " + kind}
}

func spawnBody(sender string, receivers ...string) map[string]any {
	return map[string]any{"type": "collabAgentToolCall", "tool": "spawnAgent", "senderThreadId": sender, "receiverThreadIds": receivers, "status": "completed"}
}

// items writes new items of a thread, as the upsert writes them: messages,
// and commands that ran in folder and printed a commit number.
func (d *codexTestDatabases) items(script *strings.Builder, thread, folder string, count int) {
	rows := make([]string, 0, count)
	for index := 0; index < count; index++ {
		turn, item, at := fmt.Sprintf("turn-%d", index/6), fmt.Sprintf("item-%d", index), int64(10000+index*100)
		switch index % 5 {
		case 0:
			rows = append(rows, d.values(thread, turn, item, at, nil, nil, messageBody("userMessage")))
		case 2:
			rows = append(rows, d.values(thread, turn, item, at, at+5, at+60, commandBody(folder, fmt.Sprintf("[main %07x] change", index+0xabc0000))))
		default:
			rows = append(rows, d.values(thread, turn, item, at, nil, nil, messageBody("agentMessage")))
		}
	}
	script.WriteString("INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, started_at_ms, completed_at_ms, item_type, item_json) VALUES\n")
	script.WriteString(strings.Join(rows, ",\n"))
	script.WriteString(";\n")
}

// codexCounter counts what a reader asks the databases, by kind of
// statement, and can fail a statement or act before it, while it gives its
// first row, and after it.
type codexCounter struct {
	statements map[string]int
	rows       map[string]int
	fail       func(query string) error
	during     func(query string)
	after      func(query string)
}

func (c *codexCounter) reset() {
	c.statements, c.rows = map[string]int{}, map[string]int{}
}

func (c *codexCounter) wrap(inner SQLiteRows) SQLiteRows {
	return func(ctx context.Context, database, query string, row func(json.RawMessage) error) error {
		kind := codexStatementKind(query)
		c.statements[kind]++
		if c.fail != nil {
			if err := c.fail(query); err != nil {
				return err
			}
		}
		first := true
		err := inner(ctx, database, query, func(raw json.RawMessage) error {
			if first && c.during != nil {
				c.during(query)
			}
			first = false
			var frame struct {
				Kind string `json:"kind"`
			}
			if json.Unmarshal(raw, &frame) == nil && frame.Kind == "row" {
				c.rows[kind]++
			}
			return row(raw)
		})
		if c.after != nil {
			c.after(query)
		}
		return err
	}
}

func (c *codexCounter) total() int {
	total := 0
	for _, count := range c.statements {
		total += count
	}
	return total
}

func (c *codexCounter) itemRows() int { return c.rows["items"] }

func (c *codexCounter) String() string {
	return fmt.Sprintf("statements %v, item rows read %v", c.statements, c.rows)
}

// codexRecordFiles matches the cache files of what the threads hold, and not
// the one of their names.
const codexRecordFiles = "codex[^n]*"

// codexStatementKind names what a statement of either reader reads.
func codexStatementKind(query string) string {
	switch {
	case query == codexNamesQuery:
		return "names"
	case strings.HasPrefix(query, codexSaidQuery):
		return "said"
	case strings.Contains(query, "FROM threads"):
		return "threads"
	case strings.Contains(query, "thread_spawn_edges"):
		return "edges"
	case strings.Contains(query, "sqlite_master"):
		return "migrations"
	case strings.HasPrefix(query, "WITH") && strings.Contains(query, "aggregatedOutput"):
		return "items"
	case strings.HasPrefix(query, "WITH"):
		return "folders"
	case strings.HasPrefix(query, "SELECT 'signal'"):
		return "signals"
	case strings.HasPrefix(query, "SELECT 'row'"):
		return "everything"
	case strings.Contains(query, "SELECT DISTINCT"):
		return "distinct"
	case strings.Contains(query, "FROM thread_items WHERE thread_id IN"):
		return "full items"
	}
	return "other"
}

// readers are the reader with a cache and the reader without one, which
// says what the cached one must say. now, when set, is the clock of the
// reader with a cache.
type codexTestReaders struct {
	d       *codexTestDatabases
	cache   string
	counter *codexCounter
	cached  *CodexRecords
	now     time.Time
}

func (d *codexTestDatabases) readers() *codexTestReaders {
	cache := filepath.Join(d.t.TempDir(), "cache")
	counter := &codexCounter{}
	counter.reset()
	cached := NewCodexRecords(d.home, testNormalize).WithCache(cache)
	cached.rows = counter.wrap(sqliteProgramRows)
	readers := &codexTestReaders{d: d, cache: cache, counter: counter, cached: cached}
	cached.now = func() time.Time {
		if readers.now.IsZero() {
			return time.Now()
		}
		return readers.now
	}
	return readers
}

// read reads with the cache, checks that the answer is the one of the reader
// without a cache, and that the Codex home is as it was, and returns the
// answer and what was asked.
func (r *codexTestReaders) read(step string, scope domain.SessionRecordScope) (domain.SessionRecordBatch, *codexCounter) {
	r.d.t.Helper()
	before := homeFiles(r.d.t, r.d.home)
	r.counter.reset()
	got, err := r.cached.ReadSessionRecords(context.Background(), scope)
	if err != nil {
		r.d.t.Fatalf("%s: %v", step, err)
	}
	if after := homeFiles(r.d.t, r.d.home); !reflect.DeepEqual(before, after) {
		r.d.t.Fatalf("%s: reading with the cache changed the Codex directory", step)
	}
	counted := &codexCounter{statements: r.counter.statements, rows: r.counter.rows}
	want, err := NewCodexRecords(r.d.home, testNormalize).ReadSessionRecords(context.Background(), scope)
	if err != nil {
		r.d.t.Fatalf("%s, without a cache: %v", step, err)
	}
	sameCodexBatch(r.d.t, step, got, want)
	r.d.t.Logf("%-58s %s", step+":", counted)
	return got, counted
}

func (r *codexTestReaders) entry(scope domain.SessionRecordScope) codexCache {
	r.d.t.Helper()
	stored := loadCodexCache(cacheFile(r.cache, "codex", codexCacheKey(r.d.home, scope)))
	if stored == nil || stored.broken {
		r.d.t.Fatal("no cache entry")
	}
	return *stored.entry
}

func homeFiles(t *testing.T, home string) map[string][32]byte {
	t.Helper()
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][32]byte{}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(home, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = sha256.Sum256(raw)
	}
	return out
}

// sameCodexBatch compares two answers as the cache keeps them: a list with
// nothing in it is the same as no list.
func sameCodexBatch(t *testing.T, step string, got, want domain.SessionRecordBatch) {
	t.Helper()
	normal := func(batch domain.SessionRecordBatch) domain.SessionRecordBatch {
		var raw bytes.Buffer
		if err := gob.NewEncoder(&raw).Encode(batch); err != nil {
			t.Fatal(err)
		}
		var out domain.SessionRecordBatch
		if err := gob.NewDecoder(&raw).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	got, want = normal(got), normal(want)
	if reflect.DeepEqual(got, want) {
		return
	}
	if !reflect.DeepEqual(got.Unread, want.Unread) {
		t.Fatalf("%s: unread\n got %+v\nwant %+v", step, got.Unread, want.Unread)
	}
	if !reflect.DeepEqual(got.Calls, want.Calls) {
		t.Fatalf("%s: calls\n got %+v\nwant %+v", step, got.Calls, want.Calls)
	}
	if len(got.Sessions) != len(want.Sessions) {
		t.Fatalf("%s: %d sessions, want %d", step, len(got.Sessions), len(want.Sessions))
	}
	for index := range got.Sessions {
		if !reflect.DeepEqual(got.Sessions[index], want.Sessions[index]) {
			t.Fatalf("%s: session %d\n got %+v\nwant %+v", step, index, got.Sessions[index], want.Sessions[index])
		}
	}
}

func sessionItems(t *testing.T, batch domain.SessionRecordBatch, id string) []domain.RecordedItem {
	t.Helper()
	for _, session := range batch.Sessions {
		if session.ID == id {
			return session.Items
		}
	}
	t.Fatalf("no session %s", id)
	return nil
}

func hasToken(items []domain.RecordedItem, token string) bool {
	for _, item := range items {
		for _, command := range item.Commands {
			for _, candidate := range command.Tokens {
				if candidate == token {
					return true
				}
			}
		}
	}
	return false
}

// codexTestHistory is the history every scenario starts from: 200 threads of
// 30 items in the repository's worktrees, in another repository and found by
// their commands, 40 found by their remote address, and the threads whose
// records cannot all be read.
func codexTestHistory(d *codexTestDatabases) {
	var threads, items strings.Builder
	for index := 0; index < 200; index++ {
		id := fmt.Sprintf("t-%03d", index)
		start, folder := "/work/app", "/work/app"
		switch index % 4 {
		case 1:
			start, folder = "/work/app-feature/pkg", "/work/app-feature"
		case 2:
			start = "/home/dev"
		case 3:
			start, folder = "/work/other", "/work/other"
		}
		threads.WriteString(threadRow(id, start, nil, "paginated"))
		d.items(&items, id, folder, 30)
	}
	for index := 0; index < 40; index++ {
		id := fmt.Sprintf("o-%03d", index)
		threads.WriteString(threadRow(id, "/gone/app-old", "git@example.test:team/app.git", "paginated"))
		d.items(&items, id, "/tmp", 10)
	}
	threads.WriteString(threadRow("x'; DROP TABLE threads; --", "/work/app", nil, "paginated"))
	threads.WriteString(threadRow("x.found-by-command", "/elsewhere", nil, "paginated"))
	items.WriteString(d.upsert("x.found-by-command", "t1", "c1", 2000, 2000, 2100, commandBody("/work/app", "")))
	threads.WriteString(threadRow("x.elsewhere", "/elsewhere", nil, "paginated"))
	items.WriteString(d.upsert("x.elsewhere", "t1", "c1", 2000, 2000, 2100, commandBody("/elsewhere", "")))
	threads.WriteString(threadRow("legacy-1", "/work/app", nil, "legacy"))
	threads.WriteString(threadRow("lead", "/work/app", nil, "paginated"))
	threads.WriteString(threadRow("worker", "/elsewhere", "git@example.test:team/app.git", "paginated"))
	threads.WriteString("INSERT INTO thread_spawn_edges VALUES ('lead', 'worker', 'closed');\n")
	items.WriteString(d.upsert("lead", "t1", "u1", 1000, nil, nil, messageBody("userMessage")))
	items.WriteString(d.upsert("lead", "t1", "s1", 1100, nil, nil, spawnBody("lead", "worker")))
	items.WriteString(d.upsert("worker", "t1", "u1", 1200, nil, nil, messageBody("userMessage")))
	threads.WriteString(threadRow("next-1", "/home/dev", nil, "paginated"))
	d.items(&items, "next-1", "/work/app-next", 12)
	// An item cxt cannot decode, in a thread of the repository.
	d.next["t-000"]++
	fmt.Fprintf(&items, "INSERT INTO thread_items VALUES ('t-000', 'turn-x', 'bad', %d, 'soon', json_object('type','commandExecution','cwd','/work/app'), 'commandExecution', %d, NULL, NULL);\n", d.next["t-000"], d.next["t-000"])
	d.write(d.state, "BEGIN;\n"+threads.String()+"COMMIT;")
	d.write(d.history, "BEGIN;\n"+items.String()+"COMMIT;")
}

// After a first read, a run reads from the databases only what changed, and
// gives what the reader without a cache gives.
func TestCodexRecordsWithCacheReadOnlyWhatChanged(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	scope := testScope

	first, counted := readers.read("first read", scope)
	if counted.statements["everything"] != 1 || counted.statements["items"] != 2 || len(first.Sessions) < 190 {
		t.Fatalf("first read: %s, %d sessions", counted, len(first.Sessions))
	}
	if len(first.Unread) != 4 {
		t.Fatalf("what could not be read: %+v", first.Unread)
	}

	// (a) Nothing changed: nothing is read.
	if _, counted := readers.read("(a) nothing changed", scope); counted.total() != 0 {
		t.Fatalf("(a): %s", counted)
	}
	// The history database changed, but no thread did: only the signals.
	d.write(d.history, "INSERT INTO thread_history_projection_state VALUES ('t-001', 10, 10);")
	if _, counted := readers.read("(a') a write that changed no thread", scope); counted.total() != 1 || counted.statements["signals"] != 1 {
		t.Fatalf("(a'): %s", counted)
	}

	// (b) One new item in one thread: that item.
	d.write(d.history, d.upsert("t-000", "turn-9", "item-new", 90000, nil, nil, messageBody("agentMessage")))
	got, counted := readers.read("(b) one new item", scope)
	if counted.total() != 2 || counted.statements["items"] != 1 || counted.itemRows() != 1 {
		t.Fatalf("(b): %s", counted)
	}
	if items := sessionItems(t, got, "t-000"); items[len(items)-1].ID != "turn-9/item-new" {
		t.Fatalf("(b): the new item is not last: %+v", items[len(items)-1])
	}

	// (c) One item updated: a command that had started ends with its output.
	d.write(d.history, d.upsert("t-004", "turn-9", "running", 95000, 95000, nil, map[string]any{"type": "commandExecution", "cwd": "/work/app", "status": "inProgress"}))
	readers.read("(c0) a command starts", scope)
	d.write(d.history, d.upsert("t-004", "turn-9", "running", 95000, 95000, 96000, commandBody("/work/app", "[main 1234abc] the change")))
	got, counted = readers.read("(c) one updated item", scope)
	if counted.total() != 2 || counted.itemRows() != 1 || !hasToken(sessionItems(t, got, "t-004"), "1234abc") {
		t.Fatalf("(c): %s", counted)
	}

	// (d) A worktree is added: nothing is read when no thread worked in it,
	// and only the threads that did when one did.
	withEmpty := domain.SessionRecordScope{Folders: append(append([]string{}, scope.Folders...), "/work/app-empty"), Origin: scope.Origin}
	if _, counted := readers.read("(d) a worktree no thread worked in", withEmpty); counted.total() != 0 {
		t.Fatalf("(d): %s", counted)
	}
	withNext := domain.SessionRecordScope{Folders: append(append([]string{}, scope.Folders...), "/work/app-next"), Origin: scope.Origin}
	got, counted = readers.read("(d) a worktree a thread's commands ran in", withNext)
	if counted.total() != 1 || counted.itemRows() != 12 || len(sessionItems(t, got, "next-1")) != 12 {
		t.Fatalf("(d): %s", counted)
	}
	// It is removed again, and added again: nothing more is read.
	if _, counted := readers.read("(d) the worktree removed", scope); counted.total() != 0 {
		t.Fatalf("(d) removed: %s", counted)
	}
	if _, counted := readers.read("(d) the worktree added again", withNext); counted.total() != 0 {
		t.Fatalf("(d) added again: %s", counted)
	}

	// (e) A thread of another repository runs a command in this one: the
	// folder of that one row, then the thread's items.
	d.write(d.history, d.upsert("t-003", "turn-9", "here", 97000, 97000, 97100, commandBody("/work/app", "")))
	got, counted = readers.read("(e) a thread elsewhere runs a command here", scope)
	if counted.total() != 3 || counted.rows["folders"] != 1 || counted.itemRows() != 31 || len(sessionItems(t, got, "t-003")) != 31 {
		t.Fatalf("(e): %s", counted)
	}
	// A new thread starts in the repository: the thread list and its names,
	// and its items.
	d.write(d.state, threadRow("t-new", "/work/app-feature", nil, "paginated"))
	var script strings.Builder
	d.items(&script, "t-new", "/work/app-feature", 7)
	d.write(d.history, script.String())
	if _, counted := readers.read("(e) a new thread in the repository", scope); counted.total() != 5 || counted.statements["threads"] != 1 || counted.statements["names"] != 1 || counted.itemRows() != 7 {
		t.Fatalf("(e) new thread: %s", counted)
	}
	// A thread whose identifier cannot be queried runs a command here: it is
	// reported, found by the bytes of its identifier, and nothing more. The
	// new thread, written last and above every other thread, is read again
	// once, as it could have been written back under its row numbers; then
	// a row of another thread is kept above it, and it is not.
	d.write(d.history, d.upsert("x.elsewhere", "t2", "c2", 3000, 3000, 3100, commandBody("/work/app", "")))
	got, counted = readers.read("(e) an identifier that cannot be queried", scope)
	if counted.total() != 3 || counted.rows["folders"] != 1 || counted.itemRows() != 7 || len(got.Unread) != len(first.Unread)+1 {
		t.Fatalf("(e) unsafe identifier: %s, unread %+v", counted, got.Unread)
	}
	d.write(d.history, "INSERT INTO thread_history_projection_state VALUES ('t-002', 10, 10);")
	if _, counted := readers.read("(a') again, the thread written last is no longer", scope); counted.total() != 1 {
		t.Fatalf("(a') again: %s", counted)
	}

	// A thread whose rows Codex wrote anew with the same ordinals and other
	// content, while rows of other threads were above it, is read whole: its
	// rows have new numbers.
	d.next["t-008"] = 0
	script.Reset()
	script.WriteString("BEGIN;\nDELETE FROM thread_items WHERE thread_id = 't-008';\n")
	d.items(&script, "t-008", "/work/app", 29)
	script.WriteString(d.upsert("t-008", "turn-4", "item-29", 12900, 12905, 12960, commandBody("/work/app", "[main 7654fed] rewritten")))
	script.WriteString("COMMIT;")
	d.write(d.history, script.String())
	got, counted = readers.read("a thread written anew", scope)
	if counted.itemRows() != 30 || !hasToken(sessionItems(t, got, "t-008"), "7654fed") {
		t.Fatalf("rewritten thread: %s", counted)
	}
	// An item deleted is noticed too: that thread is read whole, and so is
	// the thread written anew, which is now the one written last.
	d.write(d.history, "DELETE FROM thread_items WHERE thread_id = 't-012' AND item_id = 'item-3';")
	if _, counted := readers.read("an item deleted", scope); counted.itemRows() != 29+30 {
		t.Fatalf("deleted item: %s", counted)
	}

	// A thread that is gone leaves the entry.
	threadsBefore := len(readers.entry(scope).Entries)
	d.write(d.state, "DELETE FROM threads WHERE id = 't-016';")
	if _, counted := readers.read("a thread removed from the list", scope); counted.itemRows() != 0 || len(readers.entry(scope).Entries) != threadsBefore-1 {
		t.Fatalf("removed thread: %s, entries %d of %d", counted, len(readers.entry(scope).Entries), threadsBefore)
	}

	// A migration, even one that only rewrites rows, reads everything again.
	d.write(d.history, "INSERT INTO _sqlx_migrations (version, description, success, checksum, execution_time) VALUES (10, 'rows rewritten', 1, X'00', 1);")
	if _, counted := readers.read("a migration that only rewrote rows", scope); counted.statements["everything"] != 1 {
		t.Fatalf("data migration: %s", counted)
	}
	d.write(d.history, "CREATE INDEX idx_synthetic ON thread_items(created_at_ms);")
	if _, counted := readers.read("a migration that added an index", scope); counted.statements["everything"] != 1 {
		t.Fatalf("schema migration: %s", counted)
	}
	if _, counted := readers.read("(a) nothing changed since", scope); counted.total() != 0 {
		t.Fatalf("after the migration: %s", counted)
	}
	if entries, err := filepath.Glob(filepath.Join(readers.cache, codexRecordFiles)); err != nil || len(entries) != 1 {
		t.Fatalf("cache files: %v %v", entries, err)
	}
}

// An older Codex writes items without an update ordinal. It may complete a
// command in place, which no signal shows: in a thread with such rows, the
// rows that may still be completed are read again whenever the history
// database changed, and no other row is.
func TestCodexRecordsWithCacheReadAgainWhatAnOlderCodexMayComplete(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	d.write(d.state, threadRow("old-writer", "/work/app", nil, "paginated"))
	d.write(d.history, "INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, created_at_ms, item_json, item_type) VALUES"+
		" ('old-writer', 't1', 'u1', 1, 1000, json_object('type','userMessage'), 'userMessage'),"+
		" ('old-writer', 't1', 'c1', 2, 1100, json_object('type','commandExecution','cwd','/work/app','status','inProgress'), 'commandExecution'),"+
		" ('old-writer', 't1', 'c2', 3, 1200, json_object('type','commandExecution','cwd','/work/app','status','completed','durationMs',5), 'commandExecution');")
	// Another thread is written after it, so that the older writer's thread
	// is not the one written last, which is read whole at every change.
	d.write(d.history, d.upsert("t-000", "turn-9", "after", 90000, nil, nil, messageBody("agentMessage")))
	readers := d.readers()
	readers.read("first read", testScope)
	if _, counted := readers.read("nothing changed", testScope); counted.total() != 0 {
		t.Fatalf("nothing changed: %s", counted)
	}
	d.write(d.history, "UPDATE thread_items SET item_json = json_object('type','commandExecution','cwd','/work/app','status','completed','durationMs',50,'aggregatedOutput','[main 5555aaa] old writer') WHERE thread_id = 'old-writer' AND item_id = 'c1';")
	got, counted := readers.read("an older Codex completes a command in place", testScope)
	if counted.total() != 2 || counted.itemRows() != 1 || !hasToken(sessionItems(t, got, "old-writer"), "5555aaa") {
		t.Fatalf("completed in place: %s", counted)
	}
	// Completed, it is not read again.
	d.write(d.history, "INSERT INTO thread_history_projection_state VALUES ('t-001', 10, 10);")
	if _, counted := readers.read("the history database changes again", testScope); counted.total() != 1 {
		t.Fatalf("changed again: %s", counted)
	}
}

// While Codex writes, its newest rows are only in the write-ahead log. The
// cache reads them, and keeps what it read even when Codex wrote during the
// read: every statement read one state of the database, and the next run
// looks at what changed since the run began.
func TestCodexRecordsWithCacheReadWhileCodexWrites(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.read("first read", testScope)

	writer := d.writer()
	defer writer.close()
	commit := writer.commit
	commit(d.upsert("t-000", "turn-9", "logged", 90000, nil, nil, messageBody("agentMessage")))
	if info, err := os.Stat(d.history + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("the item is not in the write-ahead log: %v", err)
	}
	// SQLite keeps reader marks in the writer's shared-memory file: the
	// directory is compared without it here.
	readWithWriter := func(step string) *codexCounter {
		t.Helper()
		readers.counter.reset()
		got, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		counted := &codexCounter{statements: readers.counter.statements, rows: readers.counter.rows}
		want, err := NewCodexRecords(d.home, testNormalize).ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		sameCodexBatch(t, step, got, want)
		t.Logf("%-58s %s", step+":", counted)
		return counted
	}
	if counted := readWithWriter("an item only in the write-ahead log"); counted.itemRows() != 1 {
		t.Fatalf("logged item: %s", counted)
	}
	// Codex writes into another thread while the cache reads: after the
	// signals, before the items. That run reads the state it began with.
	readers.counter.after = func(query string) {
		if strings.HasPrefix(query, "SELECT 'signal'") {
			commit(d.upsert("t-001", "turn-9", "during", 91000, nil, nil, messageBody("agentMessage")))
		}
	}
	commit(d.upsert("t-000", "turn-9", "logged-2", 90100, nil, nil, messageBody("agentMessage")))
	readers.counter.reset()
	if _, err := readers.cached.ReadSessionRecords(context.Background(), testScope); err != nil {
		t.Fatal(err)
	}
	readers.counter.after = nil
	if entry := readers.entry(testScope); entry.Entries["t-000"].Signal.Count != 33 {
		t.Fatalf("the run during a write was not kept: t-000 has %d rows", entry.Entries["t-000"].Signal.Count)
	}
	// The next run sees what was written during the last.
	if counted := readWithWriter("what was written during the last run"); counted.itemRows() != 1 {
		t.Fatalf("written during the last run: %s", counted)
	}
}

// A database read as immutable takes no lock. When its file changed while
// such a statement ran, what the run read is not kept, and the next run reads
// from the entry kept before.
func TestCodexRecordsWithCacheKeepNothingReadAsImmutableWhileItChanged(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.read("first read", testScope)
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(d.history + "-wal"); err == nil && info.Size() != 0 {
		t.Fatalf("the history database has a write-ahead log of %d bytes", info.Size())
	}
	d.write(d.history, d.upsert("t-000", "turn-9", "first", 90000, nil, nil, messageBody("agentMessage")))
	readers.counter.during = func(query string) {
		if strings.HasPrefix(query, "SELECT 'signal'") {
			readers.counter.during = nil
			d.write(d.history, d.upsert("t-001", "turn-9", "during", 91000, nil, nil, messageBody("agentMessage")))
		}
	}
	if _, err := readers.cached.ReadSessionRecords(context.Background(), testScope); err != nil {
		t.Fatal(err)
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, kept) {
		t.Fatalf("a read of a database that changed under it was kept: %v", err)
	}
	if _, counted := readers.read("the run after", testScope); counted.itemRows() != 2 {
		t.Fatalf("the run after: %s", counted)
	}
}

// A database that changes after a statement read it as immutable, rather
// than while it did, does not keep what the run read from being kept: that
// statement read one state of it. A first read while Codex is idle is kept
// when Codex starts and writes its thread list while the history is read.
func TestCodexRecordsWithCacheKeepAReadOfADatabaseThatChangedAfterItsStatement(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	for _, database := range []string{d.state, d.history} {
		if info, err := os.Stat(database + "-wal"); err == nil && info.Size() != 0 {
			t.Fatalf("%s has a write-ahead log of %d bytes", database, info.Size())
		}
	}
	readers.counter.after = func(query string) {
		if strings.HasPrefix(query, "SELECT 'row'") {
			readers.counter.after = nil
			d.write(d.state, "UPDATE threads SET created_at_ms = 2000 WHERE id = 't-001';")
		}
	}
	readers.counter.reset()
	if _, err := readers.cached.ReadSessionRecords(context.Background(), testScope); err != nil {
		t.Fatal(err)
	}
	if readers.counter.statements["everything"] != 1 {
		t.Fatalf("first read: %s", readers.counter)
	}
	got, counted := readers.read("the run after", testScope)
	if counted.statements["everything"] != 0 || counted.statements["threads"] != 1 || counted.statements["signals"] != 1 || counted.itemRows() != 0 {
		t.Fatalf("the first read was not kept: %s", counted)
	}
	for _, session := range got.Sessions {
		if session.ID == "t-001" && session.StartedMs != 2000 {
			t.Fatalf("the thread list written during the first read was not read: %+v", session)
		}
	}
}

// Whether a statement read a database as immutable is what the program that
// opened it decided, not what the write-ahead log looked like a moment
// before. Here Codex empties its log just before the statement opens the
// database, so that it opens it as immutable, and writes the file while the
// statement runs: the run is not kept.
func TestCodexRecordsWithCacheTellAnImmutableReadByHowItWasOpened(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.read("first read", testScope)
	writer := d.writer()
	defer writer.close()
	writer.commit(d.upsert("t-000", "turn-9", "logged", 90000, nil, nil, messageBody("agentMessage")))
	if sqliteOpensImmutable(d.history) {
		t.Fatal("the item is not in the write-ahead log")
	}
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opened := false
	readers.counter.fail = func(query string) error {
		if strings.HasPrefix(query, "SELECT 'signal'") {
			writer.commit("PRAGMA wal_checkpoint(TRUNCATE);")
			opened = sqliteOpensImmutable(d.history)
		}
		return nil
	}
	readers.counter.during = func(query string) {
		if strings.HasPrefix(query, "SELECT 'signal'") {
			writer.commit(d.upsert("t-001", "turn-9", "during", 91000, nil, nil, messageBody("agentMessage")) + "PRAGMA wal_checkpoint(TRUNCATE);")
		}
	}
	readers.counter.reset()
	if _, err := readers.cached.ReadSessionRecords(context.Background(), testScope); err != nil {
		t.Fatal(err)
	}
	readers.counter.fail, readers.counter.during = nil, nil
	if !opened {
		t.Fatal("the statement did not open the database as immutable")
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, kept) {
		t.Fatalf("a statement opened the history as immutable while it changed, and the run was kept: %v", err)
	}
	if _, counted := readers.read("the run after", testScope); counted.itemRows() != 2 {
		t.Fatalf("the run after: %s", counted)
	}
}

// Whenever the cache cannot vouch for what it read, it gives what the reader
// without a cache gives, and leaves its entry as it was. What that reader
// said is said again while nothing changes, unless a statement of it failed;
// the next run that finds a change goes on from the entry kept before.
func TestCodexRecordsWithCacheGiveWayWhenUnsure(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.read("first read", testScope)
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := func(step string) {
		t.Helper()
		if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, kept) {
			t.Fatalf("%s: the entry was replaced: %v", step, err)
		}
	}

	// A statement of the cache fails, other than on a lock: the reader
	// without a cache answers.
	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	readers.counter.fail = func(query string) error {
		if strings.HasPrefix(query, "WITH") {
			return errors.New("sqlite3: Error: in prepare, no such column: updated_at_ordinal")
		}
		return nil
	}
	_, counted := readers.read("a statement of the cache fails", testScope)
	if counted.statements["full items"] == 0 {
		t.Fatalf("the reader without a cache did not answer: %s", counted)
	}
	unchanged("a statement failed")
	readers.counter.fail = nil
	if _, counted := readers.read("the next run, nothing changed", testScope); counted.total() != 0 {
		t.Fatalf("what the reader without a cache said was not said again: %s", counted)
	}
	d.write(d.history, d.upsert("t-004", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if _, counted := readers.read("the next run that finds a change", testScope); counted.itemRows() != 2 {
		t.Fatalf("the next run did not read from the entry kept: %s", counted)
	}

	// A folder that is not text fails the reader without a cache; the cache
	// says the same.
	kept, _ = os.ReadFile(path)
	d.write(d.history, d.upsert("t-001", "turn-0", "item-2", 10200, 10205, 10260, map[string]any{"type": "commandExecution", "cwd": 7, "status": "completed"}))
	got, _ := readers.read("a folder that is not text", testScope)
	if len(got.Unread) != 1 || !strings.Contains(got.Unread[0].Reason, "thread database could not be read") {
		t.Fatalf("a folder that is not text: %+v", got.Unread)
	}
	unchanged("a folder that is not text")
	if _, counted := readers.read("the run after a statement failed", testScope); counted.statements["distinct"] == 0 {
		t.Fatalf("what the reader without a cache said when a statement failed was kept: %s", counted)
	}

	// Without the sqlite3 program, both say so.
	kept, _ = os.ReadFile(path)
	readers.counter.fail = func(string) error { return errSQLiteMissing }
	cached, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
	readers.counter.fail = nil
	if err != nil || len(cached.Unread) != 1 || cached.Unread[0].Reason != codexMissingSQLite || cached.Unread[0].Source != d.state {
		t.Fatalf("without sqlite3: %+v %v", cached.Unread, err)
	}
	unchanged("without sqlite3")

	// A cancelled read is an error, and nothing is kept.
	ctx, cancel := context.WithCancel(context.Background())
	readers.counter.fail = func(string) error { cancel(); return ctx.Err() }
	if _, err := readers.cached.ReadSessionRecords(ctx, testScope); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	readers.counter.fail = nil
	unchanged("cancelled")
}

// The statements of the cache name the row numbers and update ordinals of
// thread_items, which the reader without a cache does not need: on a table
// without row numbers they cannot run, and the cache gives way to that
// reader at every run. What it said is kept, as the cache before this one
// kept it, and said again while neither a database file nor the scope
// changes; a run after a change tries the statements of the cache again.
// An answer in which a statement failed, or read while a database changed,
// is not kept. Once the cache can read the history again, the answer kept
// is gone.
func TestCodexRecordsWithCacheRememberWhatItGaveWayTo(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	layout := func(rowNumbers string) string {
		return `BEGIN;
CREATE TABLE thread_items_new (
    thread_id TEXT NOT NULL, turn_id TEXT NOT NULL, item_id TEXT NOT NULL, rollout_ordinal INTEGER NOT NULL, created_at_ms INTEGER NOT NULL,
    item_json TEXT NOT NULL, item_type TEXT NOT NULL DEFAULT '', updated_at_ordinal INTEGER NOT NULL DEFAULT 0, started_at_ms INTEGER, completed_at_ms INTEGER,
    PRIMARY KEY (thread_id, turn_id, item_id))` + rowNumbers + `;
INSERT INTO thread_items_new SELECT thread_id, turn_id, item_id, rollout_ordinal, created_at_ms, item_json, item_type, updated_at_ordinal, started_at_ms, completed_at_ms FROM thread_items;
DROP TABLE thread_items;
ALTER TABLE thread_items_new RENAME TO thread_items;
CREATE UNIQUE INDEX idx_thread_items_page ON thread_items(thread_id, rollout_ordinal);
CREATE INDEX idx_thread_items_updated_page ON thread_items(thread_id, updated_at_ordinal);
COMMIT;`
	}
	d.write(d.history, layout(" WITHOUT ROWID"))
	readers := d.readers()
	answer := cacheFile(readers.cache, codexAnswerKind, codexCacheKey(d.home, testScope))
	gaveWay := func(counted *codexCounter) bool { return counted.statements["full items"] > 0 }
	files := func(step string, want int) {
		t.Helper()
		if found, err := filepath.Glob(filepath.Join(readers.cache, codexRecordFiles)); err != nil || len(found) != want {
			t.Fatalf("%s: cache files %v %v, want %d", step, found, err, want)
		}
	}
	withNext := domain.SessionRecordScope{Folders: append(append([]string{}, testScope.Folders...), "/work/app-next"), Origin: testScope.Origin}

	if _, counted := readers.read("first read", testScope); !gaveWay(counted) {
		t.Fatalf("first read: the cache did not give way: %s", counted)
	}
	files("first read", 1)
	if _, counted := readers.read("nothing changed", testScope); counted.total() != 0 {
		t.Fatalf("nothing changed: %s", counted)
	}
	// Another scope, the same files: read again, and kept in place of the
	// answer for the scope before.
	if _, counted := readers.read("another scope", withNext); !gaveWay(counted) {
		t.Fatalf("another scope: %s", counted)
	}
	if _, counted := readers.read("that scope again", withNext); counted.total() != 0 {
		t.Fatalf("that scope again: %s", counted)
	}
	files("another scope", 1)
	// A change: the statements of the cache are tried again.
	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if _, counted := readers.read("one new item", withNext); counted.statements["everything"] != 1 || !gaveWay(counted) {
		t.Fatalf("one new item: %s", counted)
	}
	if _, counted := readers.read("nothing changed since", withNext); counted.total() != 0 {
		t.Fatalf("nothing changed since: %s", counted)
	}

	// A statement of the reader without a cache fails: what it said is not
	// kept.
	d.write(d.history, d.upsert("t-001", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	failing := errors.New("sqlite3: Runtime error near line 1: disk I/O error (10)")
	readers.counter.fail = func(query string) error {
		if codexStatementKind(query) == "full items" {
			return failing
		}
		return nil
	}
	got, err := readers.cached.ReadSessionRecords(context.Background(), withNext)
	readers.counter.fail = nil
	if err != nil || len(got.Unread) == 0 || !strings.Contains(got.Unread[len(got.Unread)-1].Reason, "disk I/O error") {
		t.Fatalf("a statement fails: %+v %v", got.Unread, err)
	}
	if _, counted := readers.read("the run after a statement failed", withNext); !gaveWay(counted) {
		t.Fatalf("the run after a statement failed: %s", counted)
	}
	// Codex writes while the reader without a cache reads: not kept.
	d.write(d.history, d.upsert("t-002", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	readers.counter.after = func(query string) {
		if codexStatementKind(query) == "full items" {
			readers.counter.after = nil
			d.write(d.history, d.upsert("t-004", "turn-9", "during", 91000, nil, nil, messageBody("agentMessage")))
		}
	}
	if _, err := readers.cached.ReadSessionRecords(context.Background(), withNext); err != nil {
		t.Fatal(err)
	}
	readers.counter.after = nil
	if _, counted := readers.read("the run after a write during the read", withNext); !gaveWay(counted) {
		t.Fatalf("the run after a write during the read: %s", counted)
	}
	if _, counted := readers.read("nothing changed since", withNext); counted.total() != 0 {
		t.Fatalf("nothing changed since: %s", counted)
	}

	// The history with row numbers again: the cache reads it, and the answer
	// kept is gone.
	d.write(d.history, layout(""))
	if _, counted := readers.read("the history with row numbers again", withNext); counted.statements["everything"] != 1 || gaveWay(counted) {
		t.Fatalf("the history with row numbers again: %s", counted)
	}
	if _, err := os.Stat(answer); !os.IsNotExist(err) {
		t.Fatalf("the answer kept is still there: %v", err)
	}
	files("the history with row numbers again", 1)
	if _, counted := readers.read("nothing changed", withNext); counted.total() != 0 {
		t.Fatalf("nothing changed: %s", counted)
	}
	d.write(d.history, d.upsert("t-000", "turn-9", "newer", 90000, nil, nil, messageBody("agentMessage")))
	if _, counted := readers.read("one new item", withNext); counted.itemRows() != 1 {
		t.Fatalf("one new item: %s", counted)
	}
}

// A database another program keeps locked, as Codex does while it closes its
// last connection, is waited for by every statement. A statement that still
// finds it locked is run once more, and when that fails too the run says so
// as the reader without a cache says a failed statement, instead of reading
// every thread again while the database is busy; the next run continues from
// the entry kept.
func TestCodexRecordsWithCacheReportADatabaseKeptLockedWithoutReadingEverything(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.read("first read", testScope)
	locked := errors.New("sqlite3: Error: in prepare, database is locked (5)")

	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	failures := 0
	readers.counter.fail = func(query string) error {
		if strings.HasPrefix(query, "SELECT 'signal'") && failures == 0 {
			failures++
			return locked
		}
		return nil
	}
	if _, counted := readers.read("locked once", testScope); counted.statements["signals"] != 2 || counted.itemRows() != 1 || counted.statements["full items"] != 0 {
		t.Fatalf("locked once: %s", counted)
	}

	d.write(d.history, d.upsert("t-000", "turn-9", "new-2", 90100, nil, nil, messageBody("agentMessage")))
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	readers.counter.fail = func(query string) error {
		if strings.HasPrefix(query, "SELECT 'signal'") {
			return locked
		}
		return nil
	}
	readers.counter.reset()
	got, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
	readers.counter.fail = nil
	want := []domain.UnreadSessionRecord{{Provider: domain.ProviderCodex, Source: d.history, Reason: codexLockedReason + locked.Error()}}
	if err != nil || !reflect.DeepEqual(got.Unread, want) || len(got.Sessions) != 0 {
		t.Fatalf("locked twice: %+v %v", got, err)
	}
	counted := readers.counter
	if counted.statements["signals"] != 2 || counted.statements["items"] != 0 || counted.statements["everything"] != 0 || counted.statements["full items"] != 0 || counted.statements["distinct"] != 0 {
		t.Fatalf("locked twice, more was read: %s", counted)
	}
	plain, err := (&CodexRecords{home: d.home, normalize: testNormalize, rows: func(ctx context.Context, database, query string, row func(json.RawMessage) error) error {
		if strings.HasPrefix(query, "SELECT DISTINCT thread_id,") {
			return locked
		}
		return sqliteProgramRows(ctx, database, query, row)
	}}).ReadSessionRecords(context.Background(), testScope)
	if err != nil || !reflect.DeepEqual(plain.Unread, want) {
		t.Fatalf("the reader without a cache says otherwise: %+v %v", plain.Unread, err)
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, kept) {
		t.Fatalf("the entry was replaced: %v", err)
	}
	if _, counted := readers.read("the next run", testScope); counted.itemRows() != 1 || counted.statements["everything"] != 0 {
		t.Fatalf("the next run did not continue from the entry kept: %s", counted)
	}
}

// A database another program keeps locked for longer than a statement waits
// is said to be locked by every reader: it is not taken for a database laid
// out another way, which would ask for a newer cxt, and the databases are not
// described, which would wait for the same lock again.
func TestCodexReadersSayADatabaseKeptLockedIsLocked(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	locked := errors.New("sqlite3: Error: in prepare, database is locked (5)")
	described := 0
	rows := func(ctx context.Context, database, query string, row func(json.RawMessage) error) error {
		if database != d.history {
			return sqliteProgramRows(ctx, database, query, row)
		}
		if strings.Contains(query, "pragma_table_info") {
			described++
		}
		return locked
	}
	reason := codexLockedReason + locked.Error()
	want := []domain.UnreadSessionRecord{{Provider: domain.ProviderCodex, Source: d.history, Reason: reason}}

	plain, err := (&CodexRecords{home: d.home, normalize: testNormalize, rows: rows}).ReadSessionRecords(context.Background(), testScope)
	if err != nil || !reflect.DeepEqual(plain.Unread, want) {
		t.Fatalf("the reader without a cache: %+v %v", plain.Unread, err)
	}
	cached, err := (&CodexRecords{home: d.home, normalize: testNormalize, rows: rows}).WithCache(t.TempDir()).ReadSessionRecords(context.Background(), testScope)
	if err != nil || !reflect.DeepEqual(cached.Unread, want) {
		t.Fatalf("the reader with a cache: %+v %v", cached.Unread, err)
	}
	_, err = (&CodexContent{home: d.home, rows: rows, partBytes: domain.SessionPartBytes}).ReadSessionParts(context.Background(), t.TempDir(), domain.SessionRecordRanges{Provider: domain.ProviderCodex, ID: "t-000"}, []string{"turn-0/item-0"}, domain.SessionPartResume{})
	if err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("the conversation reader: %v", err)
	}
	if differences := CodexLayoutDifferences(context.Background(), d.home, rows); len(differences) != 0 {
		t.Fatalf("a locked database is taken for one laid out another way: %v", differences)
	}
	if described != 1 {
		t.Fatalf("the locked database was described %d times; once, by the layout check itself", described)
	}
}

// Codex may delete a thread's rows and write them back at the same ordinals,
// as it does when it projects a thread again from its rollout. The rows of
// the thread written last then get their row numbers back and give the
// signal they gave, whatever they hold now: that thread is read again,
// whether or not another thread wrote after it, until it is read while a row
// of another thread is above its first row.
func TestCodexRecordsWithCacheReadAgainAThreadWrittenBackUnderItsRowNumbers(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	d.write(d.state, threadRow("t-last", "/work/app", nil, "paginated")+threadRow("o-last", "/work/other", nil, "paginated"))
	readers := d.readers()
	readers.read("first read", testScope)
	rows := func(thread, message, output, folder string) string {
		return "INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, started_at_ms, completed_at_ms, item_type, item_json) VALUES\n" +
			fmt.Sprintf("(%s, 'turn-0', 'u1', 1, 1, 1000, NULL, NULL, 'userMessage', json_object('type', 'userMessage')),\n", sqlQuote(thread)) +
			fmt.Sprintf("(%s, 'turn-0', 'c1', 2, 3, 1100, 1100, 1200, 'commandExecution', json_object('type', 'commandExecution', 'cwd', %s, 'aggregatedOutput', %s, 'durationMs', 100)),\n", sqlQuote(thread), sqlQuote(folder), sqlQuote(output)) +
			fmt.Sprintf("(%s, 'turn-0', %s, 4, 4, 1300, NULL, NULL, 'agentMessage', json_object('type', 'agentMessage'));\n", sqlQuote(thread), sqlQuote(message))
	}
	writtenBack := func(thread, message, output, folder string) string {
		return "BEGIN;\nDELETE FROM thread_items WHERE thread_id = " + sqlQuote(thread) + ";\n" + rows(thread, message, output, folder) + "COMMIT;"
	}
	numbers := func(thread string) string {
		out, err := exec.Command("sqlite3", d.history, "SELECT group_concat(rowid) FROM thread_items WHERE thread_id = "+sqlQuote(thread)).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}

	d.write(d.history, rows("t-last", "a1", "[main abc1234] first", "/work/app"))
	readers.read("the thread written last", testScope)
	written := numbers("t-last")
	d.write(d.history, writtenBack("t-last", "a1", "[main def5678] projected again", "/work/app"))
	if numbers("t-last") != written {
		t.Fatalf("the rows were written back under other numbers: %s, then %s", written, numbers("t-last"))
	}
	got, counted := readers.read("written back under its row numbers", testScope)
	if counted.total() != 2 || counted.itemRows() != 3 || !hasToken(sessionItems(t, got, "t-last"), "def5678") {
		t.Fatalf("written back: %s", counted)
	}

	// Another item at an ordinal, and another thread writes after it.
	d.write(d.history, writtenBack("t-last", "a1-renamed", "[main def5678] projected again", "/work/app"))
	d.write(d.history, d.upsert("t-000", "turn-9", "after", 90000, nil, nil, messageBody("agentMessage")))
	got, counted = readers.read("written back, then another thread writes", testScope)
	if items := sessionItems(t, got, "t-last"); counted.itemRows() != 3+1 || items[len(items)-1].ID != "turn-0/a1-renamed" {
		t.Fatalf("written back, then another thread: %s", counted)
	}
	// A row of t-000 is kept above it now: it is not read again.
	d.write(d.history, "INSERT INTO thread_history_projection_state VALUES ('t-001', 10, 10);")
	if _, counted := readers.read("a row of another thread kept above it", testScope); counted.total() != 1 {
		t.Fatalf("read again: %s", counted)
	}

	// A thread outside the scope, written last, is written back with its
	// command in the repository: it is read into the scope.
	d.write(d.history, rows("o-last", "a1", "", "/work/other"))
	if _, counted := readers.read("a thread outside the scope written last", testScope); counted.rows["folders"] != 3 || counted.itemRows() != 0 {
		t.Fatalf("outside: %s", counted)
	}
	d.write(d.history, writtenBack("o-last", "a1", "[main 0123abc] here now", "/work/app"))
	got, counted = readers.read("written back with its command here", testScope)
	if counted.rows["folders"] != 3 || counted.itemRows() != 3 || !hasToken(sessionItems(t, got, "o-last"), "0123abc") {
		t.Fatalf("written back here: %s", counted)
	}
}

// Codex may write a thread back under its row numbers while a run reads, and
// another thread may write after it before the run reads that one. The
// thread above an entry is taken only from a state of the database that held
// the entry's rows, so the thread written back is read again at the next run,
// whichever statements the writes came between.
func TestCodexRecordsWithCacheReadAgainAThreadWrittenBackWhileARunReads(t *testing.T) {
	rows := func(thread, folder, output, message string) string {
		return "INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, started_at_ms, completed_at_ms, item_type, item_json) VALUES\n" +
			fmt.Sprintf("(%s, 'turn-0', 'u1', 1, 1, 1000, NULL, NULL, 'userMessage', json_object('type', 'userMessage')),\n", sqlQuote(thread)) +
			fmt.Sprintf("(%s, 'turn-0', 'c1', 2, 3, 1100, 1100, 1200, 'commandExecution', json_object('type', 'commandExecution', 'cwd', %s, 'aggregatedOutput', %s, 'durationMs', 100)),\n", sqlQuote(thread), sqlQuote(folder), sqlQuote(output)) +
			fmt.Sprintf("(%s, 'turn-0', %s, 4, 4, 1300, NULL, NULL, 'agentMessage', json_object('type', 'agentMessage'));\n", sqlQuote(thread), sqlQuote(message))
	}
	writtenBack := func(thread, folder, output, message string) string {
		return "BEGIN;\nDELETE FROM thread_items WHERE thread_id = " + sqlQuote(thread) + ";\n" + rows(thread, folder, output, message) + "COMMIT;"
	}
	numbers := func(d *codexTestDatabases, thread string) string {
		t.Helper()
		out, err := exec.Command("sqlite3", d.history, "SELECT group_concat(rowid) FROM thread_items WHERE thread_id = "+sqlQuote(thread)).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	run := func(t *testing.T, readers *codexTestReaders, during func(query string) bool) {
		t.Helper()
		fired := false
		readers.counter.reset()
		readers.counter.during = func(query string) {
			if during(query) {
				readers.counter.during, fired = nil, true
			}
		}
		if _, err := readers.cached.ReadSessionRecords(context.Background(), testScope); err != nil {
			t.Fatal(err)
		}
		readers.counter.during = nil
		if !fired {
			t.Fatalf("nothing was written during the run: %s", readers.counter)
		}
	}

	// Only the state database changed when the run began. While the run
	// reads the thread list, Codex writes back the thread written last, with
	// other content, and another thread writes a row above it.
	t.Run("before the signals", func(t *testing.T) {
		d := newCodexTestDatabases(t)
		codexTestHistory(d)
		d.write(d.state, threadRow("x-top", "/work/app", nil, "paginated"))
		d.write(d.history, rows("x-top", "/work/app", "[main abc1234] first", "a1"))
		readers := d.readers()
		readers.read("first read", testScope)
		written := numbers(d, "x-top")
		d.write(d.state, "UPDATE threads SET title = 'renamed' WHERE id = 't-001';")
		run(t, readers, func(query string) bool {
			if codexStatementKind(query) != "threads" {
				return false
			}
			d.write(d.history, writtenBack("x-top", "/work/app", "[main def5678] projected again", "a1-renamed"))
			d.write(d.history, d.upsert("t-004", "turn-9", "later", 91000, nil, nil, messageBody("agentMessage")))
			return true
		})
		if now := numbers(d, "x-top"); now != written {
			t.Fatalf("the rows were written back under other numbers: %s, then %s", written, now)
		}
		got, _ := readers.read("the run after", testScope)
		if items := sessionItems(t, got, "x-top"); !hasToken(items, "def5678") || items[len(items)-1].ID != "turn-0/a1-renamed" {
			t.Fatalf("the thread written back was not read again: %+v", items)
		}
		readers.read("nothing changed", testScope)
		d.write(d.history, "INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, item_type, item_json) VALUES ('x-top', 'turn-1', 'u2', 5, 5, 1400, 'userMessage', json_object('type', 'userMessage'));")
		readers.read("the thread written back gets an item", testScope)
		d.write(d.history, d.upsert("t-010", "turn-9", "later", 92000, nil, nil, messageBody("agentMessage")))
		readers.read("another thread gets an item", testScope)
	})

	// The history changed before the run, and the thread written last,
	// outside the scope, is read whole for its folders. While that statement
	// reads, Codex writes it back with a command in the repository, then a
	// thread whose rows the run reads next writes a row above it. Codex keeps
	// the history open, so that no statement reads it as immutable.
	t.Run("between two statements that read rows", func(t *testing.T) {
		d := newCodexTestDatabases(t)
		codexTestHistory(d)
		d.write(d.state, threadRow("x-far", "/work/other", nil, "paginated"))
		d.write(d.history, rows("x-far", "/work/other", "[main 1234567] there", "a1"))
		readers := d.readers()
		readers.read("first read", testScope)
		writer := d.writer()
		defer writer.close()
		// SQLite keeps reader marks in the writer's shared-memory file: the
		// directory is not compared while the writer keeps it.
		read := func(step string) domain.SessionRecordBatch {
			t.Helper()
			readers.counter.reset()
			got, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
			if err != nil {
				t.Fatal(err)
			}
			want, err := NewCodexRecords(d.home, testNormalize).ReadSessionRecords(context.Background(), testScope)
			if err != nil {
				t.Fatal(err)
			}
			sameCodexBatch(t, step, got, want)
			t.Logf("%-58s %s", step+":", readers.counter)
			return got
		}
		writer.commit(d.upsert("t-004", "turn-0", "item-1", 10100, nil, nil, messageBody("agentMessage")))
		written := numbers(d, "x-far")
		run(t, readers, func(query string) bool {
			if codexStatementKind(query) != "folders" {
				return false
			}
			writer.commit(writtenBack("x-far", "/work/app", "[main 7654321] here now", "a1"))
			writer.commit(d.upsert("t-004", "turn-9", "later", 91100, nil, nil, messageBody("agentMessage")))
			return true
		})
		if now := numbers(d, "x-far"); now != written {
			t.Fatalf("the rows were written back under other numbers: %s, then %s", written, now)
		}
		got := read("the run after")
		if !hasToken(sessionItems(t, got, "x-far"), "7654321") {
			t.Fatal("the thread written back into the repository was not read again")
		}
		read("nothing changed")
		writer.commit(d.upsert("t-008", "turn-9", "later", 93100, nil, nil, messageBody("agentMessage")))
		read("another thread gets an item")
	})

	// The thread above an entry loses its rows after the signals are read,
	// and the entry's thread, which changed, is written back under its row
	// numbers before its changed rows are read: the statement that reads
	// them tells that the thread above is gone, and the thread is read whole.
	t.Run("the thread above is gone", func(t *testing.T) {
		d := newCodexTestDatabases(t)
		codexTestHistory(d)
		d.write(d.state, threadRow("x-top", "/work/app", nil, "paginated"))
		d.write(d.history, rows("x-top", "/work/app", "[main abc1234] first", "a1"))
		readers := d.readers()
		readers.read("first read", testScope)
		d.write(d.state, threadRow("w-above", "/work/other", nil, "paginated"))
		d.write(d.history, d.upsert("w-above", "t1", "u1", 1000, nil, nil, messageBody("userMessage")))
		readers.read("another thread writes above it", testScope)
		written := numbers(d, "x-top")
		next := "INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, item_type, item_json) VALUES ('x-top', 'turn-1', 'u2', 5, 5, 1400, 'userMessage', json_object('type', 'userMessage'));\n"
		d.write(d.history, next)
		readers.counter.after = func(query string) {
			if codexStatementKind(query) == "signals" {
				readers.counter.after = nil
				d.write(d.history, "DELETE FROM thread_items WHERE thread_id = 'w-above';")
				d.write(d.history, "BEGIN;\nDELETE FROM thread_items WHERE thread_id = 'x-top';\n"+rows("x-top", "/work/app", "[main def5678] projected again", "a1-renamed")+next+"COMMIT;")
			}
		}
		readers.counter.reset()
		got, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
		readers.counter.after = nil
		if err != nil {
			t.Fatal(err)
		}
		// The rows kept get their numbers back; the new one is below the
		// number it had, which the thread above held.
		if now := numbers(d, "x-top"); !strings.HasPrefix(now, written+",") {
			t.Fatalf("the rows were written back under other numbers: %s, then %s", written, now)
		}
		if items := sessionItems(t, got, "x-top"); len(items) != 4 || !hasToken(items, "def5678") || items[2].ID != "turn-0/a1-renamed" {
			t.Fatalf("the rows read were merged with the rows kept: %s, %+v", readers.counter, items)
		}
		readers.read("the run after", testScope)
	})
}

// Rows of a thread that is not in the thread list (its items were written
// before its thread, or its thread was removed and its rows were not) belong
// to no session. Neither reader reads them, so one that cannot be read fails
// neither, before the first read with the cache or after it. Once the thread
// is listed, its rows are read, and both readers say the same of them.
func TestCodexRecordsReadNoRowOfAThreadNotInTheList(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	d.write(d.history, d.upsert("not-listed", "t1", "c1", 2000, 2000, 2100, map[string]any{"type": "commandExecution", "cwd": 7, "status": "completed"}))
	readers := d.readers()
	first, counted := readers.read("first read, with a folder that is not text", testScope)
	if len(first.Unread) != 4 || counted.statements["everything"] != 1 || counted.statements["full items"] != 0 {
		t.Fatalf("first read: %s, unread %+v", counted, first.Unread)
	}
	if _, counted := readers.read("nothing changed", testScope); counted.total() != 0 {
		t.Fatalf("the first read was not kept: %s", counted)
	}
	d.write(d.history, "INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, item_type, item_json) VALUES ('not-listed-2', 't1', 'c1', 1, 1, 1000, 'commandExecution', '{not json');")
	got, counted := readers.read("an item that is not JSON", testScope)
	if !reflect.DeepEqual(got.Unread, first.Unread) || counted.total() != 1 {
		t.Fatalf("not JSON: %s, unread %+v", counted, got.Unread)
	}
	d.write(d.state, threadRow("not-listed-2", "/work/app", nil, "paginated"))
	got, _ = readers.read("the thread listed", testScope)
	if len(got.Unread) != 1 || !strings.Contains(got.Unread[0].Reason, "thread database could not be read") {
		t.Fatalf("listed: %+v", got.Unread)
	}
}

// Rows of thousands of threads that are not in the thread list are left out
// of the statements by name. Neither reader fails for it, though such a
// statement is longer than an argument of a program may be (128 KiB on
// Linux): what they say is what they say without those rows.
func TestCodexRecordsReadThousandsOfThreadsNotInTheList(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	want, err := NewCodexRecords(d.home, testNormalize).ReadSessionRecords(context.Background(), testScope)
	if err != nil {
		t.Fatal(err)
	}
	var script strings.Builder
	script.WriteString("BEGIN;\nINSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, item_type, item_json) VALUES\n")
	const unlisted = 4000
	for index := 0; index < unlisted; index++ {
		if index > 0 {
			script.WriteString(",\n")
		}
		fmt.Fprintf(&script, "('%08x-0000-4000-8000-%012x', 't1', 'c1', 1, 1, 1000, 'commandExecution', json_object('type', 'commandExecution', 'cwd', '/work/app'))", index, index)
	}
	script.WriteString(";\nCOMMIT;")
	d.write(d.history, script.String())

	plain, err := NewCodexRecords(d.home, testNormalize).ReadSessionRecords(context.Background(), testScope)
	if err != nil {
		t.Fatal(err)
	}
	sameCodexBatch(t, fmt.Sprintf("the reader without a cache, with %d threads not in the list", unlisted), plain, want)
	readers := d.readers()
	got, counted := readers.read("first read", testScope)
	sameCodexBatch(t, "the reader with a cache", got, want)
	if counted.statements["everything"] != 1 || counted.statements["distinct"] != 0 {
		t.Fatalf("the cache did not read the history itself: %s", counted)
	}
	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if _, counted := readers.read("one new item", testScope); counted.itemRows() != 1 {
		t.Fatalf("one new item: %s", counted)
	}
}

// The sqlite3 program does not print every identifier as it is stored: it
// stops at a NUL, leaves out the backslash of a control character, and
// prints bytes that are not UTF-8 as other characters. Both readers know
// such a thread by the identifier printed, which may look like one that can
// be queried and find no row, or be that of another thread too. The reader
// without a cache lists such a thread, placed in the repository by its
// command, with no items, and the cache says the same: it gives way to that
// reader rather than leave the thread out, whether the thread's folders were
// read in the same run or kept from a run for a scope that did not hold
// them, and at the daily whole read too. An identifier printed as it is
// stored is read as any other.
func TestCodexRecordsWithCacheGiveWayOnAnIdentifierPrintedOtherwise(t *testing.T) {
	stored := func(id string) string { return "CAST(X'" + hex.EncodeToString([]byte(id)) + "' AS TEXT)" }
	thread := func(id, cwd string) string {
		return fmt.Sprintf("INSERT INTO threads (id, cwd, git_origin_url, created_at_ms, history_mode) VALUES (%s, %s, NULL, 1000, 'paginated');\n", stored(id), sqlQuote(cwd))
	}
	command := func(id, item, folder string, ordinal int) string {
		return fmt.Sprintf("INSERT INTO thread_items (thread_id, turn_id, item_id, rollout_ordinal, updated_at_ordinal, created_at_ms, item_type, item_json) VALUES (%s, 't1', %s, %d, %d, 1000, 'commandExecution', json_object('type', 'commandExecution', 'cwd', %s, 'aggregatedOutput', '', 'durationMs', 1));\n",
			stored(id), sqlQuote(item), ordinal, ordinal, sqlQuote(folder))
	}
	// state and history are written before the first read, later after the
	// third.
	type setup struct{ state, history, later string }
	// A thread that starts outside the repository, and whose one command ran
	// in a worktree the first scope below does not hold.
	alone := func(id string) setup {
		return setup{state: thread(id, "/elsewhere"), history: command(id, "i1", "/work/app-feature", 1)}
	}
	for _, c := range []struct {
		name string
		setup
	}{
		{"a control character", alone("ab\x01cd")},
		{"a NUL", alone("ab\x00cd")},
		{"bytes that are not UTF-8", alone("ab\xff\xfecd")},
		{"a tab", alone("ab\tcd")},
		{"a letter that is not ASCII", alone("ab\u00e9cd")},
		// Printed as the identifier of another thread of the list.
		{"a NUL, printed as another thread of the list", setup{state: thread("t-000\x00x", "/elsewhere")}},
		// Printed as the identifier of a thread outside the repository, and
		// not in the list: its command places that thread in the repository
		// for the reader without a cache, which knows both by one identifier.
		{"a NUL, printed as another thread, not in the list", setup{state: thread("x-there", "/elsewhere"),
			history: command("x-there", "i1", "/elsewhere", 1), later: command("x-there\x00x", "i1", "/work/app-feature", 1)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newCodexTestDatabases(t)
			codexTestHistory(d)
			d.write(d.state, c.state)
			if c.history != "" {
				d.write(d.history, c.history)
			}
			readers := d.readers()
			readers.now = codexTestStart
			main := domain.SessionRecordScope{Folders: []string{"/work/app"}, Origin: testScope.Origin}
			readers.read("first read", testScope)
			readers.read("a scope without the thread's folder", main)
			readers.read("the same files, a scope with it", testScope)
			if c.later != "" {
				d.write(d.history, c.later)
			}
			d.write(d.history, d.upsert("t-004", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
			readers.now = readers.now.Add(time.Hour)
			readers.read("another thread changed", testScope)
			readers.read("nothing changed", testScope)
			d.write(d.history, d.upsert("t-008", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
			readers.now = codexTestStart.Add(codexRebuildAfter)
			readers.read("the daily whole read", testScope)
		})
	}
}

// A thread whose rows Codex deletes while a whole read runs, after the
// statement that read every signal and before the one that reads the
// thread's items, is not found by its identifier, which the program printed
// as it is stored: it is not taken for one printed otherwise, and the whole
// read makes the entry anew rather than give way and leave the entry it
// would put right for an hour more. Codex keeps the history open, so that no
// statement reads it as immutable.
func TestCodexRecordsWithCacheTakeRowsDeletedDuringAWholeReadForRowsDeleted(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.now = codexTestStart
	readers.read("first read", testScope)
	d.write(d.history, d.upsert("t-004", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	readers.now = codexTestStart.Add(time.Hour)
	readers.read("one new item", testScope)

	writer := d.writer()
	defer writer.close()
	writer.commit(d.upsert("t-008", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	day := codexTestStart.Add(codexRebuildAfter)
	readers.now = day
	readers.counter.after = func(query string) {
		if codexStatementKind(query) == "everything" {
			readers.counter.after = nil
			writer.commit("DELETE FROM thread_items WHERE thread_id = 't-000';")
		}
	}
	readers.counter.reset()
	got, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
	readers.counter.after = nil
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%-58s %s", "rows deleted during the daily whole read:", readers.counter)
	if !wholeRead(readers.counter) || readers.counter.statements["full items"] != 0 || len(sessionItems(t, got, "t-000")) != 0 {
		t.Fatalf("rows deleted during the daily whole read: %s", readers.counter)
	}
	if entry := readers.entry(testScope); entry.BuiltNs != day.UnixNano() || entry.Entries["t-000"] != nil {
		t.Fatalf("the daily whole read did not make the entry anew: made at %v", time.Unix(0, entry.BuiltNs).UTC())
	}
	writer.close()
	readers.now = day.Add(time.Minute)
	readers.read("the run after", testScope)
}

// A run writes to the cache what it changed and nothing more: the stamps it
// read the databases with when no thread changed, and the threads that
// changed otherwise, appended to the entry. The changes are written into the
// whole entry once they add up to a quarter of it (or would merge more rows
// than it holds), and a change cut short is noticed.
// codexStampsChange bounds what a run that changed no thread appends.
const codexStampsChange = 4 << 10

func TestCodexRecordsWithCacheWriteOnlyWhatChanged(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.read("first read", testScope)
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	content := func() []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	whole := int64(len(content()))

	// No thread changed: the stamps alone, a few bytes, and the run after
	// asks nothing. The same when the thread written last is read again and
	// holds the same rows, or when the thread list reads the same.
	var script strings.Builder
	d.write(d.state, threadRow("t-top", "/work/other", nil, "paginated"))
	d.items(&script, "t-top", "/work/other", 5)
	d.write(d.history, script.String())
	readers.read("a thread written last", testScope)
	before := content()
	d.write(d.history, "INSERT INTO thread_history_projection_state VALUES ('t-001', 10, 10);")
	if _, counted := readers.read("a write that changed no thread", testScope); counted.statements["folders"] != 1 {
		t.Fatalf("the thread written last was not read again: %s", counted)
	}
	d.write(d.state, "UPDATE threads SET title = 'renamed' WHERE id = 't-001';")
	readers.read("a thread list that reads the same", testScope)
	if grown := len(content()) - len(before); grown > 2*codexStampsChange {
		t.Fatalf("two runs that changed no thread wrote %d bytes", grown)
	} else {
		t.Logf("whole entry %d bytes; two runs that changed no thread appended %d", whole, grown)
	}
	if _, counted := readers.read("nothing changed since", testScope); counted.total() != 0 {
		t.Fatalf("the stamps were not kept: %s", counted)
	}
	before = content()

	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	readers.read("one new item", testScope)
	grown := int64(len(content())) - int64(len(before))
	if grown <= 0 || grown > whole/20 {
		t.Fatalf("one new item wrote %d bytes to an entry of %d", grown, whole)
	}
	t.Logf("one new item appended %d bytes", grown)
	if _, counted := readers.read("nothing changed", testScope); counted.total() != 0 {
		t.Fatalf("the change was not read back: %s", counted)
	}
	// An earlier cxt still reads the whole entry at the start, and finds no
	// stamps of its own in it.
	var earlier struct {
		Version int
		Stamps  []sourceStamp
	}
	if !loadCache(path, &earlier) || earlier.Stamps != nil {
		t.Fatalf("an earlier cxt would read the entry as %+v", earlier)
	}

	appended, rewritten := 0, false
	for round := 0; round < 60 && !rewritten; round++ {
		script.Reset()
		for index := round % 20; index < 200; index += 20 {
			script.WriteString(d.upsert(fmt.Sprintf("t-%03d", index), "turn-9", fmt.Sprintf("round-%d", round), 90000, nil, nil, messageBody("agentMessage")))
		}
		d.write(d.history, script.String())
		readers.read(fmt.Sprintf("round %d", round), testScope)
		stored := loadCodexCache(path)
		if stored == nil || stored.broken || stored.changes > stored.whole/4 {
			t.Fatalf("round %d: %+v", round, stored)
		}
		if rewritten = stored.changes == 0; !rewritten {
			appended++
		}
	}
	if !rewritten || appended < 2 {
		t.Fatalf("the changes were not appended, then written into the whole entry: %d appended, rewritten %v", appended, rewritten)
	}
	t.Logf("%d runs that changed 10 threads each appended, the next wrote the whole entry anew", appended)

	d.write(d.history, d.upsert("t-002", "turn-9", "cut", 90000, nil, nil, messageBody("agentMessage")))
	readers.read("a change", testScope)
	if err := os.Truncate(path, int64(len(content()))-10); err != nil {
		t.Fatal(err)
	}
	if stored := loadCodexCache(path); stored == nil || !stored.broken {
		t.Fatalf("a change cut short was not noticed: %+v", stored)
	}
	if _, counted := readers.read("a change cut short", testScope); counted.itemRows() != 1 {
		t.Fatalf("a change cut short: %s", counted)
	}
	if stored := loadCodexCache(path); stored == nil || stored.broken || stored.changes != 0 {
		t.Fatalf("the entry was not written anew: %+v", stored)
	}
}

// A run that sees a thread added, changed or gone, or a spawn edge added or
// gone, writes that thread or edge to the cache, not the whole thread list
// again, and the entry loaded holds the thread list as it is read.
func TestCodexRecordsWithCacheWriteAChangedThreadListAsWhatChanged(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.read("first read", testScope)
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	var list bytes.Buffer
	if err := gob.NewEncoder(&list).Encode(readers.entry(testScope).Threads); err != nil {
		t.Fatal(err)
	}
	size := func() int64 {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	for _, step := range []struct {
		name         string
		state, items string
	}{
		{"a new thread", threadRow("t-new", "/work/app", nil, "paginated"), d.upsert("t-new", "t1", "u1", 1000, nil, nil, messageBody("userMessage"))},
		{"a thread's folder changes", "UPDATE threads SET cwd = '/work/app-feature' WHERE id = 't-002';", ""},
		{"a thread is gone", "DELETE FROM threads WHERE id = 't-003';", ""},
		{"a spawn edge", "INSERT INTO thread_spawn_edges VALUES ('t-000', 't-004', 'open');", ""},
		{"a spawn edge is gone", "DELETE FROM thread_spawn_edges WHERE child_thread_id = 'worker';", ""},
	} {
		before := size()
		d.write(d.state, step.state)
		if step.items != "" {
			d.write(d.history, step.items)
		}
		readers.read(step.name, testScope)
		grown := size() - before
		if grown <= 0 || grown > int64(list.Len())/2 {
			t.Fatalf("%s: %d bytes written, against %d for the whole thread list", step.name, grown, list.Len())
		}
		t.Logf("%s: %d bytes written; the whole thread list takes %d", step.name, grown, list.Len())
		threads, parents, err := readThreads(context.Background(), sqliteProgramRows, d.state)
		if err != nil {
			t.Fatal(err)
		}
		if entry := readers.entry(testScope); !codexSameEncoding(entry.Threads, threads) || !sameParents(entry.Parents, parents) {
			t.Fatalf("%s: the entry loaded does not hold the thread list as it is read", step.name)
		}
	}
}

// A change that does not apply to the entry it follows (another cxt wrote one
// from another state of the same entry) changes nothing, and the load says
// the log is broken, so that the next run writes the whole entry anew.
func TestCodexChangeThatDoesNotApplyChangesNothing(t *testing.T) {
	signal := func(rows ...codexRow) codexSignal {
		var got codexSignal
		for _, row := range rows {
			if got.Count == 0 {
				got.MinRowID = row.RowID
			}
			got.Count++
			got.MaxRollout, got.MaxUpdate, got.MaxRowID = max(got.MaxRollout, row.Rollout), max(got.MaxUpdate, row.Update), max(got.MaxRowID, row.RowID)
			got.MinRowID = min(got.MinRowID, row.RowID)
			got.SumUpdate += row.Update
			got.SumRowID += row.RowID
		}
		return got
	}
	first, second, third := codexRow{RowID: 1, Rollout: 1, Update: 1}, codexRow{RowID: 2, Rollout: 2, Update: 2}, codexRow{RowID: 3, Rollout: 3, Update: 3}
	before, exact := mergeCodexRows(nil, &codexFetched{rows: []codexRow{first, second}, signal: signal(first, second)}, false)
	if !exact {
		t.Fatal("the entry before is not exact")
	}
	entry := &codexCache{Before: []sourceStamp{{Path: "old"}}, Entries: map[string]*codexEntry{"a": before}}
	// Made against an entry that also held the third row: it does not give
	// the signal it carries here.
	stale := &codexChange{Before: []sourceStamp{{Path: "new"}}, Rows: map[string]*codexRowsChange{
		"a": {Signal: signal(first, second, third, codexRow{RowID: 4, Rollout: 4, Update: 4}), Rows: []codexChangedRow{{Row: codexRow{RowID: 4, Rollout: 4, Update: 4}}}},
	}}
	if stale.apply(entry) || entry.Before[0].Path != "old" || entry.Entries["a"] != before {
		t.Fatalf("a change that does not apply changed the entry: %+v", entry)
	}
	missing := &codexChange{Rows: map[string]*codexRowsChange{"b": {Signal: signal(third), Rows: []codexChangedRow{{Row: third}}}}}
	if missing.apply(entry) {
		t.Fatal("a change of a thread the entry does not hold applied")
	}
	fits := &codexChange{Before: []sourceStamp{{Path: "new"}}, Rows: map[string]*codexRowsChange{"a": {Signal: signal(first, second, third), Rows: []codexChangedRow{{Row: third}}}}}
	if !fits.apply(entry) || entry.Before[0].Path != "new" || len(entry.Entries["a"].Rows) != 3 {
		t.Fatalf("a change that fits did not apply: %+v", entry)
	}
}

// Every load applies every change appended to an entry, and a change of a
// thread's rows is applied by merging them with all the rows kept of the
// thread. A long thread in use, which changes at nearly every run by a row
// or two, would make each load merge its rows once per run since the whole
// entry was last written. The whole entry is written again before the
// changes would merge more rows than it holds, whatever few bytes they take.
func TestCodexCacheWriteTheWholeEntryBeforeItsChangesMergeMoreThanItHolds(t *testing.T) {
	row := func(thread string, number int64) codexRow {
		return codexRow{RowID: number, Rollout: number, Update: number, Item: domain.RecordedItem{ID: fmt.Sprintf("turn-0/%s-%d", thread, number), Turn: "turn-0", AtMs: number}}
	}
	entryOf := func(thread string, rows []codexRow) *codexEntry {
		var signal codexSignal
		for index, row := range rows {
			if index == 0 {
				signal.MinRowID = row.RowID
			}
			signal.Count++
			signal.MaxRollout, signal.MaxUpdate, signal.MaxRowID = max(signal.MaxRollout, row.Rollout), max(signal.MaxUpdate, row.Update), max(signal.MaxRowID, row.RowID)
			signal.MinRowID = min(signal.MinRowID, row.RowID)
			signal.SumUpdate += row.Update
			signal.SumRowID += row.RowID
		}
		entry, exact := mergeCodexRows(nil, &codexFetched{rows: rows, signal: signal}, true)
		if !exact {
			t.Fatalf("%s is not exact", thread)
		}
		return entry
	}
	// 20 threads of 50 rows, and the thread in use with 1,000.
	entry := &codexCache{Version: recordCacheVersion, Layout: codexCacheLayout, Before: []sourceStamp{{Path: "state", Size: 1}}, Entries: map[string]*codexEntry{}}
	number := int64(0)
	for index := 0; index < 20; index++ {
		id := fmt.Sprintf("idle-%02d", index)
		var rows []codexRow
		for count := 0; count < 50; count++ {
			number++
			rows = append(rows, row(id, number))
		}
		entry.Threads = append(entry.Threads, codexThread{ID: id, Cwd: "/work/app"})
		entry.Entries[id] = entryOf(id, rows)
	}
	var active []codexRow
	for count := 0; count < 1000; count++ {
		number++
		active = append(active, row("active", number))
	}
	entry.Threads = append(entry.Threads, codexThread{ID: "active", Cwd: "/work/app"})
	entry.Entries["active"] = entryOf("active", active)

	path := filepath.Join(t.TempDir(), "codex-entry.gob")
	storeCache(path, entry)
	since := 0
	for run := 1; run <= 40; run++ {
		stored := loadCodexCache(path)
		if stored == nil || stored.broken {
			t.Fatalf("run %d: the entry cannot be loaded", run)
		}
		kept := stored.entry
		if stored.changes == 0 {
			since = 0
		}
		// The changes appended since the whole entry was written each merge
		// the thread in use; together they must not merge more rows than
		// the entry holds, and one more.
		held := 0
		for _, thread := range kept.Entries {
			held += len(thread.Rows)
		}
		if merged := since * len(active); merged > held+len(active) {
			t.Fatalf("run %d: loading merges the thread in use %d times, %d rows, for an entry of %d rows (%d bytes of changes)", run, since, merged, held, stored.changes)
		}
		number++
		active = append(active, row("active", number))
		next := &codexCache{Version: kept.Version, Layout: kept.Layout, Before: []sourceStamp{{Path: "state", Size: int64(run + 1)}}, Threads: kept.Threads, Entries: map[string]*codexEntry{}}
		for id, thread := range kept.Entries {
			next.Entries[id] = thread
		}
		next.Entries["active"] = entryOf("active", active)
		storeCodexCache(path, stored, kept, next, false)
		since++
		if loaded := loadCodexCache(path); loaded == nil || loaded.broken || !codexSameEncoding(loaded.entry.Entries["active"], next.Entries["active"]) {
			t.Fatalf("run %d: the entry loaded is not the one stored", run)
		}
	}
}

// An entry an earlier cxt wrote, of the whole answer for one scope, is not
// taken for one of this layout: everything is read again into the same file.
func TestCodexRecordsWithCacheReplaceAnEntryOfAnEarlierLayout(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	type earlierEntry struct {
		Version int
		Stamps  []sourceStamp
		Scope   domain.SessionRecordScope
		Batch   domain.SessionRecordBatch
	}
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	storeCache(path, earlierEntry{Version: recordCacheVersion, Stamps: databaseStamps(d.state, d.history), Scope: testScope,
		Batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{{Provider: domain.ProviderCodex, ID: "stale"}}}})
	if _, counted := readers.read("an entry of an earlier layout", testScope); counted.statements["everything"] != 1 {
		t.Fatalf("the earlier entry was used: %s", counted)
	}
	if entries, err := filepath.Glob(filepath.Join(readers.cache, codexRecordFiles)); err != nil || len(entries) != 1 || entries[0] != path {
		t.Fatalf("cache files: %v %v", entries, err)
	}
	// An earlier cxt does not take this entry for one of its own: it finds no
	// stamps in it.
	var earlier earlierEntry
	if !loadCache(path, &earlier) || earlier.Stamps != nil {
		t.Fatalf("an earlier cxt would read the entry as %+v", earlier.Stamps)
	}

	// An entry of the layout before, which kept neither when it was made of a
	// whole read nor the thread above each thread, is read again too, even
	// with the time of a whole read just made.
	entry := readers.entry(testScope)
	entry.Layout, entry.BuiltNs, entry.TriedNs = 1, time.Now().UnixNano(), 0
	for _, thread := range entry.Entries {
		thread.Above = ""
	}
	if !storeCache(path, &entry) {
		t.Fatal("the entry of the layout before was not written")
	}
	if _, counted := readers.read("an entry of the layout before", testScope); !wholeRead(counted) {
		t.Fatalf("the entry of the layout before was used: %s", counted)
	}
	if loaded := readers.entry(testScope); loaded.Layout != codexCacheLayout || loaded.BuiltNs == 0 {
		t.Fatalf("the entry of the layout before was not replaced: layout %d, made at %d", loaded.Layout, loaded.BuiltNs)
	}
}

// codexTestStart is the clock of the reader with a cache at its first read,
// in the tests of the whole read made at least once a day.
var codexTestStart = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)

// wholeRead reports whether a run read everything, as a first read does: the
// thread list, and every row in one statement.
func wholeRead(counted *codexCounter) bool {
	return counted.statements["threads"] == 1 && counted.statements["everything"] == 1
}

// Once a day while the databases change, the cache reads everything again
// and makes its entry anew of it, as at the first read, though the run
// itself finds nothing changed: at the first run a day or more after the run
// that last read everything, or after one whose time is more than a minute
// ahead of the clock, as a clock that moved back leaves it, once a run went
// on from the entry to files that changed, or this run would. A migration
// reads everything too, and counts.
func TestCodexRecordsWithCacheReadEverythingAgainAtLeastOnceADay(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	at := func(step string, now time.Time) *codexCounter {
		t.Helper()
		readers.now = now
		_, counted := readers.read(step, testScope)
		return counted
	}
	built := func() time.Time {
		t.Helper()
		return time.Unix(0, readers.entry(testScope).BuiltNs).UTC()
	}

	start := codexTestStart
	if counted := at("first read", start); !wholeRead(counted) || !built().Equal(start) {
		t.Fatalf("first read: %s, made at %v", counted, built())
	}
	// Less than a day after: what changed, and nothing when nothing did.
	almost := start.Add(codexRebuildAfter - time.Nanosecond)
	if counted := at("nothing changed, a moment less than a day after", almost); counted.total() != 0 {
		t.Fatalf("less than a day after: %s", counted)
	}
	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if counted := at("one new item, a moment less than a day after", almost); counted.statements["everything"] != 0 || counted.itemRows() != 1 || !built().Equal(start) {
		t.Fatalf("one new item less than a day after: %s, made at %v", counted, built())
	}
	// A day after: everything, though nothing changed since the run before,
	// written as the whole entry.
	day := start.Add(codexRebuildAfter)
	if counted := at("nothing changed since the run before, a day after", day); !wholeRead(counted) || !built().Equal(day) {
		t.Fatalf("a day after: %s, made at %v", counted, built())
	}
	if stored := loadCodexCache(path); stored == nil || stored.broken || stored.changes != 0 {
		t.Fatalf("the entry made of the whole read was not written whole: %+v", stored)
	}
	if counted := at("the run after", day.Add(time.Minute)); counted.total() != 0 {
		t.Fatalf("the run after the whole read: %s", counted)
	}

	// A migration reads everything, and the next whole read is a day after
	// it. The run appends what it changed, with when it read everything.
	migrated := day.Add(5 * time.Hour)
	d.write(d.history, "INSERT INTO _sqlx_migrations (version, description, success, checksum, execution_time) VALUES (10, 'rows rewritten', 1, X'00', 1);")
	if counted := at("a migration", migrated); counted.statements["everything"] != 1 || !built().Equal(migrated) {
		t.Fatalf("a migration: %s, made at %v", counted, built())
	}
	if stored := loadCodexCache(path); stored == nil || stored.changes == 0 {
		t.Fatalf("the run after the migration appended nothing: %+v", stored)
	}
	if counted := at("nothing changed, a moment less than a day after the migration", migrated.Add(codexRebuildAfter-time.Nanosecond)); counted.total() != 0 {
		t.Fatalf("less than a day after the migration: %s", counted)
	}
	// Nothing changed since the migration: a whole read would read what it
	// read. The first change a day after it reads everything.
	if counted := at("nothing changed, a day after the migration", migrated.Add(codexRebuildAfter)); counted.total() != 0 {
		t.Fatalf("nothing changed, a day after the migration: %s", counted)
	}
	last := migrated.Add(codexRebuildAfter + time.Minute)
	d.write(d.history, d.upsert("t-004", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if counted := at("one new item, a day after the migration", last); !wholeRead(counted) || !built().Equal(last) {
		t.Fatalf("a day after the migration: %s, made at %v", counted, built())
	}

	// A time a minute ahead of the clock is taken as it is. One further ahead
	// was kept by a clock that has moved back since: everything is read.
	d.write(d.history, d.upsert("t-008", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if counted := at("the clock a minute behind the last whole read", last.Add(-codexClockSlack)); counted.statements["everything"] != 0 || counted.itemRows() != 1 {
		t.Fatalf("a minute behind: %s", counted)
	}
	back := last.Add(-codexClockSlack - time.Nanosecond)
	if counted := at("the clock further behind the last whole read", back); !wholeRead(counted) || !built().Equal(back) {
		t.Fatalf("the clock moved back: %s, made at %v", counted, built())
	}
	if counted := at("the run after", back); counted.total() != 0 {
		t.Fatalf("the run after the clock moved back: %s", counted)
	}
	if files, err := filepath.Glob(filepath.Join(readers.cache, codexRecordFiles)); err != nil || len(files) != 1 {
		t.Fatalf("cache files: %v %v", files, err)
	}
}

// An entry that no run went on from to database files that had changed is
// what a whole read of those files makes, and the whole read made a day
// later would make the same. So while no file changes after a whole read,
// however long, nothing is read and nothing is written; the first run that
// finds one changed a day or more after the whole read reads everything; and
// once a run went on from the entry to changed files, the first run a day
// after the whole read reads everything, though nothing changed since.
func TestCodexRecordsWithCacheReadEverythingAgainOnlyOfDatabasesThatChanged(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	at := func(step string, now time.Time) *codexCounter {
		t.Helper()
		readers.now = now
		_, counted := readers.read(step, testScope)
		return counted
	}
	built := func() time.Time {
		t.Helper()
		return time.Unix(0, readers.entry(testScope).BuiltNs).UTC()
	}
	file := func() ([]byte, time.Time) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw, info.ModTime()
	}

	start := codexTestStart
	if counted := at("first read", start); !wholeRead(counted) {
		t.Fatalf("first read: %s", counted)
	}
	kept, keptAt := file()
	for _, after := range []time.Duration{codexRebuildAfter, codexRebuildAfter + codexRebuildRetry, 3 * codexRebuildAfter} {
		if counted := at(fmt.Sprintf("nothing changed, %v after the whole read", after), start.Add(after)); counted.total() != 0 {
			t.Fatalf("nothing changed, %v after the whole read: %s", after, counted)
		}
		if raw, modified := file(); !bytes.Equal(raw, kept) || !modified.Equal(keptAt) {
			t.Fatalf("nothing changed, %v after the whole read: the entry was written again", after)
		}
	}

	// One new item three days after: everything.
	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	changed := start.Add(3*codexRebuildAfter + time.Minute)
	if counted := at("one new item, three days after the whole read", changed); !wholeRead(counted) || !built().Equal(changed) {
		t.Fatalf("one new item three days after: %s, made at %v", counted, built())
	}
	if counted := at("the run after", changed.Add(time.Minute)); counted.total() != 0 {
		t.Fatalf("the run after: %s", counted)
	}
	// One new item an hour after: that item. A day after the whole read,
	// though nothing changed since: everything, once.
	d.write(d.history, d.upsert("t-004", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if counted := at("one new item, an hour after", changed.Add(time.Hour)); counted.statements["everything"] != 0 || counted.itemRows() != 1 {
		t.Fatalf("one new item an hour after: %s", counted)
	}
	day := changed.Add(codexRebuildAfter)
	if counted := at("nothing changed since that run, a day after the whole read", day); !wholeRead(counted) || !built().Equal(day) {
		t.Fatalf("a day after the whole read: %s, made at %v", counted, built())
	}
	if counted := at("nothing changed since, a day after that", day.Add(codexRebuildAfter)); counted.total() != 0 {
		t.Fatalf("a day after that: %s", counted)
	}
}

// The reference and the changelog say when the daily whole read comes and
// what it costs as the cache does it. It comes a day after the cache was
// last made of a whole read: a read by a command that keeps no cache, such
// as `cxt segments push`, reads every thread of the repository too, and does
// not put it off. It brings every row of the history into the cache, many
// more than such a read keeps, so it does not take only as long. And it is
// not made while no database file changed since the last one.
func TestCodexCacheDocsSayWhenTheDailyWholeReadComesAndWhatItCosts(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.now = codexTestStart
	readers.read("first read", testScope)
	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	readers.now = codexTestStart.Add(time.Hour)
	readers.read("one new item", testScope)
	plainRows := 0
	plain := NewCodexRecords(d.home, testNormalize)
	plain.rows = func(ctx context.Context, database, query string, row func(json.RawMessage) error) error {
		return sqliteProgramRows(ctx, database, query, func(raw json.RawMessage) error {
			plainRows++
			return row(raw)
		})
	}
	if _, err := plain.ReadSessionRecords(context.Background(), testScope); err != nil {
		t.Fatal(err)
	}
	readers.now = codexTestStart.Add(codexRebuildAfter)
	_, counted := readers.read("a day after the first read, a read without the cache since", testScope)
	if !wholeRead(counted) {
		t.Fatalf("a read without the cache put the daily whole read off: %s", counted)
	}
	wholeRows := 0
	for _, rows := range counted.rows {
		wholeRows += rows
	}
	if wholeRows < 2*plainRows {
		t.Fatalf("the daily whole read read %d rows, the read without a cache %d", wholeRows, plainRows)
	}
	t.Logf("the daily whole read read %d rows, the read without a cache %d", wholeRows, plainRows)

	for _, name := range []string{"docs/CLI.md", "CHANGELOG.md"} {
		raw, err := os.ReadFile(testutil.RepositoryPath(t, strings.Split(name, "/")...))
		if os.IsNotExist(err) && name == "CHANGELOG.md" {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(raw)), " ")
		at := strings.Index(text, "As a safety net")
		if at < 0 {
			t.Fatalf("%s does not say when the daily whole read comes", name)
		}
		said := text[at:]
		if end := strings.Index(said, " - "); end >= 0 {
			said = said[:end]
		}
		for _, claim := range []string{"cxt segments push", "unless no database file changed since"} {
			if !strings.Contains(said, claim) {
				t.Errorf("%s does not say %q of the daily whole read: %s", name, claim, said)
			}
		}
		for _, wrong := range []string{"as long as", "last read whole", "after the last whole read"} {
			if strings.Contains(said, wrong) {
				t.Errorf("%s says %q of the daily whole read: %s", name, wrong, said)
			}
		}
	}
}

// Whether a run makes the entry again of a whole read, by when it was last
// made of one and last tried to be, and whether it is still what whole reads
// made of the database files the run finds.
func TestCodexCacheWholeReadIsDue(t *testing.T) {
	now := codexTestStart
	at := func(offset time.Duration) int64 { return now.Add(offset).UnixNano() }
	long := at(-2 * codexRebuildAfter)
	files := []sourceStamp{{Path: "state", Size: 1}}
	changed := []sourceStamp{{Path: "state", Size: 2}}
	for _, c := range []struct {
		name         string
		built, tried int64
		asBuilt      bool
		found        []sourceStamp
		due          bool
	}{
		{"made a moment less than a day ago", at(-codexRebuildAfter + time.Nanosecond), 0, false, files, false},
		{"made a day ago", at(-codexRebuildAfter), 0, false, files, true},
		{"made at no time kept", 0, 0, false, files, true},
		{"made a minute ahead of the clock", at(codexClockSlack), 0, false, files, false},
		{"made further ahead of the clock", at(codexClockSlack + time.Nanosecond), 0, false, files, true},
		{"tried a moment less than an hour ago", long, at(-codexRebuildRetry + time.Nanosecond), false, files, false},
		{"tried an hour ago", long, at(-codexRebuildRetry), false, files, true},
		{"tried a minute ahead of the clock", long, at(codexClockSlack), false, files, false},
		{"tried further ahead of the clock", long, at(codexClockSlack + time.Nanosecond), false, files, true},
		{"tried long ago, made since", at(-time.Hour), at(-3 * time.Hour), false, files, false},
		{"made long ago of the same files", long, 0, true, files, false},
		{"made further ahead of the clock of the same files", at(codexClockSlack + time.Nanosecond), 0, true, files, false},
		{"made long ago of files that changed since", long, 0, true, changed, true},
		{"made a moment less than a day ago of files that changed since", at(-codexRebuildAfter + time.Nanosecond), 0, true, changed, false},
		{"made long ago of files that changed since, tried a moment less than an hour ago", long, at(-codexRebuildRetry + time.Nanosecond), true, changed, false},
	} {
		if got := (&codexCache{BuiltNs: c.built, TriedNs: c.tried, AsBuilt: c.asBuilt, Before: files}).rebuildDue(now, c.found); got != c.due {
			t.Errorf("%s: due %v, want %v", c.name, got, c.due)
		}
	}
}

// An entry that holds other rows than the database under the same row
// numbers and signals, as a write the rules of the cache miss would leave it,
// is used as it is until the whole read made a day after the last one, which
// puts it right. Such a write changes the history database, though no signal
// tells it: that is enough for the whole read to be made, while it would not
// be made of files that did not change since the last.
func TestCodexRecordsWithCachePutRightAtTheDailyWholeReadWhatItMissed(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.now = codexTestStart
	readers.read("first read", testScope)
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	entry := readers.entry(testScope)
	planted := false
	for index := range entry.Entries["t-000"].Rows {
		if row := &entry.Entries["t-000"].Rows[index]; len(row.Item.Commands) > 0 {
			row.Item.Commands[0].Tokens = []string{"badc0de"}
			planted = true
			break
		}
	}
	if !planted || !storeCache(path, &entry) {
		t.Fatal("the stale entry was not planted")
	}
	plain, err := NewCodexRecords(d.home, testNormalize).ReadSessionRecords(context.Background(), testScope)
	if err != nil || hasToken(sessionItems(t, plain, "t-000"), "badc0de") {
		t.Fatalf("the database holds what was planted: %v", err)
	}
	stale := func(step string, now time.Time) {
		t.Helper()
		readers.now = now
		readers.counter.reset()
		got, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%-58s %s", step+":", readers.counter)
		if !hasToken(sessionItems(t, got, "t-000"), "badc0de") || readers.counter.statements["everything"] != 0 {
			t.Fatalf("%s: the entry planted was not used as it is: %s", step, readers.counter)
		}
	}
	stale("nothing changed", codexTestStart.Add(time.Hour))
	d.write(d.history, "INSERT INTO thread_history_projection_state VALUES ('t-001', 10, 10);")
	stale("the history changed, and no signal", codexTestStart.Add(codexRebuildAfter-time.Minute))

	readers.now = codexTestStart.Add(codexRebuildAfter)
	got, counted := readers.read("a day after the first read", testScope)
	if !wholeRead(counted) || hasToken(sessionItems(t, got, "t-000"), "badc0de") {
		t.Fatalf("the daily whole read: %s", counted)
	}
	readers.now = readers.now.Add(time.Minute)
	if got, counted := readers.read("the run after", testScope); counted.total() != 0 || hasToken(sessionItems(t, got, "t-000"), "badc0de") {
		t.Fatalf("the run after: %s", counted)
	}
}

// The whole entry written again from what it holds, once what was appended
// to it adds up, reads nothing from the databases and is no whole read: the
// next whole read is still a day after the last.
func TestCodexRecordsWithCacheCountNoEntryWrittenAgainAsAWholeRead(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.now = codexTestStart
	readers.read("first read", testScope)
	path := cacheFile(readers.cache, "codex", codexCacheKey(d.home, testScope))
	appended, rewritten := 0, false
	for round := 0; round < 60 && !rewritten; round++ {
		readers.now = codexTestStart.Add(time.Duration(round+1) * 15 * time.Minute)
		var script strings.Builder
		for index := round % 10; index < 200; index += 10 {
			script.WriteString(d.upsert(fmt.Sprintf("t-%03d", index), "turn-9", fmt.Sprintf("round-%d", round), 90000, nil, nil, messageBody("agentMessage")))
		}
		d.write(d.history, script.String())
		_, counted := readers.read(fmt.Sprintf("round %d", round), testScope)
		stored := loadCodexCache(path)
		if counted.statements["everything"] != 0 || stored == nil || stored.broken || stored.entry.BuiltNs != codexTestStart.UnixNano() {
			t.Fatalf("round %d: %s, entry %+v", round, counted, stored)
		}
		if rewritten = stored.changes == 0; !rewritten {
			appended++
		}
	}
	if !rewritten || appended == 0 {
		t.Fatalf("the changes were not appended, then written into the whole entry: %d appended, rewritten %v", appended, rewritten)
	}
	t.Logf("%d runs appended, the next wrote the whole entry again", appended)
	d.write(d.history, d.upsert("t-000", "turn-9", "late", 99000, nil, nil, messageBody("agentMessage")))
	readers.now = codexTestStart.Add(codexRebuildAfter - time.Nanosecond)
	if _, counted := readers.read("a moment less than a day after the first read", testScope); counted.statements["everything"] != 0 || counted.itemRows() != 1 {
		t.Fatalf("less than a day after: %s", counted)
	}
	readers.now = codexTestStart.Add(codexRebuildAfter)
	if _, counted := readers.read("a day after the first read", testScope); !wholeRead(counted) {
		t.Fatalf("a day after: %s", counted)
	}
}

// A whole read that was due and did not make the entry anew (a statement
// failed, the database was kept locked, the database changed under a
// statement that read it as immutable) is tried again an hour later at the
// earliest. That run says what any run says of such a read, and the runs in
// between go on from the entry kept.
func TestCodexRecordsWithCacheTryAWholeReadThatDidNotMakeTheEntryAgainAnHourLater(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	readers.now = codexTestStart
	readers.read("first read", testScope)
	// A run goes on from the entry to files that changed: a whole read is due
	// a day after the first.
	d.write(d.history, d.upsert("t-002", "turn-9", "early", 90000, nil, nil, messageBody("agentMessage")))
	readers.now = codexTestStart.Add(time.Hour)
	readers.read("one new item", testScope)
	tries := func(step string, built, tried time.Time) {
		t.Helper()
		var want int64
		if !tried.IsZero() {
			want = tried.UnixNano()
		}
		if got := readers.entry(testScope); got.BuiltNs != built.UnixNano() || got.TriedNs != want {
			t.Fatalf("%s: made of a whole read at %v, tried at %v; want %v and %v", step, time.Unix(0, got.BuiltNs).UTC(), time.Unix(0, got.TriedNs).UTC(), built, tried)
		}
	}
	// Within the hour after an attempt, the runs read what changed.
	goesOn := func(attempt time.Time) {
		t.Helper()
		for _, after := range []time.Duration{time.Minute, 30 * time.Minute, codexRebuildRetry - time.Nanosecond} {
			readers.now = attempt.Add(after)
			d.write(d.history, d.upsert("t-000", "turn-9", fmt.Sprintf("at-%d", readers.now.UnixNano()), 90000, nil, nil, messageBody("agentMessage")))
			if _, counted := readers.read(fmt.Sprintf("one new item %v after the attempt", after), testScope); counted.statements["everything"] != 0 || counted.statements["full items"] != 0 {
				t.Fatalf("%v after the attempt: %s", after, counted)
			}
		}
		tries("the hour after the attempt", codexTestStart, attempt)
	}
	only := func(kind string, err error) func(string) error {
		return func(query string) error {
			if codexStatementKind(query) == kind {
				return err
			}
			return nil
		}
	}

	// A statement of the whole read fails: the reader without a cache answers,
	// and the whole read is not tried again within the hour, though it would
	// fail again.
	failing := errors.New("sqlite3: Parse error near line 1: no such column: rowid")
	readers.counter.fail = only("everything", failing)
	first := codexTestStart.Add(codexRebuildAfter)
	readers.now = first
	if _, counted := readers.read("the whole read fails", testScope); counted.statements["everything"] != 1 || counted.statements["full items"] == 0 {
		t.Fatalf("the whole read fails: %s", counted)
	}
	tries("the whole read failed", codexTestStart, first)
	goesOn(first)

	// An hour later it is tried again and finds the database kept locked: the
	// run says so, as any run does.
	locked := errors.New("sqlite3: Parse error near line 1: database is locked (5)")
	readers.counter.fail = only("everything", locked)
	second := first.Add(codexRebuildRetry)
	readers.now = second
	readers.counter.reset()
	got, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
	want := []domain.UnreadSessionRecord{{Provider: domain.ProviderCodex, Source: d.history, Reason: codexLockedReason + locked.Error()}}
	t.Logf("%-58s %s", "the whole read finds the database locked:", readers.counter)
	if err != nil || !reflect.DeepEqual(got.Unread, want) || readers.counter.statements["everything"] != 2 || readers.counter.statements["full items"] != 0 {
		t.Fatalf("the whole read finds the database locked: %+v %v, %s", got.Unread, err, readers.counter)
	}
	tries("the whole read found the database locked", codexTestStart, second)
	readers.counter.fail = nil
	goesOn(second)

	// An hour later again, Codex writes the history database while the
	// statement reads it as immutable: what the run read is not kept.
	third := second.Add(codexRebuildRetry)
	readers.now = third
	if !sqliteOpensImmutable(d.history) {
		t.Fatal("the history database has a write-ahead log")
	}
	readers.counter.during = func(query string) {
		if codexStatementKind(query) == "everything" {
			readers.counter.during = nil
			d.write(d.history, d.upsert("t-001", "turn-9", "during", 91000, nil, nil, messageBody("agentMessage")))
		}
	}
	readers.counter.reset()
	if _, err := readers.cached.ReadSessionRecords(context.Background(), testScope); err != nil {
		t.Fatal(err)
	}
	readers.counter.during = nil
	t.Logf("%-58s %s", "the whole read during a write:", readers.counter)
	if readers.counter.statements["everything"] != 1 {
		t.Fatalf("the whole read during a write: %s", readers.counter)
	}
	tries("the whole read saw the database change under it", codexTestStart, third)
	goesOn(third)

	// An hour later, the whole read makes the entry anew.
	fourth := third.Add(codexRebuildRetry)
	readers.now = fourth
	if _, counted := readers.read("the whole read, tried again", testScope); !wholeRead(counted) {
		t.Fatalf("the whole read, tried again: %s", counted)
	}
	tries("the whole read made the entry anew", fourth, time.Time{})
	if files, err := filepath.Glob(filepath.Join(readers.cache, codexRecordFiles)); err != nil || len(files) != 1 {
		t.Fatalf("cache files: %v %v", files, err)
	}
}

// What the databases hold that cxt does not read is the same at every read of
// the same files, so it does not keep the cache from being used: one thread
// kept in an older rollout file must not make every run read every thread of
// a large database again. It is still reported, from the cache.
func TestCodexRecordsWithCacheRememberWhatTheDatabasesHoldButCannotBeRead(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	first, _ := readers.read("first read", testScope)
	reasons := map[string]bool{}
	for _, record := range first.Unread {
		reasons[record.Reason] = true
	}
	for _, reason := range []string{codexUnsafeIDReason, codexUndecodedReason(1), codexLegacyReason("legacy-1")} {
		if !reasons[reason] {
			t.Fatalf("not reported: %q in %+v", reason, first.Unread)
		}
	}
	if again, counted := readers.read("again", testScope); counted.total() != 0 || !reflect.DeepEqual(again.Unread, first.Unread) {
		t.Fatalf("again: %s, unread %+v", counted, again.Unread)
	}
	// The thread with the item that cannot be decoded changes: it is read
	// whole, and the item is still reported once.
	d.write(d.history, d.upsert("t-000", "turn-9", "new", 90000, nil, nil, messageBody("agentMessage")))
	if got, counted := readers.read("a thread with an undecodable item changes", testScope); counted.itemRows() != 1 || !reflect.DeepEqual(got.Unread, first.Unread) {
		t.Fatalf("changed: %s, unread %+v", counted, got.Unread)
	}
}

// A clone keeps one Codex cache entry however its worktrees change, and a
// worktree that comes or goes reads no item again. Another clone has an entry
// of its own.
func TestCodexRecordsWithCacheKeepOneEntryPerClone(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	readers := d.readers()
	entries := func() []string {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(readers.cache, "codex-*.gob"))
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(found)
		return found
	}
	main := domain.SessionRecordScope{Folders: []string{"/work/app"}, Origin: testScope.Origin}
	withWorktree := domain.SessionRecordScope{Folders: []string{"/work/app", "/work/app-feature"}, Origin: testScope.Origin}
	readers.read("main worktree", main)
	first := entries()
	if len(first) != 1 {
		t.Fatalf("entries: %v", first)
	}
	if got, counted := readers.read("a worktree added", withWorktree); counted.itemRows() != 50*30 || len(got.Sessions) == 0 {
		t.Fatalf("a worktree added: %s", counted)
	}
	if found := entries(); !reflect.DeepEqual(found, first) {
		t.Fatalf("a changed worktree list left another entry: %v", found)
	}
	for _, scope := range []domain.SessionRecordScope{main, withWorktree, main} {
		if _, counted := readers.read("the worktree list changes again", scope); counted.total() != 0 {
			t.Fatalf("the worktree list changed again: %s", counted)
		}
	}
	other := domain.SessionRecordScope{Folders: []string{"/work/other"}, Origin: "example.test/team/other"}
	readers.read("another clone", other)
	if found := entries(); len(found) != 2 {
		t.Fatalf("another clone: %v", found)
	}
	for _, scope := range []domain.SessionRecordScope{main, other} {
		if _, counted := readers.read("the two clones in turn", scope); counted.total() != 0 {
			t.Fatalf("two clones read each other's entry away: %s", counted)
		}
	}
}

// Without the history database there are threads without items; once it
// appears, everything is read.
func TestCodexRecordsWithCacheWithoutAHistoryDatabase(t *testing.T) {
	d := newCodexTestDatabases(t)
	codexTestHistory(d)
	history := filepath.Join(t.TempDir(), "history")
	if err := os.Rename(d.history, history); err != nil {
		t.Fatal(err)
	}
	readers := d.readers()
	if got, counted := readers.read("no history database", testScope); counted.total() != 3 || counted.statements["names"] != 1 || len(got.Sessions) == 0 {
		t.Fatalf("no history database: %s", counted)
	}
	if _, counted := readers.read("still none", testScope); counted.total() != 0 {
		t.Fatalf("still none: %s", counted)
	}
	if err := os.Rename(history, d.history); err != nil {
		t.Fatal(err)
	}
	if _, counted := readers.read("the history database appears", testScope); counted.statements["everything"] != 1 {
		t.Fatalf("the history database appears: %s", counted)
	}
}

// The statements of the cache read the signals from the indexes of the
// layout Codex creates, and a thread's changed rows by those indexes, never
// by going through every row.
func TestCodexCacheStatementsUseTheIndexes(t *testing.T) {
	d := newCodexTestDatabases(t)
	plan := func(query string) string {
		t.Helper()
		out, err := exec.Command("sqlite3", "-readonly", d.history, "EXPLAIN QUERY PLAN "+query).CombinedOutput()
		if err != nil {
			t.Fatalf("sqlite3: %v\n%s", err, out)
		}
		return string(out)
	}
	signals := plan("SELECT " + codexSignalFrame + ", " + codexFolderFill + " FROM thread_items AS t GROUP BY t.thread_id")
	if !strings.Contains(signals, "SCAN t USING COVERING INDEX") || !strings.Contains(signals, "SEARCH l USING COVERING INDEX idx_thread_items_page") {
		t.Fatalf("the signals do not come from the indexes:\n%s", signals)
	}
	changed := plan(codexWantsQuery([]codexWant{{id: "a", after: codexSignal{MaxRollout: 3, MaxUpdate: 4}, again: []int64{2}}, {id: "b", whole: true}}, true))
	for _, want := range []string{
		"SEARCH i USING INDEX idx_thread_items_page (thread_id=? AND rollout_ordinal>?)",
		"SEARCH i USING INDEX idx_thread_items_updated_page (thread_id=? AND updated_at_ordinal>?)",
		"SEARCH i USING INDEX idx_thread_items_page (thread_id=? AND rollout_ordinal=?)",
	} {
		if !strings.Contains(changed, want) {
			t.Fatalf("the changed rows are not found by the indexes: no %q in\n%s", want, changed)
		}
	}
	if strings.Contains(changed, "SCAN i") || strings.Contains(changed, "SCAN t") {
		t.Fatalf("a statement for a few threads goes through every row:\n%s", changed)
	}
}
