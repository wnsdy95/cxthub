//go:build postgres

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

const exportMigrations = "../../../schemas/db/migrations"

// exportDatabases are the databases and the role one test makes on the
// cluster CXT_TEST_DSN names; they are dropped when it ends.
type exportDatabases struct {
	test      *testing.T
	base      string
	admin     *pgxpool.Pool
	databases []string
	roles     []string
}

func newExportDatabases(test *testing.T) *exportDatabases {
	test.Helper()
	base := strings.TrimSpace(os.Getenv("CXT_TEST_DSN"))
	if base == "" {
		test.Skip("CXT_TEST_DSN unset; requires a disposable local PostgreSQL fixture")
	}
	config, err := pgxpool.ParseConfig(base)
	if err != nil {
		test.Fatal("invalid CXT_TEST_DSN")
	}
	local := func(host string) bool {
		address := net.ParseIP(host)
		return host == "localhost" || filepath.IsAbs(host) || address != nil && address.IsLoopback()
	}
	if !local(config.ConnConfig.Host) {
		test.Fatal("the export fixture refuses a PostgreSQL that is not local")
	}
	for _, fallback := range config.ConnConfig.Fallbacks {
		if fallback == nil || !local(fallback.Host) {
			test.Fatal("the export fixture refuses PostgreSQL fallbacks that are not local")
		}
	}
	config.MaxConns, config.MinConns = 2, 0
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		test.Fatal(err)
	}
	databases := &exportDatabases{test: test, base: base, admin: admin}
	test.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		for index := len(databases.databases) - 1; index >= 0; index-- {
			if _, err := admin.Exec(cleanup, "DROP DATABASE IF EXISTS "+pgx.Identifier{databases.databases[index]}.Sanitize()+" WITH (FORCE)"); err != nil {
				test.Errorf("drop %s: %v", databases.databases[index], err)
			}
		}
		for _, role := range databases.roles {
			if _, err := admin.Exec(cleanup, "DROP ROLE IF EXISTS "+pgx.Identifier{role}.Sanitize()); err != nil {
				test.Errorf("drop role %s: %v", role, err)
			}
		}
		admin.Close()
	})
	return databases
}

// dsn is the address of database, as user when one is given.
func (d *exportDatabases) dsn(database, user, password string) string {
	if strings.HasPrefix(d.base, "postgres://") || strings.HasPrefix(d.base, "postgresql://") {
		address, err := url.Parse(d.base)
		if err != nil {
			d.test.Fatal("invalid CXT_TEST_DSN")
		}
		address.Path, address.RawPath = "/"+database, ""
		query := address.Query()
		query.Del("dbname")
		if user != "" {
			address.User = url.UserPassword(user, password)
			query.Del("user")
			query.Del("password")
		}
		address.RawQuery = query.Encode()
		return address.String()
	}
	dsn := d.base + " dbname=" + database
	if user != "" {
		dsn += " user=" + user + " password=" + password
	}
	return dsn
}

