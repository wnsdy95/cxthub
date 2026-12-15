package memory_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/memory"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/sessionrecords"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// compactedSessionSegments are the records of each segment of
// testdata/claude-compacted-session.jsonl.txt, a Claude Code session that made
// three commits: 1111111, then, after Claude Code compacted the conversation,
// 2222222 and, days later on another branch, a587b91. Each segment runs to
// the end of the turn that holds its commit. The compaction boundary is no
// record; the summary Claude Code wrote under it (u04) is, and opens the
// second segment.
var compactedSessionSegments = [][]string{
	{"u01", "a01", "a02", "u02", "a03", "u03", "a04"},
	{"u04", "u05", "a05", "a06", "u06", "a07"},
	{"u07", "a08", "a09", "u08", "a10"},
}

// readCompactedSession reads the fixture's conversation the way an upload
// reads it, and returns it with where each segment lies in it.
func readCompactedSession(t *testing.T) (domain.CIRDocument, []domain.EventSpan) {
	t.Helper()
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "5d1e7c3a-8f2b-4a6d-9c0e-1b7f3a2d4e68",
		Source: filepath.Join("testdata", "claude-compacted-session.jsonl.txt")}
	var ids []string
	for _, segment := range compactedSessionSegments {
		ids = append(ids, segment...)
	}
	read, err := sessionrecords.NewClaudeContent().ReadSessionParts(context.Background(), t.TempDir(), records, ids, domain.SessionPartResume{})
	if err != nil || len(read.Missing) > 0 {
		t.Fatalf("read: %v, missing %v", err, read.Missing)
	}
	var counts []int
	for _, part := range read.Parts {
		counts = append(counts, part.Counts...)
	}
	spans, at, event := []domain.EventSpan{}, 0, 0
	for _, segment := range compactedSessionSegments {
		span := domain.EventSpan{Start: event}
		for range segment {
			event += counts[at]
			at++
		}
		span.End = event
		spans = append(spans, span)
	}
	return domain.SessionPartsConversation(read.Parts), spans
}

// A commit's summary says what was done in the segment that ends at it. The
// summary Claude Code wrote when it compacted the conversation, days before
// a587b91, describes earlier work (pull request #617 waiting for review) and
// is neither that summary nor part of it.
func TestCommitSummaryIsNotTheCompactionSummary(t *testing.T) {
	conversation, spans := readCompactedSession(t)
	summarizer := memory.NewSessionSummarizer(nil, memory.NewRuleDistiller(), keepNative)
	digests, err := summarizer.Summarize(context.Background(), "", domain.ProviderClaude, "5d1e7c3a-8f2b-4a6d-9c0e-1b7f3a2d4e68", conversation, spans)
	if err != nil || len(digests) != 3 {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	compaction := []string{"This session is being continued", "Key Technical Concepts", "PR 617 is open", "Exponential backoff chosen", "Pending Tasks", "Wait for the review"}
	for index, digest := range digests {
		for _, said := range compaction {
			if strings.Contains(digest.Summary, said) {
				t.Errorf("the summary at commit %d holds the compaction summary (%q):\n%s", index+1, said, digest.Summary)
			}
		}
		for _, fact := range append(append([]string(nil), digest.KeyFacts...), digest.OpenTasks...) {
			for _, said := range compaction {
				if strings.Contains(fact, said) {
					t.Errorf("a fact or task at commit %d comes from the compaction summary: %q", index+1, fact)
				}
			}
		}
		if digest.TasksAuthoritative {
			t.Errorf("the summary at commit %d takes its tasks from the compaction summary", index+1)
		}
	}
	// Each summary says what was done in its own segment, and nothing of
	// another one.
	for index, want := range []struct{ own, others []string }{
		{own: []string{"opened pull request #617"}, others: []string{"upload.retries", "fake clock"}},
		{own: []string{"upload.retries"}, others: []string{"opened pull request #617", "fake clock"}},
		{own: []string{"fake clock", "Committed a587b91"}, others: []string{"#617", "upload.retries", "backoff"}},
	} {
		for _, said := range want.own {
			if !strings.Contains(digests[index].Summary, said) {
				t.Errorf("the summary at commit %d does not say %q:\n%s", index+1, said, digests[index].Summary)
			}
		}
		for _, said := range want.others {
			if strings.Contains(digests[index].Summary, said) {
				t.Errorf("the summary at commit %d says %q of another segment:\n%s", index+1, said, digests[index].Summary)
			}
		}
	}
}

func keepNative(_ string, native domain.NativeMemory) (domain.NativeMemory, error) {
	return native, nil
}

// A Codex thread compacted between two commits. Codex keeps the summary it
// compacted into out of the thread's items, and a compaction event that
// carries the context it kept (as a conversation converted from a rollout
// does) is not read either: a commit's summary is never that context.
func TestCodexCommitSummaryIsNotTheCompactedContext(t *testing.T) {
	item := func(turn string, at int64, fields map[string]any) codec.CodexItem {
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return codec.CodexItem{TurnID: turn, CreatedAtMs: at, JSON: raw}
	}
	items := []codec.CodexItem{
		item("t1", 1000, map[string]any{"type": "userMessage", "id": "u1", "content": []any{map[string]any{"type": "text", "text": "Add retries to the uploader and open a pull request.", "text_elements": []any{}}}}),
		item("t1", 1001, map[string]any{"type": "agentMessage", "id": "g1", "text": "Opened pull request #617 with the retry loop.", "phase": "final"}),
		item("t1", 1002, map[string]any{"type": "commandExecution", "id": "c1", "command": "git commit -am retry", "aggregatedOutput": "[feat/upload-retry 1111111] retry", "exitCode": 0, "status": "completed"}),
		item("t2", 2000, map[string]any{"type": "contextCompaction", "id": "x1"}),
		item("t2", 2001, map[string]any{"type": "userMessage", "id": "u2", "content": []any{map[string]any{"type": "text", "text": "The scheduler timeout test is flaky. Fix it.", "text_elements": []any{}}}}),
		item("t2", 2002, map[string]any{"type": "commandExecution", "id": "c2", "command": "git commit -am fake-clock", "aggregatedOutput": "[main a587b91] fake clock", "exitCode": 0, "status": "completed"}),
		item("t2", 2003, map[string]any{"type": "agentMessage", "id": "g2", "text": "Committed a587b91: the timeout test runs on a fake clock.", "phase": "final"}),
	}
	conversation, counts, err := codec.DecodeCodexItemsCounted(items, domain.Envelope{SessionOriginID: "thread-1"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	first := counts[0] + counts[1] + counts[2]
	// The context Codex kept when it compacted, as a compaction event holds it.
	kept := domain.Event{Kind: domain.EventCompaction, Replacement: []domain.Event{
		{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "Add retries to the uploader and open a pull request."}}},
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text", Text: "PR 617 is open and waits for review."}}},
	}, ReplacementComplete: true}
	events := append(append(append([]domain.Event(nil), conversation.Events[:first+1]...), kept), conversation.Events[first+1:]...)
	conversation.Events = events
	summarizer := memory.NewSessionSummarizer(nil, memory.NewRuleDistiller(), keepNative)
	digests, err := summarizer.Summarize(context.Background(), "", domain.ProviderCodex, "thread-1", conversation, []domain.EventSpan{{Start: 0, End: first}, {Start: first, End: len(events)}})
	if err != nil || len(digests) != 2 {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	if !strings.Contains(digests[0].Summary, "Opened pull request #617") || strings.Contains(digests[0].Summary, "fake clock") {
		t.Fatalf("the first commit's summary:\n%s", digests[0].Summary)
	}
	second := digests[1].Summary
	if !strings.Contains(second, "Committed a587b91") || strings.Contains(second, "617") || strings.Contains(second, "Add retries") || strings.Contains(second, "compacted the conversation") {
		t.Fatalf("the second commit's summary:\n%s", second)
	}
}

// A compaction summary Claude Code did not flag, as a record that lost the
// flag would give, is told by the line the tool opens it with and is left
// out too; a person's words that only mention it are kept.
func TestUnflaggedCompactionSummaryIsNoCommitSummary(t *testing.T) {
	text := func(role, said string) domain.Event {
		return domain.Event{Kind: domain.EventMessage, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: said}}}
	}
	conversation := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: []domain.Event{
		text("user", "\nThis session is being continued from a previous conversation that ran out of context. The conversation is summarized below:\nSummary:\n2. Key Technical Concepts:\n   - PR 617 is open."),
		text("user", "Why does the log say: This session is being continued from a previous conversation?"),
		text("assistant", "Claude Code writes that line above the summary it compacts into."),
	}}
	digests, err := memory.NewSessionSummarizer(nil, memory.NewRuleDistiller(), keepNative).Summarize(context.Background(), "", domain.ProviderClaude, "s", conversation, []domain.EventSpan{{End: 3}})
	if err != nil || len(digests) != 1 {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	if summary := digests[0].Summary; strings.Contains(summary, "PR 617") || strings.Contains(summary, "Key Technical Concepts") ||
		!strings.Contains(summary, "Why does the log say") || !strings.Contains(summary, "writes that line") {
		t.Fatalf("summary:\n%s", summary)
	}
}

