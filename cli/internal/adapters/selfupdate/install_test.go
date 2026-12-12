package selfupdate

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	delivcli "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/cli"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

// fixture is a computer with cxt 1.0.0 at <bin>/cxt and a local GitHub
// Releases that publishes 9.9.9, signed by a key the test made.
type fixture struct {
	t                    *testing.T
	home, bin, target    string
	key                  testKey
	program, archive     []byte
	statement            domain.ReleaseStatement
	server               *releaseServer
	env                  map[string]string
	store                *Store
	installer            *Installer
	opt                  InstallerOptions
	svc                  *app.SelfUpdateService
	now                  time.Time
	goos, goarch         string
	translated           bool
	smoke                func(ctx context.Context, program, version string, post bool) error
	signStatement        func(text []byte) map[string][]byte
	statementText        []byte
	autoAfterFromNowDiff time.Duration
}

func newFixture(t *testing.T, change func(*fixture)) *fixture {
	t.Helper()
	requireUpdateState(t)
	f := &fixture{t: t, key: newTestKey(t), program: fakeProgram("9.9.9"), env: map[string]string{}, now: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC),
		goos: "linux", goarch: "amd64", autoAfterFromNowDiff: -time.Hour}
	f.home = t.TempDir()
	// The program's folder is named as the installer names it: Inspect
	// reports the file itself, its symbolic links resolved, and refuses or
	// allows a write by its folder. On macOS t.TempDir is under /var, a link
	// to /private/var.
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.bin = bin
	f.target = filepath.Join(f.bin, "cxt")
	if change != nil {
		change(f)
	}
	f.archive = makeArchive(t, tarEntry{name: "LICENSE", body: []byte("license")}, tarEntry{name: "cxt", body: f.program})
	f.statement = domain.ReleaseStatement{Version: domain.ReleaseVersion{Major: 9, Minor: 9, Patch: 9, RC: -1}, Tag: "v9.9.9",
		AutoAfter: f.now.Add(f.autoAfterFromNowDiff), Archives: map[string]string{}, Binaries: map[string]string{}}
	for _, p := range domain.ReleasePlatforms {
		f.statement.Archives[p], f.statement.Binaries[p] = sha(f.archive), sha(f.program)
	}
	f.statementText = domain.FormatReleaseStatement(f.statement)
	assets := map[string][]byte{domain.ReleaseStatementName: f.statementText, domain.ReleaseSignatureName: f.key.sign(t, f.statementText, defaultSig())}
	for _, p := range domain.ReleasePlatforms {
		assets[domain.ReleaseArchiveName(p)] = f.archive
	}
	f.server = newReleaseServer(t, "v9.9.9", assets)
	self := writeProgram(t, f.target, fakeProgram("1.0.0"))
	f.store = NewStore(StoreOptions{Home: f.home, SystemFile: filepath.Join(f.home, "no-system-switch"), Getenv: func(k string) string { return f.env[k] }, Root: boolPtr(false)})
	f.opt = InstallerOptions{Self: self, Version: "1.0.0", StateDir: f.store.Dir(), Executable: func() (string, error) { return f.target, nil },
		GOOS: f.goos, GOARCH: f.goarch, Translated: func() bool { return f.translated }, Smoke: f.smoke, Root: boolPtr(false)}
	f.installer = NewInstaller(f.opt)
	running, _ := domain.ParseReleaseVersion("1.0.0")
	f.svc = app.NewSelfUpdateService(domain.BuildRelease, running, f.server.source(), verifierFor(t, f.key), f.installer, f.store,
		func() time.Time { return f.now }, func() time.Duration { return 0 })
	return f
}

