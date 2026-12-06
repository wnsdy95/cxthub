package http

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

func (s *Server) withCorrelation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := domain.NewID("req_")
		w.Header().Set("X-Request-ID", id)
		named := &requestWriter{ResponseWriter: w, method: r.Method, path: r.URL.Path}
		next.ServeHTTP(named, r.WithContext(inbound.WithCorrelation(r.Context(), id)))
	})
}

// auditPageLimit is a page's size: the limit query parameter, 100 without one.
// The service checks its range.
func auditPageLimit(r *http.Request) (int, error) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 100, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil {
		return 0, domain.ErrValidation
	}
	return limit, nil
}
func (s *Server) auditPage(r *http.Request) (domain.OrganizationAuditPage, error) {
	user, _ := userFrom(r.Context())
	limit, err := auditPageLimit(r)
	if err != nil {
		return domain.OrganizationAuditPage{}, err
	}
	return s.id.OrganizationAuditPage(r.Context(), user.ID, r.PathValue("organizationID"), r.URL.Query().Get("cursor"), limit)
}
func (s *Server) organizationAuditPage(w http.ResponseWriter, r *http.Request) {
	p, err := s.auditPage(r)
	s.respond(w, p, err)
}

// Export is paginated with the same cursor and authorization contract as the UI.
func (s *Server) exportOrganizationAudit(w http.ResponseWriter, r *http.Request) {
	p, err := s.auditPage(r)
	if err != nil {
		s.respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="organization-audit.jsonl"`)
	w.Header().Set("X-Next-Cursor", p.NextCursor)
	enc := json.NewEncoder(w)
	for _, e := range p.Events {
		if err = enc.Encode(e); err != nil {
			return
		}
	}
}

func (s *Server) readEnterpriseAuditPage(r *http.Request) (domain.EnterpriseAuditPage, error) {
	user, _ := userFrom(r.Context())
	limit, err := auditPageLimit(r)
	if err != nil {
		return domain.EnterpriseAuditPage{}, err
	}
	return s.id.EnterpriseAuditPage(r.Context(), user.ID, r.PathValue("enterpriseID"), r.URL.Query().Get("cursor"), limit)
}
func (s *Server) enterpriseAuditPage(w http.ResponseWriter, r *http.Request) {
	p, err := s.readEnterpriseAuditPage(r)
	s.respond(w, p, err)
}

// exportEnterpriseAudit writes one page of the enterprise's audit log as JSON
// lines, for a security tool to collect: follow X-Next-Cursor (empty on the
// oldest page) for the next older page.
func (s *Server) exportEnterpriseAudit(w http.ResponseWriter, r *http.Request) {
	p, err := s.readEnterpriseAuditPage(r)
	if err != nil {
		s.respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="enterprise-audit.jsonl"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Next-Cursor", p.NextCursor)
	enc := json.NewEncoder(w)
	for _, e := range p.Events {
		if err = enc.Encode(e); err != nil {
			return
		}
	}
}
