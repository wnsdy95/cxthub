package resend

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var testWebhookSecret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("synthetic-secret-synthetic"))

// The signature was made with openssl, so that the check does not only agree
// with itself.
func TestWebhookSignature(t *testing.T) {
	h, err := NewWebhook(testWebhookSecret)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1614265330, 0)
	d := outbound.EmailEventDelivery{ID: "msg_1", Timestamp: "1614265330", Body: []byte(`{"test": 2432232314}`),
		Signature: "v1,b2xk v1a,bm90IG91cnM= v1,RZ6/qJiush/fy6atET96V2W6qBP0oMRJBeJO3wzjSpM="}
	for _, now := range []time.Time{at, at.Add(webhookTolerance), at.Add(-webhookTolerance)} {
		if _, found, err := h.ReadEmailEvent(d, now); err != nil || found {
			t.Fatal(now, found, err)
		}
	}
	for name, change := range map[string]func(*outbound.EmailEventDelivery){
		"body":         func(d *outbound.EmailEventDelivery) { d.Body = []byte(`{"test":2432232314}`) },
		"id":           func(d *outbound.EmailEventDelivery) { d.ID = "msg_other" },
		"no id":        func(d *outbound.EmailEventDelivery) { d.ID = "" },
		"timestamp":    func(d *outbound.EmailEventDelivery) { d.Timestamp = "1614265331" },
		"no timestamp": func(d *outbound.EmailEventDelivery) { d.Timestamp = "" },
		"no signature": func(d *outbound.EmailEventDelivery) { d.Signature = "" },
		"version":      func(d *outbound.EmailEventDelivery) { d.Signature = "v2,RZ6/qJiush/fy6atET96V2W6qBP0oMRJBeJO3wzjSpM=" },
	} {
		changed := d
		change(&changed)
		if _, _, err := h.ReadEmailEvent(changed, at); !errors.Is(err, domain.ErrEmailEventUnverified) {
			t.Fatalf("another %s: %v", name, err)
		}
	}
	for _, now := range []time.Time{at.Add(webhookTolerance + time.Second), at.Add(-webhookTolerance - time.Second)} {
		if _, _, err := h.ReadEmailEvent(d, now); !errors.Is(err, domain.ErrEmailEventUnverified) {
			t.Fatal("accepted at", now, err)
		}
	}
}

func TestWebhookEvents(t *testing.T) {
	h, err := NewWebhook(testWebhookSecret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	happened := now.Add(-time.Hour)
	for body, want := range map[string]domain.EmailOutcome{
		`{"type":"email.delivered","created_at":"2026-12-06T11:00:00.000Z","data":{"email_id":"e1"}}`:                             {ProviderID: "e1", Outcome: domain.EmailDelivered, At: happened},
		`{"type":"email.bounced","created_at":"2026-12-06T11:00:00Z","data":{"email_id":"e1","bounce":{"subType":"General"}}}`:    {ProviderID: "e1", Outcome: domain.EmailBounced, At: happened},
		`{"type":"email.bounced","created_at":"2026-12-06T11:00:00Z","data":{"email_id":"e1","bounce":{"subType":"Suppressed"}}}`: {ProviderID: "e1", Outcome: domain.EmailSuppressed, At: happened},
		`{"type":"email.suppressed","created_at":"2026-12-06T11:00:00Z","data":{"email_id":"e1"}}`:                                {ProviderID: "e1", Outcome: domain.EmailSuppressed, At: happened},
		`{"type":"email.complained","created_at":"unreadable","data":{"email_id":"e1"}}`:                                          {ProviderID: "e1", Outcome: domain.EmailComplained, At: now},
		`{"type":"email.failed","created_at":"2026-12-07T11:00:00Z","data":{"email_id":"e1"}}`:                                    {ProviderID: "e1", Outcome: domain.EmailFailed, At: now},
		`{"type":"email.opened","created_at":"2026-12-06T11:00:00Z","data":{"email_id":"e1"}}`:                                    {},
		`{"type":"email.delivered","data":{}}`: {},
		`not JSON`:                             {},
	} {
		d := outbound.EmailEventDelivery{ID: "msg_1", Timestamp: strconv.FormatInt(now.Unix(), 10), Body: []byte(body)}
		mac := hmac.New(sha256.New, h.secret)
		mac.Write([]byte(d.ID + "." + d.Timestamp + "." + body))
		d.Signature = "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
		got, found, err := h.ReadEmailEvent(d, now)
		if err != nil || found != (want.Outcome != "") || found && (got.ProviderID != want.ProviderID || got.Outcome != want.Outcome || !got.At.Equal(want.At)) {
			t.Fatalf("%s: %+v %v %v", body, got, found, err)
		}
	}
	for _, secret := range []string{"", "whsec_", "whsec_not base64", "whsec_c2hvcnQ=", strings.TrimPrefix(testWebhookSecret, "whsec_")} {
		if _, err := NewWebhook(secret); err == nil {
			t.Fatalf("accepted the secret %q", secret)
		}
	}
}
