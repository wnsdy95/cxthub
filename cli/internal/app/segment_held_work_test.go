package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// heldWorkRefusal is how a server from before domain.SegmentLinkHeldWork
// refuses a report that names a commit linked by it.
type heldWorkRefusal struct{}

func (heldWorkRefusal) Error() string {
	return "segment 0 names a commit without a full number or a known rule"
}
func (heldWorkRefusal) StatusCode() int   { return 422 }
func (heldWorkRefusal) ErrorCode() string { return "validation" }

// A server from before the rule refuses a report that names a commit linked
// by the files it holds. The run counts the session refused; the next runs
// send its report without such links, and nothing once it is stored. A day
// later the rule is offered again, and a server that has since learned it
// gets it.
func TestCollectorSendsAServerThatRefusesHeldWorkReportsWithoutIt(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	// The session without a commit of its own wrote a file that a later
	// commit, which no session made, changed.
	held := strings.Repeat("b", 40)
	worktree := &f.git.records.Worktrees[0]
	worktree.Made = append(worktree.Made, domain.MadeCommit{SHA: held, AtSec: collectorDay(20) / 1000})
	f.git.records.Commits = append(f.git.records.Commits, domain.RecordedCommit{SHA: held, Parents: 1, CreatedSec: collectorDay(20) / 1000,
		AuthoredSec: collectorDay(20) / 1000, AuthorEmail: "dev@example.test", Subject: "fix: by hand", OnBranch: true})
	f.git.files = map[string][]string{held: {"main.go"}}
	f.claude.batch.Sessions[1].Items[0].SetWrote([]string{platform.FolderKey(filepath.Join("/work/app", "main.go"))})

	knows, offered := false, 0
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if upload.Body.NamesHeldWork() {
			offered++
			if !knows {
				return domain.AnchoredSessionReceipt{}, heldWorkRefusal{}
			}
		}
		return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
	}

	if result := f.run(t); result.Stored != 1 || result.Refused != 1 || offered != 1 || f.state.state.HeldWorkRefusedAt == "" {
		t.Fatalf("first run: %+v, %d offered, refused at %q", result, offered, f.state.state.HeldWorkRefusedAt)
	}
	// The next run sends the report without the link, and the one after it
	// nothing.
	f.now, offered = f.now.Add(time.Minute), 0
	if result := f.run(t); result.Stored != 1 || len(f.remote.uploads) != 1 || f.remote.uploads[0].SessionID != "without-commit" || offered != 0 {
		t.Fatalf("second run: %+v, %d uploads, %d offered", result, len(f.remote.uploads), offered)
	}
	f.now = f.now.Add(time.Hour)
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("third run: %+v, %d uploads", result, len(f.remote.uploads))
	}
	// A day later the link is offered again and refused again. As after
	// any attempt, the next run sends the report without it once more, and
	// the run after that nothing.
	f.now = f.now.Add(domain.OriginProbeAfter)
	if result := f.run(t); len(f.remote.uploads) != 1 || offered != 1 || result.Refused != 1 {
		t.Fatalf("a day later: %+v, %d uploads, %d offered", result, len(f.remote.uploads), offered)
	}
	if f.run(t); len(f.remote.uploads) != 1 || offered != 1 {
		t.Fatalf("after the second refusal: %d uploads, %d offered", len(f.remote.uploads), offered)
	}
	if f.run(t); len(f.remote.uploads) != 0 {
		t.Fatalf("then: %d uploads", len(f.remote.uploads))
	}
	// The server learned the rule: the link is sent, and then nothing.
	knows, offered = true, 0
	f.now = f.now.Add(domain.OriginProbeAfter)
	if result := f.run(t); result.Stored != 1 || offered != 1 {
		t.Fatalf("a server that learned it: %+v, %d offered", result, offered)
	}
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("after: %+v, %d uploads", result, len(f.remote.uploads))
	}
}

// A refusal that names another rule, or a report without the link, is not
// taken for a server from before the rule.
func TestRefusesHeldWorkOnlyForAReportThatNamesTheRule(t *testing.T) {
	with := domain.AnchoredSessionBody{Segments: []domain.AnchoredSegment{{Commits: []domain.AnchoredCommit{{SHA: strings.Repeat("b", 40), Rule: domain.SegmentLinkHeldWork}}}}}
	without := domain.AnchoredSessionBody{Segments: []domain.AnchoredSegment{{Commits: []domain.AnchoredCommit{{SHA: strings.Repeat("b", 40), Rule: domain.SegmentLinkPrintedNumber}}}}}
	if !refusesHeldWork(heldWorkRefusal{}, with) {
		t.Fatal("the refusal of a report that names the rule")
	}
	if refusesHeldWork(heldWorkRefusal{}, without) {
		t.Fatal("a report without the rule")
	}
	if refusesHeldWork(codedRefusal{status: 422, code: "validation"}, with) {
		t.Fatal("another validation refusal")
	}
}
