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
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// mergeAgentHooks makes the cxt entries in a project's hook settings, or in
// ~/.codex/hooks.json, this version's, keeping everything else in the file
// (agenthooks.Ensure). A project's file is the team's: its commands name no
// program of this computer. A Codex entry that exists is left as it is,
// since Codex asks for a changed hook to be approved again. It reports
// what it changed.
func mergeAgentHooks(path, provider string) (agenthooks.EnsureResult, error) {
	if provider == "codex" {
		return agenthooks.Ensure(path, provider, agenthooks.ScopeProject, agentHookProgram(), agenthooks.AddMissing)
	}
	return agenthooks.Ensure(path, provider, agenthooks.ScopeProject, "", agenthooks.AddAndRepair)
}

// agentHookProgram is the installed cxt that the agent hooks in the home
// folder run; empty when it is not known, and the hooks then run cxt from
// PATH. When the cxt on PATH is this same program, its PATH name is used:
// that name (a link a package manager keeps) stays when an upgrade puts the
// program in another versioned folder.
var agentHookProgram = func() string {
	program, err := os.Executable()
	if err != nil {
		return ""
	}
	if onPath, err := exec.LookPath("cxt"); err == nil && filepath.IsAbs(onPath) {
		if a, err := filepath.EvalSymlinks(onPath); err == nil {
			if b, err := filepath.EvalSymlinks(program); err == nil && a == b {
				return onPath
			}
		}
	}
	return program
}

// listSetUpRepository adds the worktree holding cwd, with the origin it is
// connected to, to the list of set-up repositories in ~/.cxt. The hooks
// that run in every folder act only for a listed repository.
func listSetUpRepository(ctx context.Context, cwd string) error {
	state := gitctx.InspectContextRoot(ctx, cwd)
	if !state.GitRepository || !state.Initialized {
		return nil
	}
	origin, _ := remotecfg.Origin(state.Root)
	// The Git origin is kept beside it, so that another checkout of it on
	// this computer is connected the same way (adopt.go).
	safe, gitOrigin := gitctx.FollowedRemoteAddress(ctx, state.Root)
	if safe == "" {
		gitOrigin = "" // a local folder names no repository elsewhere
	}
	// The checkout that holds .cxt and the worktree cxt ran in, when it is
	// a linked one: sessions run in either.
	if err := agenthooks.AddRepository(ctx, state.Root, origin, gitOrigin); err != nil {
		return err
	}
	if state.WorktreeRoot != "" && agenthooks.Canonical(state.WorktreeRoot) != agenthooks.Canonical(state.Root) {
		return agenthooks.AddRepository(ctx, state.WorktreeRoot, origin, gitOrigin)
	}
	return nil
}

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

// setupRun is one run of cxt setup: what it was given and what its steps
// found. Each step says in a line what it did.
type setupRun struct {
	ctx  context.Context
	c    *Container
	cwd  string
	rest []string

	// failed counts the steps that failed. One makes setup fail at its end:
	// whoever runs it (a person, a script, an AI tool) learns from the exit
	// code that it is not set up, and the rest of the steps still run.
	failed int
	// connectGitHubAt and githubMissing are what the server said of GitHub;
	// refused says that it does not register the repository for this account.
	connectGitHubAt        string
	githubMissing, refused bool
}

func (r *setupRun) ok(f string, a ...any)   { fmt.Printf("  ✓ "+f+"\n", a...) }
func (r *setupRun) warn(f string, a ...any) { fmt.Printf("  ⚠ "+f+"\n", a...) }
func (r *setupRun) bad(f string, a ...any) {
	r.failed++
	fmt.Printf("  ✗ "+f+"\n", a...)
}

// step prints the line of a step whose mark was chosen elsewhere, and counts
// it when it failed.
func (r *setupRun) step(mark, line string) {
	if mark == setupMissing {
		r.failed++
	}
	r.say(mark, line)
}

