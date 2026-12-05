//go:build postgres

package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestParseExportAnchoredSessionOptions(test *testing.T) {
	repo := string(domain.HashContent([]byte("repo")))
	valid := []string{"--repo", repo, "--provider", "claude", "--session", "99baa3ae-cf55", "--as", "99baa3ae-cf55.r59", "--out", "/tmp/out"}
	options, err := parseExportAnchoredSessionOptions(append(valid, "--expect-revision", "59", "--expect-body-hash", repo, "--json"))
	if err != nil || options.repo != domain.ContentHash(repo) || options.provider != domain.ProviderClaude || options.session != "99baa3ae-cf55" ||
		options.as != "99baa3ae-cf55.r59" || options.out != "/tmp/out" || options.expectRevision != 59 || options.expectBodyHash != domain.ContentHash(repo) || !options.json {
		test.Fatalf("valid options: %+v %v", options, err)
	}
	if options.replaced != 0 {
		test.Fatalf("a stored report is read unless a kept revision is asked for: %+v", options)
	}
	if options, err := parseExportAnchoredSessionOptions(append(valid, "--replaced-revision", "58")); err != nil || options.replaced != 58 {
		test.Fatalf("a kept revision: %+v %v", options, err)
	}
	with := func(name, value string) []string {
		args := append([]string(nil), valid...)
		for index := 0; index < len(args); index += 2 {
			if args[index] == name {
				args[index+1] = value
			}
		}
		return args
	}
	for name, args := range map[string][]string{
		"a repository that is no hash":        with("--repo", "cxthub"),
		"another tool":                        with("--provider", "cursor"),
		"a session that is no identifier":     with("--session", "a/b"),
		"a new identifier that is none":       with("--as", ""),
		"the same identifier again":           with("--as", "99baa3ae-cf55"),
		"no folder":                           with("--out", " "),
		"a body hash that is no hash":         append(append([]string(nil), valid...), "--expect-body-hash", "adb0c270"),
		"a negative revision":                 append(append([]string(nil), valid...), "--expect-revision", "-1"),
		"an argument that is no option":       append(append([]string(nil), valid...), "extra"),
		"an option the command does not know": append(append([]string(nil), valid...), "--apply"),
		"a revision that is not a number":     append(append([]string(nil), valid...), "--expect-revision", "latest"),
		"a negative kept revision":            append(append([]string(nil), valid...), "--replaced-revision", "-2"),
		"a kept revision that is no number":   append(append([]string(nil), valid...), "--replaced-revision", "last"),
	} {
		if _, err := parseExportAnchoredSessionOptions(args); err == nil {
			test.Errorf("%s was taken", name)
		}
	}
	if _, err := parseExportAnchoredSessionOptions([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		test.Fatalf("help: %v", err)
	}
}

// Every connection is read-only by default, whatever the address says.
func TestExportAnchoredSessionDSNIsReadOnly(test *testing.T) {
	for _, dsn := range []string{
		"postgres://reader:secret@db.example.test:5432/cxthub?sslmode=require&default_transaction_read_only=off",
		"host=db.example.test user=reader dbname=cxthub default_transaction_read_only=off",
	} {
		configured, err := exportAnchoredSessionDSN(dsn)
		if err != nil {
			test.Fatal(err)
		}
		config, err := pgx.ParseConfig(configured)
		if err != nil {
			test.Fatal(err)
		}
		if config.RuntimeParams["default_transaction_read_only"] != "on" || config.RuntimeParams["application_name"] != "cxthub-export-session" ||
			config.Host != "db.example.test" || config.User != "reader" || config.Database != "cxthub" {
			test.Fatalf("%s: %+v", dsn, config.RuntimeParams)
		}
	}
	if _, err := exportAnchoredSessionDSN("postgres://%zz"); err == nil {
		test.Fatal("an address that is not one was taken")
	}
}

// The copy goes into a folder of its own, which must not exist, through
// folders that are not links.
func TestSessionCopyFolderNeverWritesIntoAFolderThatExists(test *testing.T) {
	out := test.TempDir()
	folder, err := sessionCopyFolder(out, domain.ProviderClaude, "new-id")
	if err != nil || folder != filepath.Join(out, ".cxt", "sessions", "claude", "new-id") {
		test.Fatalf("the folder of a copy: %q %v", folder, err)
	}
	if err := writeSessionCopy(folder, []sessionCopyFile{{path: "report.json", data: []byte("{}\n")}, {path: "conversation/a.json.gz", data: []byte("x")}}); err != nil {
		test.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{folder: 0o700, filepath.Join(folder, "conversation"): 0o700, filepath.Join(folder, "report.json"): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			test.Fatalf("%s: %v %v", path, info.Mode(), err)
		}
	}
	if _, err := sessionCopyFolder(out, domain.ProviderClaude, "new-id"); err == nil || !strings.Contains(err.Error(), "exists") {
		test.Fatalf("a folder that exists: %v", err)
	}
	if err := writeSessionCopy(folder, []sessionCopyFile{{path: "report.json", data: []byte("other")}}); err == nil {
		test.Fatal("a copy was written into a folder that exists")
	}
	if raw, _ := os.ReadFile(filepath.Join(folder, "report.json")); string(raw) != "{}\n" {
		test.Fatalf("the copy that was there changed: %q", raw)
	}
	linked := test.TempDir()
	if err := os.Symlink(out, filepath.Join(linked, ".cxt")); err != nil {
		test.Fatal(err)
	}
	if _, err := sessionCopyFolder(linked, domain.ProviderClaude, "other-id"); err == nil || !strings.Contains(err.Error(), "is not a folder") {
		test.Fatalf("a copy through a link: %v", err)
	}
}

func exportTestDocument() domain.CIRDocument {
	return domain.CIRDocument{Envelope: domain.CIREnvelope{CIRVersion: "2", SourceProvider: domain.ProviderClaude, SourceModel: "model-a",
		CapturedAt: "2026-11-28T20:30:00.601Z", SessionOriginID: "session-1", Fidelity: domain.FidelityFull, ContextTokens: 10, SourceModels: []string{"model-a"}},
		Events: []domain.CIREvent{
			{Kind: domain.EventMessage, Seq: 0, TS: "2026-11-28T20:30:00.601Z", Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "wait <b>&</b> — naïve café"}}},
			{Kind: domain.EventToolCall, Seq: 1, CallID: "call-1", ToolName: "shell", ProviderToolName: "Bash", Input: map[string]any{"command": "git status"}},
			{Kind: domain.EventToolResult, Seq: 2, CallID: "call-1", Output: "clean"},
		}}
}

