package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

// runningStandIn copies the test binary to dir\cxt.exe and starts it; it
// runs until the test ends, as a long hook runs while cxt replaces itself.
func runningStandIn(t *testing.T, dir string) (string, Identity) {
	t.Helper()
	program := testenv.StandIn(t, dir, "cxt")
	cmd := exec.Command(program)
	cmd.Env = append(os.Environ(), standInVariable+"=wait")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	info, err := os.Stat(program)
	if err != nil {
		t.Fatal(err)
	}
	id := identityAt(program, info)
	if !id.Known {
		t.Fatal("the stand-in's identity is unknown")
	}
	return program, id
}

// candidate writes a new program next to real, as Install does.
func candidate(t *testing.T, real, body string) (string, Identity) {
	t.Helper()
	next := filepath.Join(filepath.Dir(real), ".cxt-next-test.exe")
	if err := os.WriteFile(next, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(next)
	return next, identityAt(next, info)
}

func identityNow(t *testing.T, name string) Identity {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return identityAt(name, info)
}

// holdWithoutShareDelete opens name as an antivirus scanner may: without
// FILE_SHARE_DELETE, which os.Open leaves out, so that the file cannot be
// moved while it is open.
func holdWithoutShareDelete(t *testing.T, name string) *os.File {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestWindowsSwapReplacesARunningProgram(t *testing.T) {
	dir := t.TempDir()
	real, id := runningStandIn(t, dir)
	next, nextID := candidate(t, real, "new program")
	if err := replaceProgram(next, real, id, ""); err != nil {
		t.Fatal(err)
	}
	if got := identityNow(t, real); got != nextID {
		t.Fatalf("cxt.exe is %+v, not the new program %+v", got, nextID)
	}
	_, old := swapNames(real, next)
	if info, err := os.Lstat(old); err == nil {
		// A running program cannot be deleted: it stays, hidden, for
		// removeLeftovers.
		attrs, _ := syscall.GetFileAttributes(syscall.StringToUTF16Ptr(old))
		t.Logf("the running program stays as %s (%d bytes, attributes %#x)", filepath.Base(old), info.Size(), attrs)
		if attrs&fileAttributeHidden == 0 {
			t.Errorf("%s is not hidden", old)
		}
	} else {
		t.Logf("the running program moved aside was deleted at once: %v", err)
	}
	for _, left := range []string{next, strings.TrimSuffix(next, ".exe") + ".ready.exe"} {
		if _, err := os.Lstat(left); err == nil {
			t.Errorf("%s was left", left)
		}
	}
}

// A program moved aside is removed once it has ended, while update.lock is
// held (Install calls removeLeftovers there).
func TestWindowsLeftoversAreRemovedOnceTheyEnd(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(t.TempDir(), ".cxt", "update")
	old := filepath.Join(dir, ".cxt-old-ended.exe")
	if err := os.WriteFile(old, []byte("an old program"), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, "cxt-old-not-ours.exe")
	if err := os.WriteFile(foreign, []byte("not cxt's name"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldAge := leftoverOldAge
	t.Cleanup(func() { leftoverOldAge = oldAge })
	leftoverOldAge = -time.Minute
	if !ownsFile(old, nil, 0) {
		// An elevated process, as on a runner of GitHub Actions, gives
		// its files to the Administrators group: they are not this
		// user's, and removeLeftovers leaves them.
		in := NewInstaller(InstallerOptions{StateDir: stateDir})
		in.removeLeftovers(dir)
		if _, err := os.Lstat(old); err != nil {
			t.Errorf("a file of another owner was removed: %v", err)
		}
		t.Skip("files this process creates are not its user's (an elevated process?)")
	}
	in := NewInstaller(InstallerOptions{StateDir: stateDir})
	in.removeLeftovers(dir)
	if _, err := os.Lstat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s was not removed: %v", old, err)
	}
	if _, err := os.Lstat(foreign); err != nil {
		t.Errorf("%s was removed", foreign)
	}
}

// A holder before the gap is waited for; one that holds longer leaves the
// program as it is.
func TestWindowsSwapWaitsForAHolderBeforeTheGap(t *testing.T) {
	dir := t.TempDir()
	real, id := runningStandIn(t, dir)
	next, nextID := candidate(t, real, "new program")
	holder := holdWithoutShareDelete(t, next)
	go func() { time.Sleep(300 * time.Millisecond); _ = holder.Close() }()
	if err := replaceProgram(next, real, id, ""); err != nil {
		t.Fatal(err)
	}
	if got := identityNow(t, real); got != nextID {
		t.Fatalf("cxt.exe is not the new program")
	}

	dir = t.TempDir()
	real, id = runningStandIn(t, dir)
	next, _ = candidate(t, real, "new program")
	holdWithoutShareDelete(t, next)
	err := replaceProgram(next, real, id, "")
	if swapOutcomeOf(err) != swapNothingDone {
		t.Fatalf("outcome %d: %v", swapOutcomeOf(err), err)
	}
	if got := identityNow(t, real); got != id {
		t.Fatal("cxt.exe was changed")
	}
}

// interceptSwap is Windows' swap with a hook run before each move.
type interceptSwap struct {
	windowsSwap
	before func(from, to string)
}

func (s interceptSwap) Move(from, to string) error {
	if s.before != nil {
		s.before(from, to)
	}
	return s.windowsSwap.Move(from, to)
}

// A holder of the ready file inside the gap keeps it from moving in: the
// program is moved back.
func TestWindowsSwapPutsTheProgramBackWhenHeldInsideTheGap(t *testing.T) {
	dir := t.TempDir()
	real, id := runningStandIn(t, dir)
	next, _ := candidate(t, real, "new program")
	ready, _ := swapNames(real, next)
	var once sync.Once
	var holder *os.File
	fsys := interceptSwap{before: func(from, _ string) {
		if from == ready {
			once.Do(func() { holder = holdWithoutShareDelete(t, ready) })
		}
	}}
	err := swapReplace(fsys, real, next, id, "")
	if swapOutcomeOf(err) != swapNothingDone {
		t.Fatalf("outcome %d: %v", swapOutcomeOf(err), err)
	}
	if got := identityNow(t, real); got != id {
		t.Fatal("cxt.exe is not the program it was")
	}
	_ = holder.Close()
}

// When the program moved aside is held as well, the backup is copied to the
// path, after the ten seconds of trying to move the program back.
func TestWindowsSwapRestoresFromTheCopyWhenBothAreHeld(t *testing.T) {
	dir := t.TempDir()
	real, id := runningStandIn(t, dir)
	backup := filepath.Join(t.TempDir(), "cxt.new")
	if err := os.WriteFile(backup, []byte("the copy"), 0o755); err != nil {
		t.Fatal(err)
	}
	next, _ := candidate(t, real, "new program")
	ready, old := swapNames(real, next)
	var once sync.Once
	fsys := interceptSwap{before: func(from, _ string) {
		if from == ready {
			once.Do(func() {
				holdWithoutShareDelete(t, ready)
				holdWithoutShareDelete(t, old)
			})
		}
	}}
	start := time.Now()
	err := swapReplace(fsys, real, next, id, backup)
	if swapOutcomeOf(err) != swapRestoredFromCopy {
		t.Fatalf("outcome %d: %v", swapOutcomeOf(err), err)
	}
	t.Logf("restored from the copy after %s: %v", time.Since(start).Round(time.Millisecond), err)
	if raw, err := os.ReadFile(real); err != nil || string(raw) != "the copy" {
		t.Fatalf("cxt.exe is %q, %v", raw, err)
	}
}

// TestPOSIXReplaceOfARunningProgram records whether this Windows replaces a
// running program's file in one step: a rename with POSIX semantics
// (SetFileInformationByHandle, FileRenameInfoEx, with
// FILE_RENAME_FLAG_POSIX_SEMANTICS and FILE_RENAME_FLAG_REPLACE_IF_EXISTS),
// and os.Rename (MoveFileEx with MOVEFILE_REPLACE_EXISTING). The swap does
// not depend on either; the result decides whether a later change may.
// It fails nothing.
func TestPOSIXReplaceOfARunningProgram(t *testing.T) {
	dir := t.TempDir()
	real, id := runningStandIn(t, dir)
	next, nextID := candidate(t, real, "new program")
	err := posixRename(next, real)
	replaced := false
	if info, serr := os.Stat(real); serr == nil {
		replaced = identityAt(real, info) == nextID
	}
	t.Logf("RESULT posix-rename onto a running program: error %v, replaced %v (old identity %+v)", err, replaced, id)

	dir = t.TempDir()
	real, _ = runningStandIn(t, dir)
	next, nextID = candidate(t, real, "new program")
	err = os.Rename(next, real)
	replaced = false
	if info, serr := os.Stat(real); serr == nil {
		replaced = identityAt(real, info) == nextID
	}
	t.Logf("RESULT os.Rename onto a running program: error %v, replaced %v", err, replaced)
}

const (
	fileRenameInfoExClass          = 22 // FileRenameInfoEx
	fileRenameFlagReplaceIfExists  = 0x1
	fileRenameFlagPOSIXSemantics   = 0x2
	accessDelete                   = 0x00010000 // DELETE
	fileShareAll                   = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	procSetFileInformationByHandle = "SetFileInformationByHandle"
)

// posixRename renames from onto to with POSIX semantics.
func posixRename(from, to string) error {
	source, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(source, accessDelete|syscall.SYNCHRONIZE, fileShareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	target, err := syscall.UTF16FromString(to)
	if err != nil {
		return err
	}
	name := target[:len(target)-1]
	// FILE_RENAME_INFO: ULONG Flags (a union with BOOLEAN ReplaceIfExists),
	// HANDLE RootDirectory, DWORD FileNameLength in bytes, WCHAR FileName[].
	offset := unsafe.Offsetof(renameInfoHeader{}.FileName)
	buf := make([]byte, int(offset)+2*len(name)+2)
	info := (*renameInfoHeader)(unsafe.Pointer(&buf[0]))
	info.Flags = fileRenameFlagReplaceIfExists | fileRenameFlagPOSIXSemantics
	info.FileNameLength = uint32(2 * len(name))
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[offset])), len(name)), name)
	proc := kernel32.NewProc(procSetFileInformationByHandle)
	if r1, _, e := proc.Call(uintptr(h), fileRenameInfoExClass, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r1 == 0 {
		return callError(e)
	}
	return nil
}

type renameInfoHeader struct {
	Flags          uint32
	RootDirectory  syscall.Handle
	FileNameLength uint32
	FileName       [1]uint16
}

// The token checks, recorded: a runner of GitHub Actions runs elevated,
// where cxt refuses to replace itself.
func TestWindowsTokenChecks(t *testing.T) {
	user, owner, err := tokenUserAndOwner()
	problem := systemProblem()
	t.Logf("RESULT token user %s, default owner %s (%v); systemProblem: %q", user, owner, err, problem)
	if err != nil || user == "" || owner == "" {
		t.Fatalf("user %q, owner %q: %v", user, owner, err)
	}
	if owner != user && problem == "" {
		t.Error("a token that gives files to another owner is not refused")
	}
	if _, ok := serviceAccounts[user]; ok && problem == "" {
		t.Error("a service account is not refused")
	}
	if elevated, _ := platform.IsElevated(); elevated && problem == "" {
		t.Error("an elevated token is not refused")
	}
}

// The administrator's switch, written with reg.exe where the test may change
// the computer's registry (CXT_TEST_WRITE_POLICY=1, set by the CI job).
func TestWindowsPolicyIsReadFromTheRegistry(t *testing.T) {
	if os.Getenv("CXT_TEST_WRITE_POLICY") != "1" {
		t.Skip("set CXT_TEST_WRITE_POLICY=1 to let the test change HKLM\\SOFTWARE\\Policies\\cxt")
	}
	reg := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("reg", args...).CombinedOutput(); err != nil {
			t.Fatalf("reg %v: %v: %s", args, err, out)
		}
	}
	key := `HKLM\SOFTWARE\Policies\cxt`
	_ = exec.Command("reg", "delete", key, "/f").Run()
	t.Cleanup(func() { _ = exec.Command("reg", "delete", key, "/f").Run() })
	if _, found, err := readSystemPolicy(); found || err != nil {
		t.Fatalf("no key: found %v, %v", found, err)
	}
	reg("add", key, "/f")
	if _, found, err := readSystemPolicy(); found || err != nil {
		t.Fatalf("no value: found %v, %v", found, err)
	}
	for data, want := range map[string]bool{"0": true, "1": false} {
		reg("add", key, "/v", "AutoUpdate", "/t", "REG_DWORD", "/d", data, "/f")
		if off, note := policySwitch(readSystemPolicy); off != want || note != "" {
			t.Errorf("AutoUpdate=%s: off %v, note %q", data, off, note)
		}
	}
	reg("add", key, "/v", "AutoUpdate", "/t", "REG_SZ", "/d", "0", "/f")
	if off, note := policySwitch(readSystemPolicy); !off || !strings.Contains(note, "DWORD") {
		t.Errorf("a string: off %v, note %q", off, note)
	}
	store, _ := newTestStore(t, nil)
	if sw := store.Switches(); !sw.SystemOff || sw.SystemSwitch == "" || sw.ManualOnly == "" {
		t.Errorf("switches %+v", sw)
	}
}

