package domain

import (
	"strings"
	"testing"
	"time"
)

func TestParseUpdateConsent(t *testing.T) {
	for raw, want := range map[string]struct {
		consent UpdateConsent
		damaged bool
	}{
		"on\n": {ConsentOn, false}, "off\n": {ConsentOff, false}, " on ": {ConsentOn, false},
		"": {ConsentOff, true}, "yes\n": {ConsentOff, true}, "\x00\x01": {ConsentOff, true},
	} {
		consent, damaged := ParseUpdateConsent([]byte(raw))
		if consent != want.consent || damaged != want.damaged {
			t.Errorf("%q: %q %v", raw, consent, damaged)
		}
	}
}

// Every off switch stops the daily check; the person's answer decides
// between installing and only looking.
func TestAutomaticUpdateModeEverySwitch(t *testing.T) {
	on := UpdateSwitches{Kind: BuildRelease, Consent: ConsentOn}
	for name, c := range map[string]struct {
		change func(*UpdateSwitches)
		want   UpdateMode
	}{
		"release, answered yes":            {func(*UpdateSwitches) {}, UpdateInstall},
		"not answered yet":                 {func(s *UpdateSwitches) { s.Consent = ConsentUnanswered }, UpdateCheckOnly},
		"answered no":                      {func(s *UpdateSwitches) { s.Consent = ConsentOff }, UpdateCheckOnly},
		"answer file damaged":              {func(s *UpdateSwitches) { s.ConsentDamaged = true }, UpdateCheckOnly},
		"development build":                {func(s *UpdateSwitches) { s.Kind = BuildDev }, UpdateNever},
		"go install build":                 {func(s *UpdateSwitches) { s.Kind = BuildGoInstall }, UpdateCheckOnly},
		"/etc/cxt/update.json off":         {func(s *UpdateSwitches) { s.SystemOff = true }, UpdateNever},
		"CXT_AUTO_UPDATE=off":              {func(s *UpdateSwitches) { s.Env = "off" }, UpdateNever},
		"CXT_AUTO_UPDATE=0":                {func(s *UpdateSwitches) { s.Env = "0" }, UpdateNever},
		"CXT_AUTO_UPDATE=false":            {func(s *UpdateSwitches) { s.Env = "FALSE" }, UpdateNever},
		"CI":                               {func(s *UpdateSwitches) { s.CI = "true" }, UpdateNever},
		"CI=1":                             {func(s *UpdateSwitches) { s.CI = "1" }, UpdateNever},
		"CI=false":                         {func(s *UpdateSwitches) { s.CI = "false" }, UpdateInstall},
		"CI with CXT_AUTO_UPDATE=on":       {func(s *UpdateSwitches) { s.CI, s.Env = "true", "on" }, UpdateInstall},
		"CXT_AUTO_UPDATE=on, not answered": {func(s *UpdateSwitches) { s.Consent, s.Env = ConsentUnanswered, "1" }, UpdateInstall},
		// The person's answer is the switch: no variable another program
		// puts into the environment overrides a no.
		"CXT_AUTO_UPDATE=on, answered no":         {func(s *UpdateSwitches) { s.Consent, s.Env = ConsentOff, "on" }, UpdateCheckOnly},
		"CXT_AUTO_UPDATE=1, answer file damaged":  {func(s *UpdateSwitches) { s.Consent, s.ConsentDamaged, s.Env = ConsentOff, true, "1" }, UpdateCheckOnly},
		"CI and CXT_AUTO_UPDATE=on, answered no":  {func(s *UpdateSwitches) { s.Consent, s.CI, s.Env = ConsentOff, "true", "on" }, UpdateCheckOnly},
		"CI and CXT_AUTO_UPDATE=on, not answered": {func(s *UpdateSwitches) { s.Consent, s.CI, s.Env = ConsentUnanswered, "true", "on" }, UpdateInstall},
		"root":                             {func(s *UpdateSwitches) { s.Root = true }, UpdateNever},
		"root with CXT_AUTO_UPDATE=on":     {func(s *UpdateSwitches) { s.Root, s.Env = true, "on" }, UpdateNever},
		"~/.cxt of another user":           {func(s *UpdateSwitches) { s.StateProblem = "~/.cxt belongs to another user" }, UpdateNever},
		"system off beats CXT_AUTO_UPDATE": {func(s *UpdateSwitches) { s.SystemOff, s.Env = true, "on" }, UpdateNever},
		// Windows: cxt update installs, and nothing does by itself.
		"manual only, answered yes":            {func(s *UpdateSwitches) { s.ManualOnly = WindowsManualOnly }, UpdateCheckOnly},
		"manual only with CXT_AUTO_UPDATE=on":  {func(s *UpdateSwitches) { s.ManualOnly, s.Consent, s.Env = WindowsManualOnly, ConsentUnanswered, "on" }, UpdateCheckOnly},
		"manual only, the policy turns it off": {func(s *UpdateSwitches) { s.ManualOnly, s.SystemOff = WindowsManualOnly, true }, UpdateNever},
	} {
		sw := on
		c.change(&sw)
		got, why := AutomaticUpdateMode(sw)
		if got != c.want {
			t.Errorf("%s: mode %d (%s), want %d", name, got, why, c.want)
		}
		if strings.HasSuffix(name, "answered no") && strings.Contains(name, "CXT_AUTO_UPDATE") && !strings.Contains(why, "does not override") {
			t.Errorf("%s: the reason does not say the variable is overruled: %s", name, why)
		}
		if got != UpdateInstall && why == "" {
			t.Errorf("%s: no reason given", name)
		}
		if strings.HasPrefix(name, "manual only,") && got == UpdateCheckOnly && why != WindowsManualOnly {
			t.Errorf("%s: the reason is %q", name, why)
		}
	}
	// The administrator's switch is named as it is on the system.
	if _, why := AutomaticUpdateMode(UpdateSwitches{Kind: BuildRelease, SystemOff: true, SystemSwitch: SystemPolicyValue}); !strings.Contains(why, SystemPolicyValue) {
		t.Errorf("the policy is not named: %s", why)
	}
	if _, why := AutomaticUpdateMode(UpdateSwitches{Kind: BuildRelease, SystemOff: true}); !strings.Contains(why, SystemSwitchPath) {
		t.Errorf("the file is not named: %s", why)
	}
}

