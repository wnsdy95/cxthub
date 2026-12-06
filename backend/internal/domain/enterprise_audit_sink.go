package domain

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// An enterprise's audit sink: one HTTPS endpoint (a SIEM's HTTP intake) to
// which the server delivers the enterprise's audit events in batches of JSON
// lines, at least once, each batch signed with HMAC-SHA256 under a key the
// server generated. An optional header authenticates the request to the
// endpoint (Authorization: Splunk <token>, DD-API-KEY: <key>, ...). The
// endpoint's URL (its path or query often carries a token), the header's
// value and the signing keys are sealed with the identity encryption key,
// bound to the enterprise and the sink's revision; the header also to the
// endpoint's origin, so that it is never sent to another host. Only the
// origin and a masked hint of the path are kept in clear.

// ErrAuditSinkUnavailable answers when the server cannot keep an audit sink:
// no identity encryption key, or no PostgreSQL identity transactions.
var ErrAuditSinkUnavailable = errors.New("audit log delivery requires the identity encryption key and PostgreSQL")

const (
	// AuditSinkBatch is the most events one delivery carries.
	AuditSinkBatch = 100
	// AuditSinkLease is how long a delivery holds its sink.
	AuditSinkLease = 2 * time.Minute
	// AuditSinkFailingAfter is how many failed deliveries in a row mark a
	// sink as failing on the settings page. Delivery goes on.
	AuditSinkFailingAfter = 10
	// AuditSinkSuspendAfter is how long a sink fails without a single
	// delivery before it is suspended: nothing more is queued for it until
	// an owner saves it again.
	AuditSinkSuspendAfter = 7 * 24 * time.Hour
	// AuditSinkRejectionsToSkip is how many times the endpoint refuses a
	// single event as malformed (400, 413 or 422) before the next event is
	// sent alone: the refused one is skipped only if that one is accepted.
	AuditSinkRejectionsToSkip = 3
	// AuditSinkPreviousKeyGrace is how long a replaced signing key still
	// signs, along with the new one.
	AuditSinkPreviousKeyGrace = 24 * time.Hour
	// AuditSinkLongestBackoff bounds the wait before the next attempt.
	AuditSinkLongestBackoff = time.Hour
	// AuditSinkPendingShown bounds the events counted for the settings page.
	AuditSinkPendingShown   = 1000
	auditSinkFirstBackoff   = 30 * time.Second
	auditSinkMaxURL         = 2048
	auditSinkMaxHeaderValue = 4096
)

