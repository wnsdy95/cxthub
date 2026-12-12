package mcp

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// usageFixture is the session tool fixture with the usage line written to a
// buffer and a clock that moves 84 milliseconds during each call.
func usageFixture(t *testing.T, now time.Time) (*Server, *sessionQueries, domain.User, domain.Repo, *bytes.Buffer) {
	t.Helper()
	server, queries, user, repo := sessionToolFixture(t)
	logged := &bytes.Buffer{}
	server.usageLog = log.New(logged, "", 0)
	ticks := 0
	server.usageClock = func() time.Time {
		ticks++
		if ticks%2 == 0 {
			return now.Add(84 * time.Millisecond)
		}
		return now
	}
	return server, queries, user, repo, logged
}

// usageCall makes one tool call and returns the one line it logged.
func usageCall(t *testing.T, server *Server, user domain.User, logged *bytes.Buffer, tool string, args map[string]any) string {
	t.Helper()
	logged.Reset()
	params, _ := json.Marshal(map[string]any{"name": tool, "arguments": args})
	if _, failure := protocolCall(server, user, "tools/call", string(params)); failure != nil {
		t.Fatalf("%s: %+v", tool, failure)
	}
	lines := strings.Split(strings.TrimSuffix(logged.String(), "\n"), "\n")
	if len(lines) != 1 || !strings.HasSuffix(logged.String(), "\n") {
		t.Fatalf("%s logged %q", tool, logged.String())
	}
	return lines[0]
}

// The line names the tool, whether it answered, how long it took and how old
// the session it read was, and nothing of the caller without a key.
func TestUsageLineFormat(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	server, queries, user, repo, logged := usageFixture(t, now)
	started, ended := now.Add(-400*time.Hour), now.Add(-312*time.Hour-59*time.Minute)
	queries.session = domain.AnchoredSession{Body: domain.AnchoredSessionBody{StartedAt: &started, EndedAt: &ended}}
	args := map[string]any{"repository": string(repo.ID), "provider": "claude", "session": "session-1"}

	line := usageCall(t, server, user, logged, "session_read", args)
	if want := "mcp_call tool=session_read ok=true ms=84 record_age_h=312"; line != want {
		t.Fatalf("line %q, want %q", line, want)
	}
	// A session without an end is as old as its beginning.
	queries.session.Body.EndedAt = nil
	if line := usageCall(t, server, user, logged, "session_read", args); line != "mcp_call tool=session_read ok=true ms=84 record_age_h=400" {
		t.Fatalf("a session without an end: %q", line)
	}
	// A page after the first reads no session, so its age is not known.
	cur, err := cursorFor(string(repo.ID), "session_read", toolArgs{Repository: string(repo.ID), Provider: "claude", Session: "session-1"})
	if err != nil {
		t.Fatal(err)
	}
	cur.Index = 3
	args["cursor"] = encodeCursor(cur)
	if line := usageCall(t, server, user, logged, "session_read", args); line != "mcp_call tool=session_read ok=true ms=84" {
		t.Fatalf("a later page: %q", line)
	}
	delete(args, "cursor")
	// A session dated after the call counts as new.
	ahead := now.Add(3 * time.Hour)
	queries.session.Body.EndedAt = &ahead
	if line := usageCall(t, server, user, logged, "session_read", args); line != "mcp_call tool=session_read ok=true ms=84 record_age_h=0" {
		t.Fatalf("a session from the future: %q", line)
	}
	// A tool that fails is logged as not ok, without what went wrong.
	queries.err = domain.ErrNotFound
	if line := usageCall(t, server, user, logged, "session_read", args); line != "mcp_call tool=session_read ok=false ms=84" {
		t.Fatalf("a failed read: %q", line)
	}
	queries.err = nil
	for _, private := range []string{user.ID, user.Email, user.Name, string(repo.ID), "session-1", "claude"} {
		if strings.Contains(line, private) {
			t.Fatalf("the line holds %q: %q", private, line)
		}
	}
}

