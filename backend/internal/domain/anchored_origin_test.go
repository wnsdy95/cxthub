package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

const anchoredTestCloudSession = "https://claude.ai/code/session_01Synthetic"

// anchoredOriginBody is the test report with where each part was worked and
// the session its first commit names.
func anchoredOriginBody() AnchoredSessionBody {
	body := anchoredTestBody()
	body.Segments[0].Origin = &AnchoredOrigin{Kind: AnchoredOriginCloud, Session: anchoredTestCloudSession}
	body.Segments[0].Commits[0].Session = anchoredTestCloudSession
	body.Segments[1].Origin = &AnchoredOrigin{Kind: AnchoredOriginLocal, Computer: "workstation"}
	body.Uncommitted.Origin = &AnchoredOrigin{Kind: AnchoredOriginCodex, Computer: "workstation"}
	return body
}

func TestAnchoredSessionBodyValidatesWhereItWasWorked(t *testing.T) {
	if err := anchoredOriginBody().Validate(); err != nil {
		t.Fatalf("a report that says where it was worked was rejected: %v", err)
	}
	unknown := anchoredTestBody()
	unknown.Segments[0].Origin = &AnchoredOrigin{Kind: AnchoredOriginUnknown}
	if err := unknown.Validate(); err != nil {
		t.Fatalf("an unknown place was rejected: %v", err)
	}
	for name, mutate := range map[string]func(*AnchoredSessionBody){
		"an unknown kind":                  func(b *AnchoredSessionBody) { b.Segments[0].Origin.Kind = "laptop" },
		"no kind":                          func(b *AnchoredSessionBody) { b.Uncommitted.Origin.Kind = "" },
		"a session for a local part":       func(b *AnchoredSessionBody) { b.Segments[1].Origin.Session = anchoredTestCloudSession },
		"a session that is not an address": func(b *AnchoredSessionBody) { b.Segments[0].Origin.Session = "https://example.test/x" },
		"a session with more after it":     func(b *AnchoredSessionBody) { b.Segments[0].Origin.Session = anchoredTestCloudSession + "/x" },
		"a computer for a cloud part":      func(b *AnchoredSessionBody) { b.Segments[0].Origin.Computer = "container" },
		"a computer for an unknown part": func(b *AnchoredSessionBody) {
			b.Segments[1].Origin.Kind = AnchoredOriginUnknown
		},
		"a computer that is not plain text":  func(b *AnchoredSessionBody) { b.Uncommitted.Origin.Computer = "work\nstation" },
		"an oversized computer":              func(b *AnchoredSessionBody) { b.Uncommitted.Origin.Computer = strings.Repeat("w", 257) },
		"a commit that names another link":   func(b *AnchoredSessionBody) { b.Segments[0].Commits[0].Session = "https://example.test/session_01A" },
		"a commit that names a bare session": func(b *AnchoredSessionBody) { b.Segments[0].Commits[0].Session = "session_01Synthetic" },
	} {
		body := anchoredOriginBody()
		mutate(&body)
		if err := body.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A report from before these fields keeps its hash: nothing new is
	// written into it.
	before := anchoredTestBody()
	encoded, err := json.Marshal(before.Canonical())
	if err != nil || strings.Contains(string(encoded), "origin") || strings.Contains(string(encoded), `"session"`) {
		t.Fatalf("a report from before origins: %s %v", encoded, err)
	}
	// The stored form does not share the report's origins.
	body := anchoredOriginBody()
	canonical := body.Canonical()
	canonical.Segments[0].Origin.Kind, canonical.Uncommitted.Origin.Computer = AnchoredOriginUnknown, ""
	if body.Segments[0].Origin.Kind != AnchoredOriginCloud || body.Uncommitted.Origin.Computer != "workstation" {
		t.Fatal("the canonical form shares the report's origins")
	}
}

// The uploader reads everything; another account reads where each open part
// was worked and the session its commits name, never the computer's name,
// and nothing of a part that is not open.
func TestWhereASessionWasWorkedAsEachReaderReadsIt(t *testing.T) {
	session := AnchoredSession{Provider: ProviderClaude, SessionID: "s1", Uploader: "member-a", Body: anchoredOriginBody()}
	own := session.Summary()
	if own.Commits[0].Session != anchoredTestCloudSession || *own.Commits[0].Origin != (AnchoredOrigin{Kind: AnchoredOriginCloud, Session: anchoredTestCloudSession}) ||
		*own.Commits[1].Origin != (AnchoredOrigin{Kind: AnchoredOriginLocal, Computer: "workstation"}) ||
		*own.Uncommitted.Origin != (AnchoredOrigin{Kind: AnchoredOriginCodex, Computer: "workstation"}) {
		t.Fatalf("the uploader's summary: %+v %+v", own.Commits, own.Uncommitted)
	}
	// The first segment and the whole uncommitted part are open.
	open := []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 1}, {FirstOrdinal: 4, LastOrdinal: 5}}
	view, ok := session.OpenView(open)
	if !ok {
		t.Fatal("nothing is open")
	}
	if got := view.Body.Segments[0]; *got.Origin != (AnchoredOrigin{Kind: AnchoredOriginCloud, Session: anchoredTestCloudSession}) || got.Commits[0].Session != anchoredTestCloudSession {
		t.Errorf("an open cloud segment: %+v", got)
	}
	if got := view.Body.Segments[1]; !got.Hidden || got.Origin != nil {
		t.Errorf("a segment that is not open: %+v", got)
	}
	if got := view.Body.Uncommitted; got == nil || *got.Origin != (AnchoredOrigin{Kind: AnchoredOriginCodex}) {
		t.Errorf("the open uncommitted part: %+v", got)
	}
	if session.Body.Uncommitted.Origin.Computer != "workstation" {
		t.Fatal("the view changed the report")
	}
	shared, ok := session.OpenSummary(open)
	if !ok || len(shared.Commits) != 1 || shared.Commits[0].Session != anchoredTestCloudSession ||
		*shared.Commits[0].Origin != (AnchoredOrigin{Kind: AnchoredOriginCloud, Session: anchoredTestCloudSession}) ||
		*shared.Uncommitted.Origin != (AnchoredOrigin{Kind: AnchoredOriginCodex}) {
		t.Fatalf("another account's summary: %+v", shared)
	}
	encoded, _ := json.Marshal(shared)
	if strings.Contains(string(encoded), "workstation") {
		t.Fatalf("another account read the computer's name: %s", encoded)
	}
	encoded, _ = json.Marshal(view)
	if strings.Contains(string(encoded), "workstation") {
		t.Fatalf("another account read the computer's name: %s", encoded)
	}
}

