package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
)

const (
	privateRepo    = "private-repo"
	privateOwner   = "alice"
	privateSession = "sess-4f3a9c"
)

// leaked reports which of the canaries appear anywhere in the JSON a payload
// would be sent as. Searching the whole serialization is the point: it does
// not matter which field a value hides in.
func leaked(t *testing.T, payload any, canaries ...string) []string {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, canary := range canaries {
		if strings.Contains(string(data), canary) {
			found = append(found, canary)
		}
	}
	return found
}

func testScrubber() scrubber {
	return scrubber{service: "cxtd", redactor: NewRedactor()}
}

func dirtyEvent() *sentry.Event {
	return &sentry.Event{
		Message:     "failed to load " + privateOwner + "/" + privateRepo + " for alice@example.com",
		Transaction: "GET /" + privateOwner + "/" + privateRepo + "/sessions/" + privateSession,
		ServerName:  "srv-d1a2b3c4d5e6",
		Tags: map[string]string{
			"service": "cxtd", "route": "GET /api/v1/repos/{repoID}", "status_code": "500",
			"repo": privateOwner + "/" + privateRepo, "user": "alice",
		},
		User:    sentry.User{ID: "u1", Email: "alice@example.com", IPAddress: "203.0.113.9", Username: privateOwner},
		Modules: map[string]string{"example.com/private": "v1"},
		Request: &sentry.Request{
			URL:         "https://cxthub.io/" + privateOwner + "/" + privateRepo + "/sessions/" + privateSession,
			Method:      "POST",
			Data:        `{"prompt":"fix the login bug in ` + privateRepo + `"}`,
			QueryString: "token=abc123secret&session=" + privateSession,
			Cookies:     "cxt_session=cookievalue123",
			Headers: map[string]string{
				"Authorization": "Bearer abc123secret", "Cookie": "cxt_session=cookievalue123", "Content-Type": "application/json; charset=utf-8",
				"X-Forwarded-For": "203.0.113.9", "User-Agent": "cxt/1.0 (alice-laptop)", "Referer": "https://cxthub.io/" + privateOwner + "/" + privateRepo,
				"Origin": "https://cxthub.io", "X-Cxt-Repo-Origin": "https://cxthub.io/" + privateOwner + "/" + privateRepo,
			},
			Env: map[string]string{"REMOTE_ADDR": "203.0.113.9", "REMOTE_PORT": "5555"},
		},
		Contexts: map[string]sentry.Context{
			"os":      {"name": "linux"},
			"runtime": {"name": "go", "version": "go1.26"},
			"trace": {
				"trace_id": "0123456789abcdef0123456789abcdef", "span_id": "0123456789abcdef", "op": "http.server",
				"description": "GET /" + privateOwner + "/" + privateRepo,
				"data": map[string]interface{}{
					"http.request.method": "GET", "http.response.status_code": 500,
					"url.full": "https://cxthub.io/" + privateOwner + "/" + privateRepo, "http.query": "token=abc123secret",
				},
			},
			"custom": {"repository": privateRepo},
		},
		Breadcrumbs: []*sentry.Breadcrumb{
			{Type: "http", Category: "http", Message: "GET /" + privateOwner + "/" + privateRepo, Data: map[string]interface{}{"url": "https://cxthub.io/" + privateOwner + "/" + privateRepo + "?token=abc123secret", "status_code": 200}},
			{Category: "query", Message: "SELECT * FROM repos WHERE slug = '" + privateRepo + "'", Data: map[string]interface{}{"args": []string{privateRepo}}},
			{Category: "log", Message: "opened https://cxthub.io/" + privateOwner + "/" + privateRepo, Timestamp: time.Date(2031, 1, 2, 3, 4, 0, 0, time.UTC)}, // fixed: a clock time can hold a canary such as "5555"
			nil,
		},
		Exception: []sentry.Exception{{
			Type:  "*errors.errorString",
			Value: `repository "` + privateRepo + `" at https://cxthub.io/` + privateOwner + "/" + privateRepo + ` failed for ` + privateOwner + "/" + privateRepo,
			Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{{
				Function: "serve", Module: "github.com/wnsdy95/cxthub/backend/cmd/cxtd", Vars: map[string]interface{}{"repo": privateRepo},
			}}},
		}},
		Fingerprint: []string{"http", "500", "GET /api/v1/repos/{repoID}"},
		Logger:      "alice-logger",
	}
}

