//go:build unix

package githooks

import "testing"

// TestHookScriptBytesOnUnixNeverChange pins the bytes of the v4 script on
// Unix. Every earlier cxt that installed a v4 script wrote exactly these
// bytes, and Upgrade leaves a script alone as long as it carries this
// version's marker, so a change here without a new marker would leave two
// different scripts in use under one version. Windows writes the program's
// path with '/' (platform.HookProgramPath); that is the only difference.
func TestHookScriptBytesOnUnixNeverChange(t *testing.T) {
	const want = `#!/bin/sh
# cxt-hook v4 (managed by cxt — 'cxt hooks uninstall' to remove)
user_status=0
if [ -x "$0.pre-cxt" ]; then
  "$0.pre-cxt" "$@" || user_status=$?
fi
CXT='/usr/local/bin/cxt'
[ -x "$CXT" ] || CXT=cxt
command -v "$CXT" >/dev/null 2>&1 || exit "$user_status"
"$CXT" git-hook wake "${0##*/}" "$PPID" </dev/null >/dev/null 2>&1 || true
exit "$user_status"
`
	if got := script("/usr/local/bin/cxt"); got != want {
		t.Fatalf("the v4 hook script changed on Unix:\n%s\nwant:\n%s", got, want)
	}
	const quoted = `CXT='/home/o'"'"'brien/my tools\bin/cxt'` + "\n"
	if got := script(`/home/o'brien/my tools\bin/cxt`); !containsLine(got, quoted) {
		t.Fatalf("a Unix path with a quote, a space and a backslash is not kept as it is:\n%s", got)
	}
}

func containsLine(text, line string) bool {
	for start := 0; start < len(text); {
		end := start
		for end < len(text) && text[end] != '\n' {
			end++
		}
		if end < len(text) && text[start:end+1] == line {
			return true
		}
		start = end + 1
	}
	return false
}

func TestEveryUnixScriptNamesTheProgramAsHooksDo(t *testing.T) {
	for _, program := range []string{"/usr/local/bin/cxt", `/home/o'brien/my tools\bin/cxt`, "cxt"} {
		if !namesProgramAsHooksDo(script(program)) {
			t.Errorf("the script for %q would be rewritten at every hook", program)
		}
	}
}
