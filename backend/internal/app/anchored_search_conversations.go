package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sort"
	"strings"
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
	// indexed. text is its text.
	event *domain.DocEventIndex
	text  domain.SearchText
	// packed is the place of the event when a pack found it: neither block
	// nor ordinal is known then.
	packed *searchPackPlace
	// words are those of the words looked for that the event has.
	words []domain.SearchWord
}

// indexed reports whether the event was found by the read index of its
// document.
func (h *anchoredTextHit) indexed() bool { return h.block.Hash != "" || h.packed != nil }

// searchAnchoredConversations looks for the query in the conversations, the
// newest first, until a page of hits is found. The documents are read by the
// server for a reader whose access was already decided: a matching event is a
// hit only when it lies in a part of the view that reader is given.
func (s *Service) searchAnchoredConversations(ctx context.Context, repo domain.ContentHash, query string, found *anchoredSearchFound, deadline time.Time, took *anchoredSearchTimes) (hits []domain.AnchoredSearchHit, truncated bool, err error) {
	if len(found.sessions) == 0 {
		return nil, false, nil
	}
	reads := inbound.WithSystemActor(ctx)
	store, err := s.anchoredSearchStore(ctx)
	if err != nil {
		return nil, false, err
	}
	short := utf8.RuneCountInString(query) < domain.AnchoredSearchTextMin
	err = s.withSearchPacks(reads, repo, found, func() error {
		page := &anchoredTextPage{service: s, repo: repo, query: query, found: *found, short: short, deadline: deadline}
		if short && !page.shortWords(store) {
			// Commits, branches, pull requests and notes were searched.
			hits, truncated = nil, true
			return nil
		}
		var err error
		hits, truncated, err = page.collect(reads, store, took)
		return err
	})
	return hits, truncated, err
}

// withSearchPacks looks in the conversations with the packs found. When packs
// were put together since they were listed, it begins again with the ones there
// are now, and when those cannot be used either, without any.
func (s *Service) withSearchPacks(ctx context.Context, repo domain.ContentHash, found *anchoredSearchFound, search func() error) error {
	err := search()
	if errors.Is(err, errSearchPacks) {
		packs, readErr := s.searchPacks(ctx, repo, found.packs)
		if readErr != nil {
			return readErr
		}
		if packs != found.packs {
			*found = found.withPacks(packs)
			err = search()
		}
	}
	if errors.Is(err, errSearchPacks) {
		log.Printf("session search: repository %s is searched without its packs: %v", repo, err)
		*found = found.withPacks(nil)
		err = search()
	}
	return err
}

// shortWords prepares a query of two characters. Only the packs can answer it:
// no trigram index serves it, and going through every conversation for it is
// what overloaded the database.
func (page *anchoredTextPage) shortWords(store outbound.AnchoredSearchStore) bool {
	if page.found.packs == nil {
		return false
	}
	words, whole, tells := domain.NewConversationShortQuery(page.query)
	if tells {
		page.words, page.packs = whole, newPackedSearch(store.(outbound.SearchPackStore), page, words)
	}
	return tells
}

// collect goes through the conversations until the page is full, and reads
// what the answer says of the hits.
func (page *anchoredTextPage) collect(reads context.Context, store outbound.AnchoredSearchStore, took *anchoredSearchTimes) ([]domain.AnchoredSearchHit, bool, error) {
	s := page.service
	if page.found.packs != nil && !page.short {
		words, tells := domain.NewConversationWordQuery(page.query)
		if tells {
			page.packs = newPackedSearch(store.(outbound.SearchPackStore), page, words)
		} else {
			page.found = page.found.withPacks(nil)
		}
	}
	if store != nil {
		page.texts = &conversationSearch{service: s, store: store, query: page.query, ahead: page.blocksInOrder()}
	}
	for index := range page.found.sessions {
		if done, err := page.search(reads, index); err != nil {
			return nil, false, err
		} else if done {
			break
		}
	}
	if page.texts != nil {
		defer func() {
			page.texts.finish()
			s.listConversations(store, page.repo)
		}()
		took.places += page.placing
		took.reading, took.matching, took.blocks = page.texts.reading, page.texts.matching, page.texts.reads
		began := time.Now()
		if err := page.readEvents(reads, store); err != nil {
			return nil, false, err
		}
		took.events = time.Since(began)
		if page.packs != nil {
			took.words, took.groups, took.held, took.looked = page.packs.reading, page.packs.groups, page.packs.confirming, len(page.packs.texts)
		}
	}
	began := time.Now()
	hits := page.answer(reads)
	took.marks = time.Since(began)
	return hits, page.truncated, nil
}

