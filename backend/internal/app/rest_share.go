package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredPieces answers, for one read of one repository, which end of a
// session its author shows teammates before it is pushed
// (domain.AnchoredPiece). It is the one place that decides it, and it asks
// everything again at every read: that the reader is signed in and has a role
// in the repository, that the repository is neither public nor archived nor
// deleted, that the author has a role that uploads and shows it. Emergency
// access and the role a public repository gives everybody are no such role.
// Whatever of this cannot be read is an error of the read.
//
// What everybody reads (anchoredCounting) never comes from here.
type anchoredPieces struct {
	service  *Service
	repo     domain.ContentHash
	actor    string
	counting *anchoredCounting

	loaded bool
	// shares are the ones that are on, by account; none when this reader is
	// shown nothing here.
	shares     map[string]domain.RestShare
	repository domain.Repository
	authors    map[string]bool
	pieces     map[anchoredKey]*domain.AnchoredPiece
}

func (s *Service) anchoredPieces(repo domain.ContentHash, actor string, counting *anchoredCounting) *anchoredPieces {
	return &anchoredPieces{service: s, repo: repo, actor: actor, counting: counting, authors: map[string]bool{}, pieces: map[anchoredKey]*domain.AnchoredPiece{}}
}

// load reads who shows it in the repository, once. When nobody does, which is
// one small query, nothing else is asked.
func (p *anchoredPieces) load(ctx context.Context) error {
	if p.loaded {
		return nil
	}
	shares, err := p.readShares(ctx)
	if err != nil {
		return err
	}
	p.shares, p.loaded = shares, true
	return nil
}

func (p *anchoredPieces) readShares(ctx context.Context) (map[string]domain.RestShare, error) {
	store, ok := p.service.meta.(outbound.RestShareStore)
	if !ok || p.actor == "" || p.service.repositories == nil {
		return nil, nil
	}
	stored, err := store.ListRestShares(ctx, p.repo)
	if err != nil {
		return nil, err
	}
	shares := map[string]domain.RestShare{}
	for _, share := range stored {
		if share.On() {
			shares[share.Account] = share
		}
	}
	if len(shares) == 0 {
		return nil, nil
	}
	repository, err := p.service.restShareRepository(ctx, p.repo)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if repository.IsPublic() || repository.Archived {
		return nil, nil
	}
	role, has, err := repositoryRoleFor(ctx, p.service.repositories, repository, p.actor)
	if err != nil {
		return nil, err
	}
	if !has || !role.AtLeast(domain.RoleViewer) {
		return nil, nil
	}
	p.repository = repository
	return shares, nil
}

// restShareRepository reads the repository a content store belongs to; one
// that belongs to none, or to a deleted one, is not found.
func (s *Service) restShareRepository(ctx context.Context, repo domain.ContentHash) (domain.Repository, error) {
	record, err := s.meta.GetRepo(ctx, repo)
	if err != nil {
		return domain.Repository{}, err
	}
	if record.RepositoryID == "" || s.repositories == nil {
		return domain.Repository{}, domain.ErrNotFound
	}
	return s.repositories.GetRepository(ctx, record.RepositoryID)
}

// shareOf answers the choice of an author whose sessions are shown to this
// reader now, nil for one who shows nothing.
func (p *anchoredPieces) shareOf(ctx context.Context, author string) (*domain.RestShare, error) {
	if err := p.load(ctx); err != nil {
		return nil, err
	}
	share, on := p.shares[author]
	if !on {
		return nil, nil
	}
	member, asked := p.authors[author]
	if !asked {
		role, has, err := repositoryRoleFor(ctx, p.service.repositories, p.repository, author)
		if err != nil {
			return nil, err
		}
		member = has && role.AtLeast(domain.RoleMember)
		p.authors[author] = member
	}
	if !member {
		return nil, nil
	}
	return &share, nil
}

// of answers the piece of a session, nil for none.
func (p *anchoredPieces) of(ctx context.Context, session domain.AnchoredSession) (*domain.AnchoredPiece, error) {
	share, err := p.shareOf(ctx, session.Uploader)
	if err != nil || share == nil {
		return nil, err
	}
	key := anchoredKey{session.Provider, session.SessionID}
	if piece, done := p.pieces[key]; done {
		return piece, nil
	}
	// Until it is known there is none, so that a loop of parents ends closed.
	p.pieces[key] = nil
	piece, err := p.workOut(ctx, key, session, *share)
	if err != nil {
		delete(p.pieces, key)
		return nil, err
	}
	p.pieces[key] = piece
	return piece, nil
}

