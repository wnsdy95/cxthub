package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Every record in these tests is synthetic.

type usagePut struct {
	session string
	usage   domain.AnchoredSessionUsage
}

// usageRemoteFake is the server's side of token usage. log, when set, is
// shared with the report remote, so that a test sees the order of requests.
type usageRemoteFake struct {
	log    *[]string
	puts   []usagePut
	answer func(session string) error
	// listed and stored are what the server holds, for a usage-only run.
	listed  []domain.AnchoredSessionListed
	listErr error
	stored  map[string]domain.AnchoredSessionStored
	gets    []string
}

func (f *usageRemoteFake) PutAnchoredSessionUsage(_ context.Context, _ string, provider domain.ProviderKind, session string, usage domain.AnchoredSessionUsage) (domain.AnchoredUsageReceipt, error) {
	f.puts = append(f.puts, usagePut{session, usage})
	if f.log != nil {
		*f.log = append(*f.log, "usage "+session)
	}
	if f.answer != nil {
		if err := f.answer(session); err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
	}
	return domain.AnchoredUsageReceipt{Stored: len(usage.Slots)}, nil
}

func (f *usageRemoteFake) ListAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionListed, error) {
	return f.listed, f.listErr
}

func (f *usageRemoteFake) GetStoredAnchoredSession(_ context.Context, _ string, provider domain.ProviderKind, session string) (domain.AnchoredSessionStored, error) {
	f.gets = append(f.gets, session)
	stored, ok := f.stored[session]
	if !ok {
		return domain.AnchoredSessionStored{}, segmentUploadStatus(404)
	}
	return stored, nil
}

// usageBodyHash is the hash the fake server gives a report.
func usageBodyHash(body domain.AnchoredSessionBody) domain.ContentHash {
	return domain.ContentHash("sha256:" + domain.Fingerprint(body))
}

// usageFixture is a repository with two Claude Code sessions whose answers
// carry token usage, one that made a commit and one that made none, and a
// Codex thread, whose usage is not read. The report remote answers like the
// real server: a report it holds is unchanged, at the hash it names.
type usageFixture struct {
	service *SegmentUploadService
	remote  *segmentRemoteFake
	usage   *usageRemoteFake
	claude  *segmentSourceFake
	state   *collectorStateFake
	log     []string
	now     time.Time
}

func newUsageFixture(t *testing.T) *usageFixture {
	t.Helper()
	sha := strings.Repeat("a", 40)
	f := &usageFixture{state: &collectorStateFake{}, now: time.Date(2031, 1, 2, 4, 0, 0, 0, time.UTC)}
	held := map[string]domain.ContentHash{}
	f.remote = &segmentRemoteFake{answer: func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		f.log = append(f.log, "report "+upload.SessionID)
		hash := usageBodyHash(upload.Body)
		changed := held[upload.SessionID] != hash
		held[upload.SessionID] = hash
		return domain.AnchoredSessionReceipt{Revision: 1, BodyHash: hash, Changed: changed}, nil
	}}
	f.usage = &usageRemoteFake{log: &f.log}
	git := &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main",
		Made: []domain.MadeCommit{{SHA: sha, AtSec: collectorDay(2) / 1000}}}},
		Commits: []domain.RecordedCommit{{SHA: sha, CreatedSec: collectorDay(2) / 1000, AuthoredSec: collectorDay(2) / 1000, AuthorEmail: "dev@example.test", Subject: "feat: synthetic", OnBranch: true}}}}
	item := func(id string, second int, message string, output int64, commands ...domain.RecordedCommand) domain.RecordedItem {
		recorded := domain.RecordedItem{ID: id, Turn: "t1", AtMs: collectorDay(second), Folder: "/work/app", Branch: "main", Commands: commands}
		if message != "" {
			recorded.Usage = &domain.RecordedUsage{MessageID: message, Output: output, Input: 1, CacheRead: 100}
		}
		return recorded
	}
	f.claude = &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{
		{Provider: domain.ProviderClaude, ID: "with-commit", Scope: domain.SessionScopeFolder, UsageRead: true, Items: []domain.RecordedItem{
			item("m1", 1, "", 0),
			item("m2", 3, "msg-a", 10, domain.RecordedCommand{StartedMs: collectorDay(1), EndedMs: collectorDay(3), Folder: "/work/app", Tokens: []string{sha[:7]}}),
			item("m3", 4, "msg-a", 10),
			item("m4", 5, "msg-b", 5)}},
		{Provider: domain.ProviderClaude, ID: "without-commit", Scope: domain.SessionScopeFolder, UsageRead: true, Items: []domain.RecordedItem{item("w1", 10, "msg-c", 7)}},
	}}}
	codex := &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{
		{Provider: domain.ProviderCodex, ID: "thread-1", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{{ID: "turn-1/item-1", Turn: "turn-1", AtMs: collectorDay(20), Folder: "/work/app", Branch: "main"}}},
	}}}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent([]byte("synthetic repository")), RemoteURL: "https://example.test/team/app"}, nil
	}
	f.service = NewSegmentUploadService(NewSegmentReportService(git, f.claude, codex), f.remote, repo, "laptop").WithUsage(f.usage).
		WithCollectorState(f.state, func() time.Time { return f.now }, func(context.Context, string) string { return "epoch-1" })
	return f
}

