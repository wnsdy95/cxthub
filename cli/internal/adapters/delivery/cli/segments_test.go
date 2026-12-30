package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

type segmentReporterFunc func(context.Context, string) (domain.SegmentReport, error)

func (f segmentReporterFunc) SegmentReport(ctx context.Context, cwd string) (domain.SegmentReport, error) {
	return f(ctx, cwd)
}

// syntheticSegmentReport is built by the real rules from synthetic records, so
// the printed text is checked against a report the command can really produce.
func syntheticSegmentReport() domain.SegmentReport {
	const day = int64(1_800_000_000_000)
	sha := strings.Repeat("a", 40)
	worktree := domain.RecordedWorktree{Root: "/work/app", Main: true, Current: "main", Made: []domain.MadeCommit{{AtSec: day/1000 + 500, SHA: strings.Repeat("b", 40)}}}
	return domain.BuildSegmentReport(domain.SegmentInputs{
		Git: domain.GitRecords{Root: "/work/app", Origin: "example.test/team/app", Worktrees: []domain.RecordedWorktree{worktree},
			Commits: []domain.RecordedCommit{{SHA: sha, CreatedSec: day/1000 + 20, OnBranch: true}}},
		Sessions: []domain.RecordedSession{
			{Provider: domain.ProviderClaude, ID: "parent-session", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{
				{ID: "m1", Turn: "t1", AtMs: day + 10_000, Folder: "/work/app", Branch: "main"},
				{ID: "m2", Turn: "t1", AtMs: day + 21_000, Folder: "/work/app", Branch: "main", Commands: []domain.RecordedCommand{
					{StartedMs: day + 19_000, EndedMs: day + 21_000, Folder: "/work/app", Tokens: []string{"aaaaaaa"}},
				}},
				{ID: "m3", Turn: "t2", AtMs: day + 30_000, Folder: "/work/app", Detached: true},
			}},
			{Provider: domain.ProviderClaude, ID: "sub-session", Sub: true, Parent: "parent-session", SpawnItem: "m1", Scope: domain.SessionScopeFolder, FileCopies: 1,
				Items: []domain.RecordedItem{{ID: "s1", AtMs: day + 15_000}}},
			{Provider: domain.ProviderCodex, ID: "lead-thread", Scope: domain.SessionScopeOriginURL},
		},
		Calls:  []domain.RecordedAgentCall{{Provider: domain.ProviderCodex, Tool: "sendInput", From: "lead-thread", To: []string{"worker-thread"}, Status: "completed", AtMs: day + 40_000, Item: "t1/i1"}},
		Unread: []domain.UnreadSessionRecord{{Provider: domain.ProviderCodex, Source: "/home/dev/.codex/state_9.sqlite", Reason: "thread database could not be read: synthetic"}},
	})
}

func TestRunSegmentsPrintsEveryLinkWithItsRule(t *testing.T) {
	report := syntheticSegmentReport()
	reporter := segmentReporterFunc(func(_ context.Context, cwd string) (domain.SegmentReport, error) {
		if cwd != "/work/app/pkg" {
			t.Fatalf("cwd = %q", cwd)
		}
		return report, nil
	})
	var text bytes.Buffer
	if err := RunSegments(context.Background(), reporter, "/work/app/pkg", false, &text); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Session segments for /work/app (origin example.test/team/app) · worktrees: 1",
		"Nothing was written or uploaded.",
		"sessions          3 (claude 1, claude sub 1, codex 1, codex sub 0)",
		"linked commits    1 (1 by printed-number, 0 by same-folder-and-time, 0 by holds-written-files) · 1 with one session, 0 with more",
		"HEAD-log commits  1 made in a worktree, 1 of them without a session",
		"Unread session records (1)",
		"[codex] /home/dev/.codex/state_9.sqlite: thread database could not be read: synthetic",
		"claude parent-session  3 records, 1 commands",
		"in this repository by working-folder",
		"segment 1  m1 .. m2  2 records, 1 commands  to the end of its turn",
		"commit " + strings.Repeat("a", 40) + "  linked by printed-number",
		"uncommitted  m3 .. m3  1 records, 0 commands",
		"place /work/app @ (no branch)  read from recorded-by-tool",
		"claude sub sub-session  spawned by parent-session",
		"1 identical copies of this session's file were read once",
		"place unknown: no record names a folder of this repository",
		"codex lead-thread  0 records, 0 commands  in this repository by origin-url",
		strings.Repeat("a", 40) + "  2027-01-15T08:00:20.000Z  local: on-a-branch",
		"session claude parent-session  linked by printed-number",
		strings.Repeat("b", 40) + "  2027-01-15T08:08:20.000Z  local: object-not-in-git",
		"made in /work/app",
		"no session",
		"claude parent-session -> sub-session  at m1 in the parent's segment 1, found by tool-call",
		"codex sendInput  lead-thread -> worker-thread  completed  2027-01-15T08:00:40.000Z",
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("text output lacks %q", want)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", text.String())
	}

	var encoded bytes.Buffer
	if err := RunSegments(context.Background(), reporter, "/work/app/pkg", true, &encoded); err != nil {
		t.Fatal(err)
	}
	if strings.Count(encoded.String(), "\n") != 1 {
		t.Fatalf("JSON output is one line: %q", encoded.String())
	}
	var decoded domain.SegmentReport
	if err := json.Unmarshal(encoded.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, report) {
		t.Fatalf("JSON does not round-trip:\n got %+v\nwant %+v", decoded, report)
	}
	for _, key := range []string{`"version":1`, `"unread":[`, `"sessions":[`, `"commits":[`, `"spawns":[`, `"agent_calls":[`, `"rule":"printed-number"`, `"scope":"origin-url"`} {
		if !strings.Contains(encoded.String(), key) {
			t.Errorf("JSON output lacks %s", key)
		}
	}
}

func TestRunSegmentsReturnsReaderErrors(t *testing.T) {
	failure := errors.New("synthetic failure")
	reporter := segmentReporterFunc(func(context.Context, string) (domain.SegmentReport, error) { return domain.SegmentReport{}, failure })
	var out bytes.Buffer
	if err := RunSegments(context.Background(), reporter, "/work/app", false, &out); !errors.Is(err, failure) || out.Len() != 0 {
		t.Fatalf("err = %v, output = %q", err, out.String())
	}
	if err := RunSegments(context.Background(), nil, "/work/app", false, &out); err == nil {
		t.Fatal("a missing reader must be an error")
	}
}

