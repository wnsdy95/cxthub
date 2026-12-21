package domain

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func collectorSHA(digit string) string { return strings.Repeat(digit, 40) }

func TestCollectorReportValidation(t *testing.T) {
	valid := CollectorReport{Machine: "laptop", Version: "1.2.3", RunError: "the session records could not be read",
		Pushes: []CollectorPush{{Branch: "main", SHA: collectorSHA("a"), At: 1_700_000_000}}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (CollectorReport{}).Validate(); err != nil {
		t.Fatalf("a report that names nothing: %v", err)
	}
	many := make([]CollectorPush, CollectorPushLimit+1)
	for index := range many {
		many[index] = valid.Pushes[0]
	}
	if err := (CollectorReport{Pushes: many[:CollectorPushLimit]}).Validate(); err != nil {
		t.Fatalf("as many pushes as a report may hold: %v", err)
	}
	for name, change := range map[string]func(*CollectorReport){
		"a machine label with a line break": func(r *CollectorReport) { r.Machine = "lap\ntop" },
		"a version that is too long":        func(r *CollectorReport) { r.Version = strings.Repeat("9", collectorVersionLimit+1) },
		"an error that is too long":         func(r *CollectorReport) { r.RunError = strings.Repeat("e", CollectorErrorLimit+1) },
		"an error with a line break":        func(r *CollectorReport) { r.RunError = "first\nsecond" },
		"too many pushes":                   func(r *CollectorReport) { r.Pushes = many },
		"a push without a branch":           func(r *CollectorReport) { r.Pushes[0].Branch = "" },
		"a push with a short commit number": func(r *CollectorReport) { r.Pushes[0].SHA = "abc123" },
		"a push without a time":             func(r *CollectorReport) { r.Pushes[0].At = 0 },
	} {
		report := valid
		report.Pushes = append([]CollectorPush{}, valid.Pushes...)
		change(&report)
		if err := report.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("%s was taken: %v", name, err)
		}
	}
}

func TestStoredCollectorAndClaimValidation(t *testing.T) {
	at := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	collector := ReportedCollector{Account: "member-a", Machine: "laptop", Version: "1.2.3", HeardAt: at}
	if err := collector.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*ReportedCollector){
		"no account":         func(c *ReportedCollector) { c.Account = "" },
		"no time":            func(c *ReportedCollector) { c.HeardAt = time.Time{} },
		"a bad machine":      func(c *ReportedCollector) { c.Machine = " laptop" },
		"an error too long":  func(c *ReportedCollector) { c.RunError = strings.Repeat("e", CollectorErrorLimit+1) },
		"a version too long": func(c *ReportedCollector) { c.Version = strings.Repeat("9", collectorVersionLimit+1) },
	} {
		changed := collector
		change(&changed)
		if err := changed.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("a collector with %s was taken: %v", name, err)
		}
	}
	claim := ClaimedPush{Branch: "main", SHA: collectorSHA("a"), Account: "member-a", Machine: "laptop", PushedAt: at, ClaimedAt: at}
	if err := claim.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*ClaimedPush){
		"no branch":       func(p *ClaimedPush) { p.Branch = "" },
		"a bad commit":    func(p *ClaimedPush) { p.SHA = "abc" },
		"no account":      func(p *ClaimedPush) { p.Account = "" },
		"a bad machine":   func(p *ClaimedPush) { p.Machine = "lap\ttop" },
		"no push time":    func(p *ClaimedPush) { p.PushedAt = time.Time{} },
		"no time claimed": func(p *ClaimedPush) { p.ClaimedAt = time.Time{} },
	} {
		changed := claim
		change(&changed)
		if err := changed.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("a claimed push with %s was taken: %v", name, err)
		}
	}
}

