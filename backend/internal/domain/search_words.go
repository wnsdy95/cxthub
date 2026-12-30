package domain

import (
	"math/bits"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Searching by separate words. What people and agents ask for is mostly there,
// but not in the words' order, or in another form. When nothing holds a query
// as one phrase, it is cut as the texts of a pack are, what tells nothing is
// left out, and each word is looked for by itself: at the beginning of a word,
// without its ending. No dictionary is used, so only the forms of a word that
// begin alike are found.

const (
	// searchWordsMost is how many words of a query are looked for.
	searchWordsMost = 8
	// searchWordStem is how many letters an English word keeps at least when
	// its ending is cut, and searchWordStemHangul how many syllables a Korean
	// one keeps.
	searchWordStem       = 4
	searchWordStemHangul = 2
	// searchWordShort is how long a word is at most that is looked for whole:
	// too many words begin with so few letters.
	searchWordShort = 3
	// searchWordPartsMost is how many parts of a name are looked for.
	searchWordPartsMost = 6
	// searchWordNumber is how much of a commit's number a word has at least to
	// name it: seven digits are what Git prints.
	searchWordNumber = 7
)

// commonSearchWords are the words that tell nothing about what is looked for.
var commonSearchWords = func() map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.Fields("a an the and or if as is are was were be been it its this that these those there of in on at to for from with by into about i we " +
		"you he she they my our your me us do does did can could should would will has have had what when where which who why how so than " +
		"then not no s t re ve ll don \uadf8 \uc774 \uc800 \uac83 \uc218 \ub54c \ub4f1 \ubc0f \uc65c \ubb50 \ubb34\uc5c7 \uc5b4\ub5bb\uac8c " +
		"\uc5b4\ub514 \uc5b8\uc81c \ub204\uac00 \uc5b4\ub5a4 \ubc29\ubc95 \ub610\ub294 \uadf8\ub9ac\uace0 \ub300\ud55c \uad00\ub828") {
		words[word] = true
	}
	return words
}()

// searchEndings are the English endings that are cut, and searchEndingsHangul
// the Korean particles and verb endings; the first one that fits is.
var searchEndings = []string{"ies", "ied", "ing", "es", "ed", "s"}

var searchEndingsHangul = strings.Fields("\uc5d0\uc11c\ub294 \uc5d0\uc11c\ub3c4 \uc73c\ub85c\ub294 \uc73c\ub85c\ub3c4 \ud569\ub2c8\ub2e4 \ub429\ub2c8\ub2e4 \uc5d0\uc11c " +
	"\uc73c\ub85c \uc5d0\ub294 \uc5d0\ub3c4 \uc5d0\uac8c \uae4c\uc9c0 \ubd80\ud130 \ucc98\ub7fc \ubcf4\ub2e4 \ud558\ub294 \ud558\uae30 " +
	"\ud558\uba74 \ud558\uace0 \ud574\uc11c \ud588\ub2e4 \ud588\ub358 \ub418\ub294 \ub41c\ub2e4 \ub418\uba74 \ub418\uc5b4 \uc740 \ub294 " +
	"\uc774 \uac00 \uc744 \ub97c \uc758 \uc5d0 \ub85c \uc640 \uacfc \ub3c4 \ub9cc \ub4e4 \uc694 \ud55c \ud560 \ud574 \ub41c \ub420")

// searchDoubled are the letters English writes twice before an ending.
const searchDoubled = "bdglmnprt"

type searchWordPlace int

const (
	// searchWordBegins is looked for at the beginning of a word,
	// searchWordWhole as a whole word, and searchWordAnywhere inside words as
	// well. Korean is written without a space behind a short word or a number,
	// so a syllable ends one as a space does ("CI\uac00", "0210\uc744").
	searchWordBegins searchWordPlace = iota
	searchWordWhole
	searchWordAnywhere
	// searchWordExact is looked for as a whole word that has one of its
	// endings and nothing behind it.
	searchWordExact
)

