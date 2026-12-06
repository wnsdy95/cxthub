package backendclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Every request of a clone says the address it is connected through, so that
// the server stops a clone whose address another repository took over; the
// question of which repository an address is says that this cxt keeps the
// content ID it is given, and nothing else does.
func TestRequestsSayTheCloneOriginAndResolutionKeepsTheID(t *testing.T) {
	type seen struct{ path, origin, source string }
	var requests []seen
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, seen{r.URL.Path, r.Header.Get("X-Cxt-Repo-Origin"), r.Header.Get("X-Cxt-Repo-Id-Source")})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"repository_id":"ws_1","repo_id":"` + "sha256:" + "0000000000000000000000000000000000000000000000000000000000000000" + `","remote_url":"https://cxthub.example/acme/api"}`))
	}))
	defer server.Close()
	origin := "https://cxthub.example/acme/api"
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "token" }).WithOrigin(func() string { return origin })
	if _, err := client.ResolveRepositoryConnection(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := client.do(context.Background(), http.MethodGet, client.reposPath("sha256:"+"1111111111111111111111111111111111111111111111111111111111111111"), nil, &out); err != nil {
		t.Fatal(err)
	}
	frozen := client.frozenRequestClient(server.URL+"/api/v1", "token")
	if err := frozen.do(context.Background(), http.MethodGet, "/me", nil, &out); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 3 {
		t.Fatalf("requests: %+v", requests)
	}
	for _, request := range requests {
		if request.origin != origin {
			t.Errorf("%s said origin %q", request.path, request.origin)
		}
	}
	if requests[0].source != "server" || requests[1].source != "" || requests[2].source != "" {
		t.Fatalf("which requests said the ID is kept: %+v", requests)
	}
	origin = ""
	requests = nil
	if err := client.do(context.Background(), http.MethodGet, "/me", nil, &out); err != nil || len(requests) != 1 || requests[0].origin != "" {
		t.Fatalf("a client without an origin: %+v %v", requests, err)
	}
}
