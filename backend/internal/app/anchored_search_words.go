package app

import (
	"cmp"
	"context"
	"errors"
	"hash/maphash"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// searchWordGroups is how many groups of lists are read for the separate
	// words of one query (shareWordGroups). Of a word that too many others
	// begin with, only the word itself is looked for in the packs, and the
	// answer says that something was left out.
	searchWordGroups = 256
	// searchWordGroupsUnsaid is how many groups more a word is counted as at
	// most: another number for each word, each state of the packs and each
	// process. The groups hold words the reader may not read as well, so where
	// exactly a word is too frequent would tell of those.
	searchWordGroupsUnsaid = 8
	// searchWordTexts bounds the texts looked through for the words: those in
	// no pack, as far as they are in memory.
	searchWordTexts = 2 << 20
	// searchWordsRead bounds the words of the packs gone through to find words
	// of the query inside them.
	searchWordsRead = 48 << 20
)

var searchWordSeed = maphash.MakeSeed()

// searchedKinds are the words a title is read with, so that "PR #882" and
// "commit b41ba85e" find what they name.
var searchedKinds = map[string]string{
	domain.AnchoredHitPull:   "pull request pr \ud480\ub9ac\ud018\uc2a4\ud2b8",
	domain.AnchoredHitCommit: "commit \ucee4\ubc0b",
	domain.AnchoredHitBranch: "branch \ube0c\ub79c\uce58",
}

// wordSet is a set of the words of a search, by their number.
type wordSet uint32

func (s wordSet) count() int { return bits.OnesCount32(uint32(s)) }

// wordTitle is a title the words are looked for in: its texts in lower case,
// and the number of the pull request or the commit.
type wordTitle struct {
	kind      string
	low, more string
	pull      int
	sha       string
	// at is its place in the list it is from; own says that this is the list
	// of the commits only reports name. A commit has its time: they are in two
	// lists.
	at   int
	own  bool
	made time.Time
}

// wordArea is a pack, or one document that is in none: the events that have
// each of the words, and those that have as many of them as the place says and
// one more.
type wordArea struct {
	texts   []wordAreaText
	held    []domain.ConversationEvents
	counted []domain.ConversationEvents
}

// wordAreaText is a block of a document that is in no pack, by the place of
// its first event.
type wordAreaText struct {
	first int
	text  *conversationText
}

// wordRun is events that follow one another in one document and in one part of
// a session that is open to the reader.
type wordRun struct {
	// part is the place of the part among the open ones.
	part  int
	place searchPackDoc
	// begins is where the document begins in the session, and the events are
	// those of the area from first up to end.
	begins, first, end int
}

// wordSearch looks for the words of a query one by one. It opens no document
// and asks no index: what is in no pack and not in memory is left out, and the
// answer says so.
type wordSearch struct {
	service *Service
	repo    domain.ContentHash
	store   outbound.AnchoredSearchStore
	found   *anchoredSearchFound
	took    *anchoredSearchTimes
	// words are cut from the query, which is in lower case.
	words []domain.SearchWord
	query string
	// commits are those only reports name that may have one of the words, own
	// their titles, and notes the texts of the notes in lower case.
	commits []domain.AnchoredSearchHit
	own     []wordTitle
	notes   []string
	// titles holds the words each title has.
	titles []wordSet
	// areas are the packs, in their order, and after them the documents that
	// are in none. docs says where each document is, and runs what is open to
	// the reader of each session.
	areas     []*wordArea
	docs      map[domain.ContentHash]searchPackDoc
	runs      [][]wordRun
	groups    int
	truncated bool
	// inside is how many words are still looked for inside other words.
	inside int
}