// firstSyllable and lastSyllable are the first and the last of the Korean
// syllables.
const firstSyllable, lastSyllable = '\uac00', '\ud7a3'

// SearchWord is one word of a query, and how it is looked for.
type SearchWord struct {
	text string
	// ending is what was cut of the word as it was asked, and endings are
	// those searchWordExact is looked for with.
	ending  string
	endings []string
	place   searchWordPlace
	// script is a run of characters written without spaces. The words of a
	// pack are its pairs.
	script bool
	// parts are looked for in place of the word: a text has the word when it
	// has all of them.
	parts []SearchWord
	// run is the word as it was asked, for its parts.
	run string
}

// NewSearchWords cuts a query, as it was asked, into the words to look for. It
// answers none for one of symbols alone.
func NewSearchWords(raw string) []SearchWord {
	var telling, common []SearchWord
	seen := map[string]bool{}
	wordRuns(raw, func(start, end, _, class int) {
		if class == wordClassSymbol {
			return
		}
		word, tells := newSearchWord(raw[start:end], class)
		if seen[word.text] {
			return
		}
		seen[word.text] = true
		if tells {
			telling = append(telling, word)
		} else {
			common = append(common, word)
		}
	})
	if len(telling) == 0 {
		telling = common
	}
	return telling[:min(len(telling), searchWordsMost)]
}

func newSearchWord(run string, class int) (word SearchWord, tells bool) {
	low := strings.ToLower(run)
	word = SearchWord{text: low, run: run}
	if class == wordClassScript {
		word.place, word.script = searchWordAnywhere, true
	} else {
		// A particle may be behind any word, and what is left without it says
		// how that is looked for.
		if last, _ := utf8.DecodeLastRuneInString(low); unicode.Is(unicode.Hangul, last) {
			keep := searchWordStemHangul
			if first, _ := utf8.DecodeRuneInString(low); !unicode.Is(unicode.Hangul, first) {
				keep = 1
			}
			word.text = cutSearchEnding(low, searchEndingsHangul, keep)
		}
		letters, digits, hangul := true, true, false
		for _, r := range word.text {
			letters = letters && r >= 'a' && r <= 'z'
			digits = digits && unicode.IsDigit(r)
			hangul = hangul || unicode.Is(unicode.Hangul, r)
		}
		if letters {
			word.text = cutSearchEnding(word.text, searchEndings, searchWordStem)
		}
		if digits || !hangul && utf8.RuneCountInString(word.text) <= searchWordShort {
			word.place = searchWordWhole
		}
	}
	word.ending = low[len(word.text):]
	if end := runeEnd(word.text, 0, conversationWordHalf); end < len(word.text) {
		// A longer run is in the pack in pieces.
		word.text, word.ending = word.text[:end], ""
		if word.place == searchWordWhole {
			word.place = searchWordBegins
		}
	}
	return word, !commonSearchWords[low] && !commonSearchWords[word.text]
}

// cutSearchEnding cuts the first of the endings that leaves enough of the
// word.
func cutSearchEnding(word string, endings []string, keep int) string {
	for _, ending := range endings {
		stem, cut := strings.CutSuffix(word, ending)
		if !cut || utf8.RuneCountInString(stem) < keep {
			continue
		}
		// "process", "status" and "analysis" are no plurals, "exceed" is not
		// the past of anything, and "nothing" is no verb.
		if ending == "s" && strings.ContainsAny(stem[len(stem)-1:], "sui") || ending == "ed" && strings.HasSuffix(stem, "e") || ending == "ing" && strings.HasSuffix(stem, "th") {
			continue
		}
		// "committed" and "planning" have the last letter twice.
		if last := len(stem) - 1; (ending == "ing" || ending == "ed") && last >= keep && stem[last] == stem[last-1] && strings.IndexByte(searchDoubled, stem[last]) >= 0 {
			return stem[:last]
		}
		return stem
	}
	return word
}

