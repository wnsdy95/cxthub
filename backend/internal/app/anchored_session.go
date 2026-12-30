package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func (s *Service) anchoredSessionStore() (outbound.AnchoredSessionStore, error) {
	store, ok := s.meta.(outbound.AnchoredSessionStore)
	if !ok {
		return nil, fmt.Errorf("%w: anchored session storage unavailable", domain.ErrConflict)
	}
	return store, nil
}

func anchoredSessionKey(repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error {
	if err := validateHashes(repo); err != nil {
		return err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) {
		return fmt.Errorf("%w: anchored session key", domain.ErrValidation)
	}
	return nil
}

// anchoredSessionActor returns the account a report is stored for. A report
// always belongs to a signed-in account; the server never files one itself.
func anchoredSessionActor(ctx context.Context) (string, error) {
	actor, system := inbound.RepositoryActor(ctx)
	if system || actor == "" {
		return "", domain.ErrForbidden
	}
	return actor, nil
}

// anchoredReadActor returns the account that reads, or the empty string for
// a reader who is not signed in: whoever may view the repository reads what
// is open of it. Nothing is stored for the empty account, so such a reader
// is given only what is open.
func anchoredReadActor(ctx context.Context) (string, error) {
	actor, system := inbound.RepositoryActor(ctx)
	if system {
		return "", domain.ErrForbidden
	}
	return actor, nil
}

// anchoredOwn reports whether what an account stored is the reader's own.
func anchoredOwn(reader, account string) bool { return reader != "" && reader == account }

// PutAnchoredSession stores the report a member's CLI computed for one
// session, replacing that session's earlier report. A session belongs to the
// account that first reported it. The same content again changes nothing.
// When the new report drops records the earlier one held, the earlier one is
// kept for recovery, with its conversation, with no time limit or for the
// retention period a manager set for the repository
// (domain.Repository.ReplacedReportRetentionDays).
//
// A report that is stored moves the repository revision: the Sessions tab
// shows it, and an open page follows the revision to know when to read again.
func (s *Service) PutAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, body domain.AnchoredSessionBody) (domain.AnchoredSessionReceipt, error) {
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return domain.AnchoredSessionReceipt{}, err
	}
	if !domain.AcceptsAnchoredSessionID(sessionID) {
		return domain.AnchoredSessionReceipt{}, fmt.Errorf("%w: anchored session: %q is not a session identifier", domain.ErrValidation, sessionID)
	}
	if err := body.Validate(); err != nil {
		return domain.AnchoredSessionReceipt{}, err
	}
	// A session is not spawned in itself. What a report naming itself as its
	// parent would open there could never count (anchoredCounting).
	if body.Parent == sessionID {
		return domain.AnchoredSessionReceipt{}, fmt.Errorf("%w: anchored session: a session does not name itself as its parent", domain.ErrValidation)
	}
	body = body.Canonical()
	hash, err := body.Hash()
	if err != nil {
		return domain.AnchoredSessionReceipt{}, err
	}
	ctx = auditOperation(ctx, "anchored_session.reported")
	return repositoryWrite(ctx, s, repo, func(bound context.Context) (receipt domain.AnchoredSessionReceipt, failed error) {
		store, err := s.anchoredSessionStore()
		if err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		// A report may only name content this repository holds. Each document
		// is uploaded first, through the path that verifies and counts it.
		if err := s.requireDocs(bound, repo, body.Content.Docs()); err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		// The answer to a report that is taken, a changed one or not, says
		// whether teammates read it before it is pushed.
		defer func() {
			if failed == nil {
				receipt.RestShown, failed = s.restShown(bound, repo, actor)
			}
		}()
		// A session that was removed from the server is not taken again
		// until it is allowed again, whoever sends it.
		if err := s.refuseRemovedSession(bound, repo, provider, sessionID); err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		now := time.Now().UTC()
		next := domain.AnchoredSession{RepoID: repo, Provider: provider, SessionID: sessionID, Uploader: actor,
			Revision: 1, BodyHash: hash, CreatedAt: now, UpdatedAt: now, Body: body}
		existing, err := store.GetAnchoredSession(bound, repo, provider, sessionID)
		replaces := false
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return domain.AnchoredSessionReceipt{}, err
		case existing.Uploader != actor:
			return domain.AnchoredSessionReceipt{}, fmt.Errorf("%w: this identifier is already reported by another account", domain.ErrConflict)
		case existing.BodyHash == hash:
			// The same report sent again still numbers its computer: one
			// first uploaded from while the server did not number computers
			// (before 0205's release) gets its number on the next run.
			if err := s.numberComputer(bound, actor, body.Machine); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
			return domain.AnchoredSessionReceipt{Revision: existing.Revision, BodyHash: hash}, nil
		case len(existing.Body.Content.Docs()) > 0 && len(body.Content.Docs()) == 0 && body.Records > 0:
			// A report without the conversation does not replace one with
			// it. The run that sent it could not upload the conversation
			// (its records changed while they were read, a document was
			// refused, or the tool's records could not be read), and taking
			// the report would delete the conversation the server holds. The
			// stored report and its conversation stay until a run sends the
			// report with the conversation. A report of no records at all
			// says the session holds nothing any more, and is taken; it drops
			// records, so the report it replaces is kept (below).
			return domain.AnchoredSessionReceipt{}, fmt.Errorf("%w: %w; the stored report stays until one with the conversation is sent", domain.ErrConflict, domain.ErrConversationKept)
		default:
			next.Revision, next.CreatedAt, next.ClockAhead, replaces = existing.Revision+1, existing.CreatedAt, existing.SeenAhead(), true
		}
		// A report names its conversation in the format the server reads. The
		// earlier manifest-root format is no longer taken: the documents the
		// server held in it were converted, and a cxt that still remembers
		// them would point its report back at a document nobody can read. The
		// same report sent again is answered above, as unchanged; a report
		// already stored this way is still listed. A server set up to publish
		// that format (CXT_CONVERSATION_ROOT_PUBLICATION) takes reports that
		// name it, as it takes the documents.
		if !s.RootPublicationEnabled() {
			if err := legacyContentOnly(body.Content); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
		}
		if err := store.PutAnchoredSession(bound, next); err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		if err := s.numberComputer(bound, actor, body.Machine); err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		if replaces && domain.AnchoredRecordsDropped(existing.Body, body) {
			if err := s.keepReplacedReport(bound, existing, next); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
		}
		s.dropUnnamedContent(bound, store, repo, existing.Body.Content, body.Content)
		// What only the session's kept reports hold does not count toward
		// storage, and what this report names counts again (migration 0195).
		if settler, ok := s.meta.(outbound.KeptStorageStore); ok {
			if err := settler.SettleKeptStorage(bound, repo, provider, sessionID); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
		}
		// What is open is stored by position: where the records of the
		// session lie elsewhere in this report, it moves with them, and so
		// do the points of this session that others were spawned at.
		var moved anchoredMoved
		if replaces {
			if moved, err = moveAnchoredRanges(bound, s.meta, existing, next); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
		}
		// A spawned range stored before the server recorded the point it
		// opened at counts at the point the report names: when this report
		// names another, it is kept at the one it counted at until now.
		if replaces && anchoredSpawnMoved(existing.Body, body) {
			moved.counts = true
			if err := keepAnchoredSpawnPoints(bound, s.meta, repo, existing, body); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
		}
		left := moved.sessions
		if left == nil {
			if left, err = store.ListRepositoryAnchoredSessions(bound, repo); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
		}
		// What the report explains may already be on the remote.
		key := anchoredKey{provider, sessionID}
		if err := openAnchoredSessionsOf(bound, s.meta, repo, left, &key, now); err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		// What counts of a spawned range rests on the parent and the spawn
		// point the report names, and what counts of the sessions it spawned
		// rests on it in turn. A report that names another parent or point,
		// or puts records elsewhere, can change what counts of them while the
		// rule adds nothing, and their usage is sent again only when it
		// changes: the open flags of their token usage are computed again
		// here.
		if moved.counts || moved.records {
			keys := anchoredDescendants(left, []domain.AnchoredSession{next})
			if !moved.records {
				keys = append(keys, key)
			} else if usage, ok := s.meta.(outbound.AnchoredUsageStore); ok {
				// The usage stored of the session itself was counted by the
				// positions of the report before, and says nothing of this
				// one. Its cxt sends it again, counted by this one, as it is
				// pinned to the report.
				if _, err := usage.PutAnchoredSessionUsage(bound, repo, provider, sessionID, actor, nil, nil); err != nil {
					return domain.AnchoredSessionReceipt{}, err
				}
			}
			if err := refreshAnchoredUsageOf(bound, s.meta, repo, keys); err != nil {
				return domain.AnchoredSessionReceipt{}, err
			}
		}
		return domain.AnchoredSessionReceipt{Revision: next.Revision, BodyHash: hash, Changed: true, SendAgain: anchoredWithoutPoint(left, next)}, nil
	})
}