// searchAnchoredWords looks for the words of a query that nothing has as one
// phrase: all of them in one message or title, then all in one segment, then
// most of them in one message or title. The first of these that finds something
// is the answer. What the reader may not read is no hit, moves no hit up, and
// does not count as a place that has a word. After the deadline nothing more is
// looked for.
func (s *Service) searchAnchoredWords(ctx context.Context, repo domain.ContentHash, raw, query string, found *anchoredSearchFound, deadline time.Time, took *anchoredSearchTimes) (domain.AnchoredSearchResult, error) {
	result := domain.AnchoredSearchResult{Hits: []domain.AnchoredSearchHit{}}
	words := domain.NewSearchWords(raw)
	if len(words) == 0 {
		return result, nil
	}
	store, err := s.anchoredSearchStore(ctx)
	if err != nil {
		return result, err
	}
	reads := inbound.WithSystemActor(ctx)
	bound, stop := context.WithDeadline(reads, deadline)
	defer stop()
	err = s.withSearchPacks(bound, repo, found, func() error {
		for {
			search := &wordSearch{service: s, repo: repo, store: store, found: found, took: took, words: append([]domain.SearchWord(nil), words...), query: query, groups: searchWordGroups}
			if err := search.look(bound); err != nil {
				return err
			}
			var err error
			// What the reader is not given is left out of the next look, so
			// each finds less than the one before.
			if result, err = search.answer(bound, reads); !errors.Is(err, errMemoryWithheld) {
				return err
			}
		}
	})
	if errors.Is(err, context.DeadlineExceeded) && reads.Err() == nil {
		return domain.AnchoredSearchResult{Hits: []domain.AnchoredSearchHit{}, Words: domain.SearchWordTexts(words), Truncated: true, Nothing: domain.AnchoredNothingInTime}, nil
	}
	return result, err
}

// errMemoryWithheld says that the words were also looked for in a memory of the
// coding tool that the reader is not given.
var errMemoryWithheld = errors.New("the words are in a memory the reader is not given")

// withoutMemories asks, of the sessions the page found something in, for the
// memories of the tool their reader is not given. It fails with
// errMemoryWithheld when the words were looked for in one.
func (w *wordSearch) withoutMemories(ctx context.Context, page *anchoredTextPage) error {
	var unknown []*anchoredSearchSession
	for _, hit := range page.hits {
		if !hit.session.own && hit.session.memories == nil && !slices.Contains(unknown, hit.session) {
			unknown = append(unknown, hit.session)
		}
	}
	if err := w.service.withheldOf(ctx, w.repo, unknown); err != nil {
		return err
	}
	for _, session := range unknown {
		if len(session.memories.Withheld) > 0 {
			return errMemoryWithheld
		}
	}
	return nil
}

// fewestWords is how many of the words have to be in one place for the last
// step to find it.
func fewestWords(all int) int {
	if all < 3 {
		return all
	}
	// Three words of five.
	return max(2, (3*all+4)/5)
}

// answer goes through the steps until one finds something. What was found when
// the time is over is the answer, and is read with the context that goes on.
func (w *wordSearch) answer(ctx, reads context.Context) (domain.AnchoredSearchResult, error) {
	result := domain.AnchoredSearchResult{Words: domain.SearchWordTexts(w.words)}
	all := len(w.words)
	for _, step := range []string{domain.AnchoredMatchMessage, domain.AnchoredMatchSegment, domain.AnchoredMatchSome} {
		most, need := all, all
		switch step {
		case domain.AnchoredMatchSegment:
			if all < 2 {
				continue
			}
			most, need = 0, 1
		case domain.AnchoredMatchSome:
			if all < 3 {
				continue
			}
			most, need = all-1, fewestWords(all)
		}
		page := &anchoredTextPage{service: w.service, repo: w.repo, found: *w.found, words: w.words, need: need, each: step != domain.AnchoredMatchMessage}
		if w.found.packs != nil {
			page.packs = &packedSearch{store: w.store.(outbound.SearchPackStore), page: page, set: w.found.packs}
		}
		var hits []domain.AnchoredSearchHit
		if step == domain.AnchoredMatchSegment {
			w.segments(ctx, page)
		} else {
			hits = w.titled(page, most)
			w.messages(ctx, page, most)
		}
		if err := w.withoutMemories(reads, page); err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil {
			if len(hits)+len(page.hits) == 0 {
				return result, err
			}
			page.truncated = true
		}
		began := time.Now()
		if err := page.readEvents(reads, w.store); err != nil {
			return result, err
		}
		w.took.events += time.Since(began)
		began = time.Now()
		hits = append(hits, page.answer(reads)...)
		w.took.marks += time.Since(began)
		w.truncated = w.truncated || page.truncated
		if len(hits) > 0 {
			result.Match, result.Hits = step, hits
			break
		}
	}
	if result.Hits == nil {
		result.Hits = []domain.AnchoredSearchHit{}
	}
	result.Truncated = w.truncated
	return result, nil
}

// wordsInside is how many words of a query are looked for inside other words:
// each time all words of the packs are gone through.
func wordsInside(packs *searchPackSet) int { return searchWordsRead / max(1, packs.bytes()) }