// began sets when automatic reading began, before every record.
func (f *usageFixture) began() {
	f.state.state = domain.CollectorState{Version: domain.CollectorStateVersion, EnabledAt: time.Date(2031, 1, 2, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)}
}

func (f *usageFixture) collect(t *testing.T) domain.SegmentPushResult {
	t.Helper()
	f.log, f.remote.uploads, f.usage.puts = nil, nil, nil
	result, err := f.service.CollectSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatalf("the run failed: %v", err)
	}
	return result
}

func usageStates(result domain.SegmentPushResult) map[string]domain.SegmentUsageState {
	out := map[string]domain.SegmentUsageState{}
	for _, session := range result.Sessions {
		out[session.ID] = session.Usage
	}
	return out
}

// Each Claude Code session's usage goes up right after its report, pinned to
// the hash the server gave the report, and split at the report's ranges. A
// Codex thread sends none.
func TestSegmentUploadSendsTokenUsageAfterEachReport(t *testing.T) {
	f := newUsageFixture(t)
	result, err := f.service.PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"report with-commit", "usage with-commit", "report without-commit", "usage without-commit", "report thread-1"}; !reflect.DeepEqual(f.log, want) {
		t.Fatalf("requests: %v", f.log)
	}
	if result.Usage == nil || *result.Usage != (domain.SegmentPushUsage{Stored: 2}) || result.Stored != 3 || result.Refused != 0 {
		t.Fatalf("result: %+v usage %+v", result, result.Usage)
	}
	if got := usageStates(result); !reflect.DeepEqual(got, map[string]domain.SegmentUsageState{"with-commit": domain.SegmentUsageStored, "without-commit": domain.SegmentUsageStored, "thread-1": ""}) {
		t.Fatalf("usage by session: %v", got)
	}
	first := f.usage.puts[0]
	want := domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: usageBodyHash(f.remote.uploads[0].Body), Slots: []domain.AnchoredUsageSlot{
		{At: "2031-01-02T03:00:00Z", FirstOrdinal: 1, LastOrdinal: 3, Output: 15, Input: 2, CacheRead: 200, Messages: 2}}}
	if first.session != "with-commit" || !reflect.DeepEqual(first.usage, want) {
		t.Fatalf("usage of with-commit:\n got %+v\nwant %+v", first.usage, want)
	}
	// A run a person asks for sends it again, as it sends every report.
	f.log = nil
	if _, err := f.service.PushSegments(context.Background(), "/work/app"); err != nil || len(f.usage.puts) != 4 {
		t.Fatalf("a second push: %v, %d usage uploads", err, len(f.usage.puts))
	}
	// cxt segments resend sends no usage.
	f.service.WithUploadRecords(&keptReportFake{}, time.Now)
	if _, err := f.service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "without-commit"}}); err != nil {
		t.Fatal(err)
	}
	f.usage.puts = nil
	if _, err := f.service.ResendSession(context.Background(), "/work/app", domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "without-commit"}); err != nil || len(f.usage.puts) != 0 {
		t.Fatalf("a resend: %v, usage uploads %+v", err, f.usage.puts)
	}
}

