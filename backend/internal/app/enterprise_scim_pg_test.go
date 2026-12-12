//go:build postgres

package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// scimFixture is a federation fixture whose organization belongs to the
// enterprise, with SCIM served and a token of the enterprise.
type scimFixture struct {
	federationFixture
	s     *IdentityService
	token domain.SCIMToken
	raw   string
}

func newSCIMFixture(t *testing.T) scimFixture {
	t.Helper()
	f := newFederationFixture(t)
	s := f.team.identity.WithSCIM("https://cxthub.example.test")
	ctx := systemTestContext()
	if err := s.LinkEnterpriseOrganization(ctx, f.team.owner.ID, f.enterprise.ID, f.team.organization.ID, true); err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateSCIMToken(ctx, f.team.owner.ID, f.enterprise.ID, "Okta")
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.AuthenticateSCIM(ctx, f.enterprise.ID, created.Token)
	if err != nil {
		t.Fatal(err)
	}
	return scimFixture{f, s, token, created.Token}
}

func scimUserIn(t *testing.T, body string) domain.SCIMUser {
	t.Helper()
	u, err := domain.ParseSCIMUser([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func scimPatchOps(t *testing.T, ops string) []domain.SCIMPatchOperation {
	t.Helper()
	parsed, err := domain.ParseSCIMPatch([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":` + ops + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// verify runs an OIDC verification of a fresh browser session of user,
// which the provider answers with subject.
func (f scimFixture) verify(t *testing.T, user, subject string) (domain.Session, error) {
	t.Helper()
	ctx := systemTestContext()
	sess, err := f.s.issueSession(ctx, user, "sess_", "web", "browser", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := f.s.BeginOIDC(ctx, user, f.enterprise.ID, sess.Token)
	if err != nil {
		return sess, err
	}
	state := auth.URL[strings.Index(auth.URL, "state=")+len("state="):]
	f.provider.subject = subject
	_, err = f.s.CompleteOIDC(ctx, sess.Token, state, "code")
	return sess, err
}

func scimAuditActions(t *testing.T, f scimFixture) []string {
	t.Helper()
	events, err := f.st.ListEnterpriseAudit(systemTestContext(), f.enterprise.ID, 500)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range events {
		actions = append(actions, e.Action)
	}
	return actions
}

func scimCount(actions []string, action string) int {
	n := 0
	for _, a := range actions {
		if a == action {
			n++
		}
	}
	return n
}

// A person the identity provider provisions joins the enterprise only by a
// verified subject: e-mail and user name never link an account. Linked, the
// account is a member; deactivated, it loses its memberships in the
// enterprise and its organizations, its direct grants on their
// repositories and its CLI and MCP approvals, so neither REST, the CLI nor
// MCP reaches the organization's repository; the account and its sessions
// stay. Reactivation restores the enterprise membership only; deletion
// removes access again and the identity.
func TestPGSCIMProvisionLinkDeprovision(t *testing.T) {
	f := newSCIMFixture(t)
	s, ctx, ep := f.s, systemTestContext(), f.enterprise.ID
	person := f.team.outsider
	// The provider names the person by the e-mail of their CXTHub account:
	// nothing links.
	created, err := s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"`+person.Email+`","externalId":"subject-person",
		"emails":[{"value":"`+person.Email+`","primary":true}],"displayName":"Person"}`))
	if err != nil {
		t.Fatal(err)
	}
	if created.LinkedUserID != "" || !created.Active || created.Version != 1 {
		t.Fatalf("created %+v", created)
	}
	if _, member := s.EnterpriseRoleOf(ctx, ep, person.ID); member {
		t.Fatal("matching e-mail made the person a member")
	}
	if join, err := s.GetSCIMJoin(ctx, person.ID, f.enterprise.Slug); err != nil || join.Member || !join.OIDC || join.EnterpriseID != ep {
		t.Fatalf("join page %+v %v", join, err)
	}
	// Another subject from the provider is refused, and leaves no binding.
	if _, err := f.verify(t, person.ID, "subject-somebody-else"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an unprovisioned subject: %v", err)
	}
	if _, err := f.st.GetFederationIdentity(ctx, ep, "oidc", person.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a refused verification left a binding: %v", err)
	}
	if _, member := s.EnterpriseRoleOf(ctx, ep, person.ID); member {
		t.Fatal("an unprovisioned subject joined")
	}
	// The provisioned subject links and joins.
	browser, err := f.verify(t, person.ID, "subject-person")
	if err != nil {
		t.Fatal(err)
	}
	if role, member := s.EnterpriseRoleOf(ctx, ep, person.ID); !member || role != domain.EnterpriseMember {
		t.Fatalf("the linked account is not a member: %v %v", role, member)
	}
	linked, err := s.GetSCIMUser(ctx, f.token, created.ID)
	if err != nil || linked.LinkedUserID != person.ID || linked.Version != 2 {
		t.Fatalf("linked %+v %v", linked, err)
	}
	// Once no identity waits, a stranger learns nothing of the enterprise.
	if _, err := s.GetSCIMJoin(ctx, f.team.member.ID, f.enterprise.Slug); err != nil {
		t.Fatalf("a member of its organization reads the join page: %v", err)
	}
	// Access: the organization, a direct grant on its repository, and a CLI
	// and an MCP credential approved for the enterprise.
	if err := s.AssignEnterpriseMember(ctx, f.team.owner.ID, ep, f.team.organization.ID, person.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddMember(ctx, domain.Membership{RepositoryID: f.team.repository.ID, UserID: person.ID, Role: domain.RoleMaintainer, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if role, ok := s.RoleOf(ctx, f.team.repository.ID, person.ID); !ok || role != domain.RoleMaintainer {
		t.Fatalf("before: %v %v", role, ok)
	}
	cli, err := s.issueSession(ctx, person.ID, "sess_cli_", "cli", "terminal", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mcp, err := s.IssueMCPTokenPair(ctx, person.ID, "test-mcp")
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := s.GetCredentialAssurances(ctx, person.ID, ep, browser.Token)
	if err != nil || inventory.BrowserProof == nil || len(inventory.Credentials) != 2 {
		t.Fatalf("inventory %+v %v", inventory, err)
	}
	for _, c := range inventory.Credentials {
		if err := s.ApproveCredential(ctx, person.ID, ep, browser.Token, c.ID, *inventory.BrowserProof); err != nil {
			t.Fatal(c.Kind, err)
		}
	}
	// A stale If-Match changes nothing.
	if _, err := s.PatchSCIMUser(ctx, f.token, created.ID, `W/"1"`, scimPatchOps(t, `[{"op":"replace","value":{"active":false}}]`)); !errors.Is(err, domain.ErrSCIMPrecondition) {
		t.Fatalf("a stale If-Match: %v", err)
	}
	// Deactivation, as Okta sends it.
	deactivated, err := s.PatchSCIMUser(ctx, f.token, created.ID, linked.ETag(), scimPatchOps(t, `[{"op":"replace","value":{"active":false}}]`))
	if err != nil {
		t.Fatal(err)
	}
	if deactivated.Active || deactivated.LinkedUserID != person.ID || deactivated.DeprovisionedAt == nil {
		t.Fatalf("deactivated %+v", deactivated)
	}
	if _, member := s.EnterpriseRoleOf(ctx, ep, person.ID); member {
		t.Fatal("still an enterprise member")
	}
	if _, member := s.OrganizationRoleOf(ctx, f.team.organization.ID, person.ID); member {
		t.Fatal("still an organization member")
	}
	if role, ok := s.RoleOf(ctx, f.team.repository.ID, person.ID); ok {
		t.Fatalf("REST, CLI and MCP still reach the repository as %s", role)
	}
	approvals, err := f.st.ListCredentialAssurances(ctx, ep, person.ID)
	if err != nil || len(approvals) != 2 {
		t.Fatalf("approvals %+v %v", approvals, err)
	}
	for _, a := range approvals {
		if a.RevokedAt == nil {
			t.Fatalf("approval %s not revoked", a.CredentialID)
		}
	}
	// The account, its data and its credentials stay; only the access goes.
	if _, err := f.st.GetUser(ctx, person.ID); err != nil {
		t.Fatal("the account was deleted", err)
	}
	if u, err := s.ResolveUser(ctx, cli.Token); err != nil || u.ID != person.ID {
		t.Fatal("the CLI credential was deleted", err)
	}
	if u, err := s.ResolveMCPUser(ctx, mcp.AccessToken); err != nil || u.ID != person.ID {
		t.Fatal("the MCP credential was deleted", err)
	}
	if _, err := f.st.GetFederationIdentity(ctx, ep, "oidc", person.ID); err != nil {
		t.Fatal("the binding was deleted", err)
	}
	actions := scimAuditActions(t, f)
	for action, want := range map[string]int{"enterprise.scim.token_created": 1, "enterprise.scim.user_provisioned": 1, "enterprise.scim.user_linked": 1,
		"enterprise.scim.member_added": 1, "enterprise.scim.user_deactivated": 1, "enterprise.scim.deprovisioned": 1, "enterprise.credential.revoked": 2} {
		if got := scimCount(actions, action); got != want {
			t.Fatalf("%s recorded %d times, want %d: %v", action, got, want, actions)
		}
	}
	orgAudit, err := s.ListOrganizationAudit(ctx, f.team.owner.ID, f.team.organization.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(orgAudit, func(e domain.OrganizationAuditEvent) bool {
		return e.Action == "organization.member.removed" && e.TargetID == person.ID && strings.Contains(e.Reason, "SCIM")
	}) {
		t.Fatal("the organization's audit log does not record the removal")
	}
	view, err := s.GetSCIMView(ctx, f.team.owner.ID, ep)
	if err != nil || len(view.Identities) != 1 || view.Identities[0].State != "deactivated" || len(view.Identities[0].RemainingAccess) != 0 || view.Identities[0].LinkedUser == nil || view.Identities[0].LinkedUser.Email != "" {
		t.Fatalf("view %+v %v", view, err)
	}
	// Reactivation, as Microsoft Entra ID sends it: the enterprise again,
	// not the organization.
	reactivated, err := s.PatchSCIMUser(ctx, f.token, created.ID, "", scimPatchOps(t, `[{"op":"Replace","path":"active","value":"True"}]`))
	if err != nil || !reactivated.Active {
		t.Fatalf("reactivated %+v %v", reactivated, err)
	}
	if _, member := s.EnterpriseRoleOf(ctx, ep, person.ID); !member {
		t.Fatal("reactivation did not restore the enterprise membership")
	}
	if _, member := s.OrganizationRoleOf(ctx, f.team.organization.ID, person.ID); member {
		t.Fatal("reactivation restored an organization membership")
	}
	// Deletion removes the access again, and the identity.
	if err := s.DeleteSCIMUser(ctx, f.token, created.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, member := s.EnterpriseRoleOf(ctx, ep, person.ID); member {
		t.Fatal("deletion left the membership")
	}
	if _, err := s.GetSCIMUser(ctx, f.token, created.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a deleted identity: %v", err)
	}
	if err := s.DeleteSCIMUser(ctx, f.token, created.ID, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a second deletion: %v", err)
	}
	if _, err := f.st.GetUser(ctx, person.ID); err != nil {
		t.Fatal("deletion deleted the account", err)
	}
	actions = scimAuditActions(t, f)
	if scimCount(actions, "enterprise.scim.deprovisioned") != 2 || scimCount(actions, "enterprise.scim.user_deleted") != 1 || scimCount(actions, "enterprise.scim.user_reactivated") != 1 {
		t.Fatalf("audit %v", actions)
	}
}

// An account bound before the identity is provisioned links at once. The
// enterprise's last owner keeps that role, and so does an organization's
// last owner and a repository's creator: deprovisioning records what it
// kept, and settings show it.
func TestPGSCIMLinksAnExistingBindingAndKeepsTheLastOwner(t *testing.T) {
	f := newSCIMFixture(t)
	s, ctx, ep, owner := f.s, systemTestContext(), f.enterprise.ID, f.team.owner
	if _, err := f.verify(t, owner.ID, "subject-owner"); err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"someone@idp.example.test","externalId":"subject-owner"}`))
	if err != nil {
		t.Fatal(err)
	}
	if created.LinkedUserID != owner.ID {
		t.Fatalf("not linked to the bound account: %+v", created)
	}
	if role, _ := s.EnterpriseRoleOf(ctx, ep, owner.ID); role != domain.EnterpriseOwner {
		t.Fatalf("linking changed the owner's role to %s", role)
	}
	if _, err := s.ReplaceSCIMUser(ctx, f.token, created.ID, created.ETag(), scimUserIn(t, `{"userName":"someone@idp.example.test","externalId":"subject-owner","active":false}`)); err != nil {
		t.Fatal(err)
	}
	if role, _ := s.EnterpriseRoleOf(ctx, ep, owner.ID); role != domain.EnterpriseOwner {
		t.Fatal("the last owner was removed")
	}
	if role, _ := s.OrganizationRoleOf(ctx, f.team.organization.ID, owner.ID); role != domain.OrganizationOwner {
		t.Fatal("the organization's last owner was removed")
	}
	actions := scimAuditActions(t, f)
	if got := scimCount(actions, "enterprise.scim.deprovision_kept"); got != 3 {
		t.Fatalf("kept recorded %d times: %v", got, actions)
	}
	view, err := s.GetSCIMView(ctx, owner.ID, ep)
	if err != nil || len(view.Identities) != 1 {
		t.Fatal(view, err)
	}
	remaining := view.Identities[0].RemainingAccess
	if !slices.Contains(remaining, "enterprise:owner") || !slices.Contains(remaining, "organization:"+f.team.organization.Slug+":owner") ||
		!slices.Contains(remaining, "repository:"+f.team.organization.Slug+"/"+f.team.repository.Slug+":creator") {
		t.Fatalf("remaining access %v", remaining)
	}
	// A second identity with the same subject cannot link the same account.
	if _, err := s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"other@idp.example.test","externalId":"subject-owner"}`)); err == nil {
		t.Fatal("a second identity with the same externalId")
	}
}

// Tokens: only owners create and revoke them, an enterprise holds five, a
// token is shown once and stored hashed, works only for its enterprise, and
// a revoked token never works again, not even for a request that was
// authenticated before. userName is unique without regard to case, and an
// identity whose e-mail and user name are a member's never links them.
func TestPGSCIMTokensUniquenessAndEmail(t *testing.T) {
	f := newSCIMFixture(t)
	s, ctx, ep := f.s, systemTestContext(), f.enterprise.ID
	if err := s.UpdateEnterpriseMember(ctx, f.team.owner.ID, ep, f.team.member.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSCIMToken(ctx, f.team.member.ID, ep, "admin"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin created a token: %v", err)
	}
	if _, err := s.GetSCIMView(ctx, f.team.outsider.ID, ep); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an outsider read the settings: %v", err)
	}
	view, err := s.GetSCIMView(ctx, f.team.member.ID, ep)
	if err != nil || !view.Available || len(view.Tokens) != 1 || view.Tokens[0].LastUsedAt == nil || !strings.HasSuffix(view.BaseURL, "/api/v1/scim/v2/enterprises/"+ep) {
		t.Fatalf("an admin's view %+v %v", view, err)
	}
	encoded, _ := json.Marshal(view)
	if strings.Contains(string(encoded), f.raw) || strings.Contains(string(encoded), domain.HashToken(f.raw)) {
		t.Fatal("the view shows the token or its hash")
	}
	for i := 0; i < domain.SCIMActiveTokens-1; i++ {
		if _, err := s.CreateSCIMToken(ctx, f.team.owner.ID, ep, "more"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateSCIMToken(ctx, f.team.owner.ID, ep, "sixth"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a sixth token: %v", err)
	}
	other, err := s.CreateEnterprise(ctx, f.team.owner, "Other", "other-"+domain.NewID("")[:12])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateSCIM(ctx, other.ID, f.raw); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a token of another enterprise: %v", err)
	}
	for _, bad := range []string{"", "Bearer", domain.SCIMTokenPrefix + strings.Repeat("0", 64), f.session.Token} {
		if _, err := s.AuthenticateSCIM(ctx, ep, bad); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("token %q: %v", bad, err)
		}
	}
	// Uniqueness.
	if _, err := s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"`+f.team.member.Email+`","externalId":"subject-a","emails":[{"value":"`+f.team.member.Email+`"}]}`)); err != nil {
		t.Fatal(err)
	}
	var scimErr *domain.SCIMError
	if _, err := s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"`+strings.ToUpper(f.team.member.Email)+`","externalId":"subject-b"}`)); !errors.As(err, &scimErr) || scimErr.Status != 409 || scimErr.Type != "uniqueness" {
		t.Fatalf("a userName differing in case: %v", err)
	}
	if _, err := s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"c","externalId":"subject-a"}`)); !errors.As(err, &scimErr) || scimErr.Status != 409 {
		t.Fatalf("a repeated externalId: %v", err)
	}
	users, total, err := s.ListSCIMUsers(ctx, f.token, domain.SCIMFilter{Attribute: "username", Value: strings.ToUpper(f.team.member.Email)}, 1, 100)
	if err != nil || total != 1 || len(users) != 1 {
		t.Fatalf("filter %v %d %v", users, total, err)
	}
	// The member's e-mail never links them: their own subject differs.
	if _, err := f.verify(t, f.team.member.ID, "subject-member"); err != nil {
		t.Fatal(err)
	}
	if users, _, _ = s.ListSCIMUsers(ctx, f.token, domain.SCIMFilter{Attribute: "externalid", Value: "subject-a"}, 1, 100); len(users) != 1 || users[0].LinkedUserID != "" {
		t.Fatalf("matching e-mail linked the member: %+v", users)
	}
	// Revocation.
	if err := s.RevokeSCIMToken(ctx, f.team.member.ID, ep, f.token.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin revoked a token: %v", err)
	}
	if err := s.RevokeSCIMToken(ctx, f.team.owner.ID, ep, f.token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthenticateSCIM(ctx, ep, f.raw); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a revoked token: %v", err)
	}
	if _, err := s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"late","externalId":"subject-late"}`)); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a request authenticated before the revocation: %v", err)
	}
	if err := s.RevokeSCIMToken(ctx, f.team.owner.ID, ep, f.token.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoking twice: %v", err)
	}
	var revokedBy string
	if err := s.withIdentity(ctx, func(ctx context.Context) error {
		tokens, err := f.st.ListSCIMTokens(ctx, ep)
		for _, t := range tokens {
			if t.ID == f.token.ID {
				revokedBy = t.RevokedBy
			}
		}
		return err
	}); err != nil || revokedBy != f.team.owner.ID {
		t.Fatalf("revoked by %q %v", revokedBy, err)
	}
	actions := scimAuditActions(t, f)
	if scimCount(actions, "enterprise.scim.token_revoked") != 1 || scimCount(actions, "enterprise.scim.token_created") != domain.SCIMActiveTokens {
		t.Fatalf("audit %v", actions)
	}
}
