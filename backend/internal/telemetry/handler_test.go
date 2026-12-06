package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
)

// recorder is a Transport that keeps what would have been sent, as the JSON
// Sentry would receive, after every hook has run.
type recorder struct {
	mu       sync.Mutex
	payloads []string
	events   []*sentry.Event
}

func (r *recorder) Configure(sentry.ClientOptions)        {}
func (r *recorder) Flush(time.Duration) bool              { return true }
func (r *recorder) FlushWithContext(context.Context) bool { return true }
func (r *recorder) Close()                                {}
func (r *recorder) SendEvent(event *sentry.Event) {
	data, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.payloads = append(r.payloads, string(data))
	r.events = append(r.events, event)
}

func (r *recorder) all() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.payloads, "\n")
}

func (r *recorder) ofType(transaction bool) []*sentry.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found []*sentry.Event
	for _, event := range r.events {
		if (event.Type == "transaction") == transaction {
			found = append(found, event)
		}
	}
	return found
}

// start turns reporting on with a recorder instead of a network.
func start(t *testing.T, rate float64) *recorder {
	t.Helper()
	transport := &recorder{}
	config := Config{DSN: "https://public@sentry.invalid/1", Environment: "development", Service: "cxtd", TracesSampleRate: rate}
	if !initialize(config, transport) {
		t.Fatal("initialize refused a valid configuration")
	}
	t.Cleanup(func() {
		enabled.Store(false)
		sentry.CurrentHub().BindClient(nil)
	})
	return transport
}

func newMux(onSession http.HandlerFunc) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{owner}/{repo}/sessions/{id}", onSession)
	mux.HandleFunc("POST /{owner}/{repo}/sessions/{id}", onSession)
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	return mux
}

const (
	sessionPath = "/" + privateOwner + "/" + privateRepo + "/sessions/" + privateSession
	routeName   = "GET /{owner}/{repo}/sessions/{id}"
)

var requestCanaries = []string{
	privateOwner, privateRepo, privateSession, "abc123secret", "cookievalue123", "fix the login bug", "alice-laptop", "203.0.113.9", "cxthub.io",
}

func dirtyRequest(method, path string) *http.Request {
	request := httptest.NewRequest(method, "https://cxthub.io"+path+"?token=abc123secret&session="+privateSession, strings.NewReader(`{"prompt":"fix the login bug in `+privateRepo+`"}`))
	request.Header.Set("Authorization", "Bearer abc123secret")
	request.Header.Set("Cookie", "cxt_session=cookievalue123")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "cxt/1.0 (alice-laptop)")
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	request.RemoteAddr = "203.0.113.9:5555"
	return request
}

func serve(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorded := httptest.NewRecorder()
	handler.ServeHTTP(recorded, request)
	return recorded
}

func TestTransactionIsNamedByRouteAndCarriesNothingPrivate(t *testing.T) {
	transport := start(t, 1)
	handler := Handle(newMux(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, "ok")
	}))
	if response := serve(handler, dirtyRequest("GET", sessionPath)); response.Code != 200 {
		t.Fatalf("status %d", response.Code)
	}
	sentry.Flush(time.Second)
	transactions := transport.ofType(true)
	if len(transactions) != 1 {
		t.Fatalf("want one transaction, got %d: %s", len(transactions), transport.all())
	}
	if got := transactions[0].Transaction; got != routeName {
		t.Fatalf("transaction named %q, want the route %q", got, routeName)
	}
	for _, canary := range requestCanaries {
		if strings.Contains(transport.all(), canary) {
			t.Errorf("a payload still holds %q:\n%s", canary, transport.all())
		}
	}
	data := transactions[0].Contexts["trace"]["data"].(map[string]interface{})
	if data["http.response.status_code"] == nil || data["http.request.method"] != "GET" {
		t.Errorf("method and status stay on the trace: %v", data)
	}
	if transactions[0].Request == nil || transactions[0].Request.Method != "GET" || transactions[0].Request.URL != "" {
		t.Errorf("only the method of the request stays: %+v", transactions[0].Request)
	}
}

func TestUnmatchedRequestIsNeverNamedByItsPath(t *testing.T) {
	transport := start(t, 1)
	handler := Handle(newMux(func(w http.ResponseWriter, _ *http.Request) {}))
	// A path with a method no pattern takes: the mux answers 405 and matches no pattern.
	if response := serve(handler, dirtyRequest("DELETE", sessionPath)); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", response.Code)
	}
	// And a redirect the mux makes to a cleaned path.
	serve(handler, dirtyRequest("GET", "/"+privateOwner+"//"+privateRepo+"/sessions/"+privateSession))
	sentry.Flush(time.Second)
	for _, canary := range requestCanaries {
		if strings.Contains(transport.all(), canary) {
			t.Errorf("a payload still holds %q:\n%s", canary, transport.all())
		}
	}
	// The 405 matched no pattern; the redirect to the cleaned path matched one, and is named by it.
	names := map[string]bool{}
	for _, transaction := range transport.ofType(true) {
		names[transaction.Transaction] = true
	}
	if !names["DELETE "+unmatchedRoute] {
		t.Errorf("the request that matched no route is named by its method only, got %v", names)
	}
	for name := range names {
		if name != "DELETE "+unmatchedRoute && name != routeName {
			t.Errorf("unexpected transaction name %q", name)
		}
	}
}

