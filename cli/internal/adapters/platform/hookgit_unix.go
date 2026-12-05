//go:build unix

package platform

import (
	"context"
	"os/exec"
	"strconv"
	"time"
)

func hookGitProcess(scriptParent int) (GitProcess, bool) {
	// The first process of a system is no Git, and nothing below it is a
	// process.
	if scriptParent <= 1 {
		return GitProcess{}, false
	}
	return GitProcess{pid: scriptParent}, true
}

func closeGitProcess(GitProcess) {}

func (p GitProcess) word() string { return strconv.Itoa(p.pid) }

func (GitProcess) inheritBy(*exec.Cmd) {}

func waitForInherited(context.Context, string, time.Duration) bool { return false }
