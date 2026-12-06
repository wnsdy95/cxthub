package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	delivcli "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/cli"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// Only the configured origin may inherit CXT_TOKEN. Other servers use their
// own login credential, so adding a named remote cannot leak origin credentials.
// An origin read from a .cxt/config that Git tracks was written by whoever
// committed it: CXT_TOKEN then goes only to the server CXT_REMOTE names.
func tokenForObservedDestination(cfg config, target, configuredOrigin string) string {
	base := cfg.RemoteEndpoint
	if configuredOrigin != "" && !trackedCxt(cfg.RepoRoot) {
		if resolved, err := remotecfg.APIBase(configuredOrigin); err == nil {
			base = resolved
		}
	}
	return authcfg.TokenForDestination(target, base, cfg.RemoteToken)
}

// trackedCxt says whether Git tracks a .cxt in the repository at root, in
// any letter case or as a symbolic link. It decides where a token may go, so
// a Git that cannot say counts as tracked; a folder outside Git tracks
// nothing. The answer is kept for the process: a token is asked for at each
// request.
func trackedCxt(root string) bool {
	if known, ok := trackedCxtSeen.Load(root); ok {
		return known.(bool)
	}
	tracked := false
	ctx := context.Background()
	if _, err := gitctx.ResolveRepositoryRoots(ctx, root); err == nil {
		marker, err := gitctx.TrackedMarker(ctx, root)
		tracked = err != nil || marker != ""
	}
	trackedCxtSeen.Store(root, tracked)
	return tracked
}

var trackedCxtSeen sync.Map

// uploadTokenFor answers the upload token for the clone at cfg.RepoRoot: none
// where Git tracks its .cxt, whose origin a commit chose.
func uploadTokenFor(cfg config) func() string {
	return func() string {
		if trackedCxt(cfg.RepoRoot) {
			return ""
		}
		return authcfg.UploadToken()
	}
}

// prepareRemoteConnection freezes endpoint, credential and Git evidence once.
// Both resolution and registration use this client; neither reads live config.
func prepareRemoteConnection(cfg config) func(context.Context, string, string, string) (delivcli.PreparedRemoteConnection, error) {
	return func(ctx context.Context, cwd, raw, configuredOrigin string) (delivcli.PreparedRemoteConnection, error) {
		var out delivcli.PreparedRemoteConnection
		canonical, err := remotecfg.CanonicalURL(raw)
		if err != nil {
			return out, err
		}
		binding, err := remotecfg.ResolveEndpoint(ctx, cwd, canonical)
		if err != nil {
			return out, err
		}
		base := binding.Endpoint
		token := tokenForObservedDestination(cfg, base, configuredOrigin)
		var connected string
		client := backendclient.NewBackendClient(func() string { return base }, func() string { return token }).WithOrigin(func() string { return connected }).WithUploadToken(uploadTokenFor(cfg))
		git := gitctx.NewGitContextAdapter()
		before, err := git.CurrentRepo(ctx, cwd)
		if err != nil {
			return out, err
		}
		connection, err := resolveEndpointConnection(ctx, client, binding)
		if err != nil {
			return out, fmt.Errorf("repository identity could not be verified; remote was not saved: %w", err)
		}
		stable, err := delivcli.ValidatedRepositoryURL(canonical, connection)
		if err != nil {
			return out, err
		}
		repo := before
		repo.ID, repo.RemoteURL = connection.RepoID, stable
		connected = stable
		service := app.NewRepositoryConnectService(client, nil)
		out.URL, out.RepoID = stable, connection.RepoID
		out.Connect = func(ctx context.Context) (inbound.ConnectOutput, error) { return service.ConnectRepository(ctx, repo) }
		if token == "" && authcfg.HasUploadIdentity() {
			// Without a login an upload token only uploads: it does not
			// register the clone. The repository is registered already when
			// the address lookup above found it; a signed-in cxt setup
			// registers a repository nobody connected yet.
			registered := domain.Repo{ID: connection.RepoID, RemoteURL: stable, RepositoryID: connection.RepositoryID}
			out.Connect = func(context.Context) (inbound.ConnectOutput, error) {
				return inbound.ConnectOutput{Repo: registered}, nil
			}
		}
		out.ValidateLocal = func(ctx context.Context) error {
			current, err := git.CurrentRepo(ctx, cwd)
			if err != nil {
				return err
			}
			if current != before {
				return domain.ErrSelectionChanged
			}
			return nil
		}
		return out, nil
	}
}
