package app

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A server from before the spawning call's identifier takes a sub-session's
// report only without it (the client sends it once more without the field
// and says so). What that server holds is what is remembered, so every later
// run offers the identifier again, and a server that has since learned the
// field gets it. Any other refusal stops the run, as it always did.
func TestCollectorOffersTheSpawnCallAgainUntilTheServerTakesIt(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.claude.batch.Sessions = append(f.claude.batch.Sessions, domain.RecordedSession{
		Provider: domain.ProviderClaude, ID: "child", Sub: true, Parent: "with-commit", SpawnItem: "m2", SpawnCall: "toolu_1",
		Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{{ID: "c1", Turn: "t9", AtMs: collectorDay(5), Folder: "/work/app", Branch: "main"}},
	})
	knowsTheField := false
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		receipt := domain.AnchoredSessionReceipt{Revision: 1, Changed: true}
		if !knowsTheField && upload.Body.Spawn != nil && upload.Body.Spawn.CallID != "" {
			receipt.WithoutSpawnCall = true
		}
		return receipt, nil
	}
	sentCalls := func() map[string]string {
		out := map[string]string{}
		for _, upload := range f.remote.uploads {
			out[upload.SessionID] = ""
			if upload.Body.Spawn != nil {
				out[upload.SessionID] = upload.Body.Spawn.CallID
			}
		}
		return out
	}
	key := domain.CollectorSessionKey(domain.ProviderClaude, "child")

	result := f.run(t)
	if calls := sentCalls(); len(calls) != 3 || calls["child"] != "toolu_1" || result.Stored != 3 {
		t.Fatalf("first run: %v %+v", calls, result)
	}
	var child domain.AnchoredSessionUpload
	for _, upload := range f.remote.uploads {
		if upload.SessionID == "child" {
			child = upload
		}
	}
	if child.Body.Spawn == nil || child.Body.Spawn.Rule != domain.SpawnPointToolCall || child.Body.Spawn.AtRecord != "m2" {
		t.Fatalf("the child's spawn: %+v", child.Body.Spawn)
	}
	if remembered := f.state.state.Sessions[key].Sent; remembered != domain.Fingerprint(child.Body.WithoutSpawnCall()) || remembered == domain.Fingerprint(child.Body) {
		t.Fatal("what the older server holds is not what is remembered")
	}
	// Nothing changed, and the older server is asked again: only the child.
	if f.run(t); len(f.remote.uploads) != 1 || sentCalls()["child"] != "toolu_1" {
		t.Fatalf("second run: %v", sentCalls())
	}
	// The server learned the field and takes it; after that nothing is sent.
	knowsTheField = true
	if f.run(t); len(f.remote.uploads) != 1 || sentCalls()["child"] != "toolu_1" || f.state.state.Sessions[key].Sent != domain.Fingerprint(child.Body) {
		t.Fatalf("third run: %v", sentCalls())
	}
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 3 {
		t.Fatalf("fourth run: %v %+v", sentCalls(), result)
	}
	// Another refusal is no refusal of one report: the run stops.
	f.claude.batch.Sessions[2].Items = append(f.claude.batch.Sessions[2].Items, domain.RecordedItem{ID: "c2", Turn: "t9", AtMs: collectorDay(6), Folder: "/work/app", Branch: "main"})
	f.remote.answer = func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		return domain.AnchoredSessionReceipt{}, segmentUploadStatus(400)
	}
	f.remote.uploads = nil
	if _, err := f.service.CollectSegments(context.Background(), "/work/app"); err == nil || len(f.remote.uploads) != 1 {
		t.Fatalf("a run refused with 400: %v after %d uploads", err, len(f.remote.uploads))
	}
}
