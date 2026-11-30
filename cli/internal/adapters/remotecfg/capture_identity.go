package remotecfg

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// This is the local preference an earlier version stored, with cxt config
// capture.identity cxt-manifest-sha256-v1, for sending conversations as root
// documents, bound to the destination it confirmed then. cxt no longer stores
// one or sends root documents: it reads a stored preference only to say that
// it is ignored, and clears it.
type captureDocumentBinding struct {
	Version   int                     `json:"version"`
	Identity  domain.DocumentIdentity `json:"identity"`
	RepoID    string                  `json:"repo_id"`
	RemoteURL string                  `json:"remote_url"`
	Endpoint  string                  `json:"endpoint"`
}

func captureBinding(origin string) (captureDocumentBinding, error) {
	canonical, err := CanonicalURL(origin)
	if err != nil {
		return captureDocumentBinding{}, err
	}
	endpoint, err := APIBase(canonical)
	if err != nil {
		return captureDocumentBinding{}, err
	}
	return captureDocumentBinding{Version: 1, Identity: domain.DocumentIdentityRootV1, RepoID: RepoIDFor(canonical), RemoteURL: canonical, Endpoint: endpoint}, nil
}

// ClearCaptureIdentity removes a stored preference for root documents and
// keeps every other setting. It is local and works offline.
func ClearCaptureIdentity(ctx context.Context, root string) error {
	root, err := mutationRoot(ctx, root)
	if err != nil {
		return err
	}
	return mutate(ctx, root, nil, func(fields map[string]json.RawMessage, _ Observation) error {
		delete(fields, "capture_document")
		return nil
	})
}

func captureIdentityFromObservation(observation Observation, selected *domain.Repo) (domain.DocumentIdentity, error) {
	fields, err := observation.fields()
	if err != nil {
		return "", err
	}
	raw, exists := fields["capture_document"]
	if !exists {
		return domain.DocumentIdentityLegacy, nil
	}
	var binding captureDocumentBinding
	if err := json.Unmarshal(raw, &binding); err != nil {
		return "", err
	}
	expected, err := captureBinding(binding.RemoteURL)
	if err == nil {
		transport, resolveErr := observation.ResolveEndpoint(binding.RemoteURL)
		if resolveErr != nil {
			return "", resolveErr
		}
		expected.Endpoint = transport.Endpoint
	}
	if err != nil || binding != expected {
		return "", fmt.Errorf("invalid capture_document preference: %w", domain.ErrUnsupportedDocumentIdentity)
	}
	remotes, err := decodeRemotes(fields)
	if err != nil {
		return "", err
	}
	if remotes["origin"] != binding.RemoteURL {
		return domain.DocumentIdentityLegacy, nil
	}
	if selected != nil && (selected.ID != binding.RepoID || selected.RemoteURL != binding.RemoteURL) {
		return domain.DocumentIdentityLegacy, nil
	}
	return binding.Identity, nil
}

// CaptureIdentity is the passive display of the preference for current origin:
// the root identity while a preference an earlier version stored still names
// this origin, legacy otherwise. Nothing sends conversations in the identity
// it names any more.
func CaptureIdentity(ctx context.Context, root string) (domain.DocumentIdentity, error) {
	observation, err := Observe(ctx, root)
	if err != nil {
		return "", err
	}
	identity, err := captureIdentityFromObservation(observation, nil)
	if err != nil {
		return "", err
	}
	return identity, ctx.Err()
}
