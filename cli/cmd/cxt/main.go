// main.go builds the adapters and services of cxt and hands the arguments to
// the agent hook handler or to the command driver; it is the only place that
// wires them together. The command documentation is in doc.go, which is
// generated from the command catalog of internal/adapters/delivery/cli.

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	delivcli "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/cli"
	delivhook "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/hook"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/selfupdate"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// doc.go and the Commands section of the CLI repository's README are rendered
// from the command catalog; this rewrites both.
//go:generate go test . -run TestDocsUpToDate -fixdocs

// version is injected by goreleaser as an ldflag during release builds (-X main.version=X.Y.Z).
var version = "dev"

// versionOf is the version cxt prints: the one a release build set, else the
// module version that go install or go build recorded (a tag or a
// pseudo-version), else "dev".
func versionOf(ldflag string, info *debug.BuildInfo, ok bool) string {
	if ldflag != "dev" || !ok || info == nil || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return ldflag
	}
	return info.Main.Version
}

func main() {
	selfID = selfupdate.SelfIdentity()
	printed, _, _ := buildVersions()
	backendclient.SetClientVersion(printed)
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		os.Exit(runHookEntry(os.Args))
	}
	// The Git hooks only wake the collector and ask the server nothing; the
	// collector and every command a person runs hear the server's refusals.
	if len(os.Args) < 3 || os.Args[1] != "git-hook" || os.Args[2] == "segment-collect" || os.Args[2] == "adopt" {
		listenForServerCodes()
	}
	code := 0
	if err := run(os.Args); err != nil {
		code = delivcli.WriteCommandFailure(os.Stderr, os.Args, err)
	}
	afterCommand(os.Args, code)
	os.Exit(code)
}

// hookEntry is what `cxt hook` runs; a test replaces it.
var hookEntry = runHook

// runHookEntry is the agent hook's entry point, and it always exits 0:
// Claude Code reads exit 2 from a prompt hook as "block this prompt" and from
// a Stop hook as "do not stop". A usage error, a failure and a panic are one
// line on standard error; standard output carries only what the hook gives
// the session. A panic is also noted in ~/.cxt/update/crashes.
func runHookEntry(args []string) (code int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "cxt hook: recovered from a panic: %s\n", oneLine(fmt.Sprint(r)))
			lazyUpdater().NoteCrash("hook")
		}
		code = 0
	}()
	if err := hookEntry(args); err != nil {
		fmt.Fprintf(os.Stderr, "cxt hook: %s\n", oneLine(err.Error()))
	}
	return 0
}

// runHook handles `cxt hook --provider P --event E`. It builds no updater
// and opens no update file.
func runHook(args []string) error {
	if handled, err := delivcli.PreflightArgs(args); handled || err != nil {
		return err
	}
	ctr := buildContainer(loadConfig())
	provider, event, user := parseHookFlags(args[2:])
	if user {
		ctr.hookHandler.FromUserSettings()
	}
	return ctr.hookHandler.Run(provider, event)
}

