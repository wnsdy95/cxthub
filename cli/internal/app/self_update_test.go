package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

type memUpdateStore struct {
	state   domain.UpdateState
	sw      domain.UpdateSwitches
	crashes []domain.UpdateCrash
	busy    bool
	saves   int
	// full makes every write fail, as on a full disk.
	full error
	// savedAt is when the state was last saved, as SavedAt says it.
	savedAt time.Time
}

func (m *memUpdateStore) Switches() domain.UpdateSwitches { return m.sw }
func (m *memUpdateStore) HomeProblem() string             { return "" }
func (m *memUpdateStore) WriteCheck() error               { return m.full }
func (m *memUpdateStore) SetConsent(c domain.UpdateConsent, at time.Time) error {
	if m.full != nil {
		return m.full
	}
	m.sw.Consent, m.sw.ConsentDamaged, m.sw.ConsentAt = c, false, at
	return nil
}
func (m *memUpdateStore) Load() domain.UpdateState { return copyState(m.state) }
func (m *memUpdateStore) SavedAt() time.Time       { return m.savedAt }
func (m *memUpdateStore) Update(_ context.Context, _ bool, change func(*domain.UpdateState) error) error {
	if m.busy {
		return outbound.ErrUpdateBusy
	}
	s := copyState(m.state)
	if err := change(&s); err != nil {
		return err
	}
	if m.full != nil {
		return m.full
	}
	m.state = s
	m.saves++
	return nil
}
func (m *memUpdateStore) NoteCrash(where, version string, at time.Time) {
	m.crashes = append(m.crashes, domain.UpdateCrash{Where: where, Version: version, At: at})
}
func (m *memUpdateStore) Crashes() []domain.UpdateCrash { return m.crashes }

func copyState(s domain.UpdateState) domain.UpdateState {
	raw, _ := json.Marshal(s)
	var out domain.UpdateState
	_ = json.Unmarshal(raw, &out)
	return out
}

type fakeReleases struct {
	newest       string
	err          error
	calls        int
	moduleLatest string
	// statement, when set, is the statement every release answers with.
	statement []byte
	// statement2 is the format 2 statement every release answers with;
	// nil is none.
	statement2 []byte
	// files are the statement files asked for, in order, and assets the
	// archives.
	files, assets []string
}

func (f *fakeReleases) Newest(context.Context) (domain.ReleaseVersion, bool, error) {
	f.calls++
	if f.err != nil {
		return domain.ReleaseVersion{}, false, f.err
	}
	v, err := domain.ParseReleaseVersion(f.newest)
	return v, err == nil, nil
}
func (f *fakeReleases) Statement(_ context.Context, tag string, files domain.ReleaseStatementFiles) ([]byte, [][]byte, error) {
	f.files = append(f.files, files.Statement)
	if files.Format == 2 {
		if f.statement2 == nil {
			return nil, nil, nil
		}
		return f.statement2, [][]byte{[]byte("sig")}, nil
	}
	if f.statement != nil {
		return f.statement, [][]byte{[]byte("sig")}, nil
	}
	v, _ := domain.ParseReleaseVersion(tag)
	st := domain.ReleaseStatement{Version: v, Tag: tag, AutoAfter: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Archives: map[string]string{}, Binaries: map[string]string{}}
	for _, p := range domain.ReleasePlatforms {
		st.Archives[p], st.Binaries[p] = strings.Repeat("a", 64), strings.Repeat("b", 64)
	}
	return domain.FormatReleaseStatement(st), [][]byte{[]byte("sig")}, nil
}
func (f *fakeReleases) Archive(_ context.Context, _ string, asset string, _ io.Writer) error {
	f.assets = append(f.assets, asset)
	return nil
}
func (f *fakeReleases) ModuleLatest(context.Context) (string, error) {
	f.calls++
	return f.moduleLatest, nil
}

type okVerifier struct{}

func (okVerifier) Verify([]byte, [][]byte) (string, error) { return "SHA256:test", nil }

type fakeInstaller struct {
	installs, restores int
	err                error
	// restoreErr, when set, fails only Restore.
	restoreErr error
	// path and problem, when set, are the program's file and why it cannot
	// be replaced; platform, when set, is its platform (else linux_amd64).
	path, problem, platform string
	// plan is the plan of the last install.
	plan domain.InstallPlan
}

func (f *fakeInstaller) Inspect(context.Context, bool) domain.ProgramTarget {
	path := f.path
	if path == "" {
		path = "/home/u/.local/bin/cxt"
	}
	platform := f.platform
	if platform == "" {
		platform = "linux_amd64"
	}
	return domain.ProgramTarget{Path: path, Platform: platform, Problem: f.problem}
}
func (f *fakeInstaller) Install(ctx context.Context, _ domain.ProgramTarget, plan domain.InstallPlan) (domain.InstallReceipt, error) {
	f.installs++
	f.plan = plan
	if plan.Archive != nil {
		_ = plan.Archive(ctx, io.Discard)
	}
	if f.err != nil {
		return domain.InstallReceipt{}, f.err
	}
	return domain.InstallReceipt{SHA256: plan.BinarySHA256, Previous: domain.UpdatePrevious{Version: plan.From, SHA256: "prev", Path: "/home/u/.local/bin/cxt"}}, nil
}
func (f *fakeInstaller) Restore(context.Context, domain.ProgramTarget, domain.UpdateInstalled, domain.UpdatePrevious) error {
	f.restores++
	if f.restoreErr != nil {
		return f.restoreErr
	}
	return f.err
}

type updateHarness struct {
	svc       *SelfUpdateService
	store     *memUpdateStore
	releases  *fakeReleases
	installer *fakeInstaller
	now       time.Time
}

func newUpdateHarness(kind domain.BuildKind, running string) *updateHarness {
	h := &updateHarness{store: &memUpdateStore{sw: domain.UpdateSwitches{Consent: domain.ConsentOn}}, releases: &fakeReleases{newest: "0.3.3"},
		installer: &fakeInstaller{}, now: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	v, _ := domain.ParseReleaseVersion(running)
	h.svc = NewSelfUpdateService(kind, v, h.releases, okVerifier{}, h.installer, h.store, func() time.Time { return h.now }, func() time.Duration { return 0 })
	return h
}

func TestAutomaticUpdateFollowsTheSwitchesAndTheSchedule(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	if !h.svc.Automatic(ctx) || h.installer.installs != 1 {
		t.Fatal("not installed")
	}
	if h.store.state.Notice == nil || h.store.state.Installed == nil || !h.store.state.Installed.Automatic {
		t.Fatalf("%+v", h.store.state)
	}
	// Not due: no request at all.
	calls := h.releases.calls
	h.svc.Automatic(ctx)
	if h.releases.calls != calls {
		t.Fatal("asked GitHub before the check was due")
	}
	for name, sw := range map[string]domain.UpdateSwitches{
		"CXT_AUTO_UPDATE=off": {Consent: domain.ConsentOn, Env: "off"},
		"CI":                  {Consent: domain.ConsentOn, CI: "1"},
		"root":                {Consent: domain.ConsentOn, Root: true},
		"/etc off":            {Consent: domain.ConsentOn, SystemOff: true},
		"foreign ~/.cxt":      {Consent: domain.ConsentOn, StateProblem: "belongs to another user"},
	} {
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		h.store.sw = sw
		if h.svc.Automatic(ctx) || h.releases.calls != 0 {
			t.Errorf("%s: checked", name)
		}
	}
	// Answering yes makes the next run check, not a day after a look.
	look := newUpdateHarness(domain.BuildRelease, "0.3.2")
	look.store.sw.Consent = domain.ConsentUnanswered
	look.svc.Automatic(ctx)
	if err := look.svc.SetConsent(ctx, domain.ConsentOn); err != nil {
		t.Fatal(err)
	}
	if !look.svc.Automatic(ctx) {
		t.Fatal("a yes did not make the next run install")
	}
	// Not answered, or answered no: it looks, and installs nothing.
	for _, consent := range []domain.UpdateConsent{domain.ConsentUnanswered, domain.ConsentOff} {
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		h.store.sw.Consent = consent
		if h.svc.Automatic(ctx) || h.installer.installs != 0 || h.store.state.Newest != "0.3.3" || h.store.state.LastOutcome != domain.OutcomeNewerAvailable {
			t.Errorf("%q: %+v", consent, h.store.state)
		}
	}
	// A development build never asks.
	dev := newUpdateHarness(domain.BuildDev, "")
	if dev.svc.Automatic(ctx) || dev.releases.calls != 0 {
		t.Error("a development build checked")
	}
	if _, err := dev.svc.Install(ctx); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Errorf("cxt update of a development build: %v", err)
	}
	// Busy: the state is left alone.
	busy := newUpdateHarness(domain.BuildRelease, "0.3.2")
	busy.store.busy = true
	if busy.svc.Automatic(ctx) || busy.store.saves != 0 {
		t.Error("a busy lock changed something")
	}
}