// create makes a database, from template when one is named. A template
// that a connection still holds is waited for.
func (d *exportDatabases) create(ctx context.Context, database, template string) {
	d.test.Helper()
	statement := "CREATE DATABASE " + pgx.Identifier{database}.Sanitize() + " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	for attempt := 0; ; attempt++ {
		_, err := d.admin.Exec(ctx, statement)
		if err == nil {
			d.databases = append(d.databases, database)
			return
		}
		if !strings.Contains(err.Error(), "being accessed by other users") || attempt > 50 {
			d.test.Fatalf("create %s: %v", database, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// exec runs statements in database as the fixture's administrator.
func (d *exportDatabases) exec(ctx context.Context, database string, statements ...string) {
	d.test.Helper()
	conn, err := pgx.Connect(ctx, d.dsn(database, "", ""))
	if err != nil {
		d.test.Fatal(err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement); err != nil {
			d.test.Fatalf("%s: %v", statement, err)
		}
	}
}

// readOnlyRole makes a role that may connect to database and read its
// tables, and nothing else.
func (d *exportDatabases) readOnlyRole(ctx context.Context, database string) (string, string) {
	d.test.Helper()
	role, password := domain.NewID("cxt_export_reader_"), domain.NewID("pw")
	if _, err := d.admin.Exec(ctx, "CREATE ROLE "+pgx.Identifier{role}.Sanitize()+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '"+password+"'"); err != nil {
		d.test.Fatal(err)
	}
	d.roles = append(d.roles, role)
	quoted := pgx.Identifier{role}.Sanitize()
	d.exec(ctx, database,
		"REVOKE ALL ON SCHEMA public FROM PUBLIC",
		"GRANT CONNECT ON DATABASE "+pgx.Identifier{database}.Sanitize()+" TO "+quoted,
		"GRANT USAGE ON SCHEMA public TO "+quoted,
		"GRANT SELECT ON ALL TABLES IN SCHEMA public TO "+quoted)
	return role, password
}

// exportSeed is what the production database was given before the report
// was replaced.
type exportSeed struct {
	repo     domain.ContentHash
	owner    domain.User
	session  string
	parent   string
	original domain.AnchoredSession
	parts    map[domain.ContentHash][]byte
	commits  []string
	summary  domain.AnchoredSummaryBody
}

func exportTestSHA(name string) string {
	return strings.TrimPrefix(string(domain.HashContent([]byte(name))), "sha256:")[:40]
}

// exportConversation is a part of a session's conversation from event first
// on: messages, a tool call and its result, and a reasoning block, some of
// them long, so that a document is cut into several chunks.
func exportConversation(origin string, first, count, long int) domain.CIRDocument {
	no := false
	doc := domain.CIRDocument{Envelope: domain.CIREnvelope{CIRVersion: "2", SourceProvider: domain.ProviderClaude, SourceModel: "model-a",
		CapturedAt: "2026-11-28T10:00:00.120Z", SessionOriginID: origin, Fidelity: domain.FidelityFull, ContextTokens: 1200, OutputTokens: 340, SourceModels: []string{"model-a"}}}
	for index := first; index < first+count; index++ {
		at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC).Add(time.Duration(index) * 1500 * time.Millisecond).Format("2006-01-02T15:04:05.000Z")
		text := fmt.Sprintf("record %d <b>&</b> naïve café — %s", index, origin)
		if long > 0 && index%3 == 0 {
			text += " " + strings.Repeat(fmt.Sprintf("line %d of a long answer; ", index), long)
		}
		event := domain.CIREvent{Kind: domain.EventMessage, Seq: index, TS: at, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
		switch index % 4 {
		case 1:
			event = domain.CIREvent{Kind: domain.EventToolCall, Seq: index, CallID: fmt.Sprintf("call-%d", index), ToolName: "shell", ProviderToolName: "Bash",
				Input: map[string]any{"command": "git status", "description": text}}
		case 2:
			event = domain.CIREvent{Kind: domain.EventToolResult, Seq: index, TS: at, CallID: fmt.Sprintf("call-%d", index-1), Output: text}
		case 3:
			if index%8 == 3 {
				event = domain.CIREvent{Kind: domain.EventReasoning, Seq: index, TS: at, CrossReplayable: &no,
					Locked: &domain.LockedBlob{Provider: domain.ProviderClaude, Scheme: "signature", Blob: "c2lnbmF0dXJl"}}
			} else {
				event.Role = domain.RoleAssistant
			}
		}
		doc.Events = append(doc.Events, event)
	}
	return doc
}

// seedReplacedSession stores, through the service, a spawned session whose
// conversation is three chunked documents and whose report links five
// commits, the session that spawned it, and a summary at one of its commits.
func seedReplacedSession(test *testing.T, ctx context.Context, storage *store.PostgresStore, remote, suffix string) exportSeed {
	test.Helper()
	service := app.NewService(storage, storage, storage)
	system := inbound.WithSystemActor(ctx)
	seed := exportSeed{session: "recovered-" + suffix, parent: "parent-" + suffix, parts: map[domain.ContentHash][]byte{}}
	seed.owner = domain.User{ID: "dev:owner-" + suffix + "@example.test", Username: "owner-" + suffix, Email: "owner-" + suffix + "@example.test", Name: "Owner"}
	if err := storage.UpsertUser(system, seed.owner); err != nil {
		test.Fatal(err)
	}
	workspace := domain.Repository{ID: domain.NewID("ws_"), Name: "Export " + suffix, OwnerID: seed.owner.ID, Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := storage.CreateRepository(system, workspace); err != nil {
		test.Fatal(err)
	}
	// The repository is the one cxt names by the folder's Git origin.
	seed.repo = domain.HashContent([]byte(strings.TrimSuffix(strings.TrimPrefix(remote, "https://"), ".git")))
	if _, err := storage.PutRepo(system, domain.Repo{ID: seed.repo, RepositoryID: workspace.ID, DefaultBranch: "main", GitRemoteURL: remote}); err != nil {
		test.Fatal(err)
	}
	workers, err := service.DocumentWorkersForProfile(documentquery.VerifiedRoots)
	if err != nil {
		test.Fatal(err)
	}
	actor := inbound.WithRepositoryActor(ctx, seed.owner.ID)
	upload := func(doc domain.CIRDocument) (domain.ContentHash, int) {
		test.Helper()
		canonical, err := domain.CanonicalBytes(doc)
		if err != nil {
			test.Fatal(err)
		}
		hash := domain.HashContent(canonical)
		plan, ok := domain.PlanDocChunks(canonical)
		if !ok {
			test.Fatal("the document cannot be chunked")
		}
		chunks := make([]inbound.ChunkObject, 0, len(plan.Order))
		for _, chunk := range plan.Order {
			chunks = append(chunks, inbound.ChunkObject{Hash: chunk, Data: plan.Bodies[chunk]})
		}
		if _, err := service.StoreChunks(actor, inbound.StoreChunksInput{RepoID: seed.repo, Chunks: chunks}); err != nil {
			test.Fatal(err)
		}
		status, err := service.SubmitDocFinalization(actor, seed.repo, inbound.ChunkedDoc{Hash: hash, Format: plan.Manifest.Format, Envelope: plan.Manifest.Envelope, Chunks: plan.Manifest.Chunks})
		if err != nil {
			test.Fatal(err)
		}
		for attempt := 0; ; attempt++ {
			job, err := storage.GetDocJob(system, seed.repo, status.ID)
			if err != nil {
				test.Fatal(err)
			}
			if job.State == "completed" {
				break
			}
			if !job.Pending() || attempt > 300 {
				test.Fatalf("the document's job: %+v", job)
			}
			_ = workers.Finalization.Process(system, 1)
			time.Sleep(20 * time.Millisecond)
		}
		seed.parts[hash] = canonical
		return hash, len(plan.Order)
	}
	at := func(seconds int) *time.Time {
		value := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC).Add(time.Duration(seconds) * time.Second).Add(120 * time.Millisecond)
		return &value
	}
	record := func(ordinal int) string { return fmt.Sprintf("m%04d", ordinal) }
	ranged := func(first, last, events, firstEvent int) domain.AnchoredRange {
		return domain.AnchoredRange{First: record(first), Last: record(last), FirstOrdinal: first, LastOrdinal: last, Commands: (last - first + 1) / 4,
			StartedAt: at(first), EndedAt: at(last), FirstEvent: firstEvent, Events: events}
	}

	// The session that spawned it.
	parentDoc, _ := upload(exportConversation(seed.parent, 0, 4, 0))
	parentCommit := exportTestSHA("parent " + suffix)
	parentBody := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Content:  &domain.AnchoredContent{Events: 4, Parts: []domain.AnchoredContentPart{{Doc: parentDoc, Events: 4}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: ranged(0, 3, 4, 0), ClosesTurn: true, Commits: []domain.AnchoredCommit{{SHA: parentCommit, Rule: domain.AnchoredLinkPrintedNumber}}}}}
	if _, err := service.PutAnchoredSession(actor, seed.repo, domain.ProviderClaude, seed.parent, parentBody); err != nil {
		test.Fatal(err)
	}

	// Its conversation: a long first part of several chunks, then two more.
	first, chunks := upload(exportConversation(seed.session, 0, 60, 2000))
	if chunks < 2 {
		test.Fatalf("the first part is %d chunk; the fixture needs several", chunks)
	}
	second, _ := upload(exportConversation(seed.session, 60, 25, 0))
	third, _ := upload(exportConversation(seed.session, 85, 15, 0))
	for index := 1; index <= 5; index++ {
		seed.commits = append(seed.commits, exportTestSHA(fmt.Sprintf("commit %d %s", index, suffix)))
	}
	commit := func(index int, rule string) domain.AnchoredCommit {
		return domain.AnchoredCommit{SHA: seed.commits[index], Rule: rule, CreatedAt: at(index * 10), AuthoredAt: at(index * 10),
			AuthorEmail: "owner-" + suffix + "@example.test", Subject: fmt.Sprintf("feat: step %d", index+1)}
	}
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Sub: true, Parent: seed.parent,
		Spawn: &domain.AnchoredSpawn{AtRecord: record(1), AtOrdinal: 1, Rule: domain.AnchoredSpawnToolCall, CallID: "call-1"},
		Scope: domain.AnchoredScopeFolder, Machine: "studio", StartedAt: at(0), EndedAt: at(99), Records: 100, Commands: 25,
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: ranged(0, 39, 40, 0), ClosesTurn: true, Commits: []domain.AnchoredCommit{commit(0, domain.AnchoredLinkPrintedNumber), commit(1, domain.AnchoredLinkFolderAndTime)}},
			{AnchoredRange: ranged(40, 69, 30, 40), Commits: []domain.AnchoredCommit{commit(2, domain.AnchoredLinkPrintedNumber)}},
			{AnchoredRange: ranged(70, 89, 20, 70), ClosesTurn: true, Commits: []domain.AnchoredCommit{commit(3, domain.AnchoredLinkPrintedNumber), commit(4, domain.AnchoredLinkPrintedNumber)}},
		},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: ranged(90, 99, 10, 90),
			Turns:  []domain.AnchoredTurnMark{{FirstOrdinal: 90, FirstEvent: 90, StartedAt: at(90)}, {FirstOrdinal: 95, FirstEvent: 95, StartedAt: at(95)}},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "feature", Rule: domain.AnchoredPlaceRecorded}}},
		AgentCalls: []domain.AnchoredAgentCall{{Tool: "Agent", From: seed.session, To: []string{"helper"}, Status: "completed", At: at(5), Record: record(5)}},
		Content:    &domain.AnchoredContent{Events: 100, Parts: []domain.AnchoredContentPart{{Doc: first, Events: 60}, {Doc: second, Events: 25}, {Doc: third, Events: 15}}},
	}
	if _, err := service.PutAnchoredSession(actor, seed.repo, domain.ProviderClaude, seed.session, body); err != nil {
		test.Fatal(err)
	}
	seed.summary = domain.AnchoredSummaryBody{Summary: "Built the parser in three steps.", KeyFacts: []string{"the parser reads JSON"}, OpenTasks: []string{"document it"}}
	if _, err := service.PutAnchoredSummary(actor, seed.repo, domain.ProviderClaude, seed.session, seed.commits[2], seed.summary); err != nil {
		test.Fatal(err)
	}
	if seed.original, err = storage.GetAnchoredSession(system, seed.repo, domain.ProviderClaude, seed.session); err != nil {
		test.Fatal(err)
	}
	return seed
}