func (f *fixture) targetBytes() []byte {
	f.t.Helper()
	b, err := os.ReadFile(f.target)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func (f *fixture) assertUnchanged() {
	f.t.Helper()
	if got := f.targetBytes(); !bytes.Equal(got, fakeProgram("1.0.0")) {
		f.t.Fatalf("the program was changed: %q", got)
	}
	f.assertNoLeftovers()
}

func (f *fixture) assertNoLeftovers() {
	f.t.Helper()
	for _, pattern := range []string{filepath.Join(f.bin, ".cxt-*"), filepath.Join(f.store.Dir(), "download-*"), filepath.Join(f.store.Dir(), "smoke-*"),
		filepath.Join(f.store.Dir(), "previous", "cxt.new"), filepath.Join(f.store.Dir(), "previous", ".cxt-*")} {
		if left, _ := filepath.Glob(pattern); len(left) != 0 {
			f.t.Errorf("left behind: %v", left)
		}
	}
}

// The whole path over a local TLS server: the newest release from the
// redirect, the signed statement, the archive and its program, the smoke
// tests, the rename and the kept previous program.
func TestInstallEndToEnd(t *testing.T) {
	f := newFixture(t, nil)
	before, _ := os.Stat(f.target)
	report, err := f.svc.Install(context.Background())
	if err != nil || report.Outcome != domain.OutcomeInstalled || report.Newest != "9.9.9" || report.Path != f.target || !strings.HasPrefix(report.Fingerprint, "SHA256:") {
		t.Fatalf("%+v %v", report, err)
	}
	after, err := os.Stat(f.target)
	if err != nil || os.SameFile(before, after) || (testenv.HasPermissionBits() && after.Mode().Perm() != 0o755) || !bytes.Equal(f.targetBytes(), f.program) {
		t.Fatalf("the target is not the new program in a new file with mode 0755: %v %v", after.Mode(), err)
	}
	kept, err := os.ReadFile(filepath.Join(f.store.Dir(), "previous", "cxt"))
	if err != nil || !bytes.Equal(kept, fakeProgram("1.0.0")) {
		t.Fatalf("the previous program is not kept: %v", err)
	}
	state := f.store.Load()
	if state.Installed == nil || state.Installed.To != "9.9.9" || state.Installed.From != "1.0.0" || state.Installed.SHA256 != sha(f.program) || state.Installed.Path != f.target ||
		state.Previous == nil || state.Previous.SHA256 != sha(fakeProgram("1.0.0")) || state.LastOutcome != domain.OutcomeInstalled {
		t.Fatalf("state: %+v %+v %+v", state, state.Installed, state.Previous)
	}
	if state.Notice != nil {
		t.Errorf("`cxt update` says what it did itself; it leaves no notice: %+v", state.Notice)
	}
	f.assertNoLeftovers()
	if info, err := os.Stat(filepath.Join(f.store.Dir(), stateFile)); err != nil || (testenv.HasPermissionBits() && info.Mode().Perm() != 0o600) {
		t.Errorf("update.json: %v %v", info, err)
	}

	// Undo puts 1.0.0 back and skips 9.9.9.
	undone, err := f.svc.Undo(context.Background())
	if err != nil || undone.Previous != "1.0.0" || undone.Newest != "9.9.9" || !bytes.Equal(f.targetBytes(), fakeProgram("1.0.0")) {
		t.Fatalf("undo: %+v %v", undone, err)
	}
	if state := f.store.Load(); state.Skip != "9.9.9" || state.Installed != nil {
		t.Fatalf("after undo: %+v", state)
	}
	if _, err := f.svc.Undo(context.Background()); err == nil {
		t.Fatal("a second undo did something")
	}
}

// The collector installs by itself only with the person's consent and after
// the statement's auto-after; it leaves a notice for the next command.
func TestAutomaticInstall(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	// Not answered yet: it only looks.
	if f.svc.Automatic(ctx) {
		t.Fatal("installed without consent")
	}
	f.assertUnchanged()
	if state := f.store.Load(); state.Newest != "9.9.9" || state.LastOutcome != domain.OutcomeNewerAvailable {
		t.Fatalf("the look found nothing: %+v", state)
	}
	if err := f.store.SetConsent(domain.ConsentOn, f.now); err != nil {
		t.Fatal(err)
	}
	// Not due again until tomorrow.
	if f.svc.Automatic(ctx) {
		t.Fatal("checked again before it was due")
	}
	f.now = f.now.Add(25 * time.Hour)
	if !f.svc.Automatic(ctx) || !bytes.Equal(f.targetBytes(), f.program) {
		t.Fatal("not installed")
	}
	state := f.store.Load()
	if state.Notice == nil || !strings.Contains(state.Notice.Text, "cxt updated itself from 1.0.0 to 9.9.9") || !state.Installed.Automatic {
		t.Fatalf("notice: %+v", state.Notice)
	}
}

func TestAutomaticInstallWaitsForAutoAfter(t *testing.T) {
	f := newFixture(t, func(f *fixture) { f.autoAfterFromNowDiff = 5 * time.Hour })
	if err := f.store.SetConsent(domain.ConsentOn, f.now); err != nil {
		t.Fatal(err)
	}
	if f.svc.Automatic(context.Background()) {
		t.Fatal("installed before auto-after")
	}
	f.assertUnchanged()
	state := f.store.Load()
	if state.LastOutcome != domain.OutcomeWaiting || state.NextCheck != f.now.Add(5*time.Hour).Format(time.RFC3339) {
		t.Fatalf("%+v", state)
	}
	// `cxt update` does not wait.
	if report, err := f.svc.Install(context.Background()); err != nil || report.Outcome != domain.OutcomeInstalled {
		t.Fatalf("%+v %v", report, err)
	}
}

// A file at the path that is not the running program, whatever it is, is
// never replaced; nor is one that changed while the update ran.
func TestIdentityRule(t *testing.T) {
	f := newFixture(t, nil)
	// The person put a development build at the path meanwhile. The
	// running program keeps its own file alive, so the new one is another.
	if err := os.Rename(f.target, f.target+".running"); err != nil {
		t.Fatal(err)
	}
	writeProgram(t, f.target, fakeProgram("dev"))
	_, err := f.svc.Install(context.Background())
	if outcomeOf(err) != domain.OutcomeNotThisProgram || !bytes.Equal(f.targetBytes(), fakeProgram("dev")) {
		t.Fatalf("%v", err)
	}
	f.assertNoLeftovers()

	// The file changes between the first look and the rename.
	var g *fixture
	g = newFixture(t, func(f *fixture) {
		f.smoke = func(ctx context.Context, program, version string, post bool) error {
			if !post {
				return os.WriteFile(g.target, []byte("#!/bin/sh\necho changed\n"), 0o755)
			}
			return nil
		}
	})
	_, err = g.svc.Install(context.Background())
	if outcomeOf(err) != domain.OutcomeNotThisProgram || !strings.Contains(err.Error(), "changed meanwhile") || string(g.targetBytes()) != "#!/bin/sh\necho changed\n" {
		t.Fatalf("%v", err)
	}
	g.assertNoLeftovers()
	if state := g.store.Load(); state.Previous != nil || state.Installed != nil {
		t.Fatalf("a change meanwhile was recorded as an install: %+v", state)
	}
}

func TestPostInstallCheckRestores(t *testing.T) {
	f := newFixture(t, func(f *fixture) {
		f.smoke = func(ctx context.Context, program, version string, post bool) error {
			if post {
				return domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "killed by the system")
			}
			return nil
		}
	})
	_, err := f.svc.Install(context.Background())
	if outcomeOf(err) != domain.OutcomeDoesNotStart || !strings.Contains(err.Error(), "put back") {
		t.Fatalf("%v", err)
	}
	f.assertUnchanged()
	if state := f.store.Load(); state.DoesNotStart != "9.9.9" || state.Installed != nil {
		t.Fatalf("%+v", state)
	}
}

