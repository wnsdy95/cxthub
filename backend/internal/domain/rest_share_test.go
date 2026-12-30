package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

var restTestDay = time.Date(2027, 1, 8, 9, 0, 0, 0, time.UTC)

func restTestTime(minutes int) time.Time {
	return restTestDay.Add(time.Duration(minutes) * time.Minute)
}

func restTestPointer(minutes int) *time.Time {
	at := restTestTime(minutes)
	return &at
}

// restTestSession is a session of 60 records, one event each, one turn every
// ten records and every ten minutes. Two segments end at commits (records 20
// and 40), and the rest is not committed.
func restTestSession() AnchoredSession {
	body := AnchoredSessionBody{RuleVersion: AnchoredSessionRuleVersion, Scope: AnchoredScopeFolder, StartedAt: restTestPointer(0), EndedAt: restTestPointer(60), Records: 60, Commands: 6,
		Title:   &AnchoredSessionTitle{Text: "Round the totals", By: AnchoredTitleByTool, AtOrdinal: new(int)},
		Content: &AnchoredContent{Events: 60, Parts: []AnchoredContentPart{{Doc: HashContent([]byte("rest")), Events: 60}}}}
	origin := &AnchoredOrigin{Kind: AnchoredOriginLocal, Computer: "desk"}
	part := func(first, last int) AnchoredRange {
		return AnchoredRange{First: "f", Last: "l", FirstOrdinal: first, LastOrdinal: last, Commands: 2, StartedAt: restTestPointer(first), EndedAt: restTestPointer(last), FirstEvent: first, Events: last - first + 1}
	}
	for index, letter := range []string{"a", "b"} {
		body.Segments = append(body.Segments, AnchoredSegment{AnchoredRange: part(index*20, index*20+19), Origin: origin,
			Commits: []AnchoredCommit{{SHA: anchoredTestSHA(letter), Rule: AnchoredLinkPrintedNumber, Subject: "commit " + letter, AuthorEmail: "mina@example.test", CreatedAt: restTestPointer(index*20 + 19)}}})
	}
	body.Uncommitted = &AnchoredUncommitted{AnchoredRange: part(40, 59), Origin: origin, Places: []AnchoredPlace{{Worktree: "app", Branch: "rounding", Rule: AnchoredPlaceRecorded}},
		Turns: []AnchoredTurnMark{{FirstOrdinal: 40, FirstEvent: 40}, {FirstOrdinal: 50, FirstEvent: 50}}}
	for turn := 0; turn < 6; turn++ {
		body.Said = append(body.Said, AnchoredSaidMark{FirstOrdinal: turn * 10, FirstEvent: turn * 10, From: restTestTime(turn * 10)})
	}
	return AnchoredSession{RepoID: HashContent([]byte("repo")), Provider: ProviderClaude, SessionID: "session", Uploader: "mina", Revision: 1, CreatedAt: restTestTime(60), UpdatedAt: restTestTime(60), Body: body}
}

func restTestPushed(first, last int) AnchoredPublishedRange {
	return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: first, Events: last - first + 1, At: restTestDay, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("a")}}
}

