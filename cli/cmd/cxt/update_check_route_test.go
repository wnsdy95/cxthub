package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	delivcli "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/cli"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/selfupdate"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

// routeReleases counts the update check's requests, and finds the running
// version to be the newest release.
type routeReleases struct{ calls int }

func (r *routeReleases) Newest(context.Context) (domain.ReleaseVersion, bool, error) {
	r.calls++
	v, _ := domain.ParseReleaseVersion("1.0.0")
	return v, true, nil
}
func (r *routeReleases) Statement(context.Context, string, domain.ReleaseStatementFiles) ([]byte, [][]byte, error) {
	return nil, nil, nil
}
func (r *routeReleases) Archive(context.Context, string, string, io.Writer) error { return nil }
func (r *routeReleases) ModuleLatest(context.Context) (string, error)             { return "", nil }

type routeVerifier struct{}

func (routeVerifier) Verify([]byte, [][]byte) (string, error) { return "", nil }

type routeInstaller struct{}

func (routeInstaller) Inspect(context.Context, bool) domain.ProgramTarget {
	return domain.ProgramTarget{Path: "/nowhere/cxt", Platform: "linux_amd64", Problem: "a test"}
}
func (routeInstaller) Install(context.Context, domain.ProgramTarget, domain.InstallPlan) (domain.InstallReceipt, error) {
	return domain.InstallReceipt{}, nil
}
func (routeInstaller) Restore(context.Context, domain.ProgramTarget, domain.UpdateInstalled, domain.UpdatePrevious) error {
	return nil
}

// `cxt git-hook update-check`, which a command starts in the background
// where no collector runs, reaches the updater's check, and reads no
// repository on the way: no configuration, no container, no git.
func TestUpdateCheckHookReachesTheUpdaterAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cxt keeps no update state on Windows yet, so the check records nothing there (selfupdate's TestWindowsFailsClosed)")
	}
	home := t.TempDir()
	testenv.SetHome(t, home)
	cwd := t.TempDir()
	t.Chdir(cwd)
	// Every git the command ran would be this one, which notes each call.
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "git-calls")
	testenv.StandIn(t, bin, "git")
	t.Setenv("CXT_TEST_GIT_CALLS", calls)
	t.Setenv("PATH", bin)
	releases := &routeReleases{}
	no := false
	store := selfupdate.NewStore(selfupdate.StoreOptions{Home: home, SystemFile: filepath.Join(home, "no-system-switch"), Getenv: func(string) string { return "" }, Root: &no})
	running, _ := domain.ParseReleaseVersion("1.0.0")
	updater := app.NewSelfUpdateService(domain.BuildRelease, running, releases, routeVerifier{}, routeInstaller{}, store, time.Now, func() time.Duration { return 0 })
	saved := lazyUpdater
	lazyUpdater = func() *app.SelfUpdateService { return updater }
	t.Cleanup(func() { lazyUpdater = saved })

	if err := run([]string{"cxt", "git-hook", delivcli.UpdateCheckHook}); err != nil {
		t.Fatal(err)
	}
	if releases.calls != 1 {
		t.Fatalf("the updater's check was not reached: %d requests; state %+v", releases.calls, store.Load())
	}
	if state := store.Load(); state.LastOutcome != domain.OutcomeUpToDate {
		t.Fatalf("the check was not recorded: %+v", state)
	}
	if raw, err := os.ReadFile(calls); err == nil {
		t.Fatalf("the update check read the repository (git %s)", raw)
	}
	if entries, err := os.ReadDir(cwd); err != nil || len(entries) != 0 {
		t.Fatalf("the update check changed the folder: %v %v", entries, err)
	}
}
