package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.RestShareStore = (*FSStore)(nil)

var fsRestShareLocks fsKeyedLocks

// The development store keeps a repository's shares in one file. What the
// triggers of PostgreSQL do, its writers of repositories and memberships do
// here with endRestShares, before the change itself: an interrupted change
// leaves a share ended, never one that should have been.
func (s *FSStore) restSharePath(repo domain.ContentHash) string {
	return filepath.Join(s.repoDir(repo), "rest-shares.json")
}

func (s *FSStore) readRestShares(ctx context.Context, repo domain.ContentHash) ([]domain.RestShare, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	shares, err := readRepoJSON[domain.RestShare](ctx, s.restSharePath(repo), "rest share list")
	if err != nil {
		return nil, err
	}
	for _, share := range shares {
		if err := share.Validate(); err != nil || share.RepoID != repo {
			return nil, fmt.Errorf("%w: invalid stored rest share", domain.ErrIntegrity)
		}
	}
	return shares, nil
}

// changeRestShares writes a repository's shares as change leaves them.
func (s *FSStore) changeRestShares(ctx context.Context, repo domain.ContentHash, change func([]domain.RestShare) ([]domain.RestShare, bool)) error {
	lock := fsRestShareLocks.lock(s.dataDir + "\x00" + string(repo))
	lock.Lock()
	defer lock.Unlock()
	shares, err := s.readRestShares(ctx, repo)
	if err != nil {
		return err
	}
	next, changed := change(shares)
	if !changed {
		return nil
	}
	return writeRepoJSON(s.restSharePath(repo), next)
}

func (s *FSStore) ListRestShares(ctx context.Context, repo domain.ContentHash) ([]domain.RestShare, error) {
	lock := fsRestShareLocks.lock(s.dataDir + "\x00" + string(repo))
	lock.Lock()
	defer lock.Unlock()
	return s.readRestShares(ctx, repo)
}

func (s *FSStore) PutRestShare(ctx context.Context, share domain.RestShare) error {
	if err := share.Validate(); err != nil {
		return err
	}
	if _, err := s.GetRepo(ctx, share.RepoID); err != nil {
		return err
	}
	share.Since, share.EndedAt = share.Since.UTC(), nil
	return s.changeRestShares(ctx, share.RepoID, func(shares []domain.RestShare) ([]domain.RestShare, bool) {
		at := slices.IndexFunc(shares, func(other domain.RestShare) bool { return other.Account == share.Account })
		if at < 0 {
			shares = append(shares, share)
			slices.SortFunc(shares, func(a, b domain.RestShare) int { return strings.Compare(a.Account, b.Account) })
			return shares, true
		}
		if shares[at].On() {
			return shares, false
		}
		shares[at] = share
		return shares, true
	})
}

func (s *FSStore) DeleteRestShare(ctx context.Context, repo domain.ContentHash, account string) error {
	return s.changeRestShares(ctx, repo, func(shares []domain.RestShare) ([]domain.RestShare, bool) {
		next := slices.DeleteFunc(slices.Clone(shares), func(share domain.RestShare) bool { return share.Account == account })
		return next, len(next) != len(shares)
	})
}

// endRestShares ends the shares in one repository, of one account or, with
// "", of every account.
func (s *FSStore) endRestShares(ctx context.Context, repositoryID, account string) error {
	entries, err := os.ReadDir(filepath.Join(s.dataDir, "repos"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id, ok := hashFromObjectName(entry.Name())
		if !ok || !entry.IsDir() {
			continue
		}
		if _, err := os.Lstat(s.restSharePath(id)); errors.Is(err, os.ErrNotExist) {
			continue
		}
		repo, err := s.GetRepo(ctx, id)
		if err != nil {
			return err
		}
		if repo.RepositoryID != repositoryID {
			continue
		}
		changed := false
		if err := s.changeRestShares(ctx, id, func(shares []domain.RestShare) ([]domain.RestShare, bool) {
			now := time.Now().UTC()
			for index, share := range shares {
				if share.On() && (account == "" || share.Account == account) {
					shares[index].EndedAt, changed = &now, true
				}
			}
			return shares, changed
		}); err != nil {
			return err
		}
		if changed {
			// Open pages follow this mark: they read again and lose what is closed.
			if err := s.AdvanceEvidenceRevision(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// endRestSharesOfTeam ends the shares a team's members have in the
// repositories the team opens to them, limited to one member or one
// repository where that is given.
func (s *FSStore) endRestSharesOfTeam(ctx context.Context, team, member, repository string) error {
	grants, err := s.ListTeamRepositoryGrants(ctx, team)
	if err != nil {
		return err
	}
	members, err := s.manualTeamMembers(ctx, team)
	if err != nil {
		return err
	}
	for _, grant := range grants {
		if repository != "" && grant.RepositoryID != repository {
			continue
		}
		for _, one := range members {
			if member != "" && one.UserID != member {
				continue
			}
			if err := s.endRestShares(ctx, grant.RepositoryID, one.UserID); err != nil {
				return err
			}
		}
	}
	return nil
}

// endRestSharesOfOrganizationMember ends the shares of one person in every
// repository of an organization.
func (s *FSStore) endRestSharesOfOrganizationMember(ctx context.Context, organizationID, user string) error {
	organization, err := s.GetOrganization(ctx, organizationID)
	if err != nil {
		return err
	}
	repositories, err := s.ListRepositoriesForNamespace(ctx, organization.NamespaceID)
	if err != nil {
		return err
	}
	for _, repository := range repositories {
		if err := s.endRestShares(ctx, repository.ID, user); err != nil {
			return err
		}
	}
	return nil
}
