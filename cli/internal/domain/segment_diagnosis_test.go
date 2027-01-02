package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func diagnosisCodes(diagnosis SegmentDiagnosis) []string {
	codes := make([]string, 0, len(diagnosis.Findings))
	for _, finding := range diagnosis.Findings {
		codes = append(codes, finding.Code)
	}
	return codes
}

func diagnosisFinding(t *testing.T, diagnosis SegmentDiagnosis, code string) SegmentFinding {
	t.Helper()
	for _, finding := range diagnosis.Findings {
		if finding.Code == code {
			return finding
		}
	}
	t.Fatalf("no finding %s among %v", code, diagnosisCodes(diagnosis))
	return SegmentFinding{}
}

func diagnosisHealthy() SegmentDiagnosisInput {
	sha := strings.Repeat("a", 40)
	onRemote := true
	listed := AnchoredSessionListed{Provider: ProviderClaude, SessionID: "session-1", Revision: 2, BodyHash: "sha256:server", Records: 5, Segments: 1}
	listed.Commits = append(listed.Commits, struct {
		SHA      string   `json:"sha"`
		OnRemote *bool    `json:"on_remote,omitempty"`
		Copies   []string `json:"copies,omitempty"`
	}{SHA: sha, OnRemote: &onRemote})
	return SegmentDiagnosisInput{
		Now: time.Date(2031, 1, 2, 4, 0, 0, 0, time.UTC), SetUp: true, AutoOn: true, Connected: true,
		Collector: &CollectorState{EnabledAt: "2031-01-01T00:00:00Z", LastRun: &CollectorRun{At: "2031-01-02T03:59:00Z", Stored: 1}},
		Report: SegmentReport{
			Sessions: []SegmentedSession{{Provider: ProviderClaude, ID: "session-1", Records: 5, EndedAt: "2031-01-02T03:58:00Z",
				Segments: []SessionSegment{{Commits: []SegmentCommitLink{{SHA: sha, Rule: SegmentLinkPrintedNumber}}}}}},
			Commits: []SegmentCommit{{SHA: sha, Sessions: []SegmentCommitSession{{Provider: ProviderClaude, ID: "session-1", Rule: SegmentLinkPrintedNumber}}}},
		},
		Kept:     []SessionUploadListing{{Provider: ProviderClaude, SessionID: "session-1", ReportKept: true, Log: []SessionUploadLogEntry{{At: "2031-01-02T03:59:00Z", Report: SegmentPushStored, ServerHash: "sha256:server"}}}},
		OnOrigin: map[string]bool{sha: true},
		Server: &SegmentDiagnosisServer{Sessions: []AnchoredSessionListed{listed}, RemoteSyncedAt: "2031-01-02T03:59:30Z",
			Summarized: map[string]map[string]bool{sha: {"claude/session-1": true}}},
	}
}

func TestDiagnosisOfAStateWhereEverythingFitsFindsNothing(t *testing.T) {
	diagnosis := DiagnoseSegments(diagnosisHealthy())
	if len(diagnosis.Findings) != 0 || diagnosis.Problems != 0 {
		t.Fatalf("findings: %+v", diagnosis.Findings)
	}
	// What was looked at is said, so that nothing found means something.
	for _, want := range []string{"set-up", "collector", "unread-records", "links", "copies", "server-sessions", "pushed-commits", "summaries"} {
		found := false
		for _, checked := range diagnosis.Checked {
			found = found || checked == want
		}
		if !found {
			t.Fatalf("%s is not among what was checked: %v", want, diagnosis.Checked)
		}
	}
}

