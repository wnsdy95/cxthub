package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
)

func TestMergeCodexHooksIncludesDesktopSessionEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(path, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-hook"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := mergeAgentHooks(path, "codex")
	if err != nil || !changed {
		t.Fatalf("first merge changed=%v err=%v", changed, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Hooks map[string][]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"} {
		entries := root.Hooks[event]
		found := false
		for _, raw := range entries {
			if strings.Contains(string(raw), "cxt hook --provider codex --event "+event) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s cxt hook missing: %s", event, data)
		}
	}
	if !strings.Contains(string(data), "user-hook") {
		t.Fatal("existing user hook was overwritten")
	}
	if changed, err := mergeAgentHooks(path, "codex"); err != nil || changed {
		t.Fatalf("idempotent merge changed=%v err=%v", changed, err)
	}
}

func TestUninstallUserHooksRemovesOnlyCxtsEntries(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	claude := filepath.Join(home, ".claude", "settings.json")
	codex := filepath.Join(home, ".codex", "hooks.json")
	for path, content := range map[string]string{
		claude: `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`,
		codex:  `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-hook"}]}]}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := agenthooks.Merge(claude, "claude", agenthooks.ScopeUser); err != nil {
		t.Fatal(err)
	}
	if _, err := mergeAgentHooks(codex, "codex"); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := uninstallUserHooks(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "removed the 4 cxt hooks") {
		t.Fatalf("output: %s", out.String())
	}
	for path, kept := range map[string]string{claude: "say done", codex: "user-hook"} {
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), "cxt hook") || !strings.Contains(string(data), kept) {
			t.Fatalf("%s: %s", path, data)
		}
	}
	if data, _ := os.ReadFile(claude); !strings.Contains(string(data), `"model": "opus"`) {
		t.Fatalf("claude settings lost a key: %s", data)
	}
	// A repository's own entries are not the user's and stay.
	repo := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if _, err := mergeAgentHooks(repo, "claude"); err != nil {
		t.Fatal(err)
	}
	if err := uninstallUserHooks(&out); err != nil {
		t.Fatal(err)
	}
	if present, _ := agenthooks.Present(repo, "claude", agenthooks.ScopeProject); len(present) != 4 {
		t.Fatalf("project hooks: %v", present)
	}
}

func TestHookArgumentsTakeTheUserScope(t *testing.T) {
	for args, valid := range map[string]bool{
		"hook --provider claude --event Stop@user":         true,
		"hook --provider claude --event Stop":              true,
		"hook --provider claude --event Stop --scope user": false,
		"hooks uninstall --user":                           true,
		"hooks install --user":                             true,
		"hooks uninstall":                                  true,
	} {
		fields := strings.Fields(args)
		_, _, err := parseCommand(fields[0], fields[1:])
		if (err == nil) != valid {
			t.Errorf("%s: %v", args, err)
		}
	}
}

// cxt hooks uninstall --user is a choice cxt keeps: cxt hooks install --user
// takes it back.
func TestTheUserHooksStayOffUntilInstalledAgain(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{".claude", ".codex"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	if err := installUserHooks(&out); err != nil {
		t.Fatal(err)
	}
	claude := agenthooks.UserClaudeSettings(home)
	if present, _ := agenthooks.Present(claude, "claude", agenthooks.ScopeUser); len(present) != 4 {
		t.Fatalf("installed: %v\n%s", present, out.String())
	}
	if present, _ := agenthooks.Present(agenthooks.CodexHooks(home), "codex", agenthooks.ScopeProject); len(present) != 4 {
		t.Fatalf("codex installed: %v", present)
	}
	if err := uninstallUserHooks(&out); err != nil {
		t.Fatal(err)
	}
	if !agenthooks.UserHooksOff() {
		t.Fatal("the choice was not kept")
	}
	if err := installUserHooks(&out); err != nil || agenthooks.UserHooksOff() {
		t.Fatalf("install again: %v off=%v", err, agenthooks.UserHooksOff())
	}
}
