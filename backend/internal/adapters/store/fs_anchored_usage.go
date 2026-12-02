package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.AnchoredUsageStore = (*FSStore)(nil)

// fsAnchoredUsage is one session's usage as the development store keeps it:
// one file per session, beside the session's report, replaced whole.
type fsAnchoredUsage struct {
	RepoID    domain.ContentHash    `json:"repo_id"`
	Provider  domain.ProviderKind   `json:"provider"`
	SessionID string                `json:"session_id"`
	Uploader  string                `json:"uploader"`
	Slots     []fsAnchoredUsageSlot `json:"slots"`
}

type fsAnchoredUsageSlot struct {
	domain.AnchoredUsageSlot
	Open bool `json:"open"`
}

func (s *FSStore) anchoredUsageDir(repo domain.ContentHash, provider domain.ProviderKind) string {
	return filepath.Join(s.repoDir(repo), "anchored-usage", string(provider))
}

func (s *FSStore) anchoredUsagePath(repo domain.ContentHash, provider domain.ProviderKind, sessionID string) string {
	return filepath.Join(s.anchoredUsageDir(repo, provider), hexOf(domain.HashContent([]byte(sessionID)))+".json")
}

func (s *FSStore) readAnchoredUsageFile(repo domain.ContentHash, path string) (fsAnchoredUsage, error) {
	var usage fsAnchoredUsage
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return usage, domain.ErrNotFound
	}
	if err != nil {
		return usage, err
	}
	if err := json.Unmarshal(raw, &usage); err != nil {
		return usage, fmt.Errorf("%w: invalid stored session usage: %v", domain.ErrIntegrity, err)
	}
	if usage.RepoID != repo || !domain.ValidAnchoredSessionKey(usage.Provider, usage.SessionID) ||
		path != s.anchoredUsagePath(repo, usage.Provider, usage.SessionID) || strings.TrimSpace(usage.Uploader) == "" {
		return usage, fmt.Errorf("%w: stored session usage is not stored under its own key", domain.ErrIntegrity)
	}
	return usage, nil
}

// PutAnchoredSessionUsage replaces a session's usage and computes its open
// flag from the given spans. A session that is not stored is ErrNotFound.
func (s *FSStore) PutAnchoredSessionUsage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID, uploader string, slots []domain.AnchoredUsageSlot, open [][2]int) (int, error) {
	if err := validateHash(repo); err != nil {
		return 0, err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) || strings.TrimSpace(uploader) == "" {
		return 0, fmt.Errorf("%w: anchored session usage key", domain.ErrValidation)
	}
	lock := s.anchoredSessionLock(repo)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if _, err := s.readAnchoredSessionFile(repo, s.anchoredSessionPath(repo, provider, sessionID)); err != nil {
		return 0, err
	}
	path := s.anchoredUsagePath(repo, provider, sessionID)
	if len(slots) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		return 0, nil
	}
	usage := fsAnchoredUsage{RepoID: repo, Provider: provider, SessionID: sessionID, Uploader: uploader, Slots: make([]fsAnchoredUsageSlot, len(slots))}
	for index, slot := range slots {
		slot.At = slot.At.UTC()
		usage.Slots[index] = fsAnchoredUsageSlot{AnchoredUsageSlot: slot, Open: domain.AnchoredUsageOpen(open, slot.FirstOrdinal, slot.LastOrdinal)}
	}
	raw, err := json.Marshal(usage)
	if err != nil {
		return 0, err
	}
	if err := writeAtomic(path, raw); err != nil {
		return 0, err
	}
	return len(slots), nil
}

// RefreshAnchoredUsageOpen computes the open flag of a session's usage again
// from the spans given.
func (s *FSStore) RefreshAnchoredUsageOpen(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, open [][2]int) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) {
		return fmt.Errorf("%w: anchored session usage key", domain.ErrValidation)
	}
	lock := s.anchoredSessionLock(repo)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.refreshAnchoredUsageOpen(repo, provider, sessionID, open)
}

// refreshAnchoredUsageOpen computes the open flag of a session's usage again.
// The caller holds the repository's session lock.
func (s *FSStore) refreshAnchoredUsageOpen(repo domain.ContentHash, provider domain.ProviderKind, sessionID string, open [][2]int) error {
	path := s.anchoredUsagePath(repo, provider, sessionID)
	usage, err := s.readAnchoredUsageFile(repo, path)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	changed := false
	for index, slot := range usage.Slots {
		if next := domain.AnchoredUsageOpen(open, slot.FirstOrdinal, slot.LastOrdinal); next != slot.Open {
			usage.Slots[index].Open, changed = next, true
		}
	}
	if !changed {
		return nil
	}
	raw, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	return writeAtomic(path, raw)
}

