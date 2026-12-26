package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A cxt that finds records before the ones it reported puts them first: the
// next report of the session has every record further on. What is open to the
// team stays open for the records it was opened for, and shows nothing that
// was not pushed: neither in the list of segments, nor in the conversation,
// nor of the sessions spawned there.
func TestRecordsFoundBeforeTheOthersOpenNothing(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	pushed := provider.chain(2, "")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	begun := map[string]*time.Time{}
	for hour, letter := range []string{"x", "a", "b", "c", "u"} {
		at := time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)
		begun[letter] = &at
	}
	// Three segments, of which the last is pushed, and what follows them.
	// front records come before the ones of the first report.
	report := func(front, after int) domain.AnchoredSessionBody {
		first := "a1"
		if front > 0 {
			first = "x1"
		}
		at := func(record, last string, ordinal, records int) domain.AnchoredRange {
			number, _ := strconv.Atoi(last[1:])
			ended := begun[last[:1]].Add(time.Duration(number-1) * time.Minute)
			return domain.AnchoredRange{First: record, Last: last, FirstOrdinal: ordinal, LastOrdinal: ordinal + records - 1, FirstEvent: ordinal, Events: records, StartedAt: begun[record[:1]], EndedAt: &ended}
		}
		segment := func(r domain.AnchoredRange, sha string) domain.AnchoredSegment {
			return domain.AnchoredSegment{AnchoredRange: r, Commits: []domain.AnchoredCommit{{SHA: sha, Rule: domain.AnchoredLinkPrintedNumber}}}
		}
		total := front + 16 + after
		last := map[int]string{1: "u1", 3: "u3"}[after]
		return domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: total,
			Content: &domain.AnchoredContent{Events: total, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, total), Events: total}}},
			Segments: []domain.AnchoredSegment{segment(at(first, "a4", 0, front+4), anchoredTestSHA("a")), segment(at("b1", "b4", front+4, 4), anchoredTestSHA("b")),
				segment(at("c1", "c8", front+8, 8), pushed)},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: at("u1", last, front+16, after), Unplaced: true, Places: []domain.AnchoredPlace{},
				Turns: []domain.AnchoredTurnMark{{FirstOrdinal: front + 16, FirstEvent: front + 16, StartedAt: begun["u"]}}}}
	}
	spawned := func(record string, at int) domain.AnchoredSessionBody {
		began := begun[record[:1]].Add(time.Minute)
		return domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "parent", StartedAt: &began,
			Spawn:       &domain.AnchoredSpawn{AtRecord: record, AtOrdinal: at, Rule: domain.AnchoredSpawnToolCall},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	}
	put := func(id string, body domain.AnchoredSessionBody) domain.AnchoredSessionReceipt {
		t.Helper()
		receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderCodex, id, body)
		if err != nil {
			t.Fatal(err)
		}
		return receipt
	}
	check := func(when string, hidden []bool, open [][2]int, children map[string]bool) {
		t.Helper()
		view, err := service.GetAnchoredSession(bob, repo, domain.ProviderCodex, "parent")
		if err != nil {
			t.Fatal(err)
		}
		var got []bool
		for _, segment := range view.Body.Segments {
			got = append(got, segment.Hidden)
		}
		access, err := service.AnchoredSessionContentAccess(bob, repo, domain.ProviderCodex, "parent")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, hidden) || !reflect.DeepEqual(access.Open, open) || view.Body.Uncommitted != nil {
			t.Fatalf("%s: another member reads segments hidden %v, events %v, part %+v", when, got, access.Open, view.Body.Uncommitted)
		}
		for id, open := range children {
			if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderCodex, id); open != (err == nil) || err != nil && !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("%s: %s: %v", when, id, err)
			}
		}
	}
	children := map[string]bool{"in-b": false, "in-c": true, "in-part": false}
	put("parent", report(0, 1))
	put("in-b", spawned("b2", 5))
	put("in-c", spawned("c5", 12))
	put("in-part", spawned("u1", 16))
	check("at first", []bool{true, true, false}, [][2]int{{8, 16}}, children)

	// The session goes on, and then records are found before the others. The
	// rule runs between that report and those of what it spawned.
	put("parent", report(0, 3))
	put("parent", report(6, 3))
	fixture.nextPass(t)
	check("with records before", []bool{true, true, false}, [][2]int{{14, 22}}, children)
	for id, at := range map[string]int{"in-b": 11, "in-c": 18, "in-part": 22} {
		session, err := fixture.storage.GetAnchoredSession(context.Background(), repo, domain.ProviderCodex, id)
		if err != nil || session.Body.Spawn == nil || session.Body.Spawn.AtOrdinal != at {
			t.Fatalf("%s is spawned at %+v, %v", id, session.Body.Spawn, err)
		}
		// What its cxt then sends is what is stored.
		if receipt := put(id, spawned(session.Body.Spawn.AtRecord, at)); receipt.Changed {
			t.Errorf("%s is not what its cxt sends", id)
		}
	}

	// A forced push removes the commit: what was open stays, wherever it is.
	provider.heads["main"] = provider.chain(1, "")
	fixture.nextPass(t)
	put("parent", report(0, 3))
	fixture.nextPass(t)
	check("without the records again", []bool{true, true, false}, [][2]int{{8, 16}}, children)
}

