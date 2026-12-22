package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type identityGroupBackend interface {
	GetIdentityGroups(ctx context.Context, actor, enterpriseID string) (app.IdentityGroupsView, error)
	PreviewIdentityGroupMapping(ctx context.Context, actor, enterpriseID, groupID, organizationID, teamID string) (domain.IdentityGroupPreview, error)
	MapIdentityGroup(ctx context.Context, actor, enterpriseID, groupID, organizationID, teamID string) (domain.IdentityGroupMapping, error)
	PreviewIdentityGroupUnmapping(ctx context.Context, actor, enterpriseID, id string) (domain.IdentityGroupPreview, error)
	UnmapIdentityGroup(ctx context.Context, actor, enterpriseID, id string) error
	RestoreIdentityGroupChange(ctx context.Context, actor, enterpriseID, changeID string) (domain.IdentityGroupRestored, error)
	SettleIdentityGroupStay(ctx context.Context, actor, enterpriseID, organizationID, teamID, userID string, keep bool) error
}

type identityGroupTarget struct {
	OrganizationID string `json:"organization_id"`
	TeamID         string `json:"team_id"`
}

func (s *Server) registerIdentityGroupRoutes(mux *http.ServeMux) {
	groups := func(h func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, enterpriseID string)) http.HandlerFunc {
		return s.requireUser(s.rateLimit(60, time.Minute, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			b, ok := s.id.(identityGroupBackend)
			if !ok {
				s.respond(w, nil, domain.ErrSCIMUnavailable)
				return
			}
			u, _ := userFrom(r.Context())
			h(w, r, b, u.ID, r.PathValue("enterpriseID"))
		}))
	}
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/groups", groups(func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, ep string) {
		out, err := b.GetIdentityGroups(r.Context(), actor, ep)
		s.respond(w, out, err)
	}))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/groups/{groupID}/mapping-preview", groups(func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, ep string) {
		var in identityGroupTarget
		if s.decodeLimited(w, r, &in, 4<<10) {
			out, err := b.PreviewIdentityGroupMapping(r.Context(), actor, ep, r.PathValue("groupID"), in.OrganizationID, in.TeamID)
			s.respond(w, out, err)
		}
	}))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/groups/{groupID}/mappings", groups(func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, ep string) {
		var in identityGroupTarget
		if s.decodeLimited(w, r, &in, 4<<10) {
			out, err := b.MapIdentityGroup(r.Context(), actor, ep, r.PathValue("groupID"), in.OrganizationID, in.TeamID)
			s.respond(w, out, err)
		}
	}))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/group-mappings/{mappingID}/removal-preview", groups(func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, ep string) {
		out, err := b.PreviewIdentityGroupUnmapping(r.Context(), actor, ep, r.PathValue("mappingID"))
		s.respond(w, out, err)
	}))
	mux.HandleFunc("DELETE /api/v1/enterprises/{enterpriseID}/group-mappings/{mappingID}", groups(func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, ep string) {
		err := b.UnmapIdentityGroup(r.Context(), actor, ep, r.PathValue("mappingID"))
		s.respond(w, map[string]string{"status": "removed"}, err)
	}))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/group-changes/{changeID}/restore", groups(func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, ep string) {
		out, err := b.RestoreIdentityGroupChange(r.Context(), actor, ep, r.PathValue("changeID"))
		s.respond(w, out, err)
	}))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/group-stays", groups(func(w http.ResponseWriter, r *http.Request, b identityGroupBackend, actor, ep string) {
		var in struct {
			identityGroupTarget
			UserID string `json:"user_id"`
			Action string `json:"action"`
		}
		if !s.decodeLimited(w, r, &in, 4<<10) {
			return
		}
		if in.Action != "keep" && in.Action != "remove" {
			s.respond(w, nil, domain.ErrValidation)
			return
		}
		err := b.SettleIdentityGroupStay(r.Context(), actor, ep, in.OrganizationID, in.TeamID, in.UserID, in.Action == "keep")
		s.respond(w, map[string]string{"status": in.Action}, err)
	}))
}
