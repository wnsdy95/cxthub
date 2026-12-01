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
)

// The command an operator runs after the deploy: it lists what branch pushes
// opened and changes nothing, then, told to as the Render job tells it,
// gives a child spawned in a pushed segment its spawned range back and
// computes the usage open flags again.
func TestPublicationsPGCommandListsReopensAndRefreshes(test *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("CXT_TEST_DSN"))
	if dsn == "" {
		test.Skip("CXT_TEST_DSN unset; requires a disposable local PostgreSQL fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		test.Fatal(err)
	}
	defer storage.Close()
	const migrations = "../../../schemas/db/migrations"
	if _, err := storage.ApplyMigrations(ctx, migrations); err != nil {
		test.Fatal(err)
	}
	suffix := domain.NewID("")[:10]
	repo := domain.HashContent([]byte("publications " + suffix))
	if _, err := storage.PutRepo(ctx, domain.Repo{ID: repo, RemoteURL: "https://cxthub.example/acme/app-" + suffix, DefaultBranch: "main"}); err != nil {
		test.Fatal(err)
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
	// The parent's part's usage, open as the earlier server computed it.
	slot := domain.AnchoredUsageSlot{At: at.Truncate(15 * time.Minute), FirstOrdinal: 2, LastOrdinal: 3, Output: 7, Messages: 1}
	if _, err := storage.PutAnchoredSessionUsage(ctx, repo, domain.ProviderClaude, "parent", "u_alice", []domain.AnchoredUsageSlot{slot}, [][2]int{{0, 4}}); err != nil {
		test.Fatal(err)
	}
	openUsage := func() int64 {
		test.Helper()
		slots, err := storage.SumTokenUsage(ctx, domain.TokenUsageQuery{Uploader: "u_alice", From: at.Add(-time.Hour), To: at.Add(time.Hour), Repos: []domain.ContentHash{repo}, OpenOnly: true})
		if err != nil {
			test.Fatal(err)
		}
		total := int64(0)
		for _, slot := range slots {
			total += slot.Tokens
		}
		return total
	}
	test.Setenv("CXT_POSTGRES_DSN", dsn)
	test.Setenv("CXT_MIGRATIONS_DIR", migrations)
	command := func(args []string) (domain.AnchoredPublicationAudit, string) {
		test.Helper()
		var stdout, stderr bytes.Buffer
		if err := runPublications(ctx, args, &stdout, &stderr); err != nil {
			test.Fatal(err)
		}
		var audit domain.AnchoredPublicationAudit
		if err := json.Unmarshal(stdout.Bytes(), &audit); err != nil {
			test.Fatalf("%v: %s", err, stdout.String())
		}
		return audit, stderr.String()
	}
	run := func(args ...string) (domain.AnchoredPublicationAudit, string) {
		test.Helper()
		return command(append([]string{"--by", "branch-push", "--repo", string(repo), "--json"}, args...))
	}
	stored := func() []domain.AnchoredPublication {
		test.Helper()
		publications, err := storage.ListAnchoredPublications(ctx, repo)
		if err != nil {
			test.Fatal(err)
		}
		return publications
	}

	before := stored()
	audit, note := run()
	if len(audit.Repos) != 1 || audit.Reopened || audit.UsageRefreshed || !strings.Contains(note, "nothing was changed") {
		test.Fatalf("the listing: %+v %q", audit, note)
	}
	listed := audit.Repos[0]
	if len(listed.Sessions) != 2 || listed.Sessions[0].SessionID != "child" || !reflect.DeepEqual(listed.Sessions[0].HiddenRecords, [][2]int{{0, 2}}) ||
		listed.Sessions[1].SessionID != "parent" || !reflect.DeepEqual(listed.Sessions[1].HiddenRecords, [][2]int{{2, 4}}) || listed.Sessions[1].Uploader != "u_alice" {
		test.Fatalf("the sessions listed: %+v", listed.Sessions)
	}
	if len(listed.Pushes) != 1 || listed.Pushes[0].Branch != "topic" || !listed.Pushes[0].SeenAt.Equal(at.Add(time.Hour)) || listed.Pushes[0].CommittedAt != nil {
		test.Fatalf("the pushes listed: %+v", listed.Pushes)
	}
	if after := stored(); !reflect.DeepEqual(after, before) || openUsage() != 7 {
		test.Fatalf("the listing changed something: %+v, usage %d", after, openUsage())
	}

	// The job of render-publications.yaml runs it with no arguments, its
	// options in variables.
	for name, value := range map[string]string{"PUBLICATIONS_BY": "branch-push", "PUBLICATIONS_REPO": string(repo), "PUBLICATIONS_JSON": "true",
		"PUBLICATIONS_REOPEN": "true", "PUBLICATIONS_REFRESH_USAGE": "true"} {
		test.Setenv(name, value)
	}
	audit, note = command(nil)
	if !audit.Reopened || !audit.UsageRefreshed || strings.Contains(note, "nothing was changed") || !reflect.DeepEqual(audit.Repos[0].Reopened, []string{"claude/child"}) ||
		len(audit.Repos[0].Sessions[0].HiddenRecords) != 0 {
		test.Fatalf("reopened: %+v %q", audit, note)
	}
	after := stored()
	if len(after) != 2 || len(after[0].Ranges) != 2 || after[0].Ranges[1].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent", AtRecord: "p2", AtOrdinal: 1}) ||
		!reflect.DeepEqual(after[1], before[1]) {
		test.Fatalf("what is stored after --reopen: %+v", after)
	}
	if got := openUsage(); got != 0 {
		test.Fatalf("the parent's part's usage after --refresh-usage: %d", got)
	}
}
