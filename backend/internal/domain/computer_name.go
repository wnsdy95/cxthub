package domain

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
)

// A computer's name, as cxt reports it with each session, worktree list and
// collector report (the machine label), often holds its owner's real name:
// a Mac is called "Alex-Kims-MacBook-Pro" unless renamed. The server keeps
// what cxt sent, and decides when it is read who is told the name:
//
//   - the account that uploaded it, always, so that it can tell its own
//     computers apart;
//   - any other reader only while that account shows its computers' names
//     (ShowComputerName, off by default). The choice holds for everything
//     the account uploaded, before and after it was made.
//
// Any other reader is given in its place a hidden computer: an identifier
// keyed with a random key of that account, which the server holds and never
// tells. The same computer of the same account is always given the same
// identifier, and two computers of an account different ones, so a reader can
// still tell them apart; the identifier says nothing of the name, and a name
// cannot be guessed from it without the key. Each computer of an account also
// has a number, given in the order the server first saw them and never
// changed, which the identifier carries so that a reader can call it
// "alex's computer 2". A name a member gave a collector
// is the member's choice to show, and is shown as before.

// DefaultShowComputerName is whether an account's computers' names are shown
// to other readers when the account has not chosen.
const DefaultShowComputerName = false

// ComputerNameSetting is what one account chose about its computers' names,
// with the key its hidden computers are made with and the number of each of
// its computers, by ComputerDigest. A setting without a key is that of an
// account the server does not know: its computers are not named.
type ComputerNameSetting struct {
	Shown   bool
	Key     []byte
	Numbers map[string]int
}

// hiddenComputerPrefix starts every hidden computer. hiddenComputerDigits is
// how many hexadecimal digits of the keyed digest end it.
const (
	hiddenComputerPrefix = "computer-"
	hiddenComputerDigits = 12
)

// A hidden computer is computer-<number>-<digest>, or computer-<digest> while
// the computer has no number yet.
var hiddenComputer = regexp.MustCompile(`^computer-(?:([1-9][0-9]{0,5})-)?([0-9a-f]{12})$`)

// ComputerDigest is the keyed digest that names, among the computers of the
// account whose key is key, the one named machine. It is empty without a key
// or a name. Migration 0205 computes the same digest in SQL.
func ComputerDigest(key []byte, machine string) string {
	if len(key) == 0 || machine == "" {
		return ""
	}
	return keyedComputerDigest(key, "computer", machine)[:hiddenComputerDigits]
}

// HiddenComputer is the identifier readers are given in place of the name of
// a computer of the account whose key is key, with its number when number is
// at least 1. It is empty without a key or a name.
func HiddenComputer(key []byte, machine string, number int) string {
	digest := ComputerDigest(key, machine)
	if digest == "" {
		return ""
	}
	if number >= 1 && number < 1000000 {
		return hiddenComputerPrefix + strconv.Itoa(number) + "-" + digest
	}
	return hiddenComputerPrefix + digest
}

// IsHiddenComputer reports whether label has the form HiddenComputer gives.
func IsHiddenComputer(label string) bool { return hiddenComputer.MatchString(label) }

// hiddenComputerDigest is the digest a hidden computer ends with, or empty.
func hiddenComputerDigest(label string) string {
	if match := hiddenComputer.FindStringSubmatch(label); match != nil {
		return match[2]
	}
	return ""
}

func keyedComputerDigest(key []byte, purpose, machine string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(purpose + "\x00" + machine))
	return hex.EncodeToString(mac.Sum(nil))
}

// ComputerNames says how one reader is told of the computers of the accounts
// in Settings. Reader is the account that reads, empty for a reader who is
// not signed in.
type ComputerNames struct {
	Reader   string
	Settings map[string]ComputerNameSetting
}

// Own reports whether the account is the reader's own.
func (c ComputerNames) Own(account string) bool { return c.Reader != "" && c.Reader == account }

// Shows reports whether the reader is told the names of the account's
// computers: they are the reader's own, or the account shows them.
func (c ComputerNames) Shows(account string) bool {
	return c.Own(account) || c.Settings[account].Shown
}

// Label is what the reader is told of the account's computer named machine:
// the name when the reader is told it, otherwise the hidden computer, which
// is empty when the account is not known.
func (c ComputerNames) Label(account, machine string) string {
	if machine == "" || c.Shows(account) {
		return machine
	}
	setting := c.Settings[account]
	return HiddenComputer(setting.Key, machine, setting.Numbers[ComputerDigest(setting.Key, machine)])
}

