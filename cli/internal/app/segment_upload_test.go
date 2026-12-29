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
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

type segmentUploadStatus int

func (s segmentUploadStatus) Error() string   { return fmt.Sprintf("synthetic status %d", int(s)) }
func (s segmentUploadStatus) StatusCode() int { return int(s) }

type segmentRemoteFake struct {
	repo    string
	uploads []domain.AnchoredSessionUpload
	answer  func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error)
}

func (f *segmentRemoteFake) PutAnchoredSession(_ context.Context, repo string, upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
	f.repo = repo
	f.uploads = append(f.uploads, upload)
	if f.answer == nil {
		return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
	}
	return f.answer(upload)
}

func segmentUploadFixture(remote *segmentRemoteFake) *SegmentUploadService {
	sha := strings.Repeat("a", 40)
	git := &segmentGitFake{
		records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main",
			Made: []domain.MadeCommit{{SHA: sha, AtSec: 2}}}},
			Commits: []domain.RecordedCommit{{SHA: sha, CreatedSec: 2, AuthoredSec: 2, AuthorEmail: "dev@example.test", Subject: "feat: synthetic", OnBranch: true}}},
		unread: []domain.UnreadSessionRecord{{Source: "git", Reason: "synthetic"}},
	}
	item := func(id string, atMs int64, commands ...domain.RecordedCommand) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: "t1", AtMs: atMs, Folder: "/work/app", Branch: "main", Commands: commands}
	}
	claude := &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{
		{Provider: domain.ProviderClaude, ID: "with-commit", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{
			item("m1", 1000), item("m2", 2500, domain.RecordedCommand{StartedMs: 1500, EndedMs: 2500, Folder: "/work/app", Tokens: []string{sha[:7]}}), item("m3", 3000)}},
		{Provider: domain.ProviderClaude, ID: "not/a key", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{item("n1", 5000)}},
		{Provider: domain.ProviderClaude, ID: "without-commit", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{item("w1", 6000)}},
	}}}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent([]byte("synthetic repository"))}, nil
	}
	return NewSegmentUploadService(NewSegmentReportService(git, claude), remote, repo, "laptop").WithSubjectMask(noSubjectMask)
}

func sameSubject(subject string) string { return subject }

// noSubjectMask is a repository whose subjects hold no secret.
func noSubjectMask(context.Context, string) (func(string) string, error) { return sameSubject, nil }

func TestSegmentUploadSendsOneReportPerSession(t *testing.T) {
	remote := &segmentRemoteFake{answer: func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		return domain.AnchoredSessionReceipt{Revision: 3, Changed: upload.SessionID == "with-commit"}, nil
	}}
	result, err := segmentUploadFixture(remote).PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if remote.repo != string(domain.HashContent([]byte("synthetic repository"))) || len(remote.uploads) != 2 {
		t.Fatalf("repo=%s uploads=%d", remote.repo, len(remote.uploads))
	}
	first := remote.uploads[0]
	if first.SessionID != "with-commit" || first.Provider != domain.ProviderClaude || first.Body.Machine != "laptop" || first.Body.Records != 3 ||
		len(first.Body.Segments) != 1 || first.Body.Segments[0].Commits[0].Subject != "feat: synthetic" || first.Body.Segments[0].LastOrdinal != 2 {
		t.Fatalf("first upload: %+v", first)
	}
	want := []domain.SegmentPushSession{
		{Provider: domain.ProviderClaude, ID: "with-commit", State: domain.SegmentPushStored, Revision: 3},
		// An identifier the server cannot key by is listed, not sent and not rewritten.
		{Provider: domain.ProviderClaude, ID: "not/a key", State: domain.SegmentPushRefused, Reason: "the tool's session identifier cannot be used as a key on the server"},
		{Provider: domain.ProviderClaude, ID: "without-commit", State: domain.SegmentPushUnchanged, Revision: 3},
	}
	if !reflect.DeepEqual(result.Sessions, want) || result.Stored != 1 || result.Unchanged != 1 || result.Refused != 1 {
		t.Fatalf("result: %+v", result)
	}
	// What the report could not read is carried into the result.
	if len(result.Unread) != 1 || result.Unread[0].Source != "git" {
		t.Fatalf("unread: %+v", result.Unread)
	}
}

