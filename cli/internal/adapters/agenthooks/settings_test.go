package agenthooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A user settings file with keys, hooks of its own and odd formatting.
const userSettings = `{
    "model":"opus",   "permissions": {"allow": ["Bash(ls:*)"]},
  "hooks": {
     "Stop": [ { "matcher": "", "hooks": [ {"type":"command","command":"say <done> && ok","timeout":3} ] } ],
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
	for _, kept := range []string{"say <done> && ok", "guard.sh", "Bash(ls:*)", `"timeout": 3`} {
		if !strings.Contains(text, kept) {
			t.Fatalf("%s was lost: %s", kept, text)
		}
	}
	present, err := Present(path, "claude", ScopeUser)
	if err != nil || len(present) != 4 {
		t.Fatalf("present %v %v", present, err)
	}
	if !strings.Contains(text, "cxt hook --provider claude --event Stop@user") {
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

// A file that was cut off is named as one, wherever it ends and whatever Go
// calls it; a file that is wrong in another way is not.
func TestASettingsFileThatWasCutOffIsSaidSo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	for content, cutOff := range map[string]bool{
		`{`: true, `{"a`: true, `{"a"`: true, `{"a":`: true, `{"a":1`: true, `{"a":1,`: true, `{"a":[1`: true,
		`{x`: false, `[`: false, `{"a":1} x`: false, `{"a":1}{`: false, `{"hooks": []}`: false,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Merge(path, "claude", ScopeUser)
		if err == nil || strings.Contains(err.Error(), "(the file ends too early)") != cutOff {
			t.Errorf("%s: %v", content, err)
		}
	}
}

