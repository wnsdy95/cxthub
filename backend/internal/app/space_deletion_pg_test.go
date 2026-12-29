//go:build postgres

package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type spaceDeletionFixture struct {
	t   *testing.T
	ctx context.Context
	s   *IdentityService
	st  *store.PostgresStore
	db  *pgxpool.Pool
}

func newSpaceDeletionPG(t *testing.T) *spaceDeletionFixture {
	t.Helper()
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	db, err := pgxpool.New(ctx, collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return &spaceDeletionFixture{t: t, ctx: ctx, s: NewIdentityService(nil, st), st: st, db: db}
}

func (f *spaceDeletionFixture) user(name string) domain.User {
	f.t.Helper()
	suffix := domain.NewID("")[:10]
	u := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
	if err := f.st.UpsertUser(f.ctx, u); err != nil {
		f.t.Fatal(err)
	}
	return u
}

func (f *spaceDeletionFixture) organization(owner domain.User, slug string) domain.Organization {
	f.t.Helper()
	org, err := f.s.CreateOrganization(f.ctx, owner, "Org "+slug, slug)
	if err != nil {
		f.t.Fatal(slug, err)
	}
	return org
}

func (f *spaceDeletionFixture) repository(owner domain.User, org domain.Organization, name string) domain.Repository {
	f.t.Helper()
	repo, err := f.s.CreateOrganizationRepository(f.ctx, owner, org.ID, name)
	if err != nil {
		f.t.Fatal(name, err)
	}
	return repo
}

func (f *spaceDeletionFixture) text(query string, args ...any) string {
	f.t.Helper()
	var out string
	if err := f.db.QueryRow(f.ctx, query, args...).Scan(&out); err != nil {
		f.t.Fatal(query, err)
	}
	return out
}

func (f *spaceDeletionFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(f.ctx, query, args...); err != nil {
		f.t.Fatal(query, err)
	}
}

// purge ends the grace of a deleted repository and runs the purge of deleted
// repositories until it holds nothing any more. Other tests' deleted repositories may be purged on the
// way.
func (f *spaceDeletionFixture) purge(repository string) int {
	f.t.Helper()
	f.exec(`UPDATE deletions SET state='finalizing' WHERE state='waiting' AND id IN (SELECT deletion_id FROM deletion_subjects WHERE kind='repository' AND subject_id=$1)`, repository)
	batches := 0
	for after := ""; batches < 500; batches++ {
		if f.text(`SELECT (purged_at IS NOT NULL)::text FROM repositories WHERE id=$1`, repository) == "true" {
			return batches
		}
		purge, err := f.st.PurgeNextDeletedRepository(f.ctx, after)
		if err != nil {
			f.t.Fatal(err)
		}
		if purge.Repository == "" {
			after = ""
		}
	}
	f.t.Fatalf("repository %s was not purged after %d batches", repository, batches)
	return batches
}

func suffix() string { return domain.NewID("")[:10] }

// Who may delete what, decided by the server with the real roles: every
// organization role, enterprise role and repository standing, for a
// repository, an organization in and out of an enterprise, and an
// enterprise. The refused ones are refused by Delete as well, and nothing is
// deleted.
func TestPGSpaceDeletionAuthority(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	orgOwner, orgAdmin, orgMember := f.user("org-owner"), f.user("org-admin"), f.user("org-member")
	repoOwner, repoMember, outsider := f.user("repo-owner"), f.user("repo-member"), f.user("outsider")
	entOwner, entAdmin, entMember := f.user("ent-owner"), f.user("ent-admin"), f.user("ent-member")
	joinedEntOwner, joinedEntAdmin := f.user("joined-ent-owner"), f.user("joined-ent-admin")

	org := f.organization(orgOwner, "authority-"+suffix())
	for user, role := range map[string]domain.OrganizationRole{orgAdmin.ID: domain.OrganizationAdmin, orgMember.ID: domain.OrganizationMember,
		joinedEntOwner.ID: domain.OrganizationMember, joinedEntAdmin.ID: domain.OrganizationMember} {
		if err := f.s.UpdateOrganizationMember(ctx, orgOwner.ID, org.ID, user, role); err != nil {
			t.Fatal(err)
		}
	}
	repo := f.repository(orgOwner, org, "private-api")
	for user, role := range map[string]domain.MemberRole{repoOwner.ID: domain.RoleOwner, repoMember.ID: domain.RoleMember} {
		if err := f.st.AddMember(ctx, domain.Membership{RepositoryID: repo.ID, UserID: user, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	enterprise, err := f.s.CreateEnterprise(ctx, entOwner, "Authority Group", "authority-group-"+suffix())
	if err != nil {
		t.Fatal(err)
	}
	for user, role := range map[string]domain.EnterpriseRole{entAdmin.ID: domain.EnterpriseAdmin, entMember.ID: domain.EnterpriseMember,
		joinedEntOwner.ID: domain.EnterpriseOwner, joinedEntAdmin.ID: domain.EnterpriseAdmin} {
		if err := f.st.PutEnterpriseMember(ctx, domain.EnterpriseMembership{EnterpriseID: enterprise.ID, UserID: user, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	// A standalone organization first, then the same one in the enterprise.
	standalone := map[string]bool{orgOwner.ID: true, orgAdmin.ID: false, orgMember.ID: false, entOwner.ID: false, outsider.ID: false}
	for user, want := range standalone {
		if got := f.s.CanDeleteOrganization(ctx, org.ID, user); got != want {
			t.Errorf("standalone organization, %s: %v, want %v", user, got, want)
		}
	}
	if err := f.st.SetOrganizationEnterprise(ctx, org.ID, enterprise.ID); err != nil {
		t.Fatal(err)
	}
	repositoryWant := map[string]bool{
		orgOwner.ID: true, orgAdmin.ID: true, orgMember.ID: false, repoOwner.ID: true, repoMember.ID: false, outsider.ID: false,
		entOwner.ID: false, entAdmin.ID: false, entMember.ID: false, joinedEntOwner.ID: true, joinedEntAdmin.ID: true,
	}
	organizationWant := map[string]bool{
		orgOwner.ID: false, orgAdmin.ID: false, orgMember.ID: false, outsider.ID: false,
		entOwner.ID: true, joinedEntOwner.ID: true, entAdmin.ID: false, joinedEntAdmin.ID: false, entMember.ID: false,
	}
	enterpriseWant := map[string]bool{
		entOwner.ID: true, joinedEntOwner.ID: true, entAdmin.ID: false, entMember.ID: false, orgOwner.ID: false, outsider.ID: false,
	}
	for user, want := range repositoryWant {
		if got := f.s.CanDeleteRepository(ctx, repo.ID, user); got != want {
			t.Errorf("repository, %s: %v, want %v", user, got, want)
		}
		if !want {
			if err := f.s.DeleteRepository(ctx, user, repo.ID, org.Slug+"/"+repo.Slug); !errors.Is(err, domain.ErrForbidden) {
				t.Errorf("repository deleted by %s: %v", user, err)
			}
		}
	}
	for user, want := range organizationWant {
		if got := f.s.CanDeleteOrganization(ctx, org.ID, user); got != want {
			t.Errorf("organization of an enterprise, %s: %v, want %v", user, got, want)
		}
		if !want {
			if err := f.s.DeleteOrganization(ctx, user, org.ID, org.Slug); !errors.Is(err, domain.ErrForbidden) {
				t.Errorf("organization deleted by %s: %v", user, err)
			}
		}
	}
	for user, want := range enterpriseWant {
		if got := f.s.CanDeleteEnterprise(ctx, enterprise.ID, user); got != want {
			t.Errorf("enterprise, %s: %v, want %v", user, got, want)
		}
		if !want {
			if err := f.s.DeleteEnterprise(ctx, user, enterprise.ID, enterprise.Slug); !errors.Is(err, domain.ErrForbidden) {
				t.Errorf("enterprise deleted by %s: %v", user, err)
			}
		}
	}
	// A personal repository: its user alone, not a member with the owner
	// role.
	personal, err := f.s.CreateRepository(ctx, repoOwner, "mine-"+suffix())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddMember(ctx, domain.Membership{RepositoryID: personal.ID, UserID: orgOwner.ID, Role: domain.RoleOwner, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if !f.s.CanDeleteRepository(ctx, personal.ID, repoOwner.ID) || f.s.CanDeleteRepository(ctx, personal.ID, orgOwner.ID) || f.s.CanDeleteRepository(ctx, personal.ID, outsider.ID) {
		t.Fatal("a personal repository is deleted by another than its user")
	}
	// The typed name decides after the authority.
	if err := f.s.DeleteRepository(ctx, orgAdmin.ID, repo.ID, org.Slug+"/other"); !errors.Is(err, domain.ErrConfirmationMismatch) {
		t.Fatalf("a mismatched name: %v", err)
	}
	if _, err := f.st.GetRepository(ctx, repo.ID); err != nil {
		t.Fatalf("a refused deletion deleted: %v", err)
	}
	// An organization admin deletes the private repository it cannot read.
	if _, ok := f.s.RoleOf(ctx, repo.ID, orgAdmin.ID); ok {
		t.Fatal("the organization admin reads the private repository")
	}
	if err := f.s.DeleteRepository(ctx, orgAdmin.ID, repo.ID, org.Slug+"/"+repo.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.GetRepository(ctx, repo.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a deleted repository is read: %v", err)
	}
	if err := f.s.DeleteRepository(ctx, orgAdmin.ID, repo.ID, org.Slug+"/"+repo.Slug); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a repository deleted twice: %v", err)
	}
	audit := f.text(`SELECT count(*)::text FROM organization_audit_events WHERE organization_id=$1 AND action='repository.deleted' AND target_id=$2`, org.ID, repo.ID)
	enterpriseAudit := f.text(`SELECT count(*)::text FROM enterprise_audit_events WHERE enterprise_id=$1 AND action='repository.deleted' AND target_id=$2`, enterprise.ID, repo.ID)
	if audit != "1" || enterpriseAudit != "1" {
		t.Fatalf("the deletion's audit events: organization %s, enterprise %s", audit, enterpriseAudit)
	}
}

// Deleting a repository answers 404 for it everywhere, and its purge
// deletes what it held a batch at a time, but never a blob another
// repository holds: blobs are shared through repo_blobs.
func TestPGSpaceDeletionPurgeKeepsTheBlobsOthersHold(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	owner, other := f.user("purge-owner"), f.user("purge-other")
	org := f.organization(owner, "purge-"+suffix())
	doomed := f.repository(owner, org, "doomed")
	kept, err := f.s.CreateRepository(ctx, other, "kept-"+suffix())
	if err != nil {
		t.Fatal(err)
	}
	doomedRepo := domain.HashContent([]byte("doomed " + doomed.ID))
	keptRepo := domain.HashContent([]byte("kept " + kept.ID))
	for _, r := range []domain.Repo{{ID: doomedRepo, RepositoryID: doomed.ID}, {ID: keptRepo, RepositoryID: kept.ID}} {
		if _, err := f.st.PutRepo(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	sharedBody, onlyBody := []byte("shared "+suffix()), []byte("only "+suffix())
	shared, only := domain.HashContent(sharedBody), domain.HashContent(onlyBody)
	f.exec(`INSERT INTO blobs(hash, bytes) VALUES ($1,$2),($3,$4)`, string(shared), sharedBody, string(only), onlyBody)
	f.exec(`INSERT INTO repo_blobs(repo_id, kind, hash) VALUES ($1,'doc',$2),($1,'doc',$3),($1,'chunk',$2),($4,'doc',$2)`, string(doomedRepo), string(shared), string(only), string(keptRepo))
	// More grants than one batch deletes.
	for i := 0; i < 250; i++ {
		body := []byte(doomed.ID + " filler " + string(rune('a'+i%26)) + domain.NewID("")[:8])
		hash := domain.HashContent(body)
		f.exec(`INSERT INTO blobs(hash, bytes) VALUES ($1,$2)`, string(hash), body)
		f.exec(`INSERT INTO repo_blobs(repo_id, kind, hash) VALUES ($1,'memory',$2)`, string(doomedRepo), string(hash))
	}
	if err := f.st.PutSecretsEnvelope(ctx, doomedRepo, []byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	// A session with more commits and usage rows than one batch deletes:
	// they go in batches of their own before the session.
	f.exec(`INSERT INTO anchored_sessions(repo_id, provider, session_id, uploader, body, body_hash, revision, created_at, updated_at)
		VALUES ($1,'claude','doomed-session',$2,'{}'::jsonb,'sha256:'||repeat('0',64),1,now(),now())`, string(doomedRepo), owner.ID)
	f.exec(`INSERT INTO anchored_session_commits(repo_id, provider, session_id, commit_sha, segment_no, rule)
		SELECT $1,'claude','doomed-session',lpad(to_hex(n),40,'0'),1,'printed-number' FROM generate_series(1,250) n`, string(doomedRepo))
	f.exec(`INSERT INTO anchored_session_usage(repo_id, provider, session_id, uploader, slot, first_ordinal, last_ordinal,
		output_tokens, input_tokens, cache_write_tokens, cache_read_tokens, messages)
		SELECT $1,'claude','doomed-session',$2,timestamptz '2026-01-01 00:00:00+00' + n * interval '15 minutes',0,0,1,1,0,0,1
		FROM generate_series(1,250) n`, string(doomedRepo), owner.ID)
	f.exec(`UPDATE repositories SET webhook_url='https://hooks.example.test/secret-token' WHERE id=$1`, doomed.ID)
	if err := f.s.DeleteRepository(ctx, owner.ID, doomed.ID, org.Slug+"/"+doomed.Slug); err != nil {
		t.Fatal(err)
	}
	// 404 for the repository, its address and its content, before the
	// purge; the other repository is untouched.
	if _, err := f.st.GetRepositoryByNamespacePath(ctx, org.NamespaceID, doomed.Slug); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the deleted repository's address: %v", err)
	}
	if err := f.st.WithinRepository(ctx, doomedRepo, func(context.Context) error { return nil }); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the deleted repository's content is open: %v", err)
	}
	if err := f.st.WithinRepository(ctx, keptRepo, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("another repository's content: %v", err)
	}
	if listed, err := f.st.ListRepositoriesForNamespace(ctx, org.NamespaceID); err != nil || len(listed) != 0 {
		t.Fatalf("the organization lists %d repositories: %v", len(listed), err)
	}
	batches := f.purge(doomed.ID)
	// Two of grants, two of commits, two of usage rows, then the session.
	if batches < 7 {
		t.Fatalf("the purge took %d batches for more than one batch of grants, commits and usage rows", batches)
	}
	if got := f.text(`SELECT concat_ws(',', (SELECT count(*) FROM anchored_sessions WHERE repo_id=$1),
		(SELECT count(*) FROM anchored_session_commits WHERE repo_id=$1), (SELECT count(*) FROM anchored_session_usage WHERE repo_id=$1))`,
		string(doomedRepo)); got != "0,0,0" {
		t.Fatalf("the deleted repository's sessions, commits and usage rows after the purge: %s", got)
	}
	if got := f.text(`SELECT concat_ws(',', (SELECT count(*) FROM blobs WHERE hash=$1), (SELECT count(*) FROM blobs WHERE hash=$2),
		(SELECT count(*) FROM repo_blobs WHERE repo_id=$3), (SELECT count(*) FROM repo_blobs WHERE repo_id=$4 AND hash=$1),
		(SELECT count(*) FROM repos WHERE id=$3), (SELECT count(*) FROM repos WHERE id=$4), (SELECT count(*) FROM repo_secrets WHERE repo_id=$3))`,
		string(shared), string(only), string(doomedRepo), string(keptRepo)); got != "1,0,0,1,0,1,0" {
		t.Fatalf("after the purge (shared blob, only blob, doomed grants, kept grant, doomed store, kept store, doomed secrets): %s", got)
	}
	// The tombstone keeps its name for the audit log, not its webhook URL.
	if got := f.text(`SELECT concat_ws(',', slug, (deleted_at IS NOT NULL)::text, (purged_at IS NOT NULL)::text, deleted_by, webhook_url, name) FROM repositories WHERE id=$1`, doomed.ID); got != ",true,true,"+owner.ID+",,"+doomed.Name {
		t.Fatalf("the tombstone (slug, deleted, purged, by, webhook, name): %s", got)
	}
	if err := f.st.WithinRepository(ctx, keptRepo, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("the kept repository after the purge: %v", err)
	}
}

// The names of what was deleted are free at once: an organization's slug and
// the old slug it was renamed from, a repository's address and its old
// address (repository_path_aliases), an enterprise's slug and its old slug,
// and a repository recreated at the address of one whose content is not
// purged yet gets an ID of its own.
func TestPGSpaceDeletionNamesAreReusable(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	owner, next := f.user("names-owner"), f.user("names-next")
	oldSlug, slug := "names-old-"+suffix(), "names-"+suffix()
	org := f.organization(owner, oldSlug)
	if _, err := f.s.RenameCollaborationSpace(ctx, owner.ID, "organization", org.ID, oldSlug, slug); err != nil {
		t.Fatal(err)
	}
	org.Slug = slug
	repo := f.repository(owner, org, "first")
	renamed := "second"
	repo, err := f.s.UpdateRepositorySettings(ctx, owner.ID, repo.ID, RepositoryPatch{Slug: &renamed})
	if err != nil {
		t.Fatal(err)
	}
	if aliases := f.text(`SELECT count(*)::text FROM repository_path_aliases WHERE repository_id=$1`, repo.ID); aliases == "0" {
		t.Fatal("the rename left no old address")
	}
	address := "https://cxthub.test/" + slug + "/second.git"
	addressID := domain.HashContent([]byte(domain.NormalizeGitRemoteURL(address)))
	if _, err := f.st.PutRepo(ctx, domain.Repo{ID: addressID, RepositoryID: repo.ID, RemoteURL: address}); err != nil {
		t.Fatal(err)
	}
	// A personal repository renamed, then deleted.
	mine, err := f.s.CreateRepository(ctx, owner, "mine-first")
	if err != nil {
		t.Fatal(err)
	}
	mineRenamed := "mine-second"
	if _, err := f.s.UpdateRepositorySettings(ctx, owner.ID, mine.ID, RepositoryPatch{Slug: &mineRenamed}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DeleteRepository(ctx, owner.ID, mine.ID, owner.Username+"/"+mineRenamed); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mine-first", "mine-second"} {
		if again, err := f.s.CreateRepository(ctx, owner, name); err != nil || again.Slug != name {
			t.Fatalf("personal repository %s again: %+v %v", name, again, err)
		}
	}
	// An enterprise renamed, then deleted.
	oldEnterprise, enterpriseSlug := "names-group-old-"+suffix(), "names-group-"+suffix()
	enterprise, err := f.s.CreateEnterprise(ctx, owner, "Names Group", oldEnterprise)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RenameCollaborationSpace(ctx, owner.ID, "enterprise", enterprise.ID, oldEnterprise, enterpriseSlug); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetOrganizationEnterprise(ctx, org.ID, enterprise.ID); err != nil {
		t.Fatal(err)
	}
	// Deleting the enterprise deletes the organization and its repository.
	if err := f.s.DeleteEnterprise(ctx, owner.ID, enterprise.ID, enterpriseSlug); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.GetOrganization(ctx, org.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the enterprise's organization: %v", err)
	}
	if _, err := f.st.GetRepository(ctx, repo.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the organization's repository: %v", err)
	}
	if _, err := f.st.GetNamespaceBySlug(ctx, slug); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the deleted organization's slug: %v", err)
	}
	if _, err := f.st.GetEnterpriseBySlug(ctx, enterpriseSlug); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the deleted enterprise's slug: %v", err)
	}
	if left := f.text(`SELECT concat_ws(',', (SELECT count(*) FROM repository_path_aliases WHERE repository_id=$1),
		(SELECT count(*) FROM namespace_aliases WHERE namespace_id=$2), (SELECT count(*) FROM enterprise_slug_aliases WHERE enterprise_id=$3),
		(SELECT count(*) FROM organization_memberships WHERE organization_id=$4), (SELECT count(*) FROM enterprise_memberships WHERE enterprise_id=$3),
		(SELECT count(*) FROM memberships WHERE repository_id=$1))`, repo.ID, org.NamespaceID, enterprise.ID, org.ID); left != "0,0,0,0,0,0" {
		t.Fatalf("rows left (aliases, namespace aliases, enterprise aliases, organization members, enterprise members, repository members): %s", left)
	}
	// Every name again, at once.
	for _, s := range []string{enterpriseSlug, oldEnterprise} {
		if again, err := f.s.CreateEnterprise(ctx, next, "Names Group", s); err != nil || again.Slug != s {
			t.Fatalf("enterprise %s again: %+v %v", s, again, err)
		}
	}
	again := f.organization(next, slug)
	f.organization(next, oldSlug)
	for _, name := range []string{"first", "second"} {
		if r := f.repository(next, again, name); r.Slug != name {
			t.Fatalf("repository %s again: %+v", name, r)
		}
	}
	recreated, err := f.st.GetRepositoryByNamespacePath(ctx, again.NamespaceID, "second")
	if err != nil {
		t.Fatal(err)
	}
	// The address's content store still belongs to the deleted repository,
	// so the new one connected there gets an ID of its own.
	id, assigned, err := repoIDForNewConnection(ctx, f.st, recreated.ID, address)
	if err != nil || !assigned || id != domain.AssignedRepoID(recreated.ID, domain.NormalizeGitRemoteURL(address)) {
		t.Fatalf("a repository at the address of a deleted one: %s %v %v", id, assigned, err)
	}
	// Once purged, the address's own ID is free again.
	f.purge(repo.ID)
	if id, assigned, err := repoIDForNewConnection(ctx, f.st, recreated.ID, address); err != nil || assigned || id != addressID {
		t.Fatalf("the address after the purge: %s %v %v", id, assigned, err)
	}
	// The audit logs stay with the tombstones.
	if n := f.text(`SELECT count(*)::text FROM enterprise_audit_events WHERE enterprise_id=$1 AND action IN ('enterprise.deleted','organization.deleted')`, enterprise.ID); n != "2" {
		t.Fatalf("enterprise audit events: %s", n)
	}
	if n := f.text(`SELECT count(*)::text FROM organization_audit_events WHERE organization_id=$1 AND action IN ('organization.deleted','repository.deleted')`, org.ID); n != "2" {
		t.Fatalf("organization audit events: %s", n)
	}
}

// A repository that moved out of an organization leaves its old address
// under the organization's namespace and under each of its slugs (0054).
// Deleting the organization releases them: an organization that takes one
// of its names again does not lead to the repository, which keeps its own
// address.
func TestPGSpaceDeletionForgetsTheAddressesOfRepositoriesThatMovedOut(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	owner, next := f.user("moved-owner"), f.user("moved-next")
	oldSlug, slug := "acme-old-"+suffix(), "acme-"+suffix()
	acme := f.organization(owner, oldSlug)
	moved := f.repository(owner, acme, "foo")
	if _, err := f.s.RenameCollaborationSpace(ctx, owner.ID, "organization", acme.ID, oldSlug, slug); err != nil {
		t.Fatal(err)
	}
	acme.Slug = slug
	other := f.organization(owner, "other-"+suffix())
	request, err := f.s.RequestRepositoryTransfer(ctx, owner.ID, moved.ID, acme.NamespaceID, moved.Slug, other.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.AcceptRepositoryTransfer(ctx, owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{oldSlug, slug} {
		if got, err := f.st.GetRepositoryByPath(ctx, name, "foo"); err != nil || got.ID != moved.ID {
			t.Fatalf("before the deletion, %s/foo: %+v %v", name, got, err)
		}
	}
	if err := f.s.DeleteOrganization(ctx, owner.ID, acme.ID, acme.Slug); err != nil {
		t.Fatal(err)
	}
	if left := f.text(`SELECT count(*)::text FROM repository_path_aliases WHERE namespace_key = ANY($1::text[])`,
		[]string{acme.NamespaceID, "handle:" + slug, "handle:" + oldSlug}); left != "0" {
		t.Fatalf("%s old addresses are left under the deleted organization", left)
	}
	for _, name := range []string{slug, oldSlug} {
		f.organization(next, name)
		if got, err := f.st.GetRepositoryByPath(ctx, name, "foo"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s/foo, taken again, leads to %+v (%v)", name, got, err)
		}
	}
	if got, err := f.st.GetRepositoryByPath(ctx, other.Slug, "foo"); err != nil || got.ID != moved.ID {
		t.Fatalf("the moved repository's own address: %+v %v", got, err)
	}
}

// An invite to several repositories (from the ownership migration) loses only
// the deleted one and moves to another of them; an invite to the deleted
// repository alone goes.
func TestPGSpaceDeletionKeepsInvitesToOtherRepositories(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	owner := f.user("invites-owner")
	org := f.organization(owner, "invites-"+suffix())
	doomed, kept := f.repository(owner, org, "doomed"), f.repository(owner, org, "kept")
	shared, alone := domain.NewID("inv_"), domain.NewID("inv_")
	f.exec(`INSERT INTO invites(token, repository_id, email, created_by) VALUES ($1,$3,'shared@example.test',$4),($2,$3,'alone@example.test',$4)`,
		shared, alone, doomed.ID, owner.ID)
	f.exec(`INSERT INTO repository_invite_targets(token, repository_id) VALUES ($1,$2),($1,$3),($4,$2)`, shared, doomed.ID, kept.ID, alone)
	if err := f.s.DeleteRepository(ctx, owner.ID, doomed.ID, org.Slug+"/"+doomed.Slug); err != nil {
		t.Fatal(err)
	}
	if got := f.text(`SELECT concat_ws(',', (SELECT repository_id FROM invites WHERE token=$1),
		(SELECT string_agg(repository_id, ' ') FROM repository_invite_targets WHERE token=$1),
		(SELECT count(*) FROM invites WHERE token=$2), (SELECT count(*) FROM repository_invite_targets WHERE token=$2))`, shared, alone); got != kept.ID+","+kept.ID+",0,0" {
		t.Fatalf("the invites (shared invite's repository, its targets, the other invite, its targets): %s", got)
	}
}

// An organization's page shows people who are not its members no deleted
// repository, and is not found once the last public one or the organization
// itself is deleted.
func TestPGSpaceDeletionTakesAnOrganizationsPageAway(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	owner, visitor := f.user("page-owner"), f.user("page-visitor")
	org := f.organization(owner, "page-"+suffix())
	f.repository(owner, org, "private")
	public := domain.VisibilityPublic
	open := func(name string) domain.Repository {
		t.Helper()
		repo, err := f.s.UpdateRepositorySettings(ctx, owner.ID, f.repository(owner, org, name).ID, RepositoryPatch{Visibility: &public})
		if err != nil {
			t.Fatal(err)
		}
		return repo
	}
	// shows checks what a visitor who is signed out and one who is signed in see; nothing for not found.
	shows := func(when string, want ...string) {
		t.Helper()
		for _, viewer := range []string{"", visitor.ID} {
			page, err := f.s.PublicOrganization(ctx, org.Slug, viewer)
			if len(want) == 0 {
				if !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("%s, to %q: %+v, %v; want not found", when, viewer, page, err)
				}
				// The query itself refuses it, so that it takes no longer than a name nobody has.
				if found, err := f.s.organization.GetVisibleOrganization(ctx, org.Slug, viewer); !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("%s, the store to %q: %+v, %v; want not found", when, viewer, found, err)
				}
				continue
			}
			var got []string
			for _, repo := range page.Repositories {
				got = append(got, repo.ID)
			}
			if err != nil || !slices.Equal(got, want) || page.Record != nil {
				t.Fatalf("%s, to %q: %+v, %v; want the repositories %v", when, viewer, page, err, want)
			}
		}
	}
	shows("with a private repository only")
	first, second := open("first"), open("second")
	shows("with two public repositories", first.ID, second.ID)
	for _, repo := range []domain.Repository{first, second} {
		if err := f.s.DeleteRepository(ctx, owner.ID, repo.ID, org.Slug+"/"+repo.Slug); err != nil {
			t.Fatal(err)
		}
		if repo.ID == first.ID {
			shows("with one of them deleted", second.ID)
		}
	}
	shows("with both deleted")
	third := open("third")
	shows("with a new one", third.ID)
	if err := f.s.DeleteOrganization(ctx, owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	shows("with the organization deleted")
	if page, err := f.s.PublicOrganization(ctx, org.Slug, owner.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("with the organization deleted, to its owner: %+v, %v; want not found", page, err)
	}
}

type recordedDeletionBilling struct{ cancelled []string }

func (b *recordedDeletionBilling) PauseForDeletion(_ context.Context, id string, _ domain.BillingPause) (bool, error) {
	b.cancelled = append(b.cancelled, id)
	return false, nil
}

func (b *recordedDeletionBilling) ReleaseForDeletion(context.Context, string) error { return nil }

// An organization with more repositories than one deletion deletes is
// refused before anything is stopped at PayPal, and nothing is deleted.
func TestPGSpaceDeletionRefusesTooManyRepositoriesAtOnce(t *testing.T) {
	f := newSpaceDeletionPG(t)
	ctx := f.ctx
	owner := f.user("many-owner")
	org := f.organization(owner, "many-"+suffix())
	for _, name := range []string{"one", "two", "three"} {
		f.repository(owner, org, name)
	}
	now := time.Now().UTC()
	plan := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"),
		Subject: domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: org.NamespaceID}, CreatedBy: owner.ID, PlanID: "P-TEST",
		Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, ActivatedAt: &now}
	if _, err := f.st.SaveBillingSubscription(ctx, plan); err != nil {
		t.Fatal(err)
	}
	billing := &recordedDeletionBilling{}
	f.s.SetSpaceDeletionBilling(billing)
	f.s.deletionRepositoryLimit = 2
	err := f.s.DeleteOrganization(ctx, owner.ID, org.ID, org.Slug)
	if !errors.Is(err, domain.ErrConflict) || !errors.Is(err, domain.ErrDeletionTooLarge) || len(billing.cancelled) != 0 {
		t.Fatalf("three repositories with a limit of two: %v, cancelled %v", err, billing.cancelled)
	}
	if _, err := f.st.GetOrganization(ctx, org.ID); err != nil {
		t.Fatalf("the refused deletion deleted: %v", err)
	}
	f.s.deletionRepositoryLimit = 3
	if err := f.s.DeleteOrganization(ctx, owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	if len(billing.cancelled) != 1 || billing.cancelled[0] != plan.SubscriptionID {
		t.Fatalf("stopped at PayPal: %v", billing.cancelled)
	}
}
