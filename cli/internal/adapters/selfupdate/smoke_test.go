package selfupdate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// stub writes a candidate program whose cases are shell lines. A Windows
// cxt runs no candidate: it does not replace itself.
func stub(t *testing.T, body string) string {
	t.Helper()
	requireUpdateState(t)
	path := filepath.Join(t.TempDir(), "cxt")
	writeProgram(t, path, []byte("#!/bin/sh\n"+body+"\n"))
	return path
}

func TestSmokeRunsEntryPoints(t *testing.T) {
	old := smokeTimeout
	smokeTimeout = 2 * time.Second
	t.Cleanup(func() { smokeTimeout = old })
	t.Setenv("CXT_TOKEN", "cxt_token_of_the_person")
	t.Setenv("CXT_REMOTE", "https://cxthub.example/api/v1")
	t.Setenv("GIT_DIR", "/somewhere/.git")
	realHome, _ := os.UserHomeDir()
	ctx := context.Background()
	state := t.TempDir()

	// What a release does: a version line, and silence with exit 0 elsewhere.
	// The candidate runs in a scratch HOME and folder, with none of the
	// person's CXT_ or GIT_ variables and automatic updates off.
	good := stub(t, `[ -z "$CXT_TOKEN$CXT_REMOTE$GIT_DIR" ] || exit 3
[ "$CXT_AUTO_UPDATE" = off ] || exit 4
[ "$HOME" != "`+realHome+`" ] || exit 5
case "$PWD" in "$HOME"*) exit 6 ;; esac
[ -n "$GIT_CEILING_DIRECTORIES" ] || exit 7
input=$(cat)
[ "$input" = "{}" ] || exit 8
case "$1" in version) echo "cxt 9.9.9" ;; esac
exit 0`)
	if err := runSmoke(ctx, good, "9.9.9", state, false); err != nil {
		t.Fatalf("a good candidate: %v", err)
	}
	for name, c := range map[string]struct {
		body    string
		outcome domain.UpdateOutcome
		post    bool
	}{
		"exit 2 on a hook":             {`case "$1" in version) echo "cxt 9.9.9" ;; hook) exit 2 ;; esac`, domain.OutcomeVerification, false},
		"exit 2 on UserPromptSubmit":   {`case "$1$5" in version) echo "cxt 9.9.9" ;; hookUserPromptSubmit) exit 2 ;; esac`, domain.OutcomeVerification, false},
		"prints on a hook":             {`case "$1" in version) echo "cxt 9.9.9" ;; hook) echo '{"decision":"block"}' ;; esac`, domain.OutcomeVerification, false},
		"exit 2 on the Git hook wake":  {`case "$1$2" in version) echo "cxt 9.9.9" ;; git-hookwake) exit 2 ;; esac`, domain.OutcomeVerification, false},
		"hangs in the collector":       {`case "$1$2" in version) echo "cxt 9.9.9" ;; git-hooksegment-collect) exec sleep 30 ;; esac`, domain.OutcomeDoesNotStart, false},
		"the wrong version":            {`echo "cxt 9.9.8"`, domain.OutcomeVerification, false},
		"exit 1 on version":            {`exit 1`, domain.OutcomeVerification, false},
		"killed by a signal":           {`kill -9 $$`, domain.OutcomeDoesNotStart, false},
		"post: the hook Stop fails":    {`case "$1" in version) echo "cxt 9.9.9" ;; hook) exit 1 ;; esac`, domain.OutcomeVerification, true},
		"post: the version is another": {`echo "cxt 1.0.0"`, domain.OutcomeVerification, true},
		// The hook entry point always exits 0, so a hook that rejects the
		// arguments the agents pass, or panics, shows only on stderr and in
		// the crash log of the scratch HOME.
		"a hook that rejects its arguments": {`case "$1" in version) echo "cxt 9.9.9" ;; hook) echo 'cxt hook: hook: unknown flag "--provider"' >&2 ;; esac`, domain.OutcomeVerification, false},
		"a hook that panics": {`case "$1" in version) echo "cxt 9.9.9" ;; hook) echo 'cxt hook: recovered from a panic: boom' >&2
  mkdir -p "$HOME/.cxt/update" && echo "hook 9.9.9 2026-12-05T09:00:00Z" >>"$HOME/.cxt/update/crashes" ;; esac`, domain.OutcomeVerification, false},
		"post: a hook that panics":     {`case "$1" in version) echo "cxt 9.9.9" ;; hook) echo 'cxt hook: recovered from a panic: boom' >&2 ;; esac`, domain.OutcomeVerification, true},
		"a crash noted without a word": {`case "$1" in version) echo "cxt 9.9.9" ;; git-hook) mkdir -p "$HOME/.cxt/update" && echo "collector 9.9.9 2026-12-05T09:00:00Z" >>"$HOME/.cxt/update/crashes" ;; esac`, domain.OutcomeVerification, false},
		"a Go panic of the Git hook":   {`case "$1" in version) echo "cxt 9.9.9" ;; git-hook) echo 'panic: runtime error' >&2 ;; esac`, domain.OutcomeVerification, false},
	} {
		err := runSmoke(ctx, stub(t, c.body), "9.9.9", state, c.post)
		if outcomeOf(err) != c.outcome {
			t.Errorf("%s: %v, want %s", name, err, c.outcome)
		}
	}
	// A file this computer cannot run at all does not start here, and the
	// message names the system, with no security wording.
	garbage := filepath.Join(t.TempDir(), "cxt")
	writeProgram(t, garbage, []byte{0x7f, 'E', 'L', 'F', 0, 0, 0, 0, 1, 2, 3})
	err := runSmoke(ctx, garbage, "9.9.9", state, false)
	if outcomeOf(err) != domain.OutcomeDoesNotStart || !strings.Contains(err.Error(), systemName()) {
		t.Errorf("exec format error: %v", err)
	}
	// What a healthy release may print on stderr outside a hook is no failure.
	chatty := stub(t, `case "$1" in version) echo "cxt 9.9.9" ;; git-hook) echo "cxt: this folder is not a repository" >&2 ;; esac`)
	if err := runSmoke(ctx, chatty, "9.9.9", state, false); err != nil {
		t.Errorf("a Git hook note on stderr: %v", err)
	}
	// The post-install check runs only the version and the end of a turn.
	onlyPrompt := stub(t, `case "$1$5" in version) echo "cxt 9.9.9" ;; hookUserPromptSubmit) exit 2 ;; esac`)
	if err := runSmoke(ctx, onlyPrompt, "9.9.9", state, true); err != nil {
		t.Errorf("post-install check: %v", err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(state, "smoke-*")); len(leftovers) != 0 {
		t.Errorf("scratch folders left: %v", leftovers)
	}
}

// When the caller's time runs out while a healthy candidate runs (the
// collector's update step has five minutes, and a slow download can use most
// of them), the failure is temporary: the release is not marked as one that
// does not start here.
func TestSmokeDeadlineOfTheCallerIsTemporary(t *testing.T) {
	old := smokeTimeout
	smokeTimeout = 5 * time.Second
	t.Cleanup(func() { smokeTimeout = old })
	slow := stub(t, `case "$1" in version) echo "cxt 9.9.9" ;; hook) sleep 1 ;; esac`)
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	err := runSmoke(ctx, slow, "9.9.9", t.TempDir(), false)
	if outcomeOf(err) != domain.OutcomeTemporary || !strings.Contains(err.Error(), "ran out of time") {
		t.Fatalf("%v", err)
	}
	// Its own timeout, with the caller's time left, still means it hangs.
	smokeTimeout = 300 * time.Millisecond
	if err := runSmoke(context.Background(), slow, "9.9.9", t.TempDir(), false); outcomeOf(err) != domain.OutcomeDoesNotStart {
		t.Fatalf("a hanging hook: %v", err)
	}
}

// On Windows the first command gets its own, longer time, as a scan can hold
// a new program's first start, and running out of it is temporary; a later
// command that hangs still does not start. The rules are those of a Windows
// cxt, run here with a shell stub.
func TestSmokeFirstCommandOnWindowsMayTakeLongButNotForever(t *testing.T) {
	oldGOOS, oldFirst, oldTimeout := smokeGOOS, smokeFirstTimeout, smokeTimeout
	t.Cleanup(func() { smokeGOOS, smokeFirstTimeout, smokeTimeout = oldGOOS, oldFirst, oldTimeout })
	// What must finish gets plenty of time, as a busy computer can take long to
	// start a stub; only what must run out of time gets little.
	const plenty, little = 30 * time.Second, 300 * time.Millisecond
	smokeGOOS, smokeFirstTimeout, smokeTimeout = "windows", plenty, plenty
	slowFirst := stub(t, `case "$1" in version) sleep 1; echo "cxt 9.9.9" ;; esac`)
	if err := runSmoke(context.Background(), slowFirst, "9.9.9", t.TempDir(), false); err != nil {
		t.Fatalf("a slow first start: %v", err)
	}
	smokeFirstTimeout = little
	if err := runSmoke(context.Background(), slowFirst, "9.9.9", t.TempDir(), false); outcomeOf(err) != domain.OutcomeTemporary {
		t.Fatalf("a first start that ran out of time: %v", err)
	}
	smokeFirstTimeout, smokeTimeout = plenty, little
	hangingHook := stub(t, `case "$1" in version) echo "cxt 9.9.9" ;; hook) sleep 1 ;; esac`)
	if err := runSmoke(context.Background(), hangingHook, "9.9.9", t.TempDir(), false); outcomeOf(err) != domain.OutcomeDoesNotStart {
		t.Fatalf("a hanging hook: %v", err)
	}
}
