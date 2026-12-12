package agenthooks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type entryView struct {
	Matcher string `json:"matcher"`
	Hooks   []struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	} `json:"hooks"`
}

func readHooks(t *testing.T, path string) map[string][]entryView {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks map[string][]entryView `json:"hooks"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return doc.Hooks
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeProgram is an executable file standing in for an installed cxt.
func fakeProgram(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "cxt")
	writeFile(t, path, "#!/bin/sh\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// The repair is one-directional: the plain command and a program that is
// still here are current; an entry naming a program gone from this computer
// is rewritten; a duplicate goes; a command that only mentions cxt, an entry
// of another shape (a newer cxt's, or a person's) and a cxt command under an
// event this version does not know are left alone.
func TestEnsureRepairsOnlyWhatIsSurelyStale(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("program commands are plain on Windows")
	}
	dir := t.TempDir()
	here := fakeProgram(t, filepath.Join(dir, "here"))
	other := fakeProgram(t, filepath.Join(dir, "other"))
	gone := filepath.Join(dir, "gone", "cxt")
	cmd := func(program, event string) string {
		return strings.ReplaceAll(ProgramCommand(program, "claude", event, ScopeUser), `"`, `\"`)
	}
	settings := `{"hooks": {
  "SessionStart": [{"matcher": "startup|resume", "hooks": [{"type": "command", "command": "cxt hook --provider claude --event SessionStart@user", "timeout": 10}]}],
  "UserPromptSubmit": [{"hooks": [{"type": "command", "command": "` + cmd(other, "UserPromptSubmit") + `", "timeout": 10}]}],
  "Stop": [
    {"hooks": [{"type": "command", "command": "` + cmd(gone, "Stop") + `", "timeout": 10}]},
    {"hooks": [{"type": "command", "command": "cxt hook --provider claude --event Stop@user", "timeout": 10}]},
    {"hooks": [{"type": "command", "command": "cxt hook --provider claude --event Stop@user", "timeout": 10}]}
  ],
  "SessionEnd": [{"hooks": [{"type": "command", "command": "cxt hook --provider claude --event SessionEnd@user", "timeout": 30}]}],
  "PreCompact": [{"hooks": [{"type": "command", "command": "cxt hook --provider claude --event PreCompact@user", "timeout": 10}]}],
  "PreToolUse": [{"hooks": [{"type": "command", "command": "nice cxt hook --provider claude --event Stop@user", "timeout": 10}]}]
}}`
	path := filepath.Join(dir, "settings.json")
	writeFile(t, path, settings)
	result, err := Ensure(path, "claude", ScopeUser, here, RepairOnly)
	if err != nil || result.Repaired != 1 || result.Removed != 1 || result.Added != 0 {
		t.Fatalf("result %+v err %v", result, err)
	}
	hooks := readHooks(t, path)
	if got := hooks["SessionStart"][0].Hooks[0].Command; got != Command("claude", "SessionStart", ScopeUser) {
		t.Fatalf("the plain command was rewritten: %s", got)
	}
	if got := hooks["UserPromptSubmit"][0].Hooks[0].Command; got != ProgramCommand(other, "claude", "UserPromptSubmit", ScopeUser) {
		t.Fatalf("a program still here was rewritten: %s", got)
	}
	if stop := hooks["Stop"]; len(stop) != 2 || stop[0].Hooks[0].Command != ProgramCommand(here, "claude", "Stop", ScopeUser) {
		t.Fatalf("Stop: %+v", stop)
	}
	if got := hooks["SessionEnd"][0].Hooks[0].Timeout; got != 30 {
		t.Fatalf("an entry of another shape was changed: %d", got)
	}
	if len(hooks["PreCompact"]) != 1 || len(hooks["PreToolUse"]) != 1 {
		t.Fatalf("an unknown event or a command that only mentions cxt was touched: %+v", hooks)
	}
	if again, err := Ensure(path, "claude", ScopeUser, other, RepairOnly); err != nil || again.Changed() {
		t.Fatalf("another program, all current: %+v %v", again, err)
	}
	// Uninstalling removes cxt's own commands, and not the one that only
	// mentions cxt.
	removed, err := Remove(path, "claude", ScopeUser)
	if err != nil || removed != 6 {
		t.Fatalf("removed %d %v", removed, err)
	}
	if hooks := readHooks(t, path); len(hooks["PreToolUse"]) != 1 {
		t.Fatalf("a foreign command was removed: %+v", hooks)
	}
}

