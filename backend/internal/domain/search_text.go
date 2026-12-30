package domain

import (
	"math/bits"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SearchText is a text a query or its words are looked for in. The text of a
// hit may be long, as the summary a coding tool writes of a whole conversation
// is: it is put in lower case once, and what is shown of it is cut out where the
// words are, without going through the rest again.
type SearchText struct {
	text, low string
	// level says that each character has as many bytes in lower case, so that a
	// place in the one is the same in the other. Few characters have not.
	level bool
}

// NewSearchText puts a text in lower case, as strings.ToLower does. That looks
// up each character of a text that is not all ASCII, which takes several times
// as long for one that has no capitals, as most have not.
func NewSearchText(text string) SearchText {
	made, written := SearchText{text: text, low: text, level: true}, 0
	var low strings.Builder
	for at := 0; at < len(text); {
		r, size := rune(text[at]), 1
		if r >= utf8.RuneSelf {
			r, size = utf8.DecodeRuneInString(text[at:])
		}
		small := r
		switch {
		case r >= 'A' && r <= 'Z':
			small = r - 'A' + 'a'
		case r >= utf8.RuneSelf && (r < firstSyllable || r > lastSyllable):
			small = unicode.ToLower(r)
		}
		if small != r || r == utf8.RuneError {
			if written == 0 {
				low.Grow(len(text))
			}
			low.WriteString(text[written:at])
			low.WriteRune(small)
			made.level = made.level && utf8.RuneLen(small) == size
			written = at + size
		}
		at += size
	}
	if written > 0 {
		low.WriteString(text[written:])
		made.low = low.String()
	}
	return made
}

// Lower is the text in lower case.
func (t SearchText) Lower() string { return t.low }

// Snippet returns the text around the first place the query, already
// normalized, is found in, on one line. It answers false when the query is not
// in the text.
func (t SearchText) Snippet(query string) (string, bool) {
	at := strings.Index(t.low, query)
	if at < 0 {
		return "", false
	}
	return t.around(at), true
}

// WordsSnippet returns the text around the place with the most different words,
// on one line.
func (t SearchText) WordsSnippet(words []SearchWord) string {
	type place struct{ at, word int }
	var places []place
	number := 0
	var look func(words []SearchWord)
	look = func(words []SearchWord) {
		for _, word := range words {
			if len(word.parts) > 0 {
				look(word.parts)
				continue
			}
			number++
			for at, found := word.next(t.low, 0), 0; at >= 0 && found < anchoredSnippetPlaces; at, found = word.next(t.low, at+len(word.text)), found+1 {
				places = append(places, place{at, number})
			}
		}
	}
	look(words)
	if len(places) == 0 {
		return t.around(0)
	}
	sort.Slice(places, func(i, j int) bool { return places[i].at < places[j].at })
	// Characters are counted once, from each place to the next.
	runes := make([]int, len(places))
	for index := 1; index < len(places); index++ {
		runes[index] = runes[index-1] + utf8.RuneCountInString(t.low[places[index-1].at:places[index].at])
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
	return t.around(places[best].at)
}

// around returns the text around a place of the text in lower case, on one
// line.
func (t SearchText) around(at int) string {
	if !t.level {
		at = runeEnd(t.text, 0, utf8.RuneCountInString(t.low[:at]))
	}
	from := at
	for count := anchoredSnippetRunes / 4; count > 0 && from > 0; count-- {
		_, size := utf8.DecodeLastRuneInString(t.text[:from])
		from -= size
	}
	to := runeEnd(t.text, from, anchoredSnippetRunes)
	snippet := strings.Join(strings.Fields(string([]rune(t.text[from:to]))), " ")
	if from > 0 {
		snippet = "…" + snippet
	}
	if to < len(t.text) {
		snippet += "…"
	}
	return snippet
}