// EnterpriseAuditSink is the stored sink. Sealed values never leave the
// server.
type EnterpriseAuditSink struct {
	EnterpriseID string
	Revision     string
	// Origin is the endpoint's scheme, host and port; URLHint a masked
	// hint of its path, for the owners. SealedURL is the whole URL.
	Origin       string
	URLHint      string
	SealedURL    string
	HeaderName   string
	SealedHeader string
	SealedSecret string
	// SealedPreviousSecret signs along with SealedSecret until
	// PreviousSecretUntil, after the key was replaced.
	SealedPreviousSecret string
	PreviousSecretUntil  *time.Time
	Failures             int
	// FailingSince is the first failure since the last delivery.
	FailingSince *time.Time
	NextAttempt  time.Time
	// BatchLimit is how many events a delivery carries; it shrinks when the
	// endpoint refuses a batch as too large or malformed. Rejections counts
	// the refusals of a single event.
	BatchLimit int
	Rejections int
	// RefusedEvent is the event refused AuditSinkRejectionsToSkip times on
	// its own; the next attempt sends the event after it alone, and skips it
	// only if the endpoint accepts that one.
	RefusedEvent string
	SuspendedAt  *time.Time
	LeaseID      string
	LeaseUntil   *time.Time
	// The last attempt: when, its HTTP status (0 when none came back), its
	// error code ("" after a success), and the last accepted delivery.
	LastAttemptAt   *time.Time
	LastStatus      int
	LastError       string
	LastDeliveredAt *time.Time
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// The purposes bind each sealed value to its enterprise and revision, and
// the header to the origin it is sent to.
func AuditSinkURLPurpose(enterprise, revision string) string {
	return "audit-sink-url:" + enterprise + ":" + revision
}
func AuditSinkSecretPurpose(enterprise, revision string) string {
	return "audit-sink:" + enterprise + ":" + revision
}
func AuditSinkPreviousPurpose(enterprise, revision string) string {
	return "audit-sink-previous:" + enterprise + ":" + revision
}
func AuditSinkHeaderPurpose(enterprise, revision, origin string) string {
	return "audit-sink-header:" + enterprise + ":" + revision + ":" + origin
}
func (s EnterpriseAuditSink) URLPurpose() string {
	return AuditSinkURLPurpose(s.EnterpriseID, s.Revision)
}
func (s EnterpriseAuditSink) SecretPurpose() string {
	return AuditSinkSecretPurpose(s.EnterpriseID, s.Revision)
}
func (s EnterpriseAuditSink) PreviousPurpose() string {
	return AuditSinkPreviousPurpose(s.EnterpriseID, s.Revision)
}
func (s EnterpriseAuditSink) HeaderPurpose() string {
	return AuditSinkHeaderPurpose(s.EnterpriseID, s.Revision, s.Origin)
}

// State is how delivery goes: ok, retrying (a delivery failed; the next is
// on its way), failing (AuditSinkFailingAfter in a row) or suspended.
func (s EnterpriseAuditSink) State() string {
	switch {
	case s.SuspendedAt != nil:
		return "suspended"
	case s.Failures == 0:
		return "ok"
	case s.Failures < AuditSinkFailingAfter:
		return "retrying"
	default:
		return "failing"
	}
}

// AuditSinkBackoff is the wait before the next attempt after failures failed
// deliveries in a row: 30 seconds, doubling, at most an hour; longer when
// the endpoint asked for it (Retry-After), within the same bound.
func AuditSinkBackoff(failures int, retryAfter time.Duration) time.Duration {
	wait := auditSinkFirstBackoff
	for i := 1; i < failures && wait < AuditSinkLongestBackoff; i++ {
		wait *= 2
	}
	return min(max(wait, retryAfter), AuditSinkLongestBackoff)
}

// AuditSinkView is what an enterprise's owners and admins see of its sink.
type AuditSinkView struct {
	// Available says whether this server can keep a sink.
	Available  bool `json:"available"`
	Configured bool `json:"configured"`
	// Revision is the editor's version: a change names it.
	Revision string `json:"revision,omitempty"`
	// Origin is the endpoint's scheme, host and port. URLHint, for owners
	// only, is a masked hint of its path: the URL itself is never shown.
	Origin     string `json:"origin,omitempty"`
	URLHint    string `json:"url_hint,omitempty"`
	HeaderName string `json:"header_name,omitempty"`
	// State is ok, retrying, failing or suspended.
	State    string `json:"state,omitempty"`
	Failures int    `json:"failures,omitempty"`
	// Pending counts the events still to deliver, at most
	// AuditSinkPendingShown; PendingMore says there are more.
	Pending         int        `json:"pending"`
	PendingMore     bool       `json:"pending_more,omitempty"`
	NextAttempt     *time.Time `json:"next_attempt,omitempty"`
	FailingSince    *time.Time `json:"failing_since,omitempty"`
	SuspendedAt     *time.Time `json:"suspended_at,omitempty"`
	LastAttemptAt   *time.Time `json:"last_attempt_at,omitempty"`
	LastStatus      int        `json:"last_status,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	LastDeliveredAt *time.Time `json:"last_delivered_at,omitempty"`
	// PreviousKeyUntil is when the replaced signing key stops signing.
	PreviousKeyUntil *time.Time `json:"previous_key_until,omitempty"`
	UpdatedAt        *time.Time `json:"updated_at,omitempty"`
	// SigningSecret is the HMAC key, in the answer that generated it only.
	SigningSecret string `json:"signing_secret,omitempty"`
}

// EnterpriseAuditDelivery is one claimed batch: the sink and the oldest
// events still to deliver to it.
type EnterpriseAuditDelivery struct {
	Sink   EnterpriseAuditSink
	Events []EnterpriseAuditEvent
	// Probing is the sink's refused event when Events is the one event after
	// it, sent alone to tell a malformed event from a refusing endpoint.
	Probing string
}

// AuditSinkResult is a delivery attempt's outcome and the sink's state after
// it, which the store records under the attempt's lease.
type AuditSinkResult struct {
	// Delivered names the events the endpoint accepted, Skipped those it
	// refused too often; both leave the outbox.
	Delivered    []string
	Skipped      []string
	Status       int
	Error        string
	Failures     int
	FailingSince *time.Time
	NextAttempt  time.Time
	BatchLimit   int
	Rejections   int
	RefusedEvent string
	// Suspend suspends the sink and empties its outbox.
	Suspend bool
}

var (
	auditSinkHeaderName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,64}$")
	auditSinkErrorCode  = regexp.MustCompile(`^[a-z0-9_]{0,64}$`)
)

// auditSinkReservedHeaders are set by the server on every delivery.
var auditSinkReservedHeaders = map[string]bool{
	"host": true, "content-type": true, "content-length": true, "content-encoding": true, "transfer-encoding": true,
	"connection": true, "keep-alive": true, "te": true, "trailer": true, "upgrade": true, "proxy-authorization": true,
	"user-agent": true, "expect": true, "cookie": true,
}

// ValidateAuditSinkURL accepts an absolute https URL without credentials or
// a fragment, whose host is ASCII: a DNS name (an internationalised one in
// its xn-- form) or an IP address. Where it may connect is checked again for
// every connection.
func ValidateAuditSinkURL(raw string) error {
	if len(raw) > auditSinkMaxURL || strings.TrimSpace(raw) != raw || raw == "" {
		return ErrValidation
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(raw, " \t\r\n") {
		return ErrValidation
	}
	if !auditSinkASCIIHost(u.Hostname()) {
		return ErrValidation
	}
	return nil
}

// auditSinkASCIIHost accepts a host of ASCII letters, digits, dots and
// hyphens, or an IP address without a zone. A host of other characters is
// refused, not folded: a Unicode case fold (U+0130 to "i") or an IDNA
// mapping would make the origin compared differ from the one dialled.
func auditSinkASCIIHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return !strings.Contains(host, "%")
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

// asciiLower lowers ASCII letters only.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// AuditSinkOrigin answers the origin a URL connects to: https, the host in
// lower case, and the port when it is not 443.
func AuditSinkOrigin(raw string) (string, error) {
	if err := ValidateAuditSinkURL(raw); err != nil {
		return "", err
	}
	u, _ := url.Parse(raw)
	host := asciiLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" && port != "443" {
		host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	origin := "https://" + host
	if len(origin) > 300 {
		return "", ErrValidation
	}
	return origin, nil
}

// AuditSinkURLHint masks a URL for its owners: at most the first four
// characters of its first path segment, and "…" for the rest of it, the rest
// of the path and a query. A token in the path or the query is never shown.
func AuditSinkURLHint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	path := strings.Trim(u.EscapedPath(), "/")
	hint := "/"
	if path != "" {
		first, rest, _ := strings.Cut(path, "/")
		if len(first) > 4 {
			first = first[:4] + "…"
		}
		hint += first
		if rest != "" {
			hint += "/…"
		}
	}
	if u.RawQuery != "" {
		hint += "?…"
	}
	return hint
}

// ValidateAuditSinkHeader accepts an HTTP header name the server does not
// set itself, and a value without line breaks; both empty for no header.
func ValidateAuditSinkHeader(name, value string) error {
	if name == "" && value == "" {
		return nil
	}
	lower := strings.ToLower(name)
	if !auditSinkHeaderName.MatchString(name) || auditSinkReservedHeaders[lower] || strings.HasPrefix(lower, "x-cxthub-") {
		return ErrValidation
	}
	if value == "" || len(value) > auditSinkMaxHeaderValue || strings.TrimSpace(value) != value {
		return ErrValidation
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return ErrValidation
		}
	}
	return nil
}

// ValidAuditSinkError says whether an error code may be stored.
func ValidAuditSinkError(code string) bool { return auditSinkErrorCode.MatchString(code) }

func ValidateAuditSinkRevision(revision string) error {
	return validatePrefixedHexID(revision, "as_", 32)
}
