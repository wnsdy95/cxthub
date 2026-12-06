// setup.go is `cxt setup`, the command a new team member runs after cloning:
//
//	cxt setup [remote-url] [--no-login] [--git-remote <name>]
//
// It sets up .cxt, logs in, connects the repository on the server, installs
// the Git hooks and the agent hooks, connects the agent tools to the CXTHub
// MCP server, and pulls the team settings. Each step is
// reported as done, failed or a warning, and a step that is already done is
// left as it is, so running it again is a status check.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// cxtHookEntry is an item in the agent hook settings (similar to Claude Code and Codex hooks.json).
type cxtHookEntry struct {
	Matcher string `json:"matcher,omitempty"`
	Hooks   []struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout,omitempty"`
	} `json:"hooks"`
}

// agentHookEvents are the events at which a tool runs `cxt hook`.
func agentHookEvents(_ string) map[string]string {
	return map[string]string{
		"SessionStart":     "startup|resume",
		"UserPromptSubmit": "",
		"Stop":             "",
		"SessionEnd":       "",
	}
}

// mergeAgentHooks merges the cxt item in the hooks settings JSON (preserves existing user hooks).
// Returns: (change made, error). Determination is based on whether the command includes "cxt hook --provider <p>".
func mergeAgentHooks(path, provider string) (bool, error) {
	root := map[string]json.RawMessage{}
	if data, err := providerfs.ReadRegularFile(path); err == nil {
		if jerr := json.Unmarshal(data, &root); jerr != nil {
			return false, fmt.Errorf("%s parsing failed (manual verification required): %w", path, jerr)
		}
	}
	hooks := map[string][]json.RawMessage{}
	if raw, ok := root["hooks"]; ok {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return false, fmt.Errorf("%s hooks parsing failed: %w", path, err)
		}
	}
	marker := fmt.Sprintf("cxt hook --provider %s", provider)
	changed := false
	for event, matcher := range agentHookEvents(provider) {
		exists := false
		for _, raw := range hooks[event] {
			var e cxtHookEntry
			if json.Unmarshal(raw, &e) != nil {
				continue
			}
			for _, h := range e.Hooks {
				if h.Type == "command" && strings.Contains(h.Command, marker) {
					exists = true
				}
			}
		}
		if exists {
			continue
		}
		entry := cxtHookEntry{Matcher: matcher}
		entry.Hooks = append(entry.Hooks, struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout,omitempty"`
		}{Type: "command", Command: fmt.Sprintf("cxt hook --provider %s --event %s", provider, event), Timeout: 10})
		raw, _ := json.Marshal(entry)
		hooks[event] = append(hooks[event], raw)
		changed = true
	}
	if !changed {
		return false, nil
	}
	rawHooks, _ := json.Marshal(hooks)
	root["hooks"] = rawHooks
	out, _ := json.MarshalIndent(root, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, providerfs.WriteRegularFileAtomic(path, append(out, '\n'), 0o644)
}

// runSetup runs the cxt setup.
// setupGitRemote returns the value of --git-remote among the arguments, and
// whether the flag was given.
func setupGitRemote(args []string) (string, bool) {
	for index, arg := range args {
		name, value, inline := splitFlagValue(arg)
		if name != "--git-remote" {
			continue
		}
		if !inline && index+1 < len(args) {
			value = args[index+1]
		}
		return value, true
	}
	return "", false
}