// A report none of whose ranges names a record the one before it named says
// nothing of where the records are: what was open closes, and what is pushed
// opens again.
func TestAReportOfOtherRecordsOpensOnlyWhatIsPushed(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	put := func(prefix, sha string) {
		t.Helper()
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
			Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: prefix + "1", Last: prefix + "2", LastOrdinal: 1},
				Commits: []domain.AnchoredCommit{{SHA: sha, Rule: domain.AnchoredLinkPrintedNumber}}}}}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderCodex, "s", body); err != nil {
			t.Fatal(err)
		}
	}
	opened := func() bool {
		t.Helper()
		_, err := service.GetAnchoredSession(bob, repo, domain.ProviderCodex, "s")
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	put("a", pushed)
	if !opened() {
		t.Fatal("the pushed segment is closed")
	}
	put("b", anchoredTestSHA("b"))
	if opened() {
		t.Fatal("a segment that was never pushed is open")
	}
	put("c", pushed)
	if !opened() {
		t.Fatal("the pushed segment stays closed")
	}
}

// movePart is a part of a report: the names of its first and last record, how
// many it has, and the commit it ends at, if any. Every record has one event.
type movePart struct {
	first, last string
	records     int
	sha         string
}

// moveTime is when a record was made: the letters of the names follow one
// another so, and the numbers after each.
func moveTime(t *testing.T, record string) *time.Time {
	t.Helper()
	number, err := strconv.Atoi(record[1:])
	hour := strings.Index("xpabcnuv", record[:1])
	if err != nil || hour < 0 {
		t.Fatalf("record %q", record)
	}
	at := usageTestNow.Add(-26*time.Hour + time.Duration(hour)*time.Hour + time.Duration(number)*time.Minute)
	return &at
}

// moveReport builds a report of parts. A part after the last commit that ends
// with another letter than it began with ends with a turn of that letter.
func moveReport(t *testing.T, fixture *remoteGitTestFixture, parts ...movePart) domain.AnchoredSessionBody {
	t.Helper()
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder}
	for _, part := range parts {
		r := domain.AnchoredRange{First: part.first, Last: part.last, FirstOrdinal: body.Records, LastOrdinal: body.Records + part.records - 1, FirstEvent: body.Records, Events: part.records,
			StartedAt: moveTime(t, part.first), EndedAt: moveTime(t, part.last)}
		body.Records += part.records
		if part.sha == "" {
			turns := []domain.AnchoredTurnMark{{FirstOrdinal: r.FirstOrdinal, FirstEvent: r.FirstEvent, StartedAt: r.StartedAt}}
			if part.first[:1] != part.last[:1] {
				last, _ := strconv.Atoi(part.last[1:])
				turns = append(turns, domain.AnchoredTurnMark{FirstOrdinal: body.Records - last, FirstEvent: body.Records - last, StartedAt: moveTime(t, part.last[:1]+"1")})
			}
			body.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: r, Turns: turns, Unplaced: true, Places: []domain.AnchoredPlace{}}
			continue
		}
		body.Segments = append(body.Segments, domain.AnchoredSegment{AnchoredRange: r, Commits: []domain.AnchoredCommit{{SHA: part.sha, Rule: domain.AnchoredLinkPrintedNumber}}})
	}
	body.Content = &domain.AnchoredContent{Events: body.Records, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, body.Records), Events: body.Records}}}
	return body
}

