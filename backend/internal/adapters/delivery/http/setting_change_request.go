package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// SettingChangeRequests lets a member who may not change a setting ask the
// people who may, by e-mail.
type SettingChangeRequests interface {
	RequestSettingChange(context.Context, domain.User, app.SettingChangeRequestInput) (domain.SettingChangeRequest, error)
	SettingChangeRequestView(context.Context, string, string) (app.SettingChangeRequestView, error)
}

// A person may send this many requests an hour, across every target. What a
// target accepts an hour is counted by the service, from the requests it
// accepted, so that refused requests never use it up.
const settingChangeRequestsPerPerson = 10

func (s *Server) registerSettingChangeRequests(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/setting-requests", s.repositoryUser(s.requestSettingChange("repository", "repositoryID")))
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/setting-requests", s.requireUser(s.requestSettingChange("organization", "organizationID")))
	mux.HandleFunc("GET /api/v1/setting-requests/{requestID}", s.requireUser(s.settingChangeRequest))
}

// settingChangeRequestResponse is what the requester is told: never who was
// asked, nor their addresses.
type settingChangeRequestResponse struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	TargetID  string    `json:"target_id"`
	Setting   string    `json:"setting"`
	Value     string    `json:"value"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Server) requestSettingChange(kind, idParameter string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Setting string `json:"setting"`
			Value   string `json:"value"`
			Message string `json:"message"`
		}
		if !s.decode(w, r, &body) {
			return
		}
		u, _ := userFrom(r.Context())
		target := r.PathValue(idParameter)
		if !s.writeAllowance(w, r.Context(), "http:setting-request:person:"+allowanceSubject(r), settingChangeRequestsPerPerson, domain.SettingChangeWindow) {
			return
		}
		request, err := s.id.RequestSettingChange(r.Context(), u, app.SettingChangeRequestInput{Kind: kind, TargetID: target, Setting: body.Setting, Value: body.Value, Message: body.Message})
		if errors.Is(err, domain.ErrSettingChangeRateLimited) {
			writeRateLimited(s, w, domain.SettingChangeWindow)
			return
		}
		if err != nil {
			s.respond(w, nil, err)
			return
		}
		s.respond(w, settingChangeRequestResponse{ID: request.ID, Kind: request.Kind, TargetID: request.TargetID, Setting: request.Setting, Value: request.Value, Message: request.Message, CreatedAt: request.CreatedAt}, nil)
	}
}

func (s *Server) settingChangeRequest(w http.ResponseWriter, r *http.Request) {
	u, _ := userFrom(r.Context())
	view, err := s.id.SettingChangeRequestView(r.Context(), u.ID, r.PathValue("requestID"))
	s.respond(w, view, err)
}
