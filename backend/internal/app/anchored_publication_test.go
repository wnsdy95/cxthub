package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredPublicationFixture is a private repository with an origin, two
// members and a provider held in memory.
func anchoredPublicationFixture(t *testing.T) *remoteGitTestFixture {
	t.Helper()
	fixture := newRemoteGitTestFixture(t, 100)
	current, err := fixture.storage.GetRepo(systemTestContext(), fixture.repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.storage.AddMember(systemTestContext(), domain.Membership{RepositoryID: current.RepositoryID, UserID: "member-b", Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// asked moves the clock on five minutes and asks for a read of the provider,
// as a delivered push or a member's cxt does: without being asked the server
// reads again only after domain.RemoteGitSyncEvery.
func (fixture *remoteGitTestFixture) asked(t *testing.T) {
	t.Helper()
	fixture.clock = fixture.clock.Add(5 * time.Minute)
	if err := fixture.storage.RequestRemoteGitSync(context.Background(), fixture.repo, fixture.clock); err != nil {
		t.Fatal(err)
	}
}

// nextPass has a read of the provider asked for and runs it.
func (fixture *remoteGitTestFixture) nextPass(t *testing.T) {
	t.Helper()
	fixture.asked(t)
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
}

// anchoredPublicationDoc stores a content document of that many events.
func anchoredPublicationDoc(t *testing.T, fixture *remoteGitTestFixture, events int) domain.ContentHash {
	t.Helper()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index := 0; index < events; index++ {
		doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "synthetic"}}})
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

func anchoredAt(at time.Time) *time.Time { return &at }

func TestSessionOpensToTheTeamAsWhatItExplainsIsPushed(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	pushed := provider.chain(2, "")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	start := fixture.clock

	// Two segments and an uncommitted part of two turns. The first segment
	// ends at a commit the remote holds; the second at one made locally; the
	// uncommitted part passed through a branch that is not on the remote yet.
	local, written, titled := anchoredTestSHA("b"), remoteGitTestTime(50), 2
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 7, Machine: "laptop",
		Title:   &domain.AnchoredSessionTitle{Text: "Main work session", By: domain.AnchoredTitleByPerson, AtOrdinal: &titled},
		Content: &domain.AnchoredContent{Events: 7, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, 7), Events: 7}}},
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
				Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 2, Events: 2},
				Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber, AuthoredAt: &written, AuthorEmail: "member-a@example.com", Subject: "Rebased work"}}},
		},
		Uncommitted: &domain.AnchoredUncommitted{
			AnchoredRange: domain.AnchoredRange{First: "m5", Last: "m7", FirstOrdinal: 4, LastOrdinal: 6, FirstEvent: 4, Events: 3,
				StartedAt: anchoredAt(start.Add(time.Minute)), EndedAt: anchoredAt(start.Add(8 * time.Minute))},
			Turns: []domain.AnchoredTurnMark{{FirstOrdinal: 4, FirstEvent: 4, StartedAt: anchoredAt(start.Add(time.Minute))},
				{FirstOrdinal: 5, FirstEvent: 6, StartedAt: anchoredAt(start.Add(7 * time.Minute))}},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}},
		},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	read := func(actor context.Context) domain.AnchoredSession {
		t.Helper()
		session, err := service.GetAnchoredSession(actor, repo, domain.ProviderClaude, "session-1")
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	listed := func(actor context.Context) domain.AnchoredSessionSummary {
		t.Helper()
		summaries, err := service.ListAnchoredSessions(actor, repo)
		if err != nil || len(summaries) != 1 {
			t.Fatalf("listed: %+v %v", summaries, err)
		}
		return summaries[0]
	}
	events := func(actor context.Context) [][2]int {
		t.Helper()
		access, err := service.AnchoredSessionContentAccess(actor, repo, domain.ProviderClaude, "session-1")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(access.Parts, body.Content.Parts) || access.Events != 7 {
			t.Fatalf("content access: %+v", access)
		}
		return access.Open
	}

	// The commit that is on the remote opens its segment at once.
	view := read(bob)
	if view.Uploader != "member-a" || len(view.Body.Segments) != 2 || view.Body.Segments[0].Hidden || view.Body.Segments[0].Last != "m2" ||
		!reflect.DeepEqual(view.Body.Segments[1], domain.AnchoredSegment{Commits: []domain.AnchoredCommit{}, Hidden: true}) ||
		view.Body.Uncommitted != nil || view.Body.Records != 2 || view.Body.Machine != "" || len(view.Body.Content.Parts) != 0 {
		t.Fatalf("what another member reads at first: %+v", view.Body)
	}
	if open := events(bob); !reflect.DeepEqual(open, [][2]int{{0, 2}}) {
		t.Fatalf("events open at first: %v", open)
	}
	held, missing := true, false
	summary := listed(bob)
	if !summary.Shared || summary.Uploader != "member-a" || summary.Segments != 1 || summary.Uncommitted != nil ||
		!reflect.DeepEqual(summary.Commits, []domain.AnchoredSummaryCommit{{SHA: pushed, SegmentNo: 1, Rule: domain.AnchoredLinkPrintedNumber, OnRemote: &held}}) {
		t.Fatalf("what another member sees listed at first: %+v", summary)
	}
	if segments, err := service.AnchoredCommitSegments(bob, repo, pushed); err != nil || len(segments) != 1 || segments[0].SegmentNo != 1 {
		t.Fatalf("segments of the pushed commit: %+v %v", segments, err)
	}
	if segments, err := service.AnchoredCommitSegments(bob, repo, local); err != nil || len(segments) != 0 {
		t.Fatalf("segments of the local commit: %+v %v", segments, err)
	}
	// Its uploader reads all of it, and where each commit is.
	own := listed(alice)
	if own.Shared || own.Segments != 2 || own.Uncommitted == nil || len(own.Commits) != 2 || !reflect.DeepEqual(own.Commits[0].OnRemote, &held) ||
		!reflect.DeepEqual(own.Commits[1].OnRemote, &missing) || len(own.Commits[1].Copies) != 0 {
		t.Fatalf("what the uploader sees listed: %+v", own)
	}
	if full := read(alice); full.Body.Machine != "laptop" || full.Body.Uncommitted == nil || !reflect.DeepEqual(full.Body.Content, body.Content) || full.Body.Segments[1].Hidden {
		t.Fatalf("what the uploader reads: %+v", full.Body)
	}
	if open := events(alice); !reflect.DeepEqual(open, [][2]int{{0, 7}}) {
		t.Fatalf("events open to the uploader: %v", open)
	}

	// The title was given in the second segment, which is not open.
	titles := func(actor context.Context, commit string) [3]string {
		t.Helper()
		segments, err := service.AnchoredCommitSegments(actor, repo, commit)
		if err != nil || len(segments) != 1 {
			t.Fatalf("segments of %s: %+v %v", commit, segments, err)
		}
		var out [3]string
		for index, title := range []*domain.AnchoredSessionTitle{read(actor).Body.Title, listed(actor).Title, segments[0].Title} {
			if title != nil {
				out[index] = title.Text
			}
		}
		return out
	}
	const name = "Main work session"
	if own, theirs := titles(alice, pushed), titles(bob, pushed); own != [3]string{name, name, name} || theirs != [3]string{} {
		t.Fatalf("the title at first: %q to its uploader, %q to another member", own, theirs)
	}

	// The local commit is rebased and pushed as a new branch: a copy of it is
	// now on the remote, and the branch the uncommitted part passed through
	// was pushed five minutes in, when only the first turn had begun. The
	// copy opens the second segment; the push of the branch opens nothing
	// of the part after the last commit, whose work is not committed.
	provider.next++
	rebased := remoteGitTestSHA(provider.next)
	provider.commits[rebased] = domain.RemoteCommit{SHA: rebased, Parents: []string{pushed}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: written, CommittedAt: remoteGitTestTime(60), Subject: "Rebased work"}
	provider.heads["topic"] = rebased
	fixture.nextPass(t)
	view = read(bob)
	if view.Body.Segments[1].Hidden || view.Body.Segments[1].Commits[0].AuthorEmail != "" || view.Body.Uncommitted != nil || view.Body.Records != 4 {
		t.Fatalf("what another member reads after the push: %+v %+v", view.Body, view.Body.Uncommitted)
	}
	if open := events(bob); !reflect.DeepEqual(open, [][2]int{{0, 4}}) {
		t.Fatalf("events open after the push: %v", open)
	}
	summary = listed(bob)
	if summary.Segments != 2 || len(summary.Commits) != 2 || !reflect.DeepEqual(summary.Commits[1].OnRemote, &missing) || !reflect.DeepEqual(summary.Commits[1].Copies, []string{rebased}) || summary.Uncommitted != nil {
		t.Fatalf("what another member sees listed after the push: %+v", summary)
	}
	if segments, err := service.AnchoredCommitSegments(bob, repo, local); err != nil || len(segments) != 1 || segments[0].SegmentNo != 2 {
		t.Fatalf("segments of the copied commit: %+v %v", segments, err)
	}
	if theirs := titles(bob, local); theirs != [3]string{name, name, name} {
		t.Fatalf("the title after the push, to another member: %q", theirs)
	}
	// A name the session had before its first record can be another session's.
	// No push opens it to others.
	carried := body
	carried.Title = &domain.AnchoredSessionTitle{Text: name, By: domain.AnchoredTitleByPerson}
	if receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", carried); err != nil || !receipt.Changed {
		t.Fatalf("with a name carried over: %+v %v", receipt, err)
	}
	if own, theirs := titles(alice, local), titles(bob, local); own != [3]string{name, name, name} || theirs != [3]string{} {
		t.Fatalf("the name carried over: %q to its uploader, %q to another member", own, theirs)
	}
	if own := listed(alice).Uncommitted; own == nil || own.Open != domain.AnchoredOpenNone || own.OpenBy != nil || own.OpensUnstored != "" {
		t.Fatalf("what the uploader is told of the part after the push: %+v", own)
	}

	// The branch is pushed again after the second turn began: still nothing
	// of the part opens.
	provider.heads["topic"] = provider.commit(rebased)
	fixture.nextPass(t)
	if part := read(bob).Body.Uncommitted; part != nil {
		t.Fatalf("the uncommitted part after the second push: %+v", part)
	}
	if open := events(bob); !reflect.DeepEqual(open, [][2]int{{0, 4}}) {
		t.Fatalf("events open after the second push: %v", open)
	}

	// What was opened stays open when the session is cut another way: here
	// the second segment's commit is gone and its records are uncommitted,
	// in a place no push ever reached. The records its copy opened stay
	// open, as the beginning of the part.
	recut := body
	recut.Segments = body.Segments[:1]
	recut.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m7", FirstOrdinal: 2, LastOrdinal: 6, FirstEvent: 2, Events: 5},
		Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "elsewhere", Rule: domain.AnchoredPlaceRecorded}}}
	if receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", recut); err != nil || !receipt.Changed {
		t.Fatalf("report cut another way: %+v %v", receipt, err)
	}
	if view := read(bob); len(view.Body.Segments) != 1 || view.Body.Uncommitted == nil || !view.Body.Uncommitted.Partial || view.Body.Uncommitted.FirstOrdinal != 2 || view.Body.Uncommitted.LastOrdinal != 3 {
		t.Fatalf("what another member reads of the session cut another way: %+v %+v", view.Body, view.Body.Uncommitted)
	}
	if open := events(bob); !reflect.DeepEqual(open, [][2]int{{0, 4}}) {
		t.Fatalf("events open of the session cut another way: %v", open)
	}
	publication, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "session-1")
	if err != nil || len(publication) != 2 || publication[0].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: pushed}) ||
		publication[1].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: rebased}) {
		t.Fatalf("what is recorded as open: %+v %v", publication, err)
	}
}