func TestUpdateDueAndNextCheck(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	for name, c := range map[string]struct {
		state UpdateState
		want  bool
	}{
		"never checked":                    {UpdateState{}, true},
		"next check passed":                {UpdateState{LastCheck: at(-25 * time.Hour), NextCheck: at(-time.Hour)}, true},
		"next check ahead":                 {UpdateState{LastCheck: at(-time.Hour), NextCheck: at(23 * time.Hour)}, false},
		"last check in the future":         {UpdateState{LastCheck: at(2 * time.Hour), NextCheck: at(26 * time.Hour)}, true},
		"next check four days ahead":       {UpdateState{LastCheck: at(-time.Hour), NextCheck: at(96 * time.Hour)}, true},
		"server asked after an old check":  {UpdateState{LastCheck: at(-2 * time.Hour), NextCheck: at(22 * time.Hour), ServerAskedAt: at(-time.Minute)}, true},
		"server asked after a fresh check": {UpdateState{LastCheck: at(-10 * time.Minute), NextCheck: at(23 * time.Hour), ServerAskedAt: at(-time.Minute)}, false},
		"server asked before the check":    {UpdateState{LastCheck: at(-2 * time.Hour), NextCheck: at(22 * time.Hour), ServerAskedAt: at(-3 * time.Hour)}, false},
		"damaged times":                    {UpdateState{LastCheck: "yesterday", NextCheck: "tomorrow"}, true},
	} {
		if got := UpdateDue(c.state, now); got != c.want {
			t.Errorf("%s: due %v", name, got)
		}
	}
	jitter := 30 * time.Minute
	for outcome, want := range map[UpdateOutcome]time.Time{
		OutcomeUpToDate:          now.Add(24*time.Hour + jitter),
		OutcomeInstalled:         now.Add(24*time.Hour + jitter),
		OutcomeUnknownSigner:     now.Add(24*time.Hour + jitter),
		OutcomeVerification:      now.Add(24*time.Hour + jitter),
		OutcomeCannotInstallHere: now.Add(24*time.Hour + jitter),
		OutcomeDoesNotStart:      now.Add(24*time.Hour + jitter),
		OutcomeUnsigned:          now.Add(24*time.Hour + jitter),
		OutcomeTemporary:         now.Add(time.Hour),
	} {
		if got := NextUpdateCheck(outcome, now, jitter, time.Time{}); !got.Equal(want) {
			t.Errorf("%s: next %s, want %s", outcome, got, want)
		}
	}
	// A release waiting for its auto-after is looked at again soon after it.
	if got := NextUpdateCheck(OutcomeWaiting, now, jitter, now.Add(5*time.Hour)); !got.Equal(now.Add(5*time.Hour + jitter)) {
		t.Errorf("waiting: %s", got)
	}
	if got := NextUpdateCheck(OutcomeWaiting, now, jitter, now.Add(72*time.Hour)); !got.Equal(now.Add(24*time.Hour + jitter)) {
		t.Errorf("waiting long: %s", got)
	}
}

func TestRollBackAfterCrashes(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	installedAt := now.Add(-48 * time.Hour)
	state := UpdateState{Installed: &UpdateInstalled{From: "0.3.2", To: "0.3.3", At: installedAt.Format(time.RFC3339)},
		Previous: &UpdatePrevious{Version: "0.3.2"}}
	crash := func(where, version string, ago time.Duration) UpdateCrash {
		return UpdateCrash{Where: where, Version: version, At: now.Add(-ago)}
	}
	two := []UpdateCrash{crash("collector", "0.3.3", time.Hour), crash("collector", "0.3.3", 2*time.Hour)}
	if !RollBackAfterCrashes(state, "0.3.3", two, now) {
		t.Error("two collector crashes of the installed version do not roll it back")
	}
	// A version whose agent hooks panic does nothing for the sessions, even
	// though the hook exits 0: it is rolled back as well.
	hooks := []UpdateCrash{crash("hook", "0.3.3", time.Hour), crash("hook", "0.3.3", 2*time.Hour)}
	if !RollBackAfterCrashes(state, "0.3.3", hooks, now) || !RollBackAfterCrashes(state, "0.3.3", []UpdateCrash{hooks[0], two[0]}, now) {
		t.Error("hook crashes of the installed version do not roll it back")
	}
	for name, c := range map[string]struct {
		state   UpdateState
		crashes []UpdateCrash
	}{
		"one crash":                    {state, two[:1]},
		"crashes of another place":     {state, []UpdateCrash{crash("other", "0.3.3", time.Hour), crash("other", "0.3.3", time.Hour)}},
		"crashes of another version":   {state, []UpdateCrash{crash("collector", "0.3.2", time.Hour), crash("collector", "0.3.2", time.Hour)}},
		"crashes before the install":   {state, []UpdateCrash{crash("collector", "0.3.3", 72*time.Hour), crash("collector", "0.3.3", 60*time.Hour)}},
		"installed by hand":            {UpdateState{}, two},
		"no previous program kept":     {UpdateState{Installed: state.Installed}, two},
		"installed more than 7d ago":   {UpdateState{Installed: &UpdateInstalled{To: "0.3.3", At: now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)}, Previous: state.Previous}, two},
		"installed version is another": {UpdateState{Installed: &UpdateInstalled{To: "0.3.4", At: installedAt.Format(time.RFC3339)}, Previous: state.Previous}, two},
	} {
		if RollBackAfterCrashes(c.state, "0.3.3", c.crashes, now) {
			t.Errorf("%s: rolled back", name)
		}
	}
	log := UpdateCrashLine("collector", "0.3.3", now) + "garbage\n" + UpdateCrashLine("hook", "0.3.3", now)
	if crashes := ParseUpdateCrashes([]byte(log)); len(crashes) != 2 || crashes[0].Where != "collector" || !crashes[1].At.Equal(now) {
		t.Errorf("%+v", crashes)
	}
}