// look finds out where each of the words is. One that nothing open to the
// reader has is looked for once more, inside other words and by its parts, as
// long as enough of the words can be somewhere.
func (w *wordSearch) look(ctx context.Context) error {
	w.place(ctx)
	w.listCommits()
	w.notes = make([]string, len(w.found.notes))
	for index, note := range w.found.notes {
		w.notes[index] = strings.ToLower(note.Body)
	}
	held, less, err := w.lookUp(ctx, w.words, w.groups)
	if err != nil {
		return err
	}
	w.truncated = w.truncated || slices.Contains(less, true)
	for number, area := range w.areas {
		area.held = held[number]
	}
	inTitles := wordSet(0)
	w.titles = w.inTitles(w.words)
	for _, words := range w.titles {
		inTitles |= words
	}
	var missing []int
	for number := range w.words {
		if inTitles&(1<<number) == 0 && !w.open(ctx, func(area int) domain.ConversationEvents { return w.areas[area].held[number] }) {
			missing = append(missing, number)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	spare, changed := len(w.words)-fewestWords(len(w.words)), false
	// The search for the phrase looked for a query of one word inside others.
	if texts := domain.SearchWordTexts(w.words); len(texts) > 1 || texts[0] != w.query {
		w.inside = wordsInside(w.found.packs)
	}
	for index, number := range missing {
		found, err := w.lookLooser(ctx, number, w.groups/(len(missing)-index))
		if err != nil {
			return err
		}
		changed = changed || found
		// A title has the word for its kind once it has another one.
		if !found && !namesKind(w.words[number]) {
			spare--
		}
		if spare < 0 {
			break
		}
	}
	if changed {
		w.titles = w.inTitles(w.words)
	}
	return nil
}

func namesKind(word domain.SearchWord) bool {
	for _, text := range searchedKinds {
		if word.Held(text) {
			return true
		}
	}
	return false
}

// lookLooser looks for a word that is nowhere in its other ways, and changes
// it to the first that finds something.
func (w *wordSearch) lookLooser(ctx context.Context, number, groups int) (bool, error) {
	ways := w.words[number].Looser(w.inside > 0)
	if len(ways) == 0 {
		return false, nil
	}
	w.inside--
	held, less, err := w.lookUp(ctx, ways, groups)
	if err != nil {
		return false, err
	}
	inTitles := wordSet(0)
	for _, words := range w.inTitles(ways) {
		inTitles |= words
	}
	for way, word := range ways {
		w.truncated = w.truncated || less[way]
		if inTitles&(1<<way) == 0 && !w.open(ctx, func(area int) domain.ConversationEvents { return held[area][way] }) {
			continue
		}
		w.words[number] = word
		for index, area := range w.areas {
			area.held[number] = held[index][way]
		}
		return true, nil
	}
	return false, nil
}

// place finds out where the documents are that hold something the reader may
// read. The documents of a session and its open parts are both in the order of
// their events, so they are gone through together.
func (w *wordSearch) place(ctx context.Context) {
	w.docs, w.runs = map[domain.ContentHash]searchPackDoc{}, make([][]wordRun, len(w.found.sessions))
	if w.found.packs != nil {
		for range w.found.packs.packs {
			w.areas = append(w.areas, &wordArea{})
		}
	}
	left := searchWordTexts
	for index := range w.found.sessions {
		if ctx.Err() != nil {
			return
		}
		session := &w.found.sessions[index]
		open, next, first := session.view.Body.OpenParts(), 0, 0
		for _, part := range session.parts {
			begins := first
			first += part.Events
			for next < len(open) && open[next].FirstEvent+open[next].Events <= begins {
				next++
			}
			var place searchPackDoc
			placed := false
			for number := next; number < len(open) && open[number].FirstEvent < first; number++ {
				from, end := max(open[number].FirstEvent, begins), min(open[number].FirstEvent+open[number].Events, first)
				if from >= end {
					continue
				}
				if !placed {
					if place, placed = w.placed(part, &left); !placed {
						w.truncated = true
						break
					}
				}
				for _, span := range session.given(from, end) {
					w.runs[index] = append(w.runs[index], wordRun{part: number, place: place, begins: begins,
						first: place.doc.First + span[0] - begins, end: place.doc.First + min(span[1]-begins, place.doc.Events)})
				}
			}
		}
	}
}

// placed is where a document is, in a pack or by itself.
func (w *wordSearch) placed(part domain.AnchoredContentPart, left *int) (searchPackDoc, bool) {
	if place, placed := w.docs[part.Doc]; placed {
		return place, true
	}
	if w.found.packs.holds(part.Doc) {
		w.docs[part.Doc] = w.found.packs.docs[part.Doc]
		return w.docs[part.Doc], true
	}
	area := w.kept(part.Doc, left)
	if area == nil {
		return searchPackDoc{}, false
	}
	w.docs[part.Doc] = searchPackDoc{pack: len(w.areas), doc: domain.PackedConversation{Doc: part.Doc, Events: part.Events}}
	w.areas = append(w.areas, area)
	return w.docs[part.Doc], true
}

// kept is a document that is in no pack, when all its texts are in memory: the
// search for the phrase has just read the newest.
func (w *wordSearch) kept(doc domain.ContentHash, left *int) *wordArea {
	blocks := w.found.blocks[doc]
	if len(blocks) == 0 || w.store == nil {
		return nil
	}
	area, size := &wordArea{}, 0
	for _, block := range blocks {
		text := w.service.searchTexts.get(block.Hash)
		if text == nil {
			return nil
		}
		size += len(text.text)
		area.texts = append(area.texts, wordAreaText{block.FirstEvent, text})
	}
	if size > *left {
		return nil
	}
	*left -= size
	return area
}

// listCommits lists the commits only reports name, as far as the reader may
// read those, that may have one of the words.
func (w *wordSearch) listCommits() {
	ways := slices.Clone(w.words)
	for _, word := range w.words {
		ways = append(ways, word.Looser(false)...)
	}
	texts := domain.SearchWordTexts(ways)
	var reported reportedCommits
	if lists := w.found.lists; lists != nil && !lists.ask {
		reported.listed = lists.numbers
	}
	for _, report := range w.found.reports {
		view, ok := report.view(w.found.actor)
		if !ok {
			continue
		}
		// Of most reports the remote lists every commit, and their titles need
		// not be looked through.
		looked, named := false, false
		reported.add(view, func(domain.AnchoredCommit) bool {
			if !looked {
				looked, named = true, slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(report.commits, text) })
			}
			return named
		})
	}
	w.commits = reported.newest()
	w.own = make([]wordTitle, len(w.commits))
	for at, commit := range w.commits {
		w.own[at] = wordTitle{kind: domain.AnchoredHitCommit, low: strings.ToLower(commit.Title), sha: commit.Commit, at: at, own: true}
		if commit.At != nil {
			w.own[at].made = *commit.At
		}
	}
}

