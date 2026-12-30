package domain

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// searchWordsSaid says of each word how it is looked for.
func searchWordsSaid(words []SearchWord) string {
	said := make([]string, len(words))
	for index, word := range words {
		switch {
		case len(word.parts) > 0:
			said[index] = "(" + searchWordsSaid(word.parts) + ")"
		case word.place == searchWordWhole:
			said[index] = "=" + word.text
		case word.place == searchWordAnywhere:
			said[index] = "*" + word.text
		case word.place == searchWordExact:
			said[index] = "=" + word.text + strings.Join(word.endings, "|")
		default:
			said[index] = word.text
		}
	}
	return strings.Join(said, " ")
}

func TestSearchWordsOfAQuery(t *testing.T) {
	for query, want := range map[string]string{
		"why is the search slow on a small database": "search slow small database",
		"David decision":                       "david decision",
		"round up":                             "round =up",
		"Harbour 12 November":                  "harbour =12 november",
		"PR #882":                              "=pr =882",
		"commit b41ba85e":                      "commit b41ba85e",
		"how to":                               "=how =to",
		"uploads, uploading and the upload":    "upload",
		"queries applied running caches times": "quer appl runn cach time",
		"process status analysis exceed":       "process status analysis exceed",
		"committing committed planned running": "commit plan runn",
		"processed passing":                    "process pass",
		"sha256 v2.1":                          "sha256 =v2 =1",
		"one two three four five six seven eight nine ten": "=one =two three four five =six seven eight",
		"-- %": "",
		"\uc694\uc57d\uc744 \uac1c\uc120\ud558\ub294 \ubc29\ubc95": "\uc694\uc57d \uac1c\uc120",
		"\uac80\uc0c9\uc774 \ub290\ub824\uc694":                    "\uac80\uc0c9 \ub290\ub824",
		"\uc5b4\ub5bb\uac8c":                                       "\uc5b4\ub5bb\uac8c",
		"\ub9c8\uc9c0\ub9c9 \ucee4\ubc0b \ub4a4 \ub300\ud654":      "\ub9c8\uc9c0\ub9c9 \ucee4\ubc0b \ub4a4 \ub300\ud654",
		"\u6f22\u5b57\u306e\u691c\u7d22 parser":                    "*\u6f22\u5b57\u306e\u691c\u7d22 parser",
		"\u00e9":                                                   "=\u00e9",
		// What is left without its particle says how a word is looked for.
		"PR\uc744 CI\uc5d0\uc11c 0.7.0\uc73c\ub85c 882\ub294": "=pr =ci =0 =7 =882",
		"sessions\ub97c API\uc11c\ubc84\ub97c":                "session api\uc11c\ubc84",
		strings.Repeat("x", 100):                              strings.Repeat("x", 32),
		strings.Repeat("7", 100):                              strings.Repeat("7", 32),
	} {
		if got := searchWordsSaid(NewSearchWords(query)); got != want {
			t.Errorf("%q is looked for as %q, want %q", query, got, want)
		}
	}
	for query, want := range map[string]string{
		"HoldingConversationEvents":      "*holdingconversationevent (hold conversation event)",
		"parseHTTPHeader":                "*parsehttpheader (parse http header)",
		"tasks_authoritative":            "*tasks_authoritative (task authoritative)",
		"search":                         "*search",
		"\ucee4\ubc0b\ubc88\ud638\ub97c": "*\ucee4\ubc0b\ubc88\ud638 (\ucee4\ubc0b \ubc88\ud638)",
		"\uc138\uc158":                   "*\uc138\uc158",
		"882":                            "",
		"api":                            "",
		"\u6f22\u5b57":                   "",
	} {
		if got := searchWordsSaid(NewSearchWords(query)[0].Looser(true)); got != want {
			t.Errorf("%q is looked for more loosely as %q, want %q", query, got, want)
		}
	}
	if got := searchWordsSaid(NewSearchWords("parseConfig")[0].Looser(false)); got != "(parse config)" {
		t.Errorf("a word is looked for by its parts alone as %q", got)
	}
	// A query of two characters with a particle is looked for as it is.
	for query, want := range map[string]bool{"ci": true, "42": true, "5\ub85c": false, "\uc694\uc57d": false} {
		if _, whole, tells := NewConversationShortQuery(query); !tells || (len(whole) == 1) != want {
			t.Errorf("%q is looked for as a whole word: %v, want %v", query, whole, want)
		}
	}
	if got := SearchWordTexts(append(NewSearchWords("commit numbers"), NewSearchWords("\ucee4\ubc0b\ubc88\ud638 commit")[0].Looser(true)[1])); !reflect.DeepEqual(got, []string{"commit", "number", "\ucee4\ubc0b", "\ubc88\ud638"}) {
		t.Errorf("the words are told as %q", got)
	}
}