var canaries = []string{
	privateOwner, privateRepo, privateSession, "abc123secret", "cookievalue123", "203.0.113.9", "srv-d1a2b3c4d5e6",
	"example.com", "alice-laptop", "fix the login bug", "cxthub.io", "5555", "custom",
}

func TestBeforeSendDropsEverythingPrivate(t *testing.T) {
	event := testScrubber().beforeSend(dirtyEvent(), nil)
	if event == nil {
		t.Fatal("an error event must not be dropped")
	}
	if found := leaked(t, event, canaries...); len(found) > 0 {
		data, _ := json.MarshalIndent(event, "", " ")
		t.Fatalf("the event still holds %q:\n%s", found, data)
	}
}

func TestBeforeSendKeepsWhatIsHarmless(t *testing.T) {
	event := testScrubber().beforeSend(dirtyEvent(), nil)
	if event.Request == nil || event.Request.Method != "POST" {
		t.Fatalf("the request method is kept: %+v", event.Request)
	}
	if got := event.Request.Headers["Content-Type"]; got != "application/json" {
		t.Fatalf("the media type of the content is kept without its parameters, got %q", got)
	}
	if len(event.Request.Headers) != 1 || event.Request.URL != "" || event.Request.Data != "" || event.Request.QueryString != "" || event.Request.Cookies != "" || len(event.Request.Env) != 0 {
		t.Fatalf("nothing else of the request is kept: %+v", event.Request)
	}
	if !event.User.IsEmpty() {
		t.Fatalf("user data must be empty: %+v", event.User)
	}
	if event.ServerName != "cxtd" {
		t.Fatalf("the server is named by its service, got %q", event.ServerName)
	}
	if event.Transaction != "GET /api/v1/repos/{repoID}" {
		t.Fatalf("an error is named by its route, got %q", event.Transaction)
	}
	for _, tag := range []string{"service", "route", "status_code"} {
		if event.Tags[tag] == "" {
			t.Errorf("tag %q must stay", tag)
		}
	}
	if _, ok := event.Tags["repo"]; ok {
		t.Error("a tag that is not on the list must go")
	}
	if event.Contexts["runtime"]["name"] != "go" || event.Contexts["trace"]["trace_id"] == nil {
		t.Errorf("runtime and trace contexts stay: %+v", event.Contexts)
	}
	if got := event.Exception[0].Type; got != "*errors.errorString" {
		t.Errorf("the type of an error is kept, got %q", got)
	}
	if got := event.Exception[0].Stacktrace.Frames[0].Function; got != "serve" {
		t.Errorf("the stack stays, got %q", got)
	}
	if got := event.Exception[0].Value; !strings.Contains(got, "failed") {
		t.Errorf("the words of an error stay readable, got %q", got)
	}
	if len(event.Fingerprint) != 3 {
		t.Errorf("a fingerprint set by the server stays: %v", event.Fingerprint)
	}
}

