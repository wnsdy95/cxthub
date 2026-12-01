package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// guardTestLine is one record of a Claude Code session file, as the fixture
// writes them.
func guardTestLine(t *testing.T, repo, kind, uuid, session, prompt, at string, content any) string {
	t.Helper()
	line := map[string]any{"type": kind, "uuid": uuid, "sessionId": session, "timestamp": "2031-01-02T03:00:" + at + "Z", "cwd": repo, "gitBranch": "main", "message": map[string]any{"content": content}}
	if prompt != "" {
		line["promptId"] = prompt
	}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

// From the entry point, against a server made for the test: a session file
// the tool began anew lost the record the server's report holds. The upload
// leaves that report as it was and says so, the session's log and the doctor
// say it too, the other sessions are uploaded as before, and only
// --drop-missing for that one session replaces it.
func TestSegmentsPushDoesNotReplaceAReportWhoseRecordsTheFileLost(t *testing.T) {
	_, repo, sha := segmentsTestFixture(t)
	if err := os.MkdirAll(filepath.Join(repo, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".cxt", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stored := `{"revision":1,"body_hash":"` + segmentsTestBodyHash + `","changed":true}`
	fake := &segmentsTestServer{chunks: map[string][]byte{}, manifests: map[string]segmentsTestManifest{}, token: "synthetic-token",
		answer: func(string) (int, string) { return http.StatusOK, stored }}
	server := httptest.NewServer(fake)
	defer server.Close()
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")

	var first domain.SegmentPushResult
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "push", "--json")), &first); err != nil {
		t.Fatal(err)
	}
	if first.Stored != 3 || first.Protected != 0 {
		t.Fatalf("first push: %+v", first)
	}
	// Without copies the server was asked for each session's report, and
	// held none yet.
	if len(fake.reads) != 3 {
		t.Fatalf("reports read back: %v", fake.reads)
	}
	// A push of a few sessions reads each one's report again: one listing of
	// every report of the repository would cost more.
	fake.reads = nil
	segmentsTestRun(t, "segments", "push", "--json")
	if len(fake.reads) != 3 {
		t.Fatalf("reports read back with copies kept: %v", fake.reads)
	}
	held := fake.held["fork"]

	// Claude Code began the fork's file anew: it copied the earlier session's
	// records again, and its own record f1 is gone.
	home := os.Getenv("HOME")
	fork := filepath.Join(home, ".claude", "projects", "-synthetic", "fork.jsonl")
	begunAnew := guardTestLine(t, repo, "user", "m1", "fork", "p1", "00.000", "commit it") +
		guardTestLine(t, repo, "assistant", "m2", "fork", "", "01.000", []any{map[string]any{"type": "tool_use", "id": "call-1", "name": "Bash"}}) +
		guardTestLine(t, repo, "user", "m3", "fork", "p1", "06.000", []any{map[string]any{"type": "tool_result", "tool_use_id": "call-1", "content": "[main (root-commit) " + sha[:7] + "] first"}}) +
		guardTestLine(t, repo, "assistant", "m4", "fork", "", "07.000", []any{map[string]any{"type": "text", "text": "committed"}}) +
		guardTestLine(t, repo, "user", "g1", "fork", "p3", "50.000", "after the file was begun anew") +
		guardTestLine(t, repo, "assistant", "g2", "fork", "", "51.000", []any{map[string]any{"type": "text", "text": "going on"}})
	if err := os.WriteFile(fork, []byte(begunAnew), 0o600); err != nil {
		t.Fatal(err)
	}
	puts := len(fake.puts)
	fake.reads = nil

	var second domain.SegmentPushResult
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "push", "--json")), &second); err != nil {
		t.Fatal(err)
	}
	if second.Protected != 1 || second.Refused != 0 {
		t.Fatalf("second push: %+v", second)
	}
	// The server was asked, and its report decided.
	if !strings.Contains(strings.Join(fake.reads, ","), "fork") {
		t.Fatalf("reports read back: %v", fake.reads)
	}
	for _, session := range second.Sessions {
		if session.ID != "fork" {
			continue
		}
		if session.State != domain.SegmentPushProtected || session.Lacking == nil || session.Lacking.Records != 1 || session.Lacking.From != "2031-01-02T03:00:40.000Z" {
			t.Fatalf("fork: %+v", session)
		}
	}
	// The other sessions were sent again; the fork's report was not.
	for _, put := range fake.puts[puts:] {
		if strings.HasSuffix(put.path, "/fork") {
			t.Fatal("the fork's report was replaced")
		}
	}
	if len(fake.puts) == puts || fake.held["fork"] != held {
		t.Fatalf("puts %d -> %d, the fork's report changed: %v", puts, len(fake.puts), fake.held["fork"] != held)
	}

	// The text says it on one line, with the count, the time and the command.
	text := segmentsTestRun(t, "push")
	for _, want := range []string{"1 not replaced", "Not replaced (1)",
		"claude fork: the server's report holds 1 record of this session, at 2031-01-02T03:00:40.000Z, that this session's files on this computer no longer have",
		"cxt segments push claude fork --drop-missing"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	// The session's log says it, once, however often it was found.
	log := segmentsTestRun(t, "segments", "log", "claude", "fork")
	if strings.Count(log, "report not replaced: the server's report (revision 1) holds 1 record of this session, at 2031-01-02T03:00:40.000Z, that this session's files on this computer no longer have") != 1 {
		t.Fatalf("log:\n%s", log)
	}
	// The doctor names it with the command that gives the record up.
	var diagnosis domain.SegmentDiagnosis
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "doctor", "--json")), &diagnosis); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, finding := range diagnosis.Findings {
		if finding.Code == "not-replaced" {
			found = finding.Problem && finding.Fix == "cxt segments push claude fork --drop-missing" && finding.Session != nil && finding.Session.SessionID == "fork"
		}
	}
	if !found {
		t.Fatalf("doctor: %+v", diagnosis.Findings)
	}

	// --drop-missing is for one session that is named.
	if _, err := segmentsTestRunErr(t, "push", "--drop-missing"); err == nil || !strings.Contains(err.Error(), "unsupported argument or flag combination") {
		t.Fatalf("--drop-missing without a session: %v", err)
	}
	if _, err := segmentsTestRunErr(t, "push", "--usage", "--drop-missing", "claude", "fork"); err == nil {
		t.Fatal("--drop-missing with --usage was taken")
	}
	text = segmentsTestRun(t, "push", "claude", "fork", "--drop-missing")
	if !strings.Contains(text, "Replaced as asked: claude fork was stored although the server's report held 1 record of this session, at 2031-01-02T03:00:40.000Z") {
		t.Fatalf("replacement:\n%s", text)
	}
	if !strings.Contains(fake.held["fork"], `"g1"`) || strings.Contains(fake.held["fork"], `"f1"`) {
		t.Fatalf("the server holds: %s", fake.held["fork"])
	}
	// Afterwards the session goes up as usual, and the doctor has nothing
	// to say of it.
	var third domain.SegmentPushResult
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "push", "--json")), &third); err != nil {
		t.Fatal(err)
	}
	if third.Protected != 0 {
		t.Fatalf("after the replacement: %+v", third)
	}
	if out := segmentsTestRun(t, "segments", "doctor", "--json"); strings.Contains(out, "not-replaced") {
		t.Fatalf("doctor after the replacement:\n%s", out)
	}
}

