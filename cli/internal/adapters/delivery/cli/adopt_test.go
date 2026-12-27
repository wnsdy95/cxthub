package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

const adoptAddress = "https://cxthub.example/acme/api"

// adoptWorld is a home folder of its own, a signed-in server, and a
// container that connects to it without a network.
type adoptWorld struct {
	t      *testing.T
	base   string
	c      *Container
	woken  []string
	asked  int
	answer []backendclient.GitOriginConnection
	fail   error
}

func newAdoptWorld(t *testing.T) *adoptWorld {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CXT_TOKEN", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	w := &adoptWorld{t: t, base: base}
	if err := authcfg.Save("cxthub.example", "login"); err != nil {
		t.Fatal(err)
	}
	w.c = &Container{
		Init: app.NewInitRepoService(gitctx.NewGitContextAdapter(), gitctx.NewSetupMarker()),
		PrepareRemoteConnection: func(_ context.Context, _ string, address, _ string) (PreparedRemoteConnection, error) {
			return PreparedRemoteConnection{
				URL: address, RepoID: remotecfg.RepoIDFor(address),
				Connect:       func(context.Context) (inbound.ConnectOutput, error) { return inbound.ConnectOutput{}, nil },
				ValidateLocal: func(context.Context) error { return nil },
			}, nil
		},
	}
	oldWake, oldLookup := adoptWake, gitOriginLookup
	adoptWake = func(worktree string) { w.woken = append(w.woken, worktree) }
	gitOriginLookup = func(_ context.Context, base, token, gitOrigin string) ([]backendclient.GitOriginConnection, error) {
		w.asked++
		if base != "https://cxthub.example/api/v1" || token != "login" || gitOrigin == "" {
			t.Errorf("asked %s with %q for %q", base, token, gitOrigin)
		}
		return w.answer, w.fail
	}
	t.Cleanup(func() { adoptWake, gitOriginLookup = oldWake, oldLookup })
	return w
}

func (w *adoptWorld) git(dir string, args ...string) {
	w.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// clone makes a Git checkout named name whose origin is gitOrigin.
func (w *adoptWorld) clone(name, gitOrigin string) string {
	w.t.Helper()
	dir := filepath.Join(w.base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	w.git(dir, "init", "-q", "-b", "main")
	w.git(dir, "config", "core.hooksPath", filepath.Join(dir, ".git", "hooks"))
	w.git(dir, "remote", "add", "origin", gitOrigin)
	return dir
}

// setUp sets dir up as cxt setup connects it.
func (w *adoptWorld) setUp(dir, address string) {
	w.t.Helper()
	ctx := context.Background()
	if _, err := w.c.Init.Init(ctx, inbound.InitInput{Cwd: dir}); err != nil {
		w.t.Fatal(err)
	}
	if err := runRemote(ctx, w.c, dir, []string{"add", "origin", address}); err != nil {
		w.t.Fatal(err)
	}
}

func connectedTo(t *testing.T, dir string) string {
	t.Helper()
	state := gitctx.InspectContextRoot(context.Background(), dir)
	if !state.Initialized {
		return ""
	}
	origin, _ := remotecfg.Origin(state.Root)
	return origin
}

// A second clone of a repository set up on this computer is connected to
// the same CXTHub repository, listed with its Git origin, and its collector
// is woken. A checkout of another Git origin, and one where the person said
// no, are left alone.
func TestAdoptConnectsAnotherCloneOfASetUpRepository(t *testing.T) {
	w := newAdoptWorld(t)
	first := w.clone("first", "git@github.com:Acme/API.git")
	w.setUp(first, adoptAddress)
	if repos := agenthooks.Repositories(); len(repos) != 1 || repos[0].GitOrigin != "github.com/acme/api" {
		t.Fatalf("setup listed %+v", repos)
	}
	second := w.clone("second", "https://github.com/acme/api")
	other := w.clone("other", "https://github.com/acme/other.git")
	refused := w.clone("refused", "https://github.com/acme/api.git")
	w.git(refused, "config", "cxt.adopt", "false")
	ctx := context.Background()
	for _, dir := range []string{second, other, refused} {
		if err := runAdopt(ctx, w.c, dir); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
	}
	if got := connectedTo(t, second); got != adoptAddress {
		t.Fatalf("the second clone is connected to %q", got)
	}
	if !agenthooks.Listed(adoptAddress, second) {
		t.Fatalf("the second clone is not listed: %+v", agenthooks.Repositories())
	}
	if hook, err := os.ReadFile(filepath.Join(second, ".git", "hooks", "post-commit")); err != nil || !strings.Contains(string(hook), "cxt") {
		t.Fatalf("the Git hooks: %v", err)
	}
	for _, dir := range []string{other, refused} {
		if got := connectedTo(t, dir); got != "" {
			t.Fatalf("%s was connected to %q", dir, got)
		}
		if _, err := os.Stat(filepath.Join(dir, ".cxt")); err == nil {
			t.Fatalf("%s got a .cxt", dir)
		}
	}
	if len(w.woken) != 1 || w.woken[0] != gitctxRoot(t, second) {
		t.Fatalf("woken %v", w.woken)
	}
	if w.asked != 1 {
		// The other origin, and only it, was asked of the server.
		t.Fatalf("the server was asked %d times", w.asked)
	}
	log, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".cxt", "adopt", "log"))
	if !strings.Contains(string(log), "connected to "+adoptAddress) || !strings.Contains(string(log), "cxt.adopt is false") {
		t.Fatalf("log:\n%s", log)
	}
	// Running again changes nothing.
	if err := runAdopt(ctx, w.c, second); err != nil || connectedTo(t, second) != adoptAddress || len(w.woken) != 1 {
		t.Fatalf("again: %v %v", err, w.woken)
	}
}

