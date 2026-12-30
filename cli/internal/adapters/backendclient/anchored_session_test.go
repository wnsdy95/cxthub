package backendclient

import (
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

func TestPutAnchoredSessionSendsTheReportUnderItsKey(t *testing.T) {
	repo := string(domain.HashContent([]byte("synthetic repository")))
	var method, path, auth, contentType string
	var sent map[string]any
	status, answer := http.StatusOK, `{"revision":4,"body_hash":"`+string(domain.HashContent([]byte("body")))+`","changed":true}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, auth, contentType = r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		sent = nil
		_ = json.Unmarshal(raw, &sent)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
	upload := domain.AnchoredSessionUpload{Provider: domain.ProviderCodex, SessionID: "0199-thread.id_1", Body: domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.SessionScopeFolder, Records: 2,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "t1/i1", Last: "t1/i2", LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: strings.Repeat("a", 40), Rule: domain.SegmentLinkPrintedNumber}}}},
	}}
	receipt, err := client.PutAnchoredSession(context.Background(), repo, upload)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Revision != 4 || !receipt.Changed || receipt.BodyHash != domain.HashContent([]byte("body")) {
		t.Fatalf("receipt: %+v", receipt)
	}
	if method != http.MethodPut || path != "/api/v1/repos/"+repo+"/anchored-sessions/codex/0199-thread.id_1" ||
		auth != "Bearer synthetic-token" || contentType != "application/json" {
		t.Fatalf("request: %s %s auth=%q type=%q", method, path, auth, contentType)
	}
	// The body is the report alone: the key and the uploader are not in it.
	if sent["rule_version"] != float64(1) || sent["scope"] != "working-folder" || sent["records"] != float64(2) || len(sent["segments"].([]any)) != 1 {
		t.Fatalf("body: %v", sent)
	}
	for _, field := range []string{"provider", "session_id", "uploader", "repo_id"} {
		if _, ok := sent[field]; ok {
			t.Fatalf("body carries %s: %v", field, sent)
		}
	}

	// A refusal keeps its status, so the caller can tell a refused report from a refused caller.
	status, answer = http.StatusConflict, `{"error":{"code":"conflict","message":"conflict"}}`
	_, err = client.PutAnchoredSession(context.Background(), repo, upload)
	var refused interface{ StatusCode() int }
	if !errors.As(err, &refused) || refused.StatusCode() != http.StatusConflict {
		t.Fatalf("refusal: %v", err)
	}
	// A repository identifier that is not one never reaches the server.
	method = ""
	if _, err := client.PutAnchoredSession(context.Background(), "not-a-repository", upload); err == nil || method != "" {
		t.Fatalf("invalid repository: %v (request made: %v)", err, method != "")
	}
}

// A server from before the spawning call's identifier refuses a body that
// names it, as it refuses any field it does not know. Exactly that refusal is
// answered once, without the field, and the receipt says so; every other
// refusal is the caller's, as before.
func TestPutAnchoredSessionSendsAgainWithoutTheCallAServerDoesNotKnow(t *testing.T) {
	repo := string(domain.HashContent([]byte("synthetic repository")))
	var bodies []map[string]any
	refuse := func(map[string]any) (int, string) { return http.StatusOK, "" }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		status, answer := refuse(body)
		if status == http.StatusOK {
			answer = `{"revision":2,"body_hash":"` + string(domain.HashContent([]byte("stored"))) + `","changed":true}`
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
	upload := domain.AnchoredSessionUpload{Provider: domain.ProviderClaude, SessionID: "child", Body: domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Sub: true, Parent: "parent", Scope: domain.SessionScopeFolder,
		Spawn: &domain.AnchoredSpawn{AtRecord: "a1", AtOrdinal: 1, Rule: domain.SpawnPointToolCall, CallID: "toolu_1"},
	}}
	callOf := func(body map[string]any) any {
		spawn, _ := body["spawn"].(map[string]any)
		return spawn["call_id"]
	}
	oldServer := func(body map[string]any) (int, string) {
		if callOf(body) != nil {
			return http.StatusBadRequest, `{"error":{"code":"bad_request","message":"json: unknown field \"call_id\""}}`
		}
		return http.StatusOK, ""
	}

	// A server that knows the field takes it, in one request.
	receipt, err := client.PutAnchoredSession(context.Background(), repo, upload)
	if err != nil || receipt.WithoutSpawnCall || len(bodies) != 1 || callOf(bodies[0]) != "toolu_1" {
		t.Fatalf("a current server: %+v %v, %d requests", receipt, err, len(bodies))
	}
	// An older one gets the report a second time, without the field.
	bodies, refuse = nil, oldServer
	receipt, err = client.PutAnchoredSession(context.Background(), repo, upload)
	if err != nil || !receipt.WithoutSpawnCall || receipt.Revision != 2 || len(bodies) != 2 || callOf(bodies[0]) != "toolu_1" || callOf(bodies[1]) != nil {
		t.Fatalf("an older server: %+v %v, %d requests", receipt, err, len(bodies))
	}
	if spawn, _ := bodies[1]["spawn"].(map[string]any); spawn["at_record"] != "a1" || spawn["rule"] != "tool-call" {
		t.Fatalf("the spawn sent again: %v", spawn)
	}
	if upload.Body.Spawn.CallID != "toolu_1" {
		t.Fatal("the caller's body lost its call")
	}
	// Any other refusal is returned as it is, after one request.
	for name, answer := range map[string]string{
		"another unknown field": `{"error":{"code":"bad_request","message":"json: unknown field \"at_event\""}}`,
		"another code":          `{"error":{"code":"invalid","message":"json: unknown field \"call_id\""}}`,
		"another message":       `{"error":{"code":"bad_request","message":"the call is not valid"}}`,
	} {
		bodies, refuse = nil, func(map[string]any) (int, string) { return http.StatusBadRequest, answer }
		_, err := client.PutAnchoredSession(context.Background(), repo, upload)
		var refused *HTTPError
		if !errors.As(err, &refused) || refused.Status != http.StatusBadRequest || len(bodies) != 1 {
			t.Errorf("%s: %v after %d requests", name, err, len(bodies))
		}
	}
	// A body without the field is never sent twice.
	bare := upload
	bare.Body.Spawn = &domain.AnchoredSpawn{AtRecord: "a1", AtOrdinal: 1, Rule: domain.SpawnPointStartTime}
	bodies, refuse = nil, func(map[string]any) (int, string) {
		return http.StatusBadRequest, `{"error":{"code":"bad_request","message":"json: unknown field \"call_id\""}}`
	}
	if _, err := client.PutAnchoredSession(context.Background(), repo, bare); err == nil || len(bodies) != 1 {
		t.Fatalf("a body without the call: %v after %d requests", err, len(bodies))
	}
	// The second refusal of an older server is returned too.
	bodies, refuse = nil, func(body map[string]any) (int, string) {
		if callOf(body) != nil {
			return http.StatusBadRequest, `{"error":{"code":"bad_request","message":"json: unknown field \"call_id\""}}`
		}
		return http.StatusConflict, `{"error":{"code":"conflict","message":"conflict"}}`
	}
	var refused *HTTPError
	if receipt, err := client.PutAnchoredSession(context.Background(), repo, upload); !errors.As(err, &refused) || refused.Status != http.StatusConflict || receipt.WithoutSpawnCall || len(bodies) != 2 {
		t.Fatalf("refused again: %+v %v after %d requests", receipt, err, len(bodies))
	}
	// The text matched is what Go's decoder, which the server uses with
	// unknown fields refused, says of the field inside the spawn.
	var before struct {
		Spawn *struct {
			AtRecord string `json:"at_record"`
		} `json:"spawn"`
	}
	decoder := json.NewDecoder(strings.NewReader(`{"spawn":{"at_record":"a1","call_id":"toolu_1"}}`))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&before); err == nil || err.Error() != `json: unknown field "call_id"` {
		t.Fatalf("the decoder says %v", err)
	}
}

// A server from before where a segment was worked refuses a body that says
// it, as it refuses any field it does not know, whichever of the fields it
// meets first. The report is sent again without them, once, and the receipt
// says so; with the spawning call refused as well, each is dropped once.
func TestPutAnchoredSessionSendsAgainWithoutTheOriginAServerDoesNotKnow(t *testing.T) {
	repo := string(domain.HashContent([]byte("synthetic repository")))
	var bodies []string
	refuse := func(string) (int, string) { return http.StatusOK, "" }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		w.Header().Set("Content-Type", "application/json")
		status, answer := refuse(string(raw))
		if status == http.StatusOK {
			answer = `{"revision":3,"body_hash":"` + string(domain.HashContent([]byte("stored"))) + `","changed":true}`
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	client := NewBackendClient(func() string { return server.URL + "/api/v1" }, func() string { return "synthetic-token" })
	upload := domain.AnchoredSessionUpload{Provider: domain.ProviderClaude, SessionID: "child", Body: domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Sub: true, Parent: "parent", Scope: domain.SessionScopeFolder,
		Spawn: &domain.AnchoredSpawn{AtRecord: "a1", AtOrdinal: 1, Rule: domain.SpawnPointToolCall, CallID: "toolu_1"},
		Segments: []domain.AnchoredSegment{{
			AnchoredRange: domain.AnchoredRange{First: "a2", Last: "a3", LastOrdinal: 1},
			Commits:       []domain.AnchoredCommit{{SHA: strings.Repeat("a", 40), Rule: domain.SegmentLinkPrintedNumber, Session: "https://claude.ai/code/session_01Synthetic"}},
			Origin:        &domain.AnchoredOrigin{Kind: domain.SessionOriginCloud, Session: "https://claude.ai/code/session_01Synthetic"},
		}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "a4", Last: "a4", FirstOrdinal: 2, LastOrdinal: 2},
			Places: []domain.AnchoredPlace{}, Origin: &domain.AnchoredOrigin{Kind: domain.SessionOriginCloud}},
	}}
	unknown := func(field string) string {
		return `{"error":{"code":"bad_request","message":"json: unknown field \"` + field + `\""}}`
	}
	// A server from before both fields: the first one it meets is named.
	refuse = func(body string) (int, string) {
		switch {
		case strings.Contains(body, `"session":`):
			return http.StatusBadRequest, unknown("session")
		case strings.Contains(body, `"call_id":`):
			return http.StatusBadRequest, unknown("call_id")
		case strings.Contains(body, `"origin":`):
			return http.StatusBadRequest, unknown("origin")
		}
		return http.StatusOK, ""
	}
	receipt, err := client.PutAnchoredSession(context.Background(), repo, upload)
	if err != nil || !receipt.WithoutOrigin || !receipt.WithoutSpawnCall || receipt.Revision != 3 || len(bodies) != 3 {
		t.Fatalf("an older server: %+v %v, %d requests", receipt, err, len(bodies))
	}
	if last := bodies[2]; strings.Contains(last, `"origin"`) || strings.Contains(last, `"session"`) || strings.Contains(last, `"call_id"`) || !strings.Contains(last, `"at_record":"a1"`) {
		t.Fatalf("the last body: %s", last)
	}
	sent := receipt.Sent(upload.Body)
	if sent.NamesOrigin() || sent.Spawn.CallID != "" || len(sent.Segments[0].Commits) != 1 || sent.Uncommitted.Places == nil {
		t.Fatalf("what was stored: %+v", sent)
	}
	if upload.Body.Segments[0].Origin == nil || upload.Body.Segments[0].Commits[0].Session == "" || upload.Body.Uncommitted.Origin == nil {
		t.Fatal("the caller's body lost where it was worked")
	}
	// A server that knows only the call refuses the origin alone.
	bodies, refuse = nil, func(body string) (int, string) {
		if strings.Contains(body, `"origin":`) {
			return http.StatusBadRequest, unknown("origin")
		}
		return http.StatusOK, ""
	}
	if receipt, err := client.PutAnchoredSession(context.Background(), repo, upload); err != nil || !receipt.WithoutOrigin || receipt.WithoutSpawnCall || len(bodies) != 2 {
		t.Fatalf("a server that knows the call: %+v %v, %d requests", receipt, err, len(bodies))
	}
	// A server that knows both, and is from before the title of a session,
	// is sent the report without that alone.
	titled := upload
	titled.Body.Title = &domain.SessionTitle{Text: "Main work session", By: domain.SessionTitleByPerson}
	bodies, refuse = nil, func(body string) (int, string) {
		if strings.Contains(body, `"title":`) {
			return http.StatusBadRequest, unknown("title")
		}
		return http.StatusOK, ""
	}
	receipt, err = client.PutAnchoredSession(context.Background(), repo, titled)
	if err != nil || !receipt.WithoutTitle || receipt.WithoutOrigin || receipt.WithoutSpawnCall || len(bodies) != 2 || !strings.Contains(bodies[1], `"origin":`) {
		t.Fatalf("a server from before titles: %+v %v, %d requests", receipt, err, len(bodies))
	}
	if sent := receipt.Sent(titled.Body); sent.Title != nil || !sent.NamesOrigin() || titled.Body.Title == nil {
		t.Fatalf("what a server from before titles stored: %+v", sent)
	}
	// So is one from before the marks of what was said when.
	said := upload
	said.Body.Said = []domain.AnchoredSaidMark{{FirstOrdinal: 1, FirstEvent: 2, From: "2031-01-02T03:04:05Z"}}
	bodies, refuse = nil, func(body string) (int, string) {
		if strings.Contains(body, `"said":`) {
			return http.StatusBadRequest, unknown("said")
		}
		return http.StatusOK, ""
	}
	receipt, err = client.PutAnchoredSession(context.Background(), repo, said)
	if err != nil || !receipt.WithoutSaid || receipt.WithoutTitle || receipt.WithoutOrigin || receipt.RestShown || len(bodies) != 2 || !strings.Contains(bodies[1], `"origin":`) {
		t.Fatalf("a server from before the marks: %+v %v, %d requests", receipt, err, len(bodies))
	}
	if sent := receipt.Sent(said.Body); sent.Said != nil || !sent.NamesOrigin() || said.Body.Said == nil {
		t.Fatalf("what a server from before the marks stored: %+v", sent)
	}
	// A body that says nothing of where it was worked is not sent again for
	// those fields.
	bare := upload
	bare.Body = upload.Body.WithoutOrigin()
	bare.Body.Spawn = nil
	bare.Body.Sub, bare.Body.Parent = false, ""
	bodies, refuse = nil, func(string) (int, string) { return http.StatusBadRequest, unknown("origin") }
	if _, err := client.PutAnchoredSession(context.Background(), repo, bare); err == nil || len(bodies) != 1 {
		t.Fatalf("a body without the origin: %v after %d requests", err, len(bodies))
	}
}
