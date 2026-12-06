package backendclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func TestReportCollectorSendsThePushesAndWhatWentWrong(t *testing.T) {
	repo := string(domain.HashContent([]byte("synthetic repository")))
	var method, path, auth string
	var sent map[string]any
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, auth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		sent = nil
		_ = json.Unmarshal(raw, &sent)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"heard":true}`))
		} else {
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"forbidden"}}`))
		}
	}))
	defer server.Close()
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
	sha := strings.Repeat("a", 40)
	report := domain.CollectorReport{Machine: "laptop", Version: "1.2.3", RunError: "the upload was refused", Pushes: []domain.RecordedPush{{Branch: "main", SHA: sha, AtSec: 1_900_000_000}}}
	if err := client.ReportCollector(context.Background(), repo, report); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPut || path != "/api/v1/repos/"+repo+"/collector" || auth != "Bearer synthetic-token" {
		t.Fatalf("request: %s %s auth=%q", method, path, auth)
	}
	want := map[string]any{"machine": "laptop", "cxt_version": "1.2.3", "run_error": "the upload was refused",
		"pushes": []any{map[string]any{"branch": "main", "sha": sha, "at": float64(1_900_000_000)}}}
	if !reflect.DeepEqual(sent, want) {
		t.Fatalf("sent = %v", sent)
	}
	// A collector with nothing to name still sends a list: the server refuses a report without one.
	if err := client.ReportCollector(context.Background(), repo, domain.CollectorReport{}); err != nil || !reflect.DeepEqual(sent, map[string]any{"pushes": []any{}}) {
		t.Fatalf("a report that names nothing: %v %v", sent, err)
	}
	status = http.StatusForbidden
	if err := client.ReportCollector(context.Background(), repo, report); err == nil {
		t.Fatal("a refused report was reported as sent")
	}
	// What is no repository identity is refused here: no request is made of it.
	status, method = http.StatusOK, ""
	if err := client.ReportCollector(context.Background(), "not-a-repository", report); err == nil || method != "" {
		t.Fatalf("a malformed repository identity was sent (%q): %v", method, err)
	}
}

// A server from before cloud collectors refuses the session's fields by name:
// the report is sent once more without them. Any other refusal is not
// answered so, and a report without them is sent once.
func TestReportCollectorDropsTheCloudSessionForAnOlderServer(t *testing.T) {
	repo := string(domain.HashContent([]byte("synthetic repository")))
	var sent []map[string]any
	refuse := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		sent = append(sent, body)
		w.Header().Set("Content-Type", "application/json")
		if _, named := body["cloud_session"]; named && refuse != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"bad_request","message":"json: unknown field \"` + refuse + `\""}}`))
			return
		}
		_, _ = w.Write([]byte(`{"heard":true}`))
	}))
	defer server.Close()
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
	report := domain.CollectorReport{Machine: "vm", ShortLived: true,
		Cloud: &domain.CollectorCloudSession{Provider: "claude", ID: "cse_01Synthetic", Transcript: "3145f26e-0000-4000-8000-000000000000"}}
	// A newer server takes it at once.
	if err := client.ReportCollector(context.Background(), repo, report); err != nil || len(sent) != 1 {
		t.Fatalf("a newer server: %v %v", sent, err)
	}
	if cloud, _ := sent[0]["cloud_session"].(map[string]any); cloud["id"] != "cse_01Synthetic" || cloud["provider"] != "claude" || sent[0]["short_lived"] != true {
		t.Fatalf("what a newer server was sent: %v", sent[0])
	}
	// An older server refuses the field by name: sent again without it.
	for _, field := range []string{"cloud_session", "short_lived"} {
		sent, refuse = nil, field
		if err := client.ReportCollector(context.Background(), repo, report); err != nil || len(sent) != 2 {
			t.Fatalf("an older server that refuses %s: %v %v", field, sent, err)
		}
		if _, named := sent[1]["cloud_session"]; named || sent[1]["short_lived"] != nil || sent[1]["machine"] != "vm" {
			t.Fatalf("what was sent again: %v", sent[1])
		}
	}
	// Another refusal is not answered by sending less.
	sent, refuse = nil, "something_else"
	if err := client.ReportCollector(context.Background(), repo, report); err == nil || len(sent) != 1 {
		t.Fatalf("another refusal: %v %v", sent, err)
	}
	// A report without a session is never sent twice.
	sent, refuse = nil, "cloud_session"
	if err := client.ReportCollector(context.Background(), repo, domain.CollectorReport{Machine: "laptop"}); err != nil || len(sent) != 1 {
		t.Fatalf("a report without a session: %v %v", sent, err)
	}
}