// anchoredWithoutPoint names the sessions among all that name parent as the
// one they were spawned in and no point of it, of the same account and tool.
// They are named with every report of the parent the server takes, not only
// with the one that took their point out: that answer may not have arrived, or
// the run it was for ended before it sent them.
func anchoredWithoutPoint(all []domain.AnchoredSession, parent domain.AnchoredSession) []string {
	var out []string
	for _, child := range all {
		if child.Provider == parent.Provider && child.Body.Parent == parent.SessionID && child.Body.Spawn == nil && anchoredSameAccount(child, parent) {
			out = append(out, child.SessionID)
		}
	}
	return out
}

// requireDocs refuses documents the repository does not hold.
func (s *Service) requireDocs(ctx context.Context, repo domain.ContentHash, docs []domain.ContentHash) error {
	if len(docs) == 0 {
		return nil
	}
	have, err := s.blobs.HasDocs(ctx, repo, docs)
	if err != nil {
		return err
	}
	held := map[domain.ContentHash]struct{}{}
	for _, doc := range have {
		held[doc] = struct{}{}
	}
	for _, doc := range docs {
		if _, ok := held[doc]; !ok {
			return fmt.Errorf("%w: anchored session: %w", domain.ErrValidation, domain.ErrContentNotHeld)
		}
	}
	return nil
}

// refuseRemovedSession refuses a session that was removed from the server
// and is not allowed again.
func (s *Service) refuseRemovedSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error {
	removals, ok := s.meta.(outbound.AnchoredRemovalStore)
	if !ok {
		return nil
	}
	_, err := removals.GetAnchoredSessionRemoval(ctx, repo, provider, sessionID)
	if err == nil {
		return fmt.Errorf("%w: this session was removed from the server; it is uploaded again only after it is allowed again", domain.ErrConflict)
	}
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	return err
}

// keepReplacedReport keeps the report that next replaces and drops records
// of. A report that leaves out records the earlier one held is what a CLI
// that read the session's records only in part sends. It is taken,
// and the earlier report is kept as it was, with every document it
// names, for an operator to recover the session from, until the
// repository's retention period ends if it has one
// (domain.AnchoredReplacedReport). The documents it
// names then count as in use, so dropUnnamedContent deletes none of them.
// A store that keeps nothing deletes them there, as before.
func (s *Service) keepReplacedReport(ctx context.Context, existing, next domain.AnchoredSession) error {
	keeper, ok := s.meta.(outbound.AnchoredReplacedReportStore)
	if !ok {
		return nil
	}
	replaced := domain.AnchoredReplacedReport{Session: existing, ReplacedAt: next.UpdatedAt, ReplacedBy: next.Revision}
	if err := keeper.KeepReplacedAnchoredReport(ctx, replaced); err != nil {
		return err
	}
	log.Printf("session report %s %s %s: revision %d (%d records) replaces revision %d (%d records) and drops records; revision %d is kept with its %d conversation document(s) for the repository's retention period, with no time limit unless one is set",
		next.RepoID, next.Provider, next.SessionID, next.Revision, next.Body.Records, existing.Revision, existing.Body.Records, existing.Revision, len(existing.Body.Content.Docs()))
	return nil
}

// dropUnnamedContent deletes the documents the earlier report named and the
// next one does not, where nothing else uses them. Such a document is no
// longer part of the session's conversation: a session that grew has
// another last part, and one that was masked another way has other
// parts altogether. A deletion that fails does not fail the report; the
// document then stays, named by no report, and the log says why.
func (s *Service) dropUnnamedContent(ctx context.Context, store outbound.AnchoredSessionStore, repo domain.ContentHash, before, next *domain.AnchoredContent) {
	kept := map[domain.ContentHash]struct{}{}
	for _, doc := range next.Docs() {
		kept[doc] = struct{}{}
	}
	for _, doc := range before.Docs() {
		if _, named := kept[doc]; !named {
			if err := s.dropAnchoredContent(ctx, store, repo, doc); err != nil {
				log.Printf("session report %s: replaced conversation document %s is kept: %v", repo, doc, err)
			}
		}
	}
}

