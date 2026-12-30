package sessionrecords

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// An answer about a cloud session holds what is no part of the conversation,
// such as the session's to-do list. None of it is read back, wherever the
// parts are cut and whichever way they are read, and the rest is as it was.
func TestClaudeContentLeavesOutTheAnswersAboutCloudSessions(t *testing.T) {
	const todo = "Order the cake for Mina"
	secret := suspectedValue("in an answer", 40)
	whole := func(id string) string {
		raw, _ := json.Marshal(map[string]any{"ccr": map[string]any{"id": id, "title": "Main work session", "tasks": []any{map[string]any{"content": todo + " " + secret}}}, "artifacts": []any{todo}})
		return string(raw)
	}
	call := func(record, id, tool string) string {
		return claudeContentLine(t, "assistant", record, []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": map[string]any{"command": "make"}}})
	}
	answer := func(record, id string, content any, failed bool) string {
		block := map[string]any{"type": "tool_result", "tool_use_id": id, "content": content}
		if failed {
			block["is_error"] = true
		}
		return claudeContentLine(t, "user", record, []any{block})
	}
	text := func(text string) []any { return []any{map[string]any{"type": "text", "text": text}} }
	root := t.TempDir()
	path := filepath.Join(root, "session-1.jsonl")
	writeClaudeContent(t, path,
		claudeContentLine(t, "user", "m01", "what is this session called?"),
		call("m02", "own", claudeGetSessionTool),
		answer("m03", "own", text(whole(remoteOwn)), false),
		// Another session's comes in a frame, and is none cxt can read.
		call("m04", "other", claudeGetSessionTool),
		answer("m05", "other", text("<other-session>"+whole(remoteOther)+"</other-session>"), false),
		call("m06", "renamed", claudeSetTitleTool),
		answer("m07", "renamed", whole(remoteOwn), false),
		call("m08", "refused", claudeGetSessionTool),
		answer("m09", "refused", "Error: too long, the beginning is "+todo+" "+secret, true),
		// Not among the calls of the conversation, and known by its form.
		answer("m10", "gone", text(whole(remoteOwn)), false),
		call("m11", "command", "Bash"),
		answer("m12", "command", `{"ccr": "built"}`, false),
		claudeContentLine(t, "assistant", "m13", "It is called Main work session."),
		claudeContentLine(t, "user", "m14", "thanks"))
	ids := []string{"m01", "m02", "m03", "m04", "m05", "m06", "m07", "m08", "m09", "m10", "m11", "m12", "m13", "m14"}
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}
	index := NewClaudeLineIndex()
	index.LookAs(root)
	readClaudeFileAtOnce(path, nil, index)
	ctx := context.Background()
	check := func(name string, read domain.SessionPartsRead, err error) {
		t.Helper()
		if err != nil || len(read.Missing) != 0 {
			t.Fatalf("%s: missing %v, %v", name, read.Missing, err)
		}
		conversation := domain.SessionPartsConversation(read.Parts)
		raw, _ := json.Marshal(conversation)
		if strings.Contains(string(raw), "cake") || strings.Contains(string(raw), secret) {
			t.Errorf("%s: the conversation holds an answer: %s", name, raw)
		}
		var given []any
		for _, event := range conversation.Events {
			if event.Kind == domain.EventToolResult {
				given = append(given, event.Output)
			}
			if event.IsError != (event.CallID == "refused" && event.Kind == domain.EventToolResult) {
				t.Errorf("%s: %s failed: %v", name, event.CallID, event.IsError)
			}
		}
		const out = claudeAnswerLeftOut
		if want := []any{out, out, out, out, out, `{"ccr": "built"}`}; !reflect.DeepEqual(given, want) {
			t.Errorf("%s: %v", name, given)
		}
		if !strings.Contains(string(raw), "It is called Main work session.") || len(conversation.Events) != len(ids) {
			t.Errorf("%s: %d events: %s", name, len(conversation.Events), raw)
		}
	}
	for _, size := range []int{1, 700, 1 << 20} {
		reader := NewClaudeContent()
		reader.partBytes = size
		read, err := reader.ReadSessionParts(ctx, root, records, ids, domain.SessionPartResume{})
		check("in turn", read, err)
		partsOfEveryResume(t, reader, root, records, ids, read)
		once := NewClaudeContent().ReadingAtOnce().WithLineIndex(index)
		once.partBytes = size
		read, err = once.ReadSessionParts(ctx, root, records, ids, domain.SessionPartResume{})
		check("at once", read, err)
	}
	// Nobody is asked about a string that is not uploaded.
	hits, read, err := NewClaudeContent().WithoutPatternScrub().WithLineIndex(index).SuspectedIn(ctx, root, records, ids)
	if err != nil || !read || len(hits) != 0 {
		t.Errorf("strings to ask about: %v, %v, %v", hits, read, err)
	}
	found := capture.SuspectedInDoc(domain.CIRDocument{Events: []domain.Event{{Kind: domain.EventToolResult, Output: whole(remoteOwn)}}}, root)
	if _, asked := found[secret]; !asked {
		t.Errorf("the invented string is not one that is asked about: %v", found)
	}
}