// A session went on from a linked worktree, so Claude Code wrote a second
// file of it under that worktree's project folder. Once the worktree is
// removed, that file works in no folder of the repository and is read on its
// own, as a session that went on in another repository is. Its records are
// on this computer all the same: the session is not replaced, the output, the
// log and the doctor name the folder and the way back, and once the worktree
// is there again the session is uploaded with them.
func TestSegmentsPushNamesAWorktreeSinceRemovedRatherThanLostRecords(t *testing.T) {
	base, repo, _ := segmentsTestFixture(t)
	if err := os.MkdirAll(filepath.Join(repo, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".cxt", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(base, "app-topic")
	mainTestGit(t, repo, "worktree", "add", "-q", "-b", "topic", worktree)
	second := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "-synthetic-app-topic", "original.jsonl")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	went := guardTestLine(t, worktree, "user", "w1", "original", "p9", "20.000", "in the worktree") +
		guardTestLine(t, worktree, "assistant", "w2", "original", "", "21.000", []any{map[string]any{"type": "text", "text": "done there"}})
	if err := os.WriteFile(second, []byte(went), 0o600); err != nil {
		t.Fatal(err)
	}
	stored := `{"revision":1,"body_hash":"` + segmentsTestBodyHash + `","changed":true}`
	fake := &segmentsTestServer{chunks: map[string][]byte{}, manifests: map[string]segmentsTestManifest{}, token: "synthetic-token",
		answer: func(string) (int, string) { return http.StatusOK, stored }}
	server := httptest.NewServer(fake)
	defer server.Close()
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")
	segmentsTestRun(t, "segments", "push", "--json")
	if !strings.Contains(fake.held["original"], `"w2"`) {
		t.Fatalf("the worktree's records were not sent: %s", fake.held["original"])
	}
	held := fake.held["original"]

	mainTestGit(t, repo, "worktree", "remove", worktree)
	var after domain.SegmentPushResult
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "push", "--json")), &after); err != nil {
		t.Fatal(err)
	}
	var original domain.SegmentPushSession
	for _, session := range after.Sessions {
		if session.ID == "original" {
			original = session
		}
	}
	if after.Protected != 1 || original.State != domain.SegmentPushProtected || original.Lacking == nil || original.Lacking.Held != original.Lacking.Records ||
		len(original.Lacking.Folders) != 1 || original.Lacking.Folders[0] != worktree || fake.held["original"] != held {
		t.Fatalf("after the worktree was removed: %+v", original)
	}
	for _, want := range []string{"this session's files on this computer still hold them, from work in " + worktree + ", which is no longer inside one of the repository's worktrees",
		"git worktree add " + worktree} {
		if !strings.Contains(original.Reason, want) {
			t.Fatalf("missing %q in %q", want, original.Reason)
		}
	}
	var diagnosis domain.SegmentDiagnosis
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "doctor", "--json")), &diagnosis); err != nil {
		t.Fatal(err)
	}
	fixed := false
	for _, finding := range diagnosis.Findings {
		if finding.Code == "not-replaced" {
			fixed = finding.Fix == "git worktree add "+worktree && strings.Contains(finding.What, worktree)
		}
	}
	if !fixed {
		t.Fatalf("doctor: %+v", diagnosis.Findings)
	}

	// The worktree is back: the file is read with the others again, and
	// the session goes up as usual.
	mainTestGit(t, repo, "worktree", "add", "-q", worktree, "topic")
	var back domain.SegmentPushResult
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "push", "--json")), &back); err != nil {
		t.Fatal(err)
	}
	if back.Protected != 0 || !strings.Contains(fake.held["original"], `"w2"`) {
		t.Fatalf("with the worktree back: %+v", back)
	}
}

