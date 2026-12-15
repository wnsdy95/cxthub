package sessionrecords

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func claudeContentLine(t *testing.T, kind, uuid string, content any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": kind, "uuid": uuid, "sessionId": "session-1", "timestamp": "2031-01-02T03:00:00.000Z",
		"cwd": "/work/app", "gitBranch": "main", "message": map[string]any{"role": kind, "content": content}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

func claudeContentKinds(events []domain.Event) []string {
	out := []string{}
	for _, event := range events {
		out = append(out, string(event.Kind))
	}
	return out
}

// claudeQueuedContentLine is a message Claude Code queued while the agent
// worked, as the attachment line it writes.
func claudeQueuedContentLine(t *testing.T, uuid, prompt string, origin map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": "attachment", "uuid": uuid, "sessionId": "session-1", "timestamp": "2031-01-02T03:00:00.000Z",
		"cwd": "/work/app", "attachment": map[string]any{"type": "queued_command", "prompt": prompt, "commandMode": "prompt", "origin": origin}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

func claudeContentTexts(events []domain.Event) []string {
	out := []string{}
	for _, event := range events {
		if event.Kind == domain.EventMessage {
			out = append(out, event.Blocks[0].Text)
		}
	}
	return out
}

func writeClaudeContent(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// partsOfEveryResume checks that going on after each sealed part of a whole
// read gives the rest of that read.
func partsOfEveryResume(t *testing.T, reader *ClaudeContent, dir string, records domain.SessionRecordRanges, ids []string, whole domain.SessionPartsRead) {
	t.Helper()
	for kept := 1; kept < len(whole.Parts); kept++ {
		from, held := claudePartsAfter(whole, kept)
		rest, err := reader.ReadSessionParts(context.Background(), dir, records, ids[held:], from)
		if err != nil || len(rest.Missing) != 0 || !reflect.DeepEqual(rest.Parts, whole.Parts[kept:]) {
			t.Fatalf("after %d parts (token %s): %d parts, missing %v, %v", kept, from.Token, len(rest.Parts), rest.Missing, err)
		}
	}
}

// A message Claude Code queued is no record: it is converted with the record
// after it and counted with it, so no record changes its place.
func TestClaudePartsReadQueuedMessagesWithTheNextRecord(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-1.jsonl")
	human := map[string]any{"kind": "human"}
	lines := []string{
		claudeContentLine(t, "user", "m0", "go"),
		claudeContentLine(t, "assistant", "a0", []any{map[string]any{"type": "tool_use", "id": "call-1", "name": "Bash", "input": map[string]any{"command": "make"}}}),
		claudeContentLine(t, "user", "u1", []any{map[string]any{"type": "tool_result", "tool_use_id": "call-1", "content": "built"}}),
		claudeQueuedContentLine(t, "q1", "also update the docs", human),
		`{"type":"attachment","uuid":"x1","timestamp":"2031-01-02T03:00:00.000Z","attachment":{"type":"deferred_tools_record","tools":["Read"]}}` + "\n",
		// A queued message written again under its identifier is read once.
		claudeQueuedContentLine(t, "q1", "also update the docs", human),
		claudeContentLine(t, "assistant", "a1", "on it"),
		// Queued before a record that belongs to another session: it goes
		// with that record, and with nothing here.
		claudeQueuedContentLine(t, "q2", "not this session's", human),
		claudeContentLine(t, "user", "z9", "an earlier session's record"),
		claudeContentLine(t, "user", "u2", "next"),
		claudeContentLine(t, "assistant", "a2", "done"),
		// Queued after the last record: it waits for the next one.
		claudeQueuedContentLine(t, "q3", "and the changelog", human),
	}
	writeClaudeContent(t, path, lines...)
	reader, ctx := NewClaudeContent(), context.Background()
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}
	ids := []string{"m0", "a0", "u1", "a1", "u2", "a2"}
	read, err := reader.ReadSessionParts(ctx, dir, records, ids, domain.SessionPartResume{})
	if err != nil || len(read.Missing) != 0 || len(read.Parts) != 1 {
		t.Fatalf("read: %+v %v", read, err)
	}
	part := read.Parts[0]
	if !reflect.DeepEqual(part.Counts, []int{1, 1, 1, 2, 1, 1}) {
		t.Fatalf("counts %v", part.Counts)
	}
	if texts := claudeContentTexts(part.Events); !reflect.DeepEqual(texts, []string{"go", "also update the docs", "on it", "next", "done"}) {
		t.Fatalf("messages %v", texts)
	}
	// The record that went on gives the waiting message with its own.
	writeClaudeContent(t, path, append(lines, claudeContentLine(t, "assistant", "a3", "and more"))...)
	grown, err := reader.ReadSessionParts(ctx, dir, records, append(append([]string(nil), ids...), "a3"), domain.SessionPartResume{})
	if err != nil || len(grown.Parts) != 1 || !reflect.DeepEqual(grown.Parts[0].Counts, []int{1, 1, 1, 2, 1, 1, 2}) {
		t.Fatalf("grown: %+v %v", grown.Parts, err)
	}
	if texts := claudeContentTexts(grown.Parts[0].Events); texts[len(texts)-2] != "and the changelog" {
		t.Fatalf("messages %v", texts)
	}
	// A record's size takes in what was queued before it: alone a1 is under
	// the limit, with its queued message it reaches it.
	sized := NewClaudeContent()
	sized.partBytes = len(lines[3]) + len(lines[6])
	if one, err := sized.ReadSessionParts(ctx, dir, records, []string{"a1"}, domain.SessionPartResume{}); err != nil || len(one.Parts) != 1 || !one.Parts[0].Sealed {
		t.Fatalf("a1 with its queued message: %+v %v", one.Parts, err)
	}
	// Read in parts, going on after any sealed part gives what one read gives.
	small := NewClaudeContent()
	small.partBytes = 256
	whole, err := small.ReadSessionParts(ctx, dir, records, ids, domain.SessionPartResume{})
	if err != nil || len(whole.Parts) < 3 {
		t.Fatalf("small parts: %d %v", len(whole.Parts), err)
	}
	var counts []int
	for _, part := range whole.Parts {
		counts = append(counts, part.Counts...)
	}
	if !reflect.DeepEqual(counts, []int{1, 1, 1, 2, 1, 1}) {
		t.Fatalf("counts over small parts %v", counts)
	}
	partsOfEveryResume(t, small, dir, records, ids, whole)
}

// One session written into two files is read from both: a record from the
// first file that holds it, the second file's own records after the first
// file's, and a place to go on from in either.
func TestClaudePartsReadASessionFromItsFiles(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "-work", "session-1.jsonl"), filepath.Join(dir, "-home", "session-1.jsonl")
	writeClaudeContent(t, first,
		claudeContentLine(t, "user", "r1", "start "+strings.Repeat("a", 100)),
		claudeContentLine(t, "assistant", "r2", "ok "+strings.Repeat("b", 100)),
		claudeQueuedContentLine(t, "q1", "queued in the first file", map[string]any{"kind": "human"}),
		claudeContentLine(t, "user", "r3", "the original "+strings.Repeat("c", 100)),
	)
	writeClaudeContent(t, second,
		// The copy the second file begins with, and what was queued before it.
		claudeQueuedContentLine(t, "q1", "queued in the first file", map[string]any{"kind": "human"}),
		claudeContentLine(t, "user", "r3", "the copy "+strings.Repeat("c", 100)),
		claudeQueuedContentLine(t, "q2", "queued in the second file", map[string]any{"kind": "human"}),
		claudeContentLine(t, "assistant", "r4", "going on "+strings.Repeat("d", 100)),
		claudeContentLine(t, "user", "r5", "last "+strings.Repeat("e", 100)),
	)
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: first, Continued: []string{second}}
	ids := []string{"r1", "r2", "r3", "r4", "r5"}
	reader, ctx := NewClaudeContent(), context.Background()
	read, err := reader.ReadSessionParts(ctx, dir, records, ids, domain.SessionPartResume{})
	if err != nil || len(read.Missing) != 0 || len(read.Parts) != 1 {
		t.Fatalf("read: %+v %v", read, err)
	}
	if !reflect.DeepEqual(read.Parts[0].Counts, []int{1, 1, 2, 2, 1}) {
		t.Fatalf("counts %v", read.Parts[0].Counts)
	}
	texts := claudeContentTexts(read.Parts[0].Events)
	if len(texts) != 7 || texts[2] != "queued in the first file" || !strings.HasPrefix(texts[3], "the original") || texts[4] != "queued in the second file" {
		t.Fatalf("messages %v", texts)
	}
	// Without the second file its records are missing, never skipped.
	if alone, err := reader.ReadSessionParts(ctx, dir, domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: first}, ids, domain.SessionPartResume{}); err != nil || !reflect.DeepEqual(alone.Missing, []string{"r4", "r5"}) {
		t.Fatalf("one file: missing %v %v", alone.Missing, err)
	}
	small := NewClaudeContent()
	small.partBytes = 200
	whole, err := small.ReadSessionParts(ctx, dir, records, ids, domain.SessionPartResume{})
	if err != nil || len(whole.Parts) < 4 {
		t.Fatalf("small parts: %d %v", len(whole.Parts), err)
	}
	// The place after r3 is in the first file; the place after r4 in the second.
	var files []int
	for _, part := range whole.Parts[:len(whole.Parts)-1] {
		var place claudeResume
		if err := json.Unmarshal([]byte(part.Token), &place); err != nil {
			t.Fatal(err)
		}
		files = append(files, place.File)
	}
	if files[0] != 0 || files[len(files)-1] != 1 {
		t.Fatalf("places in files %v", files)
	}
	partsOfEveryResume(t, small, dir, records, ids, whole)
	// A place in a file the session no longer has is no place to go on from.
	from, held := claudePartsAfter(whole, len(whole.Parts)-1)
	from.Token = strings.Replace(from.Token, `"file":1`, `"file":5`, 1)
	if rest, err := small.ReadSessionParts(ctx, dir, records, ids[held:], from); err != nil || !reflect.DeepEqual(rest.Parts, whole.Parts[len(whole.Parts)-1:]) {
		t.Fatalf("from a file that is not there: %+v %v", rest.Parts, err)
	}
}