func TestServerErrorIsReportedWithRedactedCause(t *testing.T) {
	transport := start(t, 1)
	cause := `load "` + privateRepo + `" at https://cxthub.io/` + privateOwner + "/" + privateRepo + ` for ` + privateOwner + "/" + privateRepo + ` failed: password=abc123secret`
	handler := Handle(newMux(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Request-ID", "req_0123")
		w.WriteHeader(http.StatusInternalServerError)
	}), WithCause(func(http.ResponseWriter) string { return cause }))
	serve(handler, dirtyRequest("GET", sessionPath))
	sentry.Flush(time.Second)
	errors := transport.ofType(false)
	if len(errors) != 1 {
		t.Fatalf("want one error event, got %d: %s", len(errors), transport.all())
	}
	event := errors[0]
	if event.Tags["route"] != routeName || event.Tags["status_code"] != "500" || event.Tags["request_id"] != "req_0123" || event.Tags["service"] != "cxtd" {
		t.Errorf("tags: %v", event.Tags)
	}
	if event.Transaction != routeName {
		t.Errorf("the error is named by its route, got %q", event.Transaction)
	}
	if !strings.Contains(event.Message, "failed") {
		t.Errorf("the words of the cause stay: %q", event.Message)
	}
	for _, canary := range requestCanaries {
		if strings.Contains(transport.all(), canary) {
			t.Errorf("a payload still holds %q:\n%s", canary, transport.all())
		}
	}
}

