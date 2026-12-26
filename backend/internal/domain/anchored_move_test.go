package domain

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// moveBody cuts a session into ranges, each the names of its records; a range
// whose name ends in "+" is the uncommitted part. Every record has two events.
func moveBody(ranges ...string) AnchoredSessionBody {
	var body AnchoredSessionBody
	events := 0
	for index, names := range ranges {
		names, open := strings.CutSuffix(names, "+")
		records := strings.Fields(names)
		r := AnchoredRange{First: records[0], Last: records[len(records)-1], FirstOrdinal: body.Records, LastOrdinal: body.Records + len(records) - 1, FirstEvent: events, Events: 2 * len(records)}
		body.Records, events = body.Records+len(records), events+2*len(records)
		if open {
			body.Uncommitted = &AnchoredUncommitted{AnchoredRange: r}
			continue
		}
		body.Segments = append(body.Segments, AnchoredSegment{AnchoredRange: r, Commits: []AnchoredCommit{{SHA: fmt.Sprintf("%040d", index)}}})
	}
	body.Content = &AnchoredContent{Events: events}
	return body
}

func TestOpenRangesMoveWithTheirRecords(t *testing.T) {
	at := time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC)
	open := func(first, last int) AnchoredPublishedRange {
		return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: 2 * first, Events: 2 * (last - first + 1), At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: "c"}}
	}
	list := func(ranges ...AnchoredPublishedRange) []AnchoredPublishedRange { return ranges }
	before := moveBody("a1 a2", "b1 b2 b3", "c1 c2", "u1 u2+")
	for name, test := range map[string]struct {
		next   AnchoredSessionBody
		stored []AnchoredPublishedRange
		want   []AnchoredPublishedRange
	}{
		"the session goes on":                      {next: moveBody("a1 a2", "b1 b2 b3", "c1 c2", "u1 u2 u3 u4+"), stored: list(open(2, 4), open(5, 6)), want: list(open(2, 4), open(5, 6))},
		"its last part is committed":               {next: moveBody("a1 a2", "b1 b2 b3", "c1 c2", "u1 u2 u3", "v1+"), stored: list(open(5, 6)), want: list(open(5, 6))},
		"it is cut another way":                    {next: moveBody("a1 a2 b1 b2 b3", "c1 c2 u1 u2+"), stored: list(open(2, 4), open(0, 8)), want: list(open(2, 4), open(0, 8))},
		"records before the first":                 {next: moveBody("x1 x2 x3 a1 a2", "b1 b2 b3", "c1 c2", "u1 u2+"), stored: list(open(5, 6)), want: list(open(8, 9))},
		"and the session went on":                  {next: moveBody("x1 x2 x3 a1 a2", "b1 b2 b3", "c1 c2", "u1 u2 u3", "v1+"), stored: list(open(5, 6), open(7, 8)), want: list(open(8, 9))},
		"the range the records were put in closes": {next: moveBody("x1 a1 a2", "b1 b2 b3", "c1 c2", "u1 u2+"), stored: list(open(0, 1), open(2, 4)), want: list(open(3, 5))},
		"records between":                          {next: moveBody("a1 a2", "b1 b2 b3", "x1 x2", "c1 c2", "u1 u2+"), stored: list(open(0, 8)), want: list(open(0, 4), open(7, 10))},
		"records within a range":                   {next: moveBody("a1 a2", "b1 x1 b2 b3", "c1 c2", "u1 u2+"), stored: list(open(0, 8)), want: list(open(0, 1), open(6, 9))},
		"a part of a range":                        {next: moveBody("x1 a1 a2", "b1 b2 b3", "c1 c2", "u1 u2+"), stored: list(open(3, 5)), want: list(open(4, 6))},
		"records gone from the beginning":          {next: moveBody("a2", "b1 b2 b3", "c1 c2", "u1 u2+"), stored: list(open(2, 4), open(0, 1)), want: list(open(1, 3))},
		"cut another way and moved":                {next: moveBody("x1 a1 a2", "b1 b2 b3 c1 c2", "u1 u2+"), stored: list(open(2, 6)), want: list(open(3, 7))},
		"another record first, as many":            {next: moveBody("x1 a2", "b1 b2 b3", "c1 c2", "u1 u2+"), stored: list(open(0, 1), open(2, 4)), want: list(open(2, 4))},
		"no record both name":                      {next: moveBody("y1 y2 y3 y4", "z1 z2 z3 z4 z5+"), stored: list(open(2, 4)), want: list()},
		// Nothing says which records follow the last one both name.
		"the last are gone, and others came":  {next: moveBody("a1 a2", "b1 b2 b3", "c1 x1 x2 x3+"), stored: list(open(2, 4), open(5, 6), open(0, 8)), want: list(open(2, 4), open(0, 4))},
		"the last are gone":                   {next: moveBody("a1 a2", "b1 b2+"), stored: list(open(0, 1), open(2, 4)), want: list(open(0, 1))},
		"others came where the last one goes": {next: moveBody("a1 a2 x1 x2", "b1 b2 b3 c1 c2 u1 u2 u3+"), stored: list(open(0, 1), open(2, 4), open(0, 8)), want: list()},
	} {
		move := AnchoredMoveBetween(before, test.next)
		if got := move.Ranges(test.stored, test.next); len(got) != len(test.want) || len(got) > 0 && !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, test.want)
		}
	}
}

