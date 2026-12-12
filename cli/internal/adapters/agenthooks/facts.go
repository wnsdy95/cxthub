package agenthooks

import (
	"errors"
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
	facts := &domain.AgentHookFacts{Off: UserHooksOff()}
	missing := func(path, provider string, scope Scope) ([]string, string, bool) {
		present, err := Present(path, provider, scope)
		if err != nil {
			return nil, err.Error(), errors.Is(err, ErrNotJSON)
		}
		var out []string
		for _, event := range Events {
			if !present[event.Name] {
				out = append(out, event.Name)
			}
		}
		return out, "", false
	}
	if info, err := os.Stat(filepath.Join(home, ".claude")); err == nil && info.IsDir() {
		facts.ClaudeInstalled = true
		facts.ClaudeMissing, facts.ClaudeError, facts.ClaudeNotJSON = missing(UserClaudeSettings(home), "claude", ScopeUser)
		facts.ClaudeRan = stamp("claude-ran")
	}
	if info, err := os.Stat(filepath.Join(home, ".codex")); err == nil && info.IsDir() {
		facts.CodexInstalled = true
		facts.CodexMissing, facts.CodexError, facts.CodexNotJSON = missing(CodexHooks(home), "codex", ScopeProject)
		facts.CodexAdded, facts.CodexRan = stamp("codex-added"), stamp("codex-ran")
	}
	return facts
}

// ProjectHas says whether the project folder's .claude/settings.json or
// .claude/settings.local.json holds the project's cxt entry for the event,
// so that Claude Code, started in that folder, runs it. It only reads, and
// follows links as Claude Code does; a file it cannot read holds nothing.
func ProjectHas(project, event string) bool {
	if project == "" {
		return false
	}
	for _, name := range []string{"settings.json", "settings.local.json"} {
		file, err := readSettings(filepath.Join(project, ".claude", name), true)
		if err != nil {
			continue
		}
		list, err := file.entries(event)
		if err != nil {
			continue
		}
		for _, raw := range list {
			if _, items, ok := entryItems(raw); ok {
				for _, item := range items {
					if itemIsCxt(item, "claude", ScopeProject) {
						return true
					}
				}
			}
		}
	}
	return false
}
