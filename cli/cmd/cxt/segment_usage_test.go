package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Every record in these tests is synthetic.

// segmentUsageFixture is the repository of segmentsTestFixture with one more
// Claude Code session, whose answers carry token usage, and a server made for
// the test that takes every report and the usage that goes with it.
func segmentUsageFixture(t *testing.T) (*segmentsTestServer, string) {
	t.Helper()
	base, repo, _ := segmentsTestFixture(t)
	answer := func(uuid, message string, at string, output int) string {
		line := map[string]any{"type": "assistant", "uuid": uuid, "sessionId": "counted", "timestamp": "2031-01-02T03:" + at + "Z", "cwd": repo, "gitBranch": "main",
			"message": map[string]any{"id": message, "model": "claude-test", "content": []any{map[string]any{"type": "text", "text": "ok"}},
				"usage": map[string]any{"output_tokens": output, "input_tokens": 2, "cache_creation_input_tokens": 30, "cache_read_input_tokens": 400}}}
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw) + "\n"
	}
	user, err := json.Marshal(map[string]any{"type": "user", "uuid": "c1", "sessionId": "counted", "timestamp": "2031-01-02T03:01:00.000Z", "cwd": repo, "gitBranch": "main",
		"promptId": "p9", "message": map[string]any{"content": "count it"}})
	if err != nil {
		t.Fatal(err)
	}
	// One answer in two records, another answer, and one in the next slot.
	file := string(user) + "\n" + answer("c2", "msg_1", "01:01.000", 11) + answer("c3", "msg_1", "01:02.000", 11) + answer("c4", "msg_2", "02:00.000", 5) +
		answer("c5", "msg_3", "16:00.000", 100)
	if err := os.WriteFile(filepath.Join(base, "home", ".claude", "projects", "-synthetic", "counted.jsonl"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &segmentsTestServer{chunks: map[string][]byte{}, manifests: map[string]segmentsTestManifest{}, token: "synthetic-token",
		answer: func(string) (int, string) {
			return http.StatusOK, `{"revision":1,"body_hash":"` + segmentsTestBodyHash + `","changed":true}`
		}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")
	return fake, repo
}

// usageSent is the usage each session's upload carried, by session.
func usageSent(t *testing.T, fake *segmentsTestServer) map[string]domain.AnchoredSessionUsage {
	t.Helper()
	out := map[string]domain.AnchoredSessionUsage{}
	for _, sent := range fake.usage {
		var usage domain.AnchoredSessionUsage
		if err := json.Unmarshal([]byte(sent.body), &usage); err != nil || !strings.Contains(sent.body, `"slots":[`) {
			t.Fatalf("a usage upload is not usage: %v\n%s", err, sent.body)
		}
		session := strings.TrimSuffix(sent.path, "/usage")
		out[session[strings.LastIndex(session, "/")+1:]] = usage
	}
	return out
}

func sessionsOf(usage map[string]domain.AnchoredSessionUsage) []string {
	var out []string
	for session := range usage {
		out = append(out, session)
	}
	sort.Strings(out)
	return out
}

// The upload, from the entry point: every Claude Code session's token usage
// goes up after its report, pinned to the hash the server named for the
// report, and nothing of the conversation is in it.
func TestSegmentsPushSendsTokenUsageWithEveryReport(t *testing.T) {
	fake, _ := segmentUsageFixture(t)
	out := segmentsTestRun(t, "segments", "push", "--json")
	var result domain.SegmentPushResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("output is not a result: %v\n%s", err, out)
	}
	sent := usageSent(t, fake)
	if got := sessionsOf(sent); !reflect.DeepEqual(got, []string{"counted", "fork", "helper", "original"}) || result.Usage == nil || result.Usage.Stored != 4 || result.Usage.NotSent != "" {
		t.Fatalf("usage sent for %v: %+v", got, result.Usage)
	}
	want := domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: domain.ContentHash(segmentsTestBodyHash), Slots: []domain.AnchoredUsageSlot{
		{At: "2031-01-02T03:00:00Z", FirstOrdinal: 1, LastOrdinal: 3, Output: 16, Input: 4, CacheWrite: 60, CacheRead: 800, Messages: 2},
		{At: "2031-01-02T03:15:00Z", FirstOrdinal: 4, LastOrdinal: 4, Output: 100, Input: 2, CacheWrite: 30, CacheRead: 400, Messages: 1},
	}}
	if !reflect.DeepEqual(sent["counted"], want) {
		t.Fatalf("usage of the counted session:\n got %+v\nwant %+v", sent["counted"], want)
	}
	// A session whose answers carry no usage says so with no slot.
	if len(sent["original"].Slots) != 0 || strings.Contains(fake.usage[0].body, "count it") {
		t.Fatalf("usage of the original session: %+v", sent["original"])
	}
	text := segmentsTestRun(t, "segments", "push")
	if !strings.Contains(text, "Token counts: stored for 4 sessions, unchanged for 0") {
		t.Fatalf("text output:\n%s", text)
	}
}