// timedMoveBody is moveBody with the time of every record: the letters of the
// names follow one another so, and the numbers after each. A turn begins with
// each letter.
func timedMoveBody(ranges ...string) AnchoredSessionBody {
	body := moveBody(ranges...)
	at := func(name string) *time.Time {
		hour, number := strings.Index("xabcu", name[:1]), int(name[1]-'0')
		at := time.Date(2031, 1, 2, hour, number, 0, 0, time.UTC)
		return &at
	}
	for index := range body.Segments {
		body.Segments[index].StartedAt, body.Segments[index].EndedAt = at(body.Segments[index].First), at(body.Segments[index].Last)
	}
	if part := body.Uncommitted; part != nil {
		part.StartedAt, part.EndedAt = at(part.First), at(part.Last)
		names := strings.Fields(strings.TrimSuffix(ranges[len(ranges)-1], "+"))
		for index, name := range names {
			if index == 0 || name[0] != names[index-1][0] {
				part.Turns = append(part.Turns, AnchoredTurnMark{FirstOrdinal: part.FirstOrdinal + index, FirstEvent: part.FirstEvent + 2*index, StartedAt: at(name)})
			}
		}
	}
	return body
}

// After the last record that is an end in both reports, what is open stays
// where it is as long as the times of the records and turns around it say
// that it is there.
func TestWhatFollowsTheLastCommonEndStaysByItsTime(t *testing.T) {
	open := func(first, last int) AnchoredPublishedRange {
		return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: 2 * first, Events: 2 * (last - first + 1), By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: "c"}}
	}
	events := func(published AnchoredPublishedRange, first, events int) AnchoredPublishedRange {
		published.FirstEvent, published.Events = first, events
		return published
	}
	list := func(ranges ...AnchoredPublishedRange) []AnchoredPublishedRange { return ranges }
	copied := func(body AnchoredSessionBody, records int) AnchoredSessionBody {
		body.CopiedRecords = records
		return body
	}
	silent := func(body AnchoredSessionBody) AnchoredSessionBody {
		body.Content = nil
		for index := range body.Segments {
			body.Segments[index].FirstEvent, body.Segments[index].Events = 0, 0
		}
		return body
	}
	// newer reads three events of each record.
	newer := func(body AnchoredSessionBody) AnchoredSessionBody {
		for index := range body.Segments {
			body.Segments[index].FirstEvent, body.Segments[index].Events = body.Segments[index].FirstEvent/2*3, body.Segments[index].Events/2*3
		}
		if part := body.Uncommitted; part != nil {
			part.FirstEvent, part.Events = part.FirstEvent/2*3, part.Events/2*3
			for index := range part.Turns {
				part.Turns[index].FirstEvent = part.Turns[index].FirstEvent / 2 * 3
			}
		}
		body.Content.Events = body.Content.Events / 2 * 3
		return body
	}
	two := timedMoveBody("a1 a2 a3", "b1 b2")
	for name, test := range map[string]struct {
		before, next AnchoredSessionBody
		stored, want []AnchoredPublishedRange
	}{
		"the turn goes on":                    {before: two, next: timedMoveBody("a1 a2 a3", "b1 b2 b3 b4", "c1+"), stored: list(open(0, 2), open(3, 4)), want: list(open(0, 2), open(3, 4))},
		"the commits are not told any more":   {before: two, next: timedMoveBody("a1 a2 a3 b1 b2 c1 c2+"), stored: list(open(0, 2), open(3, 4)), want: list(open(0, 2), open(3, 4))},
		"and the last turn went on":           {before: two, next: timedMoveBody("a1 a2 a3 b1 b2 b3 c1 c2+"), stored: list(open(3, 4)), want: list(open(3, 4))},
		"a later commit has them":             {before: two, next: timedMoveBody("a1 a2 a3 b1 b2 c1 c2"), stored: list(open(0, 2)), want: list(open(0, 2))},
		"another commit in the turn":          {before: two, next: timedMoveBody("a1 a2 a3", "b1", "b2 b3"), stored: list(open(3, 4)), want: list(open(3, 4))},
		"open in part, and it goes on":        {before: timedMoveBody("a1 a2 a3 b1 b2+"), next: timedMoveBody("a1 a2 a3 b1 b2 b3 c1+"), stored: list(open(0, 1), open(0, 3)), want: list(open(0, 1), open(0, 3))},
		"open in part, and others before":     {before: timedMoveBody("a1 a2 a3 b1 b2+"), next: copied(timedMoveBody("x1 a1 a2 a3 b1 b2 b3 c1+"), -1), stored: list(open(0, 2)), want: list(open(1, 3))},
		"others before, no commit told":       {before: two, next: timedMoveBody("x1 a1 a2 a3 b1 b2 b3 c1+"), stored: list(open(0, 2), open(3, 4)), want: list()},
		"records changed hands":               {before: two, next: copied(timedMoveBody("a1 a2 a3 b1 b2 c1 c2+"), 1), stored: list(open(0, 2), open(3, 4)), want: list()},
		"between two of its turns":            {before: timedMoveBody("a1 a2 a3 b1 b2+"), next: copied(timedMoveBody("a1 a2 a3 b1 b2 c1 c2+"), 1), stored: list(open(0, 4)), want: list(open(0, 2))},
		"no times":                            {before: moveBody("a1 a2 a3", "b1 b2"), next: moveBody("a1 a2 a3 b1 b2 c1 c2+"), stored: list(open(0, 2)), want: list()},
		"no times of the next":                {before: two, next: moveBody("a1 a2 a3 b1 b2 c1 c2+"), stored: list(open(0, 2)), want: list()},
		"fewer than there were":               {before: two, next: timedMoveBody("a1 a2 a3 c1+"), stored: list(open(0, 2), open(3, 4)), want: list()},
		"others came for the last":            {before: two, next: timedMoveBody("a1 a2 a3 c1 c2 c3+"), stored: list(open(0, 2), open(3, 4)), want: list(open(0, 2))},
		"others came between":                 {before: timedMoveBody("a1 a2 a3 c1 c2"), next: timedMoveBody("a1 a2 a3 b1 b2", "c1 c2 c3"), stored: list(open(0, 4)), want: list()},
		"others came for the first":           {before: timedMoveBody("a1 a2 a3 c1 c2"), next: timedMoveBody("a1 b1 c1 c2 u1 u2+"), stored: list(open(0, 4)), want: list()},
		"a newer cxt reads other events":      {before: two, next: newer(timedMoveBody("a1 a2 a3 b1 b2 c1 c2+")), stored: list(open(0, 2), open(3, 4)), want: list(events(open(0, 2), 0, 9), events(open(3, 4), 9, 6))},
		"and says of no turn where it begins": {before: two, next: newer(timedMoveBody("a1 a2 a3", "b1 b2 b3")), stored: list(open(0, 2), open(3, 4)), want: list(events(open(0, 2), 0, 9), events(open(3, 4), 9, 0))},
		"the conversation comes later":        {before: silent(timedMoveBody("a1 a2 a3", "b1 b2")), next: timedMoveBody("a1 a2 a3 b1 b2 c1 c2+"), stored: list(events(open(0, 2), 0, 0), events(open(3, 4), 0, 0)), want: list(open(0, 2), open(3, 4))},
	} {
		move := AnchoredMoveBetween(test.before, test.next)
		if got := move.Ranges(test.stored, test.next); len(got) != len(test.want) || len(got) > 0 && !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, test.want)
		}
	}
}

