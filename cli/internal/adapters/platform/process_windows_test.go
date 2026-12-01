package platform

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A detached program inherits no handle of its caller: os.Pipe's handles are
// inheritable on Windows, yet the pipe reaches its end when this process
// closes its write end, while the detached program still runs.
func TestSpawnDetachedKeepsNoPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "marker")
	t.Setenv("CXT_PLATFORM_HELPER", "report")
	t.Setenv("CXT_PLATFORM_MARKER", marker)
	t.Setenv("CXT_PLATFORM_SLEEP", "10s")
	if err := SpawnDetached(t.TempDir(), exe, "-test.run=^$"); err != nil {
		t.Fatal(err)
	}
	pid := markerPID(t, readMarker(t, marker))
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		var b [1]byte
		_, err := r.Read(b[:])
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("the pipe: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the pipe did not reach its end: the detached program keeps the caller's handle open")
	}
	if got := StateOf(pid); got != ProcessRunning {
		t.Fatalf("the detached program, which waits ten seconds: %v", got)
	}
}

// The System process (4) runs and may not be opened by everyone: either
// way it is said to run. A number above 32 bits names no process.
func TestStateOfWindowsNumbers(t *testing.T) {
	if got := StateOf(4); got != ProcessRunning {
		t.Errorf("the System process: %v", got)
	}
	if above := uint64(math.MaxUint32) + 4; math.MaxInt > math.MaxUint32 {
		if got := StateOf(int(above)); got != ProcessGone {
			t.Errorf("a number above 32 bits: %v", got)
		}
	}
}
