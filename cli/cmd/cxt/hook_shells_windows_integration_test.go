//go:build windows && windowsintegration

package main

// Integration test 2 of the Windows port's design: the agent hook command
// that cxt setup writes, run through the four shells an agent may use on
// Windows. It runs in the cli-windows-integration job of
// .github/workflows/ci.yml:
//
//	go test -tags windowsintegration -run Windows ./cmd/cxt

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitBash is Git for Windows' bash, which Claude Code runs hooks with; the
// bash.exe in System32 is WSL's, which a Windows cxt.exe is not for.
func gitBash(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("git --exec-path: %v", err)
	}
	// <Git>/mingw64/libexec/git-core -> <Git>/bin/bash.exe
	root := filepath.Dir(filepath.Dir(filepath.Dir(filepath.FromSlash(strings.TrimSpace(string(out))))))
	bash := filepath.Join(root, "bin", "bash.exe")
	if _, err := os.Stat(bash); err != nil {
		t.Fatalf("Git for Windows' bash is not at %s: %v", bash, err)
	}
	return bash
}

func TestWindowsAgentHookCommandRunsThroughEveryShell(t *testing.T) {
	base := filepath.Join(t.TempDir(), "José O'Brien tools")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(base, "cxt.exe")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	home := filepath.Join(t.TempDir(), "home")
	work := filepath.Join(t.TempDir(), "work")
	for _, dir := range []string{home, filepath.Join(home, "AppData", "Roaming"), filepath.Join(home, "AppData", "Local"), work} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{
		"PATH=" + base + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + home, "USERPROFILE=" + home,
		"APPDATA=" + filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA=" + filepath.Join(home, "AppData", "Local"),
		"CXT_AUTO_UPDATE=off", "CXT_WINDOWS_PREVIEW=1",
	}
	// The command cxt setup writes into the agents' settings, bare: the
	// shell finds cxt.exe on PATH.
	const command = "cxt hook --provider claude --event Stop"
	shells := map[string][]string{
		"bash":       {gitBash(t), "-c", command},
		"pwsh":       {"pwsh", "-NoProfile", "-NonInteractive", "-Command", command},
		"powershell": {"powershell", "-NoProfile", "-NonInteractive", "-Command", command},
		"cmd":        {"cmd", "/c", command},
	}
	for name, argv := range shells {
		t.Run(name, func(t *testing.T) {
			if _, err := exec.LookPath(argv[0]); err != nil {
				t.Fatalf("%s is not installed on this runner: %v", argv[0], err)
			}
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Dir = work
			cmd.Env = append(os.Environ(), env...)
			input, _ := json.Marshal(map[string]string{"session_id": "s1", "hook_event_name": "Stop", "cwd": work})
			cmd.Stdin = bytes.NewReader(input)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if err != nil {
				t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", name, err, stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("%s: the hook printed on standard output: %q", name, stdout.String())
			}
			if strings.Contains(stderr.String(), "cxt hook:") || strings.Contains(stderr.String(), "panic") {
				t.Fatalf("%s: the hook failed: %s", name, stderr.String())
			}
		})
	}
}
