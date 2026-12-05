package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// A clone connected through another address than the server's own keeps the
// workspace it was connected to. When the server names that workspace under
// the address setup is given, the repository moved there and the origin
// follows it; anything else is not proven and changes nothing.
func TestSetupFollowsARepositoryTheServerMoved(t *testing.T) {
	ctx := context.Background()
	const old, moved = "http://localhost:5173/acme/project", "https://cxthub.example/acme/project"
	pinned := t.TempDir()
	writeCapturePushOrigin(t, pinned, old)
	setTestEndpoint(t, pinned, old, "https://cxthub.example/api/v1")
	plain := t.TempDir()
	writeCapturePushOrigin(t, plain, "https://cxthub.example/acme/older")

	same := domain.RepositoryConnection{RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor(moved), RemoteURL: moved}
	reply := same
	var asked []string
	var failure error
	c := &Container{ResolveConnection: func(_ context.Context, requested string) (domain.RepositoryConnection, error) {
		asked = append(asked, requested)
		return reply, failure
	}}
	if got, err := setupOriginMoved(ctx, c, pinned, old, moved+"/"); err != nil || !got || len(asked) != 1 || asked[0] != moved {
		t.Fatalf("the same workspace under the requested address: %v %v asked %v", got, err, asked)
	}

	elsewhere := "https://elsewhere.example/acme/project"
	for name, test := range map[string]struct {
		root, current string
		reply         domain.RepositoryConnection
		failure       error
		err, asks     bool
	}{
		"another workspace under the requested address":          {root: pinned, current: old, reply: domain.RepositoryConnection{RepositoryID: "another-repository", RepoID: same.RepoID, RemoteURL: moved}, asks: true},
		"an answer on another server":                            {root: pinned, current: old, reply: domain.RepositoryConnection{RepositoryID: same.RepositoryID, RepoID: remotecfg.RepoIDFor(elsewhere), RemoteURL: elsewhere}, err: true, asks: true},
		"an answer without a workspace":                          {root: pinned, current: old, reply: domain.RepositoryConnection{RepoID: same.RepoID, RemoteURL: moved}, err: true, asks: true},
		"a server that does not answer":                          {root: pinned, current: old, reply: same, failure: errors.New("synthetic outage"), err: true, asks: true},
		"another repository for a clone that keeps no workspace": {root: plain, current: "https://cxthub.example/acme/older", reply: same, asks: true},
	} {
		asked, reply, failure = nil, test.reply, test.failure
		got, err := setupOriginMoved(ctx, c, test.root, test.current, moved)
		if got || (err != nil) != test.err || (len(asked) > 0) != test.asks {
			t.Fatalf("%s: moved %v, %v, asked %v", name, got, err, asked)
		}
	}
	asked, reply, failure = nil, same, nil
	if got, err := setupOriginMoved(ctx, &Container{}, pinned, old, moved); err != nil || got {
		t.Fatalf("without a way to ask the server: %v %v", got, err)
	}
	// Another server that answers with this clone's ID proves nothing: anyone
	// derives the ID from the address.
	asked, reply = nil, domain.RepositoryConnection{RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor("https://cxthub.example/acme/older"), RemoteURL: "https://evil.example/acme/project"}
	if got, err := setupOriginMoved(ctx, c, plain, "https://cxthub.example/acme/older", "https://evil.example/acme/project"); err != nil || got {
		t.Fatalf("another server with this clone's ID: %v %v", got, err)
	}
	// The server gives this clone's content ID for the requested address: the
	// repository moved there, whatever workspace the clone keeps, and the ID
	// is no longer the one the address derives.
	for name, root := range map[string]string{"pinned": pinned, "plain": plain} {
		current := old
		if root == plain {
			current = "https://cxthub.example/acme/older"
		}
		asked, reply = nil, domain.RepositoryConnection{RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor(current), RemoteURL: moved}
		if got, err := setupOriginMoved(ctx, c, root, current, moved); err != nil || !got || len(asked) != 1 {
			t.Fatalf("%s: the same repository at the requested address: %v %v asked %v", name, got, err, asked)
		}
	}
}

