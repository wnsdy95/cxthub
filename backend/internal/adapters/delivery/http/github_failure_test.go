package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type failingGitHubConnections struct {
	GitHubConnections
	err error
}

func (g *failingGitHubConnections) Complete(context.Context, string, string, string) (string, error) {
	return "", g.err
}
func (g *failingGitHubConnections) Setup(context.Context, string, string, int64) (app.GitHubStart, error) {
	return app.GitHubStart{}, g.err
}

// A connection step that fails sends the browser back with its reason, and
// logs one line with the reason and GitHub's status, and nothing the request
// carried: no code, state or installation. A refused App credential is an
// operator alert.
func TestGitHubConnectionFailuresAreToldAndLogged(t *testing.T) {
	var lines []string
	previous := githubConnectLog
	githubConnectLog = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { githubConnectLog = previous })
	st := store.NewFSStore(t.TempDir())
	server := NewServer(app.NewService(st, st, st), app.NewIdentityService(auth.NewDevVerifier(), st))
	fake := &failingGitHubConnections{}
	server.SetGitHubConnections(fake, "fixture-secret", "https://example.test/connect/github")
	h := server.Handler()
	const code, state = "secret-oauth-code-123", "secret-state-value-456"
	visit := func(path string) *url.URL {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer dev:github-failure@t.io:Person")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%s answered %d %s", path, w.Code, w.Body)
		}
		location, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		return location
	}
	for _, c := range []struct {
		err    error
		reason domain.GitHubFailureReason
		status string
		alert  bool
	}{
		{&domain.GitHubError{Reason: domain.GitHubFailureState, Err: domain.ErrForbidden}, domain.GitHubFailureState, "0", false},
		{&domain.GitHubError{Reason: domain.GitHubFailureAppAuth, Status: 401, Err: domain.ErrForbidden}, domain.GitHubFailureAppAuth, "401", true},
		{&domain.GitHubError{Reason: domain.GitHubFailureUnavailable, Status: 502, Err: errors.New("GitHub request returned HTTP 502")}, domain.GitHubFailureUnavailable, "502", false},
		{&domain.GitHubError{Status: 404, Err: domain.ErrNotFound}, domain.GitHubFailureInstallation, "404", false},
		{&domain.GitHubError{Reason: domain.GitHubFailureCode, Err: domain.ErrForbidden}, domain.GitHubFailureCode, "0", false},
		{domain.ErrConflict, domain.GitHubFailureChanged, "0", false},
	} {
		fake.err = c.err
		for _, step := range []string{"callback", "setup"} {
			lines = nil
			path := "/api/v1/github/callback?code=" + code + "&state=" + state
			if step == "setup" {
				path = "/api/v1/github/setup?installation_id=987654&state=" + state
			}
			location := visit(path)
			if location.Query().Get("result") != "failed" || location.Query().Get("reason") != string(c.reason) {
				t.Fatalf("%s %s: sent back to %s", step, c.reason, location)
			}
			if len(lines) != 1 {
				t.Fatalf("%s %s: logged %q", step, c.reason, lines)
			}
			line := lines[0]
			if !strings.Contains(line, "step="+step) || !strings.Contains(line, "reason="+string(c.reason)) || !strings.Contains(line, "github_status="+c.status) {
				t.Fatalf("line %q", line)
			}
			if strings.Contains(line, "operator alert:") != c.alert {
				t.Fatalf("alert in %q", line)
			}
			for _, secret := range []string{code, state, "987654", "Bearer"} {
				if strings.Contains(line, secret) {
					t.Fatalf("the line holds %q: %q", secret, line)
				}
			}
		}
	}
	// A cancel on GitHub comes back without a code.
	lines = nil
	if location := visit("/api/v1/github/callback?error=access_denied&state=" + state); location.Query().Get("result") != "cancelled" || len(lines) != 1 || !strings.Contains(lines[0], "reason=cancelled") || strings.Contains(lines[0], state) {
		t.Fatalf("cancel: %s %q", location, lines)
	}
	// A malformed installation is the request's fault.
	lines = nil
	if location := visit("/api/v1/github/setup?installation_id=x&state=" + state); location.Query().Get("reason") != string(domain.GitHubFailureState) {
		t.Fatalf("malformed setup: %s", location)
	}
}

type untouchedGitHubConnections struct {
	GitHubConnections
	calls int
}

func (g *untouchedGitHubConnections) Setup(context.Context, string, string, int64) (app.GitHubStart, error) {
	g.calls++
	return app.GitHubStart{}, errors.New("setup must not run")
}
func (g *untouchedGitHubConnections) Complete(context.Context, string, string, string) (string, error) {
	g.calls++
	return "", errors.New("complete must not run")
}

// After someone saves an installation's settings on GitHub ("Redirect on
// update"), GitHub sends the browser to the setup URL with setup_action=update
// and no state. Signed in or not, it is sent to the connections page with
// result=updated, and nothing is changed for the installation it names.
func TestGitHubSetupUpdateReturnsToConnections(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	server := NewServer(app.NewService(st, st, st), app.NewIdentityService(auth.NewDevVerifier(), st))
	fake := &untouchedGitHubConnections{}
	server.SetGitHubConnections(fake, "fixture-secret", "https://example.test/connect/github")
	h := server.Handler()
	visit := func(path string, signedIn bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if signedIn {
			r.Header.Set("Authorization", "Bearer dev:github-update@t.io:Person")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, c := range []struct {
		path, want string
		signedIn   bool
	}{
		{"/api/v1/github/setup?installation_id=987654&setup_action=update", "https://example.test/connect/github?result=updated&installation=987654", true},
		{"/api/v1/github/setup?installation_id=987654&setup_action=update", "https://example.test/connect/github?result=updated&installation=987654", false},
		{"/api/v1/github/setup?setup_action=update", "https://example.test/connect/github?result=updated", false},
		{"/api/v1/github/setup?installation_id=x%26result%3Dconnected&setup_action=update", "https://example.test/connect/github?result=updated", true},
		{"/api/v1/github/setup?installation_id=-3&setup_action=update", "https://example.test/connect/github?result=updated", false},
	} {
		w := visit(c.path, c.signedIn)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != c.want {
			t.Fatalf("%s (signed in %v): %d %q", c.path, c.signedIn, w.Code, w.Header().Get("Location"))
		}
		if w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("%s: referrer policy %q", c.path, w.Header().Get("Referrer-Policy"))
		}
	}
	if fake.calls != 0 {
		t.Fatalf("an update return reached the connection service %d times", fake.calls)
	}
	// An approval request is answered as before, and a setup with a state
	// still needs a signed-in person.
	if w := visit("/api/v1/github/setup?setup_action=request", true); w.Header().Get("Location") != "https://example.test/connect/github?result=approval-required" {
		t.Fatalf("request: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := visit("/api/v1/github/setup?installation_id=987654&setup_action=install&state=s", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out install: %d", w.Code)
	}
	if w := visit("/api/v1/github/setup?installation_id=987654&setup_action=update&state=s", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out update with a state: %d", w.Code)
	}
}