func TestDiagnosisNamesEachThingThatDoesNotFitWithItsFix(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for name, test := range map[string]struct {
		change  func(*SegmentDiagnosisInput)
		code    string
		problem bool
		fix     string
		says    string
	}{
		"cxt is not set up":               {func(in *SegmentDiagnosisInput) { in.SetUp = false; in.Kept = nil }, "not-set-up", true, "cxt setup", "not set up"},
		"no server":                       {func(in *SegmentDiagnosisInput) { in.Connected = false }, "not-connected", true, "cxt setup <server-url>", "not connected"},
		"the collector is turned off":     {func(in *SegmentDiagnosisInput) { in.AutoOn = false }, "collector-off", true, "cxt config segments.auto on", "turned off"},
		"the collector never ran":         {func(in *SegmentDiagnosisInput) { in.Collector = nil }, "collector-never-ran", false, "cxt segments push", "has not run"},
		"the collector's last run failed": {func(in *SegmentDiagnosisInput) { in.Collector.LastRun.Error = "synthetic status 500" }, "collector-failing", true, "cxt segments push", "failed: synthetic status 500"},
		"the collector is not signed in":  {func(in *SegmentDiagnosisInput) { in.Collector.LastRun.Error = "server answered 401" }, "collector-failing", true, "cxt login", "401"},
		"every run failed for hours": {func(in *SegmentDiagnosisInput) {
			in.Collector.LastRun.Error, in.Collector.FailingSince = "synthetic status 500", "2031-01-01T00:00:00Z"
		}, "collector-failing", true, "cxt segments push", "every run of the collector since 2031-01-01T00:00:00Z failed, the last one at "},
		"the repository was deleted and made again": {func(in *SegmentDiagnosisInput) {
			in.Collector.LastRun.Error = "POST /repos/sha256:4010/push/negotiate: not_found (404): https://cxthub.test/a/b now names another repository than the one this clone is connected to — to connect this clone to it, run cxt update, then cxt remote remove origin, then cxt setup https://cxthub.test/a/b"
		}, "collector-failing", true, "cxt update, then cxt remote remove origin, then cxt setup https://cxthub.test/a/b", "now names another repository"},
		"the collector did not run since a session went on": {func(in *SegmentDiagnosisInput) {
			in.Collector.LastRun.At = "2031-01-02T03:00:00Z"
			in.Report.Sessions[0].EndedAt = "2031-01-02T03:30:00Z"
		}, "collector-behind", true, "cxt segments push", "1 sessions have records newer"},
		"records that cannot be read for want of sqlite3": {func(in *SegmentDiagnosisInput) {
			in.Report.Unread = []UnreadSessionRecord{{Provider: ProviderCodex, Source: "state_5.sqlite", Reason: "the sqlite3 program is not installed, so the thread database was not read"}}
		}, "unread-records", true, "install the sqlite3 program", "[codex] state_5.sqlite"},
		"a Codex layout this cxt does not read": {func(in *SegmentDiagnosisInput) {
			in.Report.Unread = []UnreadSessionRecord{{Provider: ProviderCodex, Source: "thread_history_2.sqlite", Reason: "Codex keeps its threads another way than this cxt reads them (x). A newer cxt is needed; the threads stay"}}
		}, "unread-records", true, "update cxt", "A newer cxt is needed"},
		"a commit linked by the weaker rule": {func(in *SegmentDiagnosisInput) { in.Report.Commits[0].Sessions[0].Rule = SegmentLinkFolderAndTime }, "weak-link", false, "", "same folder"},
		"the tool removed its files": {func(in *SegmentDiagnosisInput) {
			in.Kept = append(in.Kept, SessionUploadListing{Provider: ProviderClaude, SessionID: "old", ReportKept: true})
			listed := in.Server.Sessions[0]
			listed.SessionID = "old"
			in.Server.Sessions = append(in.Server.Sessions, listed)
		}, "records-gone", false, "", "no longer hold the records of 1 sessions"},
		"the server cannot be read": {func(in *SegmentDiagnosisInput) { in.Server, in.ServerError = nil, "server answered 401: token expired" }, "server-not-read", true, "cxt login", "could not be read"},
		"the repository is not connected to GitHub": {func(in *SegmentDiagnosisInput) {
			in.Server.GitHub = GitHubRepositoryConnection{State: GitHubRepositoryNotConnected, ConnectURL: "https://example.test/connect/github"}
		}, "github-not-connected", true, "pair the repository at https://example.test/connect/github, then run cxt setup again; if the repository is not in the list there, add it to the repository access of the GitHub App on GitHub", "not connected to GitHub"},
		"a removed session": {func(in *SegmentDiagnosisInput) {
			in.Server.Sessions = nil
			in.Server.Removed = []AnchoredSessionRemoval{{Provider: ProviderClaude, SessionID: "session-1", RemovedAt: "2031-01-02T03:00:00Z", ByYou: true}}
		}, "removed", false, "cxt segments allow claude session-1", "you removed it on 2031-01-02T03:00:00Z"},
		"a removed session whose records moved away": {func(in *SegmentDiagnosisInput) {
			in.Kept = append(in.Kept, SessionUploadListing{Provider: ProviderClaude, SessionID: "moved", ReportKept: true})
			in.Server.Removed = []AnchoredSessionRemoval{{Provider: ProviderClaude, SessionID: "moved", RemovedAt: "2031-01-02T03:00:00Z", ByYou: true}}
		}, "removed", false, "cxt segments allow claude moved", "claude moved is not on the server: you removed it"},
		"a session that is not on the server":           {func(in *SegmentDiagnosisInput) { in.Server.Sessions = nil }, "not-on-server", true, "cxt segments push claude session-1", "claude session-1 is not on the server"},
		"an archived session":                           {func(in *SegmentDiagnosisInput) { in.Server.Sessions[0].ArchivedAt = "2031-01-02T03:00:00Z" }, "archived", false, "cxt segments unarchive claude session-1", "archived on the server"},
		"the server holds fewer records":                {func(in *SegmentDiagnosisInput) { in.Server.Sessions[0].Records = 3 }, "server-behind", true, "cxt segments push claude session-1", "holds 3 of the 5 records"},
		"the server holds another report than was sent": {func(in *SegmentDiagnosisInput) { in.Server.Sessions[0].BodyHash = "sha256:other" }, "server-differs", true, "cxt segments push claude session-1", "(revision 2) is not the one this computer last sent"},
		"no copy is kept":                               {func(in *SegmentDiagnosisInput) { in.Kept = nil }, "no-copy", false, "cxt segments push", "no copy is kept under .cxt/sessions for 1 sessions"},
		"a pushed commit the server has not seen":       {func(in *SegmentDiagnosisInput) { in.Server.Sessions[0].Commits[0].OnRemote = nil }, "push-not-seen", true, "cxt segments refresh", "is on origin here, but the server has not seen it there: its last read of GitHub was at 2031-01-02T03:59:30Z"},
		"a commit without a summary":                    {func(in *SegmentDiagnosisInput) { in.Server.Summarized[sha] = map[string]bool{} }, "summary-missing", false, "cxt segments push claude session-1", "has no summary on the server at commit aaaaaaaaaa"},
		"a commit pushed a moment ago the server has not read yet": {func(in *SegmentDiagnosisInput) {
			in.Server.Sessions[0].Commits[0].OnRemote = nil
			in.RecentlyOnOrigin = map[string]bool{sha: true}
		}, "push-not-read-yet", false, "", "came onto origin here less than 2 minutes ago, and the server has not read it from GitHub yet: its last read of GitHub was at 2031-01-02T03:59:30Z"},
		"an upload without its conversation": {func(in *SegmentDiagnosisInput) {
			in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:10Z", Report: SegmentPushStored, ServerHash: "sha256:server",
				Content: SegmentContentNotUploaded, ContentReason: ".cxtsecrets is not UTF-8 text, so nothing is uploaded until it is saved as UTF-8"})
		}, "conversation-not-uploaded", true, "cxt segments push claude session-1", "the last upload of claude session-1 from this computer went up without its conversation: .cxtsecrets is not UTF-8 text"},
		"an upload the server kept for want of its conversation": {func(in *SegmentDiagnosisInput) {
			in.Server.Sessions[0].Records = 4
			in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:10Z", Report: SegmentPushKept, Reason: "the server keeps the earlier report",
				Content: SegmentContentNotUploaded, ContentReason: ".cxtsecrets could not be read, so nothing is uploaded until it can: permission denied"})
		}, "conversation-not-uploaded", true, "cxt segments push claude session-1", "could not upload its conversation, so the server keeps the report and conversation it had, and nothing recorded since then is uploaded: .cxtsecrets could not be read"},
		"a session left only in its copy": {func(in *SegmentDiagnosisInput) {
			in.Kept = append(in.Kept, SessionUploadListing{Provider: ProviderCodex, SessionID: "thread-9", ReportKept: true})
		}, "only-in-copy", true, "cxt segments resend codex thread-9", "only the copy under .cxt/sessions is left"},
		"the server converted the conversation that was sent": {func(in *SegmentDiagnosisInput) {
			in.Server.Sessions[0].BodyHash = "sha256:converted"
			in.Kept[0].RootParts, in.Kept[0].Log[0].Revision = 1, 1
		}, "converted-on-server", false, "cxt segments push", "converted the conversations of 1 sessions"},
	} {
		in := diagnosisHealthy()
		test.change(&in)
		diagnosis := DiagnoseSegments(in)
		finding := diagnosisFinding(t, diagnosis, test.code)
		if finding.Problem != test.problem || finding.Fix != test.fix || !strings.Contains(finding.What, test.says) {
			t.Errorf("%s: %+v", name, finding)
		}
		if test.problem && diagnosis.Problems == 0 {
			t.Errorf("%s: a problem was not counted", name)
		}
		if finding.Why == "" {
			t.Errorf("%s: the finding does not say why it matters", name)
		}
	}
}