func TestSearchWordInAText(t *testing.T) {
	for _, test := range []struct {
		query, text string
		held        bool
	}{
		{"uploads", "it was uploading", true},
		{"uploads", "a reupload", false},
		{"free time", "timed for free", true},
		{"free time", "carefree at times", false},
		{"round up", "round it up.", true},
		{"round up", "round updates", false},
		{"12 november", "on november 12, we", true},
		{"12 november", "november 2012", false},
		{"\uc694\uc57d\uc744", "\uc138\uc158 \uc694\uc57d\uc774 \uc9e7\ub2e4", true},
		{"\uc694\uc57d\uc744", "\uc7ac\uc694\uc57d", false},
		{"committing", "we commit it", true},
		// A particle is written behind a short word or a number without a space.
		{"CI \uc2e4\ud328", "\uc5b4\uc81c ci\uac00 \uc2e4\ud328\ud588\ub2e4.", true},
		{"API \ubc30\ud3ec", "api\ub97c \ubc30\ud3ec\ud588\ub2e4.", true},
		{"\uc810\uac80 0210", "0210\uc744 \uc810\uac80\ud588\ub2e4.", true},
		{"PR\uc744 \ubcd1\ud569", "pr\uc774 \ubcd1\ud569\ub410\ub2e4.", true},
		{"PR\uc744 \ubcd1\ud569", "we print the project; \ubcd1\ud569 later.", false},
		{"CI\uc5d0\uc11c \uc2e4\ud328", "we cite the city circle; \uc2e4\ud328", false},
		{"DB\ub97c \ubc31\uc5c5", "the dbus daemon; \ubc31\uc5c5", false},
		{"0210", "02101 and x0210", false},
		{"\u6f22\u5b57\u306e\u691c\u7d22", "x\u6f22\u5b57\u306e\u691c\u7d22y", true},
		{"\u6f22\u5b57\u306e\u691c\u7d22", "\u6f22\u5b57 \u306e\u691c\u7d22", false},
	} {
		held := true
		for _, word := range NewSearchWords(test.query) {
			held = held && word.Held(test.text)
		}
		if held != test.held {
			t.Errorf("%q has %q: %v, want %v", test.text, test.query, held, test.held)
		}
	}
	words := NewSearchWords("commit b41ba85e")
	if number := "b41ba85e" + strings.Repeat("0", 32); words[0].NumberBegins(number) || !words[1].NumberBegins(number) || NewSearchWords("b41b")[0].NumberBegins(number) {
		t.Error("a commit is not named by the beginning of its number")
	}
}

// The text shown is where most of the words stand together, not where the first
// of them does.
func TestSearchWordsSnippet(t *testing.T) {
	far := strings.Repeat("filler ", 60)
	text := "The upload was slow. " + far + "Retry the \uc5c5\ub85c\ub4dc upload\nafter a backoff. " + far
	if got := SearchWordsSnippet(text, NewSearchWords("backoff upload retry")); !strings.HasPrefix(got, "\u2026") || !strings.HasSuffix(got, "\u2026") ||
		!strings.Contains(got, "Retry the \uc5c5\ub85c\ub4dc upload after a backoff.") || utf8.RuneCountInString(got) > anchoredSnippetRunes+2 {
		t.Errorf("the text around the words: %q", got)
	}
	if got := SearchWordsSnippet("Upload it.", NewSearchWords("upload")); got != "Upload it." {
		t.Errorf("a short text: %q", got)
	}
	if got := SearchWordsSnippet("the parser of a config file", NewSearchWords("ConfigParser")[0].Looser(true)[1:]); got != "the parser of a config file" {
		t.Errorf("the parts of a name: %q", got)
	}
}

// packTestWordsOf is WordsOf for a word that may have parts.
func packTestWordsOf(pack *ConversationPack, word SearchWord) (needles [][]int, fits bool) {
	for _, part := range word.Parts() {
		found, fits := pack.WordsOf(part, pack.WordGroups())
		if !fits || len(found) == 0 {
			return nil, fits
		}
		needles = append(needles, found...)
	}
	return needles, true
}

// packTestLongRun reports whether a pack lists a run of the text in pieces.
func packTestLongRun(text string) bool {
	long := false
	wordRuns(text, func(_, _, runes, class int) { long = long || class != wordClassScript && runes > conversationWordRunes })
	return long
}

