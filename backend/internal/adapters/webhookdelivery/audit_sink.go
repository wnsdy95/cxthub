package webhookdelivery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// AuditSinkSender posts an enterprise's audit events to its sink with the
// connection rules of repository webhooks: internal network addresses are
// refused at every connection, redirects are not followed, and a request
// takes at most five seconds. Only https endpoints are sent to, and
// CXT_ALLOW_PRIVATE_WEBHOOK does not apply: the batches carry credentials.
type AuditSinkSender struct {
	client *http.Client
}

var _ outbound.AuditSinkSender = (*AuditSinkSender)(nil)

func NewAuditSinkSender() *AuditSinkSender {
	return &AuditSinkSender{client: buildSafeClient(false)}
}

// NewAuditSinkSenderWithClient is for tests that serve the sink themselves.
func NewAuditSinkSenderWithClient(client *http.Client) (*AuditSinkSender, error) {
	if client == nil || typedNil(client.Transport) || typedNil(client.Jar) {
		return nil, errors.New("audit sink: HTTP client required without typed-nil dependencies")
	}
	configured := *client
	configured.CheckRedirect = rejectWebhookRedirect
	return &AuditSinkSender{client: &configured}, nil
}

// AuditSinkSignature is the X-CXTHub-Signature of a batch: "t=<unix
// seconds>" and, for each key, ",v1=<hex HMAC-SHA256 of '<unix seconds>.'
// followed by the body>". The key is the UTF-8 bytes of the whole signing
// key, cxtsink_ included. t is when the batch is sent: each retry is signed
// anew. A receiver recomputes the HMAC with its key, accepts the batch when
// one v1 matches in constant time, and refuses a t more than 300 seconds
// from its clock.
func AuditSinkSignature(secrets []string, unix int64, body []byte) string {
	stamp := strconv.FormatInt(unix, 10)
	out := "t=" + stamp
	for _, secret := range secrets {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(stamp + "."))
		mac.Write(body)
		out += ",v1=" + hex.EncodeToString(mac.Sum(nil))
	}
	return out
}

func (sender *AuditSinkSender) SendAuditBatch(ctx context.Context, batch outbound.AuditSinkRequest) (outbound.AuditSinkResponse, error) {
	if domain.ValidateAuditSinkURL(batch.URL) != nil || domain.ValidateAuditSinkHeader(batch.HeaderName, batch.HeaderValue) != nil || len(batch.Secrets) == 0 || batch.Secrets[0] == "" {
		return outbound.AuditSinkResponse{}, &outbound.NotificationSendError{Reason: "invalid_destination"}
	}
	message, err := http.NewRequestWithContext(ctx, http.MethodPost, batch.URL, bytes.NewReader(batch.Body))
	if err != nil {
		return outbound.AuditSinkResponse{}, &outbound.NotificationSendError{Reason: "invalid_destination", Cause: err}
	}
	unix := batch.Timestamp.Unix()
	message.Header.Set("Content-Type", "application/x-ndjson")
	message.Header.Set("User-Agent", "CXTHub-Audit/1")
	message.Header.Set("X-CXTHub-Delivery", batch.DeliveryID)
	message.Header.Set("X-CXTHub-Events", strconv.Itoa(batch.Events))
	message.Header.Set("X-CXTHub-Signature", AuditSinkSignature(batch.Secrets, unix, batch.Body))
	if batch.HeaderName != "" {
		message.Header.Set(batch.HeaderName, batch.HeaderValue)
	}
	response, err := sender.client.Do(message)
	if errors.Is(err, errBlockedDestination) {
		return outbound.AuditSinkResponse{}, &outbound.NotificationSendError{Reason: "blocked_destination", Cause: err}
	}
	if err != nil {
		return outbound.AuditSinkResponse{}, &outbound.NotificationSendError{Reason: "transport_failed", Cause: err}
	}
	response.Body.Close()
	return outbound.AuditSinkResponse{Status: response.StatusCode, RetryAfter: retryAfter(response.Header.Get("Retry-After"))}, nil
}
