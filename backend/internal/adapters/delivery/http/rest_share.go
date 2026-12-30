package http

import (
	"context"
	"io"
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// webSessionChecker is the identity backend's check that a request comes from
// a person signed in on the web.
type webSessionChecker interface {
	RequireWebSession(ctx context.Context, actor, token string) error
}

// restShares returns the service of the caller's own choice to show teammates
// what is not pushed yet, for a caller signed in on the web. A CLI, an upload
// token and an AI tool neither read nor change it: whoever holds one of them
// must not be able to open a person's sessions.
func (s *Server) restShares(w http.ResponseWriter, r *http.Request) (inbound.RestShares, bool) {
	checker, ok := s.id.(webSessionChecker)
	user, signedIn := userFrom(r.Context())
	if !ok || !signedIn {
		s.writeError(w, http.StatusForbidden, "forbidden", "sign in on the web to choose what your teammates see")
		return nil, false
	}
	if err := checker.RequireWebSession(r.Context(), user.ID, s.requestToken(r)); err != nil {
		s.respond(w, nil, err)
		return nil, false
	}
	service, ok := s.b.(inbound.RestShares)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "anchored_sessions_unavailable", "anchored session service unavailable")
	}
	return service, ok
}

func (s *Server) getRestShare(w http.ResponseWriter, r *http.Request) {
	service, ok := s.restShares(w, r)
	if !ok {
		return
	}
	state, err := service.GetRestShare(r.Context(), s.repoID(r))
	s.respond(w, state, err)
}

// putRestShare turns the caller's choice on or off.
func (s *Server) putRestShare(w http.ResponseWriter, r *http.Request) {
	var request struct {
		On *bool `json:"on"`
	}
	decoder, ok := s.decodeKnownFields(w, r, 1<<10, &request)
	if !ok {
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF || request.On == nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", "expected a single JSON object that says whether it is on")
		return
	}
	service, ok := s.restShares(w, r)
	if !ok {
		return
	}
	state, err := service.SetRestShare(r.Context(), s.repoID(r), *request.On)
	s.respond(w, state, err)
}
