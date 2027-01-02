package app

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredSearchViews answers for one search what the reader may read of each
// report: what the directory says, which is the same for every reader, and
// for a teammate what uploaders show before it is pushed (anchoredPieces),
// which is worked out at every search and is not in the directory.
type anchoredSearchViews struct {
	actor string
	shown map[*anchoredSearchReport]*anchoredSearchPiece
}

// anchoredSearchPiece is the piece of one session as a search looks in it.
type anchoredSearchPiece struct {
	domain.AnchoredPiece
	// view is the session as this teammate may read it, and body all of it, by
	// which an event of the piece is placed.
	view domain.AnchoredSession
	body domain.AnchoredSessionBody
	// ranges are what everybody reads, and open their events.
	ranges []domain.AnchoredPublishedRange
	open   domain.EventRuns
}

func (v anchoredSearchViews) of(report *anchoredSearchReport) (domain.AnchoredSession, bool) {
	if piece := v.shown[report]; piece != nil {
		return piece.view, true
	}
	return report.view(v.actor)
}

// anchoredSearchViews reads who shows teammates what is not pushed yet, one
// small query. Only when somebody does, and this reader is a teammate, are the
// sessions of those people looked at that went on after they turned it on.
func (s *Service) anchoredSearchViews(ctx context.Context, repo domain.ContentHash, actor string, directory *anchoredSearchDirectory) (anchoredSearchViews, error) {
	views := anchoredSearchViews{actor: actor}
	pieces := s.anchoredPieces(repo, actor, nil)
	if err := pieces.load(ctx); err != nil || len(pieces.shares) == 0 {
		return views, err
	}
	known := make(map[anchoredKey]*anchoredSearchReport, len(directory.reports))
	var asked []*anchoredSearchReport
	for _, report := range directory.reports {
		if report.missing {
			continue
		}
		known[anchoredKey{report.session.Provider, report.session.SessionID}] = report
		ended := report.session.Body.EndedAt
		if ended == nil || anchoredOwn(actor, report.session.Uploader) {
			continue
		}
		share, err := pieces.shareOf(ctx, report.session.Uploader)
		if err != nil {
			return views, err
		}
		if share != nil && !ended.Before(share.Since) {
			asked = append(asked, report)
		}
	}
	said, err := s.searchedSaid.of(ctx, s, repo, asked)
	if err != nil {
		return views, err
	}
	pieces.counting = newAnchoredCounting(
		func(_ context.Context, key anchoredKey) ([]domain.AnchoredPublishedRange, error) {
			if report := known[key]; report != nil {
				return report.stored, nil
			}
			return nil, nil
		},
		func(_ context.Context, key anchoredKey) (domain.AnchoredSession, error) {
			report := known[key]
			if report == nil {
				return domain.AnchoredSession{}, nil
			}
			session := report.session
			session.Body.Said = said[report]
			return session, nil
		})
	views.shown = map[*anchoredSearchReport]*anchoredSearchPiece{}
	for _, report := range asked {
		if report.session.Archived() || len(said[report]) == 0 {
			continue
		}
		key := anchoredKey{report.session.Provider, report.session.SessionID}
		session, err := pieces.counting.sessionOf(ctx, key)
		if err != nil {
			return views, err
		}
		piece, err := pieces.of(ctx, session)
		if err != nil {
			return views, err
		}
		if piece == nil {
			continue
		}
		ranges, err := pieces.counting.of(ctx, key)
		if err != nil {
			return views, err
		}
		view, _ := session.TeammateView(ranges, piece)
		// What a search keeps of a report does not say where its newest turn
		// begins.
		view.Body.Shown.LastTurnEvent = nil
		found := &anchoredSearchPiece{AnchoredPiece: *piece, view: view, body: session.Body, ranges: ranges, open: domain.EventRuns{}}
		if report.open != nil {
			found.open = report.open.Body.OpenEvents()
		}
		views.shown[report] = found
	}
	return views, nil
}

// session is a report's conversation as the search looks in it. Of a piece it
// first holds what everybody reads: openSearchPieces adds the rest.
func (v anchoredSearchViews) session(report *anchoredSearchReport, view domain.AnchoredSession) anchoredSearchSession {
	session := anchoredSearchSession{parts: report.session.Body.Content.Parts, view: view}
	if piece := v.shown[report]; piece != nil {
		session.piece, session.runs = piece, piece.open
	}
	return session
}

const (
	// searchPieceBudget is how long one search looks through conversations for
	// what in them retells what was said before, and searchPieceReads through
	// how many at once. What was looked through is remembered.
	searchPieceBudget = time.Second
	searchPieceReads  = 4
)

// openSearchPieces adds to what the reader may read of the conversations what
// their uploaders show before it is pushed. What of it retells the earlier
// conversation is read from the documents first, so a conversation of which
// that cannot be known, or not in time, is searched as everybody searches it.
// It answers whether there is such a one.
func (s *Service) openSearchPieces(ctx context.Context, repo domain.ContentHash, found *anchoredSearchFound) bool {
	var asked []*anchoredSearchSession
	for index := range found.sessions {
		if found.sessions[index].piece != nil {
			asked = append(asked, &found.sessions[index])
		}
	}
	if len(asked) == 0 {
		return false
	}
	budget := searchPieceBudget
	if s.searchBudget > 0 {
		budget = min(budget, s.searchBudget)
	}
	bound, stop := context.WithTimeout(ctx, budget)
	defer stop()
	left := make([]bool, len(asked))
	next := make(chan int)
	var reading sync.WaitGroup
	for range min(searchPieceReads, len(asked)) {
		reading.Go(func() {
			for index := range next {
				session := asked[index]
				spans, err := s.pieceSpans(bound, repo, session.piece.body, session.piece.ranges, session.piece.AnchoredPiece)
				if err != nil {
					left[index] = true
					continue
				}
				session.runs = session.piece.open.With(spans)
			}
		})
	}
	for index := range asked {
		next <- index
	}
	close(next)
	reading.Wait()
	count := 0
	for _, out := range left {
		if out {
			count++
		}
	}
	if count > 0 {
		log.Printf("session search: repository %s is searched without what is shown before it is pushed in %d of %d sessions", repo, count, len(asked))
	}
	return count > 0
}

