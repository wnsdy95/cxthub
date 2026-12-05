//go:build windows && windowsintegration

package platform

// Integration tests that need Windows itself and Git for Windows. They run in
// the cli-windows-integration job of .github/workflows/ci.yml:
//
//	go test -tags windowsintegration -run Windows ./internal/adapters/platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var (
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procGetConsoleWindow         = kernel32.NewProc("GetConsoleWindow")
)

// Job object limits (WinNT.h).
const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitBreakawayOK         = 0x00000800
	jobObjectLimitKillOnJobClose      = 0x00002000
)

// jobObjectExtendedLimit is JOBOBJECT_EXTENDED_LIMIT_INFORMATION.
type jobObjectExtendedLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
	IoCounters              [6]uint64
	ProcessMemoryLimit      uintptr
	JobMemoryLimit          uintptr
	PeakProcessMemoryUsed   uintptr
	PeakJobMemoryUsed       uintptr
}

func init() {
	// "console": write this process's number and whether it has a console
	// window, then wait CXT_PLATFORM_SLEEP.
	moreHelpers["console"] = func() {
		window, _, _ := procGetConsoleWindow.Call()
		writeMarker(fmt.Sprintf("%d\nwindow=%v\n", os.Getpid(), window != 0))
	}
	// "jobparent": put this process into a new job that ends every process
	// in it when it closes (with CXT_PLATFORM_JOB_FLAGS added), start a
	// "console" helper detached, write the marker and end, which closes the
	// job.
	moreHelpers["jobparent"] = func() {
		flags, _ := strconv.ParseUint(os.Getenv("CXT_PLATFORM_JOB_FLAGS"), 10, 32)
		job, _, err := procCreateJobObjectW.Call(0, 0)
		if job == 0 {
			fail("CreateJobObject", err)
		}
		limit := jobObjectExtendedLimit{LimitFlags: jobObjectLimitKillOnJobClose | uint32(flags)}
		if r, _, err := procSetInformationJobObject.Call(job, jobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limit)), unsafe.Sizeof(limit)); r == 0 {
			fail("SetInformationJobObject", err)
		}
		self, _ := syscall.GetCurrentProcess()
		if r, _, err := procAssignProcessToJobObject.Call(job, uintptr(self)); r == 0 {
			fail("AssignProcessToJobObject", err)
		}
		exe, _ := os.Executable()
		_ = os.Setenv("CXT_PLATFORM_HELPER", "console")
		_ = os.Setenv("CXT_PLATFORM_MARKER", os.Getenv("CXT_PLATFORM_CHILD_MARKER"))
		_ = os.Setenv("CXT_PLATFORM_SLEEP", "60s")
		if err := SpawnDetached(os.TempDir(), exe, "-test.run=^$"); err != nil {
			fail("SpawnDetached", err)
		}
		// The job ends the program with it unless the program left it, so
		// the job is closed only once the program has said who it is.
		child := os.Getenv("CXT_PLATFORM_CHILD_MARKER")
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(child); err == nil {
				break
			}
		}
		_ = os.Setenv("CXT_PLATFORM_MARKER", os.Getenv("CXT_PLATFORM_PARENT_MARKER"))
		writeMarker("spawned\n")
		os.Exit(0)
	}
	// "pushing": run by a pre-push hook. Find the Git process that runs
	// the hook, say whether it runs, and start a "waiter" detached that
	// waits for it.
	moreHelpers["pushing"] = func() {
		git, found := HookGitProcess(1)
		running := found && StateOf(git.pid) == ProcessRunning
		if found {
			exe, _ := os.Executable()
			_ = os.Setenv("CXT_PLATFORM_HELPER", "waiter")
			_ = os.Setenv("CXT_PLATFORM_GIT_PID", strconv.Itoa(git.pid))
			_ = os.Setenv("CXT_PLATFORM_SLEEP", "")
			marker := os.Getenv("CXT_PLATFORM_MARKER")
			_ = os.Setenv("CXT_PLATFORM_MARKER", os.Getenv("CXT_PLATFORM_WAITER_MARKER"))
			if err := SpawnDetachedWaitingFor(git, os.TempDir(), exe, "-test.run=^$"); err != nil {
				fail("SpawnDetachedWaitingFor", err)
			}
			_ = os.Setenv("CXT_PLATFORM_MARKER", marker)
			git.Close()
		}
		writeMarker(fmt.Sprintf("found=%v\nrunning=%v\npid=%d\n", found, running, git.pid))
	}
	// "waiter": wait for the process the last argument names, then say
	// whether the Git process has ended.
	moreHelpers["waiter"] = func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		waited := WaitForInherited(ctx, os.Args[len(os.Args)-1], 50*time.Millisecond)
		pid, _ := strconv.Atoi(os.Getenv("CXT_PLATFORM_GIT_PID"))
		writeMarker(fmt.Sprintf("waited=%v\ngit-gone=%v\ntimed-out=%v\n", waited, StateOf(pid) == ProcessGone, ctx.Err() != nil))
	}
}

