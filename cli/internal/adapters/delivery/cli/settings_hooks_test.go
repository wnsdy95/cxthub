package cli

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// settingsTestRepo is a repository set up for cxt whose .claude/settings.json
// holds what is given.
func settingsTestRepo(t *testing.T, settings string) (repo, path string) {
	t.Helper()
	repo = t.TempDir()
	activationTestGit(t, repo, "init", "-b", "main")
	t.Chdir(repo)
	t.Setenv("CXT_REMOTE", "https://synthetic.invalid/api/v1")
	if err := os.MkdirAll(filepath.Join(repo, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".cxt", "HEAD"), []byte("cxt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(repo, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo, path
}

func teamClaude(settings string) *settingsTestTeam {
	return &settingsTestTeam{objects: map[domain.ContentHash]domain.SettingsBundle{}, bundles: map[string]domain.SettingsBundle{
		"claude": {Kind: "claude", Files: []domain.SettingsFile{{Path: "settings.json", ContentB64: base64.StdEncoding.EncodeToString([]byte(settings))}}},
	}}
}

// The team's .claude replaces this computer's, but cxt's hooks stay: a team
// folder made before cxt was set up holds none, and without them no session
// is read any more. A .claude that had none is not given them by a pull.
func TestSettingsPullKeepsCxtsHooks(t *testing.T) {
	_, path := settingsTestRepo(t, `{"mine":true}`)
	if _, err := mergeAgentHooks(path, "claude"); err != nil {
		t.Fatal(err)
	}
	team := teamClaude(`{"team":true}`)
	c := &Container{Connection: settingsTestConnection{}, Settings: team, SettingsObjects: team}
	if err := Run(c, []string{"cxt", "settings", "pull"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"team": true`) || strings.Contains(string(data), "mine") {
		t.Fatalf("the team's settings were not applied: %s", data)
	}
	if present, err := agenthooks.Present(path, "claude", agenthooks.ScopeProject); err != nil || len(present) != 4 {
		t.Fatalf("cxt's hooks after the pull: %v %v\n%s", present, err, data)
	}
	// The folder as it was, hooks and all, is kept.
	if backups := loadBackups("."); len(backups) != 1 || backups[0].Claude == "" {
		t.Fatalf("backups: %+v", backups)
	}

	// Someone who took the hooks out keeps them out.
	_, path = settingsTestRepo(t, `{"mine":true}`)
	if err := Run(c, []string{"cxt", "settings", "pull"}); err != nil {
		t.Fatal(err)
	}
	if present, err := agenthooks.Present(path, "claude", agenthooks.ScopeProject); err != nil || len(present) != 0 {
		t.Fatalf("hooks added to a folder that had none: %v %v", present, err)
	}
}

// A folder that cannot be restored is said, and the restore fails.
func TestSettingsRestoreSaysWhatItCouldNotRestore(t *testing.T) {
	repo, path := settingsTestRepo(t, `{"mine":true}`)
	team := teamClaude(`{"team":true}`)
	c := &Container{Connection: settingsTestConnection{}, Settings: team, SettingsObjects: team}
	if err := Run(c, []string{"cxt", "settings", "pull"}); err != nil {
		t.Fatal(err)
	}
	// The kept folder is gone from the store.
	team.objects = map[domain.ContentHash]domain.SettingsBundle{}
	err := Run(c, []string{"cxt", "settings", "restore", "0"})
	if err == nil || !strings.Contains(err.Error(), "not restored: .claude") {
		t.Fatalf("a restore of a backup that cannot be read: %v", err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "team") {
		t.Fatalf("the folder changed: %s", data)
	}
	if backups := loadBackups(repo); len(backups) != 2 || backups[0].Note != "restore previous state" {
		t.Fatalf("backups: %+v", backups)
	}
}

func TestSetupFailsWhenAStepFailed(t *testing.T) {
	for _, tc := range []struct {
		failed        int
		githubMissing bool
		want          string
	}{
		{0, false, ""},
		{2, false, "not complete: 2 step(s) failed"},
		{0, true, "not connected to GitHub — open https://example.test/connect, pair the repository there, then run cxt setup again; everything on this computer is set up"},
		{1, true, "1 step(s) failed, each marked ✗ above; fix what each says and run cxt setup again; and this repository is not connected to GitHub — open https://example.test/connect, pair the repository there, then run cxt setup again"},
	} {
		err := setupOutcome(tc.failed, tc.githubMissing, "https://example.test/connect")
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}
