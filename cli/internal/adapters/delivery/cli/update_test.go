package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// setUpCollectorRepo is a repository where cxt was set up and a server is
// configured, so that the collector runs its loop.
func setUpCollectorRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("CXT_REMOTE", "https://synthetic.invalid/api/v1")
	cwd := t.TempDir()
	activationTestGit(t, cwd, "init", "-b", "main")
	if err := os.MkdirAll(filepath.Join(cwd, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".cxt", "HEAD"), []byte("cxt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return cwd
}

// The update step runs after the collector's loop, also after a panic in
// it, once the repository's lock is free; the panic is recorded.
func TestCollectorUpdatesAfterPanic(t *testing.T) {
	cwd := setUpCollectorRepo(t)
	locked, updates, crashes, wakes := false, 0, 0, 0
	c := &Container{
		SegmentCollector: segmentCollectorFunc(func(context.Context, string) (domain.SegmentPushResult, error) {
			panic("synthetic collector panic")
		}),
		WithSegmentCollectorLock: func(_ context.Context, _ string, use func(another func() bool) error) (bool, error) {
			locked = true
			defer func() { locked = false }()
			return true, use(func() bool { return false })
		},
		AutoUpdate: func(context.Context) bool {
			updates++
			if locked {
				t.Error("the update step ran inside the repository's lock")
			}
			return true
		},
		NoteCrash:            func(r any) { crashes++ },
		WakeSegmentCollector: func(string) { wakes++ },
	}
	if err := runSegmentCollector(context.Background(), c, cwd); err != nil {
		t.Fatal(err)
	}
	if updates != 1 || crashes != 1 || wakes != 1 || locked {
		t.Fatalf("updates=%d crashes=%d wakes=%d locked=%v", updates, crashes, wakes, locked)
	}
	// A normal run updates too; nothing installed wakes nothing.
	c.SegmentCollector = segmentCollectorFunc(func(context.Context, string) (domain.SegmentPushResult, error) {
		return domain.SegmentPushResult{}, nil
	})
	c.AutoUpdate = func(context.Context) bool { updates++; return false }
	if err := runSegmentCollector(context.Background(), c, cwd); err != nil || updates != 2 || wakes != 1 || crashes != 1 {
		t.Fatalf("updates=%d crashes=%d wakes=%d", updates, crashes, wakes)
	}
	// A panic in the update step ends only that step.
	c.AutoUpdate = func(context.Context) bool { panic("synthetic update panic") }
	if err := runSegmentCollector(context.Background(), c, cwd); err != nil {
		t.Fatal(err)
	}
}

// A wake that only left a request for the collector already running, and a
// folder where the collector does not run, never update.
func TestCollectorUpdatesOnlyAfterItsOwnLoop(t *testing.T) {
	cwd := setUpCollectorRepo(t)
	updates := 0
	c := &Container{
		SegmentCollector: segmentCollectorFunc(func(context.Context, string) (domain.SegmentPushResult, error) {
			return domain.SegmentPushResult{}, nil
		}),
		// Another collector holds the lock: this one leaves a request.
		WithSegmentCollectorLock: func(context.Context, string, func(func() bool) error) (bool, error) { return false, nil },
		AutoUpdate:               func(context.Context) bool { updates++; return false },
	}
	if err := runSegmentCollector(context.Background(), c, cwd); err != nil || updates != 0 {
		t.Fatalf("updates=%d err=%v", updates, err)
	}
	c.WithSegmentCollectorLock = func(_ context.Context, _ string, use func(func() bool) error) (bool, error) {
		return true, use(func() bool { return false })
	}
	if err := runSegmentCollector(context.Background(), c, t.TempDir()); err != nil || updates != 0 {
		t.Fatalf("a folder outside Git: updates=%d", updates)
	}
	// The wakes of the Git hooks never update.
	if err := runGitHook(context.Background(), c, cwd, []string{"wake", "post-commit", "1"}); err != nil || updates != 0 {
		t.Fatalf("a wake updated: %d %v", updates, err)
	}
}

func TestSegmentCollectorSkipsTheBackoffOnceForANewerRelease(t *testing.T) {
	now := time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC)
	failed := func(version string) domain.CollectorState {
		return domain.CollectorState{LastRun: &domain.CollectorRun{At: now.Add(-10 * time.Second).Format(time.RFC3339Nano), Error: "synthetic", Version: version}}
	}
	backoff := 10*time.Minute - 10*time.Second
	for name, c := range map[string]struct {
		state   domain.CollectorState
		running string
		want    time.Duration
	}{
		"a run of a release before versions were kept": {failed(""), "0.3.2", 0},
		"a run of an older release":                    {failed("0.3.1"), "0.3.2", 0},
		"a run of the same release":                    {failed("0.3.2"), "0.3.2", backoff},
		"a run of a newer release":                     {failed("0.3.3"), "0.3.2", backoff},
		"a development build":                          {failed("0.3.1"), "dev", backoff},
		"a run of a development build":                 {failed("v0.0.0-2026"), "0.3.2", backoff},
	} {
		if got := segmentCollectorWait(c.state, now, c.running); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// fakeUpdater is the updater as the commands see it.
type fakeUpdater struct {
	kind       domain.BuildKind
	consent    domain.UpdateConsent
	damaged    bool
	report     domain.UpdateReport
	err        error
	notice     string
	notices    int
	consentSet []domain.UpdateConsent
	facts      domain.UpdateFacts
	// root stands for every reason the question is not worth asking.
	root bool
	// overdue is what CheckOverdue says.
	overdue bool
}

func (f *fakeUpdater) Kind() domain.BuildKind                             { return f.kind }
func (f *fakeUpdater) Running() string                                    { return "0.3.2" }
func (f *fakeUpdater) Facts(context.Context) domain.UpdateFacts           { return f.facts }
func (f *fakeUpdater) Check(context.Context) (domain.UpdateReport, error) { return f.report, f.err }
func (f *fakeUpdater) Install(context.Context) (domain.UpdateReport, error) {
	return f.report, f.err
}
func (f *fakeUpdater) Undo(context.Context) (domain.UpdateReport, error) { return f.report, f.err }
func (f *fakeUpdater) Consent() (domain.UpdateConsent, bool)             { return f.consent, f.damaged }
func (f *fakeUpdater) SetConsent(_ context.Context, c domain.UpdateConsent) error {
	f.consent, f.damaged = c, false
	f.consentSet = append(f.consentSet, c)
	return nil
}
func (f *fakeUpdater) ShouldAsk() bool {
	return f.kind == domain.BuildRelease && f.consent == domain.ConsentUnanswered && !f.damaged && !f.root
}
func (f *fakeUpdater) Automatic(context.Context) bool { return false }
func (f *fakeUpdater) CheckOverdue() bool             { return f.overdue }
func (f *fakeUpdater) Notice(context.Context) string {
	f.notices++
	return f.notice
}
func (f *fakeUpdater) NoteCrash(string)      {}
func (f *fakeUpdater) NoteServerCode(string) {}

func runUpdateWith(t *testing.T, u *fakeUpdater, args []string, in string, terminal bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := RunUpdate(context.Background(), u, args, UpdateIO{In: strings.NewReader(in), Out: &out, Terminal: terminal})
	return out.String(), err
}

func TestUpdateCommandOutputs(t *testing.T) {
	installed := &fakeUpdater{kind: domain.BuildRelease, report: domain.UpdateReport{Outcome: domain.OutcomeInstalled, Running: "0.3.2", Newest: "0.3.3",
		Path: "/home/u/.local/bin/cxt", Fingerprint: "SHA256:abc"}}
	out, err := runUpdateWith(t, installed, nil, "", false)
	for _, want := range []string{"Installed cxt 0.3.3 over 0.3.2 at /home/u/.local/bin/cxt", "key SHA256:abc", "cxt update --undo", "releases/tag/v0.3.3"} {
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("installed: %q lacks %q (%v)", out, want, err)
		}
	}
	upToDate := &fakeUpdater{kind: domain.BuildRelease, report: domain.UpdateReport{Outcome: domain.OutcomeUpToDate, Running: "0.3.2"}}
	if out, err := runUpdateWith(t, upToDate, nil, "", false); err != nil || out != "cxt 0.3.2 is the newest release and is installed.\n" {
		t.Errorf("up to date: %q %v", out, err)
	}
	program := strings.Repeat("ab", 32)
	for name, c := range map[string]struct {
		failure *domain.UpdateFailure
		want    []string
		// lacks is what the message must not say; sha is the verified
		// statement's program sha256.
		lacks []string
		sha   string
	}{
		"temporary": {domain.UpdateFailed(domain.OutcomeTemporary, "looking for the newest release", "dial tcp: timeout"), []string{"could not reach", "Nothing was changed"}, nil, ""},
		"unsigned": {domain.UpdateFailed(domain.OutcomeUnsigned, "release statement", "release v0.3.3 has no signed release statement"),
			[]string{"did not install 0.3.3", "not signed by a cxt release key (it has no signed release statement)", "Nothing was changed",
				"Do not run the install script for it", "SECURITY.md"}, []string{"distrib/install", "curl"}, ""},
		"unknown signer": {domain.UpdateFailed(domain.OutcomeUnknownSigner, "statement signature", "signed by SHA256:xyz, a key this cxt does not trust"),
			[]string{"did not install 0.3.3", "not signed by a cxt release key", "SHA256:xyz", "Nothing was changed", "Do not run the install script for it", "SECURITY.md"},
			[]string{"distrib/install", "curl", "key change"}, program},
		"verification": {domain.UpdateFailed(domain.OutcomeVerification, "archive checksum", "differs"),
			[]string{"did not pass cxt's checks", "archive checksum", "Nothing was changed", "SECURITY.md"}, []string{"distrib/install", "curl"}, program},
		"does not start": {domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "killed, on macOS 12.7"), []string{"does not start on this computer", "macOS 12.7", "Nothing was changed"}, nil, ""},
		"cannot install": {domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "/usr/local/bin/cxt belongs to another user"),
			[]string{"cannot replace", "Nothing was changed", "Install v0.3.3", "| CXT_VERSION=v0.3.3 CXT_SHA256=" + program + " sh"}, []string{domain.InstallScriptLine}, program},
		"cannot install, no verified statement": {domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "release v0.3.3 has no build for linux_riscv64"),
			[]string{"cannot replace", "Nothing was changed"}, []string{"curl", "distrib/install"}, ""},
		"not the program": {domain.UpdateFailed(domain.OutcomeNotThisProgram, "", "the file at /x is no longer this program; nothing was done"), []string{"no longer this program"}, nil, ""},
	} {
		u := &fakeUpdater{kind: domain.BuildRelease, report: domain.UpdateReport{Running: "0.3.2", Newest: "0.3.3", Path: "/usr/local/bin/cxt", NewestSHA256: c.sha}, err: c.failure}
		_, err := runUpdateWith(t, u, nil, "", false)
		for _, want := range c.want {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v lacks %q", name, err, want)
			}
		}
		for _, bad := range c.lacks {
			if err != nil && strings.Contains(err.Error(), bad) {
				t.Errorf("%s: %v says %q", name, err, bad)
			}
		}
		if name != "verification" && name != "unknown signer" && name != "unsigned" && strings.Contains(err.Error(), "SECURITY") {
			t.Errorf("%s uses security wording: %v", name, err)
		}
	}
	undo := &fakeUpdater{kind: domain.BuildRelease, report: domain.UpdateReport{Outcome: domain.OutcomeRolledBack, Newest: "0.3.3", Previous: "0.3.2"}}
	if out, err := runUpdateWith(t, undo, []string{"--undo"}, "", false); err != nil ||
		out != "Put back cxt 0.3.2 (it replaced 0.3.3). Automatic updates skip 0.3.3 and install the next release after it.\n" {
		t.Errorf("undo: %q %v", out, err)
	}
	goInstall := &fakeUpdater{kind: domain.BuildGoInstall, report: domain.UpdateReport{Outcome: domain.OutcomeGoInstallNewer, Running: "0.3.2", Newest: "0.3.3"}}
	if out, err := runUpdateWith(t, goInstall, nil, "", false); err != nil || !strings.Contains(out, "go install github.com/wnsdy95/cxthub-cli/cmd/cxt@latest") {
		t.Errorf("go install: %q %v", out, err)
	}
	check := &fakeUpdater{kind: domain.BuildRelease, report: domain.UpdateReport{Outcome: domain.OutcomeNewerAvailable, Newest: "0.3.3", Fingerprint: "SHA256:abc",
		AutoAfter: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)},
		facts: domain.UpdateFacts{Running: "0.3.2", Kind: domain.BuildRelease, Path: "/home/u/.local/bin/cxt", Mode: domain.UpdateInstall}}
	var buf bytes.Buffer
	if err := RunUpdate(context.Background(), check, []string{"--check"}, UpdateIO{Out: &buf, HookScript: "/usr/local/bin/cxt"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cxt 0.3.2 at /home/u/.local/bin/cxt (release archive; this cxt can replace it)", "newest release: 0.3.3 (checked just now",
		"automatic install after", "automatic updates: on", "the server asked for a newer cxt: no", "warning: Git hooks in this repository run /usr/local/bin/cxt, another file"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("--check lacks %q:\n%s", want, buf.String())
		}
	}
	// A cxt that installs nothing by itself, as on Windows, does not promise
	// it, and one that cannot replace its file does not offer it.
	manual := *check
	manual.facts.Mode, manual.facts.Off = domain.UpdateCheckOnly, domain.WindowsManualOnly
	for _, stuck := range []bool{false, true} {
		if stuck {
			manual.facts.CannotInstall = "another user owns the file"
		}
		buf.Reset()
		if err := RunUpdate(context.Background(), &manual, []string{"--check"}, UpdateIO{Out: &buf}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "automatic install after") || strings.Contains(buf.String(), "; install it with `cxt update`") == stuck {
			t.Errorf("--check of a cxt that installs nothing by itself, stuck=%v:\n%s", stuck, buf.String())
		}
	}
	// It says when /etc/cxt/update.json is ignored or read as off, and when
	// a rollback after crashes could not be done.
	check.facts.SystemNote = "does not belong to root, so it is ignored"
	check.facts.State.RollbackFailed = &domain.UpdateRollbackFailure{Version: "0.3.2", Previous: "0.3.1", Reason: "the previous program is not kept any more"}
	buf.Reset()
	if err := RunUpdate(context.Background(), check, []string{"--check"}, UpdateIO{Out: &buf}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"note: /etc/cxt/update.json does not belong to root, so it is ignored", "warning: 0.3.2 crashed twice, and cxt could not put 0.3.1 back"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("--check lacks %q:\n%s", want, buf.String())
		}
	}
	// And when no check has completed for a week.
	check.facts.NotCompletedSince, check.facts.NotCompletedReason = "2026-12-04", "the check stopped before it ended (it crashed or was stopped)"
	buf.Reset()
	if err := RunUpdate(context.Background(), check, []string{"--check"}, UpdateIO{Out: &buf}); err != nil {
		t.Fatal(err)
	}
	if want := "warning: no update check has completed since 2026-12-04: the check stopped before it ended"; !strings.Contains(buf.String(), want) {
		t.Errorf("--check lacks %q:\n%s", want, buf.String())
	}
	// In a sandbox, where only this process cannot write ~/.cxt, a note
	// with when cxt last saved its state, and no warning.
	check.facts.WriteRefused, check.facts.LastSaved = "cxt cannot write /home/u/.cxt: open /home/u/.cxt/x: read-only file system", "2026-12-05T09:00:00Z"
	buf.Reset()
	if err := RunUpdate(context.Background(), check, []string{"--check"}, UpdateIO{Out: &buf}); err != nil {
		t.Fatal(err)
	}
	saved := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC).Local().Format("2006-01-02 15:04")
	if want := "note: this process cannot write ~/.cxt (a sandbox?): cxt cannot write /home/u/.cxt: open /home/u/.cxt/x: read-only file system; " +
		"cxt last saved its update state at " + saved; !strings.Contains(buf.String(), want) || strings.Contains(buf.String(), "does not ask") {
		t.Errorf("--check lacks %q:\n%s", want, buf.String())
	}
	// The same sandbox refuses this process a write to the program's
	// folder: this process cannot replace it, not this user.
	check.facts.InstallRefused = "the system refuses writes to the folder /home/u/.local/bin (read-only file system) that its permissions allow: a read-only mount, or a sandbox?"
	buf.Reset()
	if err := RunUpdate(context.Background(), check, []string{"--check"}, UpdateIO{Out: &buf}); err != nil {
		t.Fatal(err)
	}
	if want := "cxt 0.3.2 at /home/u/.local/bin/cxt (release archive; this process cannot replace it: the system refuses writes to the folder"; !strings.Contains(buf.String(), want) ||
		strings.Contains(buf.String(), "not writable by this user") {
		t.Errorf("--check lacks %q:\n%s", want, buf.String())
	}
}

