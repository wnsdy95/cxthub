package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// searchPackBytes bounds what the packs of one repository take in
	// memory. A repository with more is searched without them.
	searchPackBytes = 32 << 20
	// searchPackGroupsAtOnce is how many groups of lists one statement reads
	// for the packs of older conversations as well, so that a word few events
	// have is looked up once. A pack that needs more is read alone, and whole
	// when that is a quarter of it.
	searchPackGroupsAtOnce = 128
	// searchPackTextsMost is how many events one statement looks at the text
	// of, and searchPackTextsOfSession how many of them are of one
	// conversation at most: it gives only a few hits.
	searchPackTextsMost      = 192
	searchPackTextsOfSession = 24
)

// errSearchPacks says that packs cannot answer a search: they were replaced
// since they were listed, or do not hold what they should.
var errSearchPacks = errors.New("the search packs cannot be used")

// searchPack is a pack kept in memory. pack is nil when it could not be read
// as one.
type searchPack struct {
	id   int64
	pack *domain.ConversationPack
}

// searchPackSet is the packs of a repository. It is never changed once it is
// made. A nil set holds nothing.
type searchPackSet struct {
	packs []searchPack
	docs  map[domain.ContentHash]searchPackDoc
	size  int
}

// searchPackDoc is a document by its pack, a place in the set.
type searchPackDoc struct {
	pack int
	doc  domain.PackedConversation
}

// searchPackPlace is an event by its pack, and its place in that.
type searchPackPlace struct{ pack, event int }

func (s *searchPackSet) holds(doc domain.ContentHash) bool {
	if s == nil {
		return false
	}
	_, held := s.docs[doc]
	return held
}

func (s *searchPackSet) bytes() int {
	if s == nil {
		return 0
	}
	return s.size
}

// searchPackStore is the store that keeps packs, or nil when the store keeps
// none, or its account may not read them. The account is asked once
// (anchoredSearchStore).
func (s *Service) searchPackStore(ctx context.Context) (outbound.SearchPackStore, error) {
	store, ok := s.meta.(outbound.SearchPackStore)
	if !ok || s.searchUnpacked.Load() {
		return nil, nil
	}
	if !s.searchPacked.Load() {
		readable, err := store.SearchPacksReadable(ctx)
		if err != nil {
			return nil, err
		}
		if !readable {
			if !s.searchUnpacked.Swap(true) {
				log.Print("session search: this server's database account may not read the search packs or may not execute pg_control_system(); searches take longer until schemas/db/runtime_rights/0210.sql is run, or that right given, and the server started again")
			}
			return nil, nil
		}
		s.searchPacked.Store(true)
	}
	return store, nil
}

// searchPacks answers the packs of the repository, or nil when it has none.
// What does not change is taken from the set before: a search of a repository
// whose packs are the same reads their numbers.
func (s *Service) searchPacks(ctx context.Context, repo domain.ContentHash, before *searchPackSet) (*searchPackSet, error) {
	store, err := s.searchPackStore(ctx)
	if err != nil || store == nil {
		return nil, err
	}
	listed, err := store.ListSearchPacks(ctx, repo)
	if err != nil {
		return nil, err
	}
	size := 0
	for _, pack := range listed {
		size += pack.Size
	}
	if len(listed) == 0 || size > searchPackBytes {
		return nil, nil
	}
	return readSearchPacks(ctx, store, repo, listed, before)
}

// readSearchPacks answers the packs listed, those of the set before as they
// are there. A pack that is not stored any more is not in the answer.
func readSearchPacks(ctx context.Context, store outbound.SearchPackStore, repo domain.ContentHash, listed []domain.SearchPack, before *searchPackSet) (*searchPackSet, error) {
	kept := map[int64]*domain.ConversationPack{}
	if before != nil {
		if slices.EqualFunc(before.packs, listed, func(pack searchPack, named domain.SearchPack) bool { return pack.id == named.ID }) {
			return before, nil
		}
		for _, pack := range before.packs {
			kept[pack.id] = pack.pack
		}
	}
	var missing []int64
	for _, pack := range listed {
		if _, known := kept[pack.ID]; !known {
			missing = append(missing, pack.ID)
		}
	}
	read, err := store.ReadSearchPacks(ctx, repo, missing)
	if err != nil {
		return nil, err
	}
	for _, stored := range read {
		pack, err := domain.OpenConversationPack(stored.Docs, stored.Words, stored.Starts, stored.First)
		if err != nil {
			log.Printf("session search: pack %d of repository %s is left out: %v", stored.ID, repo, err)
		}
		kept[stored.ID] = pack
	}
	set := &searchPackSet{docs: map[domain.ContentHash]searchPackDoc{}}
	for _, named := range listed {
		pack, known := kept[named.ID]
		if !known {
			continue
		}
		if pack != nil {
			for _, doc := range pack.Docs {
				set.docs[doc.Doc] = searchPackDoc{pack: len(set.packs), doc: doc}
			}
			set.size += pack.Size()
		}
		set.packs = append(set.packs, searchPack{named.ID, pack})
	}
	return set, nil
}