func TestUpdateFindings(t *testing.T) {
	base := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, Path: "/home/u/.local/bin/cxt", Mode: UpdateInstall, State: UpdateState{Newest: "0.3.3"}}
	codes := func(f UpdateFacts) string {
		var out []string
		for _, finding := range UpdateFindings(f) {
			out = append(out, finding.Code)
		}
		return strings.Join(out, ",")
	}
	if got := codes(base); got != "cxt-update-available" {
		t.Errorf("newer release: %s", got)
	}
	upToDate := base
	upToDate.State.Newest = "0.3.2"
	if got := codes(upToDate); got != "" {
		t.Errorf("up to date: %s", got)
	}
	failing := base
	failing.State.LastOutcome = OutcomeVerification
	if got := codes(failing); got != "cxt-update-failing" {
		t.Errorf("verification failed: %s", got)
	}
	cannot := base
	cannot.CannotInstall = "/usr/local/bin/cxt belongs to another user"
	if got := codes(cannot); got != "cxt-update-failing" {
		t.Errorf("cannot install: %s", got)
	}
	several := upToDate
	several.LastCollectorPath, several.HookScriptPath = "/usr/local/bin/cxt", "/home/u/.local/bin/cxt"
	if got := codes(several); got != "cxt-several-binaries" {
		t.Errorf("several binaries: %s", got)
	}
	same := upToDate
	same.LastCollectorPath, same.HookScriptPath = base.Path, "cxt"
	if got := codes(same); got != "" {
		t.Errorf("one binary: %s", got)
	}
	rosetta := upToDate
	rosetta.Rosetta = true
	if got := codes(rosetta); got != "cxt-rosetta" {
		t.Errorf("rosetta: %s", got)
	}
	rolled := upToDate
	rolled.State.LastOutcome = OutcomeRolledBack
	if got := codes(rolled); got != "cxt-update-failing" {
		t.Errorf("rolled back: %s", got)
	}
	notRolled := upToDate
	notRolled.State.RollbackFailed = &UpdateRollbackFailure{Version: "0.3.2", Previous: "0.3.1", Reason: "the previous program is not kept any more"}
	if got := codes(notRolled); got != "cxt-update-failing" {
		t.Errorf("rollback failed: %s", got)
	}
	notRolled.Running = "0.3.3"
	if got := codes(notRolled); got != "" {
		t.Errorf("a rollback failure of another version: %s", got)
	}
	switchNote := upToDate
	switchNote.SystemNote = "does not belong to root, so it is ignored"
	if got := UpdateFindings(switchNote); len(got) != 1 || got[0].Code != "cxt-update-switch" || !strings.Contains(got[0].What, "/etc/cxt/update.json: does not belong to root") {
		t.Errorf("system switch note: %+v", got)
	}
	// A release cxt cannot install itself is pointed at the install script
	// pinned to the verified tag and program, never at whatever is latest.
	cannot.State.NewestSHA256 = strings.Repeat("ab", 32)
	if got := UpdateFindings(cannot); len(got) != 1 || got[0].Fix != "curl -fsSL "+InstallScriptURL+" | CXT_VERSION=v0.3.3 CXT_SHA256="+strings.Repeat("ab", 32)+" sh" {
		t.Errorf("cannot install fix: %+v", got)
	}
	// A failed verification names the release it was about and is never
	// pointed at an install command.
	failing.State.LastOutcome, failing.State.LastNewest, failing.State.LastReason = OutcomeUnknownSigner, "0.3.4", "statement signature: signed by SHA256:x"
	if got := UpdateFindings(failing); len(got) != 1 || !strings.Contains(got[0].What, "did not install 0.3.4") || strings.Contains(got[0].Fix, "install") && !strings.Contains(got[0].Fix, "--check") {
		t.Errorf("unknown signer: %+v", got)
	}
	in := SegmentDiagnosisInput{Now: time.Now(), SetUp: true, AutoOn: true, Connected: true, Update: &failing}
	diagnosis := DiagnoseSegments(in)
	found := false
	for _, f := range diagnosis.Findings {
		found = found || f.Code == "cxt-update-failing"
	}
	if !found || !strings.Contains(strings.Join(diagnosis.Checked, ","), "cxt-update") {
		t.Errorf("doctor does not carry the update findings: %+v", diagnosis)
	}
}

