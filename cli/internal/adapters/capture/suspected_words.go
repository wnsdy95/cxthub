package capture

import (
	"encoding/base64"
	"regexp"
	"strings"
)

// suspectedUUIDRe is a UUID, which is an identifier and no word.
var suspectedUUIDRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

const (
	// suspectedLongPart is how long a part between separators is when it
	// could be a key of its own.
	suspectedLongPart = 13
	// Of a long part, and of all letters, at least so many hundredths are in
	// words.
	suspectedPartInWords, suspectedAllInWords = 80, 65
)

// SuspectedNamed reports whether a string of a kind says by itself what
// harmless thing it is: a name made of words, or a digest with the name of its
// algorithm. The value of a secret-named assignment is asked about whatever
// it looks like.
func SuspectedNamed(kind SuspectedKind, value string) bool {
	return kind == SuspectedEntropy && (SuspectedWordy(value) || suspectedDigest(value))
}

// suspectedDigests are the digests of a lock file or an integrity attribute,
// with how many bytes each has.
var suspectedDigests = map[string]int{"sha256": 32, "sha384": 48, "sha512": 64}

// suspectedDigest reports whether all of a string is a digest as lock files
// and integrity attributes write it: sha256-, sha384- or sha512- and the
// base64 of exactly as many bytes as that algorithm gives.
func suspectedDigest(value string) bool {
	name, encoded, _ := strings.Cut(value, "-")
	size, known := suspectedDigests[name]
	if !known || len(encoded) != base64.StdEncoding.EncodedLen(size) {
		return false
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	return err == nil && len(raw) == size
}

// suspectedGoSum reports whether a random-looking string is a checksum of a Go
// module, as go.sum and go version -m write it: h1: and the base64 of 32 bytes.
// The colon ends a random-looking string, so the name is in the text before it.
// In text that was written as JSON, a tab before the name reads \t.
func suspectedGoSum(before, value string) bool {
	line, named := strings.CutSuffix(before, "h1:")
	if !named || !suspectedDigest("sha256-"+value) {
		return false
	}
	return line == "" || !suspectedWord(line[len(line)-1]) || strings.HasSuffix(line, `\t`) || strings.HasSuffix(line, `\n`)
}

// SuspectedWordy reports whether a random-looking string is a name made of
// words with separators, such as a test's name, and no key:
//
//   - UUIDs are taken out, and what is left is cut at _ - . / + and =;
//   - a word is three letters or more with a vowel (y among them), written in
//     one case or with a capital first, as in camelCase;
//   - there are two words or more, and at least 65 % of the letters are in
//     words;
//   - and no part of 13 characters or more, other than one of digits only, has
//     less than 80 % of its characters in words. So a key keeps being asked
//     about however many words stand before it.
//
// It is for strings found by their randomness alone: the value of a
// secret-named assignment is asked about whatever it looks like.
func SuspectedWordy(value string) bool {
	if strings.Count(value, "-") >= 4 {
		value = suspectedUUIDRe.ReplaceAllString(value, "")
	}
	words, letters, inWords := 0, 0, 0
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("_-./+=", r) }) {
		held, digits := 0, 0
		for at := 0; at < len(part); {
			end := suspectedWordEnd(part, at)
			if end == at {
				if part[at] >= '0' && part[at] <= '9' {
					digits++
				}
				at++
				continue
			}
			letters += end - at
			if end-at >= 3 && strings.ContainsAny(part[at:end], "aeiouyAEIOUY") {
				words++
				held += end - at
			}
			at = end
		}
		inWords += held
		if len(part) >= suspectedLongPart && digits < len(part) && held*100 < len(part)*suspectedPartInWords {
			return false
		}
	}
	return words >= 2 && inWords*100 >= letters*suspectedAllInWords
}

// suspectedMixedInPath is how many hundredths of a path, at most, are in
// parts of both cases that are not words.
const suspectedMixedInPath = 30

// suspectedReadsAsPath reports whether a string with slashes is a path rather
// than base64: UUIDs are taken out, what is left is cut at / and the other
// separators, and
//
//   - no part of 13 characters or more, other than one of digits only, has
//     less than 80 % of its characters in words, as for names;
//   - and less than 30 % of the characters are in parts that hold small and
//     capital letters and have less than 65 % of their characters in words.
func suspectedReadsAsPath(value string) bool {
	value = suspectedUUIDRe.ReplaceAllString(value, "")
	all, mixed := 0, 0
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("/_-.+=~:@ ", r) }) {
		held, digits, small, capital := 0, 0, false, false
		for at := 0; at < len(part); {
			end := suspectedWordEnd(part, at)
			if end == at {
				if part[at] >= '0' && part[at] <= '9' {
					digits++
				}
				at++
				continue
			}
			if end-at >= 3 && strings.ContainsAny(part[at:end], "aeiouyAEIOUY") {
				held += end - at
			}
			at = end
		}
		for at := range len(part) {
			small = small || part[at] >= 'a' && part[at] <= 'z'
			capital = capital || part[at] >= 'A' && part[at] <= 'Z'
		}
		if len(part) >= suspectedLongPart && digits < len(part) && held*100 < len(part)*suspectedPartInWords {
			return false
		}
		all += len(part)
		if small && capital && held*100 < len(part)*suspectedAllInWords {
			mixed += len(part)
		}
	}
	return mixed == 0 || mixed*100 < all*suspectedMixedInPath
}

// suspectedWordEnd is where the letters at at that belong together end: lower
// case with a capital before it or not, or capitals up to the one that begins
// the next such word. It is at itself where no letter is.
func suspectedWordEnd(s string, at int) int {
	lower := func(i int) bool { return i < len(s) && s[i] >= 'a' && s[i] <= 'z' }
	upper := func(i int) bool { return i < len(s) && s[i] >= 'A' && s[i] <= 'Z' }
	end := at
	if upper(end) {
		end++
		for upper(end) && !lower(end+1) {
			end++
		}
		if end > at+1 {
			return end
		}
	}
	for lower(end) {
		end++
	}
	return end
}
