package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// ComputerNameStore reads what accounts chose about their computers' names,
// with the key each account's hidden computers are made with. An account the
// store does not know is left out of the answer.
type ComputerNameStore interface {
	ComputerNameSettings(ctx context.Context, accounts []string) (map[string]domain.ComputerNameSetting, error)
	// NumberComputer gives the account's computer whose digest is digest
	// (domain.ComputerDigest) the next number, unless it has one. A number is
	// never changed or reused. An account the store does not know is left
	// as it is.
	NumberComputer(ctx context.Context, account, digest string) error
}