// A push of a branch an uncommitted part passed through opens none of it:
// not on the first read of the repository, not when a push is seen after the
// part began, nor before it.
func TestAPushOfItsBranchNeverOpensAnUncommittedPart(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	provider.heads["main"] = provider.chain(1, "")
	start := fixture.clock
	report := func(session string, began time.Time) {
		t.Helper()
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 1,
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m1", StartedAt: &began, EndedAt: &began},
				Turns: []domain.AnchoredTurnMark{{StartedAt: &began}}, Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "main", Rule: domain.AnchoredPlaceRecorded}}}}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, session, body); err != nil {
			t.Fatal(err)
		}
	}
	shared := func() []string {
		t.Helper()
		summaries, err := service.ListAnchoredSessions(bob, repo)
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, summary := range summaries {
			ids = append(ids, summary.SessionID)
		}
		return ids
	}
	report("session-before", start.Add(-time.Hour))
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	if ids := shared(); len(ids) != 0 {
		t.Fatalf("the first read opened %v", ids)
	}
	if own, err := service.ListAnchoredSessions(alice, repo); err != nil || len(own) != 1 || own[0].Shared || own[0].Uncommitted == nil || own[0].Uncommitted.Open != domain.AnchoredOpenNone {
		t.Fatalf("own list: %+v %v", own, err)
	}
	report("session-after", start.Add(6*time.Minute))
	for push := 0; push < 2; push++ {
		provider.heads["main"] = provider.commit(provider.heads["main"])
		fixture.nextPass(t)
		if ids := shared(); len(ids) != 0 {
			t.Fatalf("open after push %d was seen: %v", push+1, ids)
		}
	}
	for _, id := range []string{"session-before", "session-after"} {
		if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s after the pushes: %v", id, err)
		}
		if _, err := service.AnchoredSessionContentAccess(bob, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("the conversation of %s after the pushes: %v", id, err)
		}
		if ranges, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, id); err != nil || len(ranges) != 0 {
			t.Fatalf("what is stored as open of %s: %+v %v", id, ranges, err)
		}
	}
}

func TestSpawnedSessionOpensWithThePointThatSpawnedIt(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	provider.heads["main"] = provider.chain(1, "")
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	local := anchoredTestSHA("c")
	parent := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	spawned := func(session, parentID string, at int) {
		t.Helper()
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: parentID,
			Spawn:       &domain.AnchoredSpawn{AtRecord: "m", AtOrdinal: at, Rule: domain.AnchoredSpawnToolCall},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", FirstOrdinal: 0, LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, session, body); err != nil {
			t.Fatal(err)
		}
	}
	shared := func() map[string]domain.AnchoredSessionSummary {
		t.Helper()
		summaries, err := service.ListAnchoredSessions(bob, repo)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]domain.AnchoredSessionSummary{}
		for _, summary := range summaries {
			byID[summary.SessionID] = summary
		}
		return byID
	}
	// The sessions are reported from the innermost outwards, before anything
	// of them is pushed.
	spawned("session-grandchild", "session-child", 1)
	spawned("session-child", "session-parent", 0)
	spawned("session-late-child", "session-parent", 3)
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-parent", parent); err != nil {
		t.Fatal(err)
	}
	if open := shared(); len(open) != 0 {
		t.Fatalf("open before the push: %+v", open)
	}

	// The parent's commit is pushed. Its segment opens, and with it the
	// session spawned there and the one that session spawned; the session
	// spawned in the part that is still private stays private.
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{provider.heads["main"]}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	fixture.nextPass(t)
	open := shared()
	if len(open) != 3 || open["session-parent"].Uncommitted != nil || open["session-child"].SpawnedIn == nil || open["session-child"].SpawnedIn.SegmentNo != 1 ||
		open["session-grandchild"].SpawnedIn == nil || !open["session-grandchild"].SpawnedIn.Uncommitted {
		t.Fatalf("open after the push: %+v", open)
	}
	child, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "session-child")
	if err != nil || child.Body.Uncommitted == nil || child.Body.Uncommitted.Partial || child.Body.Uncommitted.LastOrdinal != 1 {
		t.Fatalf("the spawned session as another member reads it: %+v %v", child.Body, err)
	}
	// A session spawned at an open point opens when it is reported.
	spawned("session-new-child", "session-parent", 1)
	if open := shared(); len(open) != 4 || open["session-new-child"].SpawnedIn == nil {
		t.Fatalf("a session reported after its parent opened: %+v", open)
	}
	publication, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "session-grandchild")
	if err != nil || len(publication) != 1 || publication[0].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "session-child", AtRecord: "m", AtOrdinal: 1}) || publication[0].LastOrdinal != 1 {
		t.Fatalf("what is recorded as open of the innermost session: %+v %v", publication, err)
	}
}

// Without a read of the provider nothing is known to be on the remote, and
// nothing is said to be missing from it.
func TestNothingOpensBeforeTheRemoteWasRead(t *testing.T) {
	service, _, repo := anchoredSessionFixture(t)
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3")); err != nil {
		t.Fatal(err)
	}
	own, err := service.ListAnchoredSessions(alice, repo)
	if err != nil || len(own) != 1 || len(own[0].Commits) != 1 || own[0].Commits[0].OnRemote != nil || own[0].Commits[0].Copies != nil {
		t.Fatalf("own list: %+v %v", own, err)
	}
	if shared, err := service.ListAnchoredSessions(bob, repo); err != nil || len(shared) != 0 {
		t.Fatalf("another member's list: %+v %v", shared, err)
	}
	if _, err := service.AnchoredSessionContentAccess(bob, repo, domain.ProviderClaude, "session-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another member's content access: %v", err)
	}
}

