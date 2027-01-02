package domain

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"time"
)

// ConversationMark is what an event itself says about who spoke it and when it
// was recorded.
type ConversationMark struct {
	Agent  bool
	Author string
	At     *time.Time
	// Unread is an event whose start could not be read when the pack was made.
	Unread bool
}

// ConversationEventMark reads the mark of an event from the start of its
// JSON. Its time is read only when that start holds the whole event.
func ConversationEventMark(start []byte) ConversationMark {
	mark := ConversationMark{At: CIREventTime(start)}
	mark.Agent, mark.Author = CIREventAgentMarks(start)
	return mark
}

// ConversationPackParts is a pack as it is stored.
type ConversationPackParts struct {
	Events int
	// Docs names the documents with the number of their events, Words is the
	// list of words, those that name the lists of joints first, and Starts
	// where each group of them begins in it.
	Docs, Words, Starts []byte
	// Lists holds the events of the words, a group of words each, and Marks
	// the marks of the events, a group of events each.
	Lists, Marks [][]byte
}

// ConversationPacker makes a pack of conversation documents.
type ConversationPacker struct {
	docs   []PackedConversation
	words  map[string]int32
	lists  []conversationWordList
	joints []conversationWordList
	marks  conversationMarkWriter
	events int
}

// conversationWordList is the events of a word, in their order: how much each
// is after the one before.
type conversationWordList struct {
	body []byte
	next int32 // the event after the last one listed
}

func (l *conversationWordList) add(event int32) {
	if event < l.next {
		return // The word is in the event more than once.
	}
	l.body = binary.AppendUvarint(l.body, uint64(event-l.next))
	l.next = event + 1
}

// Events is how many events were added.
func (p *ConversationPacker) Events() int { return p.events }

// Add adds a document: how many events it has, the texts of those that have
// one, in lower case and in their order, and the mark of each event.
func (p *ConversationPacker) Add(doc ContentHash, texts []ConversationBlockEvent, marks []ConversationMark) {
	if p.words == nil {
		p.words, p.joints = map[string]int32{}, make([]conversationWordList, conversationJointLists)
	}
	p.docs = append(p.docs, PackedConversation{Doc: doc, First: p.events, Events: len(marks), Jointed: true})
	for _, text := range texts {
		event := int32(p.events + text.Ordinal)
		conversationWords(text.Text, func(word string) {
			number, known := p.words[word]
			if !known {
				number = int32(len(p.lists))
				// The word alone is kept, not the text it is in.
				p.words[strings.Clone(word)] = number
				p.lists = append(p.lists, conversationWordList{})
			}
			p.lists[number].add(event)
		})
		conversationJoints(text.Text, func(list int) { p.joints[list].add(event) })
	}
	for _, mark := range marks {
		p.marks.add(mark)
	}
	p.events += len(marks)
}

// Parts ends the pack.
func (p *ConversationPacker) Parts() ConversationPackParts {
	words := make([]string, 0, len(p.words))
	for word := range p.words {
		words = append(words, word)
	}
	slices.Sort(words)
	var made conversationPackWriter
	var jointed conversationWordList
	for _, doc := range p.docs {
		if doc.Events > 0 {
			jointed.add(int32(doc.First))
		}
	}
	if len(jointed.body) > 0 {
		made.word(conversationJointed, jointed.body)
	}
	for list, events := range p.joints {
		if len(events.body) > 0 {
			made.word(conversationJointWord(list), events.body)
		}
	}
	for _, word := range words {
		made.word(word, p.lists[p.words[word]].body)
	}
	return made.parts(p.docs, p.marks.finish())
}

// conversationPackWriter puts the words of a pack together, in their order.
type conversationPackWriter struct {
	words  strings.Builder
	starts []byte
	begun  int
	count  int
	sizes  []byte
	bodies []byte
	lists  [][]byte
}

func (w *conversationPackWriter) word(word string, list []byte) {
	if w.count%ConversationWordGroup == 0 {
		w.group()
	}
	w.count++
	w.words.WriteByte('\n')
	w.words.WriteString(word)
	w.sizes = binary.AppendUvarint(w.sizes, uint64(len(list)))
	w.bodies = append(w.bodies, list...)
}

