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

// packTestSource opens a pack from its stored parts.
func packTestSource(t *testing.T, parts ConversationPackParts) ConversationPackSource {
	t.Helper()
	pack, err := OpenConversationPack(parts.Docs, parts.Words, parts.Starts)
	if err != nil {
		t.Fatal(err)
	}
	if pack.Events() != parts.Events || pack.WordGroups() != len(parts.Lists) {
		t.Fatalf("a pack of %d events and %d groups is read as %d and %d", parts.Events, len(parts.Lists), pack.Events(), pack.WordGroups())
	}
	return ConversationPackSource{Pack: pack, Lists: parts.Lists, Marks: parts.Marks}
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
			sources = append(sources, packTestSource(t, packer.Parts()))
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
		pack, err := OpenConversationPack(broken.Docs, broken.Words, broken.Starts)
		check(err)
		if err != nil {
			continue
		}
		for _, query := range []string{"a", "parser", "ab a"} {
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
