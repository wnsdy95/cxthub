package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// tokenActivityReads is how many token activity reads a signed-in viewer
// makes a minute, across every profile. A reader who is not signed in shares
// the connecting address of the platform's proxy with every other such
// reader, so their reads are answered from a minute's cache instead.
const tokenActivityReads = 60

func (s *Server) anchoredUsage(w http.ResponseWriter) (inbound.AnchoredUsage, bool) {
	service, ok := s.b.(inbound.AnchoredUsage)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "anchored_sessions_unavailable", "anchored session service unavailable")
	}
	return service, ok
}

// putAnchoredSessionUsage stores the token usage a member's CLI counted for
// one of that member's sessions, against the stored report it names.
func (s *Server) putAnchoredSessionUsage(w http.ResponseWriter, r *http.Request) {
	if !isJSONBody(r) {
		s.writeError(w, http.StatusUnsupportedMediaType, "bad_request", "Content-Type must be application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, domain.AnchoredSessionBodyLimit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var usage domain.AnchoredSessionUsage
	if err := decoder.Decode(&usage); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds transport limit")
			return
		}
		s.writeDecodeError(w, err)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		s.writeError(w, http.StatusBadRequest, "bad_request", "expected a single JSON object")
		return
	}
	service, ok := s.anchoredUsage(w)
	if !ok {
		return
	}
	receipt, err := service.PutAnchoredSessionUsage(r.Context(), s.repoID(r), domain.ProviderKind(r.PathValue("provider")), r.PathValue("sessionID"), usage)
	s.respond(w, receipt, err)
}

// tokenActivity answers a person's token activity per day of the viewer's
// zone (tz), for the days up to to. An invalid to or days is 400; an unknown
// zone is answered in UTC and says so.
func (s *Server) tokenActivity(w http.ResponseWriter, r *http.Request) {
	service, ok := s.anchoredUsage(w)
	if !ok {
		return
	}
	viewer, _ := userFrom(r.Context())
	query := r.URL.Query()
	activity, err := service.TokenActivity(r.Context(), r.PathValue("username"), viewer.ID,
		domain.TokenActivityRequest{TZ: query.Get("tz"), To: query.Get("to"), Days: query.Get("days")})
	if errors.Is(err, domain.ErrValidation) {
		s.writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.respond(w, activity, err)
}

// signedInRateLimit spends one request of a signed-in caller's allowance for
// the named route, across every path of it. A caller who is not signed in is
// let through: the route answers such callers in a way that needs no limit
// of its own.
func (s *Server) signedInRateLimit(route string, limit int, window time.Duration, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u, ok := userFrom(r.Context()); ok && u.ID != "" {
			if !s.writeAllowance(w, r.Context(), "http:"+route+":"+allowanceSubject(r), limit, window) {
				return
			}
		}
		fn(w, r)
	}
}
