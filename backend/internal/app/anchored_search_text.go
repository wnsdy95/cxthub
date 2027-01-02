package app

import (
	"container/list"
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// conversationTextBytes bounds what the block texts kept take together,
	// and conversationSearchBytes what one search keeps of them: two large
	// repositories are searched in turn without dropping each other's.
	conversationTextBytes   = 40 << 20
	conversationSearchBytes = 20 << 20
	// conversationBlocksAtOnce is how many blocks one statement reads.
	conversationBlocksAtOnce = 16
	// conversationBlocksPerSearch is how many blocks that are not kept a
	// search reads itself, and conversationReadFirst how much text it goes
	// through, before it asks the text index for the rest: the newest
	// conversations are likely to answer it, and a new one is read here.
	conversationBlocksPerSearch = 16
	// conversationNewestRead is how many blocks of the newest conversations
	// are read before a first search is asked.
	conversationNewestRead = 32
	// conversationMatchesPlaced bounds the matching blocks whose documents
	// are looked up: that goes through every version of the conversations a
	// block belongs to. When more match, the newest documents hold some, and
	// are listed instead.
	conversationMatchesPlaced = 256
	conversationReadFirst     = 2 << 20
	// conversationReadAhead is how far past the block it needs a statement
	// looks for others that are not kept.
	conversationReadAhead = 64
	// conversationWarmLimit is how long the blocks after those are read for
	// the searches to come.
	conversationWarmLimit = time.Minute
	// searchPreparationWait is how long after a preparation began searches
	// still wait for it. It takes a second or two on a small server; one that
	// takes longer may hang, and then a search reads for itself.
	searchPreparationWait = 5 * time.Second
	// conversationListLimit is how long the documents not listed yet are
	// listed after a search.
	conversationListLimit = 5 * time.Minute
	// conversationMarksKept bounds the events whose speaker and time are kept.
	conversationMarksKept = 20000
	// conversationMarkReads is how many documents one search opens at once to
	// learn who spoke and when.
	conversationMarkReads = 4
)

// conversationText is the texts of one block one after another, in lower
// case: text i belongs to the event at ordinals[i] and ends at ends[i]. It is
// never changed once it is made.
type conversationText struct {
	hash     string
	text     string
	ordinals []int32
	ends     []int32
}

func newConversationText(block domain.ConversationBlockText) *conversationText {
	made := &conversationText{hash: block.Hash, ordinals: make([]int32, len(block.Events)), ends: make([]int32, len(block.Events))}
	size := 0
	for _, event := range block.Events {
		size += len(event.Text)
	}
	var text strings.Builder
	text.Grow(size)
	for index, event := range block.Events {
		text.WriteString(event.Text)
		made.ordinals[index], made.ends[index] = int32(event.Ordinal), int32(text.Len())
	}
	made.text = text.String()
	return made
}

func (t *conversationText) size() int { return 256 + len(t.text) + 8*len(t.ends) }

// matches lists the events of the block that hold the query, in their order.
func (t *conversationText) matches(query string) []int {
	var found []int
	for from := 0; from < len(t.text); {
		at := strings.Index(t.text[from:], query)
		if at < 0 {
			break
		}
		at += from
		event := sort.Search(len(t.ends), func(index int) bool { return int(t.ends[index]) > at })
		if end := int(t.ends[event]); at+len(query) <= end {
			found = append(found, int(t.ordinals[event]))
			from = end
		} else {
			// The end of one text and the beginning of the next.
			from = at + 1
		}
	}
	return found
}

// conversationTexts keeps the texts of the blocks searched last. A block's
// hash names its content, so what is kept never goes out of date; whether a
// repository holds a block is asked of the repository. The zero value is
// ready for use.
type conversationTexts struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	recent  list.List // of *conversationText, the one of most use first
	size    int
}

func (c *conversationTexts) get(block string) *conversationText {
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, kept := c.entries[block]; kept {
		return element.Value.(*conversationText)
	}
	return nil
}

// keep puts the blocks a search went through, newest conversation first,
// before all others: what does not fit then is what other searches used
// before, and after that the oldest conversations of this one. A search that
// goes through more than fits so never drops the newest.
func (c *conversationTexts) keep(used []*conversationText) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*list.Element{}
	}
	for index := len(used) - 1; index >= 0; index-- {
		if element, kept := c.entries[used[index].hash]; kept {
			c.recent.MoveToFront(element)
			continue
		}
		c.entries[used[index].hash] = c.recent.PushFront(used[index])
		c.size += used[index].size()
	}
	for c.size > conversationTextBytes {
		dropped := c.recent.Remove(c.recent.Back()).(*conversationText)
		delete(c.entries, dropped.hash)
		c.size -= dropped.size()
	}
}

// conversationMarks keeps the marks of the events found last, by the hash of
// the event. The zero value is ready for use.
type conversationMarks struct {
	mu      sync.Mutex
	entries map[domain.ContentHash]domain.ConversationMark
}

