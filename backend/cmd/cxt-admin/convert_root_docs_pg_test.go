//go:build postgres

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// The command the operator's job runs: it says what converting a document
// would do and changes nothing, then converts it when told to, and then
// finds nothing left to do.
func TestConvertRootDocsPGCommandLooksConvertsAndFindsNothingLeft(test *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("CXT_TEST_DSN"))
	if dsn == "" {
		test.Skip("CXT_TEST_DSN unset; requires a disposable local PostgreSQL fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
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
	// A repository of a workspace that requires manifest-root documents, on
	// a server that published them.
	service := app.NewService(storage, storage, storage)
	system := inbound.WithDocumentIdentities(inbound.WithSystemActor(ctx), service.DocumentIdentitiesSupported())
	system = outbound.WithDocumentIdentityCompatibility(system, inbound.DocumentIdentities(system), service.DocumentIdentitiesSupported())
	suffix := domain.NewID("")[:10]
	owner := domain.User{ID: domain.NewID("u_"), Username: "convert" + suffix, Email: "convert" + suffix + "@example.test", Name: "Owner"}
	if err := storage.UpsertUser(system, owner); err != nil {
		test.Fatal(err)
	}
	workspace := domain.Repository{ID: domain.NewID("ws_"), Name: "Convert", OwnerID: owner.ID, Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := storage.CreateRepository(system, workspace); err != nil {
		test.Fatal(err)
	}
	repo := domain.HashContent([]byte("convert-root-docs " + suffix))
	if _, err := storage.PutRepo(system, domain.Repo{ID: repo, RepositoryID: workspace.ID, DefaultBranch: "main", GitRemoteURL: "https://github.com/example/convert-" + suffix + ".git"}); err != nil {
		test.Fatal(err)
	}
	if err := storage.RequireDocumentIdentity(system, repo, domain.DocumentIdentityRootV1); err != nil {
		test.Fatal(err)
	}
	if err := service.ConfigureConversationRootPublication(true); err != nil {
		test.Fatal(err)
	}
	workers, err := service.DocumentWorkersForProfile(documentquery.VerifiedRoots)
	if err != nil {
		test.Fatal(err)
	}
	publish := func(name string) (domain.CIRDocument, domain.ContentHash) {
		test.Helper()
		cir := domain.CIRDocument{Envelope: domain.CIREnvelope{CIRVersion: "1", SourceProvider: "codex", SessionOriginID: name + "-" + suffix}, Events: []domain.CIREvent{
			{Kind: domain.EventMessage, Seq: 0, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "Convert this " + name + " " + suffix}}},
			{Kind: domain.EventMessage, Seq: 1, Role: domain.RoleAssistant, Blocks: []domain.ContentBlock{{Type: "text", Text: "Converted."}}},
		}}
		manifest, bodies, err := domain.ConversationManifestForCIR(cir)
		if err != nil {
			test.Fatal(err)
		}
		root, err := domain.ConversationManifestHash(manifest)
		if err != nil {
			test.Fatal(err)
		}
		raw, err := domain.CanonicalConversationManifest(manifest)
		if err != nil {
			test.Fatal(err)
		}
		if _, _, err := storage.PutChunks(system, repo, bodies); err != nil {
			test.Fatal(err)
		}
		status, err := service.SubmitDocFinalization(system, repo, domain.DocumentRepresentation{Hash: root, Identity: domain.DocumentIdentityRootV1, RootManifest: raw})
		if err != nil {
			test.Fatal(err)
		}
		for attempt := 0; ; attempt++ {
			job, err := storage.GetDocJob(system, repo, status.ID)
			if err != nil {
				test.Fatal(err)
			}
			if job.State == "completed" {
				break
			}
			if !job.Pending() || attempt > 200 {
				test.Fatalf("the root document's job: %+v", job)
			}
			_ = workers.Finalization.Process(system, 1)
			time.Sleep(20 * time.Millisecond)
		}
		body := domain.AnchoredSessionBody{
			RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
			Content: &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: root, Identity: domain.DocumentIdentityRootV1, Events: 2}}},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
				Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "main", Rule: domain.AnchoredPlaceRecorded}}},
		}.Canonical()
		bodyHash, err := body.Hash()
		if err != nil {
			test.Fatal(err)
		}
		at := time.Now().UTC().Truncate(time.Microsecond)
		if err := storage.WithinRepository(system, repo, func(bound context.Context) error {
			return storage.PutAnchoredSession(bound, domain.AnchoredSession{RepoID: repo, Provider: domain.ProviderCodex, SessionID: name + "-" + suffix,
				Uploader: owner.ID, Revision: 1, BodyHash: bodyHash, CreatedAt: at, UpdatedAt: at, Body: body})
		}); err != nil {
			test.Fatal(err)
		}
		return cir, root
	}
	cir, root := publish("session")
	_, other := publish("other")
	_, third := publish("third")
	test.Setenv("CXT_POSTGRES_DSN", dsn)
	test.Setenv("CXT_MIGRATIONS_DIR", migrations)
	only := string(repo) + ":" + string(root)
	run := func(args ...string) ([]map[string]any, map[string]any, string, error) {
		test.Helper()
		var stdout, stderr bytes.Buffer
		err := runConvertRootDocs(ctx, args, &stdout, &stderr)
		var lines []map[string]any
		var summary map[string]any
		scanner := bufio.NewScanner(&stdout)
		for scanner.Scan() {
			var line map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
				test.Fatalf("a line that is not JSON: %s", scanner.Text())
			}
			if found, ok := line["summary"].(map[string]any); ok {
				summary = found
				continue
			}
			lines = append(lines, line)
		}
		if summary == nil {
			test.Fatalf("no summary: %s %s %v", stdout.String(), stderr.String(), err)
		}
		// Only counts and hashes are printed, never the conversation.
		if strings.Contains(stdout.String(), suffix) {
			test.Fatalf("the conversation was printed: %s", stdout.String())
		}
		return lines, summary, stderr.String(), err
	}
	lines, summary, stderr, err := run("--only", only, "--pause", "0s")
	if err != nil || len(lines) != 1 || lines[0]["state"] != "would-convert" || summary["applied"] != false || !strings.Contains(stderr, "nothing was changed") {
		test.Fatalf("looking: %v %v %s %v", lines, summary, stderr, err)
	}
	if have, err := storage.HasDocs(system, repo, []domain.ContentHash{root}); err != nil || len(have) != 1 {
		test.Fatal("looking changed what the repository holds", have, err)
	}
	if err := service.ConfigureConversationRootPublication(false); err != nil {
		test.Fatal(err)
	}
	lines, summary, _, err = run("--only", only, "--apply", "--pause", "0s")
	if err != nil || len(lines) != 1 || lines[0]["state"] != "converted" || lines[0]["sessions"] != float64(1) || summary["applied"] != true {
		test.Fatalf("converting: %v %v %v", lines, summary, err)
	}
	canonical, err := domain.CanonicalBytes(cir)
	if err != nil {
		test.Fatal(err)
	}
	stored, err := storage.GetAnchoredSession(system, repo, domain.ProviderCodex, "session-"+suffix)
	if err != nil || stored.Body.Content.Parts[0] != (domain.AnchoredContentPart{Doc: domain.HashContent(canonical), Events: 2}) {
		test.Fatalf("the report after converting: %+v %v", stored, err)
	}
	lines, summary, _, err = run("--only", only, "--apply")
	if err != nil || len(lines) != 0 || summary["documents"] != float64(0) {
		test.Fatalf("converting again: %v %v %v", lines, summary, err)
	}
	// A run that stops at the size the database may reach ends with an
	// error and leaves the document as it was.
	otherOnly := string(repo) + ":" + string(other)
	lines, summary, _, err = run("--only", otherOnly, "--apply", "--max-db-bytes", "1")
	if err == nil || len(lines) != 0 || summary["stopped_for"] != "max-db-bytes" {
		test.Fatalf("stopping at the database's size: %v %v %v", lines, summary, err)
	}
	// A run given the cursor a stopped run printed goes on with the first
	// document that run did not look at. The two documents left sort by
	// their hash, after every other repository's before this one.
	first, second := other, third
	if second < first {
		first, second = second, first
	}
	before := string(repo) + ":sha256:" + strings.Repeat("0", 64)
	lines, summary, _, err = run("--after", before, "--limit", "1", "--pause", "0s")
	if err != nil || len(lines) != 1 || lines[0]["root"] != string(first) || summary["stopped_for"] != "limit" || summary["next_cursor"] != string(repo)+":"+string(first) {
		test.Fatalf("a run of one document: %v %v %v", lines, summary, err)
	}
	lines, _, _, err = run("--after", summary["next_cursor"].(string), "--limit", "1", "--pause", "0s")
	if err != nil || len(lines) != 1 || lines[0]["root"] != string(second) {
		test.Fatalf("going on from the printed cursor: %v %v", lines, err)
	}
}