// say prints a line whose mark was chosen elsewhere; it counts no failure.
func (r *setupRun) say(mark, line string) { fmt.Printf("  %s %s\n", mark, line) }

// runSetup runs the cxt setup.
func runSetup(ctx context.Context, c *Container, cwd string, rest []string) error {
	r := &setupRun{ctx: ctx, c: c, cwd: cwd, rest: rest}
	remoteURL := firstPositional(rest)

	// A .cxt that Git tracks came with the clone, and so did the origin it
	// names: setup adopts nothing from it.
	if state := gitctx.InspectContextRoot(ctx, cwd); state.Tracked != "" {
		return fmt.Errorf("%s; cxt setup adopts nothing from it — remove it from Git and from this folder, then set up again: git rm -r --cached .cxt && rm -r .cxt && echo .cxt/ >> .gitignore && cxt setup <remote-url>", TrackedCxtWarning(state.Tracked))
	}

	followed, followedExists, err := r.followGitRemote()
	if err != nil {
		return err
	}
	if err := r.openStore(); err != nil {
		return err
	}
	if followedExists {
		r.ok("Git remote %s (cxt reads from it what was pushed)", followed)
	} else {
		r.warn("this repository has no Git remote named %s, so cxt cannot see what was pushed — name the one to follow: cxt setup --git-remote <name>", followed)
	}
	_, _ = githooks.EnsureGitignore(cwd)
	_ = githooks.EnsureExcluded(cwd)

	if remoteURL != "" {
		if !flagPresent(rest, "--no-login") {
			if err := r.loginBeforeConnecting(remoteURL); err != nil {
				return err
			}
		}
		if err := r.connect(remoteURL); err != nil {
			return err
		}
	}
	origin, hasOrigin := remotecfg.Origin(cwd)
	if hasOrigin {
		r.ok("remote origin = %s", origin)
	} else {
		r.warn("remote not registered — repository connection: cxt setup https://<host>/<owner>/<repository>")
	}
	// The hooks that run in every folder act only for a listed repository,
	// with the origin it was listed with.
	if lerr := listSetUpRepository(ctx, cwd); lerr != nil {
		r.warn("this repository could not be added to ~/.cxt/repositories.json (%v): Codex and a session started in a folder above it upload only at Git hooks", lerr)
	}

	if hasOrigin && !flagPresent(rest, "--no-login") {
		r.login()
	}
	r.gitHooks()
	r.agentTools(origin, hasOrigin)

	// Automatic upload is on unless someone turned it off in this repository.
	// Whoever sets up is told which, and how to change it.
	mark, line := setupAutomaticUploadLine(remotecfg.SegmentsAuto(cxtRepoRoot(ctx, cwd)))
	r.say(mark, line)
	// Whether cxt may install its own updates is asked once, in a terminal.
	if c.AskUpdateConsent != nil {
		c.AskUpdateConsent()
	}

	accessTokenOnly := false
	switch {
	case hasOrigin && authTokenPresent(cwd):
		r.pullTeamSettings(origin)
	case hasOrigin && os.Getenv("CXT_TOKEN") != "":
		accessTokenOnly = true
		r.checkWithAccessToken(origin)
	}
	if accessTokenOnly && r.githubMissing && r.failed == 0 {
		// Nobody in a CI job can pair the repository there, so the job goes
		// on.
		fmt.Printf("This computer is set up, but the server does not read this repository on GitHub, so no session is shown with its commits — open %s and pair the repository there. Check with: cxt doctor\n", r.connectGitHubAt)
		return nil
	}

	if err := setupOutcome(r.failed, r.githubMissing, r.connectGitHubAt); err != nil {
		return err
	}
	fmt.Println(setupEnding(r.refused))
	return nil
}

