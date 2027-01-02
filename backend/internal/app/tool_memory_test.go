package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const testMemoryOpener = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\n"

// toolMemoryBody is the report of a session whose conversation is the texts,
// cut at each of the commits after the given number of events; what is left is
// after the last commit.
func toolMemoryBody(t *testing.T, fixture *remoteGitTestFixture, texts []string, sizes []int, commits []string, ends []int) domain.AnchoredSessionBody {
	t.Helper()
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: len(texts),
		Content: anchoredConversationParts(t, fixture, texts, sizes...), Segments: []domain.AnchoredSegment{}}
	first := 0
	part := func(end int) domain.AnchoredRange {
		made := domain.AnchoredRange{First: "m" + remoteGitTestSHA(first)[:6], Last: "m" + remoteGitTestSHA(end)[:6], FirstOrdinal: first, LastOrdinal: end - 1, FirstEvent: first, Events: end - first}
		first = end
		return made
	}
	for index, commit := range commits {
		body.Segments = append(body.Segments, domain.AnchoredSegment{AnchoredRange: part(ends[index]), Commits: []domain.AnchoredCommit{{SHA: commit, Rule: domain.AnchoredLinkPrintedNumber}}})
	}
	if first < len(texts) {
		body.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: part(len(texts)), Places: []domain.AnchoredPlace{}, Unplaced: true}
	}
	return body
}

// A memory the coding tool wrote is its uploader's from the start, and
// another member's once everything it retells is pushed: in the conversation,
// in the search, and among what sessions wrote down along a branch.
func TestToolMemoryIsReadOnceWhatItRetellsIsPushed(t *testing.T) {
	for name, sizes := range map[string][]int{"one document": {8}, "several documents": {3, 2, 3}} {
		t.Run(name, func(t *testing.T) { toolMemoryIsRead(t, domain.ProviderClaude, testMemoryOpener, sizes) })
	}
	t.Run("what Codex writes", func(t *testing.T) {
		toolMemoryIsRead(t, domain.ProviderCodex, "Another language model started to solve this problem and produced a summary of its thinking process. Here is the summary:\n", []int{3, 5})
	})
}

