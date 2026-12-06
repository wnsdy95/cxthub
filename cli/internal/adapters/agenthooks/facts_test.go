package agenthooks

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFactsReadTheUserLevelHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	facts := Facts()
	if facts == nil || facts.ClaudeInstalled || len(facts.ClaudeMissing) != 0 || facts.CodexInstalled {
		t.Fatalf("nothing installed: %+v", facts)
	}
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if facts = Facts(); !facts.ClaudeInstalled || len(facts.ClaudeMissing) != 4 {
		t.Fatalf("claude installed: %+v", facts)
	}
	if _, err := Merge(UserClaudeSettings(home), "claude", ScopeUser); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	facts = Facts()
	if len(facts.ClaudeMissing) != 0 || !facts.CodexInstalled || len(facts.CodexMissing) != 4 {
		t.Fatalf("claude set up: %+v", facts)
	}
	if _, err := Merge(CodexHooks(home), "codex", ScopeProject); err != nil {
		t.Fatal(err)
	}
	NoteAdded("codex")
	facts = Facts()
	if len(facts.CodexMissing) != 0 || facts.CodexAdded.IsZero() || !facts.CodexRan.IsZero() {
		t.Fatalf("codex added, not run: %+v", facts)
	}
	NoteRun("codex")
	if facts = Facts(); facts.CodexRan.IsZero() {
		t.Fatalf("codex ran: %+v", facts)
	}
	if err := os.WriteFile(UserClaudeSettings(home), []byte("{ // no\n}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if facts = Facts(); facts.ClaudeError == "" || !facts.ClaudeNotJSON || !reflect.DeepEqual(facts.ClaudeMissing, []string(nil)) {
		t.Fatalf("unreadable: %+v", facts)
	}
	if err := SetUserHooksOff(true); err != nil {
		t.Fatal(err)
	}
	if facts = Facts(); !facts.Off {
		t.Fatalf("turned off: %+v", facts)
	}
	if err := SetUserHooksOff(false); err != nil {
		t.Fatal(err)
	}
	if facts = Facts(); facts.Off {
		t.Fatalf("turned on: %+v", facts)
	}
}
