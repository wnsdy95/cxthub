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

type segmentSummarizerFake struct {
	asked []string
	err   error
	// silent makes every digest say nothing.
	silent bool
}

func (f *segmentSummarizerFake) Summarize(_ context.Context, folder string, provider domain.ProviderKind, session string, conversation domain.CIRDocument, segments []domain.EventSpan) ([]domain.MemoryDigest, error) {
	f.asked = append(f.asked, fmt.Sprintf("%s %s/%s %d events %v", folder, provider, session, len(conversation.Events), segments))
	if f.err != nil {
		return nil, f.err
	}
	digests := make([]domain.MemoryDigest, len(segments))
	for index, span := range segments {
		if !f.silent {
			digests[index] = domain.MemoryDigest{Summary: fmt.Sprintf("%s from %d to %d", session, span.Start, span.End), KeyFacts: []string{"a fact", " "}}
		}
	}
	return digests, nil
}

type segmentSummaryRemoteFake struct {
	stored []string
	// reports is how many reports the server held when each summary came.
	reports []int
	held    func() int
	err     error
}

func (f *segmentSummaryRemoteFake) PutAnchoredSummary(_ context.Context, _ string, provider domain.ProviderKind, session, commit string, body domain.AnchoredSummaryBody) error {
	if f.err != nil {
		return f.err
	}
	f.stored = append(f.stored, fmt.Sprintf("%s/%s@%s: %s %v", provider, session, commit[:7], body.Summary, body.KeyFacts))
	if f.held != nil {
		f.reports = append(f.reports, f.held())
	}
	return nil
}

func TestSegmentUploadWritesASummaryAtEachCommitAfterTheReport(t *testing.T) {
	remote, source, content := &segmentRemoteFake{}, &segmentContentSourceFake{}, &segmentContentRemoteFake{}
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{held: func() int { return len(remote.uploads) }}
	service := segmentUploadFixture(remote).WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: source}).
		WithSummaries(summaries, summarizer)
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	// Only the session that made a commit is written down: the segment that
	// ends at it, from its first event to its last, for the folder the
	// repository is in when the tool recorded none.
	if !reflect.DeepEqual(summarizer.asked, []string{"/work/app claude/with-commit 6 events [{0 6}]"}) {
		t.Fatalf("asked of the summarizer: %v", summarizer.asked)
	}
	if !reflect.DeepEqual(summaries.stored, []string{"claude/with-commit@aaaaaaa: with-commit from 0 to 6 [a fact]"}) || !reflect.DeepEqual(summaries.reports, []int{1}) {
		t.Fatalf("summaries stored: %v after %v reports", summaries.stored, summaries.reports)
	}
	if result.Summaries != 1 || result.Sessions[0].Summaries != 1 || result.Sessions[0].SummaryReason != "" {
		t.Fatalf("result: %+v", result)
	}
	for _, session := range result.Sessions[1:] {
		if session.Summaries != 0 || session.SummaryReason != "" {
			t.Fatalf("a session without a commit: %+v", session)
		}
	}
}

func TestSegmentUploadKeepsAReportWhoseSummaryCannotBeWritten(t *testing.T) {
	for name, broken := range map[string]func(*segmentSummarizerFake, *segmentSummaryRemoteFake){
		"the conversation cannot be written down": func(summarizer *segmentSummarizerFake, _ *segmentSummaryRemoteFake) {
			summarizer.err = errors.New("no distiller")
		},
		"the server refuses the summary": func(_ *segmentSummarizerFake, summaries *segmentSummaryRemoteFake) {
			summaries.err = segmentUploadStatus(422)
		},
	} {
		remote, source, content := &segmentRemoteFake{}, &segmentContentSourceFake{}, &segmentContentRemoteFake{}
		summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{}
		broken(summarizer, summaries)
		service := segmentUploadFixture(remote).WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: source}).
			WithSummaries(summaries, summarizer)
		result, err := service.PushSegments(context.Background(), "/work/app")
		if err != nil || result.Stored != 2 || result.Summaries != 0 || result.Sessions[0].SummaryReason == "" || result.Sessions[0].State != domain.SegmentPushStored {
			t.Fatalf("%s: %+v %v", name, result, err)
		}
	}
	// A conversation that gives nothing to write down stores nothing and is no failure.
	remote, source, content := &segmentRemoteFake{}, &segmentContentSourceFake{}, &segmentContentRemoteFake{}
	summarizer, summaries := &segmentSummarizerFake{silent: true}, &segmentSummaryRemoteFake{}
	service := segmentUploadFixture(remote).WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: source}).
		WithSummaries(summaries, summarizer)
	if result, err := service.PushSegments(context.Background(), "/work/app"); err != nil || len(summaries.stored) != 0 || result.Sessions[0].SummaryReason != "" {
		t.Fatalf("nothing to write down: %+v %v", result, err)
	}
}

