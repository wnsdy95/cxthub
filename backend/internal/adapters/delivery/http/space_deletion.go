package http

import (
	"context"
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/app"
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

// SpaceRestore lists, restores and deletes for good what was deleted.
type SpaceRestore interface {
	ListDeletions(ctx context.Context, actor string) ([]app.DeletionView, error)
	RestoreDeletion(ctx context.Context, actor, id string, names map[string]string, without []string) (app.DeletionRestored, error)
	DeleteForGood(ctx context.Context, actor, id, confirm string) error
	ReleaseDeletionHolds(ctx context.Context, actor, id string) (int, error)
}

type deletionsResponse struct {
	Deletions []app.DeletionView `json:"deletions"`
}

func (s *Server) listDeletions(w http.ResponseWriter, r *http.Request) {
	response := deletionsResponse{Deletions: []app.DeletionView{}}
	restore, ok := s.id.(SpaceRestore)
	if !ok {
		s.respond(w, response, nil)
		return
	}
	user, _ := userFrom(r.Context())
	deletions, err := restore.ListDeletions(r.Context(), user.ID)
	if err == nil {
		response.Deletions = deletions
	}
	s.respond(w, response, err)
}

// restoreRequest is the body of a restore: the new names by ID, where
// another took one, and the accounts that do not come back.
type restoreRequest struct {
	Names   map[string]string `json:"names"`
	Without []string          `json:"without"`
}

func (s *Server) restoreDeletion(w http.ResponseWriter, r *http.Request) {
	var body restoreRequest
	if !s.decode(w, r, &body) {
		return
	}
	restore, ok := s.id.(SpaceRestore)
	if !ok {
		s.respond(w, nil, domain.ErrNotFound)
		return
	}
	user, _ := userFrom(r.Context())
	restored, err := restore.RestoreDeletion(r.Context(), user.ID, r.PathValue("deletionID"), body.Names, body.Without)
	s.respond(w, restored, err)
}

// deleteForGood answers 202: it is decided, and the content follows.
func (s *Server) deleteForGood(w http.ResponseWriter, r *http.Request) {
	var body deletionRequest
	if !s.decode(w, r, &body) {
		return
	}
	restore, ok := s.id.(SpaceRestore)
	if !ok {
		s.respond(w, nil, domain.ErrNotFound)
		return
	}
	user, _ := userFrom(r.Context())
	if err := restore.DeleteForGood(r.Context(), user.ID, r.PathValue("deletionID"), body.Confirm); err != nil {
		s.respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

type holdsReleasedResponse struct {
	Released int `json:"released"`
}

func (s *Server) releaseDeletionHolds(w http.ResponseWriter, r *http.Request) {
	restore, ok := s.id.(SpaceRestore)
	if !ok {
		s.respond(w, nil, domain.ErrNotFound)
		return
	}
	user, _ := userFrom(r.Context())
	released, err := restore.ReleaseDeletionHolds(r.Context(), user.ID, r.PathValue("deletionID"))
	s.respond(w, holdsReleasedResponse{Released: released}, err)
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
