package http

import (
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// A report names at most CollectorPushLimit pushes of about a hundred bytes.
const collectorReportBodyLimit = 256 << 10

func (s *Server) collectorReports(w http.ResponseWriter) (inbound.CollectorReports, bool) {
	service, ok := s.b.(inbound.CollectorReports)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "collectors_unavailable", "collector service unavailable")
	}
	return service, ok
}

func (s *Server) putCollector(w http.ResponseWriter, r *http.Request) {
	var report struct {
		Machine    string                        `json:"machine"`
		Version    string                        `json:"cxt_version"`
		RunError   string                        `json:"run_error"`
		Cloud      *domain.CollectorCloudSession `json:"cloud_session"`
		ShortLived bool                          `json:"short_lived"`
		Pushes     *[]domain.CollectorPush       `json:"pushes"`
	}
	if !s.decodeSingleJSON(w, r, collectorReportBodyLimit, &report) {
		return
	}
	if report.Pushes == nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", "pushes is required")
		return
	}
	service, ok := s.collectorReports(w)
	if !ok {
		return
	}
	err := service.ReportCollector(r.Context(), s.repoID(r), domain.CollectorReport{Machine: report.Machine, Version: report.Version, RunError: report.RunError,
		Cloud: report.Cloud, ShortLived: report.ShortLived, Pushes: *report.Pushes})
	s.respond(w, struct {
		Heard bool `json:"heard"`
	}{true}, err)
}

func (s *Server) getPushOrigins(w http.ResponseWriter, r *http.Request) {
	service, ok := s.collectorReports(w)
	if !ok {
		return
	}
	view, err := service.PushOrigins(r.Context(), s.repoID(r))
	s.respond(w, view, err)
}

func (s *Server) putPushOriginWait(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Days *int `json:"wait_days"`
	}
	if !s.decodeSingleJSON(w, r, 1<<10, &body) {
		return
	}
	if body.Days == nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", "wait_days is required")
		return
	}
	service, ok := s.collectorReports(w)
	if !ok {
		return
	}
	days, err := service.SetPushOriginWait(r.Context(), s.repoID(r), *body.Days)
	s.respond(w, struct {
		Days int `json:"wait_days"`
	}{days}, err)
}

func (s *Server) stopWaitingForCollector(w http.ResponseWriter, r *http.Request) {
	service, ok := s.collectorReports(w)
	if !ok {
		return
	}
	err := service.StopWaitingForCollector(r.Context(), s.repoID(r), r.PathValue("collectorID"))
	s.respond(w, struct {
		Stopped bool `json:"stopped"`
	}{true}, err)
}

func (s *Server) nameCollector(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name *string `json:"name"`
	}
	if !s.decodeSingleJSON(w, r, 1<<10, &body) {
		return
	}
	if body.Name == nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	service, ok := s.collectorReports(w)
	if !ok {
		return
	}
	err := service.NameCollector(r.Context(), s.repoID(r), r.PathValue("collectorID"), *body.Name)
	s.respond(w, struct {
		Name string `json:"name"`
	}{*body.Name}, err)
}