func TestUpdateAuto(t *testing.T) {
	u := &fakeUpdater{kind: domain.BuildRelease}
	if out, err := runUpdateWith(t, u, []string{"auto"}, "", false); err != nil || !strings.Contains(out, "not set yet") {
		t.Errorf("%q %v", out, err)
	}
	if out, err := runUpdateWith(t, u, []string{"auto", "off"}, "", false); err != nil || u.consent != domain.ConsentOff || !strings.Contains(out, domain.DeclineWarning) {
		t.Errorf("off: %q %v", out, err)
	}
	if out, err := runUpdateWith(t, u, []string{"auto", "on"}, "", false); err != nil || u.consent != domain.ConsentOn || !strings.Contains(out, "on") {
		t.Errorf("on: %q %v", out, err)
	}
	// ask: nothing without a terminal, nothing when answered, a question otherwise.
	ask := &fakeUpdater{kind: domain.BuildRelease}
	if out, err := runUpdateWith(t, ask, []string{"auto", "ask"}, "y\n", false); err != nil || out != "" || ask.consentSet != nil {
		t.Errorf("ask without a terminal: %q %v", out, err)
	}
	if out, err := runUpdateWith(t, ask, []string{"auto", "ask"}, "\n", true); err != nil || ask.consent != domain.ConsentOn || !strings.Contains(out, domain.ConsentQuestion) {
		t.Errorf("ask, default yes: %q %v", out, err)
	}
	if out, err := runUpdateWith(t, ask, []string{"auto", "ask"}, "n\n", true); err != nil || ask.consent != domain.ConsentOn || strings.Contains(out, domain.ConsentQuestion) {
		t.Errorf("ask again after an answer: %q %v", out, err)
	}
	dev := &fakeUpdater{kind: domain.BuildDev}
	if out, err := runUpdateWith(t, dev, []string{"auto", "ask"}, "y\n", true); err != nil || out != "" {
		t.Errorf("ask of a development build: %q %v", out, err)
	}
	// Not answered, but CXT_AUTO_UPDATE=on installs: `cxt update auto` says so.
	env := &fakeUpdater{kind: domain.BuildRelease, facts: domain.UpdateFacts{Mode: domain.UpdateInstall}}
	if out, err := runUpdateWith(t, env, []string{"auto"}, "", false); err != nil || !strings.Contains(out, "CXT_AUTO_UPDATE=on installs signed releases automatically until you answer") {
		t.Errorf("not answered with CXT_AUTO_UPDATE=on: %q %v", out, err)
	}
}

