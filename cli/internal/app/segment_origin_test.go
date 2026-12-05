package app

import (
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A server from before where reports were worked takes them only without it
// (the client sends a report once more without the fields and says so). From
// then on the run sends every report without them, and later runs remember
// and compare them so: a run with nothing new sends nothing. A day later a run
// offers them again, and a server that has since learned them gets them.
func TestCollectorSendsAServerThatRefusesTheOriginReportsWithoutIt(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	knows, offered := false, 0
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		receipt := domain.AnchoredSessionReceipt{Revision: 1, Changed: true}
		if upload.Body.NamesOrigin() {
			offered++
			receipt.WithoutOrigin = !knows
		}
		return receipt, nil
	}
	key := domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")

	if result := f.run(t); result.Stored != 2 || len(f.remote.uploads) != 2 || offered != 1 {
		t.Fatalf("first run: %+v, %d uploads, %d offered", result, len(f.remote.uploads), offered)
	}
	if f.state.state.OriginRefusedAt == "" {
		t.Fatal("the refusal is not remembered")
	}
	for _, upload := range f.remote.uploads {
		if upload.SessionID == "with-commit" && f.state.state.Sessions[key].Sent != domain.Fingerprint(upload.Body.WithoutOrigin()) {
			t.Fatal("what the older server holds is not what is remembered")
		}
	}
	// Nothing changed: nothing is sent to the older server.
	f.now = f.now.Add(time.Hour)
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("second run: %+v, %d uploads", result, len(f.remote.uploads))
	}
	// A day later the fields are offered once more, with the first report,
	// and refused once more: the other report is then the one stored.
	f.now, offered = f.now.Add(domain.OriginProbeAfter), 0
	if f.run(t); len(f.remote.uploads) != 1 || offered != 1 || f.state.state.OriginRefusedAt == "" {
		t.Fatalf("a day later: %d uploads, %d offered", len(f.remote.uploads), offered)
	}
	// The server learned them a day later: they are sent, and then nothing.
	knows, offered = true, 0
	f.now = f.now.Add(domain.OriginProbeAfter)
	if f.run(t); len(f.remote.uploads) != 2 || offered != 2 || f.state.state.OriginRefusedAt != "" {
		t.Fatalf("a server that learned them: %d uploads, %d offered, refused at %q", len(f.remote.uploads), offered, f.state.state.OriginRefusedAt)
	}
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("after: %+v, %d uploads", result, len(f.remote.uploads))
	}
}
