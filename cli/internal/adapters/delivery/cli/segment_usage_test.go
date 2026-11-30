package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Only a push sends the token counts alone, of every session or of one named
// by its tool and identifier.
func TestSegmentsPushUsageCommandContract(t *testing.T) {
	for _, args := range [][]string{{"cxt", "segments", "push", "--usage"}, {"cxt", "segments", "push", "--usage", "claude", "session-1", "--json"},
		{"cxt", "segments", "push", "claude", "session-1", "--usage"}} {
		if _, _, err := parseCommand(args[1], args[2:]); err != nil {
			t.Fatalf("%v was rejected: %v", args, err)
		}
	}
	for _, args := range [][]string{{"cxt", "segments", "--usage"}, {"cxt", "segments", "log", "--usage"}, {"cxt", "segments", "resend", "claude", "session-1", "--usage"},
		{"cxt", "segments", "push", "--usage", "claude"}, {"cxt", "segments", "doctor", "--usage"}, {"cxt", "log", "--usage"}} {
		if err := Run(nil, args); err == nil {
			t.Fatalf("%v must be rejected before dispatch", args)
		}
	}
	// The short spelling is the same command.
	if err := Run(&Container{}, []string{"cxt", "push", "--usage"}); err == nil || !strings.Contains(err.Error(), "token count upload unavailable") {
		t.Fatalf("the short spelling of an unwired usage push: %v", err)
	}
}

func TestRunSegmentsPushUsageSaysWhatWasSentAndFailsWhenItCouldNot(t *testing.T) {
	result := domain.SegmentUsageResult{Version: 1, Stored: 1, NotOnServer: 1, OtherReport: 1, NotRead: 1, Sessions: []domain.SegmentUsageSession{
		{Provider: domain.ProviderClaude, ID: "sent", State: domain.SegmentUsageStored, Slots: 3, OutputTokens: 1200},
		{Provider: domain.ProviderClaude, ID: "new", State: domain.SegmentUsageNotOnServer, Reason: "synthetic: not there"},
		{Provider: domain.ProviderClaude, ID: "grown", State: domain.SegmentUsageOtherReport, Reason: "synthetic: another cut"},
		{Provider: domain.ProviderCodex, ID: "thread-1", State: domain.SegmentUsageNotRead, Reason: "synthetic: not read"},
	}, Unread: []domain.UnreadSessionRecord{}}
	var asked []domain.SessionUploadKey
	uploader := segmentNamedUploader{usage: result, asked: &asked}
	var out strings.Builder
	if err := RunSegmentsPushUsage(context.Background(), uploader, "/work/app", nil, false, &out); err != nil || asked != nil {
		t.Fatalf("%v asked=%+v\n%s", err, asked, out.String())
	}
	for _, want := range []string{
		"Token counts: stored for 1 sessions (1200 output tokens), 1 not on the server, 1 on the server in another cut, 1 of a tool whose counts are not read yet (4 sessions)",
		"Only token counts were sent: no report, no conversation and no summary.",
		"In another cut — the server's report of these sessions was made from other records than this computer holds now (1)\n  claude grown: synthetic: another cut",
		"Not on the server — these sessions have no report of yours there (1)\n  claude new: synthetic: not there",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	// --json prints the result as it is.
	out.Reset()
	if err := RunSegmentsPushUsage(context.Background(), uploader, "/work/app", []string{"claude", "sent"}, true, &out); err != nil ||
		len(asked) != 1 || asked[0] != (domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "sent"}) {
		t.Fatalf("%v asked=%+v", err, asked)
	}
	var printed domain.SegmentUsageResult
	if err := json.Unmarshal([]byte(out.String()), &printed); err != nil || printed.Stored != 1 || len(printed.Sessions) != 4 || printed.Sessions[0].OutputTokens != 1200 {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	// It fails when the server took none, refused some, or a named session
	// is not on this computer, and when the run itself failed.
	for name, test := range map[string]struct {
		change func(*domain.SegmentUsageResult)
		err    error
		says   string
	}{
		"an older server": {func(r *domain.SegmentUsageResult) {
			r.NotSent = "the server does not take token counts yet (it answered 404)"
		}, nil, "token counts were not sent: the server does not take token counts yet"},
		"a refusal": {func(r *domain.SegmentUsageResult) { r.Refused = 2 }, nil, "the server refused the token counts of 2 sessions"},
		"not here": {func(r *domain.SegmentUsageResult) {
			r.NotFound = []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "gone"}}
		}, nil, "claude gone is not among the sessions"},
		"no login": {func(*domain.SegmentUsageResult) {}, errors.New("synthetic: not signed in"), "synthetic: not signed in"},
	} {
		changed := result
		test.change(&changed)
		out.Reset()
		err := RunSegmentsPushUsage(context.Background(), segmentNamedUploader{usage: changed, asked: &asked, err: test.err}, "/work/app", nil, false, &out)
		if err == nil || !strings.Contains(err.Error(), test.says) {
			t.Fatalf("%s: %v\n%s", name, err, out.String())
		}
	}
	if err := RunSegmentsPushUsage(context.Background(), nil, "/work/app", nil, false, &out); err == nil {
		t.Fatal("a missing uploader must be an error")
	}
}

// The push says what happened to the token counts, and once why the rest
// were not sent; that is no failure.
func TestRunSegmentsPushSaysWhatHappenedToTheTokenCounts(t *testing.T) {
	result := domain.SegmentPushResult{Version: 1, Stored: 2, Sessions: []domain.SegmentPushSession{
		{Provider: domain.ProviderClaude, ID: "first", State: domain.SegmentPushStored, Usage: domain.SegmentUsageStored},
		{Provider: domain.ProviderClaude, ID: "second", State: domain.SegmentPushStored, Usage: domain.SegmentUsageNotSent},
	}, Usage: &domain.SegmentPushUsage{Stored: 1, NotSent: "synthetic: the server answered 500"}}
	uploader := segmentUploaderFunc(func(context.Context, string) (domain.SegmentPushResult, error) { return result, nil })
	var out strings.Builder
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil {
		t.Fatalf("a usage error failed the push: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Token counts: stored for 1 sessions, unchanged for 0\n  not sent after that: synthetic: the server answered 500\n") {
		t.Fatalf("output:\n%s", out.String())
	}
	// Counts the server refused are named apart; they fail nothing either.
	result.Usage = &domain.SegmentPushUsage{Stored: 1, Refused: 1}
	out.Reset()
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil || !strings.Contains(out.String(), "Token counts: stored for 1 sessions, unchanged for 0, refused for 1\n") {
		t.Fatalf("refused counts: %v\n%s", err, out.String())
	}
	// A run that sends no usage says nothing of it.
	result.Usage = nil
	out.Reset()
	if err := RunSegmentsPush(context.Background(), uploader, "/work/app", nil, false, &out); err != nil || strings.Contains(out.String(), "Token counts") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}
