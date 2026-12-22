package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// anchoredSearchDoc stores a content document whose events say the texts.
func anchoredSearchDoc(t *testing.T, fixture *remoteGitTestFixture, texts ...string) domain.ContentHash {
	t.Helper()
	return anchoredConversationDoc(t, fixture, 0, texts...)
}

// anchoredConversationParts stores a conversation of one message for each
// text as documents of the given sizes, one after another, and returns them
// as the parts of a report's content.
func anchoredConversationParts(t *testing.T, fixture *remoteGitTestFixture, texts []string, sizes ...int) *domain.AnchoredContent {
	t.Helper()
	content := &domain.AnchoredContent{Events: len(texts)}
	first := 0
	for _, size := range sizes {
		content.Parts = append(content.Parts, domain.AnchoredContentPart{Doc: anchoredConversationDoc(t, fixture, first, texts[first:first+size]...), Events: size})
		first += size
	}
	if first != len(texts) {
		t.Fatalf("the sizes hold %d events, the conversation has %d", first, len(texts))
	}
	return content
}

// anchoredConversationDoc stores a document of one message for each text;
// the first message is the one at position first of its conversation.
func anchoredConversationDoc(t *testing.T, fixture *remoteGitTestFixture, first int, texts ...string) domain.ContentHash {
	t.Helper()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index, text := range texts {
		role := domain.Role("user")
		if (first+index)%2 == 1 {
			role = "assistant"
		}
		doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: first + index, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := fixture.storage.PutDoc(systemTestContext(), fixture.repo, doc); err != nil {
		t.Fatal(err)
	}
	return doc.Hash
}

// anchoredSearchKinds lists the hits as "kind:what", sorted.
func anchoredSearchKinds(result domain.AnchoredSearchResult) []string {
	listed := []string{}
	for _, hit := range result.Hits {
		what := hit.Title
		switch hit.Kind {
		case domain.AnchoredHitSegment:
			what = hit.Snippet
		case domain.AnchoredHitNote:
			what = hit.Snippet
		}
		listed = append(listed, hit.Kind+":"+what)
	}
	sort.Strings(listed)
	return listed
}

// One query is looked for in pull requests, branches, commits, conversations
// and notes, and a reader is answered only from what that reader may read.
// A conversation kept in several documents is searched as the same
// conversation kept in one.
func TestSearchFindsWhatTheReaderMayRead(t *testing.T) {
	for name, sizes := range map[string][]int{"in one document": {5}, "in three documents": {2, 1, 2}, "a document for each event": {1, 1, 1, 1, 1}} {
		t.Run(name, func(t *testing.T) { searchFindsWhatTheReaderMayRead(t, sizes) })
	}
}

func searchFindsWhatTheReaderMayRead(t *testing.T, sizes []int) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	pushed, local := provider.chain(1, ""), anchoredTestSHA("b")
	commit := provider.commits[pushed]
	commit.Subject = "Add the Parser"
	provider.commits[pushed] = commit
	provider.heads["main"], provider.heads["parser-work"] = pushed, pushed
	provider.pull(7, 60, pushed, pushed)
	pull := provider.pulls[7]
	pull.Title = "Parser fixes"
	provider.pulls[7] = pull
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	texts := []string{"Plan the parser.", "The parser is committed.", "A hidden parser idea.", "Nothing here.", "Parser leftovers."}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 5, Machine: "laptop",
		Content: anchoredConversationParts(t, fixture, texts, sizes...),
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
				Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Add the Parser"}}},
			{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 2, Events: 2},
				Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Parser rework"}}},
		},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m5", Last: "m5", FirstOrdinal: 4, LastOrdinal: 4, FirstEvent: 4, Events: 1},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	for target, text := range map[domain.AnchoredNoteTarget]string{
		{Kind: domain.AnchoredNoteCommit, Commit: pushed}:                       "The parser was reviewed.",
		{Kind: domain.AnchoredNoteWorktree, Worktree: "app", Machine: "laptop"}: "Parser scratch.",
	} {
		if _, err := service.CreateAnchoredNote(alice, repo, target, text); err != nil {
			t.Fatal(err)
		}
	}

	// The uploader finds everything; one session gives at most three hits.
	own, err := service.SearchAnchored(alice, repo, "  PARSER ")
	if err != nil {
		t.Fatal(err)
	}
	wantOwn := []string{
		"branch:parser-work", "commit:Add the Parser", "commit:Parser rework", "note:Parser scratch.", "note:The parser was reviewed.", "pull:Parser fixes",
		"segment:A hidden parser idea.", "segment:Plan the parser.", "segment:The parser is committed.",
	}
	if got := anchoredSearchKinds(own); strings.Join(got, "|") != strings.Join(wantOwn, "|") || !own.Truncated {
		t.Fatalf("what the uploader finds: %v truncated=%v", got, own.Truncated)
	}
	for _, hit := range own.Hits {
		switch {
		case hit.Kind == domain.AnchoredHitSegment && (hit.Provider != domain.ProviderClaude || hit.SessionID != "session-1" || hit.Event == nil):
			t.Fatalf("a conversation hit does not say where it is: %+v", hit)
		// The event is numbered by its place in the conversation, whichever document holds it.
		case hit.Kind == domain.AnchoredHitSegment && (*hit.Event < 0 || *hit.Event >= len(texts) || texts[*hit.Event] != hit.Snippet):
			t.Fatalf("a conversation hit names another event than the one it shows: %+v", hit)
		case hit.Kind == domain.AnchoredHitSegment && strings.HasPrefix(hit.Snippet, "A hidden") && (hit.SegmentNo != 2 || hit.Rest || hit.Title != "user"):
			t.Fatalf("the hit of the second segment: %+v", hit)
		case hit.Kind == domain.AnchoredHitPull && (hit.Pull != 7 || hit.Branch != "topic-7"):
			t.Fatalf("the pull request hit: %+v", hit)
		case hit.Kind == domain.AnchoredHitNote && (hit.NoteID == "" || hit.Target == nil):
			t.Fatalf("a note hit does not say what it is about: %+v", hit)
		}
	}
	if rest, err := service.SearchAnchored(alice, repo, "leftovers"); err != nil || len(rest.Hits) != 1 || !rest.Hits[0].Rest || rest.Hits[0].SegmentNo != 0 || rest.Truncated {
		t.Fatalf("a hit in the part after the last commit: %+v %v", rest, err)
	}

	// Anyone else finds what is pushed: not the local commit, not the second
	// segment, not the part after the last commit, not the worktree's note.
	wantOpen := []string{"branch:parser-work", "commit:Add the Parser", "note:The parser was reviewed.", "pull:Parser fixes", "segment:Plan the parser.", "segment:The parser is committed."}
	for name, reader := range map[string]context.Context{"another member": bob, "a reader without an account": visitor} {
		found, err := service.SearchAnchored(reader, repo, "parser")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := anchoredSearchKinds(found); strings.Join(got, "|") != strings.Join(wantOpen, "|") || found.Truncated {
			t.Fatalf("what %s finds: %v truncated=%v", name, got, found.Truncated)
		}
		for _, query := range []string{"hidden", "leftovers", "rework", "scratch"} {
			if found, err := service.SearchAnchored(reader, repo, query); err != nil || len(found.Hits) != 0 {
				t.Fatalf("%s found %q, which is not pushed: %+v %v", name, query, found.Hits, err)
			}
		}
	}

	if _, err := service.SearchAnchored(alice, repo, "p"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a one-letter query: %v", err)
	}
	if _, err := service.SearchAnchored(systemTestContext(), repo, "parser"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a search by the server itself: %v", err)
	}
	// Two letters search no conversation: no index serves them.
	if short, err := service.SearchAnchored(alice, repo, "pa"); err != nil || !short.Truncated {
		t.Fatalf("a two-letter query: %+v %v", short, err)
	} else {
		for _, hit := range short.Hits {
			if hit.Kind == domain.AnchoredHitSegment {
				t.Fatalf("a two-letter query searched a conversation: %+v", hit)
			}
		}
	}
	// One search at a time for each person: the next one waits for it.
	actor, _ := inbound.RepositoryActor(alice)
	leave, err := service.searchTurns.enter(alice, actor)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(20*time.Millisecond, leave)
	if _, err := service.SearchAnchored(alice, repo, "parser"); err != nil {
		t.Fatalf("a search while another ran: %v", err)
	}
}

