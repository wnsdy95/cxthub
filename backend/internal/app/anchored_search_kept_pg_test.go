//go:build postgres

package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// onceFailingStore is a store that does not answer once what packs there are.
type onceFailingStore struct {
	*store.PostgresStore
	failed atomic.Bool
}

func (s *onceFailingStore) ListSearchPacks(ctx context.Context, repo domain.ContentHash) ([]domain.SearchPack, error) {
	if !s.failed.Swap(true) {
		return nil, errors.New("no connection")
	}
	return s.PostgresStore.ListSearchPacks(ctx, repo)
}

// broadSearchStore is a store whose text index finds too much for any query.
type broadSearchStore struct{ *store.PostgresStore }

func (broadSearchStore) MatchConversationBlocks(context.Context, string) ([]domain.ConversationMatch, error) {
	return nil, domain.ErrSearchTooBroad
}

// conversation stores a document that says the texts, one event each, and a
// tool call after each of them.
func (f *pgSearchFixture) conversation(t *testing.T, texts ...string) *domain.AnchoredContent {
	t.Helper()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "2", "codex"
	for index, text := range texts {
		role := "user"
		if index%2 == 1 {
			role = "assistant"
		}
		event := domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: domain.Role(role), Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
		event.TS = time.Date(2026, 12, 1, 10, index, 0, 0, time.UTC).Format(time.RFC3339)
		if index%5 == 3 {
			event.AgentMessage, event.AgentAuthor = true, "/root/reviewer"
		}
		doc.CIR.Events = append(doc.CIR.Events, event)
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := f.storage.PutDoc(systemTestContext(), f.repo, doc); err != nil {
		t.Fatal(err)
	}
	return &domain.AnchoredContent{Events: len(texts), Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: len(texts)}}}
}

