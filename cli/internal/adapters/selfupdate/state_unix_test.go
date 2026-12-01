//go:build unix

package selfupdate

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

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
