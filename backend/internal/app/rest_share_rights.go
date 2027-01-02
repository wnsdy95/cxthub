package app

import "context"

// RestShareRightsMissing names the rights on the table of these choices the
// database account of a store lacks; write is false for a server that only
// reads. A store without such rights answers none.
func RestShareRightsMissing(ctx context.Context, meta any, write bool) ([]string, error) {
	store, ok := meta.(interface {
		RestShareRightsMissing(ctx context.Context, write bool) ([]string, error)
	})
	if !ok {
		return nil, nil
	}
	return store.RestShareRightsMissing(ctx, write)
}
