package platform

import (
	"context"
	"errors"
	"math"
	"os/exec"
	"syscall"
	"time"
)

// Process creation flags and an access right that the syscall package does
// not name (WinBase.h, WinNT.h).
const (
	createNoWindow                 = 0x08000000 // CREATE_NO_WINDOW
	createBreakawayFromJob         = 0x01000000 // CREATE_BREAKAWAY_FROM_JOB
	processQueryLimitedInformation = 0x00001000 // PROCESS_QUERY_LIMITED_INFORMATION
)

// startDetached starts the command build makes
//   - with a console of its own that has no window (CREATE_NO_WINDOW): no
//     window opens, closing the terminal that ran the hook does not end it,
//     and the console programs it starts in turn (git.exe, sqlite3.exe) use
//     that console instead of each opening a visible one, as they would
//     under DETACHED_PROCESS, which leaves it without any console;
//   - in a process group of its own (CREATE_NEW_PROCESS_GROUP), so that
//     Ctrl+C does not reach it;
//   - out of the job object of this process (CREATE_BREAKAWAY_FROM_JOB), so
//     that a runner that ends its job when the hook returns does not end it
//     too. A job that does not allow breakaway makes CreateProcess fail with
//     ERROR_ACCESS_DENIED; the command is then started again in the job, the
//     only way left.
//
// Nothing like closeInheritedOnExec is needed: syscall.StartProcess passes
// CreateProcess a PROC_THREAD_ATTRIBUTE_HANDLE_LIST of the three standard
// handles only (here the null device), so no other inheritable handle that
// this process holds reaches the program (Go 1.26 syscall/exec_windows.go).
//
// What build sets in SysProcAttr, such as handles to inherit, is kept.
func startDetached(build func() *exec.Cmd) (*exec.Cmd, error) {
	const flags = createNoWindow | syscall.CREATE_NEW_PROCESS_GROUP
	start := func(creation uint32) (*exec.Cmd, error) {
		cmd := build()
		if cmd.SysProcAttr == nil {
			cmd.SysProcAttr = &syscall.SysProcAttr{}
		}
		cmd.SysProcAttr.CreationFlags = creation
		return cmd, cmd.Start()
	}
	cmd, err := start(flags | createBreakawayFromJob)
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		cmd, err = start(flags)
	}
	return cmd, err
}

// stateOf opens the process for SYNCHRONIZE and asks whether it has ended.
// Opening succeeds for a process that has ended while any handle of it is
// still open, so success alone does not mean that it runs. A number that no
// process has fails with ERROR_INVALID_PARAMETER; a process this user may
// not open (another user's, or a protected one) fails with
// ERROR_ACCESS_DENIED and exists, as EPERM of kill(pid, 0) means on Unix.
func stateOf(pid int) ProcessState {
	if uint64(pid) > math.MaxUint32 {
		return ProcessGone
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation|syscall.SYNCHRONIZE, false, uint32(pid))
	switch {
	case errors.Is(err, errorInvalidParameter):
		return ProcessGone
	case errors.Is(err, syscall.ERROR_ACCESS_DENIED):
		return ProcessRunning
	case err != nil:
		return ProcessUnknown
	}
	defer syscall.CloseHandle(h)
	event, err := syscall.WaitForSingleObject(h, 0)
	switch {
	case err != nil:
		return ProcessUnknown
	case event == syscall.WAIT_TIMEOUT:
		return ProcessRunning
	case event == syscall.WAIT_OBJECT_0:
		return ProcessGone
	}
	return ProcessUnknown
}

// waitExit holds a handle of the process while it waits, so that its number
// cannot pass to another process meanwhile, and wakes when it ends or every
// poll to look at ctx. A process it may not open for SYNCHRONIZE is asked
// about every poll instead.
func waitExit(ctx context.Context, pid int, poll time.Duration) {
	if uint64(pid) > math.MaxUint32 {
		return
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, errorInvalidParameter) {
		return
	}
	if err != nil {
		pollExit(ctx, pid, poll)
		return
	}
	defer syscall.CloseHandle(h)
	// INFINITE is 0xFFFFFFFF; a step stays below it.
	step := uint32(min(max(poll.Milliseconds(), 1), math.MaxUint32-1))
	for ctx.Err() == nil {
		event, err := syscall.WaitForSingleObject(h, step)
		if err != nil || event != syscall.WAIT_TIMEOUT {
			return
		}
	}
}
