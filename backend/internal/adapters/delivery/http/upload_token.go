package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// UploadTokenHeader carries an upload token. It is never Authorization: a
// cloud environment's proxy can add it to every request to the server without
// replacing a signed-in cxt's Authorization header.
const UploadTokenHeader = "Cxt-Upload-Token"

// uploadTokenMachineHeader names the computer an upload token is used from,
// as cxt reports it; it is kept as the token's last machine.
const uploadTokenMachineHeader = "X-Cxt-Machine"

// UploadTokens is what the upload token routes and the upload token gate ask
// of the identity backend (app.IdentityService implements it).
type UploadTokens interface {
	CreateUploadToken(ctx context.Context, userID, name string) (app.CreatedUploadToken, error)
	ListUploadTokens(ctx context.Context, userID string) ([]domain.UploadToken, error)
	RevokeUploadToken(ctx context.Context, userID, id string) error
	ResolveUploadToken(ctx context.Context, secret, machine string) (domain.User, error)
}

// uploadTokenRoutes are the only routes an upload token is accepted on: the
// calls cxt's automatic collector makes to upload a computer's sessions
// (from hooks, cxt git-hook wake and cxt segments push), and the address
// lookup cxt setup <address> makes. They are the patterns the routes are
// registered with, so a route added later is closed to upload tokens until it
// is named here.
//
// The reads among them answer only what the token's own account uploaded:
// the account's own session reports (the collector compares them with what
// it is about to send), its own removed sessions, and the state of its own
// upload jobs.
var uploadTokenRoutes = map[string]bool{
	"PUT /api/v1/repos/{repoID}/anchored-sessions/{provider}/{sessionID}":                 true,
	"PUT /api/v1/repos/{repoID}/anchored-sessions/{provider}/{sessionID}/summaries/{sha}": true,
	"PUT /api/v1/repos/{repoID}/anchored-sessions/{provider}/{sessionID}/usage":           true,
	"GET /api/v1/repos/{repoID}/anchored-sessions":                                        true,
	"GET /api/v1/repos/{repoID}/anchored-sessions/{provider}/{sessionID}":                 true,
	"GET /api/v1/repos/{repoID}/anchored-removals":                                        true,
	"PUT /api/v1/repos/{repoID}/branch-ids":                                               true,
	"PUT /api/v1/repos/{repoID}/worktrees":                                                true,
	"PUT /api/v1/repos/{repoID}/collector":                                                true,
	"POST /api/v1/repos/{repoID}/remote-git/refresh":                                      true,
	"POST /api/v1/repos/{repoID}/push/negotiate":                                          true,
	"POST /api/v1/repos/{repoID}/push/chunks":                                             true,
	"POST /api/v1/repos/{repoID}/push/objects":                                            true,
	"POST /api/v1/repos/{repoID}/push/doc-jobs":                                           true,
	"GET /api/v1/repos/{repoID}/push/doc-jobs/{jobID}":                                    true,
	"GET /api/v1/repository-connections":                                                  true,
}

type uploadTokenCtxKey struct{}

// byUploadToken reports whether the request was authenticated by an upload
// token.
func byUploadToken(ctx context.Context) bool {
	by, _ := ctx.Value(uploadTokenCtxKey{}).(bool)
	return by
}

// withUploadToken authenticates a request that carries Cxt-Upload-Token and
// no other credential. A request with a session cookie or an Authorization
// header is authenticated by those, and its upload token is ignored. The
// header is taken off every request, so nothing after this reads it.
//
// On a route outside uploadTokenRoutes the token is refused with 401 before
// it is even looked up. On one inside, the token's account is put in the
// context, as the guards put a signed-in account; each route's guard then
// checks that account's role in the repository, as it is now.
func (s *Server) withUploadToken(mux routedMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secret := r.Header.Get(UploadTokenHeader)
		if secret == "" && len(r.Header.Values(UploadTokenHeader)) == 0 {
			mux.ServeHTTP(w, r)
			return
		}
		r.Header.Del(UploadTokenHeader)
		machine := r.Header.Get(uploadTokenMachineHeader)
		if s.requestToken(r) != "" {
			mux.ServeHTTP(w, r)
			return
		}
		if _, pattern := mux.Handler(r); !uploadTokenRoutes[pattern] {
			s.writeError(w, http.StatusUnauthorized, "upload_token_not_allowed", "an upload token only uploads sessions; sign in for anything else")
			return
		}
		tokens, ok := s.id.(UploadTokens)
		if !ok {
			s.writeError(w, http.StatusUnauthorized, "upload_token_invalid", "this server does not accept upload tokens")
			return
		}
		user, err := tokens.ResolveUploadToken(r.Context(), secret, machine)
		if err != nil {
			s.writeError(w, http.StatusUnauthorized, "upload_token_invalid", "the upload token is not valid: it was revoked, or it was never made; make one in account settings")
			return
		}
		// An upload token never passes an Enterprise access policy: no
		// single sign-on verification can be approved for it.
		ctx := s.withCredential(inbound.WithRepositoryActor(context.WithValue(r.Context(), userCtxKey, user), user.ID), "")
		mux.ServeHTTP(w, r.WithContext(context.WithValue(ctx, uploadTokenCtxKey{}, true)))
	})
}

// uploadTokenCreations is how many upload tokens one account may make in an
// hour.
const (
	uploadTokenCreations     = 10
	uploadTokenCreationRoute = "upload-tokens.create"
)

func (s *Server) registerUploadTokens(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/me/upload-tokens", s.requireUser(s.signedInRateLimit(uploadTokenCreationRoute, uploadTokenCreations, time.Hour, s.createUploadToken)))
	mux.HandleFunc("GET /api/v1/me/upload-tokens", s.requireUser(s.listUploadTokens))
	mux.HandleFunc("DELETE /api/v1/me/upload-tokens/{tokenID}", s.requireUser(s.revokeUploadToken))
}

func (s *Server) uploadTokens(w http.ResponseWriter) (UploadTokens, bool) {
	tokens, ok := s.id.(UploadTokens)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "upload_tokens_unavailable", "upload tokens are unavailable on this server")
	}
	return tokens, ok
}

func (s *Server) createUploadToken(w http.ResponseWriter, r *http.Request) {
	tokens, ok := s.uploadTokens(w)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := tokens.CreateUploadToken(r.Context(), u.ID, body.Name)
	s.respond(w, out, err)
}

func (s *Server) listUploadTokens(w http.ResponseWriter, r *http.Request) {
	tokens, ok := s.uploadTokens(w)
	if !ok {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := tokens.ListUploadTokens(r.Context(), u.ID)
	s.respond(w, out, err)
}

func (s *Server) revokeUploadToken(w http.ResponseWriter, r *http.Request) {
	tokens, ok := s.uploadTokens(w)
	if !ok {
		return
	}
	u, _ := userFrom(r.Context())
	err := tokens.RevokeUploadToken(r.Context(), u.ID, r.PathValue("tokenID"))
	s.respond(w, map[string]string{"status": "revoked"}, err)
}

// ownUploadedSessions keeps, for a request made with an upload token, only
// the sessions the token's account uploaded: an upload token reads nothing
// of anyone else's.
func ownUploadedSessions(ctx context.Context, sessions []domain.AnchoredSessionSummary) []domain.AnchoredSessionSummary {
	if !byUploadToken(ctx) {
		return sessions
	}
	user, _ := userFrom(ctx)
	own := make([]domain.AnchoredSessionSummary, 0, len(sessions))
	for _, session := range sessions {
		if !session.Shared && session.Uploader == user.ID {
			own = append(own, session)
		}
	}
	return own
}