// Whether every record kept its position is told by the same places.
func TestWhetherEveryRecordStaysWhereItWas(t *testing.T) {
	before := timedMoveBody("a1 a2 a3", "b1 b2", "c1 c2+")
	for name, test := range map[string]struct {
		next AnchoredSessionBody
		want bool
	}{
		"the same report":                     {before, true},
		"it goes on":                          {timedMoveBody("a1 a2 a3", "b1 b2", "c1 c2 c3 u1+"), true},
		"no commit is told any more":          {timedMoveBody("a1 a2 a3 b1 b2 c1 c2 c3 u1+"), true},
		"a record before":                     {timedMoveBody("x1 a1 a2 a3", "b1 b2", "c1 c2+"), false},
		"a record between":                    {timedMoveBody("a1 a2 a3", "b1 b2 b3", "c1 c2+"), false},
		"the last is gone":                    {timedMoveBody("a1 a2 a3", "b1 b2", "c1+"), false},
		"another first record, as many":       {timedMoveBody("x1 a2 a3", "b1 b2", "c1 c2+"), false},
		"a report without times that goes on": {moveBody("a1 a2 a3", "b1 b2", "c1 c2 c3+"), false},
		"no record at all":                    {AnchoredSessionBody{}, false},
	} {
		if got := AnchoredMoveBetween(before, test.next).Stays(); got != test.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if !AnchoredMoveBetween(AnchoredSessionBody{}, before).Stays() {
		t.Error("the first records of a session are at other positions than before")
	}
}

// A message that waited for a turn to end has an earlier time than the last
// record of that turn, and begins the next one all the same.
func TestATurnBegunByAMessageThatWaitedHidesNothing(t *testing.T) {
	before, next := timedMoveBody("a1 a2 a3"), timedMoveBody("a1 a2 a3 b1 b2+")
	waited := before.Segments[0].EndedAt.Add(-time.Second)
	next.Uncommitted.Turns[1].StartedAt = &waited
	if !AnchoredMoveBetween(before, next).Stays() {
		t.Error("the records of the turn before it are not found")
	}
}

// The events of a record can become more or fewer when the conversation is
// read by a newer cxt: a whole segment keeps being open, and a part of one,
// whose events nothing places any more, closes.
func TestOpenRangesFollowTheirEvents(t *testing.T) {
	before, next := moveBody("a1 a2", "b1 b2", "c1+"), moveBody("a1 a2", "b1 b2", "c1+")
	next.Segments[0].Events, next.Segments[1].FirstEvent, next.Uncommitted.FirstEvent, next.Content.Events = 5, 5, 9, 11
	move := AnchoredMoveBetween(before, next)
	stored := []AnchoredPublishedRange{{LastOrdinal: 1, Events: 4}, {FirstOrdinal: 1, LastOrdinal: 1, FirstEvent: 2, Events: 2}, {FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 4, Events: 4}, {LastOrdinal: 3}}
	want := []AnchoredPublishedRange{{LastOrdinal: 1, Events: 5}, {FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 5, Events: 4}, {FirstOrdinal: 2, LastOrdinal: 3}}
	if got := move.Ranges(stored, next); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if point, placed := move.Point(1); !placed || point != 1 {
		t.Errorf("a record is at %d, %v", point, placed)
	}
}

// A spawned range opened the session as a whole: while the report names the
// point it opened at, it stays however the session goes on, as far as there
// are records. Of a session spawned elsewhere, or nowhere that is known, the
// records it had stay open. A range that stands for none is not taken along.
func TestASpawnedRangeStaysAsFarAsThereAreRecords(t *testing.T) {
	spawned := func(first, last int) AnchoredPublishedRange {
		return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: 2 * first, Events: 2 * (last - first + 1), By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "p", AtRecord: "p1"}}
	}
	before := timedMoveBody("a1 a2 a3 a4 a5 a6+")
	none := StoredRanges(nil, []AnchoredPublishedRange{{At: time.Now()}})[0]
	for name, test := range map[string]struct {
		next     AnchoredSessionBody
		point    string
		from, to int
	}{
		"it goes on":                         {timedMoveBody("a1 a2 a3 a4 a5 a6 a7+"), "p1", 0, 5},
		"records before":                     {timedMoveBody("x1 a1 a2 a3 a4 a5 a6+"), "p1", 0, 5},
		"fewer records":                      {timedMoveBody("a1 a2 a3+"), "p1", 0, 2},
		"without a record at all":            {AnchoredSessionBody{}, "p1", 0, -1},
		"it goes on, spawned elsewhere":      {timedMoveBody("a1 a2 a3 a4 a5 a6 a7+"), "p2", 0, 5},
		"records before, spawned elsewhere":  {timedMoveBody("x1 x2 a1 a2 a3 a4 a5 a6+"), "p2", 2, 7},
		"records before, and no point known": {timedMoveBody("x1 x2 a1 a2 a3 a4 a5 a6+"), "", 2, 7},
	} {
		test.next.Parent = "p"
		if test.point != "" {
			test.next.Spawn = &AnchoredSpawn{AtRecord: test.point}
		}
		var want []AnchoredPublishedRange
		if test.from <= test.to {
			want = []AnchoredPublishedRange{spawned(test.from, test.to)}
		}
		if got := AnchoredMoveBetween(before, test.next).Ranges([]AnchoredPublishedRange{none, spawned(0, 5)}, test.next); !slices.Equal(got, want) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
}

