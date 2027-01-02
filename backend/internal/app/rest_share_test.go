package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// restShareStorage is what the tests of what is shown before a push need of
// a store; both stores have it.
type restShareStorage interface {
	outbound.MetadataStore
	outbound.BlobStore
	outbound.RepositoryStore
	outbound.RestShareStore
	outbound.AnchoredPublicationStore
	outbound.RemoteGitStore
}

// restShareFixture is a private repository on GitHub where alex, a member,
// shows teammates what is not pushed since began. mina is a member, sam a
// viewer, robin has an account and no role: whoever reads with emergency
// access is such a reader to the rule.
type restShareFixture struct {
	*testing.T
	service                      *Service
	storage                      restShareStorage
	provider                     *remoteGitTestProvider
	repository                   domain.Repository
	repo                         domain.ContentHash
	owner, alex, mina, sam       string
	robin                        string
	began                        time.Time
	texts                        map[string][]string // of each session, by event
	cut                          int                 // where the next conversation's second document begins, 0 for one
	sync                         func()
	forgetIndexes                func()
	reads                        *AnchoredReadService
	pushedBase, committed, extra string
}

func newRestShareFixture(t *testing.T, storage restShareStorage, forgetIndexes func(domain.ContentHash)) *restShareFixture {
	t.Helper()
	ctx := systemTestContext()
	f := &restShareFixture{T: t, storage: storage, service: NewService(storage, storage, storage), provider: newRemoteGitTestProvider(100),
		began: time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour), texts: map[string][]string{}}
	for name, id := range map[string]*string{"owner": &f.owner, "alex": &f.alex, "mina": &f.mina, "sam": &f.sam, "robin": &f.robin} {
		*id = domain.NewID("u_")
		f.must(storage.UpsertUser(ctx, domain.User{ID: *id, Email: *id + "@example.test", Name: name, Username: name + "-" + domain.NewID("")[:10]}))
	}
	f.repository = domain.Repository{ID: domain.NewID("ws_"), Name: "Shares", Slug: "shares-" + domain.NewID("")[:8], OwnerID: f.owner, Visibility: domain.VisibilityPrivate, CreatedAt: f.began}
	f.must(storage.CreateRepository(ctx, f.repository))
	f.member(f.alex, domain.RoleMember)
	f.member(f.mina, domain.RoleMember)
	f.member(f.sam, domain.RoleViewer)
	unique := strings.ToLower(f.repository.ID)
	f.repo = hh(unique)
	_, err := storage.PutRepo(ctx, domain.Repo{ID: f.repo, RepositoryID: f.repository.ID, DefaultBranch: "main", GitRemoteURL: "https://github.com/example/" + unique + ".git"})
	f.must(err)
	worker, err := NewRemoteGitSync(RemoteGitSyncConfig{Metadata: storage, Blobs: storage, Repositories: storage, Reader: f.provider})
	f.must(err)
	clock := time.Now().UTC()
	worker.now = func() time.Time { return clock }
	f.sync = func() {
		t.Helper()
		clock = clock.Add(5 * time.Minute)
		f.must(storage.RequestRemoteGitSync(context.Background(), f.repo, clock))
		f.must(worker.SyncRemoteGit(context.Background(), f.repo))
	}
	f.forgetIndexes = func() { forgetIndexes(f.repo) }
	f.pushedBase = f.provider.chain(1, "")
	f.provider.heads["main"] = f.pushedBase
	f.sync()
	f.reads, err = NewAnchoredReadService(storage, storage, storage)
	f.must(err)
	return f
}