func TestCollectorWritesASummaryOnceForEachCommit(t *testing.T) {
	f := newCollectorFixture(t)
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{}
	f.service.WithSummaries(summaries, summarizer)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	sha := strings.Repeat("a", 40)
	first := f.run(t)
	if first.Summaries != 1 || len(summaries.stored) != 1 || !reflect.DeepEqual(f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")].Summarized, []string{sha}) {
		t.Fatalf("first run: %+v stored=%v", first, summaries.stored)
	}
	// Nothing changed: nothing is written down again.
	if second := f.run(t); second.Summaries != 0 || len(summarizer.asked) != 1 || len(summaries.stored) != 1 {
		t.Fatalf("second run: %+v asked=%v", second, summarizer.asked)
	}
	// The session goes on after its commit: its conversation is read again,
	// but the commit already has its summary.
	f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, domain.RecordedItem{ID: "m4", Turn: "t2", AtMs: collectorDay(30), Folder: "/work/app", Branch: "main"})
	if third := f.run(t); third.Stored != 1 || third.Summaries != 0 || len(summarizer.asked) != 1 || len(f.source.read) != 1 {
		t.Fatalf("after the session went on: %+v asked=%v reads=%d", third, summarizer.asked, len(f.source.read))
	}
}

// The Git hook of a commit wakes the collector while the turn still runs, and
// the turn's last answer is yet to come: the summary is written again once
// the commit's segment holds more.
func TestCollectorWritesASummaryAgainWhenItsTurnWentOn(t *testing.T) {
	f := newCollectorFixture(t)
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{}
	f.service.WithSummaries(summaries, summarizer)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	key := domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")
	turn := f.claude.batch.Sessions[0].Items[0].Turn
	f.run(t)
	for index, want := range []string{"claude/with-commit@aaaaaaa: with-commit from 0 to 8 [a fact]", "claude/with-commit@aaaaaaa: with-commit from 0 to 10 [a fact]"} {
		f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, domain.RecordedItem{ID: fmt.Sprintf("m%d", index+4), Turn: turn, AtMs: collectorDay(30), Folder: "/work/app", Branch: "main"})
		if again := f.run(t); again.Summaries != 1 || len(summaries.stored) != index+2 || summaries.stored[index+1] != want {
			t.Fatalf("the turn went on: %+v stored=%v", again, summaries.stored)
		}
		if next := f.run(t); next.Summaries != 0 || len(summaries.stored) != index+2 {
			t.Fatalf("nothing changed: %+v stored=%v", next, summaries.stored)
		}
	}
	// A commit an earlier cxt summarized is left as it is.
	state := f.state.state.Sessions[key]
	state.SummarizedFrom = nil
	f.state.state.Sessions[key] = state
	f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, domain.RecordedItem{ID: "m6", Turn: turn, AtMs: collectorDay(30), Folder: "/work/app", Branch: "main"})
	if later := f.run(t); later.Stored != 1 || later.Summaries != 0 {
		t.Fatalf("summarized by an earlier cxt: %+v stored=%v", later, summaries.stored)
	}
}

func TestCollectorTriesASummaryAgainThatWasNotStored(t *testing.T) {
	f := newCollectorFixture(t)
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{err: segmentUploadStatus(503)}
	f.service.WithSummaries(summaries, summarizer)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	key := domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")
	first := f.run(t)
	if first.Stored != 2 || first.Summaries != 0 || first.Sessions[0].SummaryReason == "" || len(f.state.state.Sessions[key].Summarized) != 0 {
		t.Fatalf("first run: %+v remembered=%+v", first, f.state.state.Sessions[key])
	}
	// The report is on the server and is not sent again; the conversation is
	// read again for the summary that is still owed.
	summaries.err = nil
	second := f.run(t)
	if second.Stored != 0 || second.Summaries != 1 || len(f.remote.uploads) != 0 || len(summaries.stored) != 1 || len(f.state.state.Sessions[key].Summarized) != 1 {
		t.Fatalf("second run: %+v uploads=%d stored=%v", second, len(f.remote.uploads), summaries.stored)
	}
	if third := f.run(t); third.Summaries != 0 || len(summarizer.asked) != 2 || len(f.source.read) != 0 {
		t.Fatalf("third run: %+v asked=%v", third, summarizer.asked)
	}
}

