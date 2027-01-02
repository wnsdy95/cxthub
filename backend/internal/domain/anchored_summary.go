package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// A summary is what a CLI wrote down of a session when the session made a
// commit: what was done, the facts worth keeping, and what is left to do. It
// belongs to one session and one commit a segment of that session ends at.
// A summary is made to be shared, so a session that made no commit has none.
// It is read under the rule of its segment: by the uploader always, by anyone
// else once the commit is pushed.

const (
	// AnchoredSummaryBodyLimit is the most bytes a summary's request holds.
	AnchoredSummaryBodyLimit = 512 << 10

	anchoredSummaryTextLimit  = 64 << 10
	anchoredSummaryItemLimit  = 4 << 10
	anchoredSummaryItemsLimit = 256
)

// AnchoredSummaryBody is the text of a summary.
type AnchoredSummaryBody struct {
	Summary   string   `json:"summary"`
	KeyFacts  []string `json:"key_facts"`
	OpenTasks []string `json:"open_tasks"`
	// TasksAuthoritative says that the open tasks are the tool's own list,
	// taken from the summary the tool wrote of its conversation, and not
	// what a CLI picked out of the conversation. Only such a list is given
	// to another session as what is left to do.
	TasksAuthoritative bool `json:"tasks_authoritative,omitempty"`
}

// Canonical returns the body as it is stored and hashed: lists are never null.
func (b AnchoredSummaryBody) Canonical() AnchoredSummaryBody {
	b.KeyFacts, b.OpenTasks = append([]string{}, b.KeyFacts...), append([]string{}, b.OpenTasks...)
	return b
}

func anchoredSummaryText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// Validate reports whether the body can be stored: text within its limits,
// and something said.
func (b AnchoredSummaryBody) Validate() error {
	if !anchoredSummaryText(b.Summary, anchoredSummaryTextLimit) {
		return fmt.Errorf("%w: anchored summary: the summary is too long or not text", ErrValidation)
	}
	if len(b.KeyFacts) > anchoredSummaryItemsLimit || len(b.OpenTasks) > anchoredSummaryItemsLimit {
		return fmt.Errorf("%w: anchored summary: too many items", ErrValidation)
	}
	said := strings.TrimSpace(b.Summary) != ""
	for _, list := range [][]string{b.KeyFacts, b.OpenTasks} {
		for _, item := range list {
			if strings.TrimSpace(item) == "" || !anchoredSummaryText(item, anchoredSummaryItemLimit) {
				return fmt.Errorf("%w: anchored summary: an item is empty, too long or not text", ErrValidation)
			}
			said = true
		}
	}
	if !said {
		return fmt.Errorf("%w: anchored summary: nothing is said", ErrValidation)
	}
	return nil
}

// Hash identifies the body's content.
func (b AnchoredSummaryBody) Hash() (ContentHash, error) {
	encoded, err := json.Marshal(b.Canonical())
	if err != nil {
		return "", err
	}
	return HashContent(encoded), nil
}

// AnchoredSummary is the summary of one session at one commit.
type AnchoredSummary struct {
	RepoID    ContentHash         `json:"repo_id"`
	Provider  ProviderKind        `json:"provider"`
	SessionID string              `json:"session_id"`
	Commit    string              `json:"commit"`
	BodyHash  ContentHash         `json:"body_hash"`
	Body      AnchoredSummaryBody `json:"body"`
	CreatedAt time.Time           `json:"created_at"`
	UpdatedAt time.Time           `json:"updated_at"`

	// SegmentNo, Uploader and UploaderName are filled when summaries are
	// read: the segment of the session that ends at the commit, the account
	// the session belongs to, and its public handle for a reader who is not
	// that account. They are never stored.
	SegmentNo    int    `json:"segment_no,omitempty"`
	Uploader     string `json:"uploader,omitempty"`
	UploaderName string `json:"uploader_name,omitempty"`
	// At and Pull are filled when summaries are read along a branch: the
	// commit of the walk the summary stands at, and the pull request through
	// which it stands there. At is Commit itself, or the commit a pull
	// request was merged or squashed as (Pull is then its number), or the
	// copy a rebase or cherry-pick made of Commit. They are never stored.
	At   string `json:"at,omitempty"`
	Pull int    `json:"pull,omitempty"`
}

