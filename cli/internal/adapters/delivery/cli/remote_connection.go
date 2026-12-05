package cli

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// PreparedRemoteConnection is one remote-add attempt. Its network callback is
// bound to the proposed destination; ValidateLocal only rereads local Git state.
// The command calls Connect outside locks and ValidateLocal inside config CAS.
type PreparedRemoteConnection struct {
	URL string
	// RepoID is the content ID the server gave for URL, kept when URL does
	// not derive it.
	RepoID        domain.ContentHash
	Connect       func(context.Context) (inbound.ConnectOutput, error)
	ValidateLocal func(context.Context) error
}