// shown is what a hit at an event says when only a teammate reads it, nil when
// everybody who may read the repository does.
func (session *anchoredSearchSession) shown(event int) *domain.AnchoredShown {
	if session.piece == nil || session.piece.open.Hold(event, event+1) {
		return nil
	}
	return session.piece.view.Body.Shown
}

// placed says which part of the session an event is in, and when that ended.
func (session *anchoredSearchSession) placed(event int) (segmentNo int, rest bool, ended *time.Time) {
	body := &session.view.Body
	segmentNo, rest, ok := body.EventPart(event)
	if !ok && session.piece != nil {
		// Between the beginning everybody reads and this part there is more.
		body = &session.piece.body
		segmentNo, rest, _ = body.EventPart(event)
	}
	return segmentNo, rest, body.PartEndedAt(segmentNo, rest)
}

// openPart is events that follow one another in one part of a session.
type openPart struct{ part, first, end int }

// openParts lists what the reader may read of each part of the session, in the
// order of the events.
func (session *anchoredSearchSession) openParts() []openPart {
	var open []openPart
	if session.piece == nil {
		for number, part := range session.view.Body.OpenParts() {
			open = append(open, openPart{number, part.FirstEvent, part.FirstEvent + part.Events})
		}
		return open
	}
	for number, part := range session.piece.body.OpenParts() {
		for _, run := range session.runs {
			if first, end := max(run[0], part.FirstEvent), min(run[1], part.FirstEvent+part.Events); first < end {
				open = append(open, openPart{number, first, end})
			}
		}
	}
	return open
}

const (
	// searchedSaidReports and searchedSaidMarks bound what is kept of the
	// reports read for a search.
	searchedSaidReports = 5000
	searchedSaidMarks   = 1 << 18
)

// searchedSaid keeps from where on sessions are known to be new, which a
// search does not keep of the reports: by the mark of the report it was read
// from. The zero value is ready for use.
type searchedSaid struct {
	mutex sync.Mutex
	kept  map[searchedReport][]domain.AnchoredSaidMark
	marks int
}

type searchedReport struct {
	repo domain.ContentHash
	mark domain.AnchoredSessionMark
}

// of answers the marks of the reports, and reads those that are not kept. ctx
// is a read of the repository.
func (c *searchedSaid) of(ctx context.Context, s *Service, repo domain.ContentHash, reports []*anchoredSearchReport) (map[*anchoredSearchReport][]domain.AnchoredSaidMark, error) {
	said := make(map[*anchoredSearchReport][]domain.AnchoredSaidMark, len(reports))
	var unread []*anchoredSearchReport
	c.mutex.Lock()
	for _, report := range reports {
		if marks, kept := c.kept[searchedReport{repo, report.mark}]; kept {
			said[report] = marks
		} else {
			unread = append(unread, report)
		}
	}
	c.mutex.Unlock()
	if len(unread) == 0 {
		return said, nil
	}
	store, err := s.anchoredSearchStore(ctx)
	if err != nil {
		return nil, err
	}
	if store == nil {
		// Such a store has no marks of its reports: nothing is kept of it.
		sessions, err := s.anchoredSessionStore()
		if err != nil {
			return nil, err
		}
		for _, report := range unread {
			session, err := sessions.GetAnchoredSession(ctx, repo, report.session.Provider, report.session.SessionID)
			if err != nil {
				return nil, err
			}
			said[report] = session.Body.Said
		}
		return said, nil
	}
	return said, c.read(ctx, store, repo, unread, said)
}

func (c *searchedSaid) read(ctx context.Context, store outbound.AnchoredSearchStore, repo domain.ContentHash, unread []*anchoredSearchReport, said map[*anchoredSearchReport][]domain.AnchoredSaidMark) error {
	marks := make([]domain.AnchoredSessionMark, len(unread))
	for index, report := range unread {
		marks[index] = report.mark
	}
	sessions, _, err := store.ReadMarkedAnchoredSessions(ctx, repo, marks)
	if err != nil {
		return err
	}
	read := make(map[anchoredKey][]domain.AnchoredSaidMark, len(sessions))
	for _, session := range sessions {
		read[anchoredKey{session.Provider, session.SessionID}] = session.Body.Said
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	for _, report := range unread {
		marks := read[anchoredKey{report.mark.Provider, report.mark.SessionID}]
		said[report] = marks
		if c.kept == nil || len(c.kept) >= searchedSaidReports || c.marks+len(marks) > searchedSaidMarks {
			c.kept, c.marks = map[searchedReport][]domain.AnchoredSaidMark{}, 0
		}
		c.kept[searchedReport{repo, report.mark}] = marks
		c.marks += len(marks)
	}
	return nil
}
