//go:build postgres

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// countedPackStore counts the groups of lists each search reads, or answers
// for none of them before the search gives up.
type countedPackStore struct {
	*store.PostgresStore
	groups *int
	stuck  bool
}

func (s countedPackStore) ReadSearchPackGroups(ctx context.Context, groups []domain.SearchPackGroup) (map[domain.SearchPackGroup][]byte, error) {
	*s.groups += len(groups)
	if s.stuck {
		<-ctx.Done()
	}
	return s.PostgresStore.ReadSearchPackGroups(ctx, groups)
}

// words stores a session of one pushed segment, one that is not pushed and the
// part after them, each of them with the texts given.
func (f *pgSearchFixture) words(t *testing.T, name string, pushed, local, rest []string) {
	t.Helper()
	first, second := len(pushed), len(pushed)+len(local)
	events := second + len(rest)
	part := func(from, to int) domain.AnchoredRange {
		return domain.AnchoredRange{First: fmt.Sprintf("m%d", from), Last: fmt.Sprintf("m%d", to-1), FirstOrdinal: from, LastOrdinal: to - 1, FirstEvent: from, Events: to - from}
	}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: events,
		Content:  f.conversation(t, slices.Concat(pushed, local, rest)...),
		Segments: []domain.AnchoredSegment{{AnchoredRange: part(0, first), Commits: []domain.AnchoredCommit{{SHA: f.pushed, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Add the Parser"}}}},
	}
	if len(local) > 0 {
		body.Segments = append(body.Segments, domain.AnchoredSegment{AnchoredRange: part(first, second), Commits: []domain.AnchoredCommit{{SHA: f.local, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Local work"}}})
	}
	if len(rest) > 0 {
		body.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: part(second, events), Places: []domain.AnchoredPlace{}, Unplaced: true}
	}
	if _, err := f.service.PutAnchoredSession(anchoredActor(f.users["member-a"]), f.repo, domain.ProviderClaude, name, body); err != nil {
		t.Fatal(err)
	}
}

// The words of a query are found in one message in any order, then in one
// segment, then most of them, also before the packs are made.
func TestPGSearchLooksForTheWordsInConversations(t *testing.T) {
	fixture := newPGSearchFixture(t)
	repo, worker := fixture.repo, fixture.packing(t)
	texts := []string{
		"The decision was David's: we bill by the hour.",
		"A slot is free when nobody booked that time.",
		"When two guests want it, the later one loses the booking.",
		"Round the total up to the next cent.",
		"The Harbour office closes on the 12th; the last day is 12 November.",
		"Both shops run on the same server, so one site going down takes the other along.",
		"LedgerPro refuses the file: its first bytes are a mark for the order of bytes, and each byte counts.",
		"PlainBooks writes a loss with a minus in front, never with the sign behind.",
		"\uc5b4\uc81c \uc694\uc57d\uc744 \uace0\ucce4\uace0 \ub9c8\uc9c0\ub9c9 \ucee4\ubc0b \ubc88\ud638\ub97c \uc801\uc5c8\ub2e4.",
		"The CI job is specific to releases.",
		"We call parseConfig before anything else.",
		"\uc5b4\uc81c DB\ub97c \ubc31\uc5c5\ud588\ub2e4.",
		"0210\uc744 \uc810\uac80\ud588\ub2e4.",
		"PR\uc774 \ubcd1\ud569\ub410\ub2e4.",
		"We print the project; \ubcd1\ud569 later. The dbus daemon has no \ubc31\uc5c5.",
	}
	fixture.words(t, "session-1", texts, []string{"The heron nests by the canal."}, nil)
	fixture.words(t, "session-2", []string{"A kingfisher was seen here.", "Mina counts otters.", "The lagoon is closed in winter."}, nil, nil)

	type search struct {
		query, match string
		session      string
		event        int
		words        string
	}
	searches := []search{
		{"David decision", "message", "session-1", 0, "david decision"},
		{"free time", "message", "session-1", 1, "free time"},
		{"later booking", "message", "session-1", 2, "later book"},
		{"round up", "message", "session-1", 3, "round up"},
		{"Harbour 12 November", "message", "session-1", 4, "harbour 12 november"},
		{"same site", "message", "session-1", 5, "same site"},
		{"LedgerPro byte order mark", "message", "session-1", 6, "ledgerpro byte order mark"},
		{"PlainBooks minus sign", "message", "session-1", 7, "plainbook minus sign"},
		{"\ucee4\ubc0b\ubc88\ud638", "message", "session-1", 8, "\ucee4\ubc0b \ubc88\ud638"},
		{"\uace0\uce5c \uc694\uc57d\uc740 \ucee4\ubc0b\uc5d0", "some", "session-1", 8, "\uace0\uce5c \uc694\uc57d \ucee4\ubc0b"},
		// A particle behind a short word or a number hides neither the word in
		// the query nor the one in the text.
		{"DB \ubc31\uc5c5", "message", "session-1", 11, "db \ubc31\uc5c5"},
		{"DB\uc5d0\uc11c \ubc31\uc5c5", "message", "session-1", 11, "db \ubc31\uc5c5"},
		{"\uc810\uac80 0210", "message", "session-1", 12, "\uc810\uac80 0210"},
		{"PR\uc744 \ubcd1\ud569", "message", "session-1", 13, "pr \ubcd1\ud569"},
		{"lagoon otters", "segment", "session-2", 1, "lagoon otter"},
		{"kingfisher seen yesterday", "some", "session-2", 0, "kingfisher seen yesterday"},
	}
	// Without its packs a search of two characters stays outside the
	// conversations.
	short := []search{
		{"\uc694\uc57d", "", "session-1", 8, ""},
		{"CI", "", "session-1", 9, ""},
		{"DB", "", "session-1", 11, ""},
	}
	check := func(when string, service *Service, searches []search) {
		t.Helper()
		for _, search := range searches {
			for _, name := range []string{"member-a", "member-b"} {
				found, err := service.SearchAnchored(anchoredActor(fixture.users[name]), repo, search.query)
				if err != nil {
					t.Fatal(err)
				}
				if len(found.Hits) != 1 || found.Match != search.match || found.Hits[0].SessionID != search.session || *found.Hits[0].Event != search.event || strings.Join(found.Words, " ") != search.words || found.Truncated {
					t.Errorf("%s, %s asked for %q: %+v, want event %d of %s by %q", when, name, search.query, found, search.event, search.session, search.match)
				}
			}
		}
	}
	// The phrase was looked for in every text, and those are in memory.
	check("before the packs", NewService(fixture.storage, fixture.storage, fixture.storage), searches)
	for _, search := range short {
		found, err := fixture.service.SearchAnchored(anchoredActor(fixture.users["member-b"]), repo, search.query)
		if err != nil || len(found.Hits) != 0 || !found.Truncated || found.Nothing != domain.AnchoredNothingShort {
			t.Errorf("%q before the packs: %+v %v", search.query, found, err)
		}
	}
	fixture.pack(t, worker)
	packed := NewService(fixture.storage, fixture.storage, fixture.storage)
	check("with packs", packed, append(searches, short...))
	fixture.words(t, "session-3", []string{"An avocet stood in the mud beside an ox."}, nil, nil)
	check("with a session that is not packed", fixture.service, append(searches, search{"mud avocet", "message", "session-3", 0, "mud avocet"}))
	if found, err := fixture.service.SearchAnchored(anchoredActor(fixture.users["member-b"]), repo, "ox"); err != nil || len(found.Hits) != 0 || !found.Truncated || found.Nothing != domain.AnchoredNothingShort {
		t.Errorf("two letters of a session that is not packed: %+v %v", found, err)
	}

	// Two letters are a word, and not a piece of one.
	for _, query := range []string{"sp", "ec"} {
		if found, err := packed.SearchAnchored(anchoredActor(fixture.users["member-a"]), repo, query); err != nil || len(found.Hits) != 0 || found.Match != "" {
			t.Errorf("%q: %+v %v", query, found, err)
		}
	}
	// What is not pushed is found by its uploader alone.
	for name, hits := range map[string]int{"member-a": 1, "member-b": 0} {
		if found, err := packed.SearchAnchored(anchoredActor(fixture.users[name]), repo, "canal heron"); err != nil || len(found.Hits) != hits || hits == 0 && found.Match != "" {
			t.Errorf("%s asked for what is not pushed: %+v %v", name, found, err)
		}
	}
}

// Whatever a part another member may not read says, that member's answers are
// the same.
func TestPGSearchForWordsTellsNothingOfWhatIsHidden(t *testing.T) {
	said := map[string][]string{}
	for name, hidden := range map[string][]string{
		"neutral": {"Nothing of note.", "Nothing at all."},
		"telling": {"The otters left the lagoon in winter, says mina.", "Kingfisher side of the lagoonside: the otter_count is \uc694\uc57d."},
	} {
		fixture := newPGSearchFixture(t)
		fixture.words(t, "session-1", []string{"The otters are back.", "A lagoonside walk.", "Winter comes."}, hidden, hidden)
		for _, packed := range []bool{false, true} {
			if packed {
				fixture.pack(t, fixture.packing(t))
			}
			service := NewService(fixture.storage, fixture.storage, fixture.storage)
			for _, query := range []string{"lagoon otters", "otters lagoon winter", "lagoon mina otters", "kingfisher lagoon", "count otters", "side lagoon", "\uc694\uc57d", "\uc694\uc57d kingfisher", "left mina says"} {
				found, err := service.SearchAnchored(anchoredActor(fixture.users["member-b"]), fixture.repo, query)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(found)
				if err != nil {
					t.Fatal(err)
				}
				said[name] = append(said[name], fmt.Sprintf("packed %v, %q: %s %s", packed, query, raw, found.Nothing))
			}
		}
	}
	for index, answer := range said["neutral"] {
		if said["telling"][index] != answer {
			t.Errorf("a hidden part changes an answer:\n got %s\nwant %s", said["telling"][index], answer)
		}
	}
}

// A search for words reads a bounded number of lists, however many words begin
// with what is looked for. Rare words leave their room to the frequent ones. Of
// a word with too many the messages are found that have it by itself or with a
// common ending, also when it is a part of a name, and the answer says that
// others may be missing. A title is found in every form.
func TestPGSearchForWordsReadsABoundedNumberOfLists(t *testing.T) {
	fixture := newPGSearchFixture(t)
	query := strings.Fields("heron otter lagoon canal kingfisher avocet marsh reed")
	var texts []string
	for number := range 1300 {
		names := make([]string, len(query))
		for index, word := range query {
			names[index] = fmt.Sprintf("%s%04d", word, number)
		}
		texts = append(texts, strings.Join(names, " "))
	}
	texts = append(texts, "A reed, a marsh, an avocet, a kingfisher, a canal, a lagoon, an otter and a heron.",
		"Reeds, marshes, avocets, kingfishers, canals, lagoons, otters and herons.",
		"The nightly tests have failed twice.", "We load the setup file once.")
	many := func(word string, count int, end string) string {
		var text strings.Builder
		for number := range count {
			fmt.Fprintf(&text, "%s%05d ", word, number)
		}
		return text.String() + end
	}
	// 4,200 words are in 131 groups or more, and 9,000 in 281.
	texts = append(texts, many("parse", 4200, "add"), many("test", 4200, ""), many("fail", 9000, ""), many("load", 4200, ""), many("setup", 4200, ""))
	fixture.words(t, "session-1", texts, nil, nil)
	fixture.pack(t, fixture.packing(t))
	groups := 0
	counted := countedPackStore{fixture.storage, &groups, false}
	service := NewService(counted, counted, counted)
	for _, search := range []struct {
		query, match string
		hits         []string
		truncated    bool
	}{
		{strings.Join(query, " "), "message", []string{"1300", "1301"}, true},
		{"herons otters lagoons canals kingfishers avocets marshes reeds", "message", []string{"1300", "1301"}, true},
		{"heron1299 otter1299 bittern1299", "some", []string{"1299"}, false},
		{"parse add", "message", []string{"Add the Parser", "1304"}, false},
		{"twice test", "message", []string{"1302"}, false},
		{"twice fail", "message", []string{"1302"}, true},
		{"nightly test failure", "some", []string{"1302"}, false},
		{"loadSetup fileOnce", "message", []string{"1303"}, true},
		{"loadSetup bittern", "", nil, true},
	} {
		groups = 0
		query := search.query
		found, err := service.SearchAnchored(anchoredActor(fixture.users["member-b"]), fixture.repo, query)
		var hits []string
		for _, hit := range found.Hits {
			if hit.Event != nil {
				hits = append(hits, fmt.Sprint(*hit.Event))
			} else {
				hits = append(hits, hit.Title)
			}
		}
		if err != nil || found.Match != search.match || !slices.Equal(hits, search.hits) || found.Truncated != search.truncated || (len(hits) == 0) != (found.Nothing == domain.AnchoredNothingPart) {
			t.Errorf("%q: %+v %v, want %+v", query, found, err, search)
		}
		if groups == 0 || groups > 256 {
			t.Errorf("%q read %d groups of lists", query, groups)
		}
	}

	// The time a search may take holds for the words as well.
	counted.stuck = true
	stuck := NewService(counted, counted, counted)
	stuck.searchBudget = 200 * time.Millisecond
	found, err := stuck.SearchAnchored(anchoredActor(fixture.users["member-b"]), fixture.repo, "marsh reed")
	if err != nil || len(found.Hits) != 0 || !found.Truncated || found.Nothing != domain.AnchoredNothingInTime || strings.Join(found.Words, " ") != "marsh reed" {
		t.Errorf("a search that is over its time: %+v %v", found, err)
	}
}
