package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

type suspectedCmdFixture struct {
	t          *testing.T
	base, repo string
	projects   string
	fake       *segmentsTestServer
	collected  string
	printed    strings.Builder
	lines      int
}

// newSuspectedCmdFixture is a repository cxt is set up in, with a server made
// for the test.
func newSuspectedCmdFixture(t *testing.T) *suspectedCmdFixture {
	t.Helper()
	base, repo, _ := segmentsTestFixture(t)
	if _, err := gitctx.NewSetupMarker().MarkSetUp(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	stored := `{"revision":1,"body_hash":"` + segmentsTestBodyHash + `","changed":true}`
	f := &suspectedCmdFixture{t: t, base: base, repo: repo, projects: filepath.Join(base, "home", ".claude", "projects", "-synthetic"),
		fake: &segmentsTestServer{chunks: map[string][]byte{}, manifests: map[string]segmentsTestManifest{}, token: "synthetic-token",
			answer: func(string) (int, string) { return http.StatusOK, stored }}}
	server := httptest.NewServer(f.fake)
	t.Cleanup(server.Close)
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "home", ".cache"))
	// The tests may run in an agent's own shell.
	for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_REMOTE", "CLAUDE_PROJECT_DIR", "CODEX_THREAD_ID", "CODEX_SANDBOX"} {
		t.Setenv(name, "")
	}
	return f
}

type suspectedCmdRecord struct {
	kind, id, prompt, at string
	content              any
}

