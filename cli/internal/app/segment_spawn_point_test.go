package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// spawnedSession is a session another one spawned at one of its records.
func spawnedSession(id, parent, at string, items ...domain.RecordedItem) domain.RecordedSession {
	session := guardSessionOf(id, items...)
	session.Sub, session.Parent, session.SpawnItem, session.SpawnCall = true, parent, at, "call-1"
	return session
}

func spawnItem(id string, second int) domain.RecordedItem {
	return domain.RecordedItem{ID: id, Turn: "t-" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
}

// spawnHeld is the spawn point the server holds of a session.
func spawnHeld(held map[string]domain.AnchoredSessionStored, id string) string {
	spawn := held[id].Body.Spawn
	if spawn == nil {
		return "none"
	}
	return fmt.Sprintf("%s at %d", spawn.AtRecord, spawn.AtOrdinal)
}

func sentOrder(remote *segmentRemoteFake) string {
	var out []string
	for _, upload := range remote.uploads {
		out = append(out, upload.SessionID)
	}
	return strings.Join(out, " ")
}

// P was resumed as R, whose file holds all of P's records and started before
// it, so P counts as started with its last record: after the session it
// spawned. It goes up before that one all the same.
func TestASessionGoesUpBeforeTheOneItSpawned(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	own := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 40)}
	f.claude.batch.Sessions = []domain.RecordedSession{
		guardSessionOf("P", own...),
		guardSessionOf("R", append(append([]domain.RecordedItem{}, own...), spawnItem("r1", 50))...),
		spawnedSession("S", "P", "p2", spawnItem("s1", 12), spawnItem("s2", 13)),
	}
	if result := f.run(t); result.Stored != 3 || sentOrder(f.remote) != "P S R" || spawnHeld(held, "S") != "p2 at 1" {
		t.Fatalf("%+v sent %s, S spawned at %s", result, sentOrder(f.remote), spawnHeld(held, "S"))
	}
}

// The parent's file lost its beginning, so its report is held back and the
// server keeps the one with it. A position counted in the file as it is now
// is another record's there: the sub-session goes on with the point the
// server holds, and gets the new one once the parent's report has gone up.
func TestASubSessionKeepsItsPointWhileItsParentIsHeldBack(t *testing.T) {
	f, held, stored, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12), spawnItem("p4", 13), spawnItem("p5", 14)}
	child := []domain.RecordedItem{spawnItem("s1", 15)}
	put := func(items ...domain.RecordedItem) {
		f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", items...), spawnedSession("S", "P", "p5", child...)}
	}
	put(parent...)
	if result := f.run(t); result.Stored != 2 || spawnHeld(held, "S") != "p5 at 4" {
		t.Fatalf("first run: %+v S spawned at %s", result, spawnHeld(held, "S"))
	}
	put(parent[2:]...)
	if result := f.run(t); result.Protected != 1 || result.Unchanged != 1 || len(f.remote.uploads) != 0 {
		t.Fatalf("the parent held back, nothing else new: %+v sent %s", result, sentOrder(f.remote))
	}
	stored.asked = nil
	child = append(child, spawnItem("s2", 20))
	put(parent[2:]...)
	if result := f.run(t); result.Protected != 1 || result.Stored != 1 || held["S"].Body.Records != 2 || spawnHeld(held, "S") != "p5 at 4" {
		t.Fatalf("the sub-session went on: %+v S=%s spawned at %s", result, guardHeld(held, "S"), spawnHeld(held, "S"))
	}
	// A sub-session the server does not know yet goes up without a point.
	f.claude.batch.Sessions = append(f.claude.batch.Sessions, spawnedSession("N", "P", "p5", spawnItem("n1", 21)))
	if result := f.run(t); result.Protected != 1 || result.Stored != 1 || spawnHeld(held, "N") != "none" || held["N"].Body.Parent != "P" {
		t.Fatalf("a new sub-session: %+v N spawned at %s", result, spawnHeld(held, "N"))
	}
	if result := f.run(t); result.Stored != 0 || len(f.remote.uploads) != 0 {
		t.Fatalf("nothing new: %+v sent %s", result, sentOrder(f.remote))
	}
	// The file is whole again, with a record before the others.
	f.claude.batch.Sessions[0].Items = append([]domain.RecordedItem{spawnItem("p0", 9)}, parent...)
	if result := f.run(t); result.Protected != 0 || sentOrder(f.remote) != "P S N" || spawnHeld(held, "S") != "p5 at 5" || spawnHeld(held, "N") != "p5 at 5" {
		t.Fatalf("the parent is back: %+v sent %s, S spawned at %s, N at %s", result, sentOrder(f.remote), spawnHeld(held, "S"), spawnHeld(held, "N"))
	}
}

