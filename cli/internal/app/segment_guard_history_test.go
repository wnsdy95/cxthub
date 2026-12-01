package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// The tests in this file drive the upload service through short histories
// of sessions on one or two computers, each with the real .cxt storage, and
// check the guard's two rules after every run:
//
//   - nothing a kept session's report holds on the server leaves the server,
//     but through --drop-missing on that session;
//   - nothing that only a removed session's report held goes up under
//     another session, in its report or its conversation.
//
// The server keeps which records the conversation of each report holds. As
// the real one, it does not take a report without its conversation over one
// with it.

// historyServer is the server of a history.
type historyServer struct {
	reports map[string]*historyReport
	removed map[string]bool
	docs    map[domain.ContentHash][]string
	// sent lists the records each run sent under each session: the ends of
	// its report's ranges, and the records of its documents.
	sent map[string][]string
	// refuse names the sessions whose documents the server refuses as too
	// large.
	refuse map[string]bool
}

type historyReport struct {
	body    domain.AnchoredSessionBody
	rev     int64
	hash    domain.ContentHash
	records map[string]bool
}

func (s *historyServer) recordsOf(body domain.AnchoredSessionBody) map[string]bool {
	out := map[string]bool{}
	if body.Content != nil {
		for _, part := range body.Content.Parts {
			for _, id := range s.docs[part.Doc] {
				out[id] = true
			}
		}
	}
	return out
}

func (s *historyServer) PutAnchoredSession(_ context.Context, _ string, upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
	id := upload.SessionID
	if s.removed[id] {
		return domain.AnchoredSessionReceipt{}, historyRemovedError{}
	}
	for _, segment := range upload.Body.Segments {
		s.sent[id] = append(s.sent[id], segment.First, segment.Last)
	}
	if uncommitted := upload.Body.Uncommitted; uncommitted != nil {
		s.sent[id] = append(s.sent[id], uncommitted.First, uncommitted.Last)
	}
	hash := guardBodyHash(upload.Body)
	held := s.reports[id]
	if held != nil && held.hash == hash {
		return domain.AnchoredSessionReceipt{Revision: held.rev, BodyHash: hash}, nil
	}
	if held != nil && held.body.NamesConversation() && !upload.Body.NamesConversation() && upload.Body.Records > 0 {
		return domain.AnchoredSessionReceipt{}, historyKeptError{}
	}
	rev := int64(1)
	if held != nil {
		rev = held.rev + 1
	}
	s.reports[id] = &historyReport{body: upload.Body, rev: rev, hash: hash, records: s.recordsOf(upload.Body)}
	return domain.AnchoredSessionReceipt{Revision: rev, BodyHash: hash, Changed: true}, nil
}

func (s *historyServer) GetStoredAnchoredSession(_ context.Context, _ string, _ domain.ProviderKind, id string) (domain.AnchoredSessionStored, error) {
	if held, ok := s.reports[id]; ok {
		return domain.AnchoredSessionStored{Revision: held.rev, BodyHash: held.hash, Body: held.body}, nil
	}
	return domain.AnchoredSessionStored{}, segmentUploadStatus(404)
}

func (s *historyServer) ListAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionListed, error) {
	var out []domain.AnchoredSessionListed
	for id, held := range s.reports {
		out = append(out, domain.AnchoredSessionListed{Provider: domain.ProviderClaude, SessionID: id, Revision: held.rev, BodyHash: held.hash, Records: held.body.Records})
	}
	return out, nil
}

func (s *historyServer) ListRemovedAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionRemoval, error) {
	var out []domain.AnchoredSessionRemoval
	for id, byYou := range s.removed {
		out = append(out, domain.AnchoredSessionRemoval{Provider: domain.ProviderClaude, SessionID: id, RemovedAt: "2031-01-01T00:00:00Z", ByYou: byYou})
	}
	return out, nil
}

func (s *historyServer) RemoveAnchoredSession(context.Context, string, domain.ProviderKind, string) ([]domain.AnchoredSessionRemoval, error) {
	return nil, nil
}

func (s *historyServer) AllowAnchoredSession(context.Context, string, domain.ProviderKind, string) error {
	return nil
}

type historyRemovedError struct{}