// eachTitle calls visit for every title the reader may read, in their order.
func (w *wordSearch) eachTitle(visit func(number int, title wordTitle)) {
	number := 0
	see := func(title wordTitle) {
		visit(number, title)
		number++
	}
	if lists := w.found.lists; lists != nil {
		for at, pull := range lists.pulls {
			see(wordTitle{kind: domain.AnchoredHitPull, low: pull.lowTitle, more: pull.lowHead, pull: pull.number, at: at})
		}
		for at, branch := range lists.branches {
			see(wordTitle{kind: domain.AnchoredHitBranch, low: branch.low, at: at})
		}
		if lists.ask {
			// There are too many commits to go through.
			w.truncated = true
		} else {
			for at, commit := range lists.commits {
				see(wordTitle{kind: domain.AnchoredHitCommit, low: commit.Lower, sha: commit.SHA, at: at, made: commit.CommittedAt})
			}
		}
	}
	for _, title := range w.own {
		see(title)
	}
	for at, note := range w.notes {
		see(wordTitle{kind: domain.AnchoredHitNote, low: note, at: at})
	}
}

// inTitles says of each title which of the words it has. What kind it is
// counts only beside a word of the title itself.
func (w *wordSearch) inTitles(words []domain.SearchWord) []wordSet {
	kinds := map[string]wordSet{}
	for kind, text := range searchedKinds {
		for number, word := range words {
			if word.Held(text) {
				kinds[kind] |= 1 << number
			}
		}
	}
	numbers := make([]int, len(words))
	for number, word := range words {
		numbers[number] = word.Number()
	}
	var titles []wordSet
	w.eachTitle(func(_ int, title wordTitle) {
		has := wordSet(0)
		for number, word := range words {
			if word.Held(title.low) || title.more != "" && word.Held(title.more) || title.pull > 0 && title.pull == numbers[number] || title.sha != "" && word.NumberBegins(title.sha) {
				has |= 1 << number
			}
		}
		if has != 0 {
			has |= kinds[title.kind]
		}
		titles = append(titles, has)
	})
	return titles
}

