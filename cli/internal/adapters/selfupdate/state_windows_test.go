package selfupdate

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A Windows file's identity is its volume and file ID, read through a
// handle; its owner is its owner SID compared with the token's user; a write
// is probed with a test file.
func TestWindowsIdentityOwnerAndAccess(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.exe"), filepath.Join(dir, "b.exe")
	for _, name := range []string{a, b} {
		if err := os.WriteFile(name, []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	idA, idB := identityNow(t, a), identityNow(t, b)
	if !idA.Known || !idB.Known || idA == idB || idA != identityNow(t, a) {
		t.Fatalf("identities %+v %+v", idA, idB)
	}
	if err := os.Rename(a, filepath.Join(dir, "c.exe")); err != nil {
		t.Fatal(err)
	}
	if got := identityNow(t, filepath.Join(dir, "c.exe")); got != idA {
		t.Errorf("a renamed file has another identity: %+v", got)
	}
	f, err := os.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	mine, ownerErr := platform.IsOwner(f)
	_ = f.Close()
	if owns := ownsFile(b, nil, 0); owns != (mine && ownerErr == nil) {
		t.Errorf("ownsFile %v, IsOwner %v %v", owns, mine, ownerErr)
	}
	t.Logf("RESULT a file this process created is this user's: %v (%v)", mine, ownerErr)
	if err := access(dir, 2); err != nil {
		t.Errorf("the test's own folder cannot be written: %v", err)
	}
	if err := access(filepath.Join(dir, "missing"), 2); err == nil {
		t.Error("a missing folder can be written")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".cxt-write-check-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Inspect of a Windows cxt: the platform, and a problem only where the token
// or the file calls for one. Updates are installed only by cxt update.
func TestWindowsInspect(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "cxt.exe")
	if err := os.WriteFile(exe, []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := NewInstaller(InstallerOptions{StateDir: filepath.Join(t.TempDir(), ".cxt", "update"), Version: "9.9.8",
		Executable: func() (string, error) { return exe, nil }})
	target := in.Inspect(context.Background(), false)
	t.Logf("RESULT Inspect: %+v; systemProblem %q", target, systemProblem())
	if target.Platform != "windows_"+in.opt.GOARCH || target.Path == "" {
		t.Errorf("target %+v", target)
	}
	if problem := systemProblem(); problem != "" && target.Problem != problem {
		t.Errorf("the token's problem %q is not the target's %q", problem, target.Problem)
	}
	store, _ := newTestStore(t, nil)
	if sw := store.Switches(); sw.ManualOnly != domain.WindowsManualOnly {
		t.Errorf("switches %+v", sw)
	}
	if mode, _ := domain.AutomaticUpdateMode(domain.UpdateSwitches{Kind: domain.BuildRelease, Consent: domain.ConsentOn, ManualOnly: manualOnly}); mode == domain.UpdateInstall {
		t.Error("a Windows cxt installs updates by itself")
	}
}