// What a report becomes when it is heard: the collector as it is now, and one
// claim for each push, clean only when the report says nothing went wrong.
func TestCollectorReportHeard(t *testing.T) {
	at := time.Date(2026, 11, 24, 10, 0, 0, 0, time.FixedZone("elsewhere", 9*3600))
	report := CollectorReport{Machine: "laptop", Version: "1.2.3", Pushes: []CollectorPush{
		{Branch: "main", SHA: collectorSHA("a"), At: 1_700_000_100}, {Branch: "topic", SHA: collectorSHA("b"), At: 1_700_000_000}}}
	collector, claims := report.Heard("member-a", at)
	if want := (ReportedCollector{Account: "member-a", Machine: "laptop", Version: "1.2.3", HeardAt: at.UTC()}); !reflect.DeepEqual(collector, want) {
		t.Fatalf("collector %#v, want %#v", collector, want)
	}
	want := []ClaimedPush{
		{Branch: "main", SHA: collectorSHA("a"), Account: "member-a", Machine: "laptop", PushedAt: time.Unix(1_700_000_100, 0).UTC(), ClaimedAt: at.UTC(), Clean: true},
		{Branch: "topic", SHA: collectorSHA("b"), Account: "member-a", Machine: "laptop", PushedAt: time.Unix(1_700_000_000, 0).UTC(), ClaimedAt: at.UTC(), Clean: true},
	}
	if !reflect.DeepEqual(claims, want) {
		t.Fatalf("claims\n got %#v\nwant %#v", claims, want)
	}
	report.RunError = "the server refused the upload"
	collector, claims = report.Heard("member-a", at)
	if collector.RunError != report.RunError || claims[0].Clean || claims[1].Clean {
		t.Fatalf("a report of a failed run: %#v %#v", collector, claims)
	}
	// The same commit pushed to the same branch three times is claimed once,
	// at the earliest time, wherever that time stands in the report.
	again := CollectorReport{Pushes: []CollectorPush{
		{Branch: "main", SHA: collectorSHA("a"), At: 1_700_000_200}, {Branch: "main", SHA: collectorSHA("a"), At: 1_700_000_050},
		{Branch: "topic", SHA: collectorSHA("a"), At: 1_700_000_300}, {Branch: "main", SHA: collectorSHA("a"), At: 1_700_000_100}}}
	_, claims = again.Heard("member-a", at)
	if len(claims) != 2 || claims[0].Branch != "main" || !claims[0].PushedAt.Equal(time.Unix(1_700_000_050, 0)) ||
		claims[1].Branch != "topic" || !claims[1].PushedAt.Equal(time.Unix(1_700_000_300, 0)) {
		t.Fatalf("a commit pushed to a branch more than once: %#v", claims)
	}
	if _, none := (CollectorReport{}).Heard("member-a", at); none == nil || len(none) != 0 {
		t.Fatalf("a report without pushes: %#v", none)
	}
}

// A push that is claimed again keeps who claimed it first and becomes clean
// once; it never stops being clean.
func TestMergeClaimedPush(t *testing.T) {
	at := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	first := ClaimedPush{Branch: "main", SHA: collectorSHA("a"), Account: "member-a", Machine: "laptop", PushedAt: at, ClaimedAt: at.Add(time.Minute)}
	later := ClaimedPush{Branch: "main", SHA: collectorSHA("a"), Account: "member-b", Machine: "desk", PushedAt: at.Add(time.Hour), ClaimedAt: at.Add(2 * time.Hour), Clean: true}
	merged := MergeClaimedPush(first, later)
	want := first
	want.Clean = true
	if merged != want {
		t.Fatalf("a failed claim, then a clean one: %#v", merged)
	}
	later.Clean = false
	if again := MergeClaimedPush(merged, later); again != want {
		t.Fatalf("a clean claim, then a failed one: %#v", again)
	}
	if still := MergeClaimedPush(first, later); still != first {
		t.Fatalf("two failed claims: %#v", still)
	}
}

