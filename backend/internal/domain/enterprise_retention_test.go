package domain

import (
	"testing"
	"time"
)

// A period that deletes more than the one that applies waits the grace,
// with the one that applies still applying; a longer one, or the same,
// takes effect at once; saving within the grace a period that deletes no
// more than the waiting one keeps its first deletion.
func TestNextEnterpriseRetentionGrace(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	first, more := NextEnterpriseRetention(EnterpriseRetention{}, "ep_x", "u_x", 365, now)
	if !more || first.Days != 365 || first.PreviousDays != 0 || !first.EffectiveAt.Equal(now.Add(RetentionGrace)) || first.DaysAt(now) != 0 || first.DaysAt(now.Add(RetentionGrace)) != 365 {
		t.Fatalf("a first period: %+v %v", first, more)
	}
	again, more := NextEnterpriseRetention(first, "ep_x", "u_x", 400, now.Add(time.Hour))
	if more || !again.EffectiveAt.Equal(first.EffectiveAt) || again.PreviousDays != 0 {
		t.Fatalf("a longer one within the grace: %+v %v", again, more)
	}
	inEffect := first
	inEffect.EffectiveAt = now.Add(-time.Hour)
	longer, more := NextEnterpriseRetention(inEffect, "ep_x", "u_x", 3650, now)
	if more || !longer.EffectiveAt.Equal(now) || longer.DaysAt(now) != 3650 {
		t.Fatalf("a longer period: %+v %v", longer, more)
	}
	shorter, more := NextEnterpriseRetention(inEffect, "ep_x", "u_x", 30, now)
	if !more || shorter.PreviousDays != 365 || shorter.DaysAt(now) != 365 || shorter.DaysAt(now.Add(RetentionGrace)) != 30 {
		t.Fatalf("a shorter period: %+v %v", shorter, more)
	}
	if got := RetentionCutoff(now, 30); !got.Equal(now.AddDate(0, 0, -30)) {
		t.Fatal("cutoff", got)
	}
	if ValidRetentionDays(29) || !ValidRetentionDays(30) || !ValidRetentionDays(3650) || ValidRetentionDays(3651) {
		t.Fatal("the bounds of a period")
	}
	if got := (RetentionRun{Days: 90, Sessions: 3, Reports: 1, Repositories: 2}).AuditTarget(); got != "days=90 sessions=3 replaced_reports=1 repositories=2 failed=0" {
		t.Fatal(got)
	}
}
