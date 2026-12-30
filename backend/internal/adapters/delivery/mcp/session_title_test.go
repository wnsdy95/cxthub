package mcp

import (
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The tools name a session by its title as the reader's view holds it. One
// without a title, as of another account whose title is not open, has no such
// field.
func TestSessionToolsGiveTheTitleOfASession(t *testing.T) {
	server, queries, user, repo := sessionToolFixture(t)
	sha := strings.Repeat("a", 40)
	named := &domain.AnchoredSessionTitle{Text: "Main work session", By: domain.AnchoredTitleByPerson}
	made := &domain.AnchoredSessionTitle{Text: "Orders page", By: domain.AnchoredTitleByTool}
	queries.sessions = []domain.AnchoredSessionSummary{
		{Provider: domain.ProviderClaude, SessionID: "a-mine", Title: named},
		{Provider: domain.ProviderClaude, SessionID: "b-theirs", Title: made, Shared: true, UploaderName: "mina"},
		{Provider: domain.ProviderClaude, SessionID: "c-without", Shared: true, UploaderName: "mina"},
	}
	queries.segments = []domain.AnchoredCommitSegment{
		{Provider: domain.ProviderClaude, SessionID: "a-mine", Title: named, SegmentNo: 1, Rule: "printed-number"},
		{Provider: domain.ProviderClaude, SessionID: "c-without", SegmentNo: 1, Rule: "printed-number"},
	}
	check := func(row any, title, by any) {
		t.Helper()
		if got := row.(map[string]any); got["title"] != title || got["title_by"] != by {
			t.Errorf("%v: title %v by %v, want %v by %v", got["session"], got["title"], got["title_by"], title, by)
		}
	}
	answer, _ := sessionToolAnswer(t, server, user, "session_list", map[string]any{"repository": string(repo.ID)})
	listed := answer["sessions"].([]any)
	check(listed[0], "Main work session", "person")
	check(listed[1], "Orders page", "tool")
	check(listed[2], nil, nil)
	answer, _ = sessionToolAnswer(t, server, user, "session_commit", map[string]any{"repository": string(repo.ID), "commit": sha})
	segments := answer["segments"].([]any)
	check(segments[0], "Main work session", nil)
	check(segments[1], nil, nil)
}