// Looser are the ways to look for a word that is nowhere: inside other words,
// when that is asked for, and by its parts. A short word or a number has none.
func (w SearchWord) Looser(inside bool) []SearchWord {
	if w.place != searchWordBegins || len(w.parts) > 0 {
		return nil
	}
	var looser []SearchWord
	if inside {
		way := w
		way.place = searchWordAnywhere
		looser = append(looser, way)
	}
	if parts := w.cut(); len(parts) > 1 {
		looser = append(looser, SearchWord{text: w.text, parts: parts})
	}
	return looser
}

// cut answers the parts of a name such as parseConfig_file, or the two halves
// of a longer Korean word: most of those are two words written as one.
func (w SearchWord) cut() []SearchWord {
	var pieces []string
	begins := 0
	runes := []rune(w.run)
	for at := 1; at <= len(runes); at++ {
		if at < len(runes) && runes[at] != '_' && runes[at-1] != '_' &&
			!(unicode.IsUpper(runes[at]) && (!unicode.IsUpper(runes[at-1]) || at+1 < len(runes) && unicode.IsLower(runes[at+1]))) {
			continue
		}
		pieces, begins = append(pieces, strings.Trim(string(runes[begins:at]), "_")), at
	}
	if stem := []rune(w.text); len(pieces) == 1 && len(stem) >= 2*searchWordStemHangul && !slices.ContainsFunc(stem, func(r rune) bool { return !unicode.Is(unicode.Hangul, r) }) {
		pieces = []string{string(stem[:len(stem)/2]), string(stem[len(stem)/2:])}
	}
	var parts []SearchWord
	for _, piece := range pieces {
		if utf8.RuneCountInString(piece) > 1 && len(parts) < searchWordPartsMost {
			part, _ := newSearchWord(piece, wordClassWord)
			parts = append(parts, part)
		}
	}
	return parts
}

// Fewer are the ways to look for a word that too many others begin with: as a
// word by itself, with the common endings as well, then without its ending and
// with it, and then only as it was asked. There are none for what is looked
// for inside words.
func (w SearchWord) Fewer() []SearchWord {
	if w.place == searchWordAnywhere {
		return nil
	}
	asked, common := []string{"", w.ending}, searchEndingsHangul
	if last := w.text[len(w.text)-1]; w.place == searchWordBegins && last >= 'a' && last <= 'z' {
		common = slices.Concat(common, searchEndings, []string{"d", "e", "y", "ying"})
		if strings.IndexByte(searchDoubled, last) >= 0 {
			common = append(common, string(last)+"ed", string(last)+"ing")
		}
	}
	w.place = searchWordExact
	fewer := make([]SearchWord, 0, 3)
	for _, endings := range [][]string{slices.Concat(asked, common), asked, asked[1:]} {
		w.endings = endings
		fewer = append(fewer, w)
	}
	return fewer
}

// Parts are what is looked for in place of the word, each by itself: the parts
// of a name, or the word.
func (w SearchWord) Parts() []SearchWord {
	if len(w.parts) > 0 {
		return w.parts
	}
	return []SearchWord{w}
}

// Pairs is how many words of a pack a run of characters written without spaces
// is looked for by, or 0 for any other word.
func (w SearchWord) Pairs() int {
	if !w.script {
		return 0
	}
	return utf8.RuneCountInString(w.text) + 1 - conversationScriptGram
}

// SearchWordTexts is what is looked for with the words, each text once.
func SearchWordTexts(words []SearchWord) []string {
	var texts []string
	for _, word := range words {
		held := []string{word.text}
		if len(word.parts) > 0 {
			held = SearchWordTexts(word.parts)
		}
		for _, text := range held {
			if !slices.Contains(texts, text) {
				texts = append(texts, text)
			}
		}
	}
	return texts
}