func (historyRemovedError) Error() string     { return "synthetic 409 session_removed" }
func (historyRemovedError) StatusCode() int   { return 409 }
func (historyRemovedError) ErrorCode() string { return "session_removed" }

type historyKeptError struct{}

func (historyKeptError) Error() string     { return "synthetic 409 conversation_kept" }
func (historyKeptError) StatusCode() int   { return 409 }
func (historyKeptError) ErrorCode() string { return "conversation_kept" }

// historyContent stores the documents of a history: each event names its
// record, as segmentContentSourceFake writes it.
type historyContent struct{ server *historyServer }

func (c historyContent) PutSessionContent(_ context.Context, _ string, doc domain.CIRDocument) (domain.DocumentRef, error) {
	if c.server.refuse[doc.Envelope.SessionOriginID] {
		return domain.DocumentRef{}, segmentUploadStatus(413)
	}
	var ids []string
	seen := map[string]bool{}
	for _, event := range doc.Events {
		text := event.Blocks[0].Text
		if id := text[:len(text)-1]; !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	raw, _ := json.Marshal(struct {
		S string
		E []domain.Event
	}{doc.Envelope.SessionOriginID, doc.Events})
	hash := domain.HashContent(raw)
	c.server.docs[hash] = ids
	c.server.sent[doc.Envelope.SessionOriginID] = append(c.server.sent[doc.Envelope.SessionOriginID], ids...)
	return domain.DocumentRef{Hash: hash}, nil
}

// historyComputer is one computer of a history: its tool's files, the order
// the sessions were made in, and its .cxt folder.
type historyComputer struct {
	files   map[string][]domain.RecordedItem
	order   []string
	source  *segmentSourceFake
	content *segmentContentSourceFake
	memory  *collectorStateFake
	service *SegmentUploadService
}

type history struct {
	t       *testing.T
	clock   int64
	next    int
	made    int
	times   map[string]int64
	git     *segmentGitFake
	server  *historyServer
	removal map[string]map[string]bool
}

func newHistory(t *testing.T) *history {
	return &history{t: t, clock: time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli(), times: map[string]int64{},
		git:     &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}}}},
		server:  &historyServer{reports: map[string]*historyReport{}, removed: map[string]bool{}, docs: map[domain.ContentHash][]string{}, sent: map[string][]string{}, refuse: map[string]bool{}},
		removal: map[string]map[string]bool{}}
}

func (h *history) computer() *historyComputer {
	root := h.t.TempDir()
	records := storage.NewSessionUploadFiles(func(context.Context, string) (string, bool) { return root, true })
	content := &segmentContentSourceFake{at: func(id string) (int64, bool) { ms, ok := h.times[id]; return ms, ok }}
	c := &historyComputer{files: map[string][]domain.RecordedItem{}, source: &segmentSourceFake{}, content: content,
		memory: &collectorStateFake{state: domain.CollectorState{Version: domain.CollectorStateVersion, EnabledAt: time.UnixMilli(h.clock).UTC().Format(time.RFC3339Nano)}}}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent([]byte("history"))}, nil
	}
	now := func() time.Time { return time.UnixMilli(h.clock).UTC() }
	c.service = NewSegmentUploadService(NewSegmentReportService(h.git, c.source), h.server, repo, "computer").
		WithSessionContent(historyContent{h.server}, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: content}).
		WithRemovals(h.server).WithRecordGuard(h.server).WithUploadRecords(records, now).
		WithCollectorState(c.memory, now, func(context.Context, string) string { return "epoch" })
	return c
}

// records makes n new records, each a second after the last.
func (h *history) records(n int) []domain.RecordedItem {
	var out []domain.RecordedItem
	for range n {
		h.next++
		h.clock += 1000
		id := "r" + strconv.Itoa(h.next)
		h.times[id] = h.clock
		out = append(out, domain.RecordedItem{ID: id, Turn: "t" + id, AtMs: h.clock, Folder: "/work/app", Branch: "main"})
	}
	return out
}

