package app

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The web app routes the first segment of an address to a page or to a
// space; the names it keeps for pages are the names no user or organization
// may take. The two lists must stay the same. The web app is not in the
// backend's own export, so the test runs only beside it.
func TestReservedNamesMatchTheWebRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../../frontend/web/src/route.ts")
	if os.IsNotExist(err) {
		t.Skip("the web app is not beside this backend")
	}
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`const RESERVED = new Set\(\[([^\]]*)\]\)`).FindSubmatch(raw)
	if list == nil {
		t.Fatal("route.ts names no RESERVED set")
	}
	var web []string
	for _, name := range regexp.MustCompile(`'([a-z]+)'`).FindAllSubmatch(list[1], -1) {
		web = append(web, string(name[1]))
	}
	var server []string
	for name := range reservedUsernames {
		server = append(server, name)
	}
	slices.Sort(web)
	slices.Sort(server)
	if !slices.Equal(web, server) || !slices.Contains(server, "legal") {
		t.Fatalf("the web app reserves\n%v\nthe server reserves\n%v", web, server)
	}
}

// The install scripts are served at /install and /install.ps1, and the landing page's images under /landing/. No new
// user or organization may take those names.
func TestInstallAndLandingAreReservedForNewClaims(t *testing.T) {
	ctx := systemTestContext()
	st := store.NewFSStore(t.TempDir())
	owner := domain.User{ID: "reserved-owner", Email: "owner@example.test", Name: "Owner", Username: "owner"}
	if err := st.UpsertUser(ctx, owner); err != nil {
		t.Fatal(err)
	}
	svc := NewIdentityService(nil, st)
	for _, name := range []string{"install", "landing"} {
		if !reservedUsernames[name] {
			t.Fatalf("%q is not reserved", name)
		}
		if _, err := svc.CreateOrganization(ctx, owner, "Reserved "+name, name); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("CreateOrganization slug %q error = %v, want validation", name, err)
		}
		if _, err := svc.UpdateProfile(ctx, owner, &name, nil, nil, nil); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("renaming to %q error = %v, want conflict", name, err)
		}
		// A new account whose email would make the name gets the next free one.
		newcomer := domain.User{ID: "new-" + name, Email: name + "@example.test", Name: "Newcomer"}
		got, err := NewIdentityService(organizationTestVerifier{user: newcomer}, st).Authenticate(ctx, "idp-token")
		if err != nil {
			t.Fatal(err)
		}
		if got.Username != name+"-2" {
			t.Fatalf("generated username = %q, want %s-2", got.Username, name)
		}
	}
}

// A reservation stops new claims only: an account that already holds a newly reserved name keeps it when it signs in
// and when it changes its other settings.
func TestExistingHolderOfReservedNameKeepsIt(t *testing.T) {
	ctx := systemTestContext()
	st := store.NewFSStore(t.TempDir())
	holder := domain.User{ID: "install-holder", Email: "someone@example.test", Name: "Holder", Username: "install"}
	if err := st.UpsertUser(ctx, holder); err != nil {
		t.Fatal(err)
	}
	got, err := NewIdentityService(organizationTestVerifier{user: holder}, st).Authenticate(ctx, "idp-token")
	if err != nil || got.Username != "install" {
		t.Fatalf("sign-in username = %q err=%v, want install", got.Username, err)
	}
	same, nickname := "install", "Holder Nick"
	updated, err := NewIdentityService(nil, st).UpdateProfile(ctx, got, &same, &nickname, nil, nil)
	if err != nil || updated.Username != "install" || updated.Nickname != nickname {
		t.Fatalf("profile update = %+v err=%v, want the name kept", updated, err)
	}
}
