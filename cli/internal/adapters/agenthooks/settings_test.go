package agenthooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A user settings file with keys, hooks of its own and odd formatting.
const userSettings = `{
    "model":"opus",   "permissions": {"allow": ["Bash(ls:*)"]},
  "hooks": {
     "Stop": [ { "matcher": "", "hooks": [ {"type":"command","command":"say done","timeout":3} ] } ],
     "PreToolUse": [{"matcher":"Bash","hooks":[{"type":"command","command":"guard.sh"}]}]
  },
  "env": {"A": "1"}
}`

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return out
}

func TestMergeIntoAUserSettingsFileKeepsEverythingElse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(userSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := Merge(path, "claude", ScopeUser)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	data, _ := os.ReadFile(path)
	text := string(data)
	// The keys keep their order, cxt's events come after the user's.
	order := []string{`"model"`, `"permissions"`, `"hooks"`, `"Stop"`, `"PreToolUse"`, `"SessionStart"`, `"env"`}
	last := -1
	for _, key := range order {
		at := strings.Index(text, key)
		if at <= last {
			t.Fatalf("%s out of order in %s", key, text)
		}
		last = at
	}
	for _, kept := range []string{"say done", "guard.sh", "Bash(ls:*)", `"timeout": 3`} {
		if !strings.Contains(text, kept) {
			t.Fatalf("%s was lost: %s", kept, text)
		}
	}
	present, err := Present(path, "claude", ScopeUser)
	if err != nil || len(present) != 4 {
		t.Fatalf("present %v %v", present, err)
	}
	if !strings.Contains(text, "cxt hook --provider claude --event Stop --scope user") {
		t.Fatalf("user command missing: %s", text)
	}
	// The project's entries are other commands, and are not taken for them.
	if project, _ := Present(path, "claude", ScopeProject); len(project) != 0 {
		t.Fatalf("user entries read as project ones: %v", project)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode changed to %v", info.Mode())
	}
	// Merging again changes nothing.
	if changed, err := Merge(path, "claude", ScopeUser); err != nil || changed {
		t.Fatalf("second merge changed=%v err=%v", changed, err)
	}
	// Both scopes in one file (a session's project is the home folder).
	if changed, err := Merge(path, "claude", ScopeProject); err != nil || !changed {
		t.Fatalf("project merge changed=%v err=%v", changed, err)
	}
	root := readJSON(t, path)
	if stop := root["hooks"].(map[string]any)["Stop"].([]any); len(stop) != 3 {
		t.Fatalf("Stop entries: %v", stop)
	}
}

func TestMergeRefusesAFileItCannotRead(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"comments":   "{\n  // my settings\n  \"model\": \"opus\"\n}\n",
		"trailing":   `{"model":"opus",}`,
		"array":      `[]`,
		"hooks list": `{"hooks": []}`,
		"event map":  `{"hooks": {"Stop": {"x": 1}}}`,
	} {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".json")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if changed, err := Merge(path, "claude", ScopeUser); err == nil || changed {
			t.Fatalf("%s: changed=%v err=%v", name, changed, err)
		}
		if data, _ := os.ReadFile(path); string(data) != content {
			t.Fatalf("%s: the file was changed: %s", name, data)
		}
	}
	// A missing file and an empty one are created with the hooks.
	for _, path := range []string{filepath.Join(dir, "new", ".claude", "settings.json"), filepath.Join(dir, "empty.json")} {
		if strings.HasSuffix(path, "empty.json") {
			_ = os.WriteFile(path, nil, 0o644)
		}
		if changed, err := Merge(path, "claude", ScopeUser); err != nil || !changed {
			t.Fatalf("%s: changed=%v err=%v", path, changed, err)
		}
		if present, _ := Present(path, "claude", ScopeUser); len(present) != 4 {
			t.Fatalf("%s: %v", path, present)
		}
	}
}

func TestMergeFollowsAUserSettingsLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "claude-settings.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"model":"opus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(link, "claude", ScopeUser); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced")
	}
	if present, _ := Present(target, "claude", ScopeUser); len(present) != 4 {
		t.Fatalf("the target holds %v", present)
	}
	// A repository's file is never followed.
	if _, err := Merge(link, "claude", ScopeProject); err == nil {
		t.Fatal("a linked project file was written")
	}
}

func TestRemoveTakesOutOnlyCxtsEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(userSettings), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(path, "claude", ScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(path, "claude", ScopeProject); err != nil {
		t.Fatal(err)
	}
	// An entry the user shares with cxt's command keeps the user's command.
	root := readJSON(t, path)
	hooks := root["hooks"].(map[string]any)
	hooks["Stop"] = append(hooks["Stop"].([]any), map[string]any{"hooks": []any{
		map[string]any{"type": "command", "command": "cxt hook --provider claude --event Stop --scope user"},
		map[string]any{"type": "command", "command": "mine.sh"},
	}})
	data, _ := json.Marshal(root)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	removed, err := Remove(path, "claude", ScopeUser)
	if err != nil || removed != 5 {
		t.Fatalf("removed %d, %v", removed, err)
	}
	text, _ := os.ReadFile(path)
	if strings.Contains(string(text), "--scope user") {
		t.Fatalf("a user-level command is left: %s", text)
	}
	for _, kept := range []string{"say done", "guard.sh", "mine.sh", "Bash(ls:*)", `"env"`, "cxt hook --provider claude --event SessionEnd"} {
		if !strings.Contains(string(text), kept) {
			t.Fatalf("%s was removed: %s", kept, text)
		}
	}
	// The project's entries go with the project scope, and the events they
	// leave empty go too; the user's stay.
	if removed, err := Remove(path, "claude", ScopeProject); err != nil || removed != 4 {
		t.Fatalf("project: removed %d, %v", removed, err)
	}
	root = readJSON(t, path)
	hooks = root["hooks"].(map[string]any)
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "SessionEnd"} {
		if _, ok := hooks[event]; ok {
			t.Fatalf("empty event %s left: %v", event, hooks)
		}
	}
	if len(hooks["Stop"].([]any)) != 2 || hooks["PreToolUse"] == nil {
		t.Fatalf("user hooks: %v", hooks)
	}
	// Nothing left to remove: the file is not written.
	before, _ := os.ReadFile(path)
	if removed, err := Remove(path, "claude", ScopeUser); err != nil || removed != 0 {
		t.Fatalf("again: %d %v", removed, err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("the file was rewritten")
	}
	// A file that holds only cxt's hooks loses its "hooks".
	only := filepath.Join(t.TempDir(), "hooks.json")
	if _, err := Merge(only, "codex", ScopeProject); err != nil {
		t.Fatal(err)
	}
	if removed, err := Remove(only, "codex", ScopeProject); err != nil || removed != 4 {
		t.Fatalf("codex: %d %v", removed, err)
	}
	if data, _ := os.ReadFile(only); strings.TrimSpace(string(data)) != "{}" {
		t.Fatalf("codex file: %s", data)
	}
	if removed, err := Remove(filepath.Join(t.TempDir(), "missing.json"), "codex", ScopeProject); err != nil || removed != 0 {
		t.Fatalf("missing: %d %v", removed, err)
	}
}