func fail(what string, err error) {
	fmt.Fprintln(os.Stderr, what+":", err)
	os.Exit(3)
}

// Test 1 of the design's Windows integration tests, its second half: in a
// pre-push hook that Git for Windows runs, the Git process that pushes is
// found among the ancestors and is running, and a program started detached
// with its handle wakes once it has ended.
func TestWindowsPrePushFindsAndWaitsForTheGitProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	remote, repo := filepath.Join(base, "remote.git"), filepath.Join(base, "my repo")
	marker, waiter := filepath.Join(base, "pushing"), filepath.Join(base, "waiter")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(base, "no-gitconfig"),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test",
			"CXT_PLATFORM_HELPER=pushing", "CXT_PLATFORM_MARKER="+marker, "CXT_PLATFORM_WAITER_MARKER="+waiter)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(base, "init", "-q", "--bare", remote)
	git(base, "init", "-q", "-b", "main", repo)
	git(repo, "remote", "add", "origin", remote)
	git(repo, "commit", "-q", "--allow-empty", "-m", "first")
	hook := "#!/bin/sh\n'" + filepath.ToSlash(exe) + "' '-test.run=^$' </dev/null >/dev/null 2>&1\nexit 0\n"
	if err := os.WriteFile(filepath.Join(repo, ".git", "hooks", "pre-push"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "push", "-q", "origin", "main")

	pushing := readMarker(t, marker)
	if len(pushing) < 2 || pushing[0] != "found=true" || pushing[1] != "running=true" {
		t.Fatalf("in the pre-push hook: %q", pushing)
	}
	woke := readMarker(t, waiter)
	if len(woke) < 3 || woke[0] != "waited=true" || woke[1] != "git-gone=true" || woke[2] != "timed-out=false" {
		t.Fatalf("the waiter: %q", woke)
	}
}

// Test 3 of the design's Windows integration tests: a detached program
// outlives the process that started it when that process is in a job that
// ends its processes as it closes, and has no console window. A job that
// does not allow breakaway keeps the program in it; what happens then is
// recorded, not asserted: no flag lets a process leave such a job.
func TestWindowsDetachedProgramOutlivesAKillOnCloseJob(t *testing.T) {
	for _, allows := range []bool{true, false} {
		t.Run(fmt.Sprintf("breakaway-ok=%v", allows), func(t *testing.T) {
			base := t.TempDir()
			parentMarker, childMarker := filepath.Join(base, "parent"), filepath.Join(base, "child")
			flags := "0"
			if allows {
				flags = strconv.Itoa(jobObjectLimitBreakawayOK)
			}
			parent := helper(t, "jobparent", parentMarker, "", "CXT_PLATFORM_JOB_FLAGS="+flags,
				"CXT_PLATFORM_PARENT_MARKER="+parentMarker, "CXT_PLATFORM_CHILD_MARKER="+childMarker)
			if out, err := parent.CombinedOutput(); err != nil {
				t.Fatalf("the parent: %v\n%s", err, out)
			}
			if got := readMarker(t, parentMarker); len(got) != 1 || got[0] != "spawned" {
				t.Fatalf("the parent: %q", got)
			}
			child := readMarker(t, childMarker)
			pid, err := strconv.Atoi(child[0])
			if err != nil || len(child) < 2 {
				t.Fatalf("the child: %q", child)
			}
			defer func() {
				if process, err := os.FindProcess(pid); err == nil {
					_ = process.Kill()
				}
			}()
			if child[1] != "window=false" {
				t.Errorf("the detached program has a console window: %q", child[1])
			}
			// The parent has ended and its job has closed.
			time.Sleep(time.Second)
			state := StateOf(pid)
			if allows && state != ProcessRunning {
				t.Fatalf("the detached program ended with the job that allowed breakaway: state %v", state)
			}
			t.Logf("breakaway-ok=%v: the detached program is %s after the job closed", allows, map[ProcessState]string{ProcessRunning: "running", ProcessGone: "gone", ProcessUnknown: "unknown"}[state])
		})
	}
}

// A detached program started from a folder whose path is longer than 260
// characters (design test 9) starts and runs there.
func TestWindowsDetachedProgramStartsInALongPath(t *testing.T) {
	dir := t.TempDir()
	for len(dir) <= 300 {
		dir = filepath.Join(dir, strings.TrimSpace(strings.Repeat("deep folder ", 4)))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "marker")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CXT_PLATFORM_HELPER", "report")
	t.Setenv("CXT_PLATFORM_MARKER", marker)
	t.Setenv("CXT_PLATFORM_SLEEP", "")
	if err := SpawnDetached(dir, exe, "-test.run=^$"); err != nil {
		t.Fatal(err)
	}
	got := readMarker(t, marker)
	if len(got) != 2 || !strings.EqualFold(filepath.Clean(strings.TrimPrefix(got[1], `\\?\`)), filepath.Clean(dir)) {
		t.Fatalf("the program reported %q, want its folder %q", got, dir)
	}
}
