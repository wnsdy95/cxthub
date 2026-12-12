package http

import (
	"context"
	"net/http"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/clientaddress"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Enterprise IP allowlists at the REST boundary (the web and the CLI). The
// client address is determined once per request by the trusted-proxy rule of
// package clientaddress and carried in the request's context; the check
// itself is the application's (CheckRepositoryNetwork), shared with MCP.

type repositoryNetworkChecker interface {
	CheckRepositoryNetwork(ctx context.Context, repositoryID, actor string) error
}

type ipPolicyBackend interface {
	GetIPPolicyView(ctx context.Context, actor, enterpriseID, token string) (domain.IPPolicyView, error)
	ConfigureIPPolicy(ctx context.Context, actor, enterpriseID, token string, in app.IPPolicyInput) (domain.IPPolicyView, error)
}

// SetClientAddressResolver sets the trusted-proxy rule (CXT_TRUSTED_PROXY_HOPS).
// Without one the connecting address is the client's.
func (s *Server) SetClientAddressResolver(resolver clientaddress.Resolver) {
	s.clientAddresses = resolver
}

// publicRoleRead reports a request the public repository grants to everyone,
// signed in or not: anyone can make it from anywhere, so no allowlist
// restricts it.
func publicRoleRead(repositoryRecord domain.Repository, min domain.MemberRole) bool {
	return repositoryRecord.IsPublic() && repositoryRecord.PublicBaseRole().AtLeast(min) && (min == domain.RoleViewer || !repositoryRecord.Archived)
}

// checkRepositoryNetwork applies the allowlist of the repository's
// enterprise to an authorized request on it.
func (s *Server) checkRepositoryNetwork(ctx context.Context, repositoryRecord domain.Repository, min domain.MemberRole) error {
	checker, ok := s.id.(repositoryNetworkChecker)
	if !ok || publicRoleRead(repositoryRecord, min) {
		return nil
	}
	u, _ := userFrom(ctx)
	return checker.CheckRepositoryNetwork(ctx, repositoryRecord.ID, u.ID)
}

// requirePathRepositoryNetwork applies the allowlist to a signed-in route
// that names a repository in its path ({repositoryID}, or {repoID} for the
// content store of one) outside the role guard: repository settings,
// members, invitations, transfers, notifications, storage, team access.
// A route the guard serves is checked there instead.
func (s *Server) requirePathRepositoryNetwork(w http.ResponseWriter, r *http.Request) bool {
	checker, ok := s.id.(repositoryNetworkChecker)
	if !ok {
		return true
	}
	repositoryID := r.PathValue("repositoryID")
	if repositoryID == "" {
		if repoID := r.PathValue("repoID"); repoID != "" {
			repo, err := s.b.GetRepo(r.Context(), domain.ContentHash(repoID))
			if err != nil {
				// The handler answers for a store it cannot find.
				return true
			}
			repositoryID = repo.RepositoryID
		}
	}
	if repositoryID == "" {
		return true
	}
	u, _ := userFrom(r.Context())
	if err := checker.CheckRepositoryNetwork(r.Context(), repositoryID, u.ID); err != nil {
		s.respond(w, nil, err)
		return false
	}
	return true
}

func (s *Server) registerIPPolicyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/enterprises/{enterpriseID}/ip-allowlist", s.requireUser(s.ipPolicyView))
	mux.HandleFunc("PUT /api/v1/enterprises/{enterpriseID}/ip-allowlist", s.requireUser(s.rateLimit(10, time.Minute, s.ipPolicyConfigure)))
}

func (s *Server) ipPolicyBackend(w http.ResponseWriter) ipPolicyBackend {
	w.Header().Set("Cache-Control", "no-store")
	b, ok := s.id.(ipPolicyBackend)
	if !ok {
		s.respond(w, nil, domain.ErrIPPolicyUnavailable)
		return nil
	}
	return b
}

func (s *Server) ipPolicyView(w http.ResponseWriter, r *http.Request) {
	b := s.ipPolicyBackend(w)
	if b == nil {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.GetIPPolicyView(r.Context(), u.ID, r.PathValue("enterpriseID"), s.requestToken(r))
	s.respond(w, out, err)
}

func (s *Server) ipPolicyConfigure(w http.ResponseWriter, r *http.Request) {
	b := s.ipPolicyBackend(w)
	if b == nil {
		return
	}
	var in app.IPPolicyInput
	if !s.decode(w, r, &in) {
		return
	}
	u, _ := userFrom(r.Context())
	out, err := b.ConfigureIPPolicy(r.Context(), u.ID, r.PathValue("enterpriseID"), s.requestToken(r), in)
	s.respond(w, out, err)
}
