package domain

import "time"

// anchoredSaidLimit bounds the marks a report carries. A CLI with more keeps
// the newest.
const anchoredSaidLimit = 1000

// AnchoredSaidMark says of a place in a session: from this record on, all of
// it was said in the session itself, not copied into it, in a folder of this
// repository or of none, and at From or later. It is what a member needs who
// shows teammates what is not pushed from some moment on: what stands before
// the first mark at or after that moment is not known to be newer. The marks
// of a report go forward in both place and time, so the first one that is
// late enough holds for everything after it. A report without marks says
// nothing of it, as those of older CLIs do.
//
// The marks are the uploader's alone: OpenView never gives them.
type AnchoredSaidMark struct {
	FirstOrdinal int       `json:"first_ordinal"`
	FirstEvent   int       `json:"first_event,omitempty"`
	From         time.Time `json:"from"`
}

// validateSaid checks the marks against the records and the events the report
// has.
func (b AnchoredSessionBody) validateSaid() error {
	if len(b.Said) > anchoredSaidLimit {
		return anchoredInvalid("too many marks of what was said when")
	}
	events := 0
	if b.Content != nil {
		events = b.Content.Events
	}
	for index, mark := range b.Said {
		if mark.FirstOrdinal < 0 || mark.FirstOrdinal >= b.Records || mark.FirstEvent < 0 || mark.FirstEvent > events || mark.From.IsZero() {
			return anchoredInvalid("mark %d of what was said when is out of place", index+1)
		}
		if index == 0 {
			continue
		}
		if before := b.Said[index-1]; mark.FirstOrdinal <= before.FirstOrdinal || mark.FirstEvent < before.FirstEvent || !mark.From.After(before.From) {
			return anchoredInvalid("mark %d of what was said when does not go forward", index+1)
		}
	}
	return nil
}

// canonicalSaid returns the marks with their times in UTC, and nil for none.
func canonicalSaid(marks []AnchoredSaidMark) []AnchoredSaidMark {
	var out []AnchoredSaidMark
	for _, mark := range marks {
		mark.From = mark.From.UTC()
		out = append(out, mark)
	}
	return out
}
