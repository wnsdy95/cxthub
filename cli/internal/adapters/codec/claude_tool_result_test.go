package codec

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// refusedAgentResultCIR is the CIR the codec writes for the result of an
// Agent call the tool refused. frontend/web/tests/agent-exchange.test.ts reads
// this same event with delegateResultOf, so the two are changed together.
const refusedAgentResultCIR = `{"call_id":"toolu_R1","is_error":true,"kind":"tool_result","output":"<tool_use_error>Agent type 'reviewr' not found. Available agents: general-purpose</tool_use_error>","seq":1,"ts":"2031-01-02T03:04:05.000Z"}`

func claudeToolResultLine(t *testing.T, block map[string]any) string {
	t.Helper()
	return claudeUserText(t, []any{block}, nil)
}

// toolResultErrors says, for each tool result block of the records, its call
// and whether it carries is_error, and with what value.
func toolResultErrors(t *testing.T, records []claudeOut) []string {
	t.Helper()
	var out []string
	for _, record := range records {
		var blocks []map[string]json.RawMessage
		if record.Message == nil || json.Unmarshal(record.Message.Content, &blocks) != nil {
			continue
		}
		for _, block := range blocks {
			if string(block["type"]) != `"tool_result"` {
				continue
			}
			mark, ok := block["is_error"]
			if !ok {
				mark = []byte("absent")
			}
			out = append(out, strings.Trim(string(block["tool_use_id"]), `"`)+" "+string(mark))
		}
	}
	return out
}

// A tool result says when the tool refused or failed the call, and a fork
// writes that back: the web shows a refused Agent call as the tool's error,
// not as a report from a sub-agent that never ran.
func TestClaudeToolResultKeepsTheToolsError(t *testing.T) {
	call := claudeTestRecord(t, "assistant", map[string]any{"message": map[string]any{"role": "assistant", "content": []any{
		map[string]any{"type": "tool_use", "id": "toolu_R1", "name": "Agent", "input": map[string]any{"description": "Review the parser", "subagent_type": "reviewr", "prompt": "Review the parser change."}},
	}}})
	lines := []string{
		call,
		claudeToolResultLine(t, map[string]any{"type": "tool_result", "tool_use_id": "toolu_R1", "is_error": true,
			"content": "<tool_use_error>Agent type 'reviewr' not found. Available agents: general-purpose</tool_use_error>"}),
		claudeToolResultLine(t, map[string]any{"type": "tool_result", "tool_use_id": "toolu_B1", "content": "ok"}),
		claudeToolResultLine(t, map[string]any{"type": "tool_result", "tool_use_id": "toolu_B2", "content": "ok", "is_error": false}),
	}
	errors := func(doc domain.CIRDocument) []string {
		var out []string
		for _, event := range doc.Events {
			if event.Kind == domain.EventToolResult {
				out = append(out, event.CallID+" "+map[bool]string{true: "error", false: "ok"}[event.IsError])
			}
		}
		return out
	}
	first, _ := decodeClaudeTest(t, lines...)
	want := []string{"toolu_R1 error", "toolu_B1 ok", "toolu_B2 ok"}
	if got := errors(first); !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded: %v, want %v", got, want)
	}
	raw, err := json.Marshal(first.Events[1])
	if err != nil {
		t.Fatal(err)
	}
	var gotCIR, wantCIR any
	if err := json.Unmarshal(raw, &gotCIR); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(refusedAgentResultCIR), &wantCIR); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotCIR, wantCIR) {
		t.Fatalf("the refused call's result as CIR:\n got %s\nwant %s", raw, refusedAgentResultCIR)
	}

	records, wire := encodeClaudeTest(t, first)
	if got, want := toolResultErrors(t, records), []string{"toolu_R1 true", "toolu_B1 absent", "toolu_B2 absent"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("written back: %v, want %v\n%s", got, want, wire)
	}
	second, _ := decodeClaudeTest(t, strings.Split(strings.TrimSpace(string(wire)), "\n")...)
	if got := errors(second); !reflect.DeepEqual(got, want) {
		t.Fatalf("after a fork: %v, want %v", got, want)
	}
}
