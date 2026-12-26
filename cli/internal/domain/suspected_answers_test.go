package domain

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Cards given again take the place of the same ones, those of answered
// questions are kept for a day and open ones for a month.
func TestSuspectedCardsGivenAreForgotten(t *testing.T) {
	now := time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC)
	state := SuspectedState{Key: strings.Repeat("ab", 32), Questions: []SuspectedQuestion{
		{Code: "S-AAAA", Strings: []SuspectedString{{Number: 1}}}, {Code: "S-BBBB", Strings: []SuspectedString{{Number: 1, Answer: SuspectedMaskHere}}}}}
	cards := []SuspectedCard{{Ref: "S-AAAA"}, {Ref: "S-BBBB"}}
	state.Give("claude/one", "", 0, now, cards)
	state.Give("claude/one", "", 0, now.Add(time.Hour), cards[:1])
	if len(state.Given) != 2 {
		t.Fatalf("%d cards kept, want 2", len(state.Given))
	}
	state.Give("claude/two", "", 0, now.Add(25*time.Hour), nil)
	if len(state.Given) != 1 || state.Given[0].Ref != "S-AAAA" {
		t.Fatalf("after a day: %v", state.Given)
	}
	state.Give("claude/two", "", 0, now.Add(32*24*time.Hour), nil)
	if len(state.Given) != 0 {
		t.Fatalf("after a month: %v", state.Given)
	}
}

// An answer is about what was asked: one string at a time is released, a
// question that gained a string is asked again, and a person can change an
// answer when asked again.
func TestSuspectedAnswersAreOfWhatWasAsked(t *testing.T) {
	now := time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC)
	fresh := func(count int) *SuspectedState {
		state := &SuspectedState{Key: strings.Repeat("ab", 32), Questions: []SuspectedQuestion{{Code: "S-AAAA"}}}
		for number := 1; number <= count; number++ {
			state.Questions[0].Strings = append(state.Questions[0].Strings, SuspectedString{Number: number})
		}
		return state
	}
	say := func(state *SuspectedState, after time.Duration, text string) (int, int) {
		answered, refused := state.Take("claude/one", []SuspectedReply{{At: now.Add(after), Text: text, Typed: true}})
		return answered, len(refused)
	}
	give := func(state *SuspectedState, after time.Duration, ref string) {
		state.Give("claude/one", "", 0, now.Add(after), []SuspectedCard{{Ref: ref}})
	}
	state := fresh(2)
	give(state, 0, "S-AAAA")
	if answered, refused := say(state, 1, "Not a secret S-AAAA"); answered != 0 || refused != 1 {
		t.Errorf("several strings are released at once: %d, %d", answered, refused)
	}
	state.Questions[0].Strings[0].Answer = SuspectedNotSecret
	if answered, _ := say(state, 2, "Mask all on this computer only S-AAAA"); answered != 1 || state.Questions[0].Strings[0].Answer != SuspectedNotSecret {
		t.Errorf("masking the rest changes what was answered: %d", answered)
	}
	state = fresh(1)
	give(state, 0, "S-AAAA")
	say(state, 2, "Mask on this computer only S-AAAA")
	if answered, _ := say(state, 3, "Not a secret S-AAAA"); answered != 0 {
		t.Error("an answer counts twice for one question")
	}
	give(state, 4, "S-AAAA")
	if answered, _ := say(state, 5, "Not a secret S-AAAA"); answered != 1 || state.Questions[0].Strings[0].Held() {
		t.Error("an answer cannot be changed")
	}
	for _, text := range []string{"not a secret S-AAAA", "Not a secret", "Not a secret  S-AAAA", "I say: Not a secret S-AAAA", "Choose one by one S-AAAA"} {
		give(state, 6, "S-AAAA")
		if answered, refused := say(state, 7, text); answered != 0 || refused != 0 {
			t.Errorf("%q counts", text)
		}
	}
}

