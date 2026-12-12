package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
)

func TestMergeCodexHooksIncludesDesktopSessionEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(path, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-hook"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := mergeAgentHooks(path, "codex")
	if err != nil || result.Added != 4 {
		t.Fatalf("first merge %+v err=%v", result, err)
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
	if result, err := mergeAgentHooks(path, "codex"); err != nil || result.Changed() {
		t.Fatalf("idempotent merge %+v err=%v", result, err)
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

// Setting up from a linked worktree lists the checkout that holds .cxt as
// well, so that sessions there and in the other worktrees are acted for.
func TestSetupFromALinkedWorktreeListsTheMainCheckout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	main := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(main, "init", "-q", "-b", "main")
	git(main, "commit", "-q", "--allow-empty", "-m", "first")
	if _, err := gitctx.NewSetupMarker().MarkSetUp(ctx, main); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	git(main, "worktree", "add", "-q", linked)
	if err := listSetUpRepository(ctx, linked); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, repo := range agenthooks.Repositories() {
		listed[repo.Path] = true
	}
	if !listed[agenthooks.Canonical(main)] || !listed[agenthooks.Canonical(linked)] || len(listed) != 2 {
		t.Fatalf("listed %v", listed)
	}
}

// The team's .claude/settings.json never names a program of this computer.
func TestMergeTeamHooksNamesNoProgram(t *testing.T) {
	old := agentHookProgram
	agentHookProgram = func() string { return "/opt/cxt/bin/cxt" }
	t.Cleanup(func() { agentHookProgram = old })
	path := filepath.Join(t.TempDir(), "settings.json")
	if result, err := mergeAgentHooks(path, "claude"); err != nil || result.Added != 4 {
		t.Fatalf("%+v %v", result, err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "/opt/cxt") || !strings.Contains(string(data), "cxt hook --provider claude --event Stop") {
		t.Fatalf("team file: %s", data)
	}
}

func TestLoginAddsTheUserHooksOfInstalledTools(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var out strings.Builder
	ensureUserHooksAfterLogin(&out)
	if !strings.Contains(out.String(), "not installed") {
		t.Fatalf("no tool installed: %s", out.String())
	}
	for _, path := range []string{agenthooks.UserClaudeSettings(home), agenthooks.CodexHooks(home)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s was created for a tool that is not installed: %v", path, err)
		}
	}

	for _, dir := range []string{".claude", ".codex"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	ensureUserHooksAfterLogin(&out)
	if present, _ := agenthooks.Present(agenthooks.UserClaudeSettings(home), "claude", agenthooks.ScopeUser); len(present) == 0 {
		t.Fatalf("claude user hooks missing: %s", out.String())
	}
	if present, _ := agenthooks.Present(agenthooks.CodexHooks(home), "codex", agenthooks.ScopeProject); len(present) != 4 {
		t.Fatalf("codex hooks: %v (%s)", present, out.String())
	}
	if !strings.Contains(out.String(), "New checkouts") || !strings.Contains(out.String(), "approve them in Codex") {
		t.Fatalf("output: %s", out.String())
	}

	out.Reset()
	ensureUserHooksAfterLogin(&out)
	if strings.Contains(out.String(), "New checkouts") || strings.Count(out.String(), "up to date") != 2 {
		t.Fatalf("second login: %s", out.String())
	}

	// Hooks the person turned off stay off at the next login.
	if err := uninstallUserHooks(&out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	ensureUserHooksAfterLogin(&out)
	if !strings.Contains(out.String(), "cxt hooks install --user") {
		t.Fatalf("output: %s", out.String())
	}
	if present, _ := agenthooks.Present(agenthooks.UserClaudeSettings(home), "claude", agenthooks.ScopeUser); len(present) != 0 {
		t.Fatalf("login added hooks that were turned off: %v", present)
	}
}