// The connection with GitHub is looked at where the server says of it: a
// server without a GitHub App, or one from before the question, is neither a
// finding nor among what was checked.
func TestDiagnosisLooksAtTheGitHubConnectionWhereTheServerSaysOfIt(t *testing.T) {
	for state, looked := range map[string]bool{GitHubRepositoryConnected: true, GitHubRepositoryNotConnected: true, "not_configured": false, "": false} {
		in := diagnosisHealthy()
		in.Server.GitHub = GitHubRepositoryConnection{State: state, ConnectURL: "https://example.test/connect/github"}
		diagnosis := DiagnoseSegments(in)
		checked := false
		for _, name := range diagnosis.Checked {
			checked = checked || name == "github-connection"
		}
		if checked != looked {
			t.Errorf("state %q: among what was checked %v", state, checked)
		}
		if found := len(diagnosis.Findings) == 1 && diagnosis.Findings[0].Code == "github-not-connected" && diagnosis.Problems == 1; found != (state == GitHubRepositoryNotConnected) || (!found && len(diagnosis.Findings) != 0) {
			t.Errorf("state %q: findings %+v", state, diagnosis.Findings)
		}
	}
	// A server that was not read says nothing of GitHub either.
	in := diagnosisHealthy()
	in.Server, in.ServerError = nil, "synthetic status 500"
	for _, name := range DiagnoseSegments(in).Checked {
		if name == "github-connection" {
			t.Fatal("the connection with GitHub was checked without the server")
		}
	}
}

func TestDiagnosisCountsManySessionsAndPutsProblemsFirst(t *testing.T) {
	in := diagnosisHealthy()
	in.Report.Commits[0].Sessions[0].Rule = SegmentLinkFolderAndTime // something to know
	for index := 0; index < segmentDiagnosisListLimit+2; index++ {
		in.Report.Sessions = append(in.Report.Sessions, SegmentedSession{Provider: ProviderClaude, ID: "early-" + string(rune('a'+index)), Records: 1, EndedAt: "2030-12-01T00:00:00Z"})
	}
	diagnosis := DiagnoseSegments(in)
	absent := diagnosisFinding(t, diagnosis, "not-on-server")
	if absent.Session != nil || absent.Fix != "cxt segments push" || !strings.Contains(absent.What, "12 sessions") || !strings.Contains(absent.Why, "2031-01-01T00:00:00Z") {
		t.Fatalf("many absent sessions: %+v", absent)
	}
	if diagnosis.Findings[0].Code != "not-on-server" || diagnosis.Findings[len(diagnosis.Findings)-1].Problem {
		t.Fatalf("order: %v", diagnosisCodes(diagnosis))
	}
	// A commit the server holds through its copy counts as seen, and a
	// session that belongs to someone else is not compared.
	in = diagnosisHealthy()
	in.Server.Sessions[0].Commits[0].OnRemote, in.Server.Sessions[0].Commits[0].Copies = nil, []string{strings.Repeat("b", 40)}
	shared := in.Server.Sessions[0]
	shared.SessionID, shared.Shared, shared.Records = "theirs", true, 0
	in.Server.Sessions = append(in.Server.Sessions, shared)
	if diagnosis := DiagnoseSegments(in); len(diagnosis.Findings) != 0 {
		t.Fatalf("a copy on the remote, and another member's session: %+v", diagnosis.Findings)
	}
}

