package backendclient

import (
	"context"
	"net/http"

	"github.com/wnsdy95/cxthub/cli/internal/domain"
)

func supportsRootIdentity(identities []domain.DocumentIdentity) bool {
	seen := map[domain.DocumentIdentity]bool{}
	for _, identity := range identities {
		if identity.Validate() != nil || seen[identity] {
			return false
		}
		seen[identity] = true
	}
	return seen[domain.DocumentIdentityRootV1]
}

// This checks policy only; source/ownership verification is still mandatory.
// It does not enable server publication or advertise a released CLI capability.
func (c *BackendClient) PreflightDocumentReferences(ctx context.Context, repo string, refs []domain.DocumentRef) error {
	root := false
	seen := map[domain.ContentHash]domain.DocumentIdentity{}
	for _, ref := range refs {
		if err := ref.Validate(); err != nil {
			return err
		}
		if old, exists := seen[ref.Hash]; exists && old != ref.Identity {
			return domain.ErrHashMismatch
		}
		seen[ref.Hash] = ref.Identity
		root = root || ref.Identity == domain.DocumentIdentityRootV1
	}
	if !root {
		return ctx.Err()
	}
	if err := domain.ValidateContentHash(repo); err != nil {
		return err
	}
	var view struct {
		ID                     string                    `json:"id"`
		RequiredDocIdentity    domain.DocumentIdentity   `json:"required_doc_identity"`
		DocIdentitiesSupported []domain.DocumentIdentity `json:"doc_identities_supported"`
		RootPublicationEnabled bool                      `json:"root_publication_enabled"`
	}
	if err := c.do(ctx, http.MethodGet, c.reposPath(repo), nil, &view); err != nil {
		return err
	}
	if view.ID != repo {
		return domain.ErrHashMismatch
	}
	if !supportsRootIdentity(view.DocIdentitiesSupported) || !view.RootPublicationEnabled || view.RequiredDocIdentity != domain.DocumentIdentityRootV1 {
		return domain.ErrUnsupportedDocumentIdentity
	}
	return ctx.Err()
}
