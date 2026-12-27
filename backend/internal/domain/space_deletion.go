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

// DeletionAccount is what an account holds over a deletion: live roles in
// what stays, and the roles it had in what was deleted.
type DeletionAccount struct {
	DeletionID       string
	UserID           string
	OrganizationRole OrganizationRole
	EnterpriseRole   EnterpriseRole
	RepositoryRole   MemberRole
	// Personal is the user of the personal space of a repository.
	Personal bool
	// InEnterprise is a deletion that belongs to an enterprise.
	InEnterprise bool
}

// MayDecideDeletion says whether an account may see a deletion and restore
// it: whoever could have deleted it.
func (a DeletionAccount) MayDecideDeletion(kind SpaceKind) bool {
	switch kind {
	case SpaceRepository:
		return a.Personal || CanDeleteRepository(RepositoryDeletionAuthority{
			RepositoryOwner:  a.RepositoryRole == RoleOwner || a.OrganizationRole == OrganizationOwner,
			OrganizationRole: a.OrganizationRole, EnterpriseRole: a.EnterpriseRole, RepositoryMember: a.RepositoryRole != "",
		})
	case SpaceOrganization:
		return CanDeleteOrganization(a.OrganizationRole, a.InEnterprise, a.EnterpriseRole)
	case SpaceEnterprise:
		return CanDeleteEnterprise(a.EnterpriseRole)
	}
	return false
}

// MayDeleteForGood says whether an account may delete a deletion for good
// once its three months are over: whoever could have deleted it. That is an
// admin too for a repository, and only an owner for an organization or
// enterprise.
func (a DeletionAccount) MayDeleteForGood(kind SpaceKind) bool { return a.MayDecideDeletion(kind) }

// Owns says whether the account is told about a deletion by e-mail and may
// ask the operator to delete it for good earlier: of those who may restore
// it, the owners.
func (a DeletionAccount) Owns(kind SpaceKind) bool {
	return a.MayDecideDeletion(kind) && (a.Personal || a.RepositoryRole == RoleOwner || a.OrganizationRole == OrganizationOwner || a.EnterpriseRole == EnterpriseOwner)
}

// DeletionName is one name a restore needs, and whether another took it.
type DeletionName struct {
	ID    string    `json:"id"`
	Kind  SpaceKind `json:"kind"`
	Name  string    `json:"name"`
	Taken bool      `json:"taken"`
}

// DeletionPerson is an account a restore brings back.
type DeletionPerson struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}

// DeletionHold is a legal hold that keeps a deletion.
type DeletionHold struct {
	RepositoryID string `json:"repository_id"`
	EnterpriseID string `json:"enterprise_id"`
}

// DeletionDetail is a deletion with what it holds.
type DeletionDetail struct {
	ID            string           `json:"id"`
	Kind          SpaceKind        `json:"kind"`
	SubjectID     string           `json:"subject_id"`
	Name          string           `json:"name"`
	DeletedBy     string           `json:"deleted_by"`
	DeletedAt     time.Time        `json:"deleted_at"`
	State         string           `json:"state"`
	Bare          bool             `json:"bare"`
	ParentDeleted bool             `json:"parent_deleted"`
	Names         []DeletionName   `json:"names"`
	People        []DeletionPerson `json:"people"`
	Holds         []DeletionHold   `json:"holds"`
}

// WaitingDeletion is a deletion nobody decided about yet. Waived is content
// left out of the storage count, Held a legal hold on it.
type WaitingDeletion struct {
	SpaceDeletion
	Waived bool
	Held   bool
	// Above is what became of the space it belongs to.
	Above DeletionAbove
}

// ArchivedCreation is something deleted that hung on an account that left: a
// repository it created, now Heir's, or, with Heir "", what it keeps: a
// repository nobody else can own, or an organization it is the last owner of.
type ArchivedCreation struct {
	Kind SpaceKind
	ID   string
	Heir string
}

