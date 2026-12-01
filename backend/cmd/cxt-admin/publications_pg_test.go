//go:build postgres

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// publicationsPGFixture is a repository as the server before this release
// left it: a parent whose segment its commit opened and whose part after it
// a push of topic opened, a child spawned in that segment whose only range a
// push of its own branch opened, a recorded push of topic, and the parent's
// part's usage open as that server computed it.
type publicationsPGFixture struct {
	test    *testing.T
	ctx     context.Context
	storage *store.PostgresStore
	repo    domain.ContentHash
}

const publicationsPGMigrations = "../../../schemas/db/migrations"

// newPublicationsPGFixture stores the fixture in a repository of its own
// that requires the document identity given, in the database CXT_TEST_DSN
// names, and points the command at the database.
func newPublicationsPGFixture(test *testing.T, ctx context.Context, identity domain.DocumentIdentity) *publicationsPGFixture {
	test.Helper()
	dsn := strings.TrimSpace(os.Getenv("CXT_TEST_DSN"))
	if dsn == "" {
		test.Skip("CXT_TEST_DSN unset; requires a disposable local PostgreSQL fixture")
	}
	return newPublicationsPGFixtureIn(test, ctx, dsn, domain.NewID("")[:10], identity)
}

// publicationsPGRepo is the repository the fixture named by suffix is stored
// in.
func publicationsPGRepo(suffix string) domain.ContentHash {
	return domain.HashContent([]byte("publications " + suffix))
}

// newPublicationsPGFixtureIn stores the fixture in the database dsn names,
// in the repository publicationsPGRepo(suffix).
func newPublicationsPGFixtureIn(test *testing.T, ctx context.Context, dsn, suffix string, identity domain.DocumentIdentity) *publicationsPGFixture {
	test.Helper()
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	if _, err := storage.ApplyMigrations(ctx, publicationsPGMigrations); err != nil {
		test.Fatal(err)
	}
	repo := publicationsPGRepo(suffix)
	if _, err := storage.PutRepo(ctx, domain.Repo{ID: repo, RemoteURL: "https://cxthub.example/acme/app-" + suffix, DefaultBranch: "main"}); err != nil {
		test.Fatal(err)
	}
	if identity != domain.DocumentIdentityLegacy {
		// The workspace's repository requires the identity, as one whose
		// documents a client published as manifest roots does.
		if err := storage.RequireDocumentIdentity(inbound.WithSystemActor(ctx), repo, identity); err != nil {
			test.Fatal(err)
		}
		if stored, err := storage.GetRepo(ctx, repo); err != nil || stored.RequiredDocIdentity != identity {
			test.Fatalf("the repository requires %q: %v", stored.RequiredDocIdentity, err)
		}
	}
	local := strings.Repeat("c", 40)
	at := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	put := func(id string, body domain.AnchoredSessionBody) {
		test.Helper()
		body = body.Canonical()
		if err := body.Validate(); err != nil {
			test.Fatal(err)
		}
		hash, err := body.Hash()
		if err != nil {
			test.Fatal(err)
		}
		if err := storage.PutAnchoredSession(ctx, domain.AnchoredSession{RepoID: repo, Provider: domain.ProviderClaude, SessionID: id, Uploader: "u_alice",
			Revision: 1, BodyHash: hash, CreatedAt: at, UpdatedAt: at, Body: body}); err != nil {
			test.Fatal(err)
		}
	}
	put("parent", domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "p1", Last: "p2", FirstOrdinal: 0, LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p4", FirstOrdinal: 2, LastOrdinal: 3},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}})
	put("child", domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "parent",
		Spawn:       &domain.AnchoredSpawn{AtRecord: "p2", AtOrdinal: 1, Rule: domain.AnchoredSpawnToolCall},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", FirstOrdinal: 0, LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}})
	publish := func(id string, ranges ...domain.AnchoredPublishedRange) {
		test.Helper()
		if err := storage.PutAnchoredPublication(ctx, repo, domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: id, Ranges: ranges}); err != nil {
			test.Fatal(err)
		}
	}
	publish("parent",
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: local}},
		domain.AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 3, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "topic"}})
	publish("child", domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "worktree-agent"}})
	if err := storage.RecordRemotePushes(ctx, repo, []domain.RemoteBranchPush{{Branch: "topic", SHA: strings.Repeat("d", 40), SeenAt: at.Add(time.Hour)}}); err != nil {
		test.Fatal(err)
	}
	slot := domain.AnchoredUsageSlot{At: at.Truncate(15 * time.Minute), FirstOrdinal: 2, LastOrdinal: 3, Output: 7, Messages: 1}
	if _, err := storage.PutAnchoredSessionUsage(ctx, repo, domain.ProviderClaude, "parent", "u_alice", []domain.AnchoredUsageSlot{slot}, [][2]int{{0, 4}}); err != nil {
		test.Fatal(err)
	}
	test.Setenv("CXT_POSTGRES_DSN", dsn)
	test.Setenv("CXT_MIGRATIONS_DIR", publicationsPGMigrations)
	return &publicationsPGFixture{test: test, ctx: ctx, storage: storage, repo: repo}
}