func TestUpdateFailuresAreTemporaryOrPermanent(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		err     error
		next    time.Duration
		outcome domain.UpdateOutcome
	}{
		"network":        {domain.UpdateFailed(domain.OutcomeTemporary, "looking", "dial tcp: timeout"), time.Hour, domain.OutcomeTemporary},
		"plain error":    {io.ErrUnexpectedEOF, time.Hour, domain.OutcomeTemporary},
		"verification":   {domain.UpdateFailed(domain.OutcomeVerification, "archive checksum", "differs"), 24 * time.Hour, domain.OutcomeVerification},
		"does not start": {domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "killed"), 24 * time.Hour, domain.OutcomeDoesNotStart},
	} {
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		if name == "network" || name == "plain error" {
			h.releases.err = c.err
		} else {
			h.installer.err = c.err
		}
		if h.svc.Automatic(ctx) {
			t.Errorf("%s: installed", name)
		}
		state := h.store.state
		if state.LastOutcome != c.outcome || state.NextCheck != h.now.Add(c.next).Format(time.RFC3339) {
			t.Errorf("%s: %s next %s", name, state.LastOutcome, state.NextCheck)
		}
		if c.outcome == domain.OutcomeDoesNotStart && state.DoesNotStart != "0.3.3" {
			t.Errorf("%s: %+v", name, state)
		}
	}
	// A version that did not start is not tried again automatically, and
	// `cxt update` tries it.
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.state.DoesNotStart = "0.3.3"
	if h.svc.Automatic(ctx) || h.installer.installs != 0 {
		t.Error("tried again")
	}
	if report, err := h.svc.Install(ctx); err != nil || report.Outcome != domain.OutcomeInstalled {
		t.Errorf("%+v %v", report, err)
	}
}

func TestRollbackAfterRepeatedCollectorCrashes(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.3")
	h.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "0.3.2", To: "0.3.3", At: h.now.Add(-time.Hour).Format(time.RFC3339), Automatic: true},
		Previous: &domain.UpdatePrevious{Version: "0.3.2"}, LastCheck: h.now.Format(time.RFC3339), NextCheck: h.now.Add(20 * time.Hour).Format(time.RFC3339)}
	h.svc.NoteCrash("collector")
	if h.svc.Automatic(ctx) || h.installer.restores != 0 {
		t.Fatal("one crash rolled back")
	}
	h.svc.NoteCrash("collector")
	if !h.svc.Automatic(ctx) || h.installer.restores != 1 {
		t.Fatal("two crashes did not roll back")
	}
	state := h.store.state
	if state.Skip != "0.3.3" || state.Installed != nil || state.LastOutcome != domain.OutcomeRolledBack || state.Notice == nil || !strings.Contains(state.Notice.Text, "put 0.3.2 back") {
		t.Fatalf("%+v", state)
	}
	// Two panics of its agent hooks roll it back too.
	hooks := newUpdateHarness(domain.BuildRelease, "0.3.3")
	hooks.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "0.3.2", To: "0.3.3", At: hooks.now.Add(-time.Hour).Format(time.RFC3339), Automatic: true},
		Previous: &domain.UpdatePrevious{Version: "0.3.2"}, LastCheck: hooks.now.Format(time.RFC3339), NextCheck: hooks.now.Add(20 * time.Hour).Format(time.RFC3339)}
	hooks.svc.NoteCrash("hook")
	hooks.svc.NoteCrash("hook")
	if !hooks.svc.Automatic(ctx) || hooks.installer.restores != 1 || !strings.Contains(hooks.store.state.Notice.Text, "agent hook") {
		t.Fatalf("hook crashes did not roll back: %+v", hooks.store.state)
	}
	// A version installed by hand is never rolled back.
	hand := newUpdateHarness(domain.BuildRelease, "0.3.3")
	hand.store.state = domain.UpdateState{Version: 1, LastCheck: hand.now.Format(time.RFC3339), NextCheck: hand.now.Add(20 * time.Hour).Format(time.RFC3339)}
	hand.svc.NoteCrash("collector")
	hand.svc.NoteCrash("collector")
	if hand.svc.Automatic(ctx) || hand.installer.restores != 0 {
		t.Fatal("rolled back a version installed by hand")
	}
}

// A rollback that cannot be done never stops the daily check, so the fixed
// release still arrives; it is kept, said once, and tried again a day later
// at the earliest rather than on every collector run.
func TestFailedRollbackDoesNotStopTheFix(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.3")
	h.releases.newest = "0.3.3"
	h.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "0.3.2", To: "0.3.3", At: h.now.Add(-time.Hour).Format(time.RFC3339), Automatic: true},
		Previous: &domain.UpdatePrevious{Version: "0.3.2"}}
	h.installer.restoreErr = io.ErrUnexpectedEOF
	h.svc.NoteCrash("collector")
	h.svc.NoteCrash("collector")
	if h.svc.Automatic(ctx) {
		t.Fatal("a failed rollback reported a change")
	}
	state := h.store.state
	if h.installer.restores != 1 || h.releases.calls != 1 || state.RollbackFailed == nil || state.RollbackFailed.Version != "0.3.3" || state.LastCheck == "" {
		t.Fatalf("the check did not run after the failed rollback, or it was not kept: restores %d, checks %d, %+v", h.installer.restores, h.releases.calls, state)
	}
	if state.Notice == nil || !strings.Contains(state.Notice.Text, "could not put 0.3.2 back") {
		t.Fatalf("no notice: %+v", state.Notice)
	}
	// Not retried on the next run, an hour later.
	h.now = h.now.Add(time.Hour)
	h.store.state.NextCheck = ""
	h.store.state.Notice = nil
	_ = h.svc.Automatic(ctx)
	if h.installer.restores != 1 || h.store.state.Notice != nil {
		t.Fatalf("retried at once (%d restores) or said again: %+v", h.installer.restores, h.store.state.Notice)
	}
	// The fix is published: the next check installs it, and the failure is
	// forgotten.
	h.releases.newest = "0.3.4"
	h.store.state.NextCheck = ""
	if !h.svc.Automatic(ctx) || h.installer.installs != 1 || h.store.state.RollbackFailed != nil || h.store.state.Installed.To != "0.3.4" {
		t.Fatalf("the fix was not installed: %+v", h.store.state)
	}
}