func TestSegmentsCommandContract(t *testing.T) {
	// Uploading one session, removing one and allowing one again name it by
	// its tool and its identifier, and none of them is read-only.
	for _, args := range [][]string{{"cxt", "segments", "push", "claude", "session-1"}, {"cxt", "segments", "remove", "claude", "session-1", "--yes"},
		{"cxt", "segments", "remove", "codex", "thread-1"}, {"cxt", "segments", "allow", "codex", "thread-1", "--json"}} {
		if _, _, err := parseCommand(args[1], args[2:]); err != nil {
			t.Fatalf("%v was rejected: %v", args, err)
		}
	}
	for _, args := range [][]string{{"cxt", "segments", "remove"}, {"cxt", "segments", "remove", "claude"}, {"cxt", "segments", "remove", "other", "session-1", "--yes"},
		{"cxt", "segments", "allow", "claude", "../escape"}, {"cxt", "segments", "allow", "claude", "session-1", "--yes"}, {"cxt", "segments", "push", "claude"},
		{"cxt", "segments", "push", "--yes"}, {"cxt", "segments", "--yes"}, {"cxt", "segments", "log", "--yes"}} {
		if err := Run(nil, args); err == nil {
			t.Fatalf("%v must be rejected before dispatch", args)
		}
	}
	for _, args := range [][]string{{"cxt", "segments", "doctor"}, {"cxt", "segments", "doctor", "--json"}} {
		if _, _, err := parseCommand(args[1], args[2:]); err != nil {
			t.Fatalf("%v was rejected: %v", args, err)
		}
	}
	for _, args := range [][]string{{"cxt", "segments", "refresh"}, {"cxt", "segments", "archive", "claude", "session-1"}, {"cxt", "segments", "unarchive", "codex", "thread-1"},
		{"cxt", "segments", "resend", "claude", "session-1", "--json"}} {
		if _, _, err := parseCommand(args[1], args[2:]); err != nil {
			t.Fatalf("%v was rejected: %v", args, err)
		}
	}
	for _, args := range [][]string{{"cxt", "segments", "doctor", "claude", "session-1"}, {"cxt", "segments", "doctor", "--yes"}, {"cxt", "segments", "refresh", "now"},
		{"cxt", "segments", "refresh", "--json"}, {"cxt", "segments", "archive"}, {"cxt", "segments", "archive", "claude", "session-1", "--json"},
		{"cxt", "segments", "unarchive", "other", "session-1"}, {"cxt", "segments", "resend"}, {"cxt", "segments", "resend", "claude", "../escape"}} {
		if err := Run(nil, args); err == nil {
			t.Fatalf("%v must be rejected before dispatch", args)
		}
	}
	// A fork makes a Git branch at a commit, or continues a session named by
	// its tool and identifier; it is never read-only.
	for _, args := range [][]string{{"cxt", "segments", "fork", "--at", "abc1234", "--branch", "topic/again"}, {"cxt", "segments", "fork", "claude", "session-1"},
		{"cxt", "segments", "fork", "claude", "session-1", "--at=abc1234", "--to", "codex", "--branch", "topic/again", "--json"}} {
		if _, _, err := parseCommand(args[1], args[2:]); err != nil {
			t.Fatalf("%v was rejected: %v", args, err)
		}
	}
	for _, args := range [][]string{{"cxt", "segments", "fork"}, {"cxt", "segments", "fork", "--at", "abc1234"}, {"cxt", "segments", "fork", "--branch", "topic/again"},
		{"cxt", "segments", "fork", "--at", "abc1234", "--branch", "topic/again", "--to", "codex"}, {"cxt", "segments", "fork", "claude"},
		{"cxt", "segments", "fork", "claude", "session-1", "--to", "other"}, {"cxt", "segments", "fork", "claude", "session-1", "--branch", "topic/again"},
		{"cxt", "segments", "fork", "other", "session-1"}, {"cxt", "segments", "push", "--at", "abc1234"}, {"cxt", "segments", "--branch", "topic/again"},
		{"cxt", "segments", "doctor", "--to", "codex"}} {
		if err := Run(nil, args); err == nil {
			t.Fatalf("%v must be rejected before dispatch", args)
		}
	}
	// What .cxt keeps is shown for every session or for one.
	for _, args := range [][]string{{"cxt", "segments", "log"}, {"cxt", "segments", "log", "codex", "thread-1", "--json"}} {
		if _, _, err := parseCommand(args[1], args[2:]); err != nil {
			t.Fatalf("%v was rejected: %v", args, err)
		}
	}
	for _, args := range [][]string{{"cxt", "segments", "extra"}, {"cxt", "segments", "--all"}, {"cxt", "segments", "--json", "--json"},
		{"cxt", "segments", "push", "extra"}, {"cxt", "segments", "pull"}, {"cxt", "segments", "push", "--force"},
		{"cxt", "segments", "log", "claude"}, {"cxt", "segments", "log", "other", "session-1"}, {"cxt", "segments", "log", "claude", "../escape"},
		{"cxt", "segments", "log", "claude", "session-1", "extra"}} {
		if err := Run(nil, args); err == nil {
			t.Fatalf("%v must be rejected before dispatch", args)
		}
	}
	// Without a wired reader the command fails; it never falls through to a
	// command that could write.
	if err := Run(&Container{}, []string{"cxt", "segments"}); err == nil || !strings.Contains(err.Error(), "session record reader unavailable") {
		t.Fatalf("unwired command: %v", err)
	}
	// A wired reader alone never uploads.
	reader := segmentReporterFunc(func(context.Context, string) (domain.SegmentReport, error) {
		t.Fatal("push must not fall back to the read-only report")
		return domain.SegmentReport{}, nil
	})
	if err := Run(&Container{Segments: reader}, []string{"cxt", "segments", "push"}); err == nil || !strings.Contains(err.Error(), "session report upload unavailable") {
		t.Fatalf("unwired upload: %v", err)
	}
}

type segmentUploaderFunc func(context.Context, string) (domain.SegmentPushResult, error)

func (f segmentUploaderFunc) PushSegments(ctx context.Context, cwd string) (domain.SegmentPushResult, error) {
	return f(ctx, cwd)
}

func (f segmentUploaderFunc) ResendSession(ctx context.Context, cwd string, _ domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	return f(ctx, cwd)
}

// PushUsage is not what these tests ask for.
func (f segmentUploaderFunc) PushUsage(context.Context, string, []domain.SessionUploadKey) (domain.SegmentUsageResult, error) {
	return domain.SegmentUsageResult{}, errors.New("only the token counts were asked for")
}

// PushSegmentsOf answers what the function answers, with the sessions asked
// for named as not found, so that a test sees which were asked for.
func (f segmentUploaderFunc) PushSegmentsOf(ctx context.Context, cwd string, keys []domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	result, err := f(ctx, cwd)
	result.NotFound = keys
	return result, err
}

// PushSessionDroppingMissing answers what the function answers.
func (f segmentUploaderFunc) PushSessionDroppingMissing(ctx context.Context, cwd string, _ domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	return f(ctx, cwd)
}

// ResendSessionDroppingMissing answers what the function answers.
func (f segmentUploaderFunc) ResendSessionDroppingMissing(ctx context.Context, cwd string, _ domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	return f(ctx, cwd)
}

// A session whose conversation could not be uploaded, and whose earlier
// report and conversation the server kept, is listed as kept with the reason,
// not as refused or as stored without its conversation, and is no failure.
func TestRunSegmentsPushListsSessionsTheServerKeptAsTheyWere(t *testing.T) {
	result := domain.SegmentPushResult{Version: 1, Stored: 1, Kept: 1, ContentNotUploaded: 1,
		Sessions: []domain.SegmentPushSession{
			{Provider: domain.ProviderClaude, ID: "stored", State: domain.SegmentPushStored, Revision: 1, Content: domain.SegmentContentNotUploaded, ContentReason: "synthetic gap"},
			{Provider: domain.ProviderClaude, ID: "kept", State: domain.SegmentPushKept, Reason: "synthetic kept", Content: domain.SegmentContentNotUploaded, ContentReason: "1 records changed while they were read; the next run uploads the conversation"},
		},
	}
	uploader := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return result, nil })
	var out bytes.Buffer
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil {
		t.Fatalf("a kept session failed the command: %v\n%s", err, out.String())
	}
	for _, want := range []string{
		"Session reports: 1 stored, 0 unchanged, 0 refused, 1 kept as they were (2 sessions)",
		"Conversation: uploaded for 0 sessions, not uploaded for 1",
		"Kept as they were (1) — the server keeps the earlier report and conversation of these sessions, because this run could not upload the conversation; the next run tries again",
		"  claude kept: 1 records changed while they were read; the next run uploads the conversation",
		"Without conversation (1) — these reports are on the server, their conversation is not",
		"  claude stored: synthetic gap",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Refused") || strings.Count(out.String(), "claude kept:") != 1 {
		t.Fatalf("a kept session is listed as refused or twice:\n%s", out.String())
	}
}

