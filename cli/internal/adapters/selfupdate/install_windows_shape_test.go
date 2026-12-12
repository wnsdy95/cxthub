package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// These tests run on every system: they test what a Windows cxt does with
// the parts that do not need Windows itself (the zip, the smoke test's
// environment and errors, the leftovers), through the options and variables
// that name the system.

// windowsInstaller is an Installer of <bin>/cxt that installs the
// windows_amd64 build, with smoke as its smoke test.
//
// The token check is left out: it is Windows' alone (TestWindowsTokenChecks),
// and a runner of GitHub Actions, where these tests also run, is elevated.
func windowsInstaller(t *testing.T, smoke func(ctx context.Context, program, version string, post bool) error) (*Installer, string) {
	t.Helper()
	oldProblem := systemProblem
	t.Cleanup(func() { systemProblem = oldProblem })
	systemProblem = func() string { return "" }
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(bin, "cxt")
	self := writeProgram(t, target, fakeProgram("1.0.0"))
	in := NewInstaller(InstallerOptions{Self: self, Version: "1.0.0", StateDir: filepath.Join(t.TempDir(), ".cxt", "update"),
		Executable: func() (string, error) { return target, nil }, GOOS: "windows", GOARCH: "amd64",
		Translated: func() bool { return false }, Smoke: smoke, Root: boolPtr(false), Getenv: func(string) string { return "" }})
	return in, target
}

func zipPlan(archive, program []byte) domain.InstallPlan {
	return domain.InstallPlan{From: "1.0.0", To: "9.9.9", ArchiveSHA256: sha(archive), BinarySHA256: sha(program),
		Archive: func(_ context.Context, w io.Writer) error { _, err := w.Write(archive); return err }}
}

func TestInstallTakesTheProgramFromAWindowsZip(t *testing.T) {
	var tried []string
	in, target := windowsInstaller(t, func(_ context.Context, program, _ string, _ bool) error {
		tried = append(tried, program)
		return nil
	})
	program := fakeProgram("9.9.9")
	archive := makeZip(t, zipEntry{name: "LICENSE", body: []byte("licence")}, zipEntry{name: "cxt.exe", body: program, method: 8})
	ctx := context.Background()
	inspected := in.Inspect(ctx, false)
	if inspected.Platform != "windows_amd64" || inspected.Problem != "" {
		t.Fatalf("target %+v", inspected)
	}
	receipt, err := in.Install(ctx, inspected, zipPlan(archive, program))
	if err != nil || receipt.SHA256 != sha(program) {
		t.Fatalf("%+v %v", receipt, err)
	}
	if got, _ := os.ReadFile(target); !bytes.Equal(got, program) {
		t.Errorf("the program is %q", got)
	}
	// The candidate is tried next to the program, then the installed file.
	if len(tried) != 2 || filepath.Dir(tried[0]) != filepath.Dir(target) || tried[1] != target {
		t.Errorf("tried %v", tried)
	}
}