// A segment in which nothing was said, such as one whose only event is the
// compaction summary, or a commit made right after another, gives no
// summary: neither the compaction summary nor the tool's own memory says
// what it did. A segment that says something is written after the tool's
// memory, as before.
func TestSegmentThatSaysNothingHasNoSummary(t *testing.T) {
	conversation := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: []domain.Event{
		{Kind: domain.EventMessage, Role: "user", CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text", Text: "This session is being continued from a previous conversation.\nSummary:\n1. Primary Request and Intent:\n   Ship PR 617."}}},
		{Kind: domain.EventToolCall, CallID: "c1", ToolName: "Bash", Input: map[string]interface{}{"command": "git commit -m second"}},
		{Kind: domain.EventToolResult, CallID: "c1", Output: "[main 3333333] second"},
		{Kind: domain.EventMessage, Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "Committed 3333333."}}},
	}}
	source := &nativeSource{native: domain.NativeMemory{Provider: domain.ProviderClaude, Text: "Project notes."}}
	summarizer := memory.NewSessionSummarizer(map[domain.ProviderKind]outbound.MemorySource{domain.ProviderClaude: source}, memory.NewRuleDistiller(), keepNative)
	digests, err := summarizer.Summarize(context.Background(), "/work/app", domain.ProviderClaude, "s", conversation, []domain.EventSpan{{Start: 0, End: 1}, {Start: 1, End: 3}, {Start: 1, End: 4}})
	if err != nil || len(digests) != 3 {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	for index, digest := range digests[:2] {
		if _, said := domain.AnchoredSummaryOf(digest); said {
			t.Errorf("segment %d says nothing, yet has a summary: %+v", index+1, digest)
		}
	}
	if summary := digests[2].Summary; !strings.HasPrefix(summary, "Project notes.") || !strings.Contains(summary, "- Committed 3333333.") || strings.Contains(summary, "PR 617") {
		t.Fatalf("summary:\n%s", summary)
	}
}

type nativeSource struct{ native domain.NativeMemory }

func (s *nativeSource) ReadNative(context.Context, string, string) (domain.NativeMemory, bool, error) {
	return s.native, true, nil
}
