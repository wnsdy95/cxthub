package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestPublicNamespace(t *testing.T) {
	runPublicNamespace(t, store.NewFSStore(t.TempDir()))
}

// runPublicNamespace checks that a profile address is answered as exactly one
// of PublicOrganization and PublicUser answers the same caller, and as
// nothing when neither does.
func runPublicNamespace(t *testing.T, st teamTestStore) {
	t.Helper()
	ctx := systemTestContext()
	suffix := domain.NewID("")[:10]
	identity := NewIdentityService(nil, st)
	person := domain.User{ID: domain.NewID("u_"), Username: "person-" + suffix, Email: "person-" + suffix + "@example.test", Name: "Person"}
	visitor := domain.User{ID: domain.NewID("u_"), Username: "visitor-" + suffix, Email: "visitor-" + suffix + "@example.test", Name: "Visitor"}
	for _, user := range []domain.User{person, visitor} {
		if err := st.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	public := domain.VisibilityPublic
	repository := func(create func() (domain.Repository, error), open bool) domain.Repository {
		t.Helper()
		created, err := create()
		if err != nil {
			t.Fatal(err)
		}
		if open {
			if created, err = identity.UpdateRepositorySettings(ctx, person.ID, created.ID, RepositoryPatch{Visibility: &public}); err != nil {
				t.Fatal(err)
			}
		}
		return created
	}
	ownOpen := repository(func() (domain.Repository, error) { return identity.CreateRepository(ctx, person, "Open") }, true)
	ownClosed := repository(func() (domain.Repository, error) { return identity.CreateRepository(ctx, person, "Closed") }, false)
	organization, err := identity.CreateOrganization(ctx, person, "Acme", "acme-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	orgOpen := repository(func() (domain.Repository, error) {
		return identity.CreateOrganizationRepository(ctx, person, organization.ID, "Site")
	}, true)
	orgClosed := repository(func() (domain.Repository, error) {
		return identity.CreateOrganizationRepository(ctx, person, organization.ID, "Internal")
	}, false)
	ids := func(repositories []domain.Repository) []string {
		out := []string{}
		for _, repository := range repositories {
			out = append(out, repository.ID)
		}
		slices.Sort(out)
		return out
	}
	sorted := func(values ...string) []string { slices.Sort(values); return values }
	viewers := map[string]string{"anonymous": "", "visitor": visitor.ID, "the person": person.ID}

	// A person, to each caller as PublicUser answers that caller.
	for who, viewer := range viewers {
		got, err := identity.PublicNamespace(ctx, person.Username, viewer)
		user, repositories, wantErr := identity.PublicUser(ctx, person.Username, viewer)
		if err != nil || wantErr != nil || got.Organization != nil || got.User == nil {
			t.Fatalf("%s: person = %+v, %v (PublicUser err %v)", who, got, err, wantErr)
		}
		if !reflect.DeepEqual(*got.User, user) || !reflect.DeepEqual(ids(got.Repositories), ids(repositories)) {
			t.Fatalf("%s: person = %+v %v, want %+v %v", who, *got.User, ids(got.Repositories), user, ids(repositories))
		}
	}
	anonymous, _ := identity.PublicNamespace(ctx, person.Username, "")
	if !reflect.DeepEqual(ids(anonymous.Repositories), []string{ownOpen.ID}) || anonymous.User.Email != "" {
		t.Fatalf("an anonymous caller sees %v and email %q: only the public repository of the person's own, and no email", ids(anonymous.Repositories), anonymous.User.Email)
	}
	self, _ := identity.PublicNamespace(ctx, person.Username, person.ID)
	if !reflect.DeepEqual(ids(self.Repositories), sorted(ownOpen.ID, ownClosed.ID)) {
		t.Fatalf("the person sees %v: their own repositories, private ones included, and no organization's", ids(self.Repositories))
	}

	// An organization, as PublicOrganization answers it: its name, its slug and
	// its public repositories to everyone, the rest to its members alone.
	for who, viewer := range viewers {
		got, err := identity.PublicNamespace(ctx, organization.Slug, viewer)
		page, wantErr := identity.PublicOrganization(ctx, organization.Slug, viewer)
		if err != nil || wantErr != nil || got.User != nil || got.Organization == nil {
			t.Fatalf("%s: organization = %+v, %v (PublicOrganization err %v)", who, got, err, wantErr)
		}
		if !reflect.DeepEqual(*got.Organization, page) {
			t.Fatalf("%s: organization = %+v, want %+v", who, *got.Organization, page)
		}
		if page.Name != organization.Name || page.Slug != organization.Slug || !reflect.DeepEqual(ids(page.Repositories), []string{orgOpen.ID}) {
			t.Fatalf("%s sees %q %q and %v: want its name, its slug and its public repository only", who, page.Name, page.Slug, ids(page.Repositories))
		}
		if viewer == person.ID {
			if page.Record == nil || page.Record.ID != organization.ID || page.ViewerRole != domain.OrganizationOwner {
				t.Fatalf("%s: record %+v and role %q, want the organization's and owner", who, page.Record, page.ViewerRole)
			}
		} else if page.Record != nil || page.ViewerRole != "" {
			t.Fatalf("%s is no member and is given the record %+v and the role %q", who, page.Record, page.ViewerRole)
		}
	}
	// The oldest first, for everyone; an archived one can still be read.
	archived := true
	orgSecond := repository(func() (domain.Repository, error) {
		return identity.CreateOrganizationRepository(ctx, person, organization.ID, "Archive")
	}, true)
	if _, err := identity.UpdateRepositorySettings(ctx, person.ID, orgSecond.ID, RepositoryPatch{Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	for who, viewer := range viewers {
		page, err := identity.PublicOrganization(ctx, organization.Slug, viewer)
		if err != nil || len(page.Repositories) != 2 || page.Repositories[0].ID != orgOpen.ID || page.Repositories[1].ID != orgSecond.ID {
			t.Fatalf("%s sees %+v, %v; want the two public repositories, the oldest first", who, page.Repositories, err)
		}
	}
	if anonymous, err := identity.PublicOrganization(ctx, organization.Slug, ""); err != nil || slices.ContainsFunc(anonymous.Repositories, func(r domain.Repository) bool { return r.ID == orgClosed.ID }) {
		t.Fatalf("a visitor sees %+v, %v; want no private repository", anonymous.Repositories, err)
	}
	// Without a public repository it does not exist outside: the same answer
	// as for a name nobody has. Its members still open it.
	private := domain.VisibilityPrivate
	setVisibility := func(to domain.Visibility, repositories ...domain.Repository) {
		t.Helper()
		for _, repository := range repositories {
			if _, err := identity.UpdateRepositorySettings(ctx, person.ID, repository.ID, RepositoryPatch{Visibility: &to}); err != nil {
				t.Fatal(err)
			}
		}
	}
	setVisibility(private, orgOpen, orgSecond)
	for who, viewer := range viewers {
		page, err := identity.PublicOrganization(ctx, organization.Slug, viewer)
		if viewer == person.ID {
			if err != nil || page.Record == nil || page.Repositories == nil || len(page.Repositories) != 0 {
				t.Fatalf("%s: a page without a public repository = %+v, %v", who, page, err)
			}
			continue
		}
		_, unknownErr := identity.PublicOrganization(ctx, "nobody-"+suffix, viewer)
		if !errors.Is(err, domain.ErrNotFound) || err.Error() != unknownErr.Error() || !reflect.DeepEqual(page, PublicOrganization{}) {
			t.Fatalf("%s: PublicOrganization = %+v, %v; want the answer for a name nobody has, %v", who, page, err, unknownErr)
		}
		if got, err := identity.PublicNamespace(ctx, organization.Slug, viewer); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: PublicNamespace = %+v, %v; want not found", who, got, err)
		}
	}
	setVisibility(public, orgOpen)

	// Neither: not found, also for a name no organization's slug can be.
	for _, name := range []string{"nobody-" + suffix, "Not_A_Slug_" + suffix} {
		if got, err := identity.PublicNamespace(ctx, name, person.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s = %+v, %v; want not found", name, got, err)
		}
	}

	// A renamed organization's old name opens it, as PublicOrganization does;
	// a renamed person's old handle opens nothing, as PublicUser does, though
	// the registry keeps it for the person's repository addresses.
	oldSlug, newSlug := organization.Slug, "acme-renamed-"+suffix
	if _, err := identity.RenameCollaborationSpace(ctx, person.ID, "organization", organization.ID, oldSlug, newSlug); err != nil {
		t.Fatal(err)
	}
	for who, viewer := range viewers {
		if got, err := identity.PublicNamespace(ctx, oldSlug, viewer); err != nil || got.Organization == nil || got.Organization.Slug != newSlug {
			t.Fatalf("%s: old organization name = %+v, %v", who, got, err)
		}
	}
	oldHandle, newHandle := person.Username, "person-renamed-"+suffix
	if _, err := identity.UpdateProfile(ctx, person, &newHandle, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := identity.PublicNamespace(ctx, oldHandle, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("old handle = %+v, %v; want not found", got, err)
	}
	if got, err := identity.PublicNamespace(ctx, newHandle, ""); err != nil || got.User == nil || got.User.Username != newHandle {
		t.Fatalf("new handle = %+v, %v", got, err)
	}

	// A handle no organization's slug can be, kept from before handles were
	// slugs: the organization read refuses the name, and the person answers.
	legacy := domain.User{ID: domain.NewID("u_"), Username: "Legacy_" + suffix, Name: "Legacy"}
	if err := st.UpsertUser(ctx, legacy); err != nil {
		t.Fatalf("legacy: %v", err)
	}
	if got, err := identity.PublicNamespace(ctx, legacy.Username, ""); err != nil || got.User == nil || got.User.ID != legacy.ID {
		t.Fatalf("legacy handle = %+v, %v", got, err)
	}

	// A name both an organization and a person hold. PostgreSQL refuses to
	// store it, since one name has one owner there; the file store keeps it,
	// and it is answered with the organization, as the profile page shows it.
	both := domain.User{ID: domain.NewID("u_"), Username: newSlug, Name: "Both"}
	if err := st.UpsertUser(ctx, both); errors.Is(err, domain.ErrConflict) {
		if _, isFile := st.(*store.FSStore); isFile {
			t.Fatalf("the file store refused a person with the organization's name: %v", err)
		}
		return
	} else if err != nil {
		t.Fatalf("both: %v", err)
	}
	if _, _, err := identity.PublicUser(ctx, newSlug, ""); err != nil {
		t.Fatalf("the person with the organization's name does not answer: %v", err)
	}
	for who, viewer := range viewers {
		if got, err := identity.PublicNamespace(ctx, newSlug, viewer); err != nil || got.Organization == nil || got.User != nil {
			t.Fatalf("a name both hold, to %s = %+v, %v; want the organization", who, got, err)
		}
	}
	// Without a public repository the organization does not exist outside it:
	// the name is the person's.
	setVisibility(private, orgOpen)
	if got, err := identity.PublicNamespace(ctx, newSlug, person.ID); err != nil || got.Organization == nil || got.User != nil {
		t.Fatalf("a name both hold, to a member = %+v, %v; want the organization", got, err)
	}
	if got, err := identity.PublicNamespace(ctx, newSlug, ""); err != nil || got.Organization != nil || got.User == nil {
		t.Fatalf("a name both hold, to a stranger = %+v, %v; want the person", got, err)
	}
}

// failingOrganizationLookup fails the organization read the way a store does
// when it cannot answer.
type failingOrganizationLookup struct {
	*store.FSStore
}

var errOrganizationLookup = errors.New("organization store unavailable")

func (failingOrganizationLookup) GetVisibleOrganization(context.Context, string, string) (domain.Organization, error) {
	return domain.Organization{}, errOrganizationLookup
}

// countedOrganizationReads notes the reads of an organization's page.
type countedOrganizationReads struct {
	*store.FSStore
	reads *[]string
}

func (s countedOrganizationReads) note(name string) { *s.reads = append(*s.reads, name) }

func (s countedOrganizationReads) GetOrganizationBySlug(ctx context.Context, slug string) (domain.Organization, error) {
	s.note("organization")
	return s.FSStore.GetOrganizationBySlug(ctx, slug)
}

func (s countedOrganizationReads) GetVisibleOrganization(ctx context.Context, slug, viewer string) (domain.Organization, error) {
	s.note("visible organization")
	return s.FSStore.GetVisibleOrganization(ctx, slug, viewer)
}

func (s countedOrganizationReads) GetOrganizationMembership(ctx context.Context, organization, user string) (domain.OrganizationMembership, error) {
	s.note("membership")
	return s.FSStore.GetOrganizationMembership(ctx, organization, user)
}

func (s countedOrganizationReads) ListRepositoriesForNamespace(ctx context.Context, namespace string) ([]domain.Repository, error) {
	s.note("repositories")
	return s.FSStore.ListRepositoriesForNamespace(ctx, namespace)
}

// An organization that is not shown to the viewer costs the reads of a name
// nobody has, so how long the answer takes does not tell the two apart.
func TestHiddenOrganizationIsRefusedByTheReadsOfAnUnknownName(t *testing.T) {
	var reads []string
	f := makeTeamFixture(t, countedOrganizationReads{store.NewFSStore(t.TempDir()), &reads})
	for _, viewer := range []string{"", f.outsider.ID} {
		read := func(name string) []string {
			t.Helper()
			reads = nil
			if got, err := f.identity.PublicNamespace(t.Context(), name, viewer); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("%s to %q = %+v, %v; want not found", name, viewer, got, err)
			}
			return reads
		}
		if hidden, unknown := read(f.organization.Slug), read("nobody-here"); !slices.Equal(hidden, unknown) {
			t.Fatalf("to %q a hidden organization reads %v, an unknown name %v", viewer, hidden, unknown)
		}
	}
}

// An organization read that fails is not taken for the organization's
// absence: the person with the name is not answered in its place.
func TestPublicNamespaceReturnsAFailedOrganizationRead(t *testing.T) {
	ctx := systemTestContext()
	st := failingOrganizationLookup{store.NewFSStore(t.TempDir())}
	person := domain.User{ID: domain.NewID("u_"), Username: "person", Name: "Person"}
	if err := st.UpsertUser(ctx, person); err != nil {
		t.Fatal(err)
	}
	identity := NewIdentityService(nil, st)
	if got, err := identity.PublicNamespace(ctx, person.Username, ""); !errors.Is(err, errOrganizationLookup) {
		t.Fatalf("PublicNamespace = %+v, %v; want the organization read's error", got, err)
	}
}