// A person is told how many sessions hold conversation that is not committed and
// that only they can read, and nothing when there is none. A note is named as
// another way only where one of them has a commit to write it at.
func TestRunSegmentsPushSaysWhatOnlyThePersonCanRead(t *testing.T) {
	type waiting struct {
		sessions int
		commit   bool
	}
	for given, want := range map[waiting]string{
		{0, false}: "",
		{1, false}: "\n1 session has conversation that is not committed yet and only you can read: it opens once it is committed and pushed.\n",
		{2, true}:  "\n2 sessions have conversation that is not committed yet and only you can read: it opens once it is committed and pushed. Or write a note at a session's last commit, on the web.\n",
	} {
		count := given.sessions
		result := domain.SegmentPushResult{Version: 1, Stored: 2, AfterLastCommit: count, CommitToNote: given.commit, Sessions: []domain.SegmentPushSession{
			{Provider: domain.ProviderClaude, ID: "one", State: domain.SegmentPushStored, Revision: 1}, {Provider: domain.ProviderClaude, ID: "two", State: domain.SegmentPushStored, Revision: 1}}}
		uploader := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return result, nil })
		var out bytes.Buffer
		if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil {
			t.Fatal(err)
		}
		if said := strings.Contains(out.String(), "only you can read"); said != (count > 0) || !strings.Contains(out.String(), want) {
			t.Fatalf("%d sessions:\n%s", count, out.String())
		}
		out.Reset()
		if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, true, &out); err != nil {
			t.Fatal(err)
		}
		if named := strings.Contains(out.String(), fmt.Sprintf(`"after_last_commit":%d`, count)); named != (count > 0) {
			t.Fatalf("%d sessions as JSON: %s", count, out.String())
		}
	}
}

// Who shows teammates what is not pushed yet is told so, and nobody else.
func TestRunSegmentsPushSaysThatTeammatesReadAlong(t *testing.T) {
	for _, shown := range []bool{true, false} {
		result := domain.SegmentPushResult{Version: 1, Stored: 1, RestShown: shown, Sessions: []domain.SegmentPushSession{{Provider: domain.ProviderClaude, ID: "one", State: domain.SegmentPushStored, Revision: 1}}}
		uploader := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return result, nil })
		var out bytes.Buffer
		if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil {
			t.Fatal(err)
		}
		if said := strings.Contains(out.String(), "\nYou show teammates here what is not pushed yet: "); said != shown {
			t.Fatalf("shown %v:\n%s", shown, out.String())
		}
	}
}

func TestRunSegmentsPushListsWhatIsNotOnTheServer(t *testing.T) {
	result := domain.SegmentPushResult{Version: 1, Stored: 1, Unchanged: 1, Refused: 1, ContentNotUploaded: 1, AgentCallsWithoutSender: 2,
		Sessions: []domain.SegmentPushSession{
			{Provider: domain.ProviderClaude, ID: "stored", State: domain.SegmentPushStored, Revision: 1, Content: domain.SegmentContentStored},
			{Provider: domain.ProviderCodex, ID: "same", State: domain.SegmentPushUnchanged, Revision: 4, Content: domain.SegmentContentNotUploaded, ContentReason: "synthetic content gap"},
			{Provider: domain.ProviderCodex, ID: "taken", State: domain.SegmentPushRefused, Reason: "synthetic refusal"},
		},
		Unread: []domain.UnreadSessionRecord{{Provider: domain.ProviderCodex, Source: "state_5.sqlite", Reason: "synthetic layout"}},
	}
	var cwd string
	uploader := segmentUploaderFunc(func(_ context.Context, dir string) (domain.SegmentPushResult, error) {
		cwd = dir
		return result, nil
	})
	var out bytes.Buffer
	err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out)
	// The other reports were stored, and the command still fails so the gap is noticed.
	if err == nil || !strings.Contains(err.Error(), "1 of 3 session reports were refused") || cwd != "/work/app" {
		t.Fatalf("err=%v cwd=%q", err, cwd)
	}
	for _, want := range []string{
		"Session reports: 1 stored, 1 unchanged, 1 refused (3 sessions)",
		"Conversation: uploaded for 1 sessions, not uploaded for 1",
		"Without conversation (1) — these reports are on the server, their conversation is not",
		"  codex same: synthetic content gap",
		"On the server a report is read by you alone until what it explains is pushed; a pushed part is read by whoever may view the repository.",
		"Nothing was written on this computer.",
		"Refused (1) — these sessions are not on the server",
		"  codex taken: synthetic refusal",
		"Unread session records (1) — these exist but were not read, so no report covers them",
		"  [codex] state_5.sqlite: synthetic layout",
		"2 agent calls were recorded by a session outside this repository and were not uploaded",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "stored:") || strings.Contains(out.String(), "claude stored") {
		t.Fatalf("a stored session is listed as a gap:\n%s", out.String())
	}

	out.Reset()
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, true, &out); err == nil {
		t.Fatal("a refused report must fail the JSON form too")
	}
	var decoded domain.SegmentPushResult
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || !reflect.DeepEqual(decoded, result) {
		t.Fatalf("json: %v\n%s", err, out.String())
	}

	// A report without its conversation is listed, and is not a failure.
	result.Refused, result.Sessions = 0, result.Sessions[:2]
	out.Reset()
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil || strings.Contains(out.String(), "Refused") || !strings.Contains(out.String(), "Without conversation (1)") {
		t.Fatalf("nothing refused: %v\n%s", err, out.String())
	}
	// A run that handles branch IDs says what it wrote here and what it could not do.
	withBranches := result
	withBranches.Branches = &domain.SegmentPushBranches{WithID: 4, Assigned: 1, OnOrigin: 3, Registered: 0, NotRegistered: "synthetic refusal"}
	out.Reset()
	branchRun := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return withBranches, nil })
	if err := RunSegmentsPush(context.Background(), branchRun, "/work/app", nil, false, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Branch IDs: 4 branches have one (1 new) · 0 of 3 on origin registered",
		"  IDs were not registered in this run: synthetic refusal",
		"On this computer only branch IDs in Git's branch configuration were written.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Nothing was written on this computer") || strings.Contains(out.String(), "not assigned") {
		t.Fatalf("branch run output:\n%s", out.String())
	}
	// A run that uploads no conversation at all says nothing about it.
	plain := domain.SegmentPushResult{Version: 1, Stored: 1, Sessions: []domain.SegmentPushSession{{Provider: domain.ProviderClaude, ID: "stored", State: domain.SegmentPushStored, Revision: 1}}}
	out.Reset()
	quiet := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return plain, nil })
	if err := RunSegmentsPush(context.Background(), quiet, "/work/app", nil, false, &out); err != nil || strings.Contains(out.String(), "Conversation") {
		t.Fatalf("no conversation: %v\n%s", err, out.String())
	}
	// A run that keeps copies says where, and says when one was not written.
	plain.LocalRecords = &domain.SegmentPushLocalRecords{Kept: 1, NotKept: "synthetic disk failure"}
	out.Reset()
	if err := RunSegmentsPush(context.Background(), quiet, "/work/app", nil, false, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Copies: what was sent for 1 sessions is kept under .cxt/sessions, each with a log of its uploads",
		"  a copy was not written in this run: synthetic disk failure",
		"On this computer only the copies in .cxt/sessions were written.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	failure := errors.New("synthetic failure")
	failing := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) {
		return domain.SegmentPushResult{}, failure
	})
	if err := RunSegmentsPush(context.Background(), failing, "/work/app", nil, false, &out); !errors.Is(err, failure) {
		t.Fatalf("upload error: %v", err)
	}
	if err := RunSegmentsPush(context.Background(), nil, "/work/app", nil, false, &out); err == nil {
		t.Fatal("a missing uploader must be an error")
	}
}

