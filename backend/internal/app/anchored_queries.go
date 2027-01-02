package app

import (
	"context"
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredFragmentEvents is the most events one piece of a conversation holds.
const anchoredFragmentEvents = 50

// ReadAnchoredSessionFragments reads a session's conversation from one event
// on, as pieces of JSON within a byte budget, and only what the caller may
// read of it. Where the event asked for is not open, reading goes on at the
// next open part; a page never crosses into a part that is not open. A page
// also ends where the document that holds its events ends; the next page goes
// on in the next document. The documents are read with the server's own
// access once that is decided, as the search does; no hash is ever answered.
//
// It never gives what an author shows teammates before it is pushed: a CLI
// continues a conversation from this, and its copy would keep that part.
func (s *Service) ReadAnchoredSessionFragments(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, index, offset, limit, budget int) (domain.AnchoredFragmentPage, error) {
	return s.readFragments(ctx, repo, provider, sessionID, false, index, offset, limit, budget)
}

// ReadShownSessionFragments is ReadAnchoredSessionFragments with what the
// author shows teammates before it is pushed. Every page of a session that
// has such a part says where it is (AnchoredFragmentPage.Shown).
func (s *Service) ReadShownSessionFragments(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, index, offset, limit, budget int) (domain.AnchoredFragmentPage, error) {
	return s.readFragments(ctx, repo, provider, sessionID, true, index, offset, limit, budget)
}

func (s *Service) readFragments(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, shown bool, index, offset, limit, budget int) (domain.AnchoredFragmentPage, error) {
	if index < 0 || offset < 0 || limit < 1 || limit > anchoredFragmentEvents || budget < 1 {
		return domain.AnchoredFragmentPage{}, fmt.Errorf("%w: invalid event range", domain.ErrValidation)
	}
	access, err := s.contentAccess(ctx, repo, provider, sessionID, shown)
	if err != nil {
		return domain.AnchoredFragmentPage{}, err
	}
	page := domain.AnchoredFragmentPage{Fragments: []domain.DocEventFragment{}, Total: access.Events, Open: access.Open, Shown: access.Shown, NextIndex: -1}
	start, span, open := access.From(index)
	if !open {
		return page, nil
	}
	if start != index {
		offset = 0
	}
	// The parts of a stored report hold every event of it, so an open event
	// lies in one. Were it in none, the reader below would be asked for no
	// event of no document, which it refuses.
	doc, first, end, _ := access.Part(start)
	if end > span[1] {
		end = span[1]
	}
	if limit > end-start {
		limit = end - start
	}
	read, err := s.ReadDocFragments(inbound.WithSystemActor(ctx), repo, doc, start-first, offset, limit, budget)
	if err != nil {
		return domain.AnchoredFragmentPage{}, err
	}
	// What the reader returned is held to what was asked: from the start, in
	// order, and never past the end of the open span or of the document.
	// The reader counts events within its document; the page counts them
	// within the conversation.
	last := start
	for _, fragment := range read.Fragments {
		fragment.Index += first
		if fragment.Index < last || fragment.Index >= end || len(page.Fragments) >= limit+1 {
			break
		}
		last = fragment.Index
		page.Fragments = append(page.Fragments, fragment)
	}
	next, nextOffset := read.NextIndex+first, read.NextOffset
	if next < start || (next == start && nextOffset <= offset) {
		return domain.AnchoredFragmentPage{}, fmt.Errorf("%w: a conversation page did not advance", domain.ErrIntegrity)
	}
	if next >= end {
		// The span or the document is read; go on at the next open event, if any.
		next, nextOffset = end, 0
	}
	if following, _, more := access.From(next); more {
		if following != next {
			nextOffset = 0
		}
		page.NextIndex, page.NextOffset = following, nextOffset
	}
	return page, nil
}

// AnchoredReadService is the application service limited to the reads of the
// session structure. A process that must hold no command service, like the
// server AI tools call, is given this: it lists, opens and searches sessions
// and reads their conversations and summaries, and nothing it holds writes.
// Each read is answered under the rule every reader is answered under: all of
// a session to its uploader, the open parts to anyone else, and to a teammate
// what the uploader shows before it is pushed. Whether the
// caller may read the repository at all is decided before it is asked.
type AnchoredReadService struct{ service *Service }

// NewAnchoredReadService builds the reads over the stores. It fails when the
// stores do not keep sessions, their open parts or their summaries.
func NewAnchoredReadService(meta outbound.MetadataStore, blobs outbound.BlobStore, repositories outbound.RepositoryStore) (*AnchoredReadService, error) {
	if meta == nil || blobs == nil {
		return nil, fmt.Errorf("%w: session reads need the metadata and document stores", domain.ErrValidation)
	}
	service := &Service{meta: meta, blobs: blobs, repositories: repositories}
	if _, err := service.anchoredSessionStore(); err != nil {
		return nil, err
	}
	if _, err := service.anchoredPublicationStore(); err != nil {
		return nil, err
	}
	if _, err := service.anchoredSummaryStore(); err != nil {
		return nil, err
	}
	return &AnchoredReadService{service: service}, nil
}

var _ inbound.AnchoredQueries = (*AnchoredReadService)(nil)

func (q *AnchoredReadService) ListRepos(ctx context.Context, team string) ([]domain.Repo, error) {
	return q.service.ListRepos(ctx, team)
}

func (q *AnchoredReadService) GetAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSession, error) {
	return q.service.GetAnchoredSession(ctx, repo, provider, sessionID)
}