// Commits that only reports name come newest first, whatever the order of the
// sessions, and the limit keeps the newest: a report names its commits oldest
// first. A commit without a time comes last.
func TestSearchListsTheNewestCommitsOfReportsFirst(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, repo, alice := fixture.service, fixture.repo, anchoredActor("member-a")
	began := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	perSession := domain.AnchoredSearchKindLimit*3/4 + 1
	named := func(no int, dated bool) domain.AnchoredCommit {
		commit := domain.AnchoredCommit{SHA: fmt.Sprintf("%040x", no+1), Rule: domain.AnchoredLinkPrintedNumber, Subject: fmt.Sprintf("Parser step %03d", no)}
		if dated {
			at := began.Add(time.Duration(no) * time.Minute)
			commit.CreatedAt = &at
		}
		return commit
	}
	put := func(id string, commits ...domain.AnchoredCommit) {
		t.Helper()
		body := domain.AnchoredSessionBody{
			RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 1, Machine: "laptop",
			Content:  anchoredConversationParts(t, fixture, []string{"Go on."}, 1),
			Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m1", FirstOrdinal: 0, LastOrdinal: 0, FirstEvent: 0, Events: 1}, Commits: commits}},
		}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); err != nil {
			t.Fatal(err)
		}
	}
	// The two sessions' commits interleave, and both name the newest one:
	// the first without its time.
	last := 2 * perSession
	even, odd := []domain.AnchoredCommit{}, []domain.AnchoredCommit{}
	for no := 0; no < last; no += 2 {
		even, odd = append(even, named(no, true)), append(odd, named(no+1, true))
	}
	put("session-1", append(even, named(last, false))...)
	put("session-2", append(odd, named(last, true))...)

	subjects := func(query string) ([]string, bool) {
		t.Helper()
		found, err := service.SearchAnchored(alice, repo, query)
		if err != nil {
			t.Fatal(err)
		}
		listed := []string{}
		for _, hit := range found.Hits {
			if hit.Kind == domain.AnchoredHitCommit {
				listed = append(listed, hit.Title)
			}
		}
		return listed, found.Truncated
	}
	want := []string{}
	for no := last; len(want) < domain.AnchoredSearchKindLimit; no-- {
		want = append(want, fmt.Sprintf("Parser step %03d", no))
	}
	if got, cut := subjects("parser step"); strings.Join(got, "|") != strings.Join(want, "|") || !cut {
		t.Fatalf("the newest commits: %v cut=%v", got, cut)
	}

	put("session-3", named(900, false), named(901, true), named(902, false))
	if got, cut := subjects("step 90"); strings.Join(got, "|") != "Parser step 901|Parser step 902|Parser step 900" || cut {
		t.Fatalf("commits without a time: %v cut=%v", got, cut)
	}
}

