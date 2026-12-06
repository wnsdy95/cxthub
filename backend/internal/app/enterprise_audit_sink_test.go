package app

import (
	"net/http"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func auditEvents(n int) []domain.EnterpriseAuditEvent {
	out := make([]domain.EnterpriseAuditEvent, n)
	for i := range out {
		out[i] = domain.EnterpriseAuditEvent{ID: domain.NewID("aud_")}
	}
	return out
}

// What a delivery attempt does to the sink: an accepted batch leaves and the
// batch grows back; a batch refused as too large or malformed is halved and
// tried again at once; after a single event's third refusal the next event
// is sent alone, and the refused one is skipped only if that one is
// accepted; any other failure waits; ten failures over a week suspend.
func TestAuditSinkResult(t *testing.T) {
	now := time.Now().UTC()
	sink := domain.EnterpriseAuditSink{BatchLimit: 50, Failures: 2, Rejections: 1}
	ok := auditSinkResult(sink, auditEvents(3), "", outbound.AuditSinkResponse{Status: 202}, "", now)
	if len(ok.Delivered) != 3 || len(ok.Skipped) != 0 || ok.Failures != 0 || ok.FailingSince != nil || ok.BatchLimit != 100 || ok.Rejections != 0 || !ok.NextAttempt.Equal(now) || ok.Suspend {
		t.Fatalf("accepted %+v", ok)
	}
	for _, status := range []int{http.StatusRequestEntityTooLarge, http.StatusBadRequest, http.StatusUnprocessableEntity} {
		halved := auditSinkResult(sink, auditEvents(40), "", outbound.AuditSinkResponse{Status: status}, "http_error", now)
		if halved.BatchLimit != 20 || !halved.NextAttempt.Equal(now) || len(halved.Delivered)+len(halved.Skipped) != 0 || halved.Failures != 3 || halved.FailingSince == nil {
			t.Fatalf("%d on a batch of 40 %+v", status, halved)
		}
	}
	single := domain.EnterpriseAuditSink{BatchLimit: 1, Failures: 5, Rejections: 1}
	again := auditSinkResult(single, auditEvents(1), "", outbound.AuditSinkResponse{Status: http.StatusBadRequest}, "http_error", now)
	if again.Rejections != 2 || again.RefusedEvent != "" || len(again.Skipped) != 0 || !again.NextAttempt.After(now) {
		t.Fatalf("a second refusal of one event %+v", again)
	}
	// The third refusal skips nothing: it names the event, and the next
	// attempt sends the event after it alone.
	single.Rejections = 2
	events := auditEvents(1)
	third := auditSinkResult(single, events, "", outbound.AuditSinkResponse{Status: http.StatusUnprocessableEntity}, "http_error", now)
	if len(third.Skipped) != 0 || third.RefusedEvent != events[0].ID || third.Rejections != 3 || !third.NextAttempt.After(now) {
		t.Fatalf("a third refusal of one event %+v", third)
	}
	probing := domain.EnterpriseAuditSink{BatchLimit: 1, Failures: 6, Rejections: 3, RefusedEvent: events[0].ID}
	probe := auditEvents(1)
	accepted := auditSinkResult(probing, probe, events[0].ID, outbound.AuditSinkResponse{Status: 200}, "", now)
	if len(accepted.Delivered) != 1 || accepted.Delivered[0] != probe[0].ID || len(accepted.Skipped) != 1 || accepted.Skipped[0] != events[0].ID ||
		accepted.RefusedEvent != "" || accepted.Rejections != 0 || accepted.Failures != 0 || accepted.BatchLimit != 2 {
		t.Fatalf("an accepted probe %+v", accepted)
	}
	// An endpoint that refuses the probe too is at fault: nothing is skipped,
	// and the count starts again.
	for _, status := range []int{http.StatusBadRequest, http.StatusServiceUnavailable} {
		refused := auditSinkResult(probing, probe, events[0].ID, outbound.AuditSinkResponse{Status: status}, "http_error", now)
		if len(refused.Skipped)+len(refused.Delivered) != 0 || refused.RefusedEvent != "" || refused.Rejections != 0 || refused.Failures != 7 || !refused.NextAttempt.After(now) {
			t.Fatalf("a probe answered %d %+v", status, refused)
		}
	}
	// With no event after it, the refused one is sent again, and stays
	// named while refused.
	alone := auditSinkResult(probing, events, "", outbound.AuditSinkResponse{Status: http.StatusBadRequest}, "http_error", now)
	if len(alone.Skipped) != 0 || alone.RefusedEvent != events[0].ID || !alone.NextAttempt.After(now) {
		t.Fatalf("the refused event alone %+v", alone)
	}
	if delivered := auditSinkResult(probing, events, "", outbound.AuditSinkResponse{Status: 200}, "", now); len(delivered.Delivered) != 1 || len(delivered.Skipped) != 0 || delivered.RefusedEvent != "" {
		t.Fatalf("the refused event accepted at last %+v", delivered)
	}
	waited := auditSinkResult(sink, auditEvents(3), "", outbound.AuditSinkResponse{Status: 503, RetryAfter: 10 * time.Minute}, "http_error", now)
	if waited.BatchLimit != 50 || !waited.NextAttempt.Equal(now.Add(10*time.Minute)) || waited.Failures != 3 {
		t.Fatalf("a 503 %+v", waited)
	}
	since := now.Add(-domain.AuditSinkSuspendAfter)
	week := domain.EnterpriseAuditSink{BatchLimit: 100, Failures: 200, FailingSince: &since}
	if suspended := auditSinkResult(week, auditEvents(1), "", outbound.AuditSinkResponse{}, "transport_failed", now); !suspended.Suspend || !suspended.FailingSince.Equal(since) {
		t.Fatalf("a week of failures %+v", suspended)
	}
	// One failure a week after the first is not enough.
	week.Failures = 1
	if kept := auditSinkResult(week, auditEvents(1), "", outbound.AuditSinkResponse{}, "transport_failed", now); kept.Suspend {
		t.Fatalf("suspended at the second failure %+v", kept)
	}
	recent := now.Add(-domain.AuditSinkSuspendAfter + time.Minute)
	week.Failures, week.FailingSince = 200, &recent
	if kept := auditSinkResult(week, auditEvents(1), "", outbound.AuditSinkResponse{}, "transport_failed", now); kept.Suspend {
		t.Fatalf("suspended before a week %+v", kept)
	}
}