// A post-install check that could not finish because the update ran out of
// time says nothing about the program: the previous one is put back, and the
// release is tried again later rather than skipped as one that does not
// start here.
func TestPostInstallCheckOutOfTimeIsTemporary(t *testing.T) {
	f := newFixture(t, func(f *fixture) {
		f.smoke = func(ctx context.Context, program, version string, post bool) error {
			if post {
				return domain.UpdateFailed(domain.OutcomeTemporary, "hook check", "the update ran out of time while `cxt version` ran")
			}
			return nil
		}
	})
	_, err := f.svc.Install(context.Background())
	if outcomeOf(err) != domain.OutcomeTemporary || !strings.Contains(err.Error(), "put back") {
		t.Fatalf("%v", err)
	}
	f.assertUnchanged()
	if state := f.store.Load(); state.DoesNotStart != "" || state.Installed != nil || state.NextCheck != f.now.Add(time.Hour).Format(time.RFC3339) {
		t.Fatalf("%+v", state)
	}
}

// A second install whose post-install check fails leaves previous/cxt as the
// state names it, so `cxt update --undo` and the crash rollback of the first
// install still work.
func TestFailedSecondInstallKeepsThePreviousProgram(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	if _, err := f.svc.Install(ctx); err != nil {
		t.Fatal(err)
	}
	// 9.9.10 comes out; this computer now runs 9.9.9 from the same path.
	next := fakeProgram("9.9.10")
	archive := makeArchive(t, tarEntry{name: "cxt", body: next})
	st := domain.ReleaseStatement{Version: domain.ReleaseVersion{Major: 9, Minor: 9, Patch: 10, RC: -1}, Tag: "v9.9.10", AutoAfter: f.now.Add(-time.Hour),
		Archives: map[string]string{}, Binaries: map[string]string{}}
	for _, p := range domain.ReleasePlatforms {
		st.Archives[p], st.Binaries[p] = sha(archive), sha(next)
	}
	text := domain.FormatReleaseStatement(st)
	assets := map[string][]byte{domain.ReleaseStatementName: text, domain.ReleaseSignatureName: f.key.sign(t, text, defaultSig())}
	for _, p := range domain.ReleasePlatforms {
		assets[domain.ReleaseArchiveName(p)] = archive
	}
	f.server.mu.Lock()
	f.server.tag, f.server.assets = "v9.9.10", assets
	f.server.mu.Unlock()
	info, err := os.Stat(f.target)
	if err != nil {
		t.Fatal(err)
	}
	opt := f.opt
	opt.Self, opt.Version = identityAt(f.target, info), "9.9.9"
	opt.Smoke = func(ctx context.Context, program, version string, post bool) error {
		if post {
			return domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "killed by the system at its real path")
		}
		return nil
	}
	installer := NewInstaller(opt)
	running, _ := domain.ParseReleaseVersion("9.9.9")
	svc := app.NewSelfUpdateService(domain.BuildRelease, running, f.server.source(), verifierFor(t, f.key), installer, f.store,
		func() time.Time { return f.now }, func() time.Duration { return 0 })
	if _, err := svc.Install(ctx); outcomeOf(err) != domain.OutcomeDoesNotStart {
		t.Fatalf("%v", err)
	}
	if !bytes.Equal(f.targetBytes(), f.program) {
		t.Fatal("9.9.9 was not put back")
	}
	kept, err := os.ReadFile(filepath.Join(f.store.Dir(), "previous", "cxt"))
	if err != nil || !bytes.Equal(kept, fakeProgram("1.0.0")) {
		t.Fatalf("previous/cxt is no longer the 1.0.0 the state names: %q %v", kept, err)
	}
	if state := f.store.Load(); state.Previous == nil || state.Previous.Version != "1.0.0" {
		t.Fatalf("%+v", state.Previous)
	}
	f.assertNoLeftovers()
	// The undo of the first install still works.
	undone, err := svc.Undo(ctx)
	if err != nil || undone.Previous != "1.0.0" || !bytes.Equal(f.targetBytes(), fakeProgram("1.0.0")) {
		t.Fatalf("undo: %+v %v", undone, err)
	}
}

