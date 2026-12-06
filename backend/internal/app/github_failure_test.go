package app

import (
	"context"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A connection that does not complete says why: the request the browser came
// back with (unknown, another account's, used), the person's right to the
// space, or what GitHub answered, which reaches the caller unchanged.
func TestGitHubConnectionFailuresSayWhy(t *testing.T) {
	g, _, f, remote := githubFixture(t)
	ctx := context.Background()
	reason := func(err error) domain.GitHubFailureReason { r, _ := domain.GitHubFailureOf(err); return r }

	if _, err := g.Complete(ctx, f.owner.ID, strings.Repeat("x", 43), "code"); reason(err) != domain.GitHubFailureState {
		t.Fatalf("unknown state: %v", err)
	}
	if _, err := g.Complete(ctx, f.owner.ID, "short", "code"); reason(err) != domain.GitHubFailureState {
		t.Fatalf("malformed state: %v", err)
	}
	state := startGitHub(t, g, f.owner.ID, f.organization.NamespaceID)
	if _, err := g.Complete(ctx, f.outsider.ID, state, "code"); reason(err) != domain.GitHubFailureState {
		t.Fatalf("another account: %v", err)
	}
	if _, err := g.Setup(ctx, f.owner.ID, state, 789); reason(err) != domain.GitHubFailureState {
		t.Fatalf("setup of a request that has its installation: %v", err)
	}

	remote.authErr = &domain.GitHubError{Reason: domain.GitHubFailureAppAuth, Status: 401, Err: domain.ErrForbidden}
	if _, err := g.Complete(ctx, f.owner.ID, state, "code"); reason(err) != domain.GitHubFailureAppAuth {
		t.Fatalf("App credentials refused: %v", err)
	}
	// The request was used by that attempt.
	if _, err := g.Complete(ctx, f.owner.ID, state, "code"); reason(err) != domain.GitHubFailureState {
		t.Fatalf("a used request: %v", err)
	}
	remote.authErr = nil

	// Someone who no longer manages the space.
	if err := f.identity.UpdateOrganizationMember(ctx, f.owner.ID, f.organization.ID, f.member.ID, domain.OrganizationAdmin); err != nil {
		t.Fatal(err)
	}
	state = startGitHub(t, g, f.member.ID, f.organization.NamespaceID)
	if err := f.identity.UpdateOrganizationMember(ctx, f.owner.ID, f.organization.ID, f.member.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Complete(ctx, f.member.ID, state, "code"); reason(err) != domain.GitHubFailurePermission {
		t.Fatalf("no longer an admin: %v", err)
	}
}