// Whoever may view the repository reads what is open of it. A reader with
// no account reads exactly what another member reads, owns nothing, and
// stores nothing.
func TestAReaderWithoutAnAccountReadsWhatIsOpen(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	pushed, local := provider.chain(1, ""), anchoredTestSHA("b")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 5, Machine: "laptop",
		Content: &domain.AnchoredContent{Events: 5, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, 5), Events: 5}}},
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
				Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 2, Events: 2},
				Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}},
		},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m5", Last: "m5", FirstOrdinal: 4, LastOrdinal: 4, FirstEvent: 4, Events: 1},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}},
		AgentCalls: []domain.AnchoredAgentCall{{Tool: "Task", From: "session-1", To: []string{"session-2"}, Status: "completed"}},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	// A session nothing is pushed of.
	private := anchoredTestBody("m3")
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-private", private); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReportWorktrees(alice, repo, domain.WorktreeReport{Machine: "laptop", Worktrees: []domain.WorktreeReportEntry{{Name: "app", Branch: "topic"}}}); err != nil {
		t.Fatal(err)
	}
	onRemote, err := service.CreateAnchoredNote(alice, repo, domain.AnchoredNoteTarget{Kind: domain.AnchoredNoteCommit, Commit: pushed}, "about a pushed commit")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []domain.AnchoredNoteTarget{{Kind: domain.AnchoredNoteCommit, Commit: local}, {Kind: domain.AnchoredNoteWorktree, Worktree: "app", Machine: "laptop"}} {
		if _, err := service.CreateAnchoredNote(alice, repo, target, "not open"); err != nil {
			t.Fatal(err)
		}
	}

	// The uploader has a public handle; such a reader may not read the member list.
	if err := fixture.storage.UpsertUser(systemTestContext(), domain.User{ID: "member-a", Username: "alice", Email: "alice@example.test", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}

	theirs, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	seen, err := service.GetAnchoredSession(visitor, repo, domain.ProviderClaude, "session-1")
	if err != nil || !reflect.DeepEqual(seen, theirs) || seen.Body.Segments[0].Hidden || !seen.Body.Segments[1].Hidden || seen.Body.Uncommitted != nil ||
		!domain.IsHiddenComputer(seen.Body.Machine) || len(seen.Body.Content.Parts) != 0 || len(seen.Body.AgentCalls) != 0 {
		t.Fatalf("what a reader without an account reads: %+v %v", seen.Body, err)
	}
	listed, err := service.ListAnchoredSessions(visitor, repo)
	shared, sharedErr := service.ListAnchoredSessions(bob, repo)
	if err != nil || sharedErr != nil || len(listed) != 1 || !listed[0].Shared || listed[0].UploaderName != "alice" || !reflect.DeepEqual(listed, shared) {
		t.Fatalf("listed without an account: %+v %v (another member: %+v %v)", listed, err, shared, sharedErr)
	}
	if own, err := service.ListAnchoredSessions(alice, repo); err != nil || len(own) != 2 || own[0].Shared || own[0].UploaderName != "" {
		t.Fatalf("the uploader's own list: %+v %v", own, err)
	}
	if access, err := service.AnchoredSessionContentAccess(visitor, repo, domain.ProviderClaude, "session-1"); err != nil || !reflect.DeepEqual(access.Open, [][2]int{{0, 2}}) {
		t.Fatalf("events open without an account: %+v %v", access, err)
	}
	if segments, err := service.AnchoredCommitSegments(visitor, repo, pushed); err != nil || len(segments) != 1 || segments[0].SegmentNo != 1 {
		t.Fatalf("segments of the pushed commit: %+v %v", segments, err)
	}
	if segments, err := service.AnchoredCommitSegments(visitor, repo, local); err != nil || len(segments) != 0 {
		t.Fatalf("segments of the local commit: %+v %v", segments, err)
	}
	if notes, err := service.ListAnchoredNotes(visitor, repo); err != nil || len(notes) != 1 || notes[0].ID != onRemote.ID || notes[0].AuthorName != "alice" {
		t.Fatalf("notes without an account: %+v %v", notes, err)
	}
	// What is its member's alone stays so.
	if _, err := service.GetAnchoredSession(visitor, repo, domain.ProviderClaude, "session-private"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a session nothing is pushed of: %v", err)
	}
	if _, err := service.AnchoredSessionContentAccess(visitor, repo, domain.ProviderClaude, "session-private"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the conversation of a session nothing is pushed of: %v", err)
	}
	if worktrees, err := service.ListReportedWorktrees(visitor, repo); err != nil || worktrees == nil || len(worktrees) != 0 {
		t.Fatalf("worktrees without an account: %+v %v", worktrees, err)
	}
	if _, err := service.AnchoredSessionCalls(visitor, repo, domain.ProviderClaude, "session-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("agent calls without an account: %v", err)
	}
	// Reading is all such a reader does: a write needs an account.
	refused := func(err error) bool {
		return errors.Is(err, domain.ErrUnauthorized) || errors.Is(err, domain.ErrForbidden)
	}
	if _, err := service.PutAnchoredSession(visitor, repo, domain.ProviderClaude, "session-9", private); !refused(err) {
		t.Fatalf("a report without an account: %v", err)
	}
	if _, err := service.CreateAnchoredNote(visitor, repo, domain.AnchoredNoteTarget{Kind: domain.AnchoredNoteCommit, Commit: pushed}, "anonymous"); !refused(err) {
		t.Fatalf("a note without an account: %v", err)
	}
	if _, err := service.ReportWorktrees(visitor, repo, domain.WorktreeReport{Machine: "x", Worktrees: []domain.WorktreeReportEntry{{Name: "app"}}}); !refused(err) {
		t.Fatalf("a worktree list without an account: %v", err)
	}
	if listed, err := service.ListAnchoredSessions(alice, repo); err != nil || len(listed) != 2 {
		t.Fatalf("a refused write changed what is stored: %+v %v", listed, err)
	}
}

// anchoredOpened answers the records stored as open of a session, as the
// usage open flags and content access count them: honoured ranges only.
func anchoredOpened(t *testing.T, fixture *remoteGitTestFixture, id string) [][2]int {
	t.Helper()
	ranges, err := fixture.storage.GetAnchoredPublication(context.Background(), fixture.repo, domain.ProviderClaude, id)
	if err != nil {
		t.Fatal(err)
	}
	return domain.PublishedOrdinals(ranges)
}

// anchoredPartOnly is a session of one part after its last commit, on the
// given branch, whose turns began at the given times, one record per turn.
func anchoredPartOnly(branch, worktree string, turns ...time.Time) domain.AnchoredSessionBody {
	marks := make([]domain.AnchoredTurnMark, 0, len(turns))
	for index := range turns {
		marks = append(marks, domain.AnchoredTurnMark{FirstOrdinal: index, StartedAt: anchoredAt(turns[index])})
	}
	last := turns[len(turns)-1]
	return domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: len(turns),
		Uncommitted: &domain.AnchoredUncommitted{
			AnchoredRange: domain.AnchoredRange{First: "m0", Last: "mz", FirstOrdinal: 0, LastOrdinal: len(turns) - 1, StartedAt: anchoredAt(turns[0]), EndedAt: anchoredAt(last)},
			Turns:         marks,
			Places:        []domain.AnchoredPlace{{Worktree: worktree, Branch: branch, Rule: domain.AnchoredPlaceRecorded}},
		}}
}

// anchoredStorePublication stores what is open of a session as it is given,
// as a server before this one may have stored it.
func anchoredStorePublication(t *testing.T, fixture *remoteGitTestFixture, id string, ranges ...domain.AnchoredPublishedRange) {
	t.Helper()
	if err := fixture.storage.PutAnchoredPublication(context.Background(), fixture.repo, domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: id, Ranges: ranges}); err != nil {
		t.Fatal(err)
	}
}

