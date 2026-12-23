package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type EnterpriseIdentity interface {
	CreateEnterprise(context.Context, domain.User, string, string) (domain.Enterprise, error)
	ListEnterprises(context.Context, string) ([]domain.Enterprise, error)
	GetEnterprise(context.Context, string, string) (domain.Enterprise, error)
	UpdateEnterprise(context.Context, string, string, app.EnterprisePatch) (domain.Enterprise, error)
	ListEnterpriseMembers(context.Context, string, string) ([]domain.EnterpriseMembership, error)
	UpdateEnterpriseMember(context.Context, string, string, string, domain.EnterpriseRole) error
	RemoveEnterpriseMember(context.Context, string, string, string) error
	ListEnterpriseOrganizations(context.Context, string, string) ([]domain.Organization, error)
	RequestOrganizationJoin(ctx context.Context, actor, enterpriseID, organizationSlug string) (app.EnterpriseJoinView, error)
	RequestEnterpriseJoin(ctx context.Context, actor, organizationID, enterpriseSlug string) (app.EnterpriseJoinView, error)
	AcceptEnterpriseJoin(ctx context.Context, actor, id string) (app.EnterpriseJoinView, error)
	DeclineEnterpriseJoin(ctx context.Context, actor, id string) (app.EnterpriseJoinView, error)
	CancelEnterpriseJoin(ctx context.Context, actor, id string) (app.EnterpriseJoinView, error)
	ListEnterpriseJoins(ctx context.Context, actor string) (app.EnterpriseJoins, error)
	EnterpriseOrganizationUsage(ctx context.Context, actor, enterpriseID string) ([]domain.EnterpriseOrganizationUsage, error)
	ListEnterpriseAssignments(ctx context.Context, actor, enterpriseID string) ([]domain.EnterpriseAssignment, error)
	AssignEnterpriseMember(ctx context.Context, actor, enterpriseID, organizationID, target string, assign bool) error
	JoinEnterpriseOrganization(ctx context.Context, actor, enterpriseID, organizationID string, role domain.OrganizationRole) error
	LinkEnterpriseOrganization(context.Context, string, string, string, bool) error
	RemoveEnterpriseOrganization(ctx context.Context, actor, enterpriseID, organizationID string) (int, error)
	ListEnterpriseAudit(context.Context, string, string) ([]domain.EnterpriseAuditEvent, error)
	EnterpriseAuditPage(ctx context.Context, actor, enterpriseID, cursor string, limit int) (domain.EnterpriseAuditPage, error)
	EffectiveOrganizationPolicy(context.Context, string, string) (domain.OrganizationPolicy, error)
}

// enterpriseJoinRequests is how many join requests one account sends in an
// hour.
const enterpriseJoinRequests = 20

