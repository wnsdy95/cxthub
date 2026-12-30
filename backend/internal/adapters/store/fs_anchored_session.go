package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.AnchoredSessionStore = (*FSStore)(nil)

var fsAnchoredSessionLocks fsKeyedLocks

// errAnchoredSessionBodyHash says that a report's body does not hash to the
// hash recorded with it. A stored report fails so when a newer server stored
// it with a field this one does not know: the field is dropped as the body is
// read, and the body this server hashes is not the one that was stored.
var errAnchoredSessionBodyHash = fmt.Errorf("%w: anchored session body hash mismatch", domain.ErrIntegrity)

// storedAnchoredSessionFault is a stored report this server does not accept
// as it is: it does not decode, it fails validateAnchoredSession, or it is
// not stored under its own key. Its message is the one a read of the report
// gives; check names the check it failed, and nothing the report holds.
type storedAnchoredSessionFault struct {
	err   error
	check string
}

func (f *storedAnchoredSessionFault) Error() string { return f.err.Error() }
func (f *storedAnchoredSessionFault) Unwrap() error { return f.err }

func storedAnchoredSessionInvalid(err error) error {
	check := "it does not pass validation"
	if errors.Is(err, errAnchoredSessionBodyHash) {
		check = "its body does not hash to the body hash stored with it; a newer server may have stored a field this one does not know"
	}
	return &storedAnchoredSessionFault{err: fmt.Errorf("%w: invalid stored anchored session: %v", domain.ErrIntegrity, err), check: check}
}

// leftOutOfAnchoredSessionList reports whether err says that a stored report
// is not accepted as it is (storedAnchoredSessionFault), and if so writes to
// the server's log that the list of the repository's sessions leaves it out.
// The line names the repository, the report (which) and the check it failed,
// never what the report holds. One report a newer server wrote, or one
// damaged where it is stored, so hides none of the others; a read of that
// session by its key still fails.
func leftOutOfAnchoredSessionList(repo domain.ContentHash, which string, err error) bool {
	var fault *storedAnchoredSessionFault
	if !errors.As(err, &fault) {
		return false
	}
	log.Printf("anchored sessions of repository %s: %s is left out of the list: %s", repo, which, fault.check)
	return true
}

// validateAnchoredSession checks a stored report: its key, its attribution and
// that its recorded hash is the hash of its body.
func validateAnchoredSession(session domain.AnchoredSession) error {
	if err := validateHashes(session.RepoID, session.BodyHash); err != nil {
		return err
	}
	if !domain.ValidAnchoredSessionKey(session.Provider, session.SessionID) {
		return fmt.Errorf("%w: anchored session key", domain.ErrValidation)
	}
	if strings.TrimSpace(session.Uploader) == "" || session.Revision < 1 || session.CreatedAt.IsZero() || session.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: anchored session attribution required", domain.ErrValidation)
	}
	if (session.ArchivedAt == nil) != (session.ArchivedBy == "") {
		return fmt.Errorf("%w: an archived anchored session names when and by whom", domain.ErrValidation)
	}
	if err := session.Body.Validate(); err != nil {
		return err
	}
	hash, err := session.Body.Hash()
	if err != nil {
		return err
	}
	if hash != session.BodyHash {
		return errAnchoredSessionBodyHash
	}
	return nil
}

func (s *FSStore) anchoredSessionLock(repo domain.ContentHash) *sync.Mutex {
	return fsAnchoredSessionLocks.lock(s.dataDir + "\x00" + string(repo))
}

func (s *FSStore) anchoredSessionDir(repo domain.ContentHash, provider domain.ProviderKind) string {
	return filepath.Join(s.repoDir(repo), "anchored-sessions", string(provider))
}

// The file name is a hash of the session identifier, so no identifier a tool
// chose ever becomes a path.
func (s *FSStore) anchoredSessionPath(repo domain.ContentHash, provider domain.ProviderKind, sessionID string) string {
	return filepath.Join(s.anchoredSessionDir(repo, provider), hexOf(domain.HashContent([]byte(sessionID)))+".json")
}

