package http

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// wrappedWriter stands for the writer error tracking puts around a handler's:
// it hides the request's writer behind Unwrap, as any middleware that counts
// bytes or reads the status does.
type wrappedWriter struct{ http.ResponseWriter }

func (w wrappedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// An internal error answered through a wrapping writer is logged with the
// request it answered, exactly as without one, and its cause can be read for
// error tracking.
func TestAnInternalErrorIsLoggedThroughAWrappingWriter(t *testing.T) {
	logged := captureLog(t)
	server := &Server{}
	cause := "list anchored sessions: connection refused"
	var seen string
	handler := server.withCorrelation(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		wrapped := wrappedWriter{wrappedWriter{w}}
		server.respond(wrapped, nil, errors.New(cause))
		seen = internalCause(wrapped)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/repos/sha256:abc/anchored-sessions?code=private", nil))

	request := response.Header().Get("X-Request-ID")
	want := fmt.Sprintf("internal error: GET %q (%s): %q\n", "/api/v1/repos/sha256:abc/anchored-sessions", request, cause)
	if logged.String() != want {
		t.Fatalf("the log:\n%s\nwant:\n%s", logged, want)
	}
	if seen != cause {
		t.Fatalf("the cause error tracking reads: %q, want %q", seen, cause)
	}
	if internalCause(httptest.NewRecorder()) != "" {
		t.Fatal("a writer that is no request's has no cause")
	}
}

// Error tracking sends no trace headers from the web app yet, so the API asks
// the browser for none: a cross-origin request needs no Sentry header to be
// allowed. Distributed tracing needs these two added, together with the
// web app's trace propagation targets.
func TestCORSPreflightNeedsNoErrorTrackingHeaders(t *testing.T) {
	server := &Server{cors: []string{"https://cxthub.io"}}
	handler := server.withCORS(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	request := httptest.NewRequest(http.MethodOptions, "https://api.cxthub.io/api/v1/repos", nil)
	request.Header.Set("Origin", "https://cxthub.io")
	request.Header.Set("Access-Control-Request-Method", "GET")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	allowed := strings.ToLower(response.Header().Get("Access-Control-Allow-Headers"))
	for _, header := range []string{"sentry-trace", "baggage"} {
		if strings.Contains(allowed, header) {
			t.Fatalf("Access-Control-Allow-Headers %q names %s; distributed tracing is not on", allowed, header)
		}
	}
}

// With error tracking off the routes are served as they were, and the middleware that asks the mux for the pattern of
// a request, the upload-token one, still sees it.
func TestTrackedMuxServesAndNamesRoutesLikeTheMux(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/things/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pattern", r.Pattern)
	})
	tracked := trackErrors(mux)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/things/42", nil)
	if _, pattern := tracked.Handler(request); pattern != "GET /api/v1/things/{id}" {
		t.Fatalf("pattern %q", pattern)
	}
	response := httptest.NewRecorder()
	tracked.ServeHTTP(response, request)
	if got := response.Header().Get("X-Pattern"); got != "GET /api/v1/things/{id}" {
		t.Fatalf("the handler saw pattern %q", got)
	}
}
