package domain

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Finding a text in conversations by their words. A search finds every event
// whose text holds the query, wherever it begins or ends: "arse" is found in
// "parser". An index of the parts of all texts that answers this is as large
// as the texts. The words of a repository are few, though, whatever is
// written with them, so a pack lists each word once, with the events that
// hold it: the query is looked for in the list of words, and the events of
// the words found are the ones that may hold it.
//
// A text is cut into runs of one class of character each: the characters of
// words, those of scripts written without spaces, and symbols. Space is in
// none. The query is cut the same way. Its runs, but for the first and the
// last, are whole runs of any text that holds it; the first ends a run of the
// text, and the last begins one. When the query is one run, it is anywhere in
// a run of the text.
//
// That an event has two words does not say that they are next to each other,
// and most events that have two frequent words hold them apart. So a pack
// also lists the joints of a text: where a word ends and the next one begins,
// the last characters of the one, all that is between them and the first
// characters of the other. There are too many of them to list each by itself.
// They share a fixed number of lists, and two kinds of a joint, which are in
// different lists, tell events apart that one of them does not.

const (
	wordClassSpace = iota
	wordClassWord
	wordClassScript
	wordClassSymbol
)

const (
	// conversationWordRunes is how long a word of a pack is at most. A longer
	// run is listed as pieces of that length that overlap by half, so that
	// what is at most half as long is whole in one of them.
	conversationWordRunes = 64
	conversationWordHalf  = conversationWordRunes / 2
	// conversationScriptGram is how many characters a word of a script
	// without spaces has: each run is listed as all its pairs.
	conversationScriptGram = 2
	// ConversationWordGroup is how many words, in their order, the lists are
	// kept together for.
	ConversationWordGroup = 32
	// ConversationMarkGroup is how many events the marks are kept together
	// for.
	ConversationMarkGroup = 256
	// conversationJointShort and conversationJointLong are how many
	// characters of the words on both sides the two kinds of a joint have.
	conversationJointShort = 2
	conversationJointLong  = 3
	// conversationJointLists is how many lists the joints share.
	conversationJointLists = 1 << 16
	// conversationJointsUsed is how many of the joints of a query are looked
	// for. More tell nothing more.
	conversationJointsUsed = 3
	// conversationJointed is the word of a pack that lists the first event of
	// each document whose joints it has, and the first character of the words
	// that name the lists of joints. No word of a text has it, and all of them
	// come after it.
	conversationJointed = "\x01"
	// conversationWordSample: of every so many bytes of the words of a pack one
	// is counted, for which bytes they have least.
	conversationWordSample = 127
)

func wordClass(r rune) int {
	if r < utf8.RuneSelf {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r >= 'A' && r <= 'Z', r == '_':
			return wordClassWord
		case r <= ' ', r == 0x7f:
			return wordClassSpace
		}
		return wordClassSymbol
	}
	switch {
	case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar):
		return wordClassScript
	case unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r):
		return wordClassWord
	case unicode.IsSpace(r), unicode.IsControl(r):
		return wordClassSpace
	}
	return wordClassSymbol
}

// wordRuns calls visit for each run of the text, in order. text[start:end] is
// the run, and runes how many characters it has.
func wordRuns(text string, visit func(start, end, runes, class int)) {
	start, runes, class := 0, 0, wordClassSpace
	for at, r := range text {
		next := wordClass(r)
		if next != class {
			if class != wordClassSpace {
				visit(start, at, runes, class)
			}
			start, runes, class = at, 0, next
		}
		runes++
	}
	if class != wordClassSpace {
		visit(start, len(text), runes, class)
	}
}

// conversationWords calls visit for each word a pack lists for a text in
// lower case; a word may come more than once. One symbol alone is not listed:
// it is in most texts.
func conversationWords(text string, visit func(word string)) {
	wordRuns(text, func(start, end, runes, class int) {
		run := text[start:end]
		switch {
		case class == wordClassSymbol && runes == 1:
		case class == wordClassScript && runes > conversationScriptGram:
			for from := 0; runes >= conversationScriptGram; runes-- {
				visit(run[from:runeEnd(run, from, conversationScriptGram)])
				from = runeEnd(run, from, 1)
			}
		case runes > conversationWordRunes && class != wordClassScript:
			from := 0
			for ; runes > conversationWordRunes; runes -= conversationWordHalf {
				visit(run[from:runeEnd(run, from, conversationWordRunes)])
				from = runeEnd(run, from, conversationWordHalf)
			}
			// The last piece ends where the run does.
			back := len(run)
			for range conversationWordRunes {
				_, size := utf8.DecodeLastRuneInString(run[:back])
				back -= size
			}
			visit(run[back:])
		default:
			visit(run)
		}
	})
}

