package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	delivcli "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/cli"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/selfupdate"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// selfID is the identity of this program's file, read first thing in main:
// cxt replaces only the file that is still the program doing the update.
var selfID selfupdate.Identity

// buildVersions reads how this cxt was built: the version it prints, its
// build kind and its release version.
func buildVersions() (string, domain.BuildKind, domain.ReleaseVersion) {
	info, ok := debug.ReadBuildInfo()
	module := ""
	if ok && info != nil {
		module = info.Main.Version
	}
	kind, running := domain.BuildKindOf(version, module)
	return versionOf(version, info, ok), kind, running
}

// newSelfUpdater wires the updater of the cxt program itself. Building it
// reads nothing and asks nobody.
func newSelfUpdater() *app.SelfUpdateService {
	printed, kind, running := buildVersions()
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	store := selfupdate.NewStore(selfupdate.StoreOptions{Home: home})
	source := selfupdate.NewReleaseSource(selfupdate.SourceOptions{Version: printed, GoProxy: os.Getenv("GOPROXY")})
	verifier, err := selfupdate.NewVerifier(selfupdate.ReleaseSigners())
	if err != nil {
		// The list is built into the program; a test keeps it readable.
		verifier, _ = selfupdate.NewVerifier(nil)
	}
	installer := selfupdate.NewInstaller(selfupdate.InstallerOptions{Self: selfID, Version: running.String(), StateDir: store.Dir()})
	jitter := func() time.Duration { return rand.N(2 * time.Hour) }
	return app.NewSelfUpdateService(kind, running, source, verifier, installer, store, time.Now, jitter)
}

// lazyUpdater builds the updater the first time it is needed.
var lazyUpdater = sync.OnceValue(newSelfUpdater)

// programPath is this program's file, links resolved.
func programPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}

// hookScriptProgram is the program the Git hooks of the repository holding
// cwd run, links resolved; empty without cxt's hooks.
func hookScriptProgram(cwd string) string {
	program, found := githooks.ScriptTarget(cwd)
	if !found {
		return ""
	}
	if real, err := filepath.EvalSymlinks(program); err == nil {
		return real
	}
	return program
}

// serverCodes are the error codes the server answered this process with.
var (
	serverCodesMu sync.Mutex
	serverCodes   []string
)

// listenForServerCodes makes each refusal of the server known to the
// updater: a server that needs a newer cxt makes the next check come early.
// An agent hook never installs it.
func listenForServerCodes() {
	backendclient.SetRefusalSink(func(code string) {
		serverCodesMu.Lock()
		serverCodes = append(serverCodes, code)
		serverCodesMu.Unlock()
		if domain.UpdateSignalCodes[code] {
			lazyUpdater().NoteServerCode(code)
		}
	})
}

// afterCommand asks the update question once or prints one update notice
// after an interactive command.
func afterCommand(args []string, exitCode int) {
	// The arguments were refused: the person reads the usage first.
	if exitCode == 2 || !delivcli.InteractiveCommand(args) {
		return
	}
	serverCodesMu.Lock()
	codes := append([]string(nil), serverCodes...)
	serverCodesMu.Unlock()
	terminal := delivcli.IsTerminal(os.Stdin) && delivcli.IsTerminal(os.Stderr)
	delivcli.AfterCommand(context.Background(), args, lazyUpdater(), os.Stdin, os.Stderr, terminal, codes)
}

// askUpdateConsent is cxt setup's question, asked only in a terminal, of a
// release build, while nobody has answered.
func askUpdateConsent() {
	u := lazyUpdater()
	if delivcli.IsTerminal(os.Stdin) && delivcli.IsTerminal(os.Stderr) && u.ShouldAsk() {
		delivcli.AskUpdateConsent(context.Background(), u, os.Stdin, os.Stderr)
	}
}

// runUpdate is `cxt update`. It needs no repository and builds nothing else.
func runUpdate(args []string) error {
	uio := delivcli.UpdateIO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Terminal: delivcli.IsTerminal(os.Stdin) && delivcli.IsTerminal(os.Stderr)}
	// Only --check says which program this repository's Git hooks run.
	if slices.Contains(args[2:], "--check") {
		cwd, _ := os.Getwd()
		uio.HookScript = hookScriptProgram(cwd)
	}
	return delivcli.RunUpdate(context.Background(), lazyUpdater(), args[2:], uio)
}

// updateCheckLimit bounds the update check a command started.
const updateCheckLimit = 5 * time.Minute

// runUpdateCheck is `cxt git-hook update-check`, which a command a person ran
// starts in the background when a check is due early or none has run for two
// days: the collector's update step on its own, for computers where no
// collector runs. It never fails, and a panic ends only it; the check it
// started then counts as one that has not completed, which is said after a
// week. A panic is not noted as a crash: it can come from what GitHub
// answered, which nobody signed, and two would put the previous program back.
func runUpdateCheck() error {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "cxt update check: recovered from a panic: %v\n", r)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), updateCheckLimit)
	defer cancel()
	lazyUpdater().Automatic(ctx)
	return nil
}

// updateFacts is what doctor shows about updating cxt in the repository at
// root.
func updateFacts(ctx context.Context, root string, collector *domain.CollectorState) *domain.UpdateFacts {
	facts := lazyUpdater().Facts(ctx)
	if collector != nil && collector.LastRun != nil {
		facts.LastCollectorPath = collector.LastRun.Path
	}
	facts.HookScriptPath = hookScriptProgram(root)
	return &facts
}