func TestUpdateNoticeTexts(t *testing.T) {
	text := InstalledNotice(UpdateInstalled{From: "0.3.2", To: "0.3.3", Path: "/home/u/.local/bin/cxt", ArchSwitched: true})
	for _, want := range []string{"from 0.3.2 to 0.3.3", "/home/u/.local/bin/cxt", "releases/tag/v0.3.3", "cxt update --undo", "Apple silicon"} {
		if !strings.Contains(text, want) {
			t.Errorf("installed notice lacks %q: %s", want, text)
		}
	}
	if !strings.Contains(DeclineWarning, "cxt update auto on") || !strings.Contains(DeclineWarning, "session uploads can stop") {
		t.Errorf("decline warning: %s", DeclineWarning)
	}
	if !strings.HasSuffix(ConsentQuestion, "[Y/n] ") {
		t.Errorf("question: %q", ConsentQuestion)
	}
	if text := FailureNotice("linux", OutcomeDoesNotStart, "0.3.3", "0.3.2", "", "killed, on macOS 12.7", ""); strings.Contains(text, "SECURITY") {
		t.Errorf("a program that does not start is no security matter: %s", text)
	}
	if text := FailureNotice("linux", OutcomeVerification, "0.3.3", "0.3.2", "", "archive checksum", ""); !strings.Contains(text, "SECURITY.md") {
		t.Errorf("a failed verification is: %s", text)
	}
	// A release signed by a key cxt does not trust is never pointed at an
	// install path: the install script would install whatever is latest.
	unknown := FailureNotice("linux", OutcomeUnknownSigner, "0.4.0", "0.3.2", "", "statement signature: signed by SHA256:abc, a key this cxt does not trust", strings.Repeat("ab", 32))
	for _, bad := range []string{"curl", "distrib/install", "probably", "key change", "Install it"} {
		if strings.Contains(unknown, bad) {
			t.Errorf("the unknown-signer notice says %q: %s", bad, unknown)
		}
	}
	for _, want := range []string{"did not install 0.4.0", "not signed by a cxt release key", "SHA256:abc", "Nothing was changed", "Do not run the install script for it",
		ReleaseKeysURL, "report it privately to the cxthub owner"} {
		if !strings.Contains(unknown, want) {
			t.Errorf("the unknown-signer notice lacks %q: %s", want, unknown)
		}
	}
	program := strings.Repeat("cd", 32)
	cannot := FailureNotice("linux", OutcomeCannotInstallHere, "0.3.3", "0.3.2", "/usr/local/bin/cxt", "/usr/local/bin/cxt belongs to another user", program)
	if !strings.Contains(cannot, "| CXT_VERSION=v0.3.3 CXT_SHA256="+program+" sh") || strings.Contains(cannot, InstallScriptLine) {
		t.Errorf("cannot install here is not pinned to the verified release: %s", cannot)
	}
	// Without a verified sha256 there is no install command at all.
	if line := PinnedInstallLine("linux", "0.3.3", ""); line != "" {
		t.Errorf("without the program's sha256: %s", line)
	}
	if line := PinnedInstallLine("linux", "0.3.3", "ABC"); line != "" {
		t.Errorf("a malformed sha256: %s", line)
	}
	if text := FailureNotice("linux", OutcomeCannotInstallHere, "0.3.3", "0.3.2", "/usr/local/bin/cxt", "it is root's", ""); strings.Contains(text, "curl") || strings.Contains(text, "CXT_VERSION") {
		t.Errorf("cannot install here without a verified program names a command: %s", text)
	}
	if text := NotReachedNotice("2026-12-01", "downloading cxt-release.txt: GitHub answered 403 Forbidden", "9.9.9"); !strings.Contains(text, "since 2026-12-01") || !strings.Contains(text, "names 9.9.9 as the newest release") || strings.Contains(text, "curl") {
		t.Errorf("not reached: %s", text)
	}
	if text := CrashedNotice("0.3.3", "0.3.2"); !strings.Contains(text, "did not put 0.3.2 back") || !strings.Contains(text, "cxt update --undo") || strings.Contains(text, "installs a fixed release") {
		t.Errorf("crashed while off: %s", text)
	}
	if text := RollbackFailedNotice("0.3.3", "0.3.2", "the previous program is not kept any more"); !strings.Contains(text, "could not put 0.3.2 back") || !strings.Contains(text, IssuesURL) {
		t.Errorf("rollback failed notice: %s", text)
	}
}

// The crash log keeps what the rollback can still use: the last seven days,
// and at most the newest 64 lines of each place, so that a flood of hook
// panics never pushes out the collector's.
func TestPruneUpdateCrashes(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	var crashes []UpdateCrash
	crashes = append(crashes, UpdateCrash{Where: "collector", Version: "0.3.3", At: now.Add(-8 * 24 * time.Hour)})
	crashes = append(crashes, UpdateCrash{Where: "collector", Version: "0.3.3", At: now.Add(-3 * time.Hour)})
	for i := 0; i < 2000; i++ {
		crashes = append(crashes, UpdateCrash{Where: "hook", Version: "0.3.3", At: now.Add(-2*time.Hour + time.Duration(i)*time.Second)})
	}
	crashes = append(crashes, UpdateCrash{Where: "collector", Version: "0.3.3", At: now.Add(-time.Minute)})
	kept := PruneUpdateCrashes(crashes, now)
	hooks, collectors := 0, 0
	for _, c := range kept {
		switch c.Where {
		case "hook":
			hooks++
		case "collector":
			collectors++
			if now.Sub(c.At) > 7*24*time.Hour {
				t.Errorf("a crash older than seven days is kept: %v", c.At)
			}
		}
	}
	if hooks != 64 || collectors != 2 {
		t.Fatalf("kept %d hook and %d collector crashes", hooks, collectors)
	}
	if last := kept[len(kept)-1]; last.Where != "collector" || !last.At.Equal(now.Add(-time.Minute)) {
		t.Errorf("the order changed: %+v", last)
	}
	if kept[1].Where != "hook" || !kept[1].At.Equal(now.Add(-2*time.Hour+1936*time.Second)) {
		t.Errorf("not the newest hook crashes: %+v", kept[1])
	}
}

