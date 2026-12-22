package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The handlers that refuse unknown fields answer a bad body before they ask
// for their service, so a server without one shows every answer. Clients
// show these texts, and the CLI reads the codes.
func TestStrictJSONBodiesAreRefusedAlike(t *testing.T) {
	s := &Server{}
	single := "expected a single JSON object"
	billing := func(w http.ResponseWriter, r *http.Request) {
		if s.decodeBilling(w, r, new(struct{})) {
			w.WriteHeader(http.StatusNoContent)
		}
	}
	note := func(w http.ResponseWriter, r *http.Request) {
		if s.decodeSingleJSON(w, r, 1<<10, new(struct{})) {
			w.WriteHeader(http.StatusNoContent)
		}
	}
	for name, handler := range map[string]struct {
		handle http.HandlerFunc
		limit  int
		second string // What a second value after the object is answered; empty if it is accepted.
	}{
		"session report": {s.putAnchoredSession, domain.AnchoredSessionBodyLimit, single},
		"summary":        {s.putAnchoredSummary, domain.AnchoredSummaryBodyLimit, single},
		"usage":          {s.putAnchoredSessionUsage, domain.AnchoredSessionBodyLimit, single},
		"branch IDs":     {s.putBranchIDs, branchRegistrationBodyLimit, single},
		"note":           {note, 1 << 10, single},
		"archive":        {s.setAnchoredSessionArchive, 1 << 10, "expected a single JSON object that says whether the session is archived"},
		"billing":        {billing, billingBodyLimit, ""},
	} {
		t.Run(name, func(t *testing.T) {
			check := func(what, contentType, body string, status int, code, message string) {
				t.Helper()
				request := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
				request.Header.Set("Content-Type", contentType)
				answer := httptest.NewRecorder()
				handler.handle(answer, request)
				if answer.Code != status || !strings.Contains(answer.Body.String(), `"`+code+`"`) || !strings.Contains(answer.Body.String(), `"`+message+`"`) {
					t.Errorf("%s = %d %s, want %d %s %q", what, answer.Code, answer.Body, status, code, message)
				}
			}
			const kind = "application/json"
			check("another content type", "text/plain", `{}`, http.StatusUnsupportedMediaType, "bad_request", "Content-Type must be application/json")
			check("no body", kind, "", http.StatusBadRequest, "bad_request", "EOF")
			check("an unknown field", kind, `{"nope":1}`, http.StatusBadRequest, "bad_request", `json: unknown field \"nope\"`)
			// Leading spaces reach the limit without a value to keep.
			check("too large", kind, strings.Repeat(" ", handler.limit+1), http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds transport limit")
			if handler.second != "" {
				check("two values", kind, `{} {}`, http.StatusBadRequest, "bad_request", handler.second)
				return
			}
			request := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{} {}`))
			request.Header.Set("Content-Type", kind)
			answer := httptest.NewRecorder()
			handler.handle(answer, request)
			if answer.Code != http.StatusNoContent {
				t.Errorf("two values = %d %s, want accepted", answer.Code, answer.Body)
			}
		})
	}
	for _, body := range []string{`{}`, `{"archived":null}`} {
		request := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		answer := httptest.NewRecorder()
		s.setAnchoredSessionArchive(answer, request)
		if answer.Code != http.StatusBadRequest || !strings.Contains(answer.Body.String(), "that says whether the session is archived") {
			t.Errorf("archive with %s = %d %s", body, answer.Code, answer.Body)
		}
	}
}
