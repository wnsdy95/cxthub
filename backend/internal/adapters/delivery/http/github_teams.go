package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type githubTeamBackend interface {
	PreviewGitHubTeamMapping(ctx context.Context, actor, enterpriseID, organizationID string, githubTeam int64, teamID string) (domain.IdentityGroupPreview, error)
	MapGitHubTeam(ctx context.Context, actor, enterpriseID, organizationID string, githubTeam int64, teamID string) (domain.IdentityGroupMapping, error)
}

type organizationLeaveBackend interface {
	LeaveOrganization(ctx context.Context, actor, organizationID string) error
	ReturnToOrganization(ctx context.Context, actor, organizationID string) error
	LeftOrganizations(ctx context.Context, actor string) ([]domain.LeftOrganization, error)
}

// registerGitHubTeamRoutes serves the GitHub teams an owner maps to an
// organization, and leaving an organization by oneself.
func (s *Server) registerGitHubTeamRoutes(mux *http.ServeMux) {
	teams := func(h func(ctx context.Context, b githubTeamBackend, actor, enterpriseID, organizationID string, githubTeam int64, teamID string) (any, error)) http.HandlerFunc {
		return s.requireUser(s.rateLimit(60, time.Minute, func(w http.ResponseWriter, r *http.Request) {
			if !s.githubAvailable(w) {
				return
			}
			b, ok := s.githubConnections.(githubTeamBackend)
			if !ok {
				s.respond(w, nil, domain.ErrSCIMUnavailable)
				return
			}
			var in struct {
				identityGroupTarget
				GitHubTeamID int64 `json:"github_team_id"`
			}
			if !s.decodeLimited(w, r, &in, 4<<10) {
				return
			}
			u, _ := userFrom(r.Context())
			out, err := h(r.Context(), b, u.ID, r.PathValue("enterpriseID"), in.OrganizationID, in.GitHubTeamID, in.TeamID)
			s.respond(w, out, err)
		}))
	}
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/github-teams/mapping-preview", teams(func(ctx context.Context, b githubTeamBackend, actor, ep, org string, team int64, into string) (any, error) {
		return b.PreviewGitHubTeamMapping(ctx, actor, ep, org, team, into)
	}))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/github-teams/mappings", teams(func(ctx context.Context, b githubTeamBackend, actor, ep, org string, team int64, into string) (any, error) {
		return b.MapGitHubTeam(ctx, actor, ep, org, team, into)
	}))
	mux.HandleFunc("GET /api/v1/organizations/left", s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		b, ok := s.id.(organizationLeaveBackend)
		if !ok {
			s.respond(w, []domain.LeftOrganization{}, nil)
			return
		}
		u, _ := userFrom(r.Context())
		out, err := b.LeftOrganizations(r.Context(), u.ID)
		s.respond(w, out, err)
	}))
	own := func(status string, h func(b organizationLeaveBackend, ctx context.Context, actor, organizationID string) error) http.HandlerFunc {
		return s.requireUser(s.rateLimit(60, time.Minute, func(w http.ResponseWriter, r *http.Request) {
			b, ok := s.id.(organizationLeaveBackend)
			if !ok {
				s.respond(w, nil, domain.ErrNotFound)
				return
			}
			u, _ := userFrom(r.Context())
			s.respond(w, map[string]string{"status": status}, h(b, r.Context(), u.ID, r.PathValue("organizationID")))
		}))
	}
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/leave", own("left", organizationLeaveBackend.LeaveOrganization))
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/return", own("returned", organizationLeaveBackend.ReturnToOrganization))
}
