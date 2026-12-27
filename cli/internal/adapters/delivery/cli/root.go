package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// Container is the bundle of ports and wiring the CLI driver uses.
type Container struct {
	DeviceLoginClient       func(string) (outbound.DeviceLoginClient, error)
	OpenLoginBrowser        func(string)
	ResolveConnection       func(context.Context, string) (domain.RepositoryConnection, error)
	PrepareRemoteConnection func(context.Context, string, string, string) (PreparedRemoteConnection, error)
	SetRemoteEndpoint       func(context.Context, remotecfg.Observation, string, string) error
	// ResolveRepo identifies the repository of a folder without registering or changing it.
	ResolveRepo     func(context.Context, string) (domain.Repo, error)
	WithSecretsLock func(context.Context, string, func() error) error
	Init            inbound.InitRepo
	// Connection registers the repository of a folder with its server.
	Connection inbound.RepositoryConnector
	// Settings is a remote client for setting bundles (outbound direct — thin utility path).
	Settings interface {
		PullSettings(ctx context.Context, repoID, kind string) (domain.SettingsBundle, error)
	}
	// GitHub asks the server whether it reads the repository on GitHub
	// through the GitHub App (outbound direct, like Settings).
	GitHub interface {
		ReadGitHubConnection(ctx context.Context, repoID string) (domain.GitHubRepositoryConnection, error)
	}
	// SettingsObjects is a local settings object store access (for replacement/backup/restore).
	SettingsObjects interface {
		PutSettingsObject(ctx context.Context, bundle domain.SettingsBundle) (domain.ContentHash, error)
		GetSettingsObject(ctx context.Context, hash domain.ContentHash) (domain.SettingsBundle, error)
	}
	// Segments reads agent session records and Git for the read-only segment report.
	Segments inbound.SegmentReporter
	// SegmentUpload uploads that report to the repository's server, one report per session.
	SegmentUpload inbound.SegmentUploader
	// SuspectedCount counts the strings that look like secrets in the same
	// sessions' conversations, without showing or writing any.
	SuspectedCount inbound.SuspectedCounter
	// Suspected shows the questions about strings masked as suspected
	// secrets and takes the answers; SuspectedSetting reads and sets
	// secrets.suspected.
	Suspected        inbound.SuspectedQuestions
	SuspectedSetting *SuspectedSetting
	// SegmentCare finds and puts right what is wrong between the sessions on
	// the server and the records on this computer.
	SegmentCare inbound.SegmentCare
	// SessionFork starts new work from a commit: a Git branch, a session
	// that continues a conversation, or both.
	SessionFork inbound.SessionForker
	// SegmentCollector is the same upload when a hook woke it: sessions since
	// automatic reading began, and only what changed since its last run.
	SegmentCollector inbound.SegmentCollector
	// WakeSegmentCollector starts a detached collector; process lifecycle
	// wiring, absent in embedded and test drivers.
	WakeSegmentCollector func(string)
	// WakeSegmentCollectorAfterPush starts the detached wait for the process
	// that pushes to end, which then wakes the collector; the pre-push hook
	// uses it. Absent like WakeSegmentCollector.
	WakeSegmentCollectorAfterPush func(cwd string, pushing int)
	// WithSegmentCollectorLock lets one collector run per repository and
	// keeps one request for another run.
	WithSegmentCollectorLock func(ctx context.Context, cwd string, use func(another func() bool) error) (bool, error)
	// NoteSegmentCollectorPush notes that a push of this clone has ended, and
	// TakeSegmentCollectorPush answers whether one was noted and forgets it:
	// the collector reads a push without its pause between runs.
	NoteSegmentCollectorPush func(ctx context.Context, cwd string)
	TakeSegmentCollectorPush func(ctx context.Context, cwd string) bool
	// SegmentCollectorState reads what the collector last did.
	SegmentCollectorState func(ctx context.Context, cwd string) (domain.CollectorState, error)
	// Version is the running cxt's version, as `cxt version` prints it.
	Version string
	// AutoUpdate is the collector's update step, run after its loop, out of
	// the repository's lock; it reports whether the program at cxt's path
	// changed. NoteCrash records a panic the collector recovered from.
	AutoUpdate func(ctx context.Context) bool
	NoteCrash  func(recovered any)
	// AskUpdateConsent asks once, in a terminal, whether cxt may update
	// itself; cxt setup calls it.
	AskUpdateConsent func()
}

