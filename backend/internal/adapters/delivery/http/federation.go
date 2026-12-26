package http

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type federationBackend interface {
	GetOIDCView(context.Context, string, string, string) (app.OIDCView, error)
	ConfigureOIDC(context.Context, string, string, app.OIDCConnectionInput) (app.OIDCView, error)
	DisableOIDC(context.Context, string, string, string) error
	BeginOIDC(context.Context, string, string, string) (app.OIDCAuthorization, error)
	CompleteOIDC(context.Context, string, string, string) (string, error)
}

func (s *Server) registerFederationRoutes(mux *http.ServeMux) {
	s.registerSAMLRoutes(mux)
	s.registerCredentialAssuranceRoutes(mux)
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/oidc", s.requireUser(s.oidcView))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/oidc", s.requireUser(s.rateLimit(10, time.Minute, s.oidcConfigure)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/oidc/disable", s.requireUser(s.rateLimit(10, time.Minute, s.oidcDisable)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/oidc/authorize", s.requireUser(s.rateLimit(10, time.Minute, s.oidcAuthorize)))
	mux.HandleFunc("GET /api/v1/auth/enterprise/oidc/callback", s.rateLimit(30, time.Minute, s.oidcCallback))
}
func (s *Server) federationBackend(w http.ResponseWriter) federationBackend {
	b, ok := s.id.(federationBackend)
	if !ok {
		s.respond(w, nil, domain.ErrFederationUnavailable)
		return nil
	}
	return b
}
func (s *Server) oidcView(w http.ResponseWriter, r *http.Request) {
	b := s.federationBackend(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.GetOIDCView(r.Context(), u.ID, r.PathValue("enterpriseID"), s.requestToken(r))
	s.respond(w, out, err)
}
func (s *Server) oidcConfigure(w http.ResponseWriter, r *http.Request) {
	b := s.federationBackend(w)
	if b == nil {
		return
	}
	var in app.OIDCConnectionInput
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.ConfigureOIDC(r.Context(), u.ID, r.PathValue("enterpriseID"), in)
	s.respond(w, out, err)
}
func (s *Server) oidcDisable(w http.ResponseWriter, r *http.Request) {
	b := s.federationBackend(w)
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
	err := b.DisableOIDC(r.Context(), u.ID, r.PathValue("enterpriseID"), in.Revision)
	s.respond(w, map[string]string{"status": "disabled"}, err)
}
func (s *Server) oidcAuthorize(w http.ResponseWriter, r *http.Request) {
	b := s.federationBackend(w)
	if b == nil {
		return
	}
	var in struct{}
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.BeginOIDC(r.Context(), u.ID, r.PathValue("enterpriseID"), s.requestToken(r))
	s.respond(w, out, err)
}

// refusedVerificationPath is the page of the web that says why a verification was
// refused. A web without that page shows the list of the person's enterprises there.
const refusedVerificationPath = "/settings/enterprises"

// refuseVerification ends a full page load the provider or the browser made: it
// logs the reason and sends the browser to the page that says it. The address
// holds a fixed code and the enterprise's ID, never text of the provider.
//
// enterpriseID is the one of the attempt, or empty when the request leads to none.
// Anybody can make such a request, with any enterprise in the path of the ACS. So
// the log does not name that one, only the address does, and these lines share
// one allowance for each process.
func (s *Server) refuseVerification(w http.ResponseWriter, r *http.Request, protocol, enterpriseID string, reason app.VerificationReason) {
	code := "failed"
	if reason == app.VerificationOldCompanySignIn || reason == app.VerificationOldLogin {
		code = string(reason)
	}
	q := url.Values{"refused": {code}}
	page, logged := enterpriseID, enterpriseID
	if enterpriseID == "" {
		page, logged = r.PathValue("enterpriseID"), "unknown"
	}
	if domain.ValidateEnterpriseID(page) == nil {
		q.Set("enterprise", page)
	}
	if enterpriseID != "" || s.refusalLog.allow("unknown", 60, time.Minute, time.Now()) {
		log.Printf("identity verification refused: enterprise=%s protocol=%s reason=%s", logged, protocol, reason)
	}
	http.Redirect(w, r, refusedVerificationPath+"?"+q.Encode(), http.StatusSeeOther)
}

func (s *Server) verificationFailed(w http.ResponseWriter, r *http.Request, protocol string, err error) {
	refusal := &app.VerificationRefusal{Reason: app.VerificationInternal}
	errors.As(err, &refusal)
	s.refuseVerification(w, r, protocol, refusal.EnterpriseID, refusal.Reason)
}

func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	b := s.federationBackend(w)
	if b == nil {
		return
	}
	// Never render or log provider errors, state or authorization codes.
	q := r.URL.Query()
	if q.Get("error") != "" {
		s.refuseVerification(w, r, "oidc", "", app.VerificationProviderRefused)
		return
	}
	if len(q["state"]) != 1 || len(q["code"]) != 1 {
		s.refuseVerification(w, r, "oidc", "", app.VerificationMalformed)
		return
	}
	slug, err := b.CompleteOIDC(r.Context(), s.requestToken(r), q.Get("state"), q.Get("code"))
	if err != nil {
		s.verificationFailed(w, r, "oidc", err)
		return
	}
	http.Redirect(w, r, "/enterprises/"+url.PathEscape(slug)+"?tab=identity", http.StatusSeeOther)
}
