package app

import (
	"errors"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// An owner or admin changes the role of a member, and adds nobody: a person
// who is not a member joins only by accepting an invitation, and one who
// declines or whose invitation was revoked stays out.
func TestOrganizationMembersJoinOnlyByAcceptingAnInvitation(t *testing.T) {
	ctx := systemTestContext()
	st := store.NewFSStore(t.TempDir())
	f := makeTeamFixture(t, st)
	s := f.identity
	org := f.organization.ID
	// f.member is a member; make an admin of them to test the admin path too.
	if err := s.ChangeOrganizationMemberRole(ctx, f.owner.ID, org, f.member.ID, domain.OrganizationAdmin); err != nil {
		t.Fatalf("an owner changes a member's role: %v", err)
	}
	for name, actor := range map[string]string{"owner": f.owner.ID, "admin": f.member.ID} {
		for _, subject := range []string{f.outsider.ID, "@" + f.outsider.Username} {
			if err := s.ChangeOrganizationMemberRole(ctx, actor, org, subject, domain.OrganizationMember); !errors.Is(err, domain.ErrInvitationRequired) {
				t.Fatalf("an %s added %s directly: %v", name, subject, err)
			}
		}
	}
	// Someone without a say in the organization is refused before anything
	// about the person is said.
	if err := s.ChangeOrganizationMemberRole(ctx, f.outsider.ID, org, f.owner.ID, domain.OrganizationMember); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an outsider: %v", err)
	}
	if _, member := s.OrganizationRoleOf(ctx, org, f.outsider.ID); member {
		t.Fatal("a refused add made a member")
	}
	invite := func() CollaborationInvitation {
		t.Helper()
		i, err := s.CreateCollaborationInvitation(ctx, f.owner.ID, "organization", org, "@"+f.outsider.Username, domain.OrganizationMember, 7)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	// Declined: still not a member.
	if _, err := s.ActOnCollaborationInvitation(ctx, f.outsider.ID, invite().ID, "decline"); err != nil {
		t.Fatal(err)
	}
	if _, member := s.OrganizationRoleOf(ctx, org, f.outsider.ID); member {
		t.Fatal("a declined invitation made a member")
	}
	// Revoked by the inviter: it can no longer be accepted.
	revoked := invite()
	if _, err := s.ActOnCollaborationInvitation(ctx, f.owner.ID, revoked.ID, "revoke"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActOnCollaborationInvitation(ctx, f.outsider.ID, revoked.ID, "accept"); err == nil {
		t.Fatal("a revoked invitation was accepted")
	}
	if _, member := s.OrganizationRoleOf(ctx, org, f.outsider.ID); member {
		t.Fatal("a revoked invitation made a member")
	}
	// Accepted: a member, whose role an owner then changes directly.
	if _, err := s.ActOnCollaborationInvitation(ctx, f.outsider.ID, invite().ID, "accept"); err != nil {
		t.Fatal(err)
	}
	if role, member := s.OrganizationRoleOf(ctx, org, f.outsider.ID); !member || role != domain.OrganizationMember {
		t.Fatalf("an accepted invitation: %v %v", role, member)
	}
	if err := s.ChangeOrganizationMemberRole(ctx, f.owner.ID, org, f.outsider.ID, domain.OrganizationAdmin); err != nil {
		t.Fatalf("a member's role after they joined: %v", err)
	}
}
