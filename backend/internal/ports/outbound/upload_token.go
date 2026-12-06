package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// UploadTokenStore keeps the upload tokens of accounts (migration 0190).
type UploadTokenStore interface {
	// CreateUploadToken stores a new token unless its account already has
	// limit live tokens, which answers ErrUploadTokenLimit. The count and the
	// insert are one step: two creates at once never pass the limit.
	CreateUploadToken(ctx context.Context, token domain.UploadToken, limit int) error
	// ListUploadTokens lists an account's live tokens, newest first.
	ListUploadTokens(ctx context.Context, userID string) ([]domain.UploadToken, error)
	// GetUploadTokenByHash finds a live token by the hash of its secret, or
	// answers ErrNotFound.
	GetUploadTokenByHash(ctx context.Context, hash string) (domain.UploadToken, error)
	// RevokeUploadToken revokes one live token of the account, or answers
	// ErrNotFound.
	RevokeUploadToken(ctx context.Context, userID, id string, at time.Time) error
	// TouchUploadToken writes down a use of a live token, unless one at or
	// after notBefore is written down already.
	TouchUploadToken(ctx context.Context, id string, at, notBefore time.Time, machine string) error
}
