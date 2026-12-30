package domain

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func anchoredUploadReport() (SegmentReport, []RecordedCommit) {
	first, second, third := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	report := SegmentReport{
		Sessions: []SegmentedSession{
			{
				Provider: ProviderCodex, ID: "parent", Scope: SessionScopeFolder, StartedAt: "2031-01-02T03:04:05.000Z", EndedAt: "2031-01-02T03:09:05.000Z",
				Records: 7, Commands: 5, CopiedRecords: 2, CopiedFrom: []string{"older"},
				Segments: []SessionSegment{
					{SegmentRange: SegmentRange{First: "t1/i1", Last: "t1/i3", Records: 3, Commands: 2, StartedAt: "2031-01-02T03:04:05.000Z", EndedAt: "2031-01-02T03:05:05.000Z"},
						Commits: []SegmentCommitLink{{SHA: first, Rule: SegmentLinkPrintedNumber}, {SHA: second, Rule: SegmentLinkPrintedNumber}}},
					{SegmentRange: SegmentRange{First: "t2/i1", Last: "t2/i2", Records: 2, Commands: 2}, ClosesTurn: true,
						Commits: []SegmentCommitLink{{SHA: third, Rule: SegmentLinkFolderAndTime}}},
				},
				Uncommitted: &UncommittedPart{SegmentRange: SegmentRange{First: "t3/i1", Last: "t3/i2", Records: 2, Commands: 1}, Places: []SessionPlace{
					{Worktree: "/work/app", Branch: "main", Rule: SessionPlaceHeadLog},
					{Worktree: "/elsewhere/app", Branch: "main", Rule: SessionPlaceHeadLog},
					{Worktree: "/work/app/.worktrees/fix", Rule: SessionPlaceCurrentBranch},
					{Worktree: "/gone/old", Removed: true, Rule: SessionPlaceRemovedFolder},
				}},
			},
			{Provider: ProviderCodex, ID: "child", Sub: true, Parent: "parent", Scope: SessionScopeOriginURL, Records: 0, Segments: []SessionSegment{}},
			{Provider: ProviderClaude, ID: "orphan", Sub: true, Parent: "not-read", Scope: SessionScopeFolder, Records: 1,
				Segments: []SessionSegment{}, Uncommitted: &UncommittedPart{SegmentRange: SegmentRange{First: "m1", Last: "m1", Records: 1}, Unplaced: true}},
		},
		Spawns: []SessionSpawn{
			{Provider: ProviderCodex, Parent: "parent", Child: "child", ParentInScope: true, AtRecord: "t1/i2", AtOrdinal: segmentOrdinal(1), ParentSegment: 1, Rule: SpawnPointToolCall, CallID: "call-7"},
			{Provider: ProviderClaude, Parent: "not-read", Child: "orphan"},
		},
		AgentCalls: []SessionAgentCall{
			{Provider: ProviderCodex, Tool: "send_input", From: "parent", To: []string{"child"}, Status: "completed", At: "2031-01-02T03:04:30.000Z", Record: "t1/i2"},
			{Provider: ProviderCodex, Tool: "send_input", From: "another-repository", To: []string{"child"}},
		},
	}
	commits := []RecordedCommit{
		{SHA: first, CreatedSec: 1924916700, AuthoredSec: 1924916600, AuthorEmail: "dev@example.test", Subject: "feat: first"},
		{SHA: third, CreatedSec: 1924916800, AuthoredSec: 1924916800, AuthorEmail: "dev@example.test", Subject: "fix: third"},
	}
	return report, commits
}

func sameSubject(subject string) string { return subject }