type segmentCareFake struct {
	asked    *domain.SessionUploadKey
	listings []domain.SessionUploadListing
	removed  domain.SegmentRemoveResult
	allowed  domain.SegmentAllowResult
	err      error
	// diagnosis is what Diagnose answers; refreshed counts RefreshRemote;
	// archived is what SetArchived was asked.
	diagnosis domain.SegmentDiagnosis
	refreshed int
	archived  *bool
}

func (f *segmentCareFake) RemoveSession(_ context.Context, _ string, key domain.SessionUploadKey) (domain.SegmentRemoveResult, error) {
	f.asked = &key
	return f.removed, f.err
}

func (f *segmentCareFake) AllowSession(_ context.Context, _ string, key domain.SessionUploadKey) (domain.SegmentAllowResult, error) {
	f.asked = &key
	return f.allowed, f.err
}

func (f *segmentCareFake) Diagnose(context.Context, string) (domain.SegmentDiagnosis, error) {
	return f.diagnosis, f.err
}

func (f *segmentCareFake) RefreshRemote(context.Context, string) error {
	f.refreshed++
	return f.err
}

func (f *segmentCareFake) SetArchived(_ context.Context, _ string, key domain.SessionUploadKey, archived bool) error {
	f.asked, f.archived = &key, &archived
	return f.err
}

func (f *segmentCareFake) UploadLog(_ context.Context, _ string, key *domain.SessionUploadKey) ([]domain.SessionUploadListing, error) {
	f.asked = key
	return f.listings, f.err
}

func TestSegmentsLogSaysWhatIsKeptAndWhatHappened(t *testing.T) {
	doc := domain.ContentHash("sha256:" + strings.Repeat("a", 64))
	care := &segmentCareFake{listings: []domain.SessionUploadListing{
		{Provider: domain.ProviderClaude, SessionID: "session-1", ReportKept: true, ConversationKept: true, Segments: 2, Records: 9, Doc: doc, Parts: 3, Events: 14, Lines: 3,
			Log: []domain.SessionUploadLogEntry{{At: "2031-01-02T03:04:05Z", Automatic: true, Report: domain.SegmentPushStored, Revision: 4, Content: domain.SegmentContentStored, Events: 14, Summaries: 1}}},
		{Provider: domain.ProviderCodex, SessionID: "thread-1", Lines: 2,
			Log: []domain.SessionUploadLogEntry{{At: "2031-01-02T03:05:05Z", Report: domain.SegmentPushRefused, Reason: "synthetic refusal"}}},
	}}
	var out strings.Builder
	if err := RunSegmentsLog(context.Background(), care, "/work/app", nil, false, &out); err != nil || care.asked != nil {
		t.Fatalf("%v asked=%+v", err, care.asked)
	}
	for _, want := range []string{
		"Upload records kept under .cxt/sessions (2 sessions)",
		"claude session-1",
		"  report copy        2 segments, 9 records",
		"  conversation copy  kept; the report names 14 events in 3 documents, the last " + string(doc),
		"  last of 3 log lines:",
		"  2031-01-02T03:04:05Z  automatic  report stored (revision 4) · conversation of 14 events · 1 summaries stored",
		"codex thread-1",
		"  report copy        none",
		"  conversation copy  none",
		"  2031-01-02T03:05:05Z  requested  report refused: synthetic refusal",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	// One session is asked for by its tool and identifier; other things done
	// to it have their own lines.
	care.listings = []domain.SessionUploadListing{{Provider: domain.ProviderClaude, SessionID: "session-1", Lines: 2, Log: []domain.SessionUploadLogEntry{
		{At: "2031-01-02T03:06:00Z", Content: domain.SegmentContentNotUploaded, ContentReason: "synthetic gap", Report: domain.SegmentPushUnchanged, SummaryReason: "synthetic summary gap"},
		{At: "2031-01-02T03:07:00Z", Action: "removed from the server"},
		{At: "2031-01-02T03:08:00Z", Action: "sent again from the copy", Report: domain.SegmentPushUnchanged, CopyReason: "synthetic disk failure"}}}}
	out.Reset()
	if err := RunSegmentsLog(context.Background(), care, "/work/app", []string{"claude", "session-1"}, false, &out); err != nil || care.asked == nil || *care.asked != (domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "session-1"}) {
		t.Fatalf("%v asked=%+v", err, care.asked)
	}
	for _, want := range []string{
		"  2031-01-02T03:06:00Z  requested  report unchanged · conversation not uploaded: synthetic gap · a summary was not stored: synthetic summary gap",
		"  2031-01-02T03:07:00Z  removed from the server",
		"  2031-01-02T03:08:00Z  sent again from the copy \u00b7 the copy under .cxt/sessions was not kept whole: synthetic disk failure",
	} {
		if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "Upload records kept") {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	// JSON is one object, also when nothing is kept.
	care.listings = nil
	out.Reset()
	if err := RunSegmentsLog(context.Background(), care, "/work/app", nil, true, &out); err != nil || strings.TrimSpace(out.String()) != `{"version":1,"sessions":[]}` {
		t.Fatalf("%v %s", err, out.String())
	}
	out.Reset()
	if err := RunSegmentsLog(context.Background(), care, "/work/app", nil, false, &out); err != nil || !strings.Contains(out.String(), "none yet: cxt segments push, or the collector, writes them when it uploads") {
		t.Fatalf("%v %s", err, out.String())
	}
	if err := RunSegmentsLog(context.Background(), nil, "/work/app", nil, false, &out); err == nil {
		t.Fatal("a missing service must be an error")
	}
}

func TestSegmentsPushOfOneSessionAndWhatWasRemoved(t *testing.T) {
	result := domain.SegmentPushResult{Version: 1, Stored: 1, Removed: 1, Sessions: []domain.SegmentPushSession{
		{Provider: domain.ProviderClaude, ID: "kept", State: domain.SegmentPushStored, Revision: 2},
		{Provider: domain.ProviderClaude, ID: "gone", State: domain.SegmentPushRemoved, Reason: "you removed it from the server on 2031-01-02T03:04:05Z; cxt segments allow claude gone lets it be uploaded again"},
	}}
	var asked []domain.SessionUploadKey
	uploader := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return result, nil })
	var out strings.Builder
	// A removed session is said, with what brings it back, and is no failure.
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Session reports: 1 stored, 0 unchanged, 0 refused, 1 removed from the server (2 sessions)",
		"Removed (1) — these sessions were removed from the server and nothing of them was sent",
		"  claude gone: you removed it from the server on 2031-01-02T03:04:05Z; cxt segments allow claude gone lets it be uploaded again",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	// One session is asked for by name; one the tools did not record fails.
	named := segmentNamedUploader{result: domain.SegmentPushResult{Version: 1, Stored: 1, Sessions: result.Sessions[:1]}, asked: &asked}
	out.Reset()
	if err := RunSegmentsPush(context.Background(), named, "/work/app", []string{"claude", "kept"}, false, &out); err != nil || len(asked) != 1 || asked[0] != (domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "kept"}) {
		t.Fatalf("%v asked=%+v", err, asked)
	}
	named.result = domain.SegmentPushResult{Version: 1, NotFound: []domain.SessionUploadKey{{Provider: domain.ProviderCodex, SessionID: "absent"}}}
	if err := RunSegmentsPush(context.Background(), named, "/work/app", []string{"codex", "absent"}, false, &out); err == nil || !strings.Contains(err.Error(), "codex absent is not among the sessions the tools recorded for this repository on this computer") {
		t.Fatalf("a session the tools did not record: %v", err)
	}
}