func moveChild(record string, at int) domain.AnchoredSessionBody {
	return domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "s",
		Spawn:       &domain.AnchoredSpawn{AtRecord: record, AtOrdinal: at, Rule: domain.AnchoredSpawnToolCall},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
}

// moveSteps sends reports one after another as their uploader, each followed
// by a run of the rule, and answers what another member reads. put answers the
// sessions the receipt asks for once more.
func moveSteps(t *testing.T) (fixture *remoteGitTestFixture, put func(id string, body domain.AnchoredSessionBody) []string, events func() [][2]int, opened func(id string) bool) {
	t.Helper()
	fixture = anchoredPublicationFixture(t)
	service, repo := fixture.service, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	put = func(id string, body domain.AnchoredSessionBody) []string {
		t.Helper()
		receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body)
		if err != nil {
			t.Fatal(err)
		}
		fixture.nextPass(t)
		return receipt.SendAgain
	}
	events = func() [][2]int {
		t.Helper()
		access, err := service.AnchoredSessionContentAccess(bob, repo, domain.ProviderClaude, "s")
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			t.Fatal(err)
		}
		return access.Open
	}
	opened = func(id string) bool {
		t.Helper()
		_, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, id)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	return fixture, put, events, opened
}

// What a report says of a session's records after the last one the report
// before names too may be other records: a part of the session worked in a
// worktree that is gone, or found again. They open only when they are pushed.
func TestWhatFollowsTheLastRecordBothReportsNameOpensNothing(t *testing.T) {
	other := anchoredTestSHA("b")
	for name, test := range map[string]struct {
		steps func(pushed, before string) [][]movePart
		want  [][2]int
	}{
		"the records of a worktree are given up, and the session goes on": {func(pushed, before string) [][]movePart {
			return [][]movePart{{{"a1", "b10", 20, pushed}}, {{"a1", "a10", 10, ""}}, {{"a1", "c12", 22, ""}}}
		}, nil},
		"at once": {func(pushed, before string) [][]movePart {
			return [][]movePart{{{"a1", "b10", 20, pushed}, {"c1", "c10", 10, ""}}, {{"a1", "c12", 22, ""}}}
		}, nil},
		"they are found again, and were never pushed": {func(pushed, before string) [][]movePart {
			return [][]movePart{{{"a1", "c4", 14, pushed}}, {{"a1", "b10", 20, other}, {"c1", "c12", 12, pushed}}}
		}, [][2]int{{20, 32}}},
		"the last record is gone, and others come": {func(pushed, before string) [][]movePart {
			return [][]movePart{{{"a1", "a2", 2, before}, {"b1", "b3", 3, pushed}}, {{"a1", "a2", 2, before}, {"b1", "b2", 2, ""}}, {{"a1", "a2", 2, before}, {"b1", "c2", 4, ""}}}
		}, [][2]int{{0, 2}}},
		"with records before": {func(pushed, before string) [][]movePart {
			return [][]movePart{{{"p1", "p5", 5, other}, {"a1", "b10", 20, pushed}}, {{"x1", "p5", 8, other}, {"a1", "c12", 22, ""}}}
		}, nil},
		"the session goes on": {func(pushed, before string) [][]movePart {
			return [][]movePart{{{"a1", "a2", 2, pushed}, {"b1", "b2", 2, ""}}, {{"a1", "a2", 2, pushed}, {"b1", "b9", 9, ""}}}
		}, [][2]int{{0, 2}}},
	} {
		t.Run(name, func(t *testing.T) {
			fixture, put, events, _ := moveSteps(t)
			before := fixture.provider.chain(1, "")
			pushed := fixture.provider.commit(before)
			fixture.provider.heads["main"] = pushed
			fixture.nextPass(t)
			for _, parts := range test.steps(pushed, before) {
				put("s", moveReport(t, fixture, parts...))
			}
			if got := events(); len(got) != len(test.want) || len(got) > 0 && !reflect.DeepEqual(got, test.want) {
				t.Errorf("another member reads events %v, want %v", got, test.want)
			}
		})
	}
}