// A conversation hit is titled by who said the message: another agent, the
// coding tool, or the speaker's role. The marks decide; a user message
// without them, as a CLI converted it before it read them, is read by the
// shared text rules.
func TestSearchHitSaysWhetherAnAgentOrTheToolSaidIt(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, repo := fixture.service, fixture.repo
	alice := anchoredActor("member-a")
	events := []domain.CIREvent{
		{Kind: domain.EventMessage, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "Fix the widget parser."}}},
		{Kind: domain.EventMessage, Role: domain.RoleAssistant, Blocks: []domain.ContentBlock{{Type: "text", Text: "The widget parser is fixed."}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, AgentMessage: true, AgentAuthor: "a1", Blocks: []domain.ContentBlock{{Type: "text", Text: "Report: the widget tests pass."}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, AgentMessage: true, AgentAuthor: "harness:claude-code", Blocks: []domain.ContentBlock{{Type: "text", Text: "Base directory for the widget skill."}}},
		{Kind: domain.EventMessage, Role: domain.RoleSystem, Blocks: []domain.ContentBlock{{Type: "text", Text: "Widget approval mode changed."}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "<task-notification>\n<summary>Widget build finished</summary>\n</task-notification>"}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "Another Claude session sent a message:\n<agent-message from=\"a2\">\nWidget docs written."}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, AgentMessage: true, AgentAuthor: "parent-session", AgentRecipient: "a3", Blocks: []domain.ContentBlock{{Type: "text", Text: "Review the widget parser."}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text",
			Text: "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. The widget lexer was split."}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text",
			Text: "[cxt] This session was resumed from a branch context seed. 12 events were omitted.\n\nThe widget scanner was rewritten."}}},
	}
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = domain.CIRVersionV2, "claude"
	for index := range events {
		events[index].Seq = index
	}
	doc.CIR.Events = events
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := fixture.storage.PutDoc(systemTestContext(), repo, doc); err != nil {
		t.Fatal(err)
	}
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: len(events),
		Content: &domain.AnchoredContent{Events: len(events), Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: len(events)}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m0", Last: "m9", FirstOrdinal: 0, LastOrdinal: len(events) - 1, FirstEvent: 0, Events: len(events)},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-w", body); err != nil {
		t.Fatal(err)
	}
	want := map[int]string{0: "user", 1: "assistant", 2: "agent", 3: "notice", 4: "notice", 5: "notice", 6: "agent", 7: "agent", 8: "summary", 9: "summary"}
	got := map[int]string{}
	for _, query := range []string{"fix the widget", "the widget parser is", "widget tests", "widget skill", "widget approval", "widget build", "widget docs", "review the widget", "widget lexer", "widget scanner"} {
		found, err := service.SearchAnchored(alice, repo, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range found.Hits {
			if hit.Kind == domain.AnchoredHitSegment && hit.Event != nil {
				got[*hit.Event] = hit.Title
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hit titles by event:\n got %v\nwant %v", got, want)
	}
}

// In a Claude sub-session converted before the marks were read, what is on
// the user's side and is not the tool's notice is the parent's request or
// message, as the web shows it. A Codex sub-session is read as it is.
func TestSearchHitInASubSessionTakesItsUserSideForTheParent(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, repo := fixture.service, fixture.repo
	alice := anchoredActor("member-a")
	put := func(provider domain.ProviderKind, sessionID string, events []domain.CIREvent) {
		t.Helper()
		doc := domain.SessionDoc{CIR: domain.CIRDocument{Events: events}}
		doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = domain.CIRVersionV1, provider
		for index := range doc.CIR.Events {
			doc.CIR.Events[index].Seq = index
		}
		raw, err := domain.CanonicalBytes(doc.CIR)
		if err != nil {
			t.Fatal(err)
		}
		doc.Hash = domain.HashContent(raw)
		if _, err := fixture.storage.PutDoc(systemTestContext(), repo, doc); err != nil {
			t.Fatal(err)
		}
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: len(events), Sub: true, Parent: "session-parent",
			Spawn:   &domain.AnchoredSpawn{AtRecord: "m1", AtOrdinal: 0, Rule: domain.AnchoredSpawnStartTime},
			Content: &domain.AnchoredContent{Events: len(events), Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: len(events)}}},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s0", Last: fmt.Sprintf("s%d", len(events)-1), FirstOrdinal: 0, LastOrdinal: len(events) - 1, FirstEvent: 0, Events: len(events)},
				Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
		if _, err := service.PutAnchoredSession(alice, repo, provider, sessionID, body); err != nil {
			t.Fatal(err)
		}
	}
	text := func(role domain.Role, value string) domain.CIREvent {
		return domain.CIREvent{Kind: domain.EventMessage, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: value}}}
	}
	put(domain.ProviderClaude, "child-claude", []domain.CIREvent{
		text(domain.RoleUser, "Review the gizmo parser."),
		text(domain.RoleUser, "[Request interrupted by user] Gizmo stop."),
		text(domain.RoleAssistant, "The gizmo parser is reviewed."),
		{Kind: domain.EventMessage, Role: domain.RoleUser, CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text",
			Text: "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. The gizmo tokens were counted."}}},
		{Kind: domain.EventMessage, Role: domain.RoleUser, CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text",
			Text: "[cxt seed] Branch-switch context: main -> topic\n\nThe gizmo cache was dropped."}}},
	})
	put(domain.ProviderCodex, "child-codex", []domain.CIREvent{text(domain.RoleUser, "Review the gizmo lexer.")})
	got := map[string]string{}
	for _, query := range []string{"review the gizmo", "gizmo stop", "gizmo parser is", "gizmo tokens", "gizmo cache"} {
		found, err := service.SearchAnchored(alice, repo, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range found.Hits {
			if hit.Kind == domain.AnchoredHitSegment && hit.Event != nil {
				got[fmt.Sprintf("%s/%d", hit.SessionID, *hit.Event)] = hit.Title
			}
		}
	}
	want := map[string]string{"child-claude/0": "agent", "child-claude/1": "notice", "child-claude/2": "assistant", "child-claude/3": "summary", "child-claude/4": "summary", "child-codex/0": "user"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hit titles:\n got %v\nwant %v", got, want)
	}
}