func TestServerErrorWithoutCauseIsGroupedByRouteAndStatus(t *testing.T) {
	transport := start(t, 1)
	handler := Handle(newMux(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	serve(handler, dirtyRequest("GET", sessionPath))
	sentry.Flush(time.Second)
	errors := transport.ofType(false)
	if len(errors) != 1 || errors[0].Message != "HTTP 503" {
		t.Fatalf("want one \"HTTP 503\" event, got %s", transport.all())
	}
	if got := strings.Join(errors[0].Fingerprint, "|"); got != "http|503|"+routeName {
		t.Errorf("fingerprint %q", got)
	}
}

func TestClientErrorsAreNotReported(t *testing.T) {
	transport := start(t, 1)
	handler := Handle(newMux(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	serve(handler, dirtyRequest("GET", sessionPath))
	sentry.Flush(time.Second)
	if events := transport.ofType(false); len(events) != 0 {
		t.Fatalf("a 403 is not an error of the server: %s", transport.all())
	}
}

func TestPanicIsReportedAndPassedOn(t *testing.T) {
	transport := start(t, 1)
	handler := Handle(newMux(func(http.ResponseWriter, *http.Request) {
		panic("lost " + privateOwner + "/" + privateRepo + " for alice@example.com with token sess_cli_abcdef0123456789")
	}))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic must go on, as net/http expects")
			}
		}()
		serve(handler, dirtyRequest("GET", sessionPath))
	}()
	sentry.Flush(time.Second)
	errors := transport.ofType(false)
	if len(errors) != 1 {
		t.Fatalf("want one error, got %d: %s", len(errors), transport.all())
	}
	if errors[0].Transaction != routeName {
		t.Errorf("the panic is named by its route, got %q", errors[0].Transaction)
	}
	for _, canary := range append(requestCanaries, "alice@example.com", "abcdef0123456789") {
		if strings.Contains(transport.all(), canary) {
			t.Errorf("a payload still holds %q:\n%s", canary, transport.all())
		}
	}
}

func TestHealthChecksAreNotTraced(t *testing.T) {
	transport := start(t, 1)
	handler := Handle(newMux(func(http.ResponseWriter, *http.Request) {}))
	serve(handler, httptest.NewRequest("GET", "/api/v1/health", nil))
	sentry.Flush(time.Second)
	if events := transport.ofType(true); len(events) != 0 {
		t.Fatalf("a health check was traced: %s", transport.all())
	}
}

func TestACallerCannotJoinOrForceATrace(t *testing.T) {
	transport := start(t, 1)
	handler := Handle(newMux(func(http.ResponseWriter, *http.Request) {}))
	const foreign = "0123456789abcdef0123456789abcdef"
	request := dirtyRequest("GET", sessionPath)
	request.Header.Set("Sentry-Trace", foreign+"-0123456789abcdef-1")
	request.Header.Set("Baggage", "sentry-trace_id="+foreign+",sentry-sample_rate=1")
	serve(handler, request)
	sentry.Flush(time.Second)
	transactions := transport.ofType(true)
	if len(transactions) != 1 {
		t.Fatalf("want one transaction, got %s", transport.all())
	}
	if strings.Contains(transport.all(), foreign) {
		t.Errorf("a trace the caller chose was continued: %s", transport.all())
	}
	if request.Header.Get("Sentry-Trace") == "" {
		t.Error("the caller's own request must not be altered")
	}
}

func TestSampleRateZeroTracesNothing(t *testing.T) {
	transport := start(t, 0)
	handler := Handle(newMux(func(http.ResponseWriter, *http.Request) {}))
	serve(handler, dirtyRequest("GET", sessionPath))
	sentry.Flush(time.Second)
	if events := transport.ofType(true); len(events) != 0 {
		t.Fatalf("a rate of 0 sent a transaction: %s", transport.all())
	}
}

type marker struct{}

func (*marker) ServeHTTP(http.ResponseWriter, *http.Request) {}

func TestHandleIsTransparentWhileOff(t *testing.T) {
	if Enabled() {
		t.Fatal("reporting must start off")
	}
	next := &marker{}
	if got := Handle(next); got != http.Handler(next) {
		t.Fatalf("with reporting off, Handle must return its handler unchanged, got %T", got)
	}
	if Init("cxtd") {
		t.Fatal("Init started reporting without a DSN")
	}
	CaptureException(io.EOF)
	Flush()
}

func TestInitRefusesAnInvalidDSNWithoutEchoingIt(t *testing.T) {
	if initialize(Config{DSN: "not-a-dsn", Service: "cxtd"}, &recorder{}) || Enabled() {
		t.Fatal("an invalid DSN must leave reporting off")
	}
}

func TestGuardReportsAPanicAndRepanics(t *testing.T) {
	transport := start(t, 1)
	func() {
		defer func() {
			if got := recover(); got != "worker lost alice@example.com" {
				t.Errorf("Guard must pass the same panic on, got %v", got)
			}
		}()
		defer Guard()
		panic("worker lost alice@example.com")
	}()
	if errors := transport.ofType(false); len(errors) != 1 {
		t.Fatalf("want one error, got %s", transport.all())
	}
	if strings.Contains(transport.all(), "alice@example.com") {
		t.Errorf("the panic text was not redacted: %s", transport.all())
	}
	// Without a panic Guard does nothing.
	func() { defer Guard() }()
}

func TestConfigFromEnv(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	cases := []struct {
		name   string
		values map[string]string
		want   Config
	}{
		{"nothing set", nil, Config{Environment: "development", Service: "cxtd", TracesSampleRate: 1}},
		{"production", map[string]string{"SENTRY_DSN": " https://k@o1.ingest.sentry.invalid/2 ", "SENTRY_ENVIRONMENT": "production", "RENDER_GIT_COMMIT": "abc1234"},
			Config{DSN: "https://k@o1.ingest.sentry.invalid/2", Environment: "production", Release: "abc1234", Service: "cxtd", TracesSampleRate: 0.1}},
		{"production in capitals", map[string]string{"SENTRY_ENVIRONMENT": "Production"}, Config{Environment: "Production", Service: "cxtd", TracesSampleRate: 0.1}},
		{"staging is traced fully", map[string]string{"SENTRY_ENVIRONMENT": "staging"}, Config{Environment: "staging", Service: "cxtd", TracesSampleRate: 1}},
		{"override", map[string]string{"SENTRY_ENVIRONMENT": "production", "SENTRY_TRACES_SAMPLE_RATE": "0.25"}, Config{Environment: "production", Service: "cxtd", TracesSampleRate: 0.25}},
		{"override zero", map[string]string{"SENTRY_TRACES_SAMPLE_RATE": "0"}, Config{Environment: "development", Service: "cxtd", TracesSampleRate: 0}},
		{"override out of range", map[string]string{"SENTRY_ENVIRONMENT": "production", "SENTRY_TRACES_SAMPLE_RATE": "7"}, Config{Environment: "production", Service: "cxtd", TracesSampleRate: 0.1}},
		{"override not a number", map[string]string{"SENTRY_TRACES_SAMPLE_RATE": "lots"}, Config{Environment: "development", Service: "cxtd", TracesSampleRate: 1}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := ConfigFromEnv("cxtd", env(test.values)); got != test.want {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestClientOptionsLeaveOutWhatTheOwnerDeclined(t *testing.T) {
	options := clientOptions(Config{DSN: "https://public@sentry.invalid/1", Service: "cxt-mcp", Environment: "production", TracesSampleRate: 0.1}, NewRedactor(), nil)
	if options.SendDefaultPII || options.AttachStacktrace || options.Debug {
		t.Errorf("default PII, stack traces on messages and debug output stay off: %+v", options)
	}
	if options.DataCollection != nil {
		t.Error("DataCollection would opt in to the richer defaults; leave it unset")
	}
	if options.ServerName != "cxt-mcp" || options.Tags["service"] != "cxt-mcp" {
		t.Errorf("the service names the server and tags events: %q %v", options.ServerName, options.Tags)
	}
	if options.TracePropagationTargets != nil || options.PropagateTraceparent {
		t.Error("distributed tracing is not on")
	}
	if options.BeforeSend == nil || options.BeforeSendTransaction == nil || options.BeforeBreadcrumb == nil {
		t.Error("every scrubbing hook must be set")
	}
	if !options.EnableTracing || options.TracesSampleRate != 0.1 {
		t.Errorf("tracing: %v %v", options.EnableTracing, options.TracesSampleRate)
	}
}