// With a stolen GITHUB_TOKEN, someone can publish a release signed by a key
// of their own. cxt refuses it, and nothing it says points at the install
// script, which checks a release only against its own checksums.txt.
func TestUnknownSignerIsNeverPointedAtAnInstallPath(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	if _, err := f.svc.Check(ctx); err != nil {
		t.Fatal(err)
	}
	attacker := newTestKey(t)
	f.server.mu.Lock()
	f.server.assets[domain.ReleaseSignatureName] = attacker.sign(t, f.statementText, defaultSig())
	f.server.mu.Unlock()
	if _, err := f.svc.Install(ctx); outcomeOf(err) != domain.OutcomeUnknownSigner {
		t.Fatalf("%v", err)
	}
	// What `cxt update` says, and the notice after the next command.
	var out bytes.Buffer
	err := delivcli.RunUpdate(ctx, f.svc, nil, delivcli.UpdateIO{In: strings.NewReader(""), Out: &out, Err: &out})
	if err == nil {
		t.Fatalf("cxt update installed it: %s", out.String())
	}
	f.assertUnchanged()
	notice := f.svc.Notice(ctx)
	for _, text := range []string{err.Error(), notice} {
		if strings.Contains(text, "distrib/install") || strings.Contains(text, "curl") || strings.Contains(text, "key change") {
			t.Errorf("points at an install path: %s", text)
		}
		if !strings.Contains(text, fingerprint(attacker.blob())) || !strings.Contains(text, "SECURITY.md") {
			t.Errorf("does not name the key and SECURITY.md: %s", text)
		}
	}
}

