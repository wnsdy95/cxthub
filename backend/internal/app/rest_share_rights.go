package app

import "context"

// RestShareRightsMissing names the rights on the table of these choices the
// server's database account lacks; write is false for a server that only
// reads. A store without such rights answers none.
func (s *Service) RestShareRightsMissing(ctx context.Context, write bool) ([]string, error) {
	store, ok := s.meta.(interface {
		RestShareRightsMissing(ctx context.Context, write bool) ([]string, error)
	})
	if !ok {
		return nil, nil
	}
	return store.RestShareRightsMissing(ctx, write)
}
