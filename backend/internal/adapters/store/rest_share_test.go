package store

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// restShareTestStore is what the test of who ends a share needs of a store.
type restShareTestStore interface {
	outbound.RestShareStore
	outbound.RepositoryRevisions
	UpsertUser(context.Context, domain.User) error
	CreateRepository(context.Context, domain.Repository) error
	PutRepo(context.Context, domain.Repo) (domain.Repo, error)
	AddMember(context.Context, domain.Membership) error
	RemoveMember(ctx context.Context, repository, user string) error
	CreateOrganization(context.Context, domain.Organization, domain.Namespace, domain.OrganizationMembership, domain.OrganizationPolicy, domain.OrganizationAuditEvent) error
	AddOrganizationMember(context.Context, domain.OrganizationMembership) error
	RemoveOrganizationMemberWithAudit(ctx context.Context, organization, user string, event domain.OrganizationAuditEvent) error
	CreateTeam(context.Context, domain.Team) error
	DeleteTeam(ctx context.Context, id string) error
	PutTeamMember(context.Context, domain.TeamMembership) error
	RemoveTeamMember(ctx context.Context, team, user string) error
	PutTeamRepositoryGrant(context.Context, domain.TeamRepositoryGrant) error
	RemoveTeamRepositoryGrant(ctx context.Context, team, repository string) error
}

func TestFSRestSharesEndWithWhatGaveThem(t *testing.T) {
	restSharesEndWithWhatGaveThem(t, NewFSStore(t.TempDir()))
}

