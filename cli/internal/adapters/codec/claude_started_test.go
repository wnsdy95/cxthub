package codec

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/memory"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// claudeStartedNotes is the last line of a started session's first message,
// with an invented folder that has a space in it, as the app's does.
func claudeStartedNotes() string {
	folder := "/Users/alex/Library/Application Support/Claude/side-session-notes/local_" + "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
	return "Shared notes folder for this group of sessions (outside the repo; read siblings' notes there, leave hand-over notes there): " + folder
}

const (
	claudeStartedWords    = "Background (from the session that started this one):\nThe parser lives in parse/.\nIt reads TOML.\n\nTask:\nAdd a test for empty tables.\nKeep it small."
	claudeStartedReminder = "<system-reminder>\nYou are operating in a git worktree.\n</system-reminder>"
)

// The first message of a session another session started is that session's
// message: its words are kept in the frame that names another session's
// message, the notes folder line is left out, and Claude Code's reminders
// before it stay its notice. Nothing of it is the person's.
func TestClaudeStartedSessionsFirstMessageIsTheStartingSessions(t *testing.T) {
	first := claudeStartedWords + "\n\n" + claudeStartedNotes()
	lines := []string{
		claudeUserText(t, first, map[string]any{"promptSource": "sdk", "entrypoint": "claude-desktop"}),
		claudeUserText(t, claudeStartedReminder+"\n<system-reminder>\nLinked sessions now see each other.\n</system-reminder>\n\n"+
			"Task (from the session that started this one):\n"+first, nil),
		claudeUserText(t, "Thanks, now run the linter.", map[string]any{"origin": map[string]any{"kind": "human"}}),
	}
	doc, counts := decodeClaudeTest(t, lines...)
	if !reflect.DeepEqual(counts, []int{1, 2, 1}) {
		t.Fatalf("counts: %v", counts)
	}
	framed := crossSessionFramed("bridge:", "", claudeStartedWords)
	older := crossSessionFramed("bridge:", "", "Task (from the session that started this one):\n"+claudeStartedWords)
	want := []marked{
		markedFrom("bridge:", framed),
		markedNotice(claudeStartedReminder + "\n<system-reminder>\nLinked sessions now see each other.\n</system-reminder>"),
		markedFrom("bridge:", older),
		markedPerson("Thanks, now run the linter."),
	}
	if got := markedOf(doc.Events); !reflect.DeepEqual(got, want) {
		t.Fatalf("messages:\n got  %q\n want %q", got, want)
	}
	raw, _ := json.Marshal(doc)
	if strings.Contains(string(raw), "side-session-notes") || strings.Contains(string(raw), "/Users/alex") {
		t.Fatalf("the notes folder reached the document: %s", raw)
	}
	// Every reader takes it for another session's message.
	if from, ok := domain.ForwardedAgentMessage(doc.Events[0].Blocks[0].Text); !ok || from != "bridge:" {
		t.Fatalf("the shared text rules read %q, %v", from, ok)
	}

	// With segments.peer_messages off it is one stub line.
	stubbed, _ := decodeClaudeStubTest(t, lines...)
	if got := markedOf(stubbed.Events); got[0] != markedFrom("bridge:", "[A message from another Claude session]") || got[2] != markedFrom("bridge:", "[A message from another Claude session]") {
		t.Fatalf("stubs: %q", got)
	}
	raw, _ = json.Marshal(stubbed)
	if strings.Contains(string(raw), "empty tables") || strings.Contains(string(raw), "parse/") {
		t.Fatalf("the starting session's words reached a stub document: %s", raw)
	}
}

// A summary of the session never takes the starting session's words for what
// the person asked.
func TestClaudeStartedSessionsWordsStayOutOfSummaries(t *testing.T) {
	doc, _ := decodeClaudeTest(t,
		claudeUserText(t, claudeStartedWords+"\n\n"+claudeStartedNotes(), nil),
		claudeUserText(t, "Thanks, now run the linter.", map[string]any{"origin": map[string]any{"kind": "human"}}))
	digest, err := memory.NewRuleDistiller().Distill(context.Background(), doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := json.Marshal(digest)
	if strings.Contains(string(text), "empty tables") || strings.Contains(string(text), "Background (from") {
		t.Fatalf("the summary took the starting session's words: %s", text)
	}
}

// Only the whole shape is read: a prompt that quotes its lines, or lacks one
// of them, stays the person's, word for word.
func TestClaudeStartedShapeIsReadWhole(t *testing.T) {
	notes := claudeStartedNotes()
	for name, text := range map[string]string{
		"quoted mid-line":    "Why does my prompt say Background (from the session that started this one):\nhere?\n\nTask:\nexplain\n\n" + notes,
		"no task line":       "Background (from the session that started this one):\nThe parser.\n\n" + notes,
		"no notes line":      claudeStartedWords,
		"text after notes":   claudeStartedWords + "\n\n" + notes + "\nAnd one more thing.",
		"notes not a folder": claudeStartedWords + "\n\nShared notes folder for this group of sessions (outside the repo; read them): somewhere",
		"text before":        "Please read this:\n" + claudeStartedWords + "\n\n" + notes,
		"open reminder":      "<system-reminder>\nnever closed\n" + claudeStartedWords + "\n\n" + notes,
	} {
		if _, _, ok := claudeStartedMessage(text); ok {
			t.Errorf("%s: read as a started session's message", name)
		}
	}
	doc, _ := decodeClaudeTest(t, claudeUserText(t, "Background (from the session that started this one):\nThe parser.\n\n"+notes, map[string]any{"origin": map[string]any{"kind": "human"}}))
	if got := markedOf(doc.Events); len(got) != 1 || got[0] != markedPerson("Background (from the session that started this one):\nThe parser.\n\n"+notes) {
		t.Fatalf("a prompt of another shape: %q", got)
	}
}

// A fork writes the starting session's message back as another session's
// record, and it reads back the same.
func TestClaudeStartedSessionsMessageSurvivesAFork(t *testing.T) {
	first, _ := decodeClaudeTest(t, claudeUserText(t, claudeStartedReminder+"\n\n"+claudeStartedWords+"\n\n"+claudeStartedNotes(), nil))
	_, wire := encodeClaudeTest(t, first)
	second, _ := decodeClaudeTest(t, strings.Split(strings.TrimSpace(string(wire)), "\n")...)
	if before, after := markedOf(first.Events), markedOf(second.Events); len(before) != 2 || !reflect.DeepEqual(before, after) {
		t.Fatalf("marks changed:\n before %q\n after  %q", before, after)
	}
}
