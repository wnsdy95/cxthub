package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// docCompactionsKept bounds the documents whose memories of the tool are
	// kept in mind: a document never changes.
	docCompactionsKept = 20000
	// toolMemorySessionsRead is the most sessions of a branch whose
	// conversations are looked at for a memory.
	toolMemorySessionsRead = 8
	// toolMemoryWait bounds how long memories are looked for where the answer
	// is as good without them: a cxt waits for it while a session starts.
	toolMemoryWait = 700 * time.Millisecond
	// A memory is read in pieces of this many bytes, and one longer than
	// toolMemoryBytes is not: the tools write a few thousand words.
	toolMemoryPiece, toolMemoryBytes = 64 << 10, 1 << 20
)

// docCompactions keeps where the memories of the tool stand in the documents
// read last. The zero value is ready for use.
type docCompactions struct {
	mu      sync.Mutex
	entries map[domain.ContentHash]domain.DocCompactions
}

func (c *docCompactions) get(docs []domain.ContentHash) (known map[domain.ContentHash]domain.DocCompactions, missing []domain.ContentHash) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known = make(map[domain.ContentHash]domain.DocCompactions, len(docs))
	for _, doc := range docs {
		if found, kept := c.entries[doc]; kept {
			known[doc] = found
		} else {
			missing = append(missing, doc)
		}
	}
	return known, missing
}

func (c *docCompactions) put(doc domain.ContentHash, found domain.DocCompactions) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= docCompactionsKept {
		c.entries = map[domain.ContentHash]domain.DocCompactions{}
	}
	c.entries[doc] = found
}

// compactionsOf answers where the memories of the tool stand in documents the
// repository holds. It fails when it cannot say so of one of them.
func (s *Service) compactionsOf(ctx context.Context, repo domain.ContentHash, docs []domain.ContentHash) (map[domain.ContentHash]domain.DocCompactions, error) {
	known, missing := s.toolMemories.get(docs)
	if len(missing) == 0 {
		return known, nil
	}
	store, atOnce := s.meta.(outbound.CompactionStore)
	readable := atOnce
	if atOnce {
		// It answers from the tables of the search, which this server's
		// database account may not read.
		search, err := s.anchoredSearchStore(ctx)
		if err != nil {
			return nil, err
		}
		readable = search != nil
	}
	if readable {
		found, err := store.ReadDocCompactions(ctx, repo, missing)
		if err != nil {
			return nil, err
		}
		for doc, compactions := range found {
			known[doc] = compactions
			s.toolMemories.put(doc, compactions)
		}
	}
	for _, doc := range missing {
		if _, found := known[doc]; found {
			continue
		}
		compactions, err := s.readDocCompactions(ctx, repo, doc, !atOnce || readable)
		if err != nil {
			return nil, err
		}
		known[doc] = compactions
		s.toolMemories.put(doc, compactions)
	}
	return known, nil
}

// readDocCompactions finds the memories of the tool in one document: on a
// store that does not answer for many at once, and in a document that such a
// store has not indexed yet. Without the search of the index the document is
// read whole.
func (s *Service) readDocCompactions(ctx context.Context, repo, doc domain.ContentHash, searched bool) (domain.DocCompactions, error) {
	store, indexes := s.blobs.(outbound.DocReadStore)
	if !indexes || !searched {
		whole, err := s.blobs.GetDoc(ctx, repo, doc)
		if err != nil {
			return domain.DocCompactions{}, err
		}
		index, err := domain.BuildDocReadIndex(whole)
		if err != nil {
			return domain.DocCompactions{}, err
		}
		return domain.FindCompactions(index.Events, index.Events), nil
	}
	index, err := store.DocReadIndex(ctx, repo, doc)
	if err != nil {
		return domain.DocCompactions{}, err
	}
	const atOnce = 200
	var opened []domain.DocEventIndex
	for _, opener := range domain.CompactionSummaryOpeners() {
		for after := -1; ; {
			events, err := store.SearchDocEvents(ctx, repo, doc, opener, after, atOnce)
			if err != nil {
				return domain.DocCompactions{}, err
			}
			opened = append(opened, events...)
			if len(events) < atOnce {
				break
			}
			after = events[len(events)-1].Index
		}
	}
	return domain.FindCompactions(index.Events, opened), nil
}

