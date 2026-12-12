package agenthooks

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// UserHookResult is what EnsureUserHooks did to one file.
type UserHookResult struct {
	// Shown is the file as a person reads it (~/.claude/settings.json).
	Shown    string
	Provider string
	Changed  bool
	Err      error
}

// EnsureUserHooks makes cxt's entries in the hook settings of the home
// folder this version's (Ensure): the user-level Claude Code entries in
// ~/.claude/settings.json are repaired and upgraded, and the Codex entries
// in ~/.codex/hooks.json are added where one is missing but never rewritten,
// since Codex asks for a changed hook to be approved again in /hooks.
// program is the installed cxt. Nothing is done when the person turned these
// hooks off (cxt hooks uninstall --user), for a tool that is not installed
// (~/.claude or ~/.codex missing), or when no repository is set up on this
// computer: cxt adds hooks only for someone who set it up.
func EnsureUserHooks(program string) []UserHookResult {
	home, err := os.UserHomeDir()
	if err != nil || UserHooksOff() || len(Repositories()) == 0 {
		return nil
	}
	var out []UserHookResult
	if isDir(filepath.Join(home, ".claude")) {
		changed, err := Ensure(UserClaudeSettings(home), "claude", ScopeUser, program, true)
		out = append(out, UserHookResult{Shown: "~/.claude/settings.json", Provider: "claude", Changed: changed, Err: err})
	}
	if isDir(filepath.Join(home, ".codex")) {
		changed, err := Ensure(CodexHooks(home), "codex", ScopeProject, program, false)
		if changed {
			NoteAdded("codex")
		}
		out = append(out, UserHookResult{Shown: "~/.codex/hooks.json", Provider: "codex", Changed: changed, Err: err})
	}
	return out
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// ensuredFile remembers the version and program the hooks were last ensured
// with, and when.
const ensuredFile = "ensured"

// ensureEvery is how often the collector looks at the hooks again when
// neither the version nor the program changed.
const ensureEvery = 24 * time.Hour

// EnsureUserHooksLazily is EnsureUserHooks for the collector: it looks at the
// files once a day, and at once when cxt was updated or moved. It reports
// nothing; a file it could not change is said by cxt doctor.
func EnsureUserHooksLazily(program string) {
	dir, err := cxtDir()
	if err != nil {
		return
	}
	dir = filepath.Join(dir, hooksDir)
	path := filepath.Join(dir, ensuredFile)
	want := strconv.Itoa(HooksVersion) + "\n" + program + "\n"
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) < ensureEvery {
		if b, err := providerfs.ReadRegularFile(path); err == nil && string(b) == want {
			return
		}
	}
	results := EnsureUserHooks(program)
	for _, result := range results {
		if result.Err != nil {
			return // tried again at the next run
		}
	}
	if providerfs.EnsureRealDir(dir, 0o700) != nil {
		return
	}
	_ = providerfs.WriteRegularFileAtomic(path, []byte(want), 0o600)
}

// Describe is a line for a person about what EnsureUserHooks did to a file.
func (r UserHookResult) Describe() string {
	switch {
	case r.Err != nil:
		return fmt.Sprintf("✗ %s: %v", r.Shown, r.Err)
	case r.Changed:
		return fmt.Sprintf("✓ %s: cxt hooks repaired or upgraded", r.Shown)
	default:
		return fmt.Sprintf("✓ %s: cxt hooks up to date", r.Shown)
	}
}