func TestUndoAndSkip(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	if _, err := h.svc.Undo(ctx); err == nil {
		t.Fatal("undo without an install")
	}
	if _, err := h.svc.Install(ctx); err != nil {
		t.Fatal(err)
	}
	report, err := h.svc.Undo(ctx)
	if err != nil || report.Previous != "0.3.2" || h.store.state.Skip != "0.3.3" || h.store.state.Installed != nil {
		t.Fatalf("%+v %v %+v", report, err, h.store.state)
	}
	// The skipped version is not installed automatically, the next is.
	h.store.state.NextCheck = ""
	if h.svc.Automatic(ctx) || h.store.state.LastOutcome != domain.OutcomeSkipped {
		t.Fatalf("%+v", h.store.state)
	}
	h.releases.newest = "0.3.4"
	h.store.state.NextCheck = ""
	if !h.svc.Automatic(ctx) {
		t.Fatal("the next release was not installed")
	}
	// A failed restore changes nothing.
	f := newUpdateHarness(domain.BuildRelease, "0.3.2")
	_, _ = f.svc.Install(ctx)
	f.installer.err = io.ErrUnexpectedEOF
	if _, err := f.svc.Undo(ctx); err == nil || f.store.state.Installed == nil || f.store.state.Skip != "" {
		t.Fatalf("%v %+v", err, f.store.state)
	}
}

func TestGoInstallBuildIsOnlyTold(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildGoInstall, "0.3.2")
	h.releases.moduleLatest = "v0.3.4"
	report, err := h.svc.Install(ctx)
	if err != nil || report.Outcome != domain.OutcomeGoInstallNewer || report.Newest != "0.3.4" || h.installer.installs != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	if notice := h.svc.Notice(ctx); !strings.Contains(notice, "go install github.com/wnsdy95/cxthub-cli/cmd/cxt@latest") {
		t.Fatalf("notice: %q", notice)
	}
}

func TestUpdateNotices(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.state = domain.UpdateState{Version: 1, Notice: &domain.UpdateNotice{Kind: "installed", Text: "cxt updated itself"}}
	if got := h.svc.Notice(ctx); got != "cxt updated itself" {
		t.Fatalf("%q", got)
	}
	if got := h.svc.Notice(ctx); got != "" || h.store.state.Notice != nil {
		t.Fatalf("a once-only notice came back: %q", got)
	}
	// Turned off while a newer release exists: the warning, at most daily.
	h.store.sw.Consent = domain.ConsentOff
	h.store.state.Newest = "0.3.3"
	if got := h.svc.Notice(ctx); got != domain.DeclineWarning {
		t.Fatalf("%q", got)
	}
	if got := h.svc.Notice(ctx); got != "" {
		t.Fatalf("twice in a day: %q", got)
	}
	h.now = h.now.Add(25 * time.Hour)
	if got := h.svc.Notice(ctx); got != domain.DeclineWarning {
		t.Fatalf("the next day: %q", got)
	}
	// Up to date: nothing to warn about.
	h.now = h.now.Add(25 * time.Hour)
	h.store.state.Newest = "0.3.2"
	if got := h.svc.Notice(ctx); got != "" {
		t.Fatalf("up to date: %q", got)
	}
	// A lock another cxt holds: nothing printed.
	h.store.state.Notice = &domain.UpdateNotice{Kind: "installed", Text: "pending"}
	h.store.busy = true
	if got := h.svc.Notice(ctx); got != "" {
		t.Fatalf("busy: %q", got)
	}
	h.store.busy = false
	// The unknown signer, daily: named by the release it was about, with
	// the key's fingerprint, and never pointed at the install script.
	u := newUpdateHarness(domain.BuildRelease, "0.3.2")
	u.store.state = domain.UpdateState{Version: 1, Newest: "0.3.3", LastNewest: "0.3.4", LastOutcome: domain.OutcomeUnknownSigner,
		LastReason: "statement signature: signed by SHA256:attacker, a key this cxt does not trust"}
	if got := u.svc.Notice(ctx); !strings.Contains(got, "did not install 0.3.4") || !strings.Contains(got, "SHA256:attacker") || strings.Contains(got, "distrib/install") {
		t.Fatalf("%q", got)
	}
	// A release cxt cannot install itself: the install command is pinned to
	// the verified tag and program.
	c := newUpdateHarness(domain.BuildRelease, "0.3.2")
	c.store.state = domain.UpdateState{Version: 1, Newest: "0.3.3", LastNewest: "0.3.3", NewestSHA256: strings.Repeat("b", 64), LastOutcome: domain.OutcomeCannotInstallHere, LastReason: "it is root's"}
	if got := c.svc.Notice(ctx); !strings.Contains(got, "CXT_VERSION=v0.3.3 CXT_SHA256="+strings.Repeat("b", 64)+" sh") {
		t.Fatalf("%q", got)
	}
	// No answer from GitHub for a week.
	w := newUpdateHarness(domain.BuildRelease, "0.3.2")
	w.store.state = domain.UpdateState{Version: 1, FailingSince: w.now.Add(-8 * 24 * time.Hour).Format(time.RFC3339), LastReason: "dial tcp: timeout"}
	if got := w.svc.Notice(ctx); !strings.Contains(got, "has not been able to check for updates since") {
		t.Fatalf("%q", got)
	}
	// A development build says nothing.
	if got := newUpdateHarness(domain.BuildDev, "").svc.Notice(ctx); got != "" {
		t.Fatalf("%q", got)
	}
}

// Answering no, or `cxt update auto off`, prints the decline warning itself;
// the next command a minute later does not print it again.
func TestDeclineWarningIsNotRepeatedRightAway(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.sw.Consent = domain.ConsentUnanswered
	h.store.state = domain.UpdateState{Version: 1, Newest: "0.3.3"}
	if err := h.svc.SetConsent(ctx, domain.ConsentOff); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(time.Minute)
	if got := h.svc.Notice(ctx); got != "" {
		t.Fatalf("the warning came again a minute after the answer: %q", got)
	}
	h.now = h.now.Add(25 * time.Hour)
	if got := h.svc.Notice(ctx); got != domain.DeclineWarning {
		t.Fatalf("not the next day: %q", got)
	}
}

// A page of a proxy in place of the statement is a temporary failure, not a
// failed verification with its alarm.
func TestAPageInsteadOfTheStatementIsTemporary(t *testing.T) {
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.releases.statement = []byte("<html><body>Access to this site is blocked</body></html>\n")
	_, err := h.svc.Check(context.Background())
	var f *domain.UpdateFailure
	if !errors.As(err, &f) || f.Outcome != domain.OutcomeTemporary || h.store.state.LastOutcome != domain.OutcomeTemporary {
		t.Fatalf("%v %+v", err, h.store.state)
	}
}

// CXT_AUTO_UPDATE=on in the collector's environment does not install over
// the person's no.
func TestEnvironmentDoesNotOverrideAnAnsweredNo(t *testing.T) {
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.sw = domain.UpdateSwitches{Consent: domain.ConsentOff, Env: "on"}
	if h.svc.Automatic(context.Background()) || h.installer.installs != 0 || h.store.state.LastOutcome != domain.OutcomeNewerAvailable {
		t.Fatalf("installed over an answered no: %+v", h.store.state)
	}
}