// Only a queued message joins a record, and only a record the listing reads:
// one whose time cannot be read is no record there, so what was queued
// before it waits for the next record. Another attachment, however large,
// is neither read nor counted in a record's size.
func TestClaudePartsReadQueuedMessagesOnlyWithRecordsTheListingReads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-1.jsonl")
	unreadable, err := json.Marshal(map[string]any{"type": "user", "uuid": "rb", "sessionId": "session-1", "timestamp": "not a time",
		"cwd": "/work/app", "message": map[string]any{"role": "user", "content": "a record without a time"}})
	if err != nil {
		t.Fatal(err)
	}
	large := `{"type":"attachment","uuid":"x1","timestamp":"2031-01-02T03:00:00.000Z","attachment":{"type":"deferred_tools_record","tools":["` + strings.Repeat("Read", 2000) + `"]}}` + "\n"
	lines := []string{
		claudeContentLine(t, "user", "r1", "go"),
		large,
		claudeQueuedContentLine(t, "q1", "typed meanwhile", map[string]any{"kind": "human"}),
		string(unreadable) + "\n",
		claudeContentLine(t, "assistant", "r2", "on it"),
	}
	writeClaudeContent(t, path, lines...)

	// The listing reader takes the record without a time for none.
	listed := readClaudeFile(path, nil, true)
	var ids []string
	for _, item := range listed.items {
		ids = append(ids, item.ID)
	}
	if !reflect.DeepEqual(ids, []string{"r1", "r2"}) || listed.badEntries != 1 {
		t.Fatalf("listed %v, %d bad", ids, listed.badEntries)
	}
	reader := NewClaudeContent()
	// The records and the queued message reach no more than this.
	reader.partBytes = len(lines[0]) + len(lines[2]) + len(lines[4]) + 1
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}
	read, err := reader.ReadSessionParts(context.Background(), dir, records, ids, domain.SessionPartResume{})
	if err != nil || len(read.Missing) != 0 || len(read.Parts) != 1 {
		t.Fatalf("read: %+v %v", read, err)
	}
	part := read.Parts[0]
	if !reflect.DeepEqual(part.Counts, []int{1, 2}) || part.Sealed {
		t.Fatalf("counts %v, sealed %v", part.Counts, part.Sealed)
	}
	if texts := claudeContentTexts(part.Events); !reflect.DeepEqual(texts, []string{"go", "typed meanwhile", "on it"}) {
		t.Fatalf("messages %v", texts)
	}
}

