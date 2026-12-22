//go:build postgres

package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// requireEveryFieldPG fails for a field of a record that is still empty. The
// tests below store a value in every column, so an empty field is one that a
// read left out, such as a field added to the type but not to a query.
func requireEveryFieldPG(t *testing.T, read string, record any) {
	t.Helper()
	value := reflect.ValueOf(record)
	for i := range value.NumField() {
		if value.Field(i).IsZero() {
			t.Errorf("%s left %s.%s empty", read, value.Type().Name(), value.Type().Field(i).Name)
		}
	}
}

func recordColumnsUserPG(t *testing.T, ctx context.Context, st *PostgresStore) domain.User {
	t.Helper()
	user := domain.User{ID: domain.NewID("user_"), Email: "columns@example.test", Name: "Columns", Username: domain.NewID("columns")}
	if err := st.UpsertUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	return user
}

func TestPGRepositoryReadsFillEveryField(t *testing.T) {
	st, ctx := chunkReusePG(t)
	owner := recordColumnsUserPG(t, ctx, st)
	now := time.Now().UTC().Truncate(time.Microsecond)
	organization := domain.Organization{ID: domain.NewID("ent_"), NamespaceID: domain.NewID("ns_"), Name: "Columns", Slug: "columns-" + domain.NewID("")[:8], CreatedBy: owner.ID, CreatedAt: now}
	policy := domain.DefaultOrganizationPolicy(organization.ID)
	policy.UpdatedBy, policy.UpdatedAt = owner.ID, now
	audit := func(action, kind, target string) domain.OrganizationAuditEvent {
		return domain.OrganizationAuditEvent{ID: domain.NewID("aud_"), OrganizationID: organization.ID, ActorID: owner.ID, Action: action, TargetType: kind, TargetID: target, CreatedAt: now}
	}
	if err := st.CreateOrganization(ctx, organization,
		domain.Namespace{ID: organization.NamespaceID, Slug: organization.Slug, Kind: domain.NamespaceOrganization, OrganizationID: organization.ID, CreatedAt: now},
		domain.OrganizationMembership{OrganizationID: organization.ID, UserID: owner.ID, Role: domain.OrganizationOwner, CreatedAt: now}, policy,
		audit("organization.created", "organization", organization.ID)); err != nil {
		t.Fatal(err)
	}
	synced := now.Add(-time.Hour)
	// Every value is its own, so that two columns read in the wrong order
	// show as a difference.
	want := domain.Repository{ID: domain.NewID("ws_"), Name: "Every column", OwnerID: owner.ID, Slug: "every-column", OwnerUsername: organization.Slug,
		OwnerNamespaceID: organization.NamespaceID, Visibility: domain.VisibilityPublic, PublicRole: "puller", SecretsPolicy: "owner", SettingsPolicy: "members",
		GHVisibilitySync: true, GHSyncedAt: &synced, Archived: true, ReplacedReportRetentionDays: 45, WebhookURL: "https://hooks.example.test/columns", CreatedAt: now}
	if err := st.CreateRepository(ctx, want); err != nil {
		t.Fatal(err)
	}
	// CreateRepository leaves the time to the database.
	if _, err := st.pool.Exec(ctx, `UPDATE repositories SET created_at=$2 WHERE id=$1`, want.ID, want.CreatedAt); err != nil {
		t.Fatal(err)
	}
	only := func(list []domain.Repository, err error) (domain.Repository, error) {
		if err != nil || len(list) != 1 {
			t.Fatalf("listed %d repositories, want 1: %v", len(list), err)
		}
		return list[0], nil
	}
	for name, read := range map[string]func() (domain.Repository, error){
		"GetRepository":       func() (domain.Repository, error) { return st.GetRepository(ctx, want.ID) },
		"GetRepositoryByPath": func() (domain.Repository, error) { return st.GetRepositoryByPath(ctx, want.OwnerUsername, want.Slug) },
		"GetRepositoryByNamespacePath": func() (domain.Repository, error) {
			return st.GetRepositoryByNamespacePath(ctx, want.OwnerNamespaceID, want.Slug)
		},
		"ListRepositoriesForUser": func() (domain.Repository, error) { return only(st.ListRepositoriesForUser(ctx, owner.ID)) },
		"ListRepositoriesForNamespace": func() (domain.Repository, error) {
			return only(st.ListRepositoriesForNamespace(ctx, want.OwnerNamespaceID))
		},
	} {
		got, err := read()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		requireEveryFieldPG(t, name, got)
		if got.GHSyncedAt == nil || !got.GHSyncedAt.Equal(synced) || !got.CreatedAt.Equal(want.CreatedAt) {
			t.Errorf("%s times = %v, %v", name, got.GHSyncedAt, got.CreatedAt)
		}
		got.GHSyncedAt, got.CreatedAt = want.GHSyncedAt, want.CreatedAt
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}

	// The columns an old row leaves NULL read as empty values.
	if _, err := st.pool.Exec(ctx, `UPDATE repositories SET slug=NULL, owner_username=NULL, owner_namespace_id=NULL, gh_synced_at=NULL, public_role=NULL, replaced_report_retention_days=NULL WHERE id=$1`, want.ID); err != nil {
		t.Fatal(err)
	}
	empty := want
	empty.Slug, empty.OwnerUsername, empty.OwnerNamespaceID, empty.GHSyncedAt, empty.PublicRole, empty.ReplacedReportRetentionDays = "", "", "", nil, "", 0
	got, err := st.GetRepository(ctx, want.ID)
	got.CreatedAt = want.CreatedAt
	if err != nil || !reflect.DeepEqual(got, empty) {
		t.Errorf("a row with NULL columns = %+v, %v", got, err)
	}
}

