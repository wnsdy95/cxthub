package domain

import (
	"slices"
	"testing"
	"time"
)

// Who may delete a repository: every organization role, enterprise role and
// repository standing, alone and together.
func TestCanDeleteRepositoryMatrix(t *testing.T) {
	for _, c := range []struct {
		name string
		a    RepositoryDeletionAuthority
		want bool
	}{
		{"personal: its user", RepositoryDeletionAuthority{Personal: true, SpaceUser: true}, true},
		{"personal: a member with the owner role", RepositoryDeletionAuthority{Personal: true, RepositoryOwner: true, RepositoryMember: true}, false},
		{"personal: anyone else", RepositoryDeletionAuthority{Personal: true}, false},
		{"organization owner", RepositoryDeletionAuthority{OrganizationRole: OrganizationOwner, RepositoryOwner: true}, true},
		{"organization admin who cannot read it", RepositoryDeletionAuthority{OrganizationRole: OrganizationAdmin}, true},
		{"organization member", RepositoryDeletionAuthority{OrganizationRole: OrganizationMember}, false},
		{"organization member who owns the repository", RepositoryDeletionAuthority{OrganizationRole: OrganizationMember, RepositoryOwner: true, RepositoryMember: true}, true},
		{"organization member with a lower repository role", RepositoryDeletionAuthority{OrganizationRole: OrganizationMember, RepositoryMember: true}, false},
		{"repository owner outside the organization", RepositoryDeletionAuthority{RepositoryOwner: true, RepositoryMember: true}, true},
		{"repository member outside the organization", RepositoryDeletionAuthority{RepositoryMember: true}, false},
		{"enterprise owner who joined the organization", RepositoryDeletionAuthority{EnterpriseRole: EnterpriseOwner, OrganizationRole: OrganizationMember}, true},
		{"enterprise owner who did not join", RepositoryDeletionAuthority{EnterpriseRole: EnterpriseOwner}, false},
		{"enterprise admin who joined the organization", RepositoryDeletionAuthority{EnterpriseRole: EnterpriseAdmin, OrganizationRole: OrganizationMember}, true},
		{"enterprise admin who did not join", RepositoryDeletionAuthority{EnterpriseRole: EnterpriseAdmin}, false},
		{"enterprise admin who is only a repository member", RepositoryDeletionAuthority{EnterpriseRole: EnterpriseAdmin, RepositoryMember: true}, true},
		{"enterprise member who joined the organization", RepositoryDeletionAuthority{EnterpriseRole: EnterpriseMember, OrganizationRole: OrganizationMember}, false},
		{"outsider", RepositoryDeletionAuthority{}, false},
	} {
		if got := CanDeleteRepository(c.a); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Who may delete an organization: its owners; for an organization of an
// enterprise, the enterprise's owners alone, not its own.
func TestCanDeleteOrganizationMatrix(t *testing.T) {
	roles := []OrganizationRole{"", OrganizationMember, OrganizationAdmin, OrganizationOwner}
	enterpriseRoles := []EnterpriseRole{"", EnterpriseMember, EnterpriseAdmin, EnterpriseOwner}
	for _, role := range roles {
		for _, enterprise := range enterpriseRoles {
			if got, want := CanDeleteOrganization(role, false, enterprise), role == OrganizationOwner; got != want {
				t.Errorf("not in an enterprise, %q / enterprise %q: %v, want %v", role, enterprise, got, want)
			}
			if got, want := CanDeleteOrganization(role, true, enterprise), enterprise == EnterpriseOwner; got != want {
				t.Errorf("in an enterprise, %q / enterprise %q: %v, want %v", role, enterprise, got, want)
			}
		}
	}
	if CanDeleteOrganization(OrganizationOwner, true, "") {
		t.Fatal("the owner of an organization of an enterprise may delete it")
	}
}

// Who may delete an enterprise: its owners.
func TestCanDeleteEnterpriseMatrix(t *testing.T) {
	for role, want := range map[EnterpriseRole]bool{"": false, EnterpriseMember: false, EnterpriseAdmin: false, EnterpriseOwner: true} {
		if got := CanDeleteEnterprise(role); got != want {
			t.Errorf("%q: %v, want %v", role, got, want)
		}
	}
}

// Who may delete for good what was deleted, and who is told by e-mail: for a
// repository its admins may but are not told, for the rest both are owners.
func TestDeletionAccountMatrix(t *testing.T) {
	for _, c := range []struct {
		name        string
		kind        SpaceKind
		a           DeletionAccount
		final, told bool
	}{
		{"repository: the user of the personal space", SpaceRepository, DeletionAccount{Personal: true}, true, true},
		{"repository: its owner", SpaceRepository, DeletionAccount{RepositoryRole: RoleOwner}, true, true},
		{"repository: organization owner", SpaceRepository, DeletionAccount{OrganizationRole: OrganizationOwner}, true, true},
		{"repository: organization admin", SpaceRepository, DeletionAccount{OrganizationRole: OrganizationAdmin}, true, false},
		{"repository: enterprise owner in the organization", SpaceRepository, DeletionAccount{OrganizationRole: OrganizationMember, EnterpriseRole: EnterpriseOwner, InEnterprise: true}, true, true},
		{"repository: enterprise admin in the organization", SpaceRepository, DeletionAccount{OrganizationRole: OrganizationMember, EnterpriseRole: EnterpriseAdmin, InEnterprise: true}, true, false},
		{"repository: enterprise admin outside the organization", SpaceRepository, DeletionAccount{EnterpriseRole: EnterpriseAdmin, InEnterprise: true}, false, false},
		{"repository: maintainer", SpaceRepository, DeletionAccount{OrganizationRole: OrganizationMember, RepositoryRole: RoleMaintainer}, false, false},
		{"repository: member", SpaceRepository, DeletionAccount{OrganizationRole: OrganizationMember, RepositoryRole: RoleMember}, false, false},
		{"organization: owner", SpaceOrganization, DeletionAccount{OrganizationRole: OrganizationOwner}, true, true},
		{"organization: admin", SpaceOrganization, DeletionAccount{OrganizationRole: OrganizationAdmin}, false, false},
		{"organization in an enterprise: enterprise owner", SpaceOrganization, DeletionAccount{EnterpriseRole: EnterpriseOwner, InEnterprise: true}, true, true},
		{"organization in an enterprise: enterprise admin", SpaceOrganization, DeletionAccount{EnterpriseRole: EnterpriseAdmin, OrganizationRole: OrganizationAdmin, InEnterprise: true}, false, false},
		{"enterprise: owner", SpaceEnterprise, DeletionAccount{EnterpriseRole: EnterpriseOwner, InEnterprise: true}, true, true},
		{"enterprise: admin", SpaceEnterprise, DeletionAccount{EnterpriseRole: EnterpriseAdmin, InEnterprise: true}, false, false},
	} {
		if final, told := c.a.MayDeleteForGood(c.kind), c.a.Owns(c.kind); final != c.final || told != c.told {
			t.Errorf("%s: may delete for good %v, is told %v, want %v and %v", c.name, final, told, c.final, c.told)
		}
	}
}

func TestConfirmsDeletion(t *testing.T) {
	for _, c := range []struct {
		typed, name string
		want        bool
	}{
		{"acme/api", "acme/api", true},
		{" Acme/API ", "acme/api", true},
		{"acme/ap", "acme/api", false},
		{"", "acme/api", false},
		{"", "", false},
	} {
		if got := ConfirmsDeletion(c.typed, c.name); got != c.want {
			t.Errorf("%q for %q: %v", c.typed, c.name, got)
		}
	}
	if slug := DeletedSlug("ns_0123456789abcdef0123456789abcdef"); ValidNamespaceSlug(slug) {
		t.Fatalf("a deleted slug %q can be chosen", slug)
	}
}

// The notice that counts is the first that arrived: not one nobody accepted,
// and not one that bounced.
func TestDeletionNotice(t *testing.T) {
	at := time.Date(2027, time.November, 17, 10, 0, 0, 0, time.UTC)
	mail := func(queued, accepted int, outcome EmailOutcomeKind) DeletionMail {
		m := DeletionMail{QueuedAt: at.Add(time.Duration(queued) * time.Hour), Outcome: outcome}
		if accepted > 0 {
			then := at.Add(time.Duration(accepted) * time.Hour)
			m.AcceptedAt = &then
		}
		return m
	}
	for _, c := range []struct {
		name  string
		mails []DeletionMail
		want  []int
	}{
		{"none", nil, nil},
		{"not accepted", []DeletionMail{mail(0, 0, "")}, nil},
		{"bounced", []DeletionMail{mail(0, 1, EmailBounced)}, nil},
		{"the first of three that arrived", []DeletionMail{mail(3, 5, ""), mail(1, 2, EmailDelivered), mail(1, 4, "")}, []int{1, 2}},
		{"after one that bounced", []DeletionMail{mail(0, 1, EmailBounced), mail(3, 5, "")}, []int{3, 5}},
	} {
		var want []time.Time
		for _, hours := range c.want {
			want = append(want, at.Add(time.Duration(hours)*time.Hour))
		}
		if got := DeletionNotice(c.mails); !slices.EqualFunc(got, want, time.Time.Equal) || (got == nil) != (want == nil) {
			t.Errorf("%s: %v, want %v", c.name, got, want)
		}
	}
}