type segmentNamedUploader struct {
	result domain.SegmentPushResult
	usage  domain.SegmentUsageResult
	asked  *[]domain.SessionUploadKey
	err    error
}

func (u segmentNamedUploader) PushSegments(context.Context, string) (domain.SegmentPushResult, error) {
	return domain.SegmentPushResult{}, errors.New("every session was asked for")
}

func (u segmentNamedUploader) ResendSession(_ context.Context, _ string, key domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	*u.asked = []domain.SessionUploadKey{key}
	return u.result, u.err
}

// ResendSessionDroppingMissing names the one session it was asked for,
// after the same marker.
func (u segmentNamedUploader) ResendSessionDroppingMissing(_ context.Context, _ string, key domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	*u.asked = []domain.SessionUploadKey{{Provider: "drop-missing"}, key}
	return u.result, u.err
}

func (u segmentNamedUploader) PushSegmentsOf(_ context.Context, _ string, keys []domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	*u.asked = keys
	return u.result, nil
}

// PushSessionDroppingMissing names the one session it was asked for, after
// a marker that tells it from a push that keeps the server's report.
func (u segmentNamedUploader) PushSessionDroppingMissing(_ context.Context, _ string, key domain.SessionUploadKey) (domain.SegmentPushResult, error) {
	*u.asked = []domain.SessionUploadKey{{Provider: "drop-missing"}, key}
	return u.result, nil
}

func (u segmentNamedUploader) PushUsage(_ context.Context, _ string, keys []domain.SessionUploadKey) (domain.SegmentUsageResult, error) {
	*u.asked = keys
	return u.usage, u.err
}

