package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// IdentityGroupStore keeps the groups an enterprise's identity provider
// names and who is in them. Writes require the identity transaction. There
// is no FS emulation.
type IdentityGroupStore interface {
	IdentityTransactions
	// ListIdentityGroups answers a page of the enterprise's groups of one
	// source in the order they were created, and how many match in all. With
	// members, the page ends before it holds more than
	// domain.SCIMMaxListedMembers of them.
	ListIdentityGroups(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, filter domain.SCIMFilter, offset, limit int, members bool) ([]domain.IdentityGroup, int, error)
	GetIdentityGroup(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, id string, members bool) (domain.IdentityGroup, error)
	// PutIdentityGroup inserts a group (Version 1) or replaces the one stored
	// at Version-1; another stored version is a conflict. added and removed
	// are how its members change; g.Members is not read.
	PutIdentityGroup(ctx context.Context, g domain.IdentityGroup, added, removed []string) error
	DeleteIdentityGroup(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, id string) error
	// RemoveIdentityGroupSubject takes a subject out of every group of the
	// source it is in, and counts a change of each.
	RemoveIdentityGroupSubject(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, subject string, at time.Time) error
	// UnknownSCIMUsers answers the first of ids that are not provisioned
	// identities of the enterprise, at most limit.
	UnknownSCIMUsers(ctx context.Context, enterpriseID string, ids []string, limit int) ([]string, error)
}

// IdentityGroupAccessStore keeps what groups give access to. Writes require
// the identity transaction.
type IdentityGroupAccessStore interface {
	IdentityGroupStore
	ListIdentityGroupMappings(ctx context.Context, enterpriseID string) ([]domain.IdentityGroupMapping, error)
	CreateIdentityGroupMapping(ctx context.Context, m domain.IdentityGroupMapping) error
	DeleteIdentityGroupMapping(ctx context.Context, enterpriseID, id string) error
	// DropIdentityGroupMappingsOf removes an organization's mappings and
	// keeps the memberships they gave, as given by hand. It answers how many
	// people those are.
	DropIdentityGroupMappingsOf(ctx context.Context, organizationID string) (int, error)
	// ForgetIdentityGroupTeam lets the mappings to a team give only its
	// organization, before the team is deleted.
	ForgetIdentityGroupTeam(ctx context.Context, teamID string) error
	// QueueIdentityGroupChange records a change of c.GroupID and queues its
	// people: subjects of the group's source, or everyone in the group when
	// subjects is nil. ends says that they may lose access. It does nothing
	// when the group is not mapped, or nobody of them has an active linked
	// identity, and answers how many it queued.
	QueueIdentityGroupChange(ctx context.Context, c domain.IdentityGroupChange, subjects []string, ends bool) (int, error)
	// QueueIdentityGroupPerson queues one account that a mapped group holds or
	// gave something to.
	QueueIdentityGroupPerson(ctx context.Context, c domain.IdentityGroupChange, userID string, ends bool) (int, error)
	// QueueIdentityGroupOrganization queues everyone with a recorded
	// membership of the organization, also when its group or mapping is gone,
	// and everyone in a group mapped to it.
	QueueIdentityGroupOrganization(ctx context.Context, c domain.IdentityGroupChange, organizationID string) (int, error)
	// IdentityGroupEnterprisesOf names the enterprises where a group gave the
	// account something, or a mapped GitHub team holds its GitHub account.
	IdentityGroupEnterprisesOf(ctx context.Context, userID string) ([]string, error)
	// StepIdentityGroups gives and ends the access of at most limit queued
	// people, those who may lose access first, by the groups as they are now.
	StepIdentityGroups(ctx context.Context, enterpriseID string, limit int, now time.Time) (domain.IdentityGroupStepResult, error)
	// PendingIdentityGroupEnterprises names enterprises with queued people.
	PendingIdentityGroupEnterprises(ctx context.Context, limit int) ([]string, error)
	// GroupManaging names a mapped group that gives the membership now, or
	// answers "" when none does. A provider's group comes before a GitHub team.
	GroupManaging(ctx context.Context, organizationID, teamID, userID string) (string, domain.IdentityGroupSource, error)
	PreviewIdentityGroupMapping(ctx context.Context, m domain.IdentityGroupMapping) (domain.IdentityGroupPreview, error)
	PreviewIdentityGroupUnmapping(ctx context.Context, m domain.IdentityGroupMapping) (domain.IdentityGroupPreview, error)
	ListIdentityGroupChanges(ctx context.Context, enterpriseID string, limit int) ([]domain.IdentityGroupChange, error)
	GetIdentityGroupChange(ctx context.Context, enterpriseID, id string) (domain.IdentityGroupChange, error)
	// RestoreIdentityGroupChange restores at most limit memberships the
	// change ended, in the organizations owner owns. No group ends them until
	// one gives them again.
	RestoreIdentityGroupChange(ctx context.Context, change domain.IdentityGroupChange, owner string, limit int, now time.Time) (domain.IdentityGroupRestored, []domain.IdentityGroupAccess, error)
	ListIdentityGroupStays(ctx context.Context, enterpriseID string, limit int) ([]domain.IdentityGroupStay, error)
	// KeepIdentityGroupStay takes a person off the list of those who stayed.
	KeepIdentityGroupStay(ctx context.Context, enterpriseID, organizationID, teamID, userID string) error
	// ClaimIdentityGroupNotice answers a change that ended the access of at
	// least atLeast people, that is quiet for domain.IdentityGroupQuiet and
	// that nobody was told about, once.
	ClaimIdentityGroupNotice(ctx context.Context, atLeast int, now time.Time) (domain.IdentityGroupChange, bool, error)
	// PruneIdentityGroupChanges deletes changes older than before.
	PruneIdentityGroupChanges(ctx context.Context, before time.Time) (int, error)
	// AppendOrganizationAudits writes many events in one statement.
	AppendOrganizationAudits(ctx context.Context, events []domain.OrganizationAuditEvent) error
}