func TestConsentQuestionAnswers(t *testing.T) {
	for in, want := range map[string]struct {
		consent  domain.UpdateConsent
		answered bool
	}{
		"\n": {domain.ConsentOn, true}, "y\n": {domain.ConsentOn, true}, "YES\n": {domain.ConsentOn, true}, "n\n": {domain.ConsentOff, true},
		"No\n": {domain.ConsentOff, true}, "": {domain.ConsentUnanswered, false}, "maybe\nn\n": {domain.ConsentOff, true},
		"a\nb\nc\nn\n": {domain.ConsentUnanswered, false}, "y": {domain.ConsentOn, true},
	} {
		u := &fakeUpdater{kind: domain.BuildRelease}
		var out bytes.Buffer
		got := AskUpdateConsent(context.Background(), u, strings.NewReader(in), &out)
		if got != want.answered || u.consent != want.consent {
			t.Errorf("%q: answered=%v consent=%q\n%s", in, got, u.consent, out.String())
		}
		if want.consent == domain.ConsentOff && !strings.Contains(out.String(), domain.DeclineWarning) {
			t.Errorf("%q: no warning after no", in)
		}
	}
}

func TestNoticeRules(t *testing.T) {
	ctx := context.Background()
	for _, args := range [][]string{{"cxt"}, {"cxt", "hook", "--provider", "claude", "--event", "Stop"}, {"cxt", "git-hook", "segment-collect"},
		{"cxt", "version"}, {"cxt", "--version"}, {"cxt", "help"}, {"cxt", "-h"}, {"cxt", "update"}, {"cxt", "update", "--check"},
		{"cxt", "push", "--json"}, {"cxt", "doctor", "--json"}, {"cxt", "push", "-h"}} {
		u := &fakeUpdater{kind: domain.BuildRelease, notice: "a notice"}
		var out bytes.Buffer
		AfterCommand(ctx, args, u, strings.NewReader("y\n"), &out, true, []string{"unsupported_cir_version"})
		if out.Len() != 0 || u.notices != 0 || u.consentSet != nil {
			t.Errorf("%v printed %q", args, out.String())
		}
	}
	// The first interactive command in a terminal asks, and prints no notice.
	u := &fakeUpdater{kind: domain.BuildRelease, notice: "a notice"}
	var out bytes.Buffer
	AfterCommand(ctx, []string{"cxt", "push"}, u, strings.NewReader("n\n"), &out, true, nil)
	if u.consent != domain.ConsentOff || u.notices != 0 || !strings.Contains(out.String(), domain.ConsentQuestion) {
		t.Fatalf("first run: %q", out.String())
	}
	// Then one notice.
	out.Reset()
	AfterCommand(ctx, []string{"cxt", "push"}, u, strings.NewReader(""), &out, true, nil)
	if out.String() != "a notice\n" {
		t.Fatalf("%q", out.String())
	}
	// Without a terminal nobody is asked.
	quiet := &fakeUpdater{kind: domain.BuildRelease}
	out.Reset()
	AfterCommand(ctx, []string{"cxt", "push"}, quiet, strings.NewReader("y\n"), &out, false, nil)
	if quiet.consentSet != nil || out.Len() != 0 {
		t.Fatalf("asked without a terminal: %q", out.String())
	}
	// A server that does not read what this cxt sent.
	out.Reset()
	AfterCommand(ctx, []string{"cxt", "push"}, quiet, strings.NewReader(""), &out, false, []string{"unsupported_document_identity"})
	if !strings.Contains(out.String(), "the server may be older than this cxt") {
		t.Fatalf("%q", out.String())
	}
	// Nor where the answer would not matter, such as as root or in CI.
	root := &fakeUpdater{kind: domain.BuildRelease, root: true}
	out.Reset()
	AfterCommand(ctx, []string{"cxt", "push"}, root, strings.NewReader("y\n"), &out, true, nil)
	if root.consentSet != nil {
		t.Fatal("asked where the answer would not matter")
	}
	// A development build is never asked.
	dev := &fakeUpdater{kind: domain.BuildDev}
	out.Reset()
	AfterCommand(ctx, []string{"cxt", "push"}, dev, strings.NewReader("y\n"), &out, true, nil)
	if dev.consentSet != nil {
		t.Fatal("a development build asked")
	}
}

