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

func TestAuditSinkOriginAndHint(t *testing.T) {
	for raw, want := range map[string][2]string{
		"https://HTTP-Inputs.Example.com:8088/services/collector/raw?token=secret": {"https://http-inputs.example.com:8088", "/serv…/…?…"},
		"https://collectors.sumologic.com/receiver/v1/http/ZaVnC4dhaV2ZPDLX":       {"https://collectors.sumologic.com", "/rece…/…"},
		"https://http-intake.logs.datadoghq.com:443/api/v2/logs?dd-api-key=k":      {"https://http-intake.logs.datadoghq.com", "/api/…?…"},
		"https://siem.example.test":                                   {"https://siem.example.test", "/"},
		"https://siem.example.test/aVeryLongTokenLikeSegmentOfTheURL": {"https://siem.example.test", "/aVer…"},
		"https://siem.example.test/v2":                                {"https://siem.example.test", "/v2"},
		"https://[2001:db8::1]:9443/in":                               {"https://[2001:db8::1]:9443", "/in"},
		// An internationalised host in its xn-- form is an ASCII host.
		"https://xn--sem-zfa.example.test/x": {"https://xn--sem-zfa.example.test", "/x"},
	} {
		origin, err := AuditSinkOrigin(raw)
		if err != nil || origin != want[0] || AuditSinkURLHint(raw) != want[1] {
			t.Errorf("%s: origin %q hint %q (%v), want %v", raw, origin, AuditSinkURLHint(raw), err, want)
		}
	}
	if _, err := AuditSinkOrigin("http://siem.example.test"); err == nil {
		t.Fatal("an http origin")
	}
	// A host that is not ASCII is refused, not folded: strings.ToLower folds
	// U+0130 to "i", which would compare as siem.example.test while the
	// connection goes to the look-alike's IDNA form.
	for _, raw := range []string{
		"https://s\u0130em.example.test/x", "https://s%C4%B0em.example.test/x", "https://sıem.example.test/x",
		"https://siem.example.test\u3002evil.test/x", "https://siem_example.test/x", "https://[fe80::1%25eth0]/x",
	} {
		if err := ValidateAuditSinkURL(raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
		if origin, err := AuditSinkOrigin(raw); err == nil {
			t.Errorf("%q has origin %q", raw, origin)
		}
	}
	at := time.Now()
	if (EnterpriseAuditSink{Failures: 50, SuspendedAt: &at}).State() != "suspended" {
		t.Fatal("a suspended sink's state")
	}
	if a, b := AuditSinkHeaderPurpose("ep", "as", "https://a.example"), AuditSinkHeaderPurpose("ep", "as", "https://b.example"); a == b {
		t.Fatal("the header's purpose ignores the origin")
	}
}