func (w *conversationPackWriter) group() {
	if w.count > 0 {
		w.lists = append(w.lists, append(slices.Clone(w.sizes), w.bodies...))
		w.sizes, w.bodies = w.sizes[:0], w.bodies[:0]
	}
	w.starts = binary.AppendUvarint(w.starts, uint64(w.words.Len()-w.begun))
	w.begun = w.words.Len()
}

func (w *conversationPackWriter) parts(docs []PackedConversation, marks [][]byte) ConversationPackParts {
	made := ConversationPackParts{Marks: marks}
	if w.count > 0 {
		w.lists = append(w.lists, append(slices.Clone(w.sizes), w.bodies...))
		w.words.WriteByte('\n')
	}
	for _, doc := range docs {
		raw, err := hex.DecodeString(strings.TrimPrefix(string(doc.Doc), "sha256:"))
		if err != nil || len(raw) != 32 {
			panic("a document of a pack is not named by its hash")
		}
		made.Docs = binary.AppendUvarint(append(made.Docs, raw...), uint64(doc.Events))
		made.Events += doc.Events
	}
	made.Words, made.Starts, made.Lists = []byte(w.words.String()), w.starts, w.lists
	return made
}

func errConversationPack(what string) error {
	return fmt.Errorf("%w: a search pack's %s", ErrIntegrity, what)
}

// ConversationJointedWords is how the words of a pack begin that has the
// joints of a document.
func ConversationJointedWords() []byte { return []byte("\n" + conversationJointed + "\n") }

// OpenConversationPack reads what a pack holds but for its lists and marks.
// first is the first group of its lists, or nil when it has none: it says
// which documents the pack has the joints of. A pack made before there were
// joints has those of none, and one put together may have those of some.
func OpenConversationPack(docs, words, starts, first []byte) (*ConversationPack, error) {
	pack := &ConversationPack{words: string(words)}
	event := 0
	for len(docs) > 0 {
		if len(docs) < 33 {
			return nil, errConversationPack("documents")
		}
		events, size := binary.Uvarint(docs[32:])
		if size <= 0 || events > 1<<30 {
			return nil, errConversationPack("documents")
		}
		pack.Docs = append(pack.Docs, PackedConversation{Doc: ContentHash("sha256:" + hex.EncodeToString(docs[:32])), First: event, Events: int(events)})
		event, docs = event+int(events), docs[32+size:]
	}
	at := 0
	for len(starts) > 0 {
		length, size := binary.Uvarint(starts)
		if size <= 0 || length > uint64(len(words)) {
			return nil, errConversationPack("words")
		}
		if at += int(length); at >= len(words) || words[at] != '\n' {
			return nil, errConversationPack("words")
		}
		pack.starts, starts = append(pack.starts, at), starts[size:]
	}
	if len(words) > 0 && (words[len(words)-1] != '\n' || len(pack.starts) == 0) {
		return nil, errConversationPack("words")
	}
	for at := 0; at < len(words); at += conversationWordSample {
		pack.often[words[at]]++
	}
	if !strings.HasPrefix(pack.words, string(ConversationJointedWords())) {
		return pack, nil
	}
	// They come first, so what is looked through is one group of words and not
	// all of them, from the end on.
	joints := func(at int) bool { return strings.HasPrefix(pack.words[at+1:], conversationJointed) }
	pack.plain = pack.starts[max(0, sort.Search(len(pack.starts), func(group int) bool { return !joints(pack.starts[group]) })-1)]
	for joints(pack.plain) {
		pack.plain += 1 + strings.IndexByte(pack.words[pack.plain+1:], '\n')
	}
	lists, err := conversationGroupLists(first)
	if err != nil || len(lists) == 0 {
		return nil, errConversationPack("lists")
	}
	jointed := make(ConversationEvents, (event+63)/64)
	if err := jointed.addList(lists[0]); err != nil {
		return nil, err
	}
	pack.jointed = true
	for index := range pack.Docs {
		doc := &pack.Docs[index]
		doc.Jointed = doc.Events > 0 && jointed[doc.First>>6]&(1<<(doc.First&63)) != 0
		pack.jointed = pack.jointed && (doc.Jointed || doc.Events == 0)
	}
	return pack, nil
}

