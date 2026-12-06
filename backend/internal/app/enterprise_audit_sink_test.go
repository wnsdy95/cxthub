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
// tried again at once; a single refused event is skipped after the third
// refusal; any other failure waits; a week without a delivery suspends.
func TestAuditSinkResult(t *testing.T) {
	now := time.Now().UTC()
	sink := domain.EnterpriseAuditSink{BatchLimit: 50, Failures: 2, Rejections: 1}
	ok := auditSinkResult(sink, auditEvents(3), outbound.AuditSinkResponse{Status: 202}, "", now)
	if len(ok.Delivered) != 3 || ok.Failures != 0 || ok.FailingSince != nil || ok.BatchLimit != 100 || ok.Rejections != 0 || !ok.NextAttempt.Equal(now) || ok.Suspend {
		t.Fatalf("accepted %+v", ok)
	}
	for _, status := range []int{http.StatusRequestEntityTooLarge, http.StatusBadRequest, http.StatusUnprocessableEntity} {
		halved := auditSinkResult(sink, auditEvents(40), outbound.AuditSinkResponse{Status: status}, "http_error", now)
		if halved.BatchLimit != 20 || !halved.NextAttempt.Equal(now) || len(halved.Delivered)+len(halved.Skipped) != 0 || halved.Failures != 3 || halved.FailingSince == nil {
			t.Fatalf("%d on a batch of 40 %+v", status, halved)
		}
	}
	single := domain.EnterpriseAuditSink{BatchLimit: 1, Failures: 5, Rejections: 1}
	again := auditSinkResult(single, auditEvents(1), outbound.AuditSinkResponse{Status: http.StatusBadRequest}, "http_error", now)
	if again.Rejections != 2 || len(again.Skipped) != 0 || !again.NextAttempt.After(now) {
		t.Fatalf("a second refusal of one event %+v", again)
	}
	single.Rejections = 2
	events := auditEvents(1)
	skipped := auditSinkResult(single, events, outbound.AuditSinkResponse{Status: http.StatusUnprocessableEntity}, "http_error", now)
	if len(skipped.Skipped) != 1 || skipped.Skipped[0] != events[0].ID || skipped.Rejections != 0 || !skipped.NextAttempt.Equal(now) {
		t.Fatalf("a third refusal of one event %+v", skipped)
	}
	waited := auditSinkResult(sink, auditEvents(3), outbound.AuditSinkResponse{Status: 503, RetryAfter: 10 * time.Minute}, "http_error", now)
	if waited.BatchLimit != 50 || !waited.NextAttempt.Equal(now.Add(10*time.Minute)) || waited.Failures != 3 {
		t.Fatalf("a 503 %+v", waited)
	}
	since := now.Add(-domain.AuditSinkSuspendAfter)
	week := domain.EnterpriseAuditSink{BatchLimit: 100, Failures: 200, FailingSince: &since}
	if suspended := auditSinkResult(week, auditEvents(1), outbound.AuditSinkResponse{}, "transport_failed", now); !suspended.Suspend || !suspended.FailingSince.Equal(since) {
		t.Fatalf("a week of failures %+v", suspended)
	}
	recent := now.Add(-domain.AuditSinkSuspendAfter + time.Minute)
	week.FailingSince = &recent
	if kept := auditSinkResult(week, auditEvents(1), outbound.AuditSinkResponse{}, "transport_failed", now); kept.Suspend {
		t.Fatalf("suspended before a week %+v", kept)
	}
}