// fsAnchoredSession is a stored report with what is never answered of it.
type fsAnchoredSession struct {
	domain.AnchoredSession
	ClockAhead time.Duration `json:"clock_ahead_ns,omitempty"`
}

func encodeAnchoredSession(session domain.AnchoredSession) ([]byte, error) {
	return json.Marshal(fsAnchoredSession{AnchoredSession: session, ClockAhead: session.ClockAhead})
}

func (s *FSStore) readAnchoredSessionFile(repo domain.ContentHash, path string) (domain.AnchoredSession, error) {
	var stored fsAnchoredSession
	var session domain.AnchoredSession
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return session, domain.ErrNotFound
	}
	if err != nil {
		return session, err
	}
	if !info.Mode().IsRegular() {
		return session, fmt.Errorf("%w: anchored session is not a regular file", domain.ErrIntegrity)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return session, err
	}
	err = json.Unmarshal(raw, &stored)
	session = stored.AnchoredSession
	session.ClockAhead = stored.ClockAhead
	if err != nil {
		return session, &storedAnchoredSessionFault{err: fmt.Errorf("%w: invalid anchored session JSON: %v", domain.ErrIntegrity, err), check: "it does not decode"}
	}
	if err = validateAnchoredSession(session); err != nil {
		return session, storedAnchoredSessionInvalid(err)
	}
	if session.RepoID != repo || path != s.anchoredSessionPath(repo, session.Provider, session.SessionID) {
		return session, &storedAnchoredSessionFault{err: fmt.Errorf("%w: anchored session path mismatch", domain.ErrIntegrity), check: "it is not stored under its own key"}
	}
	return session, nil
}

func (s *FSStore) GetAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSession, error) {
	if err := validateHash(repo); err != nil {
		return domain.AnchoredSession{}, err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) {
		return domain.AnchoredSession{}, fmt.Errorf("%w: anchored session key", domain.ErrValidation)
	}
	if err := ctx.Err(); err != nil {
		return domain.AnchoredSession{}, err
	}
	lock := s.anchoredSessionLock(repo)
	lock.Lock()
	defer lock.Unlock()
	return s.readAnchoredSessionFile(repo, s.anchoredSessionPath(repo, provider, sessionID))
}

// listAnchoredSessions reads every stored report of a repository. With
// leaveOutFaults a report that is not accepted as it is is left out and
// logged (leftOutOfAnchoredSessionList); without it, it fails the list.
func (s *FSStore) listAnchoredSessions(ctx context.Context, repo domain.ContentHash, leaveOutFaults bool) ([]domain.AnchoredSession, error) {
	sessions := []domain.AnchoredSession{}
	for _, provider := range []domain.ProviderKind{domain.ProviderClaude, domain.ProviderCodex} {
		dir := s.anchoredSessionDir(repo, provider)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") && strings.Contains(entry.Name(), ".json.tmp-") {
				continue
			}
			if !strings.HasSuffix(entry.Name(), ".json") {
				return nil, fmt.Errorf("%w: invalid anchored session filename", domain.ErrIntegrity)
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			session, err := s.readAnchoredSessionFile(repo, filepath.Join(dir, entry.Name()))
			if err != nil {
				// A file that does not decode names no session; its name is
				// the hash of the session's identifier.
				which := fmt.Sprintf("the %s report in file %s", provider, entry.Name())
				if session.SessionID != "" {
					which = fmt.Sprintf("the %s session %q (file %s)", provider, session.SessionID, entry.Name())
				}
				if leaveOutFaults && leftOutOfAnchoredSessionList(repo, which, err) {
					continue
				}
				return nil, err
			}
			sessions = append(sessions, session)
		}
	}
	sort.Slice(sessions, func(left, right int) bool {
		if sessions[left].Provider != sessions[right].Provider {
			return sessions[left].Provider < sessions[right].Provider
		}
		return sessions[left].SessionID < sessions[right].SessionID
	})
	return sessions, nil
}