func TestPushOrigins(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	hour := func(hours int) time.Time { return now.Add(time.Duration(hours) * time.Hour) }
	index := func(value int) *int { return &value }
	moment := func(at time.Time) *time.Time { return &at }
	collectors := []ReportedCollector{
		{Account: "member-a", Machine: "laptop", HeardAt: hour(-1)},
		{Account: "member-a", Machine: "desk", HeardAt: hour(-30), RunError: "the session records could not be read"},
		// Heard from more than a week before every push: never waited for.
		{Account: "member-b", HeardAt: hour(-31 - 7*24 - 1)},
	}
	seen := []RemoteBranchPush{
		// Claimed below: the server's sighting adds nothing.
		{Branch: "main", SHA: collectorSHA("a"), SeenAt: hour(-40)},
		// After every collector that is still waited for was heard from.
		{Branch: "main", SHA: collectorSHA("c"), SeenAt: hour(-31)},
		// The desk has said nothing since; the laptop has.
		{Branch: "topic", SHA: collectorSHA("d"), SeenAt: hour(-2)},
		// Exactly when the laptop was heard from: not after it.
		{Branch: "topic", SHA: collectorSHA("e"), SeenAt: hour(-1)},
		// Seen twice: said once.
		{Branch: "topic", SHA: collectorSHA("d"), SeenAt: hour(-3)},
	}
	claims := []ClaimedPush{
		{Branch: "main", SHA: collectorSHA("a"), Account: "member-a", Machine: "laptop", PushedAt: hour(-41), ClaimedAt: hour(-40), Clean: true},
		{Branch: "main", SHA: collectorSHA("b"), Account: "member-a", Machine: "desk", PushedAt: hour(-35), ClaimedAt: hour(-30)},
		// Claimed by a collector that is no longer stored.
		{Branch: "old", SHA: collectorSHA("f"), Account: "member-c", Machine: "gone", PushedAt: hour(-50), ClaimedAt: hour(-50), Clean: true},
	}
	want := []PushOrigin{
		{Branch: "topic", SHA: collectorSHA("e"), At: hour(-1), State: PushOriginNotKnown, Waiting: []int{0, 1}, WaitUntil: moment(hour(-1 + 72))},
		{Branch: "topic", SHA: collectorSHA("d"), At: hour(-2), State: PushOriginNotKnown, Waiting: []int{1}, WaitUntil: moment(hour(-2 + 72))},
		{Branch: "main", SHA: collectorSHA("c"), At: hour(-31), State: PushWithoutCollector},
		{Branch: "main", SHA: collectorSHA("b"), At: hour(-35), State: PushByFailingCollector, Collector: index(1), ClaimedAt: moment(hour(-30))},
		{Branch: "main", SHA: collectorSHA("a"), At: hour(-41), State: PushByCollector, Collector: index(0), ClaimedAt: moment(hour(-40))},
		{Branch: "old", SHA: collectorSHA("f"), At: hour(-50), State: PushByCollector, ClaimedAt: moment(hour(-50))},
	}
	if got := PushOrigins(seen, claims, collectors, DefaultPushOriginWaitDays, now); !reflect.DeepEqual(got, want) {
		t.Fatalf("origins\n got %#v\nwant %#v", got, want)
	}
	// Without any collector every push the server saw is one without cxt.
	if got := PushOrigins(seen[2:3], nil, nil, DefaultPushOriginWaitDays, now); len(got) != 1 || got[0].State != PushWithoutCollector || got[0].Waiting != nil || got[0].Silent != nil {
		t.Fatalf("no collector at all: %#v", got)
	}
	// The newest are said, and no more than the limit.
	many := make([]RemoteBranchPush, PushOriginLimit+10)
	for position := range many {
		many[position] = RemoteBranchPush{Branch: "main", SHA: fmt.Sprintf("%040x", position), SeenAt: now.Add(time.Duration(position) * time.Second)}
	}
	got := PushOrigins(many, nil, nil, DefaultPushOriginWaitDays, now)
	if len(got) != PushOriginLimit || !got[0].At.Equal(many[len(many)-1].SeenAt) || !got[PushOriginLimit-1].At.Equal(many[10].SeenAt) {
		t.Fatalf("%d origins of %d pushes, first %v, last %v", len(got), len(many), got[0].At, got[len(got)-1].At)
	}
	if none := PushOrigins(nil, nil, nil, DefaultPushOriginWaitDays, now); none == nil || len(none) != 0 {
		t.Fatalf("no pushes: %#v", none)
	}
}