// Validate reports whether the summary can be stored.
func (s AnchoredSummary) Validate() error {
	if err := ValidateContentHash(s.RepoID); err != nil {
		return err
	}
	if !ValidAnchoredSessionKey(s.Provider, s.SessionID) || !ValidAnchoredCommitSHA(s.Commit) {
		return fmt.Errorf("%w: anchored summary: invalid session or commit", ErrValidation)
	}
	if err := s.Body.Validate(); err != nil {
		return err
	}
	hash, err := s.Body.Hash()
	if err != nil {
		return err
	}
	if hash != s.BodyHash || s.CreatedAt.IsZero() || s.UpdatedAt.Before(s.CreatedAt) || s.SegmentNo != 0 || s.Uploader != "" || s.UploaderName != "" || s.At != "" || s.Pull != 0 {
		return fmt.Errorf("%w: anchored summary: the stored form does not agree with its content", ErrValidation)
	}
	return nil
}

// AnchoredMemoryLimit is the most summaries one read along a branch answers.
const AnchoredMemoryLimit = 20

// AnchoredMemoryLocalCommits is the most commits of the caller's own folder
// one read along a branch may name.
const AnchoredMemoryLocalCommits = 50

// AnchoredMemory is what the summaries say along a branch, the summary of
// the newest commit first. It is found by walking back through the commits
// the server read from the hosting provider, so it goes on into the commits
// the branch started from: the newest summary of the branch itself comes
// first, and where the branch has none, that of the branch it was made from.
//
// When the caller names the commits of its own folder and the server holds
// some of them, the walk starts at those: every summary then stands at a
// commit the folder has, whether or not the remote holds the branch, and
// whatever the remote's branch went on to. Otherwise it starts at the
// branch's newest commit on the remote, and a caller that names no commit
// is read along the default branch when the remote holds no branch of that
// name.
//
// Each summary is given as another session is given it
// (AnchoredSummaryBody.Carried): what was true only for the session that
// wrote it is left out, and a summary that then says nothing is passed over.
// BodyHash still names the text as it is stored.
type AnchoredMemory struct {
	// Branch is the branch of the remote that was asked for, or the default
	// branch it was read as, and Head its newest commit there. Both are empty
	// when the remote was not read yet, and when the remote holds no branch
	// of the name asked for and the walk started at the caller's commits.
	Branch string `json:"branch,omitempty"`
	Head   string `json:"head,omitempty"`
	// Base is the newest of the caller's commits the server holds, when the
	// walk started at the caller's commits: how far the server has seen the
	// folder's history on the remote.
	Base string `json:"base,omitempty"`
	// Walked counts the commits of the remote the walk went through.
	Walked    int               `json:"walked"`
	Summaries []AnchoredSummary `json:"summaries"`
	// Notes are what people wrote by hand about the commits of the walk, the
	// note of the newest commit first.
	Notes []AnchoredMemoryNote `json:"notes,omitempty"`
	// OwnRests are the caller's own sessions that went on after a commit
	// looked at, or on the branch asked for, without another commit: no
	// summary holds what was said there. The newest comes first.
	OwnRests []AnchoredOwnRest `json:"own_rests,omitempty"`
	// Rests says where teammates show the reader what is not pushed yet, the
	// newest first. They are found whether the remote was read or not.
	Rests []AnchoredRest `json:"rests,omitempty"`
}

const (
	// AnchoredOwnRestLimit is the most of these sessions one answer names:
	// one more than a session is told of, as it may itself be among them.
	AnchoredOwnRestLimit = 4
	// AnchoredOwnRestAge is how long ago the last record of one may be. The
	// web's On Hold list sets a part aside after the same time.
	AnchoredOwnRestAge = 14 * 24 * time.Hour
)

