package domain

import (
	"errors"
	"strings"
	"time"
)

// ErrConfirmationMismatch is a deletion whose typed name is not the name of
// what it deletes.
var ErrConfirmationMismatch = errors.New("the name typed to confirm does not match")

// ErrDeletionContract is a deletion of something an operator contract pays
// for: the operator ends the contract first.
var ErrDeletionContract = errors.New("an operator contract pays for this; contact the operator to end it before deleting")

// ErrDeletionSubscriptionAppeared is a deletion during which a subscription
// was bought for something it deletes: the deletion is tried again.
var ErrDeletionSubscriptionAppeared = errors.New("a subscription was bought while this was being deleted; try again")

// ErrDeletionTooLarge is a deletion of more repositories than one deletion
// deletes at once (an organization's or an enterprise's).
var ErrDeletionTooLarge = errors.New("too many repositories to delete at once; delete some repositories first")

// SpaceKind is what a deletion deleted.
type SpaceKind string

const (
	SpaceRepository   SpaceKind = "repository"
	SpaceOrganization SpaceKind = "organization"
	SpaceEnterprise   SpaceKind = "enterprise"
)

// SpaceDeletion is one deletion of a repository, organization or enterprise,
// with everything that went with it. Name is what was typed to confirm it.
type SpaceDeletion struct {
	ID        string
	Kind      SpaceKind
	SubjectID string
	Name      string
	DeletedBy string
	DeletedAt time.Time
}

// RepositoryDeletionAuthority is what a user holds that decides whether they
// may delete a repository.
type RepositoryDeletionAuthority struct {
	// Personal is a repository of a personal space, and SpaceUser whether
	// the user is that space's user.
	Personal  bool
	SpaceUser bool
	// RepositoryOwner is the effective owner role on the repository (its
	// own role, a team's, or an Organization Owner's).
	RepositoryOwner bool
	// OrganizationRole is the user's role in the repository's organization,
	// empty when they are not one of its members.
	OrganizationRole OrganizationRole
	// EnterpriseRole is the user's role in the enterprise of the
	// repository's organization, empty when none.
	EnterpriseRole EnterpriseRole
	// RepositoryMember is a membership of the repository itself.
	RepositoryMember bool
}

// CanDeleteRepository says whether a user may delete a repository: a
// personal repository's own user; for an organization repository, one who
// holds an admin-level role over it (its effective owner, an Organization
// Admin or Owner, an Enterprise Owner or Admin of the organization's
// enterprise) and belongs to the organization or to the repository. An
// Organization Admin may delete a private repository they cannot read.
func CanDeleteRepository(a RepositoryDeletionAuthority) bool {
	if a.Personal {
		return a.SpaceUser
	}
	admin := a.RepositoryOwner || a.OrganizationRole.AtLeast(OrganizationAdmin) ||
		a.EnterpriseRole == EnterpriseOwner || a.EnterpriseRole == EnterpriseAdmin
	belongs := a.OrganizationRole != "" || a.RepositoryMember
	return admin && belongs
}

// CanDeleteOrganization says whether a user may delete an organization: its
// owners, or, for an organization of an enterprise, the enterprise's owners
// alone.
func CanDeleteOrganization(role OrganizationRole, inEnterprise bool, enterprise EnterpriseRole) bool {
	if inEnterprise {
		return enterprise == EnterpriseOwner
	}
	return role == OrganizationOwner
}

// CanDeleteEnterprise says whether a user may delete an enterprise: its
// owners.
func CanDeleteEnterprise(role EnterpriseRole) bool {
	return role == EnterpriseOwner
}

// ConfirmsDeletion says whether the name typed to confirm a deletion is the
// name of what it deletes. Case and surrounding space do not matter.
func ConfirmsDeletion(typed, name string) bool {
	typed = strings.ToLower(strings.TrimSpace(typed))
	return name != "" && typed == strings.ToLower(name)
}

// DeletedSlug is the slug a deleted namespace or enterprise keeps, so that
// its own slug can be used again at once. No slug a user chooses can be one:
// a slug has no underscore, and every ID has one.
func DeletedSlug(id string) string {
	return "deleted-" + id
}

// DeletedRepositoryPurge is what one call of the purge of deleted
// repositories did: in Repository (empty when none is left to purge), it
// deleted Grants blob grants and Blobs blobs no repository holds any more,
// Rows other rows of its content, or one content store (Stores); Purged says
// the repository holds nothing any more, and Left that more is due.
type DeletedRepositoryPurge struct {
	Repository string
	Grants     int
	Blobs      int
	Rows       int
	Stores     int
	Purged     bool
	Left       bool
	// DeletedAt is when the repository was deleted.
	DeletedAt time.Time
}