// guardTestServer is a server made for the test that stores what it is sent.
func guardTestServer(t *testing.T) *segmentsTestServer {
	t.Helper()
	stored := `{"revision":1,"body_hash":"` + segmentsTestBodyHash + `","changed":true}`
	fake := &segmentsTestServer{chunks: map[string][]byte{}, manifests: map[string]segmentsTestManifest{}, token: "synthetic-token",
		answer: func(string) (int, string) { return http.StatusOK, stored }}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")
	return fake
}

// guardTestNotReplaced is what the doctor says of reports no upload replaces.
func guardTestNotReplaced(t *testing.T) []domain.SegmentFinding {
	t.Helper()
	var diagnosis domain.SegmentDiagnosis
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "doctor", "--json")), &diagnosis); err != nil {
		t.Fatal(err)
	}
	var out []domain.SegmentFinding
	for _, finding := range diagnosis.Findings {
		if finding.Code == "not-replaced" {
			out = append(out, finding)
		}
	}
	return out
}

// The collector held a session back while a worktree it went on in was
// removed. Once the worktree is back, the collector finds the session as it
// last sent it and sends nothing; it says so in the session's log, so the
// doctor no longer tells the person to add a worktree that is there. While
// the records it reads stay the same, it does not read the server's report
// again.
func TestCollectorSaysASessionIsNoLongerHeldBackOnceItsWorktreeIsBack(t *testing.T) {
	base, repo, _ := segmentsTestFixture(t)
	if err := os.MkdirAll(filepath.Join(repo, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".cxt", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(base, "app-topic")
	mainTestGit(t, repo, "worktree", "add", "-q", "-b", "topic", worktree)
	second := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "-synthetic-app-topic", "original.jsonl")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	went := guardTestLine(t, worktree, "user", "w1", "original", "p9", "20.000", "in the worktree") +
		guardTestLine(t, worktree, "assistant", "w2", "original", "", "21.000", []any{map[string]any{"type": "text", "text": "done there"}})
	if err := os.WriteFile(second, []byte(went), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := guardTestServer(t)
	collect := func() domain.SegmentPushSession {
		t.Helper()
		collector, _, err := newSegmentCollector(loadConfig())
		if err != nil {
			t.Fatal(err)
		}
		result, err := collector.CollectSegments(context.Background(), repo)
		if err != nil {
			t.Fatal(err)
		}
		for _, session := range result.Sessions {
			if session.ID == "original" {
				return session
			}
		}
		t.Fatalf("original not in %+v", result.Sessions)
		return domain.SegmentPushSession{}
	}
	if original := collect(); original.State != domain.SegmentPushStored {
		t.Fatalf("first run: %+v", original)
	}
	mainTestGit(t, repo, "worktree", "remove", worktree)
	fake.reads = nil
	for run := 0; run < 2; run++ {
		if original := collect(); original.State != domain.SegmentPushProtected {
			t.Fatalf("run %d with the worktree removed: %+v", run, original)
		}
	}
	if strings.Join(fake.reads, ",") != "original" {
		t.Fatalf("the server's report was read %v; only the first run that held it back reads it", fake.reads)
	}
	if found := guardTestNotReplaced(t); len(found) != 1 || found[0].Fix != "git worktree add "+worktree {
		t.Fatalf("doctor with the worktree removed: %+v", found)
	}

	mainTestGit(t, repo, "worktree", "add", "-q", worktree, "topic")
	puts := len(fake.puts)
	if original := collect(); original.State != domain.SegmentPushUnchanged || len(fake.puts) != puts {
		t.Fatalf("with the worktree back: %+v puts=%d", original, len(fake.puts)-puts)
	}
	if found := guardTestNotReplaced(t); len(found) != 0 {
		t.Fatalf("doctor with the worktree back: %+v", found)
	}
}

// A session began in the home folder and went into the repository; Claude
// Code wrote that part to a file of its own. The file was begun anew and
// kept only work in the home folder, so it is read on its own. The home
// folder is there, and was never one of the repository's worktrees: the
// session is held back, but nothing says to add a worktree there.
func TestSegmentsPushDoesNotNameAFolderThatIsThereAsARemovedWorktree(t *testing.T) {
	_, repo, _ := segmentsTestFixture(t)
	if err := os.MkdirAll(filepath.Join(repo, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".cxt", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("HOME")
	inRepo := filepath.Join(home, ".claude", "projects", "-synthetic", "two.jsonl")
	atHome := filepath.Join(home, ".claude", "projects", "-home", "two.jsonl")
	if err := os.MkdirAll(filepath.Dir(atHome), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path string, lines ...string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(inRepo, guardTestLine(t, repo, "user", "a1", "two", "q1", "10.000", "in the repository"),
		guardTestLine(t, repo, "assistant", "a2", "two", "", "11.000", []any{map[string]any{"type": "text", "text": "ok"}}))
	write(atHome, guardTestLine(t, home, "user", "b1", "two", "q2", "30.000", "at home"),
		guardTestLine(t, repo, "assistant", "b2", "two", "", "31.000", []any{map[string]any{"type": "text", "text": "in the repository"}}),
		guardTestLine(t, home, "user", "b3", "two", "q3", "32.000", "home again"),
		guardTestLine(t, home, "assistant", "b4", "two", "", "33.000", []any{map[string]any{"type": "text", "text": "at home"}}))
	fake := guardTestServer(t)
	segmentsTestRun(t, "segments", "push", "--json")
	if !strings.Contains(fake.held["two"], `"b4"`) {
		t.Fatalf("the server holds: %s", fake.held["two"])
	}
	held := fake.held["two"]
	write(atHome, guardTestLine(t, home, "user", "b3", "two", "q3", "32.000", "home again"),
		guardTestLine(t, home, "assistant", "b4", "two", "", "33.000", []any{map[string]any{"type": "text", "text": "at home"}}),
		guardTestLine(t, home, "user", "b5", "two", "q4", "34.000", "more at home"))
	var result domain.SegmentPushResult
	if err := json.Unmarshal([]byte(segmentsTestRun(t, "segments", "push", "--json")), &result); err != nil {
		t.Fatal(err)
	}
	var two domain.SegmentPushSession
	for _, session := range result.Sessions {
		if session.ID == "two" {
			two = session
		}
	}
	if two.State != domain.SegmentPushProtected || two.Lacking == nil || two.Lacking.Folders != nil || !two.Lacking.Elsewhere || two.Lacking.Held == 0 || fake.held["two"] != held ||
		strings.Contains(two.Reason, "git worktree add") || strings.Contains(two.Reason, "the next upload sends them with the rest") ||
		!strings.Contains(two.Reason, "in a file of the session that no longer works inside the repository") {
		t.Fatalf("two: %+v %+v", two, two.Lacking)
	}
	if found := guardTestNotReplaced(t); len(found) != 1 || found[0].Fix != "cxt segments push claude two --drop-missing" || strings.Contains(found[0].Why, "git worktree add") {
		t.Fatalf("doctor: %+v", found)
	}
}
