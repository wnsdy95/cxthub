package http

import (
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/telemetry"
)

// routedMux is what the middleware just outside the routes needs of them: to serve a request, and to say which
// pattern a request would match.
type routedMux interface {
	http.Handler
	Handler(r *http.Request) (http.Handler, string)
}

// trackedMux is the route mux with error tracking in front of the routes: what a route answers is reported by its
// pattern. Error tracking is on only when SENTRY_DSN is set; otherwise the mux serves as it is.
type trackedMux struct {
	mux   *http.ServeMux
	serve http.Handler
}

// trackErrors puts error tracking directly in front of the mux. It must be the mux that is wrapped, with nothing between
// them that passes on a copy of the request: the mux reports the pattern it matched on the request it is handed, and a
// trace is named after it.
func trackErrors(mux *http.ServeMux) routedMux {
	return trackedMux{mux: mux, serve: telemetry.Handle(mux, telemetry.WithCause(internalCause))}
}

func (t trackedMux) ServeHTTP(w http.ResponseWriter, r *http.Request) { t.serve.ServeHTTP(w, r) }

func (t trackedMux) Handler(r *http.Request) (http.Handler, string) { return t.mux.Handler(r) }