// commit makes a commit that the record at index of the session's file ran.
func (h *history) commit(c *historyComputer, id string, index int) {
	item := &c.files[id][index]
	sha := strings.Repeat(strconv.Itoa(len(h.git.records.Commits)%9+1), 40)
	sec := item.AtMs / 1000
	item.Commands = append(item.Commands, domain.RecordedCommand{StartedMs: item.AtMs - 500, EndedMs: item.AtMs, Folder: "/work/app", Tokens: []string{sha[:7]}})
	h.git.records.Commits = append(h.git.records.Commits, domain.RecordedCommit{SHA: sha, CreatedSec: sec, AuthoredSec: sec, AuthorEmail: "dev@example.test", Subject: "feat: synthetic", OnBranch: true})
	h.git.records.Worktrees[0].Made = append(h.git.records.Worktrees[0].Made, domain.MadeCommit{SHA: sha, AtSec: sec})
}

// session makes a session on c with the records given.
func (h *history) session(c *historyComputer, items ...[]domain.RecordedItem) string {
	h.made++
	id := "s" + strconv.Itoa(h.made)
	c.order = append(c.order, id)
	c.files[id] = historyJoin(items...)
	return id
}

func historyJoin(items ...[]domain.RecordedItem) []domain.RecordedItem {
	var out []domain.RecordedItem
	for _, some := range items {
		out = append(out, some...)
	}
	return out
}

// remove removes a session from the server, as its owner or a maintainer
// does, and keeps what only its report held.
func (h *history) remove(id string, byYou bool) {
	only := map[string]bool{}
	if held := h.server.reports[id]; held != nil {
		for record := range held.records {
			only[record] = true
		}
	}
	for other, held := range h.server.reports {
		if other != id {
			for record := range held.records {
				delete(only, record)
			}
		}
	}
	h.removal[id] = only
	delete(h.server.reports, id)
	h.server.removed[id] = byYou
}

// run runs one upload on c and checks the two rules.
func (h *history) run(c *historyComputer, kind, target string) domain.SegmentPushResult {
	h.t.Helper()
	var sessions []domain.RecordedSession
	for _, id := range c.order {
		if items, ok := c.files[id]; ok {
			sessions = append(sessions, domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder, Items: append([]domain.RecordedItem(nil), items...)})
		}
	}
	c.source.batch = domain.SessionRecordBatch{Sessions: sessions}
	before := map[string]map[string]bool{}
	for id, held := range h.server.reports {
		before[id] = held.records
	}
	h.server.sent = map[string][]string{}
	ctx, key := context.Background(), domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: target}
	var result domain.SegmentPushResult
	var err error
	switch kind {
	case "push":
		result, err = c.service.PushSegments(ctx, "/work/app")
	case "named":
		result, err = c.service.PushSegmentsOf(ctx, "/work/app", []domain.SessionUploadKey{key})
	case "drop":
		result, err = c.service.PushSessionDroppingMissing(ctx, "/work/app", key)
	case "collect":
		result, err = c.service.CollectSegments(ctx, "/work/app")
	case "resend":
		result, err = c.service.ResendSession(ctx, "/work/app", key)
	}
	if err != nil {
		h.t.Fatalf("%s %s: %v", kind, target, err)
	}
	kept := map[string]bool{}
	for _, held := range h.server.reports {
		for record := range held.records {
			kept[record] = true
		}
	}
	for id, records := range before {
		if h.server.removed[id] || kind == "drop" && id == target {
			continue
		}
		for record := range records {
			if !kept[record] {
				h.t.Fatalf("%s %s: %s left the server, which %s's report held (%s)", kind, target, record, id, h.state())
			}
		}
	}
	for removed, only := range h.removal {
		for id, records := range h.server.sent {
			if id == removed {
				continue
			}
			for _, record := range records {
				if only[record] && !before[id][record] {
					h.t.Fatalf("%s %s: %s, which only %s's report held, went up under %s (%s)", kind, target, record, removed, id, h.state())
				}
			}
		}
	}
	return result
}

// holds says which records the server's report of a session holds.
func (h *history) holds(id string) string {
	held := h.server.reports[id]
	if held == nil {
		return "none"
	}
	var ids []string
	for record := range held.records {
		ids = append(ids, record)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, _ := strconv.Atoi(ids[i][1:])
		b, _ := strconv.Atoi(ids[j][1:])
		return a < b
	})
	return strings.Join(ids, " ")
}

