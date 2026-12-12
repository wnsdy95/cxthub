package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/app"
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
		return w.answer, nil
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