// A document is written as cxt writes the copies it keeps, the encoding a
// cxt that reads it back hashes to the document's name.
func TestSessionCopyDocumentIsWhatCxtWrites(test *testing.T) {
	document := exportTestDocument()
	canonical, err := domain.CanonicalBytes(document)
	if err != nil {
		test.Fatal(err)
	}
	hash := domain.HashContent(canonical)
	packed, as, events, err := sessionCopyDocument(hash, canonical)
	if err != nil || as != "cxt" || events != 3 {
		test.Fatalf("the document's file: %q %d %v", as, events, err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		test.Fatal(err)
	}
	plain, err := io.ReadAll(reader)
	if err != nil {
		test.Fatal(err)
	}
	// What cxt writes: its document encoded, one line, compressed.
	var decoded domain.CIRDocument
	if err := json.Unmarshal(canonical, &decoded); err != nil {
		test.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.NewEncoder(&want).Encode(decoded); err != nil {
		test.Fatal(err)
	}
	if !bytes.Equal(plain, want.Bytes()) || bytes.Equal(plain[:len(plain)-1], canonical) {
		test.Fatalf("the file holds %s", plain)
	}
	if _, _, _, err := sessionCopyDocument(domain.HashContent([]byte("another document")), canonical); err == nil {
		test.Fatal("a document was written under another document's name")
	}
}

// report.json is the report cxt keeps for the new identifier, which reads
// back as the stored report, and the log's line holds the fields cxt reads.
func TestSessionCopyFilesReadBackAsTheStoredReport(test *testing.T) {
	document := exportTestDocument()
	canonical, err := domain.CanonicalBytes(document)
	if err != nil {
		test.Fatal(err)
	}
	doc := domain.HashContent(canonical)
	started := time.Date(2026, 11, 28, 20, 30, 0, 601_000_000, time.FixedZone("KST", 9*3600))
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 3, StartedAt: &started,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m3", LastOrdinal: 2, Events: 3},
			Commits: []domain.AnchoredCommit{{SHA: strings.Repeat("a", 40), Rule: domain.AnchoredLinkPrintedNumber}}}},
		Content: &domain.AnchoredContent{Events: 3, Parts: []domain.AnchoredContentPart{{Doc: doc, Events: 3}}}}.Canonical()
	hash, err := body.Hash()
	if err != nil {
		test.Fatal(err)
	}
	session := domain.AnchoredSession{Provider: domain.ProviderClaude, SessionID: "session-1", Revision: 59, BodyHash: hash, Body: body}
	options := exportAnchoredSessionOptions{provider: domain.ProviderClaude, session: "session-1", as: "session-1.r59"}
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	files, parts, err := sessionCopyFiles(options, session, body, map[domain.ContentHash][]byte{doc: canonical}, at)
	if err != nil || len(files) != 3 || len(parts) != 1 || parts[0].File != "conversation/"+strings.TrimPrefix(string(doc), "sha256:")+".json.gz" {
		test.Fatalf("the copy: %+v %+v %v", files, parts, err)
	}
	if files[0].path != "report.json" || files[1].path != parts[0].File || files[2].path != "log.jsonl" {
		test.Fatalf("the files of the copy: %s %s %s", files[0].path, files[1].path, files[2].path)
	}
	var report map[string]json.RawMessage
	if err := json.Unmarshal(files[0].data, &report); err != nil || string(report["provider"]) != `"claude"` || string(report["session_id"]) != `"session-1.r59"` {
		test.Fatalf("report.json: %s %v", files[0].data, err)
	}
	if !bytes.HasPrefix(files[0].data, []byte("{\n  \"provider\": \"claude\",\n  \"session_id\": \"session-1.r59\",\n  \"body\": {\n    \"rule_version\": 1,")) ||
		!bytes.HasSuffix(files[0].data, []byte("}\n")) || !bytes.Contains(files[0].data, []byte(`"started_at": "2026-11-28T11:30:00.601Z"`)) {
		test.Fatalf("report.json is not in the layout cxt keeps: %s", files[0].data)
	}
	var line map[string]any
	if err := json.Unmarshal(bytes.TrimSuffix(files[2].data, []byte("\n")), &line); err != nil || line["at"] != "2026-12-01T03:00:00Z" ||
		line["doc"] != string(doc) || line["parts"] != float64(1) || line["events"] != float64(3) ||
		!strings.Contains(line["action"].(string), "from revision 59 of claude session-1") || !bytes.HasSuffix(files[2].data, []byte("}\n")) {
		test.Fatalf("the log's line: %s %v", files[2].data, err)
	}
	for _, field := range []string{"report", "server_hash", "revision", "report_hash"} {
		if _, claimed := line[field]; claimed {
			test.Fatalf("the log's line claims what the server answered (%s): %s", field, files[2].data)
		}
	}
	// A body that is not the one its hash names, and a document that does
	// not hold the events the report says, are refused.
	other := session
	other.BodyHash = domain.HashContent([]byte("another report"))
	if _, _, err := sessionCopyFiles(options, other, body, map[domain.ContentHash][]byte{doc: canonical}, at); err == nil {
		test.Fatal("a report that does not read back as the stored one was written")
	}
	short := body
	short.Content = &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: doc, Events: 2}}}
	if _, _, err := sessionCopyFiles(options, domain.AnchoredSession{BodyHash: func() domain.ContentHash { h, _ := short.Hash(); return h }()}, short,
		map[domain.ContentHash][]byte{doc: canonical}, at); err == nil || !strings.Contains(err.Error(), "holds 3 events, and the report says 2") {
		test.Fatalf("a document with other events than the report says: %v", err)
	}
}