func (c *conversationMarks) get(event domain.ContentHash) (domain.ConversationMark, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	mark, kept := c.entries[event]
	return mark, kept
}

func (c *conversationMarks) put(event domain.ContentHash, mark domain.ConversationMark) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= conversationMarksKept {
		c.entries = map[domain.ContentHash]domain.ConversationMark{}
	}
	c.entries[event] = mark
}

// conversationSearch finds one query in conversations that are read from the
// newest to the oldest. The texts kept are searched in memory; of the others,
// the first few are read, and the text index answers for the rest.
type conversationSearch struct {
	service *Service
	store   outbound.ConversationTextStore
	query   string
	// ahead lists the blocks of the conversations in the order they are
	// searched, so that those not kept are read several at a time.
	ahead []string
	next  int
	texts map[string]*conversationText
	used  []*conversationText
	bytes int
	reads int
	// gone holds the blocks that were asked for and are not stored any more.
	gone map[string]struct{}
	// indexed holds the answer of the text index once it was asked, and
	// broad says that the query matches too much for it.
	indexed map[string][]int
	broad   bool
	// reading and matching are how long the store took for the texts and for
	// the index.
	reading, matching time.Duration
}

// matches lists the events of a block that hold the query.
func (c *conversationSearch) matches(ctx context.Context, block string) ([]int, error) {
	for c.next < len(c.ahead) && c.ahead[c.next] != block {
		c.next++
	}
	if c.indexed != nil {
		return c.indexed[block], nil
	}
	text := c.kept(block)
	if _, gone := c.gone[block]; gone {
		// The document was indexed again since its blocks were listed.
		return nil, domain.ErrNotFound
	}
	if text == nil && (c.reads >= conversationBlocksPerSearch || c.bytes >= conversationReadFirst) {
		if err := c.ask(ctx); err != nil {
			return nil, err
		}
		if c.indexed != nil {
			return c.indexed[block], nil
		}
	}
	if text == nil {
		if err := c.read(ctx); err != nil {
			return nil, err
		}
		if text = c.texts[block]; text == nil {
			return nil, domain.ErrNotFound
		}
	}
	return text.matches(c.query), nil
}

// ask has the text index answer for every block, unless it did already or the
// query matches too much for it.
func (c *conversationSearch) ask(ctx context.Context) error {
	if c.indexed != nil || c.broad {
		return nil
	}
	began := time.Now()
	found, err := c.store.MatchConversationBlocks(ctx, c.query)
	c.matching = time.Since(began)
	if errors.Is(err, domain.ErrSearchTooBroad) {
		c.broad = true
		return nil
	}
	if err != nil {
		return err
	}
	c.indexed = map[string][]int{}
	for _, match := range found {
		c.indexed[match.Block] = append(c.indexed[match.Block], match.Ordinal)
	}
	for _, ordinals := range c.indexed {
		sort.Ints(ordinals)
	}
	return nil
}

// ready reports whether the block is searched without asking the store.
func (c *conversationSearch) ready(block string) bool {
	return c.indexed != nil || c.kept(block) != nil
}

func (c *conversationSearch) kept(block string) *conversationText {
	if text := c.texts[block]; text != nil {
		return text
	}
	text := c.service.searchTexts.get(block)
	if text != nil {
		c.hold(text)
	}
	return text
}

func (c *conversationSearch) hold(text *conversationText) {
	if c.texts == nil {
		c.texts = map[string]*conversationText{}
	}
	c.texts[text.hash] = text
	if c.bytes < conversationSearchBytes {
		c.used = append(c.used, text)
		c.bytes += text.size()
	}
}

// read reads the next blocks that are not kept, from the one asked for on.
func (c *conversationSearch) read(ctx context.Context) error {
	var missing []string
	asked := map[string]struct{}{}
	for _, block := range c.ahead[c.next:min(len(c.ahead), c.next+conversationReadAhead)] {
		if len(missing) == conversationBlocksAtOnce {
			break
		}
		if _, twice := asked[block]; twice || c.texts[block] != nil || c.service.searchTexts.get(block) != nil {
			continue
		}
		asked[block] = struct{}{}
		missing = append(missing, block)
	}
	if c.bytes >= conversationSearchBytes {
		// Past what a search keeps, only the blocks read last are held.
		clear(c.texts)
	}
	c.reads += len(missing)
	began := time.Now()
	read, err := c.store.ReadConversationBlocks(ctx, missing)
	c.reading += time.Since(began)
	if err != nil {
		return err
	}
	made := make(map[string]*conversationText, len(read))
	for _, block := range read {
		made[block.Hash] = newConversationText(block)
	}
	// Held in the order of the conversations, not of the answer.
	for _, block := range missing {
		if text := made[block]; text != nil {
			c.hold(text)
			continue
		}
		if c.gone == nil {
			c.gone = map[string]struct{}{}
		}
		c.gone[block] = struct{}{}
	}
	return nil
}

// finish keeps what the search went through for the next one, and has the
// conversations after it read as well when there is room for them.
func (c *conversationSearch) finish() {
	c.service.searchTexts.keep(c.used)
	if c.reads > 0 && c.bytes < conversationSearchBytes {
		c.service.warmConversations(c.store, c.ahead)
	}
}

