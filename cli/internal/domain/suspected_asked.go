package domain

// SuspectedAsked is one question about suspected strings as a person is shown
// it: where the strings come from and what is left of each once it is
// shortened. No text of it holds a suspected string in full.
type SuspectedAsked struct {
	Code string
	// Session names the tool and the session; Turn is the person's message
	// the strings came after, counted from one, or zero before the first.
	Session SessionUploadKey
	Turn    int
	At      string // RFC 3339
	Prompt  string
	Source  string
	Opens   SuspectedOpens
	// Commit is the commit Opens speaks of.
	Commit  string
	Strings []SuspectedAskedString
	// Total is how many strings the question has, answered ones too.
	Total int
	// Gone says that the record cannot be read any more, so nothing else is
	// known. The strings stay masked.
	Gone bool
}

// SuspectedAskedString is one string of a question.
type SuspectedAskedString struct {
	Number int
	Kind   string
	Length int
	// Shown is the string shortened, Line its line in the source, zero when
	// the source has one line or none is known, and Context the text around
	// it.
	Shown   string
	Line    int
	Context string
	// Others counts the other sessions the string was met in.
	Others int
	// Sent says that it was uploaded as written before it was asked about, and
	// MaybeSent that an earlier upload may hold it as written
	// (SuspectedString.MaybeSent). Released says that the answer "not a
	// secret" was replaced.
	Sent, MaybeSent, Released bool
	// Answer is empty while nobody has answered.
	Answer SuspectedAnswer
}

// held reports whether the string leaves the computer only masked.
func (s SuspectedAskedString) held() bool { return s.Answer != SuspectedNotSecret }

// SuspectedOpens says who reads the masked text.
type SuspectedOpens string

const (
	// SuspectedNotCommitted: only the uploader reads it.
	SuspectedNotCommitted SuspectedOpens = "not_committed"
	// SuspectedMayOpen: its commit is not known to be on the remote.
	SuspectedMayOpen SuspectedOpens = "may_open"
	// SuspectedOpen: its commit, or a copy of it, is on the remote.
	SuspectedOpen SuspectedOpens = "open"
)

// SuspectedAskedList is the questions shown at a time, and how many strings
// and questions there are in all that nobody has answered.
type SuspectedAskedList struct {
	Asked     []SuspectedAsked
	Questions int
	Strings   int
	// ToAdd are the codes of the strings a person said to add to the team
	// keys that are not in .cxtsecrets yet.
	ToAdd []string
}

// SuspectedScan is what looking through the conversations uploaded before
// the setting was turned on gave.
type SuspectedScan struct {
	// Read, Unread and Gone count the sessions uploaded from this clone:
	// looked through, not readable now, and no longer on this computer.
	Read, Unread, Gone int
	// Sent is how many strings that were uploaded as written wait for an
	// answer.
	Sent int
}

// ShortenSuspected shortens a string for a person to know it by: at most four
// of its first and four of its last characters, together no more than a
// quarter of it, and none of a string shorter than 16.
func ShortenSuspected(value string) string {
	runes := []rune(value)
	if len(runes) < 16 {
		return "●●●"
	}
	shown := min(4, len(runes)/8)
	return string(runes[:shown]) + "…" + string(runes[len(runes)-shown:])
}
