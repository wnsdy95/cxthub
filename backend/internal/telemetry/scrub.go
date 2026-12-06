package telemetry

import (
	"mime"
	"net/http"
	"strings"

	"github.com/getsentry/sentry-go"
)

// What may reach Sentry is listed here, never what may not: anything that is
// not on a list is dropped. Owner names, repository names, session
// identifiers and tokens all live in paths, query strings, bodies and error
// texts, so none of those is on a list.

// allowedTags are the tags an event may carry. The route is a ServeMux
// pattern, the request ID a random value of the server's own.
var allowedTags = map[string]bool{
	"service":     true,
	"route":       true,
	"status_code": true,
	"request_id":  true,
}

// allowedContexts are the contexts an event may carry: where it ran, and the
// trace it belongs to.
var allowedContexts = map[string]bool{"os": true, "device": true, "runtime": true, "trace": true}

// allowedTraceFields are the fields of the trace context that stay.
var allowedTraceFields = map[string]bool{
	"trace_id": true, "span_id": true, "parent_span_id": true, "op": true, "status": true, "origin": true,
	"exclusive_time": true, "data": true,
}

// allowedData are the data keys of a span or of the trace context that stay.
var allowedData = map[string]bool{
	"http.request.method":       true,
	"http.response.status_code": true,
	"http.route":                true,
	"db.system":                 true,
	"db.operation":              true,
}

// allowedBreadcrumbData are the data keys of a breadcrumb that stay.
var allowedBreadcrumbData = map[string]bool{"status_code": true, "method": true, "reason": true}

// databaseCategories are breadcrumb categories and span operations whose text is a statement.
func isDatabase(name string) bool {
	name = strings.ToLower(name)
	return name == "query" || name == "sql" || name == "db" || strings.HasPrefix(name, "db.") || strings.HasPrefix(name, "sql.")
}

const (
	unmatchedRoute = "(unmatched route)"
	healthRoute    = "GET /api/v1/health"
)

// scrubber holds what the hooks need: the service the process is, and the
// redactor its error texts go through.
type scrubber struct {
	service  string
	redactor *Redactor
}

func (s scrubber) beforeSend(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
	if event == nil {
		return nil
	}
	s.scrubCommon(event)
	event.Message = s.redactor.Redact(event.Message)
	for index := range event.Exception {
		exception := &event.Exception[index]
		exception.Value = s.redactor.Redact(exception.Value)
		// The type is the name of a Go type; it is never data.
		exception.Type = s.redactor.Redact(exception.Type)
		if exception.Stacktrace != nil {
			for frame := range exception.Stacktrace.Frames {
				// A Go frame carries no variables; this keeps it so should that change.
				exception.Stacktrace.Frames[frame].Vars = nil
			}
		}
	}
	// A message is named by the route that raised it, found in the tag set when the error was captured.
	event.Transaction = event.Tags["route"]
	event.Logger = ""
	event.Threads = nil
	return event
}

func (s scrubber) beforeSendTransaction(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
	if event == nil {
		return nil
	}
	source := sentry.TransactionSource("")
	if event.TransactionInfo != nil {
		source = event.TransactionInfo.Source
	}
	event.Transaction = routeTransactionName(event.Transaction, source)
	if event.Transaction == healthRoute {
		return nil
	}
	event.TransactionInfo = &sentry.TransactionInfo{Source: sentry.SourceRoute}
	s.scrubCommon(event)
	// A transaction is a route and its timing. It has no message, no error and no logger.
	event.Message, event.Exception, event.Logger, event.Threads = "", nil, "", nil
	kept := event.Spans[:0]
	for _, span := range event.Spans {
		if span == nil {
			continue
		}
		s.scrubSpan(span)
		kept = append(kept, span)
	}
	event.Spans = kept
	return event
}

// scrubCommon removes from an event or a transaction everything that is not
// known to be harmless.
func (s scrubber) scrubCommon(event *sentry.Event) {
	event.Request = scrubRequest(event.Request)
	event.User = sentry.User{}
	event.ServerName = s.service
	event.Modules = nil
	event.DebugMeta = nil
	event.Attachments = nil
	event.Logs = nil
	event.Metrics = nil
	// A fingerprint is only ever set by this package, from a status and a route pattern.
	for index, part := range event.Fingerprint {
		event.Fingerprint[index] = truncate(part, 200)
	}
	tags := make(map[string]string, len(event.Tags))
	for key, value := range event.Tags {
		// The values are the server's own (a route pattern, a status, a request ID): none is user text.
		if allowedTags[key] {
			tags[key] = truncate(value, 200)
		}
	}
	event.Tags = tags
	contexts := make(map[string]sentry.Context, len(event.Contexts))
	for name, context := range event.Contexts {
		if !allowedContexts[name] {
			continue
		}
		if name == "trace" {
			context = s.scrubTrace(context)
		}
		contexts[name] = context
	}
	event.Contexts = contexts
	breadcrumbs := event.Breadcrumbs[:0]
	for _, breadcrumb := range event.Breadcrumbs {
		if kept := s.scrubBreadcrumb(breadcrumb); kept != nil {
			breadcrumbs = append(breadcrumbs, kept)
		}
	}
	event.Breadcrumbs = breadcrumbs
}