// A run a person asked for counts the sessions that hold conversation which
// waits to be committed, of those whose report is on the server, and says
// whether one of them has a commit to write a note at.
func TestSegmentUploadCountsWhatWaitsAfterTheLastCommit(t *testing.T) {
	now := time.Date(2031, 1, 20, 12, 0, 0, 0, time.UTC)
	session := func(id string, age time.Duration, commands int) domain.RecordedSession {
		at := now.Add(-age).UnixMilli()
		item := domain.RecordedItem{ID: id + "-1", Turn: "t1", AtMs: at, Folder: "/work/app", Branch: "main"}
		for range commands {
			item.Commands = append(item.Commands, domain.RecordedCommand{StartedMs: at - 100, EndedMs: at, Folder: "/work/app"})
		}
		return domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{item}}
	}
	sub := session("sub", 2*time.Hour, 1)
	sub.Sub, sub.Parent = true, "waits"
	// The first turn of this one ends in a commit, and a second follows.
	sha, made := strings.Repeat("a", 40), now.Add(-5*24*time.Hour)
	committed := session("committed", 5*24*time.Hour, 1)
	committed.Items[0].Commands[0].Tokens = []string{sha[:7]}
	after := session("committed", 4*24*time.Hour, 1).Items[0]
	after.ID, after.Turn = "committed-2", "t2"
	committed.Items = append(committed.Items, after)
	git := &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main", Made: []domain.MadeCommit{{SHA: sha, AtSec: made.Unix()}}}},
		Commits: []domain.RecordedCommit{{SHA: sha, CreatedSec: made.Unix(), AuthoredSec: made.Unix(), AuthorEmail: "dev@example.test", Subject: "feat: synthetic", OnBranch: true}}}}
	source := &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{
		session("waits", 2*time.Hour, 1), session("unchanged", 3*24*time.Hour, 1), session("refused", 2*time.Hour, 1), session("working", 10*time.Minute, 1),
		session("aside", 20*24*time.Hour, 1), session("small", 2*time.Hour, 0), sub, committed,
	}}}
	remote := &segmentRemoteFake{answer: func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if upload.SessionID == "refused" {
			return domain.AnchoredSessionReceipt{}, segmentUploadStatus(413)
		}
		return domain.AnchoredSessionReceipt{Revision: 1, Changed: upload.SessionID != "unchanged"}, nil
	}}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent([]byte("synthetic repository"))}, nil
	}
	service := NewSegmentUploadService(NewSegmentReportService(git, source), remote, repo, "").WithSubjectMask(noSubjectMask).
		WithCollectorState(&collectorStateFake{}, func() time.Time { return now }, func(context.Context, string) string { return "epoch-1" })
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || len(result.Sessions) != 8 || result.Refused != 1 || result.AfterLastCommit != 3 || !result.CommitToNote {
		t.Fatalf("a run for all: %+v %v", result, err)
	}
	for id, want := range map[string]int{"waits": 1, "working": 0, "committed": 1} {
		result, err := service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: id}})
		if err != nil || result.AfterLastCommit != want || result.CommitToNote != (id == "committed") {
			t.Fatalf("a run for %s: %+v %v", id, result, err)
		}
	}
	// Nobody reads what an automatic run says.
	if result, err := service.CollectSegments(context.Background(), "/work/app"); err != nil || result.AfterLastCommit != 0 {
		t.Fatalf("an automatic run: %+v %v", result, err)
	}
}