// anchoredSpawnMoved reports whether a report names another parent or spawn
// point than the one it replaces.
func anchoredSpawnMoved(before, next domain.AnchoredSessionBody) bool {
	if before.Parent != next.Parent || (before.Spawn == nil) != (next.Spawn == nil) {
		return true
	}
	return before.Spawn != nil && before.Spawn.AtOrdinal != next.Spawn.AtOrdinal
}

// anchoredMoved is what a report changed of the positions stored before it:
// what may count otherwise now, and whether records of the session are at
// other positions than in the report before. sessions are the repository's, as
// they are stored now, when they were read for it.
type anchoredMoved struct {
	counts, records bool
	sessions        []domain.AnchoredSession
}

// moveAnchoredRanges keeps what is open on the records it was opened for
// when a report puts them at other positions than the one it replaces
// (domain.AnchoredMove). The ranges of the sessions spawned in this one name
// the point they opened at by its position here, and move too.
//
// So do the points their reports name. One that is not known any more is taken
// out of the report (domain.AnchoredMove.Spawned) until its cxt sends it
// again. Every cxt does so in the same run when the position changed, and one
// that reads AnchoredSessionReceipt.SendAgain when it did not, too.
func moveAnchoredRanges(ctx context.Context, meta outbound.MetadataStore, before, next domain.AnchoredSession) (anchoredMoved, error) {
	publications, ok := meta.(outbound.AnchoredPublicationStore)
	if !ok {
		return anchoredMoved{}, nil
	}
	// put stores what is left of the ranges of a session, if that is not what
	// is stored.
	put := func(id string, left func([]domain.AnchoredPublishedRange) []domain.AnchoredPublishedRange) (bool, error) {
		stored, err := publications.GetAnchoredPublication(ctx, next.RepoID, next.Provider, id)
		if err != nil {
			return false, err
		}
		ranges := domain.StoredRanges(left(stored), stored)
		if slices.Equal(ranges, stored) {
			return false, nil
		}
		return true, publications.PutAnchoredPublication(ctx, next.RepoID, domain.AnchoredPublication{Provider: next.Provider, SessionID: id, Ranges: ranges})
	}
	move := domain.AnchoredMoveBetween(before.Body, next.Body)
	moved := anchoredMoved{records: !move.Stays()}
	var err error
	if moved.counts, err = put(next.SessionID, func(stored []domain.AnchoredPublishedRange) []domain.AnchoredPublishedRange {
		return move.Ranges(stored, next.Body)
	}); err != nil || !moved.records {
		return moved, err
	}
	sessions, ok := meta.(outbound.AnchoredSessionStore)
	if !ok {
		return moved, nil
	}
	if moved.sessions, err = sessions.ListRepositoryAnchoredSessions(ctx, next.RepoID); err != nil {
		return moved, err
	}
	for index, child := range moved.sessions {
		if child.Provider != next.Provider || child.Body.Parent != next.SessionID {
			continue
		}
		named, counted := child.Body.Spawn, child.UpdatedAt.Before(before.UpdatedAt)
		spawned := func(stored []domain.AnchoredPublishedRange) (domain.AnchoredSessionBody, []domain.AnchoredPublishedRange) {
			return move.Spawned(child.Body, stored, counted, anchoredSameAccount(child, next))
		}
		if _, err := put(child.SessionID, func(stored []domain.AnchoredPublishedRange) []domain.AnchoredPublishedRange {
			_, left := spawned(stored)
			return left
		}); err != nil {
			return moved, err
		}
		if child.Body, _ = spawned(nil); named == nil || child.Body.Spawn != nil && *child.Body.Spawn == *named {
			continue
		}
		if child.BodyHash, err = child.Body.Hash(); err != nil {
			return moved, err
		}
		child.Revision++
		if err := sessions.PutAnchoredSession(ctx, child); err != nil {
			return moved, err
		}
		moved.sessions[index] = child
	}
	return moved, nil
}

// keepAnchoredSpawnPoints stores again, with the spawn point the replaced
// report named, the spawned ranges of the session stored before the server
// recorded the point they opened at that counted until now, as the replaced
// report is cut (domain.KeepSpawnPoints).
func keepAnchoredSpawnPoints(ctx context.Context, meta outbound.MetadataStore, repo domain.ContentHash, before domain.AnchoredSession, next domain.AnchoredSessionBody) error {
	sessions, ok := meta.(outbound.AnchoredSessionStore)
	if !ok {
		return nil
	}
	publications, ok := meta.(outbound.AnchoredPublicationStore)
	if !ok {
		return nil
	}
	// The new report is stored already: what counted until now is counted
	// with the one it replaces.
	counting := anchoredCountingFrom(sessions, publications, repo)
	counting.know(before)
	key := anchoredKey{before.Provider, before.SessionID}
	stored, err := counting.storedOf(ctx, key)
	if err != nil {
		return err
	}
	counted, err := counting.of(ctx, key)
	if err != nil {
		return err
	}
	kept, changed := domain.KeepSpawnPoints(stored, counted, before.Body, next)
	if !changed {
		return nil
	}
	return publications.PutAnchoredPublication(ctx, repo, domain.AnchoredPublication{Provider: before.Provider, SessionID: before.SessionID, Ranges: kept})
}

// legacyContentOnly refuses content with a part in another format than the
// one the server reads.
func legacyContentOnly(content *domain.AnchoredContent) error {
	if content == nil {
		return nil
	}
	for _, part := range content.Parts {
		if part.Identity != domain.DocumentIdentityLegacy {
			return fmt.Errorf("%w: the report names a conversation document in the earlier format %s, which the server no longer takes; update cxt, or run: cxt config capture.identity legacy", domain.ErrUnsupportedDocumentIdentity, part.Identity)
		}
	}
	return nil
}

func (s *Service) anchoredPublicationStore() (outbound.AnchoredPublicationStore, error) {
	store, ok := s.meta.(outbound.AnchoredPublicationStore)
	if !ok {
		return nil, fmt.Errorf("%w: publication storage unavailable", domain.ErrConflict)
	}
	return store, nil
}

type anchoredKey struct {
	provider domain.ProviderKind
	id       string
}

