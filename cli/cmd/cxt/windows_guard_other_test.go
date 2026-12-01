//go:build !windows

package main

import (
	"strings"
	"testing"
)

// Outside Windows the guard stops no command and reads no variable.
func TestWindowsPreviewGuardStopsNothingHere(t *testing.T) {
	getenv := func(name string) string {
		t.Errorf("the guard read %s", name)
		return ""
	}
	for _, args := range [][]string{{"cxt"}, {"cxt", "setup"}, {"cxt", "hook", "--provider", "claude", "--event", "Stop"}, {"cxt", "git-hook", "segment-collect"}} {
		var stderr strings.Builder
		if code, stop := windowsPreviewGuard(args, getenv, &stderr); code != 0 || stop || stderr.Len() != 0 {
			t.Errorf("%q: code %d, stop %v, said %q", args, code, stop, stderr.String())
		}
	}
}