// conversationJoints calls visit for each list of joints a text is in; a list
// may come more than once.
func conversationJoints(text string, visit func(list int)) {
	before, end := "", 0
	wordRuns(text, func(from, to, _, class int) {
		if class == wordClassSymbol {
			return
		}
		run := text[from:to]
		if before != "" {
			visit(conversationJoint(before, text[end:from], run, conversationJointLong))
			visit(conversationJoint(before, text[end:from], run, conversationJointShort))
		}
		before, end = run, to
	})
}

// conversationJoint is the list a joint of the kind is in that has this many
// characters of both words.
func conversationJoint(before, between, after string, runes int) int {
	begins := len(before)
	for range runes {
		_, size := utf8.DecodeLastRuneInString(before[:begins])
		begins -= size
	}
	hash := (uint64(14695981039346656037) ^ uint64(runes)) * 1099511628211
	for _, part := range [...]string{before[begins:], between, after[:runeEnd(after, 0, runes)]} {
		for index := range len(part) {
			hash = (hash ^ uint64(part[index])) * 1099511628211
		}
	}
	return int((hash ^ hash>>32) % conversationJointLists)
}

// conversationJointWord is the word of a pack that names a list of joints.
// The words come in the order of the lists. Their bytes after the first are
// ones that no character begins with, so that nothing that is looked for in the
// words of a pack is found in one of these, by a server that does not know them
// either.
func conversationJointWord(list int) string {
	const later = 1 << 6
	return conversationJointed + string([]byte{0x80 + byte(list/later/later), 0x80 + byte(list/later%later), 0x80 + byte(list%later)})
}

// runeEnd is where count characters of the text after from end.
func runeEnd(text string, from, count int) int {
	for ; count > 0 && from < len(text); count-- {
		_, size := utf8.DecodeRuneInString(text[from:])
		from += size
	}
	return from
}

// ConversationWordQuery is a query as the words of a pack are searched for it.
type ConversationWordQuery struct {
	// needles are looked for in the list of the words, in which a line break
	// is before and after each word. An event that holds the query has a word
	// for every one of them.
	needles []string
	// joints are the lists of joints that an event that holds the query is in,
	// the ones that tell most first.
	joints []int
	// word is looked for in place of the needles, when there is one.
	word *SearchWord
	// Whole says that the opposite holds as well: every event that has a word
	// for the one needle holds the query. Otherwise its text is read.
	Whole bool
}

// Joined says that the query has two words next to each other, so that a pack
// with joints tells of nearly every event whether it holds the query.
func (q ConversationWordQuery) Joined() bool { return len(q.joints) > 0 }

// NewConversationWordQuery cuts a normalized query. It answers false for one
// that no word can tell anything about, a few symbols with space between
// them.
func NewConversationWordQuery(query string) (ConversationWordQuery, bool) {
	type run struct {
		text                     string
		start, end, runes, class int
	}
	var runs []run
	wordRuns(query, func(start, end, runes, class int) {
		runs = append(runs, run{query[start:end], start, end, runes, class})
	})
	var made ConversationWordQuery
	for index, part := range runs {
		first, last := index == 0, index == len(runs)-1
		switch {
		case part.class == wordClassSymbol && part.runes == 1:
			if len(runs) == 1 {
				return ConversationWordQuery{}, false
			}
		case part.class == wordClassScript && part.runes >= conversationScriptGram:
			for from, left := 0, part.runes; left >= conversationScriptGram; left-- {
				made.needles = append(made.needles, part.text[from:runeEnd(part.text, from, conversationScriptGram)])
				from = runeEnd(part.text, from, 1)
			}
			made.Whole = len(runs) == 1 && part.runes == conversationScriptGram
		case part.class == wordClassScript:
			made.needles = append(made.needles, part.text)
			made.Whole = len(runs) == 1
		case part.runes > conversationWordHalf:
			made.needles = append(made.needles, part.text[:runeEnd(part.text, 0, conversationWordHalf)])
		default:
			needle := part.text
			if !first {
				needle = "\n" + needle
			}
			if !last {
				needle += "\n"
			}
			made.needles = append(made.needles, needle)
			made.Whole = len(runs) == 1
		}
	}
	if len(made.needles) == 0 {
		return ConversationWordQuery{}, false
	}
	// The word before a joint is whole in every text that holds the query,
	// unless it begins the query, and the word after it, unless it ends it. Of
	// a word that is not, as many characters are known as the query has.
	for _, runes := range [...]int{conversationJointLong, conversationJointShort} {
		before := -1
		for index, part := range runs {
			if part.class == wordClassSymbol {
				continue
			}
			if before >= 0 && (before > 0 || runs[before].runes >= runes) && (index < len(runs)-1 || part.runes >= runes) {
				made.joints = append(made.joints, conversationJoint(runs[before].text, query[runs[before].end:part.start], part.text, runes))
			}
			before = index
		}
	}
	made.joints = made.joints[:min(len(made.joints), conversationJointsUsed)]
	return made, true
}

