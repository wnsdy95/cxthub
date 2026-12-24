package app

import (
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

// Removing one converted thread takes nothing of another, whether the removed
// thread's file is still there or not, while a copy of its records stays off
// the server.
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