func TestAnchoredUploadPlanCarriesTheReportWithoutAddingToIt(t *testing.T) {
	report, commits := anchoredUploadReport()
	plan := BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", UploadingPlace{})
	if len(plan.Uploads) != 3 || plan.CallsWithoutSender != 1 {
		t.Fatalf("uploads=%d calls without sender=%d", len(plan.Uploads), plan.CallsWithoutSender)
	}
	parent := plan.Uploads[0]
	if parent.Provider != ProviderCodex || parent.SessionID != "parent" {
		t.Fatalf("first upload: %s %s", parent.Provider, parent.SessionID)
	}
	body := parent.Body
	if body.RuleVersion != AnchoredSessionRuleVersion || body.Machine != "laptop" || body.Records != 7 || body.Commands != 5 || body.CopiedRecords != 2 ||
		!reflect.DeepEqual(body.CopiedFrom, []string{"older"}) || body.Spawn != nil || body.Sub || body.Scope != SessionScopeFolder {
		t.Fatalf("head: %+v", body)
	}
	// Ordinals are what the record counts imply: contiguous from zero.
	var ordinals [][2]int
	for _, segment := range body.Segments {
		ordinals = append(ordinals, [2]int{segment.FirstOrdinal, segment.LastOrdinal})
	}
	ordinals = append(ordinals, [2]int{body.Uncommitted.FirstOrdinal, body.Uncommitted.LastOrdinal})
	if !reflect.DeepEqual(ordinals, [][2]int{{0, 2}, {3, 4}, {5, 6}}) {
		t.Fatalf("ordinals: %v", ordinals)
	}
	// A commit carries what Git recorded for it; one Git no longer has carries its number alone.
	if got := body.Segments[0].Commits; len(got) != 2 || got[0].CreatedAt != "2030-12-31T03:05:00Z" || got[0].AuthoredAt != "2030-12-31T03:03:20Z" ||
		got[0].AuthorEmail != "dev@example.test" || got[0].Subject != "feat: first" || got[1] != (AnchoredCommit{SHA: strings.Repeat("b", 40), Rule: SegmentLinkPrintedNumber}) {
		t.Fatalf("commits: %+v", got)
	}
	if body.Segments[0].ClosesTurn || !body.Segments[1].ClosesTurn || body.Segments[1].Commits[0].Rule != SegmentLinkFolderAndTime {
		t.Fatalf("segments: %+v", body.Segments)
	}
	// Worktrees are names, and two folders with one name are one place.
	want := []AnchoredPlace{
		{Worktree: "app", Branch: "main", Rule: SessionPlaceHeadLog},
		{Worktree: "fix", Rule: SessionPlaceCurrentBranch},
		{Worktree: "old", Removed: true, Rule: SessionPlaceRemovedFolder},
	}
	if !reflect.DeepEqual(body.Uncommitted.Places, want) || body.Uncommitted.Unplaced {
		t.Fatalf("places: %+v", body.Uncommitted.Places)
	}
	if len(body.AgentCalls) != 1 || body.AgentCalls[0].Record != "t1/i2" || !reflect.DeepEqual(body.AgentCalls[0].To, []string{"child"}) {
		t.Fatalf("agent calls: %+v", body.AgentCalls)
	}

	child := plan.Uploads[1].Body
	if !child.Sub || child.Parent != "parent" || child.Spawn == nil || *child.Spawn != (AnchoredSpawn{AtRecord: "t1/i2", AtOrdinal: 1, Rule: SpawnPointToolCall, CallID: "call-7"}) ||
		child.Scope != SessionScopeOriginURL || child.Records != 0 || child.Uncommitted != nil || len(child.Segments) != 0 {
		t.Fatalf("child: %+v", child)
	}
	// A parent that was not read gives no spawn point; nothing is inferred.
	orphan := plan.Uploads[2].Body
	if orphan.Parent != "not-read" || orphan.Spawn != nil || !orphan.Uncommitted.Unplaced || len(orphan.Uncommitted.Places) != 0 {
		t.Fatalf("orphan: %+v", orphan)
	}
}

func TestAnchoredUploadBodyNeverCarriesAPath(t *testing.T) {
	report, commits := anchoredUploadReport()
	for _, upload := range BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", UploadingPlace{}).Uploads {
		raw, err := json.Marshal(upload.Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/work", "/elsewhere", "/gone", ".worktrees"} {
			if strings.Contains(string(raw), path) {
				t.Fatalf("%s uploads a path: %s", upload.SessionID, raw)
			}
		}
		// A list the server always expects is never sent as null.
		if !strings.Contains(string(raw), `"segments":[`) {
			t.Fatalf("%s: %s", upload.SessionID, raw)
		}
	}
}

