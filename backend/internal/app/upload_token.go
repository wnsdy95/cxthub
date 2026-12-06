package app

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// CreatedUploadToken is a new upload token with its secret, which is shown
// this once and never again.
type CreatedUploadToken struct {
	domain.UploadToken
	Secret string `json:"token"`
}

func (s *IdentityService) uploadTokens() (outbound.UploadTokenStore, error) {
	tokens, ok := s.repositories.(outbound.UploadTokenStore)
	if !ok {
		return nil, domain.ErrForbidden
	}
	return tokens, nil
}

// CreateUploadToken makes an upload token for the account, named by its
// owner, and writes it down in the account's audit. The account may have
// domain.MaxLiveUploadTokens live tokens.
func (s *IdentityService) CreateUploadToken(ctx context.Context, userID, name string) (CreatedUploadToken, error) {
	tokens, err := s.uploadTokens()
	if err != nil {
		return CreatedUploadToken{}, err
	}
	if domain.ValidateExternalID(userID) != nil {
		return CreatedUploadToken{}, domain.ErrUnauthorized
	}
	name, err = domain.NormalizeUploadTokenName(name)
	if err != nil {
		return CreatedUploadToken{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (CreatedUploadToken, error) {
		now := time.Now().UTC()
		secret := domain.NewUploadTokenSecret()
		token := domain.UploadToken{
			ID: domain.NewID("upt_"), UserID: userID, Name: name,
			Hash: domain.HashToken(secret), Hint: domain.TokenHint(secret), CreatedAt: now,
		}
		if err := tokens.CreateUploadToken(ctx, token, domain.MaxLiveUploadTokens); err != nil {
			return CreatedUploadToken{}, err
		}
		if err := s.appendUploadTokenAudit(ctx, userID, token.ID, domain.UploadTokenCreatedAudit, now); err != nil {
			return CreatedUploadToken{}, err
		}
		return CreatedUploadToken{UploadToken: token, Secret: secret}, nil
	})
}

// ListUploadTokens lists the account's live upload tokens, newest first,
// without their secrets.
func (s *IdentityService) ListUploadTokens(ctx context.Context, userID string) ([]domain.UploadToken, error) {
	tokens, err := s.uploadTokens()
	if err != nil {
		return nil, err
	}
	out, err := tokens.ListUploadTokens(ctx, userID)
	if out == nil && err == nil {
		out = []domain.UploadToken{}
	}
	return out, err
}

// RevokeUploadToken revokes one of the account's upload tokens. The next
// request that carries it is refused.
func (s *IdentityService) RevokeUploadToken(ctx context.Context, userID, id string) error {
	tokens, err := s.uploadTokens()
	if err != nil {
		return err
	}
	if domain.ValidateUploadTokenID(id) != nil {
		return domain.ErrNotFound
	}
	_, err = identityResult(ctx, s, func(ctx context.Context) (struct{}, error) {
		now := time.Now().UTC()
		if err := tokens.RevokeUploadToken(ctx, userID, id, now); err != nil {
			return struct{}{}, err
		}
		return struct{}{}, s.appendUploadTokenAudit(ctx, userID, id, domain.UploadTokenRevokedAudit, now)
	})
	return err
}

func (s *IdentityService) appendUploadTokenAudit(ctx context.Context, userID, tokenID, action string, at time.Time) error {
	audit, ok := s.repositories.(outbound.OAuthManagement)
	if !ok {
		return domain.ErrForbidden
	}
	return audit.AppendAccountAudit(ctx, domain.AccountAuditEvent{ID: domain.NewID("aud_"), UserID: userID, ClientID: tokenID, Action: action, CreatedAt: at})
}

// ResolveUploadToken answers the account a live upload token belongs to. It
// writes down the token's use, with the machine the request names, at most
// once a minute; a failure to write it down does not refuse the request.
// Anything else than a live token answers ErrUnauthorized.
func (s *IdentityService) ResolveUploadToken(ctx context.Context, secret, machine string) (domain.User, error) {
	tokens, err := s.uploadTokens()
	if err != nil || !domain.LooksLikeUploadToken(secret) {
		return domain.User{}, domain.ErrUnauthorized
	}
	token, err := tokens.GetUploadTokenByHash(ctx, domain.HashToken(secret))
	if err != nil || !token.Live() {
		return domain.User{}, domain.ErrUnauthorized
	}
	user, err := s.repositories.GetUser(ctx, token.UserID)
	if err != nil {
		return domain.User{}, domain.ErrUnauthorized
	}
	now := time.Now().UTC()
	machine = domain.UploadTokenMachine(machine)
	if token.LastUsedAt == nil || now.Sub(*token.LastUsedAt) >= domain.UploadTokenTouchInterval {
		_ = tokens.TouchUploadToken(context.WithoutCancel(ctx), token.ID, now, now.Add(-domain.UploadTokenTouchInterval), machine)
	}
	return user, nil
}
