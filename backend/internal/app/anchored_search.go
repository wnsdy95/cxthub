package app

import (
	"context"
	"log"
	"maps"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// anchoredSearchSession is one conversation the query is looked for in: the
// document that holds it, and the session as the reader may read it.
type anchoredSearchSession struct {
	parts []domain.AnchoredContentPart
	view  domain.AnchoredSession
	// runs are the events the reader may read, once one was asked for. In a
	// session with a piece they are set from the beginning.
	runs domain.EventRuns
	// piece is what its uploader shows this reader of it before it is pushed,
	// or nil.
	piece *anchoredSearchPiece
}

// holds reports whether the reader may read any event of the session from
// first up to end, which is not one of them.
func (session *anchoredSearchSession) holds(first, end int) bool {
	if session.runs == nil {
		session.runs = session.view.Body.OpenEvents()
	}
	return session.runs.Hold(first, end)
}

// anchoredSearchFound is what the repository itself answers: everything but
// the conversations, and the conversations to look in.
type anchoredSearchFound struct {
	result   domain.AnchoredSearchResult
	sessions []anchoredSearchSession
	// blocks says where the texts of the conversations are, as far as they
	// are indexed, and unlisted names those it does not say it of yet
	// (anchoredSearchDirectory).
	blocks   map[domain.ContentHash][]domain.ConversationBlock
	unlisted map[domain.ContentHash]struct{}
	// packs holds the words of the other documents, or is nil. unpacked
	// names those it held before the search went on without it: they are
	// unlisted, and it is known that they are indexed.
	packs    *searchPackSet
	unpacked map[domain.ContentHash]struct{}
	// lists, reports and notes are what the hits outside the conversations
	// were looked for in, and views what the reader may read of the reports.
	lists   *searchedRemote
	reports []*anchoredSearchReport
	notes   []domain.AnchoredNote
	views   anchoredSearchViews
}

// withPacks is what was found with other packs, or none. The documents these
// do not hold are among those it does not say it of yet where their texts are.
func (f anchoredSearchFound) withPacks(packs *searchPackSet) anchoredSearchFound {
	unlisted, unpacked := maps.Clone(f.unlisted), maps.Clone(f.unpacked)
	if unlisted == nil {
		unlisted = map[domain.ContentHash]struct{}{}
	}
	if unpacked == nil {
		unpacked = map[domain.ContentHash]struct{}{}
	}
	for _, session := range f.sessions {
		for _, part := range session.parts {
			if f.packs.holds(part.Doc) && !packs.holds(part.Doc) {
				unlisted[part.Doc], unpacked[part.Doc] = struct{}{}, struct{}{}
			}
		}
	}
	f.unlisted, f.unpacked, f.packs = unlisted, unpacked, packs
	return f
}

// anchoredSearchTimes says where the time of one search went: what the
// provider's lists hold, the reports, the packs, where the texts of the other
// conversations are, the lists of events read from the packs and how many
// groups of them, a look at the texts of what these name and at how many, the
// block texts read from the store and how many, the text index, the hits
// themselves, and who spoke in them.
type anchoredSearchTimes struct {
	remote, reports, packs, places, words, held, reading, matching, events, marks time.Duration
	groups, looked, blocks                                                        int
}

// SearchAnchored looks for one query in everything the sessions tab shows
// and the caller may read: pull request titles, branch names, commit
// subjects, the conversations of sessions and manual notes. When nothing has
// it as one phrase, it is looked for by its words (searchAnchoredWords). A part
// of another account's session that is not open is never searched into an
// answer, because a hit is placed in the session as the reader is given it.
func (s *Service) SearchAnchored(ctx context.Context, repo domain.ContentHash, raw string) (domain.AnchoredSearchResult, error) {
	if err := validateHashes(repo); err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	query, err := domain.NormalizeAnchoredSearchQuery(raw)
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	// A search waits for this before it takes its turn and its place, so that
	// it keeps neither from other searches meanwhile.
	prepared := s.awaitPreparation(ctx, repo)
	ctx, leave, err := s.enterSearch(ctx)
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	defer leave()
	began := time.Now()
	var took anchoredSearchTimes
	found, err := repositoryRead(ctx, s, func(bound context.Context) (anchoredSearchFound, error) {
		return s.searchAnchoredRepository(bound, repo, query, &took)
	})
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	listed := time.Now()
	deadline := listed.Add(anchoredSearchTextBudget)
	if s.searchBudget > 0 {
		deadline = listed.Add(s.searchBudget)
	}
	if s.openSearchPieces(ctx, repo, &found) {
		found.result.Truncated = true
	}
	result := found.result
	segments, truncated, err := s.searchAnchoredConversations(ctx, repo, query, &found, deadline, &took)
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	result.Hits = append(result.Hits, segments...)
	result.Truncated = result.Truncated || truncated
	step, phrased := "phrase", time.Now()
	// Two characters are one word, which was looked for already.
	short := utf8.RuneCountInString(query) < domain.AnchoredSearchTextMin
	if len(result.Hits) == 0 && !short && phrased.Before(deadline) {
		loose, err := s.searchAnchoredWords(ctx, repo, raw, query, &found, deadline, &took)
		if err != nil {
			return domain.AnchoredSearchResult{}, err
		}
		loose.Truncated = loose.Truncated || result.Truncated
		result, step = loose, loose.Match
	}
	if len(result.Hits) == 0 {
		inTime := phrased.Before(deadline) && result.Nothing != domain.AnchoredNothingInTime
		step, result.Nothing = "none", domain.AnchoredNothingHeld
		switch {
		case !inTime:
			result.Nothing = domain.AnchoredNothingInTime
		case short && result.Truncated:
			result.Nothing = domain.AnchoredNothingShort
		case result.Truncated:
			result.Nothing = domain.AnchoredNothingPart
		}
	}
	log.Printf("session search: %d ms (preparation %d, repository %d, of it remote lists %d, reports %d, packs %d, places %d, %d word groups read %d, %d events looked at %d, %d texts read %d, index %d, hits %d, speakers %d, separate words %d), %d sessions, %d hits, %s", (prepared + time.Since(began)).Milliseconds(), prepared.Milliseconds(), listed.Sub(began).Milliseconds(),
		took.remote.Milliseconds(), took.reports.Milliseconds(), took.packs.Milliseconds(), took.places.Milliseconds(), took.groups, took.words.Milliseconds(), took.looked, took.held.Milliseconds(), took.blocks, took.reading.Milliseconds(), took.matching.Milliseconds(), took.events.Milliseconds(), took.marks.Milliseconds(), time.Since(phrased).Milliseconds(), len(found.sessions), len(result.Hits), step)
	return result, nil
}

// enterSearch waits for the caller's turn to search, and for a place among
// what readers wait for. The caller ends both with the function returned.
func (s *Service) enterSearch(ctx context.Context) (context.Context, func(), error) {
	actor, _ := inbound.RepositoryActor(ctx)
	leave, err := s.searchTurns.enter(ctx, actor)
	if err != nil {
		return ctx, nil, err
	}
	ctx, release, err := AcquireResources(ctx, ResourceInteractive)
	if err != nil {
		leave()
		return ctx, nil, err
	}
	return ctx, func() { release(); leave() }, nil
}

// searchAnchoredRepository answers the hits the provider cache and the
// reports themselves hold, and lists the conversations the reader may read,
// newest first.
func (s *Service) searchAnchoredRepository(ctx context.Context, repo domain.ContentHash, query string, took *anchoredSearchTimes) (anchoredSearchFound, error) {
	found := anchoredSearchFound{result: domain.AnchoredSearchResult{Hits: []domain.AnchoredSearchHit{}}}
	limit := domain.AnchoredSearchKindLimit
	actor, err := anchoredReadActor(ctx)
	if err != nil {
		return found, err
	}
	began := time.Now()
	commits, lists, err := s.searchRemote(ctx, repo, query, &found.result)
	took.remote = time.Since(began)
	if err != nil {
		return found, err
	}
	directory, err := s.anchoredSearchReports(ctx, repo, took)
	if err != nil {
		return found, err
	}
	views, err := s.anchoredSearchViews(ctx, repo, actor, directory)
	if err != nil {
		return found, err
	}
	reported := reportedCommits{listed: commits}
	for _, report := range directory.reports {
		view, ok := views.of(report)
		if !ok {
			continue
		}
		if report.session.Body.Content != nil {
			found.sessions = append(found.sessions, views.session(report, view))
		}
		if strings.Contains(report.commits, query) {
			reported.add(view, func(commit domain.AnchoredCommit) bool {
				return strings.Contains(strings.ToLower(commit.Subject), query) || strings.HasPrefix(commit.SHA, query)
			})
		}
	}
	local := reported.newest()
	if len(local) > limit {
		local, found.result.Truncated = local[:limit], true
	}
	found.result.Hits = append(found.result.Hits, local...)
	found.blocks, found.unlisted, found.packs = directory.blocks, directory.unlisted, directory.packs
	notes, err := s.ListAnchoredNotes(ctx, repo)
	if err != nil {
		return found, err
	}
	found.lists, found.reports, found.notes, found.views = lists, directory.reports, notes, views
	count := 0
	for _, note := range notes {
		snippet, ok := domain.AnchoredSnippet(note.Body, query)
		if !ok {
			continue
		}
		if count == limit {
			found.result.Truncated = true
			break
		}
		count++
		found.result.Hits = append(found.result.Hits, noteSearchHit(note, snippet))
	}
	return found, nil
}

func noteSearchHit(note domain.AnchoredNote, snippet string) domain.AnchoredSearchHit {
	return domain.AnchoredSearchHit{Kind: domain.AnchoredHitNote, Title: note.AuthorName, Snippet: snippet, NoteID: note.ID, Target: &note.Target, At: &note.UpdatedAt}
}

// reportedCommits gathers commits only a report names: one the remote does
// not hold, or one of a repository the server has not read. listed holds the
// numbers of those that were found on the remote.
type reportedCommits struct {
	listed map[string]struct{}
	placed map[string]int
	hits   []domain.AnchoredSearchHit
}

// add gathers those of a session that are asked for, as the reader may read
// the session.
func (c *reportedCommits) add(view domain.AnchoredSession, asked func(domain.AnchoredCommit) bool) {
	for _, segment := range view.Body.Segments {
		for _, commit := range segment.Commits {
			if _, listed := c.listed[commit.SHA]; listed || !asked(commit) {
				continue
			}
			at, again := c.placed[commit.SHA]
			if !again {
				if c.placed == nil {
					c.placed = map[string]int{}
				}
				c.placed[commit.SHA] = len(c.hits)
				hit := domain.AnchoredSearchHit{Kind: domain.AnchoredHitCommit, Title: commit.Subject, Commit: commit.SHA, At: commit.CreatedAt}
				if segment.MembersOnly {
					hit.Shown = view.Body.Shown
				}
				c.hits = append(c.hits, hit)
				continue
			}
			if c.hits[at].At == nil {
				c.hits[at].At = commit.CreatedAt
			}
			if !segment.MembersOnly {
				// Another session tells everybody of it.
				c.hits[at].Shown = nil
			}
		}
	}
}

// newest lists what was gathered. Reports come in the order of their sessions,
// and a report names its commits oldest first: the newest are chosen only when
// all are known.
func (c *reportedCommits) newest() []domain.AnchoredSearchHit {
	sort.Slice(c.hits, func(i, j int) bool { return newerSearchHit(c.hits[i], c.hits[j]) })
	return c.hits
}

// newerSearchHit puts the newest hit first, as the commits of the remote are
// listed, and hits without a time last.
func newerSearchHit(a, b domain.AnchoredSearchHit) bool {
	switch {
	case a.At == nil || b.At == nil:
		if (a.At == nil) != (b.At == nil) {
			return b.At == nil
		}
	case !a.At.Equal(*b.At):
		return a.At.After(*b.At)
	}
	return a.Commit > b.Commit
}

// anchoredSpeakerPrefix is how much of a matched event is read to learn
// whether another agent or the coding tool said it: the agent fields come
// first in its canonical form. An event no longer than this is read whole,
// and so also says when it was recorded.
const anchoredSpeakerPrefix = 16 << 10

var _ inbound.AnchoredSearch = (*Service)(nil)