// PackedConversation is one conversation document of a pack: the events of
// the pack from First on, as many as Events, are its own, in their order.
// Jointed says that the pack has the joints of its texts.
type PackedConversation struct {
	Doc           ContentHash
	First, Events int
	Jointed       bool
}

// ConversationPack is what a pack holds but for the lists and marks, which
// are read by their groups. It is never changed once it is made.
type ConversationPack struct {
	Docs []PackedConversation
	// words is every word in byte order, with a line break before and after
	// each, and starts where each group of words begins in it. The words of
	// the texts begin at plain: the ones before it name lists of joints.
	words  string
	starts []int
	plain  int
	// jointed says that every document is.
	jointed bool
	// often is how often each byte is in a sample of the words (next).
	often [256]int32
}

// Events is how many events the documents of the pack have together.
func (p *ConversationPack) Events() int {
	if len(p.Docs) == 0 {
		return 0
	}
	last := p.Docs[len(p.Docs)-1]
	return last.First + last.Events
}

// WordGroups is how many groups of lists the pack has.
func (p *ConversationPack) WordGroups() int { return len(p.starts) }

// Size is about how much memory the pack takes.
func (p *ConversationPack) Size() int { return 128 + 128*len(p.Docs) + len(p.words) + 8*len(p.starts) }

// joint is the number of the word that names a list of joints. It answers
// false when no event is in that list.
func (p *ConversationPack) joint(list int) (int, bool) {
	word := conversationJointWord(list)
	words := p.between(word, word+"\n")
	if len(words) == 0 {
		return 0, false
	}
	return words[0], true
}

// next is where the needle is in the words from a place on, or -1. All words
// are gone through for one that no text has, up to 32 MiB of them. So what is
// looked for is the byte of the needle that the words have least: strings.Index
// begins with the first, whichever that is, and takes about three times as long.
func (p *ConversationPack) next(needle string, from int) int {
	rare := 0
	for at := range len(needle) {
		if p.often[needle[at]] < p.often[needle[rare]] {
			rare = at
		}
	}
	for at := from + rare; at < len(p.words); at++ {
		skip := strings.IndexByte(p.words[at:], needle[rare])
		if skip < 0 {
			break
		}
		at += skip
		if strings.HasPrefix(p.words[at-rare:], needle) {
			return at - rare
		}
	}
	return -1
}

// find lists the words that hold the needle, by their number, as long as they
// are in at most a number of groups; it answers false when they are in more.
func (p *ConversationPack) find(needle string, groups int) (words []int, fits bool) {
	group, from, seen, last := 0, 0, 0, -1
	for at := p.plain; at < len(p.words); {
		next := p.next(needle, at)
		if next < 0 {
			break
		}
		// The word the needle is in: a needle that begins with the break
		// before a word is in that word.
		inside := next
		if needle[0] == '\n' {
			inside++
		}
		if group+1 < len(p.starts) && p.starts[group+1] < inside {
			group += sort.SearchInts(p.starts[group+1:], inside)
			from, seen = p.starts[group], 0
		}
		seen += strings.Count(p.words[from:inside], "\n")
		from = inside
		if group != last {
			if groups--; groups < 0 {
				return nil, false
			}
			last = group
		}
		words = append(words, group*ConversationWordGroup+seen-1)
		end := strings.IndexByte(p.words[inside:], '\n')
		if end < 0 {
			break
		}
		at = inside + end
	}
	return words, true
}