// segmentVerbs are the session commands that are also top-level commands:
// `cxt push` is `cxt segments push`.
var segmentVerbs = map[string]bool{"push": true, "log": true, "remove": true, "allow": true, "doctor": true, "refresh": true,
	"archive": true, "unarchive": true, "resend": true, "fork": true}

// CanonicalArgs rewrites a top-level session command to its `segments` form,
// so that both spellings are parsed and run by the same code.
func CanonicalArgs(args []string) []string {
	if len(args) < 2 || !segmentVerbs[args[1]] {
		return args
	}
	out := append([]string{args[0], "segments"}, args[1:]...)
	return out
}

// Run is the CLI entry point. Parses args(=os.Args) to execute the corresponding subcommand.
func Run(c *Container, args []string) error {
	args = CanonicalArgs(args)
	if handled, err := PreflightArgs(args); handled || err != nil {
		return err
	}
	cmd := args[1]
	parsed := parsedCommand{name: cmd}
	if cmd != "git-hook" {
		var err error
		parsed, _, err = parseCommand(cmd, args[2:])
		if err != nil {
			return err
		}
	}

	ctx := context.Background()
	rest := args[2:]
	cwd, _ := os.Getwd()
	switch cmd {
	case "segments":
		return runSegmentCommand(ctx, c, cwd, parsed)
	case "init", "repo": // 'cxt repo create <url>' also routes to init
		return runInit(ctx, c, cwd, parsed)
	case "setup":
		// Onboarding single command (idempotent): init→git hook→remote→login→agent hook→team setting pull.
		return runSetup(ctx, c, cwd, rest)
	case "remote":
		return runRemote(ctx, c, cwd, rest)
	case "config":
		return runConfig(ctx, c, cwd, parsed)
	case "login":
		return runLogin(ctx, c, cwd, parsed)
	case "logout":
		return runLogout(cwd)
	case "secrets":
		return runSecrets(ctx, c, cwd, parsed)
	case "settings":
		return runSettings(ctx, c, cwd, parsed)
	case "hooks":
		return runHooks(ctx, cwd, parsed)
	case "git-hook":
		// git hook script entry point (fail-open) — not for direct invocation.
		return runGitHook(ctx, c, cwd, rest)
	default:
		return unknownCommandError(cmd)
	}
}

// runSegmentCommand is cxt segments and the session commands it holds.
func runSegmentCommand(ctx context.Context, c *Container, cwd string, parsed parsedCommand) error {
	var reporter inbound.SegmentReporter
	var uploader inbound.SegmentUploader
	if c != nil {
		reporter, uploader = c.Segments, c.SegmentUpload
	}
	var care inbound.SegmentCare
	if c != nil {
		care = c.SegmentCare
	}
	switch parsed.first() {
	case "push":
		if parsed.has("--usage") {
			return RunSegmentsPushUsage(ctx, uploader, cwd, parsed.positionals[1:], parsed.has("--json"), os.Stdout)
		}
		if parsed.has("--drop-missing") {
			return RunSegmentsPushDroppingMissing(ctx, uploader, cwd, parsed.positionals[1:], parsed.has("--json"), os.Stdout)
		}
		return RunSegmentsPush(ctx, uploader, cwd, parsed.positionals[1:], parsed.has("--json"), os.Stdout)
	case "log":
		return RunSegmentsLog(ctx, care, cwd, parsed.positionals[1:], parsed.has("--json"), os.Stdout)
	case "remove":
		return RunSegmentsRemove(ctx, care, cwd, parsed.positionals[1:], parsed.has("--yes"), parsed.has("--json"), os.Stdout)
	case "allow":
		return RunSegmentsAllow(ctx, care, cwd, parsed.positionals[1:], parsed.has("--json"), os.Stdout)
	case "doctor":
		return RunSegmentsDoctor(ctx, care, cwd, parsed.has("--json"), os.Stdout)
	case "refresh":
		return RunSegmentsRefresh(ctx, care, cwd, os.Stdout)
	case "archive", "unarchive":
		return RunSegmentsArchive(ctx, care, cwd, parsed.positionals[1:], parsed.first() == "archive", os.Stdout)
	case "resend":
		return RunSegmentsResend(ctx, uploader, cwd, parsed.positionals[1:], parsed.has("--drop-missing"), parsed.has("--json"), os.Stdout)
	case "fork":
		var forker inbound.SessionForker
		if c != nil {
			forker = c.SessionFork
		}
		return RunSegmentsFork(ctx, forker, cwd, parsed.positionals[1:], parsed.flags["--at"], parsed.flags["--branch"], parsed.flags["--to"], parsed.has("--json"), os.Stdout)
	}
	return RunSegments(ctx, reporter, cwd, parsed.has("--json"), os.Stdout)
}

