package domain

import (
	"errors"
	"fmt"
	"time"
)

// What a group of an identity provider gives access to. An owner maps a
// group to an organization, and to one of its teams if they choose; the
// people in it who are linked to an account become members there, never
// more. A group ends only the memberships it gave, and only when no mapped
// group gives them any more.

// ErrManagedByGroup: a membership that a mapped group gives is not removed
// by hand, because the group would give it again.
var ErrManagedByGroup = errors.New("a group of the identity provider gives this membership: take the person out of the group, or remove the group's mapping")

// ErrManagedByGitHubTeam: a mapped GitHub team gives the membership.
var ErrManagedByGitHubTeam = fmt.Errorf("%w: it is a GitHub team; take the person out of it on GitHub, or remove the team's mapping", ErrManagedByGroup)

const (
	// IdentityGroupMappings is how many targets one group is mapped to.
	IdentityGroupMappings = 20
	// IdentityGroupStep is how many people one identity transaction gives or
	// ends access for: that transaction holds the lock on all identity
	// changes, about half a second where PostgreSQL has a tenth of a CPU.
	IdentityGroupStep = 100
	// IdentityGroupUndo is how long the access a change ended can be
	// restored, and how long the change is listed.
	IdentityGroupUndo = 30 * 24 * time.Hour
	// IdentityGroupChangeWindow is how long changes of one group, with one
	// cause and actor, count as one.
	IdentityGroupChangeWindow = time.Hour
	// IdentityGroupNotice is how many people lose access by one change
	// before the enterprise's owners are told, once nothing was added to it
	// for IdentityGroupQuiet: a provider may send one request per person.
	IdentityGroupNotice = 20
	IdentityGroupQuiet  = 5 * time.Minute
	// IdentityGroupChangesShown is how many changes, and IdentityGroupStaysShown
	// how many people who stayed behind, the settings list.
	IdentityGroupChangesShown = 100
	IdentityGroupStaysShown   = 500
)

// IdentityGroupCause is what changed.
type IdentityGroupCause string

const (
	IdentityGroupMembersChanged IdentityGroupCause = "members"
	IdentityGroupDeleted        IdentityGroupCause = "group_deleted"
	IdentityGroupMappingCreated IdentityGroupCause = "mapping_created"
	IdentityGroupMappingRemoved IdentityGroupCause = "mapping_removed"
	// IdentityGroupIdentity: a person's identity was linked or activated, or
	// the person was added to or removed from the enterprise by hand.
	IdentityGroupIdentity IdentityGroupCause = "identity"
	// IdentityGroupOrganizationRestored: a deleted organization came back,
	// and its groups may have changed meanwhile.
	IdentityGroupOrganizationRestored IdentityGroupCause = "organization_restored"
	// IdentityGroupSourceLost: the service that names the group could not be
	// read for so long that what it gave ended.
	IdentityGroupSourceLost IdentityGroupCause = "source_lost"
	// IdentityGroupAccountUnlinked: a person unlinked their GitHub account.
	IdentityGroupAccountUnlinked IdentityGroupCause = "account_unlinked"
)