func TestSegmentsRemoveNeedsToBeConfirmedAndSaysWhatBringsItBack(t *testing.T) {
	care := &segmentCareFake{removed: domain.SegmentRemoveResult{Version: 1, Removed: []domain.AnchoredSessionRemoval{
		{Provider: domain.ProviderClaude, SessionID: "session-1", RemovedAt: "2031-01-02T03:04:05Z", ByYou: true},
		{Provider: domain.ProviderClaude, SessionID: "sub-1", RemovedAt: "2031-01-02T03:04:05Z", ByYou: true}}}}
	var out strings.Builder
	// Tried without confirmation: nothing reaches the service, and the
	// command fails saying what it would do.
	err := RunSegmentsRemove(context.Background(), care, "/work/app", []string{"claude", "session-1"}, false, false, &out)
	if err == nil || care.asked != nil || !strings.Contains(err.Error(), "nothing was removed") || !strings.Contains(err.Error(), "cxt segments remove claude session-1 --yes") ||
		!strings.Contains(err.Error(), "for every reader") || out.Len() != 0 {
		t.Fatalf("unconfirmed: %v asked=%+v out=%q", err, care.asked, out.String())
	}
	if err := RunSegmentsRemove(context.Background(), care, "/work/app", []string{"claude", "session-1"}, true, false, &out); err != nil || care.asked == nil || care.asked.SessionID != "session-1" {
		t.Fatalf("confirmed: %v asked=%+v", err, care.asked)
	}
	for _, want := range []string{
		"Removed from the server (2 sessions): the report, the summaries and the conversation of each",
		"  claude session-1", "  claude sub-1",
		"Nothing on this computer was removed: the tool's records and the copies under .cxt/sessions stay.",
		"  cxt segments allow claude session-1", "  cxt segments allow claude sub-1",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := RunSegmentsRemove(context.Background(), care, "/work/app", []string{"claude", "session-1"}, true, true, &out); err != nil || !strings.HasPrefix(out.String(), `{"version":1,"removed":[{"provider":"claude","session_id":"session-1"`) {
		t.Fatalf("json: %v %s", err, out.String())
	}
	care.err = errors.New("synthetic refusal")
	if err := RunSegmentsRemove(context.Background(), care, "/work/app", []string{"claude", "session-1"}, true, false, &out); err == nil {
		t.Fatal("a refused removal succeeded")
	}
	if err := RunSegmentsRemove(context.Background(), nil, "/work/app", []string{"claude", "session-1"}, true, false, &out); err == nil {
		t.Fatal("a missing service must be an error")
	}
}

func TestSegmentsAllowSaysWhetherTheSessionWentUpAgain(t *testing.T) {
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "session-1"}
	care := &segmentCareFake{allowed: domain.SegmentAllowResult{Version: 1, Allowed: key, Upload: domain.SegmentPushResult{Version: 1, Stored: 1,
		Sessions: []domain.SegmentPushSession{{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushStored, Revision: 1, Content: domain.SegmentContentStored, Summaries: 2}}}}}
	var out strings.Builder
	if err := RunSegmentsAllow(context.Background(), care, "/work/app", []string{"claude", "session-1"}, false, &out); err != nil || *care.asked != key {
		t.Fatalf("%v asked=%+v", err, care.asked)
	}
	for _, want := range []string{"claude session-1 is allowed on the server again.", "Uploaded again: report stored (revision 1), with its conversation, 2 summaries"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	// The tool's records are gone: allowed, not uploaded, and the command fails so that it is noticed.
	care.allowed.Upload = domain.SegmentPushResult{Version: 1, NotFound: []domain.SessionUploadKey{key}}
	out.Reset()
	if err := RunSegmentsAllow(context.Background(), care, "/work/app", []string{"claude", "session-1"}, false, &out); err == nil ||
		!strings.Contains(out.String(), "It was not uploaded: the tool's records of this session are no longer on this computer.") {
		t.Fatalf("records gone: %v\n%s", err, out.String())
	}
	care.allowed.Upload = domain.SegmentPushResult{Version: 1, Refused: 1, Sessions: []domain.SegmentPushSession{{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushRefused, Reason: "synthetic refusal"}}}
	out.Reset()
	if err := RunSegmentsAllow(context.Background(), care, "/work/app", []string{"claude", "session-1"}, false, &out); err == nil || !strings.Contains(out.String(), "It was not uploaded: synthetic refusal") {
		t.Fatalf("refused again: %v\n%s", err, out.String())
	}
	care.err = errors.New("synthetic refusal")
	if err := RunSegmentsAllow(context.Background(), care, "/work/app", []string{"claude", "session-1"}, false, &out); err == nil {
		t.Fatal("a refused allow succeeded")
	}
}

func TestSegmentsDoctorPrintsProblemsFirstWithTheirFix(t *testing.T) {
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "session-1"}
	care := &segmentCareFake{diagnosis: domain.SegmentDiagnosis{Version: 1, Checked: []string{"set-up", "collector", "server-sessions"}, Problems: 1, Findings: []domain.SegmentFinding{
		{Code: "server-behind", Problem: true, Session: &key, What: "the server holds 3 of the 5 records this computer has of claude session-1", Why: "the collector has not sent what was recorded since", Fix: "cxt segments push claude session-1"},
		{Code: "weak-link", What: "commit aaaaaaaaaa is linked to claude session-1 because a command of that session was running in the same folder", Why: "another session could be the one"},
	}}}
	var out strings.Builder
	if err := RunSegmentsDoctor(context.Background(), care, "/work/app", false, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Session upload check: 1 problems, 1 things to know",
		"Looked at: set-up, collector, server-sessions",
		"Problems\n  [server-behind] the server holds 3 of the 5 records this computer has of claude session-1\n      why: the collector has not sent what was recorded since\n      fix: cxt segments push claude session-1",
		"To know\n  [weak-link] commit aaaaaaaaaa is linked to claude session-1",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Index(out.String(), "Problems") > strings.Index(out.String(), "To know") || strings.Count(out.String(), "fix:") != 1 {
		t.Fatalf("order or a fix that is not one:\n%s", out.String())
	}
	// JSON is the diagnosis itself; a finding is not a failure of the command.
	out.Reset()
	if err := RunSegmentsDoctor(context.Background(), care, "/work/app", true, &out); err != nil || !strings.HasPrefix(out.String(), `{"version":1,"checked":["set-up","collector","server-sessions"],"problems":1,"findings":[{"code":"server-behind","problem":true,`) {
		t.Fatalf("json: %v %s", err, out.String())
	}
	care.diagnosis = domain.SegmentDiagnosis{Version: 1, Checked: []string{"set-up"}, Findings: []domain.SegmentFinding{}}
	out.Reset()
	if err := RunSegmentsDoctor(context.Background(), care, "/work/app", false, &out); err != nil || !strings.Contains(out.String(), "Everything that was looked at fits.") {
		t.Fatalf("nothing found: %v %s", err, out.String())
	}
	care.err = errors.New("synthetic failure")
	if err := RunSegmentsDoctor(context.Background(), care, "/work/app", false, &out); err == nil {
		t.Fatal("a diagnosis that could not run succeeded")
	}
	if err := RunSegmentsDoctor(context.Background(), nil, "/work/app", false, &out); err == nil {
		t.Fatal("a missing service must be an error")
	}
}

func TestSegmentsRefreshArchiveAndResendSayWhatWasDone(t *testing.T) {
	care := &segmentCareFake{}
	var out strings.Builder
	if err := RunSegmentsRefresh(context.Background(), care, "/work/app", &out); err != nil || care.refreshed != 1 || !strings.Contains(out.String(), "The server was asked to read the repository from GitHub again.") {
		t.Fatalf("refresh: %v %d %s", err, care.refreshed, out.String())
	}
	out.Reset()
	if err := RunSegmentsArchive(context.Background(), care, "/work/app", []string{"claude", "session-1"}, true, &out); err != nil || care.archived == nil || !*care.archived ||
		!strings.Contains(out.String(), "claude session-1 is archived on the server") || !strings.Contains(out.String(), "cxt segments unarchive claude session-1 brings it back.") {
		t.Fatalf("archive: %v %s", err, out.String())
	}
	out.Reset()
	if err := RunSegmentsArchive(context.Background(), care, "/work/app", []string{"claude", "session-1"}, false, &out); err != nil || *care.archived || !strings.Contains(out.String(), "is restored from the archive on the server.") {
		t.Fatalf("unarchive: %v %s", err, out.String())
	}
	care.err = errors.New("synthetic refusal")
	if RunSegmentsRefresh(context.Background(), care, "/work/app", &out) == nil || RunSegmentsArchive(context.Background(), care, "/work/app", []string{"claude", "session-1"}, true, &out) == nil {
		t.Fatal("a refusal was reported as done")
	}

	var asked []domain.SessionUploadKey
	key := domain.SessionUploadKey{Provider: domain.ProviderCodex, SessionID: "thread-1"}
	uploader := segmentNamedUploader{asked: &asked, result: domain.SegmentPushResult{Version: 1, Stored: 1, Sessions: []domain.SegmentPushSession{
		{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushStored, Revision: 1, Content: domain.SegmentContentStored, Summaries: 2}}}}
	out.Reset()
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, false, &out); err != nil || len(asked) != 1 || asked[0] != key ||
		!strings.Contains(out.String(), "Sent again from the copy under .cxt/sessions: report stored (revision 1), with its conversation, 2 summaries written again") {
		t.Fatalf("resend: %v asked=%+v %s", err, asked, out.String())
	}
	uploader.result.SendAgain = []domain.SessionUploadKey{{Provider: key.Provider, SessionID: "thread-2"}}
	out.Reset()
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, false, &out); err != nil ||
		!strings.Contains(out.String(), "\nThe server no longer knows where in it codex thread-2 was spawned, and others cannot read that session until its report is sent once more: cxt segments resend codex thread-2\n") {
		t.Fatalf("resend of a parent: %v %s", err, out.String())
	}
	asked, uploader.result.SendAgain = asked[:1], nil
	// A copy the server holds a newer report than is not sent, and that is
	// no failure; --drop-missing asks for it all the same, and the output
	// says what that dropped.
	lacking := domain.RecordsLacking{Records: 3, From: "2031-01-02T08:00:00Z", To: "2031-01-02T08:30:00Z"}
	uploader.result = domain.SegmentPushResult{Version: 1, Protected: 1, Sessions: []domain.SegmentPushSession{{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushProtected,
		Revision: 9, Lacking: &lacking, Reason: domain.ResendLackingReason(key, 9, lacking)}}}
	out.Reset()
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, false, &out); err != nil ||
		!strings.Contains(out.String(), "Nothing was sent: the server holds a report of this session (revision 9) with 3 records, from 2031-01-02T08:00:00Z to 2031-01-02T08:30:00Z, that the copy under .cxt/sessions does not have") ||
		!strings.Contains(out.String(), "cxt segments resend codex thread-1 --drop-missing sends it all the same") {
		t.Fatalf("a newer report: %v %s", err, out.String())
	}
	uploader.result = domain.SegmentPushResult{Version: 1, Stored: 1, Sessions: []domain.SegmentPushSession{{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushStored, Revision: 10, Lacking: &lacking}}}
	out.Reset()
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, true, false, &out); err != nil || len(asked) != 2 || asked[0].Provider != "drop-missing" ||
		!strings.Contains(out.String(), "Replaced as asked: the server's report held 3 records of it, from 2031-01-02T08:00:00Z to 2031-01-02T08:30:00Z, that the copy did not have") {
		t.Fatalf("resend --drop-missing: %v asked=%+v %s", err, asked, out.String())
	}
	// A removed session and a refused copy fail, saying why.
	uploader.result = domain.SegmentPushResult{Version: 1, Removed: 1, Sessions: []domain.SegmentPushSession{{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushRemoved, Reason: "you removed it from the server"}}}
	out.Reset()
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, false, &out); err == nil || !strings.Contains(out.String(), "Nothing was sent: you removed it from the server") {
		t.Fatalf("a removed session: %v %s", err, out.String())
	}
	uploader.result = domain.SegmentPushResult{Version: 1, Refused: 1, Sessions: []domain.SegmentPushSession{{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushRefused, Reason: "synthetic refusal"}}}
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, false, &out); err == nil || !strings.Contains(err.Error(), "the copy of codex thread-1 was refused: synthetic refusal") {
		t.Fatalf("a refused copy: %v", err)
	}
	// A copy rewritten to name the documents that were sent says so; one that
	// could not be written fails, saying why and what writes it.
	resent := []domain.SegmentPushSession{{Provider: key.Provider, ID: key.SessionID, State: domain.SegmentPushUnchanged, Revision: 3, Content: domain.SegmentContentStored}}
	uploader.result = domain.SegmentPushResult{Version: 1, Unchanged: 1, Sessions: resent, LocalRecords: &domain.SegmentPushLocalRecords{Kept: 1}}
	out.Reset()
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, false, &out); err != nil ||
		!strings.Contains(out.String(), "report unchanged (revision 3), with its conversation\nThe copy under .cxt/sessions and its log now name the documents that were sent, in the format the server reads.") {
		t.Fatalf("a rewritten copy: %v %s", err, out.String())
	}
	uploader.result.LocalRecords = &domain.SegmentPushLocalRecords{NotKept: "synthetic disk failure"}
	for _, asJSON := range []bool{false, true} {
		out.Reset()
		err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, asJSON, &out)
		if err == nil || !strings.Contains(err.Error(), "the copy of codex thread-1 under .cxt/sessions was not written whole; cxt segments resend codex thread-1 writes it once it can be") {
			t.Fatalf("a copy not written (json %v): %v", asJSON, err)
		}
		if asJSON != strings.Contains(out.String(), `"not_kept":"synthetic disk failure"`) || asJSON == strings.Contains(out.String(), "The copy under .cxt/sessions was not written: synthetic disk failure\n") ||
			strings.Contains(out.String(), "now name the documents") {
			t.Fatalf("a copy not written (json %v): %s", asJSON, out.String())
		}
	}
	uploader.err = errors.New("no copy is kept")
	if err := RunSegmentsResend(context.Background(), uploader, "/work/app", []string{"codex", "thread-1"}, false, false, &out); err == nil {
		t.Fatal("a missing copy succeeded")
	}
}

