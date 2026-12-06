package app

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// anchoredSearchSession is one conversation the query is looked for in: the
// document that holds it, and the session as the reader may read it.
type anchoredSearchSession struct {
	parts []domain.AnchoredContentPart
	view  domain.AnchoredSession
}

// anchoredSearchFound is what the repository itself answers: everything but
// the conversations, and the conversations to read.
type anchoredSearchFound struct {
	result   domain.AnchoredSearchResult
	sessions []anchoredSearchSession
}

// SearchAnchored looks for one query in everything the sessions tab shows
// and the caller may read: pull request titles, branch names, commit
// subjects, the conversations of sessions and manual notes. A part of
// another account's session that is not open is never searched into an
// answer, because a hit is placed in the session as the reader is given it.
func (s *Service) SearchAnchored(ctx context.Context, repo domain.ContentHash, raw string) (domain.AnchoredSearchResult, error) {
	if err := validateHashes(repo); err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	query, err := domain.NormalizeAnchoredSearchQuery(raw)
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	// One search at a time for each person: a client that sends many at
	// once (an agent's retries) cannot hold several database connections.
	actor, _ := inbound.RepositoryActor(ctx)
	if _, running := anchoredSearchesRunning.LoadOrStore(actor, struct{}{}); running {
		return domain.AnchoredSearchResult{}, domain.ErrSearchBusy
	}
	defer anchoredSearchesRunning.Delete(actor)
	found, err := repositoryRead(ctx, s, func(bound context.Context) (anchoredSearchFound, error) {
		return s.searchAnchoredRepository(bound, repo, query)
	})
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	result := found.result
	notes, err := s.ListAnchoredNotes(ctx, repo)
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	count := 0
	for _, note := range notes {
		snippet, ok := domain.AnchoredSnippet(note.Body, query)
		if !ok {
			continue
		}
		if count == domain.AnchoredSearchKindLimit {
			result.Truncated = true
			break
		}
		count++
		target, written := note.Target, note.UpdatedAt
		result.Hits = append(result.Hits, domain.AnchoredSearchHit{Kind: domain.AnchoredHitNote, Title: note.AuthorName, Snippet: snippet,
			NoteID: note.ID, Target: &target, At: &written})
	}
	segments, truncated, err := s.searchAnchoredConversations(ctx, repo, query, found.sessions)
	if err != nil {
		return domain.AnchoredSearchResult{}, err
	}
	result.Hits = append(result.Hits, segments...)
	result.Truncated = result.Truncated || truncated
	return result, nil
}