// anchoredReader is who reads and what is open in the repository. What
// counts of the stored ranges of each repository it reads is kept for the
// request (anchoredCounting), so that the parents of many sessions are read
// once.
type anchoredReader struct {
	service  *Service
	actor    string
	store    outbound.AnchoredSessionStore
	open     outbound.AnchoredPublicationStore
	counting map[domain.ContentHash]*anchoredCounting
	pieces   map[domain.ContentHash]*anchoredPieces
	// computers says what the reader is told of the computers of the
	// sessions it reads that are not its own.
	computers *anchoredComputers
}

func (s *Service) anchoredReader(ctx context.Context) (anchoredReader, error) {
	store, err := s.anchoredSessionStore()
	if err != nil {
		return anchoredReader{}, err
	}
	open, err := s.anchoredPublicationStore()
	if err != nil {
		return anchoredReader{}, err
	}
	actor, err := anchoredReadActor(ctx)
	if err != nil {
		return anchoredReader{}, err
	}
	computers := &anchoredComputers{service: s, names: domain.ComputerNames{Reader: actor, Settings: map[string]domain.ComputerNameSetting{}}, asked: map[string]struct{}{}}
	return anchoredReader{service: s, actor: actor, store: store, open: open, counting: map[domain.ContentHash]*anchoredCounting{},
		pieces: map[domain.ContentHash]*anchoredPieces{}, computers: computers}, nil
}

// counted answers what counts of what is stored of a session: what another
// account may read of it (domain.AnchoredSessionBody.CountedRanges).
func (r anchoredReader) counted(ctx context.Context, repo domain.ContentHash, session domain.AnchoredSession) ([]domain.AnchoredPublishedRange, error) {
	counting := r.countingOf(repo)
	counting.know(session)
	return counting.of(ctx, anchoredKey{session.Provider, session.SessionID})
}

func (r anchoredReader) countingOf(repo domain.ContentHash) *anchoredCounting {
	counting, ok := r.counting[repo]
	if !ok {
		counting = anchoredCountingFrom(r.store, r.open, repo)
		r.counting[repo] = counting
	}
	return counting
}

// piece answers which end of a session its author shows teammates before it
// is pushed, when this reader is one: nil for none. For the author's own
// session it is what teammates are shown now.
func (r anchoredReader) piece(ctx context.Context, repo domain.ContentHash, session domain.AnchoredSession) (*domain.AnchoredPiece, error) {
	return r.piecesOf(repo).of(ctx, session)
}

func (r anchoredReader) piecesOf(repo domain.ContentHash) *anchoredPieces {
	pieces, ok := r.pieces[repo]
	if !ok {
		pieces = r.service.anchoredPieces(repo, r.actor, r.countingOf(repo))
		r.pieces[repo] = pieces
	}
	return pieces
}

// listed returns the session as view does, and answers false for an archived
// session too: it is what every list, search and read along a branch uses.
// An archived session is opened by its key alone.
func (r anchoredReader) listed(ctx context.Context, repo domain.ContentHash, session domain.AnchoredSession) (domain.AnchoredSession, bool, error) {
	if session.Archived() {
		return domain.AnchoredSession{}, false, nil
	}
	return r.view(ctx, repo, session)
}

// view returns the session as this reader may read it: all of it for its
// uploader, what is open for anyone else, and for a teammate what the
// uploader shows before it is pushed. It answers false when the reader may
// read nothing of it.
func (r anchoredReader) view(ctx context.Context, repo domain.ContentHash, session domain.AnchoredSession) (domain.AnchoredSession, bool, error) {
	if anchoredOwn(r.actor, session.Uploader) {
		return session, true, nil
	}
	piece, err := r.piece(ctx, repo, session)
	if err != nil {
		return domain.AnchoredSession{}, false, err
	}
	return r.viewWith(ctx, repo, session, piece)
}

// opened returns the session as view does, without what its uploader shows
// teammates: what everybody who may view the repository reads.
func (r anchoredReader) opened(ctx context.Context, repo domain.ContentHash, session domain.AnchoredSession) (domain.AnchoredSession, bool, error) {
	if anchoredOwn(r.actor, session.Uploader) {
		return session, true, nil
	}
	return r.viewWith(ctx, repo, session, nil)
}

func (r anchoredReader) viewWith(ctx context.Context, repo domain.ContentHash, session domain.AnchoredSession, piece *domain.AnchoredPiece) (domain.AnchoredSession, bool, error) {
	ranges, err := r.counted(ctx, repo, session)
	if err != nil {
		return domain.AnchoredSession{}, false, err
	}
	view, ok := session.TeammateView(ranges, piece)
	if !ok {
		return view, false, nil
	}
	// The computer's name is the uploader's alone unless the uploader shows
	// it; otherwise the reader is told a hidden computer.
	label, origins, err := r.computerShown(ctx, session)
	if err != nil {
		return domain.AnchoredSession{}, false, err
	}
	return session.ShowComputer(view, label, origins), true, nil
}

// GetAnchoredSession returns a report in full to the account that uploaded
// it, and what is open of it to another member. A session nothing is open of
// does not exist to them. What its uploader shows teammates before it is
// pushed says so (AnchoredSessionBody.Shown), to the uploader as well.
func (s *Service) GetAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSession, error) {
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return domain.AnchoredSession{}, err
	}
	var stored domain.AnchoredSessionBody
	var open []domain.AnchoredPublishedRange
	var piece *domain.AnchoredPiece
	view, err := repositoryRead(ctx, s, func(bound context.Context) (domain.AnchoredSession, error) {
		reader, err := s.anchoredReader(bound)
		if err != nil {
			return domain.AnchoredSession{}, err
		}
		session, err := reader.store.GetAnchoredSession(bound, repo, provider, sessionID)
		if err != nil {
			return domain.AnchoredSession{}, err
		}
		if piece, err = reader.piece(bound, repo, session); err != nil {
			return domain.AnchoredSession{}, err
		}
		if anchoredOwn(reader.actor, session.Uploader) {
			if piece != nil {
				session.Body.Shown = piece.ShownToTeam()
			}
			piece = nil
			return session, nil
		}
		view, ok, err := reader.view(bound, repo, session)
		if err != nil {
			return domain.AnchoredSession{}, err
		}
		if !ok {
			return domain.AnchoredSession{}, domain.ErrNotFound
		}
		if stored = session.Body; piece != nil {
			open, err = reader.counted(bound, repo, session)
		}
		return view, err
	})
	if err != nil || piece == nil {
		return view, err
	}
	if view.Body.Shown.Open, err = s.pieceSpans(ctx, repo, stored, open, *piece); err != nil {
		return domain.AnchoredSession{}, err
	}
	return view, nil
}

