package domain

import (
	"strings"
	"testing"
)

// A range is where its last record that says so was written; Codex is
// Codex, and a range none of whose records says is unknown.
func TestSessionOriginOfReadsOnlyWhatTheRecordsSay(t *testing.T) {
	for name, c := range map[string]struct {
		provider ProviderKind
		records  []SessionOrigin
		want     SessionOrigin
	}{
		"cloud":                  {ProviderClaude, []SessionOrigin{SessionOriginCloud, SessionOriginCloud}, SessionOriginCloud},
		"local":                  {ProviderClaude, []SessionOrigin{"", SessionOriginLocal}, SessionOriginLocal},
		"the last that says":     {ProviderClaude, []SessionOrigin{SessionOriginLocal, SessionOriginCloud, ""}, SessionOriginCloud},
		"none says":              {ProviderClaude, []SessionOrigin{"", ""}, SessionOriginUnknown},
		"no records":             {ProviderClaude, nil, SessionOriginUnknown},
		"codex whatever it says": {ProviderCodex, []SessionOrigin{SessionOriginCloud}, SessionOriginCodex},
	} {
		if got := SessionOriginOf(c.provider, c.records); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Only an address of a Claude Code session on the web is ever a link, and a
// commit whose trailers name two sessions names none.
func TestCloudSessionLinks(t *testing.T) {
	link := "https://claude.ai/code/session_01Synthetic"
	for value, want := range map[string]string{
		link:             link,
		" " + link + " ": link,
		"http://claude.ai/code/session_01Synthetic":    "",
		"https://claude.ai/code/session_01Synthetic/x": "",
		"https://claude.ai/code/session_":              "",
		"https://example.test/code/session_01A":        "",
		"https://claude.ai/code/session_01A?x=1":       "",
		"session_01Synthetic":                          "",
	} {
		if got := CloudSessionLink(value); got != want {
			t.Errorf("CloudSessionLink(%q) = %q, want %q", value, got, want)
		}
	}
	other := "https://claude.ai/code/session_01Other"
	for trailers, want := range map[string]string{
		"":                       link[:0],
		link:                     link,
		link + "\x1e" + link:     link,
		link + "\x1e" + other:    "",
		"not a link\x1e" + link:  link,
		strings.Repeat("x", 300): "",
	} {
		if got := CommitSessionLink(trailers); got != want {
			t.Errorf("CommitSessionLink(%q) = %q, want %q", trailers, got, want)
		}
	}
	for id, want := range map[string]string{
		"cse_01Synthetic": link,
		"01Synthetic":     "",
		"cse_":            "",
		"cse_01/x":        "",
	} {
		if got := CloudSessionLinkFromRemoteID(id); got != want {
			t.Errorf("CloudSessionLinkFromRemoteID(%q) = %q, want %q", id, got, want)
		}
	}
}

// Each segment and the uncommitted part go with where they were worked. The
// cloud session's address goes only with that session and the sessions it
// spawned; the computer's name only with local and Codex parts, and only
// when the run was given it.
func TestBuildAnchoredUploadPlanSaysWhereEachRangeWasWorked(t *testing.T) {
	sha := strings.Repeat("a", 40)
	link := "https://claude.ai/code/session_01Synthetic"
	report := SegmentReport{Sessions: []SegmentedSession{
		{Provider: ProviderClaude, ID: "here", Scope: SessionScopeFolder, Segments: []SessionSegment{
			{SegmentRange: SegmentRange{First: "h1", Last: "h2", Records: 2, Origin: SessionOriginCloud}, Commits: []SegmentCommitLink{{SHA: sha, Rule: SegmentLinkPrintedNumber}}},
		}, Uncommitted: &UncommittedPart{SegmentRange: SegmentRange{First: "h3", Last: "h3", Records: 1, Origin: SessionOriginCloud}}},
		{Provider: ProviderClaude, ID: "child", Sub: true, Parent: "here", Scope: SessionScopeFolder, Segments: []SessionSegment{
			{SegmentRange: SegmentRange{First: "c1", Last: "c1", Records: 1, Origin: SessionOriginCloud}},
		}},
		{Provider: ProviderClaude, ID: "elsewhere", Scope: SessionScopeFolder, Segments: []SessionSegment{
			{SegmentRange: SegmentRange{First: "e1", Last: "e1", Records: 1, Origin: SessionOriginCloud}},
			{SegmentRange: SegmentRange{First: "e2", Last: "e2", Records: 1, Origin: SessionOriginLocal}},
			{SegmentRange: SegmentRange{First: "e3", Last: "e3", Records: 1, Origin: SessionOriginUnknown}},
		}},
		{Provider: ProviderCodex, ID: "thread", Scope: SessionScopeFolder, Segments: []SessionSegment{
			{SegmentRange: SegmentRange{First: "t1", Last: "t1", Records: 1, Origin: SessionOriginCodex}},
		}},
	}}
	commits := []RecordedCommit{{SHA: sha, Session: "https://claude.ai/code/session_01Maker"}}
	place := UploadingPlace{CloudSession: link, SessionID: "here", Computer: "workstation"}
	uploads := BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", place).Uploads
	origin := func(session, segment int) AnchoredOrigin { return *uploads[session].Body.Segments[segment].Origin }
	if got := origin(0, 0); got != (AnchoredOrigin{Kind: SessionOriginCloud, Session: link}) {
		t.Errorf("the session the run is part of: %+v", got)
	}
	if got := *uploads[0].Body.Uncommitted.Origin; got != (AnchoredOrigin{Kind: SessionOriginCloud, Session: link}) {
		t.Errorf("its uncommitted part: %+v", got)
	}
	if got := uploads[0].Body.Segments[0].Commits[0].Session; got != "https://claude.ai/code/session_01Maker" {
		t.Errorf("the commit's own session: %q", got)
	}
	if got := origin(1, 0); got != (AnchoredOrigin{Kind: SessionOriginCloud, Session: link}) {
		t.Errorf("a session it spawned: %+v", got)
	}
	if got := origin(2, 0); got != (AnchoredOrigin{Kind: SessionOriginCloud}) {
		t.Errorf("another cloud session: %+v", got)
	}
	if got := origin(2, 1); got != (AnchoredOrigin{Kind: SessionOriginLocal, Computer: "workstation"}) {
		t.Errorf("a local segment: %+v", got)
	}
	if got := origin(2, 2); got != (AnchoredOrigin{Kind: SessionOriginUnknown}) {
		t.Errorf("an unknown segment: %+v", got)
	}
	if got := origin(3, 0); got != (AnchoredOrigin{Kind: SessionOriginCodex, Computer: "workstation"}) {
		t.Errorf("a Codex segment: %+v", got)
	}
	// Without the user's choice the computer's name is never sent.
	place.Computer = ""
	for _, upload := range BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", place).Uploads {
		for _, segment := range upload.Body.Segments {
			if segment.Origin.Computer != "" {
				t.Errorf("%s: the computer's name was sent", upload.SessionID)
			}
		}
	}
	// A run that knows nothing says only the kind.
	if got := *BuildAnchoredUploadPlan(report, commits, sameSubject, "laptop", UploadingPlace{}).Uploads[0].Body.Segments[0].Origin; got != (AnchoredOrigin{Kind: SessionOriginCloud}) {
		t.Errorf("a run that knows nothing: %+v", got)
	}
	// A report from before origins sends none.
	report.Sessions[0].Segments[0].Origin, report.Sessions[0].Uncommitted.Origin = "", ""
	body := BuildAnchoredUploadPlan(report, nil, sameSubject, "laptop", place).Uploads[0].Body
	if body.Segments[0].Origin != nil || body.Uncommitted.Origin != nil || body.NamesOrigin() {
		t.Errorf("a report without origins: %+v", body)
	}
}