// Which collectors a push nobody claimed waits for, and for how long: those
// heard from in the week before it and not since, for the repository's wait
// period, unless someone stopped waiting for them.
func TestPushOriginWaiting(t *testing.T) {
	pushed := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	push := []RemoteBranchPush{{Branch: "main", SHA: collectorSHA("a"), SeenAt: pushed}}
	origin := func(collectors []ReportedCollector, days int, now time.Time) PushOrigin {
		t.Helper()
		got := PushOrigins(push, nil, collectors, days, now)
		if len(got) != 1 {
			t.Fatalf("%d origins of one push", len(got))
		}
		return got[0]
	}
	// The week before the push: a collector heard exactly 7 days before is
	// waited for; one heard a minute earlier is not; one heard after the
	// push is not either, since it would have claimed the push.
	collectors := []ReportedCollector{
		{Account: "member-a", Machine: "laptop", HeardAt: pushed.Add(-7 * day)},
		{Account: "member-a", Machine: "old-laptop", HeardAt: pushed.Add(-7*day - time.Minute)},
		{Account: "member-b", Machine: "desk", HeardAt: pushed.Add(time.Second)},
	}
	got := origin(collectors, 3, pushed.Add(time.Hour))
	if until := pushed.Add(3 * day); got.State != PushOriginNotKnown || !reflect.DeepEqual(got.Waiting, []int{0}) ||
		got.WaitUntil == nil || !got.WaitUntil.Equal(until) || got.Silent != nil {
		t.Fatalf("within the wait: %#v", got)
	}
	// N = 3: still waiting a second before three days have passed, and not
	// at three days. The collector that stayed silent is named.
	if got := origin(collectors, 3, pushed.Add(3*day-time.Second)); got.State != PushOriginNotKnown {
		t.Fatalf("a second before the wait ends: %#v", got)
	}
	got = origin(collectors, 3, pushed.Add(3*day))
	if got.State != PushWithoutCollector || got.Waiting != nil || got.WaitUntil != nil || !reflect.DeepEqual(got.Silent, []int{0}) {
		t.Fatalf("when the wait ends: %#v", got)
	}
	// N = 0 does not wait at all, and still names the silent collector.
	if got := origin(collectors, 0, pushed); got.State != PushWithoutCollector || !reflect.DeepEqual(got.Silent, []int{0}) {
		t.Fatalf("a repository that does not wait: %#v", got)
	}
	// N = 30 waits a month.
	if got := origin(collectors, 30, pushed.Add(29*day)); got.State != PushOriginNotKnown || !got.WaitUntil.Equal(pushed.Add(30*day)) {
		t.Fatalf("a month's wait after 29 days: %#v", got)
	}
	if got := origin(collectors, 30, pushed.Add(30*day)); got.State != PushWithoutCollector {
		t.Fatalf("a month's wait after 30 days: %#v", got)
	}
	// Someone stopped waiting for the laptop: the push waits for the others
	// only, and with none left it is without a session at once, naming the
	// laptop as silent.
	stopped := pushed.Add(time.Hour)
	waiting := append([]ReportedCollector{}, collectors...)
	waiting = append(waiting, ReportedCollector{Account: "member-c", Machine: "tower", HeardAt: pushed.Add(-day)})
	waiting[0].StoppedAt, waiting[0].StoppedBy = &stopped, "member-a"
	if got := origin(waiting, 3, pushed.Add(2*time.Hour)); got.State != PushOriginNotKnown || !reflect.DeepEqual(got.Waiting, []int{3}) {
		t.Fatalf("one collector stopped, another still waited for: %#v", got)
	}
	if got := origin(waiting[:3], 3, pushed.Add(2*time.Hour)); got.State != PushWithoutCollector || !reflect.DeepEqual(got.Silent, []int{0}) {
		t.Fatalf("the only collector stopped: %#v", got)
	}
	// The laptop reports again after the stop: the report clears the stop,
	// and it was heard after the push, so the push no longer waits for it.
	waiting[0].StoppedAt, waiting[0].StoppedBy, waiting[0].HeardAt = nil, "", pushed.Add(3*time.Hour)
	if got := origin(waiting[:3], 3, pushed.Add(4*time.Hour)); got.State != PushWithoutCollector || got.Silent != nil {
		t.Fatalf("the stopped collector reported again: %#v", got)
	}
	// A later push waits for it again.
	later := []RemoteBranchPush{{Branch: "main", SHA: collectorSHA("b"), SeenAt: pushed.Add(5 * time.Hour)}}
	if got := PushOrigins(later, nil, waiting[:3], 3, pushed.Add(6*time.Hour)); got[0].State != PushOriginNotKnown || !reflect.DeepEqual(got[0].Waiting, []int{0, 2}) {
		t.Fatalf("a push after the stopped collector reported again: %#v", got)
	}
	// Short-lived collectors, one per cloud session, follow the same rule:
	// each is its own collector, waited for only if heard from in the week
	// before the push, and for no longer than the wait period.
	first := CollectorReport{Machine: "vm", Cloud: &CollectorCloudSession{Provider: CloudProviderClaude, ID: "cse_01First"}, ShortLived: true}
	second := CollectorReport{Machine: "vm", Cloud: &CollectorCloudSession{Provider: CloudProviderClaude, ID: "cse_02Second"}, ShortLived: true}
	cloudA, _ := first.Heard("member-a", pushed.Add(-2*day))
	cloudB, _ := second.Heard("member-a", pushed.Add(-8*day))
	keyed := ComputerNames{Settings: map[string]ComputerNameSetting{"member-a": {Key: []byte("key-of-member-a-")}}}
	if cloudA.Machine == cloudB.Machine || cloudA.ID(keyed) == cloudB.ID(keyed) || !cloudA.ShortLived {
		t.Fatalf("two cloud sessions of one account share a collector: %#v %#v", cloudA, cloudB)
	}
	cloud := []ReportedCollector{cloudA, cloudB}
	if got := origin(cloud, 3, pushed.Add(day)); got.State != PushOriginNotKnown || !reflect.DeepEqual(got.Waiting, []int{0}) {
		t.Fatalf("cloud collectors within the wait: %#v", got)
	}
	if got := origin(cloud, 3, pushed.Add(3*day)); got.State != PushWithoutCollector || !reflect.DeepEqual(got.Silent, []int{0}) {
		t.Fatalf("cloud collectors after the wait: %#v", got)
	}
}

