package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// SettingChangeRequests lets a member who may not change a setting ask the
// people who may, by e-mail.
type SettingChangeRequests interface {
	RequestSettingChange(context.Context, domain.User, app.SettingChangeRequestInput) (domain.SettingChangeRequest, error)
}

const (
	// A person may send this many requests an hour, across every target.
	settingChangeRequestsPerPerson = 10
	// A repository or an organization may be asked this many times an hour,
	// by everyone together, so its managers are never flooded.
	settingChangeRequestsPerTarget = 20
	settingChangeRequestWindow     = time.Hour
)

func (s *Server) registerSettingChangeRequests(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/setting-requests", s.requireUser(s.requestSettingChange("repository", "repositoryID")))
	mux.HandleFunc("POST /api/v1/organizations/{organizationID}/setting-requests", s.requireUser(s.requestSettingChange("organization", "organizationID")))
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
		if !s.writeAllowance(w, r.Context(), "http:setting-request:person:"+allowanceSubject(r), settingChangeRequestsPerPerson, settingChangeRequestWindow) ||
			!s.writeAllowance(w, r.Context(), "http:setting-request:target:"+kind+":"+domain.HashToken(target), settingChangeRequestsPerTarget, settingChangeRequestWindow) {
			return
		}
		request, err := s.id.RequestSettingChange(r.Context(), u, app.SettingChangeRequestInput{Kind: kind, TargetID: target, Setting: body.Setting, Value: body.Value, Message: body.Message})
		if err != nil {
			s.respond(w, nil, err)
			return
		}
		s.respond(w, settingChangeRequestResponse{ID: request.ID, Kind: request.Kind, TargetID: request.TargetID, Setting: request.Setting, Value: request.Value, Message: request.Message, CreatedAt: request.CreatedAt}, nil)
	}
}
