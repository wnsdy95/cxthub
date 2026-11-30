package app

import (
	"context"
	"encoding/json"
	"errors"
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
}

func (m *memUpdateStore) Switches() domain.UpdateSwitches { return m.sw }
func (m *memUpdateStore) HomeProblem() string             { return "" }
func (m *memUpdateStore) SetConsent(c domain.UpdateConsent) error {
	m.sw.Consent, m.sw.ConsentDamaged = c, false
	return nil
}
func (m *memUpdateStore) Load() domain.UpdateState { return copyState(m.state) }
func (m *memUpdateStore) Update(_ context.Context, _ bool, change func(*domain.UpdateState) error) error {
	if m.busy {
		return outbound.ErrUpdateBusy
	}
	s := copyState(m.state)
	if err := change(&s); err != nil {
		return err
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
}

func (f *fakeReleases) Newest(context.Context) (domain.ReleaseVersion, bool, error) {
	f.calls++
	if f.err != nil {
		return domain.ReleaseVersion{}, false, f.err
	}
	v, err := domain.ParseReleaseVersion(f.newest)
	return v, err == nil, nil
}
func (f *fakeReleases) Statement(_ context.Context, tag string) ([]byte, [][]byte, error) {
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
func (f *fakeReleases) Archive(context.Context, string, string, io.Writer) error { return nil }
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
}

func (f *fakeInstaller) Inspect(context.Context, bool) domain.ProgramTarget {
	return domain.ProgramTarget{Path: "/home/u/.local/bin/cxt", Platform: "linux_amd64"}
}
func (f *fakeInstaller) Install(_ context.Context, _ domain.ProgramTarget, plan domain.InstallPlan) (domain.InstallReceipt, error) {
	f.installs++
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
	w.store.state = domain.UpdateState{Version: 1, LastReachedAt: w.now.Add(-8 * 24 * time.Hour).Format(time.RFC3339), LastReason: "dial tcp: timeout"}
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
