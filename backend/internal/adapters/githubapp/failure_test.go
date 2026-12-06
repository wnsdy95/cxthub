package githubapp

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// captureAlerts replaces the operator alert log for one test.
func captureAlerts(t *testing.T) *[]string {
	t.Helper()
	var lines []string
	previous := logAlert
	logAlert = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	t.Cleanup(func() { logAlert = previous })
	return &lines
}

// Each way a GitHub step fails is told apart: the App's own credentials, the
// installation, GitHub being down, and the person's code.
func TestGitHubFailuresAreClassified(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		call   func(*Client) error
		reason domain.GitHubFailureReason
		alerts int
	}{
		{"the App JWT refused at start", 401, `{}`, func(c *Client) error { return c.CheckAppAuth(context.Background()) }, domain.GitHubFailureAppAuth, 1},
		{"the App JWT refused for a token", 401, `{}`, func(c *Client) error { _, err := c.InstallationToken(context.Background(), 7); return err }, domain.GitHubFailureAppAuth, 1},
		{"the App JWT refused reading an installation", 401, `{}`, func(c *Client) error { _, err := c.Installation(context.Background(), 7); return err }, domain.GitHubFailureAppAuth, 1},
		{"a suspended installation", 403, `{}`, func(c *Client) error { _, err := c.InstallationToken(context.Background(), 7); return err }, domain.GitHubFailureInstallation, 0},
		{"an installation that is gone", 404, `{}`, func(c *Client) error { _, err := c.Installation(context.Background(), 7); return err }, domain.GitHubFailureInstallation, 0},
		{"GitHub answering 502", 502, `{}`, func(c *Client) error { return c.CheckAppAuth(context.Background()) }, domain.GitHubFailureUnavailable, 0},
		{"a refused client secret", 200, `{"error":"incorrect_client_credentials"}`, func(c *Client) error { _, err := c.Authorize(context.Background(), "code", "verifier", 0); return err }, domain.GitHubFailureAppAuth, 1},
		{"an expired code", 200, `{"error":"bad_verification_code"}`, func(c *Client) error { _, err := c.Authorize(context.Background(), "code", "verifier", 0); return err }, domain.GitHubFailureCode, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			alerts := captureAlerts(t)
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				fmt.Fprint(w, c.body)
			})
			err := c.call(client)
			if reason, _ := domain.GitHubFailureOf(err); reason != c.reason {
				t.Fatalf("classified as %q (%v)", reason, err)
			}
			if len(*alerts) != c.alerts {
				t.Fatalf("alerts %q", *alerts)
			}
			for _, line := range *alerts {
				if !strings.Contains(line, "operator alert:") || strings.Contains(line, "eyJ") || strings.Contains(line, "secret") && !strings.Contains(line, "GitHub App") {
					t.Fatalf("alert %q", line)
				}
			}
		})
	}
}

// GitHub not answering at all is GitHub being unavailable.
func TestGitHubUnreachableIsUnavailable(t *testing.T) {
	client := testClient(t, func(http.ResponseWriter, *http.Request) {})
	client.api = "http://127.0.0.1:1"
	if reason, status := domain.GitHubFailureOf(client.CheckAppAuth(context.Background())); reason != domain.GitHubFailureUnavailable || status != 0 {
		t.Fatal(reason, status)
	}
}

// A revoked key is alerted once per period, not on every request, and the
// alert holds no JWT.
func TestAppAuthAlertIsRateLimited(t *testing.T) {
	alerts := captureAlerts(t)
	var seen []string
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		w.WriteHeader(401)
	})
	for range 5 {
		_ = client.CheckAppAuth(context.Background())
		_, _ = client.InstallationToken(context.Background(), 7)
	}
	if len(*alerts) != 1 || !strings.HasPrefix((*alerts)[0], "github: operator alert:") {
		t.Fatalf("alerts %q", *alerts)
	}
	for _, header := range seen {
		jwt := strings.TrimPrefix(header, "Bearer ")
		if jwt == "" || strings.Contains((*alerts)[0], jwt) {
			t.Fatal("the alert holds the JWT")
		}
	}
}