// A push of another local branch to the same remote name moves the name the
// part's place names. It carries no commit of the part's work, and opens
// nothing of it.
func TestAPushOfTheSameBranchNameFromAnotherWorktreeOpensNothing(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	base := provider.chain(1, "")
	provider.heads["main"] = base
	provider.heads["claude/shared"] = base
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	start := fixture.clock
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "main-checkout-part", anchoredPartOnly("claude/shared", "repo", start.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	// A scratch worktree on another local branch pushes HEAD to the name.
	provider.heads["claude/shared"] = provider.commit(base)
	fixture.nextPass(t)
	if open := anchoredOpened(t, fixture, "main-checkout-part"); len(open) != 0 {
		t.Fatalf("a push of another local branch to the same remote name opened records %v", open)
	}
}

// Another member's push of main opens nothing of a member's own work on a
// local main.
func TestAnotherMembersPushOfMainOpensNothingOfLocalMainWork(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	provider.heads["main"] = provider.chain(1, "")
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	start := fixture.clock
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "alice-local-main", anchoredPartOnly("main", "app", start.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	provider.heads["main"] = provider.commit(provider.heads["main"]) // member B's merge
	fixture.nextPass(t)
	if open := anchoredOpened(t, fixture, "alice-local-main"); len(open) != 0 {
		t.Fatalf("another member's push of main opened records %v", open)
	}
}

// The server sees a push when it reads the provider, here at the six-hour
// fallback. Turns begun between the push and that read stay closed, as does
// every turn before.
func TestAReadLongAfterAPushOpensNoTurnBegunAfterIt(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	provider.heads["main"] = provider.chain(1, "")
	provider.heads["topic"] = provider.heads["main"]
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	start := fixture.clock
	// The push of topic, one minute in. Its commit says so.
	provider.next++
	pushedHead := remoteGitTestSHA(provider.next)
	provider.commits[pushedHead] = domain.RemoteCommit{SHA: pushedHead, Parents: []string{provider.heads["main"]}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: start.Add(time.Minute), CommittedAt: start.Add(time.Minute), Subject: "pushed at +1m"}
	provider.heads["topic"] = pushedHead
	// Work goes on on topic after the push and is never pushed again.
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "after-push", anchoredPartOnly("topic", "app", start.Add(2*time.Hour), start.Add(4*time.Hour))); err != nil {
		t.Fatal(err)
	}
	fixture.clock = start.Add(domain.RemoteGitSyncEvery)
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	if open := anchoredOpened(t, fixture, "after-push"); len(open) != 0 {
		t.Fatalf("turns begun 2h and 4h after the push, seen 6h after it, opened: %v", open)
	}
}

// A turn that began before a push is not opened by it, nor are the records
// it wrote after the push.
func TestATurnBegunBeforeAPushDoesNotOpenWithIt(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	provider.heads["main"] = provider.chain(1, "")
	provider.heads["topic"] = provider.heads["main"]
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	start := fixture.clock
	// One turn of three records: begun at +1m, its last record at +3h.
	body := anchoredPartOnly("topic", "app", start.Add(time.Minute))
	body.Records = 3
	body.Uncommitted.LastOrdinal = 2
	body.Uncommitted.EndedAt = anchoredAt(start.Add(3 * time.Hour))
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "long-turn", body); err != nil {
		t.Fatal(err)
	}
	provider.heads["topic"] = provider.commit(provider.heads["main"])
	fixture.nextPass(t) // the push is seen at +5m
	if open := anchoredOpened(t, fixture, "long-turn"); len(open) != 0 {
		t.Fatalf("a turn begun before a push opened with it: %v", open)
	}
}

// While the repository is not connected no read happens. The first read
// after it is connected again sees every branch that moved meanwhile, and
// opens nothing of the turns of the outage.
func TestAReadAfterAnOutageOpensNothingOfTheOutage(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	provider.heads["main"] = provider.chain(1, "")
	provider.heads["topic"] = provider.heads["main"]
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	start := fixture.clock
	provider.heads["topic"] = provider.commit(provider.heads["main"]) // pushed at +1m
	provider.failures["heads:1"] = outbound.ErrGitRepositoryNotConnected
	fixture.clock = start.Add(time.Minute)
	fixture.asked(t)
	_, _ = fixture.pass(t) // not connected: nothing is read
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "outage", anchoredPartOnly("topic", "app", start.Add(3*time.Hour), start.Add(30*time.Hour))); err != nil {
		t.Fatal(err)
	}
	delete(provider.failures, "heads:1")
	fixture.clock = start.Add(48 * time.Hour) // connected again two days later
	fixture.asked(t)
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	if open := anchoredOpened(t, fixture, "outage"); len(open) != 0 {
		t.Fatalf("turns begun 3h and 30h after a push at +1m opened when the read came after the outage: %v", open)
	}
}

// A part that touched main in its first turn and then worked on a feature
// branch that was never pushed: a push of main opens neither turn.
func TestAPushOfOneBranchOpensNoTurnOnAnother(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	provider.heads["main"] = provider.chain(1, "")
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	start := fixture.clock
	body := anchoredPartOnly("main", "app", start.Add(time.Minute), start.Add(2*time.Minute))
	body.Uncommitted.Places = append(body.Uncommitted.Places, domain.AnchoredPlace{Worktree: "app-feature", Branch: "feature", Rule: domain.AnchoredPlaceHeadLog})
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "two-places", body); err != nil {
		t.Fatal(err)
	}
	provider.heads["main"] = provider.commit(provider.heads["main"]) // anyone's push of main
	fixture.nextPass(t)
	if open := anchoredOpened(t, fixture, "two-places"); len(open) != 0 {
		t.Fatalf("a push of main opened turns of a part: %v", open)
	}
}

// What a branch push opened before the server stopped opening that way stays
// stored, and still validates, but no other reader sees anything of it: not
// the session, nor in a list, its conversation, a commit's segments, a search
// or a summary. Its uploader still reads all of it, and is told that nothing
// of it is open.
func TestAStoredBranchPushRangeShowsOnlyToItsUploader(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	provider.heads["main"] = provider.chain(1, "")
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	local := anchoredTestSHA("d")
	doc := anchoredSearchDoc(t, fixture, "Plan the zebra parser.", "The zebra parser is half done.", "Go on with the zebra parser.")
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 3,
		Content: &domain.AnchoredContent{Events: 3, Parts: []domain.AnchoredContentPart{{Doc: doc, Events: 3}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m3", FirstOrdinal: 2, LastOrdinal: 2, FirstEvent: 2, Events: 1},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "main", Rule: domain.AnchoredPlaceRecorded}}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "hidden", body); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "hidden", local, domain.AnchoredSummaryBody{Summary: "The zebra parser."}); err != nil {
		t.Fatal(err)
	}
	// A branch push opened all of it while it was the part after the last
	// commit, before the session was cut at the local commit.
	at := time.Now().UTC()
	byBranch := domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 2, FirstEvent: 0, Events: 3, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "main"}}
	anchoredStorePublication(t, fixture, "hidden", byBranch)
	fixture.nextPass(t)
	if stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "hidden"); err != nil || len(stored) != 1 || stored[0].By != byBranch.By {
		t.Fatalf("what is stored: %+v %v", stored, err)
	}

	for name, reader := range map[string]context.Context{"another member": bob, "a reader without an account": visitor} {
		if _, err := service.GetAnchoredSession(reader, repo, domain.ProviderClaude, "hidden"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s opens the session: %v", name, err)
		}
		if listed, err := service.ListAnchoredSessions(reader, repo); err != nil || len(listed) != 0 {
			t.Fatalf("%s lists: %+v %v", name, listed, err)
		}
		if _, err := service.AnchoredSessionContentAccess(reader, repo, domain.ProviderClaude, "hidden"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s reads the conversation: %v", name, err)
		}
		if _, err := service.ReadAnchoredSessionFragments(reader, repo, domain.ProviderClaude, "hidden", 0, 0, 10, 1<<16); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s reads fragments: %v", name, err)
		}
		if segments, err := service.AnchoredCommitSegments(reader, repo, local); err != nil || len(segments) != 0 {
			t.Fatalf("%s reads the commit's segments: %+v %v", name, segments, err)
		}
		if summaries, err := service.ListAnchoredSummaries(reader, repo, []string{local}); err != nil || len(summaries) != 0 {
			t.Fatalf("%s reads the summary: %+v %v", name, summaries, err)
		}
		found, err := service.SearchAnchored(reader, repo, "zebra")
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range found.Hits {
			if hit.SessionID == "hidden" || strings.Contains(hit.Snippet, "zebra") {
				t.Fatalf("%s finds %+v", name, hit)
			}
		}
	}

	// The uploader reads everything, and is told nothing of it is open.
	if full, err := service.GetAnchoredSession(alice, repo, domain.ProviderClaude, "hidden"); err != nil || full.Body.Uncommitted == nil || full.Body.Segments[0].Hidden {
		t.Fatalf("the uploader's read: %+v %v", full.Body, err)
	}
	own, err := service.ListAnchoredSessions(alice, repo)
	if err != nil || len(own) != 1 || own[0].Commits[0].Open == nil || *own[0].Commits[0].Open || own[0].Commits[0].OpenPart ||
		own[0].Uncommitted == nil || own[0].Uncommitted.Open != domain.AnchoredOpenNone || own[0].Uncommitted.OpenBy != nil {
		t.Fatalf("the uploader's list: %+v %v", own, err)
	}
	if access, err := service.AnchoredSessionContentAccess(alice, repo, domain.ProviderClaude, "hidden"); err != nil || !reflect.DeepEqual(access.Open, [][2]int{{0, 3}}) {
		t.Fatalf("the uploader's conversation: %+v %v", access, err)
	}
	if summaries, err := service.ListAnchoredSummaries(alice, repo, []string{local}); err != nil || len(summaries) != 1 {
		t.Fatalf("the uploader's summary: %+v %v", summaries, err)
	}
	if found, err := service.SearchAnchored(alice, repo, "zebra"); err != nil || len(found.Hits) == 0 {
		t.Fatalf("the uploader's search: %+v %v", found, err)
	}

	// The commit is pushed: its segment opens beside the hidden range, which
	// does not swallow it, and only the segment is read.
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{provider.heads["main"]}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "zebra"}
	provider.heads["main"] = local
	fixture.nextPass(t)
	stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "hidden")
	if err != nil || len(stored) != 2 || stored[0].By != byBranch.By || stored[1].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: local}) {
		t.Fatalf("what is stored after the commit is pushed: %+v %v", stored, err)
	}
	view, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "hidden")
	if err != nil || view.Body.Segments[0].Hidden || view.Body.Uncommitted != nil {
		t.Fatalf("what another member reads after the commit is pushed: %+v %v", view.Body, err)
	}
	if access, err := service.AnchoredSessionContentAccess(bob, repo, domain.ProviderClaude, "hidden"); err != nil || !reflect.DeepEqual(access.Open, [][2]int{{0, 2}}) {
		t.Fatalf("what another member reads of the conversation: %+v %v", access, err)
	}
}

