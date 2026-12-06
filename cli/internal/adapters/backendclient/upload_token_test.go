package backendclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

type seenRequest struct {
	method, path, upload, machine, authorization string
}

func uploadTokenServer(t *testing.T, status int, body string) (*httptest.Server, *[]seenRequest) {
	t.Helper()
	var mu sync.Mutex
	seen := &[]seenRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*seen = append(*seen, seenRequest{r.Method, r.URL.Path, r.Header.Get(UploadTokenHeader), r.Header.Get("X-Cxt-Machine"), r.Header.Get("Authorization")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, seen
}

// Without a login the upload token goes with the upload routes only, and with
// a login it never goes.
func TestUploadTokenGoesOnlyWithUploadsAndWithoutALogin(t *testing.T) {
	setTestHome(t)
	server, seen := uploadTokenServer(t, http.StatusOK, `{}`)
	repo := "sha256:" + strings.Repeat("a", 64)
	for _, login := range []string{"", "sess_cli_login"} {
		*seen = nil
		client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return login }).
			WithUploadToken(func() string { return "cxt_up_test" })
		ctx := context.Background()
		_ = client.ReportCollector(ctx, repo, domain.CollectorReport{})
		_, _ = client.PullSettings(ctx, repo, "claude")
		_, _ = client.ResolveRepositoryConnection(ctx, "https://cxthub.test/a/b")
		if len(*seen) != 3 {
			t.Fatalf("requests %+v", *seen)
		}
		collector, settings, lookup := (*seen)[0], (*seen)[1], (*seen)[2]
		if login != "" {
			for _, request := range *seen {
				if request.upload != "" || request.authorization != "Bearer "+login {
					t.Fatalf("a signed-in request carried %+v", request)
				}
			}
			continue
		}
		if collector.upload != "cxt_up_test" || collector.machine == "" || collector.authorization != "" {
			t.Fatalf("the collector report went %+v", collector)
		}
		if lookup.upload != "cxt_up_test" {
			t.Fatalf("the address lookup went %+v", lookup)
		}
		if settings.upload != "" || settings.authorization != "" {
			t.Fatalf("a settings read carried %+v", settings)
		}
	}
}

// An upload token never goes over plain HTTP to another computer.
func TestUploadTokenNeedsHTTPSOrThisComputer(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://api.cxthub.io/api/v1":         true,
		"http://127.0.0.1:8080/api/v1":         true,
		"http://localhost:8080/api/v1":         true,
		"http://api.example.test/api/v1":       false,
		"https://user@api.example.test/api/v1": false,
	} {
		if got := uploadTokenDestination(endpoint); got != want {
			t.Fatalf("%s: %v", endpoint, got)
		}
	}
}

// A refused upload token is said once, until it works again.
func TestUploadTokenRefusalIsSaidOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(authcfg.UploadTokenEnv, "")
	t.Setenv(authcfg.ClaudeCodeRemoteEnv, "1")
	server, _ := uploadTokenServer(t, http.StatusUnauthorized, `{"error":{"code":"upload_token_invalid","message":"no"}}`)
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "" }).WithUploadToken(authcfg.UploadToken)
	repo := "sha256:" + strings.Repeat("b", 64)
	stderr := os.Stderr
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = write
	for range 3 {
		if err := client.ReportCollector(context.Background(), repo, domain.CollectorReport{}); err == nil {
			t.Fatal("the refusal was not an error")
		}
	}
	os.Stderr = stderr
	_ = write.Close()
	buffer := make([]byte, 4096)
	n, _ := read.Read(buffer)
	if count := strings.Count(string(buffer[:n]), "no upload token is set for this cloud environment"); count != 1 {
		t.Fatalf("the refusal was said %d times: %q", count, buffer[:n])
	}
	if _, _, refused := authcfg.UploadTokenRefusedAt(); !refused {
		t.Fatal("the refusal was not written down")
	}
	if _, err := os.Stat(filepath.Join(home, ".cxt", "upload-token-refused")); err != nil {
		t.Fatal(err)
	}
	authcfg.ClearUploadTokenRefused()
	if _, _, refused := authcfg.UploadTokenRefusedAt(); refused {
		t.Fatal("the refusal was kept after the token worked")
	}
}

// A generic 401 to a request that carried the header means the header was
// dropped on the way, not that the token is wrong.
func TestUploadTokenDroppedOnTheWayIsToldApart(t *testing.T) {
	setTestHome(t)
	t.Setenv(authcfg.UploadTokenEnv, "cxt_up_test")
	server, _ := uploadTokenServer(t, http.StatusUnauthorized, `{"error":{"code":"unauthenticated","message":"Login required"}}`)
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "" }).WithUploadToken(authcfg.UploadToken)
	stderr := os.Stderr
	_, write, _ := os.Pipe()
	os.Stderr = write
	_ = client.ReportCollector(context.Background(), "sha256:"+strings.Repeat("c", 64), domain.CollectorReport{})
	os.Stderr = stderr
	_ = write.Close()
	if _, why, refused := authcfg.UploadTokenRefusedAt(); !refused || why != authcfg.UploadTokenNotReceived {
		t.Fatalf("refused %v why %q", refused, why)
	}
}

// setTestHome gives the test its own home folder, on Windows too.
func setTestHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}