// The codec's count of every line becomes a count of every record only when
// the lines are the records and the lines queued before them.
func TestClaudeLeadCountsFoldOnlyWhatTheLinesAre(t *testing.T) {
	lines := map[string]claudeRecordLine{"r1": {}, "r2": {leads: 2}}
	ids := []string{"r1", "r2"}
	if counts, ok := foldLeadCounts([]int{3, 1, 0, 2}, ids, lines); !ok || !reflect.DeepEqual(counts, []int{3, 3}) {
		t.Fatalf("folded %v %v", counts, ok)
	}
	for _, perLine := range [][]int{{3, 1, 0}, {3, 1, 0, 2, 1}, {}} {
		if counts, ok := foldLeadCounts(perLine, ids, lines); ok {
			t.Fatalf("%v folded as %v", perLine, counts)
		}
	}
}

// A message from another Claude session keeps its words, masked like the
// rest, unless the repository's policy asks for the stub
// (segments.peer_messages off); either way it is that session's message.
func TestClaudePartsKeepAnotherSessionsWordsUnlessThePolicyAsksForStubs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-1.jsonl")
	words := "Another Claude session sent a message:\n<cross-session-message from=\"bridge:session_X\" from-name=\"n\">\nRebase onto main; key sk-ant-api03-" + strings.Repeat("A", 90) + "\n</cross-session-message>"
	raw, err := json.Marshal(map[string]any{"type": "user", "uuid": "p1", "sessionId": "session-1", "timestamp": "2031-01-02T03:00:00.000Z", "cwd": "/work/app",
		"isMeta": true, "origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}, "message": map[string]any{"role": "user", "content": words}})
	if err != nil {
		t.Fatal(err)
	}
	writeClaudeContent(t, path, claudeContentLine(t, "user", "m0", "go"), string(raw)+"\n", claudeContentLine(t, "assistant", "a0", "rebased"))
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}
	read := func() domain.Event {
		t.Helper()
		parts, err := NewClaudeContent().ReadSessionParts(context.Background(), dir, records, []string{"m0", "p1", "a0"}, domain.SessionPartResume{})
		if err != nil || len(parts.Parts) != 1 || len(parts.Parts[0].Events) != 3 {
			t.Fatalf("read: %+v %v", parts, err)
		}
		peer := parts.Parts[0].Events[1]
		if !peer.AgentMessage || peer.AgentAuthor != "bridge:session_X" || peer.AgentRecipient != "" {
			t.Fatalf("not that session's message: %+v", peer)
		}
		return peer
	}
	kept := read().Blocks[0].Text
	if !strings.Contains(kept, "Rebase onto main") || strings.Contains(kept, strings.Repeat("A", 90)) {
		t.Fatalf("the words are not kept, or not masked: %q", kept)
	}
	defer func(load func(string) capture.ScrubOptions) { capture.LoadScrubOptions = load }(capture.LoadScrubOptions)
	capture.LoadScrubOptions = func(string) capture.ScrubOptions { return capture.ScrubOptions{PeerStubs: true} }
	if got := read().Blocks[0].Text; got != "[A message from another Claude session: n]" {
		t.Fatalf("with stubs: %q", got)
	}
}