func runSetup(ctx context.Context, c *Container, cwd string, rest []string) error {
	remoteURL := firstPositional(rest)
	ok := func(f string, a ...interface{}) { fmt.Printf("  ✓ "+f+"\n", a...) }
	bad := func(f string, a ...interface{}) { fmt.Printf("  ✗ "+f+"\n", a...) }
	warn := func(f string, a ...interface{}) { fmt.Printf("  ⚠ "+f+"\n", a...) }

	// 0) The Git remote cxt follows, before anything reads it: its address
	// names the repository. It is the one named with --git-remote, else the
	// one set before, else origin, else the repository's only remote.
	if name, named := setupGitRemote(rest); named {
		if err := gitctx.FollowRemote(ctx, cwd, name); err != nil {
			return err
		}
	}
	followed, followedExists := gitctx.FollowOnlyRemote(ctx, cwd)

	// 1) .cxt store (git repo required — otherwise, fail here).
	var out inbound.InitOutput
	var err error
	if state := gitctx.InspectContextRoot(ctx, cwd); state.Initialized {
		repo, rerr := resolveLocalRepo(ctx, c, cwd)
		err = rerr
		out = inbound.InitOutput{RepoID: repo.ID, LocalStorePath: filepath.Join(state.Root, ".cxt")}
	} else {
		out, err = c.Init.Init(ctx, inbound.InitInput{Cwd: cwd})
	}
	if err != nil {
		return fmt.Errorf(".cxt initialization failed: %w", err)
	}
	ok(".cxt store (repo %s)", shortHash(out.RepoID))
	if followedExists {
		ok("Git remote %s (cxt reads from it what was pushed)", followed)
	} else {
		warn("this repository has no Git remote named %s, so cxt cannot see what was pushed — name the one to follow: cxt setup --git-remote <name>", followed)
	}
	_, _ = githooks.EnsureGitignore(cwd)
	_ = githooks.EnsureExcluded(cwd)

	// Verify a new connection only after login, so private repository aliases
	// cannot create a different URL-derived identity before authentication.
	if remoteURL != "" && !flagPresent(rest, "--no-login") {
		binding, err := remotecfg.ResolveEndpoint(ctx, cwd, remoteURL)
		if err != nil {
			return err
		}
		base := binding.Endpoint
		server, err := url.Parse(base)
		if err != nil {
			return err
		}
		// An upload token stands in for a login where nobody can approve
		// one in a browser: a cloud agent's container, a CI job.
		if authcfg.Token(server.Host) == "" && os.Getenv("CXT_TOKEN") == "" && !authcfg.HasUploadIdentity() {
			if err = c.deviceLogin(ctx, base, server.Host); err != nil {
				return fmt.Errorf("login before repository connection: %w", err)
			}
		}
	}
	// 3) Preserve existing connections, including a migrated display alias.
	if remoteURL != "" {
		if cur, has := remotecfg.Origin(cwd); has {
			matches, err := setupRemoteMatches(ctx, c, cwd, cur, remoteURL)
			if err != nil {
				return err
			}
			moved := false
			if !matches {
				if moved, err = setupOriginMoved(ctx, c, cwd, cur, remoteURL); err != nil {
					return err
				}
			}
			switch {
			case matches:
				ok("remote origin already registered = %s", cur)
			case !moved:
				return fmt.Errorf("requested repository differs from configured origin (%s); preserved without attachment — change: cxt remote remove origin then setup", cur)
			default:
				if err := setupMoveOrigin(ctx, c, cwd, cur, remoteURL); err != nil {
					return err
				}
			}
		} else if rerr := runRemote(ctx, c, cwd, []string{"add", "origin", remoteURL}); rerr != nil {
			// Git origin mismatch is server rejection — invalid folder, so stop setup.
			var he *backendclient.HTTPError
			if errors.As(rerr, &he) && he.Code == "git_origin_mismatch" {
				return fmt.Errorf("this folder cannot connect to %s — %w", remoteURL, he)
			}
			return fmt.Errorf("remote registration failed: %w", rerr)
		}
	}
	origin, hasOrigin := remotecfg.Origin(cwd)
	if hasOrigin {
		ok("remote origin = %s", origin)
	} else {
		warn("remote not registered — repository connection: cxt setup https://<host>/<owner>/<repository>")
	}

	// 4) Login (device flow). Keep token if already present.
	if hasOrigin && !flagPresent(rest, "--no-login") {
		if _, host, aerr := remoteAPIBase(cwd); aerr == nil {
			if authcfg.Token(host) != "" {
				ok("login (existing token: %s)", host)
			} else if kind, _ := authcfg.UploadIdentity(os.Getenv("CXT_TOKEN") != ""); kind == authcfg.UploadAsToken || kind == authcfg.UploadAsCloudToken {
				ok("no login: automatic uploads use the %s (%s); nothing else is sent as you", kind, uploadIdentitySource(kind))
			} else if base, host2, berr := remoteAPIBase(cwd); berr == nil {
				fmt.Println("  … login (device flow) — approve in browser")
				if lerr := c.deviceLogin(ctx, base, host2); lerr != nil {
					bad("Login failed: %v (try cxt login later)", lerr)
				} else {
					ok("Login completed")
				}
			}
		}
	}

	// 2) Git hooks. They only wake the reading of the tools' session records.
	if installed, herr := githooks.Install(cwd); herr == nil {
		ok("git hooks %d (commit·checkout·merge·rewrite·push; each only wakes the reading of your sessions)", len(installed))
	} else {
		bad("git hook installation failed: %v", herr)
	}

	// 5) Agent hooks — the same events exist in the Claude Code/Codex
	// desktop clients as well as their CLIs. Claude settings are project-scoped;
	// Codex performs a global merge shared by its app and CLI clients. The
	// CXTHub MCP server goes beside them (setup_mcp.go): the hook at the start
	// of a session tells the session how its tools help.
	mcpURL, mcpErr := "", errors.New("no repository is connected yet")
	if hasOrigin {
		mcpURL, mcpErr = mcpServerURL(origin)
	}
	if mcpErr != nil {
		warn("CXTHub MCP server not added: %v", mcpErr)
	}
	claudePath := filepath.Join(cwd, ".claude", "settings.json")
	if changed, merr := mergeAgentHooks(claudePath, "claude"); merr != nil {
		bad("claude hook(%s): %v", claudePath, merr)
	} else if changed {
		ok("claude hook registered (.claude/settings.json — git commit to apply to team)")
	} else {
		ok("claude hook (.claude/settings.json — already registered)")
	}
	if mcpErr == nil {
		outcome, merr := mergeClaudeMCP(filepath.Join(cwd, ".mcp.json"), mcpURL)
		mark, line := setupMCPLine("Claude Code", ".mcp.json", "git commit to share it with the team; Claude Code asks once before using it, and /mcp signs in", mcpURL, outcome, merr)
		fmt.Printf("  %s %s\n", mark, line)
	}
	if home, herr := os.UserHomeDir(); herr == nil {
		codexPath := filepath.Join(home, ".codex", "hooks.json")
		if _, serr := os.Stat(filepath.Join(home, ".codex")); serr != nil {
			warn("codex not installed (~/.codex missing) — run cxt setup again if using codex")
		} else {
			if changed, merr := mergeAgentHooks(codexPath, "codex"); merr != nil {
				bad("codex hook(%s): %v", codexPath, merr)
			} else {
				if changed {
					ok("codex hook registered (~/.codex/hooks.json — existing hooks merged)")
				} else {
					ok("codex hook (~/.codex/hooks.json — already registered)")
				}
				warn("codex requires one-time approval: codex run → /hooks → cxt item approval")
			}
			if mcpErr == nil {
				outcome, merr := mergeCodexMCP(filepath.Join(home, ".codex", "config.toml"), mcpURL)
				mark, line := setupMCPLine("Codex", "~/.codex/config.toml", "sign in once: codex mcp login "+cxtMCPServerName, mcpURL, outcome, merr)
				fmt.Printf("  %s %s\n", mark, line)
			}
		}
	}

	// Automatic upload is on unless someone turned it off in this repository.
	// Whoever sets up is told which, and how to change it.
	mark, line := setupAutomaticUploadLine(remotecfg.SegmentsAuto(cxtRepoRoot(ctx, cwd)))
	fmt.Printf("  %s %s\n", mark, line)
	// Whether cxt may install its own updates is asked once, in a terminal.
	if c.AskUpdateConsent != nil {
		c.AskUpdateConsent()
	}

	// 6) Team default settings pull(.claude/.agents/.codex) — only when login and origin exist.
	connectGitHubAt, githubMissing := "", false
	if hasOrigin && authTokenPresent(cwd) {
		if conn, cerr := c.Connection.Connect(ctx, cwd); cerr == nil {
			// The connection with GitHub: the server reads through it what
			// was pushed.
			if c.GitHub != nil {
				connection, gerr := c.GitHub.ReadGitHubConnection(ctx, string(conn.Repo.ID))
				mark, line := setupGitHubLine(connection, gerr)
				if mark != "" {
					fmt.Printf("  %s %s\n", mark, line)
				}
				connectGitHubAt, githubMissing = connection.ConnectURL, mark == setupMissing
			}
			// The server derives RepositoryID from the URL's namespace/repository
			// prefix. A missing binding is a legacy/local state worth surfacing.
			if conn.Repo.RepositoryID == "" {
				warn("connection has no repository ownership record and will not appear on the web — check <owner>/<repository> in the URL: %s", origin)
			}
			applied := 0
			keep := rememberSettings(ctx, c, cwd, "before cxt setup")
			for _, kind := range []string{"claude", "agents", "codex"} {
				if n, aerr := applySettings(ctx, c, cwd, string(conn.Repo.ID), kind); aerr == nil && n > 0 {
					applied += n
				}
			}
			if applied > 0 {
				keep()
				ok("Team default settings pulled (%d files applied; the folders as they were: cxt settings list)", applied)
			} else {
				ok("No team default settings (upload possible in web About ⚙)")
			}
		} else {
			warn("Team setup pull deferred: %v", cerr)
		}
	}

	if githubMissing {
		return fmt.Errorf("not complete: this repository is not connected to GitHub — a maintainer of the repository connects it at %s; everything on this computer is set up", connectGitHubAt)
	}
	fmt.Println("Complete — use Claude Code/Codex as usual; your sessions are read from their own records and shown with your commits once you push them. Check with: cxt doctor")
	return nil
}