// What was opened stays open as long as the session keeps its records, with
// the sessions spawned there: when its commit can no longer be told, as after
// its worktree is removed or a branch is squash-merged, and when a later
// commit of the same turn takes a part of what the first one had.
func TestWhatWasOpenStaysOpenWhileTheSessionKeepsItsRecords(t *testing.T) {
	later := anchoredTestSHA("b")
	for name, steps := range map[string][][]movePart{
		"the commit is not told any more, and the session goes on": {{{"a1", "c2", 9, ""}}, {{"a1", "c9", 16, ""}}, {{"a1", "c9", 16, later}, {"u1", "u2", 2, ""}}},
		"the turn goes on first":                                   {{{"a1", "a9", 9, "pushed"}}, {{"a1", "c2", 11, ""}}, {{"a1", "c5", 14, ""}}},
		"another commit follows in the turn":                       {{{"a1", "a4", 4, "pushed"}, {"a5", "a9", 5, later}}, {{"a1", "a4", 4, "pushed"}, {"a5", "a9", 5, later}, {"b1", "b2", 2, ""}}},
		"and it is not told any more":                              {{{"a1", "a4", 4, "pushed"}, {"a5", "a9", 5, later}}, {{"a1", "a9", 9, later}}, {{"a1", "b2", 11, ""}}},
	} {
		t.Run(name, func(t *testing.T) {
			fixture, put, events, opened := moveSteps(t)
			pushed := fixture.provider.chain(1, "")
			fixture.provider.heads["main"] = pushed
			fixture.nextPass(t)
			put("s", moveReport(t, fixture, movePart{"a1", "a7", 7, pushed}))
			put("child", moveChild("a6", 5))
			for index, parts := range steps {
				for at := range parts {
					if parts[at].sha == "pushed" {
						parts[at].sha = pushed
					}
				}
				put("s", moveReport(t, fixture, parts...))
				if got := events(); len(got) != 1 || got[0][0] != 0 || got[0][1] < 7 || got[0][1] > 9 || !opened("child") {
					t.Fatalf("report %d: another member reads events %v, and the sub-session %v", index+2, got, opened("child"))
				}
			}
		})
	}
}