// Before the server moved the repository, it answers for the requested
// address with the repository under the address the clone is connected to.
// Setup says so, and what changes it, instead of an invalid identity; any
// other answer it cannot take keeps the error it had.
func TestSetupSaysWhereTheServerKeepsARepositoryItDidNotMove(t *testing.T) {
	ctx := context.Background()
	const old, moved = "http://localhost:5173/acme/project", "https://cxthub.example/acme/project"
	reply := domain.RepositoryConnection{RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor(old), RemoteURL: old}
	var failure error
	c := &Container{ResolveConnection: func(_ context.Context, requested string) (domain.RepositoryConnection, error) {
		if requested != moved {
			t.Fatalf("asked about %s", requested)
		}
		return reply, failure
	}}
	same, err := setupRemoteMatches(ctx, c, t.TempDir(), old, moved)
	if same || err == nil || !strings.Contains(err.Error(), "the server keeps this repository under "+old+", the address this clone is connected to, not under "+moved+"; nothing was changed") || !strings.Contains(err.Error(), "cxt-admin repo-address") {
		t.Fatalf("a repository the server did not move: %v %v", same, err)
	}
	const other = "http://localhost:5173/acme/other"
	for name, answer := range map[string]domain.RepositoryConnection{
		"another repository on another server":     {RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor(other), RemoteURL: other},
		"this repository without a workspace":      {RepoID: remotecfg.RepoIDFor(old), RemoteURL: old},
		"an identifier that is not of its address": {RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor(old), RemoteURL: other},
	} {
		reply = answer
		if same, err := setupRemoteMatches(ctx, c, t.TempDir(), old, moved); same || err == nil || !strings.Contains(err.Error(), "invalid identity or a different server") {
			t.Fatalf("%s: %v %v", name, same, err)
		}
	}
	// A server that gives the address asked with the ID it keeps answers the
	// same way until an operator moves the repository there.
	reply = domain.RepositoryConnection{RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor(old), RemoteURL: moved}
	if same, err := setupRemoteMatches(ctx, c, t.TempDir(), old, moved); same || err == nil || !strings.Contains(err.Error(), "the server keeps this repository under "+old+", the address this clone is connected to, not under "+moved) {
		t.Fatalf("a repository on another server address that was not moved: %v %v", same, err)
	}
	reply, failure = domain.RepositoryConnection{}, errors.New("synthetic outage")
	if same, err := setupRemoteMatches(ctx, c, t.TempDir(), old, moved); same || err == nil || !strings.Contains(err.Error(), "repository identity could not be verified") {
		t.Fatalf("a server that does not answer: %v %v", same, err)
	}
	// Moved: the requested address is another repository's identity, which
	// the moved origin then takes.
	reply, failure = domain.RepositoryConnection{RepositoryID: "repository-fixture", RepoID: remotecfg.RepoIDFor(moved), RemoteURL: moved}, nil
	if same, err := setupRemoteMatches(ctx, c, t.TempDir(), old, moved); same || err != nil {
		t.Fatalf("a repository the server moved: %v %v", same, err)
	}
	if same, err := setupRemoteMatches(ctx, &Container{}, t.TempDir(), old, moved); same || err != nil {
		t.Fatalf("without a way to ask the server: %v %v", same, err)
	}
}

