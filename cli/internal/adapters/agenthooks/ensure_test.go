package agenthooks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// An earlier version's entries: a stale matcher and timeout, a duplicate
// entry, an entry shared with someone else's command, and an event cxt no
// longer uses.
const staleSettings = `{
  "hooks": {
    "SessionStart": [{"matcher": "startup", "hooks": [{"type": "command", "command": "cxt hook --provider claude --event SessionStart@user", "timeout": 5}]}],
    "Stop": [
      {"hooks": [{"type": "command", "command": "say done"}, {"type": "command", "command": "cxt hook --provider claude --event Stop@user", "timeout": 10}]},
      {"hooks": [{"type": "command", "command": "cxt hook --provider claude --event Stop@user", "timeout": 10}]}
    ],
    "PreCompact": [{"hooks": [{"type": "command", "command": "cxt hook --provider claude --event PreCompact@user", "timeout": 10}]}],
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "guard.sh"}]}]
  }
}`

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

func TestEnsureRepairsOnlyCxtEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(staleSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	program := "/opt/cxt tools/bin/cxt"
	changed, err := Ensure(path, "claude", ScopeUser, program, true)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	hooks := readHooks(t, path)
	for _, event := range Events {
		var ours []entryView
		for _, entry := range hooks[event.Name] {
			for _, item := range entry.Hooks {
				if IsCommand(item.Command, "claude", ScopeUser) {
					ours = append(ours, entry)
				}
			}
		}
		if len(ours) != 1 || ours[0].Matcher != event.Matcher || len(ours[0].Hooks) != 1 || ours[0].Hooks[0].Timeout != hookTimeout || ours[0].Hooks[0].Command != ProgramCommand(program, "claude", event.Name, ScopeUser) {
			t.Fatalf("%s: %+v", event.Name, ours)
		}
	}
	if _, kept := hooks["PreCompact"]; kept {
		t.Fatalf("the entry of an event cxt no longer uses was kept: %+v", hooks["PreCompact"])
	}
	if stop := hooks["Stop"]; len(stop) != 2 || len(stop[0].Hooks) != 1 || stop[0].Hooks[0].Command != "say done" {
		t.Fatalf("someone else's command in a shared entry: %+v", stop)
	}
	if guard := hooks["PreToolUse"]; len(guard) != 1 || guard[0].Hooks[0].Command != "guard.sh" {
		t.Fatalf("someone else's event: %+v", guard)
	}
	if changed, err := Ensure(path, "claude", ScopeUser, program, true); err != nil || changed {
		t.Fatalf("a second run changed the file: %v %v", changed, err)
	}
	// A move of the program is an upgrade too.
	if changed, err := Ensure(path, "claude", ScopeUser, "/usr/local/bin/cxt", true); err != nil || !changed {
		t.Fatalf("another program: %v %v", changed, err)
	}
	// Every cxt still finds and removes them.
	if removed, err := Remove(path, "claude", ScopeUser); err != nil || removed != len(Events) {
		t.Fatalf("removed %d %v", removed, err)
	}
}

// Without rewrite (Codex), an existing cxt entry is left as it is and only a
// missing one is added.
func TestEnsureWithoutRewriteOnlyAdds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	stale := `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "cxt hook --provider codex --event Stop", "timeout": 3}]}]}}`
	if err := os.WriteFile(path, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := Ensure(path, "codex", ScopeProject, "/usr/local/bin/cxt", false)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	hooks := readHooks(t, path)
	if stop := hooks["Stop"]; len(stop) != 1 || stop[0].Hooks[0].Command != "cxt hook --provider codex --event Stop" || stop[0].Hooks[0].Timeout != 3 {
		t.Fatalf("an existing Codex entry was rewritten: %+v", stop)
	}
	if start := hooks["SessionStart"]; len(start) != 1 || start[0].Hooks[0].Command != ProgramCommand("/usr/local/bin/cxt", "codex", "SessionStart", ScopeProject) {
		t.Fatalf("a missing entry: %+v", start)
	}
	if changed, _ := Ensure(path, "codex", ScopeProject, "/usr/local/bin/cxt", false); changed {
		t.Fatal("a second run changed the file")
	}
}

// The command runs the installed program, and cxt from PATH once that is
// gone, through the shell, whatever the program's path holds.
func TestProgramCommandFallsBackToPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		if got := ProgramCommand(`C:\cxt\cxt.exe`, "claude", "Stop", ScopeUser); got != Command("claude", "Stop", ScopeUser) {
			t.Fatalf("windows: %s", got)
		}
		return
	}
	if got := ProgramCommand("", "claude", "Stop", ScopeUser); got != Command("claude", "Stop", ScopeUser) {
		t.Fatalf("no program: %s", got)
	}
	dir := t.TempDir()
	installed := filepath.Join(dir, "it's here", "cxt")
	onPath := filepath.Join(dir, "path")
	for _, folder := range []string{filepath.Dir(installed), onPath} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, said string) {
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+said+" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(installed, "installed")
	write(filepath.Join(onPath, "cxt"), "path")
	command := ProgramCommand(installed, "claude", "Stop", ScopeUser)
	if !IsCommand(command, "claude", ScopeUser) || IsCommand(command, "claude", ScopeProject) {
		t.Fatalf("not found as cxt's: %s", command)
	}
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

// cxt update and the collector repair the hooks in the home folder only for
// someone who set cxt up, and never once they turned them off.
func TestEnsureUserHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, dir := range []string{".claude", ".codex"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got := EnsureUserHooks("/usr/local/bin/cxt"); got != nil {
		t.Fatalf("nothing set up: %+v", got)
	}
	if err := AddRepository(t.Context(), t.TempDir(), "https://cxthub.example/acme/api", "github.com/acme/api"); err != nil {
		t.Fatal(err)
	}
	stale := `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "cxt hook --provider claude --event Stop@user", "timeout": 3}]}]}}`
	if err := os.WriteFile(UserClaudeSettings(home), []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	got := EnsureUserHooks("/usr/local/bin/cxt")
	if len(got) != 2 || !got[0].Changed || got[0].Err != nil || !got[1].Changed || got[1].Err != nil {
		t.Fatalf("results %+v", got)
	}
	if stop := readHooks(t, UserClaudeSettings(home))["Stop"]; len(stop) != 1 || stop[0].Hooks[0].Timeout != hookTimeout {
		t.Fatalf("the stale entry: %+v", stop)
	}
	if stamp("codex-added").IsZero() {
		t.Fatal("adding the Codex hooks was not noted for doctor")
	}
	EnsureUserHooksLazily("/usr/local/bin/cxt")
	if err := SetUserHooksOff(true); err != nil {
		t.Fatal(err)
	}
	if got := EnsureUserHooks("/usr/local/bin/cxt"); got != nil {
		t.Fatalf("turned off: %+v", got)
	}
}