func (f *restShareFixture) must(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

func (f *restShareFixture) member(user string, role domain.MemberRole) {
	f.Helper()
	f.must(f.storage.AddMember(systemTestContext(), domain.Membership{RepositoryID: f.repository.ID, UserID: user, Role: role, CreatedAt: f.began}))
}

// show stores the choice as it is once it was made at began, whatever the
// repository is by now.
func (f *restShareFixture) show(account string) {
	f.Helper()
	f.must(f.storage.PutRestShare(systemTestContext(), domain.RestShare{RepoID: f.repo, Account: account, Since: f.began}))
}

func (f *restShareFixture) at(minutes int) time.Time {
	return f.began.Add(time.Duration(minutes) * time.Minute)
}

// push puts a commit on the remote's main and has the server read it.
func (f *restShareFixture) push(sha string) {
	f.Helper()
	made := remoteGitTestTime(100 + len(f.provider.commits))
	f.provider.commits[sha] = domain.RemoteCommit{SHA: sha, Parents: []string{f.provider.heads["main"]}, AuthoredAt: made, CommittedAt: made}
	f.provider.heads["main"] = sha
	f.sync()
}

// restTurn is one turn of a test's session: when it began, relative to
// began, one event and one record for each text, whether the report marks it
// as new talk, and the commit whose segment ends with it. A text that begins
// with "compact:" is a compaction, one with "summary:" a summary in a message
// that is not flagged as one, "call:a:" and a tool's name is a call and
// "answer:a:" the answer to it.
type restTurn struct {
	at     int
	texts  []string
	mark   bool
	commit string
}

const restSummaryOpener = "This session is being continued from a previous conversation that ran out of context."

func restEvent(seq int, text string) domain.CIREvent {
	if rest, ok := strings.CutPrefix(text, "compact:"); ok {
		return domain.CIREvent{Kind: domain.EventMessage, Seq: seq, Role: "user", CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text", Text: rest}}}
	}
	if rest, ok := strings.CutPrefix(text, "summary:"); ok {
		text = restSummaryOpener + "\n" + rest
	}
	if rest, ok := strings.CutPrefix(text, "call:"); ok {
		call, tool, _ := strings.Cut(rest, ":")
		return domain.CIREvent{Kind: domain.EventToolCall, Seq: seq, CallID: call, ToolName: tool, Input: map[string]any{}}
	}
	if rest, ok := strings.CutPrefix(text, "answer:"); ok {
		call, answer, _ := strings.Cut(rest, ":")
		return domain.CIREvent{Kind: domain.EventToolResult, Seq: seq, CallID: call, Output: answer}
	}
	role := domain.Role("user")
	if seq%2 == 1 {
		role = "assistant"
	}
	return domain.CIREvent{Kind: domain.EventMessage, Seq: seq, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
}

// report makes the report of a session of those turns, stores its
// conversation and remembers its texts. What a report tells beside the
// conversation is in it as well: a title made from the first message, the
// branches, the computer, the commands.
func (f *restShareFixture) report(session string, turns ...restTurn) domain.AnchoredSessionBody {
	f.Helper()
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder,
		Title: &domain.AnchoredSessionTitle{Text: "Rounding", By: domain.AnchoredTitleByTool, AtOrdinal: new(int)}}
	var events []domain.CIREvent
	origin := func() *domain.AnchoredOrigin {
		return &domain.AnchoredOrigin{Kind: domain.AnchoredOriginLocal, Computer: "desk"}
	}
	part := func(first, last restTurn, from, to int) domain.AnchoredRange {
		started, ended := f.at(first.at), f.at(last.at)
		return domain.AnchoredRange{First: fmt.Sprintf("m%d", from), Last: fmt.Sprintf("m%d", to-1), FirstOrdinal: from, LastOrdinal: to - 1, FirstEvent: from, Events: to - from, Commands: 77, StartedAt: &started, EndedAt: &ended}
	}
	begin, open := 0, 0
	texts := []string{}
	var marks []domain.AnchoredTurnMark
	for index, turn := range turns {
		if turn.mark {
			body.Said = append(body.Said, domain.AnchoredSaidMark{FirstOrdinal: len(texts), FirstEvent: len(texts), From: f.at(turn.at)})
		}
		started := f.at(turn.at)
		marks = append(marks, domain.AnchoredTurnMark{FirstOrdinal: len(texts), FirstEvent: len(texts), StartedAt: &started})
		for _, text := range turn.texts {
			events = append(events, restEvent(len(texts), text))
			texts = append(texts, text)
		}
		if turn.commit != "" {
			made := f.at(turn.at)
			body.Segments = append(body.Segments, domain.AnchoredSegment{AnchoredRange: part(turns[open], turn, begin, len(texts)), Origin: origin(),
				Commits: []domain.AnchoredCommit{{SHA: turn.commit, Rule: domain.AnchoredLinkPrintedNumber, Subject: "subject", AuthorEmail: "alex@example.test", CreatedAt: &made}}})
			begin, open, marks = len(texts), index+1, nil
		}
	}
	if begin < len(texts) {
		body.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: part(turns[open], turns[len(turns)-1], begin, len(texts)), Origin: origin(), Turns: marks,
			Places: []domain.AnchoredPlace{{Worktree: "folder", Branch: "rounding", Rule: domain.AnchoredPlaceRecorded}}}
	}
	started, ended := f.at(turns[0].at), f.at(turns[len(turns)-1].at)
	body.StartedAt, body.EndedAt, body.Records, body.Commands = &started, &ended, len(texts), 77*(len(body.Segments)+1)
	body.Content = &domain.AnchoredContent{Events: len(texts)}
	for _, held := range [][]domain.CIREvent{events[:f.cut], events[f.cut:]} {
		if len(held) == 0 {
			continue
		}
		doc := domain.SessionDoc{CIR: domain.CIRDocument{Events: held}}
		doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider, doc.CIR.Envelope.SessionOriginID = "1", "claude", f.repository.ID
		raw, err := domain.CanonicalBytes(doc.CIR)
		f.must(err)
		doc.Hash = domain.HashContent(raw)
		_, err = f.storage.PutDoc(systemTestContext(), f.repo, doc)
		f.must(err)
		body.Content.Parts = append(body.Content.Parts, domain.AnchoredContentPart{Doc: doc.Hash, Events: len(held)})
	}
	f.texts[session] = texts
	return body
}

func (f *restShareFixture) send(account, session string, body domain.AnchoredSessionBody) {
	f.Helper()
	if _, err := f.service.PutAnchoredSession(anchoredActor(account), f.repo, domain.ProviderClaude, session, body); err != nil {
		f.Fatal(err)
	}
}

// arrived stores the report the server has of a session as one that came then.
func (f *restShareFixture) arrived(session string, minutes int) {
	f.Helper()
	sessions := f.storage.(outbound.AnchoredSessionStore)
	stored, err := sessions.GetAnchoredSession(systemTestContext(), f.repo, domain.ProviderClaude, session)
	f.must(err)
	stored.CreatedAt, stored.UpdatedAt = f.at(minutes), f.at(minutes)
	f.must(sessions.PutAnchoredSession(systemTestContext(), stored))
}

// restShareReader is one way to read what is stored of sessions. It answers
// all it is told as JSON. fork is the read a cxt continues a conversation
// from, which never holds what is only shown; told is one that holds nothing
// of it but the agent's last answer.
type restShareReader struct {
	read       func(f *restShareFixture, ctx context.Context) (any, error)
	fork, told bool
}

// restShareReaders are all ways a session is read.
var restShareReaders = map[string]restShareReader{
	"the session": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.each(func(session string) (any, error) {
			return f.service.GetAnchoredSession(ctx, f.repo, domain.ProviderClaude, session)
		})
	}},
	"the list": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		listed, err := f.service.ListAnchoredSessions(ctx, f.repo)
		if err != nil || len(listed) == 0 {
			return nil, err
		}
		return listed, nil
	}},
	"the segments of a commit": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.commits(func(sha string) (any, error) {
			segments, err := f.service.AnchoredCommitSegments(ctx, f.repo, sha)
			if err != nil || len(segments) == 0 {
				return nil, err
			}
			return segments, nil
		})
	}},
	"the events": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.each(func(session string) (any, error) {
			access, err := f.service.AnchoredSessionShownAccess(ctx, f.repo, domain.ProviderClaude, session)
			return f.within(session, access.Open), err
		})
	}},
	"the pages": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.each(func(session string) (any, error) {
			return f.pages(ctx, session, f.reads.ReadShownSessionFragments)
		})
	}},
	"the search": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		queries := append(f.words(), "subject")
		for _, sha := range []string{f.pushedBase, anchoredTestSHA("b"), anchoredTestSHA("c"), anchoredTestSHA("d")} {
			queries = append(queries, sha[:7])
		}
		return f.search(ctx, queries...)
	}},
	"the search for words": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		// Nothing has them in this order, so each is looked for by itself.
		words, queries := f.words(), []string{}
		for index := 1; index < len(words); index++ {
			queries = append(queries, words[index]+" "+words[index-1])
		}
		return f.search(ctx, queries...)
	}},
	"the short commit numbers": {read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.commits(func(sha string) (any, error) {
			found, err := f.service.ResolveAnchoredCommit(ctx, f.repo, sha[:7])
			if err != nil || found.Commit == "" {
				return nil, err
			}
			return found, nil
		})
	}},
	"the memory of the branch": {fork: true, told: true, read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.service.ReadAnchoredMemory(ctx, f.repo, "main", nil, 5)
	}},
	"the conversation of a fork": {fork: true, read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.each(func(session string) (any, error) {
			access, err := f.service.AnchoredSessionContentAccess(ctx, f.repo, domain.ProviderClaude, session)
			if err != nil {
				return nil, err
			}
			pages, err := f.pages(ctx, session, f.service.ReadAnchoredSessionFragments)
			return []any{f.within(session, access.Open), pages}, err
		})
	}},
	"the stored summaries": {fork: true, read: func(f *restShareFixture, ctx context.Context) (any, error) {
		return f.commits(func(sha string) (any, error) {
			summaries, err := f.service.ListAnchoredSummaries(ctx, f.repo, []string{sha})
			if err != nil || len(summaries) == 0 {
				return nil, err
			}
			return summaries, nil
		})
	}},
}

// each asks for every session of the test; one that is not there for the
// reader is left out.
func (f *restShareFixture) each(read func(session string) (any, error)) (any, error) {
	told := map[string]any{}
	for session := range f.texts {
		answer, err := read(session)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		told[session] = answer
	}
	if len(told) == 0 {
		return nil, nil
	}
	return told, nil
}

func (f *restShareFixture) commits(read func(sha string) (any, error)) (any, error) {
	told := map[string]any{}
	for session := range f.texts {
		stored, err := f.storage.(outbound.AnchoredSessionStore).GetAnchoredSession(systemTestContext(), f.repo, domain.ProviderClaude, session)
		f.must(err)
		for _, segment := range stored.Body.Segments {
			answer, err := read(segment.Commits[0].SHA)
			if err != nil {
				return nil, err
			}
			if answer != nil {
				told[segment.Commits[0].SHA] = answer
			}
		}
	}
	if len(told) == 0 {
		return nil, nil
	}
	return told, nil
}

// words are all words said in the sessions of the test, in their order.
func (f *restShareFixture) words() []string {
	sessions := []string{}
	for session := range f.texts {
		sessions = append(sessions, session)
	}
	slices.Sort(sessions)
	words := []string{}
	for _, session := range sessions {
		for _, text := range f.texts[session] {
			for _, word := range strings.Fields(text[strings.LastIndex(text, ":")+1:]) {
				if !slices.Contains(words, word) {
					words = append(words, word)
				}
			}
		}
	}
	return words
}