// Of what was uploaded before, looking changes no policy, not even for a
// string answered as masked before; the answer given then does.
func TestOnlyAnAnswerChangesWhatWasUploadedBefore(t *testing.T) {
	state := SuspectedState{Uploaded: map[string]string{"claude/s": "2031-01-02T04:00:00Z"}, Questions: []SuspectedQuestion{{Code: "S-AAAA", Strings: []SuspectedString{
		{Number: 1, HMAC: "a", Answer: SuspectedMaskHere}, {Number: 2, HMAC: "b", Answer: SuspectedNotSecret}, {Number: 3, HMAC: "c"}, {Number: 4, HMAC: "d", Answer: SuspectedMaskHere}}}}}
	state.ScanUploaded()
	if state.Uploaded != nil || state.Sent["claude/s"] == "" {
		t.Fatalf("%v %v", state.Uploaded, state.Sent)
	}
	strs := state.Questions[0].Strings
	for index := range strs[:3] {
		strs[index].FoundSent()
	}
	if strs[0].Answer != "" || strs[1].Answer != SuspectedNotSecret || state.SentOpen() != 2 || state.SentMaskedDigest() != "" {
		t.Fatalf("after looking: %+v, %d open, digest %q", strs, state.SentOpen(), state.SentMaskedDigest())
	}
	strs[0].Answer = SuspectedMaskHere
	strs[0].FoundSent()
	if strs[0].Answer != SuspectedMaskHere || state.SentMaskedDigest() == "" {
		t.Error("an answer given since does not count")
	}
}

// Only a string that was no secret and is masked after all may have been
// uploaded as written for an answer; the conversations are uploaded again then.
func TestAnAnswerThatIsReplacedIsRemembered(t *testing.T) {
	for _, c := range []struct {
		answers  []SuspectedAnswer
		released bool
		// again says after which answers the conversations are uploaded again,
		// and sent the same of a string uploaded as written before.
		again, sent []bool
	}{
		{[]SuspectedAnswer{SuspectedMaskHere}, false, []bool{false}, []bool{true}},
		{[]SuspectedAnswer{SuspectedMaskHere, SuspectedTeamKey}, false, []bool{false, false}, []bool{true, false}},
		{[]SuspectedAnswer{SuspectedNotSecret, SuspectedNotSecret}, false, []bool{true, false}, []bool{true, false}},
		{[]SuspectedAnswer{SuspectedNotSecret, SuspectedMaskHere}, true, []bool{true, true}, []bool{true, true}},
		{[]SuspectedAnswer{SuspectedNotSecret, SuspectedTeamKey, SuspectedMaskHere}, true, []bool{true, true, false}, []bool{true, true, false}},
	} {
		for index, answer := range c.answers {
			plain, sent := SuspectedString{}, SuspectedString{Sent: true}
			for _, before := range c.answers[:index] {
				plain.Answered(before, "")
				sent.Answered(before, "")
			}
			if plain.Answered(answer, "") != c.again[index] || sent.Answered(answer, "") != c.sent[index] {
				t.Errorf("%v: answer %d is not said to have the conversations uploaded again as it does", c.answers, index+1)
			}
		}
		state := SuspectedState{Questions: []SuspectedQuestion{{Strings: []SuspectedString{{Number: 1, HMAC: "a"}}}}}
		held := &state.Questions[0].Strings[0]
		for _, answer := range c.answers {
			held.Answered(answer, "2031-01-02T03:00:00Z")
		}
		if held.Released != c.released || held.MaybeSent != c.released || (state.SentMaskedDigest() != "") != c.released || held.Answer != c.answers[len(c.answers)-1] {
			t.Errorf("%v: %+v, digest %q", c.answers, held, state.SentMaskedDigest())
		}
		// Said to be no secret again, it is no string that has to be masked.
		held.Answered(SuspectedNotSecret, "2031-01-02T04:00:00Z")
		if state.SentMaskedDigest() != "" {
			t.Errorf("%v, then no secret: digest %q", c.answers, state.SentMaskedDigest())
		}
	}
}

