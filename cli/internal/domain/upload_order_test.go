package domain

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

func TestSessionsAreUploadedAfterWhatTheyDependOn(t *testing.T) {
	session := func(id, parent string, owners ...string) SegmentedSession {
		return SegmentedSession{Provider: ProviderClaude, ID: id, Parent: parent, CopiedFrom: owners}
	}
	for name, test := range map[string]struct {
		sessions []SegmentedSession
		want     string
	}{
		"nothing depends on anything":              {[]SegmentedSession{session("a", ""), session("b", ""), session("c", "")}, "a b c"},
		"a parent that comes later":                {[]SegmentedSession{session("child", "parent"), session("other", ""), session("parent", "")}, "other parent child"},
		"a parent that comes later, with an owner": {[]SegmentedSession{session("child", "parent"), session("owner", ""), session("parent", "", "owner")}, "owner parent child"},
		"a chain of sub-sessions":                  {[]SegmentedSession{session("c", "b"), session("b", "a"), session("a", ""), session("z", "")}, "a b c z"},
		"what holds copies of the sub-session":     {[]SegmentedSession{session("child", "parent"), session("fork", "", "child"), session("parent", "")}, "parent child fork"},
		"a parent that is not read":                {[]SegmentedSession{session("child", "elsewhere"), session("a", "")}, "child a"},
		"a parent that holds copies of its own":    {[]SegmentedSession{session("child", "parent"), session("parent", "", "child"), session("a", "")}, "a child parent"},
		"a sub-session beside such a circle":       {[]SegmentedSession{session("beside", "parent"), session("child", "parent"), session("parent", "", "child")}, "child parent beside"},
		"a circle of parents":                      {[]SegmentedSession{session("a", "b"), session("b", "a"), session("c", "")}, "c a b"},
		"its own parent":                           {[]SegmentedSession{session("a", "a"), session("b", "")}, "a b"},
	} {
		var got []string
		for _, place := range UploadOrder(test.sessions) {
			got = append(got, test.sessions[place].ID)
		}
		if strings.Join(got, " ") != test.want {
			t.Errorf("%s: %s, want %s", name, strings.Join(got, " "), test.want)
		}
	}
}

// Whatever depends on what, every session is uploaded once, and a session
// that holds copies after the one it holds them of, which comes before it in
// a report. A sub-session goes before its parent only when that one waits for
// it in turn.
func TestEverySessionIsUploadedOnceAndAfterTheOwnersOfItsCopies(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	for round := 0; round < 3000; round++ {
		sessions := make([]SegmentedSession, 1+random.Intn(9))
		for index := range sessions {
			sessions[index] = SegmentedSession{Provider: ProviderCodex, ID: string(rune('a' + index))}
			if random.Intn(2) == 0 {
				sessions[index].Parent = string(rune('a' + random.Intn(len(sessions))))
			}
			if index > 0 && random.Intn(3) == 0 {
				sessions[index].CopiedFrom = []string{string(rune('a' + random.Intn(index)))}
			}
		}
		order, at := UploadOrder(sessions), map[string]int{}
		for turn, place := range order {
			at[sessions[place].ID] = turn
		}
		if len(order) != len(sessions) || len(at) != len(sessions) {
			t.Fatalf("round %d: %v of %+v", round, order, sessions)
		}
		for _, session := range sessions {
			for _, owner := range session.CopiedFrom {
				if at[owner] > at[session.ID] {
					t.Fatalf("round %d: %s goes up before %s, whose records it holds: %v of %+v", round, session.ID, owner, order, sessions)
				}
			}
			if session.Parent != "" && at[session.Parent] > at[session.ID] && !waitsFor(sessions, session.Parent, session.ID) {
				t.Fatalf("round %d: %s goes up before %s, which spawned it: %v of %+v", round, session.ID, session.Parent, order, sessions)
			}
		}
	}
}