func TestServerCodesMakeTheCheckEarly(t *testing.T) {
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.svc.NoteServerCode("unsupported_cir_version")
	if h.store.state.ServerAskedAt != "" {
		t.Fatal("a two-way code counts as a request for a newer cxt")
	}
	h.svc.NoteServerCode("document_identity_upgrade_required")
	if h.store.state.ServerAskedAt == "" {
		t.Fatal("not recorded")
	}
	h.store.state.LastCheck = h.now.Add(-2 * time.Hour).Format(time.RFC3339)
	h.store.state.NextCheck = h.now.Add(20 * time.Hour).Format(time.RFC3339)
	h.store.state.ServerAskedAt = h.now.Add(-time.Minute).Format(time.RFC3339)
	if !domain.UpdateDue(h.store.state, h.now) {
		t.Fatal("not due early")
	}
	if got := h.svc.Notice(context.Background()); !strings.Contains(got, "The server needs a newer cxt than 0.3.2") {
		t.Fatalf("%q", got)
	}
}

func TestShouldAsk(t *testing.T) {
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.sw.Consent = domain.ConsentUnanswered
	if !h.svc.ShouldAsk() {
		t.Fatal("not asked")
	}
	for name, sw := range map[string]domain.UpdateSwitches{
		"answered":            {Consent: domain.ConsentOff},
		"damaged":             {ConsentDamaged: true, Consent: domain.ConsentOff},
		"root":                {Root: true},
		"CI":                  {CI: "true"},
		"CXT_AUTO_UPDATE=off": {Env: "off"},
		"/etc off":            {SystemOff: true},
		"manual only":         {Consent: domain.ConsentUnanswered, ManualOnly: domain.WindowsManualOnly},
	} {
		h.store.sw = sw
		if h.svc.ShouldAsk() {
			t.Errorf("%s: asked", name)
		}
	}
	for _, kind := range []domain.BuildKind{domain.BuildDev, domain.BuildGoInstall} {
		other := newUpdateHarness(kind, "0.3.2")
		other.store.sw.Consent = domain.ConsentUnanswered
		if other.svc.ShouldAsk() {
			t.Errorf("%s: asked", kind)
		}
	}
}

// A go install build and a release build of one user share
// ~/.cxt/update/update.json. What the go install build's module check found,
// which nothing verified, never reaches the release build's notices or
// doctor: no install command for a version no statement verified.
func TestAGoInstallBuildsCheckIsNotTheReleaseBuilds(t *testing.T) {
	ctx := context.Background()
	shared := &memUpdateStore{sw: domain.UpdateSwitches{Consent: domain.ConsentOn}}
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	running, _ := domain.ParseReleaseVersion("0.3.2")
	goReleases := &fakeReleases{moduleLatest: "v9.9.9"}
	goBuild := NewSelfUpdateService(domain.BuildGoInstall, running, goReleases, okVerifier{}, &fakeInstaller{path: "/home/u/go/bin/cxt"}, shared,
		func() time.Time { return now }, func() time.Duration { return 0 })
	if report, err := goBuild.Check(ctx); err != nil || report.Outcome != domain.OutcomeGoInstallNewer {
		t.Fatalf("%+v %v", report, err)
	}
	if shared.state.Newest != "" || shared.state.ModuleNewest != "9.9.9" {
		t.Fatalf("the module check wrote the verified fields: %+v", shared.state)
	}
	rootOwned := &fakeInstaller{path: "/usr/local/bin/cxt", problem: "/usr/local/bin/cxt belongs to another user"}
	release := NewSelfUpdateService(domain.BuildRelease, running, &fakeReleases{newest: "0.3.2"}, okVerifier{}, rootOwned, shared,
		func() time.Time { return now }, func() time.Duration { return 0 })
	for _, finding := range domain.UpdateFindings(release.Facts(ctx)) {
		if strings.Contains(finding.What, "9.9.9") || strings.Contains(finding.Fix, "curl") {
			t.Errorf("the release build's doctor acts on the module check: %+v", finding)
		}
	}
	if got := release.Notice(ctx); got != "" {
		t.Errorf("the release build's notice acts on the module check: %q", got)
	}
	// A release build that verified 0.3.3 itself names 0.3.3, and is not
	// told to use go install because the other build's check ended so.
	shared.state.Newest, shared.state.NewestSHA256 = "0.3.3", strings.Repeat("b", 64)
	if got := release.Notice(ctx); strings.Contains(got, "go install") || strings.Contains(got, "9.9.9") {
		t.Errorf("%q", got)
	}
	// The go install build still hears of its own newer version.
	if got := goBuild.Notice(ctx); !strings.Contains(got, "cxt v9.9.9 is out") || !strings.Contains(got, domain.GoInstallLine) {
		t.Errorf("go install build: %q", got)
	}
}

// GitHub answers releases/latest but the release assets cannot be read, or
// GitHub is never reached: no check completes. After a week a notice says
// so, naming a newer version GitHub named; after a day the retries come
// every six hours instead of every hour.
func TestChecksThatNeverCompleteAreSaid(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		releases *fakeReleases
		seen     bool
	}{
		"the assets cannot be read": {&fakeReleases{newest: "9.9.9", statement: []byte("<html>blocked</html>")}, true},
		"GitHub is never reached":   {&fakeReleases{err: domain.UpdateFailed(domain.OutcomeTemporary, "looking for the newest release", "GitHub answered 403 Forbidden")}, false},
	} {
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		h.releases = c.releases
		v, _ := domain.ParseReleaseVersion("0.3.2")
		h.svc = NewSelfUpdateService(domain.BuildRelease, v, h.releases, okVerifier{}, h.installer, h.store, func() time.Time { return h.now }, func() time.Duration { return 0 })
		start := h.now
		var first time.Time
		var text string
		checks := 0
		for day := 0; day < 30; day++ {
			for hour := 0; hour < 24; hour += 2 {
				before := h.releases.calls
				h.svc.Automatic(ctx)
				if h.releases.calls != before {
					checks++
				}
				h.now = h.now.Add(2 * time.Hour)
			}
			if got := h.svc.Notice(ctx); strings.Contains(got, "has not been able to check for updates since") && first.IsZero() {
				first, text = h.now, got
			}
		}
		if first.IsZero() || first.Sub(start) < 7*24*time.Hour || first.Sub(start) > 9*24*time.Hour {
			t.Errorf("%s: the notice came at %s after the first failure: %q", name, first.Sub(start), text)
		}
		if strings.Contains(text, "names 9.9.9") != c.seen || strings.Contains(text, "curl") {
			t.Errorf("%s: %q", name, text)
		}
		if checks > 12+29*4+4 {
			t.Errorf("%s: %d checks in 30 days", name, checks)
		}
		if h.store.state.Newest != "" || h.installer.installs != 0 {
			t.Errorf("%s: %+v", name, h.store.state)
		}
	}
	// A check that completes ends the run of failures.
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.state = domain.UpdateState{Version: 1, FailingSince: h.now.Add(-8 * 24 * time.Hour).Format(time.RFC3339), LastOutcome: domain.OutcomeTemporary}
	if _, err := h.svc.Check(ctx); err != nil || h.store.state.FailingSince != "" {
		t.Fatalf("%v %+v", err, h.store.state)
	}
}