// next is where the word is in the text, in lower case, from a place on, or
// -1. It is not for a word with parts.
func (w SearchWord) next(text string, from int) int {
	for {
		at := strings.Index(text[from:], w.text)
		if at < 0 {
			return -1
		}
		at += from
		if w.place == searchWordAnywhere {
			return at
		}
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		if (at == 0 || wordClass(before) != wordClassWord) && w.ends(text[at+len(w.text):]) {
			return at
		}
		from = at + len(w.text)
	}
}

// ends reports whether the word is one with this behind it.
func (w SearchWord) ends(rest string) bool {
	if w.place == searchWordExact {
		if end := strings.IndexFunc(rest, func(r rune) bool { return wordClass(r) != wordClassWord }); end >= 0 {
			rest = rest[:end]
		}
		return slices.Contains(w.endings, rest)
	}
	after, _ := utf8.DecodeRuneInString(rest)
	return w.place == searchWordBegins || rest == "" || wordClass(after) != wordClassWord || after >= firstSyllable && after <= lastSyllable
}

// Held reports whether the text, in lower case, has the word.
func (w SearchWord) Held(text string) bool {
	for _, part := range w.parts {
		if !part.Held(text) {
			return false
		}
	}
	return len(w.parts) > 0 || w.next(text, 0) >= 0
}

// NumberBegins reports whether the word is the beginning of a commit's number,
// or all of it.
func (w SearchWord) NumberBegins(sha string) bool {
	return len(w.text) >= searchWordNumber && strings.HasPrefix(sha, w.text)
}

// Number is the number the word is, or -1.
func (w SearchWord) Number() int {
	number, err := strconv.Atoi(w.text)
	if err != nil || w.place != searchWordWhole {
		return -1
	}
	return number
}

// SearchWordsSnippet returns the text around the place with the most different
// words, on one line.
func SearchWordsSnippet(text string, words []SearchWord) string {
	type place struct{ at, word int }
	var places []place
	low := strings.ToLower(text)
	number := 0
	var look func(words []SearchWord)
	look = func(words []SearchWord) {
		for _, word := range words {
			if len(word.parts) > 0 {
				look(word.parts)
				continue
			}
			number++
			for at, found := word.next(low, 0), 0; at >= 0 && found < anchoredSnippetPlaces; at, found = word.next(low, at+len(word.text)), found+1 {
				places = append(places, place{at, number})
			}
		}
	}
	look(words)
	if len(places) == 0 {
		return anchoredSnippetAt(text, low, 0)
	}
	sort.Slice(places, func(i, j int) bool { return places[i].at < places[j].at })
	// Characters are counted once, from each place to the next.
	runes := make([]int, len(places))
	last, count := 0, 0
	for index, place := range places {
		count += utf8.RuneCountInString(low[last:place.at])
		runes[index], last = count, place.at
	}
	best, most := 0, 0
	for from := range places {
		different := uint64(0)
		for to := from; to < len(places) && runes[to] < runes[from]+anchoredSnippetRunes*3/4; to++ {
			different |= 1 << (places[to].word & 63)
		}
		if held := bits.OnesCount64(different); held > most {
			best, most = from, held
		}
	}
	return anchoredSnippetAt(text, low, runes[best])
}

