//go:build postgres

package store

import (
	"context"
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.RepositoryPathReleaser = (*PostgresStore)(nil)

// ReleaseRepositoryPath calls cxt_release_repository_path (0180): the runtime
// account deletes no reservation itself, and the function deletes only old
// addresses.
func (s *PostgresStore) ReleaseRepositoryPath(ctx context.Context, keys []string, path string) (int, error) {
	if len(keys) == 0 || path == "" {
		return 0, domain.ErrValidation
	}
	var released int
	if err := s.db(ctx).QueryRow(ctx, `SELECT cxt_release_repository_path($1::text[], $2)`, keys, path).Scan(&released); err != nil {
		if mapped := mapPGConstraint(err); mapped != err {
			return 0, fmt.Errorf("%w: %s is the address a repository has now", mapped, path)
		}
		return 0, err
	}
	return released, nil
}