// followGitRemote settles the Git remote cxt follows, before anything reads
// it: its address names the repository. It is the one named with
// --git-remote, else the one set before, else origin, else the repository's
// only remote. It answers the remote's name and whether it exists.
func (r *setupRun) followGitRemote() (string, bool, error) {
	if name, named := setupGitRemote(r.rest); named {
		if err := gitctx.FollowRemote(r.ctx, r.cwd, name); err != nil {
			return "", false, err
		}
	}
	followed, exists := gitctx.FollowOnlyRemote(r.ctx, r.cwd)
	return followed, exists, nil
}

// openStore makes the .cxt store, or finds the one that is there. It needs a
// Git repository.
func (r *setupRun) openStore() error {
	var out inbound.InitOutput
	var err error
	if state := gitctx.InspectContextRoot(r.ctx, r.cwd); state.Initialized {
		repo, rerr := resolveLocalRepo(r.ctx, r.c, r.cwd)
		err = rerr
		out = inbound.InitOutput{RepoID: repo.ID, LocalStorePath: filepath.Join(state.Root, ".cxt")}
	} else {
		out, err = r.c.Init.Init(r.ctx, inbound.InitInput{Cwd: r.cwd})
	}
	if err != nil {
		return fmt.Errorf(".cxt initialization failed: %w", err)
	}
	r.ok(".cxt store (repo %s)", shortHash(out.RepoID))
	return nil
}

// loginBeforeConnecting logs in when nothing else speaks for the user.
// A new connection is verified only after login, so private repository
// aliases cannot create a different URL-derived identity before
// authentication.
func (r *setupRun) loginBeforeConnecting(remoteURL string) error {
	binding, err := remotecfg.ResolveEndpoint(r.ctx, r.cwd, remoteURL)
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
		if err = r.c.deviceLogin(r.ctx, base, server.Host); err != nil {
			return fmt.Errorf("login before repository connection: %w", err)
		}
	}
	return nil
}

// connect registers the origin. It preserves an existing connection,
// including a migrated display alias.
func (r *setupRun) connect(remoteURL string) error {
	if cur, has := remotecfg.Origin(r.cwd); has {
		matches, err := setupRemoteMatches(r.ctx, r.c, r.cwd, cur, remoteURL)
		if err != nil {
			return err
		}
		moved := false
		if !matches {
			if moved, err = setupOriginMoved(r.ctx, r.c, r.cwd, cur, remoteURL); err != nil {
				return err
			}
		}
		switch {
		case matches:
			r.ok("remote origin already registered = %s", cur)
		case !moved:
			return fmt.Errorf("requested repository differs from configured origin (%s); preserved without attachment — change: cxt remote remove origin then setup", cur)
		default:
			if err := setupMoveOrigin(r.ctx, r.c, r.cwd, cur, remoteURL); err != nil {
				return err
			}
		}
	} else if rerr := runRemote(r.ctx, r.c, r.cwd, []string{"add", "origin", remoteURL}); rerr != nil {
		// Git origin mismatch is server rejection — invalid folder, so stop setup.
		var he *backendclient.HTTPError
		if errors.As(rerr, &he) && he.Code == "git_origin_mismatch" {
			return fmt.Errorf("this folder cannot connect to %s — %w", remoteURL, he)
		}
		return fmt.Errorf("remote registration failed: %w", rerr)
	}
	return nil
}

// login is the device flow, unless a token is there already: CXT_TOKEN,
// which goes before a stored one and is for where nobody can approve a login
// in a browser, a stored one, or an upload token.
func (r *setupRun) login() {
	if _, host, aerr := remoteAPIBase(r.cwd); aerr == nil {
		if os.Getenv("CXT_TOKEN") != "" {
			r.ok("no login needed: cxt uses the access token in CXT_TOKEN (%s)", host)
		} else if authcfg.Token(host) != "" {
			r.ok("login (existing token: %s)", host)
		} else if kind, _ := authcfg.UploadIdentity(false); kind == authcfg.UploadAsToken || kind == authcfg.UploadAsCloudToken {
			r.ok("no login: automatic uploads use the %s (%s); nothing else is sent as you", kind, uploadIdentitySource(kind))
		} else if base, host2, berr := remoteAPIBase(r.cwd); berr == nil {
			fmt.Println("  … login (device flow) — approve in browser")
			if lerr := r.c.deviceLogin(r.ctx, base, host2); lerr != nil {
				r.bad("Login failed: %v (try cxt login later)", lerr)
			} else {
				r.ok("Login completed")
			}
		}
	}
}

