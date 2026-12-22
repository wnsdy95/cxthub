package resend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func TestResendQuota(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 30, 0, 0, time.UTC)
	midnight := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	var requests int
	var status int
	var body, used string
	m := New("synthetic-key")
	m.now = func() time.Time { return now }
	m.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"X-Resend-Daily-Quota": {used}, "Retry-After": {"1"}}}, nil
	})
	send := func(key string, priority domain.EmailPriority) *outbound.EmailDeliveryError {
		t.Helper()
		_, err := m.Send(context.Background(), key, domain.EmailMessage{Priority: priority})
		var failure *outbound.EmailDeliveryError
		if err != nil && !errors.As(err, &failure) {
			t.Fatal(err)
		}
		return failure
	}
	waits := func(failure *outbound.EmailDeliveryError, reason string, from time.Time) {
		t.Helper()
		if failure == nil || failure.Reason != reason || !failure.Quota || !failure.Refused || !failure.Retryable {
			t.Fatalf("%+v", failure)
		}
		if at := now.Add(failure.RetryAfter); at.Before(from) || !at.Before(from.Add(quotaSpread)) {
			t.Fatalf("tried again at %s", at)
		}
	}
	quotaUsed := func(name string) { status, body = 429, `{"name":"`+name+`"}` }
	accepted := func() { status, body = 200, `{"id":"provider-id"}` }

	// From 80 of the day on, what is of low priority waits; an unreadable count holds
	// nothing back.
	accepted()
	for _, count := range []string{"", "many", "79"} {
		used = count
		if first, second := send("a", domain.EmailLow), send("b", domain.EmailLow); first != nil || second != nil {
			t.Fatal(count, first, second)
		}
	}
	used = "80"
	if failure := send("c", domain.EmailLow); failure != nil {
		t.Fatal(failure)
	}
	requests = 0
	waits(send("d", domain.EmailLow), "daily_quota_reserved", midnight.Add(quotaDeferral))
	if failure := send("e", domain.EmailNormal); failure != nil || requests != 1 {
		t.Fatal(failure, requests)
	}
	// From 90 on invitations do too, and only what is urgent goes.
	used = "90"
	if failure := send("e", domain.EmailNormal); failure != nil {
		t.Fatal(failure)
	}
	requests = 0
	waits(send("e", domain.EmailNormal), "daily_quota_reserved", midnight)
	if failure := send("e", domain.EmailUrgent); failure != nil || requests != 1 {
		t.Fatal(failure, requests)
	}

	// One refusal stops the others without a request, until midnight.
	quotaUsed("daily_quota_exceeded")
	requests = 0
	waits(send("f", domain.EmailUrgent), "daily_quota_exceeded", midnight)
	waits(send("g", domain.EmailNormal), "daily_quota_exceeded", midnight)
	waits(send("h", domain.EmailLow), "daily_quota_exceeded", midnight.Add(quotaDeferral))
	if requests != 1 {
		t.Fatal(requests)
	}

	// The next day the answer kept under the refused key stops nobody else.
	now = midnight
	waits(send("f", domain.EmailNormal), "daily_quota_exceeded", midnight.Add(24*time.Hour))
	accepted()
	used = "1"
	if failure := send("g", domain.EmailLow); failure != nil {
		t.Fatal(failure)
	}
	quotaUsed("monthly_quota_exceeded")
	waits(send("i", domain.EmailNormal), "monthly_quota_exceeded", midnight.Add(24*time.Hour))
	waits(send("g", domain.EmailNormal), "monthly_quota_exceeded", midnight.Add(24*time.Hour))

	// The rate limit is not a quota, and its answer is a refusal; an answer
	// about a request still going on, or of a failing server, is none.
	now = midnight.Add(24 * time.Hour)
	for code, refused := range map[int]bool{429: true, 403: true, 408: false, 409: false, 500: false} {
		status, body = code, `{"name":"rate_limit_exceeded"}`
		if failure := send("j", domain.EmailNormal); failure == nil || failure.Quota || failure.Refused != refused {
			t.Fatalf("%d: %+v", code, failure)
		}
	}
}
