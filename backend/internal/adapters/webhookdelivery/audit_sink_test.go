package webhookdelivery

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// A batch goes out signed, with the configured header, as JSON lines; the
// receiver can check the signature with the key alone. A redirect is not
// followed, and only https is sent to.
func TestAuditSinkSenderSignsAndSends(t *testing.T) {
	var got *http.Request
	var body []byte
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	sender, err := NewAuditSinkSenderWithClient(server.Client())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	lines := []byte(`{"id":"aud_1"}` + "\n" + `{"id":"aud_2"}` + "\n")
	response, err := sender.SendAuditBatch(context.Background(), outbound.AuditSinkRequest{URL: server.URL + "/intake", HeaderName: "Authorization", HeaderValue: "Splunk token",
		Secrets: []string{"cxtsink_key", "cxtsink_previous"}, Body: lines, Events: 2, DeliveryID: "dlv_1", Timestamp: at})
	if err != nil || response.Status != http.StatusAccepted || response.RetryAfter != 7*time.Second {
		t.Fatalf("response %+v %v", response, err)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/intake" || got.Header.Get("Content-Type") != "application/x-ndjson" || got.Header.Get("Authorization") != "Splunk token" ||
		got.Header.Get("X-CXTHub-Delivery") != "dlv_1" || got.Header.Get("X-CXTHub-Events") != "2" || string(body) != string(lines) {
		t.Fatalf("request %v %q", got.Header, body)
	}
	// The receiver's check: recompute over "<t>.<body>" with the key, the
	// UTF-8 bytes of the whole cxtsink_ string; while a replaced key still
	// signs, each key gives one v1.
	parts := strings.Split(got.Header.Get("X-CXTHub-Signature"), ",")
	if len(parts) != 3 || parts[0] != "t="+strconv.FormatInt(at.Unix(), 10) {
		t.Fatalf("signature header %q", got.Header.Get("X-CXTHub-Signature"))
	}
	stamp := strings.TrimPrefix(parts[0], "t=")
	for n, key := range []string{"cxtsink_key", "cxtsink_previous"} {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(stamp + "."))
		mac.Write(body)
		if !hmac.Equal([]byte(strings.TrimPrefix(parts[n+1], "v1=")), []byte(hex.EncodeToString(mac.Sum(nil)))) {
			t.Fatalf("the signature of key %d does not verify", n)
		}
	}
	if AuditSinkSignature([]string{"another key"}, at.Unix(), body) == got.Header.Get("X-CXTHub-Signature") {
		t.Fatal("another key signs the same")
	}

	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, server.URL+"/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	follower, _ := NewAuditSinkSenderWithClient(redirect.Client())
	got = nil
	if response, err := follower.SendAuditBatch(context.Background(), outbound.AuditSinkRequest{URL: redirect.URL, Secrets: []string{"k"}, Body: lines, Events: 2, Timestamp: at}); err != nil || response.Status != http.StatusTemporaryRedirect || got != nil {
		t.Fatalf("a redirect was followed: %+v %v", response, err)
	}
	for name, r := range map[string]outbound.AuditSinkRequest{
		"plain http":        {URL: strings.Replace(server.URL, "https://", "http://", 1), Secrets: []string{"k"}},
		"no key":            {URL: server.URL},
		"a reserved header": {URL: server.URL, Secrets: []string{"k"}, HeaderName: "Host", HeaderValue: "elsewhere"},
	} {
		var failure *outbound.NotificationSendError
		if _, err := sender.SendAuditBatch(context.Background(), r); !errors.As(err, &failure) || failure.Reason != "invalid_destination" {
			t.Fatalf("%s was sent: %v", name, err)
		}
	}
}

// The production sender refuses an internal address even where
// CXT_ALLOW_PRIVATE_WEBHOOK lets repository webhooks reach one: the batches
// carry credentials.
func TestAuditSinkSenderIgnoresThePrivateWebhookOverride(t *testing.T) {
	t.Setenv("CXT_ALLOW_PRIVATE_WEBHOOK", "1")
	reached := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer server.Close()
	_, err := NewAuditSinkSender().SendAuditBatch(context.Background(), outbound.AuditSinkRequest{URL: server.URL, Secrets: []string{"k"}, Body: []byte("{}\n"), Events: 1, Timestamp: time.Now()})
	var failure *outbound.NotificationSendError
	if !errors.As(err, &failure) || failure.Reason != "blocked_destination" || !strings.Contains(failure.Cause.Error(), "internal network address rejected") || reached {
		t.Fatalf("an internal address: %v", err)
	}
}
