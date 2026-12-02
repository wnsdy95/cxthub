//go:build unix

package platform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// startDetached starts the command build makes in a session of its own
// (setsid), after marking every descriptor above standard error
// close-on-exec.
func startDetached(build func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := build()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	closeInheritedOnExec()
	return cmd, cmd.Start()
}

// closeInheritedOnExec marks every descriptor above standard error
// close-on-exec, as /dev/fd lists them (Linux and macOS). What Go opens is
// close-on-exec already; a descriptor this process was handed without it,
// such as a pipe of the shell, the agent or the tool runner that started
// cxt, would otherwise stay open in a detached program for as long as it
// runs, and whoever waits for that pipe's end would wait for it too. This
// process keeps every descriptor it has; only the programs it starts from
// now on do not get them.
func closeInheritedOnExec() {
	dir, err := os.Open("/dev/fd")
	if err != nil {
		return
	}
	defer dir.Close()
	self := int(dir.Fd())
	names, _ := dir.Readdirnames(-1)
	for _, name := range names {
		fd, err := strconv.Atoi(name)
		if err != nil || fd <= 2 || fd == self {
			continue
		}
		syscall.CloseOnExec(fd)
	}
}

// stateOf sends signal 0. A process of another user exists too: asking
// about it is refused (EPERM), not unanswered.
func stateOf(pid int) ProcessState {
	err := syscall.Kill(pid, 0)
	switch {
	case err == nil, errors.Is(err, syscall.EPERM):
		return ProcessRunning
	case errors.Is(err, syscall.ESRCH):
		return ProcessGone
	}
	return ProcessUnknown
}

// waitExit asks every poll: a process that is not a child of this one
// cannot be waited for.
func waitExit(ctx context.Context, pid int, poll time.Duration) { pollExit(ctx, pid, poll) }