// A run for one sub-session does not send its parent. It names the point only
// where the report the server holds of the parent has the same record there.
func TestASubSessionSentAloneNamesItsPointOnlyWhereTheServerHasIt(t *testing.T) {
	ctx, key := context.Background(), domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "S"}
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12), spawnItem("p4", 13)}
	for name, test := range map[string]struct {
		before []domain.RecordedItem
		err    error
		want   string
	}{
		"the server holds no parent":          {nil, nil, "none"},
		"the parent as it is now":             {parent, nil, "p4 at 3"},
		"the parent before the point":         {parent[:3], nil, "none"},
		"the parent without its beginning":    {parent[1:], nil, "none"},
		"the parent's report cannot be read":  {parent, segmentUploadStatus(503), "none"},
		"the parent's report may not be read": {parent, segmentUploadStatus(403), "none"},
	} {
		f, held, stored, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
		if test.before != nil {
			f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", test.before...)}
			f.run(t)
		}
		f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", parent...), spawnedSession("S", "P", "p4", spawnItem("s1", 14))}
		stored.failFor = map[string]error{"P": test.err}
		result, err := f.service.PushSegmentsOf(ctx, "/work/app", []domain.SessionUploadKey{key})
		if err != nil || result.Stored != 1 || spawnHeld(held, "S") != test.want {
			t.Errorf("%s: %+v err=%v S spawned at %s, want %s", name, result, err, spawnHeld(held, "S"), test.want)
		}
	}
}

// The server refused the parent's new report and keeps the one before it,
// where the position is another record's or none.
func TestASubSessionOfARefusedParentNamesNoPoint(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12)}
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", parent[1:]...)}
	f.run(t)
	answer := f.remote.answer
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if upload.SessionID == "P" {
			return domain.AnchoredSessionReceipt{}, segmentUploadStatus(422)
		}
		return answer(upload)
	}
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", parent...), spawnedSession("S", "P", "p2", spawnItem("s1", 13))}
	if result := f.run(t); result.Refused != 1 || result.Stored != 1 || spawnHeld(held, "S") != "none" {
		t.Fatalf("the parent refused: %+v S spawned at %s", result, spawnHeld(held, "S"))
	}
	f.remote.answer = answer
	if result, err := f.service.PushSegments(context.Background(), "/work/app"); err != nil || result.Stored != 2 || spawnHeld(held, "S") != "p2 at 1" {
		t.Fatalf("the parent taken: %+v err=%v S spawned at %s", result, err, spawnHeld(held, "S"))
	}
}

// askingServer answers the reports of P as a server that no longer knows
// where in P the sessions named in lost were spawned: it takes the points out
// of the reports it holds, and asks for them once more.
func askingServer(f *collectorFixture, held map[string]domain.AnchoredSessionStored, lost *[]string) {
	answer := f.remote.answer
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		receipt, err := answer(upload)
		if err != nil || upload.SessionID != "P" {
			return receipt, err
		}
		for _, id := range *lost {
			if stored, ok := held[id]; ok {
				stored.Body.Spawn = nil
				stored.BodyHash = guardBodyHash(stored.Body)
				held[id] = stored
				receipt.SendAgain = append(receipt.SendAgain, id)
			}
		}
		return receipt, nil
	}
}

