package main

import (
	"fmt"
	"io"
)

// windowsPreviewVariable set to 1 lets a Windows build run every command
// before cxt is released for Windows.
const windowsPreviewVariable = "CXT_WINDOWS_PREVIEW"

// windowsPreviewGuard keeps a Windows build of cxt, however it was built (go
// install included), to the commands that only look, until cxt is released
// for Windows: version, help and doctor. The port is not finished, and a
// Windows cxt that collected sessions, installed hooks or wrote repository
// state between releases would leave what a released one would have to
// repair. hook and git-hook end at once with exit status 0 and print
// nothing, as an agent and Git expect of them, so that hooks a Windows
// computer shares with others (a committed .claude/settings.json, a hooks
// folder) neither fail nor collect. Every other command fails with one line
// that says why. stop is true when cxt must exit with code now.
func windowsPreviewGuard(args []string, getenv func(string) string, stderr io.Writer) (code int, stop bool) {
	if getenv(windowsPreviewVariable) == "1" || len(args) < 2 {
		return 0, false
	}
	switch args[1] {
	case "version", "--version", "help", "-h", "--help", "doctor":
		return 0, false
	case "hook", "git-hook":
		return 0, true
	}
	fmt.Fprintf(stderr, "cxt: this Windows build of cxt runs only `cxt version`, `cxt help [command]` and `cxt doctor` until cxt is released for Windows; set %s=1 to run `cxt %s` anyway\n",
		windowsPreviewVariable, args[1])
	return 1, true
}