// openUsage answers the parent's tokens that count for another reader.
func (fixture *publicationsPGFixture) openUsage() int64 {
	fixture.test.Helper()
	at := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	slots, err := fixture.storage.SumTokenUsage(fixture.ctx, domain.TokenUsageQuery{Uploader: "u_alice", From: at.Add(-time.Hour), To: at.Add(time.Hour),
		Repos: []domain.ContentHash{fixture.repo}, OpenOnly: true})
	if err != nil {
		fixture.test.Fatal(err)
	}
	total := int64(0)
	for _, slot := range slots {
		total += slot.Tokens
	}
	return total
}

func (fixture *publicationsPGFixture) stored() []domain.AnchoredPublication {
	fixture.test.Helper()
	publications, err := fixture.storage.ListAnchoredPublications(fixture.ctx, fixture.repo)
	if err != nil {
		fixture.test.Fatal(err)
	}
	return publications
}

// run runs the command and answers what it printed.
func (fixture *publicationsPGFixture) run(args ...string) (string, string, error) {
	fixture.test.Helper()
	var stdout, stderr bytes.Buffer
	err := runPublications(fixture.ctx, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

// audit runs the command for the fixture's repository with the full audit
// as JSON, and answers it.
func (fixture *publicationsPGFixture) audit(args ...string) (domain.AnchoredPublicationAudit, string) {
	fixture.test.Helper()
	out, note, err := fixture.run(append([]string{"--by", "branch-push", "--repo", string(fixture.repo), "--json", "--detail"}, args...)...)
	if err != nil {
		fixture.test.Fatal(err)
	}
	var audit domain.AnchoredPublicationAudit
	if err := json.Unmarshal([]byte(out), &audit); err != nil {
		fixture.test.Fatalf("%v: %s", err, out)
	}
	return audit, note
}

// checkListed checks the fixture as the audit lists it before anything is
// reopened, and that the listing changed nothing.
func (fixture *publicationsPGFixture) checkListed(audit domain.AnchoredPublicationAudit, note string, before []domain.AnchoredPublication) {
	fixture.test.Helper()
	if len(audit.Repos) != 1 || audit.Reopened || audit.UsageRefreshed || !strings.Contains(note, "nothing was changed") {
		fixture.test.Fatalf("the listing: %+v %q", audit, note)
	}
	listed := audit.Repos[0]
	if len(listed.Sessions) != 2 || listed.Sessions[0].SessionID != "child" || !reflect.DeepEqual(listed.Sessions[0].HiddenRecords, [][2]int{{0, 2}}) ||
		listed.Sessions[1].SessionID != "parent" || !reflect.DeepEqual(listed.Sessions[1].HiddenRecords, [][2]int{{2, 4}}) || listed.Sessions[1].Uploader != "u_alice" {
		fixture.test.Fatalf("the sessions listed: %+v", listed.Sessions)
	}
	at := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	if len(listed.Pushes) != 1 || listed.Pushes[0].Branch != "topic" || !listed.Pushes[0].SeenAt.Equal(at.Add(time.Hour)) || listed.Pushes[0].CommittedAt != nil {
		fixture.test.Fatalf("the pushes listed: %+v", listed.Pushes)
	}
	if after := fixture.stored(); !reflect.DeepEqual(after, before) || fixture.openUsage() != 7 {
		fixture.test.Fatalf("the listing changed something: %+v, usage %d", after, fixture.openUsage())
	}
}

// checkReopened checks what --reopen stored: the child's spawned range,
// beside its branch-push range, and nothing else.
func (fixture *publicationsPGFixture) checkReopened(before []domain.AnchoredPublication) {
	fixture.test.Helper()
	after := fixture.stored()
	if len(after) != 2 || len(after[0].Ranges) != 2 || after[0].Ranges[1].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent", AtRecord: "p2", AtOrdinal: 1}) ||
		!reflect.DeepEqual(after[1], before[1]) {
		fixture.test.Fatalf("what is stored after --reopen: %+v", after)
	}
}

// The command an operator runs after the deploy: it lists what branch pushes
// opened and changes nothing, then, told to as the Render job tells it,
// gives a child spawned in a pushed segment its spawned range back and
// computes the usage open flags again.
func TestPublicationsPGCommandListsReopensAndRefreshes(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	fixture := newPublicationsPGFixture(test, ctx, domain.DocumentIdentityLegacy)
	before := fixture.stored()
	audit, note := fixture.audit()
	fixture.checkListed(audit, note, before)

	// The job of render-publications.yaml runs it with no arguments, its
	// options in variables.
	for name, value := range map[string]string{"PUBLICATIONS_BY": "branch-push", "PUBLICATIONS_REPO": string(fixture.repo), "PUBLICATIONS_JSON": "true",
		"PUBLICATIONS_DETAIL": "true", "PUBLICATIONS_REOPEN": "true", "PUBLICATIONS_REFRESH_USAGE": "true"} {
		test.Setenv(name, value)
	}
	out, note, err := fixture.run()
	if err != nil {
		test.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &audit); err != nil {
		test.Fatalf("%v: %s", err, out)
	}
	if !audit.Reopened || !audit.UsageRefreshed || strings.Contains(note, "nothing was changed") || !reflect.DeepEqual(audit.Repos[0].Reopened, []string{"claude/child"}) ||
		len(audit.Repos[0].Sessions[0].HiddenRecords) != 0 || !strings.HasSuffix(note, "publications: finished: 1 repository listed; reopened 1 session; usage open flags computed again\n") {
		test.Fatalf("reopened: %+v %q", audit, note)
	}
	fixture.checkReopened(before)
	if got := fixture.openUsage(); got != 0 {
		test.Fatalf("the parent's part's usage after --refresh-usage: %d", got)
	}
}

// A repository whose documents a client published as manifest roots
// requires that identity of every writer. The command writes through the
// application as the server's own workers do, declaring what this server
// reads, so that each switch writes there too; reading it never needed one.
// Each switch runs alone, on a repository of its own.
func TestPublicationsPGCommandWritesToARepositoryThatRequiresRootDocuments(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	requirement := func(fixture *publicationsPGFixture) {
		fixture.test.Helper()
		if stored, err := fixture.storage.GetRepo(ctx, fixture.repo); err != nil || stored.RequiredDocIdentity != domain.DocumentIdentityRootV1 {
			fixture.test.Fatalf("the repository's requirement after the run: %q %v", stored.RequiredDocIdentity, err)
		}
	}
	test.Run("listing", func(test *testing.T) {
		fixture := newPublicationsPGFixture(test, ctx, domain.DocumentIdentityRootV1)
		before := fixture.stored()
		audit, note := fixture.audit()
		fixture.checkListed(audit, note, before)
		// The default output, as the job prints it, is the summary.
		out, note, err := fixture.run("--by", "branch-push", "--repo", string(fixture.repo))
		if err != nil || !strings.HasPrefix(out, "repository "+string(fixture.repo)+" ") ||
			!strings.Contains(out, "\n  sessions with a branch-push range: 2, 2 hiding 4 records and 0 events\n") ||
			!strings.HasSuffix(note, "publications: finished: 1 repository listed; nothing was changed\n") {
			test.Fatalf("the summary: %v %q %q", err, out, note)
		}
	})
	// --reopen alone: the child's spawned range comes back, the usage is
	// left as it was.
	test.Run("--reopen", func(test *testing.T) {
		fixture := newPublicationsPGFixture(test, ctx, domain.DocumentIdentityRootV1)
		before := fixture.stored()
		audit, note := fixture.audit("--reopen")
		if !audit.Reopened || audit.UsageRefreshed || !reflect.DeepEqual(audit.Repos[0].Reopened, []string{"claude/child"}) ||
			!strings.HasSuffix(note, "publications: finished: 1 repository listed; reopened 1 session\n") {
			test.Fatalf("reopened: %+v %q", audit, note)
		}
		fixture.checkReopened(before)
		if got := fixture.openUsage(); got != 7 {
			test.Fatalf("--reopen alone computed the usage again: %d", got)
		}
		requirement(fixture)
	})
	// --refresh-usage alone: the parent's part counts for nobody else, and
	// nothing is reopened.
	test.Run("--refresh-usage", func(test *testing.T) {
		fixture := newPublicationsPGFixture(test, ctx, domain.DocumentIdentityRootV1)
		before := fixture.stored()
		audit, note := fixture.audit("--refresh-usage")
		if audit.Reopened || !audit.UsageRefreshed || len(audit.Repos) != 1 || len(audit.Repos[0].Reopened) != 0 ||
			!strings.HasSuffix(note, "publications: finished: 1 repository listed; usage open flags computed again\n") {
			test.Fatalf("refreshed: %+v %q", audit, note)
		}
		if got := fixture.openUsage(); got != 0 {
			test.Fatalf("the parent's part's usage after --refresh-usage: %d", got)
		}
		if after := fixture.stored(); !reflect.DeepEqual(after, before) {
			test.Fatalf("--refresh-usage changed what is stored: %+v", after)
		}
		requirement(fixture)
	})
}

// The command writes the repositories it lists one at a time, in identifier
// order, each in transactions of its own. The release before stopped at the
// first repository that requires manifest-root documents and kept what it
// had written of the ones before it: here the legacy repository, which sorts
// first, was reopened and its usage computed again, and nothing of the one
// after. A run after that writes the rest. It is safe, as the rule only
// adds, and what it counts is what it adds itself: the sessions the run that
// stopped reopened are not reopened, or counted, again.
func TestPublicationsPGCommandWritesRepositoriesOneByOneInIdentifierOrder(test *testing.T) {
	databases := newExportDatabases(test)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Without --repo every repository of the database is listed: this one
	// holds these two alone.
	database := "cxt_publications_" + strings.ToLower(domain.NewID("")[:10])
	databases.create(ctx, database, "template0")
	dsn := databases.dsn(database, "", "")
	first, second := "one", "two"
	if publicationsPGRepo(first) > publicationsPGRepo(second) {
		first, second = second, first
	}
	legacy := newPublicationsPGFixtureIn(test, ctx, dsn, first, domain.DocumentIdentityLegacy)
	root := newPublicationsPGFixtureIn(test, ctx, dsn, second, domain.DocumentIdentityRootV1)
	legacyBefore, rootBefore := legacy.stored(), root.stored()

	// What the release before wrote before it stopped at the second
	// repository.
	if _, note, err := legacy.run("--by", "branch-push", "--repo", string(legacy.repo), "--reopen", "--refresh-usage"); err != nil ||
		!strings.HasSuffix(note, "publications: finished: 1 repository listed; reopened 1 session; usage open flags computed again\n") {
		test.Fatalf("the run that stopped: %v %q", err, note)
	}
	legacy.checkReopened(legacyBefore)
	if legacy.openUsage() != 0 || root.openUsage() != 7 || !reflect.DeepEqual(root.stored(), rootBefore) {
		test.Fatalf("before the run again: usage %d and %d, the second repository's %+v", legacy.openUsage(), root.openUsage(), root.stored())
	}

	// The job's run again, over every repository.
	out, note, err := legacy.run("--by", "branch-push", "--json", "--detail", "--reopen", "--refresh-usage")
	if err != nil {
		test.Fatalf("the run again: %v %q", err, note)
	}
	var audit domain.AnchoredPublicationAudit
	if err := json.Unmarshal([]byte(out), &audit); err != nil {
		test.Fatalf("%v: %s", err, out)
	}
	if len(audit.Repos) != 2 || audit.Repos[0].Repo != legacy.repo || audit.Repos[1].Repo != root.repo {
		test.Fatalf("the repositories listed, in identifier order: %+v", audit.Repos)
	}
	if len(audit.Repos[0].Reopened) != 0 || !reflect.DeepEqual(audit.Repos[1].Reopened, []string{"claude/child"}) ||
		!strings.HasSuffix(note, "publications: finished: 2 repositories listed; reopened 1 session; usage open flags computed again\n") {
		test.Fatalf("what the run again reopened: %q and %q, %q", audit.Repos[0].Reopened, audit.Repos[1].Reopened, note)
	}
	legacy.checkReopened(legacyBefore)
	root.checkReopened(rootBefore)
	if legacy.openUsage() != 0 || root.openUsage() != 0 {
		test.Fatalf("usage after the run again: %d and %d", legacy.openUsage(), root.openUsage())
	}
	if stored, err := root.storage.GetRepo(ctx, root.repo); err != nil || stored.RequiredDocIdentity != domain.DocumentIdentityRootV1 {
		test.Fatalf("the second repository's requirement after the run: %q %v", stored.RequiredDocIdentity, err)
	}
}