// The server asks for a sub-session once more when it takes its parent's
// report. It goes up in the same run, though it is what was last sent, or in
// the next one when the run ends before.
func TestASubSessionTheServerAsksForGoesUpOnceMore(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	lost := []string{"S"}
	askingServer(f, held, &lost)
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12)}
	put := func(items ...domain.RecordedItem) {
		f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", items...),
			spawnedSession("S", "P", "p2", spawnItem("s1", 14)), spawnedSession("T", "P", "p3", spawnItem("t1", 15))}
	}
	put(parent...)
	if result := f.run(t); result.Stored != 3 || sentOrder(f.remote) != "P S T" {
		t.Fatalf("first run: %+v sent %s", result, sentOrder(f.remote))
	}
	parent = append(parent, spawnItem("p4", 20))
	put(parent...)
	if result := f.run(t); result.Stored != 2 || result.Unchanged != 1 || sentOrder(f.remote) != "P S" || spawnHeld(held, "S") != "p2 at 1" {
		t.Fatalf("asked for S: %+v sent %s, S spawned at %s", result, sentOrder(f.remote), spawnHeld(held, "S"))
	}
	if result := f.run(t); result.Unchanged != 3 || len(f.remote.uploads) != 0 {
		t.Fatalf("nothing new: %+v sent %s", result, sentOrder(f.remote))
	}
	// The network is gone after P went up.
	answer := f.remote.answer
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if upload.SessionID == "S" {
			return domain.AnchoredSessionReceipt{}, segmentUploadStatus(503)
		}
		return answer(upload)
	}
	parent = append(parent, spawnItem("p5", 21))
	put(parent...)
	f.remote.uploads = nil
	if _, err := f.service.CollectSegments(context.Background(), "/work/app"); err == nil || spawnHeld(held, "S") != "none" {
		t.Fatalf("the run went on without the server: %v, S spawned at %s", err, spawnHeld(held, "S"))
	}
	f.remote.answer = answer
	if result := f.run(t); result.Stored != 1 || sentOrder(f.remote) != "S" || spawnHeld(held, "S") != "p2 at 1" {
		t.Fatalf("the next run: %+v sent %s, S spawned at %s", result, sentOrder(f.remote), spawnHeld(held, "S"))
	}
}

// A push of one session sends what the server asks for with it, and nothing
// else. What such a session would lose on the server is not dropped by it.
func TestAPushOfOneSessionSendsWhatTheServerAsksFor(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	ctx, lost := context.Background(), []string{"S", "T", "gone"}
	askingServer(f, held, &lost)
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12)}
	child := spawnedSession("T", "P", "p3", spawnItem("t1", 15), spawnItem("t2", 16))
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", parent...), spawnedSession("S", "P", "p2", spawnItem("s1", 14)), child}
	f.run(t)
	child.Items = child.Items[1:]
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", parent...), spawnedSession("S", "P", "p2", spawnItem("s1", 14)), child, spawnedSession("N", "P", "p3", spawnItem("n1", 17))}
	f.remote.uploads = nil
	result, err := f.service.PushSessionDroppingMissing(ctx, "/work/app", domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "P"})
	if err != nil || result.Stored != 2 || result.Protected != 1 || sentOrder(f.remote) != "P S" || spawnHeld(held, "S") != "p2 at 1" || held["T"].Body.Records != 2 {
		t.Fatalf("%+v err=%v sent %s, S spawned at %s, T has %d records", result, err, sentOrder(f.remote), spawnHeld(held, "S"), held["T"].Body.Records)
	}
}

// While its parent is held back, a sub-session that goes on names the point
// the server holds now, not the one it was last sent with: the server moved it
// with the parent's records, or took it out.
func TestASubSessionOfAHeldBackParentNamesThePointTheServerHolds(t *testing.T) {
	for want, moved := range map[string]*domain.AnchoredSpawn{"p5 at 7": {AtRecord: "p5", AtOrdinal: 7}, "none": nil} {
		f, held, stored, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
		parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12), spawnItem("p4", 13), spawnItem("p5", 14)}
		child := []domain.RecordedItem{spawnItem("s1", 15)}
		put := func(items ...domain.RecordedItem) {
			f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", items...), spawnedSession("S", "P", "p5", child...)}
		}
		put(parent...)
		f.run(t)
		session := held["S"]
		session.Body.Spawn = moved
		held["S"] = session
		put(parent[2:]...)
		if result := f.run(t); result.Protected != 1 || result.Unchanged != 1 || len(f.remote.uploads) != 0 {
			t.Fatalf("the parent held back, nothing else new: %+v sent %s", result, sentOrder(f.remote))
		}
		child = append(child, spawnItem("s2", 20))
		put(parent[2:]...)
		if result := f.run(t); result.Stored != 1 || held["S"].Body.Records != 2 || spawnHeld(held, "S") != want {
			t.Errorf("%+v S spawned at %s, want %s", result, spawnHeld(held, "S"), want)
		}
		stored.asked = nil
		if result := f.run(t); result.Stored != 0 || len(f.remote.uploads) != 0 || len(stored.asked) > 1 {
			t.Errorf("nothing new: %+v sent %s, reports read %v", result, sentOrder(f.remote), stored.asked)
		}
	}
}

