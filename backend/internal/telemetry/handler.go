package telemetry

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
)

// HandleOption adjusts Handle.
type HandleOption func(*instrumented)

// WithCause gives Handle a way to learn why a server error happened: the text
// the handler would put in its log. It is given the writer the handler
// wrote to, and redacted before it leaves the process. Without it a server
// error is reported by its status and its route only.
func WithCause(cause func(http.ResponseWriter) string) HandleOption {
	return func(h *instrumented) { h.cause = cause }
}

// Handle wraps next with Sentry's net/http middleware: it opens a transaction
// for the request, recovers a panic, reports it, and passes it on. Every
// answer with a status of 500 or more is reported too, by its route.
//
// next must be the *http.ServeMux that routes the request, not a handler that
// passes on a copy of it: the mux reports the pattern it matched on the
// request it is handed, and the transaction is named after that pattern.
//
// While reporting is off Handle returns next itself.
func Handle(next http.Handler, options ...HandleOption) http.Handler {
	if !Enabled() {
		return next
	}
	inner := &instrumented{next: next}
	for _, option := range options {
		option(inner)
	}
	// Repanic keeps what net/http does with a panic: the connection is closed and the stack logged.
	middleware := sentryhttp.New(sentryhttp.Options{Repanic: true}).Handle(inner)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		middleware.ServeHTTP(w, withoutTraceHeaders(r))
	})
}

// withoutTraceHeaders drops the headers a caller uses to join a trace. The
// web app does not send them, and nothing else may start or force a trace here.
func withoutTraceHeaders(r *http.Request) *http.Request {
	if r.Header.Get(sentry.SentryTraceHeader) == "" && r.Header.Get(sentry.SentryBaggageHeader) == "" {
		return r
	}
	r = r.Clone(r.Context())
	r.Header.Del(sentry.SentryTraceHeader)
	r.Header.Del(sentry.SentryBaggageHeader)
	return r
}

type instrumented struct {
	next  http.Handler
	cause func(http.ResponseWriter) string
}

func (h *instrumented) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hub := sentry.GetHubFromContext(r.Context())
	// This runs on a panic as well, before the middleware outside reports it.
	defer h.name(hub, r)
	h.next.ServeHTTP(w, r)
	if status := statusOf(w); status >= http.StatusInternalServerError && hub != nil {
		h.name(hub, r)
		h.report(hub, w, r, status)
	}
}

// name puts the route the mux matched on the scope, so that what is reported
// from here on is named by it and never by the path.
func (h *instrumented) name(hub *sentry.Hub, r *http.Request) {
	if hub != nil {
		hub.Scope().SetTag("route", routeOf(r))
	}
}

func (h *instrumented) report(hub *sentry.Hub, w http.ResponseWriter, r *http.Request, status int) {
	message, fingerprint := fmt.Sprintf("HTTP %d", status), []string{"http", strconv.Itoa(status), routeOf(r)}
	if h.cause != nil {
		if cause := h.cause(w); cause != "" {
			// Errors are told apart by their text; the route is a tag.
			message, fingerprint = cause, nil
		}
	}
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetLevel(sentry.LevelError)
		if fingerprint != nil {
			// One issue for each route and status, not for all of them.
			scope.SetFingerprint(fingerprint)
		}
		scope.SetTag("status_code", strconv.Itoa(status))
		if id := w.Header().Get("X-Request-ID"); id != "" {
			scope.SetTag("request_id", id)
		}
		hub.CaptureMessage(message)
	})
}

// routeOf is the name of the route that served the request: the pattern the mux
// matched, with the method put in front when the pattern has none.
func routeOf(r *http.Request) string {
	if r.Pattern == "" {
		return r.Method + " " + unmatchedRoute
	}
	if method, _, found := strings.Cut(r.Pattern, " "); found && isHTTPMethod(method) {
		return r.Pattern
	}
	return r.Method + " " + r.Pattern
}

// statusOf is the status the handler answered with: Sentry's response writer keeps it.
func statusOf(w http.ResponseWriter) int {
	if recorder, ok := w.(interface{ Status() int }); ok {
		return recorder.Status()
	}
	return 0
}
