package resend

import (
	"log"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// quotaReserveFrom is how many of the day's e-mails may be used before
	// those that can wait do. Only the Free plan, with 100 a day, says how many
	// were used, so it holds nothing back on the others.
	quotaReserveFrom = 80
	// quotaSpread keeps what waited from being sent all at once after midnight.
	quotaSpread = 5 * time.Minute
	// quotaDeferral lets the e-mails that cannot wait go first after midnight.
	quotaDeferral = 30 * time.Minute
)

// quota remembers what the provider said about the account's quota. It ends
// at midnight UTC. One refusal stops every queue of this process, so that not
// each e-mail has to ask; another process asks once for itself.
type quota struct {
	mu     sync.Mutex
	reason string
	until  time.Time
	// refusedKey is the last idempotency key refused. The provider may repeat
	// its answer to one, which then says nothing about today's quota.
	refusedKey string
	used       int
	usedUntil  time.Time
}

func nextMidnight(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
}

func quotaRefusal(reason string, now time.Time, deferrable bool) *outbound.EmailDeliveryError {
	wait := nextMidnight(now).Sub(now) + rand.N(quotaSpread)
	if deferrable {
		wait += quotaDeferral
	}
	return &outbound.EmailDeliveryError{Reason: reason, Retryable: true, RetryAfter: wait, Refused: true, Quota: true}
}

// closed answers the refusal of an e-mail that needs no request.
func (q *quota) closed(now time.Time, deferrable bool) *outbound.EmailDeliveryError {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case now.Before(q.until):
		return quotaRefusal(q.reason, now, deferrable)
	case deferrable && q.used >= quotaReserveFrom && now.Before(q.usedUntil):
		return quotaRefusal("daily_quota_reserved", now, deferrable)
	}
	return nil
}

func (q *quota) refused(key, reason string, now time.Time, deferrable bool) *outbound.EmailDeliveryError {
	q.mu.Lock()
	defer q.mu.Unlock()
	if key != q.refusedKey && !now.Before(q.until) {
		q.reason, q.until, q.refusedKey = reason, nextMidnight(now), key
		log.Printf("e-mail: ERROR: Resend refuses e-mail until %s or later: %s", q.until.Format(time.RFC3339), reason)
	}
	return quotaRefusal(reason, now, deferrable)
}

func (q *quota) observe(header http.Header, now time.Time) {
	used, err := strconv.Atoi(header.Get("X-Resend-Daily-Quota"))
	if err != nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.used, q.usedUntil = used, nextMidnight(now)
}
