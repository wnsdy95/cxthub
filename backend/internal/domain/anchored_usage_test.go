package domain

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var usageTestHash = HashContent([]byte("report"))

func usageTestSlot(at time.Time, first, last int, output int64) AnchoredUsageSlot {
	return AnchoredUsageSlot{At: at, FirstOrdinal: first, LastOrdinal: last, Output: output, Input: 1, CacheWrite: 2, CacheRead: 3, Messages: 1}
}

func TestAnchoredSessionUsageValidation(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	valid := AnchoredSessionUsage{RuleVersion: AnchoredUsageRuleVersion, BodyHash: usageTestHash, Slots: []AnchoredUsageSlot{
		usageTestSlot(at, 0, 1, 10), usageTestSlot(at, 2, 2, 5), usageTestSlot(at.Add(15*time.Minute), 2, 4, 1),
	}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid usage: %v", err)
	}
	// No slots at all says the session used none.
	if err := (AnchoredSessionUsage{RuleVersion: 1, BodyHash: usageTestHash}).Validate(); err != nil {
		t.Fatalf("usage without slots: %v", err)
	}
	// The same instant written with another offset is the same slot.
	seoul := valid
	seoul.Slots = []AnchoredUsageSlot{usageTestSlot(at.In(time.FixedZone("KST", 9*3600)), 0, 0, 1)}
	if err := seoul.Validate(); err != nil {
		t.Fatalf("an aligned slot written in another offset: %v", err)
	}
	many := make([]AnchoredUsageSlot, anchoredUsageSlotLimit+1)
	for index := range many {
		many[index] = usageTestSlot(at.Add(time.Duration(index)*15*time.Minute), 0, 0, 1)
	}
	for name, change := range map[string]func(*AnchoredSessionUsage){
		"another rule version":            func(u *AnchoredSessionUsage) { u.RuleVersion = 2 },
		"no body hash":                    func(u *AnchoredSessionUsage) { u.BodyHash = "" },
		"a body hash that is not one":     func(u *AnchoredSessionUsage) { u.BodyHash = "sha256:xyz" },
		"too many slots":                  func(u *AnchoredSessionUsage) { u.Slots = many },
		"a slot off the 15-minute grid":   func(u *AnchoredSessionUsage) { u.Slots[0].At = at.Add(time.Minute) },
		"a slot with a fraction":          func(u *AnchoredSessionUsage) { u.Slots[0].At = at.Add(time.Millisecond) },
		"a slot without a time":           func(u *AnchoredSessionUsage) { u.Slots[0].At = time.Time{} },
		"a negative first ordinal":        func(u *AnchoredSessionUsage) { u.Slots[0].FirstOrdinal = -1 },
		"a last ordinal before the first": func(u *AnchoredSessionUsage) { u.Slots[0].FirstOrdinal, u.Slots[0].LastOrdinal = 1, 0 },
		"a negative token count":          func(u *AnchoredSessionUsage) { u.Slots[0].CacheRead = -1 },
		"a token count over the bound":    func(u *AnchoredSessionUsage) { u.Slots[0].Output = anchoredUsageTokenLimit + 1 },
		"a message count over the bound":  func(u *AnchoredSessionUsage) { u.Slots[0].Messages = anchoredUsageMessageLimit + 1 },
		"a negative message count":        func(u *AnchoredSessionUsage) { u.Slots[0].Messages = -1 },
		"slots out of time order": func(u *AnchoredSessionUsage) {
			u.Slots[0], u.Slots[2] = u.Slots[2], u.Slots[0]
		},
		"slots of one time out of ordinal order": func(u *AnchoredSessionUsage) {
			u.Slots[0], u.Slots[1] = u.Slots[1], u.Slots[0]
		},
		"overlapping ranges in one slot": func(u *AnchoredSessionUsage) { u.Slots[1].FirstOrdinal = 1 },
		"the same range twice":           func(u *AnchoredSessionUsage) { u.Slots[1] = u.Slots[0] },
	} {
		usage := valid
		usage.Slots = append([]AnchoredUsageSlot{}, valid.Slots...)
		change(&usage)
		if err := usage.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("%s was accepted: %v", name, err)
		}
	}
	// Ranges of different slots may overlap: a record's messages are split
	// over the slots of their times.
	across := valid
	across.Slots = []AnchoredUsageSlot{usageTestSlot(at, 0, 3, 1), usageTestSlot(at.Add(15*time.Minute), 0, 3, 1)}
	if err := across.Validate(); err != nil {
		t.Fatalf("ranges of two slots overlapping: %v", err)
	}
}