func (f *suspectedCmdFixture) write(session string, records ...suspectedCmdRecord) {
	f.t.Helper()
	file, err := os.OpenFile(filepath.Join(f.projects, session+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	for _, each := range records {
		line := map[string]any{"type": each.kind, "uuid": each.id, "sessionId": session, "timestamp": "2031-01-02T04:00:" + each.at + ".000Z", "cwd": f.repo, "gitBranch": "main", "message": map[string]any{"role": each.kind, "content": each.content}}
		if each.prompt != "" {
			line["promptId"] = each.prompt
		}
		raw, err := json.Marshal(line)
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err := file.Write(append(raw, '\n')); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *suspectedCmdFixture) run(args ...string) string {
	f.t.Helper()
	out := segmentsTestRun(f.t, args...)
	f.printed.WriteString(out)
	return out
}

// document is the conversation the server has of a session now.
func (f *suspectedCmdFixture) document(session string) string {
	f.t.Helper()
	f.fake.mu.Lock()
	defer f.fake.mu.Unlock()
	var body domain.AnchoredSessionBody
	if err := json.Unmarshal([]byte(f.fake.held[session]), &body); err != nil || body.Content == nil {
		f.t.Fatalf("no conversation of %s: %v", session, err)
	}
	var all strings.Builder
	for _, part := range body.Content.Parts {
		raw, _ := f.fake.document(f.t, string(part.Doc))
		all.WriteString(raw)
	}
	return all.String()
}

func (f *suspectedCmdFixture) collect() {
	f.t.Helper()
	path := filepath.Join(f.repo, ".git", "cxt", "collector-v1.json")
	if raw, err := os.ReadFile(path); err == nil {
		var state domain.CollectorState
		if err := json.Unmarshal(raw, &state); err != nil || state.LastRun == nil {
			f.t.Fatalf("collector state: %v", err)
		}
		state.LastRun.At = "2026-01-01T00:00:00Z"
		moved, _ := json.Marshal(state)
		if err := os.WriteFile(path, moved, 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	f.fake.mu.Lock()
	f.fake.puts, f.fake.uploaded = nil, 0
	f.fake.mu.Unlock()
	if out, err := segmentsTestRunErr(f.t, "git-hook", "segment-collect"); err != nil {
		f.t.Fatal(err)
	} else {
		f.printed.WriteString(out)
	}
}

// answer records an answer as the terminal does.
func (f *suspectedCmdFixture) answer(value string, answer domain.SuspectedAnswer) {
	f.t.Helper()
	questions, err := newSuspectedQuestions()
	if err != nil {
		f.t.Fatal(err)
	}
	state, _, err := capture.SuspectedStrings.Load(f.repo)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, question := range state.Questions {
		for _, held := range question.Strings {
			if held.HMAC == state.Of(value) {
				if answered, _, err := questions.Answer(context.Background(), f.repo, question.Code, held.Number, answer); err != nil || answered != 1 {
					f.t.Fatalf("%d answered, %v", answered, err)
				}
				return
			}
		}
	}
	f.t.Fatal("the value was not asked about")
}

// The whole of it, from the entry point: turned on, what looks like a secret
// is uploaded masked, the questions say where it is and never hold it in full,
// and what a person said is no secret is uploaded as written.
func TestSecretsSuspectedMasksAsksAndReleases(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	password, key, blob, typed := suspectedCmdValue("e2e password", 14), suspectedCmdValue("e2e key", 32), suspectedCmdValue("e2e blob", 64), suspectedCmdValue("e2e typed", 48)
	values := []string{password, key, blob, typed}
	if out := f.run("config", "secrets.suspected", "ask"); !strings.Contains(out, "secrets.suspected = ask") {
		t.Fatal(out)
	}
	f.write("work",
		suspectedCmdRecord{"user", "w1", "p1", "01", "first look around"},
		suspectedCmdRecord{"user", "w2", "p2", "02", "check the deploy settings " + typed},
		suspectedCmdRecord{"assistant", "w3", "", "03", []any{map[string]any{"type": "tool_use", "id": "c1", "name": "Bash", "input": map[string]any{"command": "cat .env # " + key}}}},
		suspectedCmdRecord{"user", "w4", "p2", "04", []any{map[string]any{"type": "tool_result", "tool_use_id": "c1",
			"content": "MODE=live\nDB_" + "PASSWORD=" + password + "\nPAYMENT_" + "TOKEN=" + key + "\n\nblob " + blob + " beside " + key}}},
		suspectedCmdRecord{"assistant", "w5", "", "05", []any{map[string]any{"type": "tool_use", "id": "c2", "name": "Read", "input": map[string]any{"file_path": filepath.Join(f.repo, "deploy", "prod.txt")}}}},
		suspectedCmdRecord{"user", "w6", "p2", "06", []any{map[string]any{"type": "tool_result", "tool_use_id": "c2", "content": "    12\tapi_" + "key: " + suspectedCmdValue("e2e file", 20) + "\n    13\tend"}}},
	)
	values = append(values, suspectedCmdValue("e2e file", 20))
	f.run("push")
	for _, value := range values {
		if strings.Contains(f.document("work"), value) {
			t.Fatalf("a value is uploaded:\n%s", f.document("work"))
		}
	}
	list := f.run("secrets", "suspected")
	for _, want := range []string{"3 suspected secrets from one source (S-", `· "check the deploy settings «redacted:susp…"`, "Source: output of `cat .env # «redacted:suspected»`", "line 2  DB_PASSWORD=●●● (assignment, 14 characters)",
		"line 3  PAYMENT_TOKEN=" + domain.ShortenSuspected(key) + " (assignment, 32 characters)", "line 5  blob " + domain.ShortenSuspected(blob), "Source: your message",
		"Source: a file the agent read, deploy/prod.txt", "line 12  api_key: ", "not committed; only you read it", "5 suspected strings wait"} {
		if !strings.Contains(list, want) {
			t.Errorf("no %q in:\n%s", want, list)
		}
	}
	_, code, _ := strings.Cut(list, "3 suspected secrets from one source (")
	code = code[:6]
	if one := f.run("secrets", "suspected", "show", strings.ToLower(code)); !strings.Contains(one, code) || strings.Count(one, "Session: ") != 1 || !strings.Contains(one, code+".1  line 2") {
		t.Errorf("show:\n%s", one)
	}
	if out, err := segmentsTestRunErr(t, "secrets", "suspected", "show", code, "--reveal"); err == nil || out != "" {
		t.Errorf("a string was shown in full without a terminal: %q", out)
	}
	if _, err := segmentsTestRunErr(t, "config", "secrets.suspected", "off"); err == nil {
		t.Error("the setting was turned off without a terminal")
	}
	if _, err := segmentsTestRunErr(t, "config", "secrets.scrub", "off"); err == nil {
		t.Error("the scrub was turned off without a terminal")
	}

	f.answer(blob, domain.SuspectedNotSecret)
	f.answer(password, domain.SuspectedMaskHere)
	f.run("push")
	if out := f.document("work"); !strings.Contains(out, blob) || strings.Contains(out, password) || strings.Contains(out, key) || strings.Contains(out, typed) {
		t.Fatalf("after the answers:\n%s", out)
	}
	if list := f.run("secrets", "suspected"); strings.Contains(list, "DB_PASSWORD") || !strings.Contains(list, "PAYMENT_TOKEN") {
		t.Errorf("after the answers:\n%s", list)
	}
	// A value listed since is no question any more.
	if err := os.WriteFile(filepath.Join(f.repo, ".cxtsecrets"), []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if list := f.run("secrets", "suspected"); strings.Contains(list, "PAYMENT_TOKEN") {
		t.Errorf("a listed value is asked about:\n%s", list)
	}
	f.run("push")
	if out := f.document("work"); strings.Contains(out, key) {
		t.Error("the listed value is uploaded")
	}
	if err := os.Remove(filepath.Join(f.repo, ".cxtsecrets")); err != nil {
		t.Fatal(err)
	}

	// Nothing cxt printed or keeps holds a value in full, but the one that
	// was released, in the copies of what was sent.
	for _, value := range values {
		if strings.Contains(f.printed.String(), value) {
			t.Error("a value was printed")
		}
	}
	for _, root := range []string{filepath.Join(f.repo, ".git"), filepath.Join(f.repo, ".cxt"), filepath.Join(f.base, "home", ".cache"), filepath.Join(f.base, "home", ".cxt")} {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			raw, _ := os.ReadFile(path)
			for _, value := range values {
				if strings.Contains(string(raw), value) && (value != blob || strings.HasPrefix(path, filepath.Join(f.repo, ".git"))) {
					t.Errorf("%s holds a value", path)
				}
			}
			return nil
		})
	}
}

// The collector: a string met later is masked in what was sent before too;
// answers given between two runs cause one rebuild; an unchanged session is
// not sent again; and a second worktree shares the state.
func TestSegmentCollectorAppliesAnswersInOneRebuild(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.run("config", "secrets.suspected", "ask")
	f.collect() // begins automatic reading
	statePath := filepath.Join(f.repo, ".git", "cxt", "collector-v1.json")
	var state domain.CollectorState
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	state.EnabledAt = "2030-01-01T00:00:00Z"
	raw, _ = json.Marshal(state)
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	one, two, later := suspectedCmdValue("c one", 44), suspectedCmdValue("c two", 44), suspectedCmdValue("c later", 24)
	pad := strings.Repeat("plain words of a long answer ", 60000) // 1.7 MB: parts are sealed
	f.write("auto", suspectedCmdRecord{"user", "a1", "p1", "01", "bare " + later + " " + pad}, suspectedCmdRecord{"assistant", "a2", "", "02", pad}, suspectedCmdRecord{"assistant", "a3", "", "03", pad},
		suspectedCmdRecord{"user", "a4", "p2", "04", one + " and " + two})
	f.collect()
	if out := f.document("auto"); strings.Contains(out, one) || strings.Contains(out, two) || !strings.Contains(out, later) {
		t.Fatal("the first upload does not mask what looks like a secret")
	}
	f.write("auto", suspectedCmdRecord{"user", "a5", "p3", "05", "API_" + "TOKEN=" + later})
	f.collect()
	if out := f.document("auto"); strings.Contains(out, later) || strings.Count(out, "«redacted:suspected»") != 4 {
		t.Fatalf("a string in a part sealed before stays as written: %d marks", strings.Count(out, "«redacted:suspected»"))
	}
	f.collect()
	if len(f.fake.puts) != 0 || f.fake.uploaded != 0 {
		t.Fatalf("an unchanged session was sent again: %d reports, %d chunks", len(f.fake.puts), f.fake.uploaded)
	}
	f.answer(one, domain.SuspectedNotSecret)
	f.answer(two, domain.SuspectedNotSecret)
	f.collect()
	puts := 0
	for _, put := range f.fake.puts {
		if strings.HasSuffix(put.path, "/auto") {
			puts++
		}
	}
	if out := f.document("auto"); puts != 1 || !strings.Contains(out, one) || !strings.Contains(out, two) || strings.Contains(out, later) {
		t.Fatalf("after two answers: %d uploads", puts)
	}
	f.collect()
	if len(f.fake.puts) != 0 {
		t.Fatalf("the rebuild is done again: %d reports", len(f.fake.puts))
	}
	// Another worktree of the clone has the same questions.
	other := filepath.Join(f.base, "second")
	mainTestGit(t, f.repo, "worktree", "add", "-q", other)
	t.Chdir(other)
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "API_TOKEN=") {
		t.Errorf("the second worktree asks:\n%s", list)
	}
	t.Chdir(f.repo)
	for _, value := range []string{one, two, later} {
		if strings.Contains(f.printed.String(), value) {
			t.Error("a value was printed")
		}
	}
}

// A state that cannot be read, or is locked, stops no hook, Git command or
// report: the conversation alone is held back, and nothing is sent unmasked.
func TestSuspectedStateThatCannotBeReadStopsNothing(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.run("config", "secrets.suspected", "ask")
	value := suspectedCmdValue("unreadable state", 48)
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "it is " + value})
	path := filepath.Join(f.repo, ".git", "cxt", "suspected-v1.json")
	_ = os.Remove(path)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	f.run("push")
	f.collect()
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		if code := runHookEntry([]string{"cxt", "hook", "--provider", "claude", "--event", event}); code != 0 {
			t.Errorf("%s exits %d", event, code)
		}
	}
	f.fake.mu.Lock()
	defer f.fake.mu.Unlock()
	var body domain.AnchoredSessionBody
	if err := json.Unmarshal([]byte(f.fake.held["work"]), &body); err != nil || body.Content != nil {
		t.Fatalf("report of work: %v, content %v", err, body.Content)
	}
	for _, chunk := range f.fake.chunks {
		if strings.Contains(string(chunk), value) {
			t.Fatal("the value was uploaded")
		}
	}
}