// Another account reads a part's cloud session only where the part's own
// commit names that session, and nothing of where a part open only in part
// was worked: it is read from all the part's records.
func TestAnotherAccountReadsTheCloudSessionOnlyWhereACommitNamesIt(t *testing.T) {
	body := anchoredOriginBody()
	body.Segments[0].Commits[0].Session = "https://claude.ai/code/session_01Other"
	body.Uncommitted.Origin = &AnchoredOrigin{Kind: AnchoredOriginCloud, Session: anchoredTestCloudSession}
	session := AnchoredSession{Provider: ProviderClaude, SessionID: "s1", Uploader: "member-a", Body: body}
	whole := []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 5}}
	view, ok := session.OpenView(whole)
	if !ok {
		t.Fatal("nothing is open")
	}
	if got := *view.Body.Segments[0].Origin; got != (AnchoredOrigin{Kind: AnchoredOriginCloud}) {
		t.Errorf("a segment whose commit names another session: %+v", got)
	}
	if got := *view.Body.Uncommitted.Origin; got != (AnchoredOrigin{Kind: AnchoredOriginCloud}) {
		t.Errorf("the part after the last commit, open as a whole: %+v", got)
	}
	partly := []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 4}}
	view, ok = session.OpenView(partly)
	if !ok || !view.Body.Uncommitted.Partial || view.Body.Uncommitted.Origin != nil {
		t.Errorf("a part open in part: %+v", view.Body.Uncommitted)
	}
	if session.Body.Segments[0].Origin.Session != anchoredTestCloudSession || session.Body.Uncommitted.Origin.Session != anchoredTestCloudSession {
		t.Fatal("the view changed the report")
	}
}