// RepairOnly adds nothing; AddMissing (Codex) adds only what is missing and
// never rewrites an existing entry.
func TestEnsureModes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if result, err := Ensure(path, "claude", ScopeUser, "", RepairOnly); err != nil || result.Changed() {
		t.Fatalf("repair-only on nothing: %+v %v", result, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("repair-only created the file")
	}
	writeFile(t, path, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "cxt hook --provider codex --event Stop", "timeout": 3}]}]}}`)
	result, err := Ensure(path, "codex", ScopeProject, "/usr/local/bin/cxt", AddMissing)
	if err != nil || result.Added != 3 || result.Repaired+result.Removed != 0 {
		t.Fatalf("%+v %v", result, err)
	}
	if stop := readHooks(t, path)["Stop"]; len(stop) != 1 || stop[0].Hooks[0].Timeout != 3 {
		t.Fatalf("an existing Codex entry was rewritten: %+v", stop)
	}
	if again, _ := Ensure(path, "codex", ScopeProject, "/usr/local/bin/cxt", AddMissing); again.Changed() {
		t.Fatal("a second run changed the file")
	}
}

// Ownership is the exact command, whatever the program's path holds.
func TestOwned(t *testing.T) {
	program := "/home/me@user/it's/cxt"
	for _, scope := range []Scope{ScopeUser, ScopeProject} {
		command := ProgramCommand(program, "codex", "Stop", scope)
		if runtime.GOOS == "windows" {
			command = Command("codex", "Stop", scope)
		}
		event, _, ok := Owned(command, "codex", scope)
		if !ok || event != "Stop" || !IsCommand(command, "codex", scope) {
			t.Fatalf("scope %d: %s not owned (%v %q)", scope, command, ok, event)
		}
		other := ScopeUser + ScopeProject - scope
		if _, _, ok := Owned(command, "codex", other); ok || IsCommand(command, "codex", other) {
			t.Fatalf("scope %d: %s owned in the other scope", scope, command)
		}
	}
	for _, foreign := range []string{"nice cxt hook --provider codex --event Stop", "cxt hook --provider codex --event Stop && echo", "cxt hook --provider codex --event Stop;rm x"} {
		if _, _, ok := Owned(foreign, "codex", ScopeProject); ok {
			t.Fatalf("%q owned", foreign)
		}
	}
}

// The command runs the installed program, and cxt from PATH once that is
// gone, through the shell.
func TestProgramCommandFallsBackToPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		if got := ProgramCommand(`C:\cxt\cxt.exe`, "claude", "Stop", ScopeUser); got != Command("claude", "Stop", ScopeUser) {
			t.Fatalf("windows: %s", got)
		}
		return
	}
	dir := t.TempDir()
	installed := filepath.Join(dir, "it's here", "cxt")
	onPath := filepath.Join(dir, "path")
	write := func(path, said string) {
		writeFile(t, path, "#!/bin/sh\necho "+said+" \"$@\"\n")
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(installed, "installed")
	write(filepath.Join(onPath, "cxt"), "path")
	command := ProgramCommand(installed, "claude", "Stop", ScopeUser)
	run := func() string {
		cmd := exec.Command("sh", "-c", command)
		cmd.Env = []string{"PATH=" + onPath + ":/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(); got != "installed hook --provider claude --event Stop@user" {
		t.Fatalf("with the program: %q", got)
	}
	if err := os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	if got := run(); got != "path hook --provider claude --event Stop@user" {
		t.Fatalf("without the program: %q", got)
	}
}

// cxt update and the collector repair the user-level Claude Code hooks only
// for someone who has a repository set up here, never add them, never touch
// Codex's, and never once they turned them off; the collector looks at most
// once a day, whichever program runs.
func TestEnsureUserHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, dir := range []string{".claude", ".codex"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gone := filepath.Join(home, "gone", "cxt")
	stale := `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "` + strings.ReplaceAll(ProgramCommand(gone, "claude", "Stop", ScopeUser), `"`, `\"`) + `", "timeout": 10}]}]}}`
	writeFile(t, UserClaudeSettings(home), stale)
	if got := EnsureUserHooks("/usr/local/bin/cxt"); got != nil {
		t.Fatalf("nothing set up: %+v", got)
	}
	repo := t.TempDir()
	if err := AddRepository(t.Context(), repo, "https://cxthub.example/acme/api", "github.com/acme/api"); err != nil {
		t.Fatal(err)
	}
	got := EnsureUserHooks("/usr/local/bin/cxt")
	wantRepaired := 1
	if runtime.GOOS == "windows" {
		wantRepaired = 0
	}
	if len(got) != 1 || got[0].Err != nil || got[0].Added != 0 || got[0].Repaired != wantRepaired {
		t.Fatalf("results %+v", got)
	}
	if hooks := readHooks(t, UserClaudeSettings(home)); len(hooks) != 1 {
		t.Fatalf("events were added: %+v", hooks)
	}
	if _, err := os.Stat(CodexHooks(home)); err == nil {
		t.Fatal("the Codex file was written")
	}

	// The lazy run writes its stamp, and a fresh stamp skips the next run.
	EnsureUserHooksLazily("/usr/local/bin/cxt")
	stampPath := filepath.Join(home, ".cxt", hooksDir, ensuredFile)
	if _, err := os.Stat(stampPath); err != nil {
		t.Fatal("no stamp")
	}
	writeFile(t, UserClaudeSettings(home), stale)
	EnsureUserHooksLazily("/somewhere/else/cxt")
	if data, _ := os.ReadFile(UserClaudeSettings(home)); string(data) != stale {
		t.Fatal("a fresh stamp did not skip the run for another program")
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(stampPath, old, old); err != nil {
		t.Fatal(err)
	}
	EnsureUserHooksLazily("/usr/local/bin/cxt")
	if data, _ := os.ReadFile(UserClaudeSettings(home)); runtime.GOOS != "windows" && string(data) == stale {
		t.Fatal("an old stamp did not run")
	}

	if err := SetUserHooksOff(true); err != nil {
		t.Fatal(err)
	}
	if got := EnsureUserHooks("/usr/local/bin/cxt"); got != nil {
		t.Fatalf("turned off: %+v", got)
	}
}