func TestAnchoredSessionUsageForReport(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	started, ended := now.Add(-3*time.Hour+7*time.Minute), now.Add(-time.Hour-2*time.Minute)
	session := AnchoredSession{BodyHash: usageTestHash, Body: AnchoredSessionBody{Records: 3, StartedAt: &started, EndedAt: &ended}}
	slot := func(minutes, first, last int) AnchoredUsageSlot {
		return usageTestSlot(now.Add(time.Duration(minutes)*time.Minute), first, last, int64(minutes+1000))
	}
	usage := AnchoredSessionUsage{RuleVersion: 1, BodyHash: usageTestHash, Slots: []AnchoredUsageSlot{
		slot(-195, 0, 0), // before the session started, by more than a slot: dropped
		slot(-180, 0, 0), // the slot the first record falls in
		slot(-120, 0, 2), // ordinals are 0-based: 2 is the third and last record
		slot(-60, 2, 2),  // the slot the last record falls in
		slot(-45, 2, 2),  // after the last time the report gives, by more than a slot: dropped
	}}
	slots, err := usage.ForReport(session, now)
	if err != nil {
		t.Fatal(err)
	}
	var kept []int64
	for _, stored := range slots {
		kept = append(kept, stored.Output-1000)
		if stored.At.Location() != time.UTC {
			t.Fatalf("a stored slot is not in UTC: %v", stored.At)
		}
	}
	if !reflect.DeepEqual(kept, []int64{-180, -120, -60}) {
		t.Fatalf("kept slots %v", kept)
	}
	// A record the report does not have is refused, not dropped.
	beyond := usage
	beyond.Slots = []AnchoredUsageSlot{slot(-120, 0, 3)}
	if _, err := beyond.ForReport(session, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("an ordinal beyond the report: %v", err)
	}
	empty := AnchoredSession{Body: AnchoredSessionBody{Records: 0}}
	if _, err := beyond.ForReport(empty, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("a slot of a report without records: %v", err)
	}
	// The last time of a segment or of the uncommitted part counts too.
	later := ended.Add(30 * time.Minute)
	session.Body.Uncommitted = &AnchoredUncommitted{AnchoredRange: AnchoredRange{EndedAt: &later}}
	if slots, err := usage.ForReport(session, now); err != nil || len(slots) != 4 {
		t.Fatalf("with a later end of the uncommitted part: %d %v", len(slots), err)
	}
	// Without times of its own, a report bounds its slots by 2020 and a day
	// after now.
	bare := AnchoredSession{Body: AnchoredSessionBody{Records: 1}}
	open := AnchoredSessionUsage{RuleVersion: 1, BodyHash: usageTestHash, Slots: []AnchoredUsageSlot{
		usageTestSlot(time.Date(2019, 12, 31, 23, 45, 0, 0, time.UTC), 0, 0, 1),
		usageTestSlot(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), 0, 0, 2),
		usageTestSlot(now.Add(24*time.Hour), 0, 0, 3),
		usageTestSlot(now.Add(24*time.Hour+15*time.Minute), 0, 0, 4),
	}}
	slots, err = open.ForReport(bare, now)
	if err != nil || len(slots) != 2 || slots[0].Output != 2 || slots[1].Output != 3 {
		t.Fatalf("slots of a report without times: %+v %v", slots, err)
	}
}