// compactionsIn answers where the memories of the tool stand in the
// conversation of a session, whose stored body is given.
func (s *Service) compactionsIn(ctx context.Context, repo domain.ContentHash, body domain.AnchoredSessionBody) (domain.AnchoredCompactions, error) {
	docs, err := s.compactionsOf(inbound.WithSystemActor(ctx), repo, body.Content.Docs())
	if err != nil {
		return domain.AnchoredCompactions{}, err
	}
	compactions, _ := body.Compactions(docs)
	return compactions, nil
}

// withholdMemories names the memories of the tool that tell a reader who is
// not the uploader of what is not open to them.
func (s *Service) withholdMemories(ctx context.Context, repo domain.ContentHash, body domain.AnchoredSessionBody, access *domain.AnchoredContentAccess) error {
	compactions, err := s.compactionsIn(ctx, repo, body)
	if err != nil {
		return err
	}
	access.OpenTo = compactions.OpenTo(access.Open)
	for _, at := range compactions.At {
		if _, open := access.Span(at); open && at >= access.OpenTo {
			access.Withheld = append(access.Withheld, at)
		}
	}
	return nil
}

// withheldOf finds the memories of the tool that the reader of a search is not
// given in sessions of others.
func (s *Service) withheldOf(ctx context.Context, repo domain.ContentHash, sessions []*anchoredSearchSession) error {
	var docs []domain.ContentHash
	for _, session := range sessions {
		docs = append(docs, session.body.Content.Docs()...)
	}
	// All are asked for at once, so that each is known below.
	if _, err := s.compactionsOf(inbound.WithSystemActor(ctx), repo, docs); err != nil {
		return err
	}
	for _, session := range sessions {
		memories := domain.AnchoredContentAccess{Open: session.view.Body.OpenEvents()}
		if err := s.withholdMemories(ctx, repo, *session.body, &memories); err != nil {
			return err
		}
		session.memories = &memories
	}
	return nil
}

// givesMemory reports whether the reader is given the event of the session a
// search found, which is open to them: a memory of the tool that tells of what
// is not open is found by no one but its uploader. It fails when that cannot
// be said.
func (s *Service) givesMemory(ctx context.Context, repo domain.ContentHash, session *anchoredSearchSession, event int) (bool, error) {
	if session.own {
		return true, nil
	}
	if session.memories == nil {
		if err := s.withheldOf(ctx, repo, []*anchoredSearchSession{session}); err != nil {
			return false, err
		}
	}
	return !session.memories.Withholds(event), nil
}

// given lists the events from first up to end without the memories the reader
// is known not to be given.
func (session *anchoredSearchSession) given(first, end int) [][2]int {
	if session.memories == nil {
		return [][2]int{{first, end}}
	}
	return domain.AnchoredContentAccess{Open: [][2]int{{first, end}}, Withheld: session.memories.Withheld}.Given().Open
}

