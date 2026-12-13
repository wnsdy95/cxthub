// settings_sync.go — the team's settings folders (.claude, .agents, .codex) and the backups of what they replaced.
//
// `cxt settings pull` and `cxt setup` replace the local folders with the
// team's. Before a folder is replaced, its state is stored as a
// content-addressed object and noted on a stack of backups, so that
// `cxt settings restore` can bring it back. Restoring is itself backed up.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// settingsBackup is a single settings folder state before replacement (hash is the local settingsobjs object).
type settingsBackup struct {
	At     time.Time          `json:"at"`
	Note   string             `json:"note"`
	Claude domain.ContentHash `json:"claude,omitempty"`
	Agents domain.ContentHash `json:"agents,omitempty"`
	Codex  domain.ContentHash `json:"codex,omitempty"`
}

func loadBackups(cwd string) []settingsBackup {
	cwd = cxtRepoRoot(context.Background(), cwd)
	var out []settingsBackup
	if b, err := providerfs.ReadRepoFile(cwd, filepath.Join(".cxt", "settings-backups.json")); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func saveBackups(cwd string, list []settingsBackup) error {
	cwd = cxtRepoRoot(context.Background(), cwd)
	if len(list) > 50 {
		list = list[:50] // stack limit
	}
	b, _ := json.MarshalIndent(list, "", "  ")
	return providerfs.WriteRepoFileAtomic(cwd, filepath.Join(".cxt", "settings-backups.json"), b, 0o644)
}

// rememberSettings reads the settings folders as they are now and returns
// what stores that state and puts it on the stack of backups. The caller
// calls it only after it replaced something, so that a pull that changed
// nothing writes nothing.
func rememberSettings(ctx context.Context, c *Container, cwd, note string) func() {
	kinds := []string{"claude", "agents", "codex"}
	before := map[string]domain.SettingsBundle{}
	for _, kind := range kinds {
		if bundle, ok := capture.ReadSettingsDir(cwd, kind); ok {
			before[kind] = bundle
		}
	}
	return func() {
		if c == nil || c.SettingsObjects == nil || len(before) == 0 {
			return
		}
		stored := map[string]domain.ContentHash{}
		for kind, bundle := range before {
			if hash, err := c.SettingsObjects.PutSettingsObject(ctx, bundle); err == nil {
				stored[kind] = hash
			}
		}
		if len(stored) == 0 {
			return
		}
		entry := settingsBackup{At: time.Now().UTC(), Note: note, Claude: stored["claude"], Agents: stored["agents"], Codex: stored["codex"]}
		_ = saveBackups(cwd, append([]settingsBackup{entry}, loadBackups(cwd)...))
	}
}

// teamSettings is what applyTeamSettings did.
type teamSettings struct {
	// Applied counts the files written, Kinds the folders replaced, in order.
	Applied int
	Kinds   []string
	Files   map[string]int
	// Err is the folder that could not be replaced, with why; the folders
	// before it stay replaced.
	Err error
	// Hooks is set when the team's .claude replaced one that held cxt's
	// hooks: what putting them back did, and HooksErr why it failed.
	Hooks    *agenthooks.EnsureResult
	HooksErr error
}

// applyTeamSettings replaces the settings folders with the team's, keeps
// the folders as they were on the stack of backups when anything was
// replaced, and keeps cxt's hooks: a team's .claude made before cxt was set
// up holds none, and replacing the folder took away the hooks this
// computer's .claude/settings.json had, so that no session was read
// any more. A folder the team has none of is not an error.
func applyTeamSettings(ctx context.Context, c *Container, cwd, repoID, note string) teamSettings {
	out := teamSettings{Files: map[string]int{}}
	claudeSettings := filepath.Join(cwd, ".claude", "settings.json")
	present, _ := agenthooks.Present(claudeSettings, "claude", agenthooks.ScopeProject)
	keep := rememberSettings(ctx, c, cwd, note)
	for _, kind := range []string{"claude", "agents", "codex"} {
		n, err := applySettings(ctx, c, cwd, repoID, kind)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			out.Err = fmt.Errorf(".%s: %w", kind, err)
			break
		}
		if n > 0 {
			out.Applied += n
			out.Kinds = append(out.Kinds, kind)
			out.Files[kind] = n
		}
	}
	if out.Applied == 0 {
		return out
	}
	keep()
	if out.Files["claude"] > 0 && len(present) > 0 {
		result, err := mergeAgentHooks(claudeSettings, "claude")
		out.Hooks, out.HooksErr = &result, err
	}
	return out
}

