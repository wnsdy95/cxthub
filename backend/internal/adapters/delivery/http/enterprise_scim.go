package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type scimBackend interface {
	GetSCIMView(ctx context.Context, actor, enterpriseID string) (domain.SCIMView, error)
	CreateSCIMToken(ctx context.Context, actor, enterpriseID, name string) (app.SCIMTokenCreated, error)
	RevokeSCIMToken(ctx context.Context, actor, enterpriseID, tokenID string) error
	GetSCIMJoin(ctx context.Context, actor, slug string) (app.SCIMJoin, error)
	SCIMBaseURL(enterpriseID string) string
	AuthenticateSCIM(ctx context.Context, enterpriseID, raw string) (domain.SCIMToken, error)
	ListSCIMUsers(ctx context.Context, token domain.SCIMToken, filter domain.SCIMFilter, startIndex, count int) ([]domain.SCIMUser, int, error)
	GetSCIMUser(ctx context.Context, token domain.SCIMToken, id string) (domain.SCIMUser, error)
	CreateSCIMUser(ctx context.Context, token domain.SCIMToken, in domain.SCIMUser) (domain.SCIMUser, error)
	ReplaceSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string, in domain.SCIMUser) (domain.SCIMUser, error)
	PatchSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string, ops []domain.SCIMPatchOperation) (domain.SCIMUser, error)
	DeleteSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string) error
	ListSCIMGroups(ctx context.Context, token domain.SCIMToken, filter domain.SCIMFilter, startIndex, count int, members bool) ([]domain.IdentityGroup, int, error)
	GetSCIMGroup(ctx context.Context, token domain.SCIMToken, id string, members bool) (domain.IdentityGroup, error)
	CreateSCIMGroup(ctx context.Context, token domain.SCIMToken, in domain.SCIMGroupInput) (domain.IdentityGroup, error)
	ReplaceSCIMGroup(ctx context.Context, token domain.SCIMToken, id, ifMatch string, in domain.SCIMGroupInput) (domain.IdentityGroup, error)
	PatchSCIMGroup(ctx context.Context, token domain.SCIMToken, id, ifMatch string, ops []domain.SCIMPatchOperation) (domain.IdentityGroup, error)
	DeleteSCIMGroup(ctx context.Context, token domain.SCIMToken, id, ifMatch string) error
}

// scimRequestsPerMinute is how many SCIM requests one enterprise's identity
// provider makes in a minute, authenticated or not.
const scimRequestsPerMinute = 600

// The SCIM settings of an enterprise (owners and admins read them, owners
// create and revoke tokens), the join page of a provisioned person, and the
// SCIM 2.0 service the identity provider calls with a token.
func (s *Server) registerSCIMRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/scim", s.requireUser(s.scimView))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/scim/tokens", s.requireUser(s.rateLimit(10, time.Minute, s.scimCreateToken)))
	mux.HandleFunc("POST /api/v1/enterprises/{enterpriseID}/scim/tokens/{tokenID}/revoke", s.requireUser(s.rateLimit(10, time.Minute, s.scimRevokeToken)))
	mux.HandleFunc("GET /api/v1/enterprise-join/{slug}", s.requireUser(s.scimJoin))

	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/ServiceProviderConfig", s.scimService(s.scimServiceProviderConfig))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/ResourceTypes", s.scimService(s.scimResourceTypes))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/ResourceTypes/{name}", s.scimService(s.scimResourceType))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/Schemas", s.scimService(s.scimSchemas))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/Schemas/{name}", s.scimService(s.scimSchema))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/Users", s.scimService(s.scimListUsers))
	mux.HandleFunc("POST /api/v1/scim/v2/enterprises/{enterpriseID}/Users", s.scimService(s.scimCreateUser))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/Users/{id}", s.scimService(s.scimGetUser))
	mux.HandleFunc("PUT /api/v1/scim/v2/enterprises/{enterpriseID}/Users/{id}", s.scimService(s.scimReplaceUser))
	mux.HandleFunc("PATCH /api/v1/scim/v2/enterprises/{enterpriseID}/Users/{id}", s.scimService(s.scimPatchUser))
	mux.HandleFunc("DELETE /api/v1/scim/v2/enterprises/{enterpriseID}/Users/{id}", s.scimService(s.scimDeleteUser))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/Groups", s.scimService(s.scimListGroups))
	mux.HandleFunc("POST /api/v1/scim/v2/enterprises/{enterpriseID}/Groups", s.scimServiceLimited(domain.SCIMMaxGroupBody, s.scimCreateGroup))
	mux.HandleFunc("GET /api/v1/scim/v2/enterprises/{enterpriseID}/Groups/{id}", s.scimService(s.scimGetGroup))
	mux.HandleFunc("PUT /api/v1/scim/v2/enterprises/{enterpriseID}/Groups/{id}", s.scimServiceLimited(domain.SCIMMaxGroupBody, s.scimReplaceGroup))
	mux.HandleFunc("PATCH /api/v1/scim/v2/enterprises/{enterpriseID}/Groups/{id}", s.scimServiceLimited(domain.SCIMMaxGroupBody, s.scimPatchGroup))
	mux.HandleFunc("DELETE /api/v1/scim/v2/enterprises/{enterpriseID}/Groups/{id}", s.scimService(s.scimDeleteGroup))
	mux.HandleFunc("/api/v1/scim/v2/enterprises/{enterpriseID}/{rest...}", s.scimService(func(w http.ResponseWriter, r *http.Request, _ scimBackend, _ domain.SCIMToken) {
		s.scimError(w, &domain.SCIMError{Status: http.StatusNotFound, Detail: "this SCIM service serves Users and Groups only"})
	}))
}