// The marks of a checklist line that setupGitHubLine answers.
const (
	setupDone    = "✓"
	setupMissing = "✗"
	setupToKnow  = "⚠"
)

// setupGitHubLine is what cxt setup says of the repository's connection with
// GitHub: the mark of the line and the line. A repository that is not
// connected is missing something, and setup does not end as complete. A server
// without a GitHub App, or one that does not say, gets no line.
func setupGitHubLine(connection domain.GitHubRepositoryConnection, err error) (string, string) {
	switch {
	case err != nil:
		return setupToKnow, fmt.Sprintf("the server did not say whether this repository is connected to GitHub: %v", err)
	case connection.State == domain.GitHubRepositoryConnected:
		return setupDone, "GitHub connected (the server reads what is pushed through the GitHub App)"
	case connection.State == domain.GitHubRepositoryNotConnected:
		return setupMissing, "GitHub is not connected — a maintainer of the repository connects it at " + connection.ConnectURL
	}
	return "", ""
}

// setupAutomaticUploadLine is what cxt setup says of automatic upload. It is
// on by default: the hooks set up above wake the collector, which uploads the
// sessions recorded from then on. Off is a choice made in this repository.
func setupAutomaticUploadLine(on bool) (string, string) {
	if on {
		return setupDone, "automatic upload on: your Claude Code and Codex sessions in this repository go to the server on their own as you work; sessions that ended before it began go with cxt push (to stop it: cxt config segments.auto off)"
	}
	return setupToKnow, "automatic upload off in this repository: sessions go to the server only with cxt push (to turn it on: cxt config segments.auto on)"
}

