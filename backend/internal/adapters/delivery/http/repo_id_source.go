package http

import (
	"context"
	"net/http"
)

// repoIDSourceHeader says where the repository content ID in a request came
// from. "server": the web, or a cxt that keeps the ID the server gave it when
// it connected. Without it the ID is one a cxt derived from its connection
// address, and the address still has to name the repository.
const repoIDSourceHeader = "X-Cxt-Repo-Id-Source"

// repoOriginHeader is the connection address of the clone a cxt sends from:
// the repository it names has to be the one whose ID the request carries. A
// cxt that sends it may keep an ID the server gave it, which no address
// derives; one that does not derives the ID from that address.
const repoOriginHeader = "X-Cxt-Repo-Origin"

type repoIDSourceKey struct{}
type repoOriginKey struct{}

func withRepoIDSource(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if r.Header.Get(repoIDSourceHeader) == "server" {
			ctx = context.WithValue(ctx, repoIDSourceKey{}, true)
		}
		if origin := r.Header.Get(repoOriginHeader); origin != "" && len(origin) <= 2048 {
			ctx = context.WithValue(ctx, repoOriginKey{}, origin)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requestOrigin is the connection address a cxt said it sends from.
func requestOrigin(ctx context.Context) string {
	origin, _ := ctx.Value(repoOriginKey{}).(string)
	return origin
}

// repoIDFromServer says whether the request's repository content ID is one the
// server gave.
func repoIDFromServer(ctx context.Context) bool {
	kept, _ := ctx.Value(repoIDSourceKey{}).(bool)
	return kept
}