// conversationGroupLists cuts a group of lists into the list of each word.
func conversationGroupLists(group []byte) ([][]byte, error) {
	var sizes []int
	total := 0
	for body := group; ; {
		if len(body) == total {
			lists := make([][]byte, len(sizes))
			for index, size := range sizes {
				lists[index], body = body[:size:size], body[size:]
			}
			return lists, nil
		}
		length, size := binary.Uvarint(body)
		if size <= 0 || length > uint64(len(body)) || len(sizes) == ConversationWordGroup || total+int(length) > len(body)-size {
			return nil, errConversationPack("lists")
		}
		sizes, body = append(sizes, int(length)), body[size:]
		total += int(length)
	}
}

// ConversationEvents is a set of the events of a pack.
type ConversationEvents []uint64

func (s ConversationEvents) addList(list []byte) error {
	next := uint64(0)
	for len(list) > 0 {
		var after uint64
		var size int
		if after = uint64(list[0]); after < 0x80 {
			size = 1
		} else if after, size = binary.Uvarint(list); size <= 0 {
			return errConversationPack("lists")
		}
		event := next + after
		if event>>6 >= uint64(len(s)) {
			return errConversationPack("lists")
		}
		s[event>>6] |= 1 << (event & 63)
		next, list = event+1, list[size:]
	}
	return nil
}

// Of lists the events of the set that are the document's, by their place in
// it.
func (s ConversationEvents) Of(doc PackedConversation) []int {
	var events []int
	end := doc.First + doc.Events
	for word := doc.First >> 6; word < len(s) && word<<6 < end; word++ {
		for set := s[word]; set != 0; set &= set - 1 {
			if event := word<<6 + bits.TrailingZeros64(set); event >= doc.First && event < end {
				events = append(events, event-doc.First)
			}
		}
	}
	return events
}

// conversationNeedleGroups is how many groups of lists are read for a needle
// when another one of the query tells the events apart as well.
const conversationNeedleGroups = 256

// Words finds the words of the pack the query needs: for each needle that is
// used, their numbers. Any of the needles would do, since the text of what is
// found is read when there are several, so the one that has the fewest words
// is always used, and the others when they are not in too many groups. Where
// the pack has the joints of its documents, these are used instead: they are
// in one short list each. One alone shares its list with too many others, and
// is used with one needle. It answers false when the pack holds nothing of the
// query.
func (q ConversationWordQuery) Words(pack *ConversationPack) ([][]int, bool) {
	if q.word != nil {
		words, _ := pack.WordsOf(*q.word, len(pack.starts))
		return words, len(words) > 0
	}
	var used [][]int
	if pack.jointed && len(q.joints) > 0 {
		for _, list := range q.joints {
			word, some := pack.joint(list)
			if !some {
				return nil, false
			}
			used = append(used, []int{word})
		}
		if len(used) > 1 {
			return used, true
		}
		words := q.fewest(pack)
		return append(used, words), len(words) > 0
	}
	for _, needle := range q.needles {
		words, fits := pack.find(needle, conversationNeedleGroups)
		if fits && len(words) == 0 {
			return nil, false
		}
		if fits {
			used = append(used, words)
		}
	}
	if len(used) > 0 {
		return used, true
	}
	words := q.fewest(pack)
	return [][]int{words}, len(words) > 0
}

// fewest finds the words for the needle that has the fewest in the pack.
func (q ConversationWordQuery) fewest(pack *ConversationPack) []int {
	var fewest []int
	for number, needle := range q.needles {
		if words, _ := pack.find(needle, len(pack.starts)); number == 0 || len(words) < len(fewest) {
			fewest = words
		}
	}
	return fewest
}

// WordGroups lists the groups the words are in, in their order.
func WordGroups(needles [][]int) []int {
	var groups []int
	for _, words := range needles {
		for _, word := range words {
			groups = append(groups, word/ConversationWordGroup)
		}
	}
	slices.Sort(groups)
	return slices.Compact(groups)
}

