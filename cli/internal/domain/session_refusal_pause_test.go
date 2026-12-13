package domain

import (
	"strings"
	"testing"
	"time"
)

func TestPausedByRefusalOnlyForARefusalAnotherUploadMeetsAgain(t *testing.T) {
	now := time.Date(2031, 1, 2, 4, 0, 0, 0, time.UTC)
	refused := SessionUploadLogEntry{At: "2031-01-02T03:00:00Z", Automatic: true, Report: SegmentPushRefused, Reason: "synthetic", Refusal: "validation", Cxt: "1.2.3"}
	if entry, until, ok := PausedByRefusal([]SessionUploadLogEntry{refused}, now, "1.2.3"); !ok || entry.Refusal != "validation" || !until.Equal(now.Add(-time.Hour).Add(RefusalRetryAfter)) {
		t.Fatalf("paused: %+v %v %v", entry, until, ok)
	}
	stored := SessionUploadLogEntry{At: "2031-01-02T03:30:00Z", Report: SegmentPushStored}
	summary := SessionUploadLogEntry{At: "2031-01-02T03:40:00Z", Summaries: 1}
	old := refused
	old.Refusal, old.Cxt = "", ""
	for name, test := range map[string]struct {
		log     []SessionUploadLogEntry
		now     time.Time
		version string
		paused  bool
	}{
		"a line without the report's outcome changes nothing": {[]SessionUploadLogEntry{refused, summary}, now, "1.2.3", true},
		"a later report was taken":                            {[]SessionUploadLogEntry{refused, stored}, now, "1.2.3", false},
		"another cxt met it":                                  {[]SessionUploadLogEntry{refused}, now, "1.2.4", false},
		"the pause is over":                                   {[]SessionUploadLogEntry{refused}, now.Add(RefusalRetryAfter), "1.2.3", false},
		"an earlier cxt logged the refusal":                   {[]SessionUploadLogEntry{old}, now, "", false},
		"nothing was logged":                                  {nil, now, "1.2.3", false},
	} {
		if _, _, ok := PausedByRefusal(test.log, test.now, test.version); ok != test.paused {
			t.Errorf("%s: paused=%v", name, ok)
		}
	}
	reason := PausedReason(SessionUploadKey{Provider: ProviderClaude, SessionID: "s1"}, refused, now)
	if !strings.Contains(reason, "synthetic") || !strings.Contains(reason, "cxt segments push claude s1") {
		t.Fatalf("reason: %s", reason)
	}
}

func TestDiagnosisSaysTheCollectorPausedARefusedSession(t *testing.T) {
	refused := SessionUploadLogEntry{At: "2031-01-02T03:00:00Z", Automatic: true, Report: SegmentPushRefused, Reason: "synthetic too large", Refusal: "payload_too_large", Cxt: "1.2.3"}
	// Not on the server at all.
	in := diagnosisHealthy()
	in.Server.Sessions = nil
	in.Kept[0].Log = append(in.Kept[0].Log, refused)
	absent := diagnosisFinding(t, DiagnoseSegments(in), "not-on-server")
	if !strings.Contains(absent.Why, "synthetic too large") || !strings.Contains(absent.Why, "the collector uploads nothing more of it") || absent.Fix != "cxt segments push claude session-1" {
		t.Fatalf("not on the server: %+v", absent)
	}
	// The server keeps an earlier report.
	in = diagnosisHealthy()
	in.Kept[0].Log = append(in.Kept[0].Log, refused)
	paused := diagnosisFinding(t, DiagnoseSegments(in), "upload-paused")
	if !paused.Problem || !strings.Contains(paused.What, "synthetic too large") || paused.Fix != "cxt segments push claude session-1" {
		t.Fatalf("an earlier report: %+v", paused)
	}
	// Once the pause is over, the collector tries again, and nothing is said.
	in.Now = in.Now.Add(RefusalRetryAfter)
	for _, finding := range DiagnoseSegments(in).Findings {
		if finding.Code == "upload-paused" {
			t.Fatalf("after the pause: %+v", finding)
		}
	}
}
