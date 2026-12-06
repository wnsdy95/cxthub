package app

import (
	"context"
	"fmt"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// tooBroadStore is a store whose repository-wide text match runs past its
// bound, as it does for a frequent word on a large server.
type tooBroadStore struct {
	*remoteGitTestStore
	asked int
}

func (s *tooBroadStore) MatchingDocHashes(context.Context, domain.ContentHash, string) (map[domain.ContentHash]bool, error) {
	s.asked++
	return nil, domain.ErrSearchTooBroad
}

// A frequent word, whose text match runs past its bound, still answers the
// first page of hits: the newest conversations are searched one by one.
func TestSearchForAFrequentWordAnswersTheNewestHits(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, repo := fixture.service, fixture.repo
	broad := &tooBroadStore{remoteGitTestStore: fixture.storage}
	service.blobs = broad
	alice := anchoredActor("member-a")
	const sessions = 30
	for n := range sessions {
		texts := []string{fmt.Sprintf("Run Playwright in session %d.", n), "Playwright passed.", "Done."}
		body := domain.AnchoredSessionBody{
			RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 3, Machine: "laptop",
			Content: anchoredConversationParts(t, fixture, texts, 3),
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m3", FirstOrdinal: 0, LastOrdinal: 2, FirstEvent: 0, Events: 3},
				Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}},
		}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, fmt.Sprintf("session-%02d", n), body); err != nil {
			t.Fatal(err)
		}
	}
	found, err := service.SearchAnchored(alice, repo, "playwright")
	if err != nil {
		t.Fatal("a frequent word failed:", err)
	}
	if broad.asked != 1 {
		t.Fatal("the text match was asked", broad.asked, "times")
	}
	segments := 0
	for _, hit := range found.Hits {
		if hit.Kind == domain.AnchoredHitSegment {
			segments++
		}
	}
	if segments != domain.AnchoredSearchKindLimit || !found.Truncated {
		t.Fatalf("%d conversation hits, truncated %v", segments, found.Truncated)
	}
	// Newest first: the last session uploaded is among the hits.
	newest := false
	for _, hit := range found.Hits {
		newest = newest || hit.SessionID == fmt.Sprintf("session-%02d", sessions-1)
	}
	if !newest {
		t.Fatal("the newest session is not among the hits")
	}
}
