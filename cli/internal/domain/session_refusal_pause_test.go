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

// A report refused on the way is held back for an hour, and nothing says that
// the server refused it, or that another upload meets the same.
func TestARefusalOnTheWayIsNotTheServersWord(t *testing.T) {
	refused := SessionUploadLogEntry{At: "2031-01-02T03:00:00Z", Automatic: true, Report: SegmentPushRefused, Reason: "synthetic firewall", Refusal: RefusedOnTheWay, Cxt: "1.2.3"}
	at := time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC)
	entry, until, paused := PausedByRefusal([]SessionUploadLogEntry{refused}, at.Add(time.Minute), "1.2.3")
	if !paused || !until.Equal(at.Add(OnTheWayRetryAfter)) {
		t.Fatalf("paused: %v until %v", paused, until)
	}
	if _, _, paused := PausedByRefusal([]SessionUploadLogEntry{refused}, until, "1.2.3"); paused {
		t.Fatal("paused after the hour")
	}
	reason := PausedReason(SessionUploadKey{Provider: ProviderClaude, SessionID: "s1"}, entry, until)
	if !strings.Contains(reason, "did not reach the server") || strings.Contains(reason, "the server refused") {
		t.Fatalf("reason: %s", reason)
	}
	for _, now := range []time.Time{at.Add(time.Minute), until} {
		in := diagnosisHealthy()
		in.Now = now
		in.Server.Sessions = nil
		in.Kept[0].Log = append(in.Kept[0].Log, refused)
		absent := diagnosisFinding(t, DiagnoseSegments(in), "not-on-server")
		if !strings.Contains(absent.Why, "did not reach the server: synthetic firewall") || strings.Contains(absent.Why, "the same refusal") || strings.Contains(absent.Why, "once the cause is fixed") || absent.Fix != "cxt segments push claude session-1" {
			t.Fatalf("at %v: %+v", now, absent)
		}
	}
	in := diagnosisHealthy()
	in.Now = at.Add(time.Minute)
	in.Kept[0].Log = append(in.Kept[0].Log, refused)
	if held := diagnosisFinding(t, DiagnoseSegments(in), "upload-paused"); strings.Contains(held.What, "refused the last upload") || !strings.Contains(held.What, "did not reach it: synthetic firewall") {
		t.Fatalf("an earlier report: %+v", held)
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