// replaceWithoutItsRecords stores the report that replaced the seeded one: a
// later reading of the session that names another conversation, as on
// 2026-12-01. The server then deleted the documents it no longer names; it
// now keeps them, with the report replaced, because the report replacing it
// drops records (migration 0183). The point-in-time copy stays the way to
// recover a report the server no longer keeps.
func replaceWithoutItsRecords(test *testing.T, ctx context.Context, storage *store.PostgresStore, seed exportSeed) {
	test.Helper()
	service := app.NewService(storage, storage, storage)
	system := inbound.WithSystemActor(ctx)
	actor := inbound.WithRepositoryActor(ctx, seed.owner.ID)
	canonical, err := domain.CanonicalBytes(exportConversation(seed.session+"-later", 0, 5, 0))
	if err != nil {
		test.Fatal(err)
	}
	later := domain.SessionDoc{Hash: domain.HashContent(canonical)}
	if err := json.Unmarshal(canonical, &later.CIR); err != nil {
		test.Fatal(err)
	}
	if _, err := storage.PutDoc(system, seed.repo, later); err != nil {
		test.Fatal(err)
	}
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Sub: true, Parent: seed.parent, Spawn: seed.original.Body.Spawn,
		Scope: domain.AnchoredScopeFolder, Records: 5,
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "later-1", Last: "later-5", LastOrdinal: 4, Events: 5}, Unplaced: true},
		Content:     &domain.AnchoredContent{Events: 5, Parts: []domain.AnchoredContentPart{{Doc: later.Hash, Events: 5}}}}
	receipt, err := service.PutAnchoredSession(actor, seed.repo, domain.ProviderClaude, seed.session, body)
	if err != nil || receipt.Revision != 2 {
		test.Fatalf("the replacing report: %+v %v", receipt, err)
	}
	for _, part := range seed.original.Body.Content.Parts {
		if have, err := storage.HasDocs(system, seed.repo, []domain.ContentHash{part.Doc}); err != nil || len(have) != 1 {
			test.Fatalf("the replaced document %s was deleted: %v %v", part.Doc, have, err)
		}
	}
	kept, err := storage.GetReplacedAnchoredReport(system, seed.repo, domain.ProviderClaude, seed.session, 1)
	if err != nil || kept.Session.BodyHash != seed.original.BodyHash || kept.ReplacedBy != 2 {
		test.Fatalf("the replaced report was not kept: %+v %v", kept, err)
	}
}