func TestPGSessionReadsFillEveryField(t *testing.T) {
	st, ctx := chunkReusePG(t)
	owner := recordColumnsUserPG(t, ctx, st)
	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	grant := domain.OAuthGrant{ID: domain.NewID("grant_"), UserID: owner.ID, ClientID: "client-label", Resource: "https://mcp.example.test", CreatedAt: expires.Add(-time.Hour), ExpiresAt: expires}
	if err := st.WithinIdentity(ctx, func(ctx context.Context) error { return st.CreateOAuthGrant(ctx, grant) }); err != nil {
		t.Fatal(err)
	}
	want := domain.Session{Token: domain.HashToken(domain.NewID("mcp_")), UserID: owner.ID, GrantID: grant.ID, Hint: "hint1234", Kind: "mcp_access", Label: grant.ClientID, ExpiresAt: expires}
	if err := st.CreateSession(ctx, want); err != nil {
		t.Fatal(err)
	}
	check := func(name string, got domain.Session, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		requireEveryFieldPG(t, name, got)
		if !got.ExpiresAt.Equal(want.ExpiresAt) {
			t.Errorf("%s expires at %v, want %v", name, got.ExpiresAt, want.ExpiresAt)
		}
		// The database gives these two; every read must agree on them.
		if want.CredentialID == "" {
			want.CredentialID, want.CreatedAt = got.CredentialID, got.CreatedAt
		}
		got.ExpiresAt = want.ExpiresAt
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
	got, err := st.GetSession(ctx, want.Token)
	check("GetSession", got, err)
	list, err := st.ListSessionsForUser(ctx, owner.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListSessionsForUser = %d sessions, %v", len(list), err)
	}
	check("ListSessionsForUser", list[0], nil)
	got, err = st.ConsumeSession(ctx, want.Token, want.Kind, want.Label)
	check("ConsumeSession", got, err)

	// A session stored in plain text belongs to no grant, and moves to its
	// hash with everything else as it was.
	plain := domain.NewID("sess_")
	old := domain.Session{Token: plain, UserID: owner.ID, Hint: "old-hint", Kind: "web", Label: "old label", ExpiresAt: expires}
	if err := st.CreateSession(ctx, old); err != nil {
		t.Fatal(err)
	}
	before, err := st.GetSession(ctx, plain)
	if err != nil {
		t.Fatal(err)
	}
	before.Token, before.Hint = domain.HashToken(plain), domain.TokenHint(plain)
	moved, err := st.MigrateSession(ctx, plain)
	if err != nil || !reflect.DeepEqual(moved, before) {
		t.Errorf("MigrateSession = %+v, %v, want %+v", moved, err, before)
	}
}

func TestPGInviteReadsFillEveryField(t *testing.T) {
	st, ctx := chunkReusePG(t)
	repository, _ := authorityScopeRepositoryPG(t, ctx, st)
	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	want := domain.Invite{Token: domain.NewID("inv_"), RepositoryID: repository.ID, Email: "invited@example.test", Role: domain.RoleMember, Status: domain.InvitePending, CreatedBy: repository.OwnerID, ExpiresAt: &expires}
	if err := st.CreateInvite(ctx, want); err != nil {
		t.Fatal(err)
	}
	one, err := st.GetInvite(ctx, want.Token)
	if err != nil {
		t.Fatal(err)
	}
	list, err := st.ListInvites(ctx, repository.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListInvites = %d invites, %v", len(list), err)
	}
	for name, got := range map[string]domain.Invite{"GetInvite": one, "ListInvites": list[0]} {
		requireEveryFieldPG(t, name, got)
		if got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) || !got.CreatedAt.Equal(one.CreatedAt) {
			t.Errorf("%s times = %v, %v", name, got.ExpiresAt, got.CreatedAt)
		}
		got.ExpiresAt, got.CreatedAt = want.ExpiresAt, want.CreatedAt
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
}
