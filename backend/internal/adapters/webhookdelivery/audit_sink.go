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
// same client as repository webhooks: internal network addresses are refused
// at every connection (unless CXT_ALLOW_PRIVATE_WEBHOOK=1 on a development
// server), redirects are not followed, and a request takes at most five
// seconds. Only https endpoints are sent to.
type AuditSinkSender struct {
	client *http.Client
}

var _ outbound.AuditSinkSender = (*AuditSinkSender)(nil)

func NewAuditSinkSender() *AuditSinkSender {
	return &AuditSinkSender{client: safeWebhookClient()}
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
// seconds>,v1=<hex HMAC-SHA256 of '<unix seconds>.' followed by the body>".
// A receiver recomputes it with the signing key, compares it in constant
// time, and refuses a timestamp far from its clock.
func AuditSinkSignature(secret string, unix int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	stamp := strconv.FormatInt(unix, 10)
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return "t=" + stamp + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func (sender *AuditSinkSender) SendAuditBatch(ctx context.Context, batch outbound.AuditSinkRequest) (outbound.AuditSinkResponse, error) {
	if domain.ValidateAuditSinkURL(batch.URL) != nil || domain.ValidateAuditSinkHeader(batch.HeaderName, batch.HeaderValue) != nil || batch.Secret == "" {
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
	message.Header.Set("X-CXTHub-Signature", AuditSinkSignature(batch.Secret, unix, batch.Body))
	if batch.HeaderName != "" {
		message.Header.Set(batch.HeaderName, batch.HeaderValue)
	}
	response, err := sender.client.Do(message)
	if err != nil {
		return outbound.AuditSinkResponse{}, &outbound.NotificationSendError{Reason: "transport_failed", Cause: err}
	}
	response.Body.Close()
	return outbound.AuditSinkResponse{Status: response.StatusCode, RetryAfter: retryAfter(response.Header.Get("Retry-After"))}, nil
}