func TestRollbackRetryDue(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	failed := func(version string, ago time.Duration) UpdateState {
		return UpdateState{RollbackFailed: &UpdateRollbackFailure{Version: version, At: now.Add(-ago).Format(time.RFC3339)}}
	}
	for name, c := range map[string]struct {
		state UpdateState
		want  bool
	}{
		"never failed":             {UpdateState{}, true},
		"failed an hour ago":       {failed("0.3.3", time.Hour), false},
		"failed a day ago":         {failed("0.3.3", 25*time.Hour), true},
		"failed for another":       {failed("0.3.2", time.Hour), true},
		"failed in the future":     {failed("0.3.3", -2*time.Hour), true},
		"failed at a damaged time": {UpdateState{RollbackFailed: &UpdateRollbackFailure{Version: "0.3.3", At: "x"}}, true},
	} {
		if got := RollbackRetryDue(c.state, "0.3.3", now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// A temporary failure is tried again an hour later, and six hours later once
// the failures have lasted a day.
func TestTemporaryRetry(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	for since, want := range map[string]time.Duration{"": time.Hour, at(-2 * time.Hour): time.Hour, at(-25 * time.Hour): 6 * time.Hour, at(time.Hour): time.Hour, "garbage": time.Hour} {
		if got := TemporaryRetry(since, now); !got.Equal(now.Add(want)) {
			t.Errorf("failing since %q: next %s, want +%s", since, got, want)
		}
	}
	for name, c := range map[string]struct {
		state UpdateState
		want  bool
	}{
		"never checked":     {UpdateState{}, true},
		"checked a day ago": {UpdateState{LastCheck: at(-25 * time.Hour), NextCheck: at(-time.Hour)}, false},
		"two days ago":      {UpdateState{LastCheck: at(-49 * time.Hour), NextCheck: at(-25 * time.Hour)}, true},
		"not due":           {UpdateState{LastCheck: at(-49 * time.Hour), NextCheck: at(time.Hour)}, false},
	} {
		if got := UpdateOverdue(c.state, now); got != c.want {
			t.Errorf("overdue, %s: %v", name, got)
		}
	}
}

// Each kind of build reads only what its own checks found, and what doctor
// says without a verified statement names no install command.
func TestUpdateFindingsByKind(t *testing.T) {
	release := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, Path: "/usr/local/bin/cxt", Mode: UpdateInstall,
		CannotInstall: "/usr/local/bin/cxt belongs to another user", State: UpdateState{ModuleNewest: "9.9.9"}}
	if got := UpdateFindings(release); len(got) != 0 {
		t.Errorf("a release build reads the module check: %+v", got)
	}
	goBuild := release
	goBuild.Kind = BuildGoInstall
	if got := UpdateFindings(goBuild); len(got) != 1 || got[0].Code != "cxt-update-available" || got[0].Fix != GoInstallLine {
		t.Errorf("go install build: %+v", got)
	}
	release.State = UpdateState{Newest: "0.3.3"}
	if got := UpdateFindings(release); len(got) != 1 || got[0].Fix != "cxt update --check" {
		t.Errorf("cannot install without a verified program: %+v", got)
	}
	full := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, WriteProblem: "cxt cannot write /home/u/.cxt: no space left on device"}
	if got := UpdateFindings(full); len(got) != 1 || got[0].Code != "cxt-update-failing" || !strings.Contains(got[0].What, "no space left") {
		t.Errorf("write problem: %+v", got)
	}
	crashed := UpdateFacts{Running: "0.3.3", Kind: BuildRelease, Mode: UpdateCheckOnly, Crashed: true, State: UpdateState{Previous: &UpdatePrevious{Version: "0.3.2"}}}
	if got := UpdateFindings(crashed); len(got) != 1 || got[0].Fix != "cxt update --undo" || !strings.Contains(got[0].Why, "did not put 0.3.2 back") {
		t.Errorf("crashed while off: %+v", got)
	}
}

// A command a person runs starts the check at once when it is due early: a
// yes cleared the next check, the server asked for a newer cxt, a check that
// could not be completed is due again, or the clock moved, also when the
// last check is dated in the future. The ordinary daily check waits until
// none has run for two days, since a collector makes it where one runs.
func TestUpdateOverdueForEarlyReasons(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	day := 24 * time.Hour
	for name, c := range map[string]struct {
		state UpdateState
		want  bool
	}{
		"a yes after a look an hour ago":                {UpdateState{LastCheck: at(-time.Hour), LastOutcome: OutcomeNewerAvailable}, true},
		"the server asked after a check two hours old":  {UpdateState{LastCheck: at(-2 * time.Hour), NextCheck: at(22 * time.Hour), LastOutcome: OutcomeUpToDate, ServerAskedAt: at(-time.Minute)}, true},
		"the server asked after a check of ten minutes": {UpdateState{LastCheck: at(-10 * time.Minute), NextCheck: at(23 * time.Hour), ServerAskedAt: at(-time.Minute)}, false},
		"the retry of a check that was not completed":   {UpdateState{LastCheck: at(-time.Hour), NextCheck: at(-time.Minute), LastOutcome: OutcomeTemporary}, true},
		"a retry that is not due yet":                   {UpdateState{LastCheck: at(-30 * time.Minute), NextCheck: at(30 * time.Minute), LastOutcome: OutcomeTemporary}, false},
		"the daily check, a day after the last":         {UpdateState{LastCheck: at(-25 * time.Hour), NextCheck: at(-time.Hour), LastOutcome: OutcomeUpToDate}, false},
		"the daily check, two days after the last":      {UpdateState{LastCheck: at(-49 * time.Hour), NextCheck: at(-25 * time.Hour), LastOutcome: OutcomeUpToDate}, true},
		"a release waiting, a day after the last":       {UpdateState{LastCheck: at(-25 * time.Hour), NextCheck: at(-time.Hour), LastOutcome: OutcomeWaiting}, false},
		"a last check thirty days ahead":                {UpdateState{LastCheck: at(30 * day), NextCheck: at(30*day + time.Hour), LastOutcome: OutcomeUpToDate}, true},
		"a failed last check thirty days ahead":         {UpdateState{LastCheck: at(30 * day), NextCheck: at(30*day + time.Hour), LastOutcome: OutcomeTemporary, FailingSince: at(30 * day)}, true},
		"a last check thirty seconds ahead":             {UpdateState{LastCheck: at(30 * time.Second), NextCheck: at(24 * time.Hour), LastOutcome: OutcomeUpToDate}, false},
		"a next check four days ahead":                  {UpdateState{LastCheck: at(-time.Hour), NextCheck: at(4 * day), LastOutcome: OutcomeUpToDate}, true},
		"the server asked thirty days ahead":            {UpdateState{LastCheck: at(-time.Hour), NextCheck: at(23 * time.Hour), LastOutcome: OutcomeUpToDate, ServerAskedAt: at(30 * day)}, false},
		"the server asked thirty seconds ahead":         {UpdateState{LastCheck: at(-time.Hour), NextCheck: at(23 * time.Hour), LastOutcome: OutcomeUpToDate, ServerAskedAt: at(30 * time.Second)}, true},
	} {
		if got := UpdateOverdue(c.state, now); got != c.want {
			t.Errorf("%s: overdue %v, want %v", name, got, c.want)
		}
		if c.want && !UpdateDue(c.state, now) {
			t.Errorf("%s: overdue but not due", name)
		}
	}
}

// Doctor says when no check has completed for a week, also when the last
// check that started never recorded how it ended.
func TestUpdateFindingsWhenNoCheckCompletes(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	for since, want := range map[string]bool{"": false, now.Add(-6 * 24 * time.Hour).Format(time.RFC3339): false,
		now.Add(-8 * 24 * time.Hour).Format(time.RFC3339): true, "garbage": false} {
		if _, _, ok := ChecksNotCompleted(UpdateState{FailingSince: since}, now); ok != want {
			t.Errorf("failing since %q: %v", since, ok)
		}
	}
	died := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, Mode: UpdateInstall, NotCompletedSince: "2026-12-04",
		NotCompletedReason: "the check stopped before it ended (it crashed or was stopped)", State: UpdateState{LastOutcome: OutcomeUpToDate}}
	got := UpdateFindings(died)
	if len(got) != 1 || got[0].Code != "cxt-update-failing" || !got[0].Problem || got[0].Fix != "cxt update --check" ||
		!strings.Contains(got[0].What, "since 2026-12-04") || !strings.Contains(got[0].What, "stopped before it ended") {
		t.Errorf("a check that dies: %+v", got)
	}
	failing := died
	failing.NotCompletedReason = "looking for the newest release: GitHub answered 403 Forbidden"
	if got := UpdateFindings(failing); len(got) != 1 || !strings.Contains(got[0].What, "403 Forbidden") {
		t.Errorf("a check that fails: %+v", got)
	}
	if got := UpdateFindings(UpdateFacts{Running: "0.3.2", Kind: BuildRelease, Mode: UpdateInstall}); len(got) != 0 {
		t.Errorf("checks complete: %+v", got)
	}
}