// The points of the parent that a session it spawned names move with the
// parent's records: the one its report names, and those it was opened at.
func TestSpawnPointsMoveWithTheParent(t *testing.T) {
	// x1 is found before the others, w1 between them, and c1 is gone.
	move := AnchoredMoveBetween(moveBody("a1 a2", "b1 b2", "c1 c2", "u1 u2+"), moveBody("x1 a1 a2", "b1 b2", "c2", "u1 u2 u3+"))
	spawned := func(parent, record string, at int) AnchoredPublishedRange {
		return AnchoredPublishedRange{LastOrdinal: 3, By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: parent, AtRecord: record, AtOrdinal: at}}
	}
	stored := []AnchoredPublishedRange{spawned("p", "b2", 3), spawned("p", "a2", 1), spawned("p", "b1", 2), spawned("p", "", 0), spawned("q", "b2", 3)}
	others := func(ranges ...AnchoredPublishedRange) []AnchoredPublishedRange {
		return append(ranges, spawned("p", "b1", 3), spawned("p", "", 0), spawned("q", "b2", 3))
	}
	for name, test := range map[string]struct {
		record                  string
		at                      int
		counted, another, known bool
		want                    int
		left                    []AnchoredPublishedRange
	}{
		"sent before the report replaced":                   {"b2", 3, true, false, true, 4, others(spawned("p", "b2", 4))},
		"and its record is nowhere":                         {"c1", 4, true, false, false, 0, others(spawned("p", "b2", 4))},
		"and what it was opened at goes with it":            {"a2", 1, true, false, false, 0, others(spawned("p", "b2", 4))},
		"sent after it, or together with the next":          {"b2", 3, false, false, false, 0, others()},
		"together with the next, as no record was there":    {"u3", 8, false, false, true, 8, others(spawned("p", "b2", 4))},
		"by another account, whose report nobody changes":   {"b2", 3, true, true, true, 3, others(spawned("p", "b2", 3))},
		"of another account, and what it was opened at too": {"b9", 3, false, true, true, 3, others(spawned("p", "b2", 4))},
	} {
		child := AnchoredSessionBody{Parent: "p", Spawn: &AnchoredSpawn{AtRecord: test.record, AtOrdinal: test.at}}
		got, left := move.Spawned(child, stored, test.counted, !test.another)
		if child.Spawn.AtOrdinal != test.at || (got.Spawn != nil) != test.known || got.Spawn != nil && got.Spawn.AtOrdinal != test.want {
			t.Errorf("%s: its report names %+v", name, got.Spawn)
		}
		if !reflect.DeepEqual(left, test.left) {
			t.Errorf("%s: opened at\n %+v\nwant %+v", name, left, test.left)
		}
	}
	// Its records stay, and so does the point for whichever report it was.
	move = AnchoredMoveBetween(moveBody("a1 a2", "b1 b2"), moveBody("a1 a2", "x1", "b1 b2"))
	child := AnchoredSessionBody{Parent: "p", Spawn: &AnchoredSpawn{AtRecord: "a2", AtOrdinal: 1}}
	if got, _ := move.Spawned(child, nil, false, true); got.Spawn == nil || *got.Spawn != *child.Spawn {
		t.Errorf("a point before what changed is at %+v", got.Spawn)
	}
	child = AnchoredSessionBody{Parent: "p", Spawn: &AnchoredSpawn{AtRecord: "b2", AtOrdinal: 5}}
	want := slices.Clone(stored)
	want[0].By.AtOrdinal = 5
	if got := child.NamedPoint(stored); !reflect.DeepEqual(got, want) || stored[0].By.AtOrdinal != 3 {
		t.Errorf("%+v, of %+v", got, stored)
	}
	left := StoredRanges(nil, stored)
	if len(left) != 1 || left[0].Honoured() || !left[0].StandsForNone() || ValidateAnchoredPublishedRanges([]AnchoredPublishedRange{{At: time.Now(), By: left[0].By}}) != nil {
		t.Errorf("with nothing left: %+v", left)
	}
	if (AnchoredPublishedRange{By: AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush, Branch: "main"}}).StandsForNone() || StoredRanges(nil, nil) != nil {
		t.Error("a range a branch push opened, or no range at all, is taken for closed ones")
	}
	if got := StoredRanges(make([]AnchoredPublishedRange, anchoredPublishedRangeLimit+3), nil); len(got) != anchoredPublishedRangeLimit {
		t.Errorf("%d ranges are stored", len(got))
	}
}
