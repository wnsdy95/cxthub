package domain

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestAnchoredSummaryOfKeepsWhatADigestSaysWithinTheServersLimits(t *testing.T) {
	body, said := AnchoredSummaryOf(MemoryDigest{Summary: "Added the parser.", KeyFacts: []string{" It reads TOML. ", "", "  "}, OpenTasks: nil})
	if !said || !reflect.DeepEqual(body, AnchoredSummaryBody{Summary: "Added the parser.", KeyFacts: []string{"It reads TOML."}, OpenTasks: []string{}}) {
		t.Fatalf("body: %+v %v", body, said)
	}
	if _, said := AnchoredSummaryOf(MemoryDigest{Summary: "  \n", KeyFacts: []string{" "}}); said {
		t.Fatal("a digest that says nothing gave a summary")
	}
	// Text is cut at the start of a character; what is not text is dropped.
	long := strings.Repeat("\uAC00", anchoredSummaryTextLimit)
	many := make([]string, anchoredSummaryItemsLimit+5)
	for index := range many {
		many[index] = strings.Repeat("\uB098", anchoredSummaryItemLimit)
	}
	body, said = AnchoredSummaryOf(MemoryDigest{Summary: long + "\x00\xff", KeyFacts: many, OpenTasks: []string{"zero\x00byte"}})
	if !said || len(body.Summary) > anchoredSummaryTextLimit || !strings.HasPrefix(long, body.Summary) || len(body.Summary) < anchoredSummaryTextLimit-3 {
		t.Fatalf("summary of %d bytes", len(body.Summary))
	}
	if len(body.KeyFacts) != anchoredSummaryItemsLimit || len(body.KeyFacts[0]) > anchoredSummaryItemLimit || !strings.HasPrefix(many[0], body.KeyFacts[0]) || body.OpenTasks[0] != "zerobyte" {
		t.Fatalf("items: %d facts, first of %d bytes, tasks %q", len(body.KeyFacts), len(body.KeyFacts[0]), body.OpenTasks)
	}
}

func TestAnchoredSummaryPointsAreTheSegmentsThatEndAtACommit(t *testing.T) {
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	body := AnchoredSessionBody{Content: &AnchoredContent{Events: 9}, Segments: []AnchoredSegment{
		{AnchoredRange: AnchoredRange{FirstEvent: 0, Events: 4}, Commits: []AnchoredCommit{{SHA: a}}},
		{AnchoredRange: AnchoredRange{FirstEvent: 4, Events: 3}, Commits: []AnchoredCommit{{SHA: b}, {SHA: c}}},
	}}
	want := []AnchoredSummaryPoint{{Commits: []string{a}, EventSpan: EventSpan{Start: 0, End: 4}}, {Commits: []string{b, c}, EventSpan: EventSpan{Start: 4, End: 7}}}
	if got := AnchoredSummaryPoints(body); !reflect.DeepEqual(got, want) {
		t.Fatalf("points: %+v", got)
	}
	// A report without its conversation, and a segment with no event of its
	// own, have no point.
	if got := AnchoredSummaryPoints(AnchoredSessionBody{Segments: body.Segments}); len(got) != 0 {
		t.Fatalf("points without content: %+v", got)
	}
	empty := AnchoredSessionBody{Content: &AnchoredContent{Events: 2}, Segments: []AnchoredSegment{
		{Commits: []AnchoredCommit{{SHA: a}}},
		{AnchoredRange: AnchoredRange{FirstEvent: 2}, Commits: []AnchoredCommit{{SHA: b}}},
	}}
	if got := AnchoredSummaryPoints(empty); len(got) != 0 {
		t.Fatalf("points of segments with no event of their own: %+v", got)
	}
	// What is remembered is what was done among the commits still named.
	done := map[string]struct{}{c: {}, a: {}, strings.Repeat("d", 40): {}}
	if got := AnchoredSummaryRemembered(want, done); !reflect.DeepEqual(got, []string{a, c}) {
		t.Fatalf("remembered: %v", got)
	}
}