// Without --json the export says what it wrote, the account to send it as,
// the command that sends it, and, for an archived session, that the copy is
// sent unarchived and the command that archives it again.
func TestExportedSessionIsPrintedForAReader(test *testing.T) {
	doc := domain.HashContent([]byte("part"))
	exported := exportedSession{Provider: domain.ProviderClaude, SessionID: "session-1", As: "session-1.r59", Folder: "/clone/.cxt/sessions/claude/session-1.r59",
		Uploader: "u_owner", UploaderUsername: "owner", Revision: 59, BodyHash: domain.HashContent([]byte("body")), StoredAt: time.Date(2026, 11, 28, 20, 30, 45, 0, time.UTC),
		Records: 3, Events: 3, Segments: 1, CommitLinks: 1, Parent: "parent-1", Parts: []exportedSessionPart{{Doc: doc, Events: 3, Bytes: 120, WrittenAs: "cxt"}},
		Summaries: []exportedSessionSummary{{Commit: strings.Repeat("a", 40), BodyHash: domain.HashContent([]byte("summary"))}}, Next: "cxt segments resend claude session-1.r59"}
	printed := func(exported exportedSession) string {
		test.Helper()
		var out bytes.Buffer
		if err := writeExportedSession(&out, exported); err != nil {
			test.Fatal(err)
		}
		return out.String()
	}
	out := printed(exported)
	for _, line := range []string{
		"wrote /clone/.cxt/sessions/claude/session-1.r59\n",
		"  claude session-1, revision 59 of " + string(domain.HashContent([]byte("body"))) + ", stored 2026-11-28T20:30:45Z, uploaded by owner (user ID u_owner)\n",
		"  3 records, 3 events in 1 documents, 1 segments, 1 commit links\n",
		"  spawned in parent-1\n",
		"  " + string(doc) + " 3 events, 120 bytes, written as cxt\n",
		"  1 commit summaries are stored for it; cxt writes its own again when it sends the copy (--json prints these):\n",
		"next, in the repository whose .cxt folder holds the copy, with cxt signed in as owner: cxt segments resend claude session-1.r59\n",
	} {
		if !strings.Contains(out, line) {
			test.Errorf("the output lacks %q:\n%s", line, out)
		}
	}
	if strings.Contains(out, "archive") {
		test.Errorf("a session that was not archived is said to be:\n%s", out)
	}
	if strings.Contains(out, "kept after") {
		test.Errorf("a stored report is said to be kept:\n%s", out)
	}
	// A report the server kept after a replacement says so.
	replacedAt, deleteAfter := time.Date(2026, 11, 28, 21, 0, 0, 0, time.UTC), time.Date(2026, 12, 28, 21, 0, 0, 0, time.UTC)
	keptCopy := exported
	keptCopy.ReplacedBy, keptCopy.ReplacedAt, keptCopy.DeleteAfter = 60, &replacedAt, &deleteAfter
	if out := printed(keptCopy); !strings.Contains(out, "  kept after revision 60 replaced it on 2026-11-28T21:00:00Z; the server deletes it after 2026-12-28T21:00:00Z\n") {
		test.Errorf("the output of a kept report lacks when it goes:\n%s", out)
	}

	// An archived session, of an account without a username.
	at := time.Date(2026, 12, 1, 11, 35, 36, 572_650_000, time.UTC)
	exported.Archived, exported.ArchivedAt, exported.Archive, exported.UploaderUsername = true, &at, "cxt segments archive claude session-1.r59", ""
	out = printed(exported)
	for _, line := range []string{
		", uploaded by user ID u_owner, an account without a username in the database\n",
		"  archived on 2026-12-01T11:35:36Z; the archive mark is not part of the report, so the copy is sent unarchived: archive it again after the resend\n",
		"next, in the repository whose .cxt folder holds the copy, with cxt signed in as the account of user ID u_owner: cxt segments resend claude session-1.r59\n",
		"then, since the session was archived: cxt segments archive claude session-1.r59\n",
	} {
		if !strings.Contains(out, line) {
			test.Errorf("the output of an archived session lacks %q:\n%s", line, out)
		}
	}
}
