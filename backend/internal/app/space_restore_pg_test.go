//go:build postgres

package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// restoredTables are the tables whose rows a deletion takes away and a
// restore puts back.
var restoredTables = []string{
	"enterprise_assurance_policies", "enterprise_domains", "enterprise_federation_identities", "enterprise_memberships",
	"enterprise_oidc_connections", "enterprise_organizations", "enterprise_owner_recovery", "enterprise_saml_connections", "enterprise_slug_aliases",
	"enterprises", "github_connections", "identity_group_grants", "memberships", "namespace_aliases", "namespaces", "organization_memberships",
	"organization_policies", "organizations", "repositories", "repository_path_aliases", "team_memberships", "team_repository_grants", "teams",
}

// untouchedTables are the tables a deletion leaves as they are.
var untouchedTables = []string{
	"enterprise_access_policies", "enterprise_audit_sinks", "enterprise_ip_policies", "enterprise_retention_policies",
	"enterprise_scim_users", "identity_group_changes", "identity_group_ended", "identity_group_leavers", "identity_group_mappings", "identity_group_members",
	"identity_group_sources", "identity_groups", "repos", "repository_legal_holds",
}

// otherTables are the rest of the tables that name a space, each with why
// a restore does not put its rows back as they were.
var otherTables = map[string]string{
	"billing_coverage_refunds":         "history",
	"collaboration_invites":            "gone with the deletion",
	"deletions":                        "the deletion itself",
	"deletion_subjects":                "the deletion itself",
	"enterprise_access_denials":        "a short record of refusals",
	"enterprise_audit_events":          "history",
	"enterprise_audit_outbox":          "delivered",
	"enterprise_credential_assurances": "gone with the deletion: signed in again",
	"enterprise_federation_sessions":   "gone with the deletion: signed in again",
	"enterprise_ip_denials":            "a short record of refusals",
	"enterprise_join_requests":         "gone with the deletion",
	"enterprise_oidc_attempts":         "gone with the deletion",
	"enterprise_owner_repair_sessions": "gone with the deletion",
	"enterprise_saml_attempts":         "gone with the deletion",
	"enterprise_saml_replays":          "gone with the deletion",
	"deletion_emails":                  "the deletion itself",
	"enterprise_scim_tokens":           "revoked for good",
	"github_team_members":              "synchronized again",
	"identity_group_pending":           "work the group worker does",
	"invites":                          "gone with the deletion",
	"notification_outbox":              "gone with the deletion",
	"organization_audit_events":        "history",
	"organization_break_glass_grants":  "gone with the deletion",
	"repository_invite_targets":        "gone with the deletion",
	"repository_transfers":             "a pending one is cancelled",
	"setting_change_requests":          "a request of a member, stays",
	"storage_accounts":                 "counted from the content",
	"storage_policy_operations":        "history",
	"storage_repository_accounts":      "counted from the content",
	"storage_repository_ledger":        "history",
	"storage_repository_objects":       "counted from the content",
	"storage_usage_ledger":             "history",
	"storage_usage_objects":            "counted from the content",
}