type segmentForkerFake struct {
	asked  inbound.SessionForkInput
	result domain.SessionForkResult
	err    error
}

func (f *segmentForkerFake) Fork(_ context.Context, in inbound.SessionForkInput) (domain.SessionForkResult, error) {
	f.asked = in
	return f.result, f.err
}

func TestSegmentsForkSaysWhatWasMadeAndHowToStartIt(t *testing.T) {
	commit := strings.Repeat("a", 40)
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "session-1"}
	// A branch only.
	forker := &segmentForkerFake{result: domain.SessionForkResult{Version: 1, Branch: "topic/again", Commit: commit}}
	var out strings.Builder
	if err := RunSegmentsFork(context.Background(), forker, "/work/app", nil, "aaaaaaa", "topic/again", "", false, &out); err != nil {
		t.Fatal(err)
	}
	if forker.asked.Session != nil || forker.asked.At != "aaaaaaa" || forker.asked.Branch != "topic/again" || forker.asked.Cwd != "/work/app" {
		t.Fatalf("asked: %+v", forker.asked)
	}
	for _, want := range []string{"The Git branch topic/again was made at commit " + commit + ". No folder was switched to it:\n  git switch topic/again",
		"A session started on it is given the most recent summary along the branch."} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	// A continued conversation for another tool, cut at its beginning, with
	// a part the reader may not read, and a branch.
	forker.result = domain.SessionForkResult{Version: 1, Branch: "topic/again", Commit: commit, Session: &key, Tool: domain.ProviderCodex, ResumeCommand: "codex resume new",
		SessionPath: "/sessions/new.jsonl", Events: 40, Omitted: 12, OmittedAs: "summary", NotReadable: 3}
	out.Reset()
	if err := RunSegmentsFork(context.Background(), forker, "/work/app", []string{"claude", "session-1"}, commit, "topic/again", "codex", false, &out); err != nil {
		t.Fatal(err)
	}
	if forker.asked.Session == nil || *forker.asked.Session != key || forker.asked.To != domain.ProviderCodex {
		t.Fatalf("asked: %+v", forker.asked)
	}
	for _, want := range []string{
		"A new codex session continues claude session-1 up to commit " + commit + ": 40 events of its conversation.",
		"The conversation was recorded by claude and is rebuilt for codex",
		"Its first 12 events did not fit the tool's context and are left out; the summary the session has at the commit stands in for them.",
		"3 events up to there are not open to this account and are not in the new session.",
		"Start it in this folder with:\n  codex resume new",
		"The Git branch topic/again was made at commit",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "A session started on it is given") {
		t.Fatalf("the branch-only sentence was printed for a continued conversation:\n%s", out.String())
	}
	out.Reset()
	if err := RunSegmentsFork(context.Background(), forker, "/work/app", []string{"claude", "session-1"}, commit, "", "", true, &out); err != nil ||
		!strings.HasPrefix(out.String(), `{"version":1,"branch":"topic/again","commit":"`+commit+`","session":{"provider":"claude","session_id":"session-1"},"tool":"codex","resume_command":"codex resume new"`) {
		t.Fatalf("json: %v %s", err, out.String())
	}
	// The session was written and the branch was not made: both are said,
	// and the command fails.
	forker.result.Branch, forker.result.OmittedAs, forker.result.Omitted = "", "note", 2
	forker.err = errors.New("the new session was written (codex resume new), but the branch topic/again already exists")
	out.Reset()
	if err := RunSegmentsFork(context.Background(), forker, "/work/app", []string{"claude", "session-1"}, commit, "topic/again", "", false, &out); err == nil ||
		!strings.Contains(out.String(), "codex resume new") || !strings.Contains(out.String(), "no summary of them was found") || strings.Contains(out.String(), "was made at commit") {
		t.Fatalf("a branch that was not made: %v\n%s", err, out.String())
	}
	// Nothing was made.
	forker.result, forker.err = domain.SessionForkResult{Version: 1}, errors.New("this clone holds no commit ccccccc; fetch it first")
	out.Reset()
	if err := RunSegmentsFork(context.Background(), forker, "/work/app", nil, "ccccccc", "topic/again", "", false, &out); err == nil || out.Len() != 0 {
		t.Fatalf("nothing made: %v %q", err, out.String())
	}
	if err := RunSegmentsFork(context.Background(), nil, "/work/app", nil, "ccccccc", "topic/again", "", false, &out); err == nil {
		t.Fatal("a missing service must be an error")
	}
}

