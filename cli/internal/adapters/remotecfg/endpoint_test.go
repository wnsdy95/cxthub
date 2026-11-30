package remotecfg

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

const migrationIdentity = "http://localhost:5173/acme/project"

func migrationBinding() EndpointBinding {
	return EndpointBinding{Version: 1, RemoteURL: migrationIdentity, RepoID: RepoIDFor(migrationIdentity), RepositoryID: "repository-fixture", Endpoint: "https://cxthub.io/api/v1"}
}

func TestEndpointValidation(t *testing.T) {
	for _, raw := range []string{"https://cxthub.io/api/v1", "https://CXTHUB.IO/api/v1/", "http://localhost:5173/api/v1", "http://127.0.0.1:8080/api/v1", "http://[::1]:8080/api/v1"} {
		if _, err := CanonicalEndpoint(raw); err != nil {
			t.Fatal(raw, err)
		}
	}
	for _, raw := range []string{"http://cxthub.io/api/v1", "http://localhost.evil/api/v1", "http://0.0.0.0/api/v1", "http://192.168.1.1/api/v1", "https://token@cxthub.io/api/v1", "https://cxthub.io/api/v1?secret=token", "https://cxthub.io/api/v1?", "https://cxthub.io/api/v1#", "https://cxthub.io/api/v1#fragment", "https://cxthub.io/api%2fv1", "https://cxthub.io/api/v1//", "https://cxthub.io/api/../api/v1", "https://cxthub.io:0/api/v1", "https://cxthub.io:65536/api/v1", "https://cxthub.io:/api/v1", "//cxthub.io/api/v1", "file:///api/v1", "https://cxthub.io/acme/project"} {
		if _, err := CanonicalEndpoint(raw); err == nil {
			t.Fatalf("accepted unsafe endpoint %q", raw)
		}
	}
}

func TestEndpointResolutionIsPassive(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	binding, err := ResolveEndpoint(ctx, root, migrationIdentity)
	if err != nil || binding.Endpoint != "http://localhost:5173/api/v1" || binding.Version != 0 || binding.RepoID != RepoIDFor(migrationIdentity) {
		t.Fatal(binding, err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal("passive resolution created files")
	}
}

// A new endpoint for origin keeps the remotes and the repository identity. A
// preference for root documents that an earlier version stored for origin
// was bound to its old endpoint: it is cleared, with no question to the
// server, and every other setting stays.
func TestEndpointCASPreservesIdentityAndClearsARootPreference(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := configFixtureSave(root, Remotes{"origin": migrationIdentity, "mirror": migrationIdentity}); err != nil {
		t.Fatal(err)
	}
	storeEarlierRootPreference(t, root, migrationIdentity)
	if err := SetSecretsRedact(ctx, root, "kept"); err != nil {
		t.Fatal(err)
	}
	before := observeConfig(t, root)
	if identity, err := before.CaptureIdentity(); err != nil || identity != domain.DocumentIdentityRootV1 {
		t.Fatal("fixture has no root preference", identity, err)
	}
	if err := SetEndpoint(ctx, before, "origin", migrationBinding()); err != nil {
		t.Fatal(err)
	}
	current := observeConfig(t, root)
	binding, err := current.ResolveEndpoint(migrationIdentity)
	if err != nil || binding != migrationBinding() {
		t.Fatal(binding, err)
	}
	remotes, err := current.Remotes()
	if err != nil || remotes["origin"] != migrationIdentity || remotes["mirror"] != migrationIdentity {
		t.Fatal(remotes, err)
	}
	if identity, err := current.CaptureIdentity(); err != nil || identity != domain.DocumentIdentityLegacy {
		t.Fatal("root preference survived the new endpoint", identity, err)
	}
	if fields, err := current.fields(); err != nil || fields["capture_document"] != nil || SecretsRedact(root) != "kept" {
		t.Fatal("the new endpoint did not clear only the root preference", err, SecretsRedact(root))
	}
	if err := SetEndpoint(ctx, before, "origin", migrationBinding()); !errors.Is(err, ErrChanged) || !sameObservation(current, observeConfig(t, root)) {
		t.Fatal("stale endpoint CAS changed config", err)
	}
	wrong := migrationBinding()
	wrong.RepositoryID = "different-owner"
	if err := SetEndpoint(ctx, current, "origin", wrong); err == nil || !sameObservation(current, observeConfig(t, root)) {
		t.Fatal("repository binding drift accepted", err)
	}
}

// The endpoint of a remote that is not origin's address leaves a preference
// stored for origin as it is.
func TestEndpointOfAnotherRemoteKeepsOriginsPreference(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	const origin = "http://localhost:5173/acme/other"
	if err := configFixtureSave(root, Remotes{"origin": origin, "mirror": migrationIdentity}); err != nil {
		t.Fatal(err)
	}
	storeEarlierRootPreference(t, root, origin)
	if err := SetEndpoint(ctx, observeConfig(t, root), "mirror", migrationBinding()); err != nil {
		t.Fatal(err)
	}
	if identity, err := observeConfig(t, root).CaptureIdentity(); err != nil || identity != domain.DocumentIdentityRootV1 {
		t.Fatal(identity, err)
	}
}

func TestEndpointMalformedBindingFailsClosed(t *testing.T) {
	for _, field := range []string{"endpoint", "repo", "url", "version", "owner"} {
		t.Run(field, func(t *testing.T) {
			root := t.TempDir()
			ctx := context.Background()
			binding := migrationBinding()
			switch field {
			case "endpoint":
				binding.Endpoint = "http://cxthub.io/api/v1"
			case "repo":
				binding.RepoID = RepoIDFor("https://other.test/team/repo")
			case "url":
				binding.RemoteURL = "https://other.test/team/repo"
			case "version":
				binding.Version = 2
			case "owner":
				binding.RepositoryID = ""
			}
			if err := setField(ctx, root, "transport_endpoints", map[string]EndpointBinding{migrationIdentity: binding}); err != nil {
				t.Fatal(err)
			}
			before := observeConfig(t, root)
			if _, err := ResolveEndpoint(ctx, root, migrationIdentity); err == nil || !sameObservation(before, observeConfig(t, root)) {
				t.Fatal("invalid binding did not fail passively", err)
			}
		})
	}
}
