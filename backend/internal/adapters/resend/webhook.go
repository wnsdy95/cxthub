package resend

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// webhookTolerance is how far a delivery's timestamp may be from now, so that
// a recorded one cannot be sent again later.
const webhookTolerance = 5 * time.Minute

// Webhook reads the deliveries of one webhook in Resend. Svix signs them: an
// HMAC-SHA256 over the ID, the timestamp and the exact body.
type Webhook struct{ secret []byte }

var _ outbound.EmailEventReader = (*Webhook)(nil)

// NewWebhook takes the signing secret as Resend shows it: whsec_ and base64.
func NewWebhook(secret string) (*Webhook, error) {
	encoded, ok := strings.CutPrefix(strings.TrimSpace(secret), "whsec_")
	key, err := base64.StdEncoding.DecodeString(encoded)
	if !ok || err != nil || len(key) < 16 {
		return nil, errors.New("RESEND_WEBHOOK_SECRET must be the webhook's signing secret, whsec_ and base64")
	}
	return &Webhook{secret: key}, nil
}

func (h *Webhook) verify(d outbound.EmailEventDelivery, now time.Time) (time.Time, bool) {
	seconds, err := strconv.ParseInt(d.Timestamp, 10, 64)
	if err != nil || d.ID == "" {
		return time.Time{}, false
	}
	signed := time.Unix(seconds, 0)
	if signed.Before(now.Add(-webhookTolerance)) || signed.After(now.Add(webhookTolerance)) {
		return time.Time{}, false
	}
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(d.ID + "." + d.Timestamp + "."))
	mac.Write(d.Body)
	want := mac.Sum(nil)
	// There is one signature for each secret while one replaces another.
	for _, signature := range strings.Fields(d.Signature) {
		if encoded, ok := strings.CutPrefix(signature, "v1,"); ok {
			if got, err := base64.StdEncoding.DecodeString(encoded); err == nil && hmac.Equal(got, want) {
				return signed, true
			}
		}
	}
	return time.Time{}, false
}

func (h *Webhook) ReadEmailEvent(d outbound.EmailEventDelivery, now time.Time) (domain.EmailOutcome, bool, error) {
	signed, ok := h.verify(d, now)
	if !ok {
		return domain.EmailOutcome{}, false, domain.ErrEmailEventUnverified
	}
	var event struct {
		Type      string `json:"type"`
		CreatedAt string `json:"created_at"`
		Data      struct {
			EmailID string `json:"email_id"`
			Bounce  struct {
				SubType string `json:"subType"`
			} `json:"bounce"`
		} `json:"data"`
	}
	if json.Unmarshal(d.Body, &event) != nil {
		return domain.EmailOutcome{}, false, nil
	}
	o := domain.EmailOutcome{ProviderID: event.Data.EmailID, At: signed}
	switch event.Type {
	case "email.delivered":
		o.Outcome = domain.EmailDelivered
	case "email.bounced":
		o.Outcome = domain.EmailBounced
		if event.Data.Bounce.SubType == "Suppressed" {
			o.Outcome = domain.EmailSuppressed
		}
	case "email.suppressed":
		o.Outcome = domain.EmailSuppressed
	case "email.complained":
		o.Outcome = domain.EmailComplained
	case "email.failed":
		o.Outcome = domain.EmailFailed
	default:
		return domain.EmailOutcome{}, false, nil
	}
	// Deliveries come in any order; when the event happened is in its body.
	if at, err := time.Parse(time.RFC3339, event.CreatedAt); err == nil && at.Before(signed) {
		o.At = at
	}
	return o, domain.ValidateEmailOutcome(o) == nil, nil
}