func (s *FSStore) ListAnchoredSessions(ctx context.Context, repo domain.ContentHash, uploader string) ([]domain.AnchoredSession, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	lock := s.anchoredSessionLock(repo)
	lock.Lock()
	defer lock.Unlock()
	all, err := s.listAnchoredSessions(ctx, repo, false)
	if err != nil {
		return nil, err
	}
	sessions := []domain.AnchoredSession{}
	for _, session := range all {
		if session.Uploader == uploader {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

// ListRepositoryAnchoredSessions lists every stored report of a repository. A
// report this server does not accept as it is, such as one a newer server
// stored with a field this one does not know, is left out and logged, so that
// it hides no other; GetAnchoredSession still fails for it.
func (s *FSStore) ListRepositoryAnchoredSessions(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSession, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	lock := s.anchoredSessionLock(repo)
	lock.Lock()
	defer lock.Unlock()
	return s.listAnchoredSessions(ctx, repo, true)
}

// validateAnchoredSessionArchive checks a change of a session's archive mark:
// a time and an account together, or neither.
func validateAnchoredSessionArchive(repo domain.ContentHash, provider domain.ProviderKind, sessionID string, at *time.Time, by string) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) {
		return fmt.Errorf("%w: anchored session key", domain.ErrValidation)
	}
	if (at == nil) != (by == "") || (at != nil && at.IsZero()) || strings.TrimSpace(by) != by || len(by) > 512 {
		return fmt.Errorf("%w: an archived anchored session names when and by whom", domain.ErrValidation)
	}
	return nil
}

// PutAnchoredSession replaces a session's report. The archive mark of the
// stored session stays as it is, whatever the given one says.
func (s *FSStore) PutAnchoredSession(ctx context.Context, session domain.AnchoredSession) error {
	session.ArchivedAt, session.ArchivedBy = nil, ""
	if err := validateAnchoredSession(session); err != nil {
		return err
	}
	lock := s.anchoredSessionLock(session.RepoID)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	path := s.anchoredSessionPath(session.RepoID, session.Provider, session.SessionID)
	stored, err := s.readAnchoredSessionFile(session.RepoID, path)
	if err == nil {
		session.ArchivedAt, session.ArchivedBy = stored.ArchivedAt, stored.ArchivedBy
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	raw, err := encodeAnchoredSession(session)
	if err != nil {
		return err
	}
	return writeAtomic(path, raw)
}

// SetAnchoredSessionArchive sets or clears the archive mark of a session.
func (s *FSStore) SetAnchoredSessionArchive(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, at *time.Time, by string) error {
	if err := validateAnchoredSessionArchive(repo, provider, sessionID, at, by); err != nil {
		return err
	}
	lock := s.anchoredSessionLock(repo)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	path := s.anchoredSessionPath(repo, provider, sessionID)
	session, err := s.readAnchoredSessionFile(repo, path)
	if err != nil {
		return err
	}
	session.ArchivedAt, session.ArchivedBy = nil, by
	if at != nil {
		utc := at.UTC()
		session.ArchivedAt = &utc
	}
	raw, err := encodeAnchoredSession(session)
	if err != nil {
		return err
	}
	return writeAtomic(path, raw)
}

// ListAnchoredCommitLinks derives the commit index from the stored reports.
// The development store keeps no separate index to fall out of step.
func (s *FSStore) ListAnchoredCommitLinks(ctx context.Context, repo domain.ContentHash, commitSHA string) ([]domain.AnchoredCommitLink, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if !domain.ValidAnchoredCommitSHA(commitSHA) {
		return nil, fmt.Errorf("%w: commit number", domain.ErrValidation)
	}
	lock := s.anchoredSessionLock(repo)
	lock.Lock()
	defer lock.Unlock()
	all, err := s.listAnchoredSessions(ctx, repo, false)
	if err != nil {
		return nil, err
	}
	links := []domain.AnchoredCommitLink{}
	for _, session := range all {
		for _, link := range session.Body.CommitLinks(session.Provider, session.SessionID) {
			if link.CommitSHA == commitSHA {
				links = append(links, link)
			}
		}
	}
	return links, nil
}