// A table that names a repository, an organization or an enterprise is in
// one of the lists above: whoever adds one decides what a deletion and a
// restore do with its rows.
func TestPGEveryTableOfASpaceIsDecidedForARestore(t *testing.T) {
	f := newSpaceDeletionPG(t)
	rows, err := f.db.Query(f.ctx, `SELECT DISTINCT c.relname::text FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
		WHERE c.relkind IN ('r','p') AND c.relnamespace='public'::regnamespace
		  AND (a.attname IN ('enterprise_id','organization_id','repository_id','namespace_id','owner_namespace_id','space_id','team_id','group_id','namespace_key')
		    OR c.relname IN ('enterprises','organizations','repositories','namespaces')
		    OR EXISTS (SELECT 1 FROM pg_constraint k WHERE k.contype='f' AND k.conrelid=c.oid
		        AND k.confrelid IN ('enterprises'::regclass,'organizations'::regclass,'repositories'::regclass,'namespaces'::regclass,'teams'::regclass,'identity_groups'::regclass)))`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	decided := map[string]bool{"identity_group_ended": true}
	for _, name := range slices.Concat(restoredTables, untouchedTables, slices.Collect(maps.Keys(otherTables))) {
		decided[name] = true
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if !decided[name] {
			t.Errorf("table %s names a space: decide what cxt_archive_deletion and cxt_restore_deletion do with it, and list it here", name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// restoreFixture is an enterprise with an organization, a team, groups, two
// repositories and at least one row in every table a restore puts back.
type restoreFixture struct {
	scimFixture
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	repo   domain.Repository
	member domain.User
	// marks are the identifiers whose rows are compared.
	marks []string
}

func newRestoreFixture(t *testing.T) *restoreFixture {
	t.Helper()
	groups := newGroupAccessFixture(t, "member")
	f := &restoreFixture{scimFixture: groups.scimFixture, t: t, ctx: systemTestContext(), pool: groups.pool, member: groups.people["member"]}
	org, ep, owner := f.team.organization, f.enterprise.ID, f.team.owner
	groups.mapTo(t, groups.group(t, "Engineering", "member"), f.team.team.ID)
	worker, ok := f.s.IdentityGroupWorker()
	if !ok {
		t.Fatal("no group worker")
	}
	if err := worker.Process(f.ctx); err != nil {
		t.Fatal(err)
	}
	repo, err := f.s.CreateOrganizationRepository(f.ctx, owner, org.ID, "restored-"+suffix())
	if err != nil {
		t.Fatal(err)
	}
	f.repo = repo
	contextRepo := domain.ContentHash("sha256:" + domain.NewID("") + domain.NewID(""))
	connection := domain.GitHubConnection{NamespaceID: org.NamespaceID, Generation: 1, Installation: domain.GitHubInstallation{ID: time.Now().UnixNano()},
		Bindings: []domain.GitHubBinding{{GitOrigin: "https://github.com/example/restored", RepositoryID: repo.ID, ContextRepoID: contextRepo, ExternalID: 7}}}
	hash := strings.Repeat("a", 64)
	for _, step := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO memberships(repository_id,user_id,role,created_at) VALUES($1,$2,'member',now()) ON CONFLICT DO NOTHING`, []any{repo.ID, f.member.ID}},
		{`INSERT INTO team_repository_grants(team_id,organization_id,repository_id,role,created_at) VALUES($1,$2,$3,'member',now()) ON CONFLICT DO NOTHING`, []any{f.team.team.ID, org.ID, repo.ID}},
		{`INSERT INTO repos(id,remote_url,default_branch,team,repository_id,created_at) VALUES($1,$2,'main','{}',$3,now())`, []any{string(contextRepo), "https://example.test/" + repo.ID, repo.ID}},
		{`UPDATE repositories SET webhook_url='https://example.test/hook?key=1' WHERE id=$1`, []any{repo.ID}},
		{`UPDATE repositories SET slug=slug||'-new' WHERE id=$1`, []any{repo.ID}},
		{`INSERT INTO namespace_aliases(slug,namespace_id,created_at) VALUES($1,$2,now())`, []any{"old-" + suffix(), org.NamespaceID}},
		{`INSERT INTO enterprise_slug_aliases(slug,enterprise_id) VALUES($1,$2)`, []any{"old-" + suffix(), ep}},
		{`INSERT INTO organization_policies(organization_id,updated_by,updated_at) VALUES($1,$2,now()) ON CONFLICT DO NOTHING`, []any{org.ID, owner.ID}},
		{`INSERT INTO github_connections(id,body) VALUES($1,$2)`, []any{org.NamespaceID, connection}},
		{`INSERT INTO enterprise_domains(enterprise_id,domain,record,verified_until) VALUES($1::text,$2::text,jsonb_build_object('enterprise_id',$1::text,'domain',$2::text),now()+interval '1 day')`, []any{ep, suffix() + ".example.test"}},
		{`INSERT INTO enterprise_saml_connections(enterprise_id,record,metadata,sealed_key,sealed_alternate_key) VALUES($1,'{"a":1}','\x01','\x02','\x03') ON CONFLICT DO NOTHING`, []any{ep}},
		{`INSERT INTO enterprise_assurance_policies(enterprise_id,record) VALUES($1,'{"a":1}') ON CONFLICT DO NOTHING`, []any{ep}},
		{`INSERT INTO enterprise_owner_recovery(enterprise_id,user_id,record) VALUES($1::text,$2::text,jsonb_build_object('EnterpriseID',$1::text,'UserID',$2::text,'Revision','r1','State','ready','ActiveHash','orh_'||$3::text,'PendingHash','','PendingSession','','PendingUntil',null))
			ON CONFLICT(enterprise_id,user_id) DO UPDATE SET record=EXCLUDED.record`, []any{ep, owner.ID, hash}},
		{`INSERT INTO repository_legal_holds(repository_id,enterprise_id,held_by,held_at) VALUES($1,$2,$3,now())`, []any{repo.ID, ep, owner.ID}},
	} {
		if _, err := f.pool.Exec(f.ctx, step.query, step.args...); err != nil {
			t.Fatal(step.query, err)
		}
	}
	f.marks = []string{ep, org.ID, org.NamespaceID, f.team.team.ID, repo.ID}
	rows, err := f.pool.Query(f.ctx, `SELECT id FROM repositories WHERE owner_namespace_id=$1 UNION SELECT id FROM identity_groups WHERE enterprise_id=$2 UNION SELECT id FROM identity_group_changes WHERE enterprise_id=$2`, org.NamespaceID, ep)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		f.marks = append(f.marks, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return f
}

// snapshot reads every row of the given tables that names the fixture.
func (f *restoreFixture) snapshot(tables []string) map[string][]string {
	f.t.Helper()
	out := map[string][]string{}
	for _, name := range tables {
		rows, err := f.pool.Query(f.ctx, `SELECT to_jsonb(t)::text FROM `+name+` t WHERE EXISTS (SELECT 1 FROM unnest($1::text[]) m WHERE strpos(to_jsonb(t)::text, '"'||m||'"')>0) ORDER BY 1`, f.marks)
		if err != nil {
			f.t.Fatal(name, err)
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				f.t.Fatal(name, err)
			}
			out[name] = append(out[name], row)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			f.t.Fatal(name, err)
		}
	}
	return out
}

// restore restores the waiting deletion of subject.
func (f *restoreFixture) restore(subject string, names map[string]string, without ...string) (map[string]int64, error) {
	f.t.Helper()
	var id string
	if err := f.pool.QueryRow(f.ctx, `SELECT id FROM deletions WHERE subject_id=$1 AND state='waiting'`, subject).Scan(&id); err != nil {
		f.t.Fatal(subject, err)
	}
	store, _ := f.s.spaceDeletionStore()
	var left map[string]int64
	err := f.s.withIdentity(f.ctx, func(ctx context.Context) error {
		var err error
		left, err = store.RestoreDeletion(ctx, id, names, without, time.Now())
		return err
	})
	return left, err
}

// Deleting and restoring a repository, an organization and an enterprise
// brings every row back as it was.
func TestPGRestoreBringsEveryRowBack(t *testing.T) {
	for _, kind := range []domain.SpaceKind{domain.SpaceRepository, domain.SpaceOrganization, domain.SpaceEnterprise} {
		t.Run(string(kind), func(t *testing.T) {
			f := newRestoreFixture(t)
			tables := slices.Concat(restoredTables, untouchedTables)
			before := f.snapshot(tables)
			for _, name := range restoredTables {
				if len(before[name]) == 0 {
					t.Errorf("the fixture has no row in %s", name)
				}
			}
			org, actor := f.team.organization, f.team.owner.ID
			repo, err := f.st.GetRepository(f.ctx, f.repo.ID)
			if err != nil {
				t.Fatal(err)
			}
			subject := repo.ID
			switch kind {
			case domain.SpaceRepository:
				err = f.s.DeleteRepository(f.ctx, actor, repo.ID, org.Slug+"/"+repo.Slug)
			case domain.SpaceOrganization:
				subject, err = org.ID, f.s.DeleteOrganization(f.ctx, actor, org.ID, org.Slug)
			case domain.SpaceEnterprise:
				subject, err = f.enterprise.ID, f.s.DeleteEnterprise(f.ctx, actor, f.enterprise.ID, f.enterprise.Slug)
			}
			if err != nil {
				t.Fatal(err)
			}
			gone := f.snapshot(tables)
			for _, name := range untouchedTables {
				if !slices.Equal(before[name], gone[name]) {
					t.Errorf("the deletion changed %s:\n%s\n%s", name, before[name], gone[name])
				}
			}
			left, err := f.restore(subject, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(left) != 0 {
				t.Errorf("left out: %v", left)
			}
			after := f.snapshot(tables)
			for _, name := range tables {
				want, got := before[name], after[name]
				if name == "github_connections" && kind == domain.SpaceRepository {
					// Each change of a connection counts its generation up.
					want, got = withoutGeneration(t, want), withoutGeneration(t, got)
				}
				if !slices.Equal(want, got) {
					t.Errorf("%s differs after the restore:\n%s\n%s", name, strings.Join(want, "\n"), strings.Join(got, "\n"))
				}
			}
			if _, err := f.st.GetRepository(f.ctx, repo.ID); err != nil {
				t.Errorf("the restored repository: %v", err)
			}
			var records int
			if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM deletion_records r JOIN deletions d ON d.id=r.deletion_id WHERE d.subject_id=$1`, subject).Scan(&records); err != nil || records != 0 {
				t.Errorf("records left after the restore: %d %v", records, err)
			}
		})
	}
}

func withoutGeneration(t *testing.T, rows []string) []string {
	t.Helper()
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		var record struct {
			ID   string                     `json:"id"`
			Body map[string]json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal([]byte(row), &record); err != nil {
			t.Fatal(err)
		}
		delete(record.Body, "generation")
		b, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

// deleteEnterprise deletes the fixture's enterprise with all it holds.
func (f *restoreFixture) deleteEnterprise() {
	f.t.Helper()
	if err := f.s.DeleteEnterprise(f.ctx, f.team.owner.ID, f.enterprise.ID, f.enterprise.Slug); err != nil {
		f.t.Fatal(err)
	}
}

func (f *restoreFixture) one(query string, args ...any) string {
	f.t.Helper()
	var out string
	if err := f.pool.QueryRow(f.ctx, query, args...).Scan(&out); err != nil {
		f.t.Fatal(query, err)
	}
	return out
}

// A name taken meanwhile refuses the restore, which changes nothing, until
// another is chosen; what else was taken stays with who took it.
func TestPGRestoreWhenNamesWereTaken(t *testing.T) {
	f := newRestoreFixture(t)
	org, ep := f.team.organization, f.enterprise.ID
	var domainName, alias string
	if err := f.pool.QueryRow(f.ctx, `SELECT (SELECT domain FROM enterprise_domains WHERE enterprise_id=$1 AND domain LIKE '%.example.test' ORDER BY domain LIMIT 1), (SELECT slug FROM namespace_aliases WHERE namespace_id=$2)`, ep, org.NamespaceID).Scan(&domainName, &alias); err != nil {
		t.Fatal(err)
	}
	f.deleteEnterprise()
	other := f.member
	taken, err := f.s.CreateOrganization(f.ctx, other, "Taker", org.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.CreateOrganization(f.ctx, other, "Alias taker", alias); err != nil {
		t.Fatal(err)
	}
	rival, err := f.s.CreateEnterprise(f.ctx, other, "Rival", f.enterprise.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO enterprise_domains(enterprise_id,domain,record,verified_until) VALUES($1,$2,'{}',now()+interval '1 day')`, rival.ID, domainName); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{ep: "chosen-" + suffix()}
	if _, err := f.restore(ep, nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("both names taken: %v", err)
	}
	if _, err := f.restore(ep, names); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the organization's name taken: %v", err)
	}
	if got := f.one(`SELECT (deleted_at IS NOT NULL)::text FROM enterprises WHERE id=$1`, ep); got != "true" {
		t.Fatal("a refused restore restored the enterprise")
	}
	names[org.ID] = "chosen-org-" + suffix()
	left, err := f.restore(ep, names)
	if err != nil {
		t.Fatal(err)
	}
	if left["namespace_aliases"] != 1 {
		t.Errorf("left out: %v, want the alias another took", left)
	}
	if got, err := f.st.GetOrganization(f.ctx, org.ID); err != nil || got.Slug != names[org.ID] {
		t.Errorf("the organization: %+v %v", got, err)
	}
	if got, err := f.st.GetOrganization(f.ctx, taken.ID); err != nil || got.Slug != org.Slug {
		t.Errorf("who took the name lost it: %+v %v", got, err)
	}
	if got, err := f.st.GetRepository(f.ctx, f.repo.ID); err != nil || got.OwnerUsername != names[org.ID] {
		t.Errorf("the repository's address: %+v %v", got, err)
	}
	if got := f.one(`SELECT (verified_until < now() AND record->>'verified_until' = '0001-01-01T00:00:00Z')::text FROM enterprise_domains WHERE enterprise_id=$1 AND domain=$2`, ep, domainName); got != "true" {
		t.Error("a domain another enterprise verified is still verified")
	}
}

// People the owner takes out get nothing back, and nothing is restored
// without an owner or twice.
func TestPGRestoreWithoutPeople(t *testing.T) {
	f := newRestoreFixture(t)
	org, ep := f.team.organization, f.enterprise.ID
	f.deleteEnterprise()
	owners := []string{}
	rows, err := f.pool.Query(f.ctx, `SELECT r.record->>'user_id' FROM deletion_records r JOIN deletions d ON d.id=r.deletion_id WHERE d.subject_id=$1 AND r.table_name IN ('enterprise_memberships','organization_memberships') AND r.record->>'role'='owner'`, ep)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		owners = append(owners, id)
	}
	rows.Close()
	if _, err := f.restore(ep, nil, owners...); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("restored without an owner: %v", err)
	}
	left, err := f.restore(ep, nil, f.member.ID)
	if err != nil || len(left) != 0 {
		t.Fatalf("without the member: %v %v", left, err)
	}
	if got := f.one(`SELECT concat_ws(',', (SELECT count(*) FROM memberships WHERE user_id=$1), (SELECT count(*) FROM organization_memberships WHERE user_id=$1),
		(SELECT count(*) FROM team_memberships WHERE user_id=$1), (SELECT count(*) FROM enterprise_memberships WHERE user_id=$1),
		(SELECT count(*) FROM identity_group_grants WHERE user_id=$1), (SELECT count(*) FROM enterprise_federation_identities WHERE user_id=$1))`, f.member.ID); got != "0,0,0,0,0,0" {
		t.Errorf("the member who was taken out holds %s", got)
	}
	if got := f.one(`SELECT count(*)::text FROM organization_memberships WHERE organization_id=$1 AND role='owner'`, org.ID); got == "0" {
		t.Error("no owner is back")
	}
	if got := f.one(`SELECT count(*)::text FROM deletions WHERE subject_id=$1 AND state='waiting'`, ep); got != "0" {
		t.Errorf("%s deletions still wait", got)
	}
}

// What was deleted before migration 0208 can be restored by who deleted it,
// as its only owner, under the names the audit log kept; a repository also by
// the live owners of its organization.
func TestPGRestoreOfWhatWasDeletedBeforeTheMigration(t *testing.T) {
	migration, err := os.ReadFile("../../../schemas/db/migrations/0208_deletion_restore.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, before, found := strings.Cut(string(migration), "DO $before$")
	if !found {
		t.Fatal("the migration has no such block")
	}
	for _, kind := range []domain.SpaceKind{domain.SpaceRepository, domain.SpaceOrganization, domain.SpaceEnterprise} {
		t.Run(string(kind), func(t *testing.T) {
			f := newRestoreFixture(t)
			org, owner := f.team.organization, f.team.owner.ID
			repo, err := f.st.GetRepository(f.ctx, f.repo.ID)
			if err != nil {
				t.Fatal(err)
			}
			subject := repo.ID
			switch kind {
			case domain.SpaceRepository:
				err = f.s.DeleteRepository(f.ctx, owner, repo.ID, org.Slug+"/"+repo.Slug)
			case domain.SpaceOrganization:
				subject, err = org.ID, f.s.DeleteOrganization(f.ctx, owner, org.ID, org.Slug)
			case domain.SpaceEnterprise:
				subject = f.enterprise.ID
				f.deleteEnterprise()
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(f.ctx, `DELETE FROM deletions WHERE subject_id=$1`, subject); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(f.ctx, "DO $before$"+before); err != nil {
				t.Fatal(err)
			}
			if kind == domain.SpaceRepository {
				// With who deleted it gone, the organization's owners decide.
				if _, err := f.pool.Exec(f.ctx, `UPDATE deletions SET deleted_by='u_gone' WHERE subject_id=$1`, subject); err != nil {
					t.Fatal(err)
				}
				deciders := f.one(`SELECT string_agg(r.user_id,',') FROM deletions d, cxt_deletion_roles(d.id,NULL) r WHERE d.subject_id=$1`, subject)
				if owners := f.one(`SELECT string_agg(user_id,',') FROM organization_memberships WHERE organization_id=$1 AND role='owner'`, org.ID); deciders != owners {
					t.Errorf("%s decide, the organization's owners are %s", deciders, owners)
				}
			}
			if _, err := f.restore(subject, map[string]string{f.enterprise.ID: f.enterprise.Slug}); err != nil {
				t.Fatal(err)
			}
			got, err := f.st.GetRepository(f.ctx, repo.ID)
			if err != nil || got.Slug != repo.Slug || got.OwnerUsername != org.Slug {
				t.Errorf("the repository came back as %+v, %v", got, err)
			}
			if kind != domain.SpaceRepository {
				if people := f.one(`SELECT string_agg(user_id||':'||role,',') FROM organization_memberships WHERE organization_id=$1`, org.ID); people != owner+":owner" {
					t.Errorf("the organization's people: %s", people)
				}
			}
			if kind == domain.SpaceEnterprise {
				if linked := f.one(`SELECT enterprise_id FROM enterprise_organizations WHERE organization_id=$1`, org.ID); linked != f.enterprise.ID {
					t.Errorf("the organization belongs to %s", linked)
				}
			}
		})
	}
}
