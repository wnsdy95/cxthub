package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/clientaddress"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// Enterprise IP allowlists at the MCP boundary: the same trusted-proxy rule
// as the API names the client address, and the application's check refuses
// a tool call on a repository of an enterprise whose list leaves it out.

type repositoryNetworkChecker interface {
	CheckRepositoryNetwork(ctx context.Context, repositoryID, actor string) error
}

// SetClientAddressResolver sets the trusted-proxy rule (CXT_TRUSTED_PROXY_HOPS).
// Without one the connecting address is the client's.
func (s *Server) SetClientAddressResolver(resolver clientaddress.Resolver) {
	s.clientAddresses = resolver
}

func (s *Server) withClientAddress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(inbound.WithClientAddress(r.Context(), s.clientAddresses.Resolve(r))))
	})
}

// checkRepositoryNetwork applies the allowlist of the repository's
// enterprise to a tool call on it. A public repository is read by everyone,
// from anywhere, and is not restricted.
func (s *Server) checkRepositoryNetwork(ctx context.Context, user domain.User, repo domain.Repo) error {
	checker, ok := s.identity.(repositoryNetworkChecker)
	if !ok {
		return nil
	}
	repository, err := s.identity.GetRepository(ctx, repo.RepositoryID)
	if err != nil {
		return err
	}
	if repository.IsPublic() {
		return nil
	}
	return checker.CheckRepositoryNetwork(ctx, repo.RepositoryID, user.ID)
}

// networkToolError is the tool error an agent shows its user: what was
// refused and what to do, with the stable code for automation. Other errors
// say only that the check could not be made.
func networkToolError(err error) error {
	switch {
	case errors.Is(err, domain.ErrEnterpriseIPNotAllowed):
		return fmt.Errorf("enterprise_ip_not_allowed: %w", err)
	case errors.Is(err, domain.ErrIPPolicyUnreadable):
		return fmt.Errorf("ip_allowlist_unavailable: %w", err)
	default:
		return fmt.Errorf("repository authorization unavailable")
	}
}