// gitHooks installs the Git hooks. They only wake the reading of the tools'
// session records.
func (r *setupRun) gitHooks() {
	if installed, herr := githooks.Install(r.cwd); herr == nil {
		r.ok("git hooks %d (commit·checkout·merge·rewrite·push; each only wakes the reading of your sessions)", len(installed))
	} else {
		r.bad("git hook installation failed: %v", herr)
	}
}

// agentTools adds the agent hooks and the CXTHub MCP server.
//
// The hooks run in the Claude Code and Codex desktop clients as well as in
// their CLIs. Claude Code gets them twice:
// in the project's settings, which the team shares, and in the user's
// ~/.claude/settings.json, which Claude Code loads in every folder, so
// that a session started above the clone runs them too; only one of the
// two acts for an event (cxt hook). Codex performs a global merge shared
// by its app and CLI clients. The CXTHub MCP server goes beside them
// (setup_mcp.go): the hook at the start of a session tells the session
// how its tools help.
func (r *setupRun) agentTools(origin string, hasOrigin bool) {
	mcpURL, mcpErr := "", errors.New("no repository is connected yet")
	if hasOrigin {
		mcpURL, mcpErr = mcpServerURL(origin)
	}
	if mcpErr != nil {
		r.warn("CXTHub MCP server not added: %v", mcpErr)
	}
	r.claudeProjectHooks()
	hooksOff := agenthooks.UserHooksOff()
	r.claudeUserHooks(hooksOff)
	if mcpErr == nil {
		outcome, merr := mergeClaudeMCP(filepath.Join(r.cwd, ".mcp.json"), mcpURL)
		mark, line := setupMCPLine("Claude Code", ".mcp.json", "git commit to share it with the team; Claude Code asks once before using it, and /mcp signs in", mcpURL, outcome, merr)
		r.step(mark, line)
	}
	r.codex(hooksOff, mcpURL, mcpErr == nil)
}

func (r *setupRun) claudeProjectHooks() {
	claudePath := filepath.Join(r.cwd, ".claude", "settings.json")
	if result, merr := mergeAgentHooks(claudePath, "claude"); merr != nil {
		r.bad("claude hook(%s): %v", claudePath, merr)
	} else if result.Added > 0 {
		r.ok("claude hook registered (.claude/settings.json — git commit to apply to team)")
	} else if result.Changed() {
		r.ok("claude hook repaired (.claude/settings.json — git commit to apply to team)")
	} else {
		r.ok("claude hook (.claude/settings.json — already registered)")
	}
}

func (r *setupRun) claudeUserHooks(hooksOff bool) {
	if home, herr := os.UserHomeDir(); herr == nil {
		userPath := agenthooks.UserClaudeSettings(home)
		switch _, serr := os.Stat(filepath.Join(home, ".claude")); {
		case hooksOff:
			r.warn("claude user hook not added: you turned the hooks in your home folder off (cxt hooks uninstall --user); turn them on: cxt hooks install --user")
		case serr != nil:
			r.warn("claude user hook not added (~/.claude missing) — run cxt setup again once Claude Code is installed")
		default:
			if result, merr := agenthooks.Ensure(userPath, "claude", agenthooks.ScopeUser, agentHookProgram(), agenthooks.AddAndRepair); merr != nil {
				r.bad("claude user hook(%s): %v", userPath, merr)
			} else if result.Added > 0 {
				r.ok("claude user hook registered (~/.claude/settings.json — a session started in a folder above this clone uploads too; remove: cxt hooks uninstall --user)")
			} else if result.Changed() {
				r.ok("claude user hook repaired (~/.claude/settings.json)")
			} else {
				r.ok("claude user hook (~/.claude/settings.json — already registered)")
			}
		}
	}
}

