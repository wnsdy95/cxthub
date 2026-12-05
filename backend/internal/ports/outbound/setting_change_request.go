package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// SettingChangeRequestStore keeps setting change requests and the e-mail that
// tells each recipient about one. A request and its e-mail are stored in the
// same identity transaction, and NextSettingChangeEmail runs in one too: it
// returns the storage clock so replicas do not schedule leases by host time.
type SettingChangeRequestStore interface {
	PutSettingChangeRequest(context.Context, domain.SettingChangeRequest) error
	GetSettingChangeRequest(context.Context, string) (domain.SettingChangeRequest, error)
	PutSettingChangeEmail(context.Context, domain.SettingChangeEmail) error
	GetSettingChangeEmail(ctx context.Context, requestID, recipientID string) (domain.SettingChangeEmail, error)
	NextSettingChangeEmail(context.Context) (domain.SettingChangeEmail, time.Time, error)
}
