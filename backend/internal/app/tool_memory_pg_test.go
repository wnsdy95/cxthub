//go:build postgres

package app

import (
	"context"
	"reflect"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// On the database a memory of the tool that retells what is not pushed is
// read by nobody but its uploader, also where the account of the server may
// not read the tables of the search.
func TestPGToolMemoryIsReadOnceWhatItRetellsIsPushed(t *testing.T) {
	fixture := newPGSearchFixture(t)
	service, storage, repo := fixture.service, fixture.storage, fixture.repo
	alice := inbound.WithRepositoryActor(context.Background(), fixture.users["member-a"])
	bob := inbound.WithRepositoryActor(context.Background(), fixture.users["member-b"])
	later := fixture.provider.chain(1, fixture.pushed)
	fixture.provider.heads["main"] = later
	older, newer := testMemoryOpener+"2. Key Technical Concepts:\n   - The parser reads a zebra first.\n", testMemoryOpener+"2. Key Technical Concepts:\n   - The quagga stays hidden.\n"
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index, text := range []string{"Plan the parser.", "A zebra comes first.", older, "On.", "Hide the quagga.", "The quagga is hidden.", newer, "Committed."} {
		role := domain.RoleUser
		if index%2 == 1 {
			role = domain.RoleAssistant
		}
		doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := storage.PutDoc(systemTestContext(), repo, doc); err != nil {
		t.Fatal(err)
	}
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 8,
		Content: &domain.AnchoredContent{Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: 8}}, Events: 8},
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m4", FirstOrdinal: 0, LastOrdinal: 3, FirstEvent: 0, Events: 4}, Commits: []domain.AnchoredCommit{{SHA: fixture.pushed, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m5", Last: "m6", FirstOrdinal: 4, LastOrdinal: 5, FirstEvent: 4, Events: 2}, Commits: []domain.AnchoredCommit{{SHA: fixture.local, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m7", Last: "m8", FirstOrdinal: 6, LastOrdinal: 7, FirstEvent: 6, Events: 2}, Commits: []domain.AnchoredCommit{{SHA: later, Rule: domain.AnchoredLinkPrintedNumber}}},
		}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	fixture.clock = fixture.clock.Add(2 * domain.RemoteGitSyncEvery)
	if err := fixture.worker.SyncRemoteGit(context.Background(), repo); err != nil {
		t.Fatal(err)
	}

	plain := NewService(storage, storage, storage)
	plain.searchUnkept.Store(true)
	for name, service := range map[string]*Service{"with the tables of the search": service, "without them": plain} {
		hits := func(reader context.Context, query string) []int {
			t.Helper()
			result, err := service.SearchAnchored(reader, repo, query)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			found := []int{}
			for _, hit := range result.Hits {
				if hit.Kind == domain.AnchoredHitSegment {
					found = append(found, *hit.Event)
				}
			}
			return found
		}
		// As a phrase, in one message, in one segment, and most of the words in
		// one message. The words are looked for one by one in those tables only.
		queries := []string{"quagga", "the quagga stays hidden", "hidden stays quagga", "committed quagga", "hidden unicorn quagga stays yak"}
		if name == "without them" {
			queries = queries[:2]
		}
		for _, query := range queries {
			if found := hits(bob, query); len(found) != 0 {
				t.Errorf("%s: another member finds %v with %q", name, found, query)
			}
			if found := hits(alice, query); len(found) == 0 {
				t.Errorf("%s: the uploader finds nothing with %q", name, query)
			}
		}
		if found := hits(bob, "zebra"); len(found) != 2 {
			t.Errorf("%s: an open memory: %v", name, found)
		}
		page, err := service.ReadAnchoredSessionFragments(bob, repo, domain.ProviderClaude, "session-1", 0, 0, 50, 48<<10)
		if err != nil || !reflect.DeepEqual(page.Open, [][2]int{{0, 4}, {7, 8}}) || len(page.Fragments) != 4 {
			t.Errorf("%s: another member reads %+v %v", name, page, err)
		}
		for reader, want := range map[context.Context]int{bob: 2, alice: 6} {
			if place, err := service.AnchoredToolMemory(reader, repo, domain.ProviderClaude, "session-1"); err != nil || place == nil || place.Event != want {
				t.Errorf("%s: the newest memory: %+v %v, want event %d", name, place, err, want)
			}
			if memory, err := service.ReadAnchoredMemory(reader, repo, "main", nil, 5); err != nil || len(memory.ToolMemories) != 1 || memory.ToolMemories[0].Event != want {
				t.Errorf("%s: along the branch: %+v %v, want event %d", name, memory.ToolMemories, err, want)
			}
		}
	}
}
