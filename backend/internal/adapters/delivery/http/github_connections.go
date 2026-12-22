package http

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type GitHubConnections interface {
	Overview(context.Context, string) (app.GitHubOverview, error)
	Start(context.Context, string, string, int64, bool) (app.GitHubStart, error)
	Setup(context.Context, string, string, int64) (app.GitHubStart, error)
	Complete(context.Context, string, string, string) (string, error)
	AllowTeamAccess(context.Context, string) error
	Unlink(context.Context, string) error
	Edit(context.Context, string, string, int64, string, domain.GitHubBinding, domain.GitHubTeamMapping) error
	Enterprise(context.Context, string, string) ([]app.GitHubEnterpriseConnection, error)
	Receive(context.Context, string, string, []byte) error
	RepositoryPairing(context.Context, domain.ContentHash) (domain.GitHubRepositoryPairing, error)
}

func (s *Server) SetGitHubConnections(g GitHubConnections, secret, returnURL string) {
	s.githubConnections = g
	s.githubAppSecret = secret
	s.githubReturnURL = returnURL
}
func (s *Server) registerGitHubRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/github/connections", s.requireUser(s.githubConnectionsView))
	mux.HandleFunc("POST /api/v1/github/requests", s.requireUser(s.githubConnectStart))
	mux.HandleFunc("POST /api/v1/github/identity/team-access", s.requireUser(s.githubAllowTeamAccess))
	mux.HandleFunc("DELETE /api/v1/github/identity", s.requireUser(s.githubUnlink))
	mux.HandleFunc("GET /api/v1/github/setup", s.githubSetupURL)
	mux.HandleFunc("GET /api/v1/github/callback", s.requireUser(s.githubConnectCallback))
	mux.HandleFunc("POST /api/v1/github/connections/{namespaceID}", s.requireUser(s.githubConnectionEdit))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/github-connections", s.requireUser(s.githubEnterpriseConnections))
	mux.HandleFunc("POST /api/v1/github/webhook", s.githubAppWebhook)
}
func (s *Server) githubAvailable(w http.ResponseWriter) bool {
	w.Header().Set("Cache-Control", "no-store")
	if s.githubConnections == nil {
		s.writeError(w, 503, "unavailable", "GitHub App is not configured")
		return false
	}
	return true
}
func (s *Server) githubConnectionsView(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.githubConnections == nil {
		s.respond(w, app.GitHubOverview{IdentityTeams: []domain.GitHubGivenTeam{}, Owners: []app.GitHubOwnerView{}}, nil)
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.githubConnections.Overview(r.Context(), u.ID)
	s.respond(w, out, err)
}

// getGitHubConnection tells a reader of a repository whether the server reads
// it on GitHub through the GitHub App, and where a maintainer connects it.
func (s *Server) getGitHubConnection(w http.ResponseWriter, r *http.Request) {
	if s.githubConnections == nil {
		s.respond(w, domain.GitHubRepositoryConnection{State: domain.GitHubAppNotConfigured}, nil)
		return
	}
	pairing, err := s.githubConnections.RepositoryPairing(r.Context(), s.repoID(r))
	view := domain.GitHubRepositoryConnection{State: domain.GitHubRepositoryNotConnected, ConnectURL: s.githubReturnURL}
	if pairing.Connected {
		view.State = domain.GitHubRepositoryConnected
		// Which GitHub repository it is, and through whose connection, is
		// told to whoever maintains the repository: a reader of a public
		// repository is told only that it is connected.
		if err == nil && s.checkRepoRole(r.Context(), s.repoID(r), domain.RoleMaintainer) == nil {
			view.GitHubRepository, view.ConnectedThrough = pairing.GitHubRepository, pairing.ConnectedThrough
		}
	}
	s.respond(w, view, err)
}
func (s *Server) githubConnectStart(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	var body struct {
		NamespaceID    string `json:"namespace_id"`
		InstallationID int64  `json:"installation_id"`
		TeamAccess     bool   `json:"team_access"`
	}
	if !s.decodeLimited(w, r, &body, 4096) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.githubConnections.Start(r.Context(), u.ID, body.NamespaceID, body.InstallationID, body.TeamAccess)
	s.respond(w, out, err)
}
func (s *Server) githubAllowTeamAccess(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	u, _ := userFrom(r.Context())
	err := s.githubConnections.AllowTeamAccess(r.Context(), u.ID)
	s.respond(w, map[string]bool{"saved": err == nil}, err)
}
func (s *Server) githubUnlink(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	u, _ := userFrom(r.Context())
	err := s.githubConnections.Unlink(r.Context(), u.ID)
	s.respond(w, map[string]bool{"unlinked": err == nil}, err)
}

// githubSetupURL is the App's setup URL. GitHub sends the browser here after
// an installation, and, with "Redirect on update" on, after anyone saves the
// installation's settings: then setup_action is update and there is no state,
// signed in or not. That return changes nothing, and the installation_id it
// carries, which can be forged, is not used: the browser is sent to the
// connections page with result=updated, which says the tab can be closed.
func (s *Server) githubSetupURL(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("setup_action") == "update" && q.Get("state") == "" {
		if !s.githubAvailable(w) {
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, s.githubReturnURL+"?result=updated", http.StatusSeeOther)
		return
	}
	s.requireUser(s.githubConnectSetup)(w, r)
}
func (s *Server) githubConnectSetup(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Query().Get("setup_action") == "request" {
		// A request awaiting GitHub organization approval grants no access. The
		// administrator must restart the verified flow after approval.
		http.Redirect(w, r, s.githubReturnURL+"?result=approval-required", http.StatusSeeOther)
		return
	}
	u, _ := userFrom(r.Context())
	id, err := strconv.ParseInt(r.URL.Query().Get("installation_id"), 10, 64)
	if err != nil {
		s.githubConnectFailed(w, r, "setup", u.ID, &domain.GitHubError{Reason: domain.GitHubFailureState, Err: domain.ErrValidation})
		return
	}
	out, err := s.githubConnections.Setup(r.Context(), u.ID, r.URL.Query().Get("state"), id)
	if err != nil {
		s.githubConnectFailed(w, r, "setup", u.ID, err)
		return
	}
	http.Redirect(w, r, out.URL, http.StatusSeeOther)
}
func (s *Server) githubConnectCallback(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	u, _ := userFrom(r.Context())
	code := r.URL.Query().Get("code")
	if code == "" {
		// GitHub sends the browser back without a code when the person
		// cancels (error=access_denied).
		githubConnectLog("github connect: step=callback reason=%s github_status=0 user=%s", domain.GitHubFailureCancelled, u.ID)
		http.Redirect(w, r, s.githubReturnURL+"?result=cancelled", http.StatusSeeOther)
		return
	}
	if _, err := s.githubConnections.Complete(r.Context(), u.ID, r.URL.Query().Get("state"), code); err != nil {
		s.githubConnectFailed(w, r, "callback", u.ID, err)
		return
	}
	http.Redirect(w, r, s.githubReturnURL+"?result=connected", http.StatusSeeOther)
}

// githubConnectLog writes the line of a failed connection step; tests replace
// it.
var githubConnectLog = log.Printf

// githubConnectFailed logs why a connection step failed, as one line with the
// reason and GitHub's status, and sends the browser back to the connections
// page with the reason, which the page says in words. The line holds the
// account's ID and nothing the request carried: no code, state, token or
// installation secret. A refusal of the App's own credentials is an operator
// alert.
func (s *Server) githubConnectFailed(w http.ResponseWriter, r *http.Request, step, userID string, err error) {
	reason, status := domain.GitHubFailureOf(err)
	prefix := "github connect:"
	if reason == domain.GitHubFailureAppAuth {
		prefix = "github connect: operator alert:"
	}
	githubConnectLog("%s step=%s reason=%s github_status=%d user=%s", prefix, step, reason, status, userID)
	http.Redirect(w, r, s.githubReturnURL+"?result=failed&reason="+url.QueryEscape(string(reason)), http.StatusSeeOther)
}
func (s *Server) githubConnectionEdit(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	var body struct {
		Generation int64                    `json:"generation"`
		Action     string                   `json:"action"`
		Binding    domain.GitHubBinding     `json:"binding"`
		Mapping    domain.GitHubTeamMapping `json:"mapping"`
	}
	if !s.decodeLimited(w, r, &body, 8192) {
		return
	}
	u, _ := userFrom(r.Context())
	err := s.githubConnections.Edit(r.Context(), u.ID, r.PathValue("namespaceID"), body.Generation, body.Action, body.Binding, body.Mapping)
	s.respond(w, map[string]bool{"saved": err == nil}, err)
}
func (s *Server) githubEnterpriseConnections(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.githubConnections.Enterprise(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}
func (s *Server) githubAppWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.githubAvailable(w) {
		return
	}
	if s.githubAppSecret == "" {
		s.respond(w, nil, domain.ErrForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		s.writeError(w, 413, "payload_too_large", "Webhook exceeds size limit")
		return
	}
	mac := hmac.New(sha256.New, []byte(s.githubAppSecret))
	mac.Write(raw)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(r.Header.Get("X-Hub-Signature-256")), []byte(want)) {
		s.writeError(w, 401, "unauthenticated", "Webhook signature mismatch")
		return
	}
	err = s.githubConnections.Receive(r.Context(), r.Header.Get("X-GitHub-Delivery"), r.Header.Get("X-GitHub-Event"), raw)
	s.respond(w, map[string]bool{"accepted": err == nil}, err)
}