// AnchoredOwnRest names a session of the caller's own whose part after its
// last commit holds work. AfterCommit is the commit the session made last, by
// the number it has among those looked at, and is empty when that one is not
// among them.
type AnchoredOwnRest struct {
	Provider    ProviderKind `json:"provider"`
	SessionID   string       `json:"session"`
	Title       string       `json:"title,omitempty"`
	AfterCommit string       `json:"after_commit,omitempty"`
	LastAt      time.Time    `json:"last_at"`
}

// AnchoredOwnRestOf returns what a session of the caller's own left after its
// last commit, or false when that is nothing to tell another of their
// sessions: the session is archived, or another one spawned it and it is
// found in that one; a single turn that ran no command, such as a closing
// question; older than AnchoredOwnRestAge; or work that stands neither after
// a commit at knows nor on the branch.
func AnchoredOwnRestOf(session AnchoredSession, branch string, now time.Time, at func(sha string) (string, bool)) (AnchoredOwnRest, bool) {
	body := session.Body
	part := body.Uncommitted
	if session.Archived() || body.Parent != "" || part == nil || len(part.Turns) < 2 && part.Commands == 0 {
		return AnchoredOwnRest{}, false
	}
	ended := part.EndedAt
	if ended == nil {
		ended = body.EndedAt
	}
	if ended == nil || now.Sub(*ended) >= AnchoredOwnRestAge {
		return AnchoredOwnRest{}, false
	}
	rest := AnchoredOwnRest{Provider: session.Provider, SessionID: session.SessionID, LastAt: *ended}
	if body.Title != nil {
		rest.Title = body.Title.Text
	}
	if len(body.Segments) > 0 {
		for _, commit := range body.Segments[len(body.Segments)-1].Commits {
			if place, there := at(commit.SHA); there {
				rest.AfterCommit = place
			}
		}
	}
	there := rest.AfterCommit != ""
	for _, place := range part.Places {
		there = there || branch != "" && place.Branch == branch
	}
	return rest, there
}

const (
	// AnchoredMemoryNotes is the most notes one answer holds.
	AnchoredMemoryNotes = 3
	// AnchoredMemoryNoteRunes is how much of a note it gives.
	AnchoredMemoryNoteRunes = 2000
)

// AnchoredMemoryNote is a note as it is given beside the summaries. At is the
// commit of the walk it stands at when that is not the one it was written
// about, and Cut says that its text goes on.
type AnchoredMemoryNote struct {
	Commit string `json:"commit"`
	At     string `json:"at,omitempty"`
	// Author is the account; only its public handle is sent.
	Author     string    `json:"-"`
	AuthorName string    `json:"author,omitempty"`
	WrittenAt  time.Time `json:"written_at"`
	Text       string    `json:"text"`
	Cut        bool      `json:"cut,omitempty"`
}

// AnchoredMemoryNoteOf gives a note about a commit that stands at another.
func AnchoredMemoryNoteOf(note AnchoredNote, at string) AnchoredMemoryNote {
	given := AnchoredMemoryNote{Commit: note.Target.Commit, Author: note.Author, AuthorName: note.AuthorName, WrittenAt: note.UpdatedAt, Text: note.Body}
	if at != note.Target.Commit {
		given.At = at
	}
	if runes := []rune(note.Body); len(runes) > AnchoredMemoryNoteRunes {
		given.Text, given.Cut = string(runes[:AnchoredMemoryNoteRunes]), true
	}
	return given
}

const (
	// AnchoredRestLimit is the most rests one answer names.
	AnchoredRestLimit = 3
	// AnchoredRestAge is how long ago the last thing in a rest may be.
	AnchoredRestAge = 14 * 24 * time.Hour
	// AnchoredRestAnswerRunes is how much of the last answer in it is given.
	AnchoredRestAnswerRunes = 2000
)