// ListAnchoredSessions lists the caller's own reports, and of other members'
// sessions what is open to the team: what counts of what is stored of them.
// The caller's own summaries also say what of each session is open to the
// team, and what the publication rule opens that is not stored yet; no other
// member is told either.
func (s *Service) ListAnchoredSessions(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionSummary, error) {
	if err := validateHashes(repo); err != nil {
		return nil, err
	}
	seeded := false
	summaries, err := repositoryRead(ctx, s, func(bound context.Context) ([]domain.AnchoredSessionSummary, error) {
		reader, err := s.anchoredReader(bound)
		if err != nil {
			return nil, err
		}
		sessions, err := reader.store.ListRepositoryAnchoredSessions(bound, repo)
		if err != nil {
			return nil, err
		}
		publications, err := reader.open.ListAnchoredPublications(bound, repo)
		if err != nil {
			return nil, err
		}
		if seeded, err = s.seedAnchoredSearch(bound, repo, sessions, publications); err != nil {
			return nil, err
		}
		stored := make(map[anchoredKey][]domain.AnchoredPublishedRange, len(publications))
		for _, publication := range publications {
			stored[anchoredKey{publication.Provider, publication.SessionID}] = publication.Ranges
		}
		// What counts of each session, which rests on what counts of its
		// parents. Everything counted here was read above: it does not fail.
		counting := anchoredCountingOf(sessions, stored)
		open := make(map[anchoredKey][]domain.AnchoredPublishedRange, len(stored))
		for key := range stored {
			open[key], _ = counting.of(bound, key)
		}
		byKey := make(map[anchoredKey]domain.AnchoredSession, len(sessions))
		for _, session := range sessions {
			byKey[anchoredKey{session.Provider, session.SessionID}] = session
		}
		facts, err := readAnchoredRemoteFacts(bound, s.meta, repo, sessions)
		if err != nil {
			return nil, err
		}
		// The caller's own sessions say what of them is open, and what the
		// rule opens with these facts that is not stored yet.
		var owned []domain.AnchoredSession
		for _, session := range sessions {
			if anchoredOwn(reader.actor, session.Uploader) {
				owned = append(owned, session)
			}
		}
		ruled := anchoredRuledOpen(bound, sessions, owned, stored, facts)
		// What each author shows teammates before it is pushed.
		pieces := s.anchoredPieces(repo, reader.actor, counting)
		// What the caller is told of other uploaders' computers, read once.
		uploaders := map[string]struct{}{}
		for _, session := range sessions {
			uploaders[session.Uploader] = struct{}{}
		}
		if err := reader.computers.load(bound, uploaders); err != nil {
			return nil, err
		}
		summaries := make([]domain.AnchoredSessionSummary, 0, len(sessions))
		for _, session := range sessions {
			own := anchoredOwn(reader.actor, session.Uploader)
			key := anchoredKey{session.Provider, session.SessionID}
			var summary domain.AnchoredSessionSummary
			piece, err := pieces.of(bound, session)
			if err != nil {
				return nil, err
			}
			if own {
				summary = session.OwnSummary(open[key], ruled[key])
				if piece != nil {
					summary.Shown = piece.ShownToTeam()
				}
			} else {
				shared, ok := session.TeammateSummary(open[key], piece)
				if !ok {
					continue
				}
				label, origins, err := reader.computerShown(bound, session)
				if err != nil {
					return nil, err
				}
				summary = session.ShowComputerInSummary(shared, label, origins)
			}
			// Where each commit is now: on the remote itself, or as copies.
			// While the read of the remote is unfinished, a commit that was
			// not found is not said to be missing.
			if facts.read {
				for index := range summary.Commits {
					segment := session.Body.Segments[summary.Commits[index].SegmentNo-1]
					for _, commit := range segment.Commits {
						if commit.SHA != summary.Commits[index].SHA {
							continue
						}
						held, copies := facts.of(commit)
						if held || facts.complete {
							summary.Commits[index].OnRemote = &held
						}
						summary.Commits[index].Copies = copies
					}
				}
			}
			// A spawned session is placed in its parent as the parent is cut
			// now, when the caller may read the parent at that point.
			if spawn := session.Body.Spawn; spawn != nil {
				parentKey := anchoredKey{session.Provider, session.Body.Parent}
				parent, ok := byKey[parentKey]
				readable := ok && anchoredOwn(reader.actor, parent.Uploader)
				if ok && !readable {
					if readable, err = pieces.reads(bound, parent, spawn.AtOrdinal); err != nil {
						return nil, err
					}
				}
				if readable {
					if place, found := parent.Body.SpawnedIn(*spawn); found {
						// Its uploader is told whether that point is open, in
						// a parent the same account reported.
						if own {
							opened := anchoredSameAccount(session, parent) && domain.OrdinalOpen(open[parentKey], spawn.AtOrdinal)
							place.Open = &opened
						}
						summary.SpawnedIn = &place
					}
				}
			}
			summaries = append(summaries, summary)
		}
		return summaries, nil
	})
	if err != nil {
		return nil, err
	}
	if seeded {
		s.prepareAnchoredSearch(repo)
	}
	accounts := map[string]struct{}{}
	for _, summary := range summaries {
		if summary.Shared {
			accounts[summary.Uploader] = struct{}{}
		}
	}
	names, shown := s.anchoredPublicNames(ctx, accounts)
	for index := range summaries {
		if summaries[index].Shared {
			summaries[index].UploaderName = names[summaries[index].Uploader]
			summaries[index].UploaderDisplayName = shown[summaries[index].Uploader]
		}
	}
	return summaries, nil
}

// anchoredAccountNames answers the public handle of each account that has
// one: who a session or a note is by, for a reader who may not read the
// member list. An account whose handle cannot be read is left out.
func (s *Service) anchoredAccountNames(ctx context.Context, accounts map[string]struct{}) map[string]string {
	names, _ := s.anchoredPublicNames(ctx, accounts)
	return names
}

// anchoredPublicNames answers the public handle of each account that has one,
// and the name its profile shows to every reader: its nickname, else its
// name, else its handle. A reader not told an account's computer's name is
// told "<that name>'s computer".
func (s *Service) anchoredPublicNames(ctx context.Context, accounts map[string]struct{}) (map[string]string, map[string]string) {
	names, shown := map[string]string{}, map[string]string{}
	if s.repositories == nil {
		return names, shown
	}
	for account := range accounts {
		if user, err := s.repositories.GetUser(ctx, account); err == nil && user.Username != "" {
			names[account] = user.Username
			shown[account] = user.PublicName()
		}
	}
	return names, shown
}