// waitsFor reports whether one session waits for another, itself or by those
// it waits for.
func waitsFor(sessions []SegmentedSession, id, other string) bool {
	seen, left := map[string]bool{}, []string{id}
	for len(left) > 0 {
		next := left[0]
		left = left[1:]
		if next == other {
			return true
		}
		if seen[next] {
			continue
		}
		seen[next] = true
		for _, session := range sessions {
			if session.ID == next {
				left = append(append(left, session.CopiedFrom...), session.Parent)
			}
		}
	}
	return false
}

func TestAReportHoldsThePlaceOfARecordOnlyInTheSameRange(t *testing.T) {
	part := func(first, last string, from, to int) AnchoredRange {
		return AnchoredRange{First: first, Last: last, FirstOrdinal: from, LastOrdinal: to}
	}
	report := func(rest *AnchoredRange, segments ...AnchoredRange) AnchoredSessionBody {
		var body AnchoredSessionBody
		for _, segment := range segments {
			body.Segments = append(body.Segments, AnchoredSegment{AnchoredRange: segment})
		}
		if rest != nil {
			body.Uncommitted = &AnchoredUncommitted{AnchoredRange: *rest}
		}
		return body
	}
	open, longer := part("r5", "r7", 4, 6), part("r5", "r9", 4, 8)
	stored := report(&open, part("r1", "r4", 0, 3))
	stored.Records = 7
	zeros := ""
	with := func(body AnchoredSessionBody, records int, turns ...int) AnchoredSessionBody {
		body.Records = records
		if len(turns) > 0 {
			rest := *body.Uncommitted
			for _, turn := range turns {
				rest.Turns = append(rest.Turns, AnchoredTurnMark{FirstOrdinal: turn, FirstEvent: 10 * records, StartedAt: "2031-01-02T03:04:0" + strconv.Itoa(turn) + zeros + "Z"})
			}
			body.Uncommitted = &rest
		}
		return body
	}
	turns := with(stored, 7, 4, 6)
	later := with(stored, 7, 4, 6)
	later.Uncommitted.Turns[1].StartedAt = "2031-01-02T03:04:07Z"
	zeros = ".000"
	for name, test := range map[string]struct {
		next    AnchoredSessionBody
		ordinal int
		want    bool
	}{
		"the same report":                      {with(stored, 7, 4, 6), 6, true},
		"another turn at the same place":       {later, 6, false},
		"the session went on":                  {with(report(&longer, part("r1", "r4", 0, 3)), 9, 4, 6, 8), 5, true},
		"what it went on with":                 {with(report(&longer, part("r1", "r4", 0, 3)), 9, 4, 6, 8), 7, false},
		"committed since":                      {with(report(nil, part("r1", "r4", 0, 3), part("r5", "r7", 4, 6)), 7), 5, true},
		"the beginning is gone":                {with(report(nil, part("r3", "r4", 0, 1), part("r5", "r7", 2, 4)), 7), 3, false},
		"the segment ends at another record":   {with(report(&open, part("r1", "r5", 0, 3)), 7, 4, 6), 2, false},
		"the segment holds other records":      {with(report(nil, part("r1", "r4", 0, 5)), 7), 2, false},
		"the same position in another segment": {with(report(nil, part("x1", "r4", 0, 3)), 7), 2, false},
		"no range has it":                      {turns, 12, false},
		"a record less":                        {with(report(&open, part("r1", "r4", 0, 3)), 6, 4, 6), 2, false},
		"a turn begins elsewhere before it":    {with(report(&open, part("r1", "r4", 0, 3)), 7, 4, 5), 6, false},
		"a turn begins elsewhere after it":     {with(report(&open, part("r1", "r4", 0, 3)), 7, 4, 5), 4, true},
		"the turns of the part before it":      {with(report(&open, part("r1", "r4", 0, 3)), 7, 4, 5), 3, true},
	} {
		if got := turns.HoldsPlace(test.next, test.ordinal); got != test.want {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}