// When the state cannot be saved, as on a full disk, a due check is not made
// at all, instead of the whole check on every collector run; and the
// question, whose answer could not be stored, is not asked.
func TestAStateThatCannotBeSavedChecksNothing(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.full = errors.New("write /home/u/.cxt/update/.cxt-write-1: no space left on device")
	for run := 0; run < 5; run++ {
		h.svc.Automatic(ctx)
		h.now = h.now.Add(2 * time.Minute)
	}
	if h.releases.calls != 0 || h.installer.installs != 0 {
		t.Fatalf("%d requests and %d installs with a state that cannot be saved", h.releases.calls, h.installer.installs)
	}
	// Once it can be saved, the check runs.
	h.store.full = nil
	if !h.svc.Automatic(ctx) || h.releases.calls != 1 {
		t.Fatalf("no check once the state can be saved: %d requests", h.releases.calls)
	}
	ask := newUpdateHarness(domain.BuildRelease, "0.3.2")
	ask.store.sw.Consent = domain.ConsentUnanswered
	if !ask.svc.ShouldAsk() {
		t.Fatal("not asked with a writable home")
	}
	ask.store.full = errors.New("no space left on device")
	if ask.svc.ShouldAsk() {
		t.Fatal("asked although the answer cannot be stored")
	}
	if facts := ask.svc.Facts(ctx); !strings.Contains(facts.WriteProblem, "no space left") {
		t.Fatalf("doctor and --check are not told: %+v", facts)
	}
}

// With automatic updates off, cxt never replaces its program by itself, also
// not to put the previous one back after crashes: it says once that the
// version crashed, and that `cxt update --undo` puts the previous one back.
func TestNoRollbackWhileAutomaticUpdatesAreOff(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "9.9.9")
	h.store.sw.Consent = domain.ConsentOff
	h.releases.newest = "9.9.9"
	h.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "1.0.0", To: "9.9.9", At: h.now.Add(-time.Hour).Format(time.RFC3339)},
		Previous: &domain.UpdatePrevious{Version: "1.0.0"}, LastCheck: h.now.Format(time.RFC3339), NextCheck: h.now.Add(20 * time.Hour).Format(time.RFC3339)}
	h.svc.NoteCrash("collector")
	h.svc.NoteCrash("hook")
	if h.svc.Automatic(ctx) || h.installer.restores != 0 {
		t.Fatalf("rolled back with automatic updates off: %d restores", h.installer.restores)
	}
	notice := h.svc.Notice(ctx)
	if !strings.Contains(notice, "did not put 1.0.0 back") || !strings.Contains(notice, "cxt update --undo") || strings.Contains(notice, "installs a fixed release") {
		t.Fatalf("notice: %q", notice)
	}
	h.now = h.now.Add(time.Hour)
	h.svc.Automatic(ctx)
	if got := h.svc.Notice(ctx); got != "" || h.installer.restores != 0 {
		t.Fatalf("said again (%q) or rolled back", got)
	}
	var undo domain.SegmentFinding
	for _, f := range domain.UpdateFindings(h.svc.Facts(ctx)) {
		if f.Fix == "cxt update --undo" {
			undo = f
		}
	}
	if !strings.Contains(undo.What, "9.9.9 crashed twice") || !strings.Contains(undo.Why, "did not put 1.0.0 back") {
		t.Fatalf("doctor: %+v", undo)
	}
	// A rollback that failed while they were on, and automatic updates
	// turned off since: doctor no longer promises an automatic install.
	h.store.state.RollbackFailed = &domain.UpdateRollbackFailure{Version: "9.9.9", Previous: "1.0.0", Reason: "the previous program is gone", At: h.now.Format(time.RFC3339)}
	for _, f := range domain.UpdateFindings(h.svc.Facts(ctx)) {
		if strings.Contains(f.What, "could not put 1.0.0 back") && (strings.Contains(f.Why, "installs it") || !strings.Contains(f.Why, "run cxt update")) {
			t.Errorf("doctor with automatic updates off: %+v", f)
		}
	}
}

// A command a person runs starts the check in the background when none has
// run for two days, as where no collector runs.
func TestCheckOverdue(t *testing.T) {
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	if !h.svc.CheckOverdue() {
		t.Error("never checked: not overdue")
	}
	h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(23 * time.Hour).Format(time.RFC3339)}
	if h.svc.CheckOverdue() {
		t.Error("checked an hour ago: overdue")
	}
	// The collector's own schedule: due, but a day old only.
	h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-25 * time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(-time.Hour).Format(time.RFC3339)}
	if h.svc.CheckOverdue() {
		t.Error("a day old: overdue")
	}
	h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-49 * time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(-25 * time.Hour).Format(time.RFC3339)}
	if !h.svc.CheckOverdue() {
		t.Error("two days old: not overdue")
	}
	// With automatic updates off it still looks, as the collector would.
	h.store.sw.Consent = domain.ConsentOff
	if !h.svc.CheckOverdue() {
		t.Error("off: not overdue")
	}
	h.store.sw = domain.UpdateSwitches{Consent: domain.ConsentOn, CI: "true"}
	if h.svc.CheckOverdue() {
		t.Error("in CI: overdue")
	}
	if newUpdateHarness(domain.BuildDev, "").svc.CheckOverdue() {
		t.Error("a development build: overdue")
	}
	// On a full disk the check could keep nothing: no process is started.
	full := newUpdateHarness(domain.BuildRelease, "0.3.2")
	full.store.full = errors.New("no space left on device")
	if full.svc.CheckOverdue() {
		t.Error("overdue on a full disk")
	}
}

// dyingReleases panics while it looks for the newest release, as a bug in
// reading GitHub's answer would; the update step recovers the panic, so the
// check never records how it ended. failFirst, when set, is how the first
// check fails instead.
type dyingReleases struct {
	fakeReleases
	failFirst error
}

func (d *dyingReleases) Newest(context.Context) (domain.ReleaseVersion, bool, error) {
	d.calls++
	if d.calls == 1 && d.failFirst != nil {
		return domain.ReleaseVersion{}, false, d.failFirst
	}
	panic("synthetic panic while checking")
}

