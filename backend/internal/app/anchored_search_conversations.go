package app

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredSearchTextBudget is how long one search reads conversations at
// most; past it, the answer says it is truncated.
const anchoredSearchTextBudget = 5 * time.Second

// anchoredTextHit is one event the query was found in, before what the answer
// says about it is read.
type anchoredTextHit struct {
	session *anchoredSearchSession
	doc     domain.ContentHash
	// index is the event's place in the conversation, and begins where its
	// document begins there.
	index, begins int
	block         domain.ConversationBlock
	ordinal       int
	// event is what was read of it: known at once in a document that is not
	// indexed.
	event *domain.DocEventIndex
}

// searchAnchoredConversations looks for the query in the conversations, the
// newest first, until a page of hits is found. The documents are read by the
// server for a reader whose access was already decided: a matching event is a
// hit only when it lies in a part of the view that reader is given.
func (s *Service) searchAnchoredConversations(ctx context.Context, repo domain.ContentHash, query string, found anchoredSearchFound, took *anchoredSearchTimes) ([]domain.AnchoredSearchHit, bool, error) {
	if len(found.sessions) == 0 {
		return nil, false, nil
	}
	if utf8.RuneCountInString(query) < domain.AnchoredSearchTextMin {
		// Too short to search the conversations with an index: commits,
		// branches, pull requests and notes were searched.
		return nil, true, nil
	}
	reads := inbound.WithSystemActor(ctx)
	page := anchoredTextPage{service: s, repo: repo, query: query, found: found, deadline: time.Now().Add(anchoredSearchTextBudget)}
	store, err := s.anchoredSearchStore(ctx)
	if err != nil {
		return nil, false, err
	}
	if store != nil {
		page.texts = &conversationSearch{service: s, store: store, query: query, ahead: page.blocksInOrder()}
	}
	for index := range found.sessions {
		if done, err := page.search(reads, &found.sessions[index]); err != nil {
			return nil, false, err
		} else if done {
			break
		}
	}
	if page.texts != nil {
		defer page.texts.finish()
		took.reading, took.matching, took.blocks = page.texts.reading, page.texts.matching, page.texts.reads
		began := time.Now()
		if err := page.readEvents(reads, store); err != nil {
			return nil, false, err
		}
		took.events = time.Since(began)
	}
	began := time.Now()
	hits := page.answer(reads)
	took.marks = time.Since(began)
	return hits, page.truncated, nil
}

// anchoredTextPage collects the conversation hits of one search.
type anchoredTextPage struct {
	service   *Service
	repo      domain.ContentHash
	query     string
	found     anchoredSearchFound
	texts     *conversationSearch
	deadline  time.Time
	hits      []anchoredTextHit
	truncated bool
	// opened counts the conversations read document by document, and
	// matching is the store's answer to which of them hold the query.
	opened   int
	asked    bool
	matching map[domain.ContentHash]bool
}

func (p *anchoredTextPage) full() bool { return len(p.hits) >= domain.AnchoredSearchKindLimit }

// blocksInOrder lists the blocks that hold something the reader may read, in
// the order the search goes through them.
func (p *anchoredTextPage) blocksInOrder() []string {
	var blocks []string
	for index := range p.found.sessions {
		session, first := &p.found.sessions[index], 0
		for _, part := range session.parts {
			begins := first
			first += part.Events
			listed := p.found.blocks[part.Doc]
			for number, block := range listed {
				if session.view.Body.HoldsEvents(begins+block.FirstEvent, begins+anchoredBlockEnd(listed, number, part.Events)) {
					blocks = append(blocks, block.Hash)
				}
			}
		}
	}
	return blocks
}

// anchoredBlockEnd is the place after the last event of a document's block.
func anchoredBlockEnd(blocks []domain.ConversationBlock, number, events int) int {
	if number+1 < len(blocks) {
		return blocks[number+1].FirstEvent
	}
	return events
}