// An earlier cxt sends a sub-session before its parent when the parent's first
// record of its own is the later one. Nothing tells then by which report of the
// parent its point counts: it is closed, whatever is pushed, until it is sent
// once more, as the receipt of the parent's report asks for.
func TestASubSessionSentBeforeItsParentIsAskedForAgain(t *testing.T) {
	first, second, other := anchoredTestSHA("a"), anchoredTestSHA("b"), anchoredTestSHA("d")
	for _, order := range []string{"pushed before the records are found", "pushed after"} {
		t.Run(order, func(t *testing.T) {
			fixture, put, _, opened := moveSteps(t)
			provider := fixture.provider
			earlier := provider.chain(1, "")
			pushed := provider.commit(earlier)
			push := func() {
				provider.heads["main"] = pushed
				fixture.nextPass(t)
			}
			put("child", moveChild("a2", 1))
			if again := put("s", moveReport(t, fixture, movePart{"a1", "a4", 4, first}, movePart{"b1", "b4", 4, second}, movePart{"c1", "c4", 4, pushed}, movePart{"u1", "u4", 4, ""})); len(again) != 0 {
				t.Fatalf("the first report of a session asks for %v", again)
			}
			if order == "pushed before the records are found" {
				push()
			}
			child := moveChild("a2", 9)
			put("child", child)
			again := put("s", moveReport(t, fixture, movePart{"x1", "x8", 8, other}, movePart{"a1", "a4", 4, first}, movePart{"b1", "b4", 4, second}, movePart{"c1", "c4", 4, pushed}, movePart{"u1", "u4", 4, ""}))
			push()
			if !slices.Equal(again, []string{"child"}) || opened("child") {
				t.Fatalf("asked for %v; open %v at a record that was never pushed", again, opened("child"))
			}
			put("child", child)
			if opened("child") {
				t.Fatal("a sub-session spawned at a record that was never pushed is open")
			}
			// The commit of its record is pushed too, and its cxt sends nothing.
			if again := put("s", moveReport(t, fixture, movePart{"x1", "x8", 8, other}, movePart{"a1", "a4", 4, earlier}, movePart{"b1", "b4", 4, second}, movePart{"c1", "c4", 4, pushed}, movePart{"u1", "u4", 4, ""})); len(again) != 0 || !opened("child") {
				t.Fatalf("asked for %v; open %v at a pushed record", again, opened("child"))
			}
		})
	}
}

// The answer that asks for a sub-session may not arrive, and the run it was
// for may end before it sends it. The sub-session's own report does not change,
// so it is asked for with every report of the parent until it was sent.
func TestASubSessionWithoutAPointIsAskedForUntilItIsSent(t *testing.T) {
	fixture, put, _, opened := moveSteps(t)
	pushed := fixture.provider.chain(1, "")
	fixture.provider.heads["main"] = pushed
	fixture.nextPass(t)
	child, asked := moveChild("p3", 2), []string{"child"}
	put("s", moveReport(t, fixture, movePart{"p1", "p10", 13, pushed}, movePart{"u1", "u2", 2, ""}))
	put("child", child)
	// Another account's session under the same parent, and one of the other
	// tool, are not this cxt's to send.
	nameless := moveChild("p3", 2)
	nameless.Spawn = nil
	if _, err := fixture.service.PutAnchoredSession(anchoredActor("member-b"), fixture.repo, domain.ProviderClaude, "bobs", nameless); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.service.PutAnchoredSession(anchoredActor("member-a"), fixture.repo, domain.ProviderCodex, "codex", nameless); err != nil {
		t.Fatal(err)
	}
	if again := put("s", moveReport(t, fixture, movePart{"p1", "p10", 14, pushed}, movePart{"u1", "u2", 2, ""})); !slices.Equal(again, asked) || opened("child") {
		t.Fatalf("asked for %v; open %v", again, opened("child"))
	}
	for _, last := range []int{9, 12} {
		if again := put("s", moveReport(t, fixture, movePart{"p1", "p10", 14, pushed}, movePart{"u1", "u" + strconv.Itoa(last), last, ""})); !slices.Equal(again, asked) || opened("child") {
			t.Fatalf("the session went on: asked for %v; open %v", again, opened("child"))
		}
	}
	put("child", child)
	if again := put("s", moveReport(t, fixture, movePart{"p1", "p10", 14, pushed}, movePart{"u1", "u15", 15, ""})); len(again) != 0 || !opened("child") {
		t.Fatalf("once it was sent: asked for %v; open %v", again, opened("child"))
	}
}

