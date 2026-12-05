package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Until cxt replaces itself on Windows, a Windows cxt says so, reads no
// system switch, writes nothing under ~/.cxt and replaces nothing, and the
// owner and identity of a file are unknown, which every check takes for
// another user's file and another program.
func TestWindowsFailsClosed(t *testing.T) {
	ctx := context.Background()
	store, home := newTestStore(t, nil)
	if err := os.WriteFile(filepath.Join(home, "system-update.json"), []byte(`{"auto":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if sw := store.Switches(); sw.SystemOff || sw.SystemNote != "" || sw.StateProblem != notOnThisSystem {
		t.Errorf("switches %+v", sw)
	}
	if problem := store.HomeProblem(); problem != notOnThisSystem {
		t.Errorf("HomeProblem %q", problem)
	}
	if err := store.WriteCheck(); err == nil || err.Error() != notOnThisSystem {
		t.Errorf("WriteCheck: %v", err)
	}
	if err := store.Update(ctx, false, func(*domain.UpdateState) error { return nil }); err == nil {
		t.Error("the state was saved")
	}
	if err := store.SetConsent(domain.ConsentOn, time.Now()); err == nil {
		t.Error("the answer was saved")
	}
	store.NoteCrash("hook", "9.9.9", time.Now())
	if _, err := os.Lstat(filepath.Join(home, ".cxt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("something was written in the home folder: %v", err)
	}

	exe := filepath.Join(home, "cxt.exe")
	if err := os.WriteFile(exe, []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := NewInstaller(InstallerOptions{StateDir: filepath.Join(home, ".cxt", "update"), Version: "9.9.8",
		Executable: func() (string, error) { return exe, nil }})
	target := in.Inspect(ctx, false)
	if target.Problem != notOnThisSystem || target.Path == "" || target.Platform != "windows_"+in.opt.GOARCH {
		t.Errorf("target %+v", target)
	}
	if _, err := in.Install(ctx, target, domain.InstallPlan{}); err == nil {
		t.Error("cxt replaced itself on Windows")
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	if id := identityOf(info); id.Known {
		t.Errorf("identity %+v", id)
	}
	if uid, ok := ownerOf(info); ok {
		t.Errorf("owner %d", uid)
	}
	if err := access(home, 2); err == nil {
		t.Error("access says the folder may be written")
	}
	if raw, err := os.ReadFile(exe); err != nil || string(raw) != "program" {
		t.Fatalf("the program was changed: %q, %v", raw, err)
	}
}