// search looks in one conversation, and answers true when the page needs no
// more of them.
func (p *anchoredTextPage) search(ctx context.Context, session *anchoredSearchSession) (bool, error) {
	kept, first := 0, 0
	// add takes one matching event, and answers false when this session gives
	// no more hits.
	add := func(hit anchoredTextHit) bool {
		if _, _, open := session.view.Body.EventPart(hit.index); !open {
			return true
		}
		if kept == domain.AnchoredSearchSessionHits || p.full() {
			p.truncated = true
			return false
		}
		kept++
		p.hits = append(p.hits, hit)
		return true
	}
	// The conversation is its documents one after another: a match is
	// placed by where its document begins in the conversation.
	for _, part := range session.parts {
		begins := first
		first += part.Events
		blocks, indexed := p.found.blocks[part.Doc]
		if !indexed || p.texts == nil {
			more, err := p.searchDocument(ctx, session, part.Doc, begins, add)
			if err != nil || !more {
				return p.full() && p.truncated, err
			}
			continue
		}
		for number, block := range blocks {
			if !session.view.Body.HoldsEvents(begins+block.FirstEvent, begins+anchoredBlockEnd(blocks, number, part.Events)) {
				continue
			}
			if p.full() && !p.texts.ready(block.Hash) || time.Now().After(p.deadline) {
				// There is more to look in than is worth reading.
				p.truncated = true
				return true, nil
			}
			ordinals, err := p.texts.matches(ctx, block.Hash)
			if errors.Is(err, domain.ErrNotFound) {
				p.truncated = true
				continue
			}
			if err != nil {
				return false, err
			}
			for _, ordinal := range ordinals {
				if !add(anchoredTextHit{session: session, doc: part.Doc, index: begins + block.FirstEvent + ordinal, begins: begins, block: block, ordinal: ordinal}) {
					return p.full(), nil
				}
			}
		}
	}
	return false, nil
}

// searchDocument looks in a document whose texts are not indexed, or on a
// store that keeps no such index. It answers false when the session gives no
// more hits, or when no more documents are to be opened.
func (p *anchoredTextPage) searchDocument(ctx context.Context, session *anchoredSearchSession, doc domain.ContentHash, begins int, add func(anchoredTextHit) bool) (bool, error) {
	if !p.asked && p.texts == nil {
		// The store may say at once which documents hold the query at all. A
		// frequent word matches too much text, in every repository, for that
		// to finish in time; the documents are then searched one by one.
		matching, err := p.service.MatchingDocHashes(ctx, p.repo, p.query)
		if err != nil && !errors.Is(err, domain.ErrSearchTooBroad) {
			return false, err
		}
		p.asked = true
		if err == nil {
			p.matching = matching
		}
	}
	if p.matching != nil && !p.matching[doc] {
		return true, nil
	}
	if p.full() || p.opened == domain.AnchoredSearchSessions || time.Now().After(p.deadline) {
		p.truncated = true
		return p.texts != nil && !p.full(), nil
	}
	p.opened++
	// More events are asked for than are kept: a match in a part that is not
	// open to the reader is passed over.
	events, err := p.service.SearchDocEvents(ctx, p.repo, doc, p.query, -1, 200)
	if err != nil {
		// A conversation that cannot be read yet is left out; the next
		// search may find it.
		p.truncated = true
		return true, nil
	}
	for _, event := range events {
		if !add(anchoredTextHit{session: session, doc: doc, index: begins + event.Index, begins: begins, event: &event}) {
			return false, nil
		}
	}
	return true, nil
}

