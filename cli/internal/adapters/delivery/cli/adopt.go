// adopt.go connects another Git checkout of a repository that is already on
// CXTHub, with no setup by the person: a second clone of a repository set up
// on this computer, or a clone of a repository that is on CXTHub but was
// never set up here.
//
// An agent hook that runs in a Git checkout where cxt is not set up starts a
// detached `cxt git-hook adopt` (SpawnAdopt), at most once in a while for
// the same checkout. That process finds the CXTHub repository the checkout's
// Git origin belongs to:
//
//  1. a repository listed in ~/.cxt/repositories.json with the same Git
//     origin, still set up and still connected to the same CXTHub origin;
//  2. otherwise the servers this computer is signed in to (cxt login), and
//     only they, are asked once per Git origin
//     (GET /repository-connections/by-git-origin), with a cache and a
//     backoff; they list only repositories the person can write to.
//
// Only when exactly one CXTHub repository is found is the checkout connected,
// as `cxt setup <url>` connects it: .cxt is made, the origin is checked with
// the server and saved, the Git hooks are installed and the checkout is
// listed. Nothing is created on the server and no file Git tracks changes:
// .cxt is kept out of Git with .git/info/exclude, and a hooks folder of the
// repository's own gets no hook. The next session in the checkout is told,
// every attempt is logged in ~/.cxt/adopt/log, and `git config cxt.adopt
// false` (or --global) keeps cxt from connecting a checkout.

package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// adoptCommand is the `cxt git-hook` name of the detached adoption.
const adoptCommand = "adopt"

// How long a checkout is left alone after an attempt: while one runs, after
// one that found nothing or was turned off, and after a failure.
var (
	adoptRunning = 10 * time.Minute
	adoptNothing = 24 * time.Hour
	adoptFailed  = time.Hour
	// adoptAskMax bounds the backoff of a server that did not answer.
	adoptAskMax = 24 * time.Hour
)

// adoptLogMax bounds the log; a longer one starts again.
const adoptLogMax = 256 << 10

// adoptMark is what is remembered of a checkout, or of a Git origin asked of
// the servers.
type adoptMark struct {
	Path     string    `json:"path,omitempty"`
	NextAt   time.Time `json:"next_at"`
	Outcome  string    `json:"outcome,omitempty"`
	Failures int       `json:"failures,omitempty"`
	// Origins are the CXTHub repositories the servers listed.
	Origins []string `json:"origins,omitempty"`
	Asked   bool     `json:"asked,omitempty"`
}

// adoptHome is ~/.cxt/adopt; a test replaces it.
var adoptHome = func() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cxt", "adopt"), nil
}

func adoptKey(kind, value string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + value))
	return kind + "-" + hex.EncodeToString(sum[:16]) + ".json"
}

func readAdoptMark(name string) adoptMark {
	var mark adoptMark
	dir, err := adoptHome()
	if err != nil {
		return mark
	}
	if b, err := providerfs.ReadRegularFile(filepath.Join(dir, name)); err == nil {
		_ = json.Unmarshal(b, &mark)
	}
	return mark
}

func writeAdoptMark(name string, mark adoptMark) {
	dir, err := adoptHome()
	if err != nil || providerfs.EnsureRealDir(dir, 0o700) != nil {
		return
	}
	if b, err := json.Marshal(mark); err == nil {
		_ = providerfs.WriteRegularFileAtomic(filepath.Join(dir, name), b, 0o600)
	}
}