// searchAnchoredRepository answers the hits the provider cache and the
// reports themselves hold, and lists the conversations the reader may read,
// newest first.
func (s *Service) searchAnchoredRepository(ctx context.Context, repo domain.ContentHash, query string) (anchoredSearchFound, error) {
	found := anchoredSearchFound{result: domain.AnchoredSearchResult{Hits: []domain.AnchoredSearchHit{}}}
	limit := domain.AnchoredSearchKindLimit
	reader, err := s.anchoredReader(ctx)
	if err != nil {
		return found, err
	}
	remote, _, read, err := remoteGitCache(ctx, s.meta, repo)
	if err != nil {
		return found, err
	}
	commits := map[string]struct{}{}
	if read {
		pulls, err := remote.ListRemotePulls(ctx, repo)
		if err != nil {
			return found, err
		}
		count := 0
		for _, pull := range pulls {
			number := strconv.Itoa(pull.Number)
			if !strings.Contains(strings.ToLower(pull.Title), query) && !strings.Contains(strings.ToLower(pull.HeadRef), query) && query != number && query != "#"+number {
				continue
			}
			if count == limit {
				found.result.Truncated = true
				break
			}
			count++
			updated := pull.UpdatedAt
			found.result.Hits = append(found.result.Hits, domain.AnchoredSearchHit{Kind: domain.AnchoredHitPull, Title: pull.Title, Pull: pull.Number, Branch: pull.HeadRef, At: &updated})
		}
		branches, err := remote.ListRemoteBranches(ctx, repo)
		if err != nil {
			return found, err
		}
		count = 0
		for _, branch := range branches {
			if !strings.Contains(strings.ToLower(branch.Name), query) {
				continue
			}
			if count == limit {
				found.result.Truncated = true
				break
			}
			count++
			found.result.Hits = append(found.result.Hits, domain.AnchoredSearchHit{Kind: domain.AnchoredHitBranch, Title: branch.Name, Branch: branch.Name, Commit: branch.SHA})
		}
		stored, err := remote.SearchRemoteCommits(ctx, repo, query, limit+1)
		if err != nil {
			return found, err
		}
		if len(stored) > limit {
			stored, found.result.Truncated = stored[:limit], true
		}
		for _, commit := range stored {
			at := commit.CommittedAt
			commits[commit.SHA] = struct{}{}
			found.result.Hits = append(found.result.Hits, domain.AnchoredSearchHit{Kind: domain.AnchoredHitCommit, Title: commit.Subject, Commit: commit.SHA, At: &at})
		}
	}
	sessions, err := reader.store.ListRepositoryAnchoredSessions(ctx, repo)
	if err != nil {
		return found, err
	}
	reader.know(repo, sessions)
	sort.SliceStable(sessions, func(left, right int) bool { return sessions[left].UpdatedAt.After(sessions[right].UpdatedAt) })
	local := 0
	for _, session := range sessions {
		view, ok, err := reader.listed(ctx, repo, session)
		if err != nil {
			return found, err
		}
		if !ok {
			continue
		}
		// A commit only a report names: one the remote does not hold, or one
		// of a repository the server has not read.
		for _, segment := range view.Body.Segments {
			for _, commit := range segment.Commits {
				if _, listed := commits[commit.SHA]; listed || (!strings.Contains(strings.ToLower(commit.Subject), query) && !strings.HasPrefix(commit.SHA, query)) {
					continue
				}
				commits[commit.SHA] = struct{}{}
				if local == limit {
					found.result.Truncated = true
					continue
				}
				local++
				found.result.Hits = append(found.result.Hits, domain.AnchoredSearchHit{Kind: domain.AnchoredHitCommit, Title: commit.Subject, Commit: commit.SHA, At: commit.CreatedAt})
			}
		}
		if content := session.Body.Content; content != nil {
			found.sessions = append(found.sessions, anchoredSearchSession{parts: content.Parts, view: view})
		}
	}
	return found, nil
}

// searchAnchoredConversations reads the conversations for the query. The
// documents are read by the server for a reader whose access was already
// decided: a matching event is a hit only when it lies in a part of the view
// that reader is given.
func (s *Service) searchAnchoredConversations(ctx context.Context, repo domain.ContentHash, query string, sessions []anchoredSearchSession) ([]domain.AnchoredSearchHit, bool, error) {
	hits, truncated := []domain.AnchoredSearchHit{}, false
	if len(sessions) == 0 {
		return hits, false, nil
	}
	if utf8.RuneCountInString(query) < domain.AnchoredSearchTextMin {
		// Too short to search the conversations with an index: commits,
		// branches, pull requests and notes were searched.
		return hits, true, nil
	}
	deadline := time.Now().Add(anchoredSearchTextBudget)
	reads := inbound.WithSystemActor(ctx)
	// The store may say at once which documents hold the query at all. A
	// frequent word matches too much text, in every repository, for that to
	// finish in time; the conversations are then searched one by one, newest
	// first, until a page of hits is found or the budget is spent.
	matching, err := s.MatchingDocHashes(reads, repo, query)
	if errors.Is(err, domain.ErrSearchTooBroad) {
		matching, err = nil, nil
	}
	if err != nil {
		return nil, false, err
	}
	read := 0
	for _, session := range sessions {
		holds := matching == nil
		for _, part := range session.parts {
			holds = holds || matching[part.Doc]
		}
		if !holds {
			continue
		}
		if len(hits) >= domain.AnchoredSearchKindLimit || read == domain.AnchoredSearchSessions || time.Now().After(deadline) {
			truncated = true
			break
		}
		read++
		// The conversation is its documents one after another: a match is
		// placed by where its document begins in the conversation.
		kept, first, full := 0, 0, false
		for _, part := range session.parts {
			begins := first
			first += part.Events
			if full || (matching != nil && !matching[part.Doc]) {
				continue
			}
			// More events are asked for than are kept: a match in a part
			// that is not open to the reader is passed over.
			events, err := s.SearchDocEvents(reads, repo, part.Doc, query, -1, 200)
			if err != nil {
				// A conversation that cannot be read yet is left out; the
				// next search may find it.
				truncated = true
				continue
			}
			found := []domain.DocEventIndex{}
			for _, event := range events {
				if _, _, ok := session.view.Body.EventPart(begins + event.Index); !ok {
					continue
				}
				if kept == domain.AnchoredSearchSessionHits || len(hits)+len(found) == domain.AnchoredSearchKindLimit {
					truncated, full = true, true
					break
				}
				found = append(found, event)
				kept++
			}
			titles, times := s.anchoredSpeakers(reads, repo, part.Doc, session.view.Provider == domain.ProviderClaude && session.view.Body.Sub, found)
			for position, event := range found {
				index := begins + event.Index
				segmentNo, rest, _ := session.view.Body.EventPart(index)
				snippet, _ := domain.AnchoredSnippet(event.Text, query)
				// A hit is dated by when its message was recorded; when that
				// cannot be read, by the end of the part it is in.
				at := times[position]
				if at == nil {
					at = session.view.Body.PartEndedAt(segmentNo, rest)
				}
				hits = append(hits, domain.AnchoredSearchHit{Kind: domain.AnchoredHitSegment, Title: titles[position], Snippet: snippet,
					Provider: session.view.Provider, SessionID: session.view.SessionID, SegmentNo: segmentNo, Rest: rest, Event: &index, At: at})
			}
		}
	}
	return hits, truncated, nil
}

