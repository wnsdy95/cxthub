package platform

import (
	"context"
	"os/exec"
	"time"
)

// SpawnDetached starts program with args in the folder dir and does not
// wait for it: what a hook starts must outlive the hook, the terminal and
// the agent that ran the hook. Its standard input, output and error are the
// null device, and it inherits no other descriptor or handle of this
// process. The program's process is released, not waited for.
func SpawnDetached(dir, program string, args ...string) error {
	cmd, err := startDetached(func() *exec.Cmd {
		cmd := exec.Command(program, args...)
		cmd.Dir = dir
		return cmd
	})
	if err != nil {
		return err
	}
	return cmd.Process.Release()
}

// ProcessState is what the system says of a process number.
type ProcessState int

const (
	// ProcessUnknown: the system did not say.
	ProcessUnknown ProcessState = iota
	// ProcessRunning: a process with this number runs, possibly another
	// user's.
	ProcessRunning
	// ProcessGone: no process with this number runs.
	ProcessGone
)

// StateOf asks the system about process pid without changing it. No
// process has a number of zero or less.
func StateOf(pid int) ProcessState {
	if pid <= 0 {
		return ProcessGone
	}
	return stateOf(pid)
}

// WaitExit returns once process pid has ended or ctx has ended, looking
// every poll. On Windows it holds a handle of the process meanwhile, so
// that the number cannot pass to another process before it is seen to end.
func WaitExit(ctx context.Context, pid int, poll time.Duration) {
	if pid <= 0 {
		return
	}
	waitExit(ctx, pid, poll)
}

// pollExit is WaitExit by asking StateOf every poll.
func pollExit(ctx context.Context, pid int, poll time.Duration) {
	for StateOf(pid) == ProcessRunning && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
}