// oneLine is the first line of a message.
func oneLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// run parses arguments and branches to the appropriate entry point.
func run(args []string) error {
	// A session command is the same at the top level and under `segments`.
	args = delivcli.CanonicalArgs(args)
	// Help and usage errors must return before adapter construction.
	if handled, err := delivcli.PreflightArgs(args); handled || err != nil {
		return err
	}
	if args[1] == "version" || args[1] == "--version" {
		info, ok := debug.ReadBuildInfo()
		fmt.Println("cxt", versionOf(version, info, ok))
		return nil
	}
	if args[1] == "update" {
		// Updating cxt itself needs no repository and no other adapter.
		return runUpdate(args)
	}
	if len(args) == 3 && args[1] == "git-hook" && args[2] == delivcli.UpdateCheckHook {
		// The update check a command started in the background, likewise.
		return runUpdateCheck()
	}
	// A .cxt that Git tracks came with the clone: cxt counts the folder as
	// not set up and sends no token to the server it names. Say so once.
	if args[1] != "git-hook" && args[1] != "setup" {
		if cwd, err := os.Getwd(); err == nil {
			if state := gitctx.InspectContextRoot(context.Background(), cwd); state.Tracked != "" {
				fmt.Fprintln(os.Stderr, delivcli.TrackedCxtWarning(state.Tracked))
			}
		}
	}
	if args[1] == "segments" {
		// Reading session records needs no store or provider adapter, so this
		// path builds neither. The report itself cannot write on this
		// computer; push adds the repository's server, writes branch IDs into
		// Git's own branch configuration and keeps a copy of what it sent
		// under .cxt/sessions.
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		positionals := segmentPositionals(args[2:])
		asJSON := slices.Contains(args[2:], "--json")
		sub := ""
		if len(positionals) > 0 {
			sub = positionals[0]
		}
		switch sub {
		case "push":
			// The same readers plus the repository's server: still no local store.
			uploader, err := newSegmentUploader(loadConfig(), "", false)
			if err != nil {
				return err
			}
			if slices.Contains(args[2:], "--usage") {
				// Only the token counts of sessions already on the server.
				return delivcli.RunSegmentsPushUsage(ctx, uploader, cwd, positionals[1:], asJSON, os.Stdout)
			}
			if slices.Contains(args[2:], "--drop-missing") {
				// One named session, replacing the server's report even
				// though it holds records this computer no longer has.
				return delivcli.RunSegmentsPushDroppingMissing(ctx, uploader, cwd, positionals[1:], asJSON, os.Stdout)
			}
			return delivcli.RunSegmentsPush(ctx, uploader, cwd, positionals[1:], asJSON, os.Stdout)
		case "log":
			// What .cxt keeps is read from this computer alone.
			return delivcli.RunSegmentsLog(ctx, newSegmentCare(), cwd, positionals[1:], asJSON, os.Stdout)
		case "fork":
			return delivcli.RunSegmentsFork(ctx, newSessionFork(loadConfig()), cwd, positionals[1:], segmentFlagValue(args[2:], "--at"), segmentFlagValue(args[2:], "--branch"),
				segmentFlagValue(args[2:], "--to"), asJSON, os.Stdout)
		case "resend":
			// The copy under .cxt is read, and nothing of the tools' records.
			uploader, err := newSegmentUploader(loadConfig(), "", false)
			if err != nil {
				return err
			}
			return delivcli.RunSegmentsResend(ctx, uploader, cwd, positionals[1:], slices.Contains(args[2:], "--drop-missing"), asJSON, os.Stdout)
		case "remove", "allow", "doctor", "refresh", "archive", "unarchive":
			care, err := newSegmentCareWithServer(loadConfig())
			if err != nil {
				return err
			}
			switch sub {
			case "remove":
				return delivcli.RunSegmentsRemove(ctx, care, cwd, positionals[1:], slices.Contains(args[2:], "--yes"), asJSON, os.Stdout)
			case "allow":
				return delivcli.RunSegmentsAllow(ctx, care, cwd, positionals[1:], asJSON, os.Stdout)
			case "doctor":
				return delivcli.RunSegmentsDoctor(ctx, care, cwd, asJSON, os.Stdout)
			case "refresh":
				return delivcli.RunSegmentsRefresh(ctx, care, cwd, os.Stdout)
			}
			return delivcli.RunSegmentsArchive(ctx, care, cwd, positionals[1:], sub == "archive", os.Stdout)
		}
		reporter, err := newSegmentReporter("")
		if err != nil {
			return err
		}
		return delivcli.RunSegments(ctx, reporter, cwd, asJSON, os.Stdout)
	}
	suspected, suspectedJSON, suspectedTimings := false, false, false
	if args[1] == "secrets" {
		suspected, suspectedJSON, suspectedTimings = delivcli.SuspectedCountArgs(args[2:])
	}
	if suspected {
		// The count of suspected secrets reads what `cxt segments` reads and
		// the conversations, and builds no store, server client or cache.
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		// --timings prints how long each step took to stderr: step names,
		// durations and counts only.
		var timings *delivcli.SuspectedTimings
		var timed func(string, time.Duration, int)
		if suspectedTimings {
			timings = delivcli.NewSuspectedTimings()
			timed = timings.Add
		}
		// The count is a short run that reads much and keeps little, so
		// memory is collected less often than usual.
		debug.SetGCPercent(400)
		counter, err := newSuspectedCounter(timed)
		if err != nil {
			return err
		}
		err = delivcli.RunSecretsSuspectedCount(ctx, counter, cwd, suspectedJSON, os.Stdout)
		if timings != nil {
			timings.Write(os.Stderr)
		}
		return err
	}
	// Process-level configuration resolves the shared repo root and environment
	// overrides. Persisted remotes and authentication are loaded lazily by their
	// adapters in buildContainer.
	cfg := loadConfig()

	// Every adapter and service is created and wired here.
	ctr := buildContainer(cfg)
	if args[1] == "hook" {
		// Hook safety contract: a failure must not block an agent session —
		// errors are only reported to stderr and the exit status is always 0.
		provider, event, user := parseHookFlags(args[2:])
		if user {
			ctr.hookHandler.FromUserSettings()
		}
		if err := ctr.hookHandler.Run(provider, event); err != nil {
			fmt.Fprintf(os.Stderr, "cxt hook: %v\n", err)
		}
		return nil
	}
	return ctr.cliHandler.Run(ctr.clictr, args)
}