// The collector remembers the server's hash of each report and the usage it
// sent with it, and sends usage again only when it or the report changed.
func TestCollectorSendsTokenUsageOnlyWhenItChanged(t *testing.T) {
	f := newUsageFixture(t)
	f.began()
	result := f.collect(t)
	if result.Usage == nil || result.Usage.Stored != 2 || len(f.usage.puts) != 2 {
		t.Fatalf("first run: %+v", result.Usage)
	}
	remembered := f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")]
	if remembered.BodyHash != usageBodyHash(f.remote.uploads[0].Body) || remembered.UsageSent == "" {
		t.Fatalf("remembered: %+v", remembered)
	}
	// Nothing changed: no request at all.
	result = f.collect(t)
	if len(f.log) != 0 || *result.Usage != (domain.SegmentPushUsage{Unchanged: 2}) {
		t.Fatalf("an unchanged run sent %v: %+v", f.log, result.Usage)
	}
	if got := usageStates(result); got["with-commit"] != domain.SegmentUsageUnchanged || got["without-commit"] != domain.SegmentUsageUnchanged {
		t.Fatalf("usage by session: %v", got)
	}
	// A session that went on sends its report and its usage; the other
	// sends nothing.
	session := &f.claude.batch.Sessions[1]
	session.Items = append(session.Items, domain.RecordedItem{ID: "w2", Turn: "t2", AtMs: collectorDay(1000), Folder: "/work/app", Branch: "main",
		Usage: &domain.RecordedUsage{MessageID: "msg-d", Output: 3}})
	f.collect(t)
	if want := []string{"report without-commit", "usage without-commit"}; !reflect.DeepEqual(f.log, want) {
		t.Fatalf("after a session went on: %v", f.log)
	}
	if slots := f.usage.puts[0].usage.Slots; len(slots) != 2 || slots[1].At != "2031-01-02T03:15:00Z" || slots[1].Output != 3 {
		t.Fatalf("its usage: %+v", slots)
	}

	// The memory an earlier cxt left holds no hash of the reports: the run
	// sends each report again, unchanged, to learn it, and then the usage.
	for key, remembered := range f.state.state.Sessions {
		remembered.BodyHash, remembered.UsageSent = "", ""
		f.state.state.Sessions[key] = remembered
	}
	result = f.collect(t)
	if want := []string{"report with-commit", "usage with-commit", "report without-commit", "usage without-commit"}; !reflect.DeepEqual(f.log, want) || result.Unchanged != 3 || result.Stored != 0 {
		t.Fatalf("after an earlier cxt: %v, %+v", f.log, result)
	}
	// Without usage to send, the report is not sent again for a hash.
	for key, remembered := range f.state.state.Sessions {
		remembered.BodyHash = ""
		f.state.state.Sessions[key] = remembered
	}
	f.service.WithUsage(nil)
	if result := f.collect(t); len(f.log) != 0 || result.Usage != nil {
		t.Fatalf("a run that sends no usage sent %v: %+v", f.log, result.Usage)
	}
}