// runInit is cxt init and cxt repo create <url>.
func runInit(ctx context.Context, c *Container, cwd string, parsed parsedCommand) error {
	remote := parsed.flags["--remote"]
	if parsed.name == "repo" {
		remote = parsed.last() // repo create <github-url>
	}
	out, err := c.Init.Init(ctx, inbound.InitInput{Cwd: cwd})
	if err != nil {
		return err
	}
	fmt.Printf("cxt is set up here: %s (repo %s)\n", out.LocalStorePath, shortHash(out.RepoID))
	if lerr := listSetUpRepository(ctx, cwd); lerr != nil {
		fmt.Printf("hint: this repository could not be added to ~/.cxt/repositories.json (%v)\n", lerr)
	}
	if added, gerr := githooks.EnsureGitignore(cwd); gerr == nil && len(added) > 0 {
		fmt.Printf(".gitignore now keeps the files of cxt out of Git: %s\n", strings.Join(added, " "))
	}
	_ = githooks.EnsureExcluded(cwd) // .git/info/exclude local augmentation (user can remove from .gitignore and it persists)
	if ierr := keepSecretsIgnored(ctx, cwd); ierr != nil {
		fmt.Printf("hint: %v\n", ierr)
	} else if n, created, serr := capture.GenerateFromEnv(cwd); serr != nil {
		fmt.Printf("hint: .cxtsecrets was not created: %v (save .env as UTF-8, or write .cxtsecrets yourself)\n", serr)
	} else if created {
		fmt.Printf(".cxtsecrets created — %d values extracted from .env (masked in what is uploaded)\n", n)
	}
	// git hook auto-install — "using git means cxt comes with it" (--no-hooks to opt out).
	if !parsed.has("--no-hooks") {
		if installed, herr := githooks.Install(cwd); herr == nil {
			fmt.Printf("installed git hooks: %s (each only wakes the reading of your sessions)\n", strings.Join(installed, ", "))
		} else {
			fmt.Printf("hint: git hooks not installed (%v) — run cxt hooks install inside the Git repository\n", herr)
		}
	}
	// --remote (or repo create <url>) continues execution to register origin —
	// previously, this value was silently ignored (review #1).
	if remote != "" {
		if rerr := runRemote(ctx, c, cwd, []string{"add", "origin", remote}); rerr != nil {
			return rerr
		}
	}
	if _, ok := remotecfg.Origin(cwd); !ok {
		fmt.Println("hint: to connect to team server → cxt setup https://<host>/<owner>/<repository>")
	}
	return nil
}

// runLogin is cxt login.
func runLogin(ctx context.Context, c *Container, cwd string, parsed parsedCommand) error {
	// Default is device flow (browser approval — token does not pass through screen/clipboard, device_login.go).
	// `cxt login <token>` is manual fallback (web account settings ⚙ issued token), CI is CXT_TOKEN.
	tok := parsed.first()
	if tok == "" {
		tok = parsed.flags["-t"]
	}
	base, host, err := loginTarget(cwd, parsed.flags["--server"])
	if err != nil {
		return err
	}
	if tok != "" {
		err = c.loginWithToken(ctx, base, host, tok)
	} else {
		err = c.deviceLogin(ctx, base, host)
	}
	if err != nil {
		return err
	}
	ensureUserHooksAfterLogin(os.Stdout)
	return nil
}

