package selfupdate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// inASandbox makes every new file fail with errno, as a coding agent's
// sandbox refuses writes outside the workspace: a read-only bind mount
// (EROFS), Landlock (EACCES) or seatbelt (EPERM). The folders keep their
// permissions, which allow the write.
func inASandbox(t *testing.T, errno syscall.Errno) {
	t.Helper()
	real := createTemp
	createTemp = func(dir, pattern string) (*os.File, error) {
		return nil, &os.PathError{Op: "open", Path: filepath.Join(dir, strings.Replace(pattern, "*", "1", 1)), Err: errno}
	}
	t.Cleanup(func() { createTemp = real })
}

// stateSavedAt stamps update.json as saved at the fixture's time. The file
// system stamps it with the real time, which the fixture's fixed clock does
// not follow: once the real time passes that clock, a state saved "now"
// would read as saved in the future, and so not recently.
func (f *fixture) stateSavedAt(at time.Time) {
	f.t.Helper()
	if err := os.Chtimes(filepath.Join(f.store.Dir(), stateFile), at, at); err != nil {
		f.t.Fatal(err)
	}
}

// A coding agent runs `cxt doctor` in its sandbox, while the person's own
// commands keep the update state: it was saved a minute ago. Doctor says
// that this process cannot write ~/.cxt, as something to know, and not a
// problem whose fix the agent cannot apply. This process still asks
// nothing and starts no check. Once the state is older than two days, the
// refusal is a problem again.
func TestDoctorInASandboxSaysOnlyThisProcessCannotWrite(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EROFS, syscall.EACCES, syscall.EPERM} {
		t.Run(errno.Error(), func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, nil)
			// Outside the sandbox: a check a minute ago, and the next one
			// is due early (nothing says when).
			checked := f.now
			if err := f.store.Update(ctx, false, func(st *domain.UpdateState) error {
				st.LastCheck, st.LastOutcome = checked.Format(time.RFC3339), domain.OutcomeUpToDate
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(f.store.Dir(), stateFile), checked, checked); err != nil {
				t.Fatal(err)
			}
			f.now = checked.Add(time.Minute)
			inASandbox(t, errno)
			facts := f.svc.Facts(ctx)
			if facts.WriteProblem != "" {
				t.Errorf("a refusal of this process only is a problem: %q", facts.WriteProblem)
			}
			var note *domain.SegmentFinding
			for _, finding := range domain.UpdateFindings(facts) {
				if finding.Problem {
					t.Errorf("doctor reports a problem: %+v", finding)
				}
				if finding.Code == "cxt-update-sandboxed" {
					note = &finding
				}
			}
			if note == nil || note.Fix != "" || !strings.Contains(note.What, "this process cannot write ~/.cxt (a sandbox?)") ||
				!strings.Contains(note.What, errno.Error()) || !strings.Contains(note.What, checked.UTC().Format(time.RFC3339)) {
				t.Errorf("doctor does not say that only this process cannot write: %+v", domain.UpdateFindings(facts))
			}
			if f.svc.ShouldAsk() {
				t.Error("asked in a process that cannot keep the answer")
			}
			if f.svc.CheckOverdue() {
				t.Error("a check is started where it cannot keep anything")
			}
			// Three days later nothing saved the state since: a problem again.
			f.now = checked.Add(3 * 24 * time.Hour)
			if facts := f.svc.Facts(ctx); !strings.Contains(facts.WriteProblem, errno.Error()) {
				t.Errorf("a refusal with no recent state is no problem: %+v", facts)
			}
		})
	}
}

// inASandboxToo also refuses this process writes to the program's folder,
// as the same sandbox does: access(2) fails there with errno, while the
// folder's permissions allow this user to write it.
func inASandboxToo(t *testing.T, f *fixture, errno syscall.Errno) {
	t.Helper()
	inASandbox(t, errno)
	real := access
	access = func(path string, mode uint32) error {
		if path == f.bin {
			return errno
		}
		return real(path, mode)
	}
	t.Cleanup(func() { access = real })
}

