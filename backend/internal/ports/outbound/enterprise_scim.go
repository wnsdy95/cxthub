package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// EnterpriseSCIMStore keeps an enterprise's SCIM tokens and provisioned
// identities. Writes require the identity transaction, which also holds
// memberships, bindings and audit, so a provisioning change and the access
// it grants or removes commit together. There is no FS emulation.
type EnterpriseSCIMStore interface {
	IdentityTransactions
	CreateSCIMToken(context.Context, domain.SCIMToken) error
	ListSCIMTokens(ctx context.Context, enterpriseID string) ([]domain.SCIMToken, error)
	// SCIMTokenByHash answers the token with that hash, revoked or not.
	SCIMTokenByHash(ctx context.Context, hash string) (domain.SCIMToken, error)
	RevokeSCIMToken(ctx context.Context, enterpriseID, id, by string, at time.Time) error
	// TouchSCIMToken records a use, at most once a minute; it needs no
	// identity transaction.
	TouchSCIMToken(ctx context.Context, id string, at time.Time) error

	// ListSCIMUsers answers a page of the enterprise's identities in the
	// order they were created, and how many match in all.
	ListSCIMUsers(ctx context.Context, enterpriseID string, filter domain.SCIMFilter, offset, limit int) ([]domain.SCIMUser, int, error)
	GetSCIMUser(ctx context.Context, enterpriseID, id string) (domain.SCIMUser, error)
	SCIMUserByExternalID(ctx context.Context, enterpriseID, externalID string) (domain.SCIMUser, error)
	SCIMUserByLinkedUser(ctx context.Context, enterpriseID, userID string) (domain.SCIMUser, error)
	// HasPendingSCIMUsers says whether the enterprise has an active identity
	// no account is linked to yet.
	HasPendingSCIMUsers(ctx context.Context, enterpriseID string) (bool, error)
	// PutSCIMUser inserts an identity (Version 1) or replaces the one stored
	// at Version-1; another stored version is a conflict.
	PutSCIMUser(context.Context, domain.SCIMUser) error
	DeleteSCIMUser(ctx context.Context, enterpriseID, id string) error
	// FederationIdentitiesBySubject answers the enterprise's OIDC and SAML
	// bindings whose verified subject is subject.
	FederationIdentitiesBySubject(ctx context.Context, enterpriseID, subject string) ([]domain.FederationIdentity, error)
}