// A commit's summary is written from the segment that ends at it, as it was
// recorded: neither a summary the tool wrote when it compacted the
// conversation nor the context a compaction kept is read.
func TestSegmentConversationLeavesOutWhatACompactionWrote(t *testing.T) {
	text := func(role, said string) Event {
		return Event{Kind: EventMessage, Role: role, Blocks: []ContentBlock{{Type: "text", Text: said}}}
	}
	flagged := text("user", "Summary:\n1. Primary Request and Intent:\n   Ship PR 617.")
	flagged.CompactSummary = true
	boundary := Event{Kind: EventCompaction, Replacement: []Event{text("user", "kept from before")}, ReplacementComplete: true}
	conversation := CIRDocument{Envelope: Envelope{SessionOriginID: "s"}, Events: []Event{
		text("user", "before the segment"),
		boundary,
		flagged,
		text("user", "  This session is being continued from a previous conversation that ran out of context."),
		text("user", "Fix the flaky test."),
		{Kind: EventToolCall, CallID: "c1", ToolName: "Bash"},
		text("assistant", "This session is being continued from a previous conversation, as the log says."),
		text("user", "after the segment"),
	}}
	got := SegmentConversation(conversation, EventSpan{Start: 1, End: 7})
	var said []string
	for _, event := range got.Events {
		if event.Kind == EventMessage {
			said = append(said, event.Blocks[0].Text)
		} else {
			said = append(said, event.Kind)
		}
	}
	want := []string{"Fix the flaky test.", EventToolCall, "This session is being continued from a previous conversation, as the log says."}
	if !reflect.DeepEqual(said, want) || got.Envelope.SessionOriginID != "s" || len(conversation.Events) != 8 || !conversation.Events[2].CompactSummary {
		t.Fatalf("segment: %q", said)
	}
	for _, event := range []Event{flagged, conversation.Events[3]} {
		if !CompactionSummaryMessage(event) {
			t.Fatalf("not a compaction summary: %+v", event)
		}
	}
	for _, event := range []Event{conversation.Events[4], conversation.Events[6], boundary, {Kind: EventMessage, Role: "user"}} {
		if CompactionSummaryMessage(event) {
			t.Fatalf("taken for a compaction summary: %+v", event)
		}
	}
}

// A session is given the newest summary another session wrote.
func TestBranchSummaryForStepsOverTheSessionsOwn(t *testing.T) {
	held := func(string) (bool, error) { return true, nil }
	memory := AnchoredMemory{Summaries: []AnchoredSummary{
		{Provider: ProviderClaude, SessionID: "s1", Commit: "c3"},
		{Provider: ProviderCodex, SessionID: "s1", Commit: "c2"},
		{Provider: ProviderClaude, SessionID: "s2", Commit: "c1"},
	}}
	if got, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", held); err != nil || !ok || got.Commit != "c2" {
		t.Fatalf("the same ID of another tool is another session: %+v %v %v", got, ok, err)
	}
	if got, ok, err := BranchSummaryFor(memory, ProviderCodex, "s1", held); err != nil || !ok || got.Commit != "c3" {
		t.Fatalf("for the other tool: %+v %v %v", got, ok, err)
	}
	if got, ok, err := BranchSummaryFor(memory, ProviderClaude, "s3", held); err != nil || !ok || got.Commit != "c3" {
		t.Fatalf("for a session that wrote none: %+v %v %v", got, ok, err)
	}
	only := AnchoredMemory{Summaries: memory.Summaries[:1]}
	if _, ok, err := BranchSummaryFor(only, ProviderClaude, "s1", held); ok || err != nil {
		t.Fatalf("a session was given what it wrote itself: %v", err)
	}
	if _, ok, err := BranchSummaryFor(AnchoredMemory{}, ProviderClaude, "s1", held); ok || err != nil {
		t.Fatalf("a summary where there is none: %v", err)
	}
}

// A summary that says where it stands on a walk from the folder's own commits
// is given without asking Git. Any other is given only at a commit the folder
// has, and Git is asked about nothing else.
func TestBranchSummaryForGivesOnlyWhatTheFolderHas(t *testing.T) {
	var asked []string
	inHistory := func(held ...string) func(string) (bool, error) {
		asked = nil
		return func(commit string) (bool, error) {
			asked = append(asked, commit)
			for _, sha := range held {
				if sha == commit {
					return true, nil
				}
			}
			return false, nil
		}
	}
	memory := AnchoredMemory{Summaries: []AnchoredSummary{
		{Provider: ProviderClaude, SessionID: "s1", Commit: "c4"},
		{Provider: ProviderClaude, SessionID: "s2", Commit: "c3"},
		{Provider: ProviderClaude, SessionID: "s3", Commit: "c2"},
		{Provider: ProviderClaude, SessionID: "s4", Commit: "c1"},
	}}
	if got, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", inHistory("c2", "c1")); err != nil || !ok || got.Commit != "c2" || strings.Join(asked, ",") != "c3,c2" {
		t.Fatalf("the newest the folder has: %+v %v %v, asked %v", got, ok, err, asked)
	}
	if _, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", inHistory()); ok || err != nil || strings.Join(asked, ",") != "c3,c2,c1" {
		t.Fatalf("none the folder has: %v %v, asked %v", ok, err, asked)
	}
	failing := errors.New("git failed")
	if _, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", func(string) (bool, error) { return false, failing }); ok || !errors.Is(err, failing) {
		t.Fatalf("a Git that cannot answer: %v %v", ok, err)
	}
	if _, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", nil); ok || err != nil {
		t.Fatalf("no way to ask Git gives what the folder may not have: %v %v", ok, err)
	}
	walked := AnchoredMemory{Branch: "topic", Base: "c9", Summaries: []AnchoredSummary{
		{Provider: ProviderClaude, SessionID: "s2", Commit: "c3", At: "m1", Pull: 7},
		{Provider: ProviderClaude, SessionID: "s3", Commit: "c2", At: "c2"},
	}}
	if got, ok, err := BranchSummaryFor(walked, ProviderClaude, "s1", inHistory()); err != nil || !ok || got.Commit != "c3" || len(asked) != 0 {
		t.Fatalf("a summary that says where it stands: %+v %v %v, asked %v", got, ok, err, asked)
	}
	// A walk that did not start at the folder's commits says where a summary
	// stands on that walk, not that the folder has it: from the newest commit
	// of the branch on the remote, or along the default branch for a folder
	// that names no commit (a branch without one yet). Git is asked about the
	// commit the summary stands at: the commit its pull request became.
	for name, memory := range map[string]AnchoredMemory{
		"from the branch's newest commit": {Branch: "topic", Head: "m1", Summaries: walked.Summaries},
		"along the default branch":        {Branch: "main", Head: "m1", Summaries: walked.Summaries},
	} {
		if got, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", inHistory("m1")); err != nil || !ok || got.Commit != "c3" || strings.Join(asked, ",") != "m1" {
			t.Fatalf("%s, through its pull request: %+v %v %v, asked %v", name, got, ok, err, asked)
		}
		if got, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", inHistory("c2", "c3")); err != nil || !ok || got.Commit != "c2" || strings.Join(asked, ",") != "m1,c2" {
			t.Fatalf("%s: %+v %v %v, asked %v", name, got, ok, err, asked)
		}
		if _, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", inHistory()); ok || err != nil {
			t.Fatalf("%s, none the folder has: %v %v", name, ok, err)
		}
	}
}