func TestSegmentUploadKeepsGoingAfterARefusedReportOnly(t *testing.T) {
	for _, status := range []int{409, 413, 422} {
		remote := &segmentRemoteFake{answer: func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
			if upload.SessionID == "with-commit" {
				return domain.AnchoredSessionReceipt{}, fmt.Errorf("wrapped: %w", segmentUploadStatus(status))
			}
			return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
		}}
		result, err := segmentUploadFixture(remote).PushSegments(context.Background(), "/work/app")
		if err != nil || len(remote.uploads) != 2 || result.Refused != 2 || result.Stored != 1 || !strings.Contains(result.Sessions[0].Reason, fmt.Sprint(status)) {
			t.Fatalf("status %d: %+v %v", status, result, err)
		}
	}
	// Anything else would fail the same way for every session: stop at once.
	for _, failure := range []error{segmentUploadStatus(401), segmentUploadStatus(403), segmentUploadStatus(404), segmentUploadStatus(503), errors.New("connection refused")} {
		remote := &segmentRemoteFake{answer: func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
			return domain.AnchoredSessionReceipt{}, failure
		}}
		result, err := segmentUploadFixture(remote).PushSegments(context.Background(), "/work/app")
		if !errors.Is(err, failure) || len(remote.uploads) != 1 || len(result.Sessions) != 0 || !strings.Contains(err.Error(), "stopped after 0 of 3 session reports") {
			t.Fatalf("%v: uploads=%d result=%+v err=%v", failure, len(remote.uploads), result, err)
		}
	}
}

func TestSegmentUploadStopsBeforeUploadingWhenItCannotRead(t *testing.T) {
	remote := &segmentRemoteFake{}
	failure := errors.New("synthetic failure")
	noRepo := func(context.Context, string) (domain.Repo, error) { return domain.Repo{}, failure }
	if _, err := NewSegmentUploadService(NewSegmentReportService(&segmentGitFake{}), remote, noRepo, "").PushSegments(context.Background(), "/tmp"); !errors.Is(err, failure) {
		t.Fatalf("repository error: %v", err)
	}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent(nil)}, nil
	}
	if _, err := NewSegmentUploadService(NewSegmentReportService(&segmentGitFake{err: domain.ErrNotGitRepo}), remote, repo, "").PushSegments(context.Background(), "/tmp"); !errors.Is(err, domain.ErrNotGitRepo) {
		t.Fatalf("read error: %v", err)
	}
	if _, err := (&SegmentUploadService{}).PushSegments(context.Background(), "/tmp"); err == nil {
		t.Fatal("an unwired service must fail")
	}
	ctx, cancel := context.WithCancel(context.Background())
	service := segmentUploadFixture(remote)
	remote.answer = func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		cancel()
		return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
	}
	if result, err := service.PushSegments(ctx, "/work/app"); !errors.Is(err, context.Canceled) || len(remote.uploads) != 1 || result.Stored != 1 {
		t.Fatalf("cancelled: %+v %v uploads=%d", result, err, len(remote.uploads))
	}
}

type segmentContentSourceFake struct {
	read  []domain.SessionRecordRanges
	roots []string
	// asked and from are what each read was asked for and where it went on from.
	asked   [][]string
	from    []domain.SessionPartResume
	answer  func(domain.SessionRecordRanges, []string, domain.SessionPartResume) (domain.SessionPartsRead, error)
	missing map[string][]string
	// sealedAt is how many records seal a part; zero reads everything as one open part.
	sealedAt int
	// at gives the time of a record, which its events then carry, as the
	// tool's do; nil leaves events without a time.
	at func(id string) (int64, bool)
}

func (f *segmentContentSourceFake) ReadSessionParts(_ context.Context, root string, records domain.SessionRecordRanges, ids []string, from domain.SessionPartResume) (domain.SessionPartsRead, error) {
	f.read = append(f.read, records)
	f.roots = append(f.roots, root)
	f.asked = append(f.asked, append([]string(nil), ids...))
	f.from = append(f.from, from)
	if f.answer != nil {
		return f.answer(records, ids, from)
	}
	if missing := f.missing[records.ID]; len(missing) > 0 {
		return domain.SessionPartsRead{Missing: missing}, nil
	}
	// Two events for every record, so ranges and events never coincide.
	out := domain.SessionPartsRead{}
	envelope := domain.Envelope{CIRVersion: domain.CIRVersionV1, SourceProvider: records.Provider, SessionOriginID: records.ID, Cwd: "/work/app"}
	size, seq := f.sealedAt, from.Events
	if size <= 0 {
		size = len(ids) + 1
	}
	for at := 0; at < len(ids); at += size {
		end := min(at+size, len(ids))
		part := domain.SessionPartRead{Envelope: envelope, Sealed: end-at == size}
		for _, id := range ids[at:end] {
			part.Counts = append(part.Counts, 2)
			ts := ""
			if f.at != nil {
				if ms, ok := f.at(id); ok {
					ts = time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
				}
			}
			for _, half := range []string{"a", "b"} {
				part.Events = append(part.Events, domain.Event{Kind: domain.EventMessage, Ts: ts, Seq: seq, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: id + half}}})
				seq++
			}
		}
		if part.Sealed {
			part.Token = "after " + ids[end-1]
		}
		out.Parts = append(out.Parts, part)
	}
	return out, nil
}

