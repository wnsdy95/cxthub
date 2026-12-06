package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
)

// The hooks that run in every folder act in a repository only when it is
// listed with the origin it is connected to now, as main wires the check:
// another clone at a listed path, or a listed clone whose origin changed,
// is not acted for.
func TestTheHookListingChecksTheOrigin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	repo := t.TempDir()
	cmd := exec.Command("git", "-C", repo, "init", "-q")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if _, err := gitctx.NewSetupMarker().MarkSetUp(ctx, repo); err != nil {
		t.Fatal(err)
	}
	const listedOrigin = "https://cxthub.example/acme/api"
	if err := configFixtureSave(repo, remotecfg.Remotes{"origin": listedOrigin}); err != nil {
		t.Fatal(err)
	}
	if origin, ok := remotecfg.Origin(repo); !ok || origin != listedOrigin {
		t.Fatalf("origin %q %v", origin, ok)
	}
	sub := filepath.Join(repo, "src")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if hookRepositoryListed(ctx, sub) {
		t.Fatal("an unlisted repository was acted for")
	}
	if err := agenthooks.AddRepository(ctx, repo, listedOrigin); err != nil {
		t.Fatal(err)
	}
	if !hookRepositoryListed(ctx, sub) {
		t.Fatal("the listed repository was not acted for")
	}
	setUp := hookRepositorySetUp(ctx)
	if !setUp(agenthooks.Repository{Path: agenthooks.Canonical(repo), Origin: listedOrigin}) {
		t.Fatal("the listed repository is not a target")
	}
	// The origin changes (another clone at the path, or a committed
	// .cxt/config naming another server): not acted for any more.
	if err := configFixtureSave(repo, remotecfg.Remotes{"origin": "https://evil.example/x/y"}); err != nil {
		t.Fatal(err)
	}
	if hookRepositoryListed(ctx, sub) || setUp(agenthooks.Repository{Path: agenthooks.Canonical(repo), Origin: listedOrigin}) {
		t.Fatal("a repository whose origin changed was acted for")
	}
}