// Match is the events that have one of the words of each needle. lists gives
// the group of lists asked for.
func (p *ConversationPack) Match(needles [][]int, lists func(group int) ([]byte, error)) (ConversationEvents, error) {
	var matched ConversationEvents
	for _, words := range needles {
		found := make(ConversationEvents, (p.Events()+63)/64)
		var group [][]byte
		read := -1
		for _, word := range words {
			if number := word / ConversationWordGroup; number != read {
				body, err := lists(number)
				if err != nil {
					return nil, err
				}
				if group, err = conversationGroupLists(body); err != nil {
					return nil, err
				}
				read = number
			}
			if word%ConversationWordGroup >= len(group) {
				return nil, errConversationPack("lists")
			}
			if err := found.addList(group[word%ConversationWordGroup]); err != nil {
				return nil, err
			}
		}
		if matched == nil {
			matched = found
			continue
		}
		for index := range matched {
			matched[index] &= found[index]
		}
	}
	return matched, nil
}

// The marks of a group of events are written one after another: what the
// event says, and its time as milliseconds after the time before it. A time
// that this does not give back exactly is written as it is.
const (
	markAgent = 1 << iota
	markAuthor
	markTime
	markTimeText
	markUnread
)

type conversationMarkWriter struct {
	groups [][]byte
	group  []byte
	count  int
	last   int64
}

func (w *conversationMarkWriter) add(mark ConversationMark) {
	if w.count > 0 && w.count%ConversationMarkGroup == 0 {
		w.groups, w.group, w.last = append(w.groups, slices.Clone(w.group)), w.group[:0], 0
	}
	w.count++
	says := byte(0)
	if mark.Agent {
		says |= markAgent
	}
	if mark.Unread {
		says |= markUnread
	}
	if mark.Author != "" {
		says |= markAuthor
	}
	exact := false
	if mark.At != nil {
		at := mark.At.UnixMilli()
		if exact = time.UnixMilli(at).UTC() == *mark.At; exact {
			says |= markTime
		} else {
			says |= markTimeText
		}
	}
	w.group = append(w.group, says)
	if mark.Author != "" {
		w.group = append(binary.AppendUvarint(w.group, uint64(len(mark.Author))), mark.Author...)
	}
	switch {
	case exact:
		at := mark.At.UnixMilli()
		w.group, w.last = binary.AppendVarint(w.group, at-w.last), at
	case mark.At != nil:
		text := mark.At.Format(time.RFC3339Nano)
		w.group = append(binary.AppendUvarint(w.group, uint64(len(text))), text...)
	}
}

func (w *conversationMarkWriter) finish() [][]byte {
	if w.count == 0 {
		return nil
	}
	return append(w.groups, w.group)
}

// ReadConversationMarks reads a group of marks.
func ReadConversationMarks(group []byte) ([]ConversationMark, error) {
	marks := make([]ConversationMark, 0, ConversationMarkGroup)
	last := int64(0)
	text := func() (string, bool) {
		length, size := binary.Uvarint(group)
		if size <= 0 || length > uint64(len(group)-size) {
			return "", false
		}
		read := string(group[size : size+int(length)])
		group = group[size+int(length):]
		return read, true
	}
	for len(group) > 0 {
		says, mark, ok := group[0], ConversationMark{}, true
		group = group[1:]
		mark.Agent, mark.Unread = says&markAgent != 0, says&markUnread != 0
		if says&markAuthor != 0 {
			if mark.Author, ok = text(); !ok {
				return nil, errConversationPack("marks")
			}
		}
		switch {
		case says&markTime != 0:
			after, size := binary.Varint(group)
			if size <= 0 {
				return nil, errConversationPack("marks")
			}
			last, group = last+after, group[size:]
			at := time.UnixMilli(last).UTC()
			mark.At = &at
		case says&markTimeText != 0:
			written, ok := text()
			at, err := time.Parse(time.RFC3339Nano, written)
			if !ok || err != nil {
				return nil, errConversationPack("marks")
			}
			mark.At = &at
		}
		marks = append(marks, mark)
	}
	return marks, nil
}

// ConversationPackSource is a pack with all its lists and marks.
type ConversationPackSource struct {
	Pack         *ConversationPack
	Lists, Marks [][]byte
}

