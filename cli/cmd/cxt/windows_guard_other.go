//go:build !windows

package main

import "io"

// windowsPreviewGuard stops nothing: only a Windows build is kept to a few
// commands until cxt is released for Windows (windows_guard_windows.go).
func windowsPreviewGuard([]string, func(string) string, io.Writer) (code int, stop bool) {
	return 0, false
}