// No check has completed because they stopped before they ended when a
// check saved as started has not said how it ended for longer than any
// check runs, also when the run began with a check that failed for a
// reason of its own; a check that is running now is not taken for one that
// stopped, and the reason of the last failure is given.
func TestWhyNoCheckHasCompleted(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	week := 8 * 24 * time.Hour
	blip := "looking for the newest release: connection refused"
	stopped := "the check stopped before it ended (it crashed or was stopped)"
	failed := func(unfinished string) UpdateState {
		return UpdateState{FailingSince: at(-week), UnfinishedSince: unfinished, LastOutcome: OutcomeTemporary, LastReason: blip}
	}
	for name, c := range map[string]struct {
		state UpdateState
		want  string
	}{
		"the checks fail":                         {failed(""), blip},
		"they died after one that failed":         {failed(at(-week + time.Hour)), stopped},
		"one died an hour ago, after failures":    {failed(at(-time.Hour)), stopped},
		"one is running now, after failures":      {failed(at(-time.Minute)), blip},
		"one started by a clock that was ahead":   {failed(at(30 * 24 * time.Hour)), stopped},
		"they died after one that completed":      {UpdateState{FailingSince: at(-week), UnfinishedSince: at(-week), LastOutcome: OutcomeUpToDate}, stopped},
		"no start kept, after one that completed": {UpdateState{FailingSince: at(-week), LastOutcome: OutcomeUpToDate}, stopped},
	} {
		since, reason, ok := ChecksNotCompleted(c.state, now)
		if !ok || !since.Equal(now.Add(-week)) || reason != c.want {
			t.Errorf("%s: %v %s %q, want %q", name, ok, since, reason, c.want)
		}
	}
}