// runLogout is cxt logout.
func runLogout(cwd string) error {
	if err := requireRemote(cwd); err != nil {
		return err
	}
	_, host, err := remoteAPIBase(cwd)
	if err != nil {
		return err
	}
	if err := authcfg.Delete(host); err != nil {
		return err
	}
	fmt.Printf("✓ %s logout (local token deletion)\n", host)
	return nil
}

// runHooks is cxt hooks install|uninstall.
func runHooks(ctx context.Context, cwd string, parsed parsedCommand) error {
	switch parsed.first() {
	case "install":
		if parsed.has("--user") {
			return installUserHooks(os.Stdout)
		}
		state := gitctx.InspectContextRoot(ctx, cwd)
		if state.GitRepository && state.Exists {
			_ = githooks.EnsureIgnored(state.Root)
		}
		if !state.GitRepository || !state.Initialized {
			return fmt.Errorf("cxt is not set up in this repository — run 'cxt setup' or 'cxt init' first")
		}
		installed, err := githooks.Install(cwd)
		if err != nil {
			return err
		}
		fmt.Printf("installed git hooks: %s\n", strings.Join(installed, ", "))
		return nil
	case "uninstall":
		if parsed.has("--user") {
			return uninstallUserHooks(os.Stdout)
		}
		if err := githooks.Uninstall(cwd); err != nil {
			return err
		}
		fmt.Println("removed the git hooks of cxt (your own hooks are back in place)")
		return nil
	default:
		return fmt.Errorf("usage: cxt hooks install|uninstall [--user]")
	}
}

// requireRemote checks if the destination is set before push/pull.
// Fails with a warning if neither origin remote (recommended) nor CXT_REMOTE is set.
// remoteAPIBase fetches the REST base and host from origin (or CXT_REMOTE) for login/logout.
func remoteAPIBase(cwd string) (base, host string, err error) {
	observed, err := remotecfg.Observe(context.Background(), cwd)
	if err != nil {
		return "", "", err
	}
	binding, err := observed.OriginEndpoint(strings.TrimRight(strings.TrimSpace(os.Getenv("CXT_REMOTE")), "/"))
	if err != nil {
		return "", "", err
	}
	base = binding.Endpoint
	if _, err := remotecfg.CanonicalEndpoint(base); err != nil {
		return "", "", err
	}
	u, perr := url.Parse(base)
	if perr != nil || u.Host == "" || u.Hostname() == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", fmt.Errorf("origin or CXT_REMOTE server address is not a safe http(s) URL")
	}
	return base, u.Host, nil
}

func requireRemote(cwd string) error {
	if _, ok := remotecfg.Origin(cwd); ok {
		return nil
	}
	if os.Getenv("CXT_REMOTE") != "" {
		return nil
	}
	return fmt.Errorf("no origin to push/pull — first connect your repository URL:\n  cxt remote add origin https://<host>/<owner>/<repository>")
}

// Server audits identify the replica but never register it as a side effect.
func resolveLocalRepo(ctx context.Context, c *Container, cwd string) (domain.Repo, error) {
	if c == nil || c.ResolveRepo == nil {
		return domain.Repo{}, fmt.Errorf("repository resolver unavailable")
	}
	return c.ResolveRepo(ctx, cwd)
}

// resolvedRepositoryURL validates a display/legacy address against the server's
// immutable content identity before callers save or compare a connection.
func resolvedRepositoryURL(ctx context.Context, c *Container, rawURL string) (string, domain.ContentHash, error) {
	canonical, err := remotecfg.CanonicalURL(rawURL)
	if err != nil || c.ResolveConnection == nil {
		return canonical, "", err
	}
	resolved, err := c.ResolveConnection(ctx, canonical)
	if err != nil {
		return "", "", unverifiedRepository(err)
	}
	stable, err := ValidatedRepositoryURL(canonical, resolved)
	return stable, resolved.RepoID, err
}

// unverifiedRepository is the error of a server that did not say which
// repository an address is.
func unverifiedRepository(err error) error {
	return fmt.Errorf("repository identity could not be verified; remote was not saved (use cxt setup <url> or cxt login --server <server-url> first): %w", err)
}