func (p *anchoredPieces) workOut(ctx context.Context, key anchoredKey, session domain.AnchoredSession, share domain.RestShare) (*domain.AnchoredPiece, error) {
	p.counting.know(session)
	open, err := p.counting.of(ctx, key)
	if err != nil {
		return nil, err
	}
	spawned := false
	if spawn := session.Body.Spawn; spawn != nil && session.Body.Parent != "" {
		parent, err := p.counting.sessionOf(ctx, anchoredKey{session.Provider, session.Body.Parent})
		if err != nil {
			return nil, err
		}
		if anchoredSameAccount(session, parent) && spawn.AtOrdinal < parent.Body.Records {
			if spawned, err = p.reads(ctx, parent, spawn.AtOrdinal); err != nil {
				return nil, err
			}
		}
	}
	return session.PieceSince(share.Since, open, func(string, int) bool { return spawned }), nil
}

// reads reports whether this reader reads a record of a session: because
// everybody does, or because its author shows it.
func (p *anchoredPieces) reads(ctx context.Context, session domain.AnchoredSession, ordinal int) (bool, error) {
	p.counting.know(session)
	open, err := p.counting.of(ctx, anchoredKey{session.Provider, session.SessionID})
	if err != nil {
		return false, err
	}
	if domain.OrdinalOpen(open, ordinal) {
		return true, nil
	}
	piece, err := p.of(ctx, session)
	if err != nil {
		return false, err
	}
	return piece != nil && ordinal >= piece.FirstOrdinal, nil
}

const (
	// pieceRetoldDocs, pieceRetoldKept and pieceRetoldEvents bound what is
	// remembered of the conversations that were looked through: documents, what
	// they name in all, and single events.
	pieceRetoldDocs   = 20000
	pieceRetoldKept   = 1 << 18
	pieceRetoldEvents = 1 << 17
)

// pieceRetold remembers what the events of conversation documents have to do
// with what was said before them, of each document from the event it was looked
// at from on, and of single events: a conversation that grew is another
// document with the same events before the new ones. Which of them hold what
// was said before depends on where the piece begins (domain.RetoldEvents).
type pieceRetold struct {
	mutex  sync.Mutex
	docs   map[domain.ContentHash]documentRetellings
	kept   int
	events map[[32]byte]domain.Retelling
}

type documentRetellings struct {
	from   int
	events []domain.EventRetelling
}

func (c *pieceRetold) document(doc domain.ContentHash, from int) ([]domain.EventRetelling, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	known, looked := c.docs[doc]
	if !looked || known.from > from {
		return nil, false
	}
	return known.events, true
}

func (c *pieceRetold) learnDocument(doc domain.ContentHash, retellings documentRetellings) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.docs == nil || len(c.docs) >= pieceRetoldDocs || c.kept+len(retellings.events) > pieceRetoldKept {
		c.docs, c.kept = map[domain.ContentHash]documentRetellings{}, 0
	}
	c.kept += len(retellings.events) - len(c.docs[doc].events)
	c.docs[doc] = retellings
}

func pieceEventKey(event domain.ContentHash) (key [32]byte, ok bool) {
	_, digits, _ := strings.Cut(string(event), ":")
	count, err := hex.Decode(key[:], []byte(digits))
	return key, err == nil && count == len(key)
}