// A check that dies every time, by a panic or by being stopped, is said
// after a week like a check that fails, by a notice and by doctor, whether
// the collector runs it hourly or commands start it where no collector
// runs, and also when the first check of the run failed temporarily: the
// reason given is that the checks stopped, not that first failure. A check
// that completes leaves nothing behind that says otherwise.
func TestACheckThatDiesIsSaidAfterAWeek(t *testing.T) {
	ctx := context.Background()
	for _, run := range []struct{ driver, first string }{{"the collector", "dies"}, {"commands where no collector runs", "dies"},
		{"the collector", "fails temporarily"}, {"commands where no collector runs", "fails temporarily"}} {
		driver := run.driver + ", the first check " + run.first
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		dying := &dyingReleases{}
		if run.first == "fails temporarily" {
			dying.failFirst = domain.UpdateFailed(domain.OutcomeTemporary, "looking for the newest release", "connection refused")
		}
		v, _ := domain.ParseReleaseVersion("0.3.2")
		h.svc = NewSelfUpdateService(domain.BuildRelease, v, dying, okVerifier{}, h.installer, h.store, func() time.Time { return h.now }, func() time.Duration { return 0 })
		h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-48 * time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(-time.Hour).Format(time.RFC3339),
			LastOutcome: domain.OutcomeUpToDate}
		start := h.now
		var first time.Time
		var text string
		for hour := 0; hour < 30*24; hour++ {
			if run.driver == "the collector" || h.svc.CheckOverdue() {
				func() {
					defer func() { _ = recover() }()
					h.svc.Automatic(ctx)
				}()
			}
			if got := h.svc.Notice(ctx); strings.Contains(got, "has not been able to check for updates since") && first.IsZero() {
				first, text = h.now, got
			}
			h.now = h.now.Add(time.Hour)
		}
		if dying.calls < 10 {
			t.Errorf("%s: only %d checks started", driver, dying.calls)
		}
		if first.IsZero() {
			t.Errorf("%s: no notice in 30 days (state %+v)", driver, h.store.state)
		} else if first.Sub(start) < 7*24*time.Hour || first.Sub(start) > 8*24*time.Hour {
			t.Errorf("%s: the notice came %s after the first check died: %q", driver, first.Sub(start), text)
		}
		if !strings.Contains(text, "stopped before it ended") || strings.Contains(text, "connection refused") {
			t.Errorf("%s: %q", driver, text)
		}
		said := false
		for _, f := range domain.UpdateFindings(h.svc.Facts(ctx)) {
			said = said || (f.Code == "cxt-update-failing" && strings.Contains(f.What, "no update check has completed since "+start.Format("2006-01-02")) &&
				strings.Contains(f.What, "stopped before it ended"))
		}
		if !said {
			t.Errorf("%s: doctor does not say it: %+v", driver, domain.UpdateFindings(h.svc.Facts(ctx)))
		}
	}
	// A check that completes, and one that installs, end with nothing
	// counted as not completed; one that fails, with only the failure.
	for _, newest := range []string{"0.3.2", "0.3.3"} {
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		h.releases.newest = newest
		h.svc.Automatic(ctx)
		if h.store.state.FailingSince != "" || h.store.state.UnfinishedSince != "" || h.store.state.LastOutcome == "" {
			t.Errorf("newest %s: %+v", newest, h.store.state)
		}
	}
	fails := newUpdateHarness(domain.BuildRelease, "0.3.2")
	fails.releases.err = domain.UpdateFailed(domain.OutcomeTemporary, "looking for the newest release", "connection refused")
	fails.svc.Automatic(ctx)
	if fails.store.state.FailingSince == "" || fails.store.state.UnfinishedSince != "" {
		t.Errorf("a check that failed: %+v", fails.store.state)
	}
	// A check that is running is not taken for one that stopped: the
	// reason is the last failure's until it has run longer than any check.
	fails.now = fails.now.Add(8 * 24 * time.Hour)
	running := fails.store.state
	running.UnfinishedSince = fails.now.Add(-time.Minute).Format(time.RFC3339)
	fails.store.state = running
	if got := fails.svc.Facts(ctx).NotCompletedReason; !strings.Contains(got, "connection refused") {
		t.Errorf("while a check runs: %q", got)
	}
	fails.now = fails.now.Add(time.Hour)
	if got := fails.svc.Facts(ctx).NotCompletedReason; !strings.Contains(got, "stopped before it ended") {
		t.Errorf("an hour after a check started that never ended: %q", got)
	}
	// A rollback that stands for the check due leaves it as it was.
	rb := newUpdateHarness(domain.BuildRelease, "0.3.3")
	rb.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "0.3.2", To: "0.3.3", At: rb.now.Add(-time.Hour).Format(time.RFC3339), Automatic: true},
		Previous: &domain.UpdatePrevious{Version: "0.3.2"}}
	rb.svc.NoteCrash("collector")
	rb.svc.NoteCrash("collector")
	if !rb.svc.Automatic(ctx) || rb.store.state.FailingSince != "" || rb.store.state.UnfinishedSince != "" {
		t.Errorf("after the rollback: %+v", rb.store.state)
	}
}

// A rollback that failed while automatic updates were on is said by its own
// notice and finding; once they are turned off, cxt does not also say that
// it did not try.
func TestAFailedRollbackIsNotSaidAsNotTried(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "9.9.9")
	h.releases.newest = "9.9.9"
	h.installer.restoreErr = errors.New("the previous program is gone")
	h.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "1.0.0", To: "9.9.9", At: h.now.Add(-time.Hour).Format(time.RFC3339)},
		Previous: &domain.UpdatePrevious{Version: "1.0.0"}, LastCheck: h.now.Format(time.RFC3339), NextCheck: h.now.Add(20 * time.Hour).Format(time.RFC3339)}
	h.svc.NoteCrash("collector")
	h.svc.NoteCrash("hook")
	h.svc.Automatic(ctx)
	if h.installer.restores != 1 || h.store.state.RollbackFailed == nil {
		t.Fatalf("the rollback was not tried: %+v", h.store.state)
	}
	if got := h.svc.Notice(ctx); !strings.Contains(got, "could not put 1.0.0 back") {
		t.Fatalf("notice while on: %q", got)
	}
	if err := h.svc.SetConsent(ctx, domain.ConsentOff); err != nil {
		t.Fatal(err)
	}
	for _, sw := range []domain.UpdateSwitches{{Consent: domain.ConsentOff}, {Consent: domain.ConsentOff, Env: "off"}} {
		h.store.sw = sw
		h.now = h.now.Add(time.Hour)
		h.svc.Automatic(ctx)
		if got := h.svc.Notice(ctx); strings.Contains(got, "did not put 1.0.0 back by itself") {
			t.Errorf("%+v: the crash notice says cxt did not try: %q", sw, got)
		}
		facts := h.svc.Facts(ctx)
		var about []domain.SegmentFinding
		for _, f := range domain.UpdateFindings(facts) {
			if strings.Contains(f.What, "crashed twice") {
				about = append(about, f)
			}
		}
		if facts.Crashed || len(about) != 1 || !strings.Contains(about[0].What, "could not put 1.0.0 back") || about[0].Fix != "cxt update" {
			t.Errorf("%+v: doctor: crashed %v, %+v", sw, facts.Crashed, about)
		}
	}
	if h.installer.restores != 1 {
		t.Errorf("%d restores with automatic updates off", h.installer.restores)
	}
}

// A clock that was ahead when a check ran is corrected for: a last check
// dated in the future starts the check at the next command, and a run of
// failures dated in the future counts from now, so that the retries back off
// and the notice comes after a week.
func TestAClockThatWasAheadIsCorrectedFor(t *testing.T) {
	ctx := context.Background()
	ahead := newUpdateHarness(domain.BuildRelease, "0.3.2")
	later := ahead.now.Add(30 * 24 * time.Hour)
	ahead.store.state = domain.UpdateState{Version: 1, LastCheck: later.Format(time.RFC3339), NextCheck: later.Add(24 * time.Hour).Format(time.RFC3339), LastOutcome: domain.OutcomeUpToDate}
	if !ahead.svc.CheckOverdue() {
		t.Error("a last check 30 days ahead: no check is started")
	}
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.releases.err = domain.UpdateFailed(domain.OutcomeTemporary, "looking for the newest release", "GitHub answered 403 Forbidden")
	year := h.now.Add(365 * 24 * time.Hour).Format(time.RFC3339)
	h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-2 * time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(-time.Minute).Format(time.RFC3339),
		LastOutcome: domain.OutcomeTemporary, FailingSince: year}
	start := h.now
	var first time.Time
	for hour := 0; hour < 30*24; hour++ {
		h.svc.Automatic(ctx)
		if got := h.svc.Notice(ctx); strings.Contains(got, "has not been able to check for updates since") && first.IsZero() {
			first = h.now
		}
		h.now = h.now.Add(time.Hour)
	}
	if h.store.state.FailingSince != start.Format(time.RFC3339) {
		t.Errorf("failing since %s, want %s", h.store.state.FailingSince, start.Format(time.RFC3339))
	}
	if h.releases.calls > 24+29*4+4 {
		t.Errorf("%d checks in 30 days: no back-off", h.releases.calls)
	}
	if first.IsZero() {
		t.Error("no notice in 30 days of failures")
	} else if first.Sub(start) > 8*24*time.Hour {
		t.Errorf("the notice came %s after the failures began", first.Sub(start))
	}
}