func toolMemoryIsRead(t *testing.T, tool domain.ProviderKind, opener string, sizes []int) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	if err := fixture.storage.UpsertUser(systemTestContext(), domain.User{ID: "member-a", Username: "alice", Email: "alice@example.test"}); err != nil {
		t.Fatal(err)
	}
	reads, err := NewAnchoredReadService(fixture.storage, fixture.storage, fixture.storage)
	if err != nil {
		t.Fatal(err)
	}
	first := provider.chain(1, "")
	// The second commit is made before the third and pushed after it.
	third, second := provider.chain(1, first), anchoredTestSHA("b")
	provider.heads["main"] = third
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	older := opener + "1. Primary Request and Intent:\n   Plan the parser for alice.\n\n2. Key Technical Concepts:\n   - The parser reads a zebra first.\n"
	newer := opener + "1. Primary Request and Intent:\n   Hide the quagga.\n\n2. Key Technical Concepts:\n   - The quagga stays hidden until Friday.\n"
	texts := []string{"Plan the parser.", "The parser reads a zebra first.", older, "Going on.", "Hide the quagga until Friday.", "The quagga is hidden.", newer, "The third is committed."}
	body := toolMemoryBody(t, fixture, texts, sizes, []string{first, second, third}, []int{4, 6, 8})
	if _, err := service.PutAnchoredSession(alice, repo, tool, "session-1", body); err != nil {
		t.Fatal(err)
	}
	fixture.nextPass(t)

	// conversation reads the texts the reader is given, by their place.
	conversation := func(reader context.Context) (map[int]string, [][2]int) {
		t.Helper()
		found, open := map[int]string{}, [][2]int(nil)
		for index, offset := 0, 0; index >= 0; {
			page, err := reads.ReadAnchoredSessionFragments(reader, repo, tool, "session-1", index, offset, 3, 48<<10)
			if err != nil {
				t.Fatal(err)
			}
			for _, fragment := range page.Fragments {
				var event domain.CIREvent
				if err := json.Unmarshal([]byte(fragment.JSON), &event); err != nil {
					t.Fatal(err)
				}
				found[fragment.Index] = event.Blocks[0].Text
			}
			open, index, offset = page.Open, page.NextIndex, page.NextOffset
		}
		return found, open
	}
	memories := func(reader context.Context) []domain.ToolMemory {
		t.Helper()
		memory, err := reads.ReadAnchoredMemory(reader, repo, "main", nil, 5)
		if err != nil {
			t.Fatal(err)
		}
		return memory.ToolMemories
	}
	hits := func(reader context.Context, query string) []int {
		t.Helper()
		result, err := service.SearchAnchored(reader, repo, query)
		if err != nil {
			t.Fatal(err)
		}
		found := []int{}
		for _, hit := range result.Hits {
			if hit.Kind == domain.AnchoredHitSegment {
				found = append(found, *hit.Event)
			}
		}
		return found
	}
	expect := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %+v, want %+v", what, got, want)
		}
	}

	// The second commit is not pushed: the newer memory stands in a part that
	// is, and retells one that is not.
	found, open := conversation(bob)
	expect("what another member is told is open", open, [][2]int{{0, 4}, {7, 8}})
	expect("what another member reads", found, map[int]string{0: texts[0], 1: texts[1], 2: older, 3: texts[3], 7: texts[7]})
	expect("a hidden word is found", hits(bob, "quagga"), []int{})
	if found := hits(bob, "zebra"); len(found) != 2 {
		t.Fatalf("an open word, also in the open memory: %v", found)
	}
	place, err := reads.AnchoredToolMemory(bob, repo, tool, "session-1")
	if err != nil || place == nil || place.Event != 2 {
		t.Fatalf("the newest memory another member may read: %+v %v", place, err)
	}
	given := memories(bob)
	if len(given) != 1 || given[0].Event != 2 || given[0].UploaderName != "alice" || given[0].Provider != tool || given[0].SessionID != "session-1" || given[0].AfterCommit != "" || given[0].Cut ||
		!strings.Contains(given[0].Text, "zebra") || strings.Contains(given[0].Text, "Plan the parser for alice") || strings.Contains(given[0].Text, "being continued") {
		t.Fatalf("the memory another member is given: %+v", given)
	}
	access, err := service.AnchoredSessionContentAccess(bob, repo, tool, "session-1")
	if err != nil || access.OpenTo != 4 || !reflect.DeepEqual(access.Withheld, []int{6}) {
		t.Fatalf("the access of another member: %+v %v", access, err)
	}

	// Its uploader reads all of it.
	found, open = conversation(alice)
	expect("what the uploader is told is open", open, [][2]int{{0, 8}})
	expect("how much the uploader reads", len(found), 8)
	if found := hits(alice, "quagga"); len(found) != 3 {
		t.Fatalf("the uploader's search: %v", found)
	}
	if place, err := reads.AnchoredToolMemory(alice, repo, tool, "session-1"); err != nil || place == nil || place.Event != 6 {
		t.Fatalf("the uploader's newest memory: %+v %v", place, err)
	}
	if given := memories(alice); len(given) != 1 || given[0].Event != 6 || given[0].UploaderName != "" || given[0].AfterCommit != first || !strings.Contains(given[0].Text, "Friday") || strings.Contains(given[0].Text, "Hide the quagga.") {
		t.Fatalf("the memory the uploader is given: %+v", given)
	}

	// Once the second commit is pushed, so is all the newer memory tells of.
	provider.commits[second] = domain.RemoteCommit{SHA: second, Parents: []string{third}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed later"}
	provider.heads["main"] = second
	fixture.nextPass(t)
	found, open = conversation(bob)
	expect("what is open once all is pushed", open, [][2]int{{0, 8}})
	expect("the newer memory", found[6], newer)
	if found := hits(bob, "quagga"); len(found) != 3 {
		t.Fatalf("the search once all is pushed: %v", found)
	}
	if given := memories(bob); len(given) != 1 || given[0].Event != 6 || given[0].AfterCommit != second {
		t.Fatalf("the memory once all is pushed: %+v", given)
	}

	// A session that holds records of another may retell that one.
	body.CopiedRecords = 2
	if _, err := service.PutAnchoredSession(alice, repo, tool, "session-1", body); err != nil {
		t.Fatal(err)
	}
	fixture.nextPass(t)
	_, open = conversation(bob)
	expect("what is open of a session with copied records", open, [][2]int{{0, 2}, {3, 6}, {7, 8}})
	expect("its memories for another member", len(memories(bob)), 0)
	expect("its memories for the uploader", len(memories(alice)), 1)
	if place, err := reads.AnchoredToolMemory(bob, repo, tool, "session-1"); err != nil || place != nil {
		t.Fatalf("a memory of a session with copied records: %+v %v", place, err)
	}
	if _, err := service.SetAnchoredSessionArchived(alice, repo, tool, "session-1", true); err != nil {
		t.Fatal(err)
	}
	expect("the memories of an archived session", len(memories(alice)), 0)
}

