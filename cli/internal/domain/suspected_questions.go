package domain

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// SuspectedStateVersion is the layout of the state of suspected strings.
const SuspectedStateVersion = 1

// SuspectedState is what cxt remembers, on this computer and for one clone,
// of the strings that look like secrets (docs/SUSPECTED_SECRETS.md): the
// questions about them and the answers. It never holds a string, only its
// keyed HMAC and where it is.
type SuspectedState struct {
	Version int `json:"version"`
	// Key is the random key of the HMACs, in hexadecimal. It stays here.
	Key string `json:"key"`
	// Asking keeps the step on whatever the setting says: the state before
	// this one could not be read, so what it held masked is not known.
	// Setting secrets.suspected clears it.
	Asking bool `json:"asking,omitempty"`
	// Uploaded names the sessions that were uploaded before the setting was
	// turned on, with the time of the last record uploaded then. Those
	// records are not looked through: that is done only on request.
	Uploaded map[string]string `json:"uploaded,omitempty"`
	// Sent is what Uploaded was before a person asked for those records to be
	// looked through too. A string met in them left as written once.
	Sent      map[string]string   `json:"sent,omitempty"`
	Questions []SuspectedQuestion `json:"questions,omitempty"`
	// Passed are the HMACs of strings a tracked file held when they were
	// first met. They stay so, whatever HEAD is later: the same records and
	// the same answers give the same document.
	Passed []string `json:"passed,omitempty"`
	// Given are the questions given to agent sessions whose records may hold
	// the answer.
	Given []SuspectedGiven `json:"given,omitempty"`
}

// SuspectedQuestion asks about the strings of one source: one record of a
// session.
type SuspectedQuestion struct {
	Code     string            `json:"code"`
	Session  string            `json:"session"` // CollectorSessionKey
	Record   string            `json:"record"`
	OpenedAt string            `json:"opened_at"`
	Strings  []SuspectedString `json:"strings"`
}

// SuspectedString is one string of a question. Number is its place in the
// question, as in S-7Q4K.2.
type SuspectedString struct {
	Number int    `json:"number"`
	HMAC   string `json:"hmac"`
	Kind   string `json:"kind"`
	Length int    `json:"length"`
	// Answer is empty until a person answers. A string with no answer is
	// masked.
	Answer     SuspectedAnswer `json:"answer,omitempty"`
	AnsweredAt string          `json:"answered_at,omitempty"`
	// Sent says that it was uploaded as written before it was asked about.
	Sent bool `json:"sent,omitempty"`
	// Places holds the first place in each session the string was met in;
	// the first is the one the question names.
	Places []SuspectedPlace `json:"places"`
}

// SuspectedPlace is where a string is: a record, the line of the tool's file
// that holds it, and the offset in the text it is in, as that text is
// uploaded but for this step.
type SuspectedPlace struct {
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session_id"`
	Record    string       `json:"record"`
	File      string       `json:"file,omitempty"`
	Offset    int64        `json:"offset,omitempty"`
	Bytes     int          `json:"bytes,omitempty"`
	At        int          `json:"at"`
}

// SuspectedAnswer is what a person said a suspected string is.
type SuspectedAnswer string

const (
	// SuspectedMaskHere masks the string on this computer only.
	SuspectedMaskHere SuspectedAnswer = "mask"
	// SuspectedNotSecret uploads the string as written. Only a person says so.
	SuspectedNotSecret SuspectedAnswer = "not_secret"
	// SuspectedTeamKey masks the string here and lets cxt secrets add put it
	// in the team's .cxtsecrets. Only a person says so. Once it is added the
	// answer becomes SuspectedMaskHere, so that it is not added again if the
	// team takes it out.
	SuspectedTeamKey SuspectedAnswer = "team_key"
)

// Held reports whether the string leaves the computer only masked.
func (s SuspectedString) Held() bool { return s.Answer != SuspectedNotSecret }

// Of is the keyed HMAC of a value; empty when the state has no key.
func (s SuspectedState) Of(value string) string {
	key, err := hex.DecodeString(s.Key)
	if err != nil || len(key) < 16 {
		return ""
	}
	sum := hmac.New(sha256.New, key)
	sum.Write([]byte(value))
	return hex.EncodeToString(sum.Sum(nil))
}

// String finds the string with the HMAC; nil when there is none.
func (s *SuspectedState) String(sum string) *SuspectedString {
	for q := range s.Questions {
		for i := range s.Questions[q].Strings {
			if s.Questions[q].Strings[i].HMAC == sum {
				return &s.Questions[q].Strings[i]
			}
		}
	}
	return nil
}

// ScanUploaded lifts the marks of what was uploaded before the setting was
// turned on: those records are looked through from now on.
func (s *SuspectedState) ScanUploaded() {
	for session, at := range s.Uploaded {
		if s.Sent == nil {
			s.Sent = map[string]string{}
		}
		if s.Sent[session] == "" {
			s.Sent[session] = at
		}
	}
	s.Uploaded = nil
}

// FoundSent marks a string held masked as uploaded as written before. An
// answer that it is masked was given without knowing that, and changes from
// now on what was uploaded: it is asked about again.
func (s *SuspectedString) FoundSent() {
	if !s.Sent && s.Held() {
		s.Answer, s.AnsweredAt = "", ""
	}
	s.Sent = true
}

// SentOpen counts the strings uploaded as written before that nobody has
// answered about.
func (s SuspectedState) SentOpen() int {
	count := 0
	for _, question := range s.Questions {
		for _, held := range question.Strings {
			if held.Sent && held.Answer == "" {
				count++
			}
		}
	}
	return count
}

// SentMaskedDigest names the set of strings uploaded as written before that
// are masked by an answer; empty when there is none.
func (s SuspectedState) SentMaskedDigest() string {
	var masked []string
	for _, question := range s.Questions {
		for _, held := range question.Strings {
			if held.Sent && held.Answer != "" && held.Held() {
				masked = append(masked, held.HMAC)
			}
		}
	}
	if len(masked) == 0 {
		return ""
	}
	sort.Strings(masked)
	return Fingerprint(masked)
}

// HoldsAny reports whether any string is held masked.
func (s SuspectedState) HoldsAny() bool {
	for _, question := range s.Questions {
		for _, held := range question.Strings {
			if held.Held() {
				return true
			}
		}
	}
	return false
}

// Open counts the strings nobody has answered about.
func (s SuspectedState) Open() int {
	open := 0
	for _, question := range s.Questions {
		for _, held := range question.Strings {
			if held.Answer == "" {
				open++
			}
		}
	}
	return open
}

func (s SuspectedState) sums(held bool) []string {
	var out []string
	for _, question := range s.Questions {
		for _, each := range question.Strings {
			if each.Held() == held {
				out = append(out, each.HMAC)
			}
		}
	}
	sort.Strings(out)
	return out
}

// HeldDigest names the key and the set of strings held masked, with those of
// more taken as held too.
func (s SuspectedState) HeldDigest(more ...string) string {
	held := append(s.sums(true), more...)
	sort.Strings(held)
	return s.keyName() + "." + Fingerprint(held)
}

// SameKey reports whether a digest is of a state with this one's key.
func (s SuspectedState) SameKey(digest string) bool {
	return strings.HasPrefix(digest, s.keyName()+".")
}

func (s SuspectedState) keyName() string {
	name := s.Of("")
	return name[:min(16, len(name))]
}

// ReleasedDigest names the set of strings a person said are no secrets;
// empty when there is none.
func (s SuspectedState) ReleasedDigest() string {
	released := s.sums(false)
	if len(released) == 0 {
		return ""
	}
	return Fingerprint(released)
}
