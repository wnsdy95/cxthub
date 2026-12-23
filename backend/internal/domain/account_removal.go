package domain

import (
	"strings"
	"time"
)

// An account that is deleted keeps its row, emptied: many rows of other
// people's history name its ID, which is the identity provider's and leads
// to nobody once the account is deleted there.
const (
	// DeletedAccountName is what everybody sees in place of the name.
	DeletedAccountName = "Deleted account"

	deletedAccountHandlePrefix = "deleted-"
	deletedAccountHandleRandom = 8

	// AccountRemovalWait is how long after its deletion at the identity
	// provider an account is emptied here: a sign-in token stays valid for
	// up to an hour, and a sign-in writes the address and name back.
	AccountRemovalWait = 2 * time.Hour
	// AccountRemovalAnswerDays is how many days after the request the person
	// must have been told what became of it.
	AccountRemovalAnswerDays = 10
)

// NewDeletedAccountHandle answers a handle for an emptied account.
func NewDeletedAccountHandle() string {
	return NewID(deletedAccountHandlePrefix)[:len(deletedAccountHandlePrefix)+deletedAccountHandleRandom]
}

// DeletedAccountHandle says whether a slug looks like the handle of an
// emptied account. Nobody can claim one.
func DeletedAccountHandle(slug string) bool {
	rest, found := strings.CutPrefix(slug, deletedAccountHandlePrefix)
	return found && len(rest) == deletedAccountHandleRandom && !strings.Contains(rest, "-")
}

// AccountRemoved says whether the account was deleted: its row is emptied
// and must not be filled again.
func (u User) AccountRemoved() bool {
	return u.Email == "" && DeletedAccountHandle(u.Username)
}

// AccountRemovalSpace is a space or repository that the deletion of an
// account concerns. OtherPeople have access to it besides the person.
type AccountRemovalSpace struct {
	ID          string    `json:"id"`
	Kind        SpaceKind `json:"kind"`
	Name        string    `json:"name"`
	OtherPeople int       `json:"other_people"`
}

// AccountRemovalSubscription is a subscription that ends with an account:
// one the person pays for, or one of the person's own space.
type AccountRemovalSubscription struct {
	BillingSubscription `json:"-"`
	ID                  string        `json:"id"`
	Subject             string        `json:"subject"`
	Status              BillingStatus `json:"status"`
	// Own is one of the person's personal space or its repositories, which
	// ends at once. Another space keeps its plan until PaidUntil.
	Own       bool       `json:"own_space"`
	PaidUntil *time.Time `json:"paid_until,omitempty"`
}

// AccountRemovalRows counts rows of one kind of data.
type AccountRemovalRows struct {
	What  string `json:"what"`
	Count int64  `json:"count"`
}

// AccountRemoval is what the deletion of an account does.
type AccountRemoval struct {
	User User `json:"-"`
	// OnlyOwnerOf and OrganizationRepositories refuse it: the person hands
	// them over or deletes them first.
	OnlyOwnerOf              []AccountRemovalSpace `json:"only_owner_of"`
	OrganizationRepositories []AccountRemovalSpace `json:"creator_of_organization_repositories"`
	// PersonalRepositories are deleted for good.
	PersonalRepositories []AccountRemovalSpace        `json:"personal_repositories"`
	Subscriptions        []AccountRemovalSubscription `json:"subscriptions"`
	Deleted              []AccountRemovalRows         `json:"deleted"`
	Kept                 []AccountRemovalRows         `json:"kept_with_the_bare_account_id"`
	// NamespaceID is the personal space, and OrganizationIDs and
	// EnterpriseIDs what the person is a member of.
	NamespaceID     string   `json:"-"`
	OrganizationIDs []string `json:"-"`
	EnterpriseIDs   []string `json:"-"`
}
