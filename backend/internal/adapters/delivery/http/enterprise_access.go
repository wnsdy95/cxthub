package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type enterpriseAccessBackend interface {
	GetEnterpriseAccessPolicy(context.Context, string, string, string) (app.EnterpriseAccessPolicyView, error)
	UpdateEnterpriseAccessPolicy(context.Context, string, string, string, app.EnterpriseAccessPolicyInput) (app.EnterpriseAccessPolicyView, error)
}

// The enforced identity policy (Require SSO, Require MFA) of an Enterprise.
// Owners and admins read it; owners change it with the exact credential the
// request carries, which must pass the policy being saved.
func (s *Server) registerEnterpriseAccessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/access-policy", s.requireUser(s.enterpriseAccessPolicy))
	mux.HandleFunc("PUT /api/v1/enterprises/{enterpriseID}/access-policy", s.requireUser(s.rateLimit(10, time.Minute, s.updateEnterpriseAccessPolicy)))
}

func (s *Server) enterpriseAccessBackend(w http.ResponseWriter) enterpriseAccessBackend {
	w.Header().Set("Cache-Control", "no-store")
	b, ok := s.id.(enterpriseAccessBackend)
	if !ok {
		s.respond(w, nil, domain.ErrFederationUnavailable)
		return nil
	}
	return b
}

func (s *Server) enterpriseAccessPolicy(w http.ResponseWriter, r *http.Request) {
	b := s.enterpriseAccessBackend(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.GetEnterpriseAccessPolicy(r.Context(), u.ID, r.PathValue("enterpriseID"), s.requestToken(r))
	s.respond(w, out, err)
}

func (s *Server) updateEnterpriseAccessPolicy(w http.ResponseWriter, r *http.Request) {
	b := s.enterpriseAccessBackend(w)
	if b == nil {
		return
	}
	var in app.EnterpriseAccessPolicyInput
	if !s.decode(w, r, &in) {
		return
	}
	if len(in.Revision) > 128 || len(in.AcceptedAMR) > domain.MaxAcceptedMFAValues || len(in.AcceptedACR) > domain.MaxAcceptedMFAValues {
		s.respond(w, nil, domain.ErrValidation)
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.UpdateEnterpriseAccessPolicy(r.Context(), u.ID, r.PathValue("enterpriseID"), s.requestToken(r), in)
	s.respond(w, out, err)
}