// lookUp finds the events that have each of the words, by area and word, from
// a number of groups of lists at most. less says of which words it did not look
// for every form.
func (w *wordSearch) lookUp(ctx context.Context, words []domain.SearchWord, most int) (held [][]domain.ConversationEvents, less []bool, err error) {
	held, less = make([][]domain.ConversationEvents, len(w.areas)), make([]bool, len(words))
	for index := range held {
		held[index] = make([]domain.ConversationEvents, len(words))
	}
	began := time.Now()
	defer func() { w.took.words += time.Since(began) }()
	if w.found.packs != nil {
		packs := w.found.packs.packs
		needles := w.needles(ctx, words, most, less)
		var groups []domain.SearchPackGroup
		for index, pack := range packs {
			var wanted [][]int
			for number := range words {
				wanted = append(wanted, needles[number][index]...)
			}
			for _, group := range domain.WordGroups(wanted) {
				groups = append(groups, domain.SearchPackGroup{Pack: pack.id, Place: group})
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		lists, err := w.store.(outbound.SearchPackStore).ReadSearchPackGroups(ctx, groups)
		if err != nil {
			return nil, nil, err
		}
		w.took.groups += len(groups)
		for index, pack := range packs {
			for number := range words {
				if len(needles[number][index]) == 0 {
					continue
				}
				if held[index][number], err = pack.match(needles[number][index], func(group int) ([]byte, bool) {
					list, read := lists[domain.SearchPackGroup{Pack: pack.id, Place: group}]
					return list, read
				}); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	for _, place := range w.docs {
		area := w.areas[place.pack]
		if area.texts == nil {
			continue
		}
		for number, word := range words {
			held[place.pack][number] = area.find(word, place.doc.Events)
		}
	}
	return held, less, ctx.Err()
}

// packedWord is a word looked for in the packs, or one of the parts of a name.
type packedWord struct {
	// ways are how it can be looked for, the one that finds most first, and
	// way is the one that is, or the number of them when it is none.
	ways []packedWay
	way  int
}

// packedWay is one way to look for a word: the needles it has in each pack, and
// how many groups of lists they count as.
type packedWay struct {
	needles [][][]int
	groups  int
}

// needles are what each of the words is looked for by, by word and pack: a
// number of groups of lists together at most. A word with too many is looked
// for by itself alone, or not at all, and less says so.
func (w *wordSearch) needles(ctx context.Context, words []domain.SearchWord, most int, less []bool) [][][][]int {
	packs := w.found.packs.packs
	looked, all, groups := make([][]*packedWord, len(words)), []*packedWord(nil), 0
	for number, word := range words {
		for _, part := range word.Parts() {
			packed := &packedWord{ways: []packedWay{packWords(packs, part, most)}}
			groups += packed.ways[0].groups
			looked[number], all = append(looked[number], packed), append(all, packed)
		}
	}
	if groups > most {
		for number, word := range words {
			for index, part := range word.Parts() {
				for _, way := range part.Fewer() {
					if ctx.Err() != nil {
						break
					}
					looked[number][index].ways = append(looked[number][index].ways, packWords(packs, way, most))
				}
			}
		}
	}
	w.groups -= shareWordGroups(all, most)
	needles := make([][][][]int, len(words))
	for number := range words {
		needles[number] = make([][][]int, len(packs))
		for _, part := range looked[number] {
			less[number] = less[number] || part.way > 0
		}
		for pack := range packs {
			for _, part := range looked[number] {
				if part.way == len(part.ways) || len(part.ways[part.way].needles[pack]) == 0 {
					// Without one of its parts nothing in the pack is the word.
					needles[number][pack] = nil
					break
				}
				needles[number][pack] = append(needles[number][pack], part.ways[part.way].needles[pack]...)
			}
		}
	}
	return needles
}

// shareWordGroups gives each of the words a way to be looked for, all together
// for a number of groups at most, and answers how many that are. First each has
// the way with the fewest, and then those with more as long as there is room,
// the words with few before the frequent ones.
func shareWordGroups(words []*packedWord, most int) int {
	ways, left := 0, most
	for _, word := range words {
		word.way, ways = len(word.ways), max(ways, len(word.ways))
	}
	for way := ways - 1; way >= 0; way-- {
		order := slices.DeleteFunc(slices.Clone(words), func(word *packedWord) bool { return way >= len(word.ways) })
		slices.SortStableFunc(order, func(a, b *packedWord) int { return cmp.Compare(a.ways[way].groups, b.ways[way].groups) })
		for _, word := range order {
			more := word.ways[way].groups
			if word.way < len(word.ways) {
				more -= word.ways[word.way].groups
			}
			if more <= left {
				word.way, left = way, left-more
			}
		}
	}
	return most - left
}

// packWords is a word looked for in one way. When its lists are in more groups
// than given, it counts as more.
func packWords(packs []searchPack, word domain.SearchWord, most int) packedWay {
	way, count := packedWay{needles: make([][][]int, len(packs))}, 0
	for index, pack := range packs {
		if pack.pack == nil {
			continue
		}
		needles, fits := pack.pack.WordsOf(word, most-count)
		if !fits {
			way.groups = most + 1
			return way
		}
		way.needles[index] = needles
		count += len(domain.WordGroups(needles))
	}
	if pairs := word.Pairs(); pairs > 0 {
		// As many whether the packs have them or not.
		way.groups = min(pairs*len(packs), most)
	} else {
		way.groups = count + unsaidWordGroups(packs, word)
	}
	return way
}

// unsaidWordGroups is how many groups more than it has a word is counted as.
func unsaidWordGroups(packs []searchPack, word domain.SearchWord) int {
	var hash maphash.Hash
	hash.SetSeed(searchWordSeed)
	maphash.WriteComparable(&hash, domain.SearchWordTexts([]domain.SearchWord{word})[0])
	for _, pack := range packs {
		maphash.WriteComparable(&hash, pack.id)
	}
	return int(hash.Sum64() % searchWordGroupsUnsaid)
}

// find is the events of a document that is in no pack that have the word.
func (a *wordArea) find(word domain.SearchWord, events int) domain.ConversationEvents {
	found := make(domain.ConversationEvents, (events+63)/64)
	texts := domain.SearchWordTexts([]domain.SearchWord{word})
	for _, block := range a.texts {
		if slices.ContainsFunc(texts, func(text string) bool { return !strings.Contains(block.text.text, text) }) {
			continue
		}
		from := int32(0)
		for index, end := range block.text.ends {
			if event := block.first + int(block.text.ordinals[index]); event < events && word.Held(block.text.text[from:end]) {
				found[event>>6] |= 1 << (event & 63)
			}
			from = end
		}
	}
	return found
}

// open reports whether an event of the set of its area is open to the reader.
func (w *wordSearch) open(ctx context.Context, events func(area int) domain.ConversationEvents) bool {
	for _, runs := range w.runs {
		if ctx.Err() != nil {
			return false
		}
		for _, run := range runs {
			if events(run.place.pack).First(run.first, run.end) >= 0 {
				return true
			}
		}
	}
	return false
}

// counted is the events of an area that have a number of the words.
func (w *wordSearch) counted(area, words int) domain.ConversationEvents {
	if w.areas[area].counted == nil {
		w.areas[area].counted = domain.CountConversationEvents(w.areas[area].held)
	}
	return w.areas[area].counted[words-1]
}

// titled lists the titles that have at least as many of the words as the page
// needs and at most the number given: those with most of them first, and of
// these the newest.
func (w *wordSearch) titled(page *anchoredTextPage, most int) []domain.AnchoredSearchHit {
	type match struct {
		title wordTitle
		words wordSet
	}
	matched := map[string][]match{}
	w.eachTitle(func(number int, title wordTitle) {
		if words := w.titles[number]; words.count() >= page.need && words.count() <= most {
			matched[title.kind] = append(matched[title.kind], match{title, words})
		}
	})
	var hits []domain.AnchoredSearchHit
	for _, kind := range []string{domain.AnchoredHitPull, domain.AnchoredHitBranch, domain.AnchoredHitCommit, domain.AnchoredHitNote} {
		titles := matched[kind]
		sort.SliceStable(titles, func(i, j int) bool {
			if a, b := titles[i].words.count(), titles[j].words.count(); a != b {
				return a > b
			}
			return titles[i].title.made.After(titles[j].title.made)
		})
		if len(titles) > domain.AnchoredSearchKindLimit {
			titles, page.truncated = titles[:domain.AnchoredSearchKindLimit], true
		}
		for _, title := range titles {
			var words []domain.SearchWord
			for number, word := range w.words {
				if title.words&(1<<number) != 0 {
					words = append(words, word)
				}
			}
			hit := w.titleHit(title.title, words)
			if page.each {
				hit.Words = domain.SearchWordTexts(words)
			}
			hits = append(hits, hit)
		}
	}
	return hits
}

func (w *wordSearch) titleHit(title wordTitle, words []domain.SearchWord) domain.AnchoredSearchHit {
	switch {
	case title.own:
		return w.commits[title.at]
	case title.kind == domain.AnchoredHitPull:
		return w.found.lists.pulls[title.at].hit()
	case title.kind == domain.AnchoredHitBranch:
		return w.found.lists.branches[title.at].hit()
	case title.kind == domain.AnchoredHitCommit:
		return commitSearchHit(w.found.lists.commits[title.at])
	}
	note := w.found.notes[title.at]
	return noteSearchHit(note, domain.SearchWordsSnippet(note.Body, words))
}

// hit is an event of a run, by its place in the area, as a hit.
func (w *wordSearch) hit(session *anchoredSearchSession, run wordRun, event int) anchoredTextHit {
	inDoc := event - run.place.doc.First
	hit := anchoredTextHit{session: session, doc: run.place.doc.Doc, index: run.begins + inDoc, begins: run.begins}
	texts := w.areas[run.place.pack].texts
	if texts == nil {
		hit.packed = &searchPackPlace{pack: run.place.pack, event: event}
		return hit
	}
	block := texts[sort.Search(len(texts), func(index int) bool { return texts[index].first > inDoc })-1]
	hit.block, hit.ordinal = domain.ConversationBlock{FirstEvent: block.first, Hash: block.text.hash}, inDoc-block.first
	return hit
}

// messages adds the messages that have at least as many of the words as the
// page needs and at most the number given: those with most of them first, and
// of these the ones of the newest conversation.
func (w *wordSearch) messages(ctx context.Context, page *anchoredTextPage, most int) {
	given := make([]int, len(w.found.sessions))
	for words := most; words >= page.need; words-- {
		for number, runs := range w.runs {
			if ctx.Err() != nil {
				return
			}
			for _, run := range runs {
				for _, event := range w.counted(run.place.pack, words).Of(domain.PackedConversation{First: run.first, Events: run.end - run.first}) {
					if page.full() {
						page.truncated = true
						return
					}
					if given[number] == domain.AnchoredSearchSessionHits {
						page.truncated = true
						break
					}
					given[number]++
					page.hits = append(page.hits, w.hit(&w.found.sessions[number], run, run.first+event))
				}
			}
		}
	}
}

// segments adds of each segment that has all the words, in whatever messages,
// the message with most of them.
func (w *wordSearch) segments(ctx context.Context, page *anchoredTextPage) {
	for number, runs := range w.runs {
		if ctx.Err() != nil {
			return
		}
		for given := 0; len(runs) > 0; {
			end := 1
			for end < len(runs) && runs[end].part == runs[0].part {
				end++
			}
			hit, found := w.segment(&w.found.sessions[number], runs[:end])
			runs = runs[end:]
			if !found {
				continue
			}
			if page.full() {
				page.truncated = true
				return
			}
			if given == domain.AnchoredSearchSessionHits {
				page.truncated = true
				break
			}
			given++
			page.hits = append(page.hits, hit)
		}
	}
}

// segment looks for all the words among the events of one part of a session.
func (w *wordSearch) segment(session *anchoredSearchSession, runs []wordRun) (anchoredTextHit, bool) {
	for number := range w.words {
		if !slices.ContainsFunc(runs, func(run wordRun) bool {
			return w.areas[run.place.pack].held[number].First(run.first, run.end) >= 0
		}) {
			return anchoredTextHit{}, false
		}
	}
	for words := len(w.words); words > 0; words-- {
		for _, run := range runs {
			if event := w.counted(run.place.pack, words).First(run.first, run.end); event >= 0 {
				return w.hit(session, run, event), true
			}
		}
	}
	return anchoredTextHit{}, false
}
