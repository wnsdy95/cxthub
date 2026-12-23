package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SuspectedCard is one question about suspected strings as an agent asks it:
// with its question tool, or in plain text. Every option carries the code, so
// that an answer names what it is about.
type SuspectedCard struct {
	Ref      string // S-7Q4K, or S-7Q4K.2 for one string of several
	Question string
	Options  []SuspectedOption
}

// SuspectedOption is one answer a card offers.
type SuspectedOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// SuspectedGiven is a card given to an agent session: from then on an answer
// in that session's records can count.
type SuspectedGiven struct {
	Ref     string `json:"ref"`
	Session string `json:"session"` // CollectorSessionKey
	At      string `json:"at"`      // RFC 3339
	// File is the session's file when the card was given, Offset its size.
	File   string `json:"file,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	// Card is the keyed HMAC of the question and its options.
	Card string `json:"card"`
	// Strings is how many strings the code named then.
	Strings int `json:"strings,omitempty"`
}

const (
	suspectedAddLabel     = "Mask and add to team keys "
	suspectedAddAllLabel  = "Mask all and add to team keys "
	suspectedMaskLabel    = "Mask on this computer only "
	suspectedMaskAllLabel = "Mask all on this computer only "
	suspectedReleaseLabel = "Not a secret "
	suspectedChooseLabel  = "Choose one by one "
	suspectedLaterLabel   = "Decide in a terminal "
	suspectedOpenLabel    = "Decide later "
	// suspectedCardStrings is how many strings a card about several names.
	suspectedCardStrings = 6
)

// suspectedPersonPrompts are the entry points of Claude Code where its records
// show whether a person answered, each with the sources its records give a
// prompt the person typed. Everywhere else a program can answer by itself and
// leave the same record (docs/SUSPECTED_SECRETS.md, "Trust"), so "not a
// secret" does not count there. To accept another one, add it here and to
// TestWhoAnsweredASuspectedQuestion.
var suspectedPersonPrompts = map[string][]string{
	"cli": {"typed"},
}

// SuspectedPersonAnswers reports whether an answer in a session started at
// entrypoint can count as a person's.
func SuspectedPersonAnswers(entrypoint string) bool {
	return len(suspectedPersonPrompts[entrypoint]) > 0
}

// SuspectedPersonTyped reports whether source is what the records of
// entrypoint give a prompt the person typed.
func SuspectedPersonTyped(entrypoint, source string) bool {
	return slices.Contains(suspectedPersonPrompts[entrypoint], source)
}

// SuspectedAskPlace is where an agent asks the person.
type SuspectedAskPlace int

const (
	// SuspectedInApp: a session that cannot show that a person answered, on
	// the person's own computer.
	SuspectedInApp SuspectedAskPlace = iota
	// SuspectedInTerminal: "not a secret" can count.
	SuspectedInTerminal
	// SuspectedInCloud: as an app, on a computer where the person has no
	// terminal.
	SuspectedInCloud
)

// SuspectedCards are the cards of a question: one about all of its strings,
// or with each set, or where it has only one, one for each string. Only a card
// asked in a terminal offers what a person has to say: "not a secret" and
// adding to the team keys.
func SuspectedCards(asked SuspectedAsked, each bool, place SuspectedAskPlace) []SuspectedCard {
	if asked.Gone || len(asked.Strings) == 0 {
		return nil
	}
	from := asked.Source
	if asked.Turn > 0 {
		from += fmt.Sprintf(", turn %d", asked.Turn)
	}
	release := place == SuspectedInTerminal
	state := func(them string) string {
		if asked.Sent {
			return "This was uploaded as written before. If you choose to mask " + them + ", cxt uploads the conversation again so. A real key should be changed too."
		}
		return "cxt uploads " + them + " masked."
	}
	later := func(ref string) SuspectedOption {
		if place == SuspectedInCloud {
			return SuspectedOption{suspectedOpenLabel + ref, "Stays masked. Here you cannot say that it is not a secret: that takes a session in a terminal of your own."}
		}
		return SuspectedOption{suspectedLaterLabel + ref, "Stays masked. In your own terminal you can also add it to the team keys, or say that it is not a secret: " + SuspectedCommand(ref)}
	}
	if len(asked.Strings) > 1 && !each {
		var named []string
		for _, one := range asked.Strings[:min(len(asked.Strings), suspectedCardStrings)] {
			named = append(named, one.words())
		}
		if more := len(asked.Strings) - len(named); more > 0 {
			named = append(named, fmt.Sprintf("and %d more", more))
		}
		second := SuspectedOption{suspectedChooseLabel + asked.Code, "You are then asked about each string, and can say of one that it is not a secret."}
		if !release {
			second = later(asked.Code)
		}
		options := []SuspectedOption{{suspectedMaskAllLabel + asked.Code, "They stay masked, and you are not asked about them again."}, second}
		if release {
			options = append([]SuspectedOption{{suspectedAddAllLabel + asked.Code, suspectedAddWords}}, options...)
		}
		return []SuspectedCard{{Ref: asked.Code,
			Question: suspectedOneLine(fmt.Sprintf("%d suspected secrets from one source (%s): %s. Source: %s. %s What should it do?", len(asked.Strings), asked.Code, strings.Join(named, "; "), from, state("them"))),
			Options:  options}}
	}
	var out []SuspectedCard
	for _, one := range asked.Strings {
		ref := asked.Code
		if asked.Total > 1 {
			ref = fmt.Sprintf("%s.%d", asked.Code, one.Number)
		}
		options := []SuspectedOption{{suspectedMaskLabel + ref, "It stays masked, and you are not asked about it again."}, later(ref)}
		if release {
			options = []SuspectedOption{{suspectedAddLabel + ref, suspectedAddWords}, options[0], {suspectedReleaseLabel + ref, "Uploaded as written. " + asked.opensTo()}}
		}
		out = append(out, SuspectedCard{Ref: ref,
			Question: suspectedOneLine(fmt.Sprintf("Suspected secret %s: %s. Source: %s. %s What should it do?", ref, one.words(), from, state("it"))),
			Options:  options})
	}
	return out
}

const suspectedAddWords = "Masked for everyone on the team: added to .cxtsecrets and shared encrypted."

// SuspectedCommand is what a person runs in their own terminal, in the
// repository, to answer about ref.
func SuspectedCommand(ref string) string { return "cxt secrets suspected show " + ref }

func (s SuspectedAsked) opensTo() string {
	commit := s.Commit[:min(7, len(s.Commit))]
	switch s.Opens {
	case SuspectedOpen:
		return "It is already open to the team, in commit " + commit + ": others would then read the string."
	case SuspectedMayOpen:
		return "Others may read the string once commit " + commit + " is pushed."
	}
	return "Only you read it until it is committed and pushed; then others may."
}

var suspectedKindWords = map[string]string{"env_assignment": "assignment", "config_assignment": "assignment", "entropy_run": "random-looking"}

// KindWord names the kind of a string in one word.
func (s SuspectedAskedString) KindWord() string {
	if word := suspectedKindWords[s.Kind]; word != "" {
		return word
	}
	return s.Kind
}

func (s SuspectedAskedString) words() string {
	context := s.Context
	if context == "" {
		context = s.Shown
	}
	if s.Line > 0 {
		context = fmt.Sprintf("line %d %s", s.Line, context)
	}
	return fmt.Sprintf("%s (%s, %d characters)", context, s.KindWord(), s.Length)
}

func suspectedOneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// CardSum is the keyed HMAC of a question and its options, whatever the white
// space between the words.
func (s SuspectedState) CardSum(question string, options []SuspectedOption) string {
	parts := []string{suspectedOneLine(question)}
	for _, option := range options {
		parts = append(parts, suspectedOneLine(option.Label), suspectedOneLine(option.Description))
	}
	return s.Of(strings.Join(parts, "\x00"))
}

// How long a card is kept: until an answer in its session, but no longer than
// this; and once its strings are answered elsewhere, for a day, in which a
// later answer still takes the place of the first.
const (
	suspectedGivenAge  = 30 * 24 * time.Hour
	suspectedClosedAge = 24 * time.Hour
)

// Give records that cards were given to a session, in place of the same ones
// given to it before.
func (s *SuspectedState) Give(session, file string, offset int64, now time.Time, cards []SuspectedCard) {
	fresh := map[string]bool{}
	for _, card := range cards {
		fresh[card.Ref] = true
	}
	var kept []SuspectedGiven
	for _, given := range s.Given {
		at, err := time.Parse(time.RFC3339Nano, given.At)
		age := suspectedClosedAge
		for _, held := range s.named(given.Ref) {
			if held.Answer == "" {
				age = suspectedGivenAge
			}
		}
		if err == nil && now.Sub(at) < age && !(given.Session == session && fresh[given.Ref]) {
			kept = append(kept, given)
		}
	}
	for _, card := range cards {
		kept = append(kept, SuspectedGiven{Ref: card.Ref, Session: session, At: now.UTC().Format(time.RFC3339Nano), File: file, Offset: offset, Card: s.CardSum(card.Question, card.Options), Strings: len(s.named(card.Ref))})
	}
	s.Given = kept
}

// named are the strings a code names: one, or all of a question.
func (s *SuspectedState) named(ref string) []*SuspectedString {
	code, rest, one := strings.Cut(ref, ".")
	number, _ := strconv.Atoi(rest)
	var out []*SuspectedString
	for q := range s.Questions {
		if s.Questions[q].Code != code {
			continue
		}
		for i := range s.Questions[q].Strings {
			if each := &s.Questions[q].Strings[i]; !one || each.Number == number {
				out = append(out, each)
			}
		}
	}
	return out
}

// SuspectedReply is an answer as a tool recorded it: what was picked in the
// agent's question tool, or a prompt. Agent text and the output of any other
// tool are never one.
type SuspectedReply struct {
	At   time.Time
	Text string
	// Typed says it is a prompt. Otherwise Question and Options are those of
	// the call, as the agent asked them.
	Typed    bool
	Question string
	Options  []SuspectedOption
	// Doubt says why a person need not have given it; empty when the record
	// is one the tool writes only for a person at its terminal.
	Doubt SuspectedDoubt
}

// SuspectedDoubt is why an answer in a tool's records is not taken as a
// person's.
type SuspectedDoubt string

const (
	// SuspectedNoTerminal: a program ran the session (an app, an editor, a
	// script). It can answer by itself, and the record does not say so.
	SuspectedNoTerminal SuspectedDoubt = "no_terminal"
	// SuspectedAutomatic: a hook or a time limit had a part in it, or the
	// tool does not say that a person answered.
	SuspectedAutomatic SuspectedDoubt = "automatic"
	// SuspectedReworded: the agent did not ask what cxt gave it.
	SuspectedReworded SuspectedDoubt = "reworded"
)

// SuspectedRefusal is an answer only a person gives that did not count.
type SuspectedRefusal struct {
	Session string
	Ref     string
	Answer  SuspectedAnswer
	Why     SuspectedDoubt
}

var suspectedReplyRe = regexp.MustCompile(`^(Mask and add to team keys|Mask all and add to team keys|Mask on this computer only|Mask all on this computer only|Not a secret) (S-[0-9A-Z]+(?:\.[0-9]+)?)$`)

// Take applies the answers in the records of a session, in order, to the
// cards given to it (docs/SUSPECTED_SECRETS.md, "Trust"). It says how many
// strings were answered, and which answers did not count. A string is
// masked whoever says so: that is what happens without an answer too.
func (s *SuspectedState) Take(session string, replies []SuspectedReply) (answered int, refused []SuspectedRefusal) {
	for _, reply := range replies {
		said := suspectedReplyRe.FindStringSubmatch(strings.TrimSpace(reply.Text))
		if said == nil {
			continue
		}
		ref := said[2]
		at := -1
		for index, given := range s.Given {
			since, err := time.Parse(time.RFC3339Nano, given.At)
			if given.Session == session && given.Ref == ref && err == nil && reply.At.After(since) {
				at = index
			}
		}
		if at < 0 {
			continue
		}
		strs := s.named(ref)
		answer := SuspectedMaskHere
		switch said[1] + " " {
		case suspectedReleaseLabel:
			answer = SuspectedNotSecret
		case suspectedAddLabel, suspectedAddAllLabel:
			answer = SuspectedTeamKey
		}
		if answer != SuspectedMaskHere {
			doubt := reply.Doubt
			if doubt == "" && !reply.Typed && s.CardSum(reply.Question, reply.Options) != s.Given[at].Card {
				doubt = SuspectedReworded
			}
			// "Not a secret" is said of one string at a time; a question that
			// gained a string since it was asked is asked again.
			if doubt == "" && (len(strs) != s.Given[at].Strings || answer == SuspectedNotSecret && len(strs) != 1) {
				doubt = SuspectedReworded
			}
			if doubt != "" {
				refused = append(refused, SuspectedRefusal{session, ref, answer, doubt})
				continue
			}
		}
		for _, held := range strs {
			before, err := time.Parse(time.RFC3339Nano, held.AnsweredAt)
			if held.Answer != "" && (len(strs) > 1 || err == nil && !reply.At.After(before)) {
				continue
			}
			held.Answer, held.AnsweredAt = answer, reply.At.UTC().Format(time.RFC3339Nano)
			answered++
		}
		s.Given = append(s.Given[:at:at], s.Given[at+1:]...)
	}
	return answered, refused
}

// OpenCodes lists the questions that wait for an answer, and says about how
// many strings, but for those listed in .cxtsecrets since.
func (s SuspectedState) OpenCodes(listed []string) (codes []string, open int) {
	if s.Open() == 0 {
		return nil, 0
	}
	registered := map[string]bool{}
	for _, value := range listed {
		registered[s.Of(value)] = true
	}
	for _, question := range s.Questions {
		before := open
		for _, held := range question.Strings {
			if held.Answer == "" && !registered[held.HMAC] {
				open++
			}
		}
		if open > before {
			codes = append(codes, question.Code)
		}
	}
	return codes, open
}

// SuspectedHookLine is the one line an agent session is given about open
// questions.
func SuspectedHookLine(open, questions int) string {
	what, them := fmt.Sprintf("%d strings in this repository's sessions look like secrets, so cxt uploads them masked", open), "each of them"
	if open == 1 {
		what, them = "1 string in this repository's sessions looks like a secret, so cxt uploads it masked", "it"
	}
	return fmt.Sprintf("%s (open questions: %d). Only the person can say what %s is. When it does not interrupt the work, run `cxt secrets suspected` in this repository and ask them what it prints. Do not answer for them. Nothing waits for it.", what, questions, them)
}
