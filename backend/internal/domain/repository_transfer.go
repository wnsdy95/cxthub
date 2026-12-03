package domain

import (
	"strings"
	"time"
)

// RepositoryTransferLifetime is how long a transfer request waits for an
// answer before it expires.
const RepositoryTransferLifetime = 7 * 24 * time.Hour

// The states of a repository transfer request. A pending request past its
// ExpiresAt is expired whether or not the store has marked it yet.
const (
	RepositoryTransferPending   = "pending"
	RepositoryTransferAccepted  = "accepted"
	RepositoryTransferDeclined  = "declined"
	RepositoryTransferCancelled = "cancelled"
	RepositoryTransferExpired   = "expired"
)

// RepositoryTransfer is a request to move a repository to another creator:
// the account or organization whose name is in the repository's address.
// The creator side asks; the destination accepts or declines. Only an
// acceptance moves the repository.
type RepositoryTransfer struct {
	ID           string `json:"id"`
	RepositoryID string `json:"repository_id"`
	// SourceNamespaceID and RepositorySlug are the address the request was
	// made for. SourceSlug is the source space's slug at that time, for
	// display only.
	SourceNamespaceID string `json:"source_namespace_id"`
	SourceSlug        string `json:"source_slug"`
	RepositorySlug    string `json:"repository_slug"`
	RepositoryName    string `json:"repository_name"`
	// DestinationNamespaceID is the creator the repository moves to; its slug
	// at request time is kept for display.
	DestinationNamespaceID string    `json:"destination_namespace_id"`
	DestinationSlug        string    `json:"destination_slug"`
	DestinationKind        string    `json:"destination_kind"`
	Status                 string    `json:"status"`
	CreatedBy              string    `json:"created_by"`
	ResolvedBy             string    `json:"resolved_by,omitempty"`
	CreatedAt              time.Time `json:"created_at"`
	ExpiresAt              time.Time `json:"expires_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

func ValidateRepositoryTransferID(id string) error { return validatePrefixedHexID(id, "rt_", 32) }

// Open says whether a request can still be answered at now.
func (r RepositoryTransfer) Open(now time.Time) bool {
	return r.Status == RepositoryTransferPending && now.Before(r.ExpiresAt)
}

// StatusAt is the request's state at now: a pending request past its
// expiry is expired.
func (r RepositoryTransfer) StatusAt(now time.Time) string {
	if r.Status == RepositoryTransferPending && !now.Before(r.ExpiresAt) {
		return RepositoryTransferExpired
	}
	return r.Status
}

func ValidateRepositoryTransfer(r RepositoryTransfer) error {
	if ValidateRepositoryTransferID(r.ID) != nil || ValidateRepositoryID(r.RepositoryID) != nil ||
		ValidateNamespaceID(r.SourceNamespaceID) != nil || ValidateNamespaceID(r.DestinationNamespaceID) != nil ||
		r.SourceNamespaceID == r.DestinationNamespaceID || strings.TrimSpace(r.RepositorySlug) == "" ||
		ValidateExternalID(r.CreatedBy) != nil {
		return ErrValidation
	}
	if r.DestinationKind != string(NamespaceUser) && r.DestinationKind != string(NamespaceOrganization) {
		return ErrValidation
	}
	resolved := false
	switch r.Status {
	case RepositoryTransferPending, RepositoryTransferExpired:
	case RepositoryTransferAccepted, RepositoryTransferDeclined, RepositoryTransferCancelled:
		resolved = true
	default:
		return ErrValidation
	}
	if resolved != (r.ResolvedBy != "") || (r.ResolvedBy != "" && ValidateExternalID(r.ResolvedBy) != nil) {
		return ErrValidation
	}
	if r.CreatedAt.IsZero() || !r.ExpiresAt.After(r.CreatedAt) || r.UpdatedAt.Before(r.CreatedAt) {
		return ErrValidation
	}
	return nil
}