// A captive portal or proxy that answers the asset host with a 200 page is a
// temporary failure: no alarm, no doctor problem, tried again in an hour.
func TestABlockPageForTheAssetsIsTemporary(t *testing.T) {
	f := newFixture(t, nil)
	page := []byte("<!DOCTYPE html><html><body>Blocked</body></html>\n")
	f.server.mu.Lock()
	for name := range f.server.assets {
		f.server.assets[name] = page
	}
	f.server.mu.Unlock()
	_, err := f.svc.Install(context.Background())
	if outcomeOf(err) != domain.OutcomeTemporary {
		t.Fatalf("%v", err)
	}
	f.assertUnchanged()
	if state := f.store.Load(); state.LastOutcome != domain.OutcomeTemporary || state.NextCheck != f.now.Add(time.Hour).Format(time.RFC3339) {
		t.Fatalf("%+v", state)
	}
}

func TestTamperedReleasesAreRefused(t *testing.T) {
	for name, c := range map[string]struct {
		change  func(f *fixture)
		outcome domain.UpdateOutcome
	}{
		"a changed archive": {func(f *fixture) {
			f.server.assets["cxt_linux_amd64.tar.gz"] = makeArchive(f.t, tarEntry{name: "cxt", body: fakeProgram("6.6.6")})
		}, domain.OutcomeVerification},
		"a changed statement": {func(f *fixture) {
			// Its auto-after a year earlier, in whatever year the fixture's
			// clock is.
			line := func(at time.Time) []byte { return []byte("auto-after " + at.UTC().Format(time.RFC3339)) }
			changed := bytes.Replace(f.statementText, line(f.statement.AutoAfter), line(f.statement.AutoAfter.AddDate(-1, 0, 0)), 1)
			if bytes.Equal(changed, f.statementText) {
				f.t.Fatal("the statement was not changed")
			}
			f.server.assets[domain.ReleaseStatementName] = changed
		}, domain.OutcomeVerification},
		"a statement of another tag": {func(f *fixture) {
			other := f.statement
			other.Version, other.Tag = domain.ReleaseVersion{Major: 9, Minor: 9, Patch: 8, RC: -1}, "v9.9.8"
			text := domain.FormatReleaseStatement(other)
			f.server.assets[domain.ReleaseStatementName] = text
			f.server.assets[domain.ReleaseSignatureName] = f.key.sign(f.t, text, defaultSig())
		}, domain.OutcomeVerification},
		"the program's line does not match": {func(f *fixture) {
			other := f.statement
			other.Binaries = map[string]string{}
			for _, p := range domain.ReleasePlatforms {
				other.Binaries[p] = sha([]byte("another program"))
			}
			text := domain.FormatReleaseStatement(other)
			f.server.assets[domain.ReleaseStatementName] = text
			f.server.assets[domain.ReleaseSignatureName] = f.key.sign(f.t, text, defaultSig())
		}, domain.OutcomeVerification},
		"a candidate that says another version": {func(f *fixture) {
			wrong := makeArchive(f.t, tarEntry{name: "cxt", body: fakeProgram("9.9.8")})
			other := f.statement
			other.Archives, other.Binaries = map[string]string{}, map[string]string{}
			for _, p := range domain.ReleasePlatforms {
				other.Archives[p], other.Binaries[p] = sha(wrong), sha(fakeProgram("9.9.8"))
			}
			text := domain.FormatReleaseStatement(other)
			f.server.assets[domain.ReleaseStatementName] = text
			f.server.assets[domain.ReleaseSignatureName] = f.key.sign(f.t, text, defaultSig())
			f.server.assets["cxt_linux_amd64.tar.gz"] = wrong
		}, domain.OutcomeVerification},
		"signed by an unknown key": {func(f *fixture) {
			f.server.assets[domain.ReleaseSignatureName] = newTestKey(f.t).sign(f.t, f.statementText, defaultSig())
		}, domain.OutcomeUnknownSigner},
		"unsigned": {func(f *fixture) {
			delete(f.server.assets, domain.ReleaseSignatureName)
		}, domain.OutcomeUnsigned},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil)
			f.server.mu.Lock()
			c.change(f)
			f.server.mu.Unlock()
			_, err := f.svc.Install(context.Background())
			if outcomeOf(err) != c.outcome {
				t.Fatalf("%v, want %s", err, c.outcome)
			}
			f.assertUnchanged()
			if state := f.store.Load(); state.LastOutcome != c.outcome || state.NextCheck != f.now.Add(24*time.Hour).Format(time.RFC3339) {
				t.Fatalf("%+v", state)
			}
		})
	}
}