// A coding agent runs `cxt doctor` in its sandbox while a newer release
// verified outside it: it waits for its automatic install, or automatic
// updates are off. The sandbox refuses this process writes to ~/.cxt and to
// the program's folder alike. Doctor says what the person's own doctor
// says, that the release is out, as something to know, and that only this
// process cannot write; it reports no problem, and offers no install command
// that the agent could not run there. `cxt update --check` says that this
// process, not the user, cannot replace the program.
func TestDoctorInASandboxOffersNoInstallCommand(t *testing.T) {
	for _, c := range []struct {
		name    string
		consent domain.UpdateConsent
		outcome domain.UpdateOutcome
	}{
		{"waiting for its automatic install", domain.ConsentOn, domain.OutcomeWaiting},
		{"automatic updates off", domain.ConsentOff, domain.OutcomeNewerAvailable},
	} {
		for _, errno := range []syscall.Errno{syscall.EROFS, syscall.EACCES, syscall.EPERM} {
			t.Run(c.name+", "+errno.Error(), func(t *testing.T) {
				ctx := context.Background()
				f := newFixture(t, func(f *fixture) { f.autoAfterFromNowDiff = 24 * time.Hour })
				// Outside the sandbox: the answer, and the check that found
				// 9.9.9.
				if err := f.svc.SetConsent(ctx, c.consent); err != nil {
					t.Fatal(err)
				}
				f.svc.Automatic(ctx)
				f.stateSavedAt(f.now)
				if state := f.store.Load(); state.LastOutcome != c.outcome || state.Newest != "9.9.9" {
					t.Fatalf("the check outside: %+v", state)
				}
				outside := domain.UpdateFindings(f.svc.Facts(ctx))

				f.now = f.now.Add(time.Hour)
				inASandboxToo(t, f, errno)
				facts := f.svc.Facts(ctx)
				findings := domain.UpdateFindings(facts)
				available, sandboxed := false, false
				for _, finding := range findings {
					if finding.Problem {
						t.Errorf("doctor reports a problem: %+v", finding)
					}
					if strings.Contains(finding.Fix, "curl") || strings.Contains(finding.Fix, "distrib/install") {
						t.Errorf("doctor offers an install command: %+v", finding)
					}
					available = available || finding.Code == "cxt-update-available" && strings.Contains(finding.What, "cxt 9.9.9 is out")
					sandboxed = sandboxed || finding.Code == "cxt-update-sandboxed" && strings.Contains(finding.What, f.target)
				}
				if !available || !sandboxed {
					t.Errorf("doctor in the sandbox: %+v\noutside: %+v", findings, outside)
				}
				if facts.CannotInstall != "" || !strings.Contains(facts.InstallRefused, errno.Error()) || strings.Contains(facts.InstallRefused, "not writable by this user") {
					t.Errorf("why this process cannot replace the program: %q / %q", facts.CannotInstall, facts.InstallRefused)
				}
				if f.svc.ShouldAsk() || f.svc.CheckOverdue() {
					t.Error("asks, or starts a check, where nothing can be kept")
				}

				// Two days after cxt last saved its state, a refusal is no
				// longer only this process's: both are problems, and neither
				// says that the permissions do not allow the write.
				f.now = f.now.Add(3 * 24 * time.Hour)
				facts = f.svc.Facts(ctx)
				if facts.WriteProblem == "" || facts.InstallRefused != "" || !strings.Contains(facts.CannotInstall, errno.Error()) ||
					strings.Contains(facts.CannotInstall, "not writable by this user") {
					t.Errorf("an old state: %+v", facts)
				}
			})
		}
	}
}

// The state shows that cxt saved it recently also when its last check is
// old or missing: cxt saved it a minute ago for something else (here a
// notice it marked shown, as after an answer, or with automatic updates
// off, where no check runs). update.json's modification time says so. A
// refusal is a problem only when neither is recent.
func TestDoctorInASandboxReadsWhenTheStateWasSaved(t *testing.T) {
	for _, c := range []struct {
		name             string
		checked, saved   time.Duration
		neverChecked, ok bool
	}{
		{name: "checked three days ago, saved a minute ago", checked: -72 * time.Hour, saved: -time.Minute, ok: true},
		{name: "never checked, saved a minute ago", neverChecked: true, saved: -time.Minute, ok: true},
		{name: "checked and saved three days ago", checked: -72 * time.Hour, saved: -72 * time.Hour},
		{name: "never checked, saved three days ago", neverChecked: true, saved: -72 * time.Hour},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, nil)
			if err := f.store.Update(ctx, false, func(st *domain.UpdateState) error {
				st.Noticed = map[string]string{"server-asked": f.now.Add(c.saved).Format(time.RFC3339)}
				if !c.neverChecked {
					st.LastCheck, st.LastOutcome = f.now.Add(c.checked).Format(time.RFC3339), domain.OutcomeUpToDate
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			saved := f.now.Add(c.saved)
			if err := os.Chtimes(filepath.Join(f.store.Dir(), stateFile), saved, saved); err != nil {
				t.Fatal(err)
			}
			inASandbox(t, syscall.EROFS)
			facts := f.svc.Facts(ctx)
			if c.ok {
				if facts.WriteProblem != "" || facts.LastSaved != saved.UTC().Format(time.RFC3339) {
					t.Errorf("saved a minute ago: %q, last saved %q", facts.WriteProblem, facts.LastSaved)
				}
				for _, finding := range domain.UpdateFindings(facts) {
					if finding.Problem {
						t.Errorf("doctor reports a problem: %+v", finding)
					}
				}
			} else if facts.WriteProblem == "" || facts.WriteRefused != "" {
				t.Errorf("nothing recent, and no problem: %+v", facts)
			}
			if f.svc.ShouldAsk() || f.svc.CheckOverdue() {
				t.Error("asks, or starts a check, where nothing can be kept")
			}
		})
	}
}

// In the same sandbox, a program folder whose own permissions do not let
// this user write it (mode 0555; access(2) fails with EACCES, also outside
// any sandbox) is no refusal of this process only: the person's commands
// cannot replace the program either, and doctor says so, with the install
// command pinned to the verified release.
func TestInASandboxAFolderThePermissionsKeepFromWritingIsStillAProblem(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	if err := f.svc.SetConsent(ctx, domain.ConsentOff); err != nil {
		t.Fatal(err)
	}
	f.svc.Automatic(ctx)
	f.stateSavedAt(f.now)
	if err := os.Chmod(f.bin, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.bin, 0o755) })
	f.now = f.now.Add(time.Hour)
	inASandboxToo(t, f, syscall.EACCES)
	facts := f.svc.Facts(ctx)
	if facts.WriteRefused == "" || facts.InstallRefused != "" || !strings.Contains(facts.CannotInstall, "the folder "+f.bin+" is not writable by this user") {
		t.Fatalf("%+v", facts)
	}
	failing := false
	for _, finding := range domain.UpdateFindings(facts) {
		failing = failing || finding.Code == "cxt-update-failing" && finding.Problem && strings.Contains(finding.What, "cannot replace") &&
			strings.Contains(finding.Fix, "CXT_VERSION=v9.9.9")
	}
	if !failing {
		t.Errorf("doctor: %+v", domain.UpdateFindings(facts))
	}
}
