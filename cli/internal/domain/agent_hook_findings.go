package domain

import (
	"strings"
	"time"
)

// AgentHookFacts is what this computer says about the agent hooks cxt adds
// outside a repository: the user-level Claude Code hooks in
// ~/.claude/settings.json and the Codex hooks in ~/.codex/hooks.json.
type AgentHookFacts struct {
	// ClaudeMissing names the events ~/.claude/settings.json has no cxt hook
	// for; ClaudeError says why the file could not be read.
	ClaudeMissing []string
	ClaudeError   string
	// CodexInstalled says ~/.codex exists. CodexMissing and CodexError are
	// as for Claude Code, for ~/.codex/hooks.json.
	CodexInstalled bool
	CodexMissing   []string
	CodexError     string
	// CodexAdded is when cxt setup last added Codex hooks here, CodexRan
	// when Codex last ran one; zero when not known.
	CodexAdded, CodexRan time.Time
}

// AgentHookFindings says which agent hooks are missing, and whether Codex
// has not run its hooks since they were added, as when it still waits for
// them to be approved.
func AgentHookFindings(facts AgentHookFacts) []SegmentFinding {
	var out []SegmentFinding
	switch {
	case facts.ClaudeError != "":
		out = append(out, SegmentFinding{Code: "claude-user-hooks-missing", Problem: true,
			What: "cxt could not read ~/.claude/settings.json: " + facts.ClaudeError,
			Why:  "a Claude Code session started in a folder above a repository runs only the hooks there, so it uploads nothing until a Git hook runs",
			Fix:  "make the file valid JSON, then cxt setup"})
	case len(facts.ClaudeMissing) > 0:
		out = append(out, SegmentFinding{Code: "claude-user-hooks-missing", Problem: true,
			What: "~/.claude/settings.json has no cxt hook for " + strings.Join(facts.ClaudeMissing, ", "),
			Why:  "a Claude Code session started in a folder above a repository runs only the hooks there, so it uploads nothing until a Git hook runs",
			Fix:  "cxt setup"})
	}
	if !facts.CodexInstalled {
		return out
	}
	switch {
	case facts.CodexError != "":
		out = append(out, SegmentFinding{Code: "codex-hooks-missing", Problem: true,
			What: "cxt could not read ~/.codex/hooks.json: " + facts.CodexError,
			Why:  "without its hooks, Codex sessions are uploaded only when a Git hook runs",
			Fix:  "make the file valid JSON, then cxt setup"})
	case len(facts.CodexMissing) > 0:
		out = append(out, SegmentFinding{Code: "codex-hooks-missing", Problem: true,
			What: "~/.codex/hooks.json has no cxt hook for " + strings.Join(facts.CodexMissing, ", "),
			Why:  "without its hooks, Codex sessions are uploaded only when a Git hook runs",
			Fix:  "cxt setup"})
	case facts.CodexRan.IsZero() || facts.CodexRan.Before(facts.CodexAdded):
		out = append(out, SegmentFinding{Code: "codex-hooks-not-run", What: "Codex has not run cxt's hooks since they were added",
			Why: "Codex runs new hooks only once they are approved; until then its sessions are uploaded only when a Git hook runs",
			Fix: "run codex, open /hooks and approve the cxt entries"})
	}
	return out
}
