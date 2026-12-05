package domain

import (
	"testing"
	"time"
)

func TestLoggedAfterReadsTheNewestLine(t *testing.T) {
	at := time.Date(2031, 1, 3, 9, 0, 0, 0, time.UTC)
	line := func(when time.Time) SessionUploadLogEntry {
		return SessionUploadLogEntry{At: when.Format(time.RFC3339Nano)}
	}
	for _, c := range []struct {
		name string
		log  []SessionUploadLogEntry
		want bool
	}{
		{"no line", nil, false},
		{"older lines", []SessionUploadLogEntry{line(at.Add(-time.Hour)), line(at.Add(-time.Second))}, false},
		{"a line at the time the run began reading", []SessionUploadLogEntry{line(at)}, false},
		{"a line written since", []SessionUploadLogEntry{line(at.Add(-time.Hour)), line(at.Add(time.Nanosecond))}, true},
		{"a line whose time cannot be read", []SessionUploadLogEntry{{At: "yesterday"}}, true},
	} {
		if got := LoggedAfter(c.log, at); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