// The origin of the clone becomes the address the server keeps its repository
// under. A preference for root documents that an earlier version stored was
// bound to the old origin: setup clears it, asks the server nothing about it,
// and says so in one line. A clone without one is told nothing about it.
func TestSetupMovesTheOriginAndClearsAnEarlierRootPreference(t *testing.T) {
	ctx := context.Background()
	const old, moved = "http://localhost:5173/acme/project", "https://cxthub.example/acme/project"
	clone := func(root bool) string {
		t.Helper()
		dir := t.TempDir()
		writeCapturePushOrigin(t, dir, old)
		setTestEndpoint(t, dir, old, "https://cxthub.example/api/v1")
		if root {
			storeEarlierRootPreference(t, dir, old, "https://cxthub.example/api/v1")
		}
		return dir
	}
	var registered []string
	var unregistered error
	c := &Container{
		PrepareRemoteConnection: func(_ context.Context, _, raw, _ string) (PreparedRemoteConnection, error) {
			registered = append(registered, raw)
			return PreparedRemoteConnection{URL: raw,
				Connect:       func(context.Context) (inbound.ConnectOutput, error) { return inbound.ConnectOutput{}, nil },
				ValidateLocal: func(context.Context) error { return nil }}, unregistered
		},
	}
	after := func(root string) (string, bool) {
		t.Helper()
		origin, _ := remotecfg.Origin(root)
		raw, err := os.ReadFile(filepath.Join(root, ".cxt", "config"))
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		_, stored := fields["capture_document"]
		return origin, stored
	}
	const cleared = "the earlier capture.identity preference for " + string(domain.DocumentIdentityRootV1) + " was cleared: cxt sends every conversation in the one format the server reads"

	root := clone(true)
	out, err := captureContractStdout(t, func() error { return setupMoveOrigin(ctx, c, root, old, moved) })
	if err != nil {
		t.Fatal(err)
	}
	if origin, stored := after(root); origin != moved || stored || len(registered) != 1 || registered[0] != moved || strings.Count(out, "capture.identity") != 1 || !strings.Contains(out, cleared) {
		t.Fatalf("a clone with a root preference: origin %s, preference kept %v, registered %v, printed:\n%s", origin, stored, registered, out)
	}

	registered = nil
	root = clone(false)
	out, err = captureContractStdout(t, func() error { return setupMoveOrigin(ctx, c, root, old, moved) })
	if err != nil {
		t.Fatal(err)
	}
	if origin, stored := after(root); origin != moved || stored || strings.Contains(out, "capture.identity") {
		t.Fatalf("a clone without one: origin %s, preference %v, printed:\n%s", origin, stored, out)
	}

	unregistered = errors.New("synthetic outage")
	root = clone(false)
	if err := setupMoveOrigin(ctx, c, root, old, moved); err == nil || !strings.Contains(err.Error(), "run cxt setup "+moved+" again") {
		t.Fatalf("a registration that fails: %v", err)
	}
	if origin, has := remotecfg.Origin(root); has {
		t.Fatalf("a registration that fails left the origin %s", origin)
	}
}

// storeEarlierRootPreference stores the preference for root documents the way
// an earlier version's cxt config capture.identity cxt-manifest-sha256-v1 did,
// bound to origin and the endpoint the clone reaches it at. cxt itself no
// longer stores one.
func storeEarlierRootPreference(t *testing.T, root, origin, endpoint string) {
	t.Helper()
	path := filepath.Join(root, ".cxt", "config")
	fields := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
	}
	fields["capture_document"] = map[string]any{"version": 1, "identity": domain.DocumentIdentityRootV1, "repo_id": remotecfg.RepoIDFor(origin), "remote_url": origin, "endpoint": endpoint}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := providerfs.WriteRepoFileDurable(root, ".cxt/config", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if identity, err := remotecfg.CaptureIdentity(context.Background(), root); err != nil || identity != domain.DocumentIdentityRootV1 {
		t.Fatalf("the earlier preference does not read as one: %v %v", identity, err)
	}
}

// A clone that keeps an ID for its address drops it once the server keeps
// the repository under the ID the address derives (an operator moved it
// there); setup with the same address finds that out, and changes nothing
// while the server keeps the kept ID or cannot be asked.
func TestSetupDropsAKeptIDTheServerReplaced(t *testing.T) {
	ctx := context.Background()
	const address = "https://cxthub.example/acme/platform"
	root := t.TempDir()
	kept := remotecfg.RepoIDFor("https://cxthub.example/acme/api")
	observed, err := remotecfg.Observe(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := remotecfg.AddConnected(ctx, observed, "origin", address, kept, nil); err != nil {
		t.Fatal(err)
	}
	reply := domain.RepositoryConnection{RepositoryID: "repository-fixture", RepoID: kept, RemoteURL: address}
	c := &Container{ResolveConnection: func(context.Context, string) (domain.RepositoryConnection, error) { return reply, nil }}
	if same, err := setupRemoteMatches(ctx, c, root, address, address); err != nil || !same {
		t.Fatalf("the same address: %v %v", same, err)
	}
	if id, err := remotecfg.RepoIDOf(ctx, root, address); err != nil || id != kept {
		t.Fatalf("an ID the server still keeps was dropped: %s %v", id, err)
	}
	if same, err := setupRemoteMatches(ctx, &Container{}, root, address, address); err != nil || !same {
		t.Fatalf("offline: %v %v", same, err)
	}
	reply.RepoID = remotecfg.RepoIDFor(address)
	if same, err := setupRemoteMatches(ctx, c, root, address, address); err != nil || !same {
		t.Fatalf("after the operator's move: %v %v", same, err)
	}
	if id, err := remotecfg.RepoIDOf(ctx, root, address); err != nil || id != remotecfg.RepoIDFor(address) {
		t.Fatalf("the replaced ID is still kept: %s %v", id, err)
	}
}