// packedSearch finds one query in the packs of a repository. A nil one finds
// nothing.
type packedSearch struct {
	store outbound.SearchPackStore
	page  *anchoredTextPage
	set   *searchPackSet
	words domain.ConversationWordQuery
	// needles holds, for each pack, the words the query needs, and wanted
	// the groups their lists are in. order is the packs that have any, as the
	// search comes to them. matched holds the events with those words once
	// they were read.
	needles [][][]int
	wanted  [][]int
	order   []int
	matched map[int]domain.ConversationEvents
	// texts says of events with those words whether they hold the query, as
	// far as that was asked, in how many statements, and how many hold it.
	texts            map[domain.ConversationEventPlace]bool
	asked, confirmed int
	// reading and confirming are how long the store took for the lists and
	// for the texts, and groups how many groups of lists were read.
	reading, confirming time.Duration
	groups              int
}

func newPackedSearch(store outbound.SearchPackStore, page *anchoredTextPage, words domain.ConversationWordQuery) *packedSearch {
	set := page.found.packs
	search := &packedSearch{store: store, page: page, set: set, words: words, needles: make([][][]int, len(set.packs)), wanted: make([][]int, len(set.packs)),
		matched: map[int]domain.ConversationEvents{}, texts: map[domain.ConversationEventPlace]bool{}}
	for _, session := range page.found.sessions {
		for _, part := range session.parts {
			place, held := set.docs[part.Doc]
			if !held || slices.Contains(search.order, place.pack) {
				continue
			}
			if _, looked := search.matched[place.pack]; looked {
				continue
			}
			needles, some := words.Words(set.packs[place.pack].pack)
			if !some {
				search.matched[place.pack] = nil
				continue
			}
			search.needles[place.pack], search.wanted[place.pack] = needles, domain.WordGroups(needles)
			search.order = append(search.order, place.pack)
		}
	}
	return search
}

// place says where the document is in the packs, when one holds it.
func (c *packedSearch) place(doc domain.ContentHash) (searchPackDoc, bool) {
	if c == nil {
		return searchPackDoc{}, false
	}
	place, held := c.set.docs[doc]
	return place, held
}

// matches lists the events of a document that have the words of the query.
func (c *packedSearch) matches(ctx context.Context, place searchPackDoc) ([]int, error) {
	if _, read := c.matched[place.pack]; !read {
		if err := c.read(ctx, place.pack); err != nil {
			return nil, err
		}
	}
	return c.matched[place.pack].Of(place.doc), nil
}

// read finds the events of a pack that have the words of the query, and with
// it those of the packs the search comes to next, as long as that is little.
func (c *packedSearch) read(ctx context.Context, pack int) error {
	began := time.Now()
	defer func() { c.reading += time.Since(began) }()
	wanted := len(c.wanted[pack])
	if wanted > searchPackGroupsAtOnce && wanted > c.set.packs[pack].pack.WordGroups()/4 {
		lists, err := c.store.ReadWholeSearchPack(ctx, c.set.packs[pack].id, false)
		if err != nil {
			return err
		}
		c.groups += len(lists)
		return c.match(pack, func(group int) ([]byte, bool) {
			if group >= len(lists) {
				return nil, false
			}
			return lists[group], true
		})
	}
	packs, groups := []int{pack}, []domain.SearchPackGroup(nil)
	for _, next := range c.order {
		if _, read := c.matched[next]; read || next == pack || wanted+len(c.wanted[next]) > searchPackGroupsAtOnce {
			continue
		}
		wanted += len(c.wanted[next])
		packs = append(packs, next)
	}
	for _, next := range packs {
		for _, group := range c.wanted[next] {
			groups = append(groups, domain.SearchPackGroup{Pack: c.set.packs[next].id, Place: group})
		}
	}
	lists, err := c.store.ReadSearchPackGroups(ctx, groups)
	if err != nil {
		return err
	}
	c.groups += len(lists)
	for _, next := range packs {
		if err := c.match(next, func(group int) ([]byte, bool) {
			list, read := lists[domain.SearchPackGroup{Pack: c.set.packs[next].id, Place: group}]
			return list, read
		}); err != nil {
			return err
		}
	}
	return nil
}

func (c *packedSearch) match(pack int, lists func(group int) ([]byte, bool)) error {
	matched, err := c.set.packs[pack].match(c.needles[pack], lists)
	if err == nil {
		c.matched[pack] = matched
	}
	return err
}

