package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type UserPreferencesStore interface {
	UpdateUserPreferences(context.Context, string, domain.UserPreferencesPatch) (domain.User, error)
}

// MarketingConsentStore answers what accounts said about advertising by
// e-mail. PostgreSQL keeps it; the file store of development does not.
type MarketingConsentStore interface {
	// MarketingConsent answers an account's last word, domain.ErrNotFound
	// when it never said any.
	MarketingConsent(ctx context.Context, account string) (domain.MarketingConsent, error)
}