// The smoke test of a Windows cxt starts the candidate where it will be
// installed, with the scratch profile, and gets its version.
func TestWindowsSmokeRunsTheCandidateInPlace(t *testing.T) {
	dir := t.TempDir()
	program := testenv.StandIn(t, dir, ".cxt-next-smoke")
	cmd := exec.CommandContext(context.Background(), program)
	cmd.Env = append(smokeEnvironment(t.TempDir(), t.TempDir()), standInVariable+"=wait")
	cmd.Stdin = strings.NewReader("")
	if err := cmd.Run(); err != nil {
		t.Fatalf("the candidate did not start in place: %v", err)
	}
}

// The whole smoke test of a Windows cxt against a real cxt.exe built with
// version 9.9.9, which the CI job names in CXT_TEST_CANDIDATE: it is copied
// next to where it would be installed, as .cxt-next-<r>.exe, and run there
// with the scratch profile.
func TestWindowsSmokeOfARealCandidate(t *testing.T) {
	built := os.Getenv("CXT_TEST_CANDIDATE")
	if built == "" {
		t.Skip("set CXT_TEST_CANDIDATE to a cxt.exe built with -X main.version=9.9.9")
	}
	raw, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(t.TempDir(), ".cxt-next-smoke.exe")
	if err := os.WriteFile(next, raw, 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := runSmoke(context.Background(), next, "9.9.9", filepath.Join(t.TempDir(), ".cxt", "update"), false); err != nil {
		t.Fatal(err)
	}
	t.Logf("RESULT the smoke test of a real candidate took %s", time.Since(start).Round(time.Millisecond))
}

// runningInstaller is an Installer of a running stand-in, dir\cxt.exe, that
// installs the windows build with smoke as its smoke test. Its target is made
// here, not by Inspect, which refuses an elevated runner's token.
func runningInstaller(t *testing.T, smoke func(ctx context.Context, program, version string, post bool) error) (*Installer, domain.ProgramTarget, []byte) {
	t.Helper()
	dir := t.TempDir()
	real, id := runningStandIn(t, dir)
	before, err := os.ReadFile(real)
	if err != nil {
		t.Fatal(err)
	}
	in := NewInstaller(InstallerOptions{Self: id, Version: "1.0.0", StateDir: filepath.Join(t.TempDir(), ".cxt", "update"),
		Executable: func() (string, error) { return real, nil }, Smoke: smoke})
	return in, domain.ProgramTarget{Path: real, Platform: "windows_amd64"}, before
}

func newProgramPlan(t *testing.T, body string) domain.InstallPlan {
	t.Helper()
	program := []byte(body)
	return zipPlan(makeZip(t, zipEntry{name: "cxt.exe", body: program, method: zip.Deflate}), program)
}

// Install over a running cxt.exe: the new program is at the path, the old
// one is moved aside, and a copy of it is kept as previous\cxt.
func TestWindowsInstallReplacesARunningProgram(t *testing.T) {
	in, target, before := runningInstaller(t, func(context.Context, string, string, bool) error { return nil })
	receipt, err := in.Install(context.Background(), target, newProgramPlan(t, "new program"))
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(target.Path); string(raw) != "new program" {
		t.Fatalf("cxt.exe is %d bytes, not the new program", len(raw))
	}
	if raw, err := os.ReadFile(filepath.Join(in.opt.StateDir, "previous", "cxt")); err != nil || !bytes.Equal(raw, before) || receipt.Previous.SHA256 != sha(before) {
		t.Errorf("the kept previous program: %v", err)
	}
}

// When the installed program fails its check, the previous one is put back
// by a second swap; also when the new one is gone from the path.
func TestWindowsInstallPutsTheProgramBackAfterAFailedCheck(t *testing.T) {
	for _, vanish := range []bool{false, true} {
		in, target, before := runningInstaller(t, func(_ context.Context, program, _ string, post bool) error {
			if !post {
				return nil
			}
			if vanish {
				if err := os.Remove(program); err != nil {
					return err
				}
			}
			return domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "it does not start here")
		})
		_, err := in.Install(context.Background(), target, newProgramPlan(t, "new program"))
		if outcomeOf(err) != domain.OutcomeDoesNotStart || !strings.Contains(err.Error(), "the previous program was put back") {
			t.Fatalf("vanish %v: %v", vanish, err)
		}
		if raw, _ := os.ReadFile(target.Path); !bytes.Equal(raw, before) {
			t.Errorf("vanish %v: cxt.exe is not the previous program", vanish)
		}
	}
}