// A collector in a cloud session is stored under its session, not under the
// machine's name every cloud session shares; a report names a cloud session
// only as the server knows it.
func TestCloudCollectorReport(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	report := CollectorReport{Machine: "vm", Version: "0.4.0", ShortLived: true,
		Cloud:  &CollectorCloudSession{Provider: CloudProviderClaude, ID: "cse_01Rbfxv7Synthetic", Transcript: "3145f26e-0000-4000-8000-000000000000"},
		Pushes: []CollectorPush{{Branch: "main", SHA: collectorSHA("a"), At: at.Unix()}}}
	if err := report.Validate(); err != nil {
		t.Fatal(err)
	}
	collector, claims := report.Heard("member-a", at)
	if collector.Machine != "cloud-session:claude:cse_01Rbfxv7Synthetic" || claims[0].Machine != collector.Machine || !collector.ShortLived {
		t.Fatalf("a cloud collector: %#v %#v", collector, claims)
	}
	if err := collector.Validate(); err != nil {
		t.Fatalf("the stored cloud collector: %v", err)
	}
	if short := collector.Cloud.Short(); short != "01Rbfxv7" {
		t.Fatalf("short identifier %q", short)
	}
	for name, change := range map[string]func(*CollectorReport){
		"another provider":           func(r *CollectorReport) { r.Cloud.Provider = "codex" },
		"an identifier without cse_": func(r *CollectorReport) { r.Cloud.ID = "session_01Rbfxv7" },
		"an identifier with a slash": func(r *CollectorReport) { r.Cloud.ID = "cse_01/x" },
		"a transcript with a space":  func(r *CollectorReport) { r.Cloud.Transcript = "a b" },
		"a machine named like a key": func(r *CollectorReport) { r.Cloud = nil; r.Machine = "cloud-session:claude:cse_01" },
	} {
		changed := report
		cloud := *report.Cloud
		changed.Cloud = &cloud
		change(&changed)
		if err := changed.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("a report with %s was taken: %v", name, err)
		}
	}
	// A stored cloud collector whose machine is not its session's key, or a
	// stop without who stopped, is refused.
	broken := collector
	broken.Machine = "vm"
	if broken.Validate() == nil {
		t.Fatal("a cloud collector stored under its machine's name")
	}
	stoppedAt := at
	broken = collector
	broken.StoppedAt = &stoppedAt
	if broken.Validate() == nil {
		t.Fatal("a stop without who stopped")
	}
	broken.StoppedBy = "member-b"
	if err := broken.Validate(); err != nil {
		t.Fatalf("a stop: %v", err)
	}
	// An older CLI sends no session: its collector is its machine.
	old, _ := CollectorReport{Machine: "laptop"}.Heard("member-a", at)
	if old.Machine != "laptop" || old.Cloud != nil || old.ShortLived {
		t.Fatalf("a report without a session: %#v", old)
	}
	keyed := ComputerNames{Settings: map[string]ComputerNameSetting{"member-a": {Key: []byte("key-of-member-a-")}}}
	if !ValidCollectorID(old.ID(keyed)) || ValidCollectorID("not-an-id") || old.ID(keyed) == collector.ID(keyed) {
		t.Fatalf("collector IDs %q %q", old.ID(keyed), collector.ID(keyed))
	}
	// The ID is keyed with the account's key: without it there is none, and
	// with another key it is another one, so it cannot be computed from the
	// account and a guessed computer name.
	if (ComputerNames{}).CollectorID("member-a", "laptop") != "" {
		t.Fatal("an ID without the account's key")
	}
	other := ComputerNames{Settings: map[string]ComputerNameSetting{"member-a": {Key: []byte("another-key-....")}}}
	if old.ID(other) == old.ID(keyed) {
		t.Fatal("the ID does not depend on the key")
	}
	if !ValidCollectorName("") || !ValidCollectorName("Build box") || ValidCollectorName(" padded") ||
		ValidCollectorName("two\nlines") || ValidCollectorName(strings.Repeat("n", CollectorNameLimit+1)) {
		t.Fatal("collector names")
	}
}

