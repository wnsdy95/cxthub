package platform

import (
	"context"
	"os/exec"
	"time"
)

// GitProcess is the Git process that runs a hook, held so that a program the
// hook starts can wait for it to end: in a pre-push hook, the Git process
// that pushes. Git has no hook after a push, so what a push changes can be
// read only once that process has ended.
type GitProcess struct {
	pid int
	// handle is, on Windows, an inheritable handle of the process with
	// SYNCHRONIZE access; zero on Unix.
	handle uintptr
}

// HookGitProcess returns the Git process that runs the hook this process was
// started by. scriptParent is what the hook script passes as its parent,
// $PPID.
//
// On Unix Git runs the script itself, so its parent is that Git process, and
// HookGitProcess returns it when it is a process number above 1.
//
// On Windows scriptParent is ignored: Git for Windows runs the script with
// its MSYS sh, whose process numbers are its own, and whose parent is 1 when
// a native program started it. The Git process is the nearest ancestor of
// this process whose image is git.exe; a parent counts only if it was created
// before its child, because Windows passes the number of a process that ended
// to the next one. The process is opened at once, so that it is the same
// process for as long as the handle is held. ok is false when no such
// process is found; the hook then does not wait.
func HookGitProcess(scriptParent int) (GitProcess, bool) { return hookGitProcess(scriptParent) }

// Close releases what p holds. A program started with SpawnDetachedWaitingFor
// keeps its own copy.
func (p GitProcess) Close() { closeGitProcess(p) }

// SpawnDetachedWaitingFor is SpawnDetached for a program that waits for p: it
// is started with args followed by the word that names p to WaitForWord (on
// Unix the process number, as the hook scripts have always passed it; on
// Windows the handle, which the program inherits).
func SpawnDetachedWaitingFor(p GitProcess, dir, program string, args ...string) error {
	cmd, err := startDetached(func() *exec.Cmd {
		cmd := exec.Command(program, append(append([]string{}, args...), p.word())...)
		cmd.Dir = dir
		p.inheritBy(cmd)
		return cmd
	})
	if err != nil {
		return err
	}
	return cmd.Process.Release()
}

// WaitForInherited waits, in a program SpawnDetachedWaitingFor started on
// Windows, for the process that word names, until it ends or ctx ends, and
// reports true. For any other word, such as a process number, it waits for
// nothing and reports false: the caller waits for that number itself, as it
// always has. On Unix it always reports false.
func WaitForInherited(ctx context.Context, word string, poll time.Duration) bool {
	return waitForInherited(ctx, word, poll)
}