// scrubRequest keeps the method and the media type of the content, nothing
// else: not the URL, the query string, the body, the cookies, the other
// headers, nor the environment, which holds the client's address.
func scrubRequest(request *sentry.Request) *sentry.Request {
	if request == nil {
		return nil
	}
	kept := &sentry.Request{Method: request.Method}
	for name, value := range request.Headers {
		if http.CanonicalHeaderKey(name) != "Content-Type" {
			continue
		}
		if mediaType, _, err := mime.ParseMediaType(value); err == nil {
			kept.Headers = map[string]string{"Content-Type": mediaType}
		}
	}
	return kept
}

func (s scrubber) scrubTrace(context sentry.Context) sentry.Context {
	kept := sentry.Context{}
	for key, value := range context {
		if !allowedTraceFields[key] {
			continue
		}
		if key == "data" {
			if data, ok := value.(map[string]interface{}); ok {
				kept[key] = s.scrubData(data, allowedData, false)
			}
			continue
		}
		kept[key] = value
	}
	return kept
}

// scrubData keeps the allowed keys. Their values are the server's own (a method, a status, a route
// pattern), except in a breadcrumb, whose values are redacted as text.
func (s scrubber) scrubData(data map[string]interface{}, allowed map[string]bool, redact bool) map[string]interface{} {
	kept := make(map[string]interface{}, len(data))
	for key, value := range data {
		if !allowed[key] {
			continue
		}
		if text, ok := value.(string); ok {
			value = truncate(text, 200)
			if redact {
				value = s.redactor.Redact(text)
			}
		}
		kept[key] = value
	}
	return kept
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "…"
}

// scrubBreadcrumb returns the breadcrumb with its text redacted and only its
// harmless data kept; the text of a database breadcrumb, which is a
// statement and may carry its arguments, is replaced altogether.
func (s scrubber) scrubBreadcrumb(breadcrumb *sentry.Breadcrumb) *sentry.Breadcrumb {
	if breadcrumb == nil {
		return nil
	}
	kept := &sentry.Breadcrumb{Type: breadcrumb.Type, Category: s.redactor.Redact(breadcrumb.Category), Level: breadcrumb.Level, Timestamp: breadcrumb.Timestamp}
	switch {
	case isDatabase(breadcrumb.Category) || isDatabase(breadcrumb.Type):
		kept.Message = "[statement]"
	case breadcrumb.Type == "http" || breadcrumb.Category == "http" || breadcrumb.Category == "httplib":
		// The URL of a request is a path with a name in it.
		kept.Message = "[request]"
	default:
		kept.Message = s.redactor.Redact(breadcrumb.Message)
	}
	kept.Data = s.scrubData(breadcrumb.Data, allowedBreadcrumbData, true)
	if len(kept.Data) == 0 {
		kept.Data = nil
	}
	return kept
}

// scrubSpan keeps a span's operation, status and timing. Its description is a
// statement or a URL for the spans that have one, and is replaced.
func (s scrubber) scrubSpan(span *sentry.Span) {
	switch {
	case isDatabase(span.Op):
		span.Description = "[statement]"
	case strings.HasPrefix(span.Op, "http.client") || strings.HasPrefix(span.Op, "http.request"):
		span.Description = "[request]"
	default:
		span.Description = s.redactor.Redact(span.Description)
	}
	if span.Name != "" && span.Source != sentry.SourceRoute {
		span.Name = routeTransactionName(span.Name, span.Source)
	}
	span.Data = s.scrubData(span.Data, allowedData, false)
	for key := range span.Tags {
		if !allowedTags[key] {
			delete(span.Tags, key)
		}
	}
}

// routeTransactionName is the name a transaction is sent under: the route
// pattern the server matched, "GET /api/v1/repos/{repoID}", or, for a request
// that matched none, the method and a fixed text. Whatever carries the raw
// path of a request is never kept: owner names, repository names, session
// identifiers and tokens are paths.
func routeTransactionName(name string, source sentry.TransactionSource) string {
	method, _, found := strings.Cut(name, " ")
	if source == sentry.SourceRoute && found && isHTTPMethod(method) {
		return name
	}
	if found && isHTTPMethod(method) {
		return method + " " + unmatchedRoute
	}
	return unmatchedRoute
}

func isHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
		http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return true
	}
	return false
}