// config contains process-level execution settings for the cxt client.
type config struct {
	// RepoRoot is the shared context root. Linked app worktrees resolve to the
	// primary working tree while their original cwd remains available to Git and
	// provider session discovery.
	RepoRoot string
	// RemoteEndpoint is the REST base URL of the central server (e.g., https://cxthub.example.com/api/v1).
	RemoteEndpoint string
	// RemoteToken is the team bearer token (Authorization: Bearer cxt_team_<opaque>).
	RemoteToken string
}

// loadConfig loads the configuration.
// Remote (team server) connection is injected via environment variables:
//
//	CXT_REMOTE    Central server REST base (e.g., http://127.0.0.1:8080/api/v1)
//	CXT_TOKEN     Team bearer token (e.g., cxt_team_<opaque>)
func loadConfig() config {
	cwd, _ := os.Getwd()
	return configAt(cwd)
}

// configAt is the configuration of a cxt run in cwd.
func configAt(cwd string) config {
	// .cxt is repository-wide. Desktop agents commonly create linked worktrees,
	// whose --show-toplevel differs even though --git-common-dir is shared.
	// If not a git repository, cwd is maintained (CurrentRepo later fails).
	repoRoot := cwd
	if roots, err := gitctx.ResolveRepositoryRoots(context.Background(), cwd); err == nil {
		repoRoot = roots.SharedRoot
	}
	return config{
		RepoRoot:       repoRoot,
		RemoteEndpoint: os.Getenv("CXT_REMOTE"),
		RemoteToken:    os.Getenv("CXT_TOKEN"),
	}
}

// container is the bundle of all services and handlers that buildContainer creates.
type container struct {
	hookHandler *delivhook.Handler
	cliHandler  struct {
		Run func(*delivcli.Container, []string) error
	}
	clictr *delivcli.Container
}

// buildRepositoryAdapters constructs passive repository readers and a lazy client.
// No registration or provider initialization occurs here.
func buildRepositoryAdapters(cfg config) (*storage.FileStore, *backendclient.BackendClient, outbound.GitContext) {
	// Local store: repo root .cxt/ (client-only).
	store := storage.NewFileStore(cfg.RepoRoot)
	remote := backendclient.NewResolvedBackendClient(func() (string, string, error) { return configuredTransport(cfg) }).WithOrigin(configuredOrigin(cfg)).WithUploadToken(uploadTokenFor(cfg))
	return store, remote, remotecfg.Wrap(cfg.RepoRoot, gitctx.NewGitContextAdapter())
}

// injectScrubOptions gives capture the repository's masking policy. Capture
// cannot read remotecfg itself without an import cycle, so every composition
// that produces masked content injects the loader here.
func injectScrubOptions() {
	capture.LoadScrubOptions = func(repoRoot string) capture.ScrubOptions {
		set := remotecfg.Masking(repoRoot)
		return capture.ScrubOptions{
			Redact: set.SecretsRedact,
			MinLen: set.SecretsMinLen,
			Tier:   capture.ScrubTier(set.SecretsScrub),
			// What is read and masked is uploaded, so a message from another
			// Claude session keeps its words unless the repository says not to.
			PeerStubs: !set.SegmentsPeerMessages,
			// A conversation is uploaded with its paths relative to the
			// repository's checkouts and under ~, unless the repository
			// keeps them as the tools wrote them.
			KeepLocalPaths: !set.SegmentsHidePaths,
			// Text that looks like a secret is masked until the person says
			// what it is, where the repository asks for it.
			Suspected: set.SecretsSuspected,
		}
	}
	capture.LoadLocalPaths = localPaths
	if capture.SuspectedStrings == nil {
		capture.SuspectedStrings = capture.NewSuspectedFiles()
	}
}