// Who is told what of a collector: its owner everything, another member not
// what went wrong, and a reader who is not signed in only when it was heard
// from and whether it fails.
func TestPushCollectors(t *testing.T) {
	at := time.Date(2026, 11, 24, 10, 0, 0, 0, time.FixedZone("elsewhere", 9*3600))
	stored := []ReportedCollector{
		{Account: "member-a", Machine: "laptop", Version: "1.2.3", RunError: "the upload was refused", HeardAt: at},
		{Account: "member-b", Machine: "desk", Version: "1.2.2", HeardAt: at.Add(time.Hour)},
	}
	cloud, _ := CollectorReport{Machine: "vm", Cloud: &CollectorCloudSession{Provider: CloudProviderClaude, ID: "cse_0123456789"}}.Heard("member-b", at)
	stopped := at.Add(2 * time.Hour)
	cloud.StoppedAt, cloud.StoppedBy = &stopped, "member-a"
	stored = append(stored, cloud)
	handles := map[string]string{"member-a": "alice"}
	shown := map[string]string{"member-a": "Alice"}
	settings := map[string]ComputerNameSetting{"member-a": {Key: []byte("key-of-member-a-")}, "member-b": {Key: []byte("key-of-member-b-")}}
	computers := func(reader string) ComputerNames { return ComputerNames{Reader: reader, Settings: settings} }
	id := func(collector ReportedCollector) string { return collector.ID(computers("")) }
	given := map[string]string{id(stored[1]): "Build box"}
	desk := HiddenComputer(settings["member-b"].Key, "desk", 0)
	want := []PushCollector{
		{ID: id(stored[0]), By: "alice", ByName: "Alice", Machine: "laptop", Version: "1.2.3", HeardAt: at.UTC(), Failing: true, RunError: "the upload was refused", Own: true},
		// Another account's computer is hidden while it does not show its
		// computers' names; the name its member gave it is shown.
		{ID: id(stored[1]), Name: "Build box", Machine: desk, Version: "1.2.2", HeardAt: at.Add(time.Hour).UTC()},
		// A cloud collector is shown by its session's short identifier, never
		// by the key it is stored under.
		{ID: id(cloud), Cloud: "01234567", HeardAt: at.UTC(), ShortLived: true, Stopped: true},
	}
	if !IsHiddenComputer(desk) {
		t.Fatalf("hidden computer %q", desk)
	}
	if got := PushCollectors(stored, computers("member-a"), handles, shown, given); !reflect.DeepEqual(got, want) {
		t.Fatalf("to its owner\n got %#v\nwant %#v", got, want)
	}
	want[0].RunError, want[0].Own = "", false
	want[0].Machine = HiddenComputer(settings["member-a"].Key, "laptop", 0)
	if got := PushCollectors(stored, computers("member-c"), handles, shown, given); !reflect.DeepEqual(got, want) {
		t.Fatalf("to another member\n got %#v\nwant %#v", got, want)
	}
	// member-b shows its computers' names: every reader who is told the
	// collectors is told it.
	settings["member-b"] = ComputerNameSetting{Shown: true, Key: settings["member-b"].Key}
	want[1].Machine = "desk"
	if got := PushCollectors(stored, computers("member-c"), handles, shown, given); !reflect.DeepEqual(got, want) {
		t.Fatalf("to another member, the names shown\n got %#v\nwant %#v", got, want)
	}
	want = []PushCollector{{HeardAt: at.UTC(), Failing: true}, {HeardAt: at.Add(time.Hour).UTC()}, {HeardAt: at.UTC(), ShortLived: true, Stopped: true}}
	if got := PushCollectors(stored, computers(""), handles, shown, given); !reflect.DeepEqual(got, want) {
		t.Fatalf("to a reader who is not signed in\n got %#v\nwant %#v", got, want)
	}
	// An account the server does not know: no ID and no computer.
	unknown := PushCollectors([]ReportedCollector{{Account: "member-x", Machine: "laptop", HeardAt: at}}, computers("member-c"), handles, shown, given)
	if unknown[0].ID != "" || unknown[0].Machine != "" {
		t.Fatalf("a collector of an unknown account: %#v", unknown[0])
	}
	if none := PushCollectors(nil, computers("member-a"), handles, shown, given); none == nil || len(none) != 0 {
		t.Fatalf("no collectors: %#v", none)
	}
}

