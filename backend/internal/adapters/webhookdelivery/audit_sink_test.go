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
		Secret: "cxtsink_key", Body: lines, Events: 2, DeliveryID: "dlv_1", Timestamp: at})
	if err != nil || response.Status != http.StatusAccepted || response.RetryAfter != 7*time.Second {
		t.Fatalf("response %+v %v", response, err)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/intake" || got.Header.Get("Content-Type") != "application/x-ndjson" || got.Header.Get("Authorization") != "Splunk token" ||
		got.Header.Get("X-CXTHub-Delivery") != "dlv_1" || got.Header.Get("X-CXTHub-Events") != "2" || string(body) != string(lines) {
		t.Fatalf("request %v %q", got.Header, body)
	}
	// The receiver's check: recompute over "<t>.<body>" with the key.
	stamp, v1, ok := strings.Cut(strings.TrimPrefix(got.Header.Get("X-CXTHub-Signature"), "t="), ",v1=")
	if !ok || stamp != strconv.FormatInt(at.Unix(), 10) {
		t.Fatalf("signature header %q", got.Header.Get("X-CXTHub-Signature"))
	}
	mac := hmac.New(sha256.New, []byte("cxtsink_key"))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	if !hmac.Equal([]byte(v1), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		t.Fatal("the signature does not verify")
	}
	if AuditSinkSignature("another key", at.Unix(), body) == got.Header.Get("X-CXTHub-Signature") {
		t.Fatal("another key signs the same")
	}

	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, server.URL+"/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	follower, _ := NewAuditSinkSenderWithClient(redirect.Client())
	got = nil
	if response, err := follower.SendAuditBatch(context.Background(), outbound.AuditSinkRequest{URL: redirect.URL, Secret: "k", Body: lines, Events: 2, Timestamp: at}); err != nil || response.Status != http.StatusTemporaryRedirect || got != nil {
		t.Fatalf("a redirect was followed: %+v %v", response, err)
	}
	for name, r := range map[string]outbound.AuditSinkRequest{
		"plain http":        {URL: strings.Replace(server.URL, "https://", "http://", 1), Secret: "k"},
		"no key":            {URL: server.URL},
		"a reserved header": {URL: server.URL, Secret: "k", HeaderName: "Host", HeaderValue: "elsewhere"},
	} {
		var failure *outbound.NotificationSendError
		if _, err := sender.SendAuditBatch(context.Background(), r); !errors.As(err, &failure) || failure.Reason != "invalid_destination" {
			t.Fatalf("%s was sent: %v", name, err)
		}
	}
}