// Undo on Windows: the version cxt installed is swapped for the kept one.
func TestWindowsRestorePutsTheKeptProgramBack(t *testing.T) {
	oldProblem := systemProblem
	t.Cleanup(func() { systemProblem = oldProblem })
	systemProblem = func() string { return "" } // a runner's token is elevated
	in, target, before := runningInstaller(t, func(context.Context, string, string, bool) error { return nil })
	receipt, err := in.Install(context.Background(), target, newProgramPlan(t, "new program"))
	if err != nil {
		t.Fatal(err)
	}
	installed := domain.UpdateInstalled{From: "1.0.0", To: "9.9.9", Path: target.Path, SHA256: receipt.SHA256}
	if err := in.Restore(context.Background(), target, installed, receipt.Previous); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(target.Path); !bytes.Equal(raw, before) {
		t.Error("cxt.exe is not the previous program")
	}
}

// A copy never fills a path that is taken, and leaves no partial file.
func TestWindowsCopyNewNeverReplacesAFile(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from.exe"), filepath.Join(dir, "cxt.exe")
	for name, body := range map[string]string{from: "the copy", to: "the program"} {
		if err := os.WriteFile(name, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := (windowsSwap{}).CopyNew(from, to); err == nil || !(windowsSwap{}).Taken(err) {
		t.Fatalf("a copy onto a file: %v", err)
	}
	if raw, _ := os.ReadFile(to); string(raw) != "the program" {
		t.Errorf("cxt.exe is %q", raw)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".cxt-next-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if err := os.Remove(to); err != nil {
		t.Fatal(err)
	}
	if err := (windowsSwap{}).CopyNew(from, to); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(to); string(raw) != "the copy" {
		t.Errorf("cxt.exe is %q", raw)
	}
}

// A system folder reached through a junction is still a system folder.
func TestWindowsSystemLocationFollowsJunctions(t *testing.T) {
	root := t.TempDir()
	system := filepath.Join(root, "ProgramData")
	if err := os.MkdirAll(filepath.Join(system, "cxt"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "tools")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, system).CombinedOutput(); err != nil {
		t.Skipf("no junction: %v: %s", err, out)
	}
	exe := filepath.Join(link, "cxt", "cxt.exe")
	if err := os.WriteFile(exe, []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := NewInstaller(InstallerOptions{StateDir: t.TempDir(), Getenv: func(name string) string {
		if name == "ProgramData" {
			return system
		}
		return ""
	}})
	if why := in.systemLocation(exe); !strings.Contains(why, "ProgramData") {
		t.Errorf("through a junction: %q (final path %q)", why, finalPath(exe))
	}
	other := filepath.Join(root, "elsewhere", "cxt.exe")
	_ = os.MkdirAll(filepath.Dir(other), 0o755)
	_ = os.WriteFile(other, []byte("program"), 0o755)
	if why := in.systemLocation(other); why != "" {
		t.Errorf("another folder: %q", why)
	}
}

// A program moved aside just now (its change time, which a rename sets) is
// kept; one moved long enough ago is removed.
func TestWindowsLeftoversWaitForTheirAge(t *testing.T) {
	dir := t.TempDir()
	if !ownsFile(dir, nil, 0) {
		t.Skip("files this process creates are not its user's (an elevated process?)")
	}
	program := filepath.Join(dir, "program.exe")
	if err := os.WriteFile(program, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	// An old modification time, as the program moved aside keeps.
	long := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(program, long, long)
	old := filepath.Join(dir, ".cxt-old-age.exe")
	if err := os.Rename(program, old); err != nil {
		t.Fatal(err)
	}
	in := NewInstaller(InstallerOptions{StateDir: t.TempDir()})
	in.removeLeftovers(dir)
	if _, err := os.Lstat(old); err != nil {
		t.Fatalf("a program just moved aside was removed: %v", err)
	}
	oldAge := leftoverOldAge
	t.Cleanup(func() { leftoverOldAge = oldAge })
	leftoverOldAge = -time.Minute
	in.removeLeftovers(dir)
	if _, err := os.Lstat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an old leftover was not removed: %v", err)
	}
}

// The test files of access left by a process that was killed are removed
// an hour later, as the other leftovers next to the program.
func TestWindowsLeftoverWriteChecksAreRemoved(t *testing.T) {
	dir := t.TempDir()
	check := filepath.Join(dir, ".cxt-write-check-123")
	if err := os.WriteFile(check, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !ownsFile(check, nil, 0) {
		t.Fatal("a file this process created is not its user's")
	}
	fresh := filepath.Join(dir, ".cxt-write-check-456")
	if err := os.WriteFile(fresh, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(check, long, long)
	NewInstaller(InstallerOptions{StateDir: t.TempDir()}).removeLeftovers(dir)
	if _, err := os.Lstat(check); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an old write check was not removed: %v", err)
	}
	if _, err := os.Lstat(fresh); err != nil {
		t.Errorf("a write check of now was removed: %v", err)
	}
}
