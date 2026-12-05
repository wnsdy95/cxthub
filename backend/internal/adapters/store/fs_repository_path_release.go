package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.RepositoryPathReleaser = (*FSStore)(nil)

// ReleaseRepositoryPath keeps the rule of cxt_release_repository_path (0180):
// only an old address is released, never the one a repository has now.
func (s *FSStore) ReleaseRepositoryPath(ctx context.Context, keys []string, path string) (int, error) {
	if len(keys) == 0 || path == "" {
		return 0, domain.ErrValidation
	}
	var files []string
	for _, key := range keys {
		// The file store keeps no reservation for an address a repository has
		// now; it looks the repository up instead.
		if !strings.HasPrefix(key, "handle:") {
			live, err := s.GetRepositoryByNamespacePath(ctx, key, path)
			if err == nil && live.OwnerNamespaceID == key && live.Slug == path {
				return 0, fmt.Errorf("%w: %s is the address a repository has now", domain.ErrConflict, path)
			}
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return 0, err
			}
		}
		alias, err := s.repositoryAlias(ctx, key, path)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		current, err := s.GetRepository(ctx, alias.RepositoryID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return 0, err
		}
		if err == nil && current.Slug == path && (current.OwnerNamespaceID == key || "handle:"+current.OwnerUsername == key) {
			return 0, fmt.Errorf("%w: %s is the address a repository has now", domain.ErrConflict, path)
		}
		files = append(files, filepath.Join(s.dataDir, "repository-aliases", opaqueName(key+"/"+path)+".json"))
	}
	for _, file := range files {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	return len(files), nil
}