// The card of a question says what was uploaded as written and what an earlier
// upload may hold, each of the strings it is true of.
func TestTheCardSaysWhatAnEarlierUploadHolds(t *testing.T) {
	const masked, them = "cxt uploads it masked.", "cxt uploads them masked."
	const (
		again     = " If you choose to mask it, cxt uploads the conversation again so. A real key should be changed too."
		againThem = " If you choose to mask them, cxt uploads the conversation again so. A real key should be changed too."
		may       = "An earlier upload may hold it as written: change it if it is a real key."
	)
	const free = "This is uploaded as written, as you answered."
	// One letter for each string: s was sent as written, m may have been, b is
	// marked with both, and n was answered "not a secret" with both marks.
	for marks, c := range map[string]struct{ whole, listed string }{
		"-":        {masked, ""},
		"m":        {masked + " " + may, ""},
		"s":        {"This was uploaded as written before." + again, ""},
		"b":        {"This was uploaded as written before." + again, ""},
		"---":      {them, "1 2 3"},
		"mmm":      {them + " An earlier upload may hold them as written: change each one that is a real key.", "1 2 3"},
		"sbs":      {"This was uploaded as written before." + againThem, "1 2 3"},
		"-m-":      {them + " An earlier upload may hold S-AAAA.2 as written: change it if it is a real key.", ".1 .2 .3"},
		"m-m":      {them + " An earlier upload may hold S-AAAA.1 and S-AAAA.3 as written: change each one that is a real key.", ".1 .2 .3"},
		"-s-":      {"S-AAAA.2 was uploaded as written before." + againThem, ".1 .2 .3"},
		"ss-":      {"S-AAAA.1 and S-AAAA.2 were uploaded as written before." + againThem, ".1 .2 .3"},
		"ms":       {"S-AAAA.2 was uploaded as written before." + againThem + " An earlier upload may hold S-AAAA.1 as written: change it if it is a real key.", ".1 .2"},
		"--------": {them, "1 2 3 4 5 6 and 2 more"},
		"-m-----m": {them + " An earlier upload may hold S-AAAA.2 and S-AAAA.8 as written: change each one that is a real key.", ".1 .2 .3 .4 .5 .8 and 2 more"},
		"n":        {free, ""},
		"nn":       {"These are uploaded as written, as you answered.", "1 2"},
		"-n-":      {"S-AAAA.2 is uploaded as written, as you answered. cxt uploads the rest masked.", ".1 .2 .3"},
		"mnn":      {"S-AAAA.2 and S-AAAA.3 are uploaded as written, as you answered. cxt uploads the rest masked. An earlier upload may hold S-AAAA.1 as written: change it if it is a real key.", ".1 .2 .3"},
		"sn-":      {"S-AAAA.1 was uploaded as written before." + againThem + " S-AAAA.2 is uploaded as written, as you answered.", ".1 .2 .3"},
		"-------n": {"S-AAAA.8 is uploaded as written, as you answered. cxt uploads the rest masked.", ".1 .2 .3 .4 .5 .8 and 2 more"},
		"-mssssmm": {"S-AAAA.3, S-AAAA.4, S-AAAA.5 and S-AAAA.6 were uploaded as written before." + againThem +
			" An earlier upload may hold S-AAAA.2, S-AAAA.7 and S-AAAA.8 as written: change each one that is a real key.", ".2 .3 .4 .5 .6 .7 and 2 more"},
	} {
		asked := SuspectedAsked{Code: "S-AAAA", Source: "your message", Total: len(marks)}
		for index, mark := range marks {
			asked.Strings = append(asked.Strings, SuspectedAskedString{Number: index + 1, Shown: fmt.Sprintf("%d…", index+1), Kind: "entropy_run", Length: 40,
				Sent: strings.ContainsRune("sbn", mark), MaybeSent: strings.ContainsRune("mbn", mark)})
			if mark == 'n' {
				asked.Strings[index].Answer = SuspectedNotSecret
			}
		}
		whole := SuspectedCards(asked, false, SuspectedInApp)
		if len(whole) != 1 || !strings.Contains(whole[0].Question, "Source: your message. "+c.whole+" What should it do?") {
			t.Errorf("%s: %q", marks, whole)
			continue
		}
		var listed []string
		for index := range marks {
			switch shown := fmt.Sprintf("%d… (random-looking, 40 characters)", index+1); {
			case strings.Contains(whole[0].Question, fmt.Sprintf("S-AAAA.%d ", index+1)+shown):
				listed = append(listed, fmt.Sprintf(".%d", index+1))
			case strings.Contains(whole[0].Question, shown):
				listed = append(listed, fmt.Sprint(index+1))
			}
		}
		if strings.Contains(whole[0].Question, "; and 2 more.") {
			listed = append(listed, "and 2 more")
		}
		if got := strings.Join(listed, " "); len(marks) > 1 && got != c.listed {
			t.Errorf("%s: the card lists %s, not %s: %q", marks, got, c.listed, whole[0].Question)
		}
		for index, card := range SuspectedCards(asked, true, SuspectedInApp) {
			want := map[byte]string{'-': masked, 'm': masked + " " + may, 's': "This was uploaded as written before." + again, 'b': "This was uploaded as written before." + again, 'n': free}[marks[index]]
			if !strings.Contains(card.Question, "Source: your message. "+want+" What should it do?") {
				t.Errorf("%s: the card of %d: %q", marks, index+1, card.Question)
			}
			if stays := !strings.Contains(fmt.Sprint(card.Options), "from now on") && strings.Contains(fmt.Sprint(card.Options), "tays masked"); stays != (marks[index] != 'n') {
				t.Errorf("%s: the options of %d: %q", marks, index+1, card.Options)
			}
		}
	}
}