func TestMergeKeepsTheFilesLayoutAndBytes(t *testing.T) {
	dir := t.TempDir()
	// A file laid out with tabs keeps its tabs, and merging then removing
	// cxt's hooks gives back the same bytes.
	original := "{\n\t\"model\": \"opus\",\n\t\"hooks\": {\n\t\t\"Stop\": [\n\t\t\t{\n\t\t\t\t\"hooks\": [\n\t\t\t\t\t{\n\t\t\t\t\t\t\"type\": \"command\",\n\t\t\t\t\t\t\"command\": \"echo <a> & b\"\n\t\t\t\t\t}\n\t\t\t\t]\n\t\t\t}\n\t\t]\n\t}\n}\n"
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(path, "claude", ScopeUser); err != nil {
		t.Fatal(err)
	}
	merged, _ := os.ReadFile(path)
	if !strings.Contains(string(merged), "\n\t\"hooks\": {") || strings.Contains(string(merged), "\\u003c") || !strings.Contains(string(merged), "echo <a> & b") {
		t.Fatalf("layout or characters changed: %s", merged)
	}
	if _, err := Remove(path, "claude", ScopeUser); err != nil {
		t.Fatal(err)
	}
	if back, _ := os.ReadFile(path); string(back) != original {
		t.Fatalf("merge then remove changed the bytes:\n%s\nwant\n%s", back, original)
	}
	// A file the tool wrote after cxt read it is not replaced.
	file, err := readSettings(path, false)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(path, []byte(original+" "), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := file.write(); !errors.Is(err, ErrChanged) {
		t.Fatalf("a concurrent write: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != original+" " {
		t.Fatal("the tool's write was replaced")
	}
	// A file larger than cxt reads is left alone.
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, append([]byte(`{"x":"`), append(bytes.Repeat([]byte("a"), settingsMax), '"', '}')...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(big, "claude", ScopeUser); err == nil {
		t.Fatal("a huge file was merged")
	}
}

func TestMergeFollowsALinkedClaudeFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	dotfiles := filepath.Join(home, "dotfiles", "claude")
	if err := os.MkdirAll(dotfiles, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dotfiles, "settings.json"), []byte(`{"model":"opus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfiles, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".claude", "settings.json")
	if changed, err := Merge(path, "claude", ScopeUser); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if info, err := os.Lstat(filepath.Join(home, ".claude")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the linked folder was replaced")
	}
	if present, _ := Present(filepath.Join(dotfiles, "settings.json"), "claude", ScopeUser); len(present) != 4 {
		t.Fatalf("the linked file holds %v", present)
	}
}

func TestProjectHasReadsTheProjectsEntries(t *testing.T) {
	project := t.TempDir()
	if ProjectHas(project, "Stop") || ProjectHas("", "Stop") {
		t.Fatal("an empty project has the hook")
	}
	local := filepath.Join(project, ".claude", "settings.local.json")
	if _, err := Merge(local, "claude", ScopeProject); err != nil {
		t.Fatal(err)
	}
	if !ProjectHas(project, "Stop") || !ProjectHas(project, "SessionStart") {
		t.Fatal("settings.local.json was not read")
	}
	// A user-level entry in the project folder (the home folder as project)
	// is not the project's.
	home := t.TempDir()
	if _, err := Merge(UserClaudeSettings(home), "claude", ScopeUser); err != nil {
		t.Fatal(err)
	}
	if ProjectHas(home, "Stop") {
		t.Fatal("a user-level entry was taken for the project's")
	}
	if runtime.GOOS != "windows" {
		linked := t.TempDir()
		if err := os.Symlink(filepath.Join(project, ".claude"), filepath.Join(linked, ".claude")); err != nil {
			t.Fatal(err)
		}
		if !ProjectHas(linked, "Stop") {
			t.Fatal("a linked .claude folder was not read")
		}
	}
	// Not JSON: no entry.
	broken := t.TempDir()
	_ = os.MkdirAll(filepath.Join(broken, ".claude"), 0o755)
	_ = os.WriteFile(filepath.Join(broken, ".claude", "settings.json"), []byte("{ // cxt hook --provider claude --event Stop\n}"), 0o644)
	if ProjectHas(broken, "Stop") {
		t.Fatal("a file that is not JSON has the hook")
	}
}

func TestTheUserCommandIsTakenAsNothingByAnOlderCxt(t *testing.T) {
	// An older cxt rejects an unknown flag with exit status 2 and takes an
	// unknown event as nothing to do: the user-level entry carries its mark
	// on the event, never as a flag.
	for _, event := range Events {
		command := Command("claude", event.Name, ScopeUser)
		fields := strings.Fields(command)
		for _, field := range fields {
			if strings.HasPrefix(field, "--") && field != "--provider" && field != "--event" {
				t.Fatalf("%s carries a flag an older cxt rejects", command)
			}
		}
		name, user := ParseEvent(fields[len(fields)-1])
		if name != event.Name || !user {
			t.Fatalf("%s parses as %q %v", command, name, user)
		}
		if name, user := ParseEvent(event.Name); name != event.Name || user {
			t.Fatalf("project event %s parses as user", event.Name)
		}
	}
}

func TestMergeFollowsAUserSettingsLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	target := filepath.Join(home, "dotfiles", "claude-settings.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"model":"opus"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	link := UserClaudeSettings(home)
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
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
	// A linked ~/.codex is followed too: where the file lives decides, not
	// the entry's scope.
	codexDir := filepath.Join(home, "dotfiles", "codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(codexDir, filepath.Join(home, ".codex")); err != nil {
		t.Fatal(err)
	}
	if changed, err := Merge(CodexHooks(home), "codex", ScopeProject); err != nil || !changed {
		t.Fatalf("linked ~/.codex: changed=%v err=%v", changed, err)
	}
	if removed, err := Remove(CodexHooks(home), "codex", ScopeProject); err != nil || removed != 4 {
		t.Fatalf("linked ~/.codex remove: %d %v", removed, err)
	}
	// A linked file anywhere else, as in a repository, is never followed.
	other := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Symlink(target, other); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(other, "claude", ScopeProject); err == nil {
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
		map[string]any{"type": "command", "command": "cxt hook --provider claude --event Stop@user"},
		map[string]any{"type": "command", "command": "mine.sh"},
	}})
	data := jsonValue(root)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	removed, err := Remove(path, "claude", ScopeUser)
	if err != nil || removed != 5 {
		t.Fatalf("removed %d, %v", removed, err)
	}
	text, _ := os.ReadFile(path)
	if strings.Contains(string(text), "@user") {
		t.Fatalf("a user-level command is left: %s", text)
	}
	for _, kept := range []string{"say <done> && ok", "guard.sh", "mine.sh", "Bash(ls:*)", `"env"`, "cxt hook --provider claude --event SessionEnd"} {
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