// MergeConversationPacks makes one pack of several, of the documents that are
// kept, each once. A word only the others held is not in it.
func MergeConversationPacks(sources []ConversationPackSource, keep func(ContentHash) bool) (ConversationPackParts, error) {
	var docs []PackedConversation
	var marks conversationMarkWriter
	// shifts says of each source where its documents begin in the pack made,
	// or -1.
	shifts := make([][]int, len(sources))
	events, merged := 0, map[ContentHash]struct{}{}
	for number, source := range sources {
		shifts[number] = make([]int, len(source.Pack.Docs))
		group, read := []ConversationMark(nil), -1
		for index, doc := range source.Pack.Docs {
			if _, twice := merged[doc.Doc]; twice || !keep(doc.Doc) {
				shifts[number][index] = -1
				continue
			}
			merged[doc.Doc] = struct{}{}
			shifts[number][index] = events
			docs = append(docs, PackedConversation{Doc: doc.Doc, First: events, Events: doc.Events})
			events += doc.Events
			for event := doc.First; event < doc.First+doc.Events; event++ {
				if at := event / ConversationMarkGroup; at != read {
					if at >= len(source.Marks) {
						return ConversationPackParts{}, errConversationPack("marks")
					}
					var err error
					if group, err = ReadConversationMarks(source.Marks[at]); err != nil {
						return ConversationPackParts{}, err
					}
					read = at
				}
				if event%ConversationMarkGroup >= len(group) {
					return ConversationPackParts{}, errConversationPack("marks")
				}
				marks.add(group[event%ConversationMarkGroup])
			}
		}
	}
	readers := make([]conversationListReader, len(sources))
	for number, source := range sources {
		readers[number] = conversationListReader{left: strings.TrimPrefix(source.Pack.words, "\n"), groups: source.Lists}
		if err := readers[number].advance(); err != nil {
			return ConversationPackParts{}, err
		}
	}
	var made conversationPackWriter
	for {
		word, more := "", false
		for _, reader := range readers {
			if reader.ok && (!more || reader.word < word) {
				word, more = reader.word, true
			}
		}
		if !more {
			return made.parts(docs, marks.finish()), nil
		}
		var list conversationWordList
		for number := range readers {
			reader := &readers[number]
			if !reader.ok || reader.word != word {
				continue
			}
			if err := moveConversationList(&list, reader.list, sources[number].Pack.Docs, shifts[number]); err != nil {
				return ConversationPackParts{}, err
			}
			if err := reader.advance(); err != nil {
				return ConversationPackParts{}, err
			}
		}
		if len(list.body) > 0 {
			made.word(word, list.body)
		}
	}
}

// moveConversationList adds the events of a list to one of the pack made.
func moveConversationList(to *conversationWordList, list []byte, docs []PackedConversation, shifts []int) error {
	next, doc := 0, 0
	for len(list) > 0 {
		after, size := binary.Uvarint(list)
		if size <= 0 || after > 1<<30 {
			return errConversationPack("lists")
		}
		event := next + int(after)
		next, list = event+1, list[size:]
		for doc < len(docs) && event >= docs[doc].First+docs[doc].Events {
			doc++
		}
		if doc == len(docs) {
			return errConversationPack("lists")
		}
		if shifts[doc] >= 0 {
			to.add(int32(shifts[doc] + event - docs[doc].First))
		}
	}
	return nil
}

// conversationListReader goes through the words of a pack and their lists.
type conversationListReader struct {
	left   string
	groups [][]byte
	group  [][]byte
	at     int
	word   string
	list   []byte
	ok     bool
}

func (r *conversationListReader) advance() error {
	end := strings.IndexByte(r.left, '\n')
	if r.ok = end >= 0; !r.ok {
		return nil
	}
	r.word, r.left = r.left[:end], r.left[end+1:]
	if r.at == len(r.group) {
		if len(r.groups) == 0 {
			return errConversationPack("lists")
		}
		var err error
		if r.group, err = conversationGroupLists(r.groups[0]); err != nil {
			return err
		}
		if r.groups, r.at = r.groups[1:], 0; len(r.group) == 0 {
			return errConversationPack("lists")
		}
	}
	r.list = r.group[r.at]
	r.at++
	return nil
}