// anchoredSpeakerPrefix is how much of a matched event is read to learn
// whether another agent or the coding tool said it: the agent fields come
// first in its canonical form. An event no longer than this is read whole,
// and so also says when it was recorded.
const anchoredSpeakerPrefix = 16 << 10

// anchoredSpeakers names who said each matched message of one document, as a
// conversation hit is titled: "agent" for another agent's message, "notice"
// for what the coding tool wrote, "summary" for a compaction summary or a
// summary cxt seeded, and otherwise the speaker's role; in a Claude
// sub-session (sub), what is on the user's side is otherwise the parent's.
// The search index keeps only the role and the text, so the
// beginning of each message that is not a system or developer message is
// read for its agent fields, with the document opened once for all of them.
// When they cannot be read so, the messages are named by role and text alone.
// It also gives the time each message read whole was recorded at, or nil.
func (s *Service) anchoredSpeakers(ctx context.Context, repo, doc domain.ContentHash, sub bool, events []domain.DocEventIndex) ([]string, []*time.Time) {
	read := make([]int, 0, len(events))
	for _, event := range events {
		if role := domain.Role(event.Role); role != domain.RoleSystem && role != domain.RoleDeveloper {
			read = append(read, event.Index)
		}
	}
	var starts map[int][]byte
	if len(read) > 0 {
		if queries, err := s.newDocumentQueries(documentquery.LegacyCompatibility, false); err == nil {
			starts, _ = queries.ReadDocEventStarts(ctx, repo, doc, read, anchoredSpeakerPrefix)
		}
	}
	speaker := domain.ConversationSpeaker
	if sub {
		speaker = domain.SubSessionSpeaker
	}
	titles := make([]string, len(events))
	times := make([]*time.Time, len(events))
	for position, event := range events {
		agent, author := false, ""
		if start, ok := starts[event.Index]; ok {
			agent, author = domain.CIREventAgentMarks(start)
			times[position] = domain.CIREventTime(start)
		}
		titles[position] = speaker(domain.Role(event.Role), agent, author, event.Text)
	}
	return titles, times
}

// anchoredSearchTextBudget is how long one search reads conversations at
// most; past it, the answer says it is truncated.
const anchoredSearchTextBudget = 5 * time.Second

// anchoredSearchesRunning holds the people a search runs for.
var anchoredSearchesRunning sync.Map

var _ inbound.AnchoredSearch = (*Service)(nil)