// runExport runs the command as the operator does.
func runExport(test *testing.T, ctx context.Context, dsn string, args ...string) (exportedSession, string, error) {
	test.Helper()
	test.Setenv("CXT_POSTGRES_DSN", dsn)
	var stdout, stderr bytes.Buffer
	err := runExportAnchoredSession(ctx, append(args, "--json"), &stdout, &stderr)
	var result exportedSession
	if err == nil {
		if decodeErr := json.Unmarshal(stdout.Bytes(), &result); decodeErr != nil {
			test.Fatalf("the output is not JSON: %v\n%s", decodeErr, stdout.String())
		}
	} else if stdout.Len() != 0 {
		test.Fatalf("a refused export printed: %s", stdout.String())
	}
	return result, stderr.String(), err
}

// buildForExportTest builds each program at once, each a go build in its
// folder: the output path, then the build's arguments.
func buildForExportTest(test *testing.T, builds map[string][]string) {
	test.Helper()
	failures := make(chan string, len(builds))
	var group sync.WaitGroup
	for directory, args := range builds {
		group.Add(1)
		go func() {
			defer group.Done()
			command := exec.Command("go", append([]string{"build", "-o"}, args...)...)
			command.Dir, command.Env = directory, os.Environ()
			if out, err := command.CombinedOutput(); err != nil {
				failures <- fmt.Sprintf("go build %v in %s: %v\n%s", args, directory, err, out)
			}
		}()
	}
	group.Wait()
	close(failures)
	for failure := range failures {
		test.Error(failure)
	}
	if test.Failed() {
		test.FailNow()
	}
}

