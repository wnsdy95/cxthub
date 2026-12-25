//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// searchPackDocPG stores a conversation of one event for each text.
func searchPackDocPG(t *testing.T, ctx context.Context, storage *PostgresStore, repo domain.ContentHash, texts ...string) domain.ContentHash {
	t.Helper()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "1", "claude"
	for index, text := range texts {
		doc.CIR.Events = append(doc.CIR.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := storage.PutDoc(ctx, repo, doc); err != nil {
		t.Fatal(err)
	}
	return doc.Hash
}

// searchPackPG makes a pack of documents from what the store reads of them.
func searchPackPG(t *testing.T, ctx context.Context, storage *PostgresStore, repo domain.ContentHash, docs ...domain.ContentHash) domain.ConversationPackParts {
	t.Helper()
	var packer domain.ConversationPacker
	for _, doc := range docs {
		var texts []domain.ConversationBlockEvent
		events := 0
		for {
			next, err := storage.ReadConversationTexts(ctx, repo, doc, events, func(event domain.DocEventIndex) {
				texts = append(texts, domain.ConversationBlockEvent{Ordinal: event.Index, Text: event.Text})
			})
			if err != nil {
				t.Fatal(err)
			}
			if next == events {
				break
			}
			events = next
		}
		packer.Add(doc, texts, make([]domain.ConversationMark, events))
	}
	return packer.Parts()
}

// A pack is given back as it was stored, to its own repository only. What it
// names is read from the documents the repository holds.
func TestPGSearchPacks(t *testing.T) {
	ctx := context.Background()
	storage, _ := chunkReusePG(t)
	repo, _ := rootPGRepo(t, ctx, storage)
	other, _ := rootPGRepo(t, ctx, storage)
	if may, err := storage.SearchPacksWritable(ctx); err != nil || !may {
		t.Fatal("the owner may not write the packs", err)
	}
	texts := make([]string, 1300)
	for index := range texts {
		texts[index] = fmt.Sprintf("Event %d says Word%d.", index, index)
	}
	long, short := searchPackDocPG(t, ctx, storage, repo, texts...), searchPackDocPG(t, ctx, storage, repo, "One Parser.", "Two.")
	if next, err := storage.ReadConversationTexts(ctx, repo, long, 0, func(domain.DocEventIndex) {}); err != nil || next != 128*conversationTextsAtOnce {
		t.Fatal("one statement read as many events as", next, err)
	}
	if next, err := storage.ReadConversationTexts(ctx, other, long, 0, func(domain.DocEventIndex) { t.Error("a document of another repository was read") }); err != nil || next != 0 {
		t.Fatal(next, err)
	}
	parts := searchPackPG(t, ctx, storage, repo, long, short)
	if parts.Events != len(texts)+2 {
		t.Fatalf("a pack of %d events", parts.Events)
	}
	if err := storage.PutSearchPack(ctx, repo, parts, nil); err != nil {
		t.Fatal(err)
	}
	listed, err := storage.ListSearchPacks(ctx, repo)
	if err != nil || len(listed) != 1 || listed[0].Size < len(parts.Words) {
		t.Fatal("the packs of the repository", listed, err)
	}
	pack := listed[0].ID
	read, err := storage.ReadSearchPacks(ctx, repo, []int64{pack, pack + 1000})
	if err != nil || !reflect.DeepEqual(read, []domain.StoredSearchPack{{ID: pack, Docs: parts.Docs, Words: parts.Words, Starts: parts.Starts, First: parts.Lists[0]}}) {
		t.Fatal("the pack as it is read", err)
	}
	if hidden, err := storage.ReadSearchPacks(ctx, other, []int64{pack}); err != nil || len(hidden) != 0 {
		t.Fatal("a pack of another repository", hidden, err)
	}
	lists, err := storage.ReadWholeSearchPack(ctx, pack, false)
	if err != nil || !reflect.DeepEqual(lists, parts.Lists) {
		t.Fatal("the lists of the pack", len(lists), len(parts.Lists), err)
	}
	marks, err := storage.ReadWholeSearchPack(ctx, pack, true)
	if err != nil || !reflect.DeepEqual(marks, parts.Marks) {
		t.Fatal("the marks of the pack", err)
	}
	one, two, gone := domain.SearchPackGroup{Pack: pack, Place: 3}, domain.SearchPackGroup{Pack: pack, Marks: true, Place: 1}, domain.SearchPackGroup{Pack: pack, Place: 100000}
	groups, err := storage.ReadSearchPackGroups(ctx, []domain.SearchPackGroup{two, one, gone})
	if err != nil || !reflect.DeepEqual(groups, map[domain.SearchPackGroup][]byte{one: parts.Lists[3], two: parts.Marks[1]}) {
		t.Fatal("two groups of the pack", len(groups), err)
	}

	// Events by their place, as the read index gives them.
	places := []domain.ConversationEventPlace{{Doc: short, Event: 1}, {Doc: long, Event: 0}, {Doc: long, Event: 1299}, {Doc: long, Event: 1300}, {Doc: long, Event: 128}, {Doc: other, Event: 0}}
	events, err := storage.ReadConversationEventsAt(ctx, repo, places)
	if err != nil || len(events) != len(places) || events[3] != nil || events[5] != nil {
		t.Fatal("the events", events, err)
	}
	blocks, err := storage.ListConversationBlocks(ctx, repo, []domain.ContentHash{long, short})
	if err != nil {
		t.Fatal(err)
	}
	for place, at := range places {
		if events[place] == nil {
			continue
		}
		listed := blocks[at.Doc]
		number := 0
		for number+1 < len(listed) && listed[number+1].FirstEvent <= at.Event {
			number++
		}
		want, err := storage.ReadConversationEvents(ctx, repo, []domain.ConversationEventRef{{Doc: at.Doc, Block: listed[number], Ordinal: at.Event - listed[number].FirstEvent}})
		if err != nil || !reflect.DeepEqual(events[place], want[0]) || want[0] == nil || want[0].Index != at.Event {
			t.Fatalf("event %d: %+v, want %+v %v", at.Event, events[place], want, err)
		}
	}
	if holds, err := storage.HoldingConversationEvents(ctx, repo, "says word1", places); err != nil || !reflect.DeepEqual(holds, []bool{false, false, true, false, true, false}) {
		t.Fatal("the events that hold a text", holds, err)
	}
	if hidden, err := storage.ReadConversationEventsAt(ctx, other, places[:2]); err != nil || hidden[0] != nil || hidden[1] != nil {
		t.Fatal("events of another repository", hidden, err)
	}
	if hidden, err := storage.HoldingConversationEvents(ctx, other, "event", places); err != nil || slices.Contains(hidden, true) {
		t.Fatal("texts of another repository", hidden, err)
	}

	// A pack takes the place of others only while all of them are there.
	small := searchPackPG(t, ctx, storage, repo, short)
	for _, replaced := range [][]int64{{pack, pack + 1000}, {pack + 1000}} {
		if err := storage.PutSearchPack(ctx, repo, small, replaced); !errors.Is(err, domain.ErrConflict) {
			t.Fatal("a pack replaced one that is not there:", err)
		}
	}
	if err := storage.PutSearchPack(ctx, other, small, []int64{pack}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("a pack replaced one of another repository:", err)
	}
	if left, err := storage.ListSearchPacks(ctx, repo); err != nil || !reflect.DeepEqual(left, listed) {
		t.Fatal("a refused pack changed something", left, err)
	}
	if err := storage.PutSearchPack(ctx, repo, small, []int64{pack}); err != nil {
		t.Fatal(err)
	}
	ages, err := storage.SearchPackAges(ctx, repo)
	if _, old := ages[pack]; err != nil || len(ages) != 1 || old {
		t.Fatal("the packs after one was replaced", ages, err)
	}
	if left, err := storage.ReadSearchPackGroups(ctx, []domain.SearchPackGroup{one}); err != nil || len(left) != 0 {
		t.Fatal("the groups of a replaced pack are still there", err)
	}
	for id := range ages {
		if err := storage.PutSearchPack(ctx, repo, domain.ConversationPackParts{}, []int64{id}); err != nil {
			t.Fatal(err)
		}
	}
	if left, err := storage.ListSearchPacks(ctx, repo); err != nil || len(left) != 0 {
		t.Fatal("a pack of nothing was stored", left, err)
	}
}

// A repository is named while it changed since its packs were checked, or
// they were not finished then. Its reports are kept for the database they are
// of. As soon as it is deleted nothing of it is left, and nothing is stored.
func TestPGSearchRepositories(t *testing.T) {
	ctx := context.Background()
	storage, _ := chunkReusePG(t)
	exec := func(statement string, arguments ...any) {
		t.Helper()
		if _, err := storage.db(ctx).Exec(ctx, statement, arguments...); err != nil {
			t.Fatal(err)
		}
	}
	number := func(statement string, arguments ...any) (count int) {
		t.Helper()
		if err := storage.db(ctx).QueryRow(ctx, statement, arguments...).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	repo, _ := rootPGRepo(t, ctx, storage)
	empty, _ := rootPGRepo(t, ctx, storage)
	behind := func(repo domain.ContentHash) bool {
		t.Helper()
		for after := domain.ContentHash(""); ; {
			next, err := storage.NextSearchRepository(ctx, after, []byte("rep"))
			if err != nil {
				t.Fatal(err)
			}
			if next == "" || next == repo {
				return next == repo
			}
			if next <= after {
				t.Fatalf("%s after %s", next, after)
			}
			after = next
		}
	}
	var account string
	if err := storage.db(ctx).QueryRow(ctx, `SELECT owner_id FROM repositories WHERE id=(SELECT repository_id FROM repos WHERE id=$1)`, string(repo)).Scan(&account); err != nil {
		t.Fatal(err)
	}
	session := func(name string) {
		t.Helper()
		exec(`INSERT INTO anchored_sessions (repo_id, provider, session_id, uploader, body, body_hash, revision, created_at, updated_at)
VALUES ($1, 'claude', $2, $3, '{}', 'sha256:'||repeat('0', 64), 1, now(), now())`, string(repo), name, account)
		if err := storage.AdvanceRepositoryRevision(ctx, repo, false); err != nil {
			t.Fatal(err)
		}
	}
	session("one")
	if !behind(repo) || behind(empty) {
		t.Fatal("a repository with a session is not behind, or one without any is")
	}
	revision := func() domain.RepositoryRevision {
		t.Helper()
		at, err := storage.RepositoryRevision(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	checked := revision()
	if err := storage.PutSearchReports(ctx, repo, []byte("early")); err != nil {
		t.Fatal(err)
	}
	if read, err := storage.ReadSearchReports(ctx, repo); err != nil || read != nil {
		t.Fatal("reports of a repository without a state were kept", read, err)
	}
	for again, want := range map[time.Duration]bool{0: true, -time.Second: true, time.Hour: false} {
		if err := storage.PutSearchState(ctx, repo, checked, &again); err != nil {
			t.Fatal(err)
		}
		if behind(repo) != want {
			t.Fatalf("a repository to be looked at again after %s is behind: %v", again, !want)
		}
	}
	if err := storage.PutSearchState(ctx, repo, checked, nil); err != nil {
		t.Fatal(err)
	}
	if behind(repo) {
		t.Fatal("a repository nothing is left to do for is behind")
	}
	session("two")
	if revision() == checked || !behind(repo) {
		t.Fatal("a repository that changed is not behind")
	}

	if err := storage.PutSearchState(ctx, repo, revision(), nil); err != nil {
		t.Fatal(err)
	}
	if _, kept, err := storage.SearchReportsAge(ctx, repo, nil); err != nil || kept {
		t.Fatal("reports are kept of a repository none were given for", err)
	}
	if err := storage.PutSearchReports(ctx, repo, []byte("other reports")); err != nil {
		t.Fatal(err)
	}
	if _, kept, err := storage.SearchReportsAge(ctx, repo, []byte("rep")); err != nil || kept || !behind(repo) {
		t.Fatal("reports in another format are kept", err)
	}
	if err := storage.PutSearchReports(ctx, repo, []byte("reports")); err != nil {
		t.Fatal(err)
	}
	if behind(repo) {
		t.Fatal("a repository whose reports are stored is behind")
	}
	age, kept, err := storage.SearchReportsAge(ctx, repo, []byte("rep"))
	if read, readErr := storage.ReadSearchReports(ctx, repo); err != nil || !kept || age < 0 || age > time.Minute || readErr != nil || string(read) != "reports" {
		t.Fatalf("the reports kept: %q %v %v %v %v", read, age, kept, err, readErr)
	}
	// The same rows in another database server, as after a restore.
	exec(`UPDATE search_repositories SET reports_of=reports_of+1 WHERE repo_id=$1`, string(repo))
	if read, err := storage.ReadSearchReports(ctx, repo); err != nil || read != nil {
		t.Fatal("reports of another database server", read, err)
	}
	if _, kept, err := storage.SearchReportsAge(ctx, repo, []byte("rep")); err != nil || kept || !behind(repo) {
		t.Fatal("reports of another database server have an age", err)
	}

	pack := searchPackPG(t, ctx, storage, repo, searchPackDocPG(t, ctx, storage, repo, "One Parser."))
	if err := storage.PutSearchPack(ctx, repo, pack, nil); err != nil {
		t.Fatal(err)
	}
	left := func() int {
		return number(`SELECT (SELECT count(*) FROM search_packs WHERE repo_id=$1)+(SELECT count(*) FROM search_repositories WHERE repo_id=$1)+(SELECT count(*) FROM search_pack_groups g WHERE NOT EXISTS (SELECT 1 FROM search_packs p WHERE p.pack=g.pack))`, string(repo))
	}
	if left() != 2 {
		t.Fatal("a pack and a state were not stored")
	}
	exec(`UPDATE repositories SET deleted_at=now(), slug='', owner_username='' WHERE id=(SELECT repository_id FROM repos WHERE id=$1)`, string(repo))
	if left() != 0 {
		t.Fatal("something is left of a deleted repository")
	}
	if behind(repo) {
		t.Fatal("a deleted repository is behind")
	}
	if err := storage.PutSearchPack(ctx, repo, pack, nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("a pack of a deleted repository:", err)
	}
	if err := storage.PutSearchState(ctx, repo, revision(), nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("the state of a deleted repository:", err)
	}
	if left() != 0 {
		t.Fatal("something was stored for a deleted repository")
	}
	// Restored, it is filled again.
	exec(`UPDATE repositories SET deleted_at=NULL WHERE id=(SELECT repository_id FROM repos WHERE id=$1)`, string(repo))
	if !behind(repo) {
		t.Fatal("a restored repository is not behind")
	}
	if err := storage.PutSearchPack(ctx, repo, pack, nil); err != nil {
		t.Fatal(err)
	}
	if err := storage.PutSearchState(ctx, repo, revision(), nil); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM repos WHERE id=$1`, string(repo))
	if left() != 0 {
		t.Fatal("something is left of a repository that is gone")
	}
	if err := storage.PutSearchPack(ctx, repo, pack, nil); err == nil {
		t.Fatal("a pack of a repository that is gone was stored")
	}
}

// The titles of the pull requests are those of the pull requests.
func TestPGRemotePullTitles(t *testing.T) {
	ctx := context.Background()
	storage, _ := chunkReusePG(t)
	repo, _ := rootPGRepo(t, ctx, storage)
	for number := range 4 {
		pull := domain.RemotePull{Number: number + 1, Title: "Title \"" + strings.Repeat("x", number+1) + "\"", State: "open", HeadRef: fmt.Sprintf("topic-%d", number), HeadSHA: strings.Repeat("a", 40), BaseRef: "main",
			Commits: []string{strings.Repeat("a", 40)}, UpdatedAt: time.Date(2026, 12, 1, 10, number, number, 0, time.UTC)}
		if err := storage.PutRemotePull(ctx, repo, pull); err != nil {
			t.Fatal(err)
		}
	}
	pulls, err := storage.ListRemotePulls(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]domain.RemotePull, len(pulls))
	for index, pull := range pulls {
		want[index] = domain.RemotePull{Number: pull.Number, Title: pull.Title, HeadRef: pull.HeadRef, UpdatedAt: pull.UpdatedAt}
	}
	if got, err := storage.ListRemotePullTitles(ctx, repo); err != nil || len(got) != 4 || !reflect.DeepEqual(got, want) {
		t.Fatalf("the titles: %+v %v, want %+v", got, err, want)
	}
}
