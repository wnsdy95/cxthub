package domain

import (
	"testing"
	"time"
)

func TestAgentHookFindings(t *testing.T) {
	codes := func(facts AgentHookFacts) map[string]bool {
		out := map[string]bool{}
		for _, f := range AgentHookFindings(facts) {
			out[f.Code] = f.Problem
		}
		return out
	}
	now := time.Now()
	if got := codes(AgentHookFacts{}); len(got) != 0 {
		t.Fatalf("all present: %v", got)
	}
	if got := codes(AgentHookFacts{ClaudeMissing: []string{"Stop"}, CodexMissing: []string{"Stop"}}); len(got) != 1 || !got["claude-user-hooks-missing"] {
		t.Fatalf("Codex not installed: %v", got)
	}
	if got := codes(AgentHookFacts{ClaudeError: "bad", CodexInstalled: true, CodexError: "bad"}); !got["claude-user-hooks-missing"] || !got["codex-hooks-missing"] {
		t.Fatalf("unreadable: %v", got)
	}
	if problem, ok := codes(AgentHookFacts{CodexInstalled: true, CodexAdded: now})["codex-hooks-not-run"]; !ok || problem {
		t.Fatal("never run: want something to know")
	}
	if _, ok := codes(AgentHookFacts{CodexInstalled: true, CodexAdded: now, CodexRan: now.Add(-time.Hour)})["codex-hooks-not-run"]; !ok {
		t.Fatal("run before they were added again")
	}
	if got := codes(AgentHookFacts{CodexInstalled: true, CodexAdded: now.Add(-time.Hour), CodexRan: now}); len(got) != 0 {
		t.Fatalf("run since: %v", got)
	}
}
