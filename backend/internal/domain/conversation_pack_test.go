package domain

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// packTestTexts makes texts of a few characters of every kind, so that words
// begin, end and repeat in every way.
func packTestTexts(random *rand.Rand, count int) []string {
	pieces := []string{"a", "b", "ab", "parser", "The", " ", " ", " ", "\n", "\t", ".", ",", "--", "_", "=>", "%", "\\", "7", "42",
		"\ud55c\uad6d", "\uc5b4", "\u6f22", "\u5b57\u6f22", "\u5b57", "\u30ab\u30bf", "\u00e9", "e\u0301", "\u00a0", "\u0130", "\U0001f600", "\u200d", "\ufffd",
		strings.Repeat("ab", 20), strings.Repeat("abc", 30), strings.Repeat("\u6f22\u5b57", 40), strings.Repeat("-", 70)}
	texts := make([]string, count)
	for index := range texts {
		var text strings.Builder
		for range random.IntN(12) {
			text.WriteString(pieces[random.IntN(len(pieces))])
		}
		texts[index] = strings.ToLower(text.String())
	}
	return texts
}

// packTestQuery takes a piece of one of the texts, or puts one together.
func packTestQuery(random *rand.Rand, texts []string) string {
	for {
		runes := []rune(texts[random.IntN(len(texts))])
		if random.IntN(3) == 0 {
			runes = append(slices.Clone(runes[:min(len(runes), random.IntN(4))]), []rune(texts[random.IntN(len(texts))])...)
		}
		if len(runes) == 0 {
			continue
		}
		from := random.IntN(len(runes))
		to := from + 1 + random.IntN(len(runes)-from)
		if random.IntN(2) == 0 {
			to = min(to, from+1+random.IntN(6))
		}
		if query, err := NormalizeAnchoredSearchQuery(string(runes[from:to])); err == nil {
			return query
		}
	}
}

func packTestDoc(name string) ContentHash { return HashContent([]byte(name)) }

func packTestMark(random *rand.Rand) ConversationMark {
	mark := ConversationMark{Agent: random.IntN(5) == 0, Unread: random.IntN(9) == 0}
	if random.IntN(6) == 0 {
		mark.Author = fmt.Sprintf("/root/agent-%d", random.IntN(3))
	}
	at := time.Date(2026, 12, 1, 10, 0, random.IntN(5000), 0, time.UTC)
	switch random.IntN(6) {
	case 0:
		return mark
	case 1:
		at = at.Add(time.Duration(random.IntN(int(time.Second))))
	case 2:
		at = at.In(time.FixedZone("", 9*3600))
	case 3:
		at = at.Add(-time.Hour * 24 * 400)
	}
	mark.At = &at
	return mark
}

// samePackTestMark compares a mark read back with the one written. A time is
// kept as text, with the offset and not the name of its zone: read where the
// local zone has the same offset, it gets that zone's name.
func samePackTestMark(read, written ConversationMark) bool {
	if read.At != nil && written.At != nil && read.At.Format(time.RFC3339Nano) == written.At.Format(time.RFC3339Nano) {
		read.At = written.At
	}
	return reflect.DeepEqual(read, written)
}

func packTestFirst(parts ConversationPackParts) []byte {
	if len(parts.Lists) == 0 {
		return nil
	}
	return parts.Lists[0]
}

// packTestSource opens a pack from its stored parts.
func packTestSource(t *testing.T, parts ConversationPackParts) ConversationPackSource {
	t.Helper()
	pack, err := OpenConversationPack(parts.Docs, parts.Words, parts.Starts, packTestFirst(parts))
	if err != nil {
		t.Fatal(err)
	}
	if pack.Events() != parts.Events || pack.WordGroups() != len(parts.Lists) {
		t.Fatalf("a pack of %d events and %d groups is read as %d and %d", parts.Events, len(parts.Lists), pack.Events(), pack.WordGroups())
	}
	return ConversationPackSource{Pack: pack, Lists: parts.Lists, Marks: parts.Marks}
}