// AnchoredCommitSegments returns the segments that end at a commit: of the
// caller's own sessions, and of other members' sessions those that are open.
// A teammate is also given those the session's uploader shows before they are
// pushed, and at every commit where such a session goes on.
func (s *Service) AnchoredCommitSegments(ctx context.Context, repo domain.ContentHash, commitSHA string) ([]domain.AnchoredCommitSegment, error) {
	if err := validateHashes(repo); err != nil {
		return nil, err
	}
	if !domain.ValidAnchoredCommitSHA(commitSHA) {
		return nil, fmt.Errorf("%w: commit number", domain.ErrValidation)
	}
	return repositoryRead(ctx, s, func(bound context.Context) ([]domain.AnchoredCommitSegment, error) {
		reader, err := s.anchoredReader(bound)
		if err != nil {
			return nil, err
		}
		links, err := reader.store.ListAnchoredCommitLinks(bound, repo, commitSHA)
		if err != nil {
			return nil, err
		}
		segments := []domain.AnchoredCommitSegment{}
		for _, link := range links {
			session, err := reader.store.GetAnchoredSession(bound, repo, link.Provider, link.SessionID)
			if err != nil {
				return nil, err
			}
			if link.SegmentNo < 1 || link.SegmentNo > len(session.Body.Segments) {
				return nil, fmt.Errorf("%w: anchored commit index names a missing segment", domain.ErrIntegrity)
			}
			view, ok, err := reader.listed(bound, repo, session)
			if err != nil {
				return nil, err
			}
			if !ok || view.Body.Segments[link.SegmentNo-1].Hidden {
				continue
			}
			segment := domain.AnchoredCommitSegment{Provider: link.Provider, SessionID: link.SessionID, Title: view.Body.Title,
				SegmentNo: link.SegmentNo, Rule: link.Rule, Segment: view.Body.Segments[link.SegmentNo-1]}
			if !anchoredOwn(reader.actor, session.Uploader) {
				piece, err := reader.piece(bound, repo, session)
				if err != nil {
					return nil, err
				}
				if piece != nil {
					segment.Shown = piece.Shown()
					segment.AfterLastCommit = piece.After(session.Body.Segments[link.SegmentNo-1].AnchoredRange, session.Body)
				}
			}
			segments = append(segments, segment)
		}
		return segments, nil
	})
}

// errAnchoredArchiveNotOwn says that the caller is not the session's uploader.
var errAnchoredArchiveNotOwn = errors.New("anchored session: not the caller's own")

// SetAnchoredSessionArchived archives a session or restores it. The session's
// uploader may, and so may whoever manages the repository. An archived
// session is left out of every list, search and read along a branch and is
// opened only from the list of archived sessions; nothing of it is removed.
// Asking for the state a session already has changes nothing.
func (s *Service) SetAnchoredSessionArchived(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, archived bool) (domain.AnchoredSessionArchive, error) {
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return domain.AnchoredSessionArchive{}, err
	}
	action := "anchored_session.restored"
	if archived {
		action = "anchored_session.archived"
	}
	set := func(bound context.Context, own bool) (domain.AnchoredSessionArchive, error) {
		store, err := s.anchoredSessionStore()
		if err != nil {
			return domain.AnchoredSessionArchive{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return domain.AnchoredSessionArchive{}, err
		}
		session, err := store.GetAnchoredSession(bound, repo, provider, sessionID)
		if own && (errors.Is(err, domain.ErrNotFound) || (err == nil && session.Uploader != actor)) {
			// Whether the session exists is not said to a caller who is not
			// its uploader before that caller is known to manage the repository.
			return domain.AnchoredSessionArchive{}, errAnchoredArchiveNotOwn
		}
		if err != nil {
			return domain.AnchoredSessionArchive{}, err
		}
		if archived == session.Archived() {
			return domain.AnchoredSessionArchive{Archived: archived, ArchivedAt: session.ArchivedAt}, nil
		}
		var at *time.Time
		by := ""
		if archived {
			now := time.Now().UTC()
			at, by = &now, actor
		}
		if err := store.SetAnchoredSessionArchive(bound, repo, provider, sessionID, at, by); err != nil {
			return domain.AnchoredSessionArchive{}, err
		}
		return domain.AnchoredSessionArchive{Archived: archived, ArchivedAt: at}, nil
	}
	ctx = auditOperation(ctx, action)
	receipt, err := repositoryWrite(ctx, s, repo, func(bound context.Context) (domain.AnchoredSessionArchive, error) { return set(bound, true) })
	if !errors.Is(err, errAnchoredArchiveNotOwn) {
		return receipt, err
	}
	return repositoryWrite(writeAction(ctx, "manage"), s, repo, func(bound context.Context) (domain.AnchoredSessionArchive, error) { return set(bound, false) })
}

// dropAnchoredContent deletes a conversation document that no stored report
// of the repository names. A document still in use is left as it is.
func (s *Service) dropAnchoredContent(ctx context.Context, store outbound.AnchoredSessionStore, repo, doc domain.ContentHash) error {
	return dropAnchoredContentIn(ctx, store, s.blobs, repo, doc)
}

// dropAnchoredContentIn is dropAnchoredContent with the stores given. The
// document goes through the blob store's deletion, so that its chunks are
// freed by the orphan chunk cleanup and an object store's bodies are queued
// for deletion when their blobs rows go.
func dropAnchoredContentIn(ctx context.Context, store outbound.AnchoredSessionStore, blobs outbound.BlobStore, repo, doc domain.ContentHash) error {
	if doc == "" {
		return nil
	}
	if blobs == nil {
		return fmt.Errorf("%w: document storage unavailable", domain.ErrConflict)
	}
	used, err := store.AnchoredContentInUse(ctx, repo, doc)
	if err != nil || used {
		return err
	}
	return blobs.DeleteDoc(ctx, repo, doc)
}

func (s *Service) anchoredRemovalStore() (outbound.AnchoredRemovalStore, error) {
	store, ok := s.meta.(outbound.AnchoredRemovalStore)
	if !ok {
		return nil, fmt.Errorf("%w: removal storage unavailable", domain.ErrConflict)
	}
	return store, nil
}

