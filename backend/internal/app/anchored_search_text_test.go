package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func conversationTestBlock(hash string, texts ...string) domain.ConversationBlockText {
	block := domain.ConversationBlockText{Hash: hash}
	for ordinal, text := range texts {
		if text != "" {
			block.Events = append(block.Events, domain.ConversationBlockEvent{Ordinal: ordinal, Text: text})
		}
	}
	return block
}

// The texts of a block are searched as one, but a match is of one event.
func TestConversationTextMatchesEachEvent(t *testing.T) {
	text := newConversationText(conversationTestBlock("a", "the parser", "", "parser parser", "ends in par", "ser begins", "\ud55c\uad6d\uc5b4 parser", "p"))
	for query, want := range map[string][]int{"parser": {0, 2, 5}, "the parser": {0}, "parpar": nil, "par": {0, 2, 3, 5}, "ser b": {4}, "\uad6d\uc5b4": {5}, "p": {0, 2, 3, 5, 6}, "none": nil} {
		if got := text.matches(query); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", query, got, want)
		}
	}
	if got := newConversationText(domain.ConversationBlockText{Hash: "b"}).matches("parser"); got != nil {
		t.Errorf("a block without text: %v", got)
	}
}

// What a search went through comes before what others used, the newest
// conversations last to go, and no more is kept than the bound.
func TestConversationTextsKeepTheNewest(t *testing.T) {
	big := strings.Repeat("x", 4<<20)
	blocks := func(name string, count int) []*conversationText {
		made := make([]*conversationText, count)
		for index := range made {
			made[index] = newConversationText(conversationTestBlock(fmt.Sprintf("%s-%d", name, index), big))
		}
		return made
	}
	var kept conversationTexts
	kept.keep(blocks("first", 6))
	kept.keep(blocks("second", 5))
	names := func(name string, count int) (held []int) {
		for index := range count {
			if kept.get(fmt.Sprintf("%s-%d", name, index)) != nil {
				held = append(held, index)
			}
		}
		return held
	}
	if first, second := names("first", 6), names("second", 5); !reflect.DeepEqual(first, []int{0, 1, 2, 3}) || !reflect.DeepEqual(second, []int{0, 1, 2, 3, 4}) {
		t.Fatalf("kept %v of the first and %v of the second", first, second)
	}
	if kept.size > conversationTextBytes {
		t.Fatalf("%d bytes kept", kept.size)
	}
	// The first is searched again: the second's oldest go.
	kept.keep(blocks("first", 6))
	if first, second := names("first", 6), names("second", 5); len(first) != 6 || !reflect.DeepEqual(second, []int{0, 1, 2}) {
		t.Fatalf("kept %v of the first and %v of the second", first, second)
	}
}

// conversationTestStore answers a search from blocks in memory, and counts
// what it is asked for.
type conversationTestStore struct {
	blocks map[string]domain.ConversationBlockText
	broad  bool
	read   []string
	asked  int
}

func (s *conversationTestStore) ListConversationBlocks(context.Context, domain.ContentHash, []domain.ContentHash) (map[domain.ContentHash][]domain.ConversationBlock, error) {
	return nil, nil
}
func (s *conversationTestStore) FindConversationBlocks(context.Context, []domain.ContentHash, []string) (map[domain.ContentHash][]domain.ConversationBlock, error) {
	return nil, nil
}
func (s *conversationTestStore) ReadConversationBlocks(_ context.Context, blocks []string) ([]domain.ConversationBlockText, error) {
	found := []domain.ConversationBlockText{}
	for _, block := range blocks {
		s.read = append(s.read, block)
		if text, ok := s.blocks[block]; ok {
			found = append(found, text)
		}
	}
	return found, nil
}
func (s *conversationTestStore) MatchConversationBlocks(_ context.Context, query string) ([]domain.ConversationMatch, error) {
	s.asked++
	if s.broad {
		return nil, domain.ErrSearchTooBroad
	}
	matches := []domain.ConversationMatch{}
	for hash, block := range s.blocks {
		for _, event := range block.Events {
			if strings.Contains(event.Text, query) {
				matches = append(matches, domain.ConversationMatch{Block: hash, Ordinal: event.Ordinal})
			}
		}
	}
	return matches, nil
}
func (s *conversationTestStore) ReadConversationEvents(context.Context, domain.ContentHash, []domain.ConversationEventRef) ([]*domain.DocEventIndex, error) {
	return nil, nil
}