// diagnosisSentSessions adds sessions to in that are among the tools'
// records, kept here and on the server: this computer last sent each at
// revision sent, its copy naming rootParts manifest-root documents, and the
// server holds another report of it at revision held. A line that sent no
// report follows the one that did.
func diagnosisSentSessions(in *SegmentDiagnosisInput, prefix string, count, rootParts int, sent, held int64) []SessionUploadKey {
	var keys []SessionUploadKey
	for index := 0; index < count; index++ {
		id := fmt.Sprintf("%s-%02d", prefix, index)
		keys = append(keys, SessionUploadKey{Provider: ProviderClaude, SessionID: id})
		in.Report.Sessions = append(in.Report.Sessions, SegmentedSession{Provider: ProviderClaude, ID: id, Records: 1, EndedAt: "2031-01-02T03:58:00Z"})
		in.Kept = append(in.Kept, SessionUploadListing{Provider: ProviderClaude, SessionID: id, ReportKept: true, RootParts: rootParts, Log: []SessionUploadLogEntry{
			{At: "2031-01-02T03:00:00Z", Report: SegmentPushStored, Revision: sent, ServerHash: "sha256:sent"},
			{At: "2031-01-02T03:10:00Z", Action: "archived on the server"},
		}})
		in.Server.Sessions = append(in.Server.Sessions, AnchoredSessionListed{Provider: ProviderClaude, SessionID: id, Revision: held, BodyHash: "sha256:held", Records: 1})
	}
	return keys
}

func diagnosisFindings(diagnosis SegmentDiagnosis, code string) []SegmentFinding {
	var out []SegmentFinding
	for _, finding := range diagnosis.Findings {
		if finding.Code == code {
			out = append(out, finding)
		}
	}
	return out
}

// A report the server changed only by converting the manifest-root documents
// it named is told by its revision: one more for each document the copy
// names in that format. All such sessions are one finding with one command,
// and not a problem.
func TestDiagnosisSaysOnceWhichConversationsTheServerConverted(t *testing.T) {
	in := diagnosisHealthy()
	one := diagnosisSentSessions(&in, "one-root", segmentDiagnosisListLimit+2, 1, 1, 2)
	two := diagnosisSentSessions(&in, "two-roots", 1, 2, 3, 5)
	diagnosis := DiagnoseSegments(in)
	converted := diagnosisFindings(diagnosis, "converted-on-server")
	if len(converted) != 1 || len(diagnosisFindings(diagnosis, "server-differs")) != 0 || diagnosis.Problems != 0 {
		t.Fatalf("findings: %+v", diagnosis.Findings)
	}
	finding := converted[0]
	if finding.Problem || finding.Fix != "cxt segments push" || finding.Session != nil || !strings.Contains(finding.What, "13 sessions") ||
		!strings.Contains(finding.Why, "earlier manifest-root format into the format it reads; the conversations are the same") {
		t.Fatalf("the finding: %+v", finding)
	}
	if fmt.Sprint(finding.Sessions) != fmt.Sprint(append(one, two...)) {
		t.Fatalf("the sessions named: %v", finding.Sessions)
	}
	// --json names each session.
	raw, err := json.Marshal(finding)
	if err != nil || !strings.Contains(string(raw), `"sessions":[{"provider":"claude","session_id":"one-root-00"},`) {
		t.Fatalf("as JSON: %s %v", raw, err)
	}

	// A session uploaded once more after the conversion, from anywhere, has
	// one revision more than the conversion explains: it is not called
	// converted. Neither is one whose copy names no root document, nor one
	// the server holds another report of at the revision sent; and one that
	// was never sent from here is not compared at all.
	in = diagnosisHealthy()
	diagnosisSentSessions(&in, "converted", 2, 1, 1, 2)
	diagnosisSentSessions(&in, "uploaded-after", 1, 1, 1, 3)
	diagnosisSentSessions(&in, "legacy", 1, 0, 1, 2)
	diagnosisSentSessions(&in, "older", 1, 1, 1, 1)
	never := diagnosisSentSessions(&in, "never-sent", 1, 1, 0, 1)
	in.Kept[len(in.Kept)-1].Log = []SessionUploadLogEntry{{At: "2031-01-02T03:00:00Z", Report: SegmentPushRefused, Reason: "synthetic"}}
	diagnosis = DiagnoseSegments(in)
	if converted := diagnosisFindings(diagnosis, "converted-on-server"); len(converted) != 1 || len(converted[0].Sessions) != 2 || !strings.Contains(converted[0].What, "2 sessions") {
		t.Fatalf("converted: %+v", converted)
	}
	differs := map[string]SegmentFinding{}
	for _, finding := range diagnosisFindings(diagnosis, "server-differs") {
		differs[finding.Session.SessionID] = finding
	}
	if len(differs) != 3 || !differs["uploaded-after-00"].Problem || differs["uploaded-after-00"].Fix != "cxt segments push claude uploaded-after-00" ||
		!strings.Contains(differs["uploaded-after-00"].What, "(revision 3)") || differs["legacy-00"].Session == nil || differs["older-00"].Session == nil {
		t.Fatalf("server-differs: %+v", differs)
	}
	if _, flagged := differs[never[0].SessionID]; flagged || diagnosis.Problems != 3 {
		t.Fatalf("a session never sent from here, or the problems counted: %d %+v", diagnosis.Problems, diagnosis.Findings)
	}
}