// codex adds the hooks and, when there is one to add, the MCP server to
// Codex, whose settings are in the home folder.
func (r *setupRun) codex(hooksOff bool, mcpURL string, addMCP bool) {
	if home, herr := os.UserHomeDir(); herr == nil {
		codexPath := filepath.Join(home, ".codex", "hooks.json")
		if _, serr := os.Stat(filepath.Join(home, ".codex")); serr != nil {
			r.warn("codex not installed (~/.codex missing) — run cxt setup again if using codex")
		} else {
			if hooksOff {
				r.warn("codex hook not added: you turned the hooks in your home folder off (cxt hooks uninstall --user); turn them on: cxt hooks install --user")
			} else if result, merr := mergeAgentHooks(codexPath, "codex"); merr != nil {
				r.bad("codex hook(%s): %v", codexPath, merr)
			} else {
				if result.Changed() {
					agenthooks.NoteAdded("codex")
					r.ok("codex hook registered (~/.codex/hooks.json — existing hooks merged)")
				} else {
					r.ok("codex hook (~/.codex/hooks.json — already registered)")
				}
				r.warn("codex requires one-time approval: codex run → /hooks → cxt item approval")
			}
			if addMCP {
				outcome, merr := mergeCodexMCP(filepath.Join(home, ".codex", "config.toml"), mcpURL)
				mark, line := setupMCPLine("Codex", "~/.codex/config.toml", "sign in once: codex mcp login "+cxtMCPServerName, mcpURL, outcome, merr)
				r.step(mark, line)
			}
		}
	}
}

// connectRepository asks the server of the repository, and says whether the
// server reads it on GitHub.
func (r *setupRun) connectRepository(origin string) (domain.Repo, error) {
	conn, err := r.c.Connection.Connect(r.ctx, r.cwd)
	if err != nil {
		r.refused = accountRefused(err)
		return domain.Repo{}, err
	}
	// The connection with GitHub: the server reads through it what
	// was pushed.
	if r.c.GitHub != nil {
		connection, gerr := r.c.GitHub.ReadGitHubConnection(r.ctx, string(conn.Repo.ID))
		mark, line := setupGitHubLine(connection, gerr)
		if mark != "" {
			r.say(mark, line)
		}
		r.connectGitHubAt, r.githubMissing = connection.ConnectURL, mark == setupMissing
	}
	// The server derives RepositoryID from the URL's namespace/repository
	// prefix. A missing binding is a legacy/local state worth surfacing.
	if conn.Repo.RepositoryID == "" {
		r.warn("connection has no repository ownership record and will not appear on the web — check <owner>/<repository> in the URL: %s", origin)
	}
	return conn.Repo, nil
}

// checkWithAccessToken is what setup asks the server when CXT_TOKEN alone
// speaks for the user, as in CI. The team's settings are not pulled there:
// they would change files of the checkout.
func (r *setupRun) checkWithAccessToken(origin string) {
	if _, err := r.connectRepository(origin); r.refused {
		r.warn("the server does not register this repository for the account of CXT_TOKEN (%v)", err)
	} else if err != nil {
		r.warn("the server could not be asked about this repository: %v", err)
	}
}

// pullTeamSettings asks the server of the repository and pulls the team's
// default settings (.claude/.agents/.codex).
func (r *setupRun) pullTeamSettings(origin string) {
	if repo, cerr := r.connectRepository(origin); cerr == nil {
		team := applyTeamSettings(r.ctx, r.c, r.cwd, string(repo.ID), "before cxt setup")
		switch {
		case team.Err != nil && team.Applied > 0:
			r.bad("Team default settings pulled in part (%d files applied; the folders as they were: cxt settings list); %v", team.Applied, team.Err)
		case team.Err != nil:
			r.bad("Team default settings not applied: %v", team.Err)
		case team.Applied > 0:
			r.ok("Team default settings pulled (%d files applied; the folders as they were: cxt settings list)", team.Applied)
		default:
			r.ok("No team default settings (upload possible in web About ⚙)")
		}
		if mark, line := describeKeptHooks(team); mark == setupMissing {
			r.bad("%s", line)
		} else if mark != "" {
			r.ok("%s", line)
		}
	} else if r.refused {
		r.warn("Team default settings not pulled: the server does not register this repository for your account (%v)", cerr)
	} else {
		r.warn("Team setup pull deferred: %v", cerr)
	}
}

