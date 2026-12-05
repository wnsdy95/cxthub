//go:build postgres

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const exportAnchoredSessionUsage = `usage: cxt-admin export-anchored-session --repo REPO --provider claude|codex --session ID --as NEW_ID --out DIR
       [--replaced-revision N] [--expect-revision N] [--expect-body-hash HASH] [--json]
Reads one stored session report and every document of its conversation, and
writes them where cxt keeps what it sent for a session, under the session
identifier NEW_ID: DIR/.cxt/sessions/<tool>/NEW_ID/ with report.json,
conversation/<hex>.json.gz and log.jsonl. Run in the repository whose .cxt
folder that is, cxt segments resend <tool> NEW_ID then sends it to the server
as a session of its own, beside the one stored as ID. It recovers a session
report that was replaced, from a point-in-time copy of the database.
--replaced-revision N reads instead revision N of the session as the server
kept it when a report that dropped records replaced it (migration 0183), for
the retention after that replacement; the live database holds it then, and
no copy is needed. Nothing is written to the database: every query runs in one read-only
transaction, on connections that are read-only by default, and the schema is
neither checked nor migrated, so a copy of an earlier release is read as it
is. Each document is checked against its hash; a document or chunk that is
missing or does not match writes nothing, and the error lists them. A folder
that exists is never written into. NEW_ID must be an identifier the database
neither holds a session under nor remembers as removed: a copy sent under
the identifier of a stored session would replace that session, and the
server would delete the conversation it names. --expect-revision and
--expect-body-hash refuse a stored report other than the one meant. The
output names the uploader by username, which cxt login prints for the
account cxt is signed in as: resend stores the session as the account that
sends it. A session that was archived is sent unarchived, and the output
says to archive it again. The commit summaries stored for the session are
listed in the output: cxt writes its own again when it sends the copy.
Requires CXT_POSTGRES_DSN; give it an account that may only read.`

type exportAnchoredSessionOptions struct {
	repo           domain.ContentHash
	provider       domain.ProviderKind
	session, as    string
	out            string
	expectRevision int64
	expectBodyHash domain.ContentHash
	// replaced is the revision of a kept replaced report to read instead of
	// the stored report, or 0.
	replaced int64
	json     bool
}

func parseExportAnchoredSessionOptions(args []string) (exportAnchoredSessionOptions, error) {
	var options exportAnchoredSessionOptions
	var repo, provider, bodyHash string
	flags := flag.NewFlagSet("export-anchored-session", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&repo, "repo", "", "the repository, by its identifier")
	flags.StringVar(&provider, "provider", "", "the tool that recorded the session: claude or codex")
	flags.StringVar(&options.session, "session", "", "the session as the database stores it")
	flags.StringVar(&options.as, "as", "", "the new session identifier to write the copy under")
	flags.StringVar(&options.out, "out", "", "the folder that holds (or is to hold) the .cxt folder")
	flags.Int64Var(&options.replaced, "replaced-revision", 0, "read this revision as the server kept it after a replacement that dropped records")
	flags.Int64Var(&options.expectRevision, "expect-revision", 0, "refuse unless the stored report has this revision")
	flags.StringVar(&bodyHash, "expect-body-hash", "", "refuse unless the stored report has this body hash")
	flags.BoolVar(&options.json, "json", false, "print what was written as JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return options, flag.ErrHelp
		}
		return options, errors.New("invalid export-anchored-session arguments\n" + exportAnchoredSessionUsage)
	}
	options.repo, options.provider = domain.ContentHash(strings.TrimSpace(repo)), domain.ProviderKind(strings.TrimSpace(provider))
	options.session, options.as, options.out = strings.TrimSpace(options.session), strings.TrimSpace(options.as), strings.TrimSpace(options.out)
	switch {
	case flags.NArg() != 0:
		return options, errors.New("unexpected export-anchored-session arguments\n" + exportAnchoredSessionUsage)
	case domain.ValidateContentHash(options.repo) != nil:
		return options, errors.New("export-anchored-session --repo takes a repository identifier, a content hash")
	case options.provider != domain.ProviderClaude && options.provider != domain.ProviderCodex:
		return options, errors.New("export-anchored-session --provider takes claude or codex")
	case !domain.ValidAnchoredSessionKey(options.provider, options.session):
		return options, errors.New("export-anchored-session --session takes a session identifier")
	case !domain.ValidAnchoredSessionKey(options.provider, options.as):
		return options, errors.New("export-anchored-session --as takes a session identifier")
	case options.as == options.session:
		return options, errors.New("export-anchored-session --as must name another session than --session: a copy sent under the same identifier would replace the session the server holds")
	case options.out == "":
		return options, errors.New("export-anchored-session --out requires a folder")
	case options.expectRevision < 0:
		return options, errors.New("export-anchored-session --expect-revision cannot be negative")
	case options.replaced < 0:
		return options, errors.New("export-anchored-session --replaced-revision cannot be negative")
	}
	if bodyHash = strings.TrimSpace(bodyHash); bodyHash != "" {
		if domain.ValidateContentHash(domain.ContentHash(bodyHash)) != nil {
			return options, errors.New("export-anchored-session --expect-body-hash takes a content hash")
		}
		options.expectBodyHash = domain.ContentHash(bodyHash)
	}
	return options, nil
}