// logAdopt appends a line to ~/.cxt/adopt/log.
func logAdopt(format string, args ...any) {
	dir, err := adoptHome()
	if err != nil || providerfs.EnsureRealDir(dir, 0o700) != nil {
		return
	}
	path := filepath.Join(dir, "log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Lstat(path); err == nil && info.Size() > adoptLogMax {
		flags |= os.O_TRUNC
	}
	f, err := platform.OpenNoFollow(path, flags, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// SpawnAdopt starts the detached adoption of the Git checkout at worktree,
// where cxt is not set up, and returns at once; an agent hook calls it. A
// checkout tried a short while ago is left alone.
func SpawnAdopt(worktree string) {
	if worktree == "" {
		return
	}
	// With no repository set up and no login on this computer there is
	// nothing to connect to.
	if len(agenthooks.Repositories()) == 0 && len(authcfg.Hosts()) == 0 {
		return
	}
	name := adoptKey("checkout", agenthooks.Canonical(worktree))
	if time.Now().Before(readAdoptMark(name).NextAt) {
		return
	}
	writeAdoptMark(name, adoptMark{Path: worktree, NextAt: time.Now().Add(adoptRunning), Outcome: "running"})
	spawnAdopt(worktree)
}

// adoptWake wakes the collector of a checkout just connected; a test
// replaces it.
var adoptWake = SpawnSegmentCollector

// spawnAdopt starts `cxt git-hook adopt` in worktree; a test replaces it.
var spawnAdopt = func(worktree string) {
	spawnDetached(worktree, "git-hook", adoptCommand)
}

// runAdopt is `cxt git-hook adopt`: it connects the checkout holding cwd
// when exactly one CXTHub repository is found for its Git origin.
func runAdopt(ctx context.Context, c *Container, cwd string) error {
	state := gitctx.InspectContextRoot(ctx, cwd)
	// Only a checkout with no .cxt at all: a .cxt that is there, tracked or
	// left behind, names whatever it names, and is not adopted.
	if !state.GitRepository || state.Exists || state.WorktreeRoot == "" || c == nil || c.Init == nil {
		return nil
	}
	worktree := state.WorktreeRoot
	release, ok := adoptLock(worktree)
	if !ok {
		return nil // another adoption of this checkout runs
	}
	defer release()
	if state = gitctx.InspectContextRoot(ctx, worktree); state.Exists {
		return nil
	}
	name := adoptKey("checkout", agenthooks.Canonical(worktree))
	done := func(after time.Duration, outcome string) {
		writeAdoptMark(name, adoptMark{Path: worktree, NextAt: time.Now().Add(after), Outcome: outcome})
		logAdopt("%s: %s", worktree, outcome)
	}
	if out, err := exec.CommandContext(ctx, "git", "-C", worktree, "config", "--type=bool", "--get", "cxt.adopt").Output(); err == nil && strings.TrimSpace(string(out)) == "false" {
		done(adoptNothing, "not connected: git config cxt.adopt is false")
		return nil
	}
	if tracked, err := gitctx.TrackedMarker(ctx, worktree); err != nil || tracked != "" {
		done(adoptNothing, "not connected: Git tracks .cxt here")
		return nil
	}
	safe, identity := gitctx.FollowedRemoteAddress(ctx, worktree)
	if safe == "" || identity == "" {
		// A remote that is a local folder (a relative path, file://) names
		// no repository that is the same on every computer.
		done(adoptNothing, "not connected: no Git remote with a network address")
		return nil
	}
	origin, how := localAdoption(ctx, identity)
	if origin == "" && how == "" {
		var retry time.Time
		origin, how, retry = serverAdoption(ctx, safe, identity)
		if !retry.IsZero() {
			writeAdoptMark(name, adoptMark{Path: worktree, NextAt: retry, Outcome: "not connected: " + how})
			logAdopt("%s: not connected: %s", worktree, how)
			return nil
		}
	}
	if origin == "" {
		done(adoptNothing, "not connected: "+how)
		return nil
	}
	if !signedInFor(origin) {
		done(adoptNothing, "not connected: no login for "+origin+" (cxt login)")
		return nil
	}
	// .cxt is kept out of Git before it is made, with .git/info/exclude:
	// the tracked .gitignore is the team's.
	if err := githooks.EnsureExcluded(worktree); err != nil {
		done(adoptFailed, "not connected: .git/info/exclude could not be written: "+err.Error())
		return err
	}
	if _, err := c.Init.Init(ctx, inbound.InitInput{Cwd: worktree}); err != nil {
		done(adoptFailed, "not connected: .cxt could not be made: "+err.Error())
		return err
	}
	root := cxtRepoRoot(ctx, worktree)
	if err := runRemote(ctx, c, worktree, []string{"add", "origin", origin}); err != nil {
		// Only the .cxt this process made goes, and only while it holds no
		// origin.
		if _, has := remotecfg.Origin(root); !has {
			_ = os.RemoveAll(filepath.Join(root, ".cxt"))
		}
		var refused *backendclient.HTTPError
		if errors.As(err, &refused) && (refused.Code == "git_origin_mismatch" || refused.Status == http.StatusConflict) {
			done(adoptNothing, "not connected to "+origin+": the server refused it: "+err.Error())
		} else {
			done(adoptFailed, "not connected to "+origin+": "+err.Error())
		}
		return err
	}
	if _, err := githooks.InstallLocal(worktree); err != nil {
		logAdopt("%s: the Git hooks were not installed: %v", worktree, err)
	}
	_ = listSetUpRepository(ctx, worktree)
	done(adoptNothing, "connected to "+origin+" ("+how+")")
	writeAdoptNotice(worktree, fmt.Sprintf("cxt connected this checkout to the CXTHub repository %s, because %s: its sessions are now uploaded there. To keep a checkout out: git config cxt.adopt false (git config --global cxt.adopt false for every checkout), then remove its .cxt folder.", origin, how))
	adoptWake(worktree)
	return nil
}

// adoptLock takes the lock of one checkout's adoption; ok is false while
// another process holds it. A lock older than adoptRunning is left over
// from a process that died, and is taken over.
func adoptLock(worktree string) (release func(), ok bool) {
	dir, err := adoptHome()
	if err != nil || providerfs.EnsureRealDir(dir, 0o700) != nil {
		return nil, false
	}
	path := filepath.Join(dir, strings.TrimSuffix(adoptKey("checkout", agenthooks.Canonical(worktree)), ".json")+".lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := platform.OpenNoFollow(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, true
		}
		info, serr := os.Lstat(path)
		if serr != nil || time.Since(info.ModTime()) < adoptRunning {
			return nil, false
		}
		_ = os.Remove(path)
	}
	return nil, false
}

// writeAdoptNotice leaves the line the next session in the checkout is told.
func writeAdoptNotice(worktree, text string) {
	dir, err := adoptHome()
	if err != nil || providerfs.EnsureRealDir(dir, 0o700) != nil {
		return
	}
	_ = providerfs.WriteRegularFileAtomic(filepath.Join(dir, strings.TrimSuffix(adoptKey("notice", agenthooks.Canonical(worktree)), ".json")+".txt"), []byte(text), 0o600)
}

// TakeAdoptNotice returns, once, what a session in the checkout at worktree
// is told about its adoption; empty when there is nothing to tell.
func TakeAdoptNotice(worktree string) string {
	dir, err := adoptHome()
	if err != nil || worktree == "" {
		return ""
	}
	path := filepath.Join(dir, strings.TrimSuffix(adoptKey("notice", agenthooks.Canonical(worktree)), ".json")+".txt")
	b, err := providerfs.ReadRegularFile(path)
	if err != nil || os.Remove(path) != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// signedInFor says whether uploads to the server of origin go as someone.
func signedInFor(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return authcfg.Token(u.Host) != "" || os.Getenv("CXT_TOKEN") != "" || authcfg.HasUploadIdentity()
}

// localAdoption is the CXTHub origin of the listed repositories with this
// Git origin, when they are all connected to one. how says why there is
// none when they are connected to several; it is empty when none is listed.
func localAdoption(ctx context.Context, identity string) (origin, how string) {
	backfill := map[string]string{}
	origins := map[string]bool{}
	for _, repo := range agenthooks.Repositories() {
		gitOrigin := repo.GitOrigin
		if gitOrigin == "" {
			if _, err := os.Stat(repo.Path); err != nil {
				continue
			}
			var safe string
			if safe, gitOrigin = gitctx.FollowedRemoteAddress(ctx, repo.Path); safe != "" && gitOrigin != "" {
				backfill[repo.Path] = gitOrigin
			} else {
				continue
			}
		}
		if gitOrigin != identity || repo.Origin == "" {
			continue
		}
		state := gitctx.InspectContextRoot(ctx, repo.Path)
		if !state.Initialized {
			continue
		}
		if current, _ := remotecfg.Origin(state.Root); current != repo.Origin {
			continue
		}
		origins[repo.Origin] = true
	}
	_ = agenthooks.SetGitOrigins(ctx, backfill)
	switch len(origins) {
	case 0:
		return "", ""
	case 1:
		for one := range origins {
			return one, "same Git origin as a repository set up on this computer"
		}
	}
	return "", "the repositories set up on this computer with this Git origin are connected to different CXTHub repositories"
}

// adoptServers are the servers this computer is signed in to (cxt login),
// as API bases by host: only they are asked, so a checkout's Git address
// goes to no server the person has not signed in to. A server of a listed
// repository keeps its scheme.
func adoptServers() map[string]string {
	servers := map[string]string{}
	for _, host := range authcfg.Hosts() {
		servers[host] = "https://" + host + "/api/v1"
	}
	for _, repo := range agenthooks.Repositories() {
		if base, err := remotecfg.APIBase(repo.Origin); err == nil {
			if u, err := url.Parse(base); err == nil {
				if _, signedIn := servers[u.Host]; signedIn {
					servers[u.Host] = base
				}
			}
		}
	}
	return servers
}

// gitOriginLookup asks one server; a test replaces it.
var gitOriginLookup = func(ctx context.Context, base, token, gitOrigin string) ([]backendclient.GitOriginConnection, error) {
	client := backendclient.NewBackendClient(func() string { return base }, func() string { return token })
	return client.RepositoryConnectionsForGitOrigin(ctx, gitOrigin)
}

// serverAdoption asks the servers this computer is signed in to which
// repository the Git origin belongs to, at most once a day for the same
// origin. It returns the one CXTHub origin they list, or why there is none.
// retry is set when a server did not answer: nothing is connected then, and
// the checkout is tried again at retry, after a backoff that doubles up to a
// day. A server that is older than the lookup (404) or refuses the kind of
// login (403) has nothing to list; any other failure, a refused login (401)
// included, is a failure.
func serverAdoption(ctx context.Context, safe, identity string) (origin, how string, retry time.Time) {
	name := adoptKey("origin", identity)
	mark := readAdoptMark(name)
	if !mark.Asked || !time.Now().Before(mark.NextAt) {
		servers := adoptServers()
		if len(servers) == 0 {
			return "", "no server is signed in to on this computer", time.Time{}
		}
		hosts := make([]string, 0, len(servers))
		for host := range servers {
			hosts = append(hosts, host)
		}
		sort.Strings(hosts)
		var origins []string
		failed := false
		for _, host := range hosts {
			ask, cancel := context.WithTimeout(ctx, 15*time.Second)
			connections, err := gitOriginLookup(ask, servers[host], authcfg.Token(host), safe)
			cancel()
			if err != nil {
				var refused *backendclient.HTTPError
				if !errors.As(err, &refused) || refused.RefusedOnTheWay() || refused.Status != http.StatusForbidden && refused.Status != http.StatusNotFound {
					failed = true
				}
				logAdopt("%s: %s did not answer: %v", safe, host, err)
				continue
			}
			base, _ := url.Parse(servers[host])
			for _, connection := range connections {
				if strings.HasPrefix(connection.CanonicalPath, "/") {
					origins = append(origins, base.Scheme+"://"+base.Host+connection.CanonicalPath)
				}
			}
		}
		mark = adoptNext(mark, failed, origins)
		writeAdoptMark(name, mark)
	}
	if mark.Failures > 0 {
		return "", "a server this computer is signed in to did not answer", mark.NextAt
	}
	switch len(mark.Origins) {
	case 1:
		return mark.Origins[0], "it is the one repository you can write to on CXTHub with this Git origin", time.Time{}
	case 0:
		return "", "no repository you can write to on CXTHub has this Git origin", time.Time{}
	}
	return "", "several repositories you can write to on CXTHub have this Git origin: " + strings.Join(mark.Origins, ", "), time.Time{}
}

// adoptNext is the memory of a lookup after one: the answer, kept for a
// day, or, when a server did not answer, no answer at all (a partial one may
// miss a repository) and a backoff that doubles up to a day.
func adoptNext(before adoptMark, failed bool, origins []string) adoptMark {
	now := time.Now()
	if !failed {
		return adoptMark{NextAt: now.Add(adoptNothing), Origins: origins, Asked: true}
	}
	failures := before.Failures + 1
	wait := adoptFailed << (failures - 1)
	if wait > adoptAskMax || wait <= 0 {
		wait = adoptAskMax
	}
	return adoptMark{NextAt: now.Add(wait), Failures: failures, Asked: true}
}