// Where the conversation of a rest stands to the commits that were looked at.
const (
	// AnchoredRestAfter: right after the session's commit that is named.
	AnchoredRestAfter = "after the commit in after_commit"
	// AnchoredRestLater: that commit is there, but the session made later ones
	// that are not pushed.
	AnchoredRestLater = "after a later commit that is not pushed"
	// AnchoredRestElsewhere: no commit of the session is among them.
	AnchoredRestElsewhere = "elsewhere in this repository"
)

// AnchoredRest points at the end of another person's session that is not
// pushed and that the reader reads because its uploader shows it: whose it is,
// where to begin reading, and after which commit it was said. AfterCommit is
// the newest of the session's commits among those looked at, by the number it
// has there, and CommitsNotPushed counts the ones it made after that and that
// are not open to everybody. Answer is the agent's last answer in it, and
// AnswerCut says that it goes on; what the person said is not given. A session
// another one spawned is not named: it is found in its parent.
type AnchoredRest struct {
	Provider         ProviderKind `json:"provider"`
	SessionID        string       `json:"session"`
	Uploader         string       `json:"uploader"`
	Name             string       `json:"name,omitempty"`
	AfterCommit      string       `json:"after_commit,omitempty"`
	Where            string       `json:"where"`
	CommitsNotPushed int          `json:"commits_not_pushed"`
	FromEvent        int          `json:"from_event"`
	LastTurnEvent    int          `json:"last_turn_event"`
	Since            time.Time    `json:"since"`
	LastAt           time.Time    `json:"last_at"`
	Answer           string       `json:"answer,omitempty"`
	AnswerCut        bool         `json:"answer_cut,omitempty"`
}

// Answers gives the rest the agent's last answer, as much as is given of one.
func (r *AnchoredRest) Answers(answer string) {
	runes := []rune(answer)
	if r.AnswerCut = len(runes) > AnchoredRestAnswerRunes; r.AnswerCut {
		answer = string(runes[:AnchoredRestAnswerRunes])
	}
	r.Answer = answer
}

// AnchoredRestOf returns the rest of a session as one reader is given it, or
// false when it has none that is new enough. at names a commit of the session
// as it stands among the commits looked at, and answers false for one that
// is not there. A segment that is hidden from the reader only counts.
func AnchoredRestOf(view AnchoredSession, piece AnchoredPiece, now time.Time, at func(sha string) (string, bool)) (AnchoredRest, bool) {
	if view.Body.Parent != "" || now.Sub(piece.LastAt) >= AnchoredRestAge {
		return AnchoredRest{}, false
	}
	rest := AnchoredRest{Provider: view.Provider, SessionID: view.SessionID, Uploader: view.Uploader, Where: AnchoredRestElsewhere,
		FromEvent: piece.FirstEvent, LastTurnEvent: piece.LastTurnEvent, Since: piece.Since, LastAt: piece.LastAt}
	for _, segment := range view.Body.Segments {
		if segment.Hidden {
			rest.CommitsNotPushed++
		}
		for _, commit := range segment.Commits {
			if place, there := at(commit.SHA); there {
				rest.AfterCommit, rest.CommitsNotPushed = place, 0
			} else if segment.MembersOnly {
				rest.CommitsNotPushed++
			}
		}
	}
	if rest.AfterCommit != "" {
		rest.Where = AnchoredRestAfter
		if rest.CommitsNotPushed > 0 {
			rest.Where = AnchoredRestLater
		}
	}
	return rest, true
}

// AnchoredSummaryReceipt answers a stored summary. Changed is false when the
// same text was stored before.
type AnchoredSummaryReceipt struct {
	BodyHash ContentHash `json:"body_hash"`
	Changed  bool        `json:"changed"`
}

// SegmentOfCommit returns the number of the segment that ends at the commit,
// or zero when none does or that segment is not open in this view.
func (b AnchoredSessionBody) SegmentOfCommit(sha string) int {
	for index, segment := range b.Segments {
		if segment.Hidden {
			continue
		}
		for _, commit := range segment.Commits {
			if commit.SHA == sha {
				return index + 1
			}
		}
	}
	return 0
}