// DeletionAbove is what became of the space a deletion belongs to: nothing,
// or it is deleted and waits itself, or it is deleted for good.
type DeletionAbove string

const (
	DeletionAboveWaits DeletionAbove = "waiting"
	DeletionAboveGone  DeletionAbove = "gone"
)

// DeletionCause is why a deletion is deleted for good.
type DeletionCause string

const (
	DeletionRequested  DeletionCause = "request"
	DeletionByOperator DeletionCause = "operator"
	DeletionExpired    DeletionCause = "expired"
	// DeletionWithParent is one inside a space that is deleted for good.
	DeletionWithParent DeletionCause = "parent"
)

// DeletionMailKind is what an e-mail about a deletion says: that it was
// deleted, that it can be deleted for good, that this happens by itself in a
// month, or that it happens now.
type DeletionMailKind string

const (
	DeletionMailDeleted DeletionMailKind = "deleted"
	DeletionMailReady   DeletionMailKind = "ready"
	DeletionMailLast    DeletionMailKind = "last"
	DeletionMailFinal   DeletionMailKind = "final"
)

// DeletionEmail is one of them to one owner. Its message is frozen when it
// is queued.
type DeletionEmail struct {
	DeletionID  string
	Kind        DeletionMailKind
	RecipientID string
	Message     EmailMessage
	EmailDelivery
}

// DeletionMail is what became of the last e-mail of one kind to one owner.
type DeletionMail struct {
	RecipientID string
	Address     string
	QueuedAt    time.Time
	// Open is one that may still go out.
	Open       bool
	AcceptedAt *time.Time
	// Outcome is empty while the provider has not told it.
	Outcome EmailOutcomeKind
}

// DeletionNoticeAgain is how long after a last notice that never went out, or
// failed for a reason that is not the address, it is sent again.
const DeletionNoticeAgain = 30 * 24 * time.Hour

// DeletionNoticeDue says whether an owner is sent the last notice (again) at
// this address, after the mails before. An address that refused one gets no
// other: that would not reach anybody, and costs our sender its reputation.
func DeletionNoticeDue(before []DeletionMail, recipientID, address string, now time.Time) bool {
	for _, m := range before {
		if m.RecipientID != recipientID {
			continue
		}
		if m.Outcome.AddressRefused() {
			return m.Address != address
		}
		return !m.Open && now.Sub(m.QueuedAt) >= DeletionNoticeAgain
	}
	return true
}

// DeletionNotice are the moments DeletionEnds counts from: when the first
// notice that arrived, as far as we know, was queued and accepted. Without one
// there are none.
func DeletionNotice(mails []DeletionMail) []time.Time {
	var first *DeletionMail
	for i, m := range mails {
		if m.AcceptedAt != nil && !m.Outcome.NotArrived() && (first == nil || m.AcceptedAt.Before(*first.AcceptedAt)) {
			first = &mails[i]
		}
	}
	if first == nil {
		return nil
	}
	return []time.Time{first.QueuedAt, *first.AcceptedAt}
}

// ErrDeletionTooEarly is a final deletion before the grace ends.
var ErrDeletionTooEarly = errors.New("this cannot be deleted for good yet")

// ErrDeletionHeld is a final deletion a legal hold refuses.
var ErrDeletionHeld = errors.New("a legal hold keeps this; release it first")

// ErrDeletionDecided is a deletion restored or deleted for good already.
var ErrDeletionDecided = errors.New("this was restored or is being deleted for good already")

// ErrDeletionNameTaken is a restore under a name another took.
var ErrDeletionNameTaken = errors.New("another repository, organization, enterprise or user took a name; choose others")

// ErrDeletionNoOwner is a restore that brings no owner back.
var ErrDeletionNoOwner = errors.New("at least one owner must come back")

// ErrDeletionParent is a restore into a space that is deleted itself.
var ErrDeletionParent = errors.New("the organization or enterprise this belongs to is deleted; restore that first")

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