// A server without summaries, or one that refuses this one, would answer the
// same again: the next runs do not read the conversation for it. It is offered
// again when the session goes on.
func TestCollectorDoesNotReadAgainForASummaryTheServerDoesNotTake(t *testing.T) {
	for _, status := range []segmentUploadStatus{404, 405, 413, 422, 501} {
		f := newCollectorFixture(t)
		summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{err: status}
		f.service.WithSummaries(summaries, summarizer)
		f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
		if first := f.run(t); first.Stored != 2 || first.Summaries != 0 || first.Sessions[0].SummaryReason == "" {
			t.Fatalf("%d: first run: %+v", status, first)
		}
		for range 2 {
			if next := f.run(t); len(f.source.read) != 0 || len(f.remote.uploads) != 0 || len(summarizer.asked) != 1 || next.Unchanged != 2 {
				t.Fatalf("%d: the next run read %d conversations, sent %d reports: %+v", status, len(f.source.read), len(f.remote.uploads), next)
			}
		}
		summaries.err = nil
		f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, domain.RecordedItem{ID: "m4", Turn: "t2", AtMs: collectorDay(30), Folder: "/work/app", Branch: "main"})
		if later := f.run(t); later.Summaries != 1 || len(summaries.stored) != 1 {
			t.Fatalf("%d: after the session went on: %+v", status, later)
		}
	}
}

// While a report is refused, the summary of its commit is still owed: it is
// written by the run whose report the server takes, although the session did
// not go on.
func TestCollectorWritesTheSummaryOnceARefusedReportIsTaken(t *testing.T) {
	f := newCollectorFixture(t)
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{}
	f.service.WithSummaries(summaries, summarizer)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.remote.answer = func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		return domain.AnchoredSessionReceipt{}, segmentUploadStatus(422)
	}
	if first := f.run(t); first.Refused != 2 || first.Summaries != 0 || len(summarizer.asked) != 0 {
		t.Fatalf("first run: %+v", first)
	}
	f.remote.answer = nil
	if second := f.run(t); second.Stored != 2 || second.Summaries != 1 || len(summaries.stored) != 1 {
		t.Fatalf("once the report is taken: %+v", second)
	}
	if third := f.run(t); third.Summaries != 0 || len(f.source.read) != 0 {
		t.Fatalf("third run: %+v", third)
	}
}

// Each commit's summary is written from the segment that ends at it, not
// from the conversation up to it: the second commit's segment starts where
// the first one ended.
func TestSegmentUploadWritesEachSummaryFromItsOwnSegment(t *testing.T) {
	first, second := strings.Repeat("a", 40), strings.Repeat("b", 40)
	git := &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main",
		Made: []domain.MadeCommit{{SHA: first, AtSec: 2}, {SHA: second, AtSec: 4}}}},
		Commits: []domain.RecordedCommit{
			{SHA: first, CreatedSec: 2, AuthoredSec: 2, AuthorEmail: "dev@example.test", Subject: "feat: first", OnBranch: true},
			{SHA: second, CreatedSec: 4, AuthoredSec: 4, AuthorEmail: "dev@example.test", Subject: "feat: second", OnBranch: true},
		}}}
	item := func(id, turn string, atMs int64, commands ...domain.RecordedCommand) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: turn, AtMs: atMs, Folder: "/work/app", Branch: "main", Commands: commands}
	}
	commit := func(sha string, endedMs int64) domain.RecordedCommand {
		return domain.RecordedCommand{StartedMs: endedMs - 1000, EndedMs: endedMs, Folder: "/work/app", Tokens: []string{sha[:7]}}
	}
	claude := &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{
		{Provider: domain.ProviderClaude, ID: "two-commits", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{
			item("m1", "t1", 1000), item("m2", "t1", 2500, commit(first, 2500)),
			item("m3", "t2", 3000), item("m4", "t2", 4500, commit(second, 4500)), item("m5", "t2", 5000)}},
	}}}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent([]byte("synthetic repository"))}, nil
	}
	remote, source, content := &segmentRemoteFake{}, &segmentContentSourceFake{}, &segmentContentRemoteFake{}
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{}
	service := NewSegmentUploadService(NewSegmentReportService(git, claude), remote, repo, "laptop").
		WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: source}).
		WithSummaries(summaries, summarizer)
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Summaries != 2 {
		t.Fatalf("result: %+v %v", result, err)
	}
	// Two events for each record: the first segment is m1 and m2, the second
	// m3 to m5.
	if !reflect.DeepEqual(summarizer.asked, []string{"/work/app claude/two-commits 10 events [{0 4} {4 10}]"}) {
		t.Fatalf("asked of the summarizer: %v", summarizer.asked)
	}
	if !reflect.DeepEqual(summaries.stored, []string{"claude/two-commits@aaaaaaa: two-commits from 0 to 4 [a fact]", "claude/two-commits@bbbbbbb: two-commits from 4 to 10 [a fact]"}) {
		t.Fatalf("summaries stored: %v", summaries.stored)
	}
}

