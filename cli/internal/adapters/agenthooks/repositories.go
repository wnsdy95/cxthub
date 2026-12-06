// Package agenthooks keeps what cxt adds outside a repository so that the
// agent hooks act wherever a session starts:
//
//   - the list of repositories set up on this computer (~/.cxt/repositories.json),
//     which a hook in a folder that is not itself a set-up repository reads to
//     find the repositories under it;
//   - the cxt entries in the tools' hook settings (~/.claude/settings.json,
//     .claude/settings.json in a repository, ~/.codex/hooks.json): merging
//     them in, finding them and removing exactly them;
//   - the claim that lets one of two hooks run for the same event act, when
//     Claude Code runs the user-level and the project-level hook together.
package agenthooks

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

const (
	repositoriesFile    = "repositories.json"
	repositoriesLock    = "repositories.lock"
	repositoriesVersion = 1
	// MaxRepositories bounds the list: the most recently set up are kept.
	MaxRepositories = 256
	// MaxHookRepositories bounds how many repositories one hook acts for.
	MaxHookRepositories = 8
	// repositoriesMax bounds what is read of the file.
	repositoriesMax = 1 << 20
)

// repositoriesDoc is the file's content.
type repositoriesDoc struct {
	Version      int      `json:"version"`
	Repositories []string `json:"repositories"`
}

// cxtDir is ~/.cxt.
func cxtDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cxt"), nil
}

// Canonical returns the absolute path with symbolic links resolved, so that
// a folder named through a link (/tmp and /private/tmp on macOS) compares
// equal to itself. A path that cannot be resolved is cleaned only.
func Canonical(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return filepath.Clean(path)
}

// Within says whether path is base or a folder under it. Both are canonical.
func Within(path, base string) bool {
	if path == base {
		return true
	}
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// readRepositories reads the list; a missing or unreadable file is empty.
func readRepositories(dir string) []string {
	f, err := providerfs.OpenRegularFile(filepath.Join(dir, repositoriesFile))
	if err != nil {
		return nil
	}
	defer f.Close()
	var doc repositoriesDoc
	if err := json.NewDecoder(io.LimitReader(f, repositoriesMax)).Decode(&doc); err != nil || doc.Version != repositoriesVersion {
		return nil
	}
	out := make([]string, 0, len(doc.Repositories))
	for _, path := range doc.Repositories {
		if filepath.IsAbs(path) && filepath.Clean(path) == path {
			out = append(out, path)
		}
	}
	return out
}

// Repositories returns the listed repositories that are still set up, as
// setUp says, in the order they were listed. It writes nothing: a hook only
// reads the list.
func Repositories(setUp func(string) bool) []string {
	dir, err := cxtDir()
	if err != nil {
		return nil
	}
	var out []string
	for _, path := range readRepositories(dir) {
		if setUp == nil || setUp(path) {
			out = append(out, path)
		}
	}
	return out
}

// AddRepository lists root as a set-up repository, last, and drops every
// listed path that setUp no longer finds set up. Writers take a lock of
// their own, so two setups at once each keep the other's entry, and the
// file is replaced in one rename, readable only by its owner.
func AddRepository(ctx context.Context, root string, setUp func(string) bool) error {
	root = Canonical(root)
	return updateRepositories(ctx, func(list []string) []string {
		out := make([]string, 0, len(list)+1)
		for _, path := range list {
			if path == root || (setUp != nil && !setUp(path)) {
				continue
			}
			out = append(out, path)
		}
		out = append(out, root)
		if len(out) > MaxRepositories {
			out = out[len(out)-MaxRepositories:]
		}
		return out
	})
}

func updateRepositories(ctx context.Context, change func([]string) []string) error {
	dir, err := cxtDir()
	if err != nil {
		return err
	}
	if err := providerfs.EnsurePrivateDir(dir); err != nil {
		return err
	}
	lock, err := platform.OpenNoFollow(filepath.Join(dir, repositoriesLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := platform.Lock(wait, lock, platform.Exclusive, 10*time.Millisecond); err != nil {
		return err
	}
	defer platform.Unlock(lock)
	list := change(readRepositories(dir))
	if list == nil {
		list = []string{}
	}
	data, err := json.MarshalIndent(repositoriesDoc{Version: repositoriesVersion, Repositories: list}, "", "  ")
	if err != nil {
		return err
	}
	return providerfs.WriteRegularFileAtomic(filepath.Join(dir, repositoriesFile), append(data, '\n'), 0o600)
}

// Targets are the repositories a hook in cwd acts for when cwd is not
// itself in a set-up repository: each listed repository under cwd, and the
// listed one that holds cwd, if any; at most limit of them, the nearest to
// cwd first. setUp is asked only about the candidates, and not once ctx
// has ended.
func Targets(ctx context.Context, cwd string, limit int, setUp func(string) bool) []string {
	dir, err := cxtDir()
	if err != nil || limit <= 0 {
		return nil
	}
	cwd = Canonical(cwd)
	var candidates []string
	holder := ""
	for _, path := range readRepositories(dir) {
		switch {
		case Within(path, cwd):
			candidates = append(candidates, path)
		case Within(cwd, path) && len(path) > len(holder):
			holder = path
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		di, dj := strings.Count(candidates[i], string(filepath.Separator)), strings.Count(candidates[j], string(filepath.Separator))
		if di != dj {
			return di < dj
		}
		return candidates[i] < candidates[j]
	})
	if holder != "" {
		candidates = append([]string{holder}, candidates...)
	}
	var out []string
	for _, path := range candidates {
		if len(out) == limit || ctx.Err() != nil {
			break
		}
		if setUp == nil || setUp(path) {
			out = append(out, path)
		}
	}
	return out
}