// restSharesEndWithWhatGaveThem checks that a share keeps its beginning while
// it is on, begins anew after it ended, and is ended by the store itself with
// everything after which what was said must stay closed. Each case has two
// people in two repositories, so that a share that has nothing to do with the
// change stays on.
func restSharesEndWithWhatGaveThem(t *testing.T, storage restShareTestStore) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	began := now.Add(-time.Hour)
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	type place struct {
		alex, mina, owner string
		organization      domain.Organization
		here, there       domain.Repository
		hereID, thereID   domain.ContentHash
		team              domain.Team
	}
	setUp := func(t *testing.T) place {
		t.Helper()
		var p place
		for _, person := range []struct {
			name string
			id   *string
		}{{"owner", &p.owner}, {"alex", &p.alex}, {"mina", &p.mina}} {
			*person.id = domain.NewID("u_")
			must(t, storage.UpsertUser(ctx, domain.User{ID: *person.id, Email: *person.id + "@example.test", Name: person.name, Username: person.name + "-" + domain.NewID("")[:10]}))
		}
		p.organization = domain.Organization{ID: domain.NewID("ent_"), NamespaceID: domain.NewID("ns_"), Name: "Shares", Slug: "shares-" + domain.NewID("")[:8], CreatedBy: p.owner, CreatedAt: now}
		policy := domain.DefaultOrganizationPolicy(p.organization.ID)
		policy.UpdatedBy, policy.UpdatedAt = p.owner, now
		must(t, storage.CreateOrganization(ctx, p.organization,
			domain.Namespace{ID: p.organization.NamespaceID, Slug: p.organization.Slug, Kind: domain.NamespaceOrganization, OrganizationID: p.organization.ID, CreatedAt: now},
			domain.OrganizationMembership{OrganizationID: p.organization.ID, UserID: p.owner, Role: domain.OrganizationOwner, CreatedAt: now}, policy,
			domain.OrganizationAuditEvent{ID: domain.NewID("aud_"), OrganizationID: p.organization.ID, ActorID: p.owner, Action: "organization.created", TargetType: "organization", TargetID: p.organization.ID, CreatedAt: now}))
		p.team = domain.Team{ID: domain.NewID("team_"), OrganizationID: p.organization.ID, Name: "Core", Slug: "core", CreatedAt: now}
		must(t, storage.CreateTeam(ctx, p.team))
		for _, one := range []struct {
			record *domain.Repository
			id     *domain.ContentHash
			name   string
		}{{&p.here, &p.hereID, "here"}, {&p.there, &p.thereID, "there"}} {
			*one.record = domain.Repository{ID: domain.NewID("ws_"), Name: one.name, Slug: one.name, OwnerID: p.owner, OwnerNamespaceID: p.organization.NamespaceID, Visibility: domain.VisibilityPrivate, CreatedAt: now}
			must(t, storage.CreateRepository(ctx, *one.record))
			*one.id = domain.HashContent([]byte(one.record.ID))
			if _, err := storage.PutRepo(ctx, domain.Repo{ID: *one.id, RepositoryID: one.record.ID, DefaultBranch: "main"}); err != nil {
				t.Fatal(err)
			}
		}
		for _, user := range []string{p.alex, p.mina} {
			must(t, storage.AddOrganizationMember(ctx, domain.OrganizationMembership{OrganizationID: p.organization.ID, UserID: user, Role: domain.OrganizationMember, CreatedAt: now}))
			must(t, storage.PutTeamMember(ctx, domain.TeamMembership{TeamID: p.team.ID, OrganizationID: p.organization.ID, UserID: user, Role: domain.TeamMember, CreatedAt: now}))
			must(t, storage.AddMember(ctx, domain.Membership{RepositoryID: p.here.ID, UserID: user, Role: domain.RoleMember, CreatedAt: now}))
			for _, repo := range []domain.ContentHash{p.hereID, p.thereID} {
				must(t, storage.PutRestShare(ctx, domain.RestShare{RepoID: repo, Account: user, Since: began}))
			}
		}
		must(t, storage.PutTeamRepositoryGrant(ctx, domain.TeamRepositoryGrant{TeamID: p.team.ID, OrganizationID: p.organization.ID, RepositoryID: p.here.ID, Role: domain.RoleMember, CreatedAt: now}))
		return p
	}
	// on names the shares that are on, as "alex here".
	on := func(t *testing.T, p place) map[string]bool {
		t.Helper()
		names := map[string]bool{}
		for repo, where := range map[domain.ContentHash]string{p.hereID: "here", p.thereID: "there"} {
			shares, err := storage.ListRestShares(ctx, repo)
			must(t, err)
			if len(shares) != 2 {
				t.Fatalf("the shares of %s: %+v", where, shares)
			}
			for _, share := range shares {
				who := "alex"
				if share.Account == p.mina {
					who = "mina"
				}
				if !share.Since.Equal(began) || share.RepoID != repo {
					t.Fatalf("the share of %s: %+v", who, share)
				}
				if share.On() {
					names[who+" "+where] = true
				} else if share.EndedAt.Before(now.Add(-time.Minute)) || share.EndedAt.After(now.Add(5*time.Minute)) {
					t.Fatalf("the share of %s ended at %s", who, share.EndedAt)
				}
			}
		}
		return names
	}
	public, archived := func(r domain.Repository) domain.Repository { r.Visibility = domain.VisibilityPublic; return r },
		func(r domain.Repository) domain.Repository { r.Archived = true; return r }
	leave := func(t *testing.T, p place) error {
		return storage.RemoveOrganizationMemberWithAudit(ctx, p.organization.ID, p.alex, domain.OrganizationAuditEvent{ID: domain.NewID("aud_"), OrganizationID: p.organization.ID,
			ActorID: p.owner, Action: "organization.member.removed", TargetType: "user", TargetID: p.alex, CreatedAt: now})
	}
	all := []string{"alex here", "alex there", "mina here", "mina there"}
	for name, test := range map[string]struct {
		change func(*testing.T, place) error
		back   func(*testing.T, place) error
		left   []string
	}{
		"nothing": {func(*testing.T, place) error { return nil }, nil, all},
		"a new name": {func(t *testing.T, p place) error {
			p.here.Name = "Another name"
			return storage.CreateRepository(ctx, p.here)
		}, nil, all},
		"public and private again": {func(t *testing.T, p place) error { return storage.CreateRepository(ctx, public(p.here)) },
			func(t *testing.T, p place) error { return storage.CreateRepository(ctx, p.here) }, []string{"alex there", "mina there"}},
		"archived and back": {func(t *testing.T, p place) error { return storage.CreateRepository(ctx, archived(p.here)) },
			func(t *testing.T, p place) error { return storage.CreateRepository(ctx, p.here) }, []string{"alex there", "mina there"}},
		"moved to another space and back": {func(t *testing.T, p place) error {
			other := setUp(t)
			p.here.OwnerNamespaceID, p.here.Slug = other.organization.NamespaceID, "moved"
			return storage.CreateRepository(ctx, p.here)
		}, func(t *testing.T, p place) error { return storage.CreateRepository(ctx, p.here) }, []string{"alex there", "mina there"}},
		"out of the repository and back": {func(t *testing.T, p place) error { return storage.RemoveMember(ctx, p.here.ID, p.alex) },
			func(t *testing.T, p place) error {
				return storage.AddMember(ctx, domain.Membership{RepositoryID: p.here.ID, UserID: p.alex, Role: domain.RoleMember, CreatedAt: now})
			}, []string{"alex there", "mina here", "mina there"}},
		"out of the organization and back": {leave, func(t *testing.T, p place) error {
			return storage.AddOrganizationMember(ctx, domain.OrganizationMembership{OrganizationID: p.organization.ID, UserID: p.alex, Role: domain.OrganizationMember, CreatedAt: now})
		}, []string{"mina here", "mina there"}},
		"out of the team and back": {func(t *testing.T, p place) error { return storage.RemoveTeamMember(ctx, p.team.ID, p.alex) },
			func(t *testing.T, p place) error {
				return storage.PutTeamMember(ctx, domain.TeamMembership{TeamID: p.team.ID, OrganizationID: p.organization.ID, UserID: p.alex, Role: domain.TeamMember, CreatedAt: now})
			}, []string{"alex there", "mina here", "mina there"}},
		"the team loses the repository": {func(t *testing.T, p place) error {
			return storage.RemoveTeamRepositoryGrant(ctx, p.team.ID, p.here.ID)
		}, nil, []string{"alex there", "mina there"}},
		"the team is deleted": {func(t *testing.T, p place) error { return storage.DeleteTeam(ctx, p.team.ID) }, nil, []string{"alex there", "mina there"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := setUp(t)
			// The mark that open pages follow moves where a share ended, and
			// only there.
			mark := func(repo domain.ContentHash) domain.RepositoryRevision {
				t.Helper()
				revision, err := storage.RepositoryRevision(ctx, repo)
				must(t, err)
				return revision
			}
			here, there := mark(p.hereID), mark(p.thereID)
			check := func(when string) {
				t.Helper()
				got := on(t, p)
				if moved, ended := mark(p.hereID) != here, !got["alex here"] || !got["mina here"]; moved != ended {
					t.Errorf("%s: the mark of the repository moved: %v, a share in it ended: %v", when, moved, ended)
				}
				if moved, ended := mark(p.thereID) != there, !got["alex there"] || !got["mina there"]; moved != ended {
					t.Errorf("%s: the mark of the other repository moved: %v, a share in it ended: %v", when, moved, ended)
				}
				for _, one := range test.left {
					if !got[one] {
						t.Errorf("%s: the share of %s ended", when, one)
					}
				}
				if len(got) != len(test.left) {
					t.Errorf("%s: on are %v, want %v", when, got, test.left)
				}
			}
			must(t, test.change(t, p))
			check("after the change")
			if test.back != nil {
				must(t, test.back(t, p))
				check("after it is as before")
			}
		})
	}

	t.Run("on, on again, ended, on again, off", func(t *testing.T) {
		p := setUp(t)
		read := func() *domain.RestShare {
			t.Helper()
			shares, err := storage.ListRestShares(ctx, p.hereID)
			must(t, err)
			for _, share := range shares {
				if share.Account == p.alex {
					return &share
				}
			}
			return nil
		}
		must(t, storage.PutRestShare(ctx, domain.RestShare{RepoID: p.hereID, Account: p.alex, Since: now}))
		if share := read(); share == nil || !share.On() || !share.Since.Equal(began) {
			t.Fatalf("on again while on: %+v", share)
		}
		must(t, storage.CreateRepository(ctx, archived(p.here)))
		must(t, storage.CreateRepository(ctx, p.here))
		must(t, storage.PutRestShare(ctx, domain.RestShare{RepoID: p.hereID, Account: p.alex, Since: now}))
		if share := read(); share == nil || !share.On() || !share.Since.Equal(now) {
			t.Fatalf("on again after it ended: %+v", share)
		}
		must(t, storage.DeleteRestShare(ctx, p.hereID, p.alex))
		must(t, storage.DeleteRestShare(ctx, p.hereID, p.alex))
		if share := read(); share != nil {
			t.Fatalf("off: %+v", share)
		}
		must(t, storage.PutRestShare(ctx, domain.RestShare{RepoID: p.hereID, Account: p.alex, Since: now.Add(time.Second)}))
		if share := read(); share == nil || !share.On() || !share.Since.Equal(now.Add(time.Second)) {
			t.Fatalf("on again after off: %+v", share)
		}
		if err := storage.PutRestShare(ctx, domain.RestShare{RepoID: domain.HashContent([]byte("no such repository")), Account: p.alex, Since: now}); err == nil {
			t.Fatal("a share was stored for a repository that does not exist")
		}
	})
}