// report is a session of two commits, the first of which is on the remote,
// and a part after them.
func (f *pgSearchFixture) report(t *testing.T, name string, events int) domain.AnchoredSessionBody {
	t.Helper()
	texts := make([]string, events)
	for index := range texts {
		texts[index] = fmt.Sprintf("Event %d of %s talks about the parser.", index, name)
		if index%7 == 0 {
			texts[index] += " It names the Lexer; 100% of it_is \\ quoted."
		}
	}
	first, second := events/3, 2*(events/3)
	part := func(from, to int) domain.AnchoredRange {
		return domain.AnchoredRange{First: fmt.Sprintf("m%d", from), Last: fmt.Sprintf("m%d", to-1), FirstOrdinal: from, LastOrdinal: to - 1, FirstEvent: from, Events: to - from}
	}
	return domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: events, Content: f.conversation(t, texts...),
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: part(0, first), Commits: []domain.AnchoredCommit{{SHA: f.pushed, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Add the Parser"}}},
			{AnchoredRange: part(first, second), Commits: []domain.AnchoredCommit{{SHA: f.local, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Parser rework"}}},
		},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: part(second, events), Places: []domain.AnchoredPlace{}, Unplaced: true},
	}
}

// phraseAnswer is what of an answer the search for the phrase gave. The steps
// after it look only where the words are at hand, which is not the same on
// every server (TestPGPackedSearchFindsWhatTheTextsHold).
func phraseAnswer(found domain.AnchoredSearchResult) domain.AnchoredSearchResult {
	if len(found.Hits) > 0 && found.Match == "" {
		return found
	}
	return domain.AnchoredSearchResult{Hits: []domain.AnchoredSearchHit{}}
}

// What a search keeps from one to the next never changes an answer: after
// every change of the sessions, each reader is answered as by a server that
// keeps nothing and reads each document.
func TestPGSearchAnswersTheSameFromWhatItKeeps(t *testing.T) {
	fixture := newPGSearchFixture(t)
	service, repo := fixture.service, fixture.repo
	alice, bob := anchoredActor(fixture.users["member-a"]), anchoredActor(fixture.users["member-b"])
	readers := map[string]context.Context{"the uploader": alice, "another member": bob, "a visitor": context.Background()}
	queries := []string{"parser", "lexer", "event 1", "0% of it_is \\ q", "parser.event", "rework", "talks about the parser. it", "nothing says this", "pa", "%", "\ud55c\uad6d"}
	compare := func(when string) {
		t.Helper()
		for name, reader := range readers {
			// Another server that starts now, and one that may not read the
			// search tables.
			fresh := NewService(fixture.storage, fixture.storage, fixture.storage)
			plain := NewService(fixture.storage, fixture.storage, fixture.storage)
			plain.searchUnkept.Store(true)
			type answer struct {
				found domain.AnchoredSearchResult
				err   error
			}
			wanted := map[string]answer{}
			for _, query := range queries {
				want, wantErr := plain.SearchAnchored(reader, repo, query)
				want = phraseAnswer(want)
				wanted[query] = answer{want, wantErr}
				for from, server := range map[string]*Service{"kept": service, "fresh": fresh} {
					got, err := server.SearchAnchored(reader, repo, query)
					if got = phraseAnswer(got); fmt.Sprint(err) != fmt.Sprint(wantErr) || !reflect.DeepEqual(got, want) {
						t.Fatalf("%s, %s asked for %q (%s):\n got %+v %v\nwant %+v %v", when, name, query, from, got, err, want, wantErr)
					}
				}
			}
			fresh.searchWarming.Lock()
			fresh.searchWarming.Unlock()

			// Two servers that list the texts of two documents and look the
			// others up while they search: by what the text index finds, and
			// a page at a time where that is too much.
			few := NewService(fixture.storage, fixture.storage, fixture.storage)
			broad := broadSearchStore{fixture.storage}
			paged := NewService(broad, broad, broad)
			for from, server := range map[string]*Service{"few listed": few, "listed by page": paged} {
				server.searchListed = 2
				server.searchListing.Lock()
				for _, query := range queries {
					got, err := server.SearchAnchored(reader, repo, query)
					got = phraseAnswer(got)
					want := wanted[query]
					// The text index does not say which documents it lacks.
					if server == few && got.Truncated {
						want.found.Truncated = true
					}
					if fmt.Sprint(err) != fmt.Sprint(want.err) || !reflect.DeepEqual(got, want.found) {
						t.Fatalf("%s, %s asked for %q (%s):\n got %+v %v\nwant %+v %v", when, name, query, from, got, err, want.found, want.err)
					}
				}
				if kept := server.searchDirectories.get(repo); len(kept.reports) > 2 && len(kept.unlisted) == 0 {
					t.Fatalf("%s: the first searches listed every document", when)
				}
				// After a search the others are listed, and nothing is left out.
				server.searchListing.Unlock()
				if _, err := server.SearchAnchored(reader, repo, "parser"); err != nil {
					t.Fatal(err)
				}
				server.searchListing.Lock()
				server.searchListing.Unlock()
				if left := server.searchDirectories.get(repo).unlisted; len(left) != 0 {
					t.Fatalf("%s: %d documents are still not listed", when, len(left))
				}
				for _, query := range []string{"parser", "lexer", "nothing says this"} {
					if got, err := server.SearchAnchored(reader, repo, query); err != nil || !reflect.DeepEqual(phraseAnswer(got), wanted[query].found) {
						t.Fatalf("%s, %s asked for %q (%s, all listed):\n got %+v %v\nwant %+v", when, name, query, from, got, err, wanted[query].found)
					}
				}
			}
		}
	}
	segments := func(reader context.Context, query string) []string {
		t.Helper()
		found, err := service.SearchAnchored(reader, repo, query)
		if err != nil {
			t.Fatal(err)
		}
		sessions := []string{}
		for _, hit := range phraseAnswer(found).Hits {
			if hit.Kind == domain.AnchoredHitSegment {
				sessions = append(sessions, fmt.Sprintf("%s/%d", hit.SessionID, *hit.Event))
			}
		}
		return sessions
	}
	put := func(name string, events int) {
		t.Helper()
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, fixture.report(t, name, events)); err != nil {
			t.Fatal(err)
		}
	}

	compare("with no session")
	put("session-1", 9)
	compare("with the first session")
	// More events than one block of the index holds.
	put("session-2", 300)
	for number := range 6 {
		put(fmt.Sprintf("session-1%d", number), 6)
	}
	compare("with more sessions")
	if got := strings.Join(segments(bob, "event 5 of session-1 talks"), " "); got != "" {
		t.Fatalf("another member found a part that is not pushed: %s", got)
	}

	// The list of the sessions keeps what it read for the first search.
	listed := NewService(fixture.storage, fixture.storage, fixture.storage)
	if _, err := listed.ListAnchoredSessions(bob, repo); err != nil {
		t.Fatal(err)
	}
	if listed.searchDirectories.get(repo) == nil {
		t.Fatal("the list kept nothing for a search")
	}
	// It also has the first search prepared: where the texts are, and the
	// newest of them.
	listed.searchWarming.Lock()
	listed.searchWarming.Unlock()
	prepared := listed.searchDirectories.get(repo)
	newest := prepared.newestBlocks(conversationNewestRead)
	if len(prepared.blocks) == 0 || len(newest) < len(prepared.reports) {
		t.Fatalf("the list prepared %d documents and %d blocks", len(prepared.blocks), len(newest))
	}
	for _, block := range newest {
		if listed.searchTexts.get(block) == nil {
			t.Fatal("a block of the newest conversations is not kept")
		}
	}
	was, err := listed.SearchAnchored(bob, repo, "parser")
	if now, nowErr := service.SearchAnchored(bob, repo, "parser"); err != nil || nowErr != nil || !reflect.DeepEqual(was, now) {
		t.Fatalf("a search after the list: %+v %v, want %+v %v", was, err, now, nowErr)
	}

	// A search does not wait for an upload, or for another reader of a
	// conversation, to end.
	gate := &resourceAdmission{wait: resourceWaitLimit}
	_, uploaded, err := AcquireResources(context.WithValue(alice, resourceAdmissionKey{}, gate), ResourceBulk)
	if err != nil {
		t.Fatal(err)
	}
	meanwhile, err := NewService(fixture.storage, fixture.storage, fixture.storage).SearchAnchored(context.WithValue(bob, resourceAdmissionKey{}, gate), repo, "parser")
	uploaded()
	if err != nil || !reflect.DeepEqual(meanwhile, was) {
		t.Fatalf("a search during an upload: %+v %v, want %+v", meanwhile, err, was)
	}

	// A session that goes on.
	put("session-1", 12)
	compare("after a session went on")

	// The local commit is pushed: the second part opens to others.
	commit := fixture.provider.commits[fixture.pushed]
	commit.SHA, commit.Subject, commit.Parents = fixture.local, "Parser rework", []string{fixture.pushed}
	fixture.provider.commits[fixture.local] = commit
	fixture.provider.heads["main"] = fixture.local
	fixture.clock = fixture.clock.Add(time.Hour)
	if err := fixture.storage.RequestRemoteGitSync(systemTestContext(), repo, fixture.clock); err != nil {
		t.Fatal(err)
	}
	fixture.clock = fixture.clock.Add(time.Minute)
	if err := fixture.worker.SyncRemoteGit(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	compare("after a push")
	if got := strings.Join(segments(bob, "event 5 of session-1 talks"), " "); got != "session-1/5" {
		t.Fatalf("another member does not find what was pushed: %q", got)
	}

	if _, err := service.SetAnchoredSessionArchived(alice, repo, domain.ProviderClaude, "session-1", true); err != nil {
		t.Fatal(err)
	}
	compare("after a session was archived")
	if got := segments(alice, "event 5 of session-1 talks"); len(got) != 0 {
		t.Fatalf("an archived session is found: %v", got)
	}
	if _, err := service.SetAnchoredSessionArchived(alice, repo, domain.ProviderClaude, "session-1", false); err != nil {
		t.Fatal(err)
	}
	compare("after it was restored")
	if _, err := service.RemoveAnchoredSession(alice, repo, domain.ProviderClaude, "session-1"); err != nil {
		t.Fatal(err)
	}
	compare("after it was removed")
	if got := segments(alice, "event 5 of session-1 talks"); len(got) != 0 {
		t.Fatalf("a removed session is found: %v", got)
	}
}

// The first search of a repository finds in memory what another call had
// prepared, and says the same as one that reads all itself.
func TestPGFirstSearchFindsWhatWasPrepared(t *testing.T) {
	fixture := newPGSearchFixture(t)
	repo, bob := fixture.repo, anchoredActor(fixture.users["member-b"])
	for number := range 4 {
		name := fmt.Sprint("session-", number)
		if _, err := fixture.service.PutAnchoredSession(anchoredActor(fixture.users["member-a"]), repo, domain.ProviderClaude, name, fixture.report(t, name, 9)); err != nil {
			t.Fatal(err)
		}
	}
	want, err := NewService(fixture.storage, fixture.storage, fixture.storage).SearchAnchored(bob, repo, "parser")
	if err != nil || len(want.Hits) == 0 {
		t.Fatalf("a search that reads all itself: %+v %v", want, err)
	}
	reads, err := NewAnchoredReadService(fixture.storage, fixture.storage, fixture.storage)
	if err != nil {
		t.Fatal(err)
	}
	prepared := func() (*anchoredSearchDirectory, *searchedRemote) {
		reads.PrepareAnchoredSearch(repo)
		reads.service.searchWarming.Lock()
		reads.service.searchWarming.Unlock()
		return reads.service.searchDirectories.get(repo), reads.service.searchRemotes.get(repo)
	}
	directory, lists := prepared()
	if directory == nil || len(directory.reports) != 4 || lists == nil {
		t.Fatalf("prepared: %+v, %+v", directory, lists)
	}
	if got, err := reads.SearchAnchored(bob, repo, "parser"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the first search: %+v %v, want %+v", got, err, want)
	}
	// It is done once, also when something else took the room.
	reads.service.searchDirectories = anchoredSearchDirectories{}
	if directory, _ := prepared(); directory != nil {
		t.Fatal("a repository was prepared twice")
	}
}

// A preparation that failed is done again at the next call, also when the list
// of the sessions had begun it and kept what it read itself.
func TestPGPreparationThatFailedIsDoneAgain(t *testing.T) {
	fixture := newPGSearchFixture(t)
	repo, alice := fixture.repo, anchoredActor(fixture.users["member-a"])
	if _, err := fixture.service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", fixture.report(t, "session-1", 9)); err != nil {
		t.Fatal(err)
	}
	for name, begin := range map[string]func(*AnchoredReadService) error{
		"a call": func(reads *AnchoredReadService) error {
			reads.PrepareAnchoredSearch(repo)
			return nil
		},
		"the list": func(reads *AnchoredReadService) error {
			_, err := reads.service.ListAnchoredSessions(alice, repo)
			return err
		},
	} {
		failing := &onceFailingStore{PostgresStore: fixture.storage}
		reads := &AnchoredReadService{service: NewService(failing, failing, failing)}
		prepared := func() bool {
			reads.service.searchWarming.Lock()
			reads.service.searchWarming.Unlock()
			directory := reads.service.searchDirectories.get(repo)
			return directory != nil && len(directory.blocks) > 0 && reads.service.searchRemotes.get(repo) != nil
		}
		if err := begin(reads); err != nil {
			t.Fatal(err)
		}
		if prepared() || !failing.failed.Load() {
			t.Fatalf("%s: the first preparation did not fail", name)
		}
		reads.PrepareAnchoredSearch(repo)
		if !prepared() {
			t.Errorf("%s: nothing is prepared after the next call", name)
		}
	}
}
