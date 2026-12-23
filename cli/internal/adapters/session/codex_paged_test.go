package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

const pagedTestOlder = `{"timestamp":"2031-01-02T03:00:00.000Z","type":"session_meta","payload":{"id":"source","originator":"cxt","cwd":"/work"}}
{"timestamp":"2031-01-02T03:00:00.000Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"<b> cut in the middle"}]}}
{"timestamp":"2031-01-02T03:00:00.000Z","type":"event_msg","payload":{"type":"agent_message","message":"<b> cut in the middle"}}
{"timestamp":"2031-01-02T03:00:01.000Z","type":"response_item","payload":{"type":"function_call","name":"look","arguments":"{\"a\":1}","call_id":"c1"}}
{"timestamp":"2031-01-02T03:00:02.000Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"seen"},{"type":"input_image","image_url":"data:x"}]}}
{"timestamp":"2031-01-02T03:00:03.000Z","type":"response_item","payload":{"type":"function_call","name":"look","arguments":"not an object","call_id":"c2"}}
{"timestamp":"2031-01-02T03:00:04.000Z","type":"event_msg","payload":{"type":"user_message","message":"go on"}}
`

// A Codex that keeps a history database is given a paginated session, any
// other the older form; and what the model is given is the same in both.
func TestACodexSessionIsWrittenAsItsCodexKeepsThem(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("CODEX_HOME", "")
	read := func() (string, []map[string]any) {
		path, resume, err := NewCodexMaterializer().Materialize(context.Background(), []byte(pagedTestOlder), "/work")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var lines []map[string]any
		for _, text := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var line map[string]any
			if err := json.Unmarshal([]byte(text), &line); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		return strings.TrimPrefix(resume, "codex resume "), lines
	}
	_, older := read()
	if meta := older[0]["payload"].(map[string]any); meta["history_mode"] != nil || older[0]["ordinal"] != nil || len(older) != 7 {
		t.Errorf("a Codex without a history database is given %v", older)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "thread_history_1.sqlite"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	id, paged := read()
	if meta := paged[0]["payload"].(map[string]any); meta["history_mode"] != "paginated" || meta["id"] != id {
		t.Errorf("first line %v", paged[0])
	}
	model := func(lines []map[string]any) string {
		var all []any
		for _, line := range lines {
			if line["type"] == "response_item" {
				all = append(all, line["payload"])
			}
		}
		raw, _ := json.Marshal(all)
		return string(raw)
	}
	if model(paged) != model(older) {
		t.Errorf("the model is given\n%s\nnot\n%s", model(paged), model(older))
	}
	var shape []string
	for number, line := range paged {
		if line["ordinal"] != float64(number) {
			t.Errorf("line %d is numbered %v", number, line["ordinal"])
		}
		payload := line["payload"].(map[string]any)
		if line["type"] != "event_msg" {
			continue
		}
		turn := strings.TrimPrefix(payload["turn_id"].(string), id)
		switch item, _ := payload["item"].(map[string]any); payload["type"] {
		case "item_completed":
			about := turn + " " + item["type"].(string)
			if item["type"] == "DynamicToolCall" {
				raw, _ := json.Marshal([]any{item["arguments"], item["status"], item["content_items"]})
				about += " " + string(raw)
			}
			shape = append(shape, about)
		default:
			shape = append(shape, turn+" "+payload["type"].(string))
		}
	}
	want := []string{"-1 task_started", "-1 AgentMessage", `-1 DynamicToolCall [{"a":1},"completed",[{"text":"seen","type":"inputText"},{"text":"[input_image]","type":"inputText"}]]`,
		`-1 DynamicToolCall ["not an object","failed",null]`, "-1 task_complete", "-2 task_started", "-2 UserMessage", "-2 task_complete"}
	if strings.Join(shape, "\n") != strings.Join(want, "\n") {
		t.Errorf("turns:\n%s\nnot\n%s", strings.Join(shape, "\n"), strings.Join(want, "\n"))
	}
}