func (h *history) state() string {
	var ids []string
	for id := range h.server.reports {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []string
	for _, id := range ids {
		out = append(out, id+"=["+h.holds(id)+"]")
	}
	return strings.Join(out, " ")
}

func historyStates(result domain.SegmentPushResult) string {
	var out []string
	for _, session := range result.Sessions {
		out = append(out, session.ID+"="+string(session.State))
	}
	return strings.Join(out, " ")
}

// A fork or a resumed session whose file holds only the middle of a range of
// the report last sent of a removed session, neither of its ends, as after
// a file begun anew, sends none of that range: the records whose time is
// that of an event of the conversation kept with that report are withheld.
func TestSegmentUploadNeverSendsTheMiddleOfARemovedSessionsRangeUnderAnotherSession(t *testing.T) {
	for _, kind := range []string{"push", "collect"} {
		t.Run("resumed from the middle "+kind, func(t *testing.T) {
			h := newHistory(t)
			a := h.computer()
			s1 := h.session(a, h.records(3))
			h.run(a, kind, "")
			h.remove(s1, true)
			// s1's file is begun anew to r2 and r3; s2 is made from r2 and
			// goes on; s1's file is deleted.
			middle := a.files[s1][1]
			s2 := h.session(a, []domain.RecordedItem{middle}, h.records(1))
			delete(a.files, s1)
			h.run(a, kind, "")
			h.run(a, kind, "")
			if got := h.holds(s2); got != "r4" {
				t.Fatalf("the server holds %s as %s, want r4", s2, got)
			}
		})
		t.Run("a fork that wrote nothing, the original's file whole "+kind, func(t *testing.T) {
			h := newHistory(t)
			a := h.computer()
			s1 := h.session(a, h.records(5))
			h.run(a, kind, "")
			// s2 forks s1 at r3 and writes nothing: it starts first and
			// owns r1..r3, which s1's file still holds within the range
			// of its last report.
			s2 := h.session(a, a.files[s1][:3])
			h.remove(s1, true)
			h.run(a, kind, "")
			h.run(a, kind, "")
			if got := h.holds(s2); got != "none" && got != "" {
				t.Fatalf("the server holds %s as %s, want nothing", s2, got)
			}
		})
		t.Run("a session of its own written in the same time "+kind, func(t *testing.T) {
			h := newHistory(t)
			a := h.computer()
			// u writes r2 between s1's r1 and r3, and is first sent after
			// s1 is removed and its file deleted; s2 holds s1's r3 alone.
			s1 := h.session(a, h.records(1))
			u := h.session(a, h.records(1))
			a.files[s1] = append(a.files[s1], h.records(1)...)
			delete(a.files, u)
			h.run(a, kind, "")
			h.remove(s1, true)
			a.files[u] = []domain.RecordedItem{{ID: "r2", Turn: "tr2", AtMs: h.times["r2"], Folder: "/work/app", Branch: "main"}}
			s2 := h.session(a, a.files[s1][1:], h.records(1))
			delete(a.files, s1)
			h.run(a, kind, "")
			if got := h.holds(u) + " | " + h.holds(s2); got != "r2 | r4" {
				t.Fatalf("the server holds %s and %s as %s", u, s2, got)
			}
		})
		for _, removed := range []string{"deleted", "begun anew"} {
			t.Run("fork whose file is begun anew, the original's "+removed+" "+kind, func(t *testing.T) {
				h := newHistory(t)
				a := h.computer()
				r := h.session(a, h.records(5))
				h.run(a, kind, "")
				// r goes on; f forks it at r5 and writes r8, after r7: r
				// starts first and owns r1..r7.
				a.files[r] = append(a.files[r], h.records(2)...)
				f := h.session(a, a.files[r][:5], h.records(1))
				h.run(a, kind, "")
				if got := h.holds(r); got != "r1 r2 r3 r4 r5 r6 r7" {
					t.Fatalf("the server holds %s as %s", r, got)
				}
				h.remove(r, false)
				if removed == "deleted" {
					delete(a.files, r)
				} else {
					a.files[r] = historyJoin(a.files[r][6:], h.records(1))
				}
				// f's file is begun anew to r3, r4, r5 and r8, and f goes on.
				was := a.files[f]
				a.files[f] = historyJoin([]domain.RecordedItem{was[2], was[3], was[4], was[5]}, h.records(1))
				h.run(a, kind, "")
				h.run(a, kind, "")
				if got := h.holds(f); strings.Contains(got, "r3") || strings.Contains(got, "r4") || strings.Contains(got, "r5") || !strings.HasPrefix(got, "r8 ") {
					t.Fatalf("the server holds %s as %s, want r8 and what it wrote since", f, got)
				}
			})
		}
	}
}

// An automatic run takes a session whose report is the one it last sent as
// unchanged, without asking the server. When copies of that session's
// records decide whether another session may be sent, the server is asked
// whether it still holds that report: it may hold another, sent by a
// person's push or from another computer. Until it does, the other session
// is held back, and the skipped one is sent by the next run.
func TestCollectorAsksTheServerAboutASessionItTookAsUnchanged(t *testing.T) {
	t.Run("a push between two runs", func(t *testing.T) {
		h := newHistory(t)
		a := h.computer()
		s1 := h.session(a, h.records(5))
		h.run(a, "collect", "")
		// s2 forks s1 at r2 and writes nothing: it starts first and owns
		// r1 and r2, and a person's push stores it so.
		s2 := h.session(a, a.files[s1][:2])
		h.run(a, "push", "")
		if got := h.holds(s1) + " | " + h.holds(s2); got != "r3 r4 r5 | r1 r2" {
			t.Fatalf("after the push: %s", got)
		}
		// s2 writes: s1 starts first again, and its report is the one the
		// collector last sent.
		a.files[s2] = append(a.files[s2], h.records(1)...)
		first := h.run(a, "collect", "")
		if states := historyStates(first); states != s1+"=unchanged "+s2+"=protected" {
			t.Fatalf("first run: %s (%s)", states, h.state())
		}
		second := h.run(a, "collect", "")
		if states := historyStates(second); states != s1+"=stored "+s2+"=stored" {
			t.Fatalf("second run: %s (%s)", states, h.state())
		}
		if got := h.holds(s1) + " | " + h.holds(s2); got != "r1 r2 r3 r4 r5 | r6" {
			t.Fatalf("after the second run: %s", got)
		}
	})
	t.Run("another computer moved the records", func(t *testing.T) {
		h := newHistory(t)
		a, b := h.computer(), h.computer()
		s1 := h.session(a, h.records(2))
		h.run(a, "push", "")
		b.order, b.files[s1] = append(b.order, s1), append([]domain.RecordedItem(nil), a.files[s1]...)
		h.run(b, "collect", "")
		// On a, s2 resumes s1 and s1 goes on after s2 wrote: s2 starts
		// first and owns r1 and r2.
		s2 := h.session(a, a.files[s1], h.records(1))
		a.files[s1] = append(a.files[s1], h.records(1)...)
		h.run(a, "push", "")
		// b gets s2's file; there s1 still holds r1 and r2 alone, and owns
		// them, and its report is the one b's collector last sent.
		b.order, b.files[s2] = append(b.order, s2), append([]domain.RecordedItem(nil), a.files[s2]...)
		for range 3 {
			h.run(b, "collect", "")
		}
		if got := h.holds(s1) + " | " + h.holds(s2); got != "r4 | r1 r2 r3" {
			t.Fatalf("b's runs: %s", got)
		}
	})
}

// Removing a session that resumed another takes nothing of the other's own
// records, also those the server did not have yet: the report last sent of
// the removed session names what it held. The original goes on being sent
// with all of its records, and is never held back for them.
func TestSegmentUploadTakesNothingOfTheOriginalWhenItsResumedSessionIsRemoved(t *testing.T) {
	for _, kind := range []string{"push", "collect"} {
		for _, byYou := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s by you %v", kind, byYou), func(t *testing.T) {
				h := newHistory(t)
				a := h.computer()
				s1 := h.session(a, h.records(3))
				h.run(a, kind, "")
				// r4 is not on the server yet when s2 resumes s1.
				a.files[s1] = append(a.files[s1], h.records(1)...)
				s2 := h.session(a, a.files[s1], h.records(1))
				h.run(a, "named", s2)
				h.remove(s2, byYou)
				h.run(a, kind, "")
				a.files[s1] = append(a.files[s1], h.records(2)...)
				for range 3 {
					if result := h.run(a, kind, ""); result.Protected != 0 {
						t.Fatalf("held back: %+v (%s)", result.Sessions, h.state())
					}
				}
				if got := h.holds(s1); got != "r1 r2 r3 r4 r6 r7" {
					t.Fatalf("the server holds %s as %s", s1, got)
				}
			})
		}
	}
	t.Run("the original was never sent", func(t *testing.T) {
		h := newHistory(t)
		a := h.computer()
		s1 := h.session(a, h.records(4))
		s2 := h.session(a, a.files[s1], h.records(1))
		h.run(a, "named", s2)
		h.remove(s2, true)
		h.run(a, "named", s1)
		if got := h.holds(s1); got != "r1 r2 r3 r4" {
			t.Fatalf("the server holds %s as %s", s1, got)
		}
	})
}