func setupRemoteMatches(ctx context.Context, c *Container, cwd, existing, requested string) (bool, error) {
	canonical, err := remotecfg.CanonicalURL(requested)
	if err != nil {
		return false, err
	}
	if remotecfg.RepoIDFor(existing) == remotecfg.RepoIDFor(canonical) {
		return true, nil // An unchanged connection also works offline.
	}
	if c.ResolveConnection == nil {
		return false, nil
	}
	resolved, err := c.ResolveConnection(ctx, canonical)
	if err != nil {
		return false, unverifiedRepository(err)
	}
	stable, err := ValidatedRepositoryURL(canonical, resolved)
	if err != nil && resolved.RepositoryID != "" && resolved.RepoID == remotecfg.RepoIDFor(existing) && remotecfg.RepoIDFor(resolved.RemoteURL) == resolved.RepoID {
		// The server keeps this clone's repository under the address the
		// clone is connected to, on another server address than the one
		// asked: the repository was not moved to the requested address.
		return false, fmt.Errorf("the server keeps this repository under %s, the address this clone is connected to, not under %s; nothing was changed — once an operator of the server moves it there (cxt-admin repo-address), cxt setup %s moves this clone", resolved.RemoteURL, canonical, canonical)
	}
	if err != nil {
		return false, err
	}
	current, err := remotecfg.RepoIDOf(ctx, cwd, existing)
	if err != nil {
		return false, err
	}
	if current == resolved.RepoID && !sameServer(existing, canonical) && remotecfg.RepoIDFor(resolved.RemoteURL) != resolved.RepoID {
		// Another server address answers with the repository this clone is
		// connected to, which the server keeps under the clone's address: an
		// operator has not moved it to the requested one.
		return false, fmt.Errorf("the server keeps this repository under %s, the address this clone is connected to, not under %s; nothing was changed — once an operator of the server moves it there (cxt-admin repo-address), cxt setup %s moves this clone", existing, canonical, canonical)
	}
	// The same repository, under the address this clone is connected to.
	return current == resolved.RepoID && remotecfg.RepoIDFor(existing) == remotecfg.RepoIDFor(stable), nil
}