// Where no collector runs, a command starts the check at once when it is due
// early: after a yes, after the server asked for a newer cxt, for the retry
// of a check that could not be completed, and for the rollback after
// crashes. The ordinary daily check waits for two days without one.
func TestEarlyChecksStartWhereNoCollectorRuns(t *testing.T) {
	ctx := context.Background()
	// A look found 0.3.3 while nobody had answered; a yes two hours later.
	yes := newUpdateHarness(domain.BuildRelease, "0.3.2")
	yes.store.sw.Consent = domain.ConsentUnanswered
	yes.svc.Automatic(ctx)
	yes.now = yes.now.Add(2 * time.Hour)
	if yes.svc.CheckOverdue() {
		t.Error("overdue two hours after a look, before any answer")
	}
	if err := yes.svc.SetConsent(ctx, domain.ConsentOn); err != nil {
		t.Fatal(err)
	}
	if !yes.svc.CheckOverdue() || !yes.svc.Automatic(ctx) || yes.installer.installs != 1 {
		t.Errorf("a yes: no check at the next command (installs %d)", yes.installer.installs)
	}
	// The server asked, ten hours after a check that found nothing newer.
	asked := newUpdateHarness(domain.BuildRelease, "0.3.2")
	asked.store.state = domain.UpdateState{Version: 1, LastCheck: asked.now.Add(-10 * time.Hour).Format(time.RFC3339), NextCheck: asked.now.Add(14 * time.Hour).Format(time.RFC3339),
		LastOutcome: domain.OutcomeUpToDate, Newest: "0.3.2"}
	if asked.svc.CheckOverdue() {
		t.Error("overdue ten hours after a check")
	}
	asked.svc.NoteServerCode("cxt_upgrade_required")
	if !asked.svc.CheckOverdue() || !asked.svc.Automatic(ctx) || asked.installer.installs != 1 {
		t.Errorf("the server asked: no check at the next command (installs %d)", asked.installer.installs)
	}
	// A check that could not be completed is tried again an hour later.
	retry := newUpdateHarness(domain.BuildRelease, "0.3.2")
	retry.releases.err = domain.UpdateFailed(domain.OutcomeTemporary, "looking for the newest release", "connection refused")
	retry.svc.Automatic(ctx)
	retry.now = retry.now.Add(30 * time.Minute)
	if retry.svc.CheckOverdue() {
		t.Error("the retry is overdue before it is due")
	}
	retry.now = retry.now.Add(31 * time.Minute)
	if !retry.svc.CheckOverdue() {
		t.Error("the retry of a check that could not be completed is not started")
	}
	// The version cxt installed crashed twice: the rollback is due.
	crashed := newUpdateHarness(domain.BuildRelease, "0.3.3")
	crashed.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "0.3.2", To: "0.3.3", At: crashed.now.Add(-time.Hour).Format(time.RFC3339), Automatic: true},
		Previous: &domain.UpdatePrevious{Version: "0.3.2"}, LastCheck: crashed.now.Add(-time.Hour).Format(time.RFC3339), NextCheck: crashed.now.Add(23 * time.Hour).Format(time.RFC3339),
		LastOutcome: domain.OutcomeInstalled}
	crashed.svc.NoteCrash("hook")
	if crashed.svc.CheckOverdue() {
		t.Error("overdue after one crash")
	}
	crashed.svc.NoteCrash("hook")
	if !crashed.svc.CheckOverdue() || !crashed.svc.Automatic(ctx) || crashed.installer.restores != 1 {
		t.Errorf("the rollback: no check at the next command (restores %d)", crashed.installer.restores)
	}
	// The ordinary daily check is the collector's for two days.
	daily := newUpdateHarness(domain.BuildRelease, "0.3.2")
	daily.store.state = domain.UpdateState{Version: 1, LastCheck: daily.now.Add(-25 * time.Hour).Format(time.RFC3339), NextCheck: daily.now.Add(-time.Hour).Format(time.RFC3339),
		LastOutcome: domain.OutcomeUpToDate}
	if daily.svc.CheckOverdue() {
		t.Error("the daily check a day after the last: overdue")
	}
}

// A version cxt installed that crashed twice while automatic updates are off
// is said once after a command, however they are off: also by
// CXT_AUTO_UPDATE=off, in CI or by /etc/cxt/update.json, where the update
// step does not run at all.
func TestTheCrashIsSaidHoweverAutomaticUpdatesAreOff(t *testing.T) {
	ctx := context.Background()
	for name, sw := range map[string]domain.UpdateSwitches{
		"answered no":         {Consent: domain.ConsentOff},
		"CXT_AUTO_UPDATE=off": {Consent: domain.ConsentOn, Env: "off"},
		"CI":                  {Consent: domain.ConsentOn, CI: "true"},
		"/etc off":            {Consent: domain.ConsentOn, SystemOff: true},
	} {
		h := newUpdateHarness(domain.BuildRelease, "9.9.9")
		h.store.sw = sw
		h.releases.newest = "9.9.9"
		h.store.state = domain.UpdateState{Version: 1, Installed: &domain.UpdateInstalled{From: "1.0.0", To: "9.9.9", At: h.now.Add(-time.Hour).Format(time.RFC3339)},
			Previous: &domain.UpdatePrevious{Version: "1.0.0"}, LastCheck: h.now.Format(time.RFC3339), NextCheck: h.now.Add(20 * time.Hour).Format(time.RFC3339)}
		h.svc.NoteCrash("collector")
		h.svc.NoteCrash("hook")
		h.svc.Automatic(ctx)
		if got := h.svc.Notice(ctx); !strings.Contains(got, "9.9.9 crashed twice") || !strings.Contains(got, "cxt update --undo") {
			t.Errorf("%s: notice %q", name, got)
		}
		h.now = h.now.Add(25 * time.Hour)
		if got := h.svc.Notice(ctx); strings.Contains(got, "crashed twice") {
			t.Errorf("%s: said again: %q", name, got)
		}
		if h.installer.restores != 0 || !h.svc.Facts(ctx).Crashed {
			t.Errorf("%s: restores %d, facts %+v", name, h.installer.restores, h.svc.Facts(ctx))
		}
	}
}

// A time the server asked at that lies in the future, which a clock that
// was ahead kept, does not count: it makes no check come early and repeats
// no notice, so that where no collector runs, hourly commands start the
// check once in two days, and the collector checks once a day, as without
// it. The check forgets it, so that it does not count once the clock
// reaches it either.
func TestAServerAskDatedInTheFutureDoesNotCount(t *testing.T) {
	ctx := context.Background()
	for _, driver := range []string{"commands where no collector runs", "the collector"} {
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		h.releases.newest = "0.3.2"
		h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(23 * time.Hour).Format(time.RFC3339),
			LastOutcome: domain.OutcomeUpToDate, Newest: "0.3.2", ServerAskedAt: h.now.Add(30 * 24 * time.Hour).Format(time.RFC3339)}
		notices := 0
		for hour := 0; hour < 48; hour++ {
			if driver == "the collector" || h.svc.CheckOverdue() {
				h.svc.Automatic(ctx)
			}
			if got := h.svc.Notice(ctx); strings.Contains(got, "the server may need") || strings.Contains(got, "The server needs") {
				notices++
			}
			h.now = h.now.Add(time.Hour)
		}
		want := 1
		if driver == "the collector" {
			want = 2
		}
		if h.releases.calls != want || notices != 0 {
			t.Errorf("%s: %d checks in 48 hours, want %d; %d server notices", driver, h.releases.calls, want, notices)
		}
		if h.store.state.ServerAskedAt != "" {
			t.Errorf("%s: the check kept the time in the future: %q", driver, h.store.state.ServerAskedAt)
		}
	}
	// A server that asks now is still heard.
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.releases.newest = "0.3.2"
	h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-2 * time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(22 * time.Hour).Format(time.RFC3339),
		LastOutcome: domain.OutcomeUpToDate, Newest: "0.3.2", ServerAskedAt: h.now.Add(48 * time.Hour).Format(time.RFC3339)}
	h.svc.NoteServerCode("cxt_upgrade_required")
	if !h.svc.CheckOverdue() || !strings.Contains(h.svc.Notice(ctx), "the server may need") {
		t.Errorf("a server that asks now is not heard: %+v", h.store.state)
	}
}

