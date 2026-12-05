package platform

import (
	"context"
	"errors"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// inheritedWord begins the word that names an inherited process handle.
const inheritedWord = "handle:"

// gitAncestorDepth bounds the walk from this process to Git: git.exe, the
// sh.exe that runs the hook, the sh.exe that forks for a command of the
// script, then cxt.exe, with room for a wrapper or two.
const gitAncestorDepth = 16

func hookGitProcess(int) (GitProcess, bool) {
	handle, pid, err := gitAncestor()
	if err != nil {
		return GitProcess{}, false
	}
	return GitProcess{pid: int(pid), handle: uintptr(handle)}, true
}

func closeGitProcess(p GitProcess) {
	if p.handle != 0 {
		_ = syscall.CloseHandle(syscall.Handle(p.handle))
	}
}

// word names the handle: a process the program inherits it in has it under
// the same value.
func (p GitProcess) word() string {
	return inheritedWord + strconv.FormatUint(uint64(p.handle), 10)
}

// inheritBy lets the program inherit the handle. syscall.StartProcess passes
// CreateProcess a list of the handles to inherit, so only these and the
// standard handles reach the program.
func (p GitProcess) inheritBy(cmd *exec.Cmd) {
	if p.handle == 0 {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.AdditionalInheritedHandles = append(cmd.SysProcAttr.AdditionalInheritedHandles, syscall.Handle(p.handle))
}

func waitForInherited(ctx context.Context, word string, poll time.Duration) bool {
	value, ok := strings.CutPrefix(word, inheritedWord)
	if !ok {
		return false
	}
	raw, err := strconv.ParseUint(value, 10, 64)
	if err != nil || raw == 0 {
		// Not a handle this program was given: nothing to wait for.
		return true
	}
	handle := syscall.Handle(raw)
	defer syscall.CloseHandle(handle)
	step := uint32(min(max(poll.Milliseconds(), 1), math.MaxUint32-1))
	for ctx.Err() == nil {
		event, err := syscall.WaitForSingleObject(handle, step)
		if err != nil || event != syscall.WAIT_TIMEOUT {
			return true
		}
	}
	return true
}

// errNoGit says that no ancestor of this process is a running git.exe.
var errNoGit = errors.New("no Git process among the ancestors")

// processSnapshot is one snapshot of the system's processes: each one's
// parent and image name.
func processSnapshot() (map[uint32]syscall.ProcessEntry32, error) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snapshot)
	all := map[uint32]syscall.ProcessEntry32{}
	entry := syscall.ProcessEntry32{Size: uint32(unsafe.Sizeof(syscall.ProcessEntry32{}))}
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		all[entry.ProcessID] = entry
	}
	if !errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return all, nil
}

// createdAt is when the process behind handle was created, in 100 ns units.
func createdAt(handle syscall.Handle) (int64, error) {
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return 0, err
	}
	return creation.Nanoseconds(), nil
}

// gitAncestor returns an inheritable handle, with SYNCHRONIZE access, of the
// nearest ancestor of this process whose image is git.exe, and its number.
func gitAncestor() (syscall.Handle, uint32, error) {
	all, err := processSnapshot()
	if err != nil {
		return 0, 0, err
	}
	child := uint32(syscall.Getpid())
	self, err := syscall.OpenProcess(processQueryLimitedInformation, false, child)
	if err != nil {
		return 0, 0, err
	}
	childCreated, err := createdAt(self)
	_ = syscall.CloseHandle(self)
	if err != nil {
		return 0, 0, err
	}
	for depth := 0; depth < gitAncestorDepth; depth++ {
		entry, ok := all[child]
		if !ok || entry.ParentProcessID == 0 || entry.ParentProcessID == child {
			return 0, 0, errNoGit
		}
		parent, listed := all[entry.ParentProcessID]
		if !listed {
			return 0, 0, errNoGit
		}
		handle, err := syscall.OpenProcess(processQueryLimitedInformation|syscall.SYNCHRONIZE, true, entry.ParentProcessID)
		if err != nil {
			return 0, 0, errNoGit
		}
		// A parent created after its child is another process that was
		// given the number of the parent that ended.
		parentCreated, err := createdAt(handle)
		if err != nil || parentCreated > childCreated {
			_ = syscall.CloseHandle(handle)
			return 0, 0, errNoGit
		}
		if strings.EqualFold(syscall.UTF16ToString(parent.ExeFile[:]), "git.exe") {
			return handle, entry.ParentProcessID, nil
		}
		_ = syscall.CloseHandle(handle)
		child, childCreated = entry.ParentProcessID, parentCreated
	}
	return 0, 0, errNoGit
}