// A reader is told of the collectors the pushes name and of its own, and the
// positions in the pushes follow; a short-lived collector long quiet is
// forgotten.
func TestNamedCollectors(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	collectors := []ReportedCollector{
		{Account: "member-a", Machine: "claimer", HeardAt: now},
		{Account: "member-b", Machine: "unnamed", HeardAt: now},
		{Account: "member-b", Machine: "waited", HeardAt: now},
		{Account: "member-c", Machine: "silent", HeardAt: now},
		{Account: "reader", Machine: "own", HeardAt: now.Add(-40 * 24 * time.Hour)},
		{Account: "reader", Machine: "own-cloud", ShortLived: true, HeardAt: now.Add(-31 * 24 * time.Hour)},
	}
	claimer := 0
	origins := []PushOrigin{
		{SHA: collectorSHA("a"), State: PushByCollector, Collector: &claimer},
		{SHA: collectorSHA("b"), State: PushOriginNotKnown, Waiting: []int{2}},
		{SHA: collectorSHA("c"), State: PushWithoutCollector, Silent: []int{3}},
		{SHA: collectorSHA("d"), State: PushWithoutCollector},
	}
	kept, told := NamedCollectors(origins, collectors, "reader", now)
	var machines []string
	for _, collector := range kept {
		machines = append(machines, collector.Machine)
	}
	if !reflect.DeepEqual(machines, []string{"claimer", "waited", "silent", "own"}) {
		t.Fatalf("kept %v", machines)
	}
	if *told[0].Collector != 0 || !reflect.DeepEqual(told[1].Waiting, []int{1}) || !reflect.DeepEqual(told[2].Silent, []int{2}) || told[3].Waiting != nil || told[3].Silent != nil {
		t.Fatalf("positions %#v", told)
	}
	// The input is left as it was.
	if !reflect.DeepEqual(origins[1].Waiting, []int{2}) {
		t.Fatal("the origins given were changed")
	}
	if kept, _ := NamedCollectors(origins, collectors, "", now); len(kept) != 3 {
		t.Fatalf("a reader who is not signed in has no collectors of its own: %d", len(kept))
	}
	if !collectors[5].Forgotten(now) || collectors[4].Forgotten(now) || (ReportedCollector{ShortLived: true, HeardAt: now.Add(-29 * 24 * time.Hour)}).Forgotten(now) {
		t.Fatal("forgotten collectors")
	}
}