func TestAnchoredUploadPlacesEveryTurnOfTheUncommittedPartInTheContent(t *testing.T) {
	report := SegmentReport{Sessions: []SegmentedSession{{Provider: ProviderClaude, ID: "turns", Scope: SessionScopeFolder, Records: 8,
		Segments: []SessionSegment{{SegmentRange: SegmentRange{First: "m1", Last: "m3", Records: 3}, Commits: []SegmentCommitLink{{SHA: strings.Repeat("a", 40), Rule: SegmentLinkPrintedNumber}}}},
		Uncommitted: &UncommittedPart{SegmentRange: SegmentRange{First: "m4", Last: "m8", Records: 5}, Unplaced: true, Turns: []TurnMark{
			{First: "m4", Ordinal: 3, StartedAt: "2031-01-02T03:04:30.000Z"}, {First: "m6", Ordinal: 5}, {First: "m8", Ordinal: 7, StartedAt: "2031-01-02T03:04:50.000Z"},
		}},
	}}}
	body := BuildAnchoredUploadPlan(report, nil, sameSubject, "laptop", UploadingPlace{}).Uploads[0].Body
	want := []AnchoredTurnMark{{FirstOrdinal: 3, StartedAt: "2031-01-02T03:04:30.000Z"}, {FirstOrdinal: 5}, {FirstOrdinal: 7, StartedAt: "2031-01-02T03:04:50.000Z"}}
	if !reflect.DeepEqual(body.Uncommitted.Turns, want) || body.Uncommitted.FirstOrdinal != 3 || body.Uncommitted.LastOrdinal != 7 {
		t.Fatalf("uncommitted part = %+v", body.Uncommitted)
	}
	// The conversation is kept in two documents, of six and of three events.
	parts := []AnchoredContentPart{
		{Doc: HashContent([]byte("synthetic content")), Identity: DocumentIdentityLegacy, Events: 6},
		{Doc: HashContent([]byte("synthetic content goes on")), Identity: DocumentIdentityLegacy, Events: 3},
	}
	// One range for the segment and one for each turn; a turn may hold no event.
	if !body.AttachContent(parts, []int{0, 4, 7, 7}, []int{4, 3, 0, 2}, nil) {
		t.Fatal("content with one range per turn was not attached")
	}
	if body.Segments[0].FirstEvent != 0 || body.Segments[0].Events != 4 || body.Uncommitted.FirstEvent != 4 || body.Uncommitted.Events != 5 ||
		body.Uncommitted.Turns[0].FirstEvent != 4 || body.Uncommitted.Turns[1].FirstEvent != 7 || body.Uncommitted.Turns[2].FirstEvent != 7 {
		t.Fatalf("placed content: %+v %+v", body.Segments[0].AnchoredRange, body.Uncommitted)
	}
	// The report names the documents in order, says how many events they
	// hold together, and does not share the list it was given.
	if !reflect.DeepEqual(body.Content, &AnchoredContent{Events: 9, Parts: parts}) || body.Content.Last() != parts[1].Doc || (AnchoredContent{}).Last() != "" {
		t.Fatalf("the content of the report: %+v", body.Content)
	}
	parts[0].Events = 100
	if body.Content.Parts[0].Events != 6 {
		t.Fatal("the report shares the list of documents with its caller")
	}
	parts[0].Events = 6
	// Content read in other ranges than the report has is not attached.
	for name, counts := range map[string][]int{"one range for the whole part": {4, 5}, "one range too many": {4, 3, 0, 1, 1}} {
		other := BuildAnchoredUploadPlan(report, nil, sameSubject, "laptop", UploadingPlace{}).Uploads[0].Body
		if other.AttachContent(parts, make([]int, len(counts)), counts, nil) {
			t.Errorf("%s was attached", name)
		}
	}
	// A conversation without a document is none.
	if other := BuildAnchoredUploadPlan(report, nil, sameSubject, "laptop", UploadingPlace{}).Uploads[0].Body; other.AttachContent(nil, []int{0, 4, 7, 7}, []int{4, 3, 0, 2}, nil) || other.Content != nil {
		t.Fatal("content without a document was attached")
	}
}

func TestAnchoredCommitSubjectIsCutAtACharacter(t *testing.T) {
	if got := AnchoredCommitSubject("Fix the parser"); got != "Fix the parser" {
		t.Fatalf("a short subject changed: %q", got)
	}
	exact := strings.Repeat("a", AnchoredCommitSubjectLimit)
	if got := AnchoredCommitSubject(exact); got != exact {
		t.Fatalf("a subject at the limit changed: %d bytes", len(got))
	}
	// The limit falls inside a two-byte character, which is left out whole.
	long := strings.Repeat("a", AnchoredCommitSubjectLimit-1) + "é and more"
	if got := AnchoredCommitSubject(long); got != strings.Repeat("a", AnchoredCommitSubjectLimit-1) || !utf8.ValidString(got) {
		t.Fatalf("a long subject was cut to %d bytes", len(got))
	}
}