// exportAnchoredSessionSettings make every connection of the export
// read-only by default, besides the read-only transaction the reads run in,
// and name it in pg_stat_activity.
var exportAnchoredSessionSettings = [][2]string{
	{"default_transaction_read_only", "on"},
	{"application_name", "cxthub-export-session"},
	{"idle_in_transaction_session_timeout", "300s"},
	{"pool_max_conns", "2"},
	{"pool_min_conns", "0"},
}

// exportAnchoredSessionDSN is the address with those settings, replacing the
// same ones the address gives: a URL's query, or key=value words.
func exportAnchoredSessionDSN(dsn string) (string, error) {
	dsn = strings.TrimSpace(dsn)
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		address, err := url.Parse(dsn)
		if err != nil {
			return "", errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
		}
		query := address.Query()
		for _, setting := range exportAnchoredSessionSettings {
			query.Set(setting[0], setting[1])
		}
		address.RawQuery = query.Encode()
		dsn = address.String()
	} else {
		for _, setting := range exportAnchoredSessionSettings {
			dsn += " " + setting[0] + "=" + setting[1]
		}
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return "", errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	if config.RuntimeParams["default_transaction_read_only"] != "on" {
		return "", errors.New("CXT_POSTGRES_DSN: the read-only setting was not taken")
	}
	return dsn, nil
}

// exportedSessionPart is one document of the conversation as it was written.
type exportedSessionPart struct {
	Doc    domain.ContentHash `json:"doc"`
	Events int                `json:"events"`
	Bytes  int                `json:"bytes"`
	File   string             `json:"file"`
	// WrittenAs says how the file holds the document: "cxt" for the encoding
	// cxt writes its own copies in, "canonical" for the document's canonical
	// bytes, kept when that encoding does not give the same document back.
	WrittenAs string `json:"written_as"`
}

// exportedSessionSummary is a commit summary stored for the session.
type exportedSessionSummary struct {
	Commit    string                     `json:"commit"`
	BodyHash  domain.ContentHash         `json:"body_hash"`
	UpdatedAt time.Time                  `json:"updated_at"`
	Body      domain.AnchoredSummaryBody `json:"body"`
}

