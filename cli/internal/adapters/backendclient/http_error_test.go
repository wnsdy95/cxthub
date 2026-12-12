package backendclient

import (
	"strings"
	"testing"
)

func TestHTTPErrorPreservesEndpointWithoutQueryCredentials(t *testing.T) {
	for _, body := range []string{`{"error":{"code":"not_found","message":"not found"}}`, `not found`} {
		err := newHTTPError(404, "GET", "https://private-user:private-password@example.test/repos/repo/memories?token=private-token#private-fragment", []byte(body))
		got := err.Error()
		if !strings.Contains(got, "GET /repos/repo/memories") || !strings.Contains(got, "404") {
			t.Fatal(got)
		}
		for _, private := range []string{"private-user", "private-password", "private-token", "private-fragment", "example.test"} {
			if strings.Contains(got, private) {
				t.Fatal("URL credentials/query leaked", got)
			}
		}
		if err.StatusCode() != 404 {
			t.Fatal("status classification changed")
		}
	}
}

// A Require SSO refusal names the server's verification page as a full
// address on the server the request went to, never on another host.
func TestHTTPErrorNamesTheEnterpriseVerificationPage(t *testing.T) {
	body := `{"error":{"code":"enterprise_sso_required","message":"the Enterprise \"acme\" requires single sign-on for this repository: verify with its identity provider at /enterprises/acme?tab=identity","details":{"enterprise":"acme","reason":"sso","verify_path":"/enterprises/acme?tab=identity"}}}`
	err := newHTTPError(403, "GET", "/repos/x", []byte(body))
	err.resolveVerifyURL("https://cxthub.example.test/api/v1")
	if err.VerifyURL != "https://cxthub.example.test/enterprises/acme?tab=identity" || !strings.Contains(err.Error(), "at https://cxthub.example.test/enterprises/acme?tab=identity") {
		t.Fatal(err.VerifyURL, err.Error())
	}
	for _, path := range []string{"//evil.example/enterprises/acme", "https://evil.example/enterprises/acme", "/settings/account", "/enterprises/a b"} {
		other := newHTTPError(403, "GET", "/repos/x", []byte(strings.Replace(body, `"verify_path":"/enterprises/acme?tab=identity"`, `"verify_path":"`+path+`"`, 1)))
		other.resolveVerifyURL("https://cxthub.example.test/api/v1")
		if other.VerifyURL != "" {
			t.Fatal("accepted", path, other.VerifyURL)
		}
	}
	plain := newHTTPError(403, "GET", "/repos/x", []byte(strings.Replace(body, "enterprise_sso_required", "forbidden", 1)))
	plain.resolveVerifyURL("https://cxthub.example.test/api/v1")
	if plain.VerifyURL != "" {
		t.Fatal("a plain refusal named a verification page")
	}
}