// knownLocalPaths keeps, for the run of this process, the checkout roots
// found for each repository folder: one run scrubs many parts of many
// sessions of the same repository.
var knownLocalPaths sync.Map // repository folder -> []string

// localPaths names the checkouts of the repository at repoRoot, as Git lists
// them with repoRoot itself, and the home folder of this computer's person.
func localPaths(repoRoot string) ([]string, string) {
	home, _ := os.UserHomeDir()
	if repoRoot == "" {
		return nil, home
	}
	if roots, ok := knownLocalPaths.Load(repoRoot); ok {
		return roots.([]string), home
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	roots := append([]string{filepath.Clean(repoRoot)}, gitctx.WorktreeRoots(ctx, repoRoot)...)
	knownLocalPaths.Store(repoRoot, roots)
	return roots, home
}

// branchSummaries is the service that tells a session what the newest commits
// of its branch did, from Git and the repository's server.
func branchSummaries(remote *backendclient.BackendClient, gitCtx outbound.GitContext) inbound.BranchSummaries {
	return app.NewBranchSummaryService(gitCtx.CurrentRepo, gitctx.NewBranchPlace(), remote, gitctx.NewBranchSummaryGiven()).
		WithConnection(func(ctx context.Context, cwd string) (string, bool) {
			root, enabled := gitctx.ContextRoot(ctx, cwd)
			if !enabled {
				return "", false
			}
			origin, connected := remotecfg.Origin(root)
			return remotecfg.RepositoryPath(origin), connected || os.Getenv("CXT_REMOTE") != ""
		})
}

// hookRepositorySetUp says whether a listed repository is still set up, and
// still connected to the origin it was listed with.
func hookRepositorySetUp(ctx context.Context) func(agenthooks.Repository) bool {
	return func(repo agenthooks.Repository) bool {
		state := gitctx.InspectContextRoot(ctx, repo.Path)
		if !state.GitRepository || !state.Initialized {
			return false
		}
		origin, _ := remotecfg.Origin(state.Root)
		return origin == repo.Origin
	}
}

// hookRepositoryListed says whether the set-up repository holding cwd is
// listed with the origin it is connected to: a hook that runs in every
// folder acts only there.
func hookRepositoryListed(ctx context.Context, cwd string) bool {
	state := gitctx.InspectContextRoot(ctx, cwd)
	if !state.GitRepository || !state.Initialized {
		return false
	}
	origin, _ := remotecfg.Origin(state.Root)
	return agenthooks.Listed(origin, state.Root, state.WorktreeRoot)
}

// claudeProjectHook says whether Claude Code also runs the cxt entry of
// the project it started in for the event. CLAUDE_PROJECT_DIR names that
// folder in a hook Claude Code runs.
func claudeProjectHook(provider, event string) bool {
	return provider == string(domain.ProviderClaude) && agenthooks.ProjectHas(os.Getenv("CLAUDE_PROJECT_DIR"), event)
}

// buildContainer creates all adapters/services and injects dependencies.
func buildContainer(cfg config) container {
	store, remote, gitCtx := buildRepositoryAdapters(cfg)
	injectScrubOptions()

	// --- use-case services (inbound implementation, outbound injection) ---
	initSvc := app.NewInitRepoService(gitCtx, gitctx.NewSetupMarker())
	connectSvc := app.NewRepositoryConnectService(remote, gitCtx)

	// --- driving adapters (delivery; client-specific: hook/cli) ---
	hookHdl := delivhook.NewHandler().WithSegmentCollector(delivcli.SpawnSegmentCollector)
	// A Git checkout where cxt is not set up is connected when its Git
	// origin belongs to exactly one CXTHub repository (adopt.go).
	hookHdl.WithAdopt(delivcli.SpawnAdopt, delivcli.TakeAdoptNotice)
	// A session is given the most recent summary along its branch, read from
	// the server and from Git as they are when a hook wakes cxt.
	hookHdl.WithBranchSummaries(branchSummaries(remote, gitCtx))
	// A hook in a folder above set-up repositories acts for them; the
	// summary of one of them is read through that repository's server.
	hookHdl.WithRepositories(func(ctx context.Context, cwd string) ([]string, string) {
		return agenthooks.Targets(ctx, cwd, agenthooks.MaxHookRepositories, hookRepositorySetUp(ctx))
	}, agenthooks.OthersUnder, hookRepositoryListed, func(repo string) inbound.BranchSummaries {
		_, remote, gitCtx := buildRepositoryAdapters(configAt(repo))
		return branchSummaries(remote, gitCtx)
	})
	// Claude Code runs the user-level and the project's entry together;
	// one of them acts.
	// Each run of a tool's hook is noted, for cxt doctor.
	hookHdl.WithOnce(agenthooks.Claim, claudeProjectHook, agenthooks.NoteRun)
	hookHdl.WithLines(suspectedHookLine, uploadsFailingHookLine)
	printed, _, _ := buildVersions()
	clictr := &delivcli.Container{
		Version:           printed,
		DeviceLoginClient: deviceLoginClient,
		OpenLoginBrowser:  openDeviceLoginBrowser,
		SetRemoteEndpoint: setRemoteEndpoint(cfg),
		ResolveRepo:       gitCtx.CurrentRepo,
		WithSecretsLock: func(ctx context.Context, cwd string, work func() error) error {
			return storage.NewFileStore(cwd).WithSecretsLock(ctx, work)
		},
		PrepareRemoteConnection: prepareRemoteConnection(cfg),
		ResolveConnection: func(ctx context.Context, raw string) (domain.RepositoryConnection, error) {
			observed, err := remotecfg.Observe(ctx, cfg.RepoRoot)
			if err != nil {
				return domain.RepositoryConnection{}, err
			}
			remotes, err := observed.Remotes()
			if err != nil {
				return domain.RepositoryConnection{}, err
			}
			binding, err := observed.ResolveEndpoint(raw)
			if err != nil {
				return domain.RepositoryConnection{}, err
			}
			base := binding.Endpoint
			token := tokenForObservedDestination(cfg, base, remotes["origin"])
			client := backendclient.NewBackendClient(func() string { return base }, func() string { return token }).WithUploadToken(uploadTokenFor(cfg))
			return resolveEndpointConnection(ctx, client, binding)
		},
		Init:            initSvc,
		Connection:      connectSvc,
		Settings:        remote,
		GitHub:          remote,
		SettingsObjects: store,
	}
	// The session report collector a hook wakes. A hook is never what it
	// reads: it reads what the tools and Git recorded, whatever woke it.
	if collector, files, err := newSegmentCollector(cfg); err == nil {
		clictr.SegmentCare = newSegmentCare()
		clictr.SegmentCollector = collector
		clictr.WithSegmentCollectorLock = files.WithCollectorLock
		clictr.SegmentCollectorState = files.LoadCollectorState
		clictr.WakeSegmentCollector = delivcli.SpawnSegmentCollector
		clictr.WakeSegmentCollectorAfterPush = delivcli.SpawnWakeAfterPush
		clictr.NoteSegmentCollectorPush = files.MarkPush
		clictr.TakeSegmentCollectorPush = files.TakePush
		// The collector's last step updates cxt itself, once a day.
		clictr.AutoUpdate = func(ctx context.Context) bool { return lazyUpdater().Automatic(ctx) }
		clictr.NoteCrash = func(any) { lazyUpdater().NoteCrash("collector") }
	}
	clictr.AskUpdateConsent = askUpdateConsent
	clictr.SuspectedSetting = suspectedSetting()
	if questions, err := newSuspectedQuestions(); err == nil {
		clictr.Suspected = questions
	}

	return container{
		hookHandler: hookHdl,
		cliHandler: struct {
			Run func(*delivcli.Container, []string) error
		}{Run: delivcli.Run},
		clictr: clictr,
	}
}

// parseHookFlags extracts the --provider / --event values after PreflightArgs
// has validated the hook invocation.
func parseHookFlags(args []string) (domain.ProviderKind, string, bool) {
	var provider domain.ProviderKind
	var event string
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "--provider":
			provider = args[i+1]
		case "--event":
			event = args[i+1]
		}
	}
	// The user-level Claude Code entry carries @user on its event: an older
	// cxt takes such an event as one it does not know, and exits 0.
	event, user := agenthooks.ParseEvent(event)
	return provider, event, user
}