// When another computer sent a session after this one did, the copy kept
// here is not the report the server held, as this computer learned when it
// compared the session and held it back. Once that session is removed, every
// record of its files is withheld, also one another session here owns, as
// that report may have held it.
func TestSegmentUploadWithholdsAllOfARemovedSessionAnotherComputerSentLast(t *testing.T) {
	h := newHistory(t)
	a, b := h.computer(), h.computer()
	s1 := h.session(a, h.records(2))
	// s2 forks s1 at r1 and writes nothing here: it starts first and owns r1.
	s2 := h.session(a, a.files[s1][:1])
	h.run(a, "push", "")
	if got := h.holds(s1) + " | " + h.holds(s2); got != "r2 | r1" {
		t.Fatalf("after a's push: %s", got)
	}
	// b has s2 with r3, then s1 with r4: there s1 starts first and owns r1.
	b.order, b.files[s2] = append(b.order, s2), historyJoin(a.files[s2], h.records(1))
	h.run(b, "push", "")
	b.order, b.files[s1] = append(b.order, s1), historyJoin(a.files[s1], h.records(1))
	h.run(b, "push", "")
	if got := h.holds(s1) + " | " + h.holds(s2); got != "r1 r2 r4 | r3" {
		t.Fatalf("after b's pushes: %s", got)
	}
	if result := h.run(a, "collect", ""); result.Protected != 2 {
		t.Fatalf("a's run: %s (%s)", historyStates(result), h.state())
	}
	h.remove(s1, false)
	h.run(a, "drop", s2)
	h.run(a, "push", "")
	if got := h.holds(s2); strings.Contains(got, "r1") {
		t.Fatalf("the server holds %s as %s", s2, got)
	}
}