// answered reports whether a word is one a tool answered.
func (f *restShareFixture) answered(word string) bool {
	return slices.ContainsFunc(f.texts["session"], func(text string) bool {
		return strings.HasPrefix(text, "answer:") && strings.HasSuffix(text, ":"+word)
	})
}

func (f *restShareFixture) search(ctx context.Context, queries ...string) (any, error) {
	told := []domain.AnchoredSearchHit{}
	for _, query := range queries {
		found, err := f.service.SearchAnchored(ctx, f.repo, query)
		if err != nil {
			return nil, err
		}
		told = append(told, found.Hits...)
	}
	return told, nil
}

func (f *restShareFixture) within(session string, spans [][2]int) []string {
	texts := []string{}
	for _, span := range spans {
		texts = append(texts, f.texts[session][span[0]:span[1]]...)
	}
	return texts
}

func (f *restShareFixture) pages(ctx context.Context, session string, read func(context.Context, domain.ContentHash, domain.ProviderKind, string, int, int, int, int) (domain.AnchoredFragmentPage, error)) (any, error) {
	pages := []domain.AnchoredFragmentPage{}
	for next, offset := 0, 0; next >= 0; {
		page, err := read(ctx, f.repo, domain.ProviderClaude, session, next, offset, 2, 1<<16)
		if err != nil {
			return nil, err
		}
		if page.Shown != nil && page.Shown.FirstEvent == 0 && page.Shown.Since.IsZero() {
			return nil, errors.New("a page says of a part that it is shown and not where it is")
		}
		pages = append(pages, page)
		next, offset = page.NextIndex, page.NextOffset
	}
	return pages, nil
}

// words are the texts of the test whose words an answer holds: "old..." for
// what was said before it was turned on, "new..." after.
func restWords(t *testing.T, answer any) []string {
	t.Helper()
	raw, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, word := range strings.FieldsFunc(string(raw), func(r rune) bool { return r < 'a' || r > 'z' }) {
		if (strings.HasPrefix(word, "old") || strings.HasPrefix(word, "new")) && len(word) > 3 {
			found[word] = true
		}
	}
	words := []string{}
	for word := range found {
		words = append(words, word)
	}
	slices.Sort(words)
	return words
}

// mainTurns are the turns most tests use: old talk with a pushed commit and
// one that is not, a turn in progress when it was turned on, whose commit
// comes after that, then new talk with a commit, a summary of the old talk in
// it, flagged and not, and more new talk.
func (f *restShareFixture) mainTurns() []restTurn {
	return []restTurn{
		{at: -50, texts: []string{"oldone", "oldtwo"}, mark: true, commit: f.pushedBase},
		{at: -30, texts: []string{"oldthree", "oldfour"}, mark: true, commit: anchoredTestSHA("b")},
		{at: -1, texts: []string{"oldfive", "oldsix"}, mark: true, commit: anchoredTestSHA("c")},
		{at: 10, texts: []string{"newone", "newtwo"}, mark: true, commit: anchoredTestSHA("d")},
		{at: 20, texts: []string{"newthree", "compact:oldone oldthree", "newfour"}, mark: true},
		{at: 30, texts: []string{"newfive", "summary:oldfive", "newsix"}, mark: true},
	}
}

// opened is what of mainTurns everybody reads who may view the repository.
var restOpened = []string{"oldone", "oldtwo"}

// restPiece is what of mainTurns a teammate reads beside that.
var restPiece = []string{"newfive", "newfour", "newone", "newsix", "newthree", "newtwo"}

