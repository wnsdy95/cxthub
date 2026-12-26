package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// convertedThread is a thread "codex migrate-rollouts" converted: its first
// two records have the names every such thread's have.
func convertedThread(id string, second int, more ...domain.RecordedItem) domain.RecordedSession {
	items := []domain.RecordedItem{
		{ID: "rollout-2/item-1", Turn: "rollout-2", AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"},
		{ID: "rollout-4/item-2", Turn: "rollout-4", AtMs: collectorDay(second + 1), Folder: "/work/app", Branch: "main"},
	}
	return domain.RecordedSession{Provider: domain.ProviderCodex, ID: id, Scope: domain.SessionScopeFolder, Items: append(items, more...)}
}

func convertedCollector(t *testing.T) (*collectorFixture, map[string]domain.AnchoredSessionStored, *removalRemoteFake) {
	f, held, _, removals, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.service.WithSessionContent(f.content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderCodex: f.source})
	return f, held, removals
}

// cxt 0.6.0 left the converted records out of the second thread's report. The
// next run sends that report again with them, once, and holds nothing back.
func TestCollectorAddsWhatAnEarlierVersionLeftOutOfAConvertedThread(t *testing.T) {
	f, held, _ := convertedCollector(t)
	own := domain.RecordedItem{ID: "turn-b/m1", Turn: "turn-b", AtMs: collectorDay(22), Folder: "/work/app", Branch: "main"}
	left := convertedThread("B", 20, own)
	left.Items = left.Items[2:]
	f.claude.batch.Sessions = []domain.RecordedSession{convertedThread("A", 10), left}
	if result := f.run(t); result.Stored != 2 || guardHeld(held, "B") != "1 turn-b/m1..turn-b/m1" {
		t.Fatalf("as sent before: %+v B=%s", result, guardHeld(held, "B"))
	}
	f.claude.batch.Sessions[1] = convertedThread("B", 20, own)
	if result := f.run(t); result.Stored != 1 || result.Protected != 0 || held["B"].Body.Records != 3 || held["A"].Body.Records != 2 {
		t.Fatalf("the next run: %+v A=%+v B=%+v", result, held["A"].Body, held["B"].Body)
	}
	if result := f.run(t); result.Stored != 0 || result.Protected != 0 || result.Unchanged != 2 {
		t.Fatalf("nothing new: %+v", result)
	}
}

// Removing one converted thread takes nothing of what the server holds of
// another, whether the removed thread's file is still there or not, while a
// copy of its records stays off the server.
func TestCollectorTakesNothingOfAConvertedThreadWhenAnotherIsRemoved(t *testing.T) {
	f, held, removals := convertedCollector(t)
	a := convertedThread("A", 10)
	b := convertedThread("B", 20)
	f.claude.batch.Sessions = []domain.RecordedSession{a, b}
	if result := f.run(t); result.Stored != 2 {
		t.Fatalf("first run: %+v", result)
	}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderCodex, SessionID: "A", ByYou: true}}
	delete(held, "A")
	next := func(session *domain.RecordedSession, second int) {
		id := "turn-" + session.ID
		session.Items = append(session.Items, domain.RecordedItem{ID: id + "/" + time.UnixMilli(collectorDay(second)).UTC().Format("05"), Turn: id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"})
	}
	c := convertedThread("C", 10)
	next(&b, 30)
	next(&c, 31)
	f.claude.batch.Sessions = []domain.RecordedSession{a, b, c}
	if result := f.run(t); result.Protected != 0 || held["B"].Body.Records != 3 || held["C"].Body.Records != 1 {
		t.Fatalf("A removed: %+v B=%+v C=%+v", result, held["B"].Body, held["C"].Body)
	}
	next(&b, 40)
	next(&c, 41)
	f.claude.batch.Sessions = []domain.RecordedSession{b, c}
	if result := f.run(t); result.Protected != 0 || held["B"].Body.Records != 4 || held["C"].Body.Records != 2 || guardHeld(held, "A") != "none" {
		t.Fatalf("A's file deleted: %+v B=%+v C=%+v", result, held["B"].Body, held["C"].Body)
	}
}

// Two forks that Codex made of one old file hold the same conversation, each
// with its own time. cxt 0.6.0 took the second one's for copies of the first
// one's and left them out. Once the first is removed from the server, they
// stay off it, whether its file is still there or not, also when the second
// fork copied only a part, and also in a thread that is sent for the first
// time.
func TestCollectorKeepsARemovedForkOfAConvertedThreadOffTheServer(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		f, held, removals := convertedCollector(t)
		own := func(id string, second int) domain.RecordedItem {
			return domain.RecordedItem{ID: "turn-" + id + "/m1", Turn: "turn-" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
		}
		fork := func(id string, second int, more ...domain.RecordedItem) domain.RecordedSession {
			session := convertedThread(id, second, more...)
			for i := range session.Items[:2] {
				session.Items[i].AtMs = collectorDay(second)
			}
			return session
		}
		removed := fork("A", 10)
		part := fork("B", 20, own("b", 22))
		part.Items = append(part.Items[:1:1], part.Items[2])
		left := part
		left.Items = part.Items[1:]
		f.claude.batch.Sessions = []domain.RecordedSession{removed, left}
		if result := f.run(t); result.Stored != 2 || held["A"].Body.Records != 2 || held["B"].Body.Records != 1 {
			t.Fatalf("as sent before: %+v A=%+v B=%+v", result, held["A"].Body, held["B"].Body)
		}
		removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderCodex, SessionID: "A", ByYou: true}}
		delete(held, "A")
		f.claude.batch.Sessions = []domain.RecordedSession{removed, part, fork("C", 30, own("c", 32))}
		if deleted {
			f.claude.batch.Sessions = f.claude.batch.Sessions[1:]
		}
		if result := f.run(t); result.Protected != 0 || guardHeld(held, "B") != "1 turn-b/m1..turn-b/m1" || guardHeld(held, "C") != "1 turn-c/m1..turn-c/m1" || guardHeld(held, "A") != "none" {
			t.Fatalf("file deleted %v: %+v B=%s C=%s", deleted, result, guardHeld(held, "B"), guardHeld(held, "C"))
		}
	}
}