// A pack names for each word the messages that have it. It may name one more
// where characters are written without spaces, or where a run is so long that
// it is listed in pieces.
func TestConversationPacksFindSeparateWords(t *testing.T) {
	random := rand.New(rand.NewPCG(235, 1))
	asked, some := 0, 0
	for round := range 40 {
		var packer ConversationPacker
		texts, all := map[ContentHash][]string{}, []string{}
		for number := range 1 + random.IntN(4) {
			doc := packTestDoc(fmt.Sprint("words", round, number))
			texts[doc] = packTestTexts(random, 1+random.IntN(200))
			events := make([]ConversationBlockEvent, len(texts[doc]))
			for index, text := range texts[doc] {
				events[index] = ConversationBlockEvent{Ordinal: index, Text: text}
			}
			packer.Add(doc, events, make([]ConversationMark, len(events)))
			all = append(all, texts[doc]...)
		}
		source := packTestSource(t, packer.Parts())
		if random.IntN(4) == 0 {
			source = packTestOlder(t, source)
		}
		for range 60 {
			words := NewSearchWords(packTestQuery(random, all) + " " + packTestQuery(random, all))
			for _, word := range slices.Clone(words) {
				words = append(words, word.Fewer()...)
				words = append(words, word.Looser(true)...)
			}
			sets, held := make([]ConversationEvents, len(words)), make([][]bool, len(words))
			for index, word := range words {
				needles, fits := packTestWordsOf(source.Pack, word)
				if !fits {
					t.Fatal("a word is in more groups than there are")
				}
				if len(needles) > 0 {
					var err error
					if sets[index], err = source.Pack.Match(needles, func(group int) ([]byte, error) { return source.Lists[group], nil }); err != nil {
						t.Fatal(err)
					}
				}
				held[index] = make([]bool, source.Pack.Events())
				for _, doc := range source.Pack.Docs {
					for _, event := range sets[index].Of(doc) {
						held[index][doc.First+event] = true
					}
					for event, text := range texts[doc.Doc] {
						asked++
						got, want := held[index][doc.First+event], word.Held(text)
						if want {
							some++
						}
						if got != want && !(got && (word.script || packTestLongRun(text))) {
							t.Fatalf("round %d: %q has %q: %v, the pack says %v", round, text, searchWordsSaid([]SearchWord{word}), want, got)
						}
					}
				}
			}
			counted := CountConversationEvents(sets)
			for event := range source.Pack.Events() {
				count := 0
				for index := range words {
					if held[index][event] {
						count++
					}
				}
				for place, set := range counted {
					if in := set.First(event, event+1) == event; in != (count == place+1) {
						t.Fatalf("an event with %d words is among those with %d: %v", count, place+1, in)
					}
				}
			}
			for _, set := range counted {
				from := random.IntN(source.Pack.Events())
				end := from + random.IntN(source.Pack.Events()-from+1)
				want := -1
				for event := from; event < end && want < 0; event++ {
					if event>>6 < len(set) && set[event>>6]&(1<<(event&63)) != 0 {
						want = event
					}
				}
				if got := set.First(from, end); got != want {
					t.Fatalf("the first event from %d to %d is %d, want %d", from, end, got, want)
				}
			}
		}
	}
	if some < asked/25 {
		t.Fatalf("%d of %d texts have the word", some, asked)
	}
}

// A word that too many words of a pack begin with is told, before any list is
// read. It is looked for by itself then: with the common endings, without its
// own and with it.
func TestConversationPackSaysWhenAWordIsInTooManyGroups(t *testing.T) {
	var packer ConversationPacker
	var text strings.Builder
	for number := range 40 * ConversationWordGroup {
		fmt.Fprintf(&text, "test%d ", number)
	}
	packer.Add(packTestDoc("many"), []ConversationBlockEvent{{Text: text.String() + "test testing tested tests testy testify test\uc744"}}, make([]ConversationMark, 1))
	pack := packTestSource(t, packer.Parts()).Pack
	word := NewSearchWords("testing")[0]
	if _, fits := pack.WordsOf(word, 32); fits {
		t.Error("a word that begins 1,287 others is in 32 groups")
	}
	for way, want := range []int{6, 2, 1} {
		if needles, fits := pack.WordsOf(word.Fewer()[way], 32); !fits || len(needles) != 1 || len(needles[0]) != want {
			t.Errorf("the same by itself: %v %v, want %d words", needles, fits, want)
		}
	}
	for query, forms := range map[string]string{
		"planning": "plan plans planned planning plan\uc744 !planner !planet",
		"retries":  "retry retries retried retrying !retriever",
		"create":   "create creates created !creator",
		"release":  "release releases released !relevant",
	} {
		word := NewSearchWords(query)[0].Fewer()[0]
		for _, form := range strings.Fields(forms) {
			if form, not := strings.CutPrefix(form, "!"); word.Held("the "+form+" of") == not {
				t.Errorf("%q by itself is in %q: %v", query, form, !not)
			}
		}
	}
	if needles, fits := pack.WordsOf(NewSearchWords("nowhere")[0], 32); !fits || len(needles) != 0 {
		t.Errorf("a word that is nowhere: %v %v", needles, fits)
	}
}