// A sub-session's cxt sends its report again only when the point it names is
// at another position. Its point stays known as long as its record does, also
// when the parent goes on, and moves with the record once the parent's report
// it counts by is known.
func TestASubSessionWhoseRecordStaysIsNotClosedForGood(t *testing.T) {
	fixture, put, _, opened := moveSteps(t)
	pushed := fixture.provider.chain(1, "")
	later := fixture.provider.commit(pushed)
	fixture.provider.heads["main"] = later
	fixture.nextPass(t)
	put("s", moveReport(t, fixture, movePart{"p1", "p10", 10, pushed}, movePart{"u1", "u2", 2, ""}))
	put("child", moveChild("p3", 2))
	put("in-part", moveChild("u1", 10))
	for _, step := range []struct {
		name           string
		parts          []movePart
		inPart         int
		open, partOpen bool
		again          []string
	}{
		{"the session goes on", []movePart{{"p1", "p10", 10, pushed}, {"u1", "u9", 9, ""}}, 10, true, false, nil},
		{"records found before the last part", []movePart{{"p1", "p10", 10, pushed}, {"x1", "x3", 3, anchoredTestSHA("b")}, {"u1", "u9", 9, ""}}, 13, true, false, nil},
		{"its commit is not linked any more, and the session went on", []movePart{{"p1", "u12", 25, ""}}, 13, true, false, nil},
		{"it is linked again", []movePart{{"p1", "p10", 13, pushed}, {"u1", "u12", 12, later}}, 13, true, true, nil},
		{"a record is found in its part", []movePart{{"p1", "p10", 14, pushed}, {"u1", "u12", 12, later}}, 14, false, true, []string{"child"}},
	} {
		if again := put("s", moveReport(t, fixture, step.parts...)); !slices.Equal(again, step.again) {
			t.Fatalf("%s: asked for %v, want %v", step.name, again, step.again)
		}
		session, err := fixture.storage.GetAnchoredSession(context.Background(), fixture.repo, domain.ProviderClaude, "in-part")
		if err != nil || session.Body.Spawn == nil || session.Body.Spawn.AtOrdinal != step.inPart {
			t.Fatalf("%s: the one in the last part is spawned at %+v, %v", step.name, session.Body.Spawn, err)
		}
		if opened("child") != step.open || opened("in-part") != step.partOpen {
			t.Fatalf("%s: open %v and %v", step.name, opened("child"), opened("in-part"))
		}
	}
	put("child", moveChild("p3", 2))
	if !opened("child") {
		t.Fatal("sent once more, the sub-session is closed")
	}
}

// Whatever the rule reads between the parent's report and that of a
// sub-session, nothing opens at a position that was of another record: neither
// when the sub-session is sent again, at another point or at none, nor when it
// never is, as its files are gone.
func TestNothingOpensAtAPointThatIsNotKnown(t *testing.T) {
	other := anchoredTestSHA("b")
	for name, test := range map[string]struct {
		before func(pushed string) []movePart
		at     int
		record string
		next   func(pushed string) []movePart
		own    *domain.AnchoredSessionBody
	}{
		"records are found before it, and it is sent again": {
			func(pushed string) []movePart {
				return []movePart{{"a1", "a2", 2, other}, {"c1", "c2", 2, pushed}, {"u1", "u2", 2, ""}}
			}, 4, "u1",
			func(pushed string) []movePart {
				return []movePart{{"x1", "a2", 2, other}, {"c1", "c4", 4, pushed}, {"u1", "u2", 2, ""}}
			}, new(moveChild("u1", 6))},
		"its record is another session's now, and it names none": {
			func(pushed string) []movePart {
				return []movePart{{"a1", "a9", 9, other}, {"b1", "b9", 9, pushed}, {"u1", "u2", 2, ""}}
			}, 2, "a3",
			func(pushed string) []movePart { return []movePart{{"b1", "b9", 9, pushed}, {"u1", "u2", 2, ""}} }, new(func() domain.AnchoredSessionBody { body := moveChild("a3", 2); body.Spawn = nil; return body }())},
		"and it is never sent again": {
			func(pushed string) []movePart {
				return []movePart{{"a1", "a9", 9, other}, {"b1", "b9", 9, pushed}, {"u1", "u2", 2, ""}}
			}, 8, "a9",
			func(pushed string) []movePart {
				return []movePart{{"a5", "a9", 5, other}, {"b1", "b9", 9, pushed}, {"u1", "u2", 2, ""}}
			}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			fixture, put, _, opened := moveSteps(t)
			pushed := fixture.provider.chain(1, "")
			fixture.provider.heads["main"] = pushed
			fixture.nextPass(t)
			put("s", moveReport(t, fixture, test.before(pushed)...))
			put("child", moveChild(test.record, test.at))
			if again := put("s", moveReport(t, fixture, test.next(pushed)...)); !slices.Equal(again, []string{"child"}) || opened("child") {
				t.Fatalf("asked for %v; open %v", again, opened("child"))
			}
			if test.own != nil {
				put("child", *test.own)
			}
			fixture.nextPass(t)
			stored, err := fixture.storage.GetAnchoredPublication(context.Background(), fixture.repo, domain.ProviderClaude, "child")
			if err != nil || len(stored) != 0 || opened("child") {
				t.Fatalf("open %v; stored of it: %+v, %v", opened("child"), stored, err)
			}
		})
	}
}