// RemoveAnchoredSession removes a session from the server: its report with
// its commit links, its summaries and its open ranges, the earlier reports of
// it the server kept after a replacement that dropped records, and its
// conversation documents when nothing else in the repository uses them. The
// sessions it spawned, as far as they belong to the same account, are
// removed with it.
// A session of another account that it spawned stays, but its spawn point
// is gone, so what opened with that point no longer counts: the publication
// rule runs again at once, so that such a session keeps what its own commits
// open, and the open flags of its token usage follow. The session's uploader
// may remove, and so may whoever manages the repository.
//
// A removal is remembered for every removed session: no report is taken for
// it again until it is allowed again. Removing what is already removed
// changes nothing and answers the removal that stands.
func (s *Service) RemoveAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSessionRemovalReceipt, error) {
	none := domain.AnchoredSessionRemovalReceipt{}
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return none, err
	}
	remove := func(bound context.Context, own bool) (domain.AnchoredSessionRemovalReceipt, error) {
		store, err := s.anchoredSessionStore()
		if err != nil {
			return none, err
		}
		removals, err := s.anchoredRemovalStore()
		if err != nil {
			return none, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return none, err
		}
		session, err := store.GetAnchoredSession(bound, repo, provider, sessionID)
		if errors.Is(err, domain.ErrNotFound) {
			standing, standingErr := removals.GetAnchoredSessionRemoval(bound, repo, provider, sessionID)
			switch {
			case standingErr == nil && (!own || standing.Uploader == actor):
				return domain.AnchoredSessionRemovalReceipt{Removed: []domain.AnchoredSessionRemovalView{standing.View(actor)}}, nil
			case standingErr != nil && !errors.Is(standingErr, domain.ErrNotFound):
				return none, standingErr
			case own:
				// Whether the session exists is not said to a caller who is
				// not its uploader before that caller is known to manage
				// the repository.
				return none, errAnchoredArchiveNotOwn
			}
			return none, err
		}
		if err != nil {
			return none, err
		}
		if own && session.Uploader != actor {
			return none, errAnchoredArchiveNotOwn
		}
		// A repository under a legal hold keeps its sessions.
		if holds, ok := s.meta.(outbound.EnterpriseRetentionStore); ok {
			held, err := holds.ContentUnderLegalHold(bound, repo)
			if err != nil {
				return none, err
			}
			if held {
				return none, domain.ErrLegalHold
			}
		}
		// The session, then the sessions it spawned, each after its parent.
		owned, err := store.ListAnchoredSessions(bound, repo, session.Uploader)
		if err != nil {
			return none, err
		}
		doomed := []domain.AnchoredSession{session}
		for index := 0; index < len(doomed); index++ {
			for _, candidate := range owned {
				if candidate.Provider == provider && candidate.Body.Sub && candidate.Body.Parent == doomed[index].SessionID && candidate.SessionID != sessionID {
					seen := false
					for _, already := range doomed {
						seen = seen || already.SessionID == candidate.SessionID
					}
					if !seen {
						doomed = append(doomed, candidate)
					}
				}
			}
		}
		removed, err := removeAnchoredSessions(bound, s.meta, s.blobs, repo, doomed, actor, time.Now().UTC())
		if err != nil {
			return none, err
		}
		receipt := domain.AnchoredSessionRemovalReceipt{Removed: make([]domain.AnchoredSessionRemovalView, 0, len(removed))}
		for _, removal := range removed {
			receipt.Removed = append(receipt.Removed, removal.View(actor))
		}
		return receipt, nil
	}
	ctx = auditOperation(ctx, "anchored_session.removed")
	receipt, err := repositoryWrite(ctx, s, repo, func(bound context.Context) (domain.AnchoredSessionRemovalReceipt, error) { return remove(bound, true) })
	if !errors.Is(err, errAnchoredArchiveNotOwn) {
		return receipt, err
	}
	return repositoryWrite(writeAction(ctx, "manage"), s, repo, func(bound context.Context) (domain.AnchoredSessionRemovalReceipt, error) { return remove(bound, false) })
}

// anchoredDescendants lists the sessions of left that descend from one of
// gone: spawned in it, or in a session that was, and so on.
func anchoredDescendants(left, gone []domain.AnchoredSession) []anchoredKey {
	parents := map[anchoredKey]bool{}
	for _, session := range gone {
		parents[anchoredKey{session.Provider, session.SessionID}] = true
	}
	var found []anchoredKey
	for grew := true; grew; {
		grew = false
		for _, session := range left {
			key := anchoredKey{session.Provider, session.SessionID}
			if !parents[key] && session.Body.Parent != "" && parents[anchoredKey{session.Provider, session.Body.Parent}] {
				parents[key], grew = true, true
				found = append(found, key)
			}
		}
	}
	return found
}

// AllowAnchoredSession takes back the removal of a session, so that it is
// uploaded again by the next run of a CLI that still holds the tool's
// records. Nothing comes back by itself. The account the session belonged to
// may, and so may whoever manages the repository.
func (s *Service) AllowAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error {
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return err
	}
	allow := func(bound context.Context, own bool) (struct{}, error) {
		removals, err := s.anchoredRemovalStore()
		if err != nil {
			return struct{}{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return struct{}{}, err
		}
		standing, err := removals.GetAnchoredSessionRemoval(bound, repo, provider, sessionID)
		if own && (errors.Is(err, domain.ErrNotFound) || (err == nil && standing.Uploader != actor)) {
			return struct{}{}, errAnchoredArchiveNotOwn
		}
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, removals.DeleteAnchoredSessionRemoval(bound, repo, provider, sessionID)
	}
	ctx = auditOperation(ctx, "anchored_session.allowed")
	_, err := repositoryWrite(ctx, s, repo, func(bound context.Context) (struct{}, error) { return allow(bound, true) })
	if !errors.Is(err, errAnchoredArchiveNotOwn) {
		return err
	}
	_, err = repositoryWrite(writeAction(ctx, "manage"), s, repo, func(bound context.Context) (struct{}, error) { return allow(bound, false) })
	return err
}

// ListAnchoredSessionRemovals lists the caller's own sessions that were
// removed from the server and not allowed again.
func (s *Service) ListAnchoredSessionRemovals(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionRemovalView, error) {
	if err := validateHashes(repo); err != nil {
		return nil, err
	}
	return repositoryRead(ctx, s, func(bound context.Context) ([]domain.AnchoredSessionRemovalView, error) {
		removals, err := s.anchoredRemovalStore()
		if err != nil {
			return nil, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return nil, err
		}
		stored, err := removals.ListAnchoredSessionRemovals(bound, repo, actor)
		if err != nil {
			return nil, err
		}
		views := make([]domain.AnchoredSessionRemovalView, 0, len(stored))
		for _, removal := range stored {
			views = append(views, removal.View(actor))
		}
		return views, nil
	})
}