// What the server asks for is looked at as if the run were for it. S went up
// with the records it copied, and R, which they are from, was removed since:
// the report S has on the server is read, and keeps them.
func TestWhatTheServerAsksForKeepsTheRecordsItHas(t *testing.T) {
	f, held, _, removals, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	lost := []string{"S"}
	copied := []domain.RecordedItem{spawnItem("r1", 5), spawnItem("r2", 6)}
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11)}
	child := spawnedSession("S", "P", "p2", append(append([]domain.RecordedItem{}, copied...), spawnItem("s1", 14))...)
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", parent...), child}
	if result := f.run(t); result.Stored != 2 || guardHeld(held, "S") != "3 r1..s1" {
		t.Fatalf("first run: %+v S=%s", result, guardHeld(held, "S"))
	}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "R", ByYou: false}}
	f.claude.batch.Sessions = append(f.claude.batch.Sessions, guardSessionOf("R", copied...))
	askingServer(f, held, &lost)
	f.remote.uploads = nil
	result, err := f.service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "P"}})
	if err != nil || result.Stored != 2 || sentOrder(f.remote) != "P S" || guardHeld(held, "S") != "3 r1..s1" || spawnHeld(held, "S") != "p2 at 1" {
		t.Fatalf("%+v err=%v sent %s, S=%s spawned at %s", result, err, sentOrder(f.remote), guardHeld(held, "S"), spawnHeld(held, "S"))
	}
}

// The parent's file lost the record the sub-session was spawned at, or every
// record from before it: read there, it was spawned at an earlier record or
// at none. While the parent is held back it keeps the point the server holds,
// also in a run a person asked for and in one for the sub-session alone, and
// though nothing of it changed.
func TestASubSessionKeepsItsPointWhenItsRecordIsGoneFromTheParent(t *testing.T) {
	ctx, key := context.Background(), domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "S"}
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12), spawnItem("p4", 20)}
	for name, left := range map[string][]domain.RecordedItem{"the record": {parent[0], parent[1]}, "the record, with a later one": {parent[0], parent[1], parent[3]}, "all before it": parent[3:]} {
		for kind, run := range map[string]func(*SegmentUploadService) (domain.SegmentPushResult, error){
			"an automatic run": func(s *SegmentUploadService) (domain.SegmentPushResult, error) {
				return s.CollectSegments(ctx, "/work/app")
			},
			"a push": func(s *SegmentUploadService) (domain.SegmentPushResult, error) {
				return s.PushSegments(ctx, "/work/app")
			},
			"a push of it alone": func(s *SegmentUploadService) (domain.SegmentPushResult, error) {
				return s.PushSegmentsOf(ctx, "/work/app", []domain.SessionUploadKey{key})
			},
		} {
			f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
			put := func(items ...domain.RecordedItem) {
				f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", items...), spawnedSession("S", "P", "p3", spawnItem("s1", 14))}
			}
			put(parent[:3]...)
			f.run(t)
			put(left...)
			f.now = f.now.Add(time.Minute)
			if _, err := run(f.service); err != nil || spawnHeld(held, "S") != "p3 at 2" || held["P"].Body.Records != 3 {
				t.Errorf("%s, %s: %v, S spawned at %s", name, kind, err, spawnHeld(held, "S"))
			}
		}
	}
}

// A point found by when the sub-session started is a guess, and the one the
// server holds moved with the parent's records since: a run for the
// sub-session alone, which does not send the parent, leaves that one.
func TestASubSessionSentAloneKeepsThePointOverOneFoundByItsStart(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	parent := guardSessionOf("P", spawnItem("p1", 10), spawnItem("p2", 12), spawnItem("p3", 14))
	put := func(items ...domain.RecordedItem) {
		child := spawnedSession("S", "P", "", items...)
		f.claude.batch.Sessions = []domain.RecordedSession{parent, child}
	}
	only := []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "S"}}
	f.claude.batch.Sessions = []domain.RecordedSession{parent}
	f.run(t)
	put(spawnItem("s2", 15))
	for _, step := range []struct {
		items []domain.RecordedItem
		want  int
	}{{[]domain.RecordedItem{spawnItem("s2", 15)}, 1}, {[]domain.RecordedItem{spawnItem("s1", 11), spawnItem("s2", 15)}, 2}} {
		put(step.items...)
		if result, err := f.service.PushSegmentsOf(context.Background(), "/work/app", only); err != nil || result.Stored != 1 || held["S"].Body.Records != step.want || spawnHeld(held, "S") != "p3 at 2" {
			t.Fatalf("%+v err=%v S=%s spawned at %s", result, err, guardHeld(held, "S"), spawnHeld(held, "S"))
		}
	}
	if result := f.run(t); result.Stored == 0 || spawnHeld(held, "S") != "p1 at 0" {
		t.Fatalf("with its parent: %+v S spawned at %s", result, spawnHeld(held, "S"))
	}
}