// Event and LearnEvent are what a document read asks before it reads an event
// and tells after it did.
func (c *pieceRetold) Event(event domain.ContentHash) (retelling domain.Retelling, known bool) {
	key, ok := pieceEventKey(event)
	if !ok {
		return domain.Retelling{}, false
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	retelling, known = c.events[key]
	return retelling, known
}

func (c *pieceRetold) LearnEvent(event domain.ContentHash, retelling domain.Retelling) {
	key, ok := pieceEventKey(event)
	if !ok {
		return
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.events == nil || len(c.events) >= pieceRetoldEvents {
		c.events = map[[32]byte]domain.Retelling{}
	}
	c.events[key] = retelling
}

// retoldFrom names the events of a conversation, from the one at from on, that
// hold what was said before (domain.RetoldEvents). They are read from the
// documents themselves, whatever the report says, with the server's own
// access, so the caller has decided who reads the session. When that cannot be
// known the answer is an error and nothing is shown.
//
// It reads documents, which may lie outside the database: call it after the
// database read is over.
func (s *Service) retoldFrom(ctx context.Context, repo domain.ContentHash, content *domain.AnchoredContent, from int) ([]int, error) {
	if content == nil {
		return nil, nil
	}
	var events []domain.EventRetelling
	first := 0
	for _, part := range content.Parts {
		end := first + part.Events
		if end > from {
			retellings, err := s.documentRetellings(ctx, repo, part.Doc, max(from-first, 0))
			if err != nil {
				return nil, err
			}
			for _, one := range retellings {
				if one.Event += first; one.Event >= from && one.Event < end {
					events = append(events, one)
				}
			}
		}
		first = end
	}
	return domain.RetoldEvents(events), nil
}

func (s *Service) documentRetellings(ctx context.Context, repo, doc domain.ContentHash, from int) ([]domain.EventRetelling, error) {
	if events, known := s.pieceRetold.document(doc, from); known {
		return events, nil
	}
	queries, err := s.newDocumentQueries(documentquery.LegacyCompatibility, false)
	if err != nil {
		return nil, err
	}
	events, err := queries.ReadDocRetellings(inbound.WithSystemActor(ctx), repo, doc, from, &s.pieceRetold)
	if err != nil {
		return nil, err
	}
	s.pieceRetold.learnDocument(doc, documentRetellings{from: from, events: events})
	return events, nil
}

// pieceSpans returns the events of a piece as spans. open is what everybody
// reads of the session.
func (s *Service) pieceSpans(ctx context.Context, repo domain.ContentHash, body domain.AnchoredSessionBody, open []domain.AnchoredPublishedRange, piece domain.AnchoredPiece) ([][2]int, error) {
	retold, err := s.retoldFrom(ctx, repo, body.Content, piece.FirstEvent)
	if err != nil {
		return nil, err
	}
	return piece.Spans(body, open, retold), nil
}

// shownRest is where a teammate shows what is not pushed yet, with what its
// last answer is found by once the database read is over.
type shownRest struct {
	rest  domain.AnchoredRest
	body  domain.AnchoredSessionBody
	open  []domain.AnchoredPublishedRange
	piece domain.AnchoredPiece
}

// restAnswersWait bounds how long the last answers of all rests are looked
// for: a cxt whose session is resumed waits a second for the rests.
const restAnswersWait = 700 * time.Millisecond

// answered gives the rests, each with the agent's last answer in it as far as
// the reader may read that (pieceSpans). One whose answer cannot be read, or
// not in time, is given without: where it is stays true.
func (s *Service) answered(ctx context.Context, repo domain.ContentHash, shown []shownRest) []domain.AnchoredRest {
	ctx, cancel := context.WithTimeout(ctx, restAnswersWait)
	defer cancel()
	var rests []domain.AnchoredRest
	for _, one := range shown {
		if answer, err := s.lastAnswer(ctx, repo, one); err == nil {
			one.rest.Answers(answer)
		}
		rests = append(rests, one.rest)
	}
	return rests
}

func (s *Service) lastAnswer(ctx context.Context, repo domain.ContentHash, shown shownRest) (string, error) {
	if shown.body.Content == nil {
		return "", nil
	}
	spans, err := s.pieceSpans(ctx, repo, shown.body, shown.open, shown.piece)
	if err != nil {
		return "", err
	}
	queries, err := s.newDocumentQueries(documentquery.LegacyCompatibility, false)
	if err != nil {
		return "", err
	}
	var search domain.AnswerSearch
	answer, done := "", false
	end := shown.body.Content.Events
	for index := len(shown.body.Content.Parts) - 1; index >= 0 && !done && end > shown.piece.FirstEvent; index-- {
		part := shown.body.Content.Parts[index]
		first := end - part.Events
		var within [][2]int
		for _, span := range spans {
			if from, to := max(span[0], first), min(span[1], end); from < to {
				within = append(within, [2]int{from - first, to - first})
			}
		}
		if err := queries.ReadDocEventsBack(inbound.WithSystemActor(ctx), repo, part.Doc, within, func(raw []byte, item domain.DocEventIndex) (bool, error) {
			var err error
			answer, done, err = search.Look(raw, item)
			return done, err
		}); err != nil {
			return "", err
		}
		end = first
	}
	return answer, nil
}

// restShown reports whether teammates are shown what an account says before
// it is pushed: its choice is on and counts now.
func (s *Service) restShown(ctx context.Context, repo domain.ContentHash, account string) (bool, error) {
	share, err := s.anchoredPieces(repo, account, nil).shareOf(ctx, account)
	return share != nil, err
}

func (s *Service) restShareStore() (outbound.RestShareStore, error) {
	store, ok := s.meta.(outbound.RestShareStore)
	if !ok {
		return nil, fmt.Errorf("%w: storage for what is shown before it is pushed unavailable", domain.ErrConflict)
	}
	return store, nil
}

// GetRestShare answers the caller's own choice in a repository.
func (s *Service) GetRestShare(ctx context.Context, repo domain.ContentHash) (domain.RestShareState, error) {
	if err := validateHashes(repo); err != nil {
		return domain.RestShareState{}, err
	}
	return repositoryRead(ctx, s, func(bound context.Context) (domain.RestShareState, error) {
		share, _, err := s.ownRestShare(bound, repo)
		return share.State(), err
	})
}

// SetRestShare turns the caller's choice on or off. It is on from the moment
// the server writes it, and shows what is said from then on
// (domain.AnchoredSession.PieceSince). Turned on while it is on, it keeps its
// beginning; asking for what is so already writes nothing. A public or an
// archived repository takes none.
func (s *Service) SetRestShare(ctx context.Context, repo domain.ContentHash, on bool) (domain.RestShareState, error) {
	if err := validateHashes(repo); err != nil {
		return domain.RestShareState{}, err
	}
	// asked answers the state now, and whether it is what the caller asks for.
	asked := func(bound context.Context) (*domain.RestShare, bool, error) {
		share, repository, err := s.ownRestShare(bound, repo)
		if err != nil {
			return nil, false, err
		}
		if on && (repository.IsPublic() || repository.Archived) {
			return nil, false, fmt.Errorf("%w: what is not pushed is not shown in a public or an archived repository", domain.ErrConflict)
		}
		return share, on == (share != nil && share.On()), nil
	}
	type answer struct {
		share *domain.RestShare
		same  bool
	}
	now, err := repositoryRead(ctx, s, func(bound context.Context) (answer, error) {
		share, same, err := asked(bound)
		return answer{share, same}, err
	})
	if err != nil || now.same {
		return now.share.State(), err
	}
	action := "anchored_session.rest_hidden"
	if on {
		action = "anchored_session.rest_shown"
	}
	return repositoryWrite(auditOperation(ctx, action), s, repo, func(bound context.Context) (domain.RestShareState, error) {
		// The write holds the repository and the caller's membership: neither
		// changes between this look and the end of the write.
		share, same, err := asked(bound)
		if err != nil || same {
			return share.State(), err
		}
		store, err := s.restShareStore()
		if err != nil {
			return domain.RestShareState{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return domain.RestShareState{}, err
		}
		if !on {
			return domain.RestShareState{}, store.DeleteRestShare(bound, repo, actor)
		}
		// The database keeps microseconds: the next one, never an earlier.
		since := time.Now().UTC().Truncate(time.Microsecond).Add(time.Microsecond)
		next := domain.RestShare{RepoID: repo, Account: actor, Since: since}
		return next.State(), store.PutRestShare(bound, next)
	})
}

// ownRestShare reads the caller's choice, nil for none, and the repository,
// for a caller whose sessions the repository takes.
func (s *Service) ownRestShare(ctx context.Context, repo domain.ContentHash) (*domain.RestShare, domain.Repository, error) {
	store, err := s.restShareStore()
	if err != nil {
		return nil, domain.Repository{}, err
	}
	actor, err := anchoredSessionActor(ctx)
	if err != nil {
		return nil, domain.Repository{}, err
	}
	repository, err := s.restShareRepository(ctx, repo)
	if err != nil {
		return nil, domain.Repository{}, err
	}
	role, has, err := repositoryRoleFor(ctx, s.repositories, repository, actor)
	if err != nil {
		return nil, domain.Repository{}, err
	}
	if !has || !role.AtLeast(domain.RoleMember) {
		return nil, domain.Repository{}, domain.ErrForbidden
	}
	shares, err := store.ListRestShares(ctx, repo)
	if err != nil {
		return nil, domain.Repository{}, err
	}
	for _, share := range shares {
		if share.Account == actor {
			return &share, repository, nil
		}
	}
	return nil, repository, nil
}

var _ inbound.RestShares = (*Service)(nil)