// ValidatedRepositoryURL preserves the server/identity checks for both setup
// resolution and a frozen remote-add connection.
func ValidatedRepositoryURL(canonical string, resolved domain.RepositoryConnection) (string, error) {
	var err error
	canonical, err = remotecfg.CanonicalURL(canonical)
	if err != nil {
		return "", err
	}
	stable, err := remotecfg.CanonicalURL(resolved.RemoteURL)
	requested, _ := url.Parse(canonical)
	resolvedURL, _ := url.Parse(stable)
	// The content ID is the server's to give: it is the hash of the address
	// the repository was first connected at, which differs from this one once
	// the repository moved.
	if err != nil || resolvedURL == nil || resolvedURL.Scheme != requested.Scheme || !strings.EqualFold(resolvedURL.Host, requested.Host) || domain.ValidateContentHash(string(resolved.RepoID)) != nil || resolved.RepositoryID == "" {
		return "", fmt.Errorf("repository connection returned an invalid identity or a different server; remote was not saved")
	}
	return stable, nil
}

// runRemote is a git-like remote management command:
//
//	cxt remote [-v]                 list registered remotes
//	cxt remote add <name> <url>     add repo URL (usually origin)
//	cxt remote remove <name>        remove remote
//
// A single URL defines both the server address (scheme://host/api/v1) and RepoID (sha256(normalize(url))).
func runRemote(ctx context.Context, c *Container, cwd string, rest []string) error {
	observed, err := remotecfg.Observe(ctx, cwd)
	if err != nil {
		return err
	}
	remotes, err := observed.Remotes()
	if err != nil {
		return err
	}
	pos := positionals(rest)
	sub := firstPositional(rest)
	switch sub {
	case "set-endpoint":
		if len(pos) != 3 || c.SetRemoteEndpoint == nil {
			return fmt.Errorf("usage: cxt remote set-endpoint <name> <https-api-endpoint>")
		}
		if err := c.SetRemoteEndpoint(ctx, observed, pos[1], pos[2]); err != nil {
			return err
		}
		fmt.Println("Transport endpoint verified and saved; repository identity unchanged.")
		return nil
	case "add":
		if len(pos) != 3 {
			return fmt.Errorf("usage: cxt remote add <name> <url>  (e.g., cxt remote add origin https://cxthub.com/<owner>/<repository>)")
		}
		name, rawURL := pos[1], pos[2]
		canonicalURL, err := remotecfg.CanonicalURL(rawURL)
		if err != nil {
			return err
		}
		if existing, dup := remotes[name]; dup {
			return fmt.Errorf("remote %q is already registered as %s (change: remove then add)", name, existing)
		}
		var prepared PreparedRemoteConnection
		if c.PrepareRemoteConnection != nil {
			prepared, err = c.PrepareRemoteConnection(ctx, cwd, canonicalURL, remotes["origin"])
			if err != nil {
				return err
			}
			canonicalURL = prepared.URL
		} else {
			if name == "origin" {
				return fmt.Errorf("explicit remote connection unavailable; config unchanged")
			}
			canonicalURL, prepared.RepoID, err = resolvedRepositoryURL(ctx, c, canonicalURL)
			if err != nil {
				return err
			}
		}
		var out inbound.ConnectOutput
		var connectErr error
		if name == "origin" {
			if prepared.Connect == nil || prepared.ValidateLocal == nil {
				return fmt.Errorf("incomplete remote connection; config unchanged")
			}
			out, connectErr = prepared.Connect(ctx)
			var he *backendclient.HTTPError
			if errors.As(connectErr, &he) && (he.Code == "git_origin_mismatch" || he.Status == http.StatusConflict) {
				// The server refused this connection: nothing is saved, so
				// the next cxt setup asks again.
				return fmt.Errorf("connection rejected; remote was not saved — %w", he)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		repoID := prepared.RepoID
		if repoID == "" {
			repoID = remotecfg.RepoIDFor(canonicalURL)
		}
		if err := remotecfg.AddConnected(ctx, observed, name, canonicalURL, repoID, prepared.ValidateLocal); err != nil {
			return err
		}
		fmt.Printf("remote %q → %s (repo %s)\n", name, canonicalURL, shortHash(repoID))
		if name == "origin" {
			_ = listSetUpRepository(ctx, cwd)
			switch {
			case accountRefused(connectErr):
				fmt.Printf("⚠ The server did not register this repository for your account (%v)\n  settings saved — from here you can read what your account may read. To upload from here, fix what the server says above, then run cxt setup again.\n", connectErr)
			case connectErr != nil:
				fmt.Printf("⚠ Unable to connect to server (%v)\n  settings saved — the repository is registered the next time cxt setup runs with the server up.\n", connectErr)
			case out.Repo.RepositoryID != "":
				fmt.Printf("✓ Connected — server registration complete, bound to repository (%s). Visible on the web.\n", out.Repo.RepositoryID)
			default:
				fmt.Println("✓ Connected — server registration complete.")
				fmt.Println("⚠ Note: URL path does not match any repository (/<username>/<repository-slug>/…), so it will not be displayed in the web repository.")
			}
		}
		return nil
	case "remove", "rm":
		if len(pos) != 2 {
			return fmt.Errorf("usage: cxt remote remove <name>")
		}
		name := pos[1]
		if _, ok := remotes[name]; !ok {
			return fmt.Errorf("remote %q not found", name)
		}
		if err := remotecfg.Remove(ctx, observed, name); err != nil {
			return err
		}
		fmt.Printf("removed remote %q\n", name)
		return nil
	case "":
		if len(remotes) == 0 {
			fmt.Println("(No registered remotes — cxt remote add origin <url>)")
			return nil
		}
		verbose := flagPresent(rest, "-v")
		for name, u := range remotes {
			if verbose {
				binding, err := observed.ResolveEndpoint(u)
				if err != nil {
					return err
				}
				fmt.Printf("%s\t%s (repo %s)\n", name, u, shortHash(domain.ContentHash(binding.RepoID)))
				if binding.Version != 0 {
					fmt.Printf("  endpoint\t%s (verified repository %s)\n", binding.Endpoint, binding.RepositoryID)
				}
			} else {
				fmt.Println(name)
			}
		}
		return nil
	default:
		return fmt.Errorf("cxt remote %q: unsupported subcommand (add|remove)", sub)
	}
}

// accountRefused says whether the server was reached and answered that this
// account may not do what was asked, as opposed to a server that could not
// be reached. A refusal by something on the way to the server is none of the
// account's.
func accountRefused(err error) bool {
	var he *backendclient.HTTPError
	return errors.As(err, &he) && !he.RefusedOnTheWay() && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden)
}

// flagPresent checks if the name flag exists in args (a valueless boolean flag).
func flagPresent(args []string, name string) bool {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if args[i] == name {
			return true
		}
		_, _, inline := splitFlagValue(args[i])
		if flagConsumesValue(args[i]) && !inline {
			i++
		}
	}
	return false
}

