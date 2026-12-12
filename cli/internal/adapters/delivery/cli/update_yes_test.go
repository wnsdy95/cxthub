package cli

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/selfupdate"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// yesReleases, yesVerifier and yesInstaller stand in for GitHub and the
// program's file; the check itself is never made here.
type yesReleases struct{}

func (yesReleases) Newest(context.Context) (domain.ReleaseVersion, bool, error) {
	v, _ := domain.ParseReleaseVersion("1.0.0")
	return v, true, nil
}
func (yesReleases) Statement(context.Context, string, domain.ReleaseStatementFiles) ([]byte, [][]byte, error) {
	return nil, nil, nil
}
func (yesReleases) Archive(context.Context, string, string, io.Writer) error    { return nil }
func (yesReleases) ModuleLatest(context.Context) (string, error)                { return "", nil }

type yesVerifier struct{}

func (yesVerifier) Verify([]byte, [][]byte) (string, error) { return "", nil }

type yesInstaller struct{}

func (yesInstaller) Inspect(context.Context, bool) domain.ProgramTarget {
	return domain.ProgramTarget{Path: "/nowhere/cxt", Platform: "linux_amd64"}
}
func (yesInstaller) Install(context.Context, domain.ProgramTarget, domain.InstallPlan) (domain.InstallReceipt, error) {
	return domain.InstallReceipt{}, nil
}
func (yesInstaller) Restore(context.Context, domain.ProgramTarget, domain.UpdateInstalled, domain.UpdatePrevious) error {
	return nil
}

// Where no collector runs, a yes to the question starts the check at the
// end of the command where it was given, as docs/CLI.md says, and not only
// at the next command; after `cxt update auto on`, or a yes to the install
// script's question (`cxt update auto ask`), which print nothing about
// updates after themselves, the next command starts it. The service and the
// store are the program's; only the start of the background check is
// counted instead of made.
func TestAYesStartsTheCheckAtTheEndOfThatCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cxt keeps no update state on Windows yet (selfupdate's TestWindowsFailsClosed)")
	}
	ctx := context.Background()
	now := time.Now()
	// The service of a release build that looked an hour ago, before
	// anybody answered: no check is due for a day.
	service := func(t *testing.T) *app.SelfUpdateService {
		home := t.TempDir()
		no := false
		store := selfupdate.NewStore(selfupdate.StoreOptions{Home: home, SystemFile: filepath.Join(home, "no-system-switch"), Getenv: func(string) string { return "" }, Root: &no})
		if err := store.Update(ctx, false, func(s *domain.UpdateState) error {
			*s = domain.UpdateState{Version: domain.UpdateStateVersion, LastCheck: now.Add(-time.Hour).Format(time.RFC3339),
				NextCheck: now.Add(23 * time.Hour).Format(time.RFC3339), LastOutcome: domain.OutcomeUpToDate, Newest: "1.0.0"}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		running, _ := domain.ParseReleaseVersion("1.0.0")
		return app.NewSelfUpdateService(domain.BuildRelease, running, yesReleases{}, yesVerifier{}, yesInstaller{}, store,
			func() time.Time { return now }, func() time.Duration { return 0 })
	}
	started := 0
	saved := startUpdateCheck
	startUpdateCheck = func() { started++ }
	t.Cleanup(func() { startUpdateCheck = saved })

	var out bytes.Buffer
	asked := service(t)
	AfterCommand(ctx, []string{"cxt", "log"}, asked, strings.NewReader("n\n"), &out, true, nil)
	if !strings.Contains(out.String(), domain.ConsentQuestion) || started != 0 {
		t.Fatalf("a no: started %d, printed %q", started, out.String())
	}
	out.Reset()
	yes := service(t)
	AfterCommand(ctx, []string{"cxt", "log"}, yes, strings.NewReader("y\n"), &out, true, nil)
	if !strings.Contains(out.String(), domain.ConsentQuestion) || started != 1 {
		t.Fatalf("a yes: %d checks started by the command where it was given, printed %q", started, out.String())
	}

	for name, args := range map[string][]string{"cxt update auto on": {"auto", "on"}, "the install script's question": {"auto", "ask"}} {
		started = 0
		u := service(t)
		uio := UpdateIO{In: strings.NewReader("y\n"), Out: &out, Err: &out, Terminal: true}
		if err := RunUpdate(ctx, u, args, uio); err != nil {
			t.Fatal(err)
		}
		if consent, _ := u.Consent(); consent != domain.ConsentOn {
			t.Fatalf("%s: consent %q", name, consent)
		}
		AfterCommand(ctx, append([]string{"cxt", "update"}, args...), u, strings.NewReader(""), &out, true, nil)
		if started != 0 {
			t.Fatalf("%s: started by that command", name)
		}
		AfterCommand(ctx, []string{"cxt", "log"}, u, strings.NewReader(""), &out, true, nil)
		if started != 1 {
			t.Fatalf("%s: %d checks started by the next command", name, started)
		}
	}
}