// warmConversations reads the blocks not kept yet, the newest conversations
// first and as many as fit, so that the next search finds them in memory. One
// runs at a time.
func (s *Service) warmConversations(store outbound.ConversationTextStore, blocks []string) {
	if !s.searchWarming.TryLock() {
		return
	}
	go func() {
		defer s.searchWarming.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), conversationWarmLimit)
		defer cancel()
		s.readConversations(ctx, store, blocks)
	}()
}

// readConversations reads blocks and keeps them. It takes a fifth of the time
// for itself, so that it does not hold up what people wait for.
func (s *Service) readConversations(ctx context.Context, store outbound.ConversationTextStore, blocks []string) {
	search := &conversationSearch{service: s, store: store, ahead: blocks}
	defer func() { s.searchTexts.keep(search.used) }()
	for ; search.next < len(blocks) && search.bytes < conversationSearchBytes; search.next++ {
		if search.kept(blocks[search.next]) != nil {
			continue
		}
		began := time.Now()
		if err := search.read(ctx); err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Since(began)):
		}
	}
}

// searchPreparation is one run of prepareAnchoredSearch. done is closed when
// all is read that a search would read before it looks for anything.
type searchPreparation struct {
	repo  domain.ContentHash
	began time.Time
	done  chan struct{}
}

// prepareAnchoredSearch reads what the first search of a repository needs
// before one is asked: the reports, the packs, what the hosting provider holds,
// where the texts are, and the newest of them. The list of the sessions asks
// for it when nothing was kept of the repository. One runs at a time; nothing
// is done when another does.
func (s *Service) prepareAnchoredSearch(repo domain.ContentHash) {
	if !s.searchWarming.TryLock() {
		return
	}
	preparation := &searchPreparation{repo: repo, began: time.Now(), done: make(chan struct{})}
	s.searchPreparing.Store(preparation)
	go func() {
		defer s.searchWarming.Unlock()
		ctx, cancel := context.WithTimeout(inbound.WithSystemActor(context.Background()), conversationWarmLimit)
		defer cancel()
		store, directory, err := s.readForSearches(ctx, repo)
		if err == nil {
			s.searchPrepared.Store(repo, true)
		}
		close(preparation.done)
		if err != nil {
			log.Printf("session search: repository %s is not prepared, the next call tries again: %v", repo, err)
			return
		}
		if directory == nil {
			return
		}
		s.readConversations(ctx, store, directory.newestBlocks(conversationNewestRead))
		s.listConversations(store, repo)
	}()
}

// readForSearches answers no directory when this server keeps none.
func (s *Service) readForSearches(ctx context.Context, repo domain.ContentHash) (outbound.AnchoredSearchStore, *anchoredSearchDirectory, error) {
	store, err := s.anchoredSearchStore(ctx)
	if err != nil || store == nil {
		return nil, nil, err
	}
	directory, err := repositoryRead(ctx, s, func(bound context.Context) (*anchoredSearchDirectory, error) {
		if _, _, err := s.readSearchedRemote(bound, repo); err != nil {
			return nil, err
		}
		return s.anchoredSearchReports(bound, repo, &anchoredSearchTimes{})
	})
	return store, directory, err
}

// awaitPreparation waits while what a search of the repository needs is being
// read for it: the search would read the same once more, and both take longer.
// It answers how long that was.
func (s *Service) awaitPreparation(ctx context.Context, repo domain.ContentHash) time.Duration {
	preparation := s.searchPreparing.Load()
	if preparation == nil || preparation.repo != repo {
		return 0
	}
	began := time.Now()
	enough := time.NewTimer(preparation.began.Add(searchPreparationWait).Sub(began))
	defer enough.Stop()
	select {
	case <-preparation.done:
	case <-enough.C:
	case <-ctx.Done():
	}
	return time.Since(began)
}

// listConversations finds out where the texts of the conversations are that
// the directory kept of the repository does not list yet, the newest first,
// so that the searches to come look in all of them. It takes half of the time
// for itself, and one runs at a time.
func (s *Service) listConversations(store outbound.ConversationTextStore, repo domain.ContentHash) {
	if directory := s.searchDirectories.get(repo); directory == nil || len(directory.unlisted) == 0 || !s.searchListing.TryLock() {
		return
	}
	go func() {
		defer s.searchListing.Unlock()
		ctx, cancel := context.WithTimeout(inbound.WithSystemActor(context.Background()), conversationListLimit)
		defer cancel()
		for {
			directory := s.searchDirectories.get(repo)
			if directory == nil {
				return
			}
			docs := directory.nextUnlisted(s.docsListed())
			if len(docs) == 0 {
				return
			}
			began := time.Now()
			listed, err := store.ListConversationBlocks(ctx, repo, docs)
			if err != nil {
				return
			}
			s.searchDirectories.listed(repo, docs, listed)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Since(began)):
			}
		}
	}()
}
