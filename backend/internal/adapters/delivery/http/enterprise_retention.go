package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type retentionBackend interface {
	GetRetentionView(ctx context.Context, actor, enterpriseID string) (domain.RetentionView, error)
	PreviewRetention(ctx context.Context, actor, enterpriseID string, days int) (domain.RetentionPreview, error)
	SaveRetention(ctx context.Context, actor, enterpriseID string, in domain.RetentionInput) (domain.RetentionView, error)
	RemoveRetention(ctx context.Context, actor, enterpriseID, revision string) error
	SetLegalHold(ctx context.Context, actor, enterpriseID, repositoryID string, held bool) (domain.RetentionView, error)
}

// An enterprise's retention period for session content, and the legal holds
// on its repositories. Owners and admins read them; owners change them.
// Answers are not cached.
func (s *Server) registerRetentionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/retention", s.requireUser(s.retentionView))
	mux.HandleFunc("PUT /api/v1/enterprises/{enterpriseID}/retention", s.requireUser(s.rateLimit(10, time.Minute, s.retentionSave)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/retention/preview", s.requireUser(s.rateLimit(30, time.Minute, s.retentionPreview)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/retention/remove", s.requireUser(s.rateLimit(10, time.Minute, s.retentionRemove)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/retention/holds", s.requireUser(s.rateLimit(30, time.Minute, s.retentionHold)))
}

func (s *Server) retentionBackend(w http.ResponseWriter) retentionBackend {
	w.Header().Set("Cache-Control", "no-store")
	b, ok := s.id.(retentionBackend)
	if !ok {
		s.respond(w, nil, domain.ErrRetentionUnavailable)
		return nil
	}
	return b
}

func (s *Server) retentionView(w http.ResponseWriter, r *http.Request) {
	b := s.retentionBackend(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.GetRetentionView(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}

func (s *Server) retentionPreview(w http.ResponseWriter, r *http.Request) {
	b := s.retentionBackend(w)
	if b == nil {
		return
	}
	var in struct {
		Days int `json:"days"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.PreviewRetention(r.Context(), u.ID, r.PathValue("enterpriseID"), in.Days)
	s.respond(w, out, err)
}

func (s *Server) retentionSave(w http.ResponseWriter, r *http.Request) {
	b := s.retentionBackend(w)
	if b == nil {
		return
	}
	var in domain.RetentionInput
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.SaveRetention(r.Context(), u.ID, r.PathValue("enterpriseID"), in)
	s.respond(w, out, err)
}

func (s *Server) retentionRemove(w http.ResponseWriter, r *http.Request) {
	b := s.retentionBackend(w)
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
	err := b.RemoveRetention(r.Context(), u.ID, r.PathValue("enterpriseID"), in.Revision)
	s.respond(w, map[string]string{"status": "removed"}, err)
}

func (s *Server) retentionHold(w http.ResponseWriter, r *http.Request) {
	b := s.retentionBackend(w)
	if b == nil {
		return
	}
	var in struct {
		RepositoryID string `json:"repository_id"`
		Held         bool   `json:"held"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.SetLegalHold(r.Context(), u.ID, r.PathValue("enterpriseID"), in.RepositoryID, in.Held)
	s.respond(w, out, err)
}