// packTestOlder is a pack as it was made before there were joints.
func packTestOlder(t *testing.T, source ConversationPackSource) ConversationPackSource {
	t.Helper()
	docs := slices.Clone(source.Pack.Docs)
	reader := conversationListReader{left: strings.TrimPrefix(source.Pack.words, "\n"), groups: source.Lists}
	var made conversationPackWriter
	for {
		if err := reader.advance(); err != nil {
			t.Fatal(err)
		}
		if !reader.ok {
			break
		}
		if !strings.HasPrefix(reader.word, conversationJointed) {
			made.word(reader.word, reader.list)
		}
	}
	older := packTestSource(t, made.parts(docs, source.Marks))
	for _, doc := range older.Pack.Docs {
		if doc.Jointed || older.Pack.jointed || older.Pack.plain != 0 {
			t.Fatal("a pack without joints says it has some")
		}
	}
	return older
}

// packTestFind answers which events of each document hold the query, with the
// texts of what the pack proposes read when it asks for that.
func packTestFind(t *testing.T, source ConversationPackSource, texts map[ContentHash][]string, query string) (map[ContentHash][]int, bool) {
	t.Helper()
	words, can := NewConversationWordQuery(query)
	if !can {
		return nil, false
	}
	found := map[ContentHash][]int{}
	needles, some := words.Words(source.Pack)
	if !some {
		return found, true
	}
	groups := WordGroups(needles)
	events, err := source.Pack.Match(needles, func(group int) ([]byte, error) {
		if !slices.Contains(groups, group) {
			t.Fatalf("group %d is read and was not named", group)
		}
		return source.Lists[group], nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range source.Pack.Docs {
		for _, event := range events.Of(doc) {
			if words.Whole || strings.Contains(texts[doc.Doc][event], query) {
				found[doc.Doc] = append(found[doc.Doc], event)
			}
		}
	}
	return found, true
}

func packTestWant(texts map[ContentHash][]string, docs []PackedConversation, query string) map[ContentHash][]int {
	want := map[ContentHash][]int{}
	for _, doc := range docs {
		for event, text := range texts[doc.Doc] {
			if strings.Contains(text, query) {
				want[doc.Doc] = append(want[doc.Doc], event)
			}
		}
	}
	return want
}

// A pack finds what a look at each text finds, whatever the texts and the
// query are made of, and gives back every mark. So does one made of several,
// without the documents that are left out.
func TestConversationPacksFindWhatTheTextsHold(t *testing.T) {
	random := rand.New(rand.NewPCG(210, 1))
	asked, untold, some := 0, 0, 0
	for round := range 60 {
		texts, marks := map[ContentHash][]string{}, map[ContentHash][]ConversationMark{}
		var all []string
		var sources []ConversationPackSource
		for pack := range 1 + random.IntN(4) {
			var packer ConversationPacker
			for number := range random.IntN(6) {
				doc := packTestDoc(fmt.Sprint(round, pack, number))
				if number == 0 && len(sources) > 0 && random.IntN(3) == 0 {
					// A document two packs hold.
					doc = sources[0].Pack.Docs[0].Doc
				}
				if _, twice := texts[doc]; !twice {
					texts[doc] = packTestTexts(random, random.IntN(300))
					for range texts[doc] {
						marks[doc] = append(marks[doc], packTestMark(random))
					}
				}
				var events []ConversationBlockEvent
				for ordinal, text := range texts[doc] {
					if text != "" {
						events = append(events, ConversationBlockEvent{Ordinal: ordinal, Text: text})
					}
				}
				packer.Add(doc, events, marks[doc])
				all = append(all, texts[doc]...)
			}
			if packer.Events() == 0 {
				continue
			}
			source := packTestSource(t, packer.Parts())
			if random.IntN(4) == 0 {
				source = packTestOlder(t, source)
			}
			sources = append(sources, source)
		}
		if len(sources) == 0 || len(all) == 0 {
			continue
		}
		dropped := sources[0].Pack.Docs[len(sources[0].Pack.Docs)-1].Doc
		merged, err := MergeConversationPacks(sources, func(doc ContentHash) bool { return doc != dropped })
		if err != nil {
			t.Fatal(err)
		}
		whole := packTestSource(t, merged)
		seen := map[ContentHash]bool{}
		for _, doc := range whole.Pack.Docs {
			if doc.Doc == dropped || seen[doc.Doc] {
				t.Fatal("a pack put together holds a document that was left out, or one twice")
			}
			seen[doc.Doc] = true
			for _, source := range sources {
				// The first pack that holds it gave it.
				if index := slices.IndexFunc(source.Pack.Docs, func(held PackedConversation) bool { return held.Doc == doc.Doc }); index >= 0 {
					if doc.Events > 0 && doc.Jointed != source.Pack.Docs[index].Jointed {
						t.Fatal("a pack put together does not know which documents have joints")
					}
					break
				}
			}
		}
		sources = append(sources, whole)
		for _, source := range sources {
			for _, doc := range source.Pack.Docs {
				for event, want := range marks[doc.Doc] {
					at := doc.First + event
					group, err := ReadConversationMarks(source.Marks[at/ConversationMarkGroup])
					if err != nil || !samePackTestMark(group[at%ConversationMarkGroup], want) {
						t.Fatalf("the mark of an event: %+v %v, want %+v", group[at%ConversationMarkGroup], err, want)
					}
				}
			}
		}
		for range 150 {
			query := packTestQuery(random, all)
			for number, source := range sources {
				got, can := packTestFind(t, source, texts, query)
				asked++
				if !can {
					untold++
					continue
				}
				want := packTestWant(texts, source.Pack.Docs, query)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("round %d, pack %d of %d, %q: found %v, want %v", round, number, len(sources), query, got, want)
				}
				if len(want) > 0 {
					some++
				}
				// A server that does not know the lists of joints finds the
				// same, and takes none of their words for one of a text.
				unaware := *source.Pack
				unaware.plain, unaware.jointed = 0, false
				if got, _ := packTestFind(t, ConversationPackSource{Pack: &unaware, Lists: source.Lists, Marks: source.Marks}, texts, query); !reflect.DeepEqual(got, want) {
					t.Fatalf("round %d, pack %d of %d, %q: a server without joints found %v, want %v", round, number, len(sources), query, got, want)
				}
			}
		}
	}
	if some < asked/4 || untold > asked/4 {
		t.Fatalf("%d of %d queries are in a text, and words tell nothing of %d", some, asked, untold)
	}
}

// Which queries the words answer alone, which have the texts read, and which
// they cannot answer.
func TestConversationWordQuery(t *testing.T) {
	for query, want := range map[string][2]bool{
		"parser": {true, true}, "the parser": {true, false}, "\ud55c\uad6d\uc5b4": {true, true}, "\u6f22\u5b57": {true, true},
		"\u6f22\u5b57\u6f22": {true, false}, "=> {": {true, false}, "=>": {true, true}, "a.b": {true, false}, "- %": {false, false}, "%": {false, false},
		strings.Repeat("x", 32): {true, true}, strings.Repeat("x", 33): {true, false},
	} {
		if words, can := NewConversationWordQuery(query); can != want[0] || words.Whole != want[1] {
			t.Errorf("%q: %v %v, want %v", query, can, words.Whole, want)
		}
	}
}

// Two frequent words next to each other are found among many events that have
// both apart, wherever the query begins and ends in them, and few others are
// looked at. A pack from before there were joints names all of them.
func TestConversationPacksTellNeighbouringWords(t *testing.T) {
	const events = 4000
	random := rand.New(rand.NewPCG(145, 1))
	words := []string{"safe", "merge", "unsafe", "merged", "the", "of", "a", "\ud55c\uae00", "\uac80\uc0c9", "\u6f22\u5b57", "main", "branch"}
	gaps := []string{" ", " ", " ", ", ", ".\n", " - "}
	texts := make([]string, events)
	block := make([]ConversationBlockEvent, events)
	for index := range texts {
		var text strings.Builder
		for range 60 {
			text.WriteString(words[random.IntN(len(words))] + gaps[random.IntN(len(gaps))])
		}
		if index%500 == 7 {
			text.WriteString("run safe-merge.sh a/b of-the \uac80\uc0c9(\ud55c\uae00) now")
		}
		texts[index], block[index] = text.String(), ConversationBlockEvent{Ordinal: index, Text: text.String()}
	}
	doc := packTestDoc("neighbours")
	var packer ConversationPacker
	packer.Add(doc, block, make([]ConversationMark, events))
	source := packTestSource(t, packer.Parts())
	older := packTestOlder(t, source)
	for _, query := range []string{"safe-merge", "afe-mer", "safe-merge.sh a/b", "un safe-merge", "\uac80\uc0c9(\ud55c\uae00", "\uac80\uc0c9(\ud55c", "of-the", "a/b", "sh a/b of"} {
		want := packTestWant(map[ContentHash][]string{doc: texts}, source.Pack.Docs, query)
		for place, source := range []ConversationPackSource{source, older} {
			if got, _ := packTestFind(t, source, map[ContentHash][]string{doc: texts}, query); !reflect.DeepEqual(got, want) {
				t.Fatalf("%q: found %v, want %v", query, got, want)
			}
			query, _ := NewConversationWordQuery(query)
			needles, some := query.Words(source.Pack)
			if !some {
				continue
			}
			proposed, err := source.Pack.Match(needles, func(group int) ([]byte, error) { return source.Lists[group], nil })
			if err != nil {
				t.Fatal(err)
			}
			if looked := len(proposed.Of(source.Pack.Docs[0])); place == 0 && len(query.joints) > 1 && looked > len(want[doc])+2 {
				t.Errorf("%v: %d events are looked at for %d", query, looked, len(want[doc]))
			}
		}
	}
	for query, want := range map[string]int{"parser": 0, "safe-merge": 2, "a-merge": 0, "ab-merge": 1, "a b c": 0, "a bc d": 0, "- bc de": 1, "- bc def": 2, "one two three four": 3, "-- x": 0, "abc\u6f22\u5b57\u6f22": 2} {
		if words, _ := NewConversationWordQuery(query); len(words.joints) != want {
			t.Errorf("%q has %d joints, want %d", query, len(words.joints), want)
		}
	}
}

// Bytes that are not a pack are refused, and never read past.
func TestMalformedConversationPacksAreRefused(t *testing.T) {
	random := rand.New(rand.NewPCG(210, 2))
	var packer ConversationPacker
	texts := packTestTexts(random, 600)
	events, marks := make([]ConversationBlockEvent, len(texts)), make([]ConversationMark, len(texts))
	for index, text := range texts {
		events[index], marks[index] = ConversationBlockEvent{Ordinal: index, Text: text}, packTestMark(random)
	}
	packer.Add(packTestDoc("one"), events, marks)
	parts := packer.Parts()
	damaged := func(raw []byte) []byte {
		raw = slices.Clone(raw)
		if random.IntN(3) == 0 {
			return raw[:random.IntN(len(raw))]
		}
		raw[random.IntN(len(raw))] ^= byte(1 + random.IntN(255))
		return raw
	}
	refused := 0
	for range 3000 {
		broken := parts
		broken.Lists, broken.Marks = slices.Clone(parts.Lists), slices.Clone(parts.Marks)
		switch random.IntN(5) {
		case 0:
			broken.Docs = damaged(parts.Docs)
		case 1:
			broken.Words = damaged(parts.Words)
		case 2:
			broken.Starts = damaged(parts.Starts)
		case 3:
			place := random.IntN(len(broken.Lists))
			broken.Lists[place] = damaged(broken.Lists[place])
		case 4:
			place := random.IntN(len(broken.Marks))
			broken.Marks[place] = damaged(broken.Marks[place])
		}
		check := func(err error) {
			if err == nil {
				return
			}
			refused++
			if !errors.Is(err, ErrIntegrity) {
				t.Fatal("a malformed pack:", err)
			}
		}
		pack, err := OpenConversationPack(broken.Docs, broken.Words, broken.Starts, packTestFirst(broken))
		check(err)
		if err != nil {
			continue
		}
		for _, query := range []string{"a", "parser", "ab a", "ab parser"} {
			words, _ := NewConversationWordQuery(query)
			if needles, some := words.Words(pack); some {
				_, err := pack.Match(needles, func(group int) ([]byte, error) {
					if group >= len(broken.Lists) {
						return nil, errConversationPack("lists")
					}
					return broken.Lists[group], nil
				})
				check(err)
			}
			for _, word := range NewSearchWords(query) {
				for _, way := range slices.Concat([]SearchWord{word}, word.Fewer(), word.Looser(true)) {
					needles, fits := packTestWordsOf(pack, way)
					if !fits || len(needles) == 0 {
						continue
					}
					_, err := pack.Match(needles, func(group int) ([]byte, error) {
						if group >= len(broken.Lists) {
							return nil, errConversationPack("lists")
						}
						return broken.Lists[group], nil
					})
					check(err)
				}
			}
		}
		for _, group := range broken.Marks {
			_, err := ReadConversationMarks(group)
			check(err)
		}
		_, err = MergeConversationPacks([]ConversationPackSource{{Pack: pack, Lists: broken.Lists, Marks: broken.Marks}}, func(ContentHash) bool { return true })
		check(err)
	}
	if refused == 0 {
		t.Fatal("nothing was refused")
	}
}

// The words of a pack are gone through by the byte of the needle they have
// least, and the lists of joints are found by their order: both find what going
// through all of them does.
func TestConversationPackFindsWordsAsGoingThroughAllDoes(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 7))
	var packer ConversationPacker
	for number := range 4 {
		events := make([]ConversationBlockEvent, 60)
		for event := range events {
			events[event] = ConversationBlockEvent{Ordinal: event, Text: strings.ToLower(searchTextTestText(random, 12)) + fmt.Sprintf("word%d x%dy", random.IntN(500), random.IntN(500))}
		}
		packer.Add(HashContent([]byte(fmt.Sprint("document ", number))), events, make([]ConversationMark, len(events)))
	}
	source := packTestSource(t, packer.Parts())
	for _, pack := range []*ConversationPack{source.Pack, packTestOlder(t, source).Pack} {
		last := strings.LastIndex(pack.words, "\n"+conversationJointed)
		if plain := last + 1 + strings.IndexByte(pack.words[last+1:], '\n'); last >= 0 && pack.plain != plain || last < 0 && pack.plain != 0 {
			t.Fatalf("the words of the texts begin at %d", pack.plain)
		}
		for _, needle := range []string{"word1", "\nword1", "\nword12\n", "9y\n", "x", "\n", "retry", "\ub85c", "nothing"} {
			places := []int{0, 1, pack.plain, len(pack.words) / 2, len(pack.words) - 1, len(pack.words)}
			if first := strings.Index(pack.words, needle); first >= 0 {
				// One that began before the place is not found again.
				places = append(places, first, first+1)
			}
			for _, from := range places {
				want := strings.Index(pack.words[from:], needle)
				if want >= 0 {
					want += from
				}
				if got := pack.next(needle, from); got != want {
					t.Fatalf("%q from %d on is at %d, want %d", needle, from, got, want)
				}
			}
		}
		some := 0
		for list := range conversationJointLists {
			at := strings.Index(pack.words, "\n"+conversationJointWord(list)+"\n")
			number, held := pack.joint(list)
			if held != (at >= 0) || held && number != strings.Count(pack.words[:at], "\n") {
				t.Fatalf("the list of joints %d is word %d %v", list, number, held)
			}
			if held {
				some++
			}
		}
		if (some > 0) != (last >= 0) {
			t.Fatalf("%d lists of joints", some)
		}
	}
}