// A conversation hit is dated by when its message was recorded, not by the
// end of the whole session; a message that says no time is dated by the end
// of the part it is in.
func TestSearchHitIsDatedByItsMessage(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, repo := fixture.service, fixture.repo
	alice := anchoredActor("member-a")
	events := []domain.CIREvent{
		{Kind: domain.EventMessage, Role: domain.RoleUser, TS: "2031-01-02T03:04:05Z", Blocks: []domain.ContentBlock{{Type: "text", Text: "Fix the gadget parser."}}},
		{Kind: domain.EventMessage, Role: domain.RoleAssistant, Blocks: []domain.ContentBlock{{Type: "text", Text: "The gadget lexer is split."}}},
	}
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = domain.CIRVersionV2, "claude"
	for index := range events {
		events[index].Seq = index
	}
	doc.CIR.Events = events
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := fixture.storage.PutDoc(systemTestContext(), repo, doc); err != nil {
		t.Fatal(err)
	}
	partEnd := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	sessionEnd := time.Date(2031, 2, 1, 0, 0, 0, 0, time.UTC)
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: len(events), EndedAt: &sessionEnd,
		Content: &domain.AnchoredContent{Events: len(events), Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: len(events)}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m0", Last: "m1", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: len(events), EndedAt: &partEnd},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-t", body); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]time.Time{"gadget parser": time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC), "gadget lexer": partEnd} {
		found, err := service.SearchAnchored(alice, repo, query)
		if err != nil {
			t.Fatal(err)
		}
		dated := false
		for _, hit := range found.Hits {
			if hit.Kind == domain.AnchoredHitSegment {
				if hit.At == nil || !hit.At.Equal(want) {
					t.Fatalf("%s: dated %v, want %v", query, hit.At, want)
				}
				dated = true
			}
		}
		if !dated {
			t.Fatalf("%s: no conversation hit", query)
		}
	}
}