// Numbered reports whether the account's computer named machine has a number.
func (c ComputerNames) Numbered(account, machine string) bool {
	setting := c.Settings[account]
	digest := ComputerDigest(setting.Key, machine)
	return digest != "" && setting.Numbers[digest] >= 1
}

// Resolve finds which of the account's machines label names: the machine
// itself, or its hidden computer. A hidden computer is mapped back only with
// the account's key, from the machines the account is known to have.
func (c ComputerNames) Resolve(account, label string, machines []string) (string, bool) {
	for _, machine := range machines {
		if machine == label || (IsHiddenComputer(label) && ComputerDigest(c.Settings[account].Key, machine) == hiddenComputerDigest(label)) {
			return machine, true
		}
	}
	return "", false
}

// CollectorID is the ID readers are told of the collector of account under
// machine (its machine label, or its cloud session's key). It is keyed like a
// hidden computer, so it says nothing of the name either; it is empty when the
// account is not known.
func (c ComputerNames) CollectorID(account, machine string) string {
	key := c.Settings[account].Key
	if len(key) == 0 {
		return ""
	}
	return keyedComputerDigest(key, "collector", machine)[:20]
}

// ShowComputer gives view, the session as another reader reads it
// (OpenView), what that reader is told of the computer it was worked on:
// label in place of the machine label, and, when origins is true, the
// computer's name where each part shown was worked, as the uploader's CLI
// reported it.
func (s AnchoredSession) ShowComputer(view AnchoredSession, label string, origins bool) AnchoredSession {
	view.Body.Machine = label
	if !origins {
		return view
	}
	segments := make([]AnchoredSegment, len(view.Body.Segments))
	copy(segments, view.Body.Segments)
	for index := range segments {
		if index < len(s.Body.Segments) && segments[index].Origin != nil && s.Body.Segments[index].Origin != nil {
			origin := *segments[index].Origin
			origin.Computer = s.Body.Segments[index].Origin.Computer
			segments[index].Origin = &origin
		}
	}
	view.Body.Segments = segments
	if part, stored := view.Body.Uncommitted, s.Body.Uncommitted; part != nil && part.Origin != nil && stored != nil && stored.Origin != nil {
		cut := *part
		origin := *part.Origin
		origin.Computer = stored.Origin.Computer
		cut.Origin = &origin
		view.Body.Uncommitted = &cut
	}
	return view
}

// ShowComputerInSummary gives summary, the session as another reader lists
// it (OpenSummary), what ShowComputer gives its view.
func (s AnchoredSession) ShowComputerInSummary(summary AnchoredSessionSummary, label string, origins bool) AnchoredSessionSummary {
	summary.Machine = label
	if !origins {
		return summary
	}
	commits := make([]AnchoredSummaryCommit, len(summary.Commits))
	copy(commits, summary.Commits)
	for index := range commits {
		no := commits[index].SegmentNo
		if commits[index].Origin != nil && no >= 1 && no <= len(s.Body.Segments) && s.Body.Segments[no-1].Origin != nil {
			origin := *commits[index].Origin
			origin.Computer = s.Body.Segments[no-1].Origin.Computer
			commits[index].Origin = &origin
		}
	}
	summary.Commits = commits
	if part, stored := summary.Uncommitted, s.Body.Uncommitted; part != nil && part.Origin != nil && stored != nil && stored.Origin != nil {
		cut := *part
		origin := *part.Origin
		origin.Computer = stored.Origin.Computer
		cut.Origin = &origin
		summary.Uncommitted = &cut
	}
	return summary
}

// WithoutComputer is the report without the names of the computers it was
// worked on, for an uploader whose account is deleted, and whether it named
// any.
func (b AnchoredSessionBody) WithoutComputer() (AnchoredSessionBody, bool) {
	out := b.Canonical()
	named := out.Machine != ""
	out.Machine = ""
	origins := make([]*AnchoredOrigin, 0, len(out.Segments)+1)
	for _, segment := range out.Segments {
		origins = append(origins, segment.Origin)
	}
	if out.Uncommitted != nil {
		origins = append(origins, out.Uncommitted.Origin)
	}
	for _, origin := range origins {
		if origin != nil && origin.Computer != "" {
			origin.Computer, named = "", true
		}
	}
	return out, named
}