func (s *Server) registerEnterpriseRoutes(mux *http.ServeMux) {
	s.registerEnterpriseDomainRoutes(mux)
	s.registerFederationRoutes(mux)
	s.registerAuditSinkRoutes(mux)
	s.registerIPPolicyRoutes(mux)
	s.registerSCIMRoutes(mux)
	s.registerIdentityGroupRoutes(mux)
	s.registerGitHubTeamRoutes(mux)
	s.registerRetentionRoutes(mux)
	mux.HandleFunc("GET /api/v1/enterprises", s.requireUser(s.listEnterprises))
	mux.HandleFunc("POST /api/v1/enterprises", s.requireUser(s.createEnterprise))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}", s.requireUser(s.getEnterprise))
	mux.HandleFunc("PATCH /api/v1/enterprises/{enterpriseID}", s.requireUser(s.patchEnterprise))
	mux.HandleFunc("DELETE /api/v1/enterprises/{enterpriseID}", s.requireUser(s.deleteEnterprise))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/members", s.requireUser(s.listEnterpriseMembers))
	mux.HandleFunc("PUT /api/v1/enterprises/{enterpriseID}/members/{userID}", s.requireUser(s.putEnterpriseMember))
	mux.HandleFunc("DELETE /api/v1/enterprises/{enterpriseID}/members/{userID}", s.requireUser(s.deleteEnterpriseMember))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/organizations", s.requireUser(s.listEnterpriseOrganizations))
	mux.HandleFunc("PUT /api/v1/enterprises/{enterpriseID}/organizations/{organizationID}", s.requireUser(s.putEnterpriseOrganization))
	mux.HandleFunc("DELETE /api/v1/enterprises/{enterpriseID}/organizations/{organizationID}", s.requireUser(s.deleteEnterpriseOrganization))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/audit", s.requireUser(s.listEnterpriseAudit))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/audit/page", s.requireUser(s.enterpriseAuditPage))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/audit/export", s.requireUser(s.exportEnterpriseAudit))
	// An organization joins by request and acceptance; an owner or admin of the
	// enterprise removes one (DELETE above), assigns its members to its
	// organizations, and reads each organization's usage.
	// One account sends at most enterpriseJoinRequests requests an hour, from
	// either side: an organization's owners answer each one.
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/join-requests", s.requireUser(s.signedInRateLimit("enterprise-joins.request", enterpriseJoinRequests, time.Hour, s.requestOrganizationJoin)))
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/join-requests", s.requireUser(s.signedInRateLimit("enterprise-joins.request", enterpriseJoinRequests, time.Hour, s.requestEnterpriseJoin)))
	mux.HandleFunc("GET /api/v1/me/enterprise-join-requests", s.requireUser(s.listEnterpriseJoins))
	mux.HandleFunc("POST /api/v1/enterprise-join-requests/{requestID}/accept", s.requireUser(s.answerEnterpriseJoin("accept")))
	mux.HandleFunc("POST /api/v1/enterprise-join-requests/{requestID}/decline", s.requireUser(s.answerEnterpriseJoin("decline")))
	mux.HandleFunc("POST /api/v1/enterprise-join-requests/{requestID}/cancel", s.requireUser(s.answerEnterpriseJoin("cancel")))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/organization-usage", s.requireUser(s.enterpriseOrganizationUsage))
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/assignments", s.requireUser(s.listEnterpriseAssignments))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/organizations/{organizationID}/join", s.requireUser(s.joinEnterpriseOrganization))
	mux.HandleFunc("PUT /api/v1/enterprises/{enterpriseID}/organizations/{organizationID}/members/{userID}", s.requireUser(s.assignEnterpriseMember(true)))
	mux.HandleFunc("DELETE /api/v1/enterprises/{enterpriseID}/organizations/{organizationID}/members/{userID}", s.requireUser(s.assignEnterpriseMember(false)))
	mux.HandleFunc("GET /api/v1/organizations/{organizationID}/effective-policy", s.requireUser(s.effectiveOrganizationPolicy))
}
func (s *Server) listEnterprises(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListEnterprises(r.Context(), u.ID)
	s.respond(w, out, err)
}
func (s *Server) createEnterprise(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.id.CreateEnterprise(r.Context(), u, body.Name, body.Slug)
	s.respond(w, out, err)
}
func (s *Server) getEnterprise(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.GetEnterprise(r.Context(), u.ID, r.PathValue("enterpriseID"))
	if err != nil {
		s.respond(w, enterpriseView{}, err)
		return
	}
	s.respond(w, s.enterpriseView(r.Context(), u.ID, out), nil)
}
func (s *Server) patchEnterprise(w http.ResponseWriter, r *http.Request) {
	var body app.EnterprisePatch
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.id.UpdateEnterprise(r.Context(), u.ID, r.PathValue("enterpriseID"), body)
	s.respond(w, out, err)
}
func (s *Server) listEnterpriseMembers(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListEnterpriseMembers(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}
func (s *Server) putEnterpriseMember(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Role domain.EnterpriseRole `json:"role"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	err := s.id.UpdateEnterpriseMember(r.Context(), u.ID, r.PathValue("enterpriseID"), r.PathValue("userID"), body.Role)
	s.respond(w, map[string]string{"status": "updated"}, err)
}
func (s *Server) deleteEnterpriseMember(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	err := s.id.RemoveEnterpriseMember(r.Context(), u.ID, r.PathValue("enterpriseID"), r.PathValue("userID"))
	s.respond(w, map[string]string{"status": "removed"}, err)
}
func (s *Server) listEnterpriseOrganizations(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListEnterpriseOrganizations(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}
func (s *Server) putEnterpriseOrganization(w http.ResponseWriter, r *http.Request) {
	if !isJSONBody(r) {
		s.respond(w, nil, domain.ErrValidation)
		return
	}
	u, _ := userFrom(r.Context())
	err := s.id.LinkEnterpriseOrganization(r.Context(), u.ID, r.PathValue("enterpriseID"), r.PathValue("organizationID"), true)
	s.respond(w, map[string]string{"status": "linked"}, err)
}
func (s *Server) deleteEnterpriseOrganization(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	kept, err := s.id.RemoveEnterpriseOrganization(r.Context(), u.ID, r.PathValue("enterpriseID"), r.PathValue("organizationID"))
	s.respond(w, map[string]any{"status": "removed", "group_people_kept": kept}, err)
}
func (s *Server) listEnterpriseAudit(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListEnterpriseAudit(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}
func (s *Server) effectiveOrganizationPolicy(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.EffectiveOrganizationPolicy(r.Context(), u.ID, r.PathValue("organizationID"))
	s.respond(w, out, err)
}

func (s *Server) requestOrganizationJoin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Organization string `json:"organization"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.id.RequestOrganizationJoin(r.Context(), u.ID, r.PathValue("enterpriseID"), body.Organization)
	s.respond(w, out, err)
}

func (s *Server) requestEnterpriseJoin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enterprise string `json:"enterprise"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := s.id.RequestEnterpriseJoin(r.Context(), u.ID, r.PathValue("organizationID"), body.Enterprise)
	s.respond(w, out, err)
}

func (s *Server) listEnterpriseJoins(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListEnterpriseJoins(r.Context(), u.ID)
	s.respond(w, out, err)
}

func (s *Server) answerEnterpriseJoin(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := userFrom(r.Context())
		var out app.EnterpriseJoinView
		var err error
		switch action {
		case "accept":
			out, err = s.id.AcceptEnterpriseJoin(r.Context(), u.ID, r.PathValue("requestID"))
		case "decline":
			out, err = s.id.DeclineEnterpriseJoin(r.Context(), u.ID, r.PathValue("requestID"))
		default:
			out, err = s.id.CancelEnterpriseJoin(r.Context(), u.ID, r.PathValue("requestID"))
		}
		s.respond(w, out, err)
	}
}

func (s *Server) enterpriseOrganizationUsage(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.EnterpriseOrganizationUsage(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}

func (s *Server) listEnterpriseAssignments(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	out, err := s.id.ListEnterpriseAssignments(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}

func (s *Server) assignEnterpriseMember(assign bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := userFrom(r.Context())
		err := s.id.AssignEnterpriseMember(r.Context(), u.ID, r.PathValue("enterpriseID"), r.PathValue("organizationID"), r.PathValue("userID"), assign)
		status := "assigned"
		if !assign {
			status = "unassigned"
		}
		s.respond(w, map[string]string{"status": status}, err)
	}
}

func (s *Server) joinEnterpriseOrganization(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Role string `json:"role"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	u, _ := userFrom(r.Context())
	err := s.id.JoinEnterpriseOrganization(r.Context(), u.ID, r.PathValue("enterpriseID"), r.PathValue("organizationID"), domain.OrganizationRole(body.Role))
	s.respond(w, map[string]string{"status": "joined"}, err)
}
