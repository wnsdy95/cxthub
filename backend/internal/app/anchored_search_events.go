package app

import (
	"container/list"
	"context"
	"slices"
	"sync"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// searchEventBytes bounds what is kept of the messages searches found, of
	// all repositories.
	searchEventBytes = 8 << 20
	// searchEventEntryBytes is about what one takes beside its text.
	searchEventEntryBytes = 384
)

// searchedEvents keeps the messages that searches found last: a question is
// mostly asked again in other words, and finds the same ones. The zero value
// is ready for use.
type searchedEvents struct {
	mu      sync.Mutex
	entries map[domain.ConversationEventPlace]*list.Element
	recent  list.List // of searchedEvent, the one used last first
	size    int
}

type searchedEvent struct {
	place domain.ConversationEventPlace
	event *domain.DocEventIndex
}

func (e searchedEvent) bytes() int { return searchEventEntryBytes + len(e.event.Text) }

func (c *searchedEvents) get(place domain.ConversationEventPlace) *domain.DocEventIndex {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, kept := c.entries[place]
	if !kept {
		return nil
	}
	c.recent.MoveToFront(element)
	return element.Value.(searchedEvent).event
}

func (c *searchedEvents) put(place domain.ConversationEventPlace, event *domain.DocEventIndex) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, kept := c.entries[place]; kept {
		return
	}
	if c.entries == nil {
		c.entries = map[domain.ConversationEventPlace]*list.Element{}
	}
	entry := searchedEvent{place, event}
	c.entries[place] = c.recent.PushFront(entry)
	c.size += entry.bytes()
	for c.size > searchEventBytes {
		dropped := c.recent.Remove(c.recent.Back()).(searchedEvent)
		delete(c.entries, dropped.place)
		c.size -= dropped.bytes()
	}
}

// searchEventsAt answers events by their place in documents, as
// ReadConversationEventsAt does. A document is named by its content, so what
// was read of one stays true; whether the repository still holds it is asked
// each time.
func (s *Service) searchEventsAt(ctx context.Context, store outbound.SearchPackStore, repo domain.ContentHash, places []domain.ConversationEventPlace) ([]*domain.DocEventIndex, error) {
	events := make([]*domain.DocEventIndex, len(places))
	var docs []domain.ContentHash
	var missing []domain.ConversationEventPlace
	var numbers []int
	for number, place := range places {
		if events[number] = s.searchEvents.get(place); events[number] == nil {
			missing, numbers = append(missing, place), append(numbers, number)
		} else if !slices.Contains(docs, place.Doc) {
			docs = append(docs, place.Doc)
		}
	}
	if len(docs) > 0 {
		held, err := s.blobs.HasDocs(ctx, repo, docs)
		if err != nil {
			return nil, err
		}
		for number, place := range places {
			if !slices.Contains(held, place.Doc) {
				events[number] = nil
			}
		}
	}
	if len(missing) == 0 {
		return events, nil
	}
	read, err := store.ReadConversationEventsAt(ctx, repo, missing)
	if err != nil {
		return nil, err
	}
	for index, event := range read {
		if event != nil {
			events[numbers[index]] = event
			s.searchEvents.put(missing[index], event)
		}
	}
	return events, nil
}