// A session is given the newest few summaries other sessions wrote at
// commits its folder has, the newest first, and Git is asked about no more
// summaries than it takes to find them.
func TestBranchSummariesForGivesTheNewestFew(t *testing.T) {
	var asked []string
	lacks := map[string]bool{"c5": true}
	inHistory := func(commit string) (bool, error) {
		asked = append(asked, commit)
		return !lacks[commit], nil
	}
	memory := AnchoredMemory{Summaries: []AnchoredSummary{
		{Provider: ProviderClaude, SessionID: "s1", Commit: "c6"},
		{Provider: ProviderClaude, SessionID: "s2", Commit: "c5"},
		{Provider: ProviderCodex, SessionID: "s3", Commit: "c4"},
		{Provider: ProviderClaude, SessionID: "s2", Commit: "c3"},
		{Provider: ProviderClaude, SessionID: "s4", Commit: "c2"},
		{Provider: ProviderClaude, SessionID: "s4", Commit: "c1"},
	}}
	commits := func(summaries []AnchoredSummary) string {
		out := []string{}
		for _, summary := range summaries {
			out = append(out, summary.Commit)
		}
		return strings.Join(out, ",")
	}
	got, err := BranchSummariesFor(memory, ProviderClaude, "s1", 3, inHistory)
	if err != nil || commits(got) != "c4,c3,c2" || strings.Join(asked, ",") != "c5,c4,c3,c2" {
		t.Fatalf("the newest three: %v %v, asked %v", commits(got), err, asked)
	}
	asked = nil
	if got, err := BranchSummariesFor(memory, ProviderClaude, "s1", 10, inHistory); err != nil || commits(got) != "c4,c3,c2,c1" || len(asked) != 5 {
		t.Fatalf("fewer than asked for: %v %v, asked %v", commits(got), err, asked)
	}
	if got, err := BranchSummariesFor(memory, ProviderClaude, "s1", 0, inHistory); err != nil || len(got) != 0 {
		t.Fatalf("none asked for: %v %v", commits(got), err)
	}
	failing := errors.New("git failed")
	if got, err := BranchSummariesFor(memory, ProviderClaude, "s1", 3, func(string) (bool, error) { return false, failing }); len(got) != 0 || !errors.Is(err, failing) {
		t.Fatalf("a Git that cannot answer: %v %v", commits(got), err)
	}
	// The one BranchSummaryFor gives is the first of them.
	if one, ok, err := BranchSummaryFor(memory, ProviderClaude, "s1", inHistory); err != nil || !ok || one.Commit != "c4" {
		t.Fatalf("the newest: %+v %v %v", one, ok, err)
	}
}

// The mark of the tool's own task list goes with the tasks, and only with them.
func TestAnchoredSummaryOfKeepsTheMarkOfTheToolsOwnTasks(t *testing.T) {
	if body, _ := AnchoredSummaryOf(MemoryDigest{Summary: "Work.", OpenTasks: []string{"Document it."}, TasksAuthoritative: true}); !body.TasksAuthoritative {
		t.Fatalf("the mark was lost: %+v", body)
	}
	if body, _ := AnchoredSummaryOf(MemoryDigest{Summary: "Work.", OpenTasks: []string{"Document it."}}); body.TasksAuthoritative {
		t.Fatalf("a list cxt picked out was marked: %+v", body)
	}
	if body, _ := AnchoredSummaryOf(MemoryDigest{Summary: "Work.", TasksAuthoritative: true}); body.TasksAuthoritative {
		t.Fatalf("no task, and a mark: %+v", body)
	}
}
