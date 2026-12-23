package sessionrecords

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
)

const rolloutTestID = "0a0a0a0a-0000-4000-8000-000000000001"

func rolloutTestLine(kind, payload string) string {
	return `{"timestamp":"2031-01-02T03:00:00.000Z","type":"` + kind + `","payload":` + payload + "}\n"
}

// rolloutTestFile is a session file as cxt 0.5.0 wrote it, with extra lines.
func rolloutTestFile(t *testing.T, head string, lines ...string) string {
	t.Helper()
	if head == "" {
		head = `{"id":"` + rolloutTestID + `","originator":"cxt","cwd":"/work/app"}`
	}
	path := filepath.Join(t.TempDir(), "rollout-2031-01-02T03-00-00-"+rolloutTestID+".jsonl")
	if err := os.WriteFile(path, []byte(rolloutTestLine("session_meta", head)+strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var (
	rolloutTestCopied = []string{
		rolloutTestLine("event_msg", `{"type":"user_message","message":"<local-command-caveat>Caveat: written by the tool.</local-command-caveat>"}`),
		rolloutTestLine("event_msg", `{"type":"user_message","message":"the old question"}`),
		rolloutTestLine("response_item", `{"type":"function_call","name":"shell","arguments":"{\"command\":\"git commit\"}","call_id":"old"}`),
		rolloutTestLine("response_item", `{"type":"function_call_output","call_id":"old","output":"[main abc1234] old commit"}`),
	}
	rolloutTestTurn = rolloutTestLine("event_msg", `{"type":"task_started","turn_id":"t1"}`)
)

func TestALegacyRolloutOfCxtIsReadWhole(t *testing.T) {
	lines := append(append([]string{}, rolloutTestCopied...), rolloutTestTurn,
		rolloutTestLine("event_msg", `{"type":"user_message","message":"look","images":["data:x"],"local_images":["/tmp/a.png"]}`),
		rolloutTestLine("response_item", `{"type":"reasoning","summary":[{"type":"summary_text","text":"thinking"}]}`),
		rolloutTestLine("response_item", `{"type":"local_shell_call","call_id":"c1","action":{"type":"exec","command":["git","commit"],"working_directory":"sub"}}`),
		rolloutTestLine("response_item", `{"type":"function_call_output","call_id":"c1","output":"{\"output\":\"[main def5678] new\",\"metadata\":{\"exit_code\":3}}"}`),
		rolloutTestLine("response_item", `{"type":"custom_tool_call","name":"apply_patch","call_id":"c2","input":"*** Begin Patch"}`),
		rolloutTestLine("response_item", `{"type":"custom_tool_call_output","call_id":"c2","output":"patched"}`),
		rolloutTestLine("response_item", `{"type":"web_search_call","action":{"type":"search","query":"parsers"}}`),
		rolloutTestLine("response_item", `{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"sleep 9\"}","call_id":"c3"}`),
		rolloutTestLine("event_msg", `{"type":"turn_aborted","turn_id":"t1"}`),
		rolloutTestLine("compacted", `{"message":"","replacement_history":[]}`),
		// Codex is in the middle of writing this one.
		`{"timestamp":"2031-01-02T03:00:09.000Z","type":"event_msg","payl`)
	items, err := readCodexRollout(rolloutTestFile(t, "", lines...), rolloutTestID)
	if err != nil {
		t.Fatal(err)
	}
	var ids, kinds []string
	commands := map[string][]string{}
	for _, item := range items {
		var body struct {
			Type     string `json:"type"`
			Command  string `json:"command"`
			Status   string `json:"status"`
			ExitCode *int   `json:"exitCode"`
		}
		if err := json.Unmarshal(item.content.JSON, &body); err != nil {
			t.Fatal(err)
		}
		ids, kinds = append(ids, item.item.ID), append(kinds, body.Type)
		for _, command := range item.item.Commands {
			commands[body.Command+" "+body.Status] = append(command.Tokens, command.Folder)
		}
		if item.item.ID == "t1/c1" && (body.ExitCode == nil || *body.ExitCode != 3) {
			t.Errorf("exit code of %s", item.content.JSON)
		}
	}
	copied := rolloutTestID + "-copied/"
	if want := []string{copied + "line-2", copied + "line-3", copied + "old", "t1/line-7", "t1/line-8", "t1/c1", "t1/c2", "t1/line-13", "t1/c3"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("records %v, not %v", ids, want)
	}
	if want := []string{"hookPrompt", "userMessage", "dynamicToolCall", "userMessage", "reasoning", "commandExecution", "dynamicToolCall", "webSearch", "commandExecution"}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("kinds %v, not %v", kinds, want)
	}
	// The command of the copied part is none of this session's.
	if want := map[string][]string{"git commit completed": {"def5678", platform.FolderKey(filepath.Join("/work/app", "sub"))}, "sleep 9 failed": {platform.FolderKey("/work/app")}}; !reflect.DeepEqual(commands, want) {
		t.Errorf("commands %v, not %v", commands, want)
	}
}

func TestALegacyRolloutIsReadWholeOrNotAtAll(t *testing.T) {
	used := func(more ...string) []string {
		return append(append(append([]string{}, rolloutTestCopied...), rolloutTestTurn), more...)
	}
	for name, test := range map[string]struct {
		head  string
		lines []string
		want  string // of the error; "" for none
		ours  bool
	}{
		"another program's file":  {head: `{"id":"` + rolloutTestID + `","originator":"codex_cli_rs"}`, lines: used()},
		"another thread's file":   {head: `{"id":"other","originator":"cxt"}`, lines: used()},
		"a paginated file":        {head: `{"id":"` + rolloutTestID + `","originator":"cxt","history_mode":"paginated"}`, lines: used()},
		"a session never resumed": {lines: rolloutTestCopied, ours: true},
		"an unknown record":       {lines: used(rolloutTestLine("response_item", `{"type":"spoken_reply","text":"kept words"}`)), want: "spoken_reply", ours: true},
		"an unknown kind of line": {lines: used(rolloutTestLine("side_talk", `{}`)), want: "side_talk", ours: true},
		"a name that is a text":   {lines: used(rolloutTestLine("kept words", `{}`)), want: "without a readable name", ours: true},
		"a line that is damaged":  {lines: used("kept words\n", rolloutTestTurn), want: "line 7", ours: true},
		"an item of a later form": {lines: used(rolloutTestLine("event_msg", `{"type":"item_completed","item":{"type":"AgentMessage"}}`)), want: "an item", ours: true},
	} {
		items, err := readCodexRollout(rolloutTestFile(t, test.head, test.lines...), rolloutTestID)
		if len(items) != 0 {
			t.Errorf("%s: %d records were read", name, len(items))
		}
		switch {
		case !test.ours:
			if !errors.Is(err, errCodexNotOurs) {
				t.Errorf("%s: %v", name, err)
			}
		case test.want == "" && err != nil, test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)), err != nil && strings.Contains(err.Error(), "kept words"):
			t.Errorf("%s: %v", name, err)
		}
	}
}