// More sessions whose report on the server is not the one sent from here
// than are listed one by one are one finding with one command; --json still
// names each.
func TestDiagnosisCountsManySessionsTheServerHoldsOthersOf(t *testing.T) {
	in := diagnosisHealthy()
	keys := diagnosisSentSessions(&in, "differs", segmentDiagnosisListLimit+1, 0, 1, 2)
	diagnosis := DiagnoseSegments(in)
	differs := diagnosisFindings(diagnosis, "server-differs")
	if len(differs) != 1 || diagnosis.Problems != 1 || len(diagnosisFindings(diagnosis, "converted-on-server")) != 0 {
		t.Fatalf("findings: %+v", diagnosis.Findings)
	}
	if finding := differs[0]; !finding.Problem || finding.Fix != "cxt segments push" || finding.Session != nil || !strings.Contains(finding.What, "11 sessions") ||
		finding.Why == "" || fmt.Sprint(finding.Sessions) != fmt.Sprint(keys) {
		t.Fatalf("the finding: %+v", finding)
	}
	// Up to the limit, each is named with its own command.
	in = diagnosisHealthy()
	diagnosisSentSessions(&in, "differs", segmentDiagnosisListLimit, 0, 1, 2)
	diagnosis = DiagnoseSegments(in)
	differs = diagnosisFindings(diagnosis, "server-differs")
	if len(differs) != segmentDiagnosisListLimit || diagnosis.Problems != segmentDiagnosisListLimit || differs[0].Session == nil || differs[0].Sessions != nil ||
		differs[0].Fix != "cxt segments push claude differs-00" {
		t.Fatalf("findings: %+v", diagnosis.Findings)
	}
	// Many sessions that are not on the server are named in --json as well.
	in = diagnosisHealthy()
	in.Server.Sessions = nil
	diagnosisSentSessions(&in, "absent", segmentDiagnosisListLimit, 0, 1, 1)
	in.Server.Sessions = nil
	if absent := diagnosisFindings(DiagnoseSegments(in), "not-on-server"); len(absent) != 1 || len(absent[0].Sessions) != segmentDiagnosisListLimit+1 {
		t.Fatalf("not on the server: %+v", absent)
	}
}

// The listing counts the documents a report copy names in the manifest-root
// format, each document once, as the server converts each once.
func TestUploadListingCountsTheRootDocumentsOfTheCopy(t *testing.T) {
	root := func(name string) ContentHash { return HashContent([]byte(name)) }
	report := AnchoredSessionBody{Records: 4, Content: &AnchoredContent{Events: 8, Parts: []AnchoredContentPart{
		{Doc: root("a"), Identity: DocumentIdentityRootV1, Events: 2}, {Doc: root("a"), Identity: DocumentIdentityRootV1, Events: 2},
		{Doc: root("b"), Identity: DocumentIdentityRootV1, Events: 2}, {Doc: root("c"), Events: 2},
	}}}
	listing := SessionUploadListingOf(SessionUploadRecord{Provider: ProviderClaude, SessionID: "s", Report: &report}, false)
	if listing.RootParts != 2 || listing.Parts != 4 {
		t.Fatalf("listing: %+v", listing)
	}
	report.Content.Parts = report.Content.Parts[3:]
	if listing := SessionUploadListingOf(SessionUploadRecord{Provider: ProviderClaude, SessionID: "s", Report: &report}, false); listing.RootParts != 0 {
		t.Fatalf("a copy of whole documents: %+v", listing)
	}
	raw, _ := json.Marshal(SessionUploadListingOf(SessionUploadRecord{Provider: ProviderClaude, SessionID: "s", Report: &report}, false))
	if strings.Contains(string(raw), "root_parts") {
		t.Fatalf("a copy of whole documents says root_parts: %s", raw)
	}
}