// Never a downgrade, and a skipped version is left alone by the collector.
func TestNoDowngradeAndSkip(t *testing.T) {
	f := newFixture(t, nil)
	f.server.mu.Lock()
	f.server.tag = "v0.9.0"
	f.server.mu.Unlock()
	report, err := f.svc.Install(context.Background())
	if err != nil || report.Outcome != domain.OutcomeUpToDate {
		t.Fatalf("an older newest release: %+v %v", report, err)
	}
	f.assertUnchanged()

	g := newFixture(t, nil)
	if err := g.store.SetConsent(domain.ConsentOn, g.now); err != nil {
		t.Fatal(err)
	}
	if err := g.store.Update(context.Background(), false, func(s *domain.UpdateState) error { s.Skip = "9.9.9"; return nil }); err != nil {
		t.Fatal(err)
	}
	if g.svc.Automatic(context.Background()) {
		t.Fatal("installed a skipped version")
	}
	g.assertUnchanged()
	// `cxt update` forgets the skip.
	if report, err := g.svc.Install(context.Background()); err != nil || report.Outcome != domain.OutcomeInstalled {
		t.Fatalf("%+v %v", report, err)
	}
}

func TestTemporaryFailureRetriesInAnHour(t *testing.T) {
	f := newFixture(t, nil)
	f.server.Close()
	if _, err := f.svc.Install(context.Background()); outcomeOf(err) != domain.OutcomeTemporary {
		t.Fatalf("%v", err)
	}
	if state := f.store.Load(); state.NextCheck != f.now.Add(time.Hour).Format(time.RFC3339) {
		t.Fatalf("%+v", state)
	}
}

func TestRosettaPicksArm64(t *testing.T) {
	if platform, rosetta := ChoosePlatform("darwin", "amd64", true); platform != "darwin_arm64" || !rosetta {
		t.Fatal(platform)
	}
	for _, c := range [][2]string{{"darwin", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}} {
		if platform, rosetta := ChoosePlatform(c[0], c[1], false); platform != c[0]+"_"+c[1] || rosetta {
			t.Fatal(platform)
		}
	}
	f := newFixture(t, func(f *fixture) { f.goos, f.goarch, f.translated = "darwin", "amd64", true })
	f.server.mu.Lock()
	delete(f.server.assets, "cxt_darwin_amd64.tar.gz")
	f.server.mu.Unlock()
	report, err := f.svc.Install(context.Background())
	if err != nil || !report.ArchSwitched {
		t.Fatalf("%+v %v", report, err)
	}
	if state := f.store.Load(); !state.Installed.ArchSwitched {
		t.Fatalf("%+v", state.Installed)
	}
}