// positionals returns all positional arguments in order, excluding flags.
func positionals(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return append(out, args[i+1:]...)
		}
		if strings.HasPrefix(args[i], "-") {
			_, _, inline := splitFlagValue(args[i])
			if flagConsumesValue(args[i]) && !inline {
				i++
			}
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// firstPositional returns the first argument that is not a flag (e.g., setup <url>).
func firstPositional(args []string) string {
	if pos := positionals(args); len(pos) > 0 {
		return pos[0]
	}
	return ""
}

var publicCommandNames = publicCommands()

// usageText is `cxt help`, rendered from commandCatalog.
var usageText = renderUsage()

func printUsage() {
	fmt.Println(usageText)
}

// shortHash returns the short notation (first 10 hex characters) of ContentHash.
func shortHash(h domain.ContentHash) string {
	hexPart := strings.TrimPrefix(string(h), "sha256:")
	if len(hexPart) > 10 {
		return hexPart[:10]
	}
	return hexPart
}

// applySettings applies server setting bundles (kind ∈ claude|agents|codex) to
// the repo root .claude/ or .agents/ directory (includes path traversal defense).
func applySettings(ctx context.Context, c *Container, cwd, repoID, kind string) (int, error) {
	bundle, err := c.Settings.PullSettings(ctx, repoID, kind)
	if err != nil {
		return 0, err
	}
	return capture.WriteSettingsDir(cwd, kind, "", bundle)
}