func (s *Server) scimSettings(w http.ResponseWriter) scimBackend {
	w.Header().Set("Cache-Control", "no-store")
	b, ok := s.id.(scimBackend)
	if !ok {
		s.respond(w, nil, domain.ErrSCIMUnavailable)
		return nil
	}
	return b
}

func (s *Server) scimView(w http.ResponseWriter, r *http.Request) {
	b := s.scimSettings(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.GetSCIMView(r.Context(), u.ID, r.PathValue("enterpriseID"))
	s.respond(w, out, err)
}

func (s *Server) scimCreateToken(w http.ResponseWriter, r *http.Request) {
	b := s.scimSettings(w)
	if b == nil {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !s.decodeLimited(w, r, &in, 4<<10) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.CreateSCIMToken(r.Context(), u.ID, r.PathValue("enterpriseID"), in.Name)
	s.respond(w, out, err)
}

func (s *Server) scimRevokeToken(w http.ResponseWriter, r *http.Request) {
	b := s.scimSettings(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	err := b.RevokeSCIMToken(r.Context(), u.ID, r.PathValue("enterpriseID"), r.PathValue("tokenID"))
	s.respond(w, map[string]string{"status": "revoked"}, err)
}

func (s *Server) scimJoin(w http.ResponseWriter, r *http.Request) {
	b := s.scimSettings(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.GetSCIMJoin(r.Context(), u.ID, r.PathValue("slug"))
	s.respond(w, out, err)
}

type scimHandler func(http.ResponseWriter, *http.Request, scimBackend, domain.SCIMToken)

// scimService admits a SCIM request: within the enterprise's allowance,
// with an unrevoked token of that enterprise. Session cookies are ignored.
func (s *Server) scimService(fn scimHandler) http.HandlerFunc {
	return s.scimServiceLimited(domain.SCIMMaxBody, fn)
}

// scimServiceLimited is scimService with a body of at most maxBody bytes.
func (s *Server) scimServiceLimited(maxBody int64, fn scimHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		b, ok := s.id.(scimBackend)
		if !ok {
			s.scimError(w, domain.ErrSCIMUnavailable)
			return
		}
		enterpriseID := r.PathValue("enterpriseID")
		if domain.ValidateEnterpriseID(enterpriseID) != nil {
			s.scimError(w, &domain.SCIMError{Status: http.StatusNotFound, Detail: "no such SCIM service"})
			return
		}
		allowed, err := s.admitRequest(r.Context(), "scim:"+enterpriseID, scimRequestsPerMinute, time.Minute)
		if err != nil {
			s.scimError(w, &domain.SCIMError{Status: http.StatusServiceUnavailable, Detail: "request allowance unavailable"})
			return
		}
		if !allowed {
			w.Header().Set("Retry-After", "60")
			s.scimError(w, &domain.SCIMError{Status: http.StatusTooManyRequests, Detail: "too many requests; retry later"})
			return
		}
		token, err := b.AuthenticateSCIM(r.Context(), enterpriseID, bearerToken(r))
		if err != nil {
			s.scimError(w, err)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		fn(w, r, b, token)
	}
}

// scimBody reads a request body: SCIM's or plain JSON, at most as large as
// its service allows.
func (s *Server) scimBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
	if ct != "application/scim+json" && ct != "application/json" {
		s.scimError(w, &domain.SCIMError{Status: http.StatusUnsupportedMediaType, Detail: "Content-Type must be application/scim+json"})
		return nil, false
	}
	raw, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		s.scimError(w, &domain.SCIMError{Status: http.StatusRequestEntityTooLarge, Detail: "the request body is larger than " + strconv.FormatInt(tooLarge.Limit, 10) + " bytes"})
		return nil, false
	}
	if err != nil {
		s.scimError(w, &domain.SCIMError{Status: http.StatusBadRequest, Type: "invalidSyntax", Detail: "the request body could not be read"})
		return nil, false
	}
	return raw, true
}

func scimWrite(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/scim+json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// scimError answers err in SCIM's error format (RFC 7644 §3.12).
func (s *Server) scimError(w http.ResponseWriter, err error) {
	out := &domain.SCIMError{Status: http.StatusInternalServerError, Detail: "internal error"}
	var scimErr *domain.SCIMError
	switch {
	case errors.As(err, &scimErr):
		out = scimErr
	case errors.Is(err, domain.ErrUnauthorized):
		w.Header().Set("WWW-Authenticate", `Bearer realm="CXTHub SCIM"`)
		out = &domain.SCIMError{Status: http.StatusUnauthorized, Detail: "a valid SCIM token of this enterprise is required"}
	case errors.Is(err, domain.ErrNotFound):
		out = &domain.SCIMError{Status: http.StatusNotFound, Detail: "no such resource"}
	case errors.Is(err, domain.ErrSCIMPrecondition):
		out = &domain.SCIMError{Status: http.StatusPreconditionFailed, Detail: err.Error()}
	case errors.Is(err, domain.ErrConflict):
		out = &domain.SCIMError{Status: http.StatusConflict, Detail: "the change conflicts with the enterprise's current state"}
	case errors.Is(err, domain.ErrValidation):
		out = &domain.SCIMError{Status: http.StatusBadRequest, Type: "invalidValue", Detail: err.Error()}
	case errors.Is(err, domain.ErrSCIMUnavailable):
		out = &domain.SCIMError{Status: http.StatusServiceUnavailable, Detail: "this server does not provide SCIM provisioning"}
	default:
		logInternalError(w, err.Error())
	}
	body := map[string]any{"schemas": []string{domain.SCIMSchemaError}, "status": strconv.Itoa(out.Status), "detail": out.Detail}
	if out.Type != "" {
		body["scimType"] = out.Type
	}
	scimWrite(w, out.Status, body)
}

func scimUser(w http.ResponseWriter, b scimBackend, status int, u domain.SCIMUser) {
	w.Header().Set("ETag", u.ETag())
	resource := u.Resource(b.SCIMBaseURL(u.EnterpriseID))
	if status == http.StatusCreated {
		w.Header().Set("Location", resource.Meta.Location)
	}
	scimWrite(w, status, resource)
}

func scimIndex(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return n
}

func (s *Server) scimListUsers(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	q := r.URL.Query()
	filter, err := domain.ParseSCIMFilter(q.Get("filter"))
	if err != nil {
		s.scimError(w, err)
		return
	}
	start := max(scimIndex(q.Get("startIndex"), 1), 1)
	count := min(max(scimIndex(q.Get("count"), domain.SCIMMaxResults), 0), domain.SCIMMaxResults)
	users, total, err := b.ListSCIMUsers(r.Context(), token, filter, start, count)
	if err != nil {
		s.scimError(w, err)
		return
	}
	resources := make([]domain.SCIMUserResource, 0, len(users))
	for _, u := range users {
		resources = append(resources, u.Resource(b.SCIMBaseURL(token.EnterpriseID)))
	}
	scimWrite(w, http.StatusOK, map[string]any{"schemas": []string{domain.SCIMSchemaListResponse}, "totalResults": total, "startIndex": start,
		"itemsPerPage": len(resources), "Resources": resources})
}

func (s *Server) scimGetUser(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	u, err := b.GetSCIMUser(r.Context(), token, r.PathValue("id"))
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimUser(w, b, http.StatusOK, u)
}

func (s *Server) scimCreateUser(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	raw, ok := s.scimBody(w, r)
	if !ok {
		return
	}
	in, err := domain.ParseSCIMUser(raw)
	if err != nil {
		s.scimError(w, err)
		return
	}
	u, err := b.CreateSCIMUser(r.Context(), token, in)
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimUser(w, b, http.StatusCreated, u)
}

func (s *Server) scimReplaceUser(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	raw, ok := s.scimBody(w, r)
	if !ok {
		return
	}
	in, err := domain.ParseSCIMUser(raw)
	if err != nil {
		s.scimError(w, err)
		return
	}
	u, err := b.ReplaceSCIMUser(r.Context(), token, r.PathValue("id"), r.Header.Get("If-Match"), in)
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimUser(w, b, http.StatusOK, u)
}

func (s *Server) scimPatchUser(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	raw, ok := s.scimBody(w, r)
	if !ok {
		return
	}
	ops, err := domain.ParseSCIMPatch(raw)
	if err != nil {
		s.scimError(w, err)
		return
	}
	u, err := b.PatchSCIMUser(r.Context(), token, r.PathValue("id"), r.Header.Get("If-Match"), ops)
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimUser(w, b, http.StatusOK, u)
}

func (s *Server) scimDeleteUser(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	if err := b.DeleteSCIMUser(r.Context(), token, r.PathValue("id"), r.Header.Get("If-Match")); err != nil {
		s.scimError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func scimMeta(b scimBackend, enterpriseID, resourceType, path string) map[string]any {
	return map[string]any{"resourceType": resourceType, "location": b.SCIMBaseURL(enterpriseID) + path}
}

func (s *Server) scimServiceProviderConfig(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	scimWrite(w, http.StatusOK, map[string]any{
		"schemas":          []string{domain.SCIMSchemaSPConfig},
		"documentationUri": "https://github.com/wnsdy95/cxthub/blob/main/docs/ENTERPRISE_IDENTITY.md#scim-provisioning",
		"patch":            map[string]bool{"supported": true},
		"bulk":             map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":           map[string]any{"supported": true, "maxResults": domain.SCIMMaxResults},
		"changePassword":   map[string]bool{"supported": false},
		"sort":             map[string]bool{"supported": false},
		"etag":             map[string]bool{"supported": true},
		"authenticationSchemes": []map[string]any{{
			"type": "oauthbearertoken", "name": "Bearer token", "primary": true,
			"description": "A token an enterprise owner creates in Enterprise settings, sent as Authorization: Bearer.",
		}},
		"meta": scimMeta(b, token.EnterpriseID, "ServiceProviderConfig", "/ServiceProviderConfig"),
	})
}

func scimUserResourceType(b scimBackend, enterpriseID string) map[string]any {
	return map[string]any{"schemas": []string{domain.SCIMSchemaResourceType}, "id": "User", "name": "User", "endpoint": "/Users",
		"description": "A person the identity provider provisions", "schema": domain.SCIMSchemaUser,
		"meta": scimMeta(b, enterpriseID, "ResourceType", "/ResourceTypes/User")}
}

func scimGroupResourceType(b scimBackend, enterpriseID string) map[string]any {
	return map[string]any{"schemas": []string{domain.SCIMSchemaResourceType}, "id": "Group", "name": "Group", "endpoint": "/Groups",
		"description": "A group of the identity provider and the people in it", "schema": domain.SCIMSchemaGroup,
		"meta": scimMeta(b, enterpriseID, "ResourceType", "/ResourceTypes/Group")}
}

// scimWriteAll answers every resource of a list that has one page.
func scimWriteAll(w http.ResponseWriter, resources ...any) {
	scimWrite(w, http.StatusOK, map[string]any{"schemas": []string{domain.SCIMSchemaListResponse}, "totalResults": len(resources), "startIndex": 1,
		"itemsPerPage": len(resources), "Resources": resources})
}

func (s *Server) scimResourceTypes(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	scimWriteAll(w, scimUserResourceType(b, token.EnterpriseID), scimGroupResourceType(b, token.EnterpriseID))
}

func (s *Server) scimResourceType(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	switch r.PathValue("name") {
	case "User":
		scimWrite(w, http.StatusOK, scimUserResourceType(b, token.EnterpriseID))
	case "Group":
		scimWrite(w, http.StatusOK, scimGroupResourceType(b, token.EnterpriseID))
	default:
		s.scimError(w, domain.ErrNotFound)
	}
}

func scimAttribute(name, kind string, required, caseExact bool, mutability, uniqueness string, sub ...map[string]any) map[string]any {
	a := map[string]any{"name": name, "type": kind, "multiValued": false, "required": required, "caseExact": caseExact,
		"mutability": mutability, "returned": "default", "uniqueness": uniqueness}
	if len(sub) > 0 {
		a["subAttributes"] = sub
	}
	return a
}

func scimUserSchema(b scimBackend, enterpriseID string) map[string]any {
	email := scimAttribute("emails", "complex", false, false, "readWrite", "none",
		scimAttribute("value", "string", true, false, "readWrite", "none"),
		scimAttribute("type", "string", false, false, "readWrite", "none"),
		scimAttribute("primary", "boolean", false, false, "readWrite", "none"))
	email["multiValued"] = true
	return map[string]any{"schemas": []string{domain.SCIMSchemaSchema}, "id": domain.SCIMSchemaUser, "name": "User",
		"description": "A provisioned identity. It links to a CXTHub account only through a verified OIDC or SAML subject equal to externalId; e-mail never links.",
		"attributes": []map[string]any{
			scimAttribute("userName", "string", true, false, "readWrite", "server"),
			scimAttribute("externalId", "string", true, true, "readWrite", "server"),
			scimAttribute("active", "boolean", false, false, "readWrite", "none"),
			scimAttribute("displayName", "string", false, false, "readWrite", "none"),
			scimAttribute("name", "complex", false, false, "readWrite", "none",
				scimAttribute("formatted", "string", false, false, "readWrite", "none"),
				scimAttribute("givenName", "string", false, false, "readWrite", "none"),
				scimAttribute("familyName", "string", false, false, "readWrite", "none")),
			email,
		},
		"meta": scimMeta(b, enterpriseID, "Schema", "/Schemas/"+domain.SCIMSchemaUser)}
}

func scimGroupSchema(b scimBackend, enterpriseID string) map[string]any {
	ref := scimAttribute("$ref", "reference", false, true, "readOnly", "none")
	ref["referenceTypes"] = []string{"User"}
	kind := scimAttribute("type", "string", false, false, "immutable", "none")
	kind["canonicalValues"] = []string{"User"}
	members := scimAttribute("members", "complex", false, false, "readWrite", "none",
		scimAttribute("value", "string", true, true, "immutable", "none"), ref, kind)
	members["multiValued"] = true
	return map[string]any{"schemas": []string{domain.SCIMSchemaSchema}, "id": domain.SCIMSchemaGroup, "name": "Group",
		"description": "A group of the identity provider. Its members are Users of this service, never groups; a group gives no access by itself.",
		"attributes": []map[string]any{
			scimAttribute("displayName", "string", true, false, "readWrite", "server"),
			scimAttribute("externalId", "string", false, true, "readWrite", "server"),
			members,
		},
		"meta": scimMeta(b, enterpriseID, "Schema", "/Schemas/"+domain.SCIMSchemaGroup)}
}

func (s *Server) scimSchemas(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	scimWriteAll(w, scimUserSchema(b, token.EnterpriseID), scimGroupSchema(b, token.EnterpriseID))
}

func (s *Server) scimSchema(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	switch r.PathValue("name") {
	case domain.SCIMSchemaUser:
		scimWrite(w, http.StatusOK, scimUserSchema(b, token.EnterpriseID))
	case domain.SCIMSchemaGroup:
		scimWrite(w, http.StatusOK, scimGroupSchema(b, token.EnterpriseID))
	default:
		s.scimError(w, domain.ErrNotFound)
	}
}