func TestAnchoredUsageOpenFollowsContentAccess(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	published := func(first, last int) AnchoredPublishedRange {
		return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: first, Events: last - first + 1, At: at,
			By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: strings.Repeat("a", 40)}}
	}
	// A slot inside one open range is open; one that also counts a record
	// after it is not.
	one := PublishedOrdinals([]AnchoredPublishedRange{published(0, 3)})
	if !AnchoredUsageOpen(one, 0, 3) || !AnchoredUsageOpen(one, 2, 2) || AnchoredUsageOpen(one, 3, 4) || AnchoredUsageOpen(one, 4, 4) {
		t.Fatal("open within one range")
	}
	// Two adjacent ranges merge: a slot across them is open.
	two := PublishedOrdinals([]AnchoredPublishedRange{published(4, 6), published(0, 3)})
	if !AnchoredUsageOpen(two, 2, 5) || AnchoredUsageOpen(two, 6, 7) {
		t.Fatal("open across two adjacent ranges")
	}
	// Ranges with a gap between them do not merge.
	gap := PublishedOrdinals([]AnchoredPublishedRange{published(0, 1), published(3, 4)})
	if AnchoredUsageOpen(gap, 1, 3) || !AnchoredUsageOpen(gap, 3, 4) {
		t.Fatal("open across a gap")
	}
	if AnchoredUsageOpen(nil, 0, 0) || AnchoredUsageOpen(PublishedOrdinals(nil), 0, 0) {
		t.Fatal("open without anything open")
	}

	// The uncommitted part opened up to its second turn: a slot of the
	// first turn is open, one that reaches into the second turn is not.
	pushed := at.Add(5 * time.Minute)
	first, second := at, at.Add(10*time.Minute)
	part := AnchoredUncommitted{AnchoredRange: AnchoredRange{First: "m1", Last: "m4", FirstOrdinal: 0, LastOrdinal: 3, FirstEvent: 0, Events: 4},
		Turns: []AnchoredTurnMark{{FirstOrdinal: 0, FirstEvent: 0, StartedAt: &first}, {FirstOrdinal: 2, FirstEvent: 2, StartedAt: &second}}}
	opened, ok := part.openUntil(pushed)
	if !ok {
		t.Fatal("the first turn did not open")
	}
	spans := PublishedOrdinals([]AnchoredPublishedRange{opened})
	if !AnchoredUsageOpen(spans, 0, 1) || AnchoredUsageOpen(spans, 1, 2) || AnchoredUsageOpen(spans, 2, 3) {
		t.Fatalf("slots of a partly opened uncommitted part: %v", spans)
	}

	// The same records later cut into a segment whose commit is not on the
	// remote: the segment is open only in part, so OpenView hides it, but
	// content access opens the events of its open part, and the slots of
	// that part count.
	session := AnchoredSession{Provider: ProviderClaude, SessionID: "s", Uploader: "u", Body: AnchoredSessionBody{RuleVersion: 1, Scope: AnchoredScopeFolder, Records: 4,
		Content: &AnchoredContent{Events: 4},
		Segments: []AnchoredSegment{{AnchoredRange: AnchoredRange{First: "m1", Last: "m4", FirstOrdinal: 0, LastOrdinal: 3, FirstEvent: 0, Events: 4},
			Commits: []AnchoredCommit{{SHA: strings.Repeat("b", 40), Rule: AnchoredLinkPrintedNumber}}}}}}
	opened.At, opened.By = at, AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush, Branch: "main"}
	ranges := []AnchoredPublishedRange{opened}
	if _, shown := session.OpenView(ranges); shown {
		t.Fatal("OpenView showed a segment open only in part")
	}
	if events := PublishedEvents(ranges); !reflect.DeepEqual(events, [][2]int{{0, 2}}) {
		t.Fatalf("content access opens %v", events)
	}
	if !AnchoredUsageOpen(PublishedOrdinals(ranges), 0, 1) || AnchoredUsageOpen(PublishedOrdinals(ranges), 2, 3) {
		t.Fatal("slots of a segment open in part")
	}
}

func TestSumTokenUsageCountsASessionOnceAcrossRepositories(t *testing.T) {
	a, b := HashContent([]byte("a")), HashContent([]byte("b"))
	t0, t1 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), time.Date(2026, 11, 30, 12, 15, 0, 0, time.UTC)
	row := func(repo ContentHash, session string, at time.Time, tokens int64) TokenUsageRow {
		return TokenUsageRow{Repo: repo, Provider: ProviderClaude, SessionID: session, At: at, Tokens: tokens}
	}
	slots := SumTokenUsage([]TokenUsageRow{
		row(a, "s1", t1, 7),
		// One session, two rows in one slot of a repository: they add up.
		row(a, "s1", t0, 100), row(a, "s1", t0, 50),
		// The same session in another repository, counted with every
		// record there: the larger sum of the slot counts, once.
		row(b, "s1", t0, 120),
		// Another session adds.
		row(b, "s2", t0, 3),
		// The same identifier of another tool is another session.
		{Repo: a, Provider: ProviderCodex, SessionID: "s1", At: t0, Tokens: 1},
		// A slot that adds up to nothing is left out.
		row(a, "s3", t1.Add(time.Hour), 0),
	})
	want := []TokenUsageSlot{{At: t0, Tokens: 150 + 3 + 1}, {At: t1, Tokens: 7}}
	if !reflect.DeepEqual(slots, want) {
		t.Fatalf("slots %+v, want %+v", slots, want)
	}
	if got := SumTokenUsage(nil); got == nil || len(got) != 0 {
		t.Fatalf("no rows: %#v", got)
	}
}
