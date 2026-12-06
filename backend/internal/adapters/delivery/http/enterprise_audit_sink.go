package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type auditSinkBackend interface {
	GetAuditSinkView(ctx context.Context, actor, enterpriseID string) (domain.AuditSinkView, error)
	ConfigureAuditSink(ctx context.Context, actor, enterpriseID string, in app.AuditSinkInput) (domain.AuditSinkView, error)
	RemoveAuditSink(ctx context.Context, actor, enterpriseID, revision string) error
	TestAuditSink(ctx context.Context, actor, enterpriseID string) (app.AuditSinkTest, error)
}

// An enterprise's audit sink: its owners name an HTTPS endpoint the
// enterprise's audit events are delivered to. Answers are not cached; the
// signing key appears in the answer that generated it only.
func (s *Server) registerAuditSinkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/audit-sink", s.requireUser(s.auditSinkView))
	mux.HandleFunc("PUT /api/v1/enterprises/{enterpriseID}/audit-sink", s.requireUser(s.rateLimit(10, time.Minute, s.auditSinkConfigure)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/audit-sink/remove", s.requireUser(s.rateLimit(10, time.Minute, s.auditSinkRemove)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/audit-sink/test", s.requireUser(s.rateLimit(10, time.Minute, s.auditSinkTest)))
}

func (s *Server) auditSinkBackend(w http.ResponseWriter) auditSinkBackend {
	w.Header().Set("Cache-Control", "no-store")
	b, ok := s.id.(auditSinkBackend)
	if !ok {
		s.respond(w, nil, domain.ErrAuditSinkUnavailable)
		return nil
	}
	return b
}

func (s *Server) auditSinkView(w http.ResponseWriter, r *http.Request) {
	b := s.auditSinkBackend(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.GetAuditSinkView(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}

func (s *Server) auditSinkConfigure(w http.ResponseWriter, r *http.Request) {
	b := s.auditSinkBackend(w)
	if b == nil {
		return
	}
	var in app.AuditSinkInput
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.ConfigureAuditSink(r.Context(), u.ID, r.PathValue("enterpriseID"), in)
	s.respond(w, out, err)
}

func (s *Server) auditSinkRemove(w http.ResponseWriter, r *http.Request) {
	b := s.auditSinkBackend(w)
	if b == nil {
		return
	}
	var in struct {
		Revision string `json:"revision"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	err := b.RemoveAuditSink(r.Context(), u.ID, r.PathValue("enterpriseID"), in.Revision)
	s.respond(w, map[string]string{"status": "removed"}, err)
}

func (s *Server) auditSinkTest(w http.ResponseWriter, r *http.Request) {
	b := s.auditSinkBackend(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.TestAuditSink(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}