func freeLoopbackPort(test *testing.T) int {
	test.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		test.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// A session report replaced by one that lacked its records is recovered:
// read from a point-in-time copy of the database, of the release before the
// current schema, as an account that may only read, it is written as cxt
// keeps a session it sent, under a new identifier; cxt segments resend then
// sends it to the server that lost it, which holds it again as that session:
// the same report, commit links and spawn point, and the same documents.
func TestExportAnchoredSessionPGRecoversAReplacedReportThroughResend(test *testing.T) {
	databases := newExportDatabases(test)
	cliRoot, err := filepath.Abs("../../../cli")
	if err != nil {
		test.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cliRoot, "cmd", "cxt")); err != nil {
		test.Skip("the cxt source is not beside the server's; the recovery is driven with the real cxt only in the full repository")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	suffix := strings.ToLower(domain.NewID("")[:10])
	production, copied, damaged := "cxt_export_prod_"+suffix, "cxt_export_copy_"+suffix, "cxt_export_damaged_"+suffix
	databases.create(ctx, production, "template0")
	storage, err := store.NewPostgresStore(ctx, databases.dsn(production, "", ""))
	if err != nil {
		test.Fatal(err)
	}
	if _, err := storage.ApplyMigrations(ctx, exportMigrations); err != nil {
		test.Fatal(err)
	}
	remote := "https://github.com/example/recover-" + suffix + ".git"
	seed := seedReplacedSession(test, ctx, storage, remote, suffix)
	// The session was archived: the mark is not part of the report.
	if _, err := app.NewService(storage, storage, storage).SetAnchoredSessionArchived(inbound.WithRepositoryActor(ctx, seed.owner.ID), seed.repo, domain.ProviderClaude, seed.session, true); err != nil {
		test.Fatal(err)
	}
	if seed.original, err = storage.GetAnchoredSession(inbound.WithSystemActor(ctx), seed.repo, domain.ProviderClaude, seed.session); err != nil || seed.original.ArchivedAt == nil {
		test.Fatalf("the archived session: %+v %v", seed.original, err)
	}
	storage.Close()

	// The point-in-time copy, taken before the report was replaced, and
	// another copy whose storage lost a chunk and corrupted another.
	databases.create(ctx, copied, production)
	databases.create(ctx, damaged, production)
	if storage, err = store.NewPostgresStore(ctx, databases.dsn(production, "", "")); err != nil {
		test.Fatal(err)
	}
	replaceWithoutItsRecords(test, ctx, storage, seed)
	storage.Close()

	// The copy is of the release before migration 0172, which this release's
	// server refuses to serve.
	databases.exec(ctx, copied,
		"DROP TABLE anchored_session_usage",
		"ALTER TABLE users DROP COLUMN show_token_activity",
		"DELETE FROM schema_migrations WHERE version LIKE '0172%'")
	verifier, err := store.NewPostgresStore(ctx, databases.dsn(copied, "", ""))
	if err != nil {
		test.Fatal(err)
	}
	if err := verifier.VerifyMigrations(ctx, exportMigrations); err == nil {
		test.Fatal("the copy of the earlier release passes this release's schema verification; the fixture does not stand for it")
	}
	verifier.Close()
	reader, password := databases.readOnlyRole(ctx, copied)
	databases.exec(ctx, "postgres", "ALTER DATABASE "+pgx.Identifier{copied}.Sanitize()+" SET default_transaction_read_only = on")
	readerDSN := databases.dsn(copied, reader, password)
	// The reader can write nothing there, by its rights alone.
	if conn, err := pgx.Connect(ctx, readerDSN); err != nil {
		test.Fatal(err)
	} else {
		if _, err := conn.Exec(ctx, "SET default_transaction_read_only = off"); err != nil {
			test.Fatal(err)
		}
		_, err = conn.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES('9999_probe.sql')")
		conn.Close(ctx)
		if err == nil || !strings.Contains(err.Error(), "permission denied") {
			test.Fatalf("the reader could write: %v", err)
		}
	}

	// The folder cxt keeps copies in, set up as cxt init sets it up.
	home := test.TempDir()
	folder := filepath.Join(test.TempDir(), "app")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		test.Fatal(err)
	}
	binaries := test.TempDir()
	cxt, cxtd := filepath.Join(binaries, "cxt"), filepath.Join(binaries, "cxtd")
	buildForExportTest(test, map[string][]string{cliRoot: {cxt, "./cmd/cxt"}, "../..": {cxtd, "-tags", "postgres", "./cmd/cxtd"}})
	environment := append(os.Environ(), "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, ".cache"), "XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"GIT_CONFIG_GLOBAL="+filepath.Join(home, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1", "CXT_REMOTE=", "CXT_TOKEN=")
	run := func(name string, args ...string) (string, error) {
		test.Helper()
		command := exec.CommandContext(ctx, name, args...)
		command.Dir, command.Env = folder, environment
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		err := command.Run()
		if err != nil {
			return stdout.String(), fmt.Errorf("%s %v: %w\n%s%s", filepath.Base(name), args, err, stdout.String(), stderr.String())
		}
		return stdout.String(), nil
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", remote}} {
		if _, err := run("git", args...); err != nil {
			test.Fatal(err)
		}
	}
	if out, err := run(cxt, "init", "--no-hooks"); err != nil || !strings.Contains(out, "(repo "+strings.TrimPrefix(string(seed.repo), "sha256:")[:8]) {
		test.Fatalf("cxt init: %q %v; the repository is %s", out, err, seed.repo)
	}
	recovered := seed.session + ".r1"
	args := []string{"--repo", string(seed.repo), "--provider", "claude", "--session", seed.session, "--as", recovered, "--out", folder}
	copyFolder := filepath.Join(folder, ".cxt", "sessions", "claude", recovered)

	// A copy that lost a chunk and holds another that is not its bytes
	// writes nothing, and says what is wrong with each document.
	damage := func() (domain.ContentHash, domain.ContentHash) {
		test.Helper()
		conn, err := pgx.Connect(ctx, databases.dsn(damaged, "", ""))
		if err != nil {
			test.Fatal(err)
		}
		defer conn.Close(ctx)
		lost := seed.original.Body.Content.Parts[0].Doc
		corrupted := seed.original.Body.Content.Parts[2].Doc
		chunks := func(doc domain.ContentHash) []domain.ContentHash {
			plan, _ := domain.PlanDocChunks(seed.parts[doc])
			return plan.Manifest.Chunks
		}
		if _, err := conn.Exec(ctx, "DELETE FROM repo_blobs WHERE repo_id=$1 AND kind='chunk' AND hash=$2", string(seed.repo), string(chunks(lost)[1])); err != nil {
			test.Fatal(err)
		}
		if _, err := conn.Exec(ctx, "UPDATE blobs SET bytes=$2 WHERE hash=$1", string(chunks(corrupted)[0]), []byte(`{"kind":"message","seq":85}`)); err != nil {
			test.Fatal(err)
		}
		return lost, chunks(lost)[1]
	}
	lost, lostChunk := damage()
	if _, _, err := runExport(test, ctx, databases.dsn(damaged, "", ""), args...); err == nil ||
		!strings.Contains(err.Error(), "document "+string(lost)+" lacks 1 chunks: "+string(lostChunk)) ||
		!strings.Contains(err.Error(), string(seed.original.Body.Content.Parts[2].Doc)) || !strings.Contains(err.Error(), "nothing was written") {
		test.Fatalf("the export of a damaged copy: %v", err)
	}
	if _, err := os.Lstat(copyFolder); !errors.Is(err, os.ErrNotExist) {
		test.Fatalf("the export of a damaged copy left %s: %v", copyFolder, err)
	}
	// A revision other than the one meant is refused.
	if _, _, err := runExport(test, ctx, readerDSN, append(slices.Clone(args), "--expect-revision", "2")...); err == nil || !strings.Contains(err.Error(), "is revision 1, not 2") {
		test.Fatalf("an export of another revision than the one meant: %v", err)
	}
	if _, _, err := runExport(test, ctx, readerDSN, append(slices.Clone(args), "--expect-body-hash", string(domain.HashContent([]byte("another report"))))...); err == nil ||
		!strings.Contains(err.Error(), "has body hash "+string(seed.original.BodyHash)+", not") {
		test.Fatalf("an export of another report than the one meant: %v", err)
	}
	if _, err := os.Lstat(copyFolder); !errors.Is(err, os.ErrNotExist) {
		test.Fatalf("a refused export left %s: %v", copyFolder, err)
	}

	// The export from the copy, as the reader.
	result, _, err := runExport(test, ctx, readerDSN, append(slices.Clone(args), "--expect-revision", "1", "--expect-body-hash", string(seed.original.BodyHash))...)
	if err != nil {
		test.Fatal(err)
	}
	if !result.ReadOnly || result.Revision != 1 || result.BodyHash != seed.original.BodyHash || result.Uploader != seed.owner.ID || result.UploaderUsername != seed.owner.Username ||
		!result.Archived || result.ArchivedAt == nil || !result.ArchivedAt.Equal(*seed.original.ArchivedAt) || result.Archive != "cxt segments archive claude "+recovered || result.Folder != copyFolder ||
		result.CommitLinks != 5 || !slices.Equal(result.Commits, seed.commits) || result.Segments != 3 || result.Events != 100 || len(result.Parts) != 3 || result.Parent != seed.parent ||
		result.Next != "cxt segments resend claude "+recovered || len(result.Summaries) != 1 || result.Summaries[0].Commit != seed.commits[2] ||
		!reflect.DeepEqual(result.Summaries[0].Body, seed.summary.Canonical()) {
		test.Fatalf("what the export says it wrote: %+v", result)
	}
	for _, part := range result.Parts {
		if part.WrittenAs != "cxt" {
			test.Fatalf("a document was not written in cxt's encoding: %+v", part)
		}
	}
	entries, err := os.ReadDir(copyFolder)
	if err != nil {
		test.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"conversation", "log.jsonl", "report.json"}) {
		test.Fatalf("the copy holds %v", names)
	}
	// An export into the folder it wrote is refused and leaves it as it is.
	before, _ := os.ReadFile(filepath.Join(copyFolder, "report.json"))
	if _, _, err := runExport(test, ctx, readerDSN, args...); err == nil || !strings.Contains(err.Error(), "exists") {
		test.Fatalf("an export into a folder that exists: %v", err)
	}
	if after, _ := os.ReadFile(filepath.Join(copyFolder, "report.json")); !bytes.Equal(before, after) {
		test.Fatal("the refused export changed the copy")
	}

	// The server that lost the session, and cxt signed in as its uploader.
	port := freeLoopbackPort(test)
	origin := fmt.Sprintf("http://127.0.0.1:%d", port)
	migrations, err := filepath.Abs(exportMigrations)
	if err != nil {
		test.Fatal(err)
	}
	server := exec.CommandContext(ctx, cxtd, "serve", "--addr", fmt.Sprintf("127.0.0.1:%d", port), "--data", filepath.Join(home, "server-data"))
	server.Env = append(os.Environ(), "HOME="+home, "CXT_ENV_FILE=/dev/null", "CXT_AUTH=dev", "CXT_POSTGRES_DSN="+databases.dsn(production, "", ""),
		"CXT_MIGRATIONS_DIR="+migrations, "CXT_PUBLIC_URL="+origin, "CXT_COOKIE_SECURE=0", "CXT_CORS_ORIGINS="+origin, "RESEND_API_KEY=")
	var serverLog bytes.Buffer
	server.Stdout, server.Stderr = &serverLog, &serverLog
	if err := server.Start(); err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() {
		_ = server.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = server.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			_ = server.Process.Kill()
			<-done
		}
		if test.Failed() {
			test.Logf("the server's log:\n%s", serverLog.String())
		}
	})
	for attempt := 0; ; attempt++ {
		response, err := http.Get(origin + "/api/v1/repos")
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				break
			}
		}
		if attempt > 150 {
			test.Fatalf("the server did not start: %v\n%s", err, serverLog.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	environment = append(environment, "CXT_REMOTE="+origin+"/api/v1", "CXT_TOKEN=dev:"+seed.owner.Email+":Owner")

	// cxt finds the copy and names the command that sends it.
	out, err := run(cxt, "segments", "doctor", "--json")
	if err != nil {
		test.Fatal(err)
	}
	var diagnosis struct {
		Findings []struct {
			Code    string `json:"code"`
			Fix     string `json:"fix"`
			Session *struct {
				SessionID string `json:"session_id"`
			} `json:"session"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(out), &diagnosis); err != nil {
		test.Fatalf("doctor: %v\n%s", err, out)
	}
	found := false
	for _, finding := range diagnosis.Findings {
		found = found || finding.Code == "only-in-copy" && finding.Session != nil && finding.Session.SessionID == recovered && finding.Fix == "cxt segments resend claude "+recovered
	}
	if !found {
		test.Fatalf("doctor does not name the copy to send: %s", out)
	}
	out, err = run(cxt, "segments", "resend", "claude", recovered, "--json")
	if err != nil {
		test.Fatal(err)
	}
	var resent struct {
		Stored   int `json:"stored"`
		Sessions []struct {
			ID       string `json:"id"`
			State    string `json:"state"`
			Revision int64  `json:"revision"`
			Content  string `json:"content"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(out), &resent); err != nil || resent.Stored != 1 || len(resent.Sessions) != 1 || resent.Sessions[0].ID != recovered ||
		resent.Sessions[0].State != "stored" || resent.Sessions[0].Revision != 1 || resent.Sessions[0].Content != "stored" {
		test.Fatalf("cxt segments resend: %v\n%s", err, out)
	}
	out, err = run(cxt, "segments", "log", "claude", recovered, "--json")
	if err != nil || !strings.Contains(out, "exported by cxt-admin from revision 1") || !strings.Contains(out, "sent again from the copy") {
		test.Fatalf("the copy's log: %v\n%s", err, out)
	}
	// The copy was sent unarchived; the command the export printed archives
	// it again.
	if storage, err = store.NewPostgresStore(ctx, databases.dsn(production, "", "")); err != nil {
		test.Fatal(err)
	}
	defer storage.Close()
	system := inbound.WithSystemActor(ctx)
	if sent, err := storage.GetAnchoredSession(system, seed.repo, domain.ProviderClaude, recovered); err != nil || sent.ArchivedAt != nil {
		test.Fatalf("the session as resend sent it: %+v %v", sent, err)
	}
	if _, err := run(cxt, strings.Fields(result.Archive)[1:]...); err != nil {
		test.Fatal(err)
	}

	// The server holds the report again, as the new, archived session of its
	// uploader: the same body, commit links, spawn point and documents.
	held, err := storage.GetAnchoredSession(system, seed.repo, domain.ProviderClaude, recovered)
	if err != nil {
		test.Fatal(err)
	}
	if held.Uploader != seed.owner.ID || held.Revision != 1 || held.BodyHash != seed.original.BodyHash || !reflect.DeepEqual(held.Body, seed.original.Body) ||
		held.ArchivedAt == nil || held.ArchivedBy != seed.owner.ID {
		test.Fatalf("the recovered report differs:\n%+v\nwant\n%+v", held, seed.original)
	}
	for index, sha := range seed.commits {
		links, err := storage.ListAnchoredCommitLinks(system, seed.repo, sha)
		if err != nil {
			test.Fatal(err)
		}
		want := domain.AnchoredCommitLink{Provider: domain.ProviderClaude, SessionID: recovered, CommitSHA: sha, SegmentNo: []int{1, 1, 2, 3, 3}[index],
			Rule: []string{domain.AnchoredLinkPrintedNumber, domain.AnchoredLinkFolderAndTime, domain.AnchoredLinkPrintedNumber, domain.AnchoredLinkPrintedNumber, domain.AnchoredLinkPrintedNumber}[index]}
		if !slices.Contains(links, want) {
			test.Fatalf("commit %s links %+v, not %+v", sha, links, want)
		}
	}
	for _, part := range seed.original.Body.Content.Parts {
		body, err := storage.StoredDocumentBytes(system, seed.repo, part.Doc)
		if err != nil || !bytes.Equal(body, seed.parts[part.Doc]) {
			test.Fatalf("document %s on the server after the resend: %v", part.Doc, err)
		}
		doc, err := storage.GetDoc(system, seed.repo, part.Doc)
		if err != nil || len(doc.CIR.Events) != part.Events {
			test.Fatalf("the events of %s: %d, %v", part.Doc, len(doc.CIR.Events), err)
		}
	}
	// The session the server held is left as it was.
	if live, err := storage.GetAnchoredSession(system, seed.repo, domain.ProviderClaude, seed.session); err != nil || live.Revision != 2 || live.Body.Records != 5 {
		test.Fatalf("the live session after the recovery: %+v %v", live, err)
	}
}

// A report the server kept after a replacement that dropped records is
// exported from the live database by its revision, with the same checks and
// files as a stored report, until its retention ends; a revision the server
// does not keep names the query that lists what it keeps.
func TestExportAnchoredSessionPGReadsAReportTheServerKept(test *testing.T) {
	databases := newExportDatabases(test)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	suffix := strings.ToLower(domain.NewID("")[:10])
	live := "cxt_export_kept_" + suffix
	databases.create(ctx, live, "template0")
	storage, err := store.NewPostgresStore(ctx, databases.dsn(live, "", ""))
	if err != nil {
		test.Fatal(err)
	}
	defer storage.Close()
	if _, err := storage.ApplyMigrations(ctx, exportMigrations); err != nil {
		test.Fatal(err)
	}
	seed := seedReplacedSession(test, ctx, storage, "https://github.com/example/kept-"+suffix+".git", suffix)
	if _, err := app.NewService(storage, storage, storage).SetAnchoredSessionArchived(inbound.WithRepositoryActor(ctx, seed.owner.ID), seed.repo, domain.ProviderClaude, seed.session, true); err != nil {
		test.Fatal(err)
	}
	system := inbound.WithSystemActor(ctx)
	if seed.original, err = storage.GetAnchoredSession(system, seed.repo, domain.ProviderClaude, seed.session); err != nil || seed.original.ArchivedAt == nil {
		test.Fatalf("the archived session: %+v %v", seed.original, err)
	}
	replaceWithoutItsRecords(test, ctx, storage, seed)
	kept, err := storage.GetReplacedAnchoredReport(system, seed.repo, domain.ProviderClaude, seed.session, 1)
	if err != nil {
		test.Fatal(err)
	}
	reader, password := databases.readOnlyRole(ctx, live)
	readerDSN := databases.dsn(live, reader, password)
	out := test.TempDir()
	recovered := seed.session + ".r1"
	args := []string{"--repo", string(seed.repo), "--provider", "claude", "--session", seed.session, "--as", recovered, "--out", out}

	// Without the option the stored report is read, as before.
	if _, _, err := runExport(test, ctx, readerDSN, append(slices.Clone(args), "--expect-revision", "1")...); err == nil || !strings.Contains(err.Error(), "is revision 2, not 1") {
		test.Fatalf("the stored report: %v", err)
	}
	// A revision the server does not keep.
	if _, _, err := runExport(test, ctx, readerDSN, append(slices.Clone(args), "--replaced-revision", "2")...); err == nil ||
		!strings.Contains(err.Error(), "the server keeps no revision 2 of claude "+seed.session) || !strings.Contains(err.Error(), "FROM anchored_session_replaced_reports WHERE repo_id='"+string(seed.repo)+"'") {
		test.Fatalf("a revision the server does not keep: %v", err)
	}
	copyFolder := filepath.Join(out, ".cxt", "sessions", "claude", recovered)
	if _, err := os.Lstat(copyFolder); !errors.Is(err, os.ErrNotExist) {
		test.Fatalf("a refused export left %s: %v", copyFolder, err)
	}

	result, _, err := runExport(test, ctx, readerDSN, append(slices.Clone(args), "--replaced-revision", "1", "--expect-body-hash", string(seed.original.BodyHash))...)
	if err != nil {
		test.Fatal(err)
	}
	if !result.ReadOnly || result.Revision != 1 || result.BodyHash != seed.original.BodyHash || result.Uploader != seed.owner.ID ||
		!result.Archived || result.Archive != "cxt segments archive claude "+recovered || result.Events != 100 || len(result.Parts) != 3 || result.Segments != 3 ||
		result.ReplacedBy != 2 || result.ReplacedAt == nil || !result.ReplacedAt.Equal(kept.ReplacedAt) || result.DeleteAfter == nil || !result.DeleteAfter.Equal(kept.DeleteAfter) ||
		len(result.Summaries) != 1 || result.Next != "cxt segments resend claude "+recovered {
		test.Fatalf("what the export of the kept report says: %+v", result)
	}
	raw, err := os.ReadFile(filepath.Join(copyFolder, "report.json"))
	if err != nil {
		test.Fatal(err)
	}
	var written sessionCopyReport
	if err := json.Unmarshal(raw, &written); err != nil || written.SessionID != recovered {
		test.Fatalf("report.json: %v %s", err, raw)
	}
	if hash, err := written.Body.Canonical().Hash(); err != nil || hash != seed.original.BodyHash {
		test.Fatalf("the copy is not the report replaced: %s %v", hash, err)
	}
}

// The identifier the copy goes under must be one the database holds no
// session under, of any uploader, and does not remember as removed: cxt
// segments resend of a copy under a stored session's identifier replaces that
// session's report, and the server deletes the conversation it named. Such an
// export writes nothing. One under a free identifier names the uploader by
// username and says that the archived session is sent unarchived.
func TestExportAnchoredSessionPGRefusesAnIdentifierTheDatabaseHolds(test *testing.T) {
	databases := newExportDatabases(test)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	suffix := strings.ToLower(domain.NewID("")[:10])
	copied := "cxt_export_held_" + suffix
	databases.create(ctx, copied, "template0")
	storage, err := store.NewPostgresStore(ctx, databases.dsn(copied, "", ""))
	if err != nil {
		test.Fatal(err)
	}
	defer storage.Close()
	if _, err := storage.ApplyMigrations(ctx, exportMigrations); err != nil {
		test.Fatal(err)
	}
	seed := seedReplacedSession(test, ctx, storage, "https://github.com/example/held-"+suffix+".git", suffix)
	service := app.NewService(storage, storage, storage)
	system := inbound.WithSystemActor(ctx)
	actor := inbound.WithRepositoryActor(ctx, seed.owner.ID)

	// A session of the same uploader with a document of its own, one of
	// another account, and one that was removed.
	canonical, err := domain.CanonicalBytes(exportConversation("sibling-"+suffix, 0, 3, 0))
	if err != nil {
		test.Fatal(err)
	}
	own := domain.SessionDoc{Hash: domain.HashContent(canonical)}
	if err := json.Unmarshal(canonical, &own.CIR); err != nil {
		test.Fatal(err)
	}
	if _, err := storage.PutDoc(system, seed.repo, own); err != nil {
		test.Fatal(err)
	}
	sibling, foreign, removed := "sibling-"+suffix, "foreign-"+suffix, "removed-"+suffix
	siblingBody := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 3,
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s3", LastOrdinal: 2, Events: 3}, Unplaced: true},
		Content:     &domain.AnchoredContent{Events: 3, Parts: []domain.AnchoredContentPart{{Doc: own.Hash, Events: 3}}}}
	if _, err := service.PutAnchoredSession(actor, seed.repo, domain.ProviderClaude, sibling, siblingBody); err != nil {
		test.Fatal(err)
	}
	other := domain.User{ID: "dev:other-" + suffix + "@example.test", Username: "other-" + suffix, Email: "other-" + suffix + "@example.test", Name: "Other"}
	if err := storage.UpsertUser(system, other); err != nil {
		test.Fatal(err)
	}
	foreignBody := siblingBody.Canonical()
	foreignHash, err := foreignBody.Hash()
	if err != nil {
		test.Fatal(err)
	}
	now := time.Now().UTC()
	if err := storage.PutAnchoredSession(system, domain.AnchoredSession{RepoID: seed.repo, Provider: domain.ProviderClaude, SessionID: foreign, Uploader: other.ID,
		Revision: 1, BodyHash: foreignHash, CreatedAt: now, UpdatedAt: now, Body: foreignBody}); err != nil {
		test.Fatal(err)
	}
	if err := storage.PutAnchoredSessionRemoval(system, domain.AnchoredSessionRemoval{RepoID: seed.repo, Provider: domain.ProviderClaude, SessionID: removed,
		Uploader: seed.owner.ID, RemovedBy: seed.owner.ID, RemovedAt: now}); err != nil {
		test.Fatal(err)
	}
	if _, err := service.SetAnchoredSessionArchived(actor, seed.repo, domain.ProviderClaude, seed.session, true); err != nil {
		test.Fatal(err)
	}
	archived, err := storage.GetAnchoredSession(system, seed.repo, domain.ProviderClaude, seed.session)
	if err != nil || archived.ArchivedAt == nil {
		test.Fatalf("the archived session: %+v %v", archived, err)
	}
	reader, password := databases.readOnlyRole(ctx, copied)
	readerDSN := databases.dsn(copied, reader, password)

	out := test.TempDir()
	args := func(as string) []string {
		return []string{"--repo", string(seed.repo), "--provider", "claude", "--session", seed.session, "--as", as, "--out", out}
	}
	for as, want := range map[string]string{
		sibling:     "the database holds a session claude " + sibling + " (revision 1, uploaded by " + seed.owner.ID + "): a copy sent under that identifier would replace it",
		foreign:     "the database holds a session claude " + foreign + " (revision 1, uploaded by " + other.ID + ")",
		seed.parent: "the database holds a session claude " + seed.parent + " (revision 1",
		removed:     "the session claude " + removed + " was removed from the server",
	} {
		if _, _, err := runExport(test, ctx, readerDSN, args(as)...); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "nothing was written") {
			test.Errorf("an export under %s: %v", as, err)
		}
		if _, err := os.Lstat(filepath.Join(out, ".cxt", "sessions", "claude", as)); !errors.Is(err, os.ErrNotExist) {
			test.Errorf("the refused export under %s wrote its folder: %v", as, err)
		}
	}
	// The sessions are left as they were.
	if held, err := storage.GetAnchoredSession(system, seed.repo, domain.ProviderClaude, sibling); err != nil || held.Revision != 1 || held.Body.Records != 3 {
		test.Fatalf("the sibling after the refused export: %+v %v", held, err)
	}

	// A free identifier: the uploader by username, and the archive mark.
	free := seed.session + ".r1"
	result, _, err := runExport(test, ctx, readerDSN, args(free)...)
	if err != nil {
		test.Fatal(err)
	}
	if result.Uploader != seed.owner.ID || result.UploaderUsername != seed.owner.Username || !result.Archived || result.ArchivedAt == nil ||
		!result.ArchivedAt.Equal(*archived.ArchivedAt) || result.Archive != "cxt segments archive claude "+free || result.Next != "cxt segments resend claude "+free {
		test.Fatalf("what the export says: %+v", result)
	}
	test.Setenv("CXT_POSTGRES_DSN", readerDSN)
	var text, stderr bytes.Buffer
	if err := runExportAnchoredSession(ctx, args(free+"b"), &text, &stderr); err != nil {
		test.Fatal(err)
	}
	for _, line := range []string{
		"uploaded by " + seed.owner.Username + " (user ID " + seed.owner.ID + ")\n",
		"  archived on " + archived.ArchivedAt.UTC().Format(time.RFC3339) + "; the archive mark is not part of the report, so the copy is sent unarchived",
		"with cxt signed in as " + seed.owner.Username + ": cxt segments resend claude " + free + "b\n",
		"then, since the session was archived: cxt segments archive claude " + free + "b\n",
	} {
		if !strings.Contains(text.String(), line) {
			test.Errorf("the output lacks %q:\n%s", line, text.String())
		}
	}
}