// Each session gives one memory, its newest, and the sessions come in the
// order of their newest commits.
func TestToolMemoriesAlongABranch(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	var commits []string
	parent := ""
	for range 6 {
		parent = provider.chain(1, parent)
		commits = append(commits, parent)
	}
	provider.heads["main"] = parent
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	put := func(id, commit string, sub bool, texts ...string) {
		t.Helper()
		body := toolMemoryBody(t, fixture, texts, []int{len(texts)}, []string{commit}, []int{2})
		if sub {
			body.Sub, body.Parent = true, "session-0"
		}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); err != nil {
			t.Fatal(err)
		}
	}
	concept := func(what string) string {
		return testMemoryOpener + "2. Key Technical Concepts:\n   - " + what + "\n"
	}
	put("session-0", commits[0], false, "Begin.", "Begun.", concept("fact 0"), "Done.")
	put("session-1", commits[1], false, "Begin.", "Begun.", concept("fact 1"), "Done.")
	put("session-2", commits[2], false, "Begin.", "Begun.", testMemoryOpener+"7. Pending Tasks:\n   - Only a task.\n", "Done.")
	put("session-3", commits[3], false, "Begin.", "Begun.", concept("an older fact"), "On.", concept("fact 3 "+strings.Repeat("and more ", 1000)), "Done.")
	put("session-4", commits[4], false, "Begin.", "Begun.", "Nothing was compacted.", "Done.")
	put("session-5", commits[5], true, "Begin.", "Begun.", concept("a sub-session's fact"), "Done.")
	memory, err := service.ReadAnchoredMemory(alice, repo, "main", nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	var given []string
	for _, one := range memory.ToolMemories {
		_, fact, _ := strings.Cut(one.Text, "fact ")
		given = append(given, one.SessionID+" "+fact[:1]+" "+one.AfterCommit[:8])
		if one.Cut != (one.SessionID == "session-3") || len([]rune(one.Text)) > domain.ToolMemoryRunes {
			t.Fatalf("%s: cut %v at %d", one.SessionID, one.Cut, len([]rune(one.Text)))
		}
	}
	if want := []string{"session-3 3 " + commits[3][:8], "session-1 1 " + commits[1][:8], "session-0 0 " + commits[0][:8]}; !reflect.DeepEqual(given, want) {
		t.Fatalf("given %v, want %v", given, want)
	}
}

// A read for a start of a session gives the rest of its answer when where the
// memories stand is not known in time, and a reader of another's conversation
// is not given one then.
func TestToolMemoriesAreLeftOutWhenTheyCannotBeRead(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	texts := []string{"Begin.", "Begun.", testMemoryOpener + "2. Key Technical Concepts:\n   - A fact.\n", "Done."}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", toolMemoryBody(t, fixture, texts, []int{4}, []string{pushed}, []int{4})); err != nil {
		t.Fatal(err)
	}
	fixture.nextPass(t)
	service.blobs = unreadableConversations{service.blobs}
	memory, err := service.ReadAnchoredMemory(alice, repo, "main", nil, 5)
	if err != nil || len(memory.ToolMemories) != 0 || memory.Walked != 1 {
		t.Fatalf("the rest of the answer: %+v %v", memory, err)
	}
	if access, err := service.AnchoredSessionContentAccess(bob, repo, domain.ProviderClaude, "session-1"); err == nil {
		t.Fatalf("another member was given an access: %+v", access)
	}
	if access, err := service.AnchoredSessionContentAccess(alice, repo, domain.ProviderClaude, "session-1"); err != nil || access.OpenTo != 4 {
		t.Fatalf("the uploader's access: %+v %v", access, err)
	}
}

// unreadableConversations is a store whose documents cannot be read.
type unreadableConversations struct{ outbound.BlobStore }

func (unreadableConversations) GetDoc(context.Context, domain.ContentHash, domain.ContentHash) (domain.SessionDoc, error) {
	return domain.SessionDoc{}, errors.New("unreadable")
}