// eachAnchoredUsage reads the usage of every session of every repository, one
// repository at a time under its lock, and gives fn the usage of uploader.
func (s *FSStore) eachAnchoredUsage(ctx context.Context, uploader string, fn func(repo domain.ContentHash, usage fsAnchoredUsage) error) error {
	entries, err := os.ReadDir(filepath.Join(s.dataDir, "repos"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		repo := domain.ContentHash("sha256:" + entry.Name())
		if !entry.IsDir() || domain.ValidateContentHash(repo) != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		err := func() error {
			lock := s.anchoredSessionLock(repo)
			lock.Lock()
			defer lock.Unlock()
			for _, provider := range []domain.ProviderKind{domain.ProviderClaude, domain.ProviderCodex} {
				dir := s.anchoredUsageDir(repo, provider)
				files, err := os.ReadDir(dir)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				for _, file := range files {
					if !strings.HasSuffix(file.Name(), ".json") {
						continue
					}
					usage, err := s.readAnchoredUsageFile(repo, filepath.Join(dir, file.Name()))
					if err != nil {
						return err
					}
					if usage.Uploader != uploader {
						continue
					}
					if err := fn(repo, usage); err != nil {
						return err
					}
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

// ListTokenUsageRepos lists the repositories in which uploader has usage in
// the window.
func (s *FSStore) ListTokenUsageRepos(ctx context.Context, uploader string, from, to time.Time) ([]domain.ContentHash, error) {
	seen := map[domain.ContentHash]bool{}
	err := s.eachAnchoredUsage(ctx, uploader, func(repo domain.ContentHash, usage fsAnchoredUsage) error {
		for _, slot := range usage.Slots {
			if !slot.At.Before(from) && slot.At.Before(to) {
				seen[repo] = true
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	repos := make([]domain.ContentHash, 0, len(seen))
	for repo := range seen {
		repos = append(repos, repo)
	}
	sort.Slice(repos, func(left, right int) bool { return repos[left] < repos[right] })
	return repos, nil
}

// SumTokenUsage adds up one person's usage under the counting rule.
func (s *FSStore) SumTokenUsage(ctx context.Context, query domain.TokenUsageQuery) ([]domain.TokenUsageSlot, error) {
	if strings.TrimSpace(query.Uploader) == "" {
		return nil, fmt.Errorf("%w: token usage of nobody", domain.ErrValidation)
	}
	var named map[domain.ContentHash]bool
	if query.Repos != nil {
		named = map[domain.ContentHash]bool{}
		for _, repo := range query.Repos {
			named[repo] = true
		}
	}
	public := map[domain.ContentHash]bool{}
	var rows []domain.TokenUsageRow
	err := s.eachAnchoredUsage(ctx, query.Uploader, func(repo domain.ContentHash, usage fsAnchoredUsage) error {
		if named != nil && !named[repo] {
			return nil
		}
		if query.PublicOnly {
			open, known := public[repo]
			if !known {
				var err error
				if open, err = s.anchoredUsageRepoPublic(ctx, repo); err != nil {
					return err
				}
				public[repo] = open
			}
			if !open {
				return nil
			}
		}
		hidden, err := s.anchoredUsageHidden(repo, usage.Provider, usage.SessionID)
		if err != nil || hidden {
			return err
		}
		for _, slot := range usage.Slots {
			if slot.At.Before(query.From) || !slot.At.Before(query.To) || (query.OpenOnly && !slot.Open) {
				continue
			}
			rows = append(rows, domain.TokenUsageRow{Repo: repo, Provider: usage.Provider, SessionID: usage.SessionID, At: slot.At, Tokens: slot.Output})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return domain.SumTokenUsage(rows), nil
}

// anchoredUsageRepoPublic reports whether a stored repo belongs to a public
// repository.
func (s *FSStore) anchoredUsageRepoPublic(ctx context.Context, repo domain.ContentHash) (bool, error) {
	stored, err := s.GetRepo(ctx, repo)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil || stored.RepositoryID == "" {
		return false, err
	}
	record, err := s.GetRepository(ctx, stored.RepositoryID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	return err == nil && record.IsPublic(), err
}

// anchoredUsageHidden reports whether the session, or its parent or a
// parent's parent, is archived. The caller holds the repository's lock.
func (s *FSStore) anchoredUsageHidden(repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (bool, error) {
	for depth := 0; depth <= 64 && sessionID != ""; depth++ {
		session, err := s.readAnchoredSessionFile(repo, s.anchoredSessionPath(repo, provider, sessionID))
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if session.Archived() {
			return true, nil
		}
		sessionID = session.Body.Parent
	}
	return false, nil
}