// longConvertedThread is a converted thread of n messages, each on every
// second line of its file from line, and one message of its own later.
func longConvertedThread(id string, n, line, second int) domain.RecordedSession {
	session := domain.RecordedSession{Provider: domain.ProviderCodex, ID: id, Scope: domain.SessionScopeFolder}
	for k := 1; k <= n; k++ {
		turn := fmt.Sprintf("rollout-%d", line+2*(k-1))
		session.Items = append(session.Items, domain.RecordedItem{ID: fmt.Sprintf("%s/item-%d", turn, k), Turn: turn, AtMs: collectorDay(second + k), Folder: "/work/app", Branch: "main"})
	}
	return withOwnRecord(session, 1, second+n+3)
}

func withOwnRecord(session domain.RecordedSession, number, second int) domain.RecordedSession {
	turn := "turn-" + session.ID
	session.Items = append(session.Items[:len(session.Items):len(session.Items)], domain.RecordedItem{ID: fmt.Sprintf("%s/m%d", turn, number), Turn: turn, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"})
	return session
}

func removeConverted(removals *removalRemoteFake, held map[string]domain.AnchoredSessionStored, id string) {
	removals.listed = append(removals.listed, domain.AnchoredSessionRemoval{Provider: domain.ProviderCodex, SessionID: id, ByYou: true})
	delete(held, id)
}

// A removed converted thread takes from a longer one that has nothing to do
// with it no more records than it had itself, since only their names are the
// same: the rest of the longer one goes up.
func TestARemovedConvertedThreadTakesOnlyAsMuchOfALongerOneAsItHeld(t *testing.T) {
	for _, n := range []int{6, 200} {
		// With A's file the two records it holds are known by name. Without
		// it, as many as its report had, its own one with them.
		for deleted, want := range map[bool]string{
			false: fmt.Sprintf("%d rollout-6/item-3..turn-K/m1", n-1),
			true:  fmt.Sprintf("%d rollout-8/item-4..turn-K/m1", n-2),
		} {
			f, held, removals := convertedCollector(t)
			a, k := longConvertedThread("A", 2, 2, 0), longConvertedThread("K", n, 2, 10)
			f.claude.batch.Sessions = []domain.RecordedSession{a}
			if result := f.run(t); result.Stored != 1 || held["A"].Body.Records != 3 {
				t.Fatalf("A sent: %+v A=%s", result, guardHeld(held, "A"))
			}
			removeConverted(removals, held, "A")
			f.claude.batch.Sessions = []domain.RecordedSession{a, k}
			if deleted {
				f.claude.batch.Sessions = []domain.RecordedSession{k}
			}
			if result := f.run(t); result.Protected != 0 || result.Stored != 1 || guardHeld(held, "K") != want {
				t.Fatalf("n=%d, file deleted %v: %+v K=%s, want %s", n, deleted, result, guardHeld(held, "K"), want)
			}
		}
	}
}

// The server holds the report of a converted thread without its conversation.
// Another converted thread with the same names is removed: the report goes on
// without those records, and is not held back for lacking them.
func TestAConvertedThreadSentWithoutItsConversationGoesOnWhenAnotherIsRemoved(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		f, held, removals := convertedCollector(t)
		thread, removed := longConvertedThread("F", 2, 2, 10), longConvertedThread("A", 2, 2, 20)
		f.source.missing = map[string][]string{"F": {"turn-F/m1"}}
		f.claude.batch.Sessions = []domain.RecordedSession{thread, removed}
		if result := f.run(t); result.Stored != 2 || held["F"].Body.NamesConversation() || held["F"].Body.Records != 3 {
			t.Fatalf("as sent before: %+v F=%+v", result, held["F"].Body)
		}
		f.source.missing = nil
		removeConverted(removals, held, "A")
		thread = withOwnRecord(thread, 2, 30)
		f.claude.batch.Sessions = []domain.RecordedSession{thread, removed}
		if deleted {
			f.claude.batch.Sessions = []domain.RecordedSession{thread}
		}
		if result := f.run(t); result.Protected != 0 || result.Stored != 1 || guardHeld(held, "F") != "2 turn-F/m1..turn-F/m2" || !held["F"].Body.NamesConversation() {
			t.Fatalf("A removed, file deleted %v: %+v F=%s", deleted, result, guardHeld(held, "F"))
		}
		if result := f.run(t); result.Protected != 0 || result.Stored != 0 {
			t.Fatalf("nothing new: %+v", result)
		}
	}
}

// What a removed thread took from another stays off the server also when this
// computer lost its copy of the other's report: what the server holds of it is
// read by the names its ranges have, and by nothing next to them.
func TestWhatARemovedConvertedThreadTookStaysOffWithoutTheLocalReport(t *testing.T) {
	for _, lost := range []bool{false, true} {
		f, held, removals := convertedCollector(t)
		records := &guardRecordsFake{}
		f.service.WithUploadRecords(records, func() time.Time { return f.now })
		removed, thread := longConvertedThread("C", 3, 2, 0), longConvertedThread("A", 3, 2, 10)
		// The report of C begins at its second record, as cxt 0.6.0 sent it.
		removed.Items = removed.Items[1:]
		f.claude.batch.Sessions = []domain.RecordedSession{removed}
		if result := f.run(t); result.Stored != 1 || guardHeld(held, "C") != "3 rollout-4/item-2..turn-C/m1" {
			t.Fatalf("C sent: %+v C=%s", result, guardHeld(held, "C"))
		}
		removeConverted(removals, held, "C")
		f.claude.batch.Sessions = []domain.RecordedSession{thread}
		if result := f.run(t); result.Stored != 1 || guardHeld(held, "A") != "2 rollout-2/item-1..turn-A/m1" {
			t.Fatalf("C removed: %+v A=%s", result, guardHeld(held, "A"))
		}
		if lost {
			delete(records.records, domain.SessionUploadKey{Provider: domain.ProviderCodex, SessionID: "A"})
		}
		f.claude.batch.Sessions = []domain.RecordedSession{withOwnRecord(thread, 2, 20)}
		if result := f.run(t); result.Protected != 0 || guardHeld(held, "A") != "3 rollout-2/item-1..turn-A/m2" || guardDocs(f.content, "A") != "rollout-2/item-1a rollout-2/item-1b turn-A/m1a turn-A/m1b turn-A/m2a turn-A/m2b" {
			t.Fatalf("local report lost %v: %+v A=%s sent %q", lost, result, guardHeld(held, "A"), guardDocs(f.content, "A"))
		}
	}
}

// A removed converted thread shares only the first name with another. Without
// its file, it takes that record and the ones next to it, and none of the
// turns the other went on with in the same time, now or later.
func TestARemovedConvertedThreadTakesNoTurnsOfAnother(t *testing.T) {
	for _, conversation := range []bool{true, false} {
		f, held, removals := convertedCollector(t)
		removed := withOwnRecord(convertedThread("R", 0), 1, 5000)
		var times []int64
		for _, item := range removed.Items {
			times = append(times, item.AtMs)
		}
		f.service.WithUploadRecords(&guardRecordsFake{spoke: map[domain.SessionUploadKey][]int64{{Provider: domain.ProviderCodex, SessionID: "R"}: times}}, func() time.Time { return f.now })
		thread := convertedThread("K", 10)
		thread.Items[1].ID, thread.Items[1].Turn = "rollout-5/item-2", "rollout-5"
		thread = withOwnRecord(withOwnRecord(thread, 1, 200), 2, 300)
		if !conversation {
			f.source.missing = map[string][]string{"K": {"turn-K/m1"}}
		}
		f.claude.batch.Sessions = []domain.RecordedSession{removed, thread}
		if result := f.run(t); result.Stored != 2 || held["K"].Body.NamesConversation() != conversation {
			t.Fatalf("both sent: %+v R=%s K=%s", result, guardHeld(held, "R"), guardHeld(held, "K"))
		}
		f.source.missing = nil
		removeConverted(removals, held, "R")
		for number := 3; number <= 5; number++ {
			thread = withOwnRecord(thread, number, 100*(number+1))
			f.claude.batch.Sessions = []domain.RecordedSession{thread}
			// The server holds the shared record with K's conversation, and
			// it stays; a report sent without one goes on without it and
			// the converted record next to it.
			want := fmt.Sprintf("%d rollout-2/item-1..turn-K/m%d", number+2, number)
			if !conversation {
				want = fmt.Sprintf("%d turn-K/m1..turn-K/m%d", number, number)
			}
			if result := f.run(t); result.Protected != 0 || result.Stored != 1 || guardHeld(held, "K") != want {
				t.Fatalf("with its conversation %v, turn %d: %+v K=%s, want %s", conversation, number, result, guardHeld(held, "K"), want)
			}
		}
	}
}

// The other thread's report left out the names it shares with the removed one.
// It goes on also when this computer lost what says so: the report counts its
// own records alone.
func TestAConvertedThreadGoesOnWithoutTheLogOfWhatItLeftOut(t *testing.T) {
	for _, lost := range []bool{false, true} {
		f, held, removals := convertedCollector(t)
		records := &guardRecordsFake{}
		f.service.WithUploadRecords(records, func() time.Time { return f.now })
		removed, thread := longConvertedThread("R", 3, 2, 0), longConvertedThread("K", 3, 2, 100)
		thread.Items[0].ID, thread.Items[0].Turn = "rollout-1/item-1", "rollout-1"
		thread.Items[2].ID, thread.Items[2].Turn = "rollout-7/item-3", "rollout-7"
		f.claude.batch.Sessions = []domain.RecordedSession{removed}
		if result := f.run(t); result.Stored != 1 {
			t.Fatalf("R sent: %+v", result)
		}
		removeConverted(removals, held, "R")
		f.claude.batch.Sessions = []domain.RecordedSession{removed, thread}
		if result := f.run(t); result.Stored != 1 || guardHeld(held, "K") != "3 rollout-1/item-1..turn-K/m1" {
			t.Fatalf("R removed: %+v K=%s", result, guardHeld(held, "K"))
		}
		if lost {
			delete(records.records, domain.SessionUploadKey{Provider: domain.ProviderCodex, SessionID: "K"})
		}
		f.claude.batch.Sessions = []domain.RecordedSession{removed, withOwnRecord(thread, 2, 200)}
		if result := f.run(t); result.Protected != 0 || result.Stored != 1 || guardHeld(held, "K") != "4 rollout-1/item-1..turn-K/m2" {
			t.Fatalf("local report lost %v: %+v K=%s", lost, result, guardHeld(held, "K"))
		}
	}
}

// T, B and R are converted threads that have nothing to do with one another.
// cxt 0.6.0 sent all three, B's without the record that has a name of T's and
// with the one that has a name of R's. R is removed. Without .cxt/sessions
// nothing says which of the two the server holds of B: B's own records are now
// as many as its report counts, one of them being the one it never had. B is
// held back, and its record does not go in silence.
func TestAConvertedThreadLosesNoRecordThatOnlyTheCountMisses(t *testing.T) {
	record := func(line, item, second int) domain.RecordedItem {
		turn := fmt.Sprintf("rollout-%d", line)
		return domain.RecordedItem{ID: fmt.Sprintf("%s/item-%d", turn, item), Turn: turn, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	thread := func(id string, second int, items ...domain.RecordedItem) domain.RecordedSession {
		return withOwnRecord(domain.RecordedSession{Provider: domain.ProviderCodex, ID: id, Scope: domain.SessionScopeFolder, Items: items}, 1, second)
	}
	for _, lost := range []bool{false, true} {
		f, held, removals := convertedCollector(t)
		records := &guardRecordsFake{}
		f.service.WithUploadRecords(records, func() time.Time { return f.now })
		other, removed := thread("T", 3, record(9, 2, 1)), thread("R", 90, record(15, 5, 80))
		b := thread("B", 20, record(6, 2, 11), record(9, 2, 13), record(15, 5, 15), record(20, 6, 16))
		left := b
		left.Items = append(b.Items[:1:1], b.Items[2:]...)
		f.claude.batch.Sessions = []domain.RecordedSession{other, left, removed}
		if result := f.run(t); result.Stored != 3 || held["B"].Body.Records != 4 {
			t.Fatalf("as sent before: %+v B=%s", result, guardHeld(held, "B"))
		}
		// cxt 0.6.0 read the record it left out, and its log line names it.
		key := domain.SessionUploadKey{Provider: domain.ProviderCodex, SessionID: "B"}
		kept := records.records[key]
		kept.Log[len(kept.Log)-1].LeftOut = []string{"rollout-9/item-2"}
		records.records[key] = kept
		removeConverted(removals, held, "R")
		if lost {
			records.records = nil
		}
		f.claude.batch.Sessions = []domain.RecordedSession{other, withOwnRecord(b, 2, 30), removed}
		result := f.run(t)
		if lost && (result.Protected != 1 || guardHeld(held, "B") != "4 rollout-6/item-2..turn-B/m1") {
			t.Fatalf("without the local reports: %+v B=%s", result, guardHeld(held, "B"))
		}
		if !lost && (result.Protected != 0 || guardHeld(held, "B") != "6 rollout-6/item-2..turn-B/m2") {
			t.Fatalf("with the local reports: %+v B=%s", result, guardHeld(held, "B"))
		}
	}
}

// Two forks that Codex made of one old file that went on with turns of names of
// their own: each has those turns with the time of its own fork, whichever was
// made first. What the removed one held stays off the server also once its file
// is deleted, as long as the other's report was sent while it was known. A
// thread that has nothing to do with them keeps its turns.
func TestTheTurnsOfARemovedForkStayOffOnceItsFileIsGone(t *testing.T) {
	turn := func(id string, second int) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: strings.Split(id, "/")[0], AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	fork := func(id string, second int, own ...domain.RecordedItem) domain.RecordedSession {
		return domain.RecordedSession{Provider: domain.ProviderCodex, ID: id, Scope: domain.SessionScopeFolder,
			Items: append([]domain.RecordedItem{turn("rollout-3/item-1", second), turn("turn-f1/item-2", second), turn("turn-f2/item-3", second)}, own...)}
	}
	for name, at := range map[string]struct {
		fork, first, last int // of the removed fork A
		other             int // when B was forked
		commit            bool
		later             bool // B is uploaded for the first time once A is removed
	}{
		"forked while the removed one went on":     {fork: 10, first: 20, last: 900, other: 500},
		"forked after the removed one's last":      {fork: 10, first: 20, last: 30, other: 500},
		"forked before the removed one":            {fork: 500, first: 510, last: 900, other: 10, later: true},
		"forked after a commit of the removed one": {fork: 10, first: 20, last: 900, other: 500, commit: true},
	} {
		t.Run(name, func(t *testing.T) {
			f, held, removals := convertedCollector(t)
			first := turn("turn-a1/item-4", at.first)
			if at.commit {
				sha, second := strings.Repeat("b", 40), collectorDay(at.first)/1000
				f.git.records.Worktrees[0].Made = append(f.git.records.Worktrees[0].Made, domain.MadeCommit{SHA: sha, AtSec: second})
				f.git.records.Commits = append(f.git.records.Commits, domain.RecordedCommit{SHA: sha, CreatedSec: second, AuthoredSec: second, AuthorEmail: "dev@example.test", Subject: "feat: second", OnBranch: true})
				first.Commands = []domain.RecordedCommand{{StartedMs: collectorDay(at.first - 1), EndedMs: collectorDay(at.first), Folder: "/work/app", Tokens: []string{sha[:7]}}}
			}
			removed, b := fork("A", at.fork, first, turn("turn-a9/item-5", at.last)), fork("B", at.other, turn("turn-b1/item-4", at.other+10))
			other := domain.RecordedSession{Provider: domain.ProviderCodex, ID: "K", Scope: domain.SessionScopeFolder,
				Items: []domain.RecordedItem{turn("rollout-3/item-1", 505), turn("turn-k1/item-2", 506), turn("turn-k2/item-3", 507)}}
			var times []int64
			for _, item := range removed.Items {
				times = append(times, item.AtMs)
			}
			f.service.WithUploadRecords(&guardRecordsFake{spoke: map[domain.SessionUploadKey][]int64{{Provider: domain.ProviderCodex, SessionID: "A"}: times}}, func() time.Time { return f.now })
			f.claude.batch.Sessions = []domain.RecordedSession{removed, b, other}
			if at.later {
				f.claude.batch.Sessions = []domain.RecordedSession{removed, other}
			}
			if result := f.run(t); result.Stored != len(f.claude.batch.Sessions) || at.commit != (len(held["A"].Body.Segments) > 0) {
				t.Fatalf("all sent: %+v A=%+v", result, held["A"].Body)
			}
			removeConverted(removals, held, "A")
			f.claude.batch.Sessions = []domain.RecordedSession{removed, b, other}
			f.run(t)
			b.Items = append(b.Items, turn("turn-b9/item-5", 950))
			other.Items = append(other.Items, turn("turn-k9/item-4", 951))
			f.claude.batch.Sessions = []domain.RecordedSession{b, other}
			result := f.run(t)
			docs := guardDocs(f.content, "B")
			if result.Protected != 0 || strings.Contains(docs, "turn-f") || !strings.Contains(docs, "turn-b9") || guardHeld(held, "K") != "4 rollout-3/item-1..turn-k9/item-4" {
				t.Fatalf("A's file deleted: %+v B=%s sent %q K=%s", result, guardHeld(held, "B"), docs, guardHeld(held, "K"))
			}
			if result := f.run(t); result.Stored != 0 || result.Protected != 0 {
				t.Fatalf("nothing new: %+v", result)
			}
		})
	}
}

// cxt 0.6.0 left the names another thread has out of the report of a longer one.
// A third, short one with the same names is removed and its file deleted, after
// it went on for a long time: the longer one goes up from there on with all but
// as many of those records as the removed one had, now and later.
func TestAThreadShortenedByAnEarlierVersionLosesNoMoreToARemovedOne(t *testing.T) {
	f, held, removals := convertedCollector(t)
	first, longer, removed := longConvertedThread("T", 8, 2, 100), longConvertedThread("K", 8, 2, 200), withOwnRecord(longConvertedThread("R", 2, 2, 0), 2, 900)
	var times []int64
	for _, item := range removed.Items {
		times = append(times, item.AtMs)
	}
	f.service.WithUploadRecords(&guardRecordsFake{spoke: map[domain.SessionUploadKey][]int64{{Provider: domain.ProviderCodex, SessionID: "R"}: times}}, func() time.Time { return f.now })
	firstSent, longerSent := first, longer
	firstSent.Items, longerSent.Items = first.Items[2:], longer.Items[8:]
	f.claude.batch.Sessions = []domain.RecordedSession{removed, firstSent, longerSent}
	if result := f.run(t); result.Stored != 3 || guardHeld(held, "K") != "1 turn-K/m1..turn-K/m1" {
		t.Fatalf("as sent by 0.6.0: %+v K=%s", result, guardHeld(held, "K"))
	}
	removeConverted(removals, held, "R")
	f.claude.batch.Sessions = []domain.RecordedSession{first, withOwnRecord(longer, 2, 950)}
	if result := f.run(t); result.Protected != 0 || guardHeld(held, "K") != "6 rollout-10/item-5..turn-K/m2" {
		t.Fatalf("the short one removed: %+v K=%s", result, guardHeld(held, "K"))
	}
	if result := f.run(t); result.Protected != 0 || result.Stored != 0 {
		t.Fatalf("nothing new: %+v", result)
	}
}