// setupEnding is the last line of a cxt setup in which every step was done.
// Without the server's registration nothing is shown with this account's
// commits, so that line does not say it is.
func setupEnding(refused bool) string {
	if refused {
		return "Set up for reading only — the server does not register this repository for your account, so your sessions are not shown with it. To upload, fix what the server says above, then run cxt setup again. Check with: cxt doctor"
	}
	return "Complete — use Claude Code/Codex as usual; your sessions are read from their own records and shown with your commits once you push them. Check with: cxt doctor"
}

// setupOutcome is how cxt setup ends: with an error when a step failed, or
// when the repository is not connected to GitHub, and nil when it is set up.
func setupOutcome(failed int, githubMissing bool, connectGitHubAt string) error {
	if failed > 0 {
		also := ""
		if githubMissing {
			also = fmt.Sprintf("; and this repository is not connected to GitHub — open %s, pair the repository there, then run cxt setup again", connectGitHubAt)
		}
		return fmt.Errorf("not complete: %d step(s) failed, each marked ✗ above; fix what each says and run cxt setup again%s", failed, also)
	}
	if githubMissing {
		return fmt.Errorf("not complete: this repository is not connected to GitHub — open %s, pair the repository there, then run cxt setup again; everything on this computer is set up", connectGitHubAt)
	}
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
		return setupMissing, "GitHub is not connected — the repository is registered on the server; open " + connection.ConnectURL + ", pair the repository there (under your own GitHub connection), then run cxt setup again"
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

// TrackedCxtWarning says that Git tracks a file of .cxt, what cxt does
// about it, and how to fix it.
func TrackedCxtWarning(file string) string {
	return fmt.Sprintf("cxt: Git tracks %s, so this clone brought its own .cxt: cxt treats this folder as not set up and sends no token to the server it names (fix: git rm -r --cached .cxt, delete .cxt, add .cxt/ to .gitignore, then cxt setup <remote-url>)", file)
}

// uninstallUserHooks removes the agent hooks cxt added outside a repository,
// and nothing else of those files: its entries in ~/.claude/settings.json
// and in ~/.codex/hooks.json. It remembers the choice, so that cxt setup
// does not add them back until cxt hooks install --user. A repository's
// .claude/settings.json is the team's and is left as it is.
func uninstallUserHooks(w io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// The choice is remembered first, so that a collector repairing the
	// hooks at this moment does not put them back.
	if err := agenthooks.SetUserHooksOff(true); err != nil {
		return fmt.Errorf("cxt could not remember to keep the hooks off (%v); nothing was removed", err)
	}
	var failed []string
	for _, file := range userHookFiles(home) {
		removed, rerr := agenthooks.Remove(file.path, file.provider, file.scope)
		switch {
		case rerr != nil:
			failed = append(failed, file.shown)
			fmt.Fprintf(w, "  ✗ %s: %v\n", file.shown, rerr)
		case removed > 0:
			fmt.Fprintf(w, "  ✓ %s: removed the %d cxt hooks; the rest of the file is kept (its layout may change)\n", file.shown, removed)
		default:
			fmt.Fprintf(w, "  ✓ %s: holds no cxt hook\n", file.shown)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not remove cxt's hooks from %s", strings.Join(failed, ", "))
	}
	fmt.Fprintln(w, "cxt setup will not add them back; turn them on again: cxt hooks install --user. The hooks in each repository's .claude/settings.json and the Git hooks stay.")
	return nil
}

// installUserHooks adds the agent hooks outside a repository again, and
// forgets that the user turned them off.
func installUserHooks(w io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := agenthooks.SetUserHooksOff(false); err != nil {
		return err
	}
	var failed []string
	for _, file := range userHookFiles(home) {
		tool, folder := "Codex", ".codex"
		if file.provider == "claude" {
			tool, folder = "Claude Code", ".claude"
		}
		if _, serr := os.Stat(filepath.Join(home, folder)); serr != nil {
			fmt.Fprintf(w, "  ⚠ %s: skipped, %s is not installed (~/%s missing); run this again once it is\n", file.shown, tool, folder)
			continue
		}
		mode := agenthooks.AddAndRepair
		if file.provider == "codex" {
			mode = agenthooks.AddMissing
		}
		result, merr := agenthooks.Ensure(file.path, file.provider, file.scope, agentHookProgram(), mode)
		if merr != nil {
			failed = append(failed, file.shown)
		}
		if result.Added > 0 && file.provider == "codex" {
			agenthooks.NoteAdded("codex")
		}
		fmt.Fprintln(w, "  "+agenthooks.DescribeEnsure(file.shown, file.provider, result, merr))
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not add cxt's hooks to %s", strings.Join(failed, ", "))
	}
	return nil
}

// ensureUserHooksAfterLogin adds the agent hooks outside a repository once
// cxt is signed in, so that a checkout of a repository already on the server
// is connected the first time an AI session starts in it (cxt git-hook
// adopt), without cxt setup in each clone. Hooks a person turned off (cxt
// hooks uninstall --user) stay off, and a tool that is not installed is
// skipped. The sign-in has already succeeded, so a file it cannot change is
// reported, not returned.
func ensureUserHooksAfterLogin(w io.Writer) {
	if agenthooks.UserHooksOff() {
		fmt.Fprintln(w, "  ⚠ new checkouts are not connected automatically: you turned the hooks in your home folder off; turn them on: cxt hooks install --user")
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	found, added := false, false
	for _, file := range userHookFiles(home) {
		folder, mode := ".codex", agenthooks.AddMissing
		if file.provider == "claude" {
			folder, mode = ".claude", agenthooks.AddAndRepair
		}
		if _, serr := os.Stat(filepath.Join(home, folder)); serr != nil {
			continue
		}
		found = true
		result, merr := agenthooks.Ensure(file.path, file.provider, file.scope, agentHookProgram(), mode)
		if merr == nil && result.Added > 0 {
			added = true
			if file.provider == "codex" {
				agenthooks.NoteAdded("codex")
			}
		}
		fmt.Fprintln(w, "  "+agenthooks.DescribeEnsure(file.shown, file.provider, result, merr))
	}
	switch {
	case !found:
		fmt.Fprintln(w, "  ⚠ Claude Code and Codex are not installed (~/.claude and ~/.codex missing); after installing one, run: cxt hooks install --user")
	case added:
		fmt.Fprintln(w, "  New checkouts of repositories on the server now connect when an AI session starts in them. Turn that off: git config --global cxt.adopt false; remove the hooks: cxt hooks uninstall --user")
	}
}

type userHookFile struct {
	path, shown, provider string
	scope                 agenthooks.Scope
}

func userHookFiles(home string) []userHookFile {
	return []userHookFile{
		{agenthooks.UserClaudeSettings(home), "~/.claude/settings.json", "claude", agenthooks.ScopeUser},
		{agenthooks.CodexHooks(home), "~/.codex/hooks.json", "codex", agenthooks.ScopeProject},
	}
}

// uploadIdentitySource says where the upload token comes from.
func uploadIdentitySource(kind authcfg.UploadIdentityKind) string {
	if kind == authcfg.UploadAsCloudToken {
		return "the cloud environment's network secret, header Cxt-Upload-Token"
	}
	return authcfg.UploadTokenEnv
}
