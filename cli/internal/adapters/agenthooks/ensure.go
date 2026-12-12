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
	EnsureResult
	Err error
}

// EnsureUserHooks repairs cxt's own user-level Claude Code entries in
// ~/.claude/settings.json (Ensure, RepairOnly): it adds nothing, so an entry
// a person deleted by hand stays deleted, and a computer that never had them
// gets none. ~/.codex/hooks.json is left alone: an existing Codex entry is
// never rewritten. program is the installed cxt. Nothing is done when the
// person turned these hooks off (cxt hooks uninstall --user), when Claude
// Code is not installed, or when no listed repository is still on this
// computer.
func EnsureUserHooks(program string) []UserHookResult {
	home, err := os.UserHomeDir()
	if err != nil || UserHooksOff() || !anyRepositoryHere() || !isDir(filepath.Join(home, ".claude")) {
		return nil
	}
	result, err := Ensure(UserClaudeSettings(home), "claude", ScopeUser, program, RepairOnly)
	return []UserHookResult{{Shown: "~/.claude/settings.json", Provider: "claude", EnsureResult: result, Err: err}}
}

// anyRepositoryHere says whether a listed repository is still set up here.
func anyRepositoryHere() bool {
	for _, repo := range Repositories() {
		if !gone(repo.Path) {
			return true
		}
	}
	return false
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// ensuredFile remembers the hook version the hooks were last ensured with,
// and when.
const ensuredFile = "ensured"

// ensureEvery is how often the collector looks at the hooks again. It holds
// whichever cxt program runs, so that two cxt programs on one computer do
// not take turns rewriting the file; only a new HooksVersion looks at once.
const ensureEvery = 24 * time.Hour

// EnsureUserHooksLazily is EnsureUserHooks for the collector: at most once a
// day, and at once after an update that changed HooksVersion. It reports
// nothing; a file it could not change is said by cxt doctor.
func EnsureUserHooksLazily(program string) {
	dir, err := cxtDir()
	if err != nil {
		return
	}
	dir = filepath.Join(dir, hooksDir)
	path := filepath.Join(dir, ensuredFile)
	want := strconv.Itoa(HooksVersion) + "\n"
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) < ensureEvery {
		if b, err := providerfs.ReadRegularFile(path); err == nil && string(b) == want {
			return
		}
	}
	for _, result := range EnsureUserHooks(program) {
		if result.Err != nil {
			return // tried again at the next run
		}
	}
	if providerfs.EnsureRealDir(dir, 0o700) != nil {
		return
	}
	_ = providerfs.WriteRegularFileAtomic(path, []byte(want), 0o600)
}

// Describe is a line for a person about what Ensure did to a file.
func (r UserHookResult) Describe() string {
	return DescribeEnsure(r.Shown, r.Provider, r.EnsureResult, r.Err)
}

// DescribeEnsure is a line for a person about what Ensure did to the file
// shown, for the provider.
func DescribeEnsure(shown, provider string, r EnsureResult, err error) string {
	switch {
	case err != nil:
		return fmt.Sprintf("✗ %s: %v", shown, err)
	case r.Added > 0 && provider == "codex":
		return fmt.Sprintf("✓ %s: cxt hooks added; approve them in Codex under /hooks", shown)
	case r.Added > 0:
		return fmt.Sprintf("✓ %s: cxt hooks added", shown)
	case r.Repaired+r.Removed > 0:
		return fmt.Sprintf("✓ %s: cxt hooks repaired", shown)
	default:
		return fmt.Sprintf("✓ %s: cxt hooks up to date", shown)
	}
}
