package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The session tools say where each part was worked as the reader's view of
// the session holds it: kind, the cloud session's address and, in the
// uploader's own view only, the computer's name. A report from before these
// fields answers none of them.
func TestSessionToolsSayWhereEachPartWasWorked(t *testing.T) {
	server, queries, user, repo := sessionToolFixture(t)
	sha := strings.Repeat("a", 40)
	link := "https://claude.ai/code/session_01Synthetic"
	cloud := &domain.AnchoredOrigin{Kind: domain.AnchoredOriginCloud, Session: link}
	local := &domain.AnchoredOrigin{Kind: domain.AnchoredOriginLocal, Computer: "workstation"}
	queries.sessions = []domain.AnchoredSessionSummary{
		{Provider: domain.ProviderClaude, SessionID: "mine", Segments: 1,
			Commits:     []domain.AnchoredSummaryCommit{{SHA: sha, SegmentNo: 1, Session: link, Origin: cloud}},
			Uncommitted: &domain.AnchoredSummaryUncommitted{Origin: local}},
		{Provider: domain.ProviderClaude, SessionID: "older", Segments: 1, Commits: []domain.AnchoredSummaryCommit{{SHA: sha, SegmentNo: 1}}},
	}
	answer, _ := sessionToolAnswer(t, server, user, "session_list", map[string]any{"repository": string(repo.ID)})
	listed := answer["sessions"].([]any)
	mine, older := listed[0].(map[string]any), listed[1].(map[string]any)
	commit := mine["commits"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(commit["worked_in"], map[string]any{"kind": "cloud", "session_url": link}) || commit["made_by_session"] != link {
		t.Fatalf("a commit: %v", commit)
	}
	if !reflect.DeepEqual(mine["uncommitted_worked_in"], map[string]any{"kind": "local", "computer": "workstation"}) {
		t.Fatalf("the uncommitted part: %v", mine)
	}
	raw, _ := json.Marshal(older)
	if strings.Contains(string(raw), "worked_in") || strings.Contains(string(raw), "made_by_session") {
		t.Fatalf("a report from before origins: %s", raw)
	}

	queries.segments = []domain.AnchoredCommitSegment{
		{Provider: domain.ProviderClaude, SessionID: "mine", SegmentNo: 1, Rule: "printed-number",
			Segment: domain.AnchoredSegment{Origin: cloud, Commits: []domain.AnchoredCommit{{SHA: strings.Repeat("b", 40), Session: "https://claude.ai/code/session_01Other"}, {SHA: sha, Session: link}}}},
		{Provider: domain.ProviderCodex, SessionID: "thread", SegmentNo: 1, Rule: "same-folder-and-time"},
	}
	answer, _ = sessionToolAnswer(t, server, user, "session_commit", map[string]any{"repository": string(repo.ID), "commit": sha})
	segments := answer["segments"].([]any)
	first, second := segments[0].(map[string]any), segments[1].(map[string]any)
	if !reflect.DeepEqual(first["worked_in"], map[string]any{"kind": "cloud", "session_url": link}) || first["made_by_session"] != link {
		t.Fatalf("a segment at the commit: %v", first)
	}
	if _, has := second["worked_in"]; has {
		t.Fatalf("a segment without an origin: %v", second)
	}

	queries.session = domain.AnchoredSession{Body: domain.AnchoredSessionBody{
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{FirstEvent: 0, Events: 2}, Origin: cloud},
			{Hidden: true},
			{AnchoredRange: domain.AnchoredRange{FirstEvent: 2, Events: 1}},
		},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{FirstEvent: 3, Events: 1}, Origin: local},
	}}
	queries.page = domain.AnchoredFragmentPage{Total: 4, Open: [][2]int{{0, 4}}, NextIndex: -1}
	read := func(args map[string]any) map[string]any {
		args["repository"], args["provider"], args["session"] = string(repo.ID), "claude", "mine"
		raw, _ := json.Marshal(args)
		result, err := server.runTool(systemTestContext(), user, "session_read", raw)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(result), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	whole := read(map[string]any{})
	if want := []any{
		map[string]any{"segment": "1", "worked_in": map[string]any{"kind": "cloud", "session_url": link}},
		map[string]any{"segment": "rest", "worked_in": map[string]any{"kind": "local", "computer": "workstation"}},
	}; !reflect.DeepEqual(whole["worked_in"], want) {
		t.Fatalf("the whole session: %v", whole["worked_in"])
	}
	if got := read(map[string]any{"segment": "1"}); !reflect.DeepEqual(got["worked_in"], map[string]any{"kind": "cloud", "session_url": link}) {
		t.Fatalf("one segment: %v", got["worked_in"])
	}
	if got := read(map[string]any{"segment": "3"}); got["worked_in"] != nil {
		t.Fatalf("a segment without an origin: %v", got["worked_in"])
	}
	if got := read(map[string]any{"segment": "rest"}); !reflect.DeepEqual(got["worked_in"], map[string]any{"kind": "local", "computer": "workstation"}) {
		t.Fatalf("the rest: %v", got["worked_in"])
	}
}

// The session tools never answer a session's machine label, and answer the
// computer where a part was worked only as the reader's view holds it: the
// server gives another reader a hidden computer, or nothing, unless the
// uploader shows its computers' names (app.TestComputerNamesReachOtherReadersOnlyWhileShown).
func TestSessionToolsAnswerNoComputerTheViewDoesNotHold(t *testing.T) {
	server, queries, user, repo := sessionToolFixture(t)
	sha := strings.Repeat("a", 40)
	hidden := domain.HiddenComputer([]byte("key-of-member-a-"), "Alex-Kims-MacBook-Pro", 0)
	local := &domain.AnchoredOrigin{Kind: domain.AnchoredOriginLocal}
	queries.sessions = []domain.AnchoredSessionSummary{{Provider: domain.ProviderClaude, SessionID: "theirs", Segments: 1, Machine: hidden, Shared: true,
		Uploader: "member-a", UploaderName: "alex", Commits: []domain.AnchoredSummaryCommit{{SHA: sha, SegmentNo: 1, Origin: local}}}}
	queries.segments = []domain.AnchoredCommitSegment{{Provider: domain.ProviderClaude, SessionID: "theirs", SegmentNo: 1, Rule: "printed-number",
		Segment: domain.AnchoredSegment{Origin: local, Commits: []domain.AnchoredCommit{{SHA: sha}}}}}
	queries.session = domain.AnchoredSession{Uploader: "member-a", Body: domain.AnchoredSessionBody{Machine: hidden,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{FirstEvent: 0, Events: 1}, Origin: local}}}}
	queries.page = domain.AnchoredFragmentPage{Total: 1, Open: [][2]int{{0, 1}}, NextIndex: -1}
	for tool, args := range map[string]map[string]any{
		"session_list":   {"repository": string(repo.ID)},
		"session_commit": {"repository": string(repo.ID), "commit": sha},
		"session_read":   {"repository": string(repo.ID), "provider": "claude", "session": "theirs"},
	} {
		raw, _ := json.Marshal(args)
		result, err := server.runTool(systemTestContext(), user, tool, raw)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if strings.Contains(result, "Alex") || strings.Contains(result, "Kims") || strings.Contains(result, `"computer"`) || strings.Contains(result, hidden) {
			t.Fatalf("%s answered a computer: %s", tool, result)
		}
	}
}