// A copy is not sent again over what only a removed session held: here the
// original's owner removed it, a maintainer then removed the session that
// had taken its history over, and the original was allowed again after its
// file was deleted. The copy holds the history the removed session's report
// alone held, so the resend is held back and names that session.
func TestResendDoesNotSendWhatOnlyARemovedSessionHeld(t *testing.T) {
	h := newHistory(t)
	a := h.computer()
	s1 := h.session(a, h.records(3))
	h.run(a, "push", "")
	s2 := h.session(a, a.files[s1], h.records(1))
	a.files[s1] = h.records(1)
	h.run(a, "push", "")
	if got := h.holds(s1) + " | " + h.holds(s2); got != "r1 r2 r3 | r1 r2 r3 r4" {
		t.Fatalf("after the push: %s", got)
	}
	h.remove(s1, true)
	h.remove(s2, false)
	delete(a.files, s1)
	delete(h.server.removed, s1)
	delete(h.removal, s1)
	result := h.run(a, "resend", s1)
	if result.Protected != 1 || !strings.Contains(result.Sessions[0].Reason, "claude "+s2) || h.holds(s1) != "none" {
		t.Fatalf("resend: %+v (%s)", result.Sessions, h.state())
	}
}

// A session's records that now belong to another session, as to a fork that
// starts first, stay in its report while that session's report goes up
// without its conversation: the server takes a new session's report so, and
// replacing the other's would leave the records in no conversation there.
// The session is held back, naming that session, until a run sends its
// conversation.
func TestSegmentUploadHoldsBackWhileTheOwnerGoesUpWithoutItsConversation(t *testing.T) {
	for _, kind := range []string{"push", "collect"} {
		for _, failure := range []string{"a record changed", "a document refused"} {
			for _, fork := range []string{"wrote nothing", "went on first"} {
				t.Run(kind+", "+failure+", the fork "+fork, func(t *testing.T) {
					h := newHistory(t)
					a := h.computer()
					o := h.session(a, h.records(3))
					h.run(a, kind, "")
					// f forks o and starts first: it owns r1..r3.
					f := h.session(a, a.files[o])
					want := "r1 r2 r3 | r4"
					if fork == "went on first" {
						a.files[f] = append(a.files[f], h.records(1)...)
						want = "r1 r2 r3 r4 | r5"
					}
					a.files[o] = append(a.files[o], h.records(1)...)
					fail := func(on bool) {
						if failure == "a record changed" {
							a.content.missing = nil
							if on {
								a.content.missing = map[string][]string{f: {"r1"}}
							}
							return
						}
						h.server.refuse[f] = on
					}
					fail(true)
					for run := range 2 {
						result := h.run(a, kind, "")
						states := historyStates(result)
						if states != f+"=stored "+o+"=protected" && (run == 0 || states != f+"=unchanged "+o+"=protected") {
							t.Fatalf("run %d: %s (%s)", run, states, h.state())
						}
						if lacking := result.Sessions[1].Lacking; lacking == nil || !reflect.DeepEqual(lacking.Unstored, []string{"claude " + f}) {
							t.Fatalf("run %d: %s is held back for %+v", run, o, lacking)
						}
						if got := h.holds(o); got != "r1 r2 r3" {
							t.Fatalf("run %d: the server holds %s as %s", run, o, got)
						}
					}
					fail(false)
					if result := h.run(a, kind, ""); result.Protected != 0 {
						t.Fatalf("the conversation goes up: %s (%s)", historyStates(result), h.state())
					}
					if got := h.holds(f) + " | " + h.holds(o); got != want {
						t.Fatalf("the server holds %s and %s as %s, want %s", f, o, got, want)
					}
				})
			}
		}
	}
}

