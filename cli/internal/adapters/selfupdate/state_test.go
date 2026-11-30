package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

func testStore(t *testing.T, env map[string]string) (*Store, string) {
	t.Helper()
	home := t.TempDir()
	return NewStore(StoreOptions{Home: home, SystemFile: filepath.Join(home, "system-update.json"), Getenv: func(k string) string { return env[k] }, Root: boolPtr(false)}), home
}

func TestConsentStates(t *testing.T) {
	store, home := testStore(t, nil)
	if sw := store.Switches(); sw.Consent != domain.ConsentUnanswered || sw.ConsentDamaged {
		t.Fatalf("no answer yet: %+v", sw)
	}
	for _, c := range []domain.UpdateConsent{domain.ConsentOn, domain.ConsentOff} {
		if err := store.SetConsent(c, time.Now()); err != nil {
			t.Fatal(err)
		}
		if sw := store.Switches(); sw.Consent != c || sw.ConsentDamaged {
			t.Fatalf("%s: %+v", c, sw)
		}
	}
	info, err := os.Stat(filepath.Join(home, ".cxt", consentFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	// A damaged answer counts as off, and says so.
	if err := os.WriteFile(filepath.Join(home, ".cxt", consentFile), []byte("maybe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sw := store.Switches(); sw.Consent != domain.ConsentOff || !sw.ConsentDamaged {
		t.Fatalf("damaged: %+v", sw)
	}
	if err := os.Remove(filepath.Join(home, ".cxt", consentFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".cxt", consentFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if sw := store.Switches(); sw.Consent != domain.ConsentOff || !sw.ConsentDamaged {
		t.Fatalf("unreadable: %+v", sw)
	}
}

func TestSwitchesFromTheEnvironment(t *testing.T) {
	store, _ := testStore(t, map[string]string{"CXT_AUTO_UPDATE": "off", "CI": "true"})
	if sw := store.Switches(); sw.Env != "off" || sw.CI != "true" || sw.Root {
		t.Fatalf("%+v", sw)
	}
	root := NewStore(StoreOptions{Home: t.TempDir(), Root: boolPtr(true)})
	if sw := root.Switches(); !sw.Root {
		t.Fatalf("root: %+v", sw)
	}
	if sw := NewStore(StoreOptions{Home: ""}).Switches(); sw.StateProblem == "" {
		t.Fatal("an unknown home folder is usable")
	}
}

// /etc/cxt/update.json counts when root owns it, read through symbolic links
// and whatever its mode, and it can only turn updates off: a root-owned file
// that does not say {"auto":"on"} counts as off. A file root does not own is
// ignored, and every file that is not plainly on or off says why.
func TestSystemSwitch(t *testing.T) {
	store, home := testStore(t, nil)
	system := filepath.Join(home, "system-update.json")
	write := func(body string, mode os.FileMode) {
		t.Helper()
		_ = os.Remove(system)
		if err := os.WriteFile(system, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(system, mode); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string, wantOff bool, wantNote string) {
		t.Helper()
		sw := store.Switches()
		if sw.SystemOff != wantOff || !strings.Contains(sw.SystemNote, wantNote) || (wantNote == "") != (sw.SystemNote == "") {
			t.Errorf("%s: off %v, note %q; want off %v, note %q", name, sw.SystemOff, sw.SystemNote, wantOff, wantNote)
		}
	}
	check("no file", false, "")
	write(`{"auto":"off"}`, 0o644)
	if os.Geteuid() != 0 {
		// The test's own file: ignored, and doctor says so.
		check("owned by a user", false, "does not belong to root")
		return
	}
	check("root-owned off", true, "")
	write(`{"auto":"off"}`, 0o664)
	check("group-writable off", true, "")
	write(`{"auto":"on"}`, 0o644)
	check("root-owned on", false, "")
	// What an administrator may write by mistake still turns updates off.
	for _, body := range []string{`{"auto": "off",}`, `{"auto":"Off"}`, `off`, `{}`, `{"auto":"no"}`} {
		write(body, 0o644)
		wantNote := `does not say {"auto":"off"} or {"auto":"on"}`
		if body == `{"auto":"Off"}` {
			wantNote = ""
		}
		check(body, true, wantNote)
	}
	// Installed the way NixOS, Ansible or stow install /etc files: a
	// root-owned link to a root-owned, read-only file elsewhere.
	target := filepath.Join(home, "store", "update.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"auto":"off"}`), 0o444); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(system)
	if err := os.Symlink(target, system); err != nil {
		t.Fatal(err)
	}
	check("a link to a root-owned file", true, "")
	_ = os.Remove(target)
	check("a link to nothing", false, "symbolic link to a file that does not exist")
	_ = os.Remove(system)
	if err := os.Mkdir(system, 0o755); err != nil {
		t.Fatal(err)
	}
	check("a folder", false, "not a regular file")
	_ = os.Remove(system)
	write(`{"auto":"off"}`, 0o644)
	if err := os.Chown(system, 4242, 4242); err != nil {
		t.Fatal(err)
	}
	check("owned by another user", false, "does not belong to root")
	// A path through a file is no switch.
	notDir := NewStore(StoreOptions{Home: home, SystemFile: filepath.Join(system, "update.json"), Root: boolPtr(false)})
	if sw := notDir.Switches(); sw.SystemOff || sw.SystemNote != "" {
		t.Errorf("a path through a file: %+v", sw)
	}
	// A FIFO there must not stop cxt.
	_ = os.Remove(system)
	if err := syscall.Mkfifo(system, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		check("a FIFO", false, "not a regular file")
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("reading a FIFO at /etc/cxt/update.json blocks")
	}
}

// Root with the HOME of another user (sudo on macOS keeps HOME) writes
// nothing there by any path: the check, the crash log, the server's note and
// the answer would all leave root-owned files in the user's ~/.cxt.
func TestRootWithAnotherUsersHomeWritesNothing(t *testing.T) {
	home := t.TempDir()
	if os.Geteuid() == 0 {
		if err := os.Chown(home, 4242, 4242); err != nil {
			t.Fatal(err)
		}
	}
	store := NewStore(StoreOptions{Home: home, SystemFile: filepath.Join(t.TempDir(), "none"), Root: boolPtr(true), EUID: intPtr(0), Getenv: func(string) string { return "" }})
	if problem := store.HomeProblem(); !strings.Contains(problem, "HOME of another user") || !strings.Contains(problem, "sudo sh") {
		t.Fatalf("%q", problem)
	}
	ctx := context.Background()
	err := store.Update(ctx, true, func(*domain.UpdateState) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "HOME of another user") {
		t.Fatalf("update: %v", err)
	}
	store.NoteCrash("collector", "9.9.9", time.Now())
	if err := store.SetConsent(domain.ConsentOn, time.Now()); err == nil {
		t.Fatal("the answer was written")
	}
	// The service's own paths, including `sudo cxt update --check`.
	running, _ := domain.ParseReleaseVersion("1.0.0")
	installer := NewInstaller(InstallerOptions{Version: "1.0.0", StateDir: store.Dir(), Executable: func() (string, error) { return filepath.Join(home, "cxt"), nil },
		GOOS: "linux", GOARCH: "amd64", Translated: func() bool { return false }, Root: boolPtr(true), EUID: intPtr(0)})
	svc := app.NewSelfUpdateService(domain.BuildRelease, running, NewReleaseSource(SourceOptions{Base: "https://127.0.0.1:1"}), &Verifier{}, installer, store,
		time.Now, func() time.Duration { return 0 })
	if _, err := svc.Check(ctx); err == nil || !strings.Contains(err.Error(), "HOME of another user") {
		t.Errorf("check: %v", err)
	}
	svc.NoteServerCode("cxt_upgrade_required")
	svc.NoteCrash("hook")
	_ = svc.Notice(ctx)
	if _, err := os.Stat(filepath.Join(home, ".cxt")); !os.IsNotExist(err) {
		t.Fatalf("~/.cxt was made: %v", err)
	}
}

func TestStateIsWrittenWholeUnderTheLock(t *testing.T) {
	store, home := testStore(t, nil)
	ctx := context.Background()
	if state := store.Load(); state.Version != 0 {
		t.Fatalf("%+v", state)
	}
	if err := store.Update(ctx, false, func(s *domain.UpdateState) error { s.Newest = "9.9.9"; return nil }); err != nil {
		t.Fatal(err)
	}
	if state := store.Load(); state.Newest != "9.9.9" || state.Version != domain.UpdateStateVersion {
		t.Fatalf("%+v", state)
	}
	// A change that fails saves nothing.
	if err := store.Update(ctx, false, func(s *domain.UpdateState) error { s.Newest = "1.0.0"; return errors.New("no") }); err == nil {
		t.Fatal("no error")
	}
	if state := store.Load(); state.Newest != "9.9.9" {
		t.Fatalf("%+v", state)
	}
	// A damaged file counts as empty and is written whole again.
	path := filepath.Join(home, ".cxt", "update", stateFile)
	if err := os.WriteFile(path, []byte(`{"version":1,"newest":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if state := store.Load(); state.Newest != "" {
		t.Fatalf("damaged: %+v", state)
	}
	if err := store.Update(ctx, false, func(s *domain.UpdateState) error { s.Skip = "2.0.0"; return nil }); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var back domain.UpdateState
	if err := json.Unmarshal(raw, &back); err != nil || back.Skip != "2.0.0" {
		t.Fatalf("%s %v", raw, err)
	}

	// One updater at a time: a second one without waiting is busy, and one
	// that waits gets the lock once the first lets it go.
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error)
	go func() {
		done <- store.Update(ctx, false, func(*domain.UpdateState) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	if err := store.Update(ctx, false, func(*domain.UpdateState) error { return nil }); !errors.Is(err, outbound.ErrUpdateBusy) {
		t.Fatalf("a second updater: %v", err)
	}
	waited := make(chan error)
	go func() { waited <- store.Update(ctx, true, func(*domain.UpdateState) error { return nil }) }()
	time.Sleep(300 * time.Millisecond)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-waited; err != nil {
		t.Fatalf("the waiting updater: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(home, ".cxt", "update", lockFile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("lock: %v %v", info, err)
	}
	if info, err := os.Lstat(filepath.Join(home, ".cxt", "update")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("state folder: %v %v", info, err)
	}
}

func TestCrashNotes(t *testing.T) {
	store, _ := testStore(t, nil)
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	store.NoteCrash("collector", "9.9.9", at)
	store.NoteCrash("hook", "9.9.9", at.Add(time.Minute))
	crashes := store.Crashes()
	if len(crashes) != 2 || crashes[0].Where != "collector" || crashes[1].Where != "hook" || !crashes[1].At.Equal(at.Add(time.Minute)) {
		t.Fatalf("%+v", crashes)
	}
	// An unusable folder skips the note without failing.
	broken := NewStore(StoreOptions{Home: ""})
	broken.NoteCrash("hook", "9.9.9", at)
	if broken.Crashes() != nil {
		t.Fatal("a note was kept somewhere")
	}
}

// A flood of hook panics never fills the crash log for good: it is pruned to
// what the rollback can still use, and a later collector crash still counts.
func TestCrashLogIsPrunedNotFilled(t *testing.T) {
	store, _ := testStore(t, nil)
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 2100; i++ {
		store.NoteCrash("hook", "9.9.8", at.Add(time.Duration(i)*time.Second))
	}
	name := filepath.Join(store.Dir(), crashFile)
	if info, err := os.Stat(name); err != nil || info.Size() > crashLimit {
		t.Fatalf("the crash log grew past its limit: %v %v", info, err)
	}
	later := at.Add(time.Hour)
	store.NoteCrash("collector", "9.9.9", later)
	store.NoteCrash("collector", "9.9.9", later.Add(time.Minute))
	state := domain.UpdateState{Installed: &domain.UpdateInstalled{To: "9.9.9", At: at.Add(30 * time.Minute).Format(time.RFC3339)}, Previous: &domain.UpdatePrevious{Version: "9.9.8"}}
	if !domain.RollBackAfterCrashes(state, "9.9.9", store.Crashes(), later.Add(2*time.Minute)) {
		t.Fatal("collector crashes after a flood of hook crashes do not count")
	}
	// A log that grew large anyway (written by something else) is read from
	// its newest lines.
	var b strings.Builder
	for b.Len() < 2*crashLimit {
		b.WriteString(domain.UpdateCrashLine("hook", "9.9.8", at))
	}
	b.WriteString(domain.UpdateCrashLine("collector", "9.9.9", later))
	if err := os.WriteFile(name, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	crashes := store.Crashes()
	if len(crashes) == 0 || crashes[len(crashes)-1].Where != "collector" {
		t.Fatalf("the newest line is not read: %d lines", len(crashes))
	}
}

// WriteCheck writes a small file in ~/.cxt and removes it; it fails where
// SetConsent and Update would, and leaves nothing behind.
func TestWriteCheck(t *testing.T) {
	store, home := testStore(t, nil)
	if err := store.WriteCheck(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("without ~/.cxt, left behind: %v %v", entries, err)
	}
	if err := os.Mkdir(filepath.Join(home, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteCheck(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(home, ".cxt"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("left behind: %v %v", entries, err)
	}
	// ~/.cxt is a file: nothing can be written under it.
	blocked, blockedHome := testStore(t, nil)
	if err := os.WriteFile(filepath.Join(blockedHome, ".cxt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := blocked.WriteCheck(); err == nil {
		t.Fatal("no error with a ~/.cxt that is a file")
	}
	// As root with the HOME of another user it writes nothing at all.
	other := t.TempDir()
	root := NewStore(StoreOptions{Home: other, SystemFile: filepath.Join(other, "none"), Root: boolPtr(true), EUID: intPtr(0)})
	if os.Geteuid() != 0 {
		if err := root.WriteCheck(); err == nil {
			t.Fatal("wrote as root under another user's HOME")
		}
		if _, err := os.Stat(filepath.Join(other, ".cxt")); !os.IsNotExist(err) {
			t.Fatalf("~/.cxt was created: %v", err)
		}
	}
}

// WriteCheck fails where Update fails: it writes in ~/.cxt/update once that
// exists, opens its update.lock as Update does, and finds its update.json
// missing or a regular file, so that a ~/.cxt/update that cannot be written
// is said, and starts no background check that could keep nothing.
func TestWriteCheckFailsWhereUpdateFails(t *testing.T) {
	ctx := context.Background()
	update := func(store *Store) error {
		return store.Update(ctx, false, func(*domain.UpdateState) error { return nil })
	}
	cases := map[string]func(t *testing.T, dir string){
		"update.lock is a folder": func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, lockFile), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"update.lock is a symbolic link": func(t *testing.T, dir string) {
			if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, lockFile)); err != nil {
				t.Fatal(err)
			}
		},
		"update.json is a folder": func(t *testing.T, dir string) {
			name := filepath.Join(dir, stateFile)
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(name, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		// As a dotfiles manager links files.
		"update.json is a symbolic link": func(t *testing.T, dir string) {
			name := filepath.Join(dir, stateFile)
			other := filepath.Join(filepath.Dir(filepath.Dir(dir)), "update.json")
			if err := os.Rename(name, other); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, name); err != nil {
				t.Fatal(err)
			}
		},
	}
	if os.Geteuid() == 0 {
		cases["update.lock belongs to another user"] = func(t *testing.T, dir string) {
			name := filepath.Join(dir, lockFile)
			if err := os.WriteFile(name, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(name, 4242, 4242); err != nil {
				t.Fatal(err)
			}
		}
	} else {
		cases["~/.cxt/update cannot be written"] = func(t *testing.T, dir string) {
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		}
	}
	for name, block := range cases {
		t.Run(name, func(t *testing.T) {
			store, _ := testStore(t, nil)
			if err := update(store); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(store.Dir(), lockFile)); err != nil {
				t.Fatal(err)
			}
			block(t, store.Dir())
			if err := update(store); err == nil {
				t.Fatal("the case does not stop Update")
			}
			if err := store.WriteCheck(); err == nil || !strings.Contains(err.Error(), store.Dir()) {
				t.Fatalf("WriteCheck: %v, where Update fails", err)
			}
		})
	}
	// Where Update works, WriteCheck does, and leaves ~/.cxt/update as it was.
	store, _ := testStore(t, nil)
	if err := update(store); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadDir(store.Dir())
	if err := store.WriteCheck(); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadDir(store.Dir()); len(after) != len(before) {
		t.Fatalf("left behind in ~/.cxt/update: %v, was %v", after, before)
	}
	// With ~/.cxt and no ~/.cxt/update yet, it writes in ~/.cxt, where
	// Update makes the folder.
	fresh, home := testStore(t, nil)
	if err := os.Mkdir(filepath.Join(home, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fresh.WriteCheck(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(fresh.Dir()); !os.IsNotExist(err) {
		t.Fatalf("WriteCheck made ~/.cxt/update: %v", err)
	}
}

// WriteCheck fails where SetConsent fails too, as with a ~/.cxt that cannot
// be written while ~/.cxt/update can: SetConsent keeps the answer in ~/.cxt,
// so the question is not asked after every command only for its answer to
// be lost, and doctor says why.
func TestWriteCheckFailsWhereSetConsentFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in a folder of mode 0500")
	}
	ctx := context.Background()
	store, home := testStore(t, nil)
	update := func() error { return store.Update(ctx, false, func(*domain.UpdateState) error { return nil }) }
	if err := update(); err != nil {
		t.Fatal(err)
	}
	cxt := filepath.Join(home, ".cxt")
	if err := os.Chmod(cxt, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cxt, 0o700) })
	if err := update(); err != nil {
		t.Fatalf("the case stops Update: %v", err)
	}
	if err := store.SetConsent(domain.ConsentOn, time.Now()); err == nil {
		t.Fatal("the case does not stop SetConsent")
	}
	if err := store.WriteCheck(); err == nil || !strings.Contains(err.Error(), "cxt cannot write "+cxt+":") {
		t.Fatalf("WriteCheck: %v, where SetConsent fails", err)
	}
	running, _ := domain.ParseReleaseVersion("1.0.0")
	installer := NewInstaller(InstallerOptions{Version: "1.0.0", StateDir: store.Dir(), Executable: func() (string, error) { return filepath.Join(home, "cxt"), nil },
		GOOS: "linux", GOARCH: "amd64", Translated: func() bool { return false }, Root: boolPtr(false)})
	svc := app.NewSelfUpdateService(domain.BuildRelease, running, NewReleaseSource(SourceOptions{Base: "https://127.0.0.1:1"}), &Verifier{}, installer, store,
		time.Now, func() time.Duration { return 0 })
	if svc.ShouldAsk() {
		t.Error("the question is asked, and its answer cannot be kept")
	}
	if problem := svc.Facts(ctx).WriteProblem; !strings.Contains(problem, cxt) {
		t.Errorf("doctor does not say why: %q", problem)
	}
}

// The answer is dated when it was given, which Switches reads back: it is
// how a yes or a no keeps its effect when the update lock was busy. A
// damaged answer has no date.
func TestTheAnswerIsDated(t *testing.T) {
	store, home := testStore(t, nil)
	at := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	if err := store.SetConsent(domain.ConsentOff, at); err != nil {
		t.Fatal(err)
	}
	if sw := store.Switches(); sw.Consent != domain.ConsentOff || !sw.ConsentAt.Equal(at) {
		t.Fatalf("%+v", sw)
	}
	if err := os.WriteFile(filepath.Join(home, ".cxt", consentFile), []byte("maybe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sw := store.Switches(); !sw.ConsentDamaged || !sw.ConsentAt.IsZero() {
		t.Fatalf("damaged: %+v", sw)
	}
	if saved := store.SavedAt(); !saved.IsZero() {
		t.Fatalf("no state yet, saved at %s", saved)
	}
	if err := store.Update(context.Background(), false, func(*domain.UpdateState) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if saved := store.SavedAt(); time.Since(saved) > time.Minute {
		t.Fatalf("saved at %s", saved)
	}
}

// A write that the permissions allow but the system refused (a read-only
// file system, a sandbox) is told apart from a full disk, a lock that does
// not work, and permissions that do not allow it, which are problems
// wherever cxt runs.
func TestWriteCheckTellsARefusalApart(t *testing.T) {
	store, home := testStore(t, nil)
	cxt := filepath.Join(home, ".cxt")
	if err := os.Mkdir(cxt, 0o700); err != nil {
		t.Fatal(err)
	}
	failure := func(errno syscall.Errno) error {
		return store.writeCheckFailure(cxt, cxt, &os.PathError{Op: "open", Path: filepath.Join(cxt, ".cxt-write-check-1"), Err: errno})
	}
	for errno, want := range map[syscall.Errno]bool{syscall.EROFS: true, syscall.EPERM: true, syscall.EACCES: true, syscall.ENOSPC: false, syscall.EIO: false} {
		err := failure(errno)
		if got := errors.Is(err, outbound.ErrUpdateWriteRefused); got != want || !errors.Is(err, errno) || !strings.HasPrefix(err.Error(), "cxt cannot write "+cxt+": ") {
			t.Errorf("%v: refused %v, %v", errno, got, err)
		}
	}
	// Permissions that do not let this user write: the person's to change.
	if err := os.Chmod(cxt, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cxt, 0o700) })
	if err := failure(syscall.EACCES); errors.Is(err, outbound.ErrUpdateWriteRefused) {
		t.Errorf("a folder of mode 0500: %v", err)
	}
	locks := store.writeCheckFailure(cxt, cxt, &lockFailure{what: "files in /home/u/.cxt", err: syscall.ENOLCK})
	if !errors.Is(locks, outbound.ErrUpdateNoLocks) || errors.Is(locks, outbound.ErrUpdateWriteRefused) ||
		locks.Error() != "cxt cannot lock files in /home/u/.cxt: no locks available (a network file system?)" {
		t.Errorf("locks: %v", locks)
	}
}