// A session whose last upload left the server's report as it was, because
// that report holds records the tool's files here no longer have, is a
// problem with the command that gives them up, and not a server that is
// behind: pushing again would only stop at the same check.
func TestDiagnosisSaysWhichReportsNoUploadReplaces(t *testing.T) {
	protected := func(in *SegmentDiagnosisInput) {
		in.Report.Sessions[0].Records = 9
		in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:30Z", Automatic: true, Report: SegmentPushProtected, Revision: 2,
			ServerHash: "sha256:server", Lacking: RecordsLacking{Records: 4, From: "2031-01-01T10:00:00Z", To: "2031-01-01T11:00:00Z"}})
	}
	in := diagnosisHealthy()
	protected(&in)
	diagnosis := DiagnoseSegments(in)
	finding := diagnosisFinding(t, diagnosis, "not-replaced")
	if !finding.Problem || finding.Fix != "cxt segments push claude session-1 --drop-missing" || finding.Session == nil || finding.Session.SessionID != "session-1" ||
		!strings.Contains(finding.What, "holds 4 records of this session, from 2031-01-01T10:00:00Z to 2031-01-01T11:00:00Z, that this session's files on this computer no longer have") ||
		!strings.Contains(finding.Why, "would drop those records from the server") {
		t.Fatalf("finding = %+v", finding)
	}
	for _, code := range diagnosisCodes(diagnosis) {
		if code == "server-behind" || code == "server-differs" {
			t.Fatalf("a protected session is also %s: %v", code, diagnosisCodes(diagnosis))
		}
	}

	// Records a file of the session still holds, from work in a worktree
	// since removed: the finding names the folder, and its fix adds the
	// worktree back rather than drop anything.
	in = diagnosisHealthy()
	protected(&in)
	last := &in.Kept[0].Log[len(in.Kept[0].Log)-1]
	last.Lacking.Held, last.Lacking.Folders = 4, []string{"/work/app-topic"}
	finding = diagnosisFinding(t, DiagnoseSegments(in), "not-replaced")
	if finding.Fix != "git worktree add /work/app-topic" || !strings.Contains(finding.What, "from work in /work/app-topic, which is no longer inside one of the repository's worktrees") ||
		!strings.Contains(finding.Why, "the next upload sends them with the rest") || !strings.Contains(finding.Why, "--drop-missing") {
		t.Fatalf("a removed worktree: %+v", finding)
	}

	// Records a file of the session holds that works in a folder that is
	// there: no way back is offered, and the fix gives them up.
	in = diagnosisHealthy()
	protected(&in)
	last = &in.Kept[0].Log[len(in.Kept[0].Log)-1]
	last.Lacking.Held, last.Lacking.Elsewhere = 4, true
	finding = diagnosisFinding(t, DiagnoseSegments(in), "not-replaced")
	if finding.Fix != "cxt segments push claude session-1 --drop-missing" || strings.Contains(finding.Why, "git worktree add") || strings.Contains(finding.Why, "if the tool's files come back") ||
		!strings.Contains(finding.What, "in a file of the session that no longer works inside the repository") {
		t.Fatalf("a folder that is there: %+v", finding)
	}

	// Records that now belong to a session the server refused for a reason
	// another upload meets again: the finding says that session's refusal
	// from its log, does not promise that it will be stored, and its fix
	// gives the records up, the only command there is.
	in = diagnosisHealthy()
	protected(&in)
	last = &in.Kept[0].Log[len(in.Kept[0].Log)-1]
	last.Lacking.Held, last.Lacking.Refused = 4, []string{"claude earlier"}
	in.Kept = append(in.Kept, SessionUploadListing{Provider: ProviderClaude, SessionID: "earlier", Log: []SessionUploadLogEntry{{At: "2031-01-02T03:59:30Z", Report: SegmentPushRefused,
		Reason: "PUT /repos/r/anchored-sessions/claude/earlier: payload_too_large (413): request body exceeds transport limit"}}})
	in.Report.Sessions = append(in.Report.Sessions, SegmentedSession{Provider: ProviderClaude, ID: "earlier", Records: 3, EndedAt: "2031-01-02T03:58:00Z"})
	diagnosis = DiagnoseSegments(in)
	finding = diagnosisFinding(t, diagnosis, "not-replaced")
	if finding.Fix != "cxt segments push claude session-1 --drop-missing" || strings.Contains(finding.Why, "once the server stores") ||
		!strings.Contains(finding.What, "whose report the server refused in this run for a reason another upload meets again") ||
		!strings.Contains(finding.Why, "the last upload of claude earlier from this computer was refused: PUT /repos/r/anchored-sessions/claude/earlier: payload_too_large (413)") {
		t.Fatalf("an owner refused for good: %+v", finding)
	}
	// That session's own finding says the refusal, and names no push that
	// would be refused again.
	if owner := diagnosisFinding(t, diagnosis, "not-on-server"); owner.Fix != "" || owner.Session == nil || owner.Session.SessionID != "earlier" ||
		!strings.Contains(owner.Why, "the server refused its last upload from this computer: PUT /repos/r/anchored-sessions/claude/earlier: payload_too_large (413)") {
		t.Fatalf("the refused owner: %+v", owner)
	}
	// One the server did not store for a reason the next upload puts right:
	// no fix of its own, and what became of that session is said.
	last = &in.Kept[0].Log[len(in.Kept[0].Log)-1]
	last.Lacking.Refused, last.Lacking.Unstored = nil, []string{"claude earlier"}
	in.Kept[1].Log[0].Report, in.Kept[1].Log[0].Reason = SegmentPushKept, "the server keeps the earlier report of this session and its conversation"
	finding = diagnosisFinding(t, DiagnoseSegments(in), "not-replaced")
	if finding.Fix != "" || !strings.Contains(finding.Why, "once the server stores claude earlier") ||
		!strings.Contains(finding.Why, "the last upload of claude earlier from this computer was kept: the server keeps the earlier report") {
		t.Fatalf("an owner not stored: %+v", finding)
	}
	// One stored without its conversation, which the next upload sends.
	in.Kept[1].Log[0].Report, in.Kept[1].Log[0].Reason = SegmentPushStored, ""
	in.Kept[1].Log[0].Content, in.Kept[1].Log[0].ContentReason = SegmentContentNotUploaded, "1 records changed while they were read; the next run uploads the conversation"
	finding = diagnosisFinding(t, DiagnoseSegments(in), "not-replaced")
	if finding.Fix != "" || !strings.Contains(finding.Why, "once the server stores claude earlier") ||
		!strings.Contains(finding.Why, "the last upload of claude earlier from this computer was stored without its conversation: 1 records changed while they were read") {
		t.Fatalf("an owner stored without its conversation: %+v", finding)
	}
	// One removed from the server: no upload sends it, so that is no fix;
	// allowing it again is said as the other way, since it uploads it.
	last.Lacking.Unstored, last.Lacking.Removed = nil, []string{"claude fork"}
	finding = diagnosisFinding(t, DiagnoseSegments(in), "not-replaced")
	if finding.Fix != "cxt segments push claude session-1 --drop-missing" || !strings.Contains(finding.What, "which was removed from the server") ||
		!strings.Contains(finding.Why, "allowing claude fork again (cxt segments allow claude fork) keeps on the server those that belong to it, and uploads it again") {
		t.Fatalf("an owner removed: %+v", finding)
	}

	// A later line that says the server holds the report, unchanged, ends
	// it: the collector found the session as it last sent it.
	in = diagnosisHealthy()
	protected(&in)
	in.Report.Sessions[0].Records = 5
	in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:50Z", Automatic: true, Report: SegmentPushUnchanged})
	for _, code := range diagnosisCodes(DiagnoseSegments(in)) {
		if code == "not-replaced" {
			t.Fatal("a session found unchanged since is said to be kept")
		}
	}

	// Without the server, the last upload is all there is to go by.
	in = diagnosisHealthy()
	protected(&in)
	in.Server, in.ServerError = nil, "synthetic: no network"
	diagnosisFinding(t, DiagnoseSegments(in), "not-replaced")

	// The server holds another report by now, or none: the next upload
	// compares again, and the finding is not made.
	in = diagnosisHealthy()
	protected(&in)
	in.Server.Sessions[0].BodyHash = "sha256:newer"
	for _, code := range diagnosisCodes(DiagnoseSegments(in)) {
		if code == "not-replaced" {
			t.Fatal("a report the server no longer holds is said to be kept")
		}
	}
	in = diagnosisHealthy()
	protected(&in)
	in.Server.Sessions = nil
	for _, code := range diagnosisCodes(DiagnoseSegments(in)) {
		if code == "not-replaced" {
			t.Fatal("a session the server holds no report of is said to be kept")
		}
	}

	// Once a later upload stored the session, as --drop-missing does or
	// once the files came back, there is nothing to say.
	in = diagnosisHealthy()
	protected(&in)
	in.Report.Sessions[0].Records = 5
	in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:40Z", Report: SegmentPushStored, Revision: 3, ServerHash: "sha256:server",
		Lacking: RecordsLacking{Records: 4, From: "2031-01-01T10:00:00Z", To: "2031-01-01T11:00:00Z"}})
	if diagnosis := DiagnoseSegments(in); len(diagnosis.Findings) != 0 {
		t.Fatalf("after the report was replaced: %v", diagnosisCodes(diagnosis))
	}
}