// A report the server took without its conversation holds none of what its
// ranges name. A session takes back nothing of a removed session's records
// from such a report, since that would upload their conversation under it
// for the first time: it is held back, naming the removed session, and
// --drop-missing gives up what its ranges name.
func TestSegmentUploadTakesNothingBackFromAReportWithoutItsConversation(t *testing.T) {
	for _, kind := range []string{"push", "collect"} {
		for _, byYou := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s by you %v", kind, byYou), func(t *testing.T) {
				h := newHistory(t)
				a := h.computer()
				// s2 resumes s1 and writes nothing yet: s1 owns r1..r3, and
				// the server holds a report of s2 with no records.
				s1 := h.session(a, h.records(3))
				s2 := h.session(a, a.files[s1])
				h.run(a, kind, "")
				// s1's file is begun anew to r3 and r4: s2 starts first and
				// owns r1..r3, and the run cannot read its conversation.
				a.files[s1] = historyJoin(a.files[s1][2:], h.records(1))
				a.content.missing = map[string][]string{s2: {"r1"}}
				h.run(a, kind, "")
				if held := h.server.reports[s2]; held == nil || held.body.Records != 3 || held.body.NamesConversation() {
					t.Fatalf("the server holds %s as %+v", s2, held)
				}
				a.content.missing = nil
				h.remove(s1, byYou)
				// The collector does not send s2, which owns no record now;
				// a push holds it back, naming s1.
				for range 2 {
					h.run(a, kind, "")
				}
				result := h.run(a, "push", "")
				if states := historyStates(result); states != s2+"=protected "+s1+"=removed" {
					t.Fatalf("after the removal: %s (%s)", states, h.state())
				}
				if lacking := result.Sessions[0].Lacking; lacking == nil || !reflect.DeepEqual(lacking.Removed, []string{"claude " + s1}) {
					t.Fatalf("%s is held back for %+v", s2, lacking)
				}
				h.run(a, "drop", s2)
				if result := h.run(a, "push", ""); result.Protected != 0 || h.holds(s2) != "" {
					t.Fatalf("after --drop-missing: %s (%s)", historyStates(result), h.state())
				}
			})
		}
	}
}

