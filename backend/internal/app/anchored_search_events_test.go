package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func TestSearchedEventsKeepWhatWasFoundLast(t *testing.T) {
	place := func(number int) domain.ConversationEventPlace {
		return domain.ConversationEventPlace{Doc: "doc", Event: number}
	}
	text := strings.Repeat("x", searchEventBytes/8-searchEventEntryBytes)
	var events searchedEvents
	for number := range 8 {
		events.put(place(number), &domain.DocEventIndex{Index: number, Text: text})
	}
	if event := events.get(place(0)); event == nil || event.Index != 0 {
		t.Fatalf("the first is %v", event)
	}
	events.put(place(8), &domain.DocEventIndex{Index: 8, Text: text})
	events.put(place(8), &domain.DocEventIndex{Index: 8, Text: text})
	for number := range 9 {
		if kept := events.get(place(number)) != nil; kept != (number != 1) {
			t.Errorf("%d is kept: %v", number, kept)
		}
	}
	if events.size != searchEventBytes || len(events.entries) != 8 || events.recent.Len() != 8 {
		t.Fatalf("%d messages of %d bytes are kept", len(events.entries), events.size)
	}
}

// askedPackStore says which of the messages packs name were read.
type askedPackStore struct {
	outbound.SearchPackStore
	outbound.BlobStore
	events []domain.ConversationEventPlace
	gone   map[domain.ContentHash]bool
}

func (s *askedPackStore) ReadConversationEventsAt(_ context.Context, _ domain.ContentHash, places []domain.ConversationEventPlace) ([]*domain.DocEventIndex, error) {
	s.events = append(s.events, places...)
	events := make([]*domain.DocEventIndex, len(places))
	for number, place := range places {
		if !s.gone[place.Doc] {
			events[number] = &domain.DocEventIndex{Index: place.Event, Text: fmt.Sprint(place)}
		}
	}
	return events, nil
}

func (s *askedPackStore) HasDocs(_ context.Context, _ domain.ContentHash, docs []domain.ContentHash) ([]domain.ContentHash, error) {
	var held []domain.ContentHash
	for _, doc := range docs {
		if !s.gone[doc] {
			held = append(held, doc)
		}
	}
	return held, nil
}

// A message a search found is not read again by the next, but only answered
// while the repository holds its document.
func TestSearchesReadAMessageOnce(t *testing.T) {
	ctx := context.Background()
	store := &askedPackStore{gone: map[domain.ContentHash]bool{}}
	service := &Service{blobs: store}
	doc := func(number int) domain.ContentHash { return domain.HashContent([]byte(fmt.Sprint(number))) }
	places := []domain.ConversationEventPlace{{Doc: doc(1), Event: 3}, {Doc: doc(2), Event: 3}}
	if _, err := service.searchEventsAt(ctx, store, "", places); err != nil {
		t.Fatal(err)
	}
	store.events = nil
	places = append(places, domain.ConversationEventPlace{Doc: doc(1), Event: 4}, domain.ConversationEventPlace{Doc: doc(2), Event: 5})
	store.gone[doc(2)] = true
	events, err := service.searchEventsAt(ctx, store, "", places)
	if err != nil || events[0] == nil || events[0].Text != fmt.Sprint(places[0]) || events[1] != nil || events[2] == nil || events[2].Index != 4 || events[3] != nil {
		t.Fatalf("the messages: %v %v", events, err)
	}
	if !reflect.DeepEqual(store.events, places[2:]) {
		t.Fatalf("read again: %v", store.events)
	}
}

// Of a commit the hosting provider lists, no report has to be looked through:
// it is answered as the provider has it. The others are still found by their
// titles and numbers.
func TestSearchForWordsLeavesListedCommitsToTheProvider(t *testing.T) {
	number := func(digit string) string { return strings.Repeat(digit, 40) }
	commit := func(digit, subject string) domain.AnchoredCommit {
		return domain.AnchoredCommit{SHA: number(digit), Subject: subject}
	}
	report := &anchoredSearchReport{}
	report.hold(domain.AnchoredSession{Uploader: "alice", Body: domain.AnchoredSessionBody{Segments: []domain.AnchoredSegment{{Commits: []domain.AnchoredCommit{commit("a", "Fix the parser"), commit("b", "Fix the Lexer")}}}}})
	listed := domain.RemoteCommitTitle{SHA: number("a"), Subject: "Fix the parser", Lower: "fix the parser"}
	for _, test := range []struct {
		lists *searchedRemote
		want  []string
	}{
		{nil, []string{number("b"), number("a")}},
		{&searchedRemote{commits: []domain.RemoteCommitTitle{listed}, numbers: map[string]struct{}{number("a"): {}}}, []string{number("b")}},
		{&searchedRemote{ask: true}, []string{number("b"), number("a")}},
	} {
		search := &wordSearch{found: &anchoredSearchFound{reports: []*anchoredSearchReport{report}, lists: test.lists, views: anchoredSearchViews{actor: "alice"}}, words: domain.NewSearchWords("fix lexer")}
		search.listCommits()
		var got []string
		for _, hit := range search.commits {
			got = append(got, hit.Commit)
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("only reports name %v, want %v", got, test.want)
		}
	}
}

// A search that comes while its repository is being prepared waits for that,
// and for no other, and not for longer than a while after it began.
func TestSearchWaitsForItsPreparation(t *testing.T) {
	storage := store.NewFSStore(t.TempDir())
	service := NewService(storage, storage, storage)
	repo, other := domain.HashContent([]byte("one")), domain.HashContent([]byte("other"))
	prepare := func(ago time.Duration) *searchPreparation {
		preparation := &searchPreparation{repo: repo, began: time.Now().Add(-ago), done: make(chan struct{})}
		service.searchPreparing.Store(preparation)
		return preparation
	}
	// There is one place for all who search: a search that held it, or the
	// turn of its person, while it waits would keep it from the others.
	gate := &resourceAdmission{wait: 200 * time.Millisecond, limits: ProcessAdmissionLimits{Active: 1}}
	person := func(name string) context.Context {
		return context.WithValue(anchoredActor(name), resourceAdmissionKey{}, gate)
	}
	reader := person("alice")
	search := func(ctx context.Context, repo domain.ContentHash) chan error {
		answered := make(chan error, 1)
		go func() {
			_, err := service.SearchAnchored(ctx, repo, "parser")
			answered <- err
		}()
		return answered
	}
	waits := func(waiting chan error) {
		t.Helper()
		select {
		case err := <-waiting:
			t.Fatalf("a search did not wait: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
	}

	preparation := prepare(0)
	waiting := search(reader, repo)
	waits(waiting)
	for _, name := range []string{"alice", "bob"} {
		if err := <-search(person(name), other); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s searched another repository meanwhile: %v", name, err)
		}
	}
	waits(waiting)
	short, cancel := context.WithTimeout(reader, 20*time.Millisecond)
	defer cancel()
	if err := <-search(short, repo); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a search that was given up: %v", err)
	}
	close(preparation.done)
	if err := <-waiting; !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a search after its preparation: %v", err)
	}

	// One that hangs is not waited for.
	prepare(searchPreparationWait - 150*time.Millisecond)
	waiting = search(reader, repo)
	waits(waiting)
	select {
	case err := <-waiting:
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("a search whose preparation hangs: %v", err)
		}
	case <-time.After(searchPreparationWait):
		t.Fatal("a search waits for a preparation that hangs")
	}
}