// anchoredSpawnFamily stores a parent with a segment at a local commit and a
// part after it, a child spawned in the part, a grandchild spawned in the
// child, and a second child spawned in the parent's segment.
func anchoredSpawnFamily(t *testing.T, fixture *remoteGitTestFixture, local string) {
	t.Helper()
	alice := anchoredActor("member-a")
	parent := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "p1", Last: "p2", FirstOrdinal: 0, LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p4", FirstOrdinal: 2, LastOrdinal: 3},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
	spawned := func(id, parentID string, at int) {
		t.Helper()
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: parentID,
			Spawn:       &domain.AnchoredSpawn{AtRecord: "x", AtOrdinal: at, Rule: domain.AnchoredSpawnToolCall},
			Uncommitted: anchoredSpawnedRecords(2)}
		if _, err := fixture.service.PutAnchoredSession(alice, fixture.repo, domain.ProviderClaude, id, body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fixture.service.PutAnchoredSession(alice, fixture.repo, domain.ProviderClaude, "parent", parent); err != nil {
		t.Fatal(err)
	}
	spawned("child-in-part", "parent", 3)
	spawned("grandchild", "child-in-part", 1)
	spawned("child-in-segment", "parent", 1)
}

// A session spawned at a point that only a branch push opened is closed with
// that point, and so is what it spawned in turn: their stored spawned ranges
// stay stored and do not count. A session spawned at a point a commit opened
// stays open. A child spawned where a hidden range lies is not opened either.
func TestASessionSpawnedWhereOnlyABranchPushOpenedIsClosed(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	local := anchoredTestSHA("c")
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	anchoredSpawnFamily(t, fixture, local)
	// As a server before this one stored it: the parent's segment by its
	// commit, its part by a branch push, and each child by its spawn point.
	at := time.Now().UTC()
	anchoredStorePublication(t, fixture, "parent",
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: local}},
		domain.AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 3, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "topic"}})
	for _, child := range [][2]string{{"child-in-part", "parent"}, {"grandchild", "child-in-part"}, {"child-in-segment", "parent"}} {
		anchoredStorePublication(t, fixture, child[0], domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: child[1]}})
	}
	shared := func() map[string]domain.AnchoredSessionSummary {
		t.Helper()
		summaries, err := service.ListAnchoredSessions(bob, repo)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]domain.AnchoredSessionSummary{}
		for _, summary := range summaries {
			byID[summary.SessionID] = summary
		}
		return byID
	}
	check := func(when string) {
		t.Helper()
		open := shared()
		if len(open) != 2 || open["parent"].Uncommitted != nil || open["child-in-segment"].SpawnedIn == nil || open["child-in-segment"].SpawnedIn.SegmentNo != 1 {
			t.Fatalf("%s: another member lists %+v", when, open)
		}
		for _, id := range []string{"child-in-part", "grandchild"} {
			if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("%s: another member opens %s: %v", when, id, err)
			}
			if stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, id); err != nil || len(stored) != 1 || stored[0].By.Kind != domain.AnchoredPublishedBySpawn {
				t.Fatalf("%s: what is stored of %s: %+v %v", when, id, stored, err)
			}
		}
		if child, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-segment"); err != nil || child.Body.Uncommitted == nil || child.Body.Uncommitted.LastOrdinal != 1 {
			t.Fatalf("%s: the child spawned in the pushed segment: %+v %v", when, child.Body, err)
		}
		// The uploader is told the spawn point in the part is not open.
		own, err := service.ListAnchoredSessions(alice, repo)
		if err != nil {
			t.Fatal(err)
		}
		for _, summary := range own {
			if summary.SessionID == "child-in-part" && (summary.SpawnedIn == nil || summary.SpawnedIn.Open == nil || *summary.SpawnedIn.Open ||
				summary.Uncommitted == nil || summary.Uncommitted.Open != domain.AnchoredOpenNone || summary.Uncommitted.OpensUnstored != "") {
				t.Fatalf("%s: the uploader's child spawned in the part: %+v %+v", when, summary.SpawnedIn, summary.Uncommitted)
			}
		}
	}
	check("as stored")
	// A run of the rule adds nothing to the closed ones, and another session
	// spawned in the hidden part is not opened.
	fixture.nextPass(t)
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "late-child", domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion,
		Scope: domain.AnchoredScopeFolder, Records: 1, Sub: true, Parent: "parent", Spawn: &domain.AnchoredSpawn{AtRecord: "p4", AtOrdinal: 3, Rule: domain.AnchoredSpawnToolCall},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "l1", Last: "l1"}, Unplaced: true, Places: []domain.AnchoredPlace{}}}); err != nil {
		t.Fatal(err)
	}
	if open := anchoredOpened(t, fixture, "late-child"); len(open) != 0 {
		t.Fatalf("a child spawned where only a branch push opened: %v", open)
	}
	check("after a run of the rule")
}

// A session whose only stored range a branch push opened, while it was
// spawned at a point its parent's commit opens, is open again as soon as the
// rule runs: the hidden range covers nothing, so the spawned range is added.
func TestAChildWhoseOnlyRangeIsABranchPushGetsItsSpawnedRangeBack(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	bob := anchoredActor("member-b")
	local := anchoredTestSHA("c")
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	anchoredSpawnFamily(t, fixture, local)
	// A run that met the child before its parent stored the child's part as
	// opened by a branch push, then skipped its spawned range as covered.
	at := time.Now().UTC()
	anchoredStorePublication(t, fixture, "child-in-segment", domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at,
		By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "worktree-agent"}})
	if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-segment"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the child before the rule runs: %v", err)
	}
	fixture.nextPass(t)
	stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "child-in-segment")
	if err != nil || len(stored) != 2 || stored[0].By.Kind != domain.AnchoredPublishedByBranchPush || stored[1].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent", AtRecord: "x", AtOrdinal: 1}) {
		t.Fatalf("what is stored of the child after the run: %+v %v", stored, err)
	}
	if child, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-segment"); err != nil || child.Body.Uncommitted == nil {
		t.Fatalf("the child after the run: %+v %v", child.Body, err)
	}
}

