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
	repository(func() (domain.Repository, error) {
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

	// An organization, as PublicOrganization answers it, to its members; to
	// anyone else it does not exist.
	for who, viewer := range viewers {
		got, err := identity.PublicNamespace(ctx, organization.Slug, viewer)
		if viewer != person.ID {
			if !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("%s: organization = %+v, %v; want not found", who, got, err)
			}
			if _, _, err := identity.PublicOrganization(ctx, organization.Slug, viewer); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("%s: PublicOrganization = %v; want not found", who, err)
			}
			continue
		}
		record, repositories, wantErr := identity.PublicOrganization(ctx, organization.Slug, viewer)
		if err != nil || wantErr != nil || got.User != nil || got.Organization == nil {
			t.Fatalf("%s: organization = %+v, %v (PublicOrganization err %v)", who, got, err, wantErr)
		}
		if !reflect.DeepEqual(*got.Organization, record) || !reflect.DeepEqual(ids(got.Repositories), ids(repositories)) {
			t.Fatalf("%s: organization = %+v %v, want %+v %v", who, *got.Organization, ids(got.Repositories), record, ids(repositories))
		}
		if !reflect.DeepEqual(ids(got.Repositories), []string{orgOpen.ID}) {
			t.Fatalf("%s sees the organization's %v: its public repository only", who, ids(got.Repositories))
		}
		wantRole := domain.OrganizationRole("")
		if viewer == person.ID {
			wantRole = domain.OrganizationOwner
		}
		if got.ViewerRole != wantRole {
			t.Fatalf("%s: viewer role = %q, want %q", who, got.ViewerRole, wantRole)
		}
	}
	// A person's page names no organization role, even the person's own.
	if self.ViewerRole != "" {
		t.Fatalf("the person's own page has viewer role %q", self.ViewerRole)
	}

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
	if got, err := identity.PublicNamespace(ctx, oldSlug, person.ID); err != nil || got.Organization == nil || got.Organization.Slug != newSlug {
		t.Fatalf("old organization name = %+v, %v", got, err)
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
	if got, err := identity.PublicNamespace(ctx, newSlug, person.ID); err != nil || got.Organization == nil || got.User != nil {
		t.Fatalf("a name both hold, to a member = %+v, %v; want the organization", got, err)
	}
	// To anyone outside it the organization does not exist: the name is the
	// person's.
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

func (failingOrganizationLookup) GetOrganizationBySlug(context.Context, string) (domain.Organization, error) {
	return domain.Organization{}, errOrganizationLookup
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