func TestBeforeSendTransactionNamesByRoute(t *testing.T) {
	scrub := testScrubber()
	rawPath := "GET /" + privateOwner + "/" + privateRepo + "/sessions/" + privateSession
	transaction := func(name string, source sentry.TransactionSource) *sentry.Event {
		event := dirtyEvent()
		event.Type = "transaction"
		event.Transaction = name
		event.TransactionInfo = &sentry.TransactionInfo{Source: source}
		event.Message = ""
		event.Spans = []*sentry.Span{
			{Op: "db.sql.query", Description: "SELECT * FROM repos WHERE slug = '" + privateRepo + "'", Data: map[string]interface{}{"db.statement": privateRepo, "db.system": "postgresql"}},
			{Op: "http.client", Description: "GET https://cxthub.io/" + privateOwner + "/" + privateRepo + "?token=abc123secret", Data: map[string]interface{}{"url": "https://cxthub.io/" + privateOwner}, Tags: map[string]string{"repo": privateRepo}},
			{Op: "app.work", Description: "load " + privateOwner + "@example.com", Name: rawPath},
			nil,
		}
		return event
	}

	t.Run("a matched route keeps its pattern", func(t *testing.T) {
		event := scrub.beforeSendTransaction(transaction("GET /{owner}/{repo}/sessions/{id}", sentry.SourceRoute), nil)
		if event == nil || event.Transaction != "GET /{owner}/{repo}/sessions/{id}" {
			t.Fatalf("the route pattern is the name, got %+v", event)
		}
		if found := leaked(t, event, canaries...); len(found) > 0 {
			t.Fatalf("the transaction still holds %q", found)
		}
	})

	t.Run("a raw path is never the name", func(t *testing.T) {
		event := scrub.beforeSendTransaction(transaction(rawPath, sentry.SourceURL), nil)
		if event.Transaction != "GET "+unmatchedRoute {
			t.Fatalf("an unmatched request is named by its method only, got %q", event.Transaction)
		}
		if found := leaked(t, event, canaries...); len(found) > 0 {
			t.Fatalf("the transaction still holds %q", found)
		}
	})

	t.Run("an unnamed source is not trusted", func(t *testing.T) {
		event := scrub.beforeSendTransaction(transaction("GET /"+privateOwner+"/"+privateRepo, ""), nil)
		if strings.Contains(event.Transaction, privateRepo) {
			t.Fatalf("name %q holds the path", event.Transaction)
		}
	})

	t.Run("the health check is not sent", func(t *testing.T) {
		if event := scrub.beforeSendTransaction(transaction("GET /api/v1/health", sentry.SourceRoute), nil); event != nil {
			t.Fatalf("health checks are dropped, got %+v", event)
		}
	})

	t.Run("span descriptions", func(t *testing.T) {
		event := scrub.beforeSendTransaction(transaction("GET /{owner}/{repo}", sentry.SourceRoute), nil)
		if len(event.Spans) != 3 {
			t.Fatalf("a nil span is removed and the others kept, got %d", len(event.Spans))
		}
		if event.Spans[0].Description != "[statement]" || event.Spans[1].Description != "[request]" {
			t.Errorf("statements and URLs are replaced: %q, %q", event.Spans[0].Description, event.Spans[1].Description)
		}
		if event.Spans[0].Data["db.system"] != "postgresql" || len(event.Spans[0].Data) != 1 {
			t.Errorf("only structural data stays: %v", event.Spans[0].Data)
		}
		if strings.Contains(event.Spans[2].Name, privateRepo) {
			t.Errorf("a span named by a path is renamed: %q", event.Spans[2].Name)
		}
	})
}

func TestBeforeBreadcrumbScrubsURLsAndStatements(t *testing.T) {
	scrub := testScrubber()
	options := clientOptions(Config{DSN: "https://public@sentry.invalid/1", Service: "cxtd", Environment: "development", TracesSampleRate: 1}, scrub.redactor, nil)
	for _, breadcrumb := range dirtyEvent().Breadcrumbs {
		kept := options.BeforeBreadcrumb(breadcrumb, nil)
		if breadcrumb == nil {
			if kept != nil {
				t.Fatal("a nil breadcrumb stays nil")
			}
			continue
		}
		if found := leaked(t, kept, canaries...); len(found) > 0 {
			t.Errorf("breadcrumb %q still holds %q", breadcrumb.Category, found)
		}
	}
}

func TestEventsOfAnyShapeSurviveTheHooks(t *testing.T) {
	scrub := testScrubber()
	for _, event := range []*sentry.Event{{}, {Request: &sentry.Request{}}, {Exception: []sentry.Exception{{}}}, {Type: "transaction"}} {
		if got := scrub.beforeSend(event, nil); got == nil {
			t.Error("beforeSend dropped an empty event")
		}
		if got := scrub.beforeSendTransaction(event, nil); got == nil {
			t.Error("beforeSendTransaction dropped an empty transaction")
		}
	}
	if scrub.beforeSend(nil, nil) != nil || scrub.beforeSendTransaction(nil, nil) != nil {
		t.Error("nil stays nil")
	}
}