// AnchoredSessionContentAccess says what the caller may read of a session's
// conversation: all of it for the uploader, the open events for another
// member, by what counts of what is stored of the session. The document's
// hash is for the server's own read; it is never answered to a caller.
//
// It never holds what an author shows teammates before it is pushed: a
// reader that is to give that asks for it (AnchoredSessionShownAccess).
func (s *Service) AnchoredSessionContentAccess(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredContentAccess, error) {
	return s.contentAccess(ctx, repo, provider, sessionID, false)
}

// AnchoredSessionShownAccess is AnchoredSessionContentAccess with the events
// the author shows teammates before they are pushed, when the caller is one.
func (s *Service) AnchoredSessionShownAccess(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredContentAccess, error) {
	return s.contentAccess(ctx, repo, provider, sessionID, true)
}

func (s *Service) contentAccess(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, shown bool) (domain.AnchoredContentAccess, error) {
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return domain.AnchoredContentAccess{}, err
	}
	var body domain.AnchoredSessionBody
	var ranges []domain.AnchoredPublishedRange
	var piece *domain.AnchoredPiece
	access, err := repositoryRead(ctx, s, func(bound context.Context) (domain.AnchoredContentAccess, error) {
		reader, err := s.anchoredReader(bound)
		if err != nil {
			return domain.AnchoredContentAccess{}, err
		}
		session, err := reader.store.GetAnchoredSession(bound, repo, provider, sessionID)
		if err != nil {
			return domain.AnchoredContentAccess{}, err
		}
		content := session.Body.Content
		access := domain.AnchoredContentAccess{}
		if content != nil {
			access.Parts, access.Events = content.Parts, content.Events
		}
		if anchoredOwn(reader.actor, session.Uploader) {
			if content == nil {
				return domain.AnchoredContentAccess{}, domain.ErrNotFound
			}
			access.Open = [][2]int{{0, content.Events}}
			return access, nil
		}
		if body = session.Body; shown {
			if piece, err = reader.piece(bound, repo, session); err != nil {
				return domain.AnchoredContentAccess{}, err
			}
		}
		if ranges, err = reader.counted(bound, repo, session); err != nil {
			return domain.AnchoredContentAccess{}, err
		}
		if content == nil {
			return domain.AnchoredContentAccess{}, domain.ErrNotFound
		}
		for _, span := range domain.PublishedEvents(ranges) {
			if span[1] > content.Events {
				span[1] = content.Events
			}
			if span[0] < span[1] {
				access.Open = append(access.Open, span)
			}
		}
		return access, nil
	})
	if err != nil {
		return domain.AnchoredContentAccess{}, err
	}
	if piece != nil {
		spans, err := s.pieceSpans(ctx, repo, body, ranges, *piece)
		if err != nil {
			return domain.AnchoredContentAccess{}, err
		}
		access = access.WithPiece(*piece, spans)
	}
	if len(access.Open) == 0 {
		return domain.AnchoredContentAccess{}, domain.ErrNotFound
	}
	return access, nil
}

var _ inbound.AnchoredSessions = (*Service)(nil)

// removeAnchoredSessions removes the sessions of a repository in the
// repository transaction bound, each after the session it was spawned in when
// both are there: its report with its commit links, summaries and open
// ranges, the reports of it kept after a replacement, and then every
// conversation document of theirs that no report of the repository names any
// more. Each removal is remembered, by remover, so that no report is taken
// for it again until it is allowed again. What another account spawned in a
// removed session rested on a spawn point that is gone: the publication rule
// runs again, and the open flags of its usage follow. One document that
// cannot be deleted fails the whole removal, so that a session is never
// reported removed while its conversation is still stored.
func removeAnchoredSessions(bound context.Context, meta outbound.MetadataStore, blobs outbound.BlobStore, repo domain.ContentHash, doomed []domain.AnchoredSession, remover string, now time.Time) ([]domain.AnchoredSessionRemoval, error) {
	store, ok := meta.(outbound.AnchoredSessionStore)
	if !ok {
		return nil, fmt.Errorf("%w: anchored session storage unavailable", domain.ErrConflict)
	}
	removals, ok := meta.(outbound.AnchoredRemovalStore)
	if !ok {
		return nil, fmt.Errorf("%w: removal storage unavailable", domain.ErrConflict)
	}
	removed := make([]domain.AnchoredSessionRemoval, 0, len(doomed))
	// The reports of a removed session kept after a replacement go with
	// it, and so does every document only they named.
	keeper, keeps := meta.(outbound.AnchoredReplacedReportStore)
	var replaced []domain.ContentHash
	for _, each := range doomed {
		if err := store.DeleteAnchoredSession(bound, repo, each.Provider, each.SessionID); err != nil {
			return nil, err
		}
		if keeps {
			docs, err := keeper.ForgetReplacedAnchoredReports(bound, repo, each.Provider, each.SessionID)
			if err != nil {
				return nil, err
			}
			replaced = append(replaced, docs...)
		}
		removal := domain.AnchoredSessionRemoval{RepoID: repo, Provider: each.Provider, SessionID: each.SessionID, Uploader: each.Uploader, RemovedBy: remover, RemovedAt: now}
		if err := removals.PutAnchoredSessionRemoval(bound, removal); err != nil {
			return nil, err
		}
		removed = append(removed, removal)
	}
	// The documents go after every report that named them is gone.
	for _, each := range doomed {
		for _, doc := range each.Body.Content.Docs() {
			if err := dropAnchoredContentIn(bound, store, blobs, repo, doc); err != nil {
				return nil, err
			}
		}
	}
	for _, doc := range replaced {
		if err := dropAnchoredContentIn(bound, store, blobs, repo, doc); err != nil {
			return nil, err
		}
	}
	left, err := store.ListRepositoryAnchoredSessions(bound, repo)
	if err != nil {
		return nil, err
	}
	orphans := anchoredDescendants(left, doomed)
	if len(orphans) > 0 {
		if err := openAnchoredSessions(bound, meta, repo, nil, now); err != nil {
			return nil, err
		}
		if err := refreshAnchoredUsageOf(bound, meta, repo, orphans); err != nil {
			return nil, err
		}
	}
	return removed, nil
}