// match is the events that have one of the words of each needle, by the
// groups of lists that were read.
func (p searchPack) match(needles [][]int, lists func(group int) ([]byte, bool)) (domain.ConversationEvents, error) {
	matched, err := p.pack.Match(needles, func(group int) ([]byte, error) {
		list, read := lists(group)
		if !read {
			return nil, fmt.Errorf("pack %d is not there any more", p.id)
		}
		return list, nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errSearchPacks, err)
	}
	return matched, nil
}

// holds reports whether an event that has the words of the query holds the
// query. Its text is read for that, with those of the events the search comes
// to next, unless the words tell. known is false when only the words are to
// tell and do not.
func (c *packedSearch) holds(ctx context.Context, session int, doc domain.ContentHash, event int, only bool) (holds, known bool, err error) {
	if c.words.Whole {
		return true, true, nil
	}
	place := domain.ConversationEventPlace{Doc: doc, Event: event}
	if holds, known = c.texts[place]; known || only {
		return holds, known, nil
	}
	// As many conversations as may fill the page, more of them each time,
	// and of each as many events as have given its hits so far. Before any
	// did, half of the events with the words are taken to hold the query, and
	// all where the packs know which words are next to each other.
	guess := 2
	if c.words.Joined() {
		guess = 1
	}
	sessions := (domain.AnchoredSearchKindLimit - len(c.page.hits) + domain.AnchoredSearchSessionHits - 1) / domain.AnchoredSearchSessionHits << min(c.asked, 8)
	each := min((domain.AnchoredSearchSessionHits+1)*(len(c.texts)+guess)/(c.confirmed+1), searchPackTextsOfSession)
	places := []domain.ConversationEventPlace{place}
	c.texts[place] = false
	for number := session; number < len(c.page.found.sessions) && sessions > 0 && len(places) < searchPackTextsMost; number++ {
		before := len(places)
		if places = c.ahead(&c.page.found.sessions[number], places, each); len(places) > before {
			sessions--
		}
	}
	c.asked++
	began := time.Now()
	held, err := c.store.HoldingConversationEvents(ctx, c.page.repo, c.page.query, places)
	c.confirming += time.Since(began)
	if err != nil {
		return false, false, err
	}
	for number, place := range places {
		if c.texts[place] = held[number]; held[number] {
			c.confirmed++
		}
	}
	return c.texts[place], true, nil
}

// ahead adds events of a conversation that have the words of the query and
// whose texts were not asked for, up to a number of them, unless enough of it
// are known to hold the query.
func (c *packedSearch) ahead(session *anchoredSearchSession, places []domain.ConversationEventPlace, most int) []domain.ConversationEventPlace {
	enough := domain.AnchoredSearchSessionHits
	if !c.page.truncated {
		// One more says that there is more.
		enough++
	}
	first := 0
	for _, part := range session.parts {
		begins := first
		first += part.Events
		place, packed := c.place(part.Doc)
		if !packed {
			continue
		}
		for _, event := range c.matched[place.pack].Of(place.doc) {
			if !session.holds(begins+event, begins+event+1) {
				continue
			}
			next := domain.ConversationEventPlace{Doc: part.Doc, Event: event}
			if holds, asked := c.texts[next]; asked {
				if holds {
					enough--
				}
			} else {
				places, most = append(places, next), most-1
				c.texts[next] = false
			}
			if enough == 0 || most == 0 || len(places) == searchPackTextsMost {
				return places
			}
		}
	}
	return places
}

// keepMarks reads from the packs who spoke in the hits they found and when,
// and keeps it with what was read of other messages. A hit whose pack does not
// say it is left to be read.
func (c *packedSearch) keepMarks(ctx context.Context, service *Service, hits []anchoredTextHit) {
	if c == nil {
		return
	}
	var groups []domain.SearchPackGroup
	in := map[domain.SearchPackGroup][]anchoredTextHit{}
	for _, hit := range hits {
		if hit.packed == nil {
			continue
		}
		if _, kept := service.searchMarks.get(hit.event.Hash); kept {
			continue
		}
		group := domain.SearchPackGroup{Pack: c.set.packs[hit.packed.pack].id, Marks: true, Place: hit.packed.event / domain.ConversationMarkGroup}
		if in[group] == nil {
			groups = append(groups, group)
		}
		in[group] = append(in[group], hit)
	}
	if len(groups) == 0 {
		return
	}
	read, err := c.store.ReadSearchPackGroups(ctx, groups)
	if err != nil {
		return
	}
	for group, body := range read {
		marks, err := domain.ReadConversationMarks(body)
		if err != nil {
			log.Printf("session search: pack %d: %v", group.Pack, err)
			continue
		}
		for _, hit := range in[group] {
			if at := hit.packed.event % domain.ConversationMarkGroup; at < len(marks) && !marks[at].Unread {
				service.searchMarks.put(hit.event.Hash, marks[at])
			}
		}
	}
}