// No answer to a usage upload stops the upload: every report still goes up,
// the reason is said once, and the command succeeds with nothing refused.
func TestSegmentsPushUploadsEveryReportWhenTokenUsageFails(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		body   string
		says   string
	}{
		"a server from before token usage": {http.StatusNotFound, "404 page not found\n", "does not take token counts yet"},
		// A server that takes usage answers 404 with its code for a session
		// it no longer holds, as after a removal on the web.
		"a session the server no longer holds": {http.StatusNotFound, `{"error":{"code":"not_found","message":"anchored session not found"}}`, "holds no report of"},
		"a server error":                       {http.StatusInternalServerError, `{"error":{"code":"internal","message":"internal server error"}}`, "internal server error"},
		"another report on the server":         {http.StatusConflict, `{"error":{"code":"conflict","message":"the report is another one"}}`, "the report is another one"},
		"counts the server refuses":            {http.StatusUnprocessableEntity, `{"error":{"code":"validation","message":"a slot is out of order"}}`, "the server refused the token counts"},
		"a dropped connection":                 {0, "", "EOF"},
	} {
		t.Run(name, func(t *testing.T) {
			fake, _ := segmentUsageFixture(t)
			fake.usageAnswer = func(string) (int, string) { return test.status, test.body }
			out, err := segmentsTestRunErr(t, "segments", "push", "--json")
			if err != nil {
				t.Fatalf("the push failed: %v\n%s", err, out)
			}
			var result domain.SegmentPushResult
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatalf("output is not a result: %v\n%s", err, out)
			}
			if len(fake.puts) != 4 || result.Stored != 4 || result.Refused != 0 || len(result.Sessions) != 4 {
				t.Fatalf("%d reports sent: %+v", len(fake.puts), result)
			}
			if len(fake.usage) != 1 || result.Usage == nil || result.Usage.Stored != 0 || !strings.Contains(result.Usage.NotSent, test.says) {
				t.Fatalf("%d usage uploads: %+v", len(fake.usage), result.Usage)
			}
			// Only the 404 of a server without the route is taken for one.
			if old := strings.Contains(result.Usage.NotSent, "does not take token counts yet"); old != (test.body == "404 page not found\n") {
				t.Fatalf("the reason: %s", result.Usage.NotSent)
			}
			if refused := test.status == http.StatusUnprocessableEntity; refused != (result.Usage.Refused == 1) {
				t.Fatalf("refused counts: %+v", result.Usage)
			}
			text, err := segmentsTestRunErr(t, "segments", "push")
			if err != nil || strings.Count(text, "not sent after that: ") != 1 || !strings.Contains(text, "Session reports: 4 stored, 0 unchanged, 0 refused") {
				t.Fatalf("text output: %v\n%s", err, text)
			}
		})
	}
}

// With --usage only the token usage of the sessions on the server is sent:
// no report, no conversation, no summary, and nothing written here.
func TestSegmentsPushUsageSendsOnlyTokenUsage(t *testing.T) {
	fake, repo := segmentUsageFixture(t)
	// The reports are on the server already, as an earlier cxt put them there.
	segmentsTestRun(t, "segments", "push")
	delete(fake.held, "helper")
	reports, chunks, summaries := len(fake.puts), fake.uploaded, len(fake.summaries)
	fake.usage = nil
	before := segmentsTestTree(t, filepath.Dir(repo))
	out := segmentsTestRun(t, "segments", "push", "--usage", "--json")
	var result domain.SegmentUsageResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("output is not a result: %v\n%s", err, out)
	}
	if diff := segmentsTestTreeDiff(before, segmentsTestTree(t, filepath.Dir(repo))); len(fake.puts) != reports || fake.uploaded != chunks || len(fake.summaries) != summaries || diff != "" {
		t.Fatalf("a usage-only run sent a report, a conversation or a summary, or wrote a file:\n%s", diff)
	}
	if got := sessionsOf(usageSent(t, fake)); !reflect.DeepEqual(got, []string{"counted", "fork", "original"}) || result.Stored != 3 || result.NotOnServer != 1 || result.NotSent != "" {
		t.Fatalf("usage sent for %v: %+v", got, result)
	}
	for _, session := range result.Sessions {
		if session.ID == "counted" && (session.State != domain.SegmentUsageStored || session.OutputTokens != 116 || session.Slots != 2) ||
			session.ID == "helper" && (session.State != domain.SegmentUsageNotOnServer || !strings.Contains(session.Reason, "cxt segments push claude helper")) {
			t.Fatalf("session: %+v", session)
		}
	}
	// One session by name, also in the short spelling.
	fake.usage = nil
	text := segmentsTestRun(t, "push", "--usage", "claude", "counted")
	if got := sessionsOf(usageSent(t, fake)); !reflect.DeepEqual(got, []string{"counted"}) ||
		!strings.Contains(text, "Token counts: stored for 1 sessions (116 output tokens)") || !strings.Contains(text, "no conversation") {
		t.Fatalf("one session sent %v:\n%s", got, text)
	}
	// A server from before token usage fails the command and says why.
	fake.usageAnswer = func(string) (int, string) { return http.StatusNotFound, "404 page not found\n" }
	if out, err := segmentsTestRunErr(t, "segments", "push", "--usage"); err == nil || !strings.Contains(err.Error(), "does not take token counts yet") {
		t.Fatalf("against an older server: %v\n%s", err, out)
	}
	// A session the tools did not record fails it too.
	fake.usageAnswer = nil
	if _, err := segmentsTestRunErr(t, "segments", "push", "--usage", "claude", "gone"); err == nil || !strings.Contains(err.Error(), "claude gone is not among the sessions") {
		t.Fatalf("a session the tools did not record: %v", err)
	}
}
