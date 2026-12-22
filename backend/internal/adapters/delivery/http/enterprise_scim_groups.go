package http

import (
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The Groups of an enterprise's SCIM service (RFC 7643 §4.2). Every answer
// leaves the members out when the request says so (attributes,
// excludedAttributes): Microsoft Entra ID asks for that in every lookup.

func scimWantsMembers(r *http.Request) bool {
	q := r.URL.Query()
	return domain.SCIMWantsMembers(q.Get("attributes"), q.Get("excludedAttributes"))
}

func scimGroup(w http.ResponseWriter, r *http.Request, b scimBackend, status int, g domain.IdentityGroup) {
	if !scimWantsMembers(r) {
		g.Members = nil
	}
	w.Header().Set("ETag", g.ETag())
	resource := g.SCIMResource(b.SCIMBaseURL(g.EnterpriseID))
	if status == http.StatusCreated {
		w.Header().Set("Location", resource.Meta.Location)
	}
	scimWrite(w, status, resource)
}

func (s *Server) scimListGroups(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	q := r.URL.Query()
	filter, err := domain.ParseSCIMGroupFilter(q.Get("filter"))
	if err != nil {
		s.scimError(w, err)
		return
	}
	start := max(scimIndex(q.Get("startIndex"), 1), 1)
	count := min(max(scimIndex(q.Get("count"), domain.SCIMMaxResults), 0), domain.SCIMMaxResults)
	groups, total, err := b.ListSCIMGroups(r.Context(), token, filter, start, count, scimWantsMembers(r))
	if err != nil {
		s.scimError(w, err)
		return
	}
	base := b.SCIMBaseURL(token.EnterpriseID)
	resources := make([]domain.SCIMGroupResource, 0, len(groups))
	for _, g := range groups {
		resources = append(resources, g.SCIMResource(base))
	}
	scimWrite(w, http.StatusOK, map[string]any{"schemas": []string{domain.SCIMSchemaListResponse}, "totalResults": total, "startIndex": start,
		"itemsPerPage": len(resources), "Resources": resources})
}

func (s *Server) scimGetGroup(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	g, err := b.GetSCIMGroup(r.Context(), token, r.PathValue("id"), scimWantsMembers(r))
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimGroup(w, r, b, http.StatusOK, g)
}

func (s *Server) scimCreateGroup(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	raw, ok := s.scimBody(w, r)
	if !ok {
		return
	}
	in, err := domain.ParseSCIMGroup(raw)
	if err != nil {
		s.scimError(w, err)
		return
	}
	g, err := b.CreateSCIMGroup(r.Context(), token, in)
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimGroup(w, r, b, http.StatusCreated, g)
}

func (s *Server) scimReplaceGroup(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	raw, ok := s.scimBody(w, r)
	if !ok {
		return
	}
	in, err := domain.ParseSCIMGroup(raw)
	if err != nil {
		s.scimError(w, err)
		return
	}
	g, err := b.ReplaceSCIMGroup(r.Context(), token, r.PathValue("id"), r.Header.Get("If-Match"), in)
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimGroup(w, r, b, http.StatusOK, g)
}

func (s *Server) scimPatchGroup(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	raw, ok := s.scimBody(w, r)
	if !ok {
		return
	}
	ops, err := domain.ParseSCIMGroupPatch(raw)
	if err != nil {
		s.scimError(w, err)
		return
	}
	g, err := b.PatchSCIMGroup(r.Context(), token, r.PathValue("id"), r.Header.Get("If-Match"), ops)
	if err != nil {
		s.scimError(w, err)
		return
	}
	scimGroup(w, r, b, http.StatusOK, g)
}

func (s *Server) scimDeleteGroup(w http.ResponseWriter, r *http.Request, b scimBackend, token domain.SCIMToken) {
	if err := b.DeleteSCIMGroup(r.Context(), token, r.PathValue("id"), r.Header.Get("If-Match")); err != nil {
		s.scimError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