// A release that the last check refused, unknown signer, no signed
// statement at all or failed verification, is a doctor problem while it is
// newer than the running cxt, also when no newer release ever verified and
// automatic updates only look; it names no install command. A go install
// build never reads it.
func TestARefusedReleaseIsADoctorProblemWithoutAVerifiedOne(t *testing.T) {
	for _, outcome := range []UpdateOutcome{OutcomeUnknownSigner, OutcomeUnsigned, OutcomeVerification} {
		f := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, Mode: UpdateCheckOnly, Off: "automatic updates are turned off (cxt update auto on)",
			State: UpdateState{LastNewest: "0.3.3", LastOutcome: outcome, LastReason: "statement signature: signed by SHA256:x, a key this cxt does not trust"}}
		got := UpdateFindings(f)
		if len(got) != 1 || got[0].Code != "cxt-update-failing" || !got[0].Problem || !strings.Contains(got[0].What, "cxt did not install 0.3.3") ||
			got[0].Fix != "cxt update --check" || strings.Contains(got[0].Why, "curl") || !strings.Contains(got[0].Why, "SECURITY.md") {
			t.Errorf("%s: %+v", outcome, got)
			continue
		}
		// The key's fingerprint, or the check that failed; a release with no
		// signature has neither.
		if outcome != OutcomeUnsigned && !strings.Contains(got[0].What, "SHA256:x") {
			t.Errorf("%s does not say why: %+v", outcome, got)
		}
		if outcome == OutcomeUnsigned && !strings.Contains(got[0].What, "the release on GitHub is not signed by a cxt release key (it has no signed release statement)") {
			t.Errorf("%s: %+v", outcome, got)
		}
		for name, other := range map[string]UpdateFacts{
			"running it":    {Running: "0.3.3", Kind: BuildRelease, State: f.State},
			"running newer": {Running: "0.3.4", Kind: BuildRelease, State: f.State},
			"go install":    {Running: "0.3.2", Kind: BuildGoInstall, State: f.State},
		} {
			if got := UpdateFindings(other); len(got) != 0 {
				t.Errorf("%s, %s: %+v", outcome, name, got)
			}
		}
	}
}

// The release a refused check was about, what doctor and the notice say of
// it, and that they say it before an older release that verified: the
// automatic check and `cxt update` take the newest, which is the refused one.
func TestRefusedRelease(t *testing.T) {
	f := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, State: UpdateState{Newest: "0.3.3", NewestSHA256: strings.Repeat("ab", 32), LastNewest: "0.3.4",
		LastOutcome: OutcomeVerification, LastReason: "archive checksum: the archive's sha256 x is not the release statement's y"}}
	if version, outcome, ok := f.RefusedRelease(); !ok || version != "0.3.4" || outcome != OutcomeVerification {
		t.Fatalf("%s %s %v", version, outcome, ok)
	}
	got := UpdateFindings(f)
	if len(got) != 1 || !strings.Contains(got[0].What, "cxt did not install 0.3.4: the release on GitHub did not pass cxt's checks (archive checksum") ||
		strings.Contains(got[0].Fix, "curl") {
		t.Errorf("%+v", got)
	}
	// An older state with no LastNewest names the verified newest.
	f.State.LastNewest = ""
	if version, _, ok := f.RefusedRelease(); !ok || version != "0.3.3" {
		t.Errorf("without LastNewest: %s %v", version, ok)
	}
	for _, outcome := range []UpdateOutcome{OutcomeUpToDate, OutcomeNewerAvailable, OutcomeTemporary, OutcomeCannotInstallHere} {
		f.State.LastOutcome = outcome
		if _, _, ok := f.RefusedRelease(); ok {
			t.Errorf("%s counts as refused", outcome)
		}
	}
	// Every release from v0.3.2 on is signed before it is published: a newer
	// one without a signed statement is refused, and said, as one signed by
	// another key is.
	f.State.LastOutcome, f.State.LastNewest = OutcomeUnsigned, "0.3.4"
	if version, outcome, ok := f.RefusedRelease(); !ok || version != "0.3.4" || outcome != OutcomeUnsigned {
		t.Errorf("unsigned: %s %s %v", version, outcome, ok)
	}
	unsigned := FailureNotice("linux", OutcomeUnsigned, "0.3.4", "0.3.2", "", "release statement: release v0.3.4 has no signed release statement", "")
	for _, want := range []string{"cxt did not install 0.3.4: the release on GitHub is not signed by a cxt release key (it has no signed release statement)",
		"Nothing was changed", "Do not run the install script for it", "report it privately to the cxthub owner", CheckFailsURL} {
		if !strings.Contains(unsigned, want) {
			t.Errorf("the unsigned notice lacks %q: %s", want, unsigned)
		}
	}
	if strings.Contains(unsigned, "curl") || strings.Contains(unsigned, "CXT_SHA256") {
		t.Errorf("the unsigned notice names an install command: %s", unsigned)
	}
	verification := FailureNotice("linux", OutcomeVerification, "0.3.4", "0.3.2", "", "statement signature: the signature does not verify", strings.Repeat("ab", 32))
	for _, want := range []string{"cxt did not install 0.3.4", "did not pass cxt's checks (statement signature: the signature does not verify)", "Nothing was changed",
		"Do not install it", "report it privately to the cxthub owner", CheckFailsURL} {
		if !strings.Contains(verification, want) {
			t.Errorf("the verification notice lacks %q: %s", want, verification)
		}
	}
	if strings.Contains(verification, "curl") || strings.Contains(verification, "CXT_SHA256") {
		t.Errorf("the verification notice names an install command: %s", verification)
	}
}