type segmentContentRemoteFake struct {
	docs   []domain.CIRDocument
	answer func(domain.CIRDocument) (domain.DocumentRef, error)
}

func (f *segmentContentRemoteFake) PutSessionContent(_ context.Context, _ string, doc domain.CIRDocument) (domain.DocumentRef, error) {
	f.docs = append(f.docs, doc)
	if f.answer != nil {
		return f.answer(doc)
	}
	// A document that begins a conversation is known by its session; one that
	// follows others also by where it begins and what it says.
	name := doc.Envelope.SessionOriginID
	if len(doc.Events) > 0 && doc.Events[0].Seq > 0 {
		name += fmt.Sprintf(" from %d", doc.Events[0].Seq)
		for _, event := range doc.Events {
			name += " " + event.Blocks[0].Text
		}
	}
	return domain.DocumentRef{Hash: domain.HashContent([]byte(name))}, nil
}

func TestSegmentUploadNamesTheConversationInTheReport(t *testing.T) {
	remote, source, content := &segmentRemoteFake{}, &segmentContentSourceFake{}, &segmentContentRemoteFake{}
	service := segmentUploadFixture(remote).WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: source})
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	// The document goes up before the report that names it.
	if len(content.docs) != 2 || len(remote.uploads) != 2 || len(source.read) != 2 || source.roots[0] != "/work/app" {
		t.Fatalf("documents=%d reports=%d reads=%d roots=%v", len(content.docs), len(remote.uploads), len(source.read), source.roots)
	}
	first := remote.uploads[0].Body
	want := &domain.AnchoredContent{Events: 6, Parts: []domain.AnchoredContentPart{{Doc: domain.HashContent([]byte("with-commit")), Events: 6}}}
	if !reflect.DeepEqual(first.Content, want) || len(content.docs[0].Events) != 6 {
		t.Fatalf("content = %+v, document events = %d", first.Content, len(content.docs[0].Events))
	}
	// with-commit: one segment of three records that keeps its whole turn.
	if segment := first.Segments[0]; segment.FirstEvent != 0 || segment.Events != 6 || first.Uncommitted != nil {
		t.Fatalf("segment = %+v", segment)
	}
	if !reflect.DeepEqual(source.read[0].Ranges, [][]string{{"m1", "m2", "m3"}}) {
		t.Fatalf("records read back: %v", source.read[0].Ranges)
	}
	// without-commit: only an uncommitted part.
	second := remote.uploads[1].Body
	if second.Content == nil || second.Uncommitted.FirstEvent != 0 || second.Uncommitted.Events != 2 {
		t.Fatalf("second report = %+v %+v", second.Content, second.Uncommitted)
	}
	for _, session := range result.Sessions {
		if session.State == domain.SegmentPushStored && session.Content != domain.SegmentContentStored {
			t.Fatalf("session = %+v", session)
		}
	}
	if result.ContentNotUploaded != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestSegmentUploadKeepsAReportWhoseConversationCannotGoUp(t *testing.T) {
	failure := errors.New("synthetic read failure")
	for name, test := range map[string]struct {
		source  *segmentContentSourceFake
		content *segmentContentRemoteFake
		sources bool
		reason  string
	}{
		"no reader for the tool":  {source: &segmentContentSourceFake{}, content: &segmentContentRemoteFake{}, reason: "is not read yet"},
		"records gone since read": {source: &segmentContentSourceFake{missing: map[string][]string{"with-commit": {"m2"}}}, content: &segmentContentRemoteFake{}, sources: true, reason: "1 records changed while they were read"},
		"the source cannot be read": {source: &segmentContentSourceFake{answer: func(domain.SessionRecordRanges, []string, domain.SessionPartResume) (domain.SessionPartsRead, error) {
			return domain.SessionPartsRead{}, failure
		}}, content: &segmentContentRemoteFake{}, sources: true, reason: "synthetic read failure"},
		"the document is refused": {source: &segmentContentSourceFake{}, sources: true, reason: "synthetic status 413", content: &segmentContentRemoteFake{answer: func(domain.CIRDocument) (domain.DocumentRef, error) {
			return domain.DocumentRef{}, segmentUploadStatus(413)
		}}},
		// The reader answers for one record fewer than it was asked for, or for one more.
		"read for fewer records": {sources: true, reason: "other ranges", content: &segmentContentRemoteFake{}, source: &segmentContentSourceFake{answer: func(_ domain.SessionRecordRanges, ids []string, _ domain.SessionPartResume) (domain.SessionPartsRead, error) {
			event := domain.Event{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "one"}}}
			return domain.SessionPartsRead{Parts: []domain.SessionPartRead{{Counts: make([]int, len(ids)-1), Events: []domain.Event{event}, Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV1}}}}, nil
		}}},
		"read for more records": {sources: true, reason: "other ranges", content: &segmentContentRemoteFake{}, source: &segmentContentSourceFake{answer: func(_ domain.SessionRecordRanges, ids []string, _ domain.SessionPartResume) (domain.SessionPartsRead, error) {
			event := domain.Event{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "one"}}}
			return domain.SessionPartsRead{Parts: []domain.SessionPartRead{{Counts: make([]int, len(ids)+1), Events: []domain.Event{event}, Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV1}}}}, nil
		}}},
	} {
		remote := &segmentRemoteFake{}
		sources := map[domain.ProviderKind]outbound.SessionContentSource{}
		if test.sources {
			sources[domain.ProviderClaude] = test.source
		}
		result, err := segmentUploadFixture(remote).WithSessionContent(test.content, sources).PushSegments(context.Background(), "/work/app")
		if err != nil || len(remote.uploads) != 2 || result.Stored != 2 {
			t.Fatalf("%s: uploads=%d result=%+v err=%v", name, len(remote.uploads), result, err)
		}
		first := result.Sessions[0]
		if first.Content != domain.SegmentContentNotUploaded || !strings.Contains(first.ContentReason, test.reason) || result.ContentNotUploaded == 0 {
			t.Fatalf("%s: session=%+v result=%+v", name, first, result)
		}
		// Nothing of a conversation that was read for other records is sent.
		if test.reason == "other ranges" && len(test.content.docs) != 0 {
			t.Fatalf("%s: %d documents were sent", name, len(test.content.docs))
		}
		// The report went up as it would have without content: no range names an event.
		body := remote.uploads[0].Body
		if body.Content != nil || body.Segments[0].FirstEvent != 0 || body.Segments[0].Events != 0 {
			t.Fatalf("%s: report = %+v", name, body)
		}
	}
	// A session whose records hold no conversation has none, and that is not a gap.
	remote := &segmentRemoteFake{}
	// Its records are read, and none of them gives an event.
	empty := &segmentContentSourceFake{answer: func(_ domain.SessionRecordRanges, ids []string, _ domain.SessionPartResume) (domain.SessionPartsRead, error) {
		return domain.SessionPartsRead{Parts: []domain.SessionPartRead{{Counts: make([]int, len(ids))}}}, nil
	}}
	content := &segmentContentRemoteFake{}
	result, err := segmentUploadFixture(remote).WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: empty}).PushSegments(context.Background(), "/work/app")
	if err != nil || len(content.docs) != 0 || result.ContentNotUploaded != 0 || result.Sessions[0].Content != domain.SegmentContentNone {
		t.Fatalf("no conversation: docs=%d result=%+v err=%v", len(content.docs), result, err)
	}
	// What would fail for every session stops the run before any report.
	for _, failure := range []error{segmentUploadStatus(401), segmentUploadStatus(503), errors.New("connection refused")} {
		remote := &segmentRemoteFake{}
		refusing := &segmentContentRemoteFake{answer: func(domain.CIRDocument) (domain.DocumentRef, error) { return domain.DocumentRef{}, failure }}
		_, err := segmentUploadFixture(remote).WithSessionContent(refusing, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: &segmentContentSourceFake{}}).PushSegments(context.Background(), "/work/app")
		if !errors.Is(err, failure) || len(remote.uploads) != 0 || !strings.Contains(err.Error(), "stopped after 0 of 3 session reports") {
			t.Fatalf("%v: uploads=%d err=%v", failure, len(remote.uploads), err)
		}
	}
}