// AnchoredToolMemory answers where the newest memory the coding tool wrote of
// a session stands in its conversation, of those the caller may read, and
// when it was written; nil when there is none.
func (s *Service) AnchoredToolMemory(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (*domain.ToolMemoryPlace, error) {
	access, body, err := s.anchoredContentAccess(ctx, repo, provider, sessionID)
	if err != nil {
		return nil, err
	}
	compactions, err := s.compactionsIn(ctx, repo, body)
	if err != nil {
		return nil, err
	}
	at, found := compactions.Newest(access.OpenTo)
	if !found {
		return nil, nil
	}
	place := &domain.ToolMemoryPlace{Event: at}
	if event, err := s.toolMemoryEvent(ctx, repo, body, at); err == nil {
		place.WrittenAt = event.Time()
	}
	return place, nil
}

// toolMemoryEvent reads the event of a memory in full. One may be longer than
// a page of a conversation shows of an event.
func (s *Service) toolMemoryEvent(ctx context.Context, repo domain.ContentHash, body domain.AnchoredSessionBody, at int) (domain.CIREvent, error) {
	doc, first, _, held := domain.AnchoredContentAccess{Parts: body.Content.Parts}.Part(at)
	if !held {
		return domain.CIREvent{}, domain.ErrNotFound
	}
	var raw strings.Builder
	for offset := 0; raw.Len() < toolMemoryBytes; offset = raw.Len() {
		page, err := s.ReadDocFragments(inbound.WithSystemActor(ctx), repo, doc, at-first, offset, 1, toolMemoryPiece)
		if err != nil {
			return domain.CIREvent{}, err
		}
		if len(page.Fragments) != 1 || page.Fragments[0].Index != at-first || page.Fragments[0].JSON == "" {
			return domain.CIREvent{}, domain.ErrIntegrity
		}
		raw.WriteString(page.Fragments[0].JSON)
		if !page.Fragments[0].Complete {
			continue
		}
		var event domain.CIREvent
		if err := json.Unmarshal([]byte(raw.String()), &event); err != nil {
			return domain.CIREvent{}, err
		}
		if !(domain.DocViewEvent{Event: event}).ToolWritten() {
			return domain.CIREvent{}, domain.ErrNotFound
		}
		return event, nil
	}
	return domain.CIREvent{}, fmt.Errorf("%w: a memory of the tool is too long to read", domain.ErrValidation)
}

// toolMemorySession is a session that made one of the commits a memory along
// a branch is read for.
type toolMemorySession struct {
	session domain.AnchoredSession
	title   string
	own     bool
	open    [][2]int
}

// toolMemorySessions lists the sessions that made the commits looked at, the
// one that made the newest first, as far as the reader may read them. A
// session another one spawned is left out: what it did is told where it was
// spawned.
func (r anchoredReader) toolMemorySessions(ctx context.Context, repo domain.ContentHash, sessions []domain.AnchoredSession, position map[string]int) ([]toolMemorySession, error) {
	type made struct{ session, newest int }
	var makers []made
	for index, session := range sessions {
		if session.Archived() || session.Body.Sub || session.Body.Content == nil {
			continue
		}
		newest := -1
		for _, segment := range session.Body.Segments {
			for _, commit := range segment.Commits {
				if at, looked := position[commit.SHA]; looked && (newest < 0 || at < newest) {
					newest = at
				}
			}
		}
		if newest >= 0 {
			makers = append(makers, made{index, newest})
		}
	}
	slices.SortStableFunc(makers, func(left, right made) int { return cmp.Compare(left.newest, right.newest) })
	var readable []toolMemorySession
	for _, maker := range makers {
		if len(readable) == toolMemorySessionsRead {
			break
		}
		session := sessions[maker.session]
		found := toolMemorySession{session: session, own: anchoredOwn(r.actor, session.Uploader)}
		view, ok, err := r.view(ctx, repo, session)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if view.Body.Title != nil {
			found.title = view.Body.Title.Text
		}
		if !found.own {
			ranges, err := r.counted(ctx, repo, session)
			if err != nil {
				return nil, err
			}
			found.open = session.Body.Content.OpenEvents(ranges)
		}
		readable = append(readable, found)
	}
	return readable, nil
}

// toolMemoriesOf reads the newest memory the tool wrote of each of the
// sessions, as another session is given it. What cannot be read in time is
// left out: a cxt waits for the answer while a session starts.
func (s *Service) toolMemoriesOf(ctx context.Context, repo domain.ContentHash, sessions []toolMemorySession, standsAt map[string]string) []domain.ToolMemory {
	if len(sessions) == 0 {
		return nil
	}
	ctx, done := context.WithTimeout(outbound.WithDocReadOnly(ctx), toolMemoryWait)
	defer done()
	var memories []domain.ToolMemory
	for _, one := range sessions {
		if len(memories) == domain.ToolMemoriesLimit {
			break
		}
		body := one.session.Body
		// One session after another: what was found of it is kept in mind, also
		// when the time is over before the next.
		compactions, err := s.compactionsIn(ctx, repo, body)
		if err != nil {
			log.Printf("session memories: repository %s: where the coding tool wrote them is not known: %v", repo, err)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		end := body.Content.Events
		if !one.own {
			end = compactions.OpenTo(one.open)
		}
		at, found := compactions.Newest(end)
		if !found {
			continue
		}
		event, err := s.toolMemoryEvent(ctx, repo, body, at)
		if err != nil {
			continue
		}
		memory := domain.ToolMemory{ToolMemoryPlace: domain.ToolMemoryPlace{Event: at, WrittenAt: event.Time()},
			Provider: one.session.Provider, SessionID: one.session.SessionID, Title: one.title, AfterCommit: body.CommitBefore(at, standsAt)}
		if !one.own {
			memory.Uploader = one.session.Uploader
		}
		if memory.Tells(event.Blocks) {
			memories = append(memories, memory)
		}
	}
	return memories
}