func TestUpdateArguments(t *testing.T) {
	for _, ok := range [][]string{{}, {"--check"}, {"--undo"}, {"auto"}, {"auto", "on"}, {"auto", "off"}, {"auto", "ask"}} {
		if _, _, err := parseCommand("update", ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][]string{{"--check", "--undo"}, {"auto", "maybe"}, {"auto", "on", "--check"}, {"now"}, {"--json"}, {"auto", "on", "extra"}} {
		if _, _, err := parseCommand("update", bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if err := RunUpdate(context.Background(), nil, nil, UpdateIO{}); err == nil || errors.Is(err, context.Canceled) {
		t.Error("no updater")
	}
}

// Where no collector runs, as with the automatic upload off, the update
// check still happens: a command a person runs starts it in the background
// when none has run for two days, after its question or notice, and never
// waits for it. Hooks and the commands that print nothing about updates
// never start it.
func TestACommandStartsAnOverdueCheckWhereNoCollectorRuns(t *testing.T) {
	ctx := context.Background()
	cwd := setUpCollectorRepo(t)
	if err := remotecfg.SetSegmentsAuto(ctx, cwd, "off"); err != nil {
		t.Fatal(err)
	}
	// With the automatic upload off, no collector runs, and so no update step.
	updates := 0
	c := &Container{
		SegmentCollector: segmentCollectorFunc(func(context.Context, string) (domain.SegmentPushResult, error) {
			return domain.SegmentPushResult{}, nil
		}),
		WithSegmentCollectorLock: func(_ context.Context, _ string, use func(func() bool) error) (bool, error) {
			return true, use(func() bool { return false })
		},
		AutoUpdate: func(context.Context) bool { updates++; return false },
	}
	if segmentCollectorWanted(cwd) || runSegmentCollector(ctx, c, cwd) != nil || updates != 0 {
		t.Fatalf("segments.auto off: wanted=%v, update steps %d", segmentCollectorWanted(cwd), updates)
	}
	started := 0
	saved := startUpdateCheck
	startUpdateCheck = func() { started++ }
	t.Cleanup(func() { startUpdateCheck = saved })
	var out bytes.Buffer
	u := &fakeUpdater{kind: domain.BuildRelease, consent: domain.ConsentOn, overdue: true}
	AfterCommand(ctx, []string{"cxt", "push"}, u, strings.NewReader(""), &out, true, nil)
	if started != 1 {
		t.Fatalf("an overdue check was not started: %d", started)
	}
	// Right after a yes too.
	asked := &fakeUpdater{kind: domain.BuildRelease, overdue: true}
	AfterCommand(ctx, []string{"cxt", "push"}, asked, strings.NewReader("y\n"), &out, true, nil)
	if started != 2 || asked.consent != domain.ConsentOn {
		t.Fatalf("not started after the answer: %d", started)
	}
	// Not when a check ran lately, and never after a hook, `cxt update` or
	// --json.
	AfterCommand(ctx, []string{"cxt", "push"}, &fakeUpdater{kind: domain.BuildRelease, consent: domain.ConsentOn}, strings.NewReader(""), &out, true, nil)
	for _, args := range [][]string{{"cxt", "hook", "--provider", "claude", "--event", "Stop"}, {"cxt", "git-hook", "wake"}, {"cxt", "update"}, {"cxt", "push", "--json"}} {
		AfterCommand(ctx, args, u, strings.NewReader(""), &out, true, nil)
	}
	if started != 2 {
		t.Fatalf("started %d times", started)
	}
}