// The spawning call goes up only with a point found at that call. A body
// without it is what a server from before the field takes, and the body it
// came from is left as it was.
// A subject is masked before it is cut, or half a secret could stay. Without
// anything that masks it, it is left out.
func TestAnchoredCommitSubjectIsMaskedBeforeTheCut(t *testing.T) {
	secret := "listed-value"
	sha := strings.Repeat("c", 40)
	subject := strings.Repeat("s", AnchoredCommitSubjectLimit-6) + secret
	report := SegmentReport{Sessions: []SegmentedSession{{Provider: ProviderClaude, ID: "one", Segments: []SessionSegment{{Commits: []SegmentCommitLink{{SHA: sha}}}}}}}
	commits := []RecordedCommit{{SHA: sha, Subject: subject}}
	mask := func(subject string) string { return strings.ReplaceAll(subject, secret, "***") }
	sent := func(mask func(string) string) string {
		return BuildAnchoredUploadPlan(report, commits, mask, "", UploadingPlace{}).Uploads[0].Body.Segments[0].Commits[0].Subject
	}
	if got := sent(mask); got != strings.Repeat("s", AnchoredCommitSubjectLimit-6)+"***" {
		t.Fatalf("masked subject ends in %q", got[len(got)-20:])
	}
	if got := sent(nil); got != "" {
		t.Fatalf("a subject that was not masked is sent: %q", got)
	}
	body := BuildAnchoredUploadPlan(report, []RecordedCommit{{SHA: sha, Subject: "use " + secret}}, sameSubject, "", UploadingPlace{}).Uploads[0].Body
	masked, changed := body.WithSubjects(mask)
	if !changed || masked.Segments[0].Commits[0].Subject != "use ***" || body.Segments[0].Commits[0].Subject != "use "+secret {
		t.Fatalf("masked=%+v from=%+v", masked.Segments[0].Commits, body.Segments[0].Commits)
	}
	if _, again := masked.WithSubjects(mask); again {
		t.Fatal("a masked report changes when it is masked again")
	}
}

func TestAnchoredSpawnNamesItsCallOnlyAtTheCall(t *testing.T) {
	report, commits := anchoredUploadReport()
	report.Spawns[0].Rule = SpawnPointStartTime
	if spawn := BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", UploadingPlace{}).Uploads[1].Body.Spawn; spawn == nil || spawn.CallID != "" {
		t.Fatalf("a spawn placed by time: %+v", spawn)
	}
	report, commits = anchoredUploadReport()
	body := BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", UploadingPlace{}).Uploads[1].Body
	raw, err := json.Marshal(body.Spawn)
	if err != nil || string(raw) != `{"at_record":"t1/i2","at_ordinal":1,"rule":"tool-call","call_id":"call-7"}` {
		t.Fatalf("spawn: %s %v", raw, err)
	}
	without := body.WithoutSpawnCall()
	if without.Spawn == nil || body.Spawn.CallID != "call-7" || *without.Spawn != (AnchoredSpawn{AtRecord: "t1/i2", AtOrdinal: 1, Rule: SpawnPointToolCall}) {
		t.Fatalf("without the call: %+v, the body: %+v", without.Spawn, body.Spawn)
	}
	if Fingerprint(without) == Fingerprint(body) {
		t.Fatal("the two bodies have one fingerprint")
	}
	// A body with no spawn stays the same.
	parent := BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", UploadingPlace{}).Uploads[0].Body
	if !reflect.DeepEqual(parent.WithoutSpawnCall(), parent) {
		t.Fatal("a body without a spawn changed")
	}
}

func TestHeldAfterLastCommitGoesByTheLimitsOfTheOnHoldList(t *testing.T) {
	now := time.Date(2031, 1, 20, 12, 0, 0, 0, time.UTC)
	body := func(age time.Duration, turns, commands int) AnchoredSessionBody {
		part := &AnchoredUncommitted{AnchoredRange: AnchoredRange{Commands: commands, EndedAt: now.Add(-age).Format(time.RFC3339Nano)}, Turns: make([]AnchoredTurnMark, turns)}
		return AnchoredSessionBody{Uncommitted: part}
	}
	sub := body(2*time.Hour, 3, 4)
	sub.Sub = true
	undated := body(0, 3, 4)
	undated.Uncommitted.EndedAt = ""
	ended := undated
	ended.EndedAt = now.Add(-2 * time.Hour).Format(time.RFC3339Nano)
	for name, c := range map[string]struct {
		body AnchoredSessionBody
		want bool
	}{
		"two turns without a command":     {body(2*time.Hour, 2, 0), true},
		"one turn with a command":         {body(2*time.Hour, 1, 1), true},
		"one turn without a command":      {body(2*time.Hour, 1, 0), false},
		"an hour old":                     {body(time.Hour, 3, 4), true},
		"under an hour old":               {body(59*time.Minute, 3, 4), false},
		"under 14 days old":               {body(14*24*time.Hour-time.Minute, 3, 4), true},
		"14 days old":                     {body(14*24*time.Hour, 3, 4), false},
		"a sub-session":                   {sub, false},
		"no part after the last commit":   {AnchoredSessionBody{}, false},
		"no time":                         {undated, false},
		"the time of the session instead": {ended, true},
	} {
		if got := c.body.HeldAfterLastCommit(now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
