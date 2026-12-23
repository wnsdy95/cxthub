package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// secretsServer keeps the encrypted list beside what the test server does.
type secretsServer struct {
	http.Handler
	sealed map[string]any
	bodies []string
}

func (s *secretsServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/secrets") && r.Method == http.MethodGet:
		if s.sealed == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(s.sealed)
	case strings.HasSuffix(r.URL.Path, "/secrets") && r.Method == http.MethodPut:
		raw, _ := io.ReadAll(r.Body)
		s.bodies = append(s.bodies, string(raw))
		s.sealed = nil
		_ = json.Unmarshal(raw, &s.sealed)
		s.sealed["revision"] = "r1"
		_, _ = w.Write([]byte(`{"revision":"r1"}`))
	case strings.HasSuffix(r.URL.Path, "/repos") && r.Method == http.MethodPost:
		raw, _ := io.ReadAll(r.Body)
		_, _ = w.Write(raw)
	default:
		s.Handler.ServeHTTP(w, r)
	}
}

// The whole of it: the person picks the option in the conversation, the agent
// runs the command, which works once the passphrase is there, and the string
// is masked as a team key from then on.
func TestSuspectedIsAddedToTheTeamKeys(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	shared := &secretsServer{Handler: f.fake}
	server := httptest.NewServer(shared)
	t.Cleanup(server.Close)
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_SECRETS_PASSPHRASE", "")
	mainTestGit(t, f.repo, "remote", "add", "origin", "https://git.example.test/synthetic/work.git")
	f.run("config", "secrets.suspected", "ask")
	f.automatic()
	one, two, alone := suspectedCmdValue("team one", 44), suspectedCmdValue("team two", 44), suspectedCmdValue("team alone", 44)
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "DB_" + "PASSWORD=" + one + "\nAPI_" + "TOKEN=" + two},
		suspectedCmdRecord{"user", "w2", "p2", "02", "and " + alone})
	f.collect()
	add := func(ref string) error {
		t.Helper()
		t.Setenv("CLAUDECODE", "1")
		t.Setenv("CLAUDE_CODE_SESSION_ID", "work")
		t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
		defer t.Setenv("CLAUDECODE", "")
		out, err := segmentsTestRunErr(t, "secrets", "add", "--suspected", ref)
		f.printed.WriteString(out)
		if err != nil {
			f.printed.WriteString(err.Error())
		}
		return err
	}
	call := suspectedCalls(t, f.agent("work", "cli", "secrets", "suspected"))[0]
	group, single := call.Questions[0].Header, call.Questions[1].Header
	// The agent alone adds nothing, and the person is still asked.
	if err := add(single); err == nil || !strings.Contains(err.Error(), "no person said so") {
		t.Fatalf("%v", err)
	}
	// The tool writes the answer a moment after the agent goes on.
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		time.Sleep(300 * time.Millisecond)
		f.pick("work", call, "Mask all and add", "Mask on this")
	}()
	err := add(group)
	<-answered
	if err == nil || !strings.Contains(err.Error(), "no team passphrase on this computer") || !strings.Contains(err.Error(), "cxt secrets add --suspected "+group) {
		t.Fatalf("%v", err)
	}
	if len(shared.bodies) != 0 {
		t.Fatal("something was sent")
	}
	if list := f.run("secrets", "suspected"); !strings.Contains(list, group+".1 is masked but not in the team keys yet") || !strings.Contains(list, "No suspected secrets wait") {
		t.Errorf("the listing says:\n%s", list)
	}
	t.Setenv("CXT_SECRETS_PASSPHRASE", "amber orbit violet meadow")
	// A list that Git would commit, and Claude Code show, is not written.
	ignore := filepath.Join(f.repo, ".gitignore")
	if err := os.WriteFile(ignore, []byte("!.cxtsecrets\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := add(group); err == nil || !strings.Contains(err.Error(), "Git does not ignore .cxtsecrets") || len(shared.bodies) != 0 {
		t.Fatalf("%v", err)
	}
	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	if err := add(group); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", f.repo, "status", "--porcelain", "--untracked-files=all", "--", ".cxtsecrets").Output(); err != nil || len(out) != 0 {
		t.Errorf("Git sees the list: %s %v", out, err)
	}
	listed, err := os.ReadFile(filepath.Join(f.repo, ".cxtsecrets"))
	if err != nil || string(listed) != one+"\n"+two+"\n" {
		t.Fatalf("%v: %d bytes listed", err, len(listed))
	}
	if list := f.run("secrets", "suspected"); strings.Contains(list, "S-") {
		t.Errorf("still open:\n%s", list)
	}
	f.collect()
	if out := f.document("work"); strings.Contains(out, one) || strings.Contains(out, two) || strings.Contains(out, alone) || !strings.Contains(out, capture.RedactedToken) || !strings.Contains(out, "«redacted:suspected»") {
		t.Error("the conversation is not masked as the list says")
	}
	// Taken out by the team, it stays masked here and no agent adds it again.
	if err := os.WriteFile(filepath.Join(f.repo, ".cxtsecrets"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := add(group); err == nil || len(shared.bodies) != 1 {
		t.Errorf("added again: %v", err)
	}
	f.collect()
	if out := f.document("work"); strings.Contains(out, one) {
		t.Error("the value is uploaded")
	}
	state, _, err := capture.SuspectedStrings.Load(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, question := range state.Questions {
		for _, held := range question.Strings {
			if held.Answer != domain.SuspectedMaskHere {
				t.Errorf("%s.%d is left as %q", question.Code, held.Number, held.Answer)
			}
		}
	}
	for _, value := range []string{one, two, alone} {
		if strings.Contains(f.printed.String(), value) || strings.Contains(strings.Join(shared.bodies, ""), value) {
			t.Error("a value was printed or sent as written")
		}
	}
}

// cxt init does not fill a list from .env that Git would commit.
func TestInitWritesNoSecretsListGitWouldCommit(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	for name, text := range map[string]string{".env": "DB=synthetic-value\n", ".cxtsecrets": "old\n"} {
		if err := os.WriteFile(filepath.Join(f.repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list := filepath.Join(f.repo, ".cxtsecrets")
	mainTestGit(t, f.repo, "add", "-f", ".cxtsecrets")
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}
	if out := f.run("init", "--no-hooks"); !strings.Contains(out, "Git does not ignore .cxtsecrets here") {
		t.Errorf("init says:\n%s", out)
	}
	if _, err := os.Stat(list); !os.IsNotExist(err) {
		t.Errorf("the list was written: %v", err)
	}
	mainTestGit(t, f.repo, "rm", "-q", "--cached", ".cxtsecrets")
	if out := f.run("init", "--no-hooks"); !strings.Contains(out, "1 values extracted") {
		t.Errorf("init says:\n%s", out)
	}
}