// Also a point found by the call that spawned the session is left alone in such
// a run once the server holds one: the parent's file may have lost a record
// before it while the commits made since hide that, and the automatic runs,
// which sent the right one before, would leave the wrong one there.
func TestASubSessionSentAloneLeavesThePointTheServerHolds(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12)}
	child := spawnedSession("S", "P", "p3", spawnItem("s1", 13))
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", parent...), child}
	if result := f.run(t); result.Stored != 2 || spawnHeld(held, "S") != "p3 at 2" {
		t.Fatalf("both sent: %+v S spawned at %s", result, spawnHeld(held, "S"))
	}
	sha := strings.Repeat("b", 40)
	f.git.records.Worktrees[0].Made = append(f.git.records.Worktrees[0].Made, domain.MadeCommit{SHA: sha, AtSec: collectorDay(15) / 1000})
	f.git.records.Commits = append(f.git.records.Commits, domain.RecordedCommit{SHA: sha, CreatedSec: collectorDay(15) / 1000, AuthoredSec: collectorDay(15) / 1000, AuthorEmail: "dev@example.test", Subject: "feat: second", OnBranch: true})
	commit := spawnItem("p4", 15)
	commit.Commands = []domain.RecordedCommand{{StartedMs: collectorDay(14), EndedMs: collectorDay(15), Folder: "/work/app", Tokens: []string{sha[:7]}}}
	short := guardSessionOf("P", parent[0], parent[2], commit)
	f.claude.batch.Sessions = []domain.RecordedSession{short, child}
	if result, err := f.service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "S"}}); err != nil || spawnHeld(held, "S") != "p3 at 2" {
		t.Fatalf("alone: %+v err=%v S spawned at %s", result, err, spawnHeld(held, "S"))
	}
}

// losingServer answers as askingServer does, and like a server knows a report
// it holds already: it stores nothing and asks for nothing. Of the reports of
// the sessions named in cut it takes the first, and the answer does not arrive.
func losingServer(f *collectorFixture, held map[string]domain.AnchoredSessionStored, lost *[]string, cut map[string]bool) {
	askingServer(f, held, lost)
	answer := f.remote.answer
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if before, ok := held[upload.SessionID]; ok && before.BodyHash == guardBodyHash(upload.Body) {
			return domain.AnchoredSessionReceipt{Revision: before.Revision, BodyHash: before.BodyHash}, nil
		}
		receipt, err := answer(upload)
		if cut[upload.SessionID] {
			delete(cut, upload.SessionID)
			return domain.AnchoredSessionReceipt{}, segmentUploadStatus(503)
		}
		return receipt, err
	}
}

// The server asks for a sub-session with the answer to its parent's report,
// and that answer is lost, or a person's push ends there. The next automatic
// run finds the parent's report on the server without knowing that it was
// sent: it sends the sub-sessions of it, and theirs, once more, and then no
// more.
func TestASubSessionGoesUpOnceMoreWhenTheAnswerWasLost(t *testing.T) {
	ctx, parentKey := context.Background(), []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "P"}}
	for name, run := range map[string]func(*SegmentUploadService) (domain.SegmentPushResult, error){
		"an automatic run": func(s *SegmentUploadService) (domain.SegmentPushResult, error) {
			return s.CollectSegments(ctx, "/work/app")
		},
		"a push": func(s *SegmentUploadService) (domain.SegmentPushResult, error) {
			return s.PushSegments(ctx, "/work/app")
		},
		"a push of the parent": func(s *SegmentUploadService) (domain.SegmentPushResult, error) {
			return s.PushSegmentsOf(ctx, "/work/app", parentKey)
		},
	} {
		f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
		var lost []string
		cut := map[string]bool{}
		losingServer(f, held, &lost, cut)
		parent := []domain.RecordedItem{spawnItem("p1", 10), spawnItem("p2", 11), spawnItem("p3", 12)}
		put := func(items ...domain.RecordedItem) {
			nested := spawnedSession("U", "S", "s1", spawnItem("u1", 16))
			f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", items...), spawnedSession("S", "P", "p2", spawnItem("s1", 14)), nested, guardSessionOf("Z", spawnItem("z1", 5))}
		}
		put(parent...)
		if result := f.run(t); result.Stored != 4 {
			t.Fatalf("%s: first run: %+v", name, result)
		}
		lost, cut["P"] = []string{"S"}, true
		put(append(parent, spawnItem("p4", 20))...)
		if _, err := run(f.service); err == nil || spawnHeld(held, "S") != "none" || held["P"].Body.Records != 4 {
			t.Fatalf("%s: the answer arrived: %v, S spawned at %s", name, err, spawnHeld(held, "S"))
		}
		lost = nil
		if result := f.run(t); result.Stored != 1 || sentOrder(f.remote) != "P S" || spawnHeld(held, "S") != "p2 at 1" {
			t.Errorf("%s: the next run: %+v sent %s, S spawned at %s", name, result, sentOrder(f.remote), spawnHeld(held, "S"))
		}
		if result := f.run(t); result.Unchanged != 4 || len(f.remote.uploads) != 0 {
			t.Errorf("%s: nothing new: %+v sent %s", name, result, sentOrder(f.remote))
		}
		// A person's push that ended well is known to the next run by the
		// server's answer: what was spawned there goes up once more, to no
		// effect.
		put(append(parent, spawnItem("p4", 20), spawnItem("p5", 21))...)
		if _, err := f.service.PushSegments(ctx, "/work/app"); err != nil {
			t.Fatal(err)
		}
		if result := f.run(t); result.Stored != 0 || sentOrder(f.remote) != "P S U" {
			t.Errorf("%s: after a push: %+v sent %s", name, result, sentOrder(f.remote))
		}
		if result := f.run(t); len(f.remote.uploads) != 0 {
			t.Errorf("%s: nothing new after a push: %+v sent %s", name, result, sentOrder(f.remote))
		}
	}
}