// Whether a string opens to the team follows local Git: committed, amended,
// pushed as a copy.
func TestSecretsSuspectedSaysWhatOpensToTheTeam(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.run("config", "secrets.suspected", "ask")
	remote := filepath.Join(f.base, "remote.git")
	mainTestGit(t, f.base, "init", "-q", "--bare", remote)
	mainTestGit(t, f.repo, "remote", "add", "origin", remote)
	git := func(date string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", f.repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	value := suspectedCmdValue("opens", 24)
	if err := os.WriteFile(filepath.Join(f.repo, "b.txt"), []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("2031-01-02T04:00:05Z", "add", "b.txt")
	git("2031-01-02T04:00:05Z", "commit", "-q", "-m", "second")
	sha := git("", "rev-parse", "HEAD")
	f.write("work",
		suspectedCmdRecord{"user", "w1", "p1", "01", "API_" + "TOKEN=" + value},
		suspectedCmdRecord{"assistant", "w2", "", "04", []any{map[string]any{"type": "tool_use", "id": "c1", "name": "Bash", "input": map[string]any{"command": "git commit -m second"}}}},
		suspectedCmdRecord{"user", "w3", "p1", "06", []any{map[string]any{"type": "tool_result", "tool_use_id": "c1", "content": fmt.Sprintf("[main %s] second", sha[:7])}}},
	)
	f.run("push")
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "in commit "+sha[:7]+", may open once pushed") {
		t.Errorf("committed:\n%s", list)
	}
	// The commit is made again with another committer date, as a rebase does,
	// and that copy is pushed.
	cmd := exec.Command("git", "-C", f.repo, "commit", "-q", "--amend", "--no-edit", "--date=2031-01-02T04:00:05Z")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_COMMITTER_DATE=2031-01-02T05:00:00Z")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("amend: %v\n%s", err, out)
	}
	mainTestGit(t, f.repo, "push", "-q", "origin", "main")
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "already open, in commit "+sha[:7]) {
		t.Errorf("pushed as a copy:\n%s", list)
	}
}
