//go:build postgres

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// packing is a worker that does not rest.
func (f *pgSearchFixture) packing(t *testing.T) *SearchPacking {
	t.Helper()
	worker, err := NewSearchPacking(SearchPackingConfig{Metadata: f.storage, Blobs: f.storage, Repositories: f.storage})
	if err != nil {
		t.Fatal(err)
	}
	worker.rest = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return worker
}

// exec runs a statement on the database of the fixture.
func (f *pgSearchFixture) exec(t *testing.T, statement string, arguments ...any) {
	t.Helper()
	db, err := pgxpool.New(context.Background(), collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(context.Background(), statement, arguments...); err != nil {
		t.Fatal(err)
	}
}

// pack brings the packs of the fixture's repository up to date.
func (f *pgSearchFixture) pack(t *testing.T, worker *SearchPacking) {
	t.Helper()
	for range 100 {
		if more, err := worker.repository(systemTestContext(), f.repo); err != nil {
			t.Fatal(err)
		} else if !more {
			return
		}
	}
	t.Fatal("the packs are never up to date")
}

// packedSearchTexts are the words of the random conversations: a few that
// are frequent, many that are not, and some without space around them.
var packedSearchTexts = []string{"the", "the", "the", "parser", "Parser", "session", "of", "of", "is", "a", "x", "foo.bar", "foo_bar", "=>", "--flag", "100%", "it's", "(see", "note)",
	"\ud55c\uad6d\uc5b4", "\ud55c\uad6d", "\u6f22\u5b57\u304b\u306a", "\u6f22", "caf\u00e9", "\u0130stanbul", "re\u0301sume\u0301", "\U0001f600", "\\", "\"quoted\"", "tab\tbed", "line\nbreak",
	strings.Repeat("abcdef", 15), "0123456789abcdef0123456789abcdef01234567"}

func packedSearchText(random *rand.Rand) string {
	words := make([]string, random.IntN(9))
	for index := range words {
		if words[index] = packedSearchTexts[random.IntN(len(packedSearchTexts))]; random.IntN(5) == 0 {
			words[index] = fmt.Sprintf("word%d", random.IntN(400))
		}
	}
	separator := " "
	if random.IntN(6) == 0 {
		separator = []string{"", ".", "\n", "  "}[random.IntN(4)]
	}
	return strings.Join(words, separator)
}

func packedSearchQuery(random *rand.Rand) string {
	runes := []rune(packedSearchText(random) + " " + packedSearchText(random))
	from := random.IntN(len(runes))
	return string(runes[from:min(len(runes), from+3+random.IntN(12))])
}

// randomConversation stores a conversation of one or two documents whose
// events are of every kind, and gives the texts a search finds.
func (f *pgSearchFixture) randomConversation(t *testing.T, random *rand.Rand, events int) (*domain.AnchoredContent, []string) {
	t.Helper()
	content := &domain.AnchoredContent{Events: events}
	var texts []string
	for first := 0; first < events; {
		count := events - first
		if first == 0 && random.IntN(3) == 0 {
			count = 1 + random.IntN(events)
		}
		doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
		doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = "2", "codex"
		for index := first; index < first+count; index++ {
			event := domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: []domain.Role{domain.RoleUser, domain.RoleAssistant, domain.RoleSystem}[random.IntN(3)],
				Blocks: []domain.ContentBlock{{Type: "text", Text: packedSearchText(random)}}}
			if random.IntN(4) > 0 {
				event.TS = time.Date(2026, 12, 1, 10, index, random.IntN(60), random.IntN(3)*1000, time.UTC).Format(time.RFC3339Nano)
			}
			if random.IntN(5) == 0 {
				event.AgentMessage, event.AgentAuthor = true, "/root/reviewer"
			}
			if random.IntN(40) == 0 {
				// Too long for its start to say when it was.
				event.Blocks[0].Text += strings.Repeat(" padding", 3000)
			}
			doc.CIR.Events = append(doc.CIR.Events, event)
		}
		raw, err := domain.CanonicalBytes(doc.CIR)
		if err != nil {
			t.Fatal(err)
		}
		doc.Hash = domain.HashContent(raw)
		if _, err := f.storage.PutDoc(systemTestContext(), f.repo, doc); err != nil {
			t.Fatal(err)
		}
		index, err := domain.BuildDocReadIndex(doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range index.Events {
			texts = append(texts, strings.ToLower(event.Text))
		}
		content.Parts = append(content.Parts, domain.AnchoredContentPart{Doc: doc.Hash, Events: count})
		first += count
	}
	return content, texts
}

// packedSearchHit is what tells one conversation hit from another.
type packedSearchHit struct {
	session string
	event   int
}

// looseWant looks for the words of a query as a search does after nothing had
// the phrase, but in each text the reader is given.
func looseWant(query string, directory *anchoredSearchDirectory, reader string, texts map[string][]string, titles []string) (string, []packedSearchHit) {
	words := domain.NewSearchWords(query)
	type part struct {
		session     string
		first, last int
	}
	var parts []part
	open := func(visit func(session string, event int, text string)) {
		for _, part := range parts {
			for event := part.first; event < part.last; event++ {
				visit(part.session, event, texts[part.session][event])
			}
		}
	}
	titles = slices.Clone(titles)
	for _, report := range directory.reports {
		view, ok := report.view(reader)
		if !ok {
			continue
		}
		for _, held := range view.Body.OpenParts() {
			parts = append(parts, part{view.SessionID, held.FirstEvent, held.FirstEvent + held.Events})
		}
		for _, segment := range view.Body.Segments {
			for _, commit := range segment.Commits {
				titles = append(titles, strings.ToLower(commit.Subject))
			}
		}
	}
	for number, word := range words {
		for _, way := range append([]domain.SearchWord{word}, word.Looser(true)...) {
			held := slices.ContainsFunc(titles, way.Held)
			open(func(_ string, _ int, text string) { held = held || way.Held(text) })
			if held {
				words[number] = way
				break
			}
		}
	}
	count := func(text string) int { return len(heldWords(words, text)) }
	list := func(need, most int) []packedSearchHit {
		var hits []packedSearchHit
		given := map[string]int{}
		for held := most; held >= need; held-- {
			open(func(session string, event int, text string) {
				if count(text) == held && given[session] < domain.AnchoredSearchSessionHits && len(hits) < domain.AnchoredSearchKindLimit {
					given[session]++
					hits = append(hits, packedSearchHit{session, event})
				}
			})
		}
		return hits
	}
	titled := func(need int) bool {
		return slices.ContainsFunc(titles, func(title string) bool { return count(title) >= need })
	}
	all := len(words)
	if all == 0 {
		return "", nil
	}
	if hits := list(all, all); len(hits) > 0 || titled(all) {
		return "message", hits
	}
	var hits []packedSearchHit
	given := map[string]int{}
	for _, part := range parts {
		together, best, most := map[int]bool{}, 0, 0
		for event := part.first; event < part.last; event++ {
			text := texts[part.session][event]
			for number, word := range words {
				together[number] = together[number] || word.Held(text)
			}
			if held := count(text); held > most {
				best, most = event, held
			}
		}
		if len(together) > 0 && !slices.Contains(slices.Collect(maps.Values(together)), false) && given[part.session] < domain.AnchoredSearchSessionHits && len(hits) < domain.AnchoredSearchKindLimit {
			given[part.session]++
			hits = append(hits, packedSearchHit{part.session, best})
		}
	}
	if len(hits) > 0 {
		return "segment", hits
	}
	if need := max(2, (3*all+4)/5); all > 2 {
		if hits := list(need, all-1); len(hits) > 0 || titled(need) {
			return "some", hits
		}
	}
	return "", nil
}

// A search with packs finds what a look at each text the reader is given
// finds, however old the packs are, and says the same of it as a search that
// reads each document.
func TestPGPackedSearchFindsWhatTheTextsHold(t *testing.T) {
	fixture := newPGSearchFixture(t)
	repo := fixture.repo
	random := rand.New(rand.NewPCG(210, 3))
	readers := map[string]context.Context{"member-a": anchoredActor(fixture.users["member-a"]), "member-b": anchoredActor(fixture.users["member-b"]), "a visitor": context.Background()}
	texts := map[string][]string{}
	put := func(name, account string, events int) {
		t.Helper()
		body := fixture.report(t, name, 6)
		body.Content, texts[name] = fixture.randomConversation(t, random, events)
		// The parts of a report: one that is pushed, one that is not, and
		// one after the last commit.
		first, second := random.IntN(events+1), 0
		second = first + random.IntN(events-first+1)
		part := func(from, to int) domain.AnchoredRange {
			return domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: from, LastOrdinal: max(from, to-1), FirstEvent: from, Events: to - from}
		}
		body.Records = events
		commits := [][]domain.AnchoredCommit{body.Segments[0].Commits, body.Segments[1].Commits}
		body.Segments = nil
		for number, at := range [][2]int{{0, first}, {first, second}} {
			if at[1] > at[0] {
				body.Segments = append(body.Segments, domain.AnchoredSegment{AnchoredRange: part(at[0], at[1]), Commits: commits[number]})
			}
		}
		if body.Uncommitted.AnchoredRange = part(second, events); second == events {
			body.Uncommitted = nil
		}
		if _, err := fixture.service.PutAnchoredSession(readers[account], repo, domain.ProviderCodex, name, body); err != nil {
			t.Fatal(err)
		}
	}
	worker := fixture.packing(t)
	kept := NewService(fixture.storage, fixture.storage, fixture.storage)
	_, remote, err := kept.readSearchedRemote(systemTestContext(), repo)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, commit := range remote.commits {
		titles = append(titles, commit.Lower)
	}
	for _, branch := range remote.branches {
		titles = append(titles, branch.low)
	}
	loosely := map[string]int{}
	compare := func(when string, rounds int, whole bool) {
		t.Helper()
		plain := NewService(fixture.storage, fixture.storage, fixture.storage)
		plain.searchUnkept.Store(true)
		found := 0
		for round := range rounds {
			asked := packedSearchQuery(random)
			if round%4 == 3 {
				// Words that seldom are in one message.
				asked = fmt.Sprintf("word%d word%d", random.IntN(400), random.IntN(400))
			}
			query, err := domain.NormalizeAnchoredSearchQuery(asked)
			if err != nil || len([]rune(query)) < domain.AnchoredSearchTextMin {
				continue
			}
			for name, reader := range readers {
				directory, err := repositoryRead(systemTestContext(), plain, func(bound context.Context) (*anchoredSearchDirectory, error) {
					return plain.anchoredSearchReports(bound, repo, &anchoredSearchTimes{})
				})
				if err != nil {
					t.Fatal(err)
				}
				var want []packedSearchHit
				more := false
				for _, report := range directory.reports {
					view, ok := report.view(fixture.users[name])
					if !ok {
						continue
					}
					ofSession := 0
					for event, text := range texts[report.session.SessionID] {
						if _, _, open := view.Body.EventPart(event); !open || !strings.Contains(text, query) {
							continue
						}
						if ofSession == domain.AnchoredSearchSessionHits || len(want) == domain.AnchoredSearchKindLimit {
							more = true
							break
						}
						ofSession++
						want = append(want, packedSearchHit{report.session.SessionID, event})
					}
				}
				found += len(want)
				fresh := NewService(fixture.storage, fixture.storage, fixture.storage)
				reference, err := plain.SearchAnchored(reader, repo, query)
				if err != nil {
					t.Fatal(err)
				}
				for from, server := range map[string]*Service{"kept": kept, "fresh": fresh} {
					got, err := server.SearchAnchored(reader, repo, query)
					if err != nil {
						t.Fatalf("%s, %s asked for %q (%s): %v", when, name, query, from, err)
					}
					var hits []packedSearchHit
					for _, hit := range got.Hits {
						if hit.Kind == domain.AnchoredHitSegment {
							hits = append(hits, packedSearchHit{hit.SessionID, *hit.Event})
						}
					}
					if len(want) == 0 && len(phraseAnswer(got).Hits) == 0 {
						// Nothing has the phrase: the words are looked for.
						if whole {
							match, loose := looseWant(query, directory, fixture.users[name], texts, titles)
							if loosely[match]++; got.Match != match || !slices.Equal(hits, loose) {
								t.Fatalf("%s, %s asked for the words of %q (%s):\n got %s %v\nwant %s %v", when, name, query, from, got.Match, hits, match, loose)
							}
						}
						continue
					}
					if !slices.Equal(hits, want) {
						t.Fatalf("%s, %s asked for %q (%s):\n got %v\nwant %v", when, name, query, from, hits, want)
					}
					if whole && more && !got.Truncated {
						t.Fatalf("%s, %s asked for %q (%s): the answer does not say that there is more", when, name, query, from)
					}
					if whole && !more && got.Truncated && len(got.Hits) < domain.AnchoredSearchKindLimit {
						t.Fatalf("%s, %s asked for %q (%s): the answer says that there is more", when, name, query, from)
					}
					// Everything the answer says, as it is sent.
					one, _ := json.Marshal(got.Hits)
					other, _ := json.Marshal(reference.Hits)
					if string(one) != string(other) {
						t.Fatalf("%s, %s asked for %q (%s):\n got %s\nwant %s", when, name, query, from, one, other)
					}
				}
			}
		}
		if found < rounds {
			t.Fatalf("%s: %d hits in %d rounds", when, found, rounds)
		}
	}
	covered := func() (packs, docs int) {
		t.Helper()
		set, err := kept.searchPacks(systemTestContext(), repo, nil)
		if err != nil {
			t.Fatal(err)
		}
		if set == nil {
			return 0, 0
		}
		return len(set.packs), len(set.docs)
	}

	accounts := []string{"member-a", "member-b"}
	for number := range 12 {
		put(fmt.Sprintf("session-%02d", number), accounts[number%2], 1+random.IntN(40))
	}
	put("long-session", "member-a", 700)
	compare("before any pack", 15, false)
	fixture.pack(t, worker)
	if packs, docs := covered(); packs != 1 || docs < 13 {
		t.Fatalf("%d documents in %d packs", docs, packs)
	}
	compare("with one pack", 40, true)

	// Conversations the packs do not hold yet, and ones that went on.
	for number := range 6 {
		put(fmt.Sprintf("session-%02d", 3*number), accounts[number%2], 1+random.IntN(60))
	}
	compare("with a pack that is behind", 20, false)
	for number := range 8 {
		put(fmt.Sprintf("later-%02d", number), accounts[number%2], 1+random.IntN(20))
		fixture.pack(t, worker)
	}
	if packs, _ := covered(); packs < 2 || packs > 6 {
		t.Fatalf("%d packs after eight uploads", packs)
	}
	compare("with several packs", 40, true)

	for _, name := range []string{"session-01", "long-session"} {
		if _, err := fixture.service.SetAnchoredSessionArchived(readers["member-"+map[bool]string{true: "a", false: "b"}[name == "long-session"]], repo, domain.ProviderCodex, name, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fixture.service.RemoveAnchoredSession(readers["member-a"], repo, domain.ProviderCodex, "session-02"); err != nil {
		t.Fatal(err)
	}
	compare("after some were archived and one removed", 20, true)
	fixture.pack(t, worker)
	compare("after the packs were cleaned", 20, true)
	for _, match := range []string{domain.AnchoredMatchMessage, domain.AnchoredMatchSegment, domain.AnchoredMatchSome, ""} {
		if loosely[match] == 0 {
			t.Errorf("no query without its phrase was answered with %q: %v", match, loosely)
		}
	}
	set, err := kept.searchPacks(systemTestContext(), repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	directory := kept.searchDirectories.get(repo)
	for _, report := range directory.reports {
		for _, doc := range report.session.Body.Content.Docs() {
			if report.session.SessionID == "long-session" && set.holds(doc) {
				t.Fatal("most of a pack was not searched any more, and it was not made again")
			}
		}
	}
}

// movedPacksStore is a store whose packs are replaced while a search runs.
type movedPacksStore struct {
	*store.PostgresStore
	before func()
}

func (s *movedPacksStore) ReadSearchPackGroups(ctx context.Context, groups []domain.SearchPackGroup) (map[domain.SearchPackGroup][]byte, error) {
	if before := s.before; before != nil && !groups[0].Marks {
		s.before = nil
		before()
	}
	return s.PostgresStore.ReadSearchPackGroups(ctx, groups)
}

// stoppedPacksStore fails when a number of packs were stored.
type stoppedPacksStore struct {
	outbound.SearchIndexStore
	left int
}

var errStoppedPacks = errors.New("stopped")

func (s *stoppedPacksStore) PutSearchPack(ctx context.Context, repo domain.ContentHash, pack domain.ConversationPackParts, replaced []int64) error {
	if s.left--; s.left < 0 {
		return errStoppedPacks
	}
	return s.SearchIndexStore.PutSearchPack(ctx, repo, pack, replaced)
}

// Whatever is wrong with the packs, a search answers as it does without them.
func TestPGSearchAnswersWhateverThePacksAre(t *testing.T) {
	fixture := newPGSearchFixture(t)
	service, storage, repo := fixture.service, fixture.storage, fixture.repo
	alice, bob := anchoredActor(fixture.users["member-a"]), anchoredActor(fixture.users["member-b"])
	put := func(name string, events int) {
		t.Helper()
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, fixture.report(t, name, events)); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(statement string) {
		t.Helper()
		fixture.exec(t, statement, string(repo))
	}
	answers := func(server *Service) string {
		t.Helper()
		var said []any
		for _, reader := range []context.Context{alice, bob} {
			for _, query := range []string{"lexer", "of session-1", "event 1 of session-2 talks", "nothing says this", "it_is \\"} {
				got, err := server.SearchAnchored(reader, repo, query)
				if err != nil {
					t.Fatal(err)
				}
				said = append(said, query, got.Hits)
			}
		}
		raw, err := json.Marshal(said)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for number := range 9 {
		put(fmt.Sprintf("session-%d", number), 9+number)
	}
	plain := NewService(storage, storage, storage)
	plain.searchUnkept.Store(true)
	want := answers(plain)
	check := func(when string, server *Service) {
		t.Helper()
		if got := answers(server); got != want {
			t.Fatalf("%s:\n got %s\nwant %s", when, got, want)
		}
	}
	fresh := func() *Service { return NewService(storage, storage, storage) }

	// A worker that stops anywhere leaves what it stored, and the next one
	// goes on from there.
	worker := fixture.packing(t)
	worker.turn = 0
	if more, err := worker.repository(systemTestContext(), repo); err != nil || !more {
		t.Fatal("a turn without time packed everything", more, err)
	}
	worker.turn = time.Minute
	worker.store = &stoppedPacksStore{SearchIndexStore: storage}
	if _, err := worker.repository(systemTestContext(), repo); !errors.Is(err, errStoppedPacks) {
		t.Fatal("a worker that stops:", err)
	}
	check("before any pack", fresh())
	worker.store = storage
	fixture.pack(t, worker)
	check("with the packs", fresh())
	if packs, err := storage.ListSearchPacks(systemTestContext(), repo); err != nil || len(packs) != 1 {
		t.Fatal("packs", packs, err)
	}

	// The packs are put together while a search reads them, and while the
	// server keeps the ones there were.
	moved := &movedPacksStore{PostgresStore: storage}
	keeps := NewService(moved, moved, moved)
	check("a server that keeps the packs", keeps)
	put("session-9", 9)
	want = answers(plain)
	fixture.pack(t, worker)
	check("after another pack", keeps)
	replace := func() {
		packs, err := storage.ListSearchPacks(systemTestContext(), repo)
		if err != nil {
			t.Error(err)
			return
		}
		var sources []domain.ConversationPackSource
		var replaced []int64
		set, err := readSearchPacks(systemTestContext(), storage, repo, packs, nil)
		if err != nil {
			t.Error(err)
			return
		}
		for _, pack := range set.packs {
			lists, listErr := storage.ReadWholeSearchPack(systemTestContext(), pack.id, false)
			marks, markErr := storage.ReadWholeSearchPack(systemTestContext(), pack.id, true)
			if listErr != nil || markErr != nil {
				t.Error(listErr, markErr)
				return
			}
			sources, replaced = append(sources, domain.ConversationPackSource{Pack: pack.pack, Lists: lists, Marks: marks}), append(replaced, pack.id)
		}
		merged, err := domain.MergeConversationPacks(sources, func(domain.ContentHash) bool { return true })
		if err == nil {
			err = storage.PutSearchPack(systemTestContext(), repo, merged, replaced)
		}
		if err != nil {
			t.Error(err)
		}
	}
	moved.before = replace
	check("while the packs are put together", keeps)
	if moved.before != nil {
		t.Fatal("the packs were not put together")
	}
	moved.before = func() { exec(`DELETE FROM search_packs WHERE repo_id=$1`) }
	check("while the packs are deleted", keeps)
	check("without packs", fresh())
	fixture.pack(t, worker)

	// Packs that say something else than the texts, or nothing.
	for what, statement := range map[string]string{
		"short words": `UPDATE search_packs SET words=substring(words FROM 1 FOR length(words)-1) WHERE repo_id=$1`,
		"documents":   `UPDATE search_packs SET docs=substring(docs FROM 1 FOR 40) WHERE repo_id=$1`,
		"lists":       `UPDATE search_pack_groups SET body='\xffffff' WHERE kind=1 AND pack IN (SELECT pack FROM search_packs WHERE repo_id=$1)`,
		"no lists":    `DELETE FROM search_pack_groups WHERE kind=1 AND pack IN (SELECT pack FROM search_packs WHERE repo_id=$1)`,
		"marks":       `UPDATE search_pack_groups SET body='\xffffff' WHERE kind=2 AND pack IN (SELECT pack FROM search_packs WHERE repo_id=$1)`,
		"no marks":    `DELETE FROM search_pack_groups WHERE kind=2 AND pack IN (SELECT pack FROM search_packs WHERE repo_id=$1)`,
		"reports":     `UPDATE search_repositories SET reports=substring(reports FROM 1 FOR 100) WHERE repo_id=$1`,
		"old reports": `UPDATE search_repositories SET reports='old' WHERE repo_id=$1`,
	} {
		exec(statement)
		check(what, fresh())
		exec(`DELETE FROM search_packs WHERE repo_id=$1`)
		exec(`DELETE FROM search_repositories WHERE repo_id=$1`)
		fixture.pack(t, worker)
	}
	// The lists of other words: what they name is not what is asked for.
	exec(`UPDATE search_pack_groups g SET body=(SELECT o.body FROM search_pack_groups o WHERE o.pack=g.pack AND o.kind=1 AND o.place=(SELECT max(place) FROM search_pack_groups m WHERE m.pack=g.pack AND m.kind=1)-g.place)
 WHERE kind=1 AND pack IN (SELECT pack FROM search_packs WHERE repo_id=$1)`)
	for _, reader := range []context.Context{alice, bob} {
		for _, query := range []string{"lexer", "names", "quoted"} {
			got, err := fresh().SearchAnchored(reader, repo, query)
			if err != nil {
				t.Fatal(err)
			}
			for _, hit := range got.Hits {
				if hit.Kind == domain.AnchoredHitSegment && !strings.Contains(strings.ToLower(hit.Snippet), query) {
					t.Fatalf("a hit for %q says %q", query, hit.Snippet)
				}
			}
		}
	}

	// The account may not read them.
	unpacked := fresh()
	unpacked.searchUnpacked.Store(true)
	check("without rights on the packs", unpacked)
}

// The reports stored for a server that starts are used only as far as they
// are those of the repository, and are few to read.
func TestPGStoredSearchReports(t *testing.T) {
	fixture := newPGSearchFixture(t)
	storage, repo := fixture.storage, fixture.repo
	alice := anchoredActor(fixture.users["member-a"])
	put := func(name string, events int) {
		t.Helper()
		if _, err := fixture.service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, fixture.report(t, name, events)); err != nil {
			t.Fatal(err)
		}
	}
	for number := range 5 {
		put(fmt.Sprintf("session-%d", number), 9)
	}
	worker := fixture.packing(t)
	fixture.pack(t, worker)
	read := func(server *Service, before *anchoredSearchDirectory) *anchoredSearchDirectory {
		t.Helper()
		directory, err := repositoryRead(systemTestContext(), server, func(bound context.Context) (*anchoredSearchDirectory, error) {
			revision, err := storage.RepositoryRevision(bound, repo)
			if err != nil {
				return nil, err
			}
			return server.currentAnchoredReports(bound, storage, repo, revision, before)
		})
		if err != nil {
			t.Fatal(err)
		}
		return directory
	}
	said := func(directory *anchoredSearchDirectory) string {
		t.Helper()
		var reports []any
		for _, report := range directory.reports {
			reports = append(reports, report.mark, report.session, report.stored, report.open, report.commits)
		}
		raw, err := json.Marshal(reports)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	same := func(when string, changed int) {
		t.Helper()
		started := NewService(storage, storage, storage)
		stored := read(started, nil)
		if all := read(started, &anchoredSearchDirectory{}); said(stored) != said(all) {
			t.Fatalf("%s: the stored reports are\n%s\nwant\n%s", when, said(stored), said(all))
		}
		if stored.changed != changed {
			t.Fatalf("%s: %d reports were read, want %d", when, stored.changed, changed)
		}
	}
	same("after they were stored", 0)
	put("session-1", 12)
	put("session-5", 6)
	// Two are new, and one of these was there before.
	same("after two more uploads", 3)
	if _, err := fixture.service.RemoveAnchoredSession(alice, repo, domain.ProviderClaude, "session-2"); err != nil {
		t.Fatal(err)
	}
	same("after one was removed", 4)
	// They are not stored again for a while, and the repository is looked
	// at again then.
	fixture.pack(t, worker)
	same("after another turn", 4)
	due := func() bool {
		t.Helper()
		next, err := storage.NextSearchRepository(systemTestContext(), domain.ContentHash(string(repo)[:len(repo)-1]), storedSearchReportsFormat())
		if err != nil {
			t.Fatal(err)
		}
		return next == repo
	}
	if due() {
		t.Fatal("the repository is to be looked at again at once")
	}
	fixture.exec(t, `UPDATE search_repositories SET reports_at=reports_at-interval '1 hour', again_at=again_at-interval '1 hour' WHERE repo_id=$1`, string(repo))
	if !due() {
		t.Fatal("the repository is not looked at again")
	}
	fixture.pack(t, worker)
	same("after they were stored again", 0)
	if due() {
		t.Fatal("the repository is looked at for ever")
	}
	// Reports of another version of the server are replaced, and dropped when
	// the new ones are too many to store: nothing would end that they are
	// looked at otherwise.
	fixture.exec(t, `UPDATE search_repositories SET reports='\x00' WHERE repo_id=$1`, string(repo))
	if !due() {
		t.Fatal("reports of another format are not replaced")
	}
	worker.reportBytes = 1
	fixture.pack(t, worker)
	if due() {
		t.Fatal("a repository with too many reports is looked at for ever")
	}
	same("with too many reports to store", 5)
	worker.reportBytes = storedSearchReportsBytes
	put("session-6", 6)
	fixture.pack(t, worker)
	same("after there are fewer again", 0)
}

// Of a repository whose conversations are more than fit, the newest are in
// the packs, also those that come after the packs are full, and the packs stay
// small enough for a search to read them.
func TestPGSearchPacksKeepTheNewestConversations(t *testing.T) {
	fixture := newPGSearchFixture(t)
	storage, repo := fixture.storage, fixture.repo
	alice := anchoredActor(fixture.users["member-a"])
	plain := NewService(storage, storage, storage)
	plain.searchUnkept.Store(true)
	var parts [][]domain.AnchoredContentPart
	put := func() {
		t.Helper()
		name := fmt.Sprintf("session-%d", len(parts))
		body := fixture.report(t, name, 30)
		if _, err := fixture.service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, body); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, body.Content.Parts)
	}
	// packed is how many of the sessions are in the packs, which are the
	// newest, and the size of the packs.
	packed := func(when string) (count, size int) {
		t.Helper()
		set, err := NewService(storage, storage, storage).searchPacks(systemTestContext(), repo, nil)
		if err != nil || set == nil {
			t.Fatal(when, set, err)
		}
		ended := false
		for number := len(parts) - 1; number >= 0; number-- {
			held := true
			for _, part := range parts[number] {
				held = held && set.holds(part.Doc)
			}
			if held && ended {
				t.Fatalf("%s: session %d of %d is in the packs, and a newer one is not", when, number, len(parts))
			}
			if ended = !held; held {
				count++
			}
		}
		return count, set.bytes()
	}
	worker := fixture.packing(t)
	for range 8 {
		put()
	}
	fixture.pack(t, worker)
	count, size := packed("with room for all")
	if count != 8 {
		t.Fatalf("%d of 8 sessions are in the packs", count)
	}
	worker.packBytes = size + size/2
	most := worker.packBytes * searchPackBytes / searchPackedBytes
	for range 12 {
		put()
		fixture.pack(t, worker)
		when := fmt.Sprintf("with %d sessions", len(parts))
		if count, size = packed(when); count < 4 || count > 10 || size > most {
			t.Fatalf("%s: %d are in packs of %d bytes, of at most %d", when, count, size, most)
		}
		for _, query := range []string{"lexer", "of session-1", fmt.Sprintf("event 1 of session-%d talks", len(parts)-1), "event 1 of session-0 talks"} {
			got, err := NewService(storage, storage, storage).SearchAnchored(alice, repo, query)
			if err != nil {
				t.Fatal(err)
			}
			want, err := plain.SearchAnchored(alice, repo, query)
			if err != nil {
				t.Fatal(err)
			}
			said, _ := json.Marshal(got.Hits)
			if meant, _ := json.Marshal(want.Hits); string(said) != string(meant) || len(want.Hits) == 0 {
				t.Fatalf("%s: %q is answered with\n%s\nwant\n%s", when, query, said, meant)
			}
		}
	}
	if more, err := worker.repository(systemTestContext(), repo); err != nil || more {
		t.Fatal("full packs are never up to date", more, err)
	}
	// From nothing, how much a conversation takes is known only once some
	// are in a pack, which here has room for all.
	fixture.exec(t, `DELETE FROM search_packs WHERE repo_id=$1`, string(repo))
	fixture.pack(t, worker)
	fixture.pack(t, worker)
	if count, size = packed("from nothing"); count < 3 || size > most {
		t.Fatalf("from nothing: %d are in packs of %d bytes, of at most %d", count, size, most)
	}
}

// Packs from before there were joints are searched as they are until their
// documents are in new ones, although nothing in the repository changed. A
// document that cannot be read for that any more does not have the repository
// looked at for ever, nor do those there is no room for.
func TestPGSearchPacksFromBeforeTheJoints(t *testing.T) {
	fixture := newPGSearchFixture(t)
	storage, repo, ctx := fixture.storage, fixture.repo, systemTestContext()
	alice := anchoredActor(fixture.users["member-a"])
	var docs []domain.ContentHash
	for number := range 6 {
		name := fmt.Sprintf("session-%d", number)
		body := fixture.report(t, name, 30)
		if _, err := fixture.service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, body); err != nil {
			t.Fatal(err)
		}
		for _, part := range body.Content.Parts {
			docs = append(docs, part.Doc)
		}
	}
	worker := fixture.packing(t)
	due := func() bool {
		t.Helper()
		next, err := storage.NextSearchRepository(ctx, domain.ContentHash(string(repo)[:len(repo)-1]), storedSearchReportsFormat())
		if err != nil {
			t.Fatal(err)
		}
		return next == repo
	}
	// jointed is how many documents the packs hold, and how many of them with
	// their joints.
	jointed := func() (held, with int) {
		t.Helper()
		set, err := NewService(storage, storage, storage).searchPacks(ctx, repo, nil)
		if err != nil {
			t.Fatal(err)
		}
		if set != nil {
			for _, doc := range set.docs {
				if held++; doc.doc.Jointed {
					with++
				}
			}
		}
		return held, with
	}
	plain := NewService(storage, storage, storage)
	plain.searchUnkept.Store(true)
	same := func(when string) {
		t.Helper()
		for _, query := range []string{"lexer", "of session-1", "event 1 of session-5 talks", "1 of session-0 ta", "of session-7"} {
			got, err := NewService(storage, storage, storage).SearchAnchored(alice, repo, query)
			if err != nil {
				t.Fatal(when, err)
			}
			want, err := plain.SearchAnchored(alice, repo, query)
			if err != nil {
				t.Fatal(when, err)
			}
			said, _ := json.Marshal(phraseAnswer(got).Hits)
			if meant, _ := json.Marshal(phraseAnswer(want).Hits); string(said) != string(meant) {
				t.Fatalf("%s: %q is answered with\n%s\nwant\n%s", when, query, said, meant)
			}
		}
	}
	// The packs lose the word that says which documents have joints.
	age := func() {
		t.Helper()
		fixture.exec(t, `UPDATE search_packs SET words=overlay(words PLACING '\x02' FROM 2 FOR 1) WHERE repo_id=$1`, string(repo))
	}

	fixture.pack(t, worker)
	if held, with := jointed(); held != len(docs) || with != held || due() {
		t.Fatal("new packs", held, with, len(docs), due())
	}
	same("with joints")
	age()
	if held, with := jointed(); held != len(docs) || with != 0 || !due() {
		t.Fatal("older packs", held, with, len(docs), due())
	}
	same("without joints")
	worker.turn = time.Nanosecond
	if more, err := worker.repository(ctx, repo); err != nil || !more {
		t.Fatal("a turn that ended before the packs were made again", more, err)
	}
	same("after a turn that ended")
	worker.turn = searchPackingTurn
	fixture.pack(t, worker)
	if held, with := jointed(); held != len(docs) || with != held || due() {
		t.Fatal("packs made again", held, with, len(docs), due())
	}
	same("with joints again")

	age()
	fixture.exec(t, `DELETE FROM doc_read_indexes_v3 WHERE hash=$1`, string(docs[0]))
	fixture.pack(t, worker)
	if held, with := jointed(); held != len(docs)-1 || with != held || due() {
		t.Fatal("packs made again without a document that is not indexed", held, with, len(docs), due())
	}
	same("without a document that is not indexed")
	age()
	worker.packBytes = 1
	fixture.pack(t, worker)
	if held, with := jointed(); held != with || due() {
		t.Fatal("packs made again that have no room", held, with, due())
	}
	same("without room")
}

// packRows says how many packs and stored states the fixture's repository has.
func (f *pgSearchFixture) packRows(t *testing.T) string {
	t.Helper()
	db, err := pgxpool.New(context.Background(), collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows string
	if err := db.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM search_packs WHERE repo_id=$1)||' '||(SELECT count(*) FROM search_repositories WHERE repo_id=$1)`, string(f.repo)).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// A deleted repository has no packs and is given none while it can still be
// restored; a restored one is packed again and found in as before.
func TestPGSearchPacksOfARestoredRepository(t *testing.T) {
	fixture := newPGSearchFixture(t)
	storage, repo, ctx := fixture.storage, fixture.repo, systemTestContext()
	alice := anchoredActor(fixture.users["member-a"])
	for number := range 3 {
		name := fmt.Sprintf("session-%d", number)
		if _, err := fixture.service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, fixture.report(t, name, 9)); err != nil {
			t.Fatal(err)
		}
	}
	worker := fixture.packing(t)
	process := func() {
		t.Helper()
		for range 100 {
			if more, err := worker.Process(ctx); err != nil {
				t.Fatal(err)
			} else if !more {
				return
			}
		}
		t.Fatal("the worker is never done")
	}
	// found is the whole answer of a server that has just started, which
	// looks only in packs when all is packed.
	found := func(packed int) string {
		t.Helper()
		server := NewService(storage, storage, storage)
		got, err := server.SearchAnchored(alice, repo, "lexer")
		if err != nil {
			t.Fatal(err)
		}
		if directory := server.searchDirectories.get(repo); directory == nil || (directory.packs == nil) != (packed == 0) || directory.packs != nil && len(directory.packs.docs) != packed {
			t.Fatalf("a search did not look in %d packed documents", packed)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	process()
	before := found(3)
	if rows := fixture.packRows(t); rows != "1 1" || !strings.Contains(before, "session-2") {
		t.Fatal("before the deletion:", rows, before)
	}

	current, err := storage.GetRepo(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := storage.GetRepository(ctx, current.RepositoryID)
	if err != nil {
		t.Fatal(err)
	}
	identity, owner := NewIdentityService(nil, storage), fixture.users["owner"]
	if err := identity.DeleteRepository(ctx, owner, repository.ID, identity.repositoryDeletionName(ctx, repository)); err != nil {
		t.Fatal(err)
	}
	if rows := fixture.packRows(t); rows != "0 0" {
		t.Fatal("the deletion left", rows)
	}
	process()
	if rows := fixture.packRows(t); rows != "0 0" {
		t.Fatal("a deleted repository was packed:", rows)
	}

	waiting, err := identity.ListDeletions(ctx, owner)
	if err != nil || len(waiting) != 1 {
		t.Fatal(waiting, err)
	}
	if _, err := identity.RestoreDeletion(ctx, owner, waiting[0].ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if after := found(0); after != before {
		t.Fatalf("restored and not packed yet:\n got %s\nwant %s", after, before)
	}
	process()
	if rows := fixture.packRows(t); rows != "1 1" {
		t.Fatal("after the restore:", rows)
	}
	if after := found(3); after != before {
		t.Fatalf("restored and packed:\n got %s\nwant %s", after, before)
	}
}

// An account that has every right on the tables and may not execute
// pg_control_system(), as on a database server that revoked it from everyone,
// searches without the packs instead of failing, and writes none.
func TestPGSearchWithoutTheRightToNameTheDatabaseServer(t *testing.T) {
	fixture := newPGSearchFixture(t)
	repo, ctx := fixture.repo, systemTestContext()
	alice := anchoredActor(fixture.users["member-a"])
	for number := range 3 {
		name := fmt.Sprintf("session-%d", number)
		if _, err := fixture.service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, fixture.report(t, name, 9)); err != nil {
			t.Fatal(err)
		}
	}
	fixture.pack(t, fixture.packing(t))
	if rows := fixture.packRows(t); rows != "1 1" {
		t.Fatal("packs and reports:", rows)
	}
	role := "cxt_search_" + suffix()
	fixture.exec(t, `CREATE ROLE `+role)
	t.Cleanup(func() { fixture.exec(t, `DROP OWNED BY `+role); fixture.exec(t, `DROP ROLE `+role) })
	fixture.exec(t, `GRANT USAGE ON SCHEMA public TO `+role)
	fixture.exec(t, `GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO `+role)
	dsn, err := url.Parse(collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	query := dsn.Query()
	query.Set("role", role)
	dsn.RawQuery = query.Encode()
	limited, err := store.NewPostgresStore(ctx, dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(limited.Close)
	may := func(want bool) {
		t.Helper()
		if readable, err := limited.SearchPacksReadable(ctx); err != nil || readable != want {
			t.Fatal("the packs are readable:", readable, err)
		}
		if writable, err := limited.SearchPacksWritable(ctx); err != nil || writable != want {
			t.Fatal("the packs are writable:", writable, err)
		}
	}
	found := func(packed bool) string {
		t.Helper()
		server := NewService(limited, limited, limited)
		got, err := server.SearchAnchored(alice, repo, "lexer")
		if err != nil {
			t.Fatal(err)
		}
		if directory := server.searchDirectories.get(repo); directory == nil || (directory.packs != nil) != packed {
			t.Fatal("a search looked in packs:", !packed)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	may(true)
	want := found(true)
	if !strings.Contains(want, "session-2") {
		t.Fatal(want)
	}

	t.Cleanup(func() { fixture.exec(t, `GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO PUBLIC`) })
	fixture.exec(t, `REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM PUBLIC`)
	may(false)
	if got := found(false); got != want {
		t.Fatalf("without the right:\n got %s\nwant %s", got, want)
	}
	worker, err := NewSearchPacking(SearchPackingConfig{Metadata: limited, Blobs: limited, Repositories: limited})
	if err != nil {
		t.Fatal(err)
	}
	bound, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	worker.Run(bound)
	if bound.Err() != nil {
		t.Fatal("a worker that may not write the packs goes on")
	}
}
