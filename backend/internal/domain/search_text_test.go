package domain

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// searchTextTestPieces are what the texts of these tests are made of: the
// characters whose lower case has more or fewer bytes are among them.
var searchTextTestPieces = []string{"the ", "Parser ", "FIXED ", "retry", " ", "\n\t", "a\u0301 ", "\uc5c5\ub85c\ub4dc ", "\uac00\ud7a3", "\u00c9t\u00e9 ", "\u0416\u0416 ", "\u0130", "\u212a ", "\u023a", "\u1e9e ", "\u2026", "\U00010400 ", "\U0001f642", "\u6f22\u5b57", "\ufffd", ". "}

func searchTextTestText(random *rand.Rand, pieces int) string {
	var text strings.Builder
	for range pieces {
		text.WriteString(searchTextTestPieces[random.IntN(len(searchTextTestPieces))])
	}
	return text.String()
}

func TestSearchTextIsInLowerCase(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 1))
	texts := []string{"", "plain", "\xff", "A\xe3\x81", "\xed\xa0\x80B", "\uabff\uac00\ud7a3\ud7a4"}
	for range 500 {
		texts = append(texts, searchTextTestText(random, random.IntN(40)))
	}
	for _, text := range texts {
		if got := NewSearchText(text).Lower(); got != strings.ToLower(text) {
			t.Fatalf("%q in lower case: %q, want %q", text, got, strings.ToLower(text))
		}
	}
}

// What is shown of a text is cut out by its characters, however many bytes
// they have in it and in lower case.
func TestSearchTextShowsTheCharactersAroundAPlace(t *testing.T) {
	around := func(text string, start int) string {
		runes := []rune(text)
		from := max(0, start-anchoredSnippetRunes/4)
		to := min(len(runes), from+anchoredSnippetRunes)
		snippet := strings.Join(strings.Fields(string(runes[from:to])), " ")
		if from > 0 {
			snippet = "\u2026" + snippet
		}
		if to < len(runes) {
			snippet += "\u2026"
		}
		return snippet
	}
	random := rand.New(rand.NewPCG(2, 2))
	uneven := 0
	for range 500 {
		text := searchTextTestText(random, 1+random.IntN(150))
		made, low := NewSearchText(text), strings.ToLower(text)
		if len(low) != len(text) {
			uneven++
		}
		for _, query := range []string{"retry", "parser", "\uc5c5\ub85c\ub4dc", "k ", "nothing"} {
			at := strings.Index(low, query)
			snippet, found := made.Snippet(query)
			if found != (at >= 0) || found && snippet != around(text, utf8.RuneCountInString(low[:at])) {
				t.Fatalf("%q in %q: %q %v", query, text, snippet, found)
			}
		}
		words := NewSearchWords("fixed parser retry")
		if got := made.WordsSnippet(words); !slices.ContainsFunc(append([]string{around(text, 0)}, searchTextTestPlaces(low, words, func(start int) string { return around(text, start) })...), func(want string) bool { return got == want }) {
			t.Fatalf("the words in %q: %q", text, got)
		}
	}
	if uneven < 100 {
		t.Fatalf("only %d texts have another length in lower case", uneven)
	}
}

func searchTextTestPlaces(low string, words []SearchWord, around func(start int) string) []string {
	var snippets []string
	for _, word := range words {
		for at := word.next(low, 0); at >= 0; at = word.next(low, at+len(word.text)) {
			snippets = append(snippets, around(utf8.RuneCountInString(low[:at])))
		}
	}
	return snippets
}