// Two sessions that name each other as their parent: each is sent once more
// for the other at most once, and the runs come to rest.
func TestSessionsThatSpawnedEachOtherComeToRest(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	losingServer(f, held, &[]string{}, nil)
	f.claude.batch.Sessions = []domain.RecordedSession{spawnedSession("A", "B", "b1", spawnItem("a1", 10)), spawnedSession("B", "A", "a1", spawnItem("b1", 11))}
	if _, err := f.service.PushSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	if result := f.run(t); len(f.remote.uploads) != 2 {
		t.Fatalf("after a push: %+v sent %s", result, sentOrder(f.remote))
	}
	if result := f.run(t); len(f.remote.uploads) != 0 {
		t.Fatalf("nothing new: %+v sent %s", result, sentOrder(f.remote))
	}
}

// The server refused the sub-session's report for a reason another upload
// meets again, and asks for it with its parent's. A push of the parent alone
// leaves it, and has done what it was asked for; one that names it sends it.
func TestAPushOfTheParentLeavesARefusedSubSession(t *testing.T) {
	f, held, _, _, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.service.WithUploadRecords(&refusalLogFake{}, func() time.Time { return f.now })
	lost := []string{"S"}
	askingServer(f, held, &lost)
	answer := f.remote.answer
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if upload.SessionID == "S" && upload.Body.Records > 1 {
			return domain.AnchoredSessionReceipt{}, codedRefusal{413, "payload_too_large"}
		}
		return answer(upload)
	}
	put := func(child ...domain.RecordedItem) {
		f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("P", spawnItem("p1", 10), spawnItem("p2", 11)), spawnedSession("S", "P", "p2", child...)}
	}
	put(spawnItem("s1", 14))
	f.run(t)
	put(spawnItem("s1", 14), spawnItem("s2", 15))
	if result := f.run(t); result.Refused != 1 {
		t.Fatalf("not refused: %+v", result)
	}
	push := func(ids ...string) (domain.SegmentPushResult, string) {
		t.Helper()
		var keys []domain.SessionUploadKey
		for _, id := range ids {
			keys = append(keys, domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: id})
		}
		f.remote.uploads, f.content.docs = nil, nil
		result, err := f.service.PushSegmentsOf(context.Background(), "/work/app", keys)
		if err != nil {
			t.Fatal(err)
		}
		return result, sentOrder(f.remote)
	}
	if result, sent := push("P"); result.Stored != 1 || result.Refused != 0 || len(result.Sessions) != 1 || sent != "P" || guardDocs(f.content, "S") != "" {
		t.Errorf("the parent alone: %+v sent %s, %q of S", result, sent, guardDocs(f.content, "S"))
	}
	if result, sent := push("P", "S"); result.Stored != 1 || result.Refused != 1 || sent != "P S" {
		t.Errorf("both: %+v sent %s", result, sent)
	}
}