func TestInstallRefuses(t *testing.T) {
	ctx := context.Background()
	// A symbolic link is left as it is; the file it names is replaced.
	f := newFixture(t, nil)
	link := filepath.Join(t.TempDir(), "cxt")
	if err := os.Symlink(f.target, link); err != nil {
		t.Fatal(err)
	}
	f.opt.Executable = func() (string, error) { return link, nil }
	in := NewInstaller(f.opt)
	if target := in.Inspect(ctx, false); target.Path != f.target || target.Problem != "" {
		t.Fatalf("%+v", target)
	}

	for name, change := range map[string]func(f *fixture){
		"setuid": func(f *fixture) {
			if err := os.Chmod(f.target, 0o755|os.ModeSetuid); err != nil {
				f.t.Fatal(err)
			}
		},
		"a version manager's folder": func(f *fixture) {
			dir := filepath.Join(f.t.TempDir(), ".local", "share", "mise", "installs", "cxt", "1.0.0", "bin")
			f.target = filepath.Join(dir, "cxt")
			f.opt.Self = writeProgram(f.t, f.target, fakeProgram("1.0.0"))
		},
		"a folder named after the version": func(f *fixture) {
			dir := filepath.Join(f.t.TempDir(), "v1.0.0", "bin")
			f.target = filepath.Join(dir, "cxt")
			f.opt.Self = writeProgram(f.t, f.target, fakeProgram("1.0.0"))
		},
		"not a regular file": func(f *fixture) {
			f.target = f.t.TempDir()
		},
		"automatic as root": func(f *fixture) { f.opt.Root = boolPtr(true) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, nil)
			change(f)
			original, _ := os.ReadFile(f.target)
			in := NewInstaller(f.opt)
			target := in.Inspect(ctx, true)
			if target.Problem == "" {
				t.Fatalf("no problem with %+v", target)
			}
			if _, err := in.Install(ctx, target, domain.InstallPlan{}); outcomeOf(err) != domain.OutcomeCannotInstallHere {
				t.Fatalf("%v", err)
			}
			if now, _ := os.ReadFile(f.target); !bytes.Equal(now, original) {
				t.Fatal("changed")
			}
		})
	}
	for path, managed := range map[string]bool{"/nix/store/abc-cxt/bin/cxt": true, "/opt/homebrew/Cellar/cxt/1.0.0/bin/cxt": true, "/snap/cxt/12/bin/cxt": true,
		"/home/u/.asdf/installs/cxt/1.0.0/bin/cxt": true, "/home/u/.proto/tools/cxt/bin/cxt": true, "/home/u/.local/bin/cxt": false, "/usr/local/bin/cxt": false} {
		if got := managedBy(path, "1.0.0") != ""; got != managed {
			t.Errorf("%s: managed %v", path, got)
		}
	}
	if os.Geteuid() != 0 {
		t.Run("an unwritable folder", func(t *testing.T) {
			f := newFixture(t, nil)
			if err := os.Chmod(f.bin, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(f.bin, 0o755) })
			if target := f.installer.Inspect(ctx, true); !strings.Contains(target.Problem, "not writable") {
				t.Fatalf("%+v", target)
			}
		})
		return
	}
	// As root a test can give files to another user.
	t.Run("a file of another user", func(t *testing.T) {
		f := newFixture(t, nil)
		if err := os.Chown(f.target, 4242, 4242); err != nil {
			t.Fatal(err)
		}
		if target := f.installer.Inspect(ctx, false); !strings.Contains(target.Problem, "belongs to another user") {
			t.Fatalf("%+v", target)
		}
		if _, err := f.svc.Install(ctx); outcomeOf(err) != domain.OutcomeCannotInstallHere {
			t.Fatalf("%v", err)
		}
		f.assertUnchanged()
	})
	t.Run("~/.cxt/update of another user", func(t *testing.T) {
		f := newFixture(t, nil)
		if err := os.MkdirAll(f.store.Dir(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(f.store.Dir(), 4242, 4242); err != nil {
			t.Fatal(err)
		}
		if target := f.installer.Inspect(ctx, false); !strings.Contains(target.Problem, "belongs to another user") {
			t.Fatalf("%+v", target)
		}
		if sw := f.store.Switches(); !strings.Contains(sw.StateProblem, "belongs to another user") {
			t.Fatalf("%+v", sw)
		}
	})
}