// The MCP server is a process of its own over the same stores. Its reads, the
// tools a teammate's agent calls, go through the same rule: nothing a branch
// push opened reaches another member there either, nor what was spawned
// where only that opened, while the uploader's agent reads all of it.
func TestTheToolServerReadsHideWhatABranchPushOpened(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	provider.heads["main"] = provider.chain(1, "")
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	local := anchoredTestSHA("d")
	doc := anchoredSearchDoc(t, fixture, "Plan the quokka parser.", "The quokka parser is half done.")
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
		Content: &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: doc, Events: 2}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "hidden", body); err != nil {
		t.Fatal(err)
	}
	child := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 1, Sub: true, Parent: "hidden",
		Spawn:       &domain.AnchoredSpawn{AtRecord: "m1", AtOrdinal: 0, Rule: domain.AnchoredSpawnToolCall},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s1"}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "spawned", child); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "hidden", local, domain.AnchoredSummaryBody{Summary: "The quokka parser."}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	anchoredStorePublication(t, fixture, "hidden", domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2, At: at,
		By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "main"}})
	anchoredStorePublication(t, fixture, "spawned", domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 0, At: at,
		By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "hidden"}})
	tools, err := NewAnchoredReadService(fixture.storage, fixture.storage, fixture.storage)
	if err != nil {
		t.Fatal(err)
	}
	if listed, err := tools.ListAnchoredSessions(bob, repo); err != nil || len(listed) != 0 {
		t.Fatalf("the tools list another member: %+v %v", listed, err)
	}
	for _, id := range []string{"hidden", "spawned"} {
		if _, err := tools.GetAnchoredSession(bob, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("the tools open %s for another member: %v", id, err)
		}
		if _, err := tools.ReadAnchoredSessionFragments(bob, repo, domain.ProviderClaude, id, 0, 0, 10, 1<<16); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("the tools read %s for another member: %v", id, err)
		}
	}
	if segments, err := tools.AnchoredCommitSegments(bob, repo, local); err != nil || len(segments) != 0 {
		t.Fatalf("the tools give another member the commit's segments: %+v %v", segments, err)
	}
	if summaries, err := tools.ListAnchoredSummaries(bob, repo, []string{local}); err != nil || len(summaries) != 0 {
		t.Fatalf("the tools give another member the summary: %+v %v", summaries, err)
	}
	if memory, err := tools.ReadAnchoredMemory(bob, repo, "main", []string{local}, 5); err != nil || len(memory.Summaries) != 0 {
		t.Fatalf("the tools give another member the summary along main: %+v %v", memory, err)
	}
	found, err := tools.SearchAnchored(bob, repo, "quokka")
	if err != nil {
		t.Fatal(err)
	}
	for _, hit := range found.Hits {
		if hit.SessionID != "" || strings.Contains(hit.Snippet, "quokka") {
			t.Fatalf("the tools find for another member %+v", hit)
		}
	}
	// The uploader's agent reads all of it.
	if listed, err := tools.ListAnchoredSessions(alice, repo); err != nil || len(listed) != 2 {
		t.Fatalf("the tools list the uploader: %+v %v", listed, err)
	}
	if page, err := tools.ReadAnchoredSessionFragments(alice, repo, domain.ProviderClaude, "hidden", 0, 0, 10, 1<<16); err != nil || len(page.Fragments) != 2 {
		t.Fatalf("the tools read the uploader's session: %+v %v", page, err)
	}
}

// anchoredSpawnedRecords is what a sub-session reports of so many records of
// one turn, one a minute.
func anchoredSpawnedRecords(records int) *domain.AnchoredUncommitted {
	started := usageTestNow
	ended := started.Add(time.Duration(records-1) * time.Minute)
	return &domain.AnchoredUncommitted{Unplaced: true, Places: []domain.AnchoredPlace{}, Turns: []domain.AnchoredTurnMark{{StartedAt: &started}},
		AnchoredRange: domain.AnchoredRange{First: "s1", Last: fmt.Sprintf("s%d", records), LastOrdinal: records - 1, StartedAt: &started, EndedAt: &ended}}
}

// anchoredRecutFamily is a parent whose segment (records 0-1) ends at a
// pushed commit and whose part after it (records 2-3) only a branch push
// opened, as a server before this one stored it, a child spawned in the
// segment, and a grandchild spawned in the child, opened by a run of the
// rule. The child and the grandchild report usage, counted open as another
// member reads them. It answers a function that sends the child's report
// again, spawned at the point given (none when negative) in the parent named,
// with records records, and one that answers the uploader's open tokens.
func anchoredRecutFamily(t *testing.T, fixture *remoteGitTestFixture) (func(parent string, at, records int), func() int64) {
	t.Helper()
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	local := anchoredTestSHA("c")
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	parent := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "p1", Last: "p2", FirstOrdinal: 0, LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p4", FirstOrdinal: 2, LastOrdinal: 3},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "parent", parent); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	anchoredStorePublication(t, fixture, "parent",
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: local}},
		domain.AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 3, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "topic"}})
	spawned := func(parentID string, at, records int) domain.AnchoredSessionBody {
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: records, Sub: true, Parent: parentID,
			Uncommitted: anchoredSpawnedRecords(records)}
		if at >= 0 {
			body.Spawn = &domain.AnchoredSpawn{AtRecord: fmt.Sprintf("p%d", at+1), AtOrdinal: at, Rule: domain.AnchoredSpawnStartTime}
		}
		return body
	}
	put := func(id string, body domain.AnchoredSessionBody) {
		t.Helper()
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); err != nil {
			t.Fatal(err)
		}
	}
	put("child", spawned("parent", 1, 2))
	put("grandchild", spawned("child", 0, 2))
	fixture.nextPass(t)
	for id, output := range map[string]int64{"child": 500, "grandchild": 1000} {
		session, err := fixture.storage.GetAnchoredSession(context.Background(), repo, domain.ProviderClaude, id)
		if err != nil {
			t.Fatal(err)
		}
		slot := domain.AnchoredUsageSlot{At: usageTestNow, FirstOrdinal: 0, LastOrdinal: 1, Output: output, Messages: 1}
		if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, id, domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: session.BodyHash, Slots: []domain.AnchoredUsageSlot{slot}}); err != nil {
			t.Fatal(err)
		}
	}
	openTokens := func() int64 {
		t.Helper()
		rows, err := fixture.storage.SumTokenUsage(context.Background(), domain.TokenUsageQuery{Uploader: "member-a", From: usageTestNow.Add(-time.Hour), To: usageTestNow.Add(time.Hour), OpenOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		total := int64(0)
		for _, row := range rows {
			total += row.Tokens
		}
		return total
	}
	return func(parentID string, at, records int) { put("child", spawned(parentID, at, records)) }, openTokens
}

// A sub-session opened by the point of its parent it was spawned at stays
// open when it is cut again: its report may later find its spawn point
// elsewhere, as in a part of the parent only a branch push opened, or not
// at all, as when the parent's records could not be read in that run.
// Nothing more opens with the new point, nothing is added, and what it
// spawned in turn and the token counts of both stay as another member reads
// them.
func TestCuttingASubSessionAgainTakesNothingBack(t *testing.T) {
	for _, recut := range []struct {
		name string
		at   int
	}{{"moved to a point only a branch push opened", 3}, {"without a spawn point", -1}} {
		t.Run(recut.name, func(t *testing.T) {
			fixture := anchoredPublicationFixture(t)
			service, repo, bob := fixture.service, fixture.repo, anchoredActor("member-b")
			again, openTokens := anchoredRecutFamily(t, fixture)
			if got := openTokens(); got != 1500 {
				t.Fatalf("open tokens at first: %d", got)
			}
			again("parent", recut.at, 3)
			fixture.nextPass(t)
			child, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child")
			if err != nil || child.Body.Uncommitted == nil || !child.Body.Uncommitted.Partial || child.Body.Uncommitted.LastOrdinal != 1 {
				t.Fatalf("another member reads of the child cut again: %+v %v", child.Body, err)
			}
			if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "grandchild"); err != nil {
				t.Fatalf("another member reads of what the child spawned: %v", err)
			}
			if stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "child"); err != nil || len(stored) != 1 {
				t.Fatalf("what is stored of the child: %+v %v", stored, err)
			}
			if got := openTokens(); got != 1500 {
				t.Fatalf("open tokens after the child was cut again: %d", got)
			}
		})
	}
}

// A report that names another parent than the one its spawned range opened
// in closes that range, and with it what the session spawned in turn, while
// the rule adds nothing. The open flags of their token usage follow at once:
// their CLIs send usage again only when it changes. Named back, both open
// again, and so do their token counts.
func TestAReportNamingAnotherParentClosesTheTokenCountsOfWhatItSpawned(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, repo, bob := fixture.service, fixture.repo, anchoredActor("member-b")
	again, openTokens := anchoredRecutFamily(t, fixture)
	again("elsewhere", 1, 2)
	for _, id := range []string{"child", "grandchild"} {
		if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("another member reads %s after the child named another parent: %v", id, err)
		}
	}
	if got := openTokens(); got != 0 {
		t.Fatalf("hidden from other members, its token counts still count for them: %d open tokens", got)
	}
	fixture.nextPass(t)
	if got := openTokens(); got != 0 {
		t.Fatalf("after a run of the rule: %d open tokens", got)
	}
	again("parent", 1, 2)
	for _, id := range []string{"child", "grandchild"} {
		if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, id); err != nil {
			t.Fatalf("another member reads %s after the child named its parent again: %v", id, err)
		}
	}
	if got := openTokens(); got != 1500 {
		t.Fatalf("open tokens after the child named its parent again: %d", got)
	}
}