func TestInstallRefusesAWindowsZipWithTheProgramInAFolder(t *testing.T) {
	in, target := windowsInstaller(t, func(context.Context, string, string, bool) error {
		t.Error("a refused program was run")
		return nil
	})
	program := fakeProgram("9.9.9")
	archive := makeZip(t, zipEntry{name: "bin/cxt.exe", body: program})
	ctx := context.Background()
	_, err := in.Install(ctx, in.Inspect(ctx, false), zipPlan(archive, program))
	var failure *domain.UpdateFailure
	if !errors.As(err, &failure) || failure.Outcome != domain.OutcomeVerification {
		t.Fatalf("%v", err)
	}
	if got, _ := os.ReadFile(target); !bytes.Equal(got, fakeProgram("1.0.0")) {
		t.Errorf("the program is %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".cxt-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// On Windows the programs a swap moved aside are removed once they were moved
// there long enough ago (leftoverOldAge, set to nothing here), and only when
// they are regular files of this user; elsewhere they are not cxt's names,
// and are left alone.
func TestRemoveLeftoversRemovesProgramsMovedAsideOnWindows(t *testing.T) {
	oldAge := leftoverOldAge
	t.Cleanup(func() { leftoverOldAge = oldAge })
	leftoverOldAge = -time.Minute
	for _, goos := range []string{"windows", "linux"} {
		in, target := windowsInstaller(t, nil)
		in.opt.GOOS = goos
		dir := filepath.Dir(target)
		old := filepath.Join(dir, ".cxt-old-abc.exe")
		if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}
		folder := filepath.Join(dir, ".cxt-old-folder.exe")
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, ".cxt-old-link.exe")
		if err := os.Symlink(target, link); err != nil {
			t.Skip("no symbolic links here:", err)
		}
		in.removeLeftovers(dir)
		_, oldErr := os.Lstat(old)
		if (goos == "windows") != os.IsNotExist(oldErr) {
			t.Errorf("%s: the program moved aside: %v", goos, oldErr)
		}
		for _, name := range []string{folder, link, target} {
			if _, err := os.Lstat(name); err != nil {
				t.Errorf("%s: %s was removed: %v", goos, filepath.Base(name), err)
			}
		}
	}
}

func TestSmokeEnvironmentOnWindows(t *testing.T) {
	scratch, home := filepath.Join("S", "smoke"), filepath.Join("S", "smoke", "home")
	environ := []string{"Path=C:\\Windows", "UserProfile=C:\\Users\\Ann", "APPDATA=C:\\Users\\Ann\\AppData\\Roaming", "LocalAppData=C:\\Users\\Ann\\AppData\\Local",
		"HOMEDRIVE=C:", "HomePath=\\Users\\Ann", "Home=C:\\Users\\Ann", "Git_Dir=C:\\repo\\.git", "cxt_token=secret", "Ci=true", "TEMP=C:\\Temp"}
	env := smokeEnvironmentFor("windows", environ, scratch, home)
	values := map[string][]string{}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		values[strings.ToUpper(name)] = append(values[strings.ToUpper(name)], value)
	}
	for name, want := range map[string]string{
		"PATH": `C:\Windows`, "TEMP": `C:\Temp`, "HOME": home, "USERPROFILE": home,
		"APPDATA": filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"), "CXT_AUTO_UPDATE": "off",
	} {
		if got := values[name]; !slices.Equal(got, []string{want}) {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"HOMEDRIVE", "HOMEPATH", "GIT_DIR", "CXT_TOKEN", "CI"} {
		if got, ok := values[name]; ok {
			t.Errorf("%s is kept: %q", name, got)
		}
	}
	// Elsewhere names depend on case, and only the Unix variables change.
	env = smokeEnvironmentFor("linux", []string{"Home=/x", "home=/y", "HOME=/z", "USERPROFILE=/u"}, scratch, home)
	if !slices.Contains(env, "Home=/x") || !slices.Contains(env, "home=/y") || slices.Contains(env, "HOME=/z") || !slices.Contains(env, "USERPROFILE=/u") {
		t.Errorf("linux environment %q", env)
	}
}

func TestSmokeStartErrorsOnWindows(t *testing.T) {
	old := smokeGOOS
	t.Cleanup(func() { smokeGOOS = old })
	smokeGOOS = "windows"
	for _, code := range []syscall.Errno{225, 226, 1260, 4551} {
		err := &os.PathError{Op: "fork/exec", Path: "cxt.exe", Err: code}
		if startRefused(err) == "" || startBusy(err) {
			t.Errorf("%d: refused %q, busy %v", code, startRefused(err), startBusy(err))
		}
	}
	if sharing := (&os.PathError{Op: "fork/exec", Path: "cxt.exe", Err: syscall.Errno(32)}); !startBusy(sharing) || startRefused(sharing) != "" {
		t.Error("a sharing violation is not retried")
	}
	smokeGOOS = "linux"
	if startRefused(syscall.Errno(225)) != "" || startBusy(syscall.Errno(32)) {
		t.Error("Windows' codes count elsewhere")
	}
}

// A program just moved aside may still be put back by the install that
// moved it (install.ps1 takes no update.lock): it is kept.
func TestRemoveLeftoversKeepsAProgramJustMovedAside(t *testing.T) {
	in, target := windowsInstaller(t, nil)
	old := filepath.Join(filepath.Dir(target), ".cxt-old-just.exe")
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	in.removeLeftovers(filepath.Dir(target))
	if _, err := os.Lstat(old); err != nil {
		t.Errorf("a program just moved aside was removed: %v", err)
	}
}

// When the new program is gone from the path after the swap (an antivirus
// program removed it, as with error 226), the previous one is put back at
// the empty path.
func TestInstallPutsTheProgramBackWhenTheNewOneVanishes(t *testing.T) {
	in, target := windowsInstaller(t, func(_ context.Context, program, _ string, post bool) error {
		if post {
			if err := os.Remove(program); err != nil {
				return err
			}
			return domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "an antivirus program deleted it")
		}
		return nil
	})
	program := fakeProgram("9.9.9")
	archive := makeZip(t, zipEntry{name: "cxt.exe", body: program, method: zip.Deflate})
	ctx := context.Background()
	_, err := in.Install(ctx, in.Inspect(ctx, false), zipPlan(archive, program))
	if outcomeOf(err) != domain.OutcomeDoesNotStart || !strings.Contains(err.Error(), "the previous program was put back") {
		t.Fatalf("%v", err)
	}
	if got, rerr := os.ReadFile(target); rerr != nil || !bytes.Equal(got, fakeProgram("1.0.0")) {
		t.Fatalf("the program is %q, %v", got, rerr)
	}
}