func gitctxRoot(t *testing.T, dir string) string {
	t.Helper()
	roots, err := gitctx.ResolveRepositoryRoots(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return roots.WorktreeRoot
}

// A clone of a repository that is on CXTHub but was never set up on this
// computer is connected when the server lists exactly one repository the
// person can write to; the answer is kept, so the server is asked once a day
// for the same origin. Two repositories, or none, connect nothing.
func TestAdoptAsksTheServerForAnOriginSetUpNowhere(t *testing.T) {
	w := newAdoptWorld(t)
	ctx := context.Background()
	w.answer = []backendclient.GitOriginConnection{{RepositoryID: "r1", RepoID: "sha256:x", CanonicalPath: "/acme/api"}, {RepositoryID: "r2", RepoID: "sha256:y", CanonicalPath: "/acme/api-fork"}}
	two := w.clone("two", "git@github.com:acme/api.git")
	if err := runAdopt(ctx, w.c, two); err != nil || connectedTo(t, two) != "" {
		t.Fatalf("two repositories: %v %q", err, connectedTo(t, two))
	}
	again := w.clone("again", "https://github.com/acme/api.git")
	w.answer = w.answer[:1]
	if err := runAdopt(ctx, w.c, again); err != nil || connectedTo(t, again) != "" || w.asked != 1 {
		t.Fatalf("the kept answer: %v %q asked %d", err, connectedTo(t, again), w.asked)
	}
	one := w.clone("one", "https://github.com/acme/solo.git")
	w.answer = []backendclient.GitOriginConnection{{RepositoryID: "r3", RepoID: "sha256:z", CanonicalPath: "/acme/solo"}}
	if err := runAdopt(ctx, w.c, one); err != nil {
		t.Fatal(err)
	}
	if got := connectedTo(t, one); got != "https://cxthub.example/acme/solo" {
		t.Fatalf("one repository: %q", got)
	}
	w.answer = nil
	none := w.clone("none", "https://github.com/acme/nothing.git")
	if err := runAdopt(ctx, w.c, none); err != nil || connectedTo(t, none) != "" {
		t.Fatalf("no repository: %v", err)
	}
	if w.asked != 3 {
		t.Fatalf("asked %d", w.asked)
	}
}

// A hook in a checkout where cxt is not set up starts the adoption once in a
// while, and not at all on a computer with nothing set up and no login.
func TestSpawnAdoptIsThrottled(t *testing.T) {
	w := newAdoptWorld(t)
	spawned := 0
	old := spawnAdopt
	spawnAdopt = func(string) { spawned++ }
	t.Cleanup(func() { spawnAdopt = old })
	dir := w.clone("checkout", "https://github.com/acme/api.git")
	SpawnAdopt(dir)
	SpawnAdopt(dir)
	if spawned != 1 {
		t.Fatalf("spawned %d", spawned)
	}
	if err := authcfg.Delete("cxthub.example"); err != nil {
		t.Fatal(err)
	}
	SpawnAdopt(w.clone("elsewhere", "https://github.com/acme/api.git"))
	if spawned != 1 {
		t.Fatalf("spawned with nothing to connect to: %d", spawned)
	}
}

func gitStatus(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "--ignored=no").CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// Adopting changes no file Git tracks: not the team's .gitignore, and not a
// hooks folder the repository keeps (core.hooksPath set to it, as husky
// does), where no hook is installed. The session is told once.
func TestAdoptLeavesTheTeamsFilesAlone(t *testing.T) {
	w := newAdoptWorld(t)
	first := w.clone("first", "https://github.com/acme/api.git")
	w.setUp(first, adoptAddress)
	second := w.clone("second", "https://github.com/acme/api.git")
	if err := os.WriteFile(filepath.Join(second, ".gitignore"), []byte("node_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(second, ".husky"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second, ".husky", "pre-commit"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.git(second, "config", "core.hooksPath", ".husky")
	w.git(second, "add", "-A")
	w.git(second, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "team files")
	if err := runAdopt(context.Background(), w.c, second); err != nil {
		t.Fatal(err)
	}
	if got := connectedTo(t, second); got != adoptAddress {
		t.Fatalf("connected to %q", got)
	}
	if status := gitStatus(t, second); status != "" {
		t.Fatalf("git status is not clean:\n%s", status)
	}
	if _, err := os.Stat(filepath.Join(second, ".husky", "post-commit")); err == nil {
		t.Fatal("a hook was installed into the team's hooks folder")
	}
	notice := TakeAdoptNotice(gitctxRoot(t, second))
	if !strings.Contains(notice, adoptAddress) || !strings.Contains(notice, "cxt.adopt false") {
		t.Fatalf("notice %q", notice)
	}
	if TakeAdoptNotice(gitctxRoot(t, second)) != "" {
		t.Fatal("told twice")
	}
}

// A checkout with a .cxt of any kind, or whose remote is a local folder, is
// not adopted; nor is one whose adoption another process holds.
func TestAdoptLeavesWhatItCannotBeSureOf(t *testing.T) {
	w := newAdoptWorld(t)
	first := w.clone("first", "https://github.com/acme/api.git")
	w.setUp(first, adoptAddress)
	ctx := context.Background()

	leftover := w.clone("leftover", "https://github.com/acme/api.git")
	if err := os.MkdirAll(filepath.Join(leftover, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leftover, ".cxt", "config"), []byte(`{"remotes":{"origin":"https://elsewhere.example/x/y"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	local := w.clone("local", "../first")
	busy := w.clone("busy", "https://github.com/acme/api.git")
	release, ok := adoptLock(gitctxRoot(t, busy))
	if !ok {
		t.Fatal("no lock")
	}
	for _, dir := range []string{leftover, local, busy} {
		if err := runAdopt(ctx, w.c, dir); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".cxt", "HEAD")); err == nil {
			t.Fatalf("%s was adopted", dir)
		}
	}
	release()
	if err := runAdopt(ctx, w.c, busy); err != nil || connectedTo(t, busy) != adoptAddress {
		t.Fatalf("after the lock: %v", err)
	}
	if w.asked != 0 {
		t.Fatalf("a local-folder remote was asked of the server: %d", w.asked)
	}
}

// What a firewall in front of a server answers is not that server's word that
// it has nothing for this account: the checkout is tried again after the
// backoff, not after a day.
func TestAdoptDoesNotTakeAFirewallForTheServer(t *testing.T) {
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "<!DOCTYPE html><title>Blocked</title>")
	}))
	defer blocked.Close()
	_, onTheWay := backendclient.NewBackendClient(func() string { return blocked.URL }, func() string { return "synthetic-token" }).RegisterRepo(context.Background(), domain.Repo{})
	for _, test := range []struct {
		fail error
		soon bool
	}{{onTheWay, true}, {&backendclient.HTTPError{Status: http.StatusForbidden}, false}} {
		w := newAdoptWorld(t)
		w.fail = test.fail
		dir := w.clone("solo", "https://github.com/acme/solo.git")
		if err := runAdopt(context.Background(), w.c, dir); err != nil || connectedTo(t, dir) != "" {
			t.Fatalf("%v connected: %v", test.fail, err)
		}
		if mark := readAdoptMark(adoptKey("origin", "github.com/acme/solo")); (time.Until(mark.NextAt) < 2*time.Hour) != test.soon {
			t.Fatalf("%v: mark %+v", test.fail, mark)
		}
	}
}

// A server that did not answer, or refused the login, connects nothing and
// is not taken for "no repository": the checkout is tried again after the
// backoff, and the answer that follows is used.
func TestAdoptRetriesAServerThatDidNotAnswer(t *testing.T) {
	w := newAdoptWorld(t)
	ctx := context.Background()
	w.answer = []backendclient.GitOriginConnection{{RepositoryID: "r", RepoID: "sha256:x", CanonicalPath: "/acme/solo"}}
	w.fail = &backendclient.HTTPError{Status: 401}
	dir := w.clone("solo", "https://github.com/acme/solo.git")
	if err := runAdopt(ctx, w.c, dir); err != nil || connectedTo(t, dir) != "" {
		t.Fatalf("a refused login connected: %v", err)
	}
	mark := readAdoptMark(adoptKey("checkout", agenthooks.Canonical(gitctxRoot(t, dir))))
	if !strings.Contains(mark.Outcome, "did not answer") || time.Until(mark.NextAt) > 2*time.Hour {
		t.Fatalf("mark %+v", mark)
	}
	log, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".cxt", "adopt", "log"))
	if strings.Contains(string(log), "no repository you can write to") {
		t.Fatalf("a failure was logged as no repository:\n%s", log)
	}
	// Once the backoff is over, the server's answer connects it.
	writeAdoptMark(adoptKey("origin", "github.com/acme/solo"), adoptMark{Asked: true, Failures: 1})
	w.fail = nil
	if err := runAdopt(ctx, w.c, dir); err != nil || connectedTo(t, dir) != "https://cxthub.example/acme/solo" {
		t.Fatalf("after the backoff: %v %q", err, connectedTo(t, dir))
	}
}