// restShareRule is every case of who reads what of alex's sessions, asked of
// every reader on both stores.
func restShareRule(t *testing.T, open func(*testing.T) *restShareFixture) {
	type when = func(*restShareFixture)
	send := func(f *restShareFixture) {
		f.send(f.alex, "session", f.report("session", f.mainTurns()...))
		// A summary retells the session from its beginning, whatever is new of
		// it: it opens with its commit alone.
		_, err := f.service.PutAnchoredSummary(anchoredActor(f.alex), f.repo, domain.ProviderClaude, "session", anchoredTestSHA("d"), domain.AnchoredSummaryBody{Summary: "newone"})
		f.must(err)
	}
	spawned := func(change func(f *restShareFixture, body *domain.AnchoredSessionBody), at int, turns ...restTurn) when {
		return func(f *restShareFixture) {
			send(f)
			body := f.report("child", turns...)
			body.Sub, body.Parent, body.Spawn = true, "session", &domain.AnchoredSpawn{AtRecord: "p", AtOrdinal: at, Rule: domain.AnchoredSpawnToolCall}
			if change != nil {
				change(f, &body)
			}
			f.send(f.alex, "child", body)
		}
	}
	said := func(turns ...restTurn) when {
		return func(f *restShareFixture) { f.send(f.alex, "session", f.report("session", turns...)) }
	}
	child := []restTurn{{at: 11, texts: []string{"newchild"}, mark: true}, {at: 12, texts: []string{"newchildtwo"}, mark: true}}
	mina := func(f *restShareFixture) context.Context { return anchoredActor(f.mina) }
	with := func(more ...string) []string { return append(append(slices.Clone(restOpened), restPiece...), more...) }
	shown := func(f *restShareFixture) { f.show(f.alex) }
	for name, test := range map[string]struct {
		// arrange puts the sessions and the choice in place.
		arrange []when
		reader  func(*restShareFixture) context.Context
		reads   []string
		fork    []string
		fails   bool
	}{
		"it is off":                       {arrange: []when{send}, reader: mina, reads: restOpened},
		"it is on":                        {arrange: []when{shown, send}, reader: mina, reads: with()},
		"it is on, to a viewer":           {arrange: []when{shown, send}, reader: func(f *restShareFixture) context.Context { return anchoredActor(f.sam) }, reads: with()},
		"to someone without a role":       {arrange: []when{shown, send}, reader: func(f *restShareFixture) context.Context { return anchoredActor(f.robin) }, reads: restOpened},
		"to someone who is not signed in": {arrange: []when{shown, send}, reader: func(*restShareFixture) context.Context { return context.Background() }, reads: restOpened},
		"to the server itself":            {arrange: []when{shown, send}, reader: func(*restShareFixture) context.Context { return systemTestContext() }, fails: true},
		"another person's choice":         {arrange: []when{func(f *restShareFixture) { f.show(f.mina) }, send}, reader: mina, reads: restOpened},
		"in a public repository": {arrange: []when{func(f *restShareFixture) {
			f.become(func(r *domain.Repository) { r.Visibility = domain.VisibilityPublic })
		}, shown, send}, reader: mina, reads: restOpened},
		"in an archived one": {arrange: []when{send, func(f *restShareFixture) { f.become(func(r *domain.Repository) { r.Archived = true }) }, shown}, reader: mina, reads: restOpened},
		"after it was public for a while": {arrange: []when{shown, send, func(f *restShareFixture) {
			f.become(func(r *domain.Repository) { r.Visibility = domain.VisibilityPublic })
			f.become(func(*domain.Repository) {})
		}}, reader: mina, reads: restOpened},
		"after the author left": {arrange: []when{shown, send, func(f *restShareFixture) {
			f.must(f.storage.RemoveMember(systemTestContext(), f.repository.ID, f.alex))
		}}, reader: mina, reads: restOpened},
		"after the author left and came back": {arrange: []when{shown, send, func(f *restShareFixture) {
			f.must(f.storage.RemoveMember(systemTestContext(), f.repository.ID, f.alex))
			f.member(f.alex, domain.RoleMember)
		}}, reader: mina, reads: restOpened},
		"while the author is a viewer": {arrange: []when{shown, send, func(f *restShareFixture) { f.member(f.alex, domain.RoleViewer) }}, reader: mina, reads: restOpened},
		"after the reader left": {arrange: []when{shown, send, func(f *restShareFixture) {
			f.must(f.storage.RemoveMember(systemTestContext(), f.repository.ID, f.mina))
		}}, reader: mina, reads: restOpened},
		"turned off": {arrange: []when{shown, send, func(f *restShareFixture) { f.must(f.storage.DeleteRestShare(systemTestContext(), f.repo, f.alex)) }}, reader: mina, reads: restOpened},
		"turned off and on again": {arrange: []when{shown, send, func(f *restShareFixture) {
			f.must(f.storage.DeleteRestShare(systemTestContext(), f.repo, f.alex))
			f.must(f.storage.PutRestShare(systemTestContext(), domain.RestShare{RepoID: f.repo, Account: f.alex, Since: f.at(25)}))
		}}, reader: mina, reads: append(slices.Clone(restOpened), "newfive", "newsix")},
		"a report without marks": {arrange: []when{shown, func(f *restShareFixture) {
			body := f.report("session", f.mainTurns()...)
			body.Said = nil
			f.send(f.alex, "session", body)
		}}, reader: mina, reads: restOpened},
		"old talk after new, which the marks leave": {arrange: []when{shown, func(f *restShareFixture) {
			body := f.report("session", f.mainTurns()...)
			body.Said = body.Said[len(body.Said)-1:]
			f.send(f.alex, "session", body)
		}}, reader: mina, reads: append(slices.Clone(restOpened), "newfive", "newsix")},
		// The author's clock is an hour ahead, and so are all its times: what
		// it says was said 30 minutes after it was turned on was said before.
		"a clock an hour ahead": {arrange: []when{shown, func(f *restShareFixture) {
			ahead := int(time.Since(f.began)/time.Minute) + 60
			f.send(f.alex, "session", f.report("session", restTurn{at: 30, texts: []string{"oldone"}, mark: true}, restTurn{at: 59, texts: []string{"oldtwo"}, mark: true},
				restTurn{at: 62, texts: []string{"newone"}, mark: true}, restTurn{at: ahead, texts: []string{"newtwo"}, mark: true}))
		}}, reader: mina, reads: []string{"newone", "newtwo"}, fork: []string{}},
		// The clock is an hour ahead again. The server had the old talk before
		// it was turned on, and gets the session again long after, without new
		// talk: that report no longer shows how the clock runs.
		"a clock an hour ahead, sent again later": {arrange: []when{shown, func(f *restShareFixture) {
			old := restTurn{at: 55, texts: []string{"oldone", "oldtwo"}, mark: true}
			body := f.report("session", old)
			f.send(f.alex, "session", body)
			f.arrived("session", -4)
			for _, title := range []string{"Rounding again", "Rounding once more"} {
				body.Title.Text = title
				f.send(f.alex, "session", body)
			}
			f.send(f.alex, "session", f.report("session", old, restTurn{at: 70, texts: []string{"newone"}, mark: true}))
		}}, reader: mina, reads: []string{"newone"}, fork: []string{}},
		// CXTHub's own tools answer what was said before, whatever their
		// server is called. Their answers are left out, and so is every answer
		// of which nothing in the piece says which tool gave it.
		"what CXTHub answered, and an answer to an earlier call": {arrange: []when{shown, said(
			restTurn{at: -5, texts: []string{"oldone", "call:z:shell"}, mark: true},
			restTurn{at: 10, texts: []string{"newone", "call:a:mcp:cxthub:session_read", "answer:a:oldread", "newtwo", "answer:z:oldlate", "newthree"}, mark: true})},
			reader: mina, reads: []string{"newone", "newthree", "newtwo"}, fork: []string{}},
		"what it answered after a compaction": {arrange: []when{shown, said(
			restTurn{at: 10, texts: []string{"newone", "call:a:mcp:archive.session_search", "compact:oldone", "answer:a:oldfound"}, mark: true})},
			reader: mina, reads: []string{"newone"}, fork: []string{}},
		"what it and another tool answered at once": {arrange: []when{shown, said(
			restTurn{at: 10, texts: []string{"call:a:shell", "call:b:unknown:archive__session_commit", "answer:b:oldcommit", "answer:a:newanswer", "newone"}, mark: true})},
			reader: mina, reads: []string{"newanswer", "newone"}, fork: []string{}},
		"what tools of other servers answered": {arrange: []when{shown, said(
			restTurn{at: 10, texts: []string{"call:a:mcp:notes:my_session_read", "answer:a:newnote", "call:b:mcp:notes:session_read", "answer:b:oldnote"}, mark: true})},
			reader: mina, reads: []string{"newnote"}, fork: []string{}},
		"what it answered in the next document": {arrange: []when{shown, func(f *restShareFixture) { f.cut = 3 }, said(
			restTurn{at: 10, texts: []string{"newone", "call:a:mcp:cxthub:session_list", "call:b:shell", "answer:a:oldlist", "answer:b:newanswer"}, mark: true})},
			reader: mina, reads: []string{"newanswer", "newone"}, fork: []string{}},
		// What was found of the shorter conversation, and of a piece that began
		// earlier, says nothing of this one.
		"what it answered, looked at before": {arrange: []when{shown, func(f *restShareFixture) {
			turns := []restTurn{{at: 10, texts: []string{"newone", "call:a:mcp:cxthub:session_summaries", "call:b:shell"}, mark: true}, {at: 20, texts: []string{"newtwo", "answer:a:oldsummary", "answer:b:newanswer"}, mark: true}}
			for count := 1; count <= len(turns); count++ {
				said(turns[:count]...)(f)
				_, err := f.service.AnchoredSessionShownAccess(mina(f), f.repo, domain.ProviderClaude, "session")
				f.must(err)
			}
		}}, reader: mina, reads: []string{"newanswer", "newone", "newtwo"}, fork: []string{}},
		"what a tool answered, turned on after its call": {arrange: []when{shown, said(
			restTurn{at: 10, texts: []string{"oldone", "call:a:shell"}, mark: true}, restTurn{at: 20, texts: []string{"newone", "answer:a:oldanswer"}, mark: true}), func(f *restShareFixture) {
			_, err := f.service.AnchoredSessionShownAccess(mina(f), f.repo, domain.ProviderClaude, "session")
			f.must(err)
			f.must(f.storage.DeleteRestShare(systemTestContext(), f.repo, f.alex))
			f.must(f.storage.PutRestShare(systemTestContext(), domain.RestShare{RepoID: f.repo, Account: f.alex, Since: f.at(15)}))
		}}, reader: mina, reads: []string{"newone"}, fork: []string{}},
		"after the commit is pushed":     {arrange: []when{shown, send, func(f *restShareFixture) { f.push(anchoredTestSHA("d")) }}, reader: mina, reads: with(), fork: []string{"newone", "newtwo", "oldone", "oldtwo"}},
		"to a visitor after the push":    {arrange: []when{shown, send, func(f *restShareFixture) { f.push(anchoredTestSHA("d")) }}, reader: func(*restShareFixture) context.Context { return context.Background() }, reads: []string{"newone", "newtwo", "oldone", "oldtwo"}, fork: []string{"newone", "newtwo", "oldone", "oldtwo"}},
		"after another commit is pushed": {arrange: []when{shown, send, func(f *restShareFixture) { f.push(anchoredTestSHA("e")) }}, reader: mina, reads: with()},
		"a turn with a commit inside it": {arrange: []when{shown, func(f *restShareFixture) {
			f.send(f.alex, "session", f.report("session", restTurn{at: -5, texts: []string{"oldone"}, mark: true}, restTurn{at: 5, texts: []string{"newone"}, mark: true, commit: anchoredTestSHA("d")}, restTurn{at: 5, texts: []string{"newtwo"}}))
		}}, reader: mina, reads: []string{"newone", "newtwo"}, fork: []string{}},
		"a session it spawned":            {arrange: []when{shown, spawned(nil, 7, child...)}, reader: mina, reads: with("newchild", "newchildtwo")},
		"one spawned from what is pushed": {arrange: []when{shown, spawned(nil, 1, child...)}, reader: mina, reads: with("newchild", "newchildtwo"), fork: append(slices.Clone(restOpened), "newchild", "newchildtwo")},
		"one spawned before":              {arrange: []when{shown, spawned(nil, 5, child...)}, reader: mina, reads: with()},
		"one spawned nobody knows where":  {arrange: []when{shown, spawned(func(_ *restShareFixture, body *domain.AnchoredSessionBody) { body.Spawn = nil }, 7, child...)}, reader: mina, reads: with()},
		"one with an old turn":            {arrange: []when{shown, spawned(nil, 7, restTurn{at: -11, texts: []string{"oldchild"}, mark: true}, child[0], child[1])}, reader: mina, reads: with("newchild", "newchildtwo")},
		"one whose last turn is unmarked": {arrange: []when{shown, spawned(func(_ *restShareFixture, body *domain.AnchoredSessionBody) { body.Said = nil }, 7, restTurn{at: 11, texts: []string{"oldcopied"}})}, reader: mina, reads: with()},
		"two that name each other as parent": {arrange: []when{shown, spawned(func(_ *restShareFixture, body *domain.AnchoredSessionBody) {
			body.Parent, body.Spawn.AtOrdinal = "other", 1
		}, 1, child...), func(f *restShareFixture) {
			body := f.report("other", child...)
			body.Sub, body.Parent, body.Spawn = true, "child", &domain.AnchoredSpawn{AtRecord: "p", AtOrdinal: 1, Rule: domain.AnchoredSpawnToolCall}
			f.send(f.alex, "other", body)
		}}, reader: mina, reads: with()},
		"one of somebody else's session": {arrange: []when{shown, func(f *restShareFixture) {
			f.show(f.mina)
			send(f)
			body := f.report("child", child...)
			body.Sub, body.Parent, body.Spawn = true, "session", &domain.AnchoredSpawn{AtRecord: "p", AtOrdinal: 7, Rule: domain.AnchoredSpawnToolCall}
			f.send(f.mina, "child", body)
		}}, reader: func(f *restShareFixture) context.Context { return anchoredActor(f.sam) }, reads: with()},
	} {
		t.Run(name, func(t *testing.T) {
			f := open(t)
			for _, step := range test.arrange {
				step(f)
			}
			if test.fork == nil {
				test.fork = restOpened
			}
			for reader, how := range restShareReaders {
				answer, err := how.read(f, test.reader(f))
				if test.fails {
					if err == nil && answer != nil {
						t.Errorf("%s answered %v", reader, answer)
					}
					continue
				}
				if err != nil {
					t.Errorf("%s: %v", reader, err)
					continue
				}
				want := slices.Clone(test.reads)
				if how.fork {
					want = slices.Clone(test.fork)
				}
				slices.Sort(want)
				got := restWords(t, answer)
				readable := want
				if how.told {
					readable = append(slices.Clone(want), test.reads...)
				}
				// Not every answer holds the words: a list, a commit and a
				// session say where they are.
				for _, word := range got {
					if !slices.Contains(readable, word) {
						t.Errorf("%s holds %q", reader, word)
					}
				}
				// Nor is a commit named whose segment the reader does not read.
				raw, err := json.Marshal(answer)
				f.must(err)
				for _, letter := range []string{"b", "c", "d"} {
					if strings.Contains(string(raw), anchoredTestSHA(letter)) && (letter != "d" || !slices.Contains(want, "newone")) {
						t.Errorf("%s names commit %s: %s", reader, letter, raw)
					}
				}
				if reader == "the search" {
					// It looks through messages alone, for everybody.
					want = slices.DeleteFunc(want, f.answered)
				}
				if slices.Contains([]string{"the events", "the pages", "the conversation of a fork", "the search"}, reader) && !reflect.DeepEqual(got, want) {
					t.Errorf("%s holds %v, want %v", reader, got, want)
				}
			}
		})
	}
}

