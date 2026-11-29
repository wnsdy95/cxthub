package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestToolEventHeadSaysWhatAToolRowDid(t *testing.T) {
	yes := true
	for _, scenario := range []struct {
		name  string
		event CIREvent
		want  string
	}{
		{"shell command, first line", CIREvent{Kind: EventToolCall, Input: map[string]any{"command": "\ngo test ./...\necho done", "description": "Run"}}, "go test ./..."},
		{"Codex cmd", CIREvent{Kind: EventToolCall, Input: map[string]any{"cmd": "make", "workdir": "/tmp"}}, "make"},
		{"argument list run by a shell", CIREvent{Kind: EventToolCall, Input: map[string]any{"command": []any{"bash", "-lc", "go vet ./..."}}}, "go vet ./..."},
		{"patch file", CIREvent{Kind: EventToolCall, Input: map[string]any{"input": "*** Begin Patch\n*** Update File: a/b.go\n@@\n-x\n+y\n*** End Patch"}}, "a/b.go"},
		{"path", CIREvent{Kind: EventToolCall, Input: map[string]any{"file_path": "/repo/a.go", "offset": 3.0}}, "/repo/a.go"},
		{"pattern", CIREvent{Kind: EventToolCall, Input: map[string]any{"pattern": "TODO\tnow"}}, "TODO now"},
		{"nothing to say", CIREvent{Kind: EventToolCall, Input: map[string]any{"limit": 3.0}}, ""},
		{"result line", CIREvent{Kind: EventToolResult, Output: "\n  FAIL: TestParser\nmore", IsError: &yes}, "FAIL: TestParser"},
		{"result blocks", CIREvent{Kind: EventToolResult, Output: []any{map[string]any{"type": "text", "text": "Done."}}}, "Done."},
		{"result object", CIREvent{Kind: EventToolResult, Output: map[string]any{"ok": true}}, ""},
		{"message", CIREvent{Kind: EventMessage, Blocks: []ContentBlock{{Type: "text", Text: "hi"}}}, ""},
	} {
		if got := ToolEventHead(scenario.event); got != scenario.want {
			t.Errorf("%s: got %q, want %q", scenario.name, got, scenario.want)
		}
	}
	long := ToolEventHead(CIREvent{Kind: EventToolResult, Output: strings.Repeat("é", 300)})
	if n := len([]rune(long)); n != ToolEventHeadRunes || !strings.HasSuffix(long, "…") {
		t.Fatalf("a long head is cut to %d runes with an ellipsis: %d %q", ToolEventHeadRunes, n, long)
	}
}

// A deferred tool row carries its head, its provider's tool name and whether
// it failed; one without them carries none of the three.
func TestDocViewDeferredToolEventCarriesItsHead(t *testing.T) {
	yes := true
	raw, err := json.Marshal(DocViewEvent{Event: CIREvent{Kind: EventToolResult, Seq: 3, IsError: &yes, ProviderToolName: "Bash"}, Index: 4, Deferred: true, Bytes: 200, Head: "FAIL"})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if json.Unmarshal(raw, &wire) != nil || wire["head"] != "FAIL" || wire["is_error"] != true || wire["provider_tool_name"] != "Bash" || wire["deferred"] != true {
		t.Fatal(string(raw))
	}
	raw, err = json.Marshal(DocViewEvent{Event: CIREvent{Kind: EventToolCall, Seq: 2, ToolName: "shell"}, Index: 3, Deferred: true, Bytes: 200})
	if err != nil || bytes.Contains(raw, []byte(`"head"`)) || bytes.Contains(raw, []byte(`"is_error"`)) || bytes.Contains(raw, []byte(`"provider_tool_name"`)) {
		t.Fatal(string(raw), err)
	}
}