// anchoredTextPage collects the conversation hits of one search.
type anchoredTextPage struct {
	service *Service
	repo    domain.ContentHash
	query   string
	// words are what is looked for in place of the query, when it is not
	// looked for as it is: a hit has as many of them as need says at least.
	// each says that the hits tell which.
	words []domain.SearchWord
	need  int
	each  bool
	// short says that the query is looked for in the packs alone.
	short bool
	found anchoredSearchFound
	// packs finds the query in the documents the packs hold, and texts in
	// the others.
	packs     *packedSearch
	texts     *conversationSearch
	deadline  time.Time
	hits      []anchoredTextHit
	truncated bool
	// opened counts the conversations read document by document, and
	// matching is the store's answer to which of them hold the query.
	opened   int
	asked    bool
	matching map[domain.ContentHash]bool
	// placed says, for the documents the directory does not list yet, where
	// the blocks are that hold the query. It is nil until it was asked for,
	// and stays nil when byPage: too many match, and the documents are listed
	// instead, a page at a time (paged). placing is how long that took.
	placed  map[domain.ContentHash][]domain.ConversationBlock
	byPage  bool
	paged   map[domain.ContentHash][]domain.ConversationBlock
	placing time.Duration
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
			blocks = append(blocks, session.open(begins, part.Events, p.found.blocks[part.Doc])...)
		}
	}
	return blocks
}

// open lists those of a document's blocks that hold something the reader may
// read.
func (session *anchoredSearchSession) open(begins, events int, listed []domain.ConversationBlock) []string {
	var blocks []string
	for number, block := range listed {
		if session.holds(begins+block.FirstEvent, begins+anchoredBlockEnd(listed, number, events)) {
			blocks = append(blocks, block.Hash)
		}
	}
	return blocks
}

// older says where the texts of a document are that the directory does not
// list yet. What the text index finds is looked up the other way round, from
// the blocks that match to the documents that hold them, and whole is false:
// the blocks that do not match are not named. When too many match, whole
// documents are listed, a page at a time from this one on; one that is not
// indexed is then not in the answer.
func (p *anchoredTextPage) older(ctx context.Context, doc domain.ContentHash) (blocks []domain.ConversationBlock, indexed, whole bool, err error) {
	if err := p.texts.ask(ctx); err != nil {
		return nil, false, false, err
	}
	began := time.Now()
	defer func() { p.placing += time.Since(began) }()
	if p.placed == nil && !p.byPage {
		p.byPage = p.texts.indexed == nil || len(p.texts.indexed) > conversationMatchesPlaced
		if !p.byPage {
			p.placed, err = p.texts.store.FindConversationBlocks(ctx, slices.Collect(maps.Keys(p.found.unlisted)), slices.Collect(maps.Keys(p.texts.indexed)))
			if p.byPage = errors.Is(err, domain.ErrSearchTooBroad); err != nil && !p.byPage {
				return nil, false, false, err
			}
		}
		if p.byPage {
			p.placed, p.paged = nil, map[domain.ContentHash][]domain.ConversationBlock{}
		}
	}
	if !p.byPage {
		blocks = p.placed[doc]
		if _, indexed := p.found.unpacked[doc]; len(blocks) == 0 && !indexed {
			// It holds no match, or it is not indexed.
			p.truncated = true
		}
		return blocks, true, false, nil
	}
	if _, listed := p.paged[doc]; !listed {
		if err := p.listOlder(ctx, doc); err != nil {
			return nil, false, false, err
		}
	}
	blocks = p.paged[doc]
	return blocks, blocks != nil, true, nil
}