type branchLedgerRemoteFake struct {
	repo    string
	reports [][]domain.BranchRegistration
	err     error
}

func (f *branchLedgerRemoteFake) RegisterBranchIDs(_ context.Context, repo string, branches []domain.BranchRegistration) ([]domain.BranchRegistrationResult, error) {
	f.repo = repo
	f.reports = append(f.reports, branches)
	if f.err != nil {
		return nil, f.err
	}
	results := make([]domain.BranchRegistrationResult, 0, len(branches))
	for _, branch := range branches {
		results = append(results, domain.BranchRegistrationResult{Name: branch.Name, LocalID: branch.LocalID, LedgerID: branch.LocalID, Outcome: "opened"})
	}
	return results, nil
}

func TestSegmentUploadAssignsAndRegistersBranchIDsFirst(t *testing.T) {
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	newID := func() (string, error) { return b, nil }
	store := &branchIDStoreFake{branches: []domain.LocalBranch{
		{Name: "main", ID: a, IssuedFor: "main", Remote: "main"},
		{Name: "topic", Remote: "topic"},
		{Name: "never-pushed", ID: strings.Repeat("c", 32), IssuedFor: "never-pushed"},
	}}
	ledger, remote := &branchLedgerRemoteFake{}, &segmentRemoteFake{}
	remote.answer = func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if len(ledger.reports) != 1 {
			t.Fatal("a session report went up before the branch IDs")
		}
		return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
	}
	result, err := segmentUploadFixture(remote).WithBranchIDs(store, ledger, newID).PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	want := &domain.SegmentPushBranches{WithID: 3, Assigned: 1, OnOrigin: 2, Registered: 2}
	if result.Branches == nil || *result.Branches != *want {
		t.Fatalf("branches = %+v", result.Branches)
	}
	// Only branches Git shows on origin are reported; one never pushed stays here.
	if !reflect.DeepEqual(ledger.reports[0], []domain.BranchRegistration{{Name: "main", LocalID: a}, {Name: "topic", LocalID: b}}) || ledger.repo != remote.repo {
		t.Fatalf("report = %+v", ledger.reports)
	}
	if result.Stored != 2 {
		t.Fatalf("sessions after the branch IDs: %+v", result)
	}
}