func (q *AnchoredReadService) ListAnchoredSessions(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionSummary, error) {
	return q.service.ListAnchoredSessions(ctx, repo)
}

func (q *AnchoredReadService) AnchoredCommitSegments(ctx context.Context, repo domain.ContentHash, commitSHA string) ([]domain.AnchoredCommitSegment, error) {
	return q.service.AnchoredCommitSegments(ctx, repo, commitSHA)
}

func (q *AnchoredReadService) ResolveAnchoredCommit(ctx context.Context, repo domain.ContentHash, given string) (domain.AnchoredCommitMatch, error) {
	return q.service.ResolveAnchoredCommit(ctx, repo, given)
}

func (q *AnchoredReadService) ListAnchoredSummaries(ctx context.Context, repo domain.ContentHash, commits []string) ([]domain.AnchoredSummary, error) {
	return q.service.ListAnchoredSummaries(ctx, repo, commits)
}

func (q *AnchoredReadService) ListAnchoredNotes(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredNote, error) {
	return q.service.ListAnchoredNotes(ctx, repo)
}

func (q *AnchoredReadService) ReadAnchoredMemory(ctx context.Context, repo domain.ContentHash, branch string, local []string, limit int) (domain.AnchoredMemory, error) {
	return q.service.ReadAnchoredMemory(ctx, repo, branch, local, limit)
}

// PrepareAnchoredSearch reads in the background what the first search of the
// repository needs, once for each repository: after a start, that takes longer
// than the search itself. One that failed is done again at the next call.
func (q *AnchoredReadService) PrepareAnchoredSearch(repo domain.ContentHash) {
	if _, prepared := q.service.searchPrepared.Load(repo); prepared {
		return
	}
	// What a search kept says where the texts are, what the list of the
	// sessions kept does not.
	if directory := q.service.searchDirectories.get(repo); directory != nil && directory.blocks != nil {
		return
	}
	q.service.prepareAnchoredSearch(repo)
}

func (q *AnchoredReadService) SearchAnchored(ctx context.Context, repo domain.ContentHash, query string) (domain.AnchoredSearchResult, error) {
	return q.service.SearchAnchored(ctx, repo, query)
}

func (q *AnchoredReadService) ReadShownSessionFragments(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, index, offset, limit, budget int) (domain.AnchoredFragmentPage, error) {
	return q.service.ReadShownSessionFragments(ctx, repo, provider, sessionID, index, offset, limit, budget)
}