// describeKeptHooks is the line that says what putting cxt's hooks back in
// the team's .claude/settings.json did, with its mark; empty when nothing
// was to be put back.
func describeKeptHooks(r teamSettings) (mark, line string) {
	switch {
	case r.Hooks == nil:
		return "", ""
	case r.HooksErr != nil:
		return setupMissing, fmt.Sprintf("cxt's hooks were not put back in the team's .claude/settings.json: %v; run cxt setup again", r.HooksErr)
	case r.Hooks.Changed():
		return setupDone, "cxt's hooks put back in .claude/settings.json: the team's has none (git commit to share them with the team)"
	}
	return setupDone, "cxt's hooks are in the team's .claude/settings.json"
}

// currentSettingsHashes stores the current folder state as an object and returns the hash (returns "" if none).
func currentSettingsHashes(ctx context.Context, c *Container, cwd string) (claude, agents, codex domain.ContentHash) {
	put := func(kind string) domain.ContentHash {
		if b, ok := capture.ReadSettingsDir(cwd, kind); ok {
			if h, err := c.SettingsObjects.PutSettingsObject(ctx, b); err == nil {
				return h
			}
		}
		return ""
	}
	return put("claude"), put("agents"), put("codex")
}

// inspectSettingsHashes computes identities without adding objects to .cxt.
// Backups still use currentSettingsHashes to durably preserve their contents.
func inspectSettingsHashes(cwd string) (claude, agents, codex domain.ContentHash, err error) {
	hashes := make([]domain.ContentHash, 3)
	for i, kind := range []string{"claude", "agents", "codex"} {
		bundle, ok := capture.ReadSettingsDir(cwd, kind)
		if !ok {
			continue
		}
		if err := domain.ValidateSettingsBundle(kind, "", bundle); err != nil {
			return "", "", "", err
		}
		hashes[i], err = domain.SettingsObjectHash(bundle)
		if err != nil {
			return "", "", "", err
		}
	}
	return hashes[0], hashes[1], hashes[2], nil
}

// restoreSettingsBackup restores the folder from the idx item in the backup stack (backing up the current state before restoration — symmetric).
func restoreSettingsBackup(ctx context.Context, c *Container, cwd string, idx int) error {
	backups := loadBackups(cwd)
	if idx < 0 || idx >= len(backups) {
		return fmt.Errorf("backup %d not found (check cxt settings list)", idx)
	}
	target := backups[idx]
	curClaude, curAgents, curCodex := currentSettingsHashes(ctx, c, cwd)
	backups = append([]settingsBackup{{At: time.Now().UTC(), Note: "restore previous state", Claude: curClaude, Agents: curAgents, Codex: curCodex}}, backups...)
	if err := saveBackups(cwd, backups); err != nil {
		return fmt.Errorf("nothing was restored: the folders as they are now could not be kept first: %w", err)
	}
	var failed []string
	for _, pair := range []struct {
		kind string
		h    domain.ContentHash
	}{{"claude", target.Claude}, {"agents", target.Agents}, {"codex", target.Codex}} {
		if pair.h == "" {
			continue
		}
		bundle, err := c.SettingsObjects.GetSettingsObject(ctx, pair.h)
		if err != nil {
			fmt.Printf("✗ .%s/ was not restored: its backup %s could not be read: %v\n", pair.kind, shortHash(pair.h), err)
			failed = append(failed, "."+pair.kind)
			continue
		}
		n, werr := capture.WriteSettingsDir(cwd, pair.kind, pair.h, bundle)
		if werr != nil {
			fmt.Printf("✗ .%s/ was not restored: %v\n", pair.kind, werr)
			failed = append(failed, "."+pair.kind)
			continue
		}
		fmt.Printf("restored .%s/ (%d files)\n", pair.kind, n)
	}
	if len(failed) > 0 {
		return fmt.Errorf("not restored: %s (said above); the folders as they were before this restore are backup@{0}", strings.Join(failed, ", "))
	}
	return nil
}
