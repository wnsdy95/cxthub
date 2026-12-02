package platform

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// This process runs, an ended and waited-for child does not, and no
// process has a number of zero or less.
func TestStateOf(t *testing.T) {
	if got := StateOf(os.Getpid()); got != ProcessRunning {
		t.Fatalf("this process: %v", got)
	}
	child := helper(t, "report", filepath.Join(t.TempDir(), "marker"), "0s")
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	if got := StateOf(child.Process.Pid); got == ProcessRunning {
		t.Fatalf("an ended child: %v", got)
	}
	for _, pid := range []int{0, -1} {
		if got := StateOf(pid); got != ProcessGone {
			t.Errorf("process %d: %v", pid, got)
		}
	}
}

// The detached program runs after SpawnDetached returned, in the folder
// given, and SpawnDetached does not wait for it.
func TestSpawnDetachedRuns(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, marker := t.TempDir(), filepath.Join(t.TempDir(), "marker")
	t.Setenv("CXT_PLATFORM_HELPER", "report")
	t.Setenv("CXT_PLATFORM_MARKER", marker)
	t.Setenv("CXT_PLATFORM_SLEEP", "2s")
	start := time.Now()
	if err := SpawnDetached(dir, exe, "-test.run=^$"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("SpawnDetached waited %v for the program", took)
	}
	lines := readMarker(t, marker)
	pid := markerPID(t, lines)
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
	if got := StateOf(pid); got != ProcessRunning {
		t.Errorf("the detached program, which waits two seconds: %v", got)
	}
	want, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.Stat(lines[1]); err != nil || !os.SameFile(got, want) {
		t.Fatalf("the program runs in %s, not in %s: %v", lines[1], dir, err)
	}
	if err := SpawnDetached(dir, filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a program that does not exist was started")
	}
}

// WaitExit returns when the process ends, at once for a number no process
// has, and when ctx ends while the process still runs.
func TestWaitExit(t *testing.T) {
	child := helper(t, "report", filepath.Join(t.TempDir(), "marker"), "300ms")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	// A child that ended is gone only once it is waited for on Unix.
	go func() { _ = child.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	WaitExit(ctx, child.Process.Pid, 10*time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("WaitExit did not return when the process ended")
	}
	start := time.Now()
	WaitExit(context.Background(), 0, time.Second)
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Fatalf("WaitExit waited %v for no process", took)
	}
	short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	WaitExit(short, os.Getpid(), 10*time.Millisecond)
	if short.Err() == nil {
		t.Fatal("WaitExit returned while the process runs and ctx had not ended")
	}
}