// A spawned range a server before this one stored names no spawn point and
// counts at the point the report names. A report that names another point,
// or none, keeps it at the point it counted at until then: a child spawned
// in the parent's pushed segment stays open, and it is kept once. One
// spawned where only a branch push opened did not count there, is not kept
// there, and stays closed.
func TestASpawnedRangeOfAnEarlierServerKeepsTheSpawnPointItCountedAt(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	local := anchoredTestSHA("c")
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	anchoredSpawnFamily(t, fixture, local)
	at := time.Now().UTC()
	anchoredStorePublication(t, fixture, "parent",
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: local}},
		domain.AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 3, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "topic"}})
	earlier := domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent"}}
	for _, child := range []string{"child-in-segment", "child-in-part"} {
		anchoredStorePublication(t, fixture, child, earlier)
	}
	report := func(id string, spawn *domain.AnchoredSpawn, records int) {
		t.Helper()
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: records, Sub: true, Parent: "parent", Spawn: spawn,
			Uncommitted: anchoredSpawnedRecords(records)}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(point int) domain.AnchoredPublishedRange {
		published := earlier
		published.By.AtRecord, published.By.AtOrdinal = "x", point
		return published
	}
	check := func(when string, segment, part []domain.AnchoredPublishedRange) {
		t.Helper()
		if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-segment"); err != nil {
			t.Fatalf("%s: the child spawned in the pushed segment: %v", when, err)
		}
		if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-part"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: the child spawned where only a branch push opened: %v", when, err)
		}
		for id, want := range map[string][]domain.AnchoredPublishedRange{"child-in-segment": segment, "child-in-part": part} {
			stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, id)
			if err != nil || len(stored) != len(want) {
				t.Fatalf("%s: what is stored of %s: %+v %v", when, id, stored, err)
			}
			for index := range want {
				if stored[index].FirstOrdinal != want[index].FirstOrdinal || stored[index].LastOrdinal != want[index].LastOrdinal || stored[index].By != want[index].By ||
					(!want[index].At.IsZero() && !stored[index].At.Equal(want[index].At)) {
					t.Fatalf("%s: what is stored of %s: %+v, want %+v", when, id, stored, want)
				}
			}
		}
	}
	check("as stored", []domain.AnchoredPublishedRange{earlier}, []domain.AnchoredPublishedRange{earlier})
	// The parent's records could not be read in this run.
	report("child-in-segment", nil, 3)
	report("child-in-part", nil, 3)
	fixture.nextPass(t)
	check("without a spawn point", []domain.AnchoredPublishedRange{earlier, kept(1)}, []domain.AnchoredPublishedRange{earlier})
	// Found again, the child spawned at the open point opens as it is cut
	// now. Lost again, nothing is kept twice.
	report("child-in-segment", &domain.AnchoredSpawn{AtRecord: "x", AtOrdinal: 1, Rule: domain.AnchoredSpawnToolCall}, 3)
	report("child-in-part", &domain.AnchoredSpawn{AtRecord: "x", AtOrdinal: 3, Rule: domain.AnchoredSpawnToolCall}, 3)
	report("child-in-segment", nil, 4)
	report("child-in-part", nil, 4)
	fixture.nextPass(t)
	grown := domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 2, By: kept(1).By}
	check("lost again", []domain.AnchoredPublishedRange{earlier, kept(1), grown}, []domain.AnchoredPublishedRange{earlier})
}

// A spawned range an earlier server stored at a point of the parent that
// does not count, as one only a branch push opened, is not kept at that point
// when the session is cut again: it did not count there, and kept there it
// would count once that point opens, wherever the session's reports say it
// was spawned. It stays as it was and counts, as any such range, at the point
// the report names. Its sub-session and its token counts then read as those
// of one with the same reports that the earlier server stored nothing of.
func TestASpawnedRangeOfAnEarlierServerIsKeptOnlyAtAPointItCountedAt(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	first := provider.chain(1, "")
	second := provider.commit(first)
	provider.heads["main"] = first
	fixture.nextPass(t)
	parent := func(pushed bool) domain.AnchoredSessionBody {
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 6,
			Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "p1", Last: "p2", FirstOrdinal: 0, LastOrdinal: 1},
				Commits: []domain.AnchoredCommit{{SHA: first, Rule: domain.AnchoredLinkPrintedNumber}}}},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p6", FirstOrdinal: 2, LastOrdinal: 5},
				Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
		if pushed {
			body.Segments = append(body.Segments, domain.AnchoredSegment{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p4", FirstOrdinal: 2, LastOrdinal: 3},
				Commits: []domain.AnchoredCommit{{SHA: second, Rule: domain.AnchoredLinkPrintedNumber}}})
			body.Uncommitted.AnchoredRange = domain.AnchoredRange{First: "p5", Last: "p6", FirstOrdinal: 4, LastOrdinal: 5}
		}
		return body
	}
	child := func(at int) domain.AnchoredSessionBody {
		return domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "parent",
			Spawn:       &domain.AnchoredSpawn{AtRecord: fmt.Sprintf("p%d", at+1), AtOrdinal: at, Rule: domain.AnchoredSpawnStartTime},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", FirstOrdinal: 0, LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	}
	put := func(id string, body domain.AnchoredSessionBody) {
		t.Helper()
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); err != nil {
			t.Fatal(err)
		}
	}
	put("parent", parent(false))
	put("child-old", child(3))
	put("child-new", child(3))
	// What the earlier server stored: the part a push of topic opened, and
	// the spawned range it gave the child spawned in it.
	at := time.Now().UTC().Add(-time.Hour)
	legacy := domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent"}}
	anchoredStorePublication(t, fixture, "parent",
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: first}},
		domain.AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 5, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "topic"}})
	anchoredStorePublication(t, fixture, "child-old", legacy)
	for id, output := range map[string]int64{"child-old": 500, "child-new": 1000} {
		session, err := fixture.storage.GetAnchoredSession(context.Background(), repo, domain.ProviderClaude, id)
		if err != nil {
			t.Fatal(err)
		}
		slot := domain.AnchoredUsageSlot{At: usageTestNow, FirstOrdinal: 0, LastOrdinal: 1, Output: output, Messages: 1}
		if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, id, domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: session.BodyHash, Slots: []domain.AnchoredUsageSlot{slot}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		for _, id := range []string{"child-old", "child-new"} {
			if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s: another member reads %s, whose report names a point of the parent that is not pushed: %v", when, id, err)
			}
		}
		rows, err := fixture.storage.SumTokenUsage(context.Background(), domain.TokenUsageQuery{Uploader: "member-a", From: usageTestNow.Add(-time.Hour), To: usageTestNow.Add(time.Hour), OpenOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.Tokens != 0 {
				t.Errorf("%s: open tokens %+v", when, rows)
			}
		}
	}
	check("as stored")
	// Both are cut again later in the parent's part, still not pushed.
	put("child-old", child(5))
	put("child-new", child(5))
	if stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "child-old"); err != nil || !reflect.DeepEqual(stored, []domain.AnchoredPublishedRange{legacy}) {
		t.Errorf("what is stored of the child cut again: %+v %v", stored, err)
	}
	check("cut again")
	// The parent's records 2 and 3 are committed and pushed, 4 and 5 not.
	provider.heads["main"] = second
	fixture.nextPass(t)
	put("parent", parent(true))
	fixture.nextPass(t)
	check("after the parent's records up to the earlier point were pushed")
}

// A spawned range an earlier server stored is kept at the point it counted
// at once: from then on what it opened rests on that point, and it counts no
// more at the point the report names. Cut again and again with its spawn
// point moved or dropped, the session keeps the list it has after the first
// time, one range more for the widest of such ranges, and stays open.
func TestASpawnedRangeOfAnEarlierServerIsKeptOnce(t *testing.T) {
	for _, earlier := range []int{1, 20} {
		t.Run(fmt.Sprintf("%d ranges", earlier), func(t *testing.T) {
			fixture := anchoredPublicationFixture(t)
			service, provider, repo := fixture.service, fixture.provider, fixture.repo
			alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
			local := anchoredTestSHA("c")
			provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{}, AuthorName: "A", AuthorEmail: "member-a@example.com",
				AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
			provider.heads["main"] = local
			fixture.nextPass(t)
			parent := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 202,
				Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "p0", Last: "p199", FirstOrdinal: 0, LastOrdinal: 199},
					Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
				Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "u0", Last: "u1", FirstOrdinal: 200, LastOrdinal: 201},
					Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
			if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "parent", parent); err != nil {
				t.Fatal(err)
			}
			child := func(at int) domain.AnchoredSessionBody {
				body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 21, Sub: true, Parent: "parent",
					Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s0", Last: "s20", FirstOrdinal: 0, LastOrdinal: 20}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
				if at >= 0 {
					body.Spawn = &domain.AnchoredSpawn{AtRecord: fmt.Sprintf("p%d", at), AtOrdinal: at, Rule: domain.AnchoredSpawnToolCall}
				}
				return body
			}
			if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "child", child(0)); err != nil {
				t.Fatal(err)
			}
			// What the earlier server stored: a spawned range for each
			// upload in which the child grew, the last one all of it.
			at := time.Now().UTC().Add(-time.Hour)
			var ranges []domain.AnchoredPublishedRange
			for last := 21 - earlier; last <= 20; last++ {
				ranges = append(ranges, domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: last, At: at.Add(time.Duration(last) * time.Minute),
					By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent"}})
			}
			anchoredStorePublication(t, fixture, "child", ranges...)
			for upload := 1; upload <= 100; upload++ {
				point := upload
				if upload%2 == 0 {
					point = -1
				}
				if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "child", child(point)); err != nil {
					t.Fatal(err)
				}
				stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "child")
				if err != nil || len(stored) != earlier+1 {
					t.Fatalf("upload %d (spawn point %d): %d ranges stored, want %d: %v", upload, point, len(stored), earlier+1, err)
				}
				if kept := stored[earlier]; kept.By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent", AtRecord: "p0", AtOrdinal: 0}) ||
					kept.FirstOrdinal != 0 || kept.LastOrdinal != 20 || !kept.At.Equal(ranges[earlier-1].At) {
					t.Fatalf("upload %d: the range kept: %+v", upload, kept)
				}
				view, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child")
				if err != nil || view.Body.Uncommitted == nil || view.Body.Uncommitted.Partial {
					t.Fatalf("upload %d: another member reads the child: %+v %v", upload, view.Body.Uncommitted, err)
				}
			}
		})
	}
}