// GitHubGroupStore keeps the GitHub teams that are mapped to an organization,
// what is known of reading them, and who left an organization by themselves.
// Writes require the identity transaction.
type GitHubGroupStore interface {
	IdentityGroupAccessStore
	// ClaimGitHubGroupSource answers an organization whose mapped GitHub teams
	// are due to be read, and keeps others from it for lease.
	ClaimGitHubGroupSource(ctx context.Context, now time.Time, lease time.Duration) (domain.GitHubGroupSource, bool, error)
	// PutGitHubGroupSource stores what a read found and when the next is due.
	// Without a row it stores nothing.
	PutGitHubGroupSource(ctx context.Context, v domain.GitHubGroupSource, next time.Time) error
	// StartGitHubGroupSource adds the row with an organization's first team.
	StartGitHubGroupSource(ctx context.Context, v domain.GitHubGroupSource, next time.Time) error
	// RestartGitHubGroupSource forgets how long the teams of a restored
	// organization were not read. What ended for that stays ended until a read.
	RestartGitHubGroupSource(ctx context.Context, organizationID string, now time.Time) error
	// ListGitHubGroupSources answers the enterprise's organizations with a
	// mapped GitHub team.
	ListGitHubGroupSources(ctx context.Context, enterpriseID string) ([]domain.GitHubGroupSource, error)
	ListGitHubGroups(ctx context.Context, organizationID string, members bool) ([]domain.IdentityGroup, error)
	// PutGitHubGroup is PutIdentityGroup for a GitHub team.
	PutGitHubGroup(ctx context.Context, g domain.IdentityGroup, added, removed []string) error
	// DeleteGitHubGroup forgets a team, and with an organization's last one how
	// reading them went.
	DeleteGitHubGroup(ctx context.Context, id string) error
	// PreviewGitHubTeam says what mapping a team with these accounts gives.
	PreviewGitHubTeam(ctx context.Context, enterpriseID, organizationID string, accounts []string) (domain.IdentityGroupPreview, error)
	RecordIdentityGroupLeaver(ctx context.Context, organizationID, userID string, now time.Time) error
	// ForgetIdentityGroupLeaver says whether the person was listed.
	ForgetIdentityGroupLeaver(ctx context.Context, organizationID, userID string) (bool, error)
	// ListLeftOrganizations is the organizations an account left by itself and
	// that a GitHub team would add it to again if it came back.
	ListLeftOrganizations(ctx context.Context, userID string) ([]domain.LeftOrganization, error)
	ListIdentityGroupLeavers(ctx context.Context, enterpriseID string, limit int) ([]domain.IdentityGroupLeaver, error)
	// ListUnprovisionedGitHubPeople is who has access through GitHub teams and
	// no provisioned identity, and how many they are in all.
	ListUnprovisionedGitHubPeople(ctx context.Context, enterpriseID string, limit int) ([]domain.UnprovisionedPerson, int, error)
}
