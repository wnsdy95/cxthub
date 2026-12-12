package domain

import (
	"strings"
	"testing"
	"time"
)

func TestAgentHookFindings(t *testing.T) {
	codes := func(facts AgentHookFacts) map[string]SegmentFinding {
		out := map[string]SegmentFinding{}
		for _, f := range AgentHookFindings(facts) {
			out[f.Code] = f
		}
		return out
	}
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if got := codes(AgentHookFacts{ClaudeInstalled: true, Now: now}); len(got) != 0 {
		t.Fatalf("all present: %v", got)
	}
	// Claude Code not installed: nothing to say of its hooks.
	if got := codes(AgentHookFacts{ClaudeMissing: []string{"Stop"}, Now: now}); len(got) != 0 {
		t.Fatalf("not installed: %v", got)
	}
	got := codes(AgentHookFacts{ClaudeInstalled: true, ClaudeMissing: []string{"Stop"}, CodexMissing: []string{"Stop"}, Now: now})
	if len(got) != 1 || !got["claude-user-hooks-missing"].Problem || got["claude-user-hooks-missing"].Fix != "cxt setup" {
		t.Fatalf("Codex not installed: %v", got)
	}
	// The fix follows the kind of error.
	got = codes(AgentHookFacts{ClaudeInstalled: true, ClaudeError: "bad", ClaudeNotJSON: true, CodexInstalled: true, CodexError: "denied", Now: now})
	if !strings.Contains(got["claude-user-hooks-missing"].Fix, "plain JSON") || strings.Contains(got["codex-hooks-missing"].Fix, "JSON") {
		t.Fatalf("unreadable: %v", got)
	}
	// Codex hooks added recently and not run since: something to know.
	added := now.Add(-time.Hour)
	if f, ok := codes(AgentHookFacts{CodexInstalled: true, CodexAdded: added, Now: now})["codex-hooks-not-run"]; !ok || f.Problem {
		t.Fatal("never run: want something to know")
	}
	if _, ok := codes(AgentHookFacts{CodexInstalled: true, CodexAdded: added, CodexRan: added.Add(-time.Hour), Now: now})["codex-hooks-not-run"]; !ok {
		t.Fatal("run before they were added again")
	}
	if got := codes(AgentHookFacts{CodexInstalled: true, CodexAdded: added, CodexRan: now, Now: now}); len(got) != 0 {
		t.Fatalf("run since: %v", got)
	}
	// It does not stay for someone who does not use Codex.
	if got := codes(AgentHookFacts{CodexInstalled: true, CodexAdded: now.Add(-30 * 24 * time.Hour), Now: now}); len(got) != 0 {
		t.Fatalf("long ago: %v", got)
	}
	// A set-up repository that is not listed is a problem, and Codex's
	// hooks not having run there is not about approving them.
	got = codes(AgentHookFacts{NotListed: true, CodexInstalled: true, CodexAdded: added, Now: now})
	if len(got) != 1 || !got["repository-not-listed"].Problem || got["repository-not-listed"].Fix != "cxt setup" {
		t.Fatalf("not listed: %v", got)
	}
	// Turned off by the user: one note, and no problem.
	got = codes(AgentHookFacts{Off: true, ClaudeInstalled: true, ClaudeMissing: []string{"Stop"}, CodexInstalled: true, CodexMissing: []string{"Stop"}, Now: now})
	if len(got) != 1 || got["agent-hooks-off"].Problem || got["agent-hooks-off"].Fix != "cxt hooks install --user" {
		t.Fatalf("off: %v", got)
	}
}

func TestAgentHookRuns(t *testing.T) {
	if got := AgentHookRuns(AgentHookFacts{}); got != "" {
		t.Fatalf("no tool: %q", got)
	}
	if got := AgentHookRuns(AgentHookFacts{Off: true, ClaudeInstalled: true}); got != "" {
		t.Fatalf("off: %q", got)
	}
	ran := time.Date(2026, 12, 6, 9, 30, 0, 0, time.Local)
	got := AgentHookRuns(AgentHookFacts{ClaudeInstalled: true, ClaudeRan: ran, CodexInstalled: true})
	if got != "Claude Code 2026-12-06 09:30" {
		t.Fatalf("Codex never ran: %q", got)
	}
	got = AgentHookRuns(AgentHookFacts{ClaudeInstalled: true, ClaudeMissing: []string{"Stop"}, CodexInstalled: true, CodexRan: ran})
	if got != "Codex 2026-12-06 09:30" {
		t.Fatalf("Claude Code hooks missing: %q", got)
	}
	if got := AgentHookRuns(AgentHookFacts{ClaudeInstalled: true}); got != "Claude Code not recorded yet" {
		t.Fatalf("no stamp: %q", got)
	}
}