// readEvents reads the hits themselves. A document the repository does not
// hold any more is not in the answer.
func (p *anchoredTextPage) readEvents(ctx context.Context, store outbound.ConversationTextStore) error {
	var refs []domain.ConversationEventRef
	var places []int
	for place, hit := range p.hits {
		if hit.event == nil {
			refs = append(refs, domain.ConversationEventRef{Doc: hit.doc, Block: hit.block, Ordinal: hit.ordinal})
			places = append(places, place)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	events, err := store.ReadConversationEvents(ctx, p.repo, refs)
	if err != nil {
		return err
	}
	for number, event := range events {
		p.hits[places[number]].event = event
	}
	held := p.hits[:0]
	for _, hit := range p.hits {
		if hit.event == nil {
			p.truncated = true
			continue
		}
		held = append(held, hit)
	}
	p.hits = held
	return nil
}

// answer says of each hit who spoke, when, and where it is.
func (p *anchoredTextPage) answer(ctx context.Context) []domain.AnchoredSearchHit {
	marks := p.marks(ctx)
	hits := make([]domain.AnchoredSearchHit, len(p.hits))
	for number, hit := range p.hits {
		view, index := hit.session.view, hit.index
		speaker := domain.ConversationSpeaker
		if view.Provider == domain.ProviderClaude && view.Body.Sub {
			speaker = domain.SubSessionSpeaker
		}
		segmentNo, rest, _ := view.Body.EventPart(index)
		snippet, _ := domain.AnchoredSnippet(hit.event.Text, p.query)
		// A hit is dated by when its message was recorded; when that cannot
		// be read, by the end of the part it is in.
		at := marks[number].at
		if at == nil {
			at = view.Body.PartEndedAt(segmentNo, rest)
		}
		hits[number] = domain.AnchoredSearchHit{Kind: domain.AnchoredHitSegment, Title: speaker(domain.Role(hit.event.Role), marks[number].agent, marks[number].author, hit.event.Text),
			Snippet: snippet, Provider: view.Provider, SessionID: view.SessionID, SegmentNo: segmentNo, Rest: rest, Event: &index, At: at}
	}
	return hits
}

// marks reads what the events say about their speakers and when they were
// recorded. The search index keeps only the role and the text, so the
// beginning of each message that is not a system or developer message is read
// for its agent fields, with each document opened once. Where they cannot be
// read, the messages are named by role and text alone.
func (p *anchoredTextPage) marks(ctx context.Context) []conversationMark {
	marks := make([]conversationMark, len(p.hits))
	unread := map[domain.ContentHash][]int{}
	for number, hit := range p.hits {
		if role := domain.Role(hit.event.Role); role == domain.RoleSystem || role == domain.RoleDeveloper {
			continue
		}
		mark, kept := p.service.searchMarks.get(hit.event.Hash)
		if !kept {
			unread[hit.doc] = append(unread[hit.doc], number)
		}
		marks[number] = mark
	}
	places := make(chan struct{}, conversationMarkReads)
	var reading sync.WaitGroup
	for doc, numbers := range unread {
		reading.Add(1)
		places <- struct{}{}
		go func() {
			defer func() { <-places; reading.Done() }()
			sort.Ints(numbers)
			events := make([]*domain.DocEventIndex, len(numbers))
			for place, number := range numbers {
				events[place] = p.hits[number].event
			}
			indexed := p.hits[numbers[0]].block.Hash != ""
			for place, start := range p.service.conversationEventStarts(ctx, p.repo, doc, events, indexed) {
				if start == nil {
					continue
				}
				mark := conversationMark{at: domain.CIREventTime(start)}
				mark.agent, mark.author = domain.CIREventAgentMarks(start)
				marks[numbers[place]] = mark
				p.service.searchMarks.put(events[place].Hash, mark)
			}
		}()
	}
	reading.Wait()
	return marks
}

// conversationEventStarts reads the beginning of each of the events of one
// document, anchoredSpeakerPrefix bytes of it at most; one that cannot be
// read is nil. Where the index says where an event is, only the chunk that
// holds its beginning is read.
func (s *Service) conversationEventStarts(ctx context.Context, repo, doc domain.ContentHash, events []*domain.DocEventIndex, indexed bool) [][]byte {
	starts := make([][]byte, len(events))
	if !indexed {
		queries, err := s.newDocumentQueries(documentquery.LegacyCompatibility, false)
		if err != nil {
			return starts
		}
		indices := make([]int, len(events))
		for place, event := range events {
			indices[place] = event.Index
		}
		read, _ := queries.ReadDocEventStarts(ctx, repo, doc, indices, anchoredSpeakerPrefix)
		for place, event := range events {
			starts[place] = read[event.Index]
		}
		return starts
	}
	ctx = outbound.WithDocReadOnly(ctx)
	manifest, err := s.blobs.GetDocManifest(ctx, repo, doc)
	if err != nil || manifest.Format != domain.ChunkFormatV2 {
		return starts
	}
	at, body := -1, []byte(nil)
	for place, event := range events {
		start := make([]byte, 0, min(event.Length, anchoredSpeakerPrefix))
		for from, end := event.Offset, event.Offset+cap(start); from < end; from = event.Offset + len(start) {
			chunk := from / domain.ChunkTarget
			if chunk >= len(manifest.Chunks) {
				return starts
			}
			if chunk != at {
				if body, err = s.blobs.GetChunk(ctx, repo, manifest.Chunks[chunk]); err != nil || domain.HashContent(body) != manifest.Chunks[chunk] {
					return starts
				}
				at = chunk
			}
			low := from - chunk*domain.ChunkTarget
			high := min(end-chunk*domain.ChunkTarget, len(body))
			if low >= high {
				return starts
			}
			start = append(start, body[low:high]...)
		}
		starts[place] = start
	}
	return starts
}