// Install, then undo, of a Windows zip: the swap of the installed program and
// of the program put back.
func TestInstallThenRestoreOfAWindowsZip(t *testing.T) {
	in, target := windowsInstaller(t, func(context.Context, string, string, bool) error { return nil })
	program := fakeProgram("9.9.9")
	archive := makeZip(t, zipEntry{name: "cxt.exe", body: program, method: zip.Deflate})
	ctx := context.Background()
	inspected := in.Inspect(ctx, false)
	receipt, err := in.Install(ctx, inspected, zipPlan(archive, program))
	if err != nil {
		t.Fatal(err)
	}
	installed := domain.UpdateInstalled{From: "1.0.0", To: "9.9.9", Path: target, SHA256: receipt.SHA256}
	if err := in.Restore(ctx, inspected, installed, receipt.Previous); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); !bytes.Equal(got, fakeProgram("1.0.0")) {
		t.Errorf("the program is %q", got)
	}
}

// A swap that moved aside a file that is not known to be the program, and
// could not move it back, left the program's path empty: Install says so,
// names only that file to move back, and suggests no copy in its place.
func TestInstallSaysOnlyToMoveBackAFileItDoesNotKnow(t *testing.T) {
	oldReplace := replaceProgram
	t.Cleanup(func() { replaceProgram = oldReplace })
	in, target := windowsInstaller(t, func(context.Context, string, string, bool) error { return nil })
	old := filepath.Join(filepath.Dir(target), ".cxt-old-r.exe")
	replaceProgram = func(_, real string, _ Identity, backup string) error {
		return &swapError{outcome: swapMissing, why: errors.New(real + " changed meanwhile, and the file cxt moved aside could not be moved back"),
			real: real, old: old, backup: backup, foreign: true}
	}
	program := fakeProgram("9.9.9")
	archive := makeZip(t, zipEntry{name: "cxt.exe", body: program, method: zip.Deflate})
	ctx := context.Background()
	_, err := in.Install(ctx, in.Inspect(ctx, false), zipPlan(archive, program))
	if err == nil {
		t.Fatal("no error")
	}
	text := err.Error()
	if !strings.Contains(text, "nothing is at "+target+" now: move "+old+" back there") || strings.Contains(text, "copy") ||
		strings.Contains(text, filepath.Join(in.opt.StateDir, "previous")) || strings.Contains(text, "nothing was done") {
		t.Errorf("%s", text)
	}
}

// What Install says for each way the swap can fail, and where it keeps the
// copy of the program it replaced.
func TestInstallSwapFailures(t *testing.T) {
	oldReplace := replaceProgram
	t.Cleanup(func() { replaceProgram = oldReplace })
	for _, c := range []struct {
		name    string
		err     func(real string) error
		outcome domain.UpdateOutcome
		kept    bool
	}{
		{"missing", func(real string) error {
			return &swapError{outcome: swapMissing, why: errors.New("the new program cannot be moved"), real: real, old: real + ".old", backup: "staged"}
		}, domain.OutcomeTemporary, true},
		{"changed meanwhile", func(real string) error {
			return &swapError{outcome: swapChangedMeanwhile, why: errors.New(real + " changed meanwhile"), real: real}
		}, domain.OutcomeNotThisProgram, false},
		{"restored from the copy", func(real string) error {
			return &swapError{outcome: swapRestoredFromCopy, why: errors.New("the copy was written"), real: real}
		}, domain.OutcomeTemporary, false},
		{"nothing done", func(real string) error {
			return &swapError{outcome: swapNothingDone, why: errors.New("held"), real: real}
		}, domain.OutcomeTemporary, false},
	} {
		in, target := windowsInstaller(t, func(context.Context, string, string, bool) error { return nil })
		replaceProgram = func(next, real string, _ Identity, _ string) error { return c.err(real) }
		program := fakeProgram("9.9.9")
		archive := makeZip(t, zipEntry{name: "cxt.exe", body: program, method: zip.Deflate})
		ctx := context.Background()
		_, err := in.Install(ctx, in.Inspect(ctx, false), zipPlan(archive, program))
		if outcomeOf(err) != c.outcome {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		previous := filepath.Join(in.opt.StateDir, "previous")
		kept := filepath.Join(previous, "cxt")
		_, keptErr := os.Stat(kept)
		if c.kept != (keptErr == nil) {
			t.Errorf("%s: previous/cxt: %v", c.name, keptErr)
		}
		if c.kept && (!strings.Contains(err.Error(), kept) || strings.Contains(err.Error(), "staged") || !strings.Contains(err.Error(), target+".old")) {
			t.Errorf("%s: the message does not name the files that are left: %v", c.name, err)
		}
		if _, err := os.Stat(filepath.Join(previous, "cxt.new")); err == nil {
			t.Errorf("%s: previous/cxt.new was left", c.name)
		}
	}
}