func TestThePieceBeginsAtTheFirstMarkThatIsLateEnough(t *testing.T) {
	if err := restTestSession().Body.Validate(); err != nil {
		t.Fatal(err)
	}
	spawned := func(s *AnchoredSession) {
		s.Body.Sub, s.Body.Parent, s.Body.Spawn = true, "parent", &AnchoredSpawn{AtRecord: "p", AtOrdinal: 7, Rule: AnchoredSpawnToolCall}
	}
	for name, c := range map[string]struct {
		since       int
		change      func(*AnchoredSession)
		open        []AnchoredPublishedRange
		parentShown func(string, int) bool
		want        *AnchoredPiece
	}{
		"a turn that began before the switch":          {since: 21, want: &AnchoredPiece{Since: restTestTime(30), FirstOrdinal: 30, FirstEvent: 30, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"a turn that began with the switch":            {since: 30, want: &AnchoredPiece{Since: restTestTime(30), FirstOrdinal: 30, FirstEvent: 30, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"nothing since the switch":                     {since: 51},
		"no marks, as of an older cxt":                 {since: 0, change: func(s *AnchoredSession) { s.Body.Said = nil }},
		"an unknown turn after the new ones":           {since: 0, change: func(s *AnchoredSession) { s.Body.Said = s.Body.Said[5:] }, want: &AnchoredPiece{Since: restTestTime(50), FirstOrdinal: 50, FirstEvent: 50, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"no end, so no clock to compare":               {since: 0, change: func(s *AnchoredSession) { s.Body.EndedAt = nil }},
		"a clock 25 minutes ahead":                     {since: 10, change: func(s *AnchoredSession) { s.UpdatedAt = restTestTime(35) }, want: &AnchoredPiece{Since: restTestTime(40), FirstOrdinal: 40, FirstEvent: 40, LastTurnEvent: 50, LastAt: restTestTime(35)}},
		"a report sent long after its end":             {since: 10, change: func(s *AnchoredSession) { s.UpdatedAt = restTestTime(600) }, want: &AnchoredPiece{Since: restTestTime(10), FirstOrdinal: 10, FirstEvent: 10, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"sent again when its clock no longer shows it": {since: 10, change: func(s *AnchoredSession) { s.UpdatedAt, s.ClockAhead = restTestTime(600), 25*time.Minute }, want: &AnchoredPiece{Since: restTestTime(40), FirstOrdinal: 40, FirstEvent: 40, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"a clock further ahead than before":            {since: 10, change: func(s *AnchoredSession) { s.UpdatedAt, s.ClockAhead = restTestTime(35), 5*time.Minute }, want: &AnchoredPiece{Since: restTestTime(40), FirstOrdinal: 40, FirstEvent: 40, LastTurnEvent: 50, LastAt: restTestTime(35)}},
		"its beginning pushed":                         {since: 0, open: []AnchoredPublishedRange{restTestPushed(0, 19)}, want: &AnchoredPiece{Since: restTestTime(20), FirstOrdinal: 20, FirstEvent: 20, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"pushed up to the middle of a turn":            {since: 0, open: []AnchoredPublishedRange{restTestPushed(0, 24)}, want: &AnchoredPiece{Since: restTestTime(20), FirstOrdinal: 25, FirstEvent: 25, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"all but its beginning pushed":                 {since: 10, open: []AnchoredPublishedRange{restTestPushed(20, 59)}, want: &AnchoredPiece{Since: restTestTime(10), FirstOrdinal: 10, FirstEvent: 10, LastTurnEvent: 10, LastAt: restTestTime(60)}},
		"all of it pushed":                             {since: 10, open: []AnchoredPublishedRange{restTestPushed(0, 59)}},
		"spawned where the reader reads":               {since: 30, change: spawned, parentShown: func(p string, at int) bool { return p == "parent" && at == 7 }, want: &AnchoredPiece{Since: restTestTime(30), FirstOrdinal: 30, FirstEvent: 30, LastTurnEvent: 50, LastAt: restTestTime(60)}},
		"spawned where the reader does not":            {since: 30, change: spawned, parentShown: func(string, int) bool { return false }},
		"spawned, and nobody can say":                  {since: 30, change: spawned},
		"spawned at an unknown place":                  {since: 30, change: func(s *AnchoredSession) { spawned(s); s.Body.Spawn = nil }, parentShown: func(string, int) bool { return true }},
		"spawned by an unknown session":                {since: 30, change: func(s *AnchoredSession) { s.Body.Sub = true }, parentShown: func(string, int) bool { return true }},
		"a newest turn that has no event":              {since: 30, change: func(s *AnchoredSession) { s.Body.Said[5].FirstEvent, s.Body.Uncommitted.Turns[1].FirstEvent = 60, 60 }, want: &AnchoredPiece{Since: restTestTime(30), FirstOrdinal: 30, FirstEvent: 30, LastTurnEvent: 40, LastAt: restTestTime(60)}},
	} {
		session := restTestSession()
		if c.change != nil {
			c.change(&session)
		}
		if got := session.PieceSince(restTestTime(c.since), c.open, c.parentShown); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	if got := restTestSession().PieceSince(time.Time{}, nil, nil); got != nil {
		t.Errorf("without a moment: %+v", got)
	}
}

func TestSummariesAndWhatEverybodyReadsAreNoPartOfTheSpans(t *testing.T) {
	session := restTestSession()
	open := []AnchoredPublishedRange{restTestPushed(20, 39)}
	piece := session.PieceSince(restTestTime(10), open, nil)
	if got := piece.Spans(session.Body, open, []int{3, 12, 30, 40, 59}); !reflect.DeepEqual(got, [][2]int{{10, 12}, {13, 20}, {41, 59}}) {
		t.Errorf("%v", got)
	}
	if got := piece.Spans(session.Body, nil, nil); !reflect.DeepEqual(got, [][2]int{{10, 60}}) {
		t.Errorf("%v", got)
	}
	session.Body.Content = nil
	if got := piece.Spans(session.Body, nil, nil); len(got) != 0 {
		t.Errorf("a report without a conversation: %v", got)
	}
}

// What a teammate's view says of each part, and what it leaves out.
func TestATeammateReadsThePieceAndIsToldWhichPartsItIs(t *testing.T) {
	session := restTestSession()
	view := func(since int, open ...AnchoredPublishedRange) AnchoredSessionBody {
		t.Helper()
		got, shown := session.TeammateView(open, session.PieceSince(restTestTime(since), open, nil))
		if !shown {
			t.Fatal("nothing is shown")
		}
		return got.Body
	}
	hidden := AnchoredSegment{Commits: []AnchoredCommit{}, Hidden: true}

	// The piece begins in the second segment: the first stays hidden, of the
	// second only the end is given.
	got := view(25)
	last := 50
	want := &AnchoredShown{Since: restTestTime(30), FirstEvent: 30, LastTurnEvent: &last}
	if !reflect.DeepEqual(got.Shown, want) || got.Title != nil || !got.StartedAt.Equal(restTestTime(30)) || got.Records != 30 || got.Commands != 0 || got.EndedAt != nil {
		t.Errorf("%+v", got)
	}
	if !reflect.DeepEqual(got.Segments[0], hidden) {
		t.Errorf("before the piece: %+v", got.Segments[0])
	}
	second := got.Segments[1]
	if !reflect.DeepEqual(second.AnchoredRange, AnchoredRange{Last: "l", FirstOrdinal: 30, LastOrdinal: 39, StartedAt: restTestPointer(30), EndedAt: restTestPointer(39), FirstEvent: 30, Events: 10}) ||
		!second.MembersOnly || !second.BeforeHidden || second.Hidden || second.Origin != nil {
		t.Errorf("the end of a segment: %+v", second)
	}
	if commit := second.Commits[0]; commit.SHA != anchoredTestSHA("b") || commit.Subject != "commit b" || commit.AuthorEmail != "" {
		t.Errorf("its commit: %+v", commit)
	}
	// What follows it is shown as a whole, as a part everybody reads is.
	rest := got.Uncommitted
	if !rest.MembersOnly || rest.BeforeHidden || rest.Partial || rest.Commands != 2 || rest.Origin.Kind != AnchoredOriginLocal || rest.Origin.Computer != "" ||
		!reflect.DeepEqual(rest.Places, []AnchoredPlace{{Branch: "rounding", Rule: AnchoredPlaceRecorded}}) || rest.Turns != nil {
		t.Errorf("the rest: %+v", rest)
	}

	// The piece begins in the rest: no branch, no command and no place of work.
	got = view(45)
	if rest := got.Uncommitted; !reflect.DeepEqual(*rest, AnchoredUncommitted{AnchoredRange: AnchoredRange{Last: "l", FirstOrdinal: 50, LastOrdinal: 59, StartedAt: restTestPointer(50), EndedAt: restTestPointer(59), FirstEvent: 50, Events: 10},
		Places: []AnchoredPlace{}, MembersOnly: true, BeforeHidden: true}) {
		t.Errorf("the end of the rest: %+v", rest)
	}

	// What everybody reads keeps its form; its title comes with it.
	got = view(45, restTestPushed(0, 19))
	if first := got.Segments[0]; first.MembersOnly || first.BeforeHidden || first.Commands != 2 || got.Title == nil || !got.StartedAt.Equal(restTestTime(0)) || !reflect.DeepEqual(got.Segments[1], hidden) {
		t.Errorf("a pushed segment beside the piece: %+v", got)
	}

	// Everybody reads the beginning of the rest, and the piece begins later.
	got = view(45, restTestPushed(40, 43))
	if rest := got.Uncommitted; !rest.Partial || !rest.MembersOnly || rest.BeforeHidden || rest.LastOrdinal != 43 || got.Shown.FirstEvent != 50 {
		t.Errorf("a gap in the rest: %+v %+v", rest, got.Shown)
	}
	// Without a gap the rest is one part.
	got = view(45, restTestPushed(40, 49))
	if rest := got.Uncommitted; rest.Partial || !rest.MembersOnly || rest.BeforeHidden || rest.FirstOrdinal != 40 || rest.LastOrdinal != 59 || got.Records != 20 {
		t.Errorf("no gap in the rest: %+v", rest)
	}

	// Without a piece the view is the one everybody gets.
	open := []AnchoredPublishedRange{restTestPushed(0, 19)}
	everybody, _ := session.OpenView(open)
	if teammate, _ := session.TeammateView(open, nil); !reflect.DeepEqual(teammate, everybody) {
		t.Errorf("without a piece: %+v", teammate)
	}
	if _, shown := session.TeammateView(nil, nil); shown {
		t.Error("nothing open and no piece, and a view is given")
	}

	list, ok := session.TeammateSummary(open, session.PieceSince(restTestTime(25), open, nil))
	if !ok || !list.Shared || len(list.Commits) != 2 || list.Commits[0].MembersOnly || !list.Commits[1].MembersOnly || list.Commits[1].Origin != nil ||
		!list.Uncommitted.MembersOnly || !reflect.DeepEqual(list.Shown, want) {
		t.Errorf("in a list: %+v", list)
	}
}

// Whatever is pushed and whenever it was turned on, a teammate's view and the
// spans hold no record and no event that is neither open nor known to be new.
func TestThePieceNeverReachesBeforeTheSwitch(t *testing.T) {
	random := rand.New(rand.NewSource(240))
	for round := 0; round < 4000; round++ {
		session := restTestSession()
		session.Body.Said = session.Body.Said[random.Intn(6):]
		session.UpdatedAt = restTestTime(60 + random.Intn(40) - 20)
		session.ClockAhead = time.Duration(random.Intn(20)) * time.Minute
		ahead := max(session.ClockAhead, restTestTime(60).Sub(session.UpdatedAt))
		since := random.Intn(70)
		var open []AnchoredPublishedRange
		read := map[int]bool{}
		for n := random.Intn(3); n > 0; n-- {
			first := random.Intn(60)
			last := first + random.Intn(60-first)
			open = append(open, restTestPushed(first, last))
			for at := first; at <= last; at++ {
				read[at] = true
			}
		}
		begin := 60
		for _, mark := range session.Body.Said {
			if !mark.From.Before(restTestTime(since).Add(ahead)) {
				begin = min(begin, mark.FirstOrdinal)
			}
		}
		mayRead := func(at int) bool { return read[at] || at >= begin }
		piece := session.PieceSince(restTestTime(since), open, nil)
		view, shown := session.TeammateView(open, piece)
		check := func(what string, part AnchoredRange) {
			for at := part.FirstOrdinal; at <= part.LastOrdinal; at++ {
				if !mayRead(at) {
					t.Fatalf("round %d: %s gives record %d; open %v, piece %+v", round, what, at, open, piece)
				}
			}
			for at := part.FirstEvent; at < part.FirstEvent+part.Events; at++ {
				if !mayRead(at) {
					t.Fatalf("round %d: %s gives event %d; open %v, piece %+v", round, what, at, open, piece)
				}
			}
		}
		if shown {
			for _, segment := range view.Body.Segments {
				if !segment.Hidden {
					check("a segment", segment.AnchoredRange)
				}
			}
			if view.Body.Uncommitted != nil {
				check("the rest", view.Body.Uncommitted.AnchoredRange)
			}
		}
		if piece == nil {
			for at := begin; at < 60; at++ {
				if !read[at] {
					t.Fatalf("round %d: record %d is shown and there is no piece", round, at)
				}
			}
			continue
		}
		given := map[int]bool{}
		for _, span := range piece.Spans(session.Body, open, nil) {
			for at := span[0]; at < span[1]; at++ {
				given[at] = true
			}
		}
		for at := 0; at < 60; at++ {
			if want := at >= begin && !read[at]; given[at] != want {
				t.Fatalf("round %d: event %d given %t, want %t; open %v, piece %+v", round, at, given[at], want, open, piece)
			}
		}
		if at := piece.LastTurnEvent; !given[at] {
			t.Fatalf("round %d: the last turn begins at %d, which is not given", round, at)
		}
	}
}

func TestAReportDoesNotSayWhoReadsIt(t *testing.T) {
	for name, change := range map[string]func(*AnchoredSessionBody){
		"a segment for members":           func(b *AnchoredSessionBody) { b.Segments[0].MembersOnly = true },
		"a segment with a hidden start":   func(b *AnchoredSessionBody) { b.Segments[0].BeforeHidden = true },
		"a rest for members":              func(b *AnchoredSessionBody) { b.Uncommitted.MembersOnly = true },
		"a rest with a hidden start":      func(b *AnchoredSessionBody) { b.Uncommitted.BeforeHidden = true },
		"what teammates read of a report": func(b *AnchoredSessionBody) { b.Shown = &AnchoredShown{Since: restTestDay} },
	} {
		body := restTestSession().Body
		change(&body)
		if err := body.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestARestShareTellsItsState(t *testing.T) {
	share := RestShare{RepoID: HashContent([]byte("repo")), Account: "mina", Since: restTestDay}
	ended := share
	ended.EndedAt = restTestPointer(5)
	var none *RestShare
	for want, state := range map[string]RestShareState{
		`{"on":false}`: none.State(),
		`{"on":true,"since":"2027-01-08T09:00:00Z"}`:     share.State(),
		`{"on":false,"ended_at":"2027-01-08T09:05:00Z"}`: ended.State(),
	} {
		if got, err := json.Marshal(state); err != nil || string(got) != want {
			t.Errorf("%s %v, want %s", got, err, want)
		}
	}
	for name, change := range map[string]func(*RestShare){
		"without an account": func(s *RestShare) { s.Account = "" },
		"without a time":     func(s *RestShare) { s.Since = time.Time{} },
		"without an address": func(s *RestShare) { s.RepoID = "repo" },
		"ended at no time":   func(s *RestShare) { s.EndedAt = new(time.Time) },
	} {
		bad := share
		change(&bad)
		if err := bad.Validate(); err == nil {
			t.Errorf("a share %s was accepted", name)
		}
	}
	if err := ended.Validate(); err != nil {
		t.Error(err)
	}
}

// A conversation can carry a summary of what was said before it without the
// mark of one, when the report was made by an older CLI: the line it opens
// with tells.
func TestAnEventThatRetellsWhatWasSaidBeforeIsKnown(t *testing.T) {
	for name, test := range map[string]struct {
		event   string
		retells bool
	}{
		"a message":            {`{"seq":0,"kind":"message","role":"user","blocks":[{"kind":"text","text":"Go on with the lexer."}]}`, false},
		"a compaction":         {`{"seq":0,"kind":"compaction","summary":"The old plan."}`, true},
		"a flagged summary":    {`{"seq":0,"kind":"message","role":"user","compact_summary":true,"blocks":[{"kind":"text","text":"The old plan."}]}`, true},
		"one without its flag": {`{"seq":0,"kind":"message","role":"user","blocks":[{"kind":"text","text":" "},{"kind":"text","text":"\n` + providerContinuationPrefix + `. The old plan."}]}`, true},
		"one quoted later on":  {`{"seq":0,"kind":"message","role":"assistant","blocks":[{"kind":"text","text":"It begins with: ` + providerContinuationPrefix + `"}]}`, false},
		"one in escapes":       {`{"seq":0,"kind":"message","role":"user","blocks":[{"kind":"text","text":"\u0` + fmt.Sprintf("%03x", providerContinuationPrefix[0]) + providerContinuationPrefix[1:] + `. The old plan."}]}`, true},
		"one cxt put there":    {`{"seq":0,"kind":"message","role":"user","blocks":[{"kind":"text","text":"` + branchSeedSummaryPrefix + ` the old plan."}]}`, true},
		"a tool call":          {`{"seq":0,"kind":"tool_call","tool_name":"Bash"}`, false},
	} {
		raw := []byte(test.event)
		entry, err := docRangeEntry(0, 0, raw, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if retells, err := RetellsConversation(raw, entry); err != nil || retells != test.retells {
			t.Errorf("%s: %v %v", name, retells, err)
		}
		if test.retells && !MayRetellConversation(raw) {
			t.Errorf("%s: it is passed over", name)
		}
	}
	for _, raw := range []string{`{"seq":0,"kind":"message","role":"user","blocks":[{"kind":"text","text":"Compaction: a \u003c b \u0026 c\u0007"}]}`, `{"seq":0,"kind":"tool_call","tool_name":"Bash"}`} {
		if MayRetellConversation([]byte(raw)) {
			t.Errorf("%s is decoded for nothing", raw)
		}
	}
	if _, err := RetellsConversation([]byte(`{`), DocRangeEntry{Kind: EventMessage}); err == nil {
		t.Error("an event that cannot be read is said to retell nothing")
	}
}

func TestThePieceIsAddedToWhatEverybodyReads(t *testing.T) {
	piece := AnchoredPiece{Since: restTestTime(30), FirstOrdinal: 30, FirstEvent: 30, LastTurnEvent: 50}
	access := AnchoredContentAccess{Events: 60, Open: [][2]int{{0, 10}, {40, 45}}}
	got := access.WithPiece(piece, [][2]int{{30, 40}, {45, 50}, {52, 60}})
	if !reflect.DeepEqual(got.Open, [][2]int{{0, 10}, {30, 50}, {52, 60}}) {
		t.Errorf("open: %v", got.Open)
	}
	if got.Shown == nil || got.Shown.FirstEvent != 30 || !reflect.DeepEqual(got.Shown.Open, [][2]int{{30, 40}, {45, 50}, {52, 60}}) {
		t.Errorf("shown: %+v", got.Shown)
	}
	if !reflect.DeepEqual(access.Open, [][2]int{{0, 10}, {40, 45}}) || access.Shown != nil {
		t.Errorf("the first is changed: %+v", access)
	}
}