// Records found in a sub-session after it opened, with which it began earlier,
// at a record that was never pushed, do not open with those it had.
func TestRecordsFoundInAnOpenSubSessionStayClosed(t *testing.T) {
	fixture, put, _, opened := moveSteps(t)
	pushed := fixture.provider.chain(1, "")
	fixture.provider.heads["main"] = pushed
	fixture.nextPass(t)
	put("s", moveReport(t, fixture, movePart{"a1", "a9", 9, anchoredTestSHA("b")}, movePart{"b1", "b9", 9, pushed}, movePart{"u1", "u2", 2, ""}))
	report := func(record string, at int, parts ...movePart) {
		body := moveReport(t, fixture, parts...)
		body.Sub, body.Parent, body.Spawn = true, "s", &domain.AnchoredSpawn{AtRecord: record, AtOrdinal: at, Rule: domain.AnchoredSpawnStartTime}
		put("child", body)
	}
	report("b4", 12, movePart{"c1", "c3", 3, ""})
	if !opened("child") {
		t.Fatal("a sub-session spawned at a pushed record is closed")
	}
	report("a5", 4, movePart{"x1", "c3", 5, ""})
	access, err := fixture.service.AnchoredSessionContentAccess(anchoredActor("member-b"), fixture.repo, domain.ProviderClaude, "child")
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	for _, span := range access.Open {
		if span[0] < 2 {
			t.Fatalf("another member reads events %v", access.Open)
		}
	}
}

// A range stored before the server recorded the point it opened at opened at
// the one the report of then names: with another point it moves with its
// records, as one with its point recorded does.
func TestAnOlderRangeOfASubSessionMovesWithItsRecords(t *testing.T) {
	fixture, put, _, opened := moveSteps(t)
	pushed := fixture.provider.chain(1, "")
	fixture.provider.heads["main"] = pushed
	fixture.nextPass(t)
	put("s", moveReport(t, fixture, movePart{"a1", "a9", 9, anchoredTestSHA("b")}, movePart{"b1", "b9", 9, pushed}, movePart{"u1", "u2", 2, ""}))
	report := func(record string, at int, part movePart) domain.AnchoredSessionBody {
		body := moveReport(t, fixture, part)
		body.Sub, body.Parent, body.Spawn = true, "s", &domain.AnchoredSpawn{AtRecord: record, AtOrdinal: at, Rule: domain.AnchoredSpawnStartTime}
		return body
	}
	put("child", report("b4", 12, movePart{"c1", "c3", 3, ""}))
	ctx := context.Background()
	stored, err := fixture.storage.GetAnchoredPublication(ctx, fixture.repo, domain.ProviderClaude, "child")
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	stored[0].By.AtRecord, stored[0].By.AtOrdinal = "", 0
	if err := fixture.storage.PutAnchoredPublication(ctx, fixture.repo, domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: "child", Ranges: stored}); err != nil {
		t.Fatal(err)
	}
	if !opened("child") {
		t.Fatal("the sub-session is not open")
	}
	// Two records are found before the others. By its new start it was spawned
	// in a part that was never pushed: only what was open stays open.
	put("child", report("a5", 4, movePart{"x1", "c3", 5, ""}))
	access, err := fixture.service.AnchoredSessionContentAccess(anchoredActor("member-b"), fixture.repo, domain.ProviderClaude, "child")
	if err != nil || !reflect.DeepEqual(access.Open, [][2]int{{2, 5}}) {
		t.Fatalf("open %v, %v", access.Open, err)
	}
}

