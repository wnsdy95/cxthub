package backendclient

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A folder that names no server gets told to connect it, not the words of an
// HTTP library about an empty address.
func TestARequestWithoutAServerSaysHowToConnect(t *testing.T) {
	client := NewBackendClient(func() string { return "" }, func() string { return "" })
	_, err := client.GetAnchoredSessionBody(context.Background(), string(domain.HashContent([]byte("synthetic repository"))), domain.ProviderCodex, "session-1")
	if !errors.Is(err, ErrNoServer) || !strings.Contains(err.Error(), "cxt setup https://") {
		t.Fatalf("without a server: %v", err)
	}
}