// A spawned range counts only in a parent reported by the same account. The
// CLI takes a sub-session's parent from the tool's records on the machine
// where both ran, so both are reported by one account. Another member who
// reports a session under the identifier of a parent nobody reported, read
// from the sub-session's open view, opens nothing of the sub-session by it,
// whatever commit that session names, and a spawned range stored in such a
// parent counts for nobody but its uploader, token counts included.
func TestASpawnedRangeCountsOnlyInAParentOfTheSameAccount(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	current, err := fixture.storage.GetRepo(systemTestContext(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.storage.AddMember(systemTestContext(), domain.Membership{RepositoryID: current.RepositoryID, UserID: "member-c", Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	alice, bob, mallory := anchoredActor("member-a"), anchoredActor("member-b"), anchoredActor("member-c")
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	fixture.nextPass(t)
	// Alice's sub-session: a pushed segment, then three records of work
	// never committed. Its parent is not stored.
	child := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 5, Sub: true, Parent: "parent-of-alice",
		Spawn:   &domain.AnchoredSpawn{AtRecord: "p8", AtOrdinal: 8, Rule: domain.AnchoredSpawnToolCall},
		Content: &domain.AnchoredContent{Events: 5, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, 5), Events: 5}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "c1", Last: "c2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
			Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "c3", Last: "c5", FirstOrdinal: 2, LastOrdinal: 4, FirstEvent: 2, Events: 3},
			Unplaced: true, Places: []domain.AnchoredPlace{}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "agent-alice", child); err != nil {
		t.Fatal(err)
	}
	session, err := fixture.storage.GetAnchoredSession(context.Background(), repo, domain.ProviderClaude, "agent-alice")
	if err != nil {
		t.Fatal(err)
	}
	slots := []domain.AnchoredUsageSlot{{At: usageTestNow, FirstOrdinal: 0, LastOrdinal: 1, Output: 100, Messages: 1},
		{At: usageTestNow.Add(time.Duration(domain.AnchoredUsageSlotSeconds) * time.Second), FirstOrdinal: 2, LastOrdinal: 4, Output: 1000, Messages: 1}}
	if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "agent-alice", domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: session.BodyHash, Slots: slots}); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		access, err := service.AnchoredSessionContentAccess(bob, repo, domain.ProviderClaude, "agent-alice")
		if err != nil || !reflect.DeepEqual(access.Open, [][2]int{{0, 2}}) {
			t.Errorf("%s: another member reads events %v of the sub-session: %v", when, access.Open, err)
		}
		if view, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "agent-alice"); err != nil || view.Body.Uncommitted != nil {
			t.Errorf("%s: another member reads the part never committed: %+v %v", when, view.Body.Uncommitted, err)
		}
		rows, err := fixture.storage.SumTokenUsage(context.Background(), domain.TokenUsageQuery{Uploader: "member-a", From: usageTestNow.Add(-time.Hour), To: usageTestNow.Add(time.Hour), OpenOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		total := int64(0)
		for _, row := range rows {
			total += row.Tokens
		}
		if total != 100 {
			t.Errorf("%s: %d open tokens, want the pushed segment's 100", when, total)
		}
	}
	check("before")
	seen, err := service.GetAnchoredSession(mallory, repo, domain.ProviderClaude, "agent-alice")
	if err != nil || seen.Body.Parent != "parent-of-alice" {
		t.Fatalf("the parent another member reads: %q %v", seen.Body.Parent, err)
	}
	// Mallory reports a session under that identifier, open past the spawn
	// point by a commit the remote holds.
	forged := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 10,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "f1", Last: "f10", FirstOrdinal: 0, LastOrdinal: 9},
			Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}}}}
	if _, err := service.PutAnchoredSession(mallory, repo, domain.ProviderClaude, seen.Body.Parent, forged); err != nil {
		t.Fatal(err)
	}
	fixture.nextPass(t)
	check("after another member reported the parent")
	stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "agent-alice")
	if err != nil || len(stored) != 1 || stored[0].By.Kind != domain.AnchoredPublishedByCommit {
		t.Errorf("what is stored of the sub-session: %+v %v", stored, err)
	}
	// A spawned range stored in that parent, as a server before this one
	// granted it, does not count either.
	anchoredStorePublication(t, fixture, "agent-alice", append(stored, domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 4, FirstEvent: 0, Events: 5, At: time.Now().UTC(),
		By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent-of-alice", AtRecord: "p8", AtOrdinal: 8}})...)
	if err := refreshAnchoredUsageOf(systemTestContext(), fixture.storage, repo, []anchoredKey{{domain.ProviderClaude, "agent-alice"}}); err != nil {
		t.Fatal(err)
	}
	check("with a spawned range stored in that parent")
	// The audit lists it with the sub-sessions whose spawned range hides
	// something.
	audit, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{})
	if err != nil || len(audit.Repos) != 1 || len(audit.Repos[0].Children) != 1 || audit.Repos[0].Children[0].SessionID != "agent-alice" ||
		!reflect.DeepEqual(audit.Repos[0].Children[0].HiddenRecords, [][2]int{{2, 5}}) {
		t.Errorf("the audit: %+v %v", audit, err)
	}
	// Its uploader still reads all of it.
	if access, err := service.AnchoredSessionContentAccess(alice, repo, domain.ProviderClaude, "agent-alice"); err != nil || !reflect.DeepEqual(access.Open, [][2]int{{0, 5}}) {
		t.Errorf("its uploader reads events %v: %v", access.Open, err)
	}
}

// A loop of parents opens nothing in it, and adds nothing run after run. A
// report that names its own session as its parent is refused; one stored
// before, or two sessions that name each other, keep the lists they have
// over every run of the rule.
func TestALoopOfParentsAddsNothingRunAfterRun(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice := anchoredActor("member-a")
	local := anchoredTestSHA("c")
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	looping := func(parent string) domain.AnchoredSessionBody {
		return domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4, Sub: true, Parent: parent,
			Spawn: &domain.AnchoredSpawn{AtRecord: "p1", AtOrdinal: 0, Rule: domain.AnchoredSpawnToolCall},
			Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "p1", Last: "p2", FirstOrdinal: 0, LastOrdinal: 1},
				Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p4", FirstOrdinal: 2, LastOrdinal: 3}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "self", looping("self")); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a report naming itself as its parent: %v", err)
	}
	self := looping("self").Canonical()
	hash, err := self.Hash()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := fixture.storage.PutAnchoredSession(systemTestContext(), domain.AnchoredSession{RepoID: repo, Provider: domain.ProviderClaude, SessionID: "self",
		Uploader: "member-a", Revision: 1, BodyHash: hash, CreatedAt: now, UpdatedAt: now, Body: self}); err != nil {
		t.Fatal(err)
	}
	for id, parent := range map[string]string{"a": "b", "b": "a"} {
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, looping(parent)); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() map[string][]domain.AnchoredPublishedRange {
		t.Helper()
		out := map[string][]domain.AnchoredPublishedRange{}
		for _, id := range []string{"self", "a", "b"} {
			ranges, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, id)
			if err != nil {
				t.Fatal(err)
			}
			out[id] = ranges
		}
		return out
	}
	fixture.nextPass(t)
	first := stored()
	for id, ranges := range first {
		if len(ranges) != 1 || ranges[0].By.Kind != domain.AnchoredPublishedByCommit {
			t.Fatalf("what is stored of %s in a loop of parents: %+v", id, ranges)
		}
	}
	for run := 0; run < 4; run++ {
		fixture.nextPass(t)
		if got := stored(); !reflect.DeepEqual(got, first) {
			t.Fatalf("after run %d: %+v, first %+v", run+2, got, first)
		}
	}
}