// become stores the repository as change leaves the first one.
func (f *restShareFixture) become(change func(*domain.Repository)) {
	f.Helper()
	next := f.repository
	change(&next)
	f.must(f.storage.CreateRepository(systemTestContext(), next))
}

func newFSRestShareFixture(t *testing.T) *restShareFixture {
	t.Helper()
	dir := t.TempDir()
	return newRestShareFixture(t, store.NewFSStore(dir), func(domain.ContentHash) {
		found, err := filepath.Glob(filepath.Join(dir, "repos", "*", "read-index-v2"))
		if err != nil || len(found) == 0 {
			t.Fatal("no stored indexes", err)
		}
		for _, path := range found {
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// restShareRest is what the rule promises beside who reads which words.
func restShareRest(t *testing.T, open func(*testing.T) *restShareFixture) {
	t.Run("what a teammate and the author are told", func(t *testing.T) {
		f := open(t)
		f.show(f.alex)
		body := f.report("session", f.mainTurns()...)
		// The title is made from the first new message, but its record is not
		// what everybody reads.
		title := 6
		body.Title.AtOrdinal = &title
		body.Segments[2].Commits[0].SHA = anchoredTestSHA("c")
		f.send(f.alex, "session", body)
		alex, mina := anchoredActor(f.alex), anchoredActor(f.mina)

		view, err := f.service.GetAnchoredSession(mina, f.repo, domain.ProviderClaude, "session")
		f.must(err)
		shown := view.Body.Shown
		if shown == nil || !shown.Since.Equal(f.at(10)) || shown.FirstEvent != 6 || shown.LastTurnEvent == nil || *shown.LastTurnEvent != 11 ||
			!reflect.DeepEqual(shown.Open, [][2]int{{6, 9}, {10, 12}, {13, 14}}) {
			t.Errorf("a teammate is told %+v", shown)
		}
		if view.Body.Title != nil {
			t.Errorf("a teammate is told the title %q", view.Body.Title.Text)
		}
		if segment := view.Body.Segments[1]; !segment.Hidden || len(segment.Commits) != 0 {
			t.Errorf("a segment from before: %+v", segment)
		}
		if segment := view.Body.Segments[3]; segment.Hidden || !segment.MembersOnly || segment.BeforeHidden || segment.Commands != 77 || segment.Origin == nil || segment.Commits[0].AuthorEmail != "" {
			t.Errorf("a segment that is shown whole: %+v", segment)
		}
		if rest := view.Body.Uncommitted; rest == nil || !rest.MembersOnly || rest.Partial || rest.BeforeHidden || len(rest.Places) != 1 || rest.Places[0].Branch != "rounding" || rest.Places[0].Worktree != "" {
			t.Errorf("the rest: %+v", rest)
		}

		own, err := f.service.GetAnchoredSession(alex, f.repo, domain.ProviderClaude, "session")
		f.must(err)
		if shown := own.Body.Shown; shown == nil || !shown.Since.Equal(f.at(10)) || shown.FirstEvent != 6 || shown.LastTurnEvent != nil || shown.Open != nil {
			t.Errorf("the author is told %+v", shown)
		}
		listed := func(reader context.Context) domain.AnchoredSessionSummary {
			t.Helper()
			list, err := f.service.ListAnchoredSessions(reader, f.repo)
			if err != nil || len(list) != 1 {
				t.Fatalf("%+v %v", list, err)
			}
			return list[0]
		}
		one := listed(mina)
		if one.Shown == nil || one.Shown.FirstEvent != 6 || one.Shown.Open != nil || one.Title != nil || len(one.Commits) != 2 || one.Commits[0].MembersOnly || !one.Commits[1].MembersOnly || one.Commits[1].SHA != anchoredTestSHA("d") || !one.Uncommitted.MembersOnly {
			t.Errorf("the list of a teammate: %+v", one)
		}
		if one = listed(alex); one.Shown == nil || one.Shown.FirstEvent != 6 || one.Uncommitted.Open != domain.AnchoredOpenNone {
			t.Errorf("the author's list: %+v", one)
		}
		if one = listed(context.Background()); one.Shown != nil || len(one.Commits) != 1 || one.Uncommitted != nil {
			t.Errorf("the list of a visitor: %+v", one)
		}

		// A segment of which only the end is shown tells nothing that is read
		// from all of it.
		body = f.report("session", append(f.mainTurns()[:3], restTurn{at: 10, texts: []string{"newone"}, mark: true}, restTurn{at: 20, texts: []string{"newtwo"}, mark: true})...)
		body.Said = body.Said[3:]
		joined := body.Segments[2]
		joined.LastOrdinal, joined.Events, joined.Last = 6, 3, "m6"
		body.Segments[2] = joined
		body.Uncommitted.FirstOrdinal, body.Uncommitted.FirstEvent, body.Uncommitted.Events, body.Uncommitted.First, body.Uncommitted.Turns = 7, 7, 1, "m7", nil
		f.send(f.alex, "session", body)
		view, err = f.service.GetAnchoredSession(mina, f.repo, domain.ProviderClaude, "session")
		f.must(err)
		segment := view.Body.Segments[2]
		if segment.Hidden || !segment.MembersOnly || !segment.BeforeHidden || segment.FirstOrdinal != 6 || segment.FirstEvent != 6 || segment.Events != 1 || segment.Commands != 0 || segment.Origin != nil || segment.First != "" ||
			!segment.StartedAt.Equal(f.at(10)) || segment.EndedAt == nil || len(segment.Commits) != 1 || segment.Commits[0].Subject != "subject" || segment.Commits[0].AuthorEmail != "" {
			t.Errorf("a segment whose beginning is not shown: %+v", segment)
		}
	})

	t.Run("a session it spawned is placed where a teammate reads its parent", func(t *testing.T) {
		f := open(t)
		f.show(f.alex)
		f.send(f.alex, "session", f.report("session", f.mainTurns()...))
		body := f.report("child", restTurn{at: 11, texts: []string{"newchild"}, mark: true})
		body.Sub, body.Parent, body.Spawn = true, "session", &domain.AnchoredSpawn{AtRecord: "p", AtOrdinal: 7, Rule: domain.AnchoredSpawnToolCall}
		f.send(f.alex, "child", body)
		list, err := f.service.ListAnchoredSessions(anchoredActor(f.mina), f.repo)
		f.must(err)
		found := false
		for _, one := range list {
			if one.SessionID == "child" {
				found = one.SpawnedIn != nil && one.SpawnedIn.SegmentNo == 4
			}
		}
		if !found {
			t.Errorf("the list: %+v", list)
		}
	})

	t.Run("a conversation that cannot be looked through is not shown", func(t *testing.T) {
		f := open(t)
		f.show(f.alex)
		f.send(f.alex, "session", f.report("session", f.mainTurns()...))
		f.forgetIndexes()
		for _, reader := range []string{"the session", "the events", "the pages"} {
			if answer, err := restShareReaders[reader].read(f, anchoredActor(f.mina)); !errors.Is(err, domain.ErrDocRangeIndexUnavailable) {
				t.Errorf("%s: %v %v", reader, answer, err)
			}
		}
		// What everybody reads is still there for everybody.
		if _, err := f.service.GetAnchoredSession(anchoredActor(f.robin), f.repo, domain.ProviderClaude, "session"); err != nil {
			t.Error(err)
		}
	})

	t.Run("a commit says where the session goes on", func(t *testing.T) {
		f := open(t)
		f.show(f.alex)
		f.send(f.alex, "session", f.report("session", f.mainTurns()...))
		for sha, from := range map[string]int{f.pushedBase: 6, anchoredTestSHA("d"): 8} {
			for name, reader := range map[string]context.Context{"mina": anchoredActor(f.mina), "alex": anchoredActor(f.alex), "robin": anchoredActor(f.robin)} {
				segments, err := f.service.AnchoredCommitSegments(reader, f.repo, sha)
				f.must(err)
				if name == "robin" && from == 8 {
					if len(segments) != 0 {
						t.Errorf("robin reads commit %s: %+v", sha, segments)
					}
					continue
				}
				if len(segments) != 1 {
					t.Fatalf("%s at %s: %+v", name, sha, segments)
				}
				one := segments[0]
				if name != "mina" {
					if one.Shown != nil || one.AfterLastCommit != nil {
						t.Errorf("%s at %s is told %+v %+v", name, sha, one.Shown, one.AfterLastCommit)
					}
					continue
				}
				want := domain.AnchoredAfterCommit{From: from, Until: 14, LastTurnEvent: 11, LastAt: f.at(30)}
				if one.Shown == nil || one.Shown.FirstEvent != 6 || one.AfterLastCommit == nil || !reflect.DeepEqual(*one.AfterLastCommit, want) || one.Segment.MembersOnly != (from == 8) {
					t.Errorf("at %s: %+v %+v, want %+v", sha, one.Shown, one.AfterLastCommit, want)
				}
			}
		}
	})

	t.Run("a search says what is not pushed", func(t *testing.T) {
		f := open(t)
		f.send(f.alex, "session", f.report("session", f.mainTurns()...))
		answers := func(reader string) string {
			t.Helper()
			told, err := f.search(anchoredActor(reader), append(f.words(), "subject", "newsix newfive", anchoredTestSHA("d")[:7])...)
			f.must(err)
			raw, err := json.Marshal(told)
			f.must(err)
			return string(raw)
		}
		off := answers(f.mina)
		f.show(f.alex)
		if on := answers(f.robin); on != off {
			t.Errorf("a search of someone it is not shown to: %s, before: %s", on, off)
		}
		one := func(query string) domain.AnchoredSearchHit {
			t.Helper()
			found, err := f.service.SearchAnchored(anchoredActor(f.mina), f.repo, query)
			if err != nil || len(found.Hits) != 1 {
				t.Fatalf("%s: %+v %v", query, found, err)
			}
			return found.Hits[0]
		}
		marked := func(hit domain.AnchoredSearchHit) bool {
			return hit.Shown != nil && hit.Shown.Since.Equal(f.at(10)) && hit.Shown.FirstEvent == 6 && hit.Shown.Open == nil
		}
		for query, want := range map[string]struct {
			event, segment int
			marked         bool
		}{"oldone": {0, 1, false}, "newone": {6, 4, true}, "newfour": {10, 0, true}, "newsix": {13, 0, true}} {
			if hit := one(query); hit.Event == nil || *hit.Event != want.event || hit.SegmentNo != want.segment || hit.Rest != (want.segment == 0) || marked(hit) != want.marked {
				t.Errorf("%s: %+v", query, hit)
			}
		}
		if hit := one(anchoredTestSHA("d")[:7]); hit.Kind != domain.AnchoredHitCommit || !marked(hit) {
			t.Errorf("a commit that is not pushed: %+v", hit)
		}
		// Pushed, it is what everybody reads.
		f.push(anchoredTestSHA("d"))
		if hit := one("newone"); hit.Shown != nil {
			t.Errorf("a message that is pushed by now: %+v", hit)
		}
		if hit := one(anchoredTestSHA("d")[:7]); hit.Shown != nil {
			t.Errorf("a commit that is pushed by now: %+v", hit)
		}
		if hit := one("newfour"); hit.Shown == nil || hit.Shown.FirstEvent != 8 {
			t.Errorf("a message that is not: %+v", hit)
		}
	})

	t.Run("a search leaves out what cannot be looked through", func(t *testing.T) {
		for query, hits := range map[string]int{"newfour": 0, "oldone": 1} {
			f := open(t)
			f.show(f.alex)
			f.send(f.alex, "session", f.report("session", f.mainTurns()...))
			f.forgetIndexes()
			if found, err := f.service.SearchAnchored(anchoredActor(f.mina), f.repo, query); err != nil || len(found.Hits) != hits || !found.Truncated {
				t.Errorf("%s: %+v %v", query, found, err)
			}
		}
	})

	t.Run("where teammates say what is not pushed", func(t *testing.T) {
		f := open(t)
		const day = 24 * 60
		f.must(f.storage.PutRestShare(systemTestContext(), domain.RestShare{RepoID: f.repo, Account: f.alex, Since: f.at(-20 * day)}))
		memory := func(reader, repo string, local ...string) domain.AnchoredMemory {
			t.Helper()
			told, err := f.service.ReadAnchoredMemory(anchoredActor(reader), domain.ContentHash(repo), "main", local, 5)
			f.must(err)
			return told
		}
		type rest struct {
			session, after, where string
			later, from, turn     int
		}
		rests := func(told domain.AnchoredMemory) []rest {
			found := []rest{}
			for _, one := range told.Rests {
				found = append(found, rest{one.SessionID, one.AfterCommit, one.Where, one.CommitsNotPushed, one.FromEvent, one.LastTurnEvent})
				if one.Name == "" || strings.Contains(one.Name, "@") || one.LastAt.Before(one.Since) {
					t.Errorf("%+v", one)
				}
			}
			return found
		}
		repo := string(f.repo)
		f.send(f.alex, "pushed", f.report("pushed", restTurn{at: 1, texts: []string{"newone"}, mark: true, commit: f.pushedBase}, restTurn{at: 5, texts: []string{"newtwo"}, mark: true}))
		f.send(f.alex, "later", f.report("later", restTurn{at: 1, texts: []string{"newone"}, mark: true, commit: f.pushedBase}, restTurn{at: 2, texts: []string{"newtwo"}, mark: true, commit: anchoredTestSHA("b")},
			restTurn{at: 6, texts: []string{"newthree"}, mark: true}))
		f.send(f.alex, "none", f.report("none", restTurn{at: 4, texts: []string{"newone"}, mark: true}, restTurn{at: 7, texts: []string{"newtwo"}, mark: true}))
		newest := []rest{{"none", "", domain.AnchoredRestElsewhere, 0, 0, 1}, {"later", f.pushedBase, domain.AnchoredRestLater, 1, 1, 2}, {"pushed", f.pushedBase, domain.AnchoredRestAfter, 0, 1, 1}}
		if got := rests(memory(f.mina, repo)); !reflect.DeepEqual(got, newest) {
			t.Errorf("the rests: %+v, want %+v", got, newest)
		}
		// In a folder that has the later commit it is right after that.
		if got := rests(memory(f.mina, repo, anchoredTestSHA("b"))); len(got) != 3 || got[1] != (rest{"later", anchoredTestSHA("b"), domain.AnchoredRestAfter, 0, 1, 2}) {
			t.Errorf("the rests in a folder with the commit: %+v", got)
		}
		for name, reader := range map[string]string{"the author": f.alex, "someone without a role": f.robin} {
			if told := memory(reader, repo); len(told.Rests) != 0 {
				t.Errorf("%s: %+v", name, told.Rests)
			}
		}
		// What is older than 14 days is not named, nor a session another one
		// spawned: it is in its parent.
		child := f.report("child", restTurn{at: 8, texts: []string{"newchild"}, mark: true})
		child.Sub, child.Parent, child.Spawn = true, "none", &domain.AnchoredSpawn{AtRecord: "p", AtOrdinal: 0, Rule: domain.AnchoredSpawnToolCall}
		f.send(f.alex, "child", child)
		if got := rests(memory(f.mina, repo)); !reflect.DeepEqual(got, newest) {
			t.Errorf("the rests with a session that was spawned: %+v", got)
		}
		// A repository of which the server has read nothing.
		second := hh(repo + " unread")
		f.repository.ID, f.repository.Slug = domain.NewID("ws_"), "unread-"+domain.NewID("")[:8]
		f.must(f.storage.CreateRepository(systemTestContext(), f.repository))
		f.member(f.alex, domain.RoleMember)
		f.member(f.mina, domain.RoleMember)
		_, err := f.storage.PutRepo(systemTestContext(), domain.Repo{ID: second, RepositoryID: f.repository.ID, DefaultBranch: "main", GitRemoteURL: "https://git.example.test/" + f.repository.Slug + ".git"})
		f.must(err)
		f.must(f.storage.PutRestShare(systemTestContext(), domain.RestShare{RepoID: second, Account: f.alex, Since: f.at(-20 * day)}))
		f.repo = second
		f.send(f.alex, "young", f.report("young", restTurn{at: -13 * day, texts: []string{"newone"}, mark: true}))
		f.send(f.alex, "old", f.report("old", restTurn{at: -15 * day, texts: []string{"newone"}, mark: true}))
		told := memory(f.mina, string(second))
		if got := rests(told); told.Walked != 0 || !reflect.DeepEqual(got, []rest{{"young", "", domain.AnchoredRestElsewhere, 0, 0, 0}}) {
			t.Errorf("the rests where nothing was read: %+v", got)
		}
	})

	t.Run("the agent's last answer in what is not pushed", func(t *testing.T) {
		before := restTurn{at: -5, texts: []string{"oldone", "oldanswer"}}
		long := strings.Repeat("\u00e9", domain.AnchoredRestAnswerRunes)
		for name, c := range map[string]struct {
			turns  []restTurn
			answer string
			goesOn bool
		}{
			"the end of the last turn":                     {[]restTurn{before, {at: 5, texts: []string{"newone", "newanswer"}, mark: true}}, "newanswer", false},
			"a turn after it has no answer yet":            {[]restTurn{before, {at: 5, texts: []string{"newone", "newanswer"}, mark: true}, {at: 6, texts: []string{"newtwo", "I look first", "call:a:Bash"}, mark: true}}, "newanswer", false},
			"the person spoke last":                        {[]restTurn{before, {at: 5, texts: []string{"newone", "newanswer"}, mark: true}, {at: 6, texts: []string{"newtwo"}, mark: true}}, "newanswer", false},
			"only what was said before it has one":         {[]restTurn{before, {at: 5, texts: []string{"newone", "I look first", "call:a:Bash", "answer:a:ok"}, mark: true}}, "", false},
			"what tells of the talk before it is left out": {[]restTurn{before, {at: 5, texts: []string{"newone", "newanswer", "compact:oldanswer", "summary:oldanswer"}, mark: true}}, "newanswer", false},
			"as much as is given":                          {[]restTurn{before, {at: 5, texts: []string{"newone", long}, mark: true}}, long, false},
			"more than is given":                           {[]restTurn{before, {at: 5, texts: []string{"newone", long + "!"}, mark: true}}, long, true},
		} {
			for _, cut := range []int{0, 3, 4} {
				f := open(t)
				f.show(f.alex)
				f.cut = cut
				f.send(f.alex, "session", f.report("session", c.turns...))
				given := func(reader string) []domain.AnchoredRest {
					t.Helper()
					told, err := f.service.ReadAnchoredMemory(anchoredActor(reader), f.repo, "main", nil, 5)
					f.must(err)
					return told.Rests
				}
				if got := given(f.mina); len(got) != 1 || got[0].Answer != c.answer || got[0].AnswerCut != c.goesOn {
					t.Errorf("%s, in documents cut at %d: %+v", name, cut, got)
				}
				if got := given(f.robin); len(got) != 0 {
					t.Errorf("%s: someone without a role is told %+v", name, got)
				}
				// Where it is stays true when nobody waits for the answer, or
				// the conversation cannot be read.
				late, cancel := context.WithCancel(anchoredActor(f.mina))
				cancel()
				if got := f.service.answered(late, f.repo, []shownRest{{rest: domain.AnchoredRest{SessionID: "session"}}}); len(got) != 1 || got[0].SessionID != "session" {
					t.Errorf("%s, too late: %+v", name, got)
				}
				f.forgetIndexes()
				if got := given(f.mina); len(got) != 1 || got[0].Answer != "" || got[0].AnswerCut {
					t.Errorf("%s, without an index: %+v", name, got)
				}
			}
		}
	})

	t.Run("what is published and counted stays the same", func(t *testing.T) {
		stored := map[bool]string{}
		for _, on := range []bool{false, true} {
			f := open(t)
			if on {
				f.show(f.alex)
			}
			f.send(f.alex, "session", f.report("session", f.mainTurns()...))
			own, err := f.service.GetAnchoredSession(anchoredActor(f.alex), f.repo, domain.ProviderClaude, "session")
			f.must(err)
			at := f.at(0).Truncate(15 * time.Minute)
			_, err = f.service.PutAnchoredSessionUsage(anchoredActor(f.alex), f.repo, domain.ProviderClaude, "session", domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: own.BodyHash, Slots: []domain.AnchoredUsageSlot{
				{At: at, FirstOrdinal: 0, LastOrdinal: 1, Output: 5, Messages: 1}, {At: at.Add(15 * time.Minute), FirstOrdinal: 6, LastOrdinal: 13, Output: 7, Messages: 1}}})
			f.must(err)
			f.push(anchoredTestSHA("e"))
			f.push(anchoredTestSHA("b"))
			publications, err := f.storage.ListAnchoredPublications(systemTestContext(), f.repo)
			f.must(err)
			for index := range publications {
				for position := range publications[index].Ranges {
					publications[index].Ranges[position].At = time.Time{}
					publications[index].Ranges[position].By.Commit = ""
				}
			}
			author, err := f.storage.GetUser(systemTestContext(), f.alex)
			f.must(err)
			activity, err := f.service.TokenActivity(systemTestContext(), author.Username, f.mina, domain.TokenActivityRequest{TZ: "UTC"})
			f.must(err)
			raw, err := json.Marshal([]any{publications, activity.Total})
			f.must(err)
			if len(publications) == 0 || activity.Total != 5 {
				t.Fatalf("published and counted: %s", raw)
			}
			stored[on] = string(raw)
		}
		if stored[false] != stored[true] {
			t.Errorf("off: %s\non: %s", stored[false], stored[true])
		}
	})
}

func TestOnlyWhatIsSaidSinceIsShownToTeammates(t *testing.T) {
	restShareRule(t, newFSRestShareFixture)
}

func TestWhatIsShownSaysWhatItIs(t *testing.T) {
	restShareRest(t, newFSRestShareFixture)
}

// restShareFailingStore fails to tell who has which role.
type restShareFailingStore struct {
	*store.FSStore
	failing bool
}

func (s *restShareFailingStore) ListMembers(ctx context.Context, repository string) ([]domain.Membership, error) {
	if s.failing {
		return nil, errors.New("the store is away")
	}
	return s.FSStore.ListMembers(ctx, repository)
}

func (s *restShareFailingStore) ListRestShares(ctx context.Context, repo domain.ContentHash) ([]domain.RestShare, error) {
	return s.FSStore.ListRestShares(ctx, repo)
}

// A role that cannot be read is an error of the read. It is never taken for
// one, and not for none either: what is told would then hang on the store.
func TestARoleThatCannotBeReadIsAnErrorOfTheRead(t *testing.T) {
	storage := &restShareFailingStore{FSStore: store.NewFSStore(t.TempDir())}
	f := newRestShareFixture(t, storage, nil)
	f.show(f.alex)
	f.send(f.alex, "session", f.report("session", f.mainTurns()...))
	storage.failing = true
	for reader, how := range restShareReaders {
		if how.fork {
			continue
		}
		if answer, err := how.read(f, anchoredActor(f.mina)); err == nil {
			t.Errorf("%s: %v", reader, answer)
		}
	}
}

// Turning it on and off is written to the audit log of an organization, once
// for each change, and asking for what is so already writes nothing.
func TestShowingWhatIsNotPushedIsAudited(t *testing.T) {
	service, storage, repo, fixture := collectorOrganizationFixture(t)
	alex := anchoredActor("member-a")
	set := func(on bool) domain.RestShareState {
		t.Helper()
		state, err := service.SetRestShare(alex, repo, on)
		if err != nil || state.On != on {
			t.Fatalf("%v: %+v %v", on, state, err)
		}
		return state
	}
	set(false)
	first := set(true)
	if again := set(true); !again.Since.Equal(*first.Since) {
		t.Errorf("turned on again: %+v", again)
	}
	set(false)
	set(false)
	if later := set(true); !later.Since.After(*first.Since) {
		t.Errorf("turned on later: %+v", later)
	}
	events, err := storage.ListOrganizationAudit(systemTestContext(), fixture.organization.ID, 500)
	if err != nil {
		t.Fatal(err)
	}
	var written []string
	for _, event := range events {
		if strings.HasPrefix(event.Action, "anchored_session.rest_") {
			written = append(written, event.Action+" by "+event.ActorID)
		}
	}
	slices.Sort(written)
	if want := []string{"anchored_session.rest_hidden by member-a", "anchored_session.rest_shown by member-a", "anchored_session.rest_shown by member-a"}; !slices.Equal(written, want) {
		t.Errorf("the audit log: %v", written)
	}
	for name, caller := range map[string]context.Context{"a stranger": anchoredActor("nobody"), "nobody": context.Background(), "the server": systemTestContext()} {
		if _, err := service.SetRestShare(caller, repo, true); err == nil {
			t.Errorf("%s turned it on", name)
		}
	}
}

// What was looked at is remembered of a document from where the look began,
// and all of it together stays bounded.
func TestWhatIsRememberedOfConversationsIsBounded(t *testing.T) {
	var memory pieceRetold
	many := make([]domain.EventRetelling, pieceRetoldKept/2)
	memory.learnDocument("one", documentRetellings{from: 5, events: many})
	if _, known := memory.document("one", 4); known {
		t.Error("what comes before the look is said to be known")
	}
	memory.learnDocument("one", documentRetellings{from: 3, events: many})
	memory.learnDocument("two", documentRetellings{events: many})
	for doc, from := range map[domain.ContentHash]int{"one": 4, "two": 0} {
		if events, known := memory.document(doc, from); !known || len(events) != len(many) {
			t.Errorf("%s is forgotten", doc)
		}
	}
	memory.learnDocument("three", documentRetellings{events: many[:1]})
	if _, known := memory.document("two", 0); known || memory.kept != 1 || len(memory.docs) != 1 {
		t.Errorf("%d documents name %d events", len(memory.docs), memory.kept)
	}
}
