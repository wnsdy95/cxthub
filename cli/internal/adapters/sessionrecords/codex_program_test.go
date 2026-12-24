package sessionrecords

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// TestWhatTheCodexProgramWritesIsWhatCxtReads runs a real Codex program and
// compares what it writes and publishes with what cxt reads. It is for the
// person who maintains the Codex reader, on a new Codex release:
//
//	CXT_CODEX_BIN=/path/to/codex go test ./internal/adapters/sessionrecords/ -run CodexProgram -v
//
// Codex is given a home directory of its own under the test's temporary
// directory. It needs no login: no model is asked anything. Without
// CXT_CODEX_BIN the test does not run, because no test should start another
// program that nobody named.
func TestWhatTheCodexProgramWritesIsWhatCxtReads(t *testing.T) {
	program := os.Getenv("CXT_CODEX_BIN")
	if program == "" {
		t.Skip("CXT_CODEX_BIN names no Codex program")
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 program not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	home, work := t.TempDir(), t.TempDir()
	if resolved, err := filepath.EvalSymlinks(work); err == nil {
		work = resolved
	}
	environment := append(os.Environ(), "CODEX_HOME="+home)

	// Codex creates its databases and one thread that starts in work.
	call, stop := codexAppServer(t, ctx, program, environment)
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(call("thread/start", map[string]any{"cwd": work}), &started); err != nil || started.Thread.ID == "" {
		t.Fatalf("thread/start: %v", err)
	}
	call("thread/inject_items", map[string]any{"threadId": started.Thread.ID, "items": []any{
		map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "synthetic"}}},
	}})
	// Codex writes its thread list a moment after it answers.
	scope := domain.SessionRecordScope{Folders: []string{work}}
	identity := func(value string) string { return value }
	var batch domain.SessionRecordBatch
	var err error
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		batch, err = NewCodexRecords(home, identity).ReadSessionRecords(ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Sessions) > 0 || time.Now().After(deadline) {
			break
		}
	}
	stop()

	// 1. The databases are laid out the way cxt reads them.
	if differences := CodexLayoutDifferences(ctx, home, nil); len(differences) != 0 {
		t.Errorf("this Codex keeps its threads another way than cxt reads them: %v", differences)
	}
	// 2. The thread Codex started is read as a session of the folder.
	if len(batch.Unread) != 0 || len(batch.Sessions) != 1 || batch.Sessions[0].ID != started.Thread.ID || batch.Sessions[0].StartFolder != work {
		t.Errorf("the thread %s was not read as a session of %s: %+v", started.Thread.ID, work, batch)
	}
	// The read cache gives the same, from its own statements, and reads
	// nothing again when nothing changed. Its statements find the rows that
	// changed by the indexes this Codex creates, and every one of them runs
	// against its databases: one that did not would make the cache give way
	// to a whole read at every run.
	cache := t.TempDir()
	counted := &codexCounter{}
	counted.reset()
	cached := NewCodexRecords(home, identity).WithCache(cache)
	cached.rows = counted.wrap(sqliteProgramRows)
	for round := 0; round < 2; round++ {
		got, err := cached.ReadSessionRecords(ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		sameCodexBatch(t, "the cached read of this Codex's databases", got, batch)
	}
	if counted.statements["everything"] != 1 || counted.statements["full items"] != 0 {
		t.Errorf("the cache did not answer by itself: %s", counted)
	}
	history := latestVersionedFile(home, "thread_history_", ".sqlite")
	plan, err := exec.CommandContext(ctx, "sqlite3", "-readonly", history, "EXPLAIN QUERY PLAN "+
		codexWantsQuery([]codexWant{{id: started.Thread.ID, after: codexSignal{MaxRollout: 1, MaxUpdate: 1}}}, true)).CombinedOutput()
	if err != nil || !strings.Contains(string(plan), "idx_thread_items_page (thread_id=? AND rollout_ordinal>?)") ||
		!strings.Contains(string(plan), "idx_thread_items_updated_page (thread_id=? AND updated_at_ordinal>?)") {
		t.Errorf("this Codex does not index what the cache reads changed rows by: %v\n%s", err, plan)
	}
	// 3. Every kind of item this Codex publishes is one cxt reads by its
	// fields. A kind that is not is still uploaded, carried whole; listing it
	// here is how a maintainer learns that a rule could be written for it.
	schema := filepath.Join(t.TempDir(), "schema")
	generate := exec.CommandContext(ctx, program, "app-server", "generate-json-schema", "--out", schema)
	generate.Env = environment
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate-json-schema: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(schema, "v2", "ThreadItemsListResponse.json"))
	if err != nil {
		t.Fatalf("Codex no longer publishes the answer of thread/items/list: %v", err)
	}
	var published struct {
		Definitions struct {
			ThreadItem struct {
				OneOf []struct {
					Properties struct {
						Type struct {
							Enum []string `json:"enum"`
						} `json:"type"`
					} `json:"properties"`
				} `json:"oneOf"`
			} `json:"ThreadItem"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(raw, &published); err != nil || len(published.Definitions.ThreadItem.OneOf) == 0 {
		t.Fatalf("the published shape of a thread item was not understood: %v", err)
	}
	var unknown []string
	for _, kind := range published.Definitions.ThreadItem.OneOf {
		for _, name := range kind.Properties.Type.Enum {
			if !codec.CodexItemTypeKnown(name) {
				unknown = append(unknown, name)
			}
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		t.Errorf("this Codex publishes kinds of item cxt has no rule for, which it carries whole: %v", unknown)
	}
	version, _ := exec.CommandContext(ctx, program, "--version").Output()
	t.Logf("checked against %s", strings.TrimSpace(string(version)))
}

// codexAppServer starts "codex app-server" and answers how to call it and how
// to end it.
func codexAppServer(t *testing.T, ctx context.Context, program string, environment []string) (call func(method string, params any) json.RawMessage, stop func()) {
	t.Helper()
	server := exec.CommandContext(ctx, program, "app-server")
	server.Env = environment
	stdin, err := server.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReaderSize(stdout, 1<<20)
	next := 0
	call = func(method string, params any) json.RawMessage {
		t.Helper()
		next++
		request, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": next, "method": method, "params": params})
		if _, err := stdin.Write(append(request, '\n')); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				t.Fatalf("%s: Codex gave no answer: %v", method, err)
			}
			var answer struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(line, &answer) != nil || answer.ID == nil || *answer.ID != next {
				continue // a notification, or a request of Codex's own
			}
			if len(answer.Error) > 0 {
				t.Fatalf("%s: %s", method, answer.Error)
			}
			return answer.Result
		}
	}
	call("initialize", map[string]any{"clientInfo": map[string]any{"name": "cxt-test", "title": "cxt test", "version": "0"}})
	if _, err := stdin.Write([]byte(`{"jsonrpc":"2.0","method":"initialized"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	return call, func() {
		_ = stdin.Close()
		_ = server.Wait()
	}
}

// Codex names the turns of a thread it converts from a file without turns by
// their lines, so that two such threads hold the same identifiers, and cxt
// takes records of two threads as copies only when their time is the same too.
// So a fork of a converted thread must hold no copies, as Codex 0.171 and
// 0.180 write it, or copies with the time of what they copy.
func TestTheCodexProgramForksAConvertedThreadWithoutNewTimes(t *testing.T) {
	program := os.Getenv("CXT_CODEX_BIN")
	if program == "" {
		t.Skip("CXT_CODEX_BIN names no Codex program")
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 program not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	home, work := t.TempDir(), t.TempDir()
	if resolved, err := filepath.EvalSymlinks(work); err == nil {
		work = resolved
	}
	environment := append(os.Environ(), "CODEX_HOME="+home)
	const thread = "0a0a0a0a-0000-4000-8000-000000000001"
	folder := filepath.Join(home, "sessions", "2031", "01", "02")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	var file strings.Builder
	for _, line := range []struct {
		at, kind string
		payload  map[string]any
	}{
		{"00", "session_meta", map[string]any{"id": thread, "session_id": thread, "timestamp": "2031-01-02T03:00:00.000Z", "cwd": work, "originator": "codex_cli_rs", "cli_version": "0.0.0", "source": "cli", "model_provider": "openai"}},
		{"01", "response_item", map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "a question"}}}},
		{"01", "event_msg", map[string]any{"type": "user_message", "message": "a question", "images": []any{}, "local_images": []any{}, "text_elements": []any{}}},
		{"02", "response_item", map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "an answer"}}}},
		{"02", "event_msg", map[string]any{"type": "agent_message", "message": "an answer"}},
	} {
		raw, _ := json.Marshal(map[string]any{"timestamp": "2031-01-02T03:00:" + line.at + ".000Z", "type": line.kind, "payload": line.payload})
		file.Write(append(raw, '\n'))
	}
	if err := os.WriteFile(filepath.Join(folder, "rollout-2031-01-02T03-00-00-"+thread+".jsonl"), []byte(file.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	migrate := exec.CommandContext(ctx, program, "migrate-rollouts", "--apply")
	migrate.Env = environment
	if out, err := migrate.CombinedOutput(); err != nil {
		t.Fatalf("migrate-rollouts: %v\n%s", err, out)
	}
	call, stop := codexAppServer(t, ctx, program, environment)
	var forked struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(call("thread/fork", map[string]any{"threadId": thread}), &forked); err != nil || forked.Thread.ID == "" {
		t.Fatalf("thread/fork: %v", err)
	}
	stop()
	batch, err := NewCodexRecords(home, func(value string) string { return value }).ReadSessionRecords(ctx, domain.SessionRecordScope{Folders: []string{work}})
	if err != nil {
		t.Fatal(err)
	}
	items := map[string][]domain.RecordedItem{}
	for _, session := range batch.Sessions {
		items[session.ID] = session.Items
	}
	times := map[string]int64{}
	for _, item := range items[thread] {
		if !strings.HasPrefix(item.Turn, "rollout-") {
			t.Errorf("the converted thread's turn is named %s, not by its line", item.Turn)
		}
		times[item.ID] = item.AtMs
	}
	if len(times) != 2 {
		t.Fatalf("the converted thread holds %d records, not 2: %+v", len(times), batch)
	}
	copies, listed := items[forked.Thread.ID]
	if !listed {
		t.Errorf("the fork %s was not read: %+v", forked.Thread.ID, batch)
	}
	for _, item := range copies {
		if at, same := times[item.ID]; !same || at != item.AtMs {
			t.Errorf("the fork holds %s at %d, and the thread it was made of has it at %d (there: %v)", item.ID, item.AtMs, at, same)
		}
	}
}
