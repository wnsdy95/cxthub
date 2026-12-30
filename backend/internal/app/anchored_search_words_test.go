package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// What no title or note has as one phrase is looked for by its words. This
// store has no packs, so the conversations are left out and the answer says
// so.
func TestSearchLooksForTheWordsWhenNothingHasThePhrase(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	pushed, local := provider.chain(1, ""), anchoredTestSHA("b")
	commit := provider.commits[pushed]
	commit.Subject = "Add the Parser for dates"
	provider.commits[pushed] = commit
	provider.heads["main"], provider.heads["parser-work"] = pushed, pushed
	provider.pull(7, 60, pushed, pushed)
	pull := provider.pulls[7]
	pull.Title = "Parser fixes"
	provider.pulls[7] = pull
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	part := func(number int) domain.AnchoredRange {
		name := string(rune('1' + number))
		return domain.AnchoredRange{First: "m" + name, Last: "m" + name, FirstOrdinal: number, LastOrdinal: number, FirstEvent: number, Events: 1}
	}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
		Content: anchoredConversationParts(t, fixture, []string{"Plan the lexer.", "Then the tokens."}, 2),
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: part(0), Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Add the Parser for dates"}}},
			{AnchoredRange: part(1), Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Rework how the parser counts"}}},
		},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateAnchoredNote(alice, repo, domain.AnchoredNoteTarget{Kind: domain.AnchoredNoteCommit, Commit: pushed}, "Mina decided on Tuesday that the archive stays open."); err != nil {
		t.Fatal(err)
	}

	own, others := "commit:Rework how the parser counts", ""
	for _, search := range []struct {
		query, match, words string
		hits, open          []string
		each                []string
	}{
		{query: "parser fixes", hits: []string{"pull:Parser fixes"}},
		// Another order, and another form of a word.
		{query: "dates parsers", match: "message", words: "date parser", hits: []string{"commit:Add the Parser for dates"}},
		{query: "Why was the archive decided?", match: "message", words: "archive decid", hits: []string{"note:Mina decided on Tuesday that the archive stays open."}},
		// The kind may stand before what is looked for.
		{query: "PR #7", match: "message", words: "pr 7", hits: []string{"pull:Parser fixes"}},
		{query: "commit " + pushed[:8], match: "message", words: "commit " + pushed[:8], hits: []string{"commit:Add the Parser for dates"}},
		{query: "branch parser_work", match: "message", words: "branch parser work", hits: []string{"branch:parser-work"}},
		{query: "pull request", words: "pull request"},
		// Most of three words, not of two.
		{query: "parser fixes tomorrow", match: "some", words: "parser fixe tomorrow", hits: []string{"pull:Parser fixes"}, each: []string{"parser", "fixe"}},
		{query: "parser tomorrow", words: "parser tomorrow"},
		// What is not pushed is for its uploader alone, and the reader is told
		// the same as if it did not exist.
		{query: "counts rework", match: "message", words: "count rework", hits: []string{own}, open: []string{others}},
	} {
		if search.open == nil {
			search.open = search.hits
		}
		for reader, hits := range map[string][]string{"member-a": search.hits, "member-b": search.open} {
			ctx := alice
			if reader == "member-b" {
				ctx = bob
			}
			found, err := service.SearchAnchored(ctx, repo, search.query)
			if err != nil {
				t.Fatal(err)
			}
			match, words := search.match, strings.Fields(search.words)
			if len(hits) == 1 && hits[0] == others {
				match, hits = "", nil
			}
			if len(words) == 0 {
				words = nil
			}
			got := anchoredSearchKinds(found)
			if found.Match != match || strings.Join(got, "|") != strings.Join(hits, "|") || !reflect.DeepEqual(found.Words, words) || (len(hits) == 0) != (found.Nothing == domain.AnchoredNothingPart) {
				t.Errorf("%s asked for %q: %s %v, looked for %v, nothing because %q; want %s %v, %v", reader, search.query, found.Match, got, found.Words, found.Nothing, match, hits, words)
			}
			for _, hit := range found.Hits {
				if !reflect.DeepEqual(hit.Words, search.each) {
					t.Errorf("%q: the hit %q has the words %v, want %v", search.query, hit.Title, hit.Words, search.each)
				}
			}
		}
	}

	// The answer to a phrase says nothing of words.
	found, err := service.SearchAnchored(alice, repo, "parser fixes")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(found)
	if err != nil || strings.Contains(string(raw), "match") || strings.Contains(string(raw), "words") {
		t.Fatalf("a phrase is answered with %s %v", raw, err)
	}
}

func TestSearchGoesThroughTheWordsOfLargePacksForFewWords(t *testing.T) {
	for size, want := range map[int]int{searchPackBytes: 1, 20 << 20: 2, 6 << 20: 8} {
		if got := wordsInside(&searchPackSet{size: size}); got != want {
			t.Errorf("packs of %d bytes are gone through for %d words, want %d", size, got, want)
		}
	}
	if got := wordsInside(nil); got < 8 {
		t.Errorf("without packs %d words are looked for inside others", got)
	}
}

