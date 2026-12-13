package githubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// tokenRequestPermissions reads the permissions an installation token request
// asked for.
func tokenRequestPermissions(t *testing.T, r *http.Request) map[string]string {
	t.Helper()
	var body struct {
		Permissions map[string]string `json:"permissions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("token request body: %v", err)
	}
	return body.Permissions
}

func tokenAnswer(w http.ResponseWriter, token string, permissions map[string]string) {
	raw, _ := json.Marshal(permissions)
	fmt.Fprintf(w, `{"token":%q,"expires_at":%q,"permissions":%s}`, token, time.Now().Add(time.Hour).UTC().Format(time.RFC3339), raw)
}

func TestInstallationTokensAskForReadAccessOnly(t *testing.T) {
	want := map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read", "members": "read"}
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/app/installations/9/access_tokens" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		got := tokenRequestPermissions(t, r)
		if !maps.Equal(got, want) {
			t.Errorf("the token asked for %v, want %v", got, want)
		}
		tokenAnswer(w, "read-token", got)
	})
	if token, err := client.InstallationToken(context.Background(), 9); err != nil || token != "read-token" {
		t.Fatalf("token %q, %v", token, err)
	}
}

func TestInstallationTokenThatCanWriteIsRefused(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		tokenAnswer(w, "write-token", map[string]string{"metadata": "read", "contents": "write"})
	})
	for range 2 {
		if token, err := client.InstallationToken(context.Background(), 9); !errors.Is(err, domain.ErrIntegrity) || token != "" {
			t.Fatalf("a token that can write was used: %q, %v", token, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("a refused token was kept: %d requests", calls.Load())
	}
}

func TestInstallationTokenNarrowsToWhatTheInstallationHolds(t *testing.T) {
	var mints, lookups atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/app/installations/9/access_tokens":
			got := tokenRequestPermissions(t, r)
			if mints.Add(1) == 1 {
				// A personal account holds no organization Members.
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"message":"The permissions requested are not granted to this installation."}`)
				return
			}
			want := map[string]string{"metadata": "read", "contents": "read", "pull_requests": "read"}
			if !maps.Equal(got, want) {
				t.Errorf("the second token asked for %v, want %v", got, want)
			}
			tokenAnswer(w, "narrow-token", got)
		case r.Method == "GET" && r.URL.Path == "/app/installations/9":
			lookups.Add(1)
			fmt.Fprint(w, `{"id":9,"app_id":42,"account":{"id":20,"login":"person","type":"User"},"permissions":{"metadata":"read","contents":"write","workflows":"write","pull_requests":"read"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	if token, err := client.InstallationToken(context.Background(), 9); err != nil || token != "narrow-token" {
		t.Fatalf("token %q, %v", token, err)
	}
	if mints.Load() != 2 || lookups.Load() != 1 {
		t.Fatalf("%d token requests and %d installation lookups, want 2 and 1", mints.Load(), lookups.Load())
	}
}

func TestInstallationTokenRefusedTwiceIsAnError(t *testing.T) {
	var mints atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, `{"id":9,"app_id":42,"account":{"id":20,"login":"person","type":"User"},"permissions":{"metadata":"read"}}`)
			return
		}
		mints.Add(1)
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{}`)
	})
	var failure *domain.GitHubError
	if token, err := client.InstallationToken(context.Background(), 9); !errors.As(err, &failure) || failure.Status != http.StatusUnprocessableEntity || token != "" {
		t.Fatalf("token %q, %v", token, err)
	}
	if mints.Load() != 2 {
		t.Fatalf("%d token requests, want 2", mints.Load())
	}
}

func TestReadWithinAsksOnlyForReadAccess(t *testing.T) {
	got := readWithin(map[string]string{"contents": "write", "members": "read", "workflows": "write", "administration": "write"})
	want := map[string]string{"metadata": "read", "contents": "read", "members": "read"}
	if !maps.Equal(got, want) {
		t.Fatalf("readWithin = %v, want %v", got, want)
	}
	if got := readWithin(nil); !maps.Equal(got, map[string]string{"metadata": "read"}) {
		t.Fatalf("readWithin(nil) = %v", got)
	}
}
