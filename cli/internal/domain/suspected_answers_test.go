package domain

import (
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