// No answer of the server to a usage upload stops the run: every report is
// still sent, the reason is said once, no more usage is sent in the run, and
// no report is counted as refused. The next run tries again, except counts
// the server refused as they are.
func TestCollectorKeepsSendingReportsWhenUsageFails(t *testing.T) {
	for name, test := range map[string]struct {
		err     error
		says    string
		state   domain.SegmentUsageState
		refused bool
	}{
		"a server from before token usage": {segmentUploadStatus(404), "does not take token counts yet", domain.SegmentUsageNotSent, false},
		"a server error":                   {fmt.Errorf("wrapped: %w", segmentUploadStatus(500)), "synthetic status 500", domain.SegmentUsageNotSent, false},
		"no connection":                    {errors.New("connection refused"), "connection refused", domain.SegmentUsageNotSent, false},
		"another report on the server":     {segmentUploadStatus(409), "synthetic status 409", domain.SegmentUsageNotSent, false},
		"counts the server refuses":        {segmentUploadStatus(422), "synthetic status 422", domain.SegmentUsageRefused, true},
		"a request the server cannot read": {segmentUploadStatus(400), "synthetic status 400", domain.SegmentUsageRefused, true},
		"counts too large to take":         {segmentUploadStatus(413), "synthetic status 413", domain.SegmentUsageRefused, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newUsageFixture(t)
			f.began()
			f.usage.answer = func(string) error { return test.err }
			result := f.collect(t)
			if len(f.remote.uploads) != 3 || result.Stored != 3 || result.Refused != 0 || len(result.Sessions) != 3 {
				t.Fatalf("the reports: %d sent, %+v", len(f.remote.uploads), result)
			}
			if len(f.usage.puts) != 1 || result.Usage == nil || result.Usage.Stored != 0 || !strings.Contains(result.Usage.NotSent, test.says) {
				t.Fatalf("usage: %d sent, %+v", len(f.usage.puts), result.Usage)
			}
			if test.refused != (result.Usage.Refused == 1) || test.refused != strings.Contains(result.Usage.NotSent, "not sent again until the session or its report changes") ||
				!strings.Contains(result.Usage.NotSent, "the reports were sent, and the next run") {
				t.Fatalf("what the run says of the counts: %+v", result.Usage)
			}
			if got := usageStates(result); !reflect.DeepEqual(got, map[string]domain.SegmentUsageState{"with-commit": test.state, "without-commit": "", "thread-1": ""}) {
				t.Fatalf("usage by session: %v", got)
			}
			run := f.state.state.LastRun
			if run == nil || run.Error != "" || run.Refused != 0 || run.Stored != 3 || run.UsageNotSent != result.Usage.NotSent || run.UsageRefused != result.Usage.Refused {
				t.Fatalf("the run as remembered: %+v", run)
			}
			// The next run, against a server that takes usage now, sends the
			// usage of both sessions, but not again what the server refused
			// as it is: that session is said to be refused, on every run
			// until it or its report changes.
			f.usage.answer = nil
			for round := 0; round < 2; round++ {
				next := f.collect(t)
				sent := []string{}
				for _, put := range f.usage.puts {
					sent = append(sent, put.session)
				}
				want := []string{"with-commit", "without-commit"}
				if test.refused {
					want = []string{"without-commit"}
				}
				if round > 0 {
					want = []string{}
				}
				if !reflect.DeepEqual(sent, want) || next.Usage.NotSent != "" || f.state.state.LastRun.UsageNotSent != "" {
					t.Fatalf("run %d sent the usage of %v: %+v", round+2, sent, next.Usage)
				}
				refused := 0
				if test.refused {
					refused = 1
				}
				if state := usageStates(next)["with-commit"]; next.Usage.Refused != refused || f.state.state.LastRun.UsageRefused != refused ||
					test.refused != (state == domain.SegmentUsageRefused) || !test.refused && state != domain.SegmentUsageStored && state != domain.SegmentUsageUnchanged {
					t.Fatalf("run %d: with-commit %q, %+v, remembered %+v", round+2, state, next.Usage, f.state.state.LastRun)
				}
				// After the server answered that it holds another report,
				// the report is sent again before its usage, and pinned to it.
				if code, ok := test.err.(segmentUploadStatus); ok && code == 409 && round == 0 && (len(f.remote.uploads) != 1 || f.remote.uploads[0].SessionID != "with-commit" || next.Unchanged != 3) {
					t.Fatalf("after another report: %d reports sent, %+v", len(f.remote.uploads), next)
				}
			}
			if !test.refused {
				return
			}
			// Once the session went on, its counts are other ones and are
			// sent again.
			session := &f.claude.batch.Sessions[0]
			session.Items = append(session.Items, domain.RecordedItem{ID: "m5", Turn: "t2", AtMs: collectorDay(1000), Folder: "/work/app", Branch: "main",
				Usage: &domain.RecordedUsage{MessageID: "msg-e", Output: 2}})
			next := f.collect(t)
			if len(f.usage.puts) != 1 || f.usage.puts[0].session != "with-commit" || next.Usage.Refused != 0 || usageStates(next)["with-commit"] != domain.SegmentUsageStored {
				t.Fatalf("after the session went on: %+v, %+v", f.usage.puts, next.Usage)
			}
			if remembered := f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")]; remembered.UsageRefused != "" || remembered.UsageSent == "" {
				t.Fatalf("remembered: %+v", remembered)
			}
		})
	}
	// A run a person asks for keeps going the same way.
	f := newUsageFixture(t)
	f.usage.answer = func(string) error { return segmentUploadStatus(503) }
	result, err := f.service.PushSegments(context.Background(), "/work/app")
	if err != nil || len(f.remote.uploads) != 3 || result.Refused != 0 || len(f.usage.puts) != 1 || result.Usage.NotSent == "" {
		t.Fatalf("a push: %v, %d reports, %+v", err, len(f.remote.uploads), result.Usage)
	}
	// A cancelled run stops as every run does.
	ctx, cancel := context.WithCancel(context.Background())
	f.usage.answer = func(string) error { cancel(); return nil }
	if _, err := f.service.PushSegments(ctx, "/work/app"); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled push: %v", err)
	}
}

