package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// A range a branch push opened before the server stopped opening that way is
// stored, and nothing of it reaches another member through any route: the
// list, the session, its conversation as content, events or fragments, the
// names of what it used, the search, a commit's segments or its summaries.
// The uploader still reads all of it on each of them.
func TestAHiddenRangeReachesNobodyButTheUploader(t *testing.T) {
	ctx := inbound.WithSystemActor(context.Background())
	storage := store.NewFSStore(t.TempDir())
	identity := app.NewIdentityService(auth.NewDevVerifier(), storage)
	service := app.NewService(storage, storage, storage)
	tokens, users := map[string]string{}, map[string]domain.User{}
	for _, name := range []string{"uploader", "teammate"} {
		token := "dev:token-" + name + "@example.com:" + name
		user, err := identity.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name], users[name] = token, user
	}
	owner := users["uploader"]
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "hidden", Slug: "hidden", Visibility: domain.VisibilityPrivate, OwnerID: owner.ID, OwnerUsername: owner.Username,
		CreatedAt: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)}
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	if err := storage.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: users["teammate"].ID, Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	repo := domain.HashContent([]byte("hidden range"))
	if _, err := storage.PutRepo(ctx, domain.Repo{ID: repo, RepositoryID: repository.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	// The conversation: three messages that name the zebra parser, and a call
	// of an MCP server whose name is as private.
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index, text := range []string{"Plan the zebra parser.", "The zebra parser is half done.", "Go on with the zebra parser."} {
		role := domain.Role("user")
		if index%2 == 1 {
			role = "assistant"
		}
		doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
	}
	doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventToolCall, Seq: 3, CallID: "c1", ToolName: "mcp:zebra-tracker:search",
		ProviderToolName: "mcp__zebra-tracker__search", Input: map[string]any{"q": "stripes"}})
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := storage.PutDoc(ctx, repo, doc); err != nil {
		t.Fatal(err)
	}
	local := strings.Repeat("d", 40)
	uploader := inbound.WithRepositoryActor(context.Background(), owner.ID)
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Content: &domain.AnchoredContent{Events: 4, Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: 4}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber, Subject: "zebra"}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 2, Events: 2},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "main", Rule: domain.AnchoredPlaceRecorded}}}}
	if _, err := service.PutAnchoredSession(uploader, repo, domain.ProviderClaude, "hidden", body); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PutAnchoredSummary(uploader, repo, domain.ProviderClaude, "hidden", local, domain.AnchoredSummaryBody{Summary: "The zebra parser."}); err != nil {
		t.Fatal(err)
	}
	// What a branch push opened of all of it, as an earlier server stored it.
	if err := storage.PutAnchoredPublication(ctx, repo, domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: "hidden", Ranges: []domain.AnchoredPublishedRange{
		{FirstOrdinal: 0, LastOrdinal: 3, FirstEvent: 0, Events: 4, At: time.Now().UTC(), By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "main"}}}}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(service, identity)
	setServiceDocumentEventQueries(t, server, service)
	front := httptest.NewServer(server.Handler())
	t.Cleanup(front.Close)
	base := front.URL + "/api/v1/repos/" + string(repo)
	answer := func(viewer, path string) (int, string) {
		t.Helper()
		request, err := http.NewRequest(http.MethodGet, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+tokens[viewer])
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, string(raw)
	}
	session := "/anchored-sessions/claude/hidden"

	// Another member is told of none of it.
	for _, path := range []string{session, session + "/content?index=0", session + "/events?offset=0", session + "/event-fragments?index=0", session + "/tools?offset=2&end=4"} {
		if status, got := answer("teammate", path); status != http.StatusNotFound || strings.Contains(got, "zebra") {
			t.Errorf("another member reads %s: %d %s", path, status, got)
		}
	}
	for path, empty := range map[string]string{
		"/anchored-sessions":                        `[]`,
		"/anchored-commits/" + local:                `[]`,
		"/anchored-commits/" + local + "/summaries": `[]`,
	} {
		if status, got := answer("teammate", path); status != http.StatusOK || strings.TrimSpace(got) != empty {
			t.Errorf("another member reads %s: %d %s", path, status, got)
		}
	}
	status, found := answer("teammate", "/anchored-search?q=zebra")
	if status != http.StatusOK || strings.Contains(found, `"hidden"`) || strings.Contains(found, "zebra parser") {
		t.Errorf("another member searches: %d %s", status, found)
	}

	// The uploader reads all of it.
	for _, path := range []string{session, session + "/content?index=0", session + "/events?offset=0", session + "/event-fragments?index=2", session + "/tools?offset=2&end=4", "/anchored-search?q=zebra"} {
		if status, got := answer("uploader", path); status != http.StatusOK || !strings.Contains(got, "zebra") && !strings.Contains(got, `"hidden"`) {
			t.Errorf("the uploader reads %s: %d %s", path, status, got)
		}
	}
	for path, want := range map[string]string{
		"/anchored-commits/" + local:                `"session_id":"hidden"`,
		"/anchored-commits/" + local + "/summaries": "The zebra parser.",
	} {
		if status, got := answer("uploader", path); status != http.StatusOK || !strings.Contains(got, want) {
			t.Errorf("the uploader reads %s: %d %s", path, status, got)
		}
	}
	var listed []struct {
		SessionID   string `json:"session_id"`
		Uncommitted *struct {
			Open   string          `json:"open"`
			OpenBy json.RawMessage `json:"open_by"`
		} `json:"uncommitted"`
	}
	status, own := answer("uploader", "/anchored-sessions")
	if err := json.Unmarshal([]byte(own), &listed); err != nil || status != http.StatusOK || len(listed) != 1 || listed[0].Uncommitted == nil ||
		listed[0].Uncommitted.Open != "none" || listed[0].Uncommitted.OpenBy != nil {
		t.Fatalf("the uploader's list: %d %s %v", status, own, err)
	}
}