// A report this computer built names, in its log line, the records between
// the ends of its ranges that it left out, copies of other sessions' and
// withheld ones. A session takes none of them back from that report, though
// their count fits one of its ranges once copies of records it owned then
// belong to a session that starts first.
func TestSegmentUploadTakesBackNothingItsOwnReportLeftOut(t *testing.T) {
	for _, kind := range []string{"push", "collect"} {
		t.Run("forks of forks "+kind, func(t *testing.T) {
			h := newHistory(t)
			a := h.computer()
			o := h.session(a, h.records(3))
			h.run(a, kind, "")
			// f forks o and writes r4 and r5; o goes on; g forks f and
			// writes r7; f goes on.
			f := h.session(a, a.files[o], h.records(2))
			a.files[o] = append(a.files[o], h.records(1)...)
			g := h.session(a, a.files[f], h.records(1))
			a.files[f] = append(a.files[f], h.records(1)...)
			h.run(a, kind, "")
			if got := h.holds(o) + " | " + h.holds(f) + " | " + h.holds(g); got != "r1 r2 r3 r6 | r8 | r4 r5 r7" {
				t.Fatalf("after the forks: %s", got)
			}
			// g is removed and its file deleted: f starts first and owns
			// r1..r3, and its report leaves r4 and r5 out.
			h.remove(g, true)
			delete(a.files, g)
			h.run(a, kind, "")
			if got := h.holds(o) + " | " + h.holds(f); got != "r6 | r1 r2 r3 r8" {
				t.Fatalf("after the removal: %s", got)
			}
			// k forks f: o owns r1..r3 again, and f's range r1..r8 counts
			// as many records as r1, r4, r5 and r8.
			k := h.session(a, a.files[f], h.records(1))
			for range 2 {
				if result := h.run(a, kind, ""); result.Protected != 0 {
					t.Fatalf("after the fork: %s (%s)", historyStates(result), h.state())
				}
			}
			if got := h.holds(o) + " | " + h.holds(f) + " | " + h.holds(k); got != "r1 r2 r3 r6 | r8 | r9" {
				t.Fatalf("after the fork: %s", got)
			}
		})
	}
	for _, kind := range []string{"push", "collect"} {
		t.Run("a resumed session after a commit "+kind, func(t *testing.T) {
			h := newHistory(t)
			a := h.computer()
			// s1 commits at r1. s2 forks it at r2 and writes r3; s1 goes
			// on; s3 forks it at r4 and writes r5; s1 goes on.
			s1 := h.session(a, h.records(2))
			h.commit(a, s1, 0)
			s2 := h.session(a, a.files[s1], h.records(1))
			a.files[s1] = append(a.files[s1], h.records(1)...)
			s3 := h.session(a, a.files[s1], h.records(1))
			a.files[s1] = append(a.files[s1], h.records(2)...)
			h.run(a, kind, "")
			if got := h.holds(s1) + " | " + h.holds(s2) + " | " + h.holds(s3); got != "r6 r7 | r1 r2 r3 | r4 r5" {
				t.Fatalf("after the forks: %s", got)
			}
			// s3 is removed, and the files of s2 and s3 are deleted: s1's
			// report holds r1 alone, then r2, r6 and r7, and leaves r4 out.
			h.remove(s3, true)
			delete(a.files, s2)
			delete(a.files, s3)
			h.run(a, kind, "")
			if got := h.holds(s1); got != "r1 r2 r6 r7" {
				t.Fatalf("after the removal: %s", got)
			}
			if body := h.server.reports[s1].body; len(body.Segments) != 1 || body.Uncommitted == nil || body.Uncommitted.First != "r2" || body.Uncommitted.LastOrdinal-body.Uncommitted.FirstOrdinal != 2 {
				t.Fatalf("the report of %s: %+v", s1, body)
			}
			// s4 resumes s1 and writes r8, s1 goes on: s4 starts first and
			// owns r1, r2, r6 and r7.
			s4 := h.session(a, a.files[s1], h.records(1))
			a.files[s1] = append(a.files[s1], h.records(1)...)
			for range 2 {
				if result := h.run(a, kind, ""); result.Protected != 0 {
					t.Fatalf("after the resume: %s (%s)", historyStates(result), h.state())
				}
			}
			if got := h.holds(s1) + " | " + h.holds(s4); got != "r9 | r1 r2 r6 r7 r8" {
				t.Fatalf("after the resume: %s", got)
			}
		})
	}
}