// afterTheTurn is a session of a single turn that wrote one file, sent before
// anything was committed. commit adds the commit a person makes by hand of
// that file, a moment after the session's last record: nothing the session
// recorded changes, and the segment that ends at the commit holds the same
// records as the uncommitted turn did.
func afterTheTurn(t *testing.T) (f *collectorFixture, commit func()) {
	t.Helper()
	f = newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	made, commits := f.git.records.Worktrees[0].Made, f.git.records.Commits
	f.git.records.Worktrees[0].Made, f.git.records.Commits = nil, nil
	f.claude.batch.Sessions = f.claude.batch.Sessions[:1]
	items := f.claude.batch.Sessions[0].Items
	for index := range items {
		items[index].Commands = nil
	}
	items[1].SetWrote([]string{"/work/app/README.md"})
	return f, func() {
		at := collectorDay(6) / 1000
		made[0].AtSec, commits[0].CreatedSec, commits[0].AuthoredSec, commits[0].Parents = at, at, at, 1
		f.git.records.Worktrees[0].Made, f.git.records.Commits = made, commits
		f.git.files = map[string][]string{commits[0].SHA: {"README.md"}}
	}
}

func TestCollectorWritesTheSummaryOfACommitMadeAfterTheSessionWasSent(t *testing.T) {
	f, commit := afterTheTurn(t)
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{}
	f.service.WithSummaries(summaries, summarizer)
	if first := f.run(t); first.Stored != 1 || first.Summaries != 0 || len(summarizer.asked) != 0 {
		t.Fatalf("before the commit: %+v", first)
	}
	commit()
	second := f.run(t)
	if len(f.remote.uploads) != 1 || len(f.remote.uploads[0].Body.Segments) != 1 || f.remote.uploads[0].Body.Segments[0].Commits[0].Rule != domain.SegmentLinkHeldWork {
		t.Fatalf("the report with the commit: %+v", f.remote.uploads)
	}
	if second.Stored != 1 || second.Summaries != 1 || !reflect.DeepEqual(summaries.stored, []string{"claude/with-commit@aaaaaaa: with-commit from 0 to 6 [a fact]"}) {
		t.Fatalf("after the commit: %+v stored=%v", second, summaries.stored)
	}
	if third := f.run(t); third.Unchanged != 1 || third.Summaries != 0 || len(f.source.read) != 0 || len(summarizer.asked) != 1 {
		t.Fatalf("third run: %+v asked=%v", third, summarizer.asked)
	}
}

// A summary that an earlier cxt left out is written once the server holds the
// report already: only the conversation is read again.
func TestCollectorWritesASummaryAnEarlierRunLeftOut(t *testing.T) {
	f, commit := afterTheTurn(t)
	commit()
	f.run(t)
	summarizer, summaries := &segmentSummarizerFake{}, &segmentSummaryRemoteFake{}
	f.service.WithSummaries(summaries, summarizer)
	if next := f.run(t); next.Stored != 0 || next.Unchanged != 1 || next.Summaries != 1 || len(f.remote.uploads) != 0 || len(summaries.stored) != 1 {
		t.Fatalf("the summary left out: %+v stored=%v", next, summaries.stored)
	}
}

// A summary the server does not take, and one with nothing to say, are not
// asked for again by every run.
func TestCollectorDoesNotReadAgainForASettledSummaryOfALaterCommit(t *testing.T) {
	for name, summarizer := range map[string]*segmentSummarizerFake{"not taken": {}, "nothing to say": {silent: true}} {
		f, commit := afterTheTurn(t)
		f.service.WithSummaries(&segmentSummaryRemoteFake{err: segmentUploadStatus(422)}, summarizer)
		f.run(t)
		commit()
		if second := f.run(t); second.Stored != 1 || second.Summaries != 0 || len(summarizer.asked) != 1 {
			t.Fatalf("%s: after the commit: %+v asked=%v", name, second, summarizer.asked)
		}
		for range 2 {
			if next := f.run(t); next.Unchanged != 1 || len(f.source.read) != 0 || len(summarizer.asked) != 1 {
				t.Fatalf("%s: a later run read %d conversations: %+v", name, len(f.source.read), next)
			}
		}
	}
}
