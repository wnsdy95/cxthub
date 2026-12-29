package http

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// publicRead asks path as the caller with token ("" for nobody signed in) and
// answers the status and the body.
func publicRead(t *testing.T, server *httptest.Server, token, path string) (int, []byte) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, body
}

func decodeObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return out
}

// A profile address is answered in one request with what the person's or the
// organization's own public read answers the same caller, and its kind; the
// person's private repositories, email and account ID reach nobody else.
func TestPublicNamespaceAnswersAsThePublicReadOfItsKind(t *testing.T) {
	ctx := inbound.WithSystemActor(t.Context())
	storage := store.NewFSStore(t.TempDir())
	identity := app.NewIdentityService(auth.NewDevVerifier(), storage)
	server := httptest.NewServer(NewServer(app.NewService(storage, storage, storage), identity).Handler())
	defer server.Close()

	tokens := map[string]string{"anonymous": ""}
	users := map[string]domain.User{}
	for _, name := range []string{"person", "visitor", "member"} {
		token := "dev:ns-" + name + "@example.com:" + name
		user, err := identity.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		users[name], tokens[name] = user, token
	}
	person := users["person"]
	public := domain.VisibilityPublic
	createRepository := func(create func() (domain.Repository, error), open bool) domain.Repository {
		t.Helper()
		created, err := create()
		if err != nil {
			t.Fatal(err)
		}
		if open {
			if created, err = identity.UpdateRepositorySettings(ctx, person.ID, created.ID, app.RepositoryPatch{Visibility: &public}); err != nil {
				t.Fatal(err)
			}
		}
		return created
	}
	createRepository(func() (domain.Repository, error) { return identity.CreateRepository(ctx, person, "Shown") }, true)
	hidden := createRepository(func() (domain.Repository, error) { return identity.CreateRepository(ctx, person, "Hidden-Notes") }, false)
	organization, err := identity.CreateOrganization(ctx, person, "Namespace Org", "ns-org")
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.UpdateOrganizationMember(ctx, person.ID, organization.ID, users["member"].ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	logo := "data:image/png;base64,iVBORw0KGgo="
	if _, err := identity.UpdateOrganizationProfile(ctx, person.ID, organization.ID, nil, &logo); err != nil {
		t.Fatal(err)
	}
	site := createRepository(func() (domain.Repository, error) {
		return identity.CreateOrganizationRepository(ctx, person, organization.ID, "Site")
	}, true)
	internal := createRepository(func() (domain.Repository, error) {
		return identity.CreateOrganizationRepository(ctx, person, organization.ID, "Internal-Plans")
	}, false)

	// sameAs checks that the namespace answer is the other read's, with kind.
	sameAs := func(who, kind, namespacePath, ownPath string) map[string]any {
		t.Helper()
		status, body := publicRead(t, server, tokens[who], namespacePath)
		ownStatus, own := publicRead(t, server, tokens[who], ownPath)
		if status != http.StatusOK || ownStatus != http.StatusOK {
			t.Fatalf("%s: %s %d %s; %s %d %s", who, namespacePath, status, body, ownPath, ownStatus, own)
		}
		answer := decodeObject(t, body)
		if answer["kind"] != kind {
			t.Fatalf("%s: %s kind = %v, want %s", who, namespacePath, answer["kind"], kind)
		}
		delete(answer, "kind")
		// The caller's own role in an organization is the namespace read's
		// alone.
		role, hasRole := answer["viewer_role"]
		if hasRole != (kind == "organization") {
			t.Fatalf("%s: %s viewer_role present = %v for kind %s", who, namespacePath, hasRole, kind)
		}
		delete(answer, "viewer_role")
		if want := decodeObject(t, own); !reflect.DeepEqual(answer, want) {
			t.Fatalf("%s: %s = %s\nwant the answer of %s: %s", who, namespacePath, body, ownPath, own)
		}
		if hasRole {
			answer["viewer_role"] = role
		}
		return answer
	}
	repositoryNames := func(answer map[string]any) []string {
		names := []string{}
		for _, repository := range answer["repositories"].([]any) {
			names = append(names, repository.(map[string]any)["name"].(string))
		}
		return names
	}

	for _, who := range []string{"anonymous", "visitor", "member", "person"} {
		profile := sameAs(who, "user", "/api/v1/public/namespaces/"+person.Username, "/api/v1/public/users/"+person.Username)
		user := profile["user"].(map[string]any)
		for _, field := range []string{"email", "id", "show_token_activity", "locale"} {
			if _, ok := user[field]; ok {
				t.Fatalf("%s: the person's %s is answered: %v", who, field, user)
			}
		}
		names := repositoryNames(profile)
		if who == "person" {
			if !reflect.DeepEqual(names, []string{"Hidden-Notes", "Shown"}) && !reflect.DeepEqual(names, []string{"Shown", "Hidden-Notes"}) {
				t.Fatalf("the person sees %v: their own repositories, the private one too, and none of the organization's", names)
			}
			continue
		}
		if !reflect.DeepEqual(names, []string{"Shown"}) {
			t.Fatalf("%s sees %v of the person's repositories, want only the public one", who, names)
		}
		if _, body := publicRead(t, server, tokens[who], "/api/v1/public/namespaces/"+person.Username); strings.Contains(string(body), hidden.ID) || strings.Contains(string(body), person.Email) {
			t.Fatalf("%s is told of the private repository or the email: %s", who, body)
		}
	}

	// Of an organization, people who are not its members are told these fields
	// and no other, signed in or not; its members are told the rest too.
	fieldsOf := func(object map[string]any) []string { return slices.Sorted(maps.Keys(object)) }
	outside := []string{"name", "repositories", "slug", "viewer_role"}
	inside := []string{"created_at", "id", "logo", "name", "repositories", "slug", "viewer_role"}
	for _, who := range []string{"anonymous", "visitor", "member", "person"} {
		profile := sameAs(who, "organization", "/api/v1/public/namespaces/"+organization.Slug, "/api/v1/public/organizations/"+organization.Slug)
		if names := repositoryNames(profile); !reflect.DeepEqual(names, []string{"Site"}) {
			t.Fatalf("%s sees %v of the organization's repositories, want only the public one", who, names)
		}
		want := inside
		if who == "anonymous" || who == "visitor" {
			want = outside
		}
		if got := fieldsOf(profile); !slices.Equal(got, want) {
			t.Fatalf("%s is told %v of the organization, want %v", who, got, want)
		}
		if profile["name"] != organization.Name || profile["slug"] != organization.Slug {
			t.Fatalf("%s: %v, want the organization's name and address", who, profile)
		}
		if got, want := fieldsOf(profile["repositories"].([]any)[0].(map[string]any)), []string{"created_at", "id", "name", "owner_username", "slug", "visibility"}; !slices.Equal(got, want) {
			t.Fatalf("%s is told %v of a public repository, want %v", who, got, want)
		}
		if want := map[string]string{"anonymous": "", "member": "member", "person": "owner"}[who]; profile["viewer_role"] != want {
			t.Fatalf("%s: viewer_role = %v, want %q", who, profile["viewer_role"], want)
		}
		if _, body := publicRead(t, server, tokens[who], "/api/v1/public/namespaces/"+organization.Slug); strings.Contains(string(body), internal.ID) {
			t.Fatalf("%s is told of the organization's private repository: %s", who, body)
		}
	}

	// Without a public repository the organization is, to people who are not
	// its members, a name nobody has: the same answer at both addresses.
	private := domain.VisibilityPrivate
	setSite := func(to domain.Visibility) {
		t.Helper()
		if _, err := identity.UpdateRepositorySettings(ctx, person.ID, site.ID, app.RepositoryPatch{Visibility: &to}); err != nil {
			t.Fatal(err)
		}
	}
	setSite(private)
	for _, who := range []string{"anonymous", "visitor"} {
		for _, path := range []string{"/api/v1/public/namespaces/", "/api/v1/public/organizations/"} {
			status, body := publicRead(t, server, tokens[who], path+organization.Slug)
			unknownStatus, unknown := publicRead(t, server, tokens[who], path+"nobody-here")
			if status != http.StatusNotFound || unknownStatus != http.StatusNotFound || !bytes.Equal(body, unknown) {
				t.Fatalf("%s: %s of a hidden organization %d %s, of a name nobody has %d %s", who, path, status, body, unknownStatus, unknown)
			}
		}
	}
	if names := repositoryNames(sameAs("member", "organization", "/api/v1/public/namespaces/"+organization.Slug, "/api/v1/public/organizations/"+organization.Slug)); len(names) != 0 {
		t.Fatalf("a member sees %v as public", names)
	}
	setSite(public)

	// Neither: the API's own not_found, which a client tells from the router's
	// answer for a path no route has (a server from before this read).
	for _, name := range []string{"nobody-here", "Not_A_Slug"} {
		status, body := publicRead(t, server, tokens["person"], "/api/v1/public/namespaces/"+name)
		var answer struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if status != http.StatusNotFound || json.Unmarshal(body, &answer) != nil || answer.Error.Code != "not_found" {
			t.Fatalf("%s: %d %s, want 404 not_found", name, status, body)
		}
	}
	status, body := publicRead(t, server, "", "/api/v1/public/no-such-route/"+person.Username)
	if status != http.StatusNotFound || json.Valid(body) {
		t.Fatalf("a path no route has: %d %q, want the router's plain 404", status, body)
	}

	// A name both an organization and a person hold, as older data can: the
	// organization, as the profile page shows it.
	both := domain.User{ID: domain.NewID("u_"), Username: organization.Slug, Name: "Same Name"}
	if err := storage.UpsertUser(ctx, both); err != nil {
		t.Fatal(err)
	}
	if status, body := publicRead(t, server, "", "/api/v1/public/users/"+organization.Slug); status != http.StatusOK {
		t.Fatalf("the person with the organization's name: %d %s", status, body)
	}
	for _, who := range []string{"anonymous", "member"} {
		sameAs(who, "organization", "/api/v1/public/namespaces/"+organization.Slug, "/api/v1/public/organizations/"+organization.Slug)
	}
	// To people who are not its members an organization without a public
	// repository does not exist: the name is the person's.
	setSite(private)
	sameAs("member", "organization", "/api/v1/public/namespaces/"+organization.Slug, "/api/v1/public/organizations/"+organization.Slug)
	sameAs("anonymous", "user", "/api/v1/public/namespaces/"+organization.Slug, "/api/v1/public/users/"+organization.Slug)
}