// exportedSession is what the command prints.
type exportedSession struct {
	Repo      domain.ContentHash  `json:"repo"`
	Provider  domain.ProviderKind `json:"provider"`
	SessionID string              `json:"session_id"`
	As        string              `json:"as"`
	Folder    string              `json:"folder"`
	// Uploader is the account the session belongs to, and UploaderUsername
	// its username as the database holds it ("" for an account without one,
	// or one it does not hold), the name cxt login prints. The server stores
	// the copy as the session of the account that sends it.
	Uploader         string             `json:"uploader"`
	UploaderUsername string             `json:"uploader_username"`
	Revision         int64              `json:"revision"`
	BodyHash         domain.ContentHash `json:"body_hash"`
	StoredAt         time.Time          `json:"stored_at"`
	// ArchivedAt is when the session was archived. The archive mark is not
	// part of the report, so the copy is sent unarchived, and Archive is the
	// command that archives it again after the resend.
	Archived   bool       `json:"archived"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	// ReplacedBy, ReplacedAt and DeleteAfter are set for a report read with
	// --replaced-revision: the revision that replaced it, when, and when the
	// server deletes what it kept.
	ReplacedBy  int64                    `json:"replaced_by,omitempty"`
	ReplacedAt  *time.Time               `json:"replaced_at,omitempty"`
	DeleteAfter *time.Time               `json:"delete_after,omitempty"`
	Records     int                      `json:"records"`
	Events      int                      `json:"events"`
	Segments    int                      `json:"segments"`
	CommitLinks int                      `json:"commit_links"`
	Commits     []string                 `json:"commits"`
	Sub         bool                     `json:"sub"`
	Parent      string                   `json:"parent,omitempty"`
	Spawn       *domain.AnchoredSpawn    `json:"spawn,omitempty"`
	Parts       []exportedSessionPart    `json:"parts"`
	Summaries   []exportedSessionSummary `json:"summaries"`
	ReadOnly    bool                     `json:"read_only"`
	Next        string                   `json:"next"`
	Archive     string                   `json:"archive,omitempty"`
}

// sessionCopyReport is report.json as cxt keeps it: the session's key and
// the report.
type sessionCopyReport struct {
	Provider  domain.ProviderKind        `json:"provider"`
	SessionID string                     `json:"session_id"`
	Body      domain.AnchoredSessionBody `json:"body"`
}

// sessionCopyLogLine is a line of log.jsonl in the fields cxt reads.
type sessionCopyLogLine struct {
	At     string             `json:"at"`
	Doc    domain.ContentHash `json:"doc,omitempty"`
	Parts  int                `json:"parts,omitempty"`
	Events int                `json:"events,omitempty"`
	Action string             `json:"action"`
}

// sessionCopyFile is one file of the copy, by its path inside the folder.
type sessionCopyFile struct {
	path string
	data []byte
}

func runExportAnchoredSession(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	options, err := parseExportAnchoredSessionOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, exportAnchoredSessionUsage)
		return err
	}
	if err != nil {
		return err
	}
	folder, err := sessionCopyFolder(options.out, options.provider, options.as)
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if raw == "" {
		return errors.New("CXT_POSTGRES_DSN is required for export-anchored-session; PostgreSQL only")
	}
	dsn, err := exportAnchoredSessionDSN(raw)
	if err != nil {
		return err
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("export-anchored-session PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	var session domain.AnchoredSession
	var kept *domain.AnchoredReplacedReport
	documents := map[domain.ContentHash][]byte{}
	var summaries []domain.AnchoredSummary
	username := ""
	readOnly := false
	err = storage.WithinReadSnapshot(ctx, func(ctx context.Context) error {
		var err error
		if readOnly, err = storage.TransactionReadOnly(ctx); err != nil {
			return err
		}
		if !readOnly {
			return errors.New("the transaction is not read-only")
		}
		if options.replaced > 0 {
			// A report the server kept after a replacement that dropped
			// records, by its revision.
			replaced, err := storage.GetReplacedAnchoredReport(ctx, options.repo, options.provider, options.session, options.replaced)
			if errors.Is(err, domain.ErrNotFound) {
				return fmt.Errorf("the server keeps no revision %d of %s %s; list what it keeps with: SELECT revision, replaced_by, replaced_at, delete_after FROM anchored_session_replaced_reports WHERE repo_id='%s' AND provider='%s' AND session_id='%s'",
					options.replaced, options.provider, options.session, options.repo, options.provider, options.session)
			}
			if err != nil {
				return fmt.Errorf("the kept revision %d of %s %s: %w", options.replaced, options.provider, options.session, err)
			}
			session, kept = replaced.Session, &replaced
		} else if session, err = storage.GetAnchoredSession(ctx, options.repo, options.provider, options.session); err != nil {
			return fmt.Errorf("the report of %s %s: %w", options.provider, options.session, err)
		}
		// The report meant is checked before its conversation is read.
		if hash, err := session.Body.Canonical().Hash(); err != nil || hash != session.BodyHash {
			return fmt.Errorf("the stored report of %s %s is not the one its body hash %s names; nothing was written", options.provider, options.session, session.BodyHash)
		}
		if options.expectRevision > 0 && session.Revision != options.expectRevision {
			return fmt.Errorf("the stored report of %s %s is revision %d, not %d; nothing was written", options.provider, options.session, session.Revision, options.expectRevision)
		}
		if options.expectBodyHash != "" && session.BodyHash != options.expectBodyHash {
			return fmt.Errorf("the stored report of %s %s has body hash %s, not %s; nothing was written", options.provider, options.session, session.BodyHash, options.expectBodyHash)
		}
		// The new identifier must be free: the server replaces the report of
		// a session it holds with a copy sent under its identifier, by the
		// same uploader, and deletes the conversation that report named.
		if err := exportIdentifierFree(ctx, storage, options); err != nil {
			return err
		}
		switch name, err := storage.StoredUsername(ctx, session.Uploader); {
		case err == nil:
			username = name
		case !errors.Is(err, domain.ErrNotFound):
			return fmt.Errorf("the uploader of %s %s: %w", options.provider, options.session, err)
		}
		var missing []string
		for _, doc := range session.Body.Content.Docs() {
			if _, read := documents[doc]; read {
				continue
			}
			body, err := storage.StoredDocumentBytes(ctx, options.repo, doc)
			var lacking *store.MissingStoredDocument
			switch {
			case errors.As(err, &lacking):
				missing = append(missing, lacking.Error())
				continue
			case errors.Is(err, domain.ErrIntegrity):
				missing = append(missing, err.Error())
				continue
			case err != nil:
				return err
			}
			documents[doc] = body
		}
		if len(missing) > 0 {
			return fmt.Errorf("the conversation of %s %s cannot be read whole; nothing was written:\n  %s", options.provider, options.session, strings.Join(missing, "\n  "))
		}
		var commits []string
		seen := map[string]struct{}{}
		for _, link := range session.Body.CommitLinks(options.provider, options.session) {
			if _, listed := seen[link.CommitSHA]; !listed {
				seen[link.CommitSHA] = struct{}{}
				commits = append(commits, link.CommitSHA)
			}
		}
		listed, err := storage.ListCommitAnchoredSummaries(ctx, options.repo, commits)
		if err != nil {
			return err
		}
		for _, summary := range listed {
			if summary.Provider == options.provider && summary.SessionID == options.session {
				summaries = append(summaries, summary)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("export-anchored-session: %w", err)
	}
	body := session.Body.Canonical()
	files, parts, err := sessionCopyFiles(options, session, body, documents, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("export-anchored-session: %w; nothing was written", err)
	}
	if err := writeSessionCopy(folder, files); err != nil {
		return fmt.Errorf("export-anchored-session: %w", err)
	}
	result := exportedSession{Repo: options.repo, Provider: options.provider, SessionID: options.session, As: options.as, Folder: folder,
		Uploader: session.Uploader, UploaderUsername: username, Revision: session.Revision, BodyHash: session.BodyHash, StoredAt: session.UpdatedAt,
		Archived: session.Archived(), ArchivedAt: session.ArchivedAt,
		Records: body.Records, Segments: len(body.Segments), CommitLinks: len(body.CommitLinks(options.provider, options.session)),
		Sub: body.Sub, Parent: body.Parent, Spawn: body.Spawn, Parts: parts, Summaries: []exportedSessionSummary{}, ReadOnly: readOnly,
		Next: fmt.Sprintf("cxt segments resend %s %s", options.provider, options.as)}
	if result.Archived {
		result.Archive = fmt.Sprintf("cxt segments archive %s %s", options.provider, options.as)
	}
	if kept != nil {
		result.ReplacedBy, result.ReplacedAt, result.DeleteAfter = kept.ReplacedBy, &kept.ReplacedAt, &kept.DeleteAfter
	}
	if body.Content != nil {
		result.Events = body.Content.Events
	}
	result.Commits = []string{}
	for _, link := range body.CommitLinks(options.provider, options.session) {
		result.Commits = append(result.Commits, link.CommitSHA)
	}
	for _, summary := range summaries {
		result.Summaries = append(result.Summaries, exportedSessionSummary{Commit: summary.Commit, BodyHash: summary.BodyHash, UpdatedAt: summary.UpdatedAt, Body: summary.Body})
	}
	if options.json {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	return writeExportedSession(stdout, result)
}

// exportIdentifierFree refuses an identifier for the copy that the database
// holds a session under, of any uploader, or remembers as removed: a copy
// sent under a stored session's identifier would replace that session, and
// one sent under a removed identifier is not taken. The database is a copy
// from a point in time; cxt segments doctor finds a session the server took
// under the identifier since.
func exportIdentifierFree(ctx context.Context, storage *store.PostgresStore, options exportAnchoredSessionOptions) error {
	stored, err := storage.GetAnchoredSession(ctx, options.repo, options.provider, options.as)
	switch {
	case err == nil:
		return fmt.Errorf("the database holds a session %s %s (revision %d, uploaded by %s): a copy sent under that identifier would replace it, and the server would delete the conversation it names; give --as an identifier no session has; nothing was written",
			options.provider, options.as, stored.Revision, stored.Uploader)
	case !errors.Is(err, domain.ErrNotFound):
		return fmt.Errorf("the database holds a session %s %s that cannot be read (%w); give --as an identifier no session has; nothing was written", options.provider, options.as, err)
	}
	switch _, err := storage.GetAnchoredSessionRemoval(ctx, options.repo, options.provider, options.as); {
	case err == nil:
		return fmt.Errorf("the session %s %s was removed from the server, which takes no report under that identifier until it is allowed again; give --as another identifier; nothing was written", options.provider, options.as)
	case !errors.Is(err, domain.ErrNotFound):
		return fmt.Errorf("the removal of %s %s: %w", options.provider, options.as, err)
	}
	return nil
}

// sessionCopyFolder is where the copy of the session goes. It must not exist,
// and no folder on the way to it inside DIR may be a link.
func sessionCopyFolder(out string, provider domain.ProviderKind, id string) (string, error) {
	base, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	path := base
	for _, part := range []string{".cxt", "sessions", string(provider)} {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("export-anchored-session: %s is not a folder", path)
		}
	}
	folder := filepath.Join(base, ".cxt", "sessions", string(provider), id)
	if _, err := os.Lstat(folder); err == nil {
		return "", fmt.Errorf("export-anchored-session: %s exists; nothing is written into a folder that exists", folder)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return folder, nil
}

// sessionCopyFiles builds the copy: report.json as cxt keeps it, a file of
// each document the report names, and the log's one line. Each file is read
// back the way cxt reads it before anything is written.
func sessionCopyFiles(options exportAnchoredSessionOptions, session domain.AnchoredSession, body domain.AnchoredSessionBody,
	documents map[domain.ContentHash][]byte, now time.Time) ([]sessionCopyFile, []exportedSessionPart, error) {
	report, err := json.MarshalIndent(sessionCopyReport{Provider: options.provider, SessionID: options.as, Body: body}, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	report = append(report, '\n')
	var back sessionCopyReport
	if err := json.Unmarshal(report, &back); err != nil {
		return nil, nil, err
	}
	if hash, err := back.Body.Hash(); err != nil || hash != session.BodyHash {
		return nil, nil, errors.New("report.json does not read back as the stored report")
	}
	files := []sessionCopyFile{{path: "report.json", data: report}}
	var parts []exportedSessionPart
	written := map[domain.ContentHash]struct{}{}
	if body.Content != nil {
		for _, part := range body.Content.Parts {
			canonical := documents[part.Doc]
			if canonical == nil {
				return nil, nil, fmt.Errorf("document %s was not read", part.Doc)
			}
			file := filepath.Join("conversation", strings.TrimPrefix(string(part.Doc), "sha256:")+".json.gz")
			data, as, events, err := sessionCopyDocument(part.Doc, canonical)
			if err != nil {
				return nil, nil, err
			}
			if events != part.Events {
				return nil, nil, fmt.Errorf("document %s holds %d events, and the report says %d", part.Doc, events, part.Events)
			}
			parts = append(parts, exportedSessionPart{Doc: part.Doc, Events: part.Events, Bytes: len(canonical), File: file, WrittenAs: as})
			if _, done := written[part.Doc]; done {
				continue
			}
			written[part.Doc] = struct{}{}
			files = append(files, sessionCopyFile{path: file, data: data})
		}
	}
	line := sessionCopyLogLine{At: now.Format(time.RFC3339Nano),
		Action: fmt.Sprintf("exported by cxt-admin from revision %d of %s %s in a copy of the server's database; cxt segments resend %s %s sends it",
			session.Revision, options.provider, options.session, options.provider, options.as)}
	if body.Content != nil && len(body.Content.Parts) > 0 {
		line.Doc, line.Parts, line.Events = body.Content.Parts[len(body.Content.Parts)-1].Doc, len(body.Content.Parts), body.Content.Events
	}
	logged, err := json.Marshal(line)
	if err != nil {
		return nil, nil, err
	}
	files = append(files, sessionCopyFile{path: "log.jsonl", data: append(logged, '\n')})
	return files, parts, nil
}

// sessionCopyDocument is the file of one document: the document in the
// encoding cxt writes its copies in, compressed with gzip, when that reads
// back as the very bytes its hash names; otherwise those bytes themselves,
// which cxt reads the same way.
func sessionCopyDocument(doc domain.ContentHash, canonical []byte) ([]byte, string, int, error) {
	pack := func(plain []byte) ([]byte, error) {
		var packed bytes.Buffer
		writer := gzip.NewWriter(&packed)
		if _, err := writer.Write(plain); err != nil {
			return nil, err
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		return packed.Bytes(), nil
	}
	readsBack := func(packed []byte) bool {
		reader, err := gzip.NewReader(bytes.NewReader(packed))
		if err != nil {
			return false
		}
		plain, err := io.ReadAll(reader)
		if err != nil {
			return false
		}
		var document domain.CIRDocument
		if json.Unmarshal(plain, &document) != nil {
			return false
		}
		again, err := domain.CanonicalBytes(document)
		return err == nil && bytes.Equal(again, canonical) && domain.HashContent(again) == doc
	}
	var document domain.CIRDocument
	if err := json.Unmarshal(canonical, &document); err != nil {
		return nil, "", 0, fmt.Errorf("document %s does not decode: %w", doc, err)
	}
	var encoded bytes.Buffer
	if err := json.NewEncoder(&encoded).Encode(document); err == nil {
		if packed, err := pack(encoded.Bytes()); err == nil && readsBack(packed) {
			return packed, "cxt", len(document.Events), nil
		}
	}
	packed, err := pack(append(append([]byte(nil), canonical...), '\n'))
	if err != nil {
		return nil, "", 0, err
	}
	if !readsBack(packed) {
		return nil, "", 0, fmt.Errorf("document %s does not read back as itself", doc)
	}
	return packed, "canonical", len(document.Events), nil
}

// writeSessionCopy makes the folder, which must not exist, and writes the
// files into it, readable by their owner alone as cxt keeps them. A copy
// that cannot be written whole is removed again.
func writeSessionCopy(folder string, files []sessionCopyFile) (err error) {
	if err := os.MkdirAll(filepath.Dir(folder), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s exists; nothing is written into a folder that exists", folder)
		}
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(folder)
		}
	}()
	for _, file := range files {
		path := filepath.Join(folder, file.path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		handle, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = handle.Write(file.data)
		if syncErr := handle.Sync(); err == nil {
			err = syncErr
		}
		if closeErr := handle.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// writeExportedSession prints what was written for a reader.
func writeExportedSession(w io.Writer, result exportedSession) error {
	var out strings.Builder
	signedIn := "the account of user ID " + result.Uploader
	uploader := "user ID " + result.Uploader + ", an account without a username in the database"
	if result.UploaderUsername != "" {
		signedIn, uploader = result.UploaderUsername, result.UploaderUsername+" (user ID "+result.Uploader+")"
	}
	fmt.Fprintf(&out, "wrote %s\n", result.Folder)
	fmt.Fprintf(&out, "  %s %s, revision %d of %s, stored %s, uploaded by %s\n", result.Provider, result.SessionID, result.Revision, result.BodyHash,
		result.StoredAt.UTC().Format(time.RFC3339), uploader)
	if result.Archived {
		at := "archived"
		if result.ArchivedAt != nil {
			at = "archived on " + result.ArchivedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(&out, "  %s; the archive mark is not part of the report, so the copy is sent unarchived: archive it again after the resend\n", at)
	}
	if result.ReplacedAt != nil && result.DeleteAfter != nil {
		fmt.Fprintf(&out, "  kept after revision %d replaced it on %s; the server deletes it after %s\n", result.ReplacedBy,
			result.ReplacedAt.UTC().Format(time.RFC3339), result.DeleteAfter.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&out, "  %d records, %d events in %d documents, %d segments, %d commit links\n", result.Records, result.Events, len(result.Parts), result.Segments, result.CommitLinks)
	if result.Parent != "" {
		fmt.Fprintf(&out, "  spawned in %s\n", result.Parent)
	}
	for _, part := range result.Parts {
		fmt.Fprintf(&out, "  %s %d events, %d bytes, written as %s\n", part.Doc, part.Events, part.Bytes, part.WrittenAs)
	}
	if len(result.Summaries) == 0 {
		out.WriteString("  no commit summary is stored for it\n")
	} else {
		fmt.Fprintf(&out, "  %d commit summaries are stored for it; cxt writes its own again when it sends the copy (--json prints these):\n", len(result.Summaries))
		for _, summary := range result.Summaries {
			fmt.Fprintf(&out, "    %s %s\n", summary.Commit, summary.BodyHash)
		}
	}
	fmt.Fprintf(&out, "next, in the repository whose .cxt folder holds the copy, with cxt signed in as %s: %s\n", signedIn, result.Next)
	if result.Archive != "" {
		fmt.Fprintf(&out, "then, since the session was archived: %s\n", result.Archive)
	}
	_, err := io.WriteString(w, out.String())
	return err
}