// A server that takes usage answers 404 with its own code for a session it
// no longer holds, as after the session was removed on the web; a server
// from before token usage answers 404 from its router, with no code. A
// removed session is not taken for an old server: the run says what it is,
// forgets what it sent of the session, and the next run finds it removed
// before it sends anything of it and sends the counts of the sessions after
// it. It does not keep them from going up run after run.
func TestCollectorTellsARemovedSessionFromAServerWithoutUsage(t *testing.T) {
	f := newUsageFixture(t)
	f.began()
	removals := &removalRemoteFake{}
	f.service.WithRemovals(removals)
	// The first run sends every report, but not the counts.
	f.usage.answer = func(string) error { return segmentUploadStatus(503) }
	if first := f.collect(t); first.Stored != 3 || first.Usage.Stored != 0 || len(f.usage.puts) != 1 {
		t.Fatalf("first run: %+v %+v", first, first.Usage)
	}
	// The session that sorts first is removed on the web.
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "with-commit"}}
	f.usage.answer = func(session string) error {
		if session == "with-commit" {
			return segmentUploadCoded{404, "not_found"}
		}
		return nil
	}
	second := f.collect(t)
	if len(f.usage.puts) != 1 || f.usage.puts[0].session != "with-commit" || len(f.remote.uploads) != 0 {
		t.Fatalf("second run: usage %+v, %d reports", f.usage.puts, len(f.remote.uploads))
	}
	if strings.Contains(second.Usage.NotSent, "does not take token counts") || !strings.Contains(second.Usage.NotSent, "holds no report of claude with-commit any more") ||
		usageStates(second)["with-commit"] != domain.SegmentUsageNotOnServer || second.Usage.Refused != 0 || second.Refused != 0 {
		t.Fatalf("second run: %+v, %v", second.Usage, usageStates(second))
	}
	if remembered := f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")]; remembered.Sent != "" || remembered.BodyHash != "" || remembered.UsageSent != "" {
		t.Fatalf("what is remembered of the removed session: %+v", remembered)
	}
	lists := removals.lists
	third := f.collect(t)
	if len(f.usage.puts) != 1 || f.usage.puts[0].session != "without-commit" || third.Usage.Stored != 1 || third.Usage.NotSent != "" || len(f.remote.uploads) != 0 {
		t.Fatalf("third run: usage %+v, %+v, %d reports", f.usage.puts, third.Usage, len(f.remote.uploads))
	}
	if third.Removed != 1 || removals.lists != lists+1 || f.state.state.LastRun.UsageNotSent != "" {
		t.Fatalf("third run: %d removed, the list asked %d times", third.Removed, removals.lists-lists)
	}
	if _, kept := f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")]; kept {
		t.Fatal("the removed session is still remembered")
	}
	if fourth := f.collect(t); len(f.usage.puts) != 0 || fourth.Usage.Unchanged != 1 || usageStates(fourth)["without-commit"] != domain.SegmentUsageUnchanged {
		t.Fatalf("fourth run: usage %+v, %+v", f.usage.puts, fourth.Usage)
	}
	// A run a person asks for says the same and sends the report of every
	// session that is not removed.
	f.usage.answer = func(string) error { return segmentUploadCoded{404, "not_found"} }
	removals.listed = nil
	pushed, err := f.service.PushSegments(context.Background(), "/work/app")
	if err != nil || !strings.Contains(pushed.Usage.NotSent, "holds no report of claude with-commit") || len(f.usage.puts) != 1 {
		t.Fatalf("a push: %v %+v", err, pushed.Usage)
	}
}

