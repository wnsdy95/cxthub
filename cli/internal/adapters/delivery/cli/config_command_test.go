package cli

import (
	"io"
	"os"
	"os/exec"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
)

// What cxt config prints and refuses for each key: read, changed, and set
// back with default.
func TestConfigPrintsAndSetsEachKey(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	t.Chdir(repo)
	run := func(args ...string) (string, string) {
		t.Helper()
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout := os.Stdout
		os.Stdout = write
		runErr := Run(&Container{}, append([]string{"cxt", "config"}, args...))
		os.Stdout = stdout
		write.Close()
		out, err := io.ReadAll(read)
		read.Close()
		if err != nil {
			t.Fatal(err)
		}
		if runErr != nil {
			return string(out), runErr.Error()
		}
		return string(out), ""
	}
	for _, step := range []struct{ key, value, printed, refused string }{
		{"segments.auto", "", "segments.auto = on (default)\n", ""},
		{"segments.auto", "off", "segments.auto = off\n", ""},
		{"segments.auto", "", "segments.auto = off\n", ""},
		{"segments.auto", "maybe", "", "segments.auto must be on|off: \"maybe\""},
		{"segments.auto", "on", "segments.auto = on (default)\n", ""},
		{"segments.auto", "default", "segments.auto = on (default)\n", ""},
		{"segments.computer", "", "segments.computer = off (default)\n", ""},
		{"segments.computer", "on", "segments.computer = on\n", ""},
		{"segments.computer", "", "segments.computer = on\n", ""},
		{"segments.computer", "maybe", "", "segments.computer must be on|off: \"maybe\""},
		{"segments.computer", "off", "segments.computer = off (default)\n", ""},
		{"segments.computer", "default", "segments.computer = off (default)\n", ""},
		{"segments.peer_messages", "", "segments.peer_messages = on (default)\n", ""},
		{"segments.peer_messages", "off", "segments.peer_messages = off\n", ""},
		{"segments.peer_messages", "", "segments.peer_messages = off\n", ""},
		{"segments.peer_messages", "maybe", "", "segments.peer_messages must be on|off: \"maybe\""},
		{"segments.peer_messages", "on", "segments.peer_messages = on (default)\n", ""},
		{"segments.peer_messages", "default", "segments.peer_messages = on (default)\n", ""},
		{"segments.hide_paths", "", "segments.hide_paths = on (default)\n", ""},
		{"segments.hide_paths", "off", "segments.hide_paths = off\n", ""},
		{"segments.hide_paths", "", "segments.hide_paths = off\n", ""},
		{"segments.hide_paths", "maybe", "", "segments.hide_paths must be on|off: \"maybe\""},
		{"segments.hide_paths", "on", "segments.hide_paths = on (default)\n", ""},
		{"segments.hide_paths", "default", "segments.hide_paths = on (default)\n", ""},
		{"capture.identity", "", "capture.identity = legacy\n", ""},
		{"capture.identity", "legacy", "capture.identity = legacy\n", ""},
		{"capture.identity", "default", "capture.identity = legacy\n", ""},
		{"capture.identity", "maybe", "", "capture.identity takes legacy or default: unsupported document identity: \"maybe\""},
		{"secrets.scrub", "", "secrets.scrub = standard (default)\n", ""},
		{"secrets.scrub", "strict", "secrets.scrub = strict\n", ""},
		{"secrets.scrub", "standard", "secrets.scrub = standard\n", ""},
		{"secrets.scrub", "maybe", "", "secrets.scrub must be off|standard|strict: \"maybe\""},
		{"secrets.scrub", "off", "secrets.scrub = off\n", ""},
		{"secrets.scrub", "default", "secrets.scrub = standard (default)\n", ""},
		{"secrets.redact", "XX", "secrets.redact = XX\n", ""},
		{"secrets.redact", "", "secrets.redact = XX\n", ""},
		{"secrets.redact", "default", "secrets.redact = " + capture.RedactedToken + " (default)\n", ""},
		{"secrets.minlen", "", "secrets.minlen = 4 (default)\n", ""},
		{"secrets.minlen", "7", "secrets.minlen = 7\n", ""},
		{"secrets.minlen", "", "secrets.minlen = 7\n", ""},
		{"secrets.minlen", "many", "", "secrets.minlen must be a number: \"many\""},
	} {
		args := []string{step.key}
		if step.value != "" {
			args = append(args, step.value)
		}
		if out, err := run(args...); out != step.printed || err != step.refused {
			t.Errorf("cxt config %q: printed %q, refused %q; want %q, %q", args, out, err, step.printed, step.refused)
		}
	}
}