func TestSegmentUploadReportsTheWorktreeListByName(t *testing.T) {
	remote, list := &segmentRemoteFake{}, &worktreeListRemoteFake{}
	service := segmentUploadFixture(remote).WithWorktreeList(list)
	for run := 1; run <= 2; run++ {
		result, err := service.PushSegments(context.Background(), "/work/app")
		if err != nil || result.Worktrees == nil || *result.Worktrees != (domain.SegmentPushWorktrees{Listed: 1, Reported: true}) {
			t.Fatalf("run %d: %+v %v", run, result.Worktrees, err)
		}
	}
	// An explicit run keeps no memory: it sends the list each time.
	if len(list.reports) != 2 || list.machine != "laptop" || len(list.reports[0]) != 1 || list.reports[0][0] != (domain.WorktreeRegistration{Name: "app", Branch: "main"}) {
		t.Fatalf("reports: %+v", list)
	}
	// A refused list is said and does not stop the sessions.
	list.err = segmentUploadStatus(403)
	uploads := len(remote.uploads)
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Worktrees.Reported || result.Worktrees.NotReported == "" || len(remote.uploads) <= uploads {
		t.Fatalf("a refused list: %+v %v uploads=%d", result.Worktrees, err, len(remote.uploads)-uploads)
	}
	// Without the list configured the result says nothing about it.
	if result, err := segmentUploadFixture(&segmentRemoteFake{}).PushSegments(context.Background(), "/work/app"); err != nil || result.Worktrees != nil {
		t.Fatalf("no list configured: %+v %v", result.Worktrees, err)
	}
}