// wordListStore answers the lists of one pack.
type wordListStore struct {
	outbound.AnchoredSearchStore
	outbound.SearchPackStore
	lists [][]byte
}

func (s wordListStore) ReadSearchPackGroups(_ context.Context, groups []domain.SearchPackGroup) (map[domain.SearchPackGroup][]byte, error) {
	read := map[domain.SearchPackGroup][]byte{}
	for _, group := range groups {
		read[group] = s.lists[group.Place]
	}
	return read, nil
}

// wordsInPack is the search for the words of a query in one session, whose
// documents are in a pack with others: each text is a message.
func wordsInPack(t *testing.T, query string, view domain.AnchoredSession, parts []domain.AnchoredContentPart, docs [][]string) *wordSearch {
	t.Helper()
	var packer domain.ConversationPacker
	for number, texts := range docs {
		events := make([]domain.ConversationBlockEvent, len(texts))
		for event, text := range texts {
			events[event] = domain.ConversationBlockEvent{Ordinal: event, Text: text}
		}
		packer.Add(packedTestDoc(number), events, make([]domain.ConversationMark, len(events)))
	}
	stored := packer.Parts()
	pack, err := domain.OpenConversationPack(stored.Docs, stored.Words, stored.Starts, stored.Lists[0])
	if err != nil {
		t.Fatal(err)
	}
	set := &searchPackSet{packs: []searchPack{{1, pack}}, docs: map[domain.ContentHash]searchPackDoc{}}
	for _, doc := range pack.Docs {
		set.docs[doc.Doc] = searchPackDoc{doc: doc}
	}
	found := &anchoredSearchFound{sessions: []anchoredSearchSession{{parts: parts, view: view}}, packs: set}
	return &wordSearch{service: &Service{}, store: wordListStore{lists: stored.Lists}, found: found, took: &anchoredSearchTimes{}, words: domain.NewSearchWords(query), query: query, groups: searchWordGroups}
}

func packedTestDoc(number int) domain.ContentHash {
	return domain.HashContent([]byte(fmt.Sprint("document ", number)))
}

// hitEvents looks for the words and says in which events all are, in one
// message or in one segment.
func (w *wordSearch) hitEvents(t *testing.T) (message, segment []int) {
	t.Helper()
	ctx := context.Background()
	if err := w.look(ctx); err != nil {
		t.Fatal(err)
	}
	all := len(w.words)
	page, held := &anchoredTextPage{need: all}, &anchoredTextPage{need: 1}
	w.messages(ctx, page, all)
	w.segments(ctx, held)
	for _, hit := range page.hits {
		message = append(message, hit.index)
	}
	for _, hit := range held.hits {
		segment = append(segment, hit.index)
	}
	return message, segment
}

// A session at the limits of an upload, with 20,000 segments and 4,096
// documents, is gone through once for each word, not once for each message or
// segment that has it.
func TestSearchForWordsGoesThroughManySegmentsOnce(t *testing.T) {
	const segments, each, documents = 20000, 5, 4096
	docs, parts := make([][]string, documents), make([]domain.AnchoredContentPart, documents)
	for number, first := 0, 0; number < documents; number++ {
		end := segments * each * (number + 1) / documents
		for event := first; event < end; event++ {
			text := "a bittern in the reed"
			if event == segments*each-1 {
				text = "a heron, a marsh and a bittern"
			}
			docs[number] = append(docs[number], text)
		}
		parts[number] = domain.AnchoredContentPart{Doc: packedTestDoc(number), Events: end - first}
		first = end
	}
	for _, test := range []struct {
		name, query      string
		open             func(segment int) bool
		message, segment []int
	}{
		// What another member hears of a session of which one segment is
		// pushed, and what its uploader does.
		{"hidden", "bittern reed", func(segment int) bool { return segment == segments-2 }, []int{99990, 99991, 99992}, []int{99990}},
		{"every second", "bittern reed", func(segment int) bool { return segment%2 == 1 }, []int{5, 6, 7}, []int{5, 15, 25}},
		{"open", "bittern reed marsh heron", func(int) bool { return true }, nil, []int{segments*each - 1}},
		{"hidden, with the words elsewhere", "marsh heron", func(segment int) bool { return segment < segments-1 }, nil, nil},
	} {
		body := domain.AnchoredSessionBody{Segments: make([]domain.AnchoredSegment, segments)}
		for number := range body.Segments {
			body.Segments[number] = domain.AnchoredSegment{Hidden: true}
			if test.open(number) {
				body.Segments[number] = domain.AnchoredSegment{AnchoredRange: domain.AnchoredRange{FirstEvent: number * each, Events: each}}
			}
		}
		search := wordsInPack(t, test.query, domain.AnchoredSession{Body: body}, parts, docs)
		began := time.Now()
		if message, segment := search.hitEvents(t); !slices.Equal(message, test.message) || !slices.Equal(segment, test.segment) {
			t.Errorf("%s: %q is in the messages %v and the segments of %v, want %v and %v", test.name, test.query, message, segment, test.message, test.segment)
		}
		if took := time.Since(began); took > time.Second {
			t.Errorf("%s: %q took %v", test.name, test.query, took)
		}
		late, stop := context.WithCancel(context.Background())
		stop()
		if err := search.look(late); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: a search that is over goes on: %v", test.name, err)
		}
	}
}