// Of a session whose ranges all closed the list of what branch pushes opened
// says nothing, however its records move, and it opens again as any other.
func TestARangeThatStandsForNoneDoesNotMove(t *testing.T) {
	fixture, put, events, _ := moveSteps(t)
	pushed := fixture.provider.chain(1, "")
	fixture.provider.heads["main"] = pushed
	fixture.nextPass(t)
	other := anchoredTestSHA("b")
	put("s", moveReport(t, fixture, movePart{"a1", "a4", 4, pushed}))
	put("s", moveReport(t, fixture, movePart{"n1", "n4", 4, other}))
	put("s", moveReport(t, fixture, movePart{"x1", "x3", 3, anchoredTestSHA("d")}, movePart{"n1", "n4", 4, other}))
	audit, err := fixture.service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{Repo: fixture.repo})
	if err != nil || len(audit.Repos) != 0 || len(events()) != 0 {
		t.Fatalf("listed %+v, %v; open %v", audit.Repos, err, events())
	}
	put("s", moveReport(t, fixture, movePart{"x1", "x3", 3, other}, movePart{"n1", "n4", 4, pushed}))
	if got := events(); !reflect.DeepEqual(got, [][2]int{{3, 7}}) {
		t.Fatalf("open %v", got)
	}
}

// Usage counted by the report before says nothing of the records at the same
// positions now: none of it counts for others until it is sent again.
func TestUsageCountedBeforeRecordsMovedCountsForNobodyElse(t *testing.T) {
	fixture, put, _, _ := moveSteps(t)
	service, repo := fixture.service, fixture.repo
	service.tokenActivityClock = func() time.Time { return usageTestNow }
	usageTestUsers(t, fixture.storage.FSStore)
	pushed := fixture.provider.chain(1, "")
	fixture.provider.heads["main"] = pushed
	fixture.nextPass(t)
	send := func(front int) {
		t.Helper()
		session, err := fixture.storage.GetAnchoredSession(context.Background(), repo, domain.ProviderClaude, "s")
		if err != nil {
			t.Fatal(err)
		}
		usage := domain.AnchoredSessionUsage{RuleVersion: domain.AnchoredUsageRuleVersion, BodyHash: session.BodyHash,
			Slots: []domain.AnchoredUsageSlot{usageTestSlot(0, front, front+1, 100), usageTestSlot(15, front+2, front+5, 7)}}
		if _, err := service.PutAnchoredSessionUsage(anchoredActor("member-a"), repo, domain.ProviderClaude, "s", usage); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, want int64) {
		t.Helper()
		if got := usageTestActivity(t, service, "member-b").Total; got != want {
			t.Fatalf("%s: another member counts %d tokens, want %d", when, got, want)
		}
	}
	put("s", moveReport(t, fixture, movePart{"a1", "a2", 2, pushed}, movePart{"u1", "u4", 4, ""}))
	send(0)
	check("at first", 100)
	put("s", moveReport(t, fixture, movePart{"a1", "a2", 2, pushed}, movePart{"u1", "u5", 5, ""}))
	check("the session went on", 100)
	put("s", moveReport(t, fixture, movePart{"x1", "x4", 4, anchoredTestSHA("b")}, movePart{"a1", "a2", 2, pushed}, movePart{"u1", "u5", 5, ""}))
	check("records found before", 0)
	send(4)
	check("counted again", 100)
}
