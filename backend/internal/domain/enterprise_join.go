package domain

import "time"

// EnterpriseJoinLifetime is how long a request for an organization to join
// an enterprise waits for an answer before it expires.
const EnterpriseJoinLifetime = 7 * 24 * time.Hour

// The states of a join request: those of a repository transfer request. A
// pending request past its ExpiresAt is expired whether or not the store has
// marked it yet.
const (
	EnterpriseJoinPending   = RepositoryTransferPending
	EnterpriseJoinAccepted  = RepositoryTransferAccepted
	EnterpriseJoinDeclined  = RepositoryTransferDeclined
	EnterpriseJoinCancelled = RepositoryTransferCancelled
	EnterpriseJoinExpired   = RepositoryTransferExpired
)

// The side that asked; the other side answers.
const (
	EnterpriseJoinAskedByEnterprise   = "enterprise"
	EnterpriseJoinAskedByOrganization = "organization"
)

// EnterpriseJoinRequest is a request for an organization to join an
// enterprise. Joining needs both sides: an owner of the enterprise and an
// owner of the organization. One side asks, the other accepts or declines,
// and the side that asked may cancel. Only an acceptance joins them. Leaving
// is not a request: an owner or admin of the enterprise removes an
// organization.
type EnterpriseJoinRequest struct {
	ID string `json:"id"`
	// The enterprise and the organization, with their slugs and names at the
	// time of the request, for display only.
	EnterpriseID     string `json:"enterprise_id"`
	EnterpriseSlug   string `json:"enterprise_slug"`
	EnterpriseName   string `json:"enterprise_name"`
	OrganizationID   string `json:"organization_id"`
	OrganizationSlug string `json:"organization_slug"`
	OrganizationName string `json:"organization_name"`
	// AskedBy is the side that asked: EnterpriseJoinAskedByEnterprise or
	// EnterpriseJoinAskedByOrganization.
	AskedBy    string    `json:"asked_by"`
	Status     string    `json:"status"`
	CreatedBy  string    `json:"created_by"`
	ResolvedBy string    `json:"resolved_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func ValidateEnterpriseJoinID(id string) error { return validatePrefixedHexID(id, "ej_", 32) }

// Open says whether a request can still be answered at now.
func (r EnterpriseJoinRequest) Open(now time.Time) bool {
	return r.Status == EnterpriseJoinPending && now.Before(r.ExpiresAt)
}

// StatusAt is the request's state at now: a pending request past its expiry
// is expired.
func (r EnterpriseJoinRequest) StatusAt(now time.Time) string {
	if r.Status == EnterpriseJoinPending && !now.Before(r.ExpiresAt) {
		return EnterpriseJoinExpired
	}
	return r.Status
}

// Answerer is the side that answers the request.
func (r EnterpriseJoinRequest) Answerer() string {
	if r.AskedBy == EnterpriseJoinAskedByEnterprise {
		return EnterpriseJoinAskedByOrganization
	}
	return EnterpriseJoinAskedByEnterprise
}

func ValidateEnterpriseJoinRequest(r EnterpriseJoinRequest) error {
	if ValidateEnterpriseJoinID(r.ID) != nil || ValidateEnterpriseID(r.EnterpriseID) != nil ||
		ValidateOrganizationID(r.OrganizationID) != nil || ValidateExternalID(r.CreatedBy) != nil {
		return ErrValidation
	}
	if r.AskedBy != EnterpriseJoinAskedByEnterprise && r.AskedBy != EnterpriseJoinAskedByOrganization {
		return ErrValidation
	}
	resolved := false
	switch r.Status {
	case EnterpriseJoinPending, EnterpriseJoinExpired:
	case EnterpriseJoinAccepted, EnterpriseJoinDeclined, EnterpriseJoinCancelled:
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

// EnterpriseOrganizationUsage is what the owners and admins of an enterprise
// see of each of its organizations: its name, its people and what it holds,
// never its repositories or sessions.
type EnterpriseOrganizationUsage struct {
	OrganizationID string `json:"organization_id"`
	NamespaceID    string `json:"namespace_id"`
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	// People is the number of its members.
	People       int   `json:"people"`
	Repositories int   `json:"repositories"`
	CurrentBytes int64 `json:"current_bytes"`
}

// EnterpriseAssignment is one member of an enterprise and the organizations
// of the enterprise they belong to, with their role in each.
type EnterpriseAssignment struct {
	UserID        string                           `json:"user_id"`
	Organizations []EnterpriseAssignedOrganization `json:"organizations"`
}

type EnterpriseAssignedOrganization struct {
	OrganizationID string           `json:"organization_id"`
	Role           OrganizationRole `json:"role"`
}
