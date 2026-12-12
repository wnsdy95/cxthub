package domain

import (
	"strings"
	"time"
)

// AgentHookFacts is what this computer says about the agent hooks cxt adds
// outside a repository: the user-level Claude Code hooks in
// ~/.claude/settings.json and the Codex hooks in ~/.codex/hooks.json.
type AgentHookFacts struct {
	// Off says the user took them out with cxt hooks uninstall --user and
	// cxt setup does not add them back.
	Off bool
	// ClaudeInstalled says ~/.claude exists. ClaudeMissing names the events
	// ~/.claude/settings.json has no cxt hook for; ClaudeError says why the
	// file could not be read, and ClaudeNotJSON that it is not JSON cxt
	// reads.
	ClaudeInstalled bool
	ClaudeMissing   []string
	ClaudeError     string
	ClaudeNotJSON   bool
	// CodexInstalled says ~/.codex exists; the others are as for Claude
	// Code, for ~/.codex/hooks.json.
	CodexInstalled bool
	CodexMissing   []string
	CodexError     string
	CodexNotJSON   bool
	// CodexAdded is when cxt setup last added Codex hooks here, CodexRan
	// when Codex last ran one in a set-up repository; zero when not known.
	CodexAdded, CodexRan time.Time
	// ClaudeRan is when Claude Code last ran one in a set-up repository;
	// zero when not known.
	ClaudeRan time.Time
	// NotListed says the set-up repository doctor runs in is not in
	// ~/.cxt/repositories.json with the origin it is connected to: the
	// hooks that run in every folder do not act for it.
	NotListed bool
	// Now is when the facts were read; zero means time.Now.
	Now time.Time
}

// codexNotRunFor is how long after cxt setup added the Codex hooks doctor
// says that Codex has not run them: long enough to see an approval that is
// still pending, not for ever for someone who does not use Codex.
const codexNotRunFor = 14 * 24 * time.Hour

// AgentHookFindings says which agent hooks are missing, and whether Codex
// has not run its hooks since they were added, as when it still waits for
// them to be approved.
func AgentHookFindings(facts AgentHookFacts) []SegmentFinding {
	if facts.Off {
		return []SegmentFinding{{Code: "agent-hooks-off", What: "the agent hooks in your home folder are off, as cxt hooks uninstall --user left them",
			Why: "a Claude Code or Codex session started in a folder above a repository uploads only when a Git hook runs",
			Fix: "cxt hooks install --user"}}
	}
	var out []SegmentFinding
	if facts.NotListed {
		out = append(out, SegmentFinding{Code: "repository-not-listed", Problem: true,
			What: "this repository is not in ~/.cxt/repositories.json with the origin it is connected to",
			Why:  "Codex's hooks, and the Claude Code hooks in your home folder, act only in a listed repository: its Codex sessions, and Claude Code sessions started above it, are uploaded only when a Git hook runs",
			Fix:  "cxt setup"})
	}
	fix := func(notJSON bool, file string) string {
		if notJSON {
			return "make " + file + " plain JSON (no comments), then cxt setup"
		}
		return "check that cxt can read and write " + file + ", then cxt setup"
	}
	const claudeWhy = "a Claude Code session started in a folder above a repository runs only the hooks there, so it uploads nothing until a Git hook runs"
	switch {
	case !facts.ClaudeInstalled:
	case facts.ClaudeError != "":
		out = append(out, SegmentFinding{Code: "claude-user-hooks-missing", Problem: true,
			What: "cxt could not read ~/.claude/settings.json: " + facts.ClaudeError, Why: claudeWhy,
			Fix: fix(facts.ClaudeNotJSON, "~/.claude/settings.json")})
	case len(facts.ClaudeMissing) > 0:
		out = append(out, SegmentFinding{Code: "claude-user-hooks-missing", Problem: true,
			What: "~/.claude/settings.json has no cxt hook for " + strings.Join(facts.ClaudeMissing, ", "), Why: claudeWhy,
			Fix: "cxt setup"})
	}
	if !facts.CodexInstalled {
		return out
	}
	const codexWhy = "without its hooks, Codex sessions are uploaded only when a Git hook runs"
	now := facts.Now
	if now.IsZero() {
		now = time.Now()
	}
	switch {
	case facts.CodexError != "":
		out = append(out, SegmentFinding{Code: "codex-hooks-missing", Problem: true,
			What: "cxt could not read ~/.codex/hooks.json: " + facts.CodexError, Why: codexWhy,
			Fix: fix(facts.CodexNotJSON, "~/.codex/hooks.json")})
	case len(facts.CodexMissing) > 0:
		out = append(out, SegmentFinding{Code: "codex-hooks-missing", Problem: true,
			What: "~/.codex/hooks.json has no cxt hook for " + strings.Join(facts.CodexMissing, ", "), Why: codexWhy,
			Fix: "cxt setup"})
	case !facts.NotListed && !facts.CodexAdded.IsZero() && now.Sub(facts.CodexAdded) < codexNotRunFor && facts.CodexRan.Before(facts.CodexAdded):
		out = append(out, SegmentFinding{Code: "codex-hooks-not-run", What: "Codex has not run cxt's hooks in a set-up repository since cxt setup added them on " + facts.CodexAdded.Format("2006-01-02"),
			Why: "Codex runs new hooks only once they are approved; until then its sessions are uploaded only when a Git hook runs",
			Fix: "run codex, open /hooks and approve the cxt entries"})
	}
	return out
}

// AgentHookRunFinding says when each installed tool last ran a cxt hook in a
// set-up repository, so that hooks that are installed but never run (a
// desktop app that cannot find cxt, Codex hooks not approved yet) can be
// told from hooks that run. It is something to know, not a problem; nil when
// neither tool is installed or the hooks are off.
func AgentHookRunFinding(facts AgentHookFacts) *SegmentFinding {
	if facts.Off || !facts.ClaudeInstalled && !facts.CodexInstalled {
		return nil
	}
	when := func(at time.Time) string {
		if at.IsZero() {
			return "never on this computer"
		}
		return at.Local().Format("2006-01-02 15:04")
	}
	var parts []string
	if facts.ClaudeInstalled {
		parts = append(parts, "Claude Code "+when(facts.ClaudeRan))
	}
	if facts.CodexInstalled {
		parts = append(parts, "Codex "+when(facts.CodexRan))
	}
	return &SegmentFinding{Code: "agent-hooks-last-run", What: "the last cxt hook run in a set-up repository: " + strings.Join(parts, "; "),
		Why: "a tool that never runs cxt's hooks uploads its sessions only when a Git hook runs; Codex runs new hooks only once they are approved in /hooks"}
}