// IdentityGroupMapping gives the people of a group membership of an
// organization, and of TeamID when it is set.
type IdentityGroupMapping struct {
	ID             string    `json:"id"`
	EnterpriseID   string    `json:"enterprise_id"`
	GroupID        string    `json:"group_id"`
	OrganizationID string    `json:"organization_id"`
	TeamID         string    `json:"team_id,omitempty"`
	TeamName       string    `json:"team_name,omitempty"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

func ValidateIdentityGroupMappingID(id string) error { return validatePrefixedHexID(id, "idgmap_", 32) }
func ValidateIdentityGroupChangeID(id string) error  { return validatePrefixedHexID(id, "idgchg_", 32) }

// IdentityGroupChange is a change that gave or ended access. Given and Ended
// count people in an organization; Ended also names who can be restored.
type IdentityGroupChange struct {
	ID           string `json:"id"`
	EnterpriseID string `json:"enterprise_id"`
	GroupID      string `json:"group_id"`
	GroupName    string `json:"group_name"`
	MappingID    string `json:"mapping_id,omitempty"`
	// Source is where the group comes from. It decides who an undo skips.
	Source IdentityGroupSource `json:"-"`
	Cause  IdentityGroupCause  `json:"cause"`
	// Actor is who the enterprise's audit log names, Account the account an
	// organization's log does.
	Actor     string    `json:"actor"`
	Account   string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	Given     int       `json:"given"`
	Ended     int       `json:"ended"`
	// Pending: people still wait for it to take effect. It cannot be undone yet.
	Pending bool `json:"pending"`
	// UndoStartedAt is set once an undo restored something. UndoLeft of its
	// UndoTotal memberships are not settled yet.
	UndoStartedAt *time.Time `json:"undo_started_at,omitempty"`
	UndoTotal     int        `json:"undo_total"`
	UndoLeft      int        `json:"undo_left"`
	UndoneAt      *time.Time `json:"undone_at,omitempty"`
	UndoneBy      string     `json:"undone_by,omitempty"`
}

// IdentityGroupAccess is one membership a group gave or ended.
type IdentityGroupAccess struct {
	UserID         string
	OrganizationID string
	TeamID         string
	GroupID        string
	GroupName      string
	Source         IdentityGroupSource
	MappingID      string
	ChangeID       string
	// ByHand: someone gave this team membership, and it ended with the
	// organization's.
	ByHand bool
}

// IdentityGroupStepResult is what one step did. More: people still wait.
type IdentityGroupStepResult struct {
	Given, Ended []IdentityGroupAccess
	More         bool
}

// IdentityGroupStay is a person whose membership was changed by hand and who
// then left the last group that gave it.
type IdentityGroupStay struct {
	OrganizationID string    `json:"organization_id"`
	TeamID         string    `json:"team_id,omitempty"`
	TeamName       string    `json:"team_name,omitempty"`
	UserID         string    `json:"user_id"`
	Role           string    `json:"role"`
	GroupName      string    `json:"group_name"`
	LeftAt         time.Time `json:"left_at"`
	User           *User     `json:"user,omitempty"`
}

// IdentityGroupPreview is what a mapping would change, in people. Joining:
// linked people who are not members yet; Members: those who are; Waiting:
// identities without an account or deactivated. Losing: people who would
// lose the organization; LosingTeam: those who would lose the team only;
// TeamsByHand: team memberships given by hand that would end with it.
type IdentityGroupPreview struct {
	Joining     int `json:"joining"`
	Members     int `json:"members"`
	Waiting     int `json:"waiting"`
	Losing      int `json:"losing"`
	LosingTeam  int `json:"losing_team"`
	TeamsByHand int `json:"teams_by_hand"`
}

// IdentityGroupRestored is what an undo did, in memberships. The others were
// skipped: Already a member, Deactivated by the company (for a GitHub team
// also who left the organization by themselves or unlinked the GitHub account),
// team or organization Gone, or in an organization the owner does Not own. Total and
// Left are of the whole undo, the other counts of one request.
type IdentityGroupRestored struct {
	Organizations int  `json:"organizations"`
	Teams         int  `json:"teams"`
	Already       int  `json:"already"`
	Deactivated   int  `json:"deactivated"`
	Gone          int  `json:"gone"`
	NotOwned      int  `json:"not_owned"`
	Total         int  `json:"total"`
	Left          int  `json:"left"`
	More          bool `json:"more"`
}

const (
	// GitHubGroupRead is how often the mapped GitHub teams of an organization
	// are read, and GitHubGroupRetry how soon again after a read failed.
	GitHubGroupRead  = 5 * time.Minute
	GitHubGroupRetry = time.Minute
	// GitHubGroupUnreachable is how long GitHub may not answer before the
	// teams count as lost.
	GitHubGroupUnreachable = 24 * time.Hour
	// GitHubGroupGrace is how long lost teams still give what they gave.
	GitHubGroupGrace = 7 * 24 * time.Hour
)

// GitHubGroupSource is what is known of reading the mapped GitHub teams of an
// organization. LostAt is set while they cannot be read; EndedAt once what
// they gave ended for that, GitHubGroupGrace later.
type GitHubGroupSource struct {
	OrganizationID string `json:"organization_id"`
	NamespaceID    string `json:"-"`
	// AccountID is the GitHub organization the mapped teams belong to.
	AccountID    int64  `json:"-"`
	EnterpriseID string `json:"-"`
	// MappedBy is the owner whose mapping is the oldest: the organization's
	// log names them for what the teams do.
	MappedBy   string     `json:"-"`
	ReadAt     time.Time  `json:"read_at"`
	LostAt     *time.Time `json:"lost_at,omitempty"`
	LostReason string     `json:"lost_reason,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// EndsAt is when what lost teams gave ends.
func (s GitHubGroupSource) EndsAt() time.Time { return s.LostAt.Add(GitHubGroupGrace) }

// IdentityGroupLeaver is a person who left an organization by themselves.
// GitHub teams do not add them again until they accept an invitation or
// choose to come back.
type IdentityGroupLeaver struct {
	OrganizationID string    `json:"organization_id"`
	UserID         string    `json:"user_id"`
	LeftAt         time.Time `json:"left_at"`
	User           *User     `json:"user,omitempty"`
}

// UnprovisionedPerson has access through GitHub teams, while the enterprise's
// identity provider has not named them.
type UnprovisionedPerson struct {
	UserID          string   `json:"user_id"`
	OrganizationIDs []string `json:"organization_ids"`
	User            *User    `json:"user,omitempty"`
}

// LeftOrganization is an organization a person left by themselves and can come
// back to without an invitation.
type LeftOrganization struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Slug   string    `json:"slug"`
	Logo   string    `json:"logo,omitempty"`
	LeftAt time.Time `json:"left_at"`
}
