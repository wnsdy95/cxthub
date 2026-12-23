package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// From the entry point, with the real readers and a server that keeps every
// byte it is sent: a token cxt knows by its form and a value listed in
// .cxtsecrets are masked in the conversation, wherever they stand in it,
// before anything of it leaves the computer. This holds for a person's push
// and for the automatic run, which goes on from what it sent before, also for
// a value that is listed only after it was read.
func TestNoSecretOfAConversationLeavesTheComputer(t *testing.T) {
	base, repo, _ := segmentsTestFixture(t)
	home := filepath.Join(base, "home")
	if _, err := gitctx.NewSetupMarker().MarkSetUp(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	token, listed, later := "ghp_"+suspectedCmdValue("token", 36), suspectedCmdValue("listed", 24), "later-"+suspectedCmdValue("later", 24)
	list := func(values ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, ".cxtsecrets"), []byte(strings.Join(values, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list(listed)
	both := token + " and " + listed
	// The subject of the commit the session made holds them too, and one that
	// is listed only after it was uploaded.
	commit := exec.Command("git", "-C", repo, "commit", "--amend", "--date=2031-01-02T03:00:05Z", "-m", "deploy with "+both+" by "+later)
	commit.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_COMMITTER_DATE=2031-01-02T03:00:05Z")
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	sha := string(head)
	path := filepath.Join(home, ".claude", "projects", "-synthetic", "masked.jsonl")
	write := func(lines ...string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(strings.Join(lines, "")); err != nil {
			t.Fatal(err)
		}
	}
	write(guardTestLine(t, repo, "user", "s1", "masked", "p1", "00.100", "use "+both),
		guardTestLine(t, repo, "assistant", "s2", "masked", "", "01.100", []any{map[string]any{"type": "tool_use", "id": "call-9", "name": "Bash", "input": map[string]any{"command": "deploy " + both}}}),
		guardTestLine(t, repo, "user", "s3", "masked", "p1", "06.100", []any{map[string]any{"type": "tool_result", "tool_use_id": "call-9", "content": "[main (root-commit) " + sha[:7] + "] first\nused " + both}}),
		guardTestLine(t, repo, "assistant", "s4", "masked", "", "07.100", []any{map[string]any{"type": "text", "text": "I used " + both}}))

	stored := `{"revision":1,"body_hash":"` + segmentsTestBodyHash + `","changed":true}`
	var fake *segmentsTestServer
	var sent bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		sent.WriteString(r.URL.String() + "\n")
		sent.Write(body)
		fake.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	begin := func() {
		fake = &segmentsTestServer{chunks: map[string][]byte{}, manifests: map[string]segmentsTestManifest{}, token: "synthetic-token",
			answer: func(string) (int, string) { return http.StatusOK, stored }}
		sent.Reset()
	}
	// check looks for the values in every request, and in the conversations,
	// which travel in chunks, after joining each one's chunks.
	check := func(run string, present string, values ...string) {
		t.Helper()
		all := sent.String()
		for _, manifest := range fake.manifests {
			for _, chunk := range manifest.Chunks {
				all += string(fake.chunks[chunk])
			}
			all += "\n"
		}
		for _, value := range values {
			if strings.Contains(all, value) {
				t.Errorf("%s: %q was sent", run, value)
			}
		}
		if !strings.Contains(all, present) {
			t.Errorf("%s: the masked conversation was not sent: no %q", run, present)
		}
	}
	const marks = "«redacted:github-token» and {this is deleted by security policy}"

	begin()
	segmentsTestRun(t, "segments", "push")
	if len(fake.summaries) == 0 {
		t.Error("no summary was sent, so none was looked through")
	}
	check("a person's push", "I used "+marks, token, listed)
	check("a person's push", `"subject":"deploy with `+marks+` by `+later, token, listed)

	statePath := filepath.Join(repo, ".git", "cxt", "collector-v1.json")
	collect := func() {
		t.Helper()
		if raw, err := os.ReadFile(statePath); err == nil {
			var state domain.CollectorState
			if err := json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
			state.LastRun = nil
			moved, _ := json.Marshal(state)
			if err := os.WriteFile(statePath, moved, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := segmentsTestRunErr(t, "git-hook", "segment-collect"); err != nil {
			t.Fatal(err)
		}
	}
	begin()
	collect()
	check("an automatic run", "I used "+marks, token, listed)

	write(guardTestLine(t, repo, "user", "s5", "masked", "p2", "20.100", "again "+both+" with "+later))
	begin()
	collect()
	check("an automatic run that goes on", "again "+marks, token, listed)

	list(listed, later)
	begin()
	collect()
	check("an automatic run after a value was listed", "I used "+marks, token, listed, later)
	check("an automatic run after a value was listed", `"subject":"deploy with `+marks+` by {this is deleted by security policy}"`, token, listed, later)
}
