package backendclient

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// firewall stands in front of a server: it refuses a request whose text it
// takes for an attack with a page of its own, and does not read a packed one.
func firewall(seen *[]string, server http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*seen = append(*seen, r.Method+" "+r.Header.Get("Content-Encoding"))
		if strings.Contains(string(body), "${env:") {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "<!DOCTYPE html><title>Blocked</title>")
			return
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		server(w, r)
	}
}

func answerError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func TestARequestRefusedOnTheWayGoesOnceMorePacked(t *testing.T) {
	const sha = "0123456789012345678901234567890123456789"
	summary := domain.AnchoredSummaryBody{Summary: "launch.json now reads ${env:HOME}"}
	unpacked := func(answer http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			reader, err := gzip.NewReader(r.Body)
			if err != nil {
				t.Errorf("not packed: %v", err)
				return
			}
			var body domain.AnchoredSummaryBody
			if err := json.NewDecoder(reader).Decode(&body); err != nil || body.Summary != summary.Summary {
				t.Errorf("what the server reads: %+v %v", body, err)
			}
			if r.Header.Get("Authorization") != "Bearer synthetic-token" || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("headers: %v", r.Header)
			}
			answer(w, r)
		}
	}
	for _, test := range []struct {
		name   string
		server http.HandlerFunc
		want   string
		onWay  bool
	}{
		{"taken", unpacked(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"changed":true}`) }), "", false},
		{"refused by the server for another reason", unpacked(func(w http.ResponseWriter, _ *http.Request) { answerError(w, 422, "validation", "synthetic") }), "validation (422): synthetic", false},
		{"a server from before", func(w http.ResponseWriter, r *http.Request) {
			var value any
			answerError(w, 400, "bad_request", json.NewDecoder(r.Body).Decode(&value).Error())
		}, "refused before it reached CXTHub (403)", true},
		{"refused on the way again", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }, "refused before it reached CXTHub (403)", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var seen []string
			server := httptest.NewServer(firewall(&seen, test.server))
			defer server.Close()
			client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
			err := client.PutAnchoredSummary(context.Background(), string(domain.HashContent([]byte("synthetic repository"))), domain.ProviderClaude, "session-1", sha, summary)
			if got := strings.Join(seen, ","); got != "PUT ,PUT gzip" {
				t.Fatalf("requests: %q", got)
			}
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var refusal *HTTPError
			if !errors.As(err, &refusal) || !strings.Contains(err.Error(), test.want) || refusal.RefusedOnTheWay() != test.onWay {
				t.Fatalf("%v", err)
			}
		})
	}
}

// Nothing goes twice when the server itself answered, and a request without
// a body has nothing to pack.
func TestAnAnsweredRequestIsNotSentAgain(t *testing.T) {
	for _, test := range []struct {
		name   string
		answer http.HandlerFunc
		body   any
		onWay  bool
	}{
		{"the account may not", func(w http.ResponseWriter, _ *http.Request) { answerError(w, 403, "forbidden", "synthetic") }, struct{}{}, false},
		{"no server behind the host", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, struct{}{}, false},
		{"no body", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }, nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				test.answer(w, r)
			}))
			defer server.Close()
			client := NewBackendClient(func() string { return server.URL }, func() string { return "synthetic-token" })
			err := client.do(context.Background(), http.MethodPost, "/repos", test.body, nil)
			var refusal *HTTPError
			if !errors.As(err, &refusal) || refusal.RefusedOnTheWay() != test.onWay || requests != 1 {
				t.Fatalf("%d requests: %v", requests, err)
			}
		})
	}
}
