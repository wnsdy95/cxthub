package domain

import "testing"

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
