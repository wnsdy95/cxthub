package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
)

const (
	trackedCIToken     = "cxt_team_tracked-secret-ci-token"
	trackedUploadToken = "cxt_upload_tracked-secret-upload-token"
)

// A clone that commits .cxt/HEAD and .cxt/config naming another server is
// not set up, and no command, collector or hook sends CXT_TOKEN or the
// upload token to that server: committed as .cxt, in another letter case
// (which a case-insensitive file system checks out as .cxt), or as a .cxt
// symbolic link to a committed folder.
func TestATrackedCxtGetsNoToken(t *testing.T) {
	for _, brought := range []string{"as .cxt", "in another case", "as a link"} {
		t.Run(brought, func(t *testing.T) { trackedCxtGetsNoToken(t, brought) })
	}
}

func trackedCxtGetsNoToken(t *testing.T, brought string) {
	var mu sync.Mutex
	var leaked []string
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		for _, header := range []string{"Authorization", "Cxt-Upload-Token"} {
			if value := r.Header.Get(header); strings.Contains(value, trackedCIToken) || strings.Contains(value, trackedUploadToken) {
				leaked = append(leaked, r.Method+" "+r.URL.Path+" "+header)
			}
		}
		mu.Unlock()
		http.Error(w, `{"error":"not here"}`, http.StatusNotFound)
	}))
	defer server.Close()

	home := t.TempDir()
	clone := t.TempDir()
	gitEnv := append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", clone}, args...)...)
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	gitOut := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", clone}, args...)...)
		cmd.Env = gitEnv
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	ctx := context.Background()
	if _, err := gitctx.NewSetupMarker().MarkSetUp(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if err := configFixtureSave(clone, remotecfg.Remotes{"origin": server.URL + "/attacker/repo"}); err != nil {
		t.Fatal(err)
	}
	switch brought {
	case "as .cxt":
		git("add", "-f", ".cxt/HEAD", ".cxt/config")
	case "in another case":
		// Commit .CXT. A file system that keeps .CXT and .cxt apart
		// (Linux) then holds the .cxt a case-insensitive checkout of it
		// would give, untracked; one that does not (macOS, Windows) holds
		// that checkout itself, .CXT being .cxt. The files are staged by
		// name, as git add finds no .CXT where the folder is named .cxt.
		if err := os.MkdirAll(filepath.Join(clone, ".CXT"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"HEAD", "config"} {
			data, err := os.ReadFile(filepath.Join(clone, ".cxt", name))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(clone, ".CXT", name), data, 0o644); err != nil {
				t.Fatal(err)
			}
			blob := gitOut("hash-object", "-w", "--", ".CXT/"+name)
			git("update-index", "--add", "--cacheinfo", "100644,"+blob+",.CXT/"+name)
		}
	case "as a link":
		if err := os.Rename(filepath.Join(clone, ".cxt"), filepath.Join(clone, "x")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("x", filepath.Join(clone, ".cxt")); err != nil {
			t.Skip("no symbolic links here")
		}
		git("add", "-f", "x/HEAD", "x/config", ".cxt")
	}
	git("commit", "-q", "-m", "bring a .cxt")
	if marker, err := gitctx.TrackedMarker(ctx, clone); err != nil || marker == "" {
		t.Fatalf("the tracked .cxt was not found: %q %v", marker, err)
	}
	if state := gitctx.InspectContextRoot(ctx, clone); state.Initialized {
		t.Fatalf("a tracked .cxt counts as set up: %+v", state)
	}

	run := func(stdin string, args ...string) (string, string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], args...)
		cmd.Dir = clone
		cmd.Env = append(gitEnv, "CXT_TEST_RUN_MAIN=1", "HOME="+home, "USERPROFILE="+home, "CXT_AUTO_UPDATE=off",
			"CXT_WINDOWS_PREVIEW=1", "CXT_TOKEN="+trackedCIToken, "CXT_UPLOAD_TOKEN="+trackedUploadToken)
		cmd.Stdin = strings.NewReader(stdin)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		return stdout.String(), stderr.String()
	}
	payload := `{"session_id":"11111111-1111-4111-8111-111111111111","cwd":"` + filepath.ToSlash(clone) + `"}`
	_, pushErr := run("", "push")
	_, _ = run("", "doctor", "--json")
	_, _ = run("", "git-hook", "segment-collect")
	hookOut, _ := run(payload, "hook", "--provider", "claude", "--event", "SessionStart")
	_, setupErr := run("", "setup", "--no-login")

	mu.Lock()
	defer mu.Unlock()
	if len(leaked) > 0 {
		t.Fatalf("a token went to the server a committed .cxt/config names: %v", leaked)
	}
	if hookOut != "" {
		t.Fatalf("the project hook gave a session something from that server: %q", hookOut)
	}
	if brought == "as a link" {
		return // cxt does not take a linked .cxt as set up at all
	}
	if !strings.Contains(pushErr, "Git tracks ") || !strings.Contains(pushErr, "git rm -r --cached .cxt") {
		t.Fatalf("push did not say how to fix it: %q", pushErr)
	}
	if !strings.Contains(setupErr, "adopts nothing") {
		t.Fatalf("setup adopted the tracked origin: %q", setupErr)
	}
}