// WordsOf finds the words of the pack a message with the word has, as the
// needles of Match. There are none when no message has it. It answers false
// when their lists are in more groups than given. It is not for a word with
// parts.
func (p *ConversationPack) WordsOf(word SearchWord, groups int) (needles [][]int, fits bool) {
	add := func(words []int) bool {
		needles = append(needles, words)
		return len(words) > 0
	}
	switch {
	case word.script && utf8.RuneCountInString(word.text) >= conversationScriptGram:
		for from := 0; ; from = runeEnd(word.text, from, 1) {
			pair := word.text[from:runeEnd(word.text, from, conversationScriptGram)]
			if !add(p.between(pair, pair+"\n")) {
				return nil, true
			}
			if from+len(pair) == len(word.text) {
				break
			}
		}
	case word.place == searchWordAnywhere:
		words, fits := p.find(word.text, groups)
		if !fits {
			return nil, false
		}
		if !add(words) {
			return nil, true
		}
	case word.place == searchWordWhole:
		if !add(append(p.between(word.text, word.text+"\n"), p.between(word.text+string(firstSyllable), word.text+string(lastSyllable+1))...)) {
			return nil, true
		}
	case word.place == searchWordExact:
		var words []int
		for _, ending := range word.endings {
			words = append(words, p.between(word.text+ending, word.text+ending+"\n")...)
		}
		slices.Sort(words)
		if !add(slices.Compact(words)) {
			return nil, true
		}
	default:
		// No byte of a word comes after this one.
		if !add(p.between(word.text, word.text+"\xff")) {
			return nil, true
		}
	}
	return needles, len(WordGroups(needles)) <= groups
}

// between lists the words of the pack from one text on that come before
// another, by their number.
func (p *ConversationPack) between(from, to string) []int {
	words := make([]int, 0, 8)
	for number, end := p.before(from), p.before(to); number < end; number++ {
		words = append(words, number)
	}
	return words
}

// before counts the words that come before a text in byte order.
func (p *ConversationPack) before(text string) int {
	word := func(at int) string {
		rest := p.words[at+1:]
		return rest[:strings.IndexByte(rest, '\n')]
	}
	group := sort.Search(len(p.starts), func(group int) bool { return word(p.starts[group]) >= text }) - 1
	if group < 0 {
		return 0
	}
	number := group * ConversationWordGroup
	for at := p.starts[group]; at+1 < len(p.words); number++ {
		held := word(at)
		if held >= text {
			break
		}
		at += 1 + len(held)
	}
	return number
}

// First is the first event of the set from one on that comes before another,
// or -1.
func (s ConversationEvents) First(from, end int) int {
	for word := from >> 6; word < len(s) && word<<6 < end; word++ {
		set := s[word]
		if word == from>>6 {
			set &= ^uint64(0) << (from & 63)
		}
		if set == 0 {
			continue
		}
		if event := word<<6 + bits.TrailingZeros64(set); event < end {
			return event
		}
		break
	}
	return -1
}

// CountConversationEvents says of the events that are in some of the sets in
// how many: the answer at a place holds those that are in one set more than
// the place. A set may be nil.
func CountConversationEvents(sets []ConversationEvents) []ConversationEvents {
	size := 0
	for _, set := range sets {
		size = max(size, len(set))
	}
	counted := make([]ConversationEvents, len(sets))
	for index := range counted {
		counted[index] = make(ConversationEvents, size)
	}
	// First in how many at least.
	for number, set := range sets {
		for word, events := range set {
			for count := number; count > 0; count-- {
				counted[count][word] |= counted[count-1][word] & events
			}
			counted[0][word] |= events
		}
	}
	for count := 0; count+1 < len(counted); count++ {
		for word := range counted[count] {
			counted[count][word] &^= counted[count+1][word]
		}
	}
	return counted
}

// NewConversationShortQuery is NewConversationWordQuery for a query of two
// characters, which most words hold somewhere. Two letters or digits are looked
// for as a whole word, and then it answers that word as well. What is not one
// run is not looked for.
func NewConversationShortQuery(query string) (made ConversationWordQuery, whole []SearchWord, tells bool) {
	made, tells = NewConversationWordQuery(query)
	if !tells || !made.Whole {
		return ConversationWordQuery{}, nil, false
	}
	// "5\ub85c" is looked for as it is, not without its particle.
	if words := NewSearchWords(query); len(words) == 1 && words[0].place == searchWordWhole && words[0].text == query {
		made.needles, made.word, whole = nil, &words[0], words
	}
	return made, whole, true
}
