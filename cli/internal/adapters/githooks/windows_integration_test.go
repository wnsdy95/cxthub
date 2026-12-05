//go:build windows && windowsintegration

package githooks

// Integration tests that need Windows itself and Git for Windows. They run in
// the cli-windows-integration job of .github/workflows/ci.yml:
//
//	go test -tags windowsintegration -run Windows ./internal/adapters/githooks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// standInSource is a program that takes cxt's place: it appends its
// arguments, joined by '|', to the file CXT_STANDIN_LOG names.
const standInSource = `package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	f, err := os.OpenFile(os.Getenv("CXT_STANDIN_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(3)
	}
	defer f.Close()
	fmt.Fprintln(f, strings.Join(os.Args[1:], "|"))
}
`

// buildStandIn builds the stand-in as program.
func buildStandIn(t *testing.T, program string) {
	t.Helper()
	source := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module standin\n\ngo 1.21\n", "main.go": standInSource} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.Command("go", "build", "-o", program, ".")
	build.Dir = source
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build of the stand-in: %v\n%s", err, out)
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// Test 1 of the design's Windows integration tests: Git for Windows runs
// the hook scripts cxt installs, with the program and the repository in
// folders whose names have a space, an apostrophe and a non-ASCII letter.
// Each hook starts the program it names, with its own name.
func TestWindowsGitRunsTheInstalledHooks(t *testing.T) {
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(temp, "José O'Brien tools")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(base, "cxt.exe")
	buildStandIn(t, program)
	log := filepath.Join(base, "wakes.log")
	for name, value := range map[string]string{
		"CXT_STANDIN_LOG":     log,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL":   filepath.Join(base, "no-such-gitconfig"),
		"GIT_AUTHOR_NAME":     "t", "GIT_AUTHOR_EMAIL": "t@example.test",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.test",
	} {
		t.Setenv(name, value)
	}
	previous := executable
	executable = func() (string, error) { return program, nil }
	t.Cleanup(func() { executable = previous })

	remote, repo := filepath.Join(base, "remote.git"), filepath.Join(base, "my repo")
	gitIn(t, base, "init", "-q", "--bare", remote)
	gitIn(t, base, "init", "-q", "-b", "main", repo)
	gitIn(t, repo, "remote", "add", "origin", remote)
	if _, err := Install(repo); err != nil {
		t.Fatal(err)
	}
	dir, err := hooksDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(filepath.Join(dir, "pre-push"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "CXT='" + strings.ReplaceAll(filepath.ToSlash(program), "'", `'"'"'`) + "'\n"; !strings.Contains(string(written), want) {
		t.Fatalf("the script does not name the program with '/':\n%s", written)
	}

	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, repo, "push", "-q", "origin", "main")
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("no hook ran the program: %v", err)
	}
	wakes := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n")), "\n")
	if len(wakes) != 2 || !strings.HasPrefix(wakes[0], "git-hook|wake|post-commit|") || !strings.HasPrefix(wakes[1], "git-hook|wake|pre-push|") {
		t.Fatalf("wakes = %q", wakes)
	}
	// What MSYS sh passes as $PPID; PR 6 stops relying on it on Windows.
	t.Logf("wakes: %q", wakes)
}
