package domain

import (
	"strings"
	"testing"
	"time"
)

func TestAuditSinkValidation(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://http-inputs.example.splunkcloud.com:8088/services/collector/raw": true,
		"https://http-intake.logs.datadoghq.com/api/v2/logs?ddsource=cxthub":      true,
		"http://siem.example.test/intake":                                         false,
		"https://user:pass@siem.example.test/":                                    false,
		"https://siem.example.test/#fragment":                                     false,
		"https:///nohost":                                                         false,
		" https://siem.example.test/":                                             false,
		"https://siem.example.test/" + strings.Repeat("a", 2048):                  false,
		"": false,
	} {
		if (ValidateAuditSinkURL(raw) == nil) != ok {
			t.Errorf("url %q: want ok=%v", raw, ok)
		}
	}
	for _, c := range []struct {
		name, value string
		ok          bool
	}{
		{"", "", true},
		{"Authorization", "Splunk 0000-1111", true},
		{"DD-API-KEY", "abc", true},
		{"Authorization", "", false},
		{"", "value", false},
		{"Content-Type", "text/plain", false},
		{"host", "elsewhere", false},
		{"X-CXTHub-Signature", "forged", false},
		{"Bad Name", "v", false},
		{"Authorization", "a\r\nX-Injected: b", false},
		{"Authorization", " padded", false},
		{"Authorization", strings.Repeat("a", 4097), false},
	} {
		if (ValidateAuditSinkHeader(c.name, c.value) == nil) != c.ok {
			t.Errorf("header %q: %q: want ok=%v", c.name, c.value, c.ok)
		}
	}
}

func TestAuditSinkBackoff(t *testing.T) {
	for _, c := range []struct {
		failures   int
		retryAfter time.Duration
		want       time.Duration
	}{
		{1, 0, 30 * time.Second},
		{2, 0, time.Minute},
		{3, 0, 2 * time.Minute},
		{8, 0, 64 * time.Minute / 1},
		{50, 0, time.Hour},
		{1, 5 * time.Minute, 5 * time.Minute},
		{1, 48 * time.Hour, time.Hour},
	} {
		want := min(c.want, time.Hour)
		if got := AuditSinkBackoff(c.failures, c.retryAfter); got != want {
			t.Errorf("backoff(%d, %s) = %s, want %s", c.failures, c.retryAfter, got, want)
		}
	}
	for failures, state := range map[int]string{0: "ok", 1: "retrying", AuditSinkFailingAfter - 1: "retrying", AuditSinkFailingAfter: "failing"} {
		if got := (EnterpriseAuditSink{Failures: failures}).State(); got != state {
			t.Errorf("state after %d failures: %s, want %s", failures, got, state)
		}
	}
}