// A yes counts as a reason for a check right away when it was given after
// the last check began, to the second; one dated in the future, a damaged
// answer, or a no does not.
func TestYesSinceLastCheck(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	last := UpdateState{LastCheck: now.Add(-time.Hour).Format(time.RFC3339)}
	yes := func(at time.Time) UpdateSwitches { return UpdateSwitches{Consent: ConsentOn, ConsentAt: at} }
	for name, c := range map[string]struct {
		sw    UpdateSwitches
		state UpdateState
		want  bool
	}{
		"a yes after the last check":            {yes(now.Add(-time.Minute)), last, true},
		"a yes before it":                       {yes(now.Add(-2 * time.Hour)), last, false},
		"a yes in the second the check began":   {yes(now.Add(-time.Hour + 500*time.Millisecond)), last, false},
		"a yes and no check yet":                {yes(now.Add(-time.Minute)), UpdateState{}, true},
		"a yes dated in the future":             {yes(now.Add(time.Hour)), last, false},
		"no time known":                         {yes(time.Time{}), last, false},
		"a no after the last check":             {UpdateSwitches{Consent: ConsentOff, ConsentAt: now.Add(-time.Minute)}, last, false},
		"a damaged answer after the last check": {UpdateSwitches{Consent: ConsentOn, ConsentDamaged: true, ConsentAt: now.Add(-time.Minute)}, last, false},
	} {
		if got := YesSinceLastCheck(c.sw, c.state, now); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// What doctor says when cxt cannot lock files in ~/.cxt, and when only this
// process cannot write there.
func TestUpdateFindingsForLocksAndASandbox(t *testing.T) {
	locks := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, WriteNoLocks: true,
		WriteProblem: "cxt cannot lock files in /home/u/.cxt: no locks available (a network file system?)"}
	if got := UpdateFindings(locks); len(got) != 1 || got[0].Code != "cxt-update-failing" || !got[0].Problem || !strings.Contains(got[0].Fix, "file locks") {
		t.Errorf("no locks: %+v", got)
	}
	sandbox := UpdateFacts{Running: "0.3.2", Kind: BuildRelease, WriteRefused: "cxt cannot write /home/u/.cxt: open /home/u/.cxt/x: read-only file system",
		LastSaved: "2026-12-05T09:00:00Z"}
	got := UpdateFindings(sandbox)
	if len(got) != 1 || got[0].Code != "cxt-update-sandboxed" || got[0].Problem || got[0].Fix != "" ||
		!strings.Contains(got[0].What, "this process cannot write ~/.cxt (a sandbox?)") || !strings.Contains(got[0].What, "2026-12-05T09:00:00Z") {
		t.Errorf("sandbox: %+v", got)
	}
	sandbox.Kind = BuildDev
	if got := UpdateFindings(sandbox); len(got) != 0 {
		t.Errorf("a development build: %+v", got)
	}
}

// On Windows every install command cxt names is PowerShell's: install.ps1
// with the variables it reads, as docs/INSTALLATION.md pins a release;
// elsewhere it is the install script through sh.
func TestInstallLinesFollowTheSystem(t *testing.T) {
	program := strings.Repeat("cd", 32)
	windows := "$env:CXT_VERSION = 'v0.4.1'; $env:CXT_SHA256 = '" + program + "'; irm " + WindowsInstallScriptURL + " | iex"
	if got := PinnedInstallLine("windows", "0.4.1", program); got != windows {
		t.Errorf("windows: %s", got)
	}
	if got := PinnedInstallLine("darwin", "0.4.1", program); got != "curl -fsSL "+InstallScriptURL+" | CXT_VERSION=v0.4.1 CXT_SHA256="+program+" sh" {
		t.Errorf("darwin: %s", got)
	}
	if got := PinnedInstallLine("windows", "0.4.1", "ABC"); got != "" {
		t.Errorf("windows without a verified sha256: %s", got)
	}
	if got := InstallLine("windows"); got != "irm "+WindowsInstallScriptURL+" | iex" {
		t.Errorf("windows: %s", got)
	}
	if got := InstallLine("linux"); got != InstallScriptLine {
		t.Errorf("linux: %s", got)
	}
	notice := FailureNotice("windows", OutcomeCannotInstallHere, "0.4.1", "0.4.0", `C:\Program Files\cxt\cxt.exe`, "it is in %ProgramFiles%", program)
	if !strings.Contains(notice, windows) || strings.Contains(notice, "curl") || strings.Contains(notice, " sh") {
		t.Errorf("windows notice: %s", notice)
	}
	facts := UpdateFacts{Running: "0.4.0", Kind: BuildRelease, GOOS: "windows", Path: `C:\Program Files\cxt\cxt.exe`, CannotInstall: "it is in %ProgramFiles%",
		State: UpdateState{Newest: "0.4.1", NewestSHA256: program}}
	found := false
	for _, f := range UpdateFindings(facts) {
		if f.Code == "cxt-update-failing" {
			found = true
			if f.Fix != windows {
				t.Errorf("doctor's fix on Windows: %s", f.Fix)
			}
		}
	}
	if !found {
		t.Errorf("no finding: %+v", UpdateFindings(facts))
	}
	if got := PlatformGOOS("windows_arm64"); got != "windows" {
		t.Errorf("PlatformGOOS: %s", got)
	}
}