// setupOriginMoved says whether the repository this clone is connected to is
// at the requested address now. The server names a repository by its content
// ID, which never changes when the repository moves: when it gives this
// clone's ID for the requested address, the repository moved there. A clone
// pinned to a workspace (cxt remote set-endpoint) also follows that workspace
// to the requested address, whose ID an operator may have changed
// (cxt-admin repo-address). Anything else is not proven.
func setupOriginMoved(ctx context.Context, c *Container, cwd, current, requested string) (bool, error) {
	if c.ResolveConnection == nil {
		return false, nil
	}
	observed, err := remotecfg.Observe(ctx, cwd)
	if err != nil {
		return false, err
	}
	pinned, err := observed.ResolveEndpoint(current)
	if err != nil {
		return false, err
	}
	canonical, err := remotecfg.CanonicalURL(requested)
	if err != nil {
		return false, err
	}
	resolved, err := c.ResolveConnection(ctx, canonical)
	if err != nil {
		return false, fmt.Errorf("the server did not say which repository %s is: %w", canonical, err)
	}
	if _, err := ValidatedRepositoryURL(canonical, resolved); err != nil {
		return false, err
	}
	// A content ID names a repository on one server: another server that
	// answers with this clone's ID (anyone can derive it from an address)
	// proves nothing.
	if string(resolved.RepoID) == pinned.RepoID && sameServer(current, canonical) {
		return true, nil
	}
	return pinned.RepositoryID != "" && resolved.RepositoryID == pinned.RepositoryID, nil
}

// sameServer says whether two repository addresses are on the same server.
func sameServer(a, b string) bool {
	left, leftErr := url.Parse(a)
	right, rightErr := url.Parse(b)
	return leftErr == nil && rightErr == nil && left.Scheme == right.Scheme && strings.EqualFold(left.Host, right.Host)
}

// setupMoveOrigin points this clone at the address the server keeps its
// repository under now. A preference for root documents that an earlier
// version stored was bound to the old origin. cxt no longer sends root
// documents, so the preference is cleared, as cxt remote set-endpoint clears
// it, rather than confirmed again for the new origin.
func setupMoveOrigin(ctx context.Context, c *Container, cwd, current, requested string) error {
	observed, err := remotecfg.Observe(ctx, cwd)
	if err != nil {
		return err
	}
	identity, err := observed.CaptureIdentity()
	if err != nil {
		return err
	}
	if err := remotecfg.Remove(ctx, observed, "origin"); err != nil {
		return err
	}
	if err := runRemote(ctx, c, cwd, []string{"add", "origin", requested}); err != nil {
		return fmt.Errorf("the origin %s was removed and %s could not be registered; run cxt setup %s again: %w", current, requested, requested, err)
	}
	fmt.Printf("  ✓ remote origin moved from %s: the server keeps this repository under %s now\n", current, requested)
	if identity == domain.DocumentIdentityLegacy {
		return nil
	}
	if err := remotecfg.ClearCaptureIdentity(ctx, cwd); err != nil {
		fmt.Printf("  ⚠ the earlier capture.identity preference for %s could not be cleared (%v); it is ignored, and cxt config capture.identity legacy clears it\n", identity, err)
		return nil
	}
	fmt.Printf("  ✓ the earlier capture.identity preference for %s was cleared: cxt sends every conversation in the one format the server reads\n", identity)
	return nil
}

// authTokenPresent indicates the presence of a stored token on the origin host (validity is determined by the first request).
func authTokenPresent(cwd string) bool {
	_, host, err := remoteAPIBase(cwd)
	return err == nil && authcfg.Token(host) != ""
}

// uploadIdentitySource says where the upload token comes from.
func uploadIdentitySource(kind authcfg.UploadIdentityKind) string {
	if kind == authcfg.UploadAsCloudToken {
		return "the cloud environment's network secret, header Cxt-Upload-Token"
	}
	return authcfg.UploadTokenEnv
}
