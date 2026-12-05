package remotecfg

import (
	"context"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A remote keeps the content ID the server gave only when its address does
// not derive it; the ID goes with the remote, and a remote at the same address
// shares it.
func TestRemoteKeepsTheContentIDTheServerGave(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	const moved = "https://cxthub.example/acme/platform"
	first := domain.ContentHash(RepoIDFor("https://cxthub.example/acme/api"))
	if err := AddConnected(ctx, observeConfig(t, root), "origin", moved, first, nil); err != nil {
		t.Fatal(err)
	}
	if id, err := RepoIDOf(ctx, root, moved); err != nil || id != first {
		t.Fatalf("the kept ID: %s %v", id, err)
	}
	binding, err := ResolveEndpoint(ctx, root, moved)
	if err != nil || binding.RepoID != string(first) {
		t.Fatalf("the endpoint's ID: %+v %v", binding, err)
	}
	if err := AddConnected(ctx, observeConfig(t, root), "mirror", moved, first, nil); err != nil {
		t.Fatal(err)
	}
	if id, err := RepoIDOf(ctx, root, moved); err != nil || id != first {
		t.Fatalf("another remote at the address: %s %v", id, err)
	}
	if err := Remove(ctx, observeConfig(t, root), "mirror"); err != nil {
		t.Fatal(err)
	}
	if id, err := RepoIDOf(ctx, root, moved); err != nil || id != first {
		t.Fatalf("removing the other remote dropped the ID: %s %v", id, err)
	}
	if err := Remove(ctx, observeConfig(t, root), "origin"); err != nil {
		t.Fatal(err)
	}
	if id, err := RepoIDOf(ctx, root, moved); err != nil || id != RepoIDFor(moved) {
		t.Fatalf("a removed remote kept its ID: %s %v", id, err)
	}
	const plain = "https://cxthub.example/acme/web"
	if err := AddConnected(ctx, observeConfig(t, root), "origin", plain, RepoIDFor(plain), nil); err != nil {
		t.Fatal(err)
	}
	fields, err := observeConfig(t, root).fields()
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := fields["repo_ids"]; kept {
		t.Fatal("an ID the address derives was kept")
	}
	if err := AddConnected(ctx, observeConfig(t, root), "other", "https://cxthub.example/acme/other", "not-a-content-hash", nil); err == nil {
		t.Fatal("an invalid ID was kept")
	}
}
