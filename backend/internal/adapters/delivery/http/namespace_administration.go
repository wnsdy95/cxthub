package http

import (
	"context"
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type NamespaceAdministration interface {
	RenameCollaborationSpace(context.Context, string, string, string, string, string) (string, error)
	RequestRepositoryTransfer(context.Context, string, string, string, string, string) (app.RepositoryTransferView, error)
	ListRepositoryTransfers(context.Context, string) (app.RepositoryTransfers, error)
	RepositoryTransferRequest(context.Context, string, string) (*app.RepositoryTransferView, error)
	RepositoryStorageBytes(context.Context, string, string) (*int64, error)
	AcceptRepositoryTransfer(context.Context, string, string) (domain.Repository, error)
	DeclineRepositoryTransfer(context.Context, string, string) (app.RepositoryTransferView, error)
	CancelRepositoryTransfer(context.Context, string, string) (app.RepositoryTransferView, error)
}

func (s *Server) registerNamespaceAdministration(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/rename", s.requireUser(s.renameCollaborationSpace))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/rename", s.requireUser(s.renameCollaborationSpace))
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/transfer-requests", s.repositoryUser(s.requestRepositoryTransfer))
	mux.HandleFunc("GET /api/v1/repositories/{repositoryID}/transfer-request", s.repositoryUser(s.repositoryTransferRequest))
	mux.HandleFunc("GET /api/v1/me/repository-transfers", s.requireUser(s.listRepositoryTransfers))
	mux.HandleFunc("POST /api/v1/repository-transfers/{transferID}/accept", s.requireUser(s.acceptRepositoryTransfer))
	mux.HandleFunc("POST /api/v1/repository-transfers/{transferID}/decline", s.requireUser(s.declineRepositoryTransfer))
	mux.HandleFunc("POST /api/v1/repository-transfers/{transferID}/cancel", s.requireUser(s.cancelRepositoryTransfer))
}
func (s *Server) renameCollaborationSpace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Expected string `json:"expected_slug"`
		Slug     string `json:"slug"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	kind, id := invitationScope(r)
	path, err := s.id.RenameCollaborationSpace(r.Context(), u.ID, kind, id, body.Expected, body.Slug)
	s.respond(w, map[string]string{"path": path}, err)
}
func (s *Server) requestRepositoryTransfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ExpectedNamespace string `json:"expected_namespace_id"`
		ExpectedSlug      string `json:"expected_slug"`
		Destination       string `json:"destination"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.id.RequestRepositoryTransfer(r.Context(), u.ID, r.PathValue("repositoryID"), body.ExpectedNamespace, body.ExpectedSlug, body.Destination)
	s.respond(w, out, err)
}
func (s *Server) repositoryTransferRequest(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.RepositoryTransferRequest(r.Context(), u.ID, r.PathValue("repositoryID"))
	if err != nil {
		s.respond(w, nil, err)
		return
	}
	// What the repository holds, so that the creator side is warned before
	// asking what a transfer moves.
	bytes, err := s.id.RepositoryStorageBytes(r.Context(), u.ID, r.PathValue("repositoryID"))
	s.respond(w, struct {
		Request         *app.RepositoryTransferView `json:"request"`
		RepositoryBytes *int64                      `json:"repository_bytes,omitempty"`
	}{out, bytes}, err)
}
func (s *Server) listRepositoryTransfers(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListRepositoryTransfers(r.Context(), u.ID)
	s.respond(w, out, err)
}
func (s *Server) acceptRepositoryTransfer(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.AcceptRepositoryTransfer(r.Context(), u.ID, r.PathValue("transferID"))
	s.respond(w, out, err)
}
func (s *Server) declineRepositoryTransfer(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.DeclineRepositoryTransfer(r.Context(), u.ID, r.PathValue("transferID"))
	s.respond(w, out, err)
}
func (s *Server) cancelRepositoryTransfer(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.CancelRepositoryTransfer(r.Context(), u.ID, r.PathValue("transferID"))
	s.respond(w, out, err)
}
