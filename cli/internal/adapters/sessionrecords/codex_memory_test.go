package sessionrecords

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

const codexSummaryLine = domain.CodexSummaryPrefix + ". Here is the summary produced by the other language model:\n"

// codexCompactedLine is the record Codex keeps a compaction in, at ordinal of
// the session file.
func codexCompactedLine(ordinal int, message string) string {
	raw, _ := json.Marshal(map[string]any{"message": message, "replacement_history": []any{map[string]any{"type": "message", "role": "user",
		"content": []any{map[string]any{"type": "input_text", "text": strings.Repeat("kept ", 80_000)}}}}})
	return fmt.Sprintf(`{"timestamp":"2031-01-02T03:04:05.000Z","ordinal":%d,"type":"compacted","payload":%s}`, ordinal, raw) + "\n"
}

// What Codex wrote when it compacted a conversation is given at the place of
// the compaction, and nothing where there is no such text to read.
func TestACodexCompactionIsReadWithItsSummary(t *testing.T) {
	const thread = "0a0a0a0a-0000-4000-8000-000000000001"
	say := func(id string, ordinal int, text string) string {
		return codexContentInsert(thread, "t", id, ordinal, map[string]any{"type": "agentMessage", "text": text})
	}
	compacted := func(id string, ordinal int) string {
		return codexContentInsert(thread, "t", id, ordinal, map[string]any{"type": "contextCompaction"})
	}
	home := codexContentHome(t, say("a", 2, "The limit stays at 30.")+compacted("first", 12)+say("b", 14, "On it.")+
		compacted("sealed", 22)+compacted("bare", 24)+compacted("other", 32)+compacted("last", 42)+
		// A message that names the kind is none.
		say("c", 44, `"type":"contextCompaction"`))
	folder := filepath.Join(home, "sessions", "2031", "01", "02")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("padding ", 90_000)
	file := `{"timestamp":"2031-01-02T03:04:05.000Z","ordinal":0,"type":"session_meta","payload":{"id":"` + thread + `"}}` + "\n" +
		`{"timestamp":"2031-01-02T03:04:05.000Z","ordinal":1,"type":"event_msg","payload":{"message":"` + long + `\"type\":\"compacted\""}}` + "\n" +
		codexCompactedLine(8, codexSummaryLine+"An attempt that was given up.") +
		codexCompactedLine(10, codexSummaryLine+"The limit stays at 30, and synthetic-listed-value-123 is the key.") +
		// Compacted by a service that gives back nothing to read.
		codexCompactedLine(20, "") +
		// Not a text Codex writes there.
		codexCompactedLine(30, "Please compact.") +
		codexCompactedLine(40, codexSummaryLine+"The limit is 40 now.") +
		`{"timestamp":"2031-01-02T03:04:05.000Z","ordinal":41,"type":"compacted","payload":{"message":"` + codexSummaryLine[:40]
	path := filepath.Join(folder, "rollout-2031-01-02T03-04-05-"+thread+".jsonl")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".cxtsecrets"), []byte("synthetic-listed-value-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids := []string{"t/a", "t/first", "t/b", "t/sealed", "t/bare", "t/other", "t/last", "t/c"}
	texts := func(ids []string) (texts []string) {
		t.Helper()
		read, err := NewCodexContent(home).ReadSessionParts(context.Background(), dir, domain.SessionRecordRanges{Provider: domain.ProviderCodex, ID: thread}, ids, domain.SessionPartResume{})
		if err != nil || len(read.Missing) != 0 {
			t.Fatalf("%v, missing %v", err, read.Missing)
		}
		doc := domain.SessionPartsConversation(read.Parts)
		if len(doc.Events) != len(ids) {
			t.Fatalf("%d records gave %d events", len(ids), len(doc.Events))
		}
		for _, event := range doc.Events {
			text := event.Role + ": " + event.Blocks[0].Text
			if event.CompactSummary != (event.Role == "user") {
				t.Errorf("marked as the tool's summary: %v: %.80s", event.CompactSummary, text)
			}
			if summary := domain.CompactionSummaryMessage(event); summary != event.CompactSummary {
				t.Errorf("a commit's summary takes it for the tool's: %v: %.80s", summary, text)
			}
			texts = append(texts, strings.ReplaceAll(text, codexSummaryLine, "…"))
		}
		return texts
	}
	const note = "system: Codex compacted the conversation here."
	want := []string{"assistant: The limit stays at 30.", "user: …The limit stays at 30, and {this is deleted by security policy} is the key.", "assistant: On it.",
		note, note, note, "user: …The limit is 40 now.", `assistant: "type":"contextCompaction"`}
	if got := texts(ids); !reflect.DeepEqual(got, want) {
		t.Errorf("read:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The rest of a conversation, whose earlier compactions are not read again.
	if got := texts(ids[5:]); !reflect.DeepEqual(got, want[5:]) {
		t.Errorf("read on:\n%s", strings.Join(got, "\n"))
	}
	// Without its file the conversation is read as it was before.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	want[1], want[6] = note, note
	if got := texts(ids); !reflect.DeepEqual(got, want) {
		t.Errorf("without the session file:\n%s", strings.Join(got, "\n"))
	}
}

// The real Codex compacts a conversation with a model provider that is a
// server of this test, and cxt reads what it wrote. It runs as
// TestWhatTheCodexProgramWritesIsWhatCxtReads does.
func TestTheCodexProgramKeepsTheSummaryItCompactsTo(t *testing.T) {
	program := os.Getenv("CXT_CODEX_BIN")
	if program == "" {
		t.Skip("CXT_CODEX_BIN names no Codex program")
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 program not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked, _ := io.ReadAll(r.Body)
		answer := "Understood."
		if strings.Contains(string(asked), "CONTEXT CHECKPOINT COMPACTION") {
			answer = "The limit stays at 30."
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": "r"}},
			{"type": "response.output_item.done", "output_index": 0, "item": map[string]any{"type": "message", "id": "m", "role": "assistant", "status": "completed",
				"content": []any{map[string]any{"type": "output_text", "text": answer, "annotations": []any{}}}}},
			{"type": "response.completed", "response": map[string]any{"id": "r", "usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
		} {
			raw, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
		}
	}))
	defer provider.Close()
	home, work := t.TempDir(), t.TempDir()
	config := fmt.Sprintf("model = \"synthetic\"\nmodel_provider = \"local\"\napproval_policy = \"never\"\n[model_providers.local]\nname = \"local\"\nbase_url = %q\nwire_api = \"responses\"\n", provider.URL+"/v1")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	call, stop := codexAppServer(t, ctx, program, append(os.Environ(), "CODEX_HOME="+home, "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1"))
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(call("thread/start", map[string]any{"cwd": work}), &started); err != nil || started.Thread.ID == "" {
		t.Fatalf("thread/start: %v", err)
	}
	// await reads the thread's items until the last is of a kind.
	await := func(kind string) (ids []string) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			history := latestVersionedFile(home, "thread_history_", ".sqlite")
			if history == "" {
				continue
			}
			ids = nil
			last := ""
			if err := sqliteProgramRows(ctx, history, "SELECT turn_id, item_id, item_json FROM thread_items ORDER BY rollout_ordinal", func(raw json.RawMessage) error {
				var row codexContentRow
				if err := json.Unmarshal(raw, &row); err != nil {
					return err
				}
				ids, last = append(ids, row.TurnID+"/"+row.ItemID), row.ItemJSON
				return nil
			}); err == nil && strings.Contains(last, `"type":"`+kind+`"`) {
				return ids
			}
		}
		t.Fatalf("Codex kept no %s", kind)
		return nil
	}
	call("turn/start", map[string]any{"threadId": started.Thread.ID, "input": []any{map[string]any{"type": "text", "text": "Keep the limit at 30."}}})
	await("agentMessage")
	call("thread/compact/start", map[string]any{"threadId": started.Thread.ID})
	ids := await("contextCompaction")
	stop()
	read, err := NewCodexContent(home).ReadSessionParts(ctx, t.TempDir(), domain.SessionRecordRanges{Provider: domain.ProviderCodex, ID: started.Thread.ID}, ids, domain.SessionPartResume{})
	if err != nil {
		t.Fatal(err)
	}
	events := domain.SessionPartsConversation(read.Parts).Events
	if last := events[len(events)-1]; !last.CompactSummary || !strings.HasPrefix(last.Blocks[0].Text, domain.CodexSummaryPrefix) || !strings.HasSuffix(last.Blocks[0].Text, "The limit stays at 30.") {
		t.Errorf("the compaction is read as %s: %.300s", last.Role, last.Blocks[0].Text)
	}
}
