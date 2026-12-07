package http

import (
	"context"
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// SpaceDeletion deletes repositories, organizations and enterprises, and
// says who may. A backend without it deletes nothing and offers no delete
// button (can_delete false).
type SpaceDeletion interface {
	CanDeleteRepository(ctx context.Context, repositoryID, actor string) bool
	CanDeleteOrganization(ctx context.Context, organizationID, actor string) bool
	CanDeleteEnterprise(ctx context.Context, enterpriseID, actor string) bool
	DeleteRepository(ctx context.Context, actor, repositoryID, confirm string) error
	DeleteOrganization(ctx context.Context, actor, organizationID, confirm string) error
	DeleteEnterprise(ctx context.Context, actor, enterpriseID, confirm string) error
}

func (s *Server) spaceDeletion() (SpaceDeletion, bool) {
	deletion, ok := s.id.(SpaceDeletion)
	return deletion, ok
}

// deletionRequest is the body of a deletion: the name typed to confirm it.
type deletionRequest struct {
	Confirm string `json:"confirm"`
}

// deleteSpace answers a deletion: 204 once it is done, the error otherwise.
func (s *Server) deleteSpace(w http.ResponseWriter, r *http.Request, run func(SpaceDeletion, string, string) error) {
	var body deletionRequest
	if !s.decode(w, r, &body) {
		return
	}
	deletion, ok := s.spaceDeletion()
	if !ok {
		s.respond(w, nil, domain.ErrForbidden)
		return
	}
	user, _ := userFrom(r.Context())
	if err := run(deletion, user.ID, body.Confirm); err != nil {
		s.respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteRepository(w http.ResponseWriter, r *http.Request) {
	s.deleteSpace(w, r, func(deletion SpaceDeletion, actor, confirm string) error {
		return deletion.DeleteRepository(r.Context(), actor, r.PathValue("repositoryID"), confirm)
	})
}

func (s *Server) deleteOrganization(w http.ResponseWriter, r *http.Request) {
	s.deleteSpace(w, r, func(deletion SpaceDeletion, actor, confirm string) error {
		return deletion.DeleteOrganization(r.Context(), actor, r.PathValue("organizationID"), confirm)
	})
}

func (s *Server) deleteEnterprise(w http.ResponseWriter, r *http.Request) {
	s.deleteSpace(w, r, func(deletion SpaceDeletion, actor, confirm string) error {
		return deletion.DeleteEnterprise(r.Context(), actor, r.PathValue("enterpriseID"), confirm)
	})
}

func (s *Server) canDeleteRepository(ctx context.Context, repositoryID, actor string) bool {
	deletion, ok := s.spaceDeletion()
	return ok && deletion.CanDeleteRepository(ctx, repositoryID, actor)
}

// organizationView is an organization as its settings page reads it.
type organizationView struct {
	domain.Organization
	CanDelete bool `json:"can_delete"`
}

// enterpriseView is an enterprise as its settings page reads it.
type enterpriseView struct {
	domain.Enterprise
	CanDelete bool `json:"can_delete"`
}

func (s *Server) organizationView(ctx context.Context, actor string, organization domain.Organization) organizationView {
	deletion, ok := s.spaceDeletion()
	return organizationView{Organization: organization, CanDelete: ok && deletion.CanDeleteOrganization(ctx, organization.ID, actor)}
}

func (s *Server) enterpriseView(ctx context.Context, actor string, enterprise domain.Enterprise) enterpriseView {
	deletion, ok := s.spaceDeletion()
	return enterpriseView{Enterprise: enterprise, CanDelete: ok && deletion.CanDeleteEnterprise(ctx, enterprise.ID, actor)}
}