// A session whose report on the server holds records this computer no
// longer has is listed on one line with the count, the times and the
// command, and is no failure; --drop-missing goes to the one session named,
// and what a replacement dropped is said.
func TestRunSegmentsPushSaysWhichReportsWereNotReplaced(t *testing.T) {
	lacking := domain.RecordsLacking{Records: 3158, From: "2031-01-01T05:03:00Z", To: "2031-01-01T20:30:00Z"}
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "session-1"}
	result := domain.SegmentPushResult{Version: 1, Stored: 1, Protected: 1, Sessions: []domain.SegmentPushSession{
		{Provider: domain.ProviderClaude, ID: "session-1", State: domain.SegmentPushProtected, Revision: 59, Reason: domain.RecordsLackingReason(key, lacking), Lacking: &lacking},
		{Provider: domain.ProviderClaude, ID: "session-2", State: domain.SegmentPushStored, Revision: 2},
	}}
	uploader := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return result, nil })
	var out bytes.Buffer
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil {
		t.Fatalf("a protected session failed the command: %v\n%s", err, out.String())
	}
	for _, want := range []string{
		"Session reports: 1 stored, 0 unchanged, 0 refused, 1 not replaced (2 sessions)",
		"Not replaced (1) — the server's report of these sessions holds records that the report built now leaves out; it is kept and nothing of them was sent",
		"  claude session-1: the server's report holds 3158 records of this session, from 2031-01-01T05:03:00Z to 2031-01-01T20:30:00Z, that this session's files on this computer no longer have; it was kept and nothing of the session was sent. cxt segments push claude session-1 --drop-missing replaces it and drops them from the server",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Replaced as asked") || strings.Count(out.String(), "claude session-1:") != 1 {
		t.Fatalf("output:\n%s", out.String())
	}

	var asked []domain.SessionUploadKey
	replaced := domain.SegmentPushResult{Version: 1, Stored: 1, Sessions: []domain.SegmentPushSession{
		{Provider: domain.ProviderClaude, ID: "session-1", State: domain.SegmentPushStored, Revision: 60, Lacking: &lacking}}}
	named := segmentNamedUploader{result: replaced, asked: &asked}
	out.Reset()
	if err := RunSegmentsPushDroppingMissing(context.Background(), named, "/work/app", []string{"claude", "session-1"}, false, &out); err != nil ||
		len(asked) != 2 || asked[0].Provider != "drop-missing" || asked[1] != key {
		t.Fatalf("%v asked=%+v", err, asked)
	}
	if want := "Replaced as asked: claude session-1 was stored although the server's report held 3158 records of this session, from 2031-01-01T05:03:00Z to 2031-01-01T20:30:00Z, that this session's files on this computer no longer have; they are no longer on the server"; !strings.Contains(out.String(), want) {
		t.Fatalf("missing %q in:\n%s", want, out.String())
	}
	if err := RunSegmentsPushDroppingMissing(context.Background(), named, "/work/app", nil, false, &out); err == nil || !strings.Contains(err.Error(), "name it by its tool and its identifier") {
		t.Fatalf("without a session: %v", err)
	}
	// From the entry point: the flag reaches that one session, and only a
	// push of one named session takes it.
	asked = nil
	if err := Run(&Container{SegmentUpload: named}, []string{"cxt", "push", "claude", "session-1", "--drop-missing"}); err != nil || len(asked) != 2 || asked[1] != key {
		t.Fatalf("cxt push claude session-1 --drop-missing: %v asked=%+v", err, asked)
	}
	// resend takes it too, for the one session it sends.
	asked = nil
	if err := Run(&Container{SegmentUpload: named}, []string{"cxt", "resend", "claude", "session-1", "--drop-missing"}); err != nil || len(asked) != 2 || asked[0].Provider != "drop-missing" || asked[1] != key {
		t.Fatalf("cxt resend claude session-1 --drop-missing: %v asked=%+v", err, asked)
	}
	for _, args := range [][]string{
		{"cxt", "push", "--drop-missing"},
		{"cxt", "segments", "--drop-missing"},
		{"cxt", "log", "claude", "session-1", "--drop-missing"},
		{"cxt", "push", "--usage", "claude", "session-1", "--drop-missing"},
		{"cxt", "resend", "--drop-missing"},
		{"cxt", "allow", "claude", "session-1", "--drop-missing"},
	} {
		if err := Run(&Container{SegmentUpload: named}, args); err == nil || !strings.Contains(err.Error(), "unsupported argument or flag combination") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

// A log line says what a protected run found and what a replacement dropped.
func TestSegmentLogLineSaysWhatTheServersReportHeld(t *testing.T) {
	lacking := domain.RecordsLacking{Records: 4, From: "2031-01-01T05:03:00Z", To: "2031-01-01T20:30:00Z"}
	line := segmentLogLine(domain.SessionUploadLogEntry{At: "2031-01-03T00:00:00Z", Automatic: true, Report: domain.SegmentPushProtected, Revision: 59, Lacking: lacking})
	if line != "automatic  report not replaced: the server's report (revision 59) holds 4 records of this session, from 2031-01-01T05:03:00Z to 2031-01-01T20:30:00Z, that this session's files on this computer no longer have; nothing was sent" {
		t.Fatalf("protected: %q", line)
	}
	line = segmentLogLine(domain.SessionUploadLogEntry{At: "2031-01-03T00:01:00Z", Report: domain.SegmentPushStored, Revision: 60, Lacking: lacking})
	if line != "requested  report stored (revision 60) · replaced as asked, dropping 4 records, from 2031-01-01T05:03:00Z to 2031-01-01T20:30:00Z, from the server" {
		t.Fatalf("replaced: %q", line)
	}
	// Records a file set aside still holds: the line says where.
	aside := lacking
	aside.Held, aside.Folders = 4, []string{"/work/app-topic"}
	line = segmentLogLine(domain.SessionUploadLogEntry{At: "2031-01-03T00:02:00Z", Report: domain.SegmentPushProtected, Revision: 59, Lacking: aside})
	if !strings.Contains(line, "still hold them, from work in /work/app-topic, which is no longer inside one of the repository's worktrees; nothing was sent") {
		t.Fatalf("set aside: %q", line)
	}
}

// A session left because another cxt was uploading it was not sent: unlike
// a kept report, which the next automatic run sends, it fails the command,
// so that a script knows to run it again.
func TestRunSegmentsPushFailsForASessionAnotherCxtHeld(t *testing.T) {
	result := domain.SegmentPushResult{Version: 1, Stored: 1, Kept: 1, Busy: 1,
		Sessions: []domain.SegmentPushSession{
			{Provider: domain.ProviderClaude, ID: "stored", State: domain.SegmentPushStored, Revision: 1},
			{Provider: domain.ProviderClaude, ID: "busy", State: domain.SegmentPushKept, Reason: "another cxt on this computer was uploading this session"},
		},
	}
	uploader := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return result, nil })
	var out bytes.Buffer
	err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out)
	if err == nil || !strings.Contains(err.Error(), "1 of 2 sessions were not sent because another cxt on this computer was uploading them; run the command again") {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "claude busy: another cxt on this computer was uploading this session") || !strings.Contains(out.String(), "each line says which") {
		t.Fatalf("output:\n%s", out.String())
	}
}
