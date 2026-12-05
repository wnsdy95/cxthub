//go:build windows && windowsintegration

package hostcheck

// Integration tests 8 and 9 of the Windows port's design, with Git for
// Windows. They run in the cli-windows-integration job of
// .github/workflows/ci.yml:
//
//	go test -tags windowsintegration -run Windows ./internal/adapters/hostcheck
//
// No hook runs in them: Git is told to run hooks from an empty folder
// whenever it would run one, because the scripts name this test program.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
)

// windowsGit runs Git for Windows in dir without user or system settings,
// with hooks from an empty folder.
func windowsGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	noHooks := filepath.Join(os.TempDir(), "cxt-hostcheck-no-hooks")
	if err := os.MkdirAll(noHooks, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=" + filepath.ToSlash(noHooks), "-c", "core.longpaths=true"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(dir, "no-gitconfig"),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// trackedCRLFHooks makes a repository in repo whose core.hooksPath is the
// tracked folder hooksPath (relative, with '/'), with cxt's scripts
// committed and checked out again with core.autocrlf=true, as a Windows
// teammate's clone has them.
func trackedCRLFHooks(t *testing.T, repo, hooksPath string) string {
	t.Helper()
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	windowsGit(t, repo, "init", "-q", "-b", "main")
	windowsGit(t, repo, "config", "core.hooksPath", hooksPath)
	if _, err := githooks.Install(repo); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(repo, filepath.FromSlash(hooksPath))
	windowsGit(t, repo, "add", hooksPath)
	windowsGit(t, repo, "commit", "-q", "-m", "hooks")
	windowsGit(t, repo, "config", "core.autocrlf", "true")
	if err := os.RemoveAll(hooks); err != nil {
		t.Fatal(err)
	}
	windowsGit(t, repo, "checkout", "--", hooksPath)
	return hooks
}

func crlfScripts(t *testing.T, hooks string) []string {
	t.Helper()
	var out []string
	for _, name := range githooks.HookNames {
		raw, err := os.ReadFile(filepath.Join(hooks, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "\r") {
			out = append(out, name)
		}
	}
	return out
}

// Test 8: a tracked hooks folder checked out with CRLF line endings. Doctor
// says so, cxt setup (Install) writes cxt's scripts again with LF, and so
// does the upgrade every hook runs, on Windows.
func TestWindowsCRLFHooksFolderIsFoundAndRepaired(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "my repo")
	hooks := trackedCRLFHooks(t, repo, "tools/hooks")
	if got := crlfScripts(t, hooks); len(got) != len(githooks.HookNames) {
		t.Fatalf("Git did not check the scripts out with CRLF: %v", got)
	}
	facts := Facts(repo)
	if facts == nil || facts.HooksInWorktree != "tools/hooks" || len(facts.CRLFHooks) != len(githooks.HookNames) {
		t.Fatalf("facts = %+v", facts)
	}
	if _, err := githooks.Install(repo); err != nil {
		t.Fatal(err)
	}
	if got := crlfScripts(t, hooks); len(got) != 0 {
		t.Fatalf("cxt setup left CRLF in %v", got)
	}
	if facts := Facts(repo); len(facts.CRLFHooks) != 0 || facts.HooksInWorktree != "tools/hooks" {
		t.Fatalf("facts after setup = %+v", facts)
	}

	// Checked out again with CRLF, the scripts are written again by the
	// upgrade that runs at every hook.
	if err := os.RemoveAll(hooks); err != nil {
		t.Fatal(err)
	}
	windowsGit(t, repo, "checkout", "--", "tools/hooks")
	if got := crlfScripts(t, hooks); len(got) == 0 {
		t.Fatal("the scripts were not checked out with CRLF again")
	}
	if err := githooks.Upgrade(repo, ""); err != nil {
		t.Fatal(err)
	}
	if got := crlfScripts(t, hooks); len(got) != 0 {
		t.Fatalf("the upgrade left CRLF in %v", got)
	}
}

// Test 9: paths longer than 260 characters inside a repository: a tracked
// hooks folder whose scripts' paths are that long. (The worktree's own folder
// cannot be that long: CreateProcess refuses a current folder of MAX_PATH or
// more, so neither Git nor any hook starts there.)
func TestWindowsLongPathsInsideARepository(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "my repo")
	deep := "tools"
	for len(filepath.Join(repo, filepath.FromSlash(deep), "hooks", "post-checkout")) <= 280 {
		deep += "/" + strings.TrimSpace(strings.Repeat("deep folder ", 4))
	}
	hooksPath := deep + "/hooks"
	hooks := trackedCRLFHooks(t, repo, hooksPath)
	if len(filepath.Join(hooks, "post-checkout")) <= 260 {
		t.Fatalf("the path is not long: %d", len(filepath.Join(hooks, "post-checkout")))
	}
	facts := Facts(repo)
	if facts == nil || facts.HooksInWorktree != hooksPath || len(facts.CRLFHooks) != len(githooks.HookNames) {
		t.Fatalf("facts in a long path = %+v", facts)
	}
	if _, err := githooks.Install(repo); err != nil {
		t.Fatal(err)
	}
	if got := crlfScripts(t, hooks); len(got) != 0 {
		t.Fatalf("cxt setup left CRLF in %v", got)
	}
}