// A conversation the last upload could not send is said with the reason the
// log here holds, whether the report went up without it or the server kept
// the earlier one, and with or without the server. What follows from it, a
// server behind and a commit without a summary, is not said besides, as if
// it had another cause. A later upload that sent it ends the finding.
func TestDiagnosisSaysWhyAConversationWasNotUploaded(t *testing.T) {
	sha := strings.Repeat("a", 40)
	reason := ".cxtsecrets is not UTF-8 text, so nothing is uploaded until it is saved as UTF-8"
	kept := SessionUploadLogEntry{At: "2031-01-02T03:59:10Z", Automatic: true, Report: SegmentPushKept, Reason: "the server keeps the earlier report",
		Content: SegmentContentNotUploaded, ContentReason: reason}

	in := diagnosisHealthy()
	in.Kept[0].Log = append(in.Kept[0].Log, kept)
	in.Server.Sessions[0].Records = 3
	in.Server.Summarized[sha] = map[string]bool{}
	diagnosis := DiagnoseSegments(in)
	if codes := diagnosisCodes(diagnosis); len(codes) != 1 || codes[0] != "conversation-not-uploaded" || diagnosis.Problems != 1 {
		t.Fatalf("findings: %v", codes)
	}
	if finding := diagnosis.Findings[0]; finding.Session == nil || finding.Session.SessionID != "session-1" || !strings.HasSuffix(finding.What, reason) {
		t.Fatalf("finding: %+v", finding)
	}
	found := false
	for _, checked := range diagnosis.Checked {
		found = found || checked == "conversations"
	}
	if !found {
		t.Fatalf("conversations are not among what was checked: %v", diagnosis.Checked)
	}

	// Without the server, the log here still says it.
	in.Server, in.ServerError = nil, "server answered 503"
	if codes := diagnosisCodes(DiagnoseSegments(in)); len(codes) != 2 || codes[0] != "conversation-not-uploaded" || codes[1] != "server-not-read" {
		t.Fatalf("without the server: %v", codes)
	}

	// A later upload that sent the conversation ends it; so does one whose
	// records hold no conversation to send.
	for _, later := range []SessionUploadLogEntry{
		{At: "2031-01-02T03:59:20Z", Report: SegmentPushUnchanged, Content: SegmentContentStored},
		{At: "2031-01-02T03:59:20Z", Report: SegmentPushStored, Content: SegmentContentNone},
	} {
		in := diagnosisHealthy()
		in.Kept[0].Log = append(in.Kept[0].Log, kept, later)
		if diagnosis := DiagnoseSegments(in); len(diagnosis.Findings) != 0 {
			t.Fatalf("after %+v: %v", later, diagnosisCodes(diagnosis))
		}
		if !later.EndsWithoutConversation(in.Kept[0].Log[:2]) {
			t.Fatalf("%+v does not end the line before it", later)
		}
	}
	// A line about something else than the report says nothing of it.
	in = diagnosisHealthy()
	in.Server.Sessions[0].Records = 3
	in.Kept[0].Log = append(in.Kept[0].Log, kept, SessionUploadLogEntry{At: "2031-01-02T03:59:20Z", Summaries: 1})
	if codes := diagnosisCodes(DiagnoseSegments(in)); len(codes) != 1 || codes[0] != "conversation-not-uploaded" {
		t.Fatalf("after a line of summaries: %v", codes)
	}
	// A report refused or held back is said by its own finding.
	for _, report := range []SegmentPushState{SegmentPushRefused, SegmentPushProtected} {
		if _, without := LastWithoutConversation([]SessionUploadLogEntry{{Report: report, Content: SegmentContentNotUploaded, ContentReason: reason}}); without {
			t.Fatalf("%s is taken for a conversation not uploaded", report)
		}
	}

	// More than ten such sessions are counted in one finding.
	in = diagnosisHealthy()
	in.Server = nil
	in.Report.Sessions, in.Kept = nil, nil
	for i := 0; i < segmentDiagnosisListLimit+1; i++ {
		id := fmt.Sprintf("many-%02d", i)
		in.Report.Sessions = append(in.Report.Sessions, SegmentedSession{Provider: ProviderClaude, ID: id, Records: 1, EndedAt: "2031-01-02T03:58:00Z"})
		in.Kept = append(in.Kept, SessionUploadListing{Provider: ProviderClaude, SessionID: id, Log: []SessionUploadLogEntry{kept}})
	}
	finding := diagnosisFinding(t, DiagnoseSegments(in), "conversation-not-uploaded")
	if finding.Session != nil || len(finding.Sessions) != segmentDiagnosisListLimit+1 || finding.Fix != "cxt segments push" || !strings.Contains(finding.What, "11 sessions") {
		t.Fatalf("many: %+v", finding)
	}
}