// A usage-only run sends the usage of the sessions whose report the server
// holds as this computer cuts them now, and nothing else: no report, no
// conversation.
func TestPushUsageSendsOnlyTheCountsOfSessionsOnTheServer(t *testing.T) {
	f := newUsageFixture(t)
	report, _ := f.service.reports.read(context.Background(), "/work/app")
	segments, _ := domain.BuildSegmentReportWithRecords(report)
	bodies := map[string]domain.AnchoredSessionBody{}
	for _, upload := range domain.BuildAnchoredUploadPlan(segments, report.Git.Commits, sameSubject, "laptop", domain.UploadingPlace{}).Uploads {
		bodies[upload.SessionID] = upload.Body
	}
	other := bodies["without-commit"]
	other.Records = 0
	f.usage.listed = []domain.AnchoredSessionListed{
		{Provider: domain.ProviderClaude, SessionID: "with-commit", BodyHash: "sha256:held"},
		{Provider: domain.ProviderClaude, SessionID: "without-commit", BodyHash: "sha256:older"},
		{Provider: domain.ProviderCodex, SessionID: "thread-1"},
	}
	f.usage.stored = map[string]domain.AnchoredSessionStored{
		// The server attached the conversation; the cut is the same.
		"with-commit":    {BodyHash: "sha256:held", Body: withContent(bodies["with-commit"])},
		"without-commit": {BodyHash: "sha256:older", Body: other},
	}
	result, err := f.service.PushUsage(context.Background(), "/work/app", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.remote.uploads) != 0 || len(f.usage.puts) != 1 || f.usage.puts[0].session != "with-commit" || f.usage.puts[0].usage.BodyHash != "sha256:held" {
		t.Fatalf("sent %d reports and the usage %+v", len(f.remote.uploads), f.usage.puts)
	}
	if result.Stored != 1 || result.OtherReport != 1 || result.NotRead != 1 || result.NotOnServer != 0 || result.NotSent != "" || len(result.Sessions) != 3 {
		t.Fatalf("result: %+v", result)
	}
	if stored := result.Sessions[0]; stored.State != domain.SegmentUsageStored || stored.Slots != 1 || stored.OutputTokens != 15 {
		t.Fatalf("the stored session: %+v", stored)
	}
	if !strings.Contains(result.Sessions[1].Reason, "cxt segments push claude without-commit") || result.Sessions[2].State != domain.SegmentUsageNotRead {
		t.Fatalf("sessions: %+v", result.Sessions)
	}

	// A session that is not yours on the server, or not there at all, is
	// listed and not sent; one asked for that this computer does not hold
	// is named.
	f.usage.puts, f.usage.gets = nil, nil
	f.usage.listed = []domain.AnchoredSessionListed{{Provider: domain.ProviderClaude, SessionID: "with-commit", Shared: true}}
	result, err = f.service.PushUsage(context.Background(), "/work/app", []domain.SessionUploadKey{
		{Provider: domain.ProviderClaude, SessionID: "with-commit"}, {Provider: domain.ProviderClaude, SessionID: "without-commit"}, {Provider: domain.ProviderClaude, SessionID: "gone"}})
	if err != nil || result.NotOnServer != 2 || len(result.Sessions) != 2 || len(f.usage.puts) != 0 || len(f.usage.gets) != 0 ||
		!reflect.DeepEqual(result.NotFound, []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "gone"}}) {
		t.Fatalf("sessions not on the server: %v %+v", err, result)
	}

	// One session's counts refused leaves the others; a server from before
	// token usage, or any other error, stops the run with the reason.
	f.usage.listed = []domain.AnchoredSessionListed{{Provider: domain.ProviderClaude, SessionID: "with-commit"}, {Provider: domain.ProviderClaude, SessionID: "without-commit"}}
	f.usage.stored["without-commit"] = domain.AnchoredSessionStored{BodyHash: "sha256:now", Body: bodies["without-commit"]}
	for status, want := range map[int]string{422: "", 404: "does not take token counts yet", 500: "synthetic status 500"} {
		f.usage.puts = nil
		f.usage.answer = func(session string) error {
			if session == "with-commit" {
				return segmentUploadStatus(status)
			}
			return nil
		}
		result, err = f.service.PushUsage(context.Background(), "/work/app", nil)
		if err != nil || !strings.Contains(result.NotSent, want) || (want == "") != (result.NotSent == "") {
			t.Fatalf("status %d: %v %+v", status, err, result)
		}
		if status == 422 && (result.Refused != 1 || result.Stored != 1 || len(f.usage.puts) != 2) || status != 422 && (result.Stored != 0 || len(f.usage.puts) != 1) {
			t.Fatalf("status %d: %d sent, %+v", status, len(f.usage.puts), result)
		}
	}
	// A session removed since its report was read is answered 404 with the
	// server's code: it is listed, and the others are sent.
	f.usage.puts = nil
	f.usage.answer = func(session string) error {
		if session == "with-commit" {
			return segmentUploadCoded{404, "not_found"}
		}
		return nil
	}
	result, err = f.service.PushUsage(context.Background(), "/work/app", nil)
	if err != nil || result.NotSent != "" || result.NotOnServer != 1 || result.Stored != 1 || len(f.usage.puts) != 2 || result.Sessions[0].State != domain.SegmentUsageNotOnServer {
		t.Fatalf("a removed session: %v %+v", err, result)
	}
	// Without the list of sessions there is nothing to pin the counts to.
	f.usage.listErr = segmentUploadStatus(401)
	if _, err := f.service.PushUsage(context.Background(), "/work/app", nil); !errors.Is(err, segmentUploadStatus(401)) {
		t.Fatalf("a list the server refused: %v", err)
	}
	if _, err := (&SegmentUploadService{}).PushUsage(context.Background(), "/work/app", nil); err == nil {
		t.Fatal("an unwired service must fail")
	}
}

func withContent(body domain.AnchoredSessionBody) domain.AnchoredSessionBody {
	body.Content = &domain.AnchoredContent{Events: 4, Parts: []domain.AnchoredContentPart{{Doc: "sha256:doc", Events: 4}}}
	for index := range body.Segments {
		body.Segments[index].FirstEvent, body.Segments[index].Events = 0, 4
	}
	return body
}

// keptReportFake keeps the last report sent, as the copy under .cxt does.
type keptReportFake struct {
	uploadRecordsFake
	report *domain.AnchoredSessionBody
}

func (f *keptReportFake) KeepSessionUpload(_ context.Context, _ string, upload domain.AnchoredSessionUpload, _ []domain.SessionPartDocument, _ domain.SessionUploadLogEntry) error {
	body := upload.Body
	f.report = &body
	return nil
}

func (f *keptReportFake) ReadSessionUpload(context.Context, string, domain.SessionUploadKey, bool) (domain.SessionUploadRecord, error) {
	if f.report == nil {
		return domain.SessionUploadRecord{}, domain.ErrNotFound
	}
	return domain.SessionUploadRecord{Report: f.report}, nil
}
