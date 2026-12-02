package backendclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func TestPutAnchoredSessionUsageSendsTheCountsUnderTheSession(t *testing.T) {
	repo := string(domain.HashContent([]byte("synthetic repository")))
	var method, path, sent string
	status, answer := http.StatusOK, `{"stored":1}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, path, sent = r.Method, r.URL.EscapedPath(), string(raw)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
	usage := domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: domain.HashContent([]byte("report")), Slots: []domain.AnchoredUsageSlot{
		{At: "2031-01-02T03:15:00Z", FirstOrdinal: 2, LastOrdinal: 4, Output: 10, Input: 1, CacheWrite: 20, CacheRead: 300, Messages: 2}}}
	receipt, err := client.PutAnchoredSessionUsage(context.Background(), repo, domain.ProviderClaude, "session-1", usage)
	if err != nil || receipt.Stored != 1 {
		t.Fatalf("receipt %+v: %v", receipt, err)
	}
	want := `{"rule_version":1,"body_hash":"` + string(usage.BodyHash) + `","slots":[{"at":"2031-01-02T03:15:00Z","first_ordinal":2,"last_ordinal":4,"output":10,"input":1,"cache_write":20,"cache_read":300,"messages":2}]}`
	if method != http.MethodPut || path != "/api/v1/repos/"+repo+"/anchored-sessions/claude/session-1/usage" || sent != want {
		t.Fatalf("request: %s %s\n%s", method, path, sent)
	}
	// A session without usage sends an empty list, never null.
	if _, err := client.PutAnchoredSessionUsage(context.Background(), repo, domain.ProviderClaude, "session-1", domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: usage.BodyHash}); err != nil || !strings.HasSuffix(sent, `"slots":[]}`) {
		t.Fatalf("no slots: %v\n%s", err, sent)
	}
	// A server from before token usage answers 404 for the route, and the
	// status reaches the caller.
	status, answer = http.StatusNotFound, "404 page not found\n"
	_, err = client.PutAnchoredSessionUsage(context.Background(), repo, domain.ProviderClaude, "session-1", usage)
	var rejection *HTTPError
	if !errors.As(err, &rejection) || rejection.StatusCode() != http.StatusNotFound || rejection.ErrorCode() != "" {
		t.Fatalf("an older server: %v", err)
	}
	// A server that takes usage answers 404 with its code for a session it
	// does not hold, which tells it apart from a server without the route.
	status, answer = http.StatusNotFound, `{"error":{"code":"not_found","message":"anchored session not found"}}`
	_, err = client.PutAnchoredSessionUsage(context.Background(), repo, domain.ProviderClaude, "session-1", usage)
	if !errors.As(err, &rejection) || rejection.StatusCode() != http.StatusNotFound || rejection.ErrorCode() != "not_found" {
		t.Fatalf("a session the server does not hold: %v", err)
	}
	// A key the server cannot hold is not sent.
	path = ""
	if _, err := client.PutAnchoredSessionUsage(context.Background(), repo, domain.ProviderClaude, "../escape", usage); !errors.Is(err, domain.ErrInvalidRef) || path != "" {
		t.Fatalf("an invalid key: %v %q", err, path)
	}
}

func TestGetStoredAnchoredSessionReadsTheReportWithItsHash(t *testing.T) {
	repo := string(domain.HashContent([]byte("synthetic repository")))
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{"repo_id":"` + repo + `","provider":"claude","session_id":"session-1","uploader":"u1","revision":3,"body_hash":"sha256:held",` +
			`"body":{"rule_version":1,"scope":"working-folder","records":2,"segments":[{"first":"m1","last":"m2","first_ordinal":0,"last_ordinal":1,"commands":0,"closes_turn":true,"commits":[]}]}}`))
	}))
	defer server.Close()
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
	stored, err := client.GetStoredAnchoredSession(context.Background(), repo, domain.ProviderClaude, "session-1")
	if err != nil || stored.Revision != 3 || stored.BodyHash != "sha256:held" || stored.Body.Records != 2 || len(stored.Body.Segments) != 1 || stored.Body.Segments[0].LastOrdinal != 1 {
		t.Fatalf("stored %+v: %v", stored, err)
	}
	if path != "/api/v1/repos/"+repo+"/anchored-sessions/claude/session-1" {
		t.Fatalf("path %s", path)
	}
}
