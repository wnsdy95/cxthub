//go:build postgres

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// What is open moves with its records on PostgreSQL too, and a session whose
// open parts all closed keeps a row there that opens nothing, which the list
// of what branch pushes opened leaves out.
func TestPGOpenRangesMoveWithTheirRecords(t *testing.T) {
	service, storage, repo, users, provider, pass := anchoredPublicationPG(t, "alice", "bob")
	alice, bob := anchoredActor(users["alice"]), anchoredActor(users["bob"])
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	pass()
	put := func(front int, prefix, sha string) {
		t.Helper()
		first := prefix + "1"
		if front > 0 {
			first = prefix + "0"
		}
		segment := func(first, last string, ordinal, records int, sha string) domain.AnchoredSegment {
			return domain.AnchoredSegment{AnchoredRange: domain.AnchoredRange{First: first, Last: last, FirstOrdinal: ordinal, LastOrdinal: ordinal + records - 1},
				Commits: []domain.AnchoredCommit{{SHA: sha, Rule: domain.AnchoredLinkPrintedNumber}}}
		}
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: front + 4,
			Segments: []domain.AnchoredSegment{segment(first, prefix+"2", 0, front+2, anchoredTestSHA("a")), segment(prefix+"3", prefix+"4", front+2, 2, sha)}}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderCodex, "s", body); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() []domain.AnchoredPublishedRange {
		t.Helper()
		ranges, err := storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderCodex, "s")
		if err != nil || len(ranges) != 1 {
			t.Fatalf("stored: %+v, %v", ranges, err)
		}
		return ranges
	}
	put(0, "m", pushed)
	put(3, "m", pushed)
	if ranges := stored(); ranges[0].FirstOrdinal != 5 || ranges[0].LastOrdinal != 6 {
		t.Fatalf("with records before: %+v", ranges)
	}
	view, err := service.GetAnchoredSession(bob, repo, domain.ProviderCodex, "s")
	if err != nil || len(view.Body.Segments) != 2 || !view.Body.Segments[0].Hidden || view.Body.Segments[1].Hidden {
		t.Fatalf("another member reads %+v, %v", view.Body.Segments, err)
	}
	put(0, "n", anchoredTestSHA("b"))
	if ranges := stored(); !ranges[0].StandsForNone() {
		t.Fatalf("with other records: %+v", ranges)
	}
	if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderCodex, "s"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another member reads a session of which nothing is pushed: %v", err)
	}
	audit, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{Repo: repo})
	if err != nil || len(audit.Repos) != 0 {
		t.Fatalf("the list of what branch pushes opened: %+v, %v", audit, err)
	}
}