// A commit on origin here that the server has not seen is not yet a problem
// while it came onto origin less than PushReadGrace ago by this computer's
// clock; after that it is.
func TestDiagnosisGivesTheServerTimeToReadAPush(t *testing.T) {
	sha := strings.Repeat("a", 40)
	in := diagnosisHealthy()
	in.Server.Sessions[0].Commits[0].OnRemote = nil
	in.RecentlyOnOrigin = map[string]bool{sha: true}
	diagnosis := DiagnoseSegments(in)
	if codes := diagnosisCodes(diagnosis); len(codes) != 1 || codes[0] != "push-not-read-yet" || diagnosis.Problems != 0 {
		t.Fatalf("a moment after the push: %v, %d problems", codes, diagnosis.Problems)
	}
	if finding := diagnosis.Findings[0]; finding.Commit != sha || finding.Session == nil {
		t.Fatalf("finding: %+v", finding)
	}
	in.RecentlyOnOrigin = nil
	diagnosis = DiagnoseSegments(in)
	if codes := diagnosisCodes(diagnosis); len(codes) != 1 || codes[0] != "push-not-seen" || diagnosis.Problems != 1 {
		t.Fatalf("later: %v, %d problems", codes, diagnosis.Problems)
	}
}

// A session removed from the server is not uploaded, so the conversation its
// last upload could not send is nothing to put right: the doctor says it was
// removed, whether the server says so or, when the server is not read, the
// log of this computer. Once it is allowed again, the conversation counts.
func TestDiagnosisLeavesOutTheConversationOfARemovedSession(t *testing.T) {
	without := SessionUploadLogEntry{At: "2031-01-02T03:59:10Z", Report: SegmentPushStored, ServerHash: "sha256:server",
		Content: SegmentContentNotUploaded, ContentReason: ".cxtsecrets is not UTF-8 text, so nothing is uploaded until it is saved as UTF-8"}
	codes := func(diagnosis SegmentDiagnosis) map[string]bool {
		found := map[string]bool{}
		for _, finding := range diagnosis.Findings {
			found[finding.Code] = true
		}
		return found
	}

	in := diagnosisHealthy()
	in.Kept[0].Log = append(in.Kept[0].Log, without, SessionUploadLogEntry{At: "2031-01-02T03:59:20Z", Action: SessionActionRemoved})
	in.Server.Sessions = nil
	in.Server.Removed = []AnchoredSessionRemoval{{Provider: ProviderClaude, SessionID: "session-1", RemovedAt: "2031-01-02T03:59:20Z", ByYou: true}}
	found := codes(DiagnoseSegments(in))
	if found["conversation-not-uploaded"] || !found["removed"] {
		t.Fatalf("removed on the server: findings %v, want removed and no conversation-not-uploaded", found)
	}

	in.Server, in.ServerError = nil, "server answered 503"
	in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:30Z", Action: SessionActionNotSent, Reason: "you removed it"})
	if found := codes(DiagnoseSegments(in)); found["conversation-not-uploaded"] {
		t.Fatalf("removed by the log, server not read: findings %v, want no conversation-not-uploaded", found)
	}

	in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:40Z", Action: SessionActionAllowedAgain})
	if found := codes(DiagnoseSegments(in)); !found["conversation-not-uploaded"] {
		t.Fatalf("allowed again: findings %v, want conversation-not-uploaded", found)
	}
}

func TestDiagnosisLeavesOutAKeptUploadThatLackedNothing(t *testing.T) {
	in := diagnosisHealthy()
	in.Kept[0].Log = append(in.Kept[0].Log, SessionUploadLogEntry{At: "2031-01-02T03:59:10Z", Report: SegmentPushKept, Reason: "the server keeps the earlier report",
		Content: SegmentContentNotUploaded, ContentReason: ".cxtsecrets is not UTF-8 text, so nothing is uploaded until it is saved as UTF-8"})
	for _, finding := range DiagnoseSegments(in).Findings {
		if finding.Code == "conversation-not-uploaded" || finding.Code == "server-behind" {
			t.Fatalf("the server holds every record: finding %s %q, want none", finding.Code, finding.What)
		}
	}

	in.Server, in.ServerError = nil, "server answered 503"
	found := false
	for _, finding := range DiagnoseSegments(in).Findings {
		found = found || finding.Code == "conversation-not-uploaded"
	}
	if !found {
		t.Fatal("server not read: want conversation-not-uploaded, for nothing says the server holds every record")
	}
}

// A removed session is said as removed, not as records the tools no longer
// hold, after its folder moved and its records are no longer where they were.
func TestDiagnosisSaysARemovedSessionWhoseRecordsMovedAsRemoved(t *testing.T) {
	in := diagnosisHealthy()
	in.Kept = append(in.Kept, SessionUploadListing{Provider: ProviderClaude, SessionID: "moved", ReportKept: true})
	in.Server.Removed = []AnchoredSessionRemoval{{Provider: ProviderClaude, SessionID: "moved", RemovedAt: "2031-01-02T03:00:00Z", ByYou: true}}
	diagnosis := DiagnoseSegments(in)
	for _, finding := range diagnosis.Findings {
		if finding.Code == "records-gone" || finding.Code == "only-in-copy" {
			t.Fatalf("a removed session was said as %s: %+v", finding.Code, diagnosis.Findings)
		}
	}
	if finding := diagnosisFinding(t, diagnosis, "removed"); finding.Session == nil || finding.Session.SessionID != "moved" {
		t.Fatalf("the removal: %+v", finding)
	}
}