// Of the other tools, the commit and the summaries read records with a time;
// lists and searches read none.
func TestUsageLineRecordAgeOfEachTool(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	server, queries, user, repo, logged := usageFixture(t, now)
	hoursAgo := func(hours int) *time.Time {
		at := now.Add(-time.Duration(hours)*time.Hour - time.Minute)
		return &at
	}
	sha := strings.Repeat("c", 40)
	queries.segments = []domain.AnchoredCommitSegment{
		{Provider: domain.ProviderClaude, SessionID: "a", SegmentNo: 1, Segment: domain.AnchoredSegment{AnchoredRange: domain.AnchoredRange{EndedAt: hoursAgo(50)}}},
		{Provider: domain.ProviderClaude, SessionID: "b", SegmentNo: 2, Segment: domain.AnchoredSegment{AnchoredRange: domain.AnchoredRange{EndedAt: hoursAgo(7)}}},
		{Provider: domain.ProviderClaude, SessionID: "c", SegmentNo: 1},
	}
	queries.memory = domain.AnchoredMemory{Summaries: []domain.AnchoredSummary{
		{Provider: domain.ProviderClaude, SessionID: "a", Commit: sha, UpdatedAt: *hoursAgo(30)},
		{Provider: domain.ProviderClaude, SessionID: "b", Commit: sha, UpdatedAt: *hoursAgo(2)},
	}}
	repository := map[string]any{"repository": string(repo.ID)}
	for tool, s := range map[string]struct {
		args map[string]any
		want string
	}{
		"session_commit":    {map[string]any{"repository": string(repo.ID), "commit": sha}, "mcp_call tool=session_commit ok=true ms=84 record_age_h=7"},
		"session_summaries": {repository, "mcp_call tool=session_summaries ok=true ms=84 record_age_h=2"},
		"session_list":      {repository, "mcp_call tool=session_list ok=true ms=84"},
		"session_search":    {map[string]any{"repository": string(repo.ID), "query": "parser"}, "mcp_call tool=session_search ok=true ms=84"},
		"repository_list":   {map[string]any{}, "mcp_call tool=repository_list ok=true ms=84"},
	} {
		if line := usageCall(t, server, user, logged, tool, s.args); line != s.want {
			t.Errorf("%s: %q, want %q", tool, line, s.want)
		}
	}
	// A commit no session made, and summaries of nothing, have no age.
	queries.segments, queries.memory = nil, domain.AnchoredMemory{}
	if line := usageCall(t, server, user, logged, "session_commit", map[string]any{"repository": string(repo.ID), "commit": sha}); line != "mcp_call tool=session_commit ok=true ms=84" {
		t.Errorf("a commit without segments: %q", line)
	}
	if line := usageCall(t, server, user, logged, "session_summaries", repository); line != "mcp_call tool=session_summaries ok=true ms=84" {
		t.Errorf("no summaries: %q", line)
	}
}

// Only the server's own tool names are logged; any other name a caller sends
// is unknown, so no text a caller chose reaches the log.
func TestUsageLineNamesOnlyKnownTools(t *testing.T) {
	declared := toolDefinitions()
	if len(declared) != 6 {
		t.Fatalf("the server declares %d tools; name the new ones in usageToolName", len(declared))
	}
	for _, tool := range declared {
		if name := tool["name"].(string); usageToolName(name) != name {
			t.Errorf("%s is logged as %s", name, usageToolName(name))
		}
	}
	server, _, user, _, logged := usageFixture(t, time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC))
	for _, name := range []string{"session_delete", "Session_List", "session_list ", "repository_list\nmcp_call tool=session_read ok=true", "tool=forged", "unknown"} {
		line := usageCall(t, server, user, logged, name, map[string]any{})
		if line != "mcp_call tool=unknown ok=false ms=84" {
			t.Errorf("%q: %q", name, line)
		}
	}
}

// The caller is left out without a key. With one it is the first 12
// hexadecimal digits of HMAC-SHA256 over the UTC date and the user ID: the
// same through a UTC day, another the next day and for another user.
func TestUsageLineCallerPseudonym(t *testing.T) {
	now := time.Date(2026, 12, 12, 23, 59, 0, 0, time.UTC)
	server, _, user, _, logged := usageFixture(t, now)
	if line := usageCall(t, server, user, logged, "repository_list", map[string]any{}); strings.Contains(line, "caller") {
		t.Fatalf("a caller without a key: %q", line)
	}
	if usageCaller(nil, now, user.ID) != "" {
		t.Fatal("a pseudonym without a key")
	}

	short := strings.Repeat("s", usageLogKeyMinBytes-1)
	if err := server.SetUsageLogKey(short); err == nil || strings.Contains(err.Error(), short) || !strings.Contains(err.Error(), UsageLogKeyEnv) {
		t.Fatalf("a short key: %v", err)
	}
	if err := server.SetUsageLogKey("  \t"); err != nil || server.usageKey != nil {
		t.Fatalf("a blank key is no key: %v", err)
	}
	key := strings.Repeat("k", usageLogKeyMinBytes)
	if err := server.SetUsageLogKey(" " + key + "\n"); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("2026-12-12" + user.ID))
	want := hex.EncodeToString(mac.Sum(nil))[:12]
	line := usageCall(t, server, user, logged, "repository_list", map[string]any{})
	if line != "mcp_call tool=repository_list ok=true ms=84 caller="+want {
		t.Fatalf("line %q, want caller %s", line, want)
	}
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(want) || strings.Contains(line, user.ID) {
		t.Fatalf("caller %q in %q", want, line)
	}

	// The same caller through the UTC day, whatever the time zone of the clock.
	seoul := time.FixedZone("UTC+9", 9*60*60)
	for _, at := range []time.Time{
		time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 12, 12, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 12, 23, 59, 59, 999, time.UTC),
		time.Date(2026, 12, 13, 8, 59, 59, 0, seoul),
	} {
		if got := usageCaller([]byte(key), at, user.ID); got != want {
			t.Errorf("at %s: %s, want %s", at, got, want)
		}
	}
	for name, other := range map[string]string{
		"the next UTC day": usageCaller([]byte(key), time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC), user.ID),
		"the day before":   usageCaller([]byte(key), time.Date(2026, 12, 11, 23, 59, 59, 0, time.UTC), user.ID),
		"another user":     usageCaller([]byte(key), now, user.ID+"x"),
		"another key":      usageCaller([]byte(strings.Repeat("q", usageLogKeyMinBytes)), now, user.ID),
	} {
		if other == want || len(other) != 12 {
			t.Errorf("%s: %q", name, other)
		}
	}
}
