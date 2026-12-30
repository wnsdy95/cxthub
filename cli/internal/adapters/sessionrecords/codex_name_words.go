package sessionrecords

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Codex asks a model for a thread's name when the first message is sent to a
// thread without one. When it gets none, as where the model's server refuses
// the request, the message is the name: its text without the Markdown, cut to
// 60 characters with an ellipsis (fallback_thread_title of Codex 0.170.0 and
// later). A name the model gave is cut to 36 characters, with no sign of it.
//
// So a name can be what a person wrote, and either cut can leave half a key in
// it, which no mask recognises any more. Such a name is not taken.

// codexNameIsCut reports whether a name ends as a cut message does. Of those
// nothing can say what the last word was.
func codexNameIsCut(name string) bool {
	return strings.HasSuffix(name, "\u2026") || strings.HasSuffix(name, "...")
}

// codexSaid is the text Codex would make a name of: the parts of a message, of
// each what follows the context an editor put before the request.
func codexSaid(parts []string) string {
	texts := make([]string, len(parts))
	for index, part := range parts {
		if at := strings.LastIndex(part, codexRequestMark); at >= 0 {
			part = part[at+len(codexRequestMark):]
		}
		texts[index] = strings.TrimSpace(part)
	}
	return strings.TrimSpace(strings.Join(texts, " "))
}

const codexRequestMark = "## My request for Codex:"

// codexNameIsWords reports whether a name is one of the messages, or holds the
// beginning of a key that stands in them.
func codexNameIsWords(name string, messages []string) bool {
	message := codexAsMessage(name)
	for _, said := range messages {
		if message.MatchString(codexExcerpt(said)) {
			return true
		}
	}
	for _, word := range codexLongWord.FindAllString(name, -1) {
		found, begins := codexBegins(word, messages)
		if !found { // As in token=..., where the message has it another way.
			for _, part := range codexLongPart.FindAllString(word, -1) {
				_, cut := codexBegins(part, messages)
				begins = begins || cut
			}
		}
		if begins {
			return true
		}
	}
	return false
}

// codexExcerptRunes is how much of a message Codex makes a name of.
const codexExcerptRunes = 2000

func codexExcerpt(said string) string {
	runes := 0
	for at := range said {
		if runes == codexExcerptRunes {
			return said[:at]
		}
		runes++
	}
	return said
}

// codexMarkup is what stands in a message and not in the name Codex makes of
// it: white space and signs, and, as Markdown, the address of a link or a
// picture, a tag, a block of HTML, a character by its name, the number of a
// line in a list, the language of a block of code and the line that says where
// a link leads. All of it may stand in the name just as well: this only ever
// lets a name be told from a message less often.
const codexMarkup = `(?:[\s\p{Z}[:punct:]]` +
	`|\]\((?:[^()]|\([^()]*\))*\)|\]\[[^\]]*\]|<[^<>]*>|&#?\w+;` +
	`|(?m:^) {0,3}<[^\n]*(?:\n[^\n]+)*` +
	`|(?m:^)[ \t>*+-]*\d+[.)]` +
	`|(?m:^)[ \t>]*(?:` + "`{3,}|~{3,}" + `)[^\n]*` +
	`|(?m:^) {0,3}\[[^\]]+\]:[^\n]*)*`

// codexAsMessage matches the messages Codex makes this name of: the letters and
// digits of the name are all there, in their order, and nothing else is but
// markup. Of a name longer than any title the beginning is compared.
func codexAsMessage(name string) *regexp.Regexp {
	var pattern strings.Builder
	pattern.WriteString(`\A` + codexMarkup)
	letters := 0
	for _, r := range name {
		if unicode.IsSpace(r) || r < unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			continue
		}
		if letters++; letters > domain.SessionTitleLimit {
			return regexp.MustCompile(pattern.String())
		}
		pattern.WriteString(regexp.QuoteMeta(string(r)) + codexMarkup)
	}
	return regexp.MustCompile(pattern.String() + `\z`)
}

var (
	// codexLongWord is a word long enough to give a key away, and
	// codexLongPart one without the signs a key can stand between.
	codexLongWord = regexp.MustCompile(`[0-9A-Za-z_+/=-]{8,}`)
	codexLongPart = regexp.MustCompile(`[0-9A-Za-z_]{8,}`)
	// codexKeyish is what keys have and the words of a language have not.
	codexKeyish = regexp.MustCompile(`[0-9_]|[a-z][A-Z]`)
	// codexGoesOn is what follows a word that is not at its end. A key can have
	// groups with a sign between them; a slash is as often one of a path.
	codexGoesOn = regexp.MustCompile(`^[+-]?[0-9A-Za-z_]`)
)

// codexBegins reports whether word stands in the messages, and whether it does
// so only as the beginning of a longer one that can be a key.
func codexBegins(word string, messages []string) (found, begins bool) {
	for _, said := range messages {
		for {
			_, after, here := strings.Cut(said, word)
			if !here {
				break
			}
			if !codexGoesOn.MatchString(after) {
				return true, false
			}
			found, said = true, after
		}
	}
	return found, found && codexKeyish.MatchString(word)
}