// A report that says its document has more messages than it has finds nothing
// in the document that comes after it in the pack.
func TestSearchForWordsStaysInTheDocuments(t *testing.T) {
	view := domain.AnchoredSession{Body: domain.AnchoredSessionBody{Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{Events: 3}}}}}
	docs := [][]string{{"a bittern"}, {"a reed", "a bittern in the reed"}}
	for _, events := range []int{1, 3} {
		search := wordsInPack(t, "bittern reed", view, []domain.AnchoredContentPart{{Doc: packedTestDoc(0), Events: events}}, docs)
		if message, segment := search.hitEvents(t); len(message)+len(segment) > 0 {
			t.Errorf("a document said to have %d messages: %v %v", events, message, segment)
		}
	}
}

// The groups of lists go to all words in their shortest form first, and what
// the rare ones leave to the frequent ones.
func TestWordsShareTheGroupsOfASearch(t *testing.T) {
	share := func(most int, groups ...[]int) (words []*packedWord, ways []int, used int) {
		for _, counts := range groups {
			word := &packedWord{}
			for _, count := range counts {
				word.ways = append(word.ways, packedWay{groups: count})
			}
			words = append(words, word)
		}
		used = shareWordGroups(words, most)
		for _, word := range words {
			ways = append(ways, word.way)
		}
		return words, ways, used
	}
	for _, test := range []struct {
		groups [][]int
		want   []int
	}{
		{[][]int{{3}, {250}}, []int{0, 0}},
		{[][]int{{3}, {257, 9, 2, 1}}, []int{0, 1}},
		{[][]int{{200, 9, 2, 1}, {100, 9, 2, 1}, {20, 3, 2, 1}}, []int{1, 0, 0}},
		{[][]int{{257, 90, 2, 1}, {257, 90, 2, 1}, {257, 90, 2, 1}}, []int{1, 1, 2}},
		{[][]int{{257}, {4}}, []int{1, 0}},
	} {
		if _, ways, _ := share(256, test.groups...); !slices.Equal(ways, test.want) {
			t.Errorf("words of %v groups are looked for in the ways %v, want %v", test.groups, ways, test.want)
		}
	}
	random := rand.New(rand.NewPCG(237, 2))
	for range 2000 {
		groups := make([][]int, 1+random.IntN(8))
		for number := range groups {
			for count := 1 + random.IntN(300); count > 0 && len(groups[number]) < 4; count = random.IntN(count + 1) {
				groups[number] = append(groups[number], count)
			}
		}
		most := random.IntN(400)
		words, ways, used := share(most, groups...)
		sum := 0
		for _, word := range words {
			if word.way < len(word.ways) {
				sum += word.ways[word.way].groups
			}
		}
		if sum != used || used > most {
			t.Fatalf("%v: the ways %v have %d groups, said to be %d of %d", groups, ways, sum, used, most)
		}
		for _, word := range words {
			others := sum
			if word.way < len(word.ways) {
				others -= word.ways[word.way].groups
			}
			for _, wider := range word.ways[:word.way] {
				if others+wider.groups <= most {
					t.Fatalf("%v: with the ways %v there is room for one of %d groups in %d", groups, ways, wider.groups, most)
				}
			}
		}
	}
}

// How many groups a word counts as is not how many it has, which words the
// reader may not read are in as well: it is another number for each word and
// each state of the packs.
func TestTheGroupsOfAWordAreNotSaid(t *testing.T) {
	count := func(id int64, word string) int {
		return packWords([]searchPack{{id: id}}, domain.NewSearchWords(word)[0], searchWordGroups).groups
	}
	packs, words := map[int]int{}, map[int]int{}
	for number := range 400 {
		packs[count(int64(number), "heron")]++
		words[count(1, fmt.Sprintf("heron%d", number))]++
		if count(int64(number), "heron") != count(int64(number), "herons") {
			t.Fatal("another form of a word is counted as another number of groups")
		}
	}
	for _, said := range []map[int]int{packs, words} {
		for groups := range searchWordGroupsUnsaid {
			if said[groups] < 20 {
				t.Errorf("a word of no group is counted as %v", said)
			}
		}
		if len(said) != searchWordGroupsUnsaid {
			t.Errorf("a word of no group is counted as %v", said)
		}
	}
	// A pair of characters counts whether a pack has it or not.
	if got := count(1, "\u6f22\u5b57\u304b"); got != 2 {
		t.Errorf("a run of two pairs is counted as %d groups", got)
	}
}