// listOlder lists a page of the documents the directory does not list yet,
// from the given one on.
func (p *anchoredTextPage) listOlder(ctx context.Context, from domain.ContentHash) error {
	type place struct {
		session        *anchoredSearchSession
		doc            domain.ContentHash
		begins, events int
	}
	var places []place
	var docs []domain.ContentHash
	most := p.service.docsListed()
	for index := 0; index < len(p.found.sessions) && len(docs) < most; index++ {
		session, first := &p.found.sessions[index], 0
		for _, part := range session.parts {
			begins := first
			first += part.Events
			_, unlisted := p.found.unlisted[part.Doc]
			_, before := p.paged[part.Doc]
			if !unlisted || before || (len(docs) == 0 && part.Doc != from) {
				continue
			}
			if !slices.Contains(docs, part.Doc) {
				if len(docs) == most {
					break
				}
				docs = append(docs, part.Doc)
			}
			places = append(places, place{session, part.Doc, begins, part.Events})
		}
	}
	listed, err := p.texts.store.ListConversationBlocks(ctx, p.repo, docs)
	if err != nil {
		return err
	}
	for _, doc := range docs {
		p.paged[doc] = listed[doc]
	}
	var blocks []string
	for _, place := range places {
		blocks = append(blocks, place.session.open(place.begins, place.events, listed[place.doc])...)
	}
	p.texts.ahead = slices.Insert(p.texts.ahead, min(p.texts.next, len(p.texts.ahead)), blocks...)
	return nil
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
func (p *anchoredTextPage) search(ctx context.Context, number int) (bool, error) {
	session := &p.found.sessions[number]
	kept, first := 0, 0
	// add takes one matching event, and answers false when this session gives
	// no more hits.
	add := func(hit anchoredTextHit) bool {
		if !session.holds(hit.index, hit.index+1) {
			return true
		}
		if gives, err := p.service.givesMemory(ctx, p.repo, session, hit.index); err != nil {
			// What the session gives is not known now; the next search may
			// say it.
			p.truncated = true
			return false
		} else if !gives {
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
		if place, packed := p.packs.place(part.Doc); packed {
			events, err := p.packs.matches(ctx, place)
			if err != nil {
				return false, err
			}
			for _, event := range events {
				if kept == domain.AnchoredSearchSessionHits && p.truncated {
					// The session gives no more, and the answer says already
					// that there is more.
					return p.full(), nil
				}
				hit := anchoredTextHit{session: session, doc: part.Doc, index: begins + event, begins: begins, packed: &searchPackPlace{pack: place.pack, event: place.doc.First + event}}
				if !session.holds(hit.index, hit.index+1) {
					continue
				}
				holds, known, err := p.packs.holds(ctx, number, part.Doc, event, p.full() || time.Now().After(p.deadline))
				if err != nil {
					return false, err
				}
				if !known {
					// There is more to look in than is worth reading.
					p.truncated = true
					return true, nil
				}
				if holds && !add(hit) {
					return p.full(), nil
				}
			}
			continue
		}
		if p.short {
			p.truncated = p.truncated || session.holds(begins, begins+part.Events)
			continue
		}
		blocks, indexed := p.found.blocks[part.Doc]
		whole := true
		if _, unlisted := p.found.unlisted[part.Doc]; unlisted && p.texts != nil {
			if p.full() && p.placed == nil || time.Now().After(p.deadline) {
				p.truncated = true
				return true, nil
			}
			var err error
			if blocks, indexed, whole, err = p.older(ctx, part.Doc); err != nil {
				return false, err
			}
		}
		if !indexed || p.texts == nil {
			more, err := p.searchDocument(ctx, session, part.Doc, begins, add)
			if err != nil || !more {
				return p.full() && p.truncated, err
			}
			continue
		}
		for number, block := range blocks {
			if whole && !session.holds(begins+block.FirstEvent, begins+anchoredBlockEnd(blocks, number, part.Events)) {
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
		if !add(anchoredTextHit{session: session, doc: doc, index: begins + event.Index, begins: begins, event: &event, text: domain.NewSearchText(event.Text)}) {
			return false, nil
		}
	}
	return true, nil
}

// readEvents reads the hits themselves. A document the repository does not
// hold any more is not in the answer.
func (p *anchoredTextPage) readEvents(ctx context.Context, store outbound.ConversationTextStore) error {
	var refs []domain.ConversationEventRef
	var packed []domain.ConversationEventPlace
	var places, packedPlaces []int
	for place, hit := range p.hits {
		switch {
		case hit.packed != nil:
			packed = append(packed, domain.ConversationEventPlace{Doc: hit.doc, Event: hit.index - hit.begins})
			packedPlaces = append(packedPlaces, place)
		case hit.event == nil:
			refs = append(refs, domain.ConversationEventRef{Doc: hit.doc, Block: hit.block, Ordinal: hit.ordinal})
			places = append(places, place)
		}
	}
	read := func(places []int, events []*domain.DocEventIndex) {
		for number, event := range events {
			if event != nil {
				hit := &p.hits[places[number]]
				hit.event, hit.text = event, domain.NewSearchText(event.Text)
			}
		}
	}
	if len(refs) > 0 {
		events, err := store.ReadConversationEvents(ctx, p.repo, refs)
		if err != nil {
			return err
		}
		read(places, events)
	}
	if len(packed) > 0 {
		events, err := p.service.searchEventsAt(ctx, p.packs.store, p.repo, packed)
		if err != nil {
			return err
		}
		read(packedPlaces, events)
	}
	held := p.hits[:0]
	for _, hit := range p.hits {
		if hit.event == nil {
			p.truncated = true
			continue
		}
		if len(p.words) > 0 {
			// A pack names more messages than have a run of characters written
			// without spaces.
			if hit.words = heldWords(p.words, hit.text.Lower()); len(hit.words) < p.need || len(hit.words) == 0 {
				p.truncated = true
				continue
			}
		} else if hit.packed != nil && !strings.Contains(hit.text.Lower(), p.query) {
			return fmt.Errorf("%w: an event does not hold the words a pack says it does", errSearchPacks)
		}
		held = append(held, hit)
	}
	p.hits = held
	return nil
}

// heldWords lists those of the words the text, in lower case, has.
func heldWords(words []domain.SearchWord, text string) []domain.SearchWord {
	var held []domain.SearchWord
	for _, word := range words {
		if word.Held(text) {
			held = append(held, word)
		}
	}
	return held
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
		var snippet string
		var words []string
		if len(p.words) > 0 {
			snippet = hit.text.WordsSnippet(hit.words)
		} else {
			snippet, _ = hit.text.Snippet(p.query)
		}
		if p.each {
			words = domain.SearchWordTexts(hit.words)
		}
		// A hit is dated by when its message was recorded; when that cannot
		// be read, by the end of the part it is in.
		at := marks[number].At
		if at == nil {
			at = view.Body.PartEndedAt(segmentNo, rest)
		}
		hits[number] = domain.AnchoredSearchHit{Kind: domain.AnchoredHitSegment, Title: speaker(domain.Role(hit.event.Role), marks[number].Agent, marks[number].Author, hit.event.Text),
			Snippet: snippet, Provider: view.Provider, SessionID: view.SessionID, SegmentNo: segmentNo, Rest: rest, Event: &index, At: at, Words: words}
	}
	return hits
}

// marks reads what the events say about their speakers and when they were
// recorded. The search index keeps only the role and the text, so the
// beginning of each message that is not a system or developer message is read
// for its agent fields, with each document opened once, unless a pack says
// what it would. Where they cannot be read, the messages are named by role and
// text alone.
func (p *anchoredTextPage) marks(ctx context.Context) []domain.ConversationMark {
	marks := make([]domain.ConversationMark, len(p.hits))
	p.packs.keepMarks(ctx, p.service, p.hits)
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
			indexed := p.hits[numbers[0]].indexed()
			for place, start := range p.service.conversationEventStarts(ctx, p.repo, doc, events, indexed) {
				if start == nil {
					continue
				}
				mark := domain.ConversationEventMark(start)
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