func TestSegmentUploadGoesOnWhenBranchIDsCannotBeHandled(t *testing.T) {
	a := strings.Repeat("a", 32)
	newID := func() (string, error) { return strings.Repeat("b", 32), nil }
	failure := errors.New("synthetic failure")
	// Git refuses the write: what it already holds is still registered.
	store := &branchIDStoreFake{branches: []domain.LocalBranch{{Name: "main", ID: a, IssuedFor: "main", Remote: "main"}, {Name: "topic", Remote: "topic"}}, storeErr: failure}
	ledger, remote := &branchLedgerRemoteFake{}, &segmentRemoteFake{}
	result, err := segmentUploadFixture(remote).WithBranchIDs(store, ledger, newID).PushSegments(context.Background(), "/work/app")
	if err != nil || result.Stored != 2 || result.Branches.NotAssigned == "" || result.Branches.WithID != 1 || result.Branches.Registered != 1 ||
		!reflect.DeepEqual(ledger.reports, [][]domain.BranchRegistration{{{Name: "main", LocalID: a}}}) {
		t.Fatalf("a refused write: %+v %+v %v", result.Branches, ledger.reports, err)
	}
	// The server does not take the report (an older server, or no access):
	// the sessions are still tried, and the reason is kept.
	store = &branchIDStoreFake{branches: []domain.LocalBranch{{Name: "main", ID: a, IssuedFor: "main", Remote: "main"}}}
	ledger, remote = &branchLedgerRemoteFake{err: segmentUploadStatus(404)}, &segmentRemoteFake{}
	result, err = segmentUploadFixture(remote).WithBranchIDs(store, ledger, newID).PushSegments(context.Background(), "/work/app")
	if err != nil || result.Stored != 2 || result.Branches.Registered != 0 || !strings.Contains(result.Branches.NotRegistered, "404") || result.Branches.OnOrigin != 1 {
		t.Fatalf("a refused report: %+v %v", result.Branches, err)
	}
	// Nothing on origin: nothing is sent.
	store = &branchIDStoreFake{branches: []domain.LocalBranch{{Name: "main", ID: a, IssuedFor: "main"}}}
	ledger = &branchLedgerRemoteFake{}
	result, err = segmentUploadFixture(&segmentRemoteFake{}).WithBranchIDs(store, ledger, newID).PushSegments(context.Background(), "/work/app")
	if err != nil || len(ledger.reports) != 0 || result.Branches.OnOrigin != 0 || result.Branches.WithID != 1 {
		t.Fatalf("nothing on origin: %+v %v", result.Branches, err)
	}
	// The branches cannot even be read.
	store = &branchIDStoreFake{readErr: failure}
	result, err = segmentUploadFixture(&segmentRemoteFake{}).WithBranchIDs(store, &branchLedgerRemoteFake{}, newID).PushSegments(context.Background(), "/work/app")
	if err != nil || result.Branches.NotAssigned == "" || result.Branches.NotRegistered == "" || result.Stored != 2 {
		t.Fatalf("unreadable branches: %+v %v", result.Branches, err)
	}
	// A run without the branch step says nothing about branches.
	if result, err := segmentUploadFixture(&segmentRemoteFake{}).PushSegments(context.Background(), "/work/app"); err != nil || result.Branches != nil {
		t.Fatalf("no branch step: %+v %v", result.Branches, err)
	}
}
