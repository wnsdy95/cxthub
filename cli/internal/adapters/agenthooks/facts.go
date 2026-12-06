package agenthooks

import (
	"os"
	"path/filepath"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// UserClaudeSettings is ~/.claude/settings.json.
func UserClaudeSettings(home string) string {
	return filepath.Join(home, ".claude", "settings.json")
}

// CodexHooks is ~/.codex/hooks.json.
func CodexHooks(home string) string {
	return filepath.Join(home, ".codex", "hooks.json")
}

// Facts reads what cxt doctor says of the agent hooks outside a repository.
// It changes nothing. nil when the home folder is unknown.
func Facts() *domain.AgentHookFacts {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	facts := &domain.AgentHookFacts{}
	missing := func(path, provider string, scope Scope) ([]string, string) {
		present, err := Present(path, provider, scope)
		if err != nil {
			return nil, err.Error()
		}
		var out []string
		for _, event := range Events {
			if !present[event.Name] {
				out = append(out, event.Name)
			}
		}
		return out, ""
	}
	facts.ClaudeMissing, facts.ClaudeError = missing(UserClaudeSettings(home), "claude", ScopeUser)
	if info, err := os.Stat(filepath.Join(home, ".codex")); err == nil && info.IsDir() {
		facts.CodexInstalled = true
		facts.CodexMissing, facts.CodexError = missing(CodexHooks(home), "codex", ScopeProject)
		facts.CodexAdded, facts.CodexRan = stamp("codex-added"), stamp("codex-ran")
	}
	return facts
}
