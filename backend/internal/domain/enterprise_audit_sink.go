package domain

import (
	"errors"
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
// header's value and the signing key are sealed with the identity encryption
// key, bound to the enterprise and the sink's revision.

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
	// AuditSinkLongestBackoff bounds the wait before the next attempt.
	AuditSinkLongestBackoff = time.Hour
	auditSinkFirstBackoff   = 30 * time.Second
	auditSinkMaxURL         = 2048
	auditSinkMaxHeaderValue = 4096
)

// EnterpriseAuditSink is the stored sink. Sealed values never leave the
// server.
type EnterpriseAuditSink struct {
	EnterpriseID string
	Revision     string
	URL          string
	HeaderName   string
	// SealedHeader is the header's value, sealed; empty without a header.
	SealedHeader string
	SealedSecret string
	Failures     int
	NextAttempt  time.Time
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

// SecretPurpose and HeaderPurpose bind a sealed value to its enterprise and
// revision.
func (s EnterpriseAuditSink) SecretPurpose() string {
	return AuditSinkSecretPurpose(s.EnterpriseID, s.Revision)
}
func (s EnterpriseAuditSink) HeaderPurpose() string {
	return AuditSinkHeaderPurpose(s.EnterpriseID, s.Revision)
}
func AuditSinkSecretPurpose(enterprise, revision string) string {
	return "audit-sink:" + enterprise + ":" + revision
}
func AuditSinkHeaderPurpose(enterprise, revision string) string {
	return "audit-sink-header:" + enterprise + ":" + revision
}

// State is how delivery goes: ok, retrying (a delivery failed; the next is
// on its way) or failing (AuditSinkFailingAfter in a row).
func (s EnterpriseAuditSink) State() string {
	switch {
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
	Revision   string `json:"revision,omitempty"`
	URL        string `json:"url,omitempty"`
	HeaderName string `json:"header_name,omitempty"`
	// State is ok, retrying or failing.
	State           string     `json:"state,omitempty"`
	Failures        int        `json:"failures,omitempty"`
	Pending         int        `json:"pending"`
	NextAttempt     *time.Time `json:"next_attempt,omitempty"`
	LastAttemptAt   *time.Time `json:"last_attempt_at,omitempty"`
	LastStatus      int        `json:"last_status,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	LastDeliveredAt *time.Time `json:"last_delivered_at,omitempty"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
	// SigningSecret is the HMAC key, in the answer that generated it only.
	SigningSecret string `json:"signing_secret,omitempty"`
}

// EnterpriseAuditDelivery is one claimed batch: the sink and the oldest
// events still to deliver to it.
type EnterpriseAuditDelivery struct {
	Sink   EnterpriseAuditSink
	Events []EnterpriseAuditEvent
}

// AuditSinkOutcome is what a delivery attempt came to.
type AuditSinkOutcome struct {
	// Delivered names the events the endpoint accepted (all of the batch,
	// or none).
	Delivered []string
	Status    int
	Error     string
	// RetryAfter is what the endpoint asked to wait, 0 when nothing.
	RetryAfter time.Duration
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
// a fragment. Where it may connect is checked again for every connection.
func ValidateAuditSinkURL(raw string) error {
	if len(raw) > auditSinkMaxURL || strings.TrimSpace(raw) != raw || raw == "" {
		return ErrValidation
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(raw, " \t\r\n") {
		return ErrValidation
	}
	return nil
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