// Where cxt installs updates only when a person runs cxt update (Windows),
// the warning that offers `cxt update auto on` is not shown: it would turn
// nothing on.
func TestNoDeclineWarningWhereUpdatesAreManualOnly(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.sw.Consent, h.store.sw.ManualOnly = domain.ConsentOff, domain.WindowsManualOnly
	h.store.state = domain.UpdateState{Version: 1, Newest: "0.3.3"}
	if got := h.svc.Notice(ctx); got == domain.DeclineWarning {
		t.Fatalf("the decline warning on a manual-only system: %q", got)
	}
}

// statementV2For is a format 2 statement of version that lists platforms,
// each with the archive sha256 "a…" and the program sha256 "c…".
func statementV2For(version string, platforms ...string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "cxt-release 2\nversion %s\ntag v%s\nauto-after 2026-12-01T00:00:00Z\n", version, version)
	for _, p := range platforms {
		fmt.Fprintf(&b, "platform %s %s %s %s %s\n", p, domain.ReleaseArchiveNameV2(p), strings.Repeat("a", 64), domain.ReleaseProgramNameV2(p), strings.Repeat("c", 64))
	}
	return []byte(b.String())
}

// A cxt for macOS or Linux reads cxt-release.txt only, as every cxt from
// 0.3.2 on does, and installs the .tar.gz it lists.
func TestMacOSAndLinuxReadFormat1(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.releases.statement2 = statementV2For("0.3.3", "linux_amd64")
	if _, err := h.svc.Install(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Join(h.releases.files, " ") != "cxt-release.txt" || strings.Join(h.releases.assets, " ") != "cxt_linux_amd64.tar.gz" {
		t.Fatalf("read %v, downloaded %v", h.releases.files, h.releases.assets)
	}
	if h.installer.plan.BinarySHA256 != strings.Repeat("b", 64) {
		t.Fatalf("%+v", h.installer.plan)
	}
}

// A cxt for Windows reads cxt-release-2.txt: its own platform line says the
// zip and the sha256s, which `cxt update --check` records.
func TestWindowsReadsFormat2(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.installer.platform = "windows_arm64"
	h.releases.statement2 = statementV2For("0.3.3", "linux_amd64", "windows_amd64", "windows_arm64")
	report, err := h.svc.Check(ctx)
	if err != nil || report.Outcome != domain.OutcomeNewerAvailable || report.NewestSHA256 != strings.Repeat("c", 64) {
		t.Fatalf("%+v %v", report, err)
	}
	if strings.Join(h.releases.files, " ") != "cxt-release-2.txt" || h.store.state.NewestSHA256 != strings.Repeat("c", 64) {
		t.Fatalf("read %v, state %+v", h.releases.files, h.store.state)
	}
	if _, err := h.svc.Install(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Join(h.releases.assets, " ") != "cxt_windows_arm64.zip" ||
		h.installer.plan.ArchiveSHA256 != strings.Repeat("a", 64) || h.installer.plan.BinarySHA256 != strings.Repeat("c", 64) {
		t.Fatalf("downloaded %v, plan %+v", h.releases.assets, h.installer.plan)
	}
}

// A release whose cxt-release-2.txt has no line for this computer has no
// build for it: nothing is installed, and it is no alarm.
func TestWindowsWithoutOwnLineCannotInstallHere(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.installer.platform = "windows_arm64"
	h.releases.statement2 = statementV2For("0.3.3", "linux_amd64", "windows_amd64")
	if report, err := h.svc.Check(ctx); err != nil || report.Outcome != domain.OutcomeNewerAvailable || report.NewestSHA256 != "" {
		t.Fatalf("check: %+v %v", report, err)
	}
	_, err := h.svc.Install(ctx)
	var f *domain.UpdateFailure
	if !errors.As(err, &f) || f.Outcome != domain.OutcomeCannotInstallHere || !strings.Contains(err.Error(), "has no build for windows_arm64") || h.installer.installs != 0 {
		t.Fatalf("%v, %d installs", err, h.installer.installs)
	}
}

// A cxt for Windows never falls back to cxt-release.txt: a release without
// cxt-release-2.txt is unsigned for it, and one whose cxt-release-2.txt is
// format 1 fails verification.
func TestWindowsDoesNotFallBackToFormat1(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.installer.platform = "windows_amd64"
	_, err := h.svc.Check(ctx)
	var f *domain.UpdateFailure
	if !errors.As(err, &f) || f.Outcome != domain.OutcomeUnsigned || strings.Join(h.releases.files, " ") != "cxt-release-2.txt" {
		t.Fatalf("no cxt-release-2.txt: %v, read %v", err, h.releases.files)
	}
	h = newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.installer.platform = "windows_amd64"
	format1, _, _ := h.releases.Statement(ctx, "v0.3.3", domain.ReleaseStatementFilesFor("linux_amd64"))
	h.releases.statement2 = format1
	_, err = h.svc.Check(ctx)
	if !errors.As(err, &f) || f.Outcome != domain.OutcomeVerification || !strings.Contains(err.Error(), `the first line is not "cxt-release 2"`) {
		t.Fatalf("format 1 as cxt-release-2.txt: %v", err)
	}
	// A statement of another release fails verification too.
	h = newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.installer.platform = "windows_amd64"
	h.releases.statement2 = statementV2For("0.3.4", "windows_amd64")
	if _, err := h.svc.Check(ctx); !errors.As(err, &f) || f.Outcome != domain.OutcomeVerification {
		t.Fatalf("a statement of v0.3.4 for v0.3.3: %v", err)
	}
}

// A signed cxt-release-2.txt that requires a feature this cxt does not know
// is for a newer cxt: nothing is installed, and it is no verification alarm.
func TestASignedRequireOfAnUnknownFeatureIsNoAlarm(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.installer.platform = "windows_amd64"
	h.releases.statement2 = append(statementV2For("0.3.3", "windows_amd64"), []byte("require zstd\n")...)
	for name, run := range map[string]func(context.Context) (domain.UpdateReport, error){"check": h.svc.Check, "install": h.svc.Install} {
		_, err := run(ctx)
		var f *domain.UpdateFailure
		if !errors.As(err, &f) || f.Outcome != domain.OutcomeCannotInstallHere || !strings.Contains(err.Error(), `requires "zstd"`) ||
			!strings.Contains(err.Error(), "install it by hand") {
			t.Fatalf("%s: %v", name, err)
		}
		if h.store.state.LastOutcome != domain.OutcomeCannotInstallHere {
			t.Fatalf("%s: recorded %s", name, h.store.state.LastOutcome)
		}
	}
	if h.installer.installs != 0 {
		t.Fatal("installed a release for a newer cxt")
	}
	// The same statement with a broken own line is still an alarm.
	h = newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.installer.platform = "windows_amd64"
	h.releases.statement2 = []byte(strings.Replace(string(statementV2For("0.3.3", "windows_amd64")), " cxt.exe ", " CXT.EXE ", 1))
	if _, err := h.svc.Check(ctx); err == nil || !strings.Contains(err.Error(), "not a platform line") {
		t.Fatalf("a broken own line: %v", err)
	} else {
		var f *domain.UpdateFailure
		if !errors.As(err, &f) || f.Outcome != domain.OutcomeVerification {
			t.Fatalf("a broken own line: %v", err)
		}
	}
}