// A search reads the newest blocks itself and asks the text index once for
// the others; when that finds too much, it reads on. Either way each block is
// answered the same, and one that is gone is said to be.
func TestConversationSearchReadsFewBlocks(t *testing.T) {
	const count = 100
	for _, broad := range []bool{false, true} {
		store := &conversationTestStore{blocks: map[string]domain.ConversationBlockText{}, broad: broad}
		ahead := make([]string, count)
		for index := range ahead {
			ahead[index] = fmt.Sprintf("block-%03d", index)
			if index != 7 {
				store.blocks[ahead[index]] = conversationTestBlock(ahead[index], "a", fmt.Sprintf("word %d", index%10))
			}
		}
		service := &Service{}
		search := &conversationSearch{service: service, store: store, query: "word 3", ahead: ahead}
		for index, block := range ahead {
			got, err := search.matches(context.Background(), block)
			if index == 7 {
				if !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("a block that is gone: %v %v", got, err)
				}
				continue
			}
			var want []int
			if index%10 == 3 {
				want = []int{1}
			}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("broad %v, block %d: %v %v, want %v", broad, index, got, err, want)
			}
		}
		read := len(store.read)
		if store.asked != 1 || (!broad && read > conversationBlocksPerSearch+conversationBlocksAtOnce) || (broad && read < count) {
			t.Fatalf("broad %v: the index was asked %d times and %d blocks were read", broad, store.asked, read)
		}
		// The rest is read for the next search, which asks for nothing.
		search.finish()
		service.searchWarming.Lock()
		service.searchWarming.Unlock()
		store.read, store.asked = nil, 0
		next := &conversationSearch{service: service, store: store, query: "word 4", ahead: ahead}
		for index, block := range ahead {
			if index == 7 {
				continue
			}
			if got, err := next.matches(context.Background(), block); err != nil || (len(got) == 1) != (index%10 == 4) {
				t.Fatalf("broad %v, block %d of the next search: %v %v", broad, index, got, err)
			}
		}
		if store.asked != 0 || len(store.read) != 0 {
			t.Fatalf("broad %v: the next search asked the index %d times and read %v", broad, store.asked, store.read)
		}
	}
}

// One person's searches run one after another, and one that would wait too
// long, or behind too many, is refused. Readers who are not signed in do not
// hold each other up as one person would.
func TestSearchTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var turns anchoredSearchTurns
		ctx := context.Background()
		leave, err := turns.enter(ctx, "alice")
		if err != nil {
			t.Fatal(err)
		}
		other, err := turns.enter(ctx, "bob")
		if err != nil {
			t.Fatal("another person waits:", err)
		}
		other()
		answers := make(chan error, anchoredSearchTurnQueue)
		for range anchoredSearchTurnQueue {
			go func() {
				leave, err := turns.enter(ctx, "alice")
				if err == nil {
					time.Sleep(time.Second)
					leave()
				}
				answers <- err
			}()
		}
		synctest.Wait()
		if _, err := turns.enter(ctx, "alice"); !errors.Is(err, domain.ErrSearchBusy) {
			t.Fatal("one more than may wait:", err)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		time.Sleep(time.Second)
		leave()
		served, refused := 0, 0
		for range anchoredSearchTurnQueue {
			if err := <-answers; err == nil {
				served++
			} else if errors.Is(err, domain.ErrSearchBusy) {
				refused++
			}
		}
		// Two seconds were left of the wait: two were served, or a third
		// that came in just before it ended.
		if served < 2 || served+refused != anchoredSearchTurnQueue || refused == 0 {
			t.Fatalf("%d served, %d refused", served, refused)
		}
		held := make([]func(), anchoredSearchOpenTurns)
		for index := range held {
			if held[index], err = turns.enter(ctx, ""); err != nil {
				t.Fatal("readers who are not signed in:", err)
			}
		}
		if _, err := turns.enter(cancelled, ""); !errors.Is(err, context.Canceled) {
			t.Fatal("a reader who went away:", err)
		}
		for _, leave := range held {
			leave()
		}
		if len(turns.people) != 0 {
			t.Fatalf("turns left behind: %v", turns.people)
		}
	})
}
