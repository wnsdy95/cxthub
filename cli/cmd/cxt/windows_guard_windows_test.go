package main

import (
	"strings"
	"testing"
)

// A Windows build runs version, help and doctor, ends hook and git-hook at
// once with status 0 and nothing printed, refuses every other command with
// one line, and runs everything with CXT_WINDOWS_PREVIEW=1.
func TestWindowsPreviewGuard(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		preview string
		code    int
		stop    bool
		says    string
	}{
		{args: []string{"cxt"}},
		{args: []string{"cxt", "version"}},
		{args: []string{"cxt", "--version"}},
		{args: []string{"cxt", "help"}},
		{args: []string{"cxt", "help", "setup"}},
		{args: []string{"cxt", "-h"}},
		{args: []string{"cxt", "--help"}},
		{args: []string{"cxt", "doctor"}},
		{args: []string{"cxt", "doctor", "--json"}},
		{args: []string{"cxt", "hook", "--provider", "claude", "--event", "Stop"}, stop: true},
		{args: []string{"cxt", "git-hook", "segment-collect"}, stop: true},
		{args: []string{"cxt", "git-hook", "update-check"}, stop: true},
		{args: []string{"cxt", "setup"}, code: 1, stop: true, says: "set CXT_WINDOWS_PREVIEW=1 to run `cxt setup` anyway"},
		{args: []string{"cxt", "update"}, code: 1, stop: true, says: "`cxt update`"},
		{args: []string{"cxt", "segments", "push"}, code: 1, stop: true, says: "until cxt is released for Windows"},
		{args: []string{"cxt", "setup"}, preview: "1"},
		{args: []string{"cxt", "hook", "--provider", "claude", "--event", "Stop"}, preview: "1"},
		{args: []string{"cxt", "setup"}, preview: "yes", code: 1, stop: true, says: "CXT_WINDOWS_PREVIEW=1"},
	} {
		var stderr strings.Builder
		getenv := func(name string) string {
			if name == windowsPreviewVariable {
				return tc.preview
			}
			return ""
		}
		code, stop := windowsPreviewGuard(tc.args, getenv, &stderr)
		said := stderr.String()
		if code != tc.code || stop != tc.stop || !strings.Contains(said, tc.says) || (tc.says == "") != (said == "") || strings.Count(said, "\n") > 1 {
			t.Errorf("%q with %s=%q: code %d, stop %v, said %q", tc.args, windowsPreviewVariable, tc.preview, code, stop, said)
		}
	}
}
