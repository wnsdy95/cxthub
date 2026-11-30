package backendclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
)

// Every request names the cxt that sends it, and the refusal sink hears the
// server's error code of each refused request, and only then.
func TestRequestsCarryVersionHeadersAndRefusalSink(t *testing.T) {
	var mu sync.Mutex
	var seen []http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/refused":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUpgradeRequired)
			_, _ = w.Write([]byte(`{"error":{"code":"cxt_upgrade_required","message":"update cxt"}}`))
		case "/api/v1/plain":
			http.Error(w, "nope", http.StatusBadRequest)
		case "/auth/device/start", "/api/v1/auth/device/start":
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	SetClientVersion("0.3.2")
	defer SetClientVersion("")
	var codes []string
	SetRefusalSink(func(code string) { codes = append(codes, code) })
	defer SetRefusalSink(nil)

	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "" })
	ctx := context.Background()
	var out map[string]any
	if err := client.do(ctx, http.MethodGet, "/fine", nil, &out); err != nil {
		t.Fatal(err)
	}
	if err := client.do(ctx, http.MethodGet, "/refused", nil, &out); err == nil {
		t.Fatal("no refusal")
	}
	if err := client.do(ctx, http.MethodGet, "/plain", nil, &out); err == nil {
		t.Fatal("no refusal")
	}
	if _, err := NewDeviceLoginClient(server.URL+"/api/v1").Start(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if len(codes) != 1 || codes[0] != "cxt_upgrade_required" {
		t.Fatalf("sink heard %v", codes)
	}
	// Without a sink, a refusal goes nowhere.
	SetRefusalSink(nil)
	if err := client.do(ctx, http.MethodGet, "/refused", nil, &out); err == nil || len(codes) != 1 {
		t.Fatalf("%v %v", err, codes)
	}
	mu.Lock()
	defer mu.Unlock()
	want := "cxt/0.3.2 (" + runtime.GOOS + "; " + runtime.GOARCH + ")"
	if len(seen) != 5 {
		t.Fatalf("%d requests", len(seen))
	}
	for _, h := range seen {
		if h.Get("User-Agent") != want || h.Get("X-Cxt-Version") != "0.3.2" {
			t.Errorf("headers: %v", h)
		}
	}
}
