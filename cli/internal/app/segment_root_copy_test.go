package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// rootConversionServer plays the server around the conversion of the
// documents an earlier cxt sent in the manifest-root format. It stores a
// report as the server does: one of the same hash is unchanged at its
// revision, any other is stored at the next revision, with no precondition.
// It holds documents by the hash they are named by, and refuses a report that
// names one it does not hold. convert re-points the reports from each root
// document to the whole document of the same events, in a write of its own
// per document, which raises the report's revision by one, as
// cxt-admin convert-root-docs does; from then on it takes no root report.
type rootConversionServer struct {
	takesRoot bool
	docs      map[domain.ContentHash]domain.CIRDocument
	bodies    map[string]domain.AnchoredSessionBody
	revisions map[string]int64
	hashes    map[string]domain.ContentHash
	puts      int
}

func newRootConversionServer() *rootConversionServer {
	return &rootConversionServer{takesRoot: true, docs: map[domain.ContentHash]domain.CIRDocument{}, bodies: map[string]domain.AnchoredSessionBody{},
		revisions: map[string]int64{}, hashes: map[string]domain.ContentHash{}}
}

func rootConversionBodyHash(t *testing.T, body domain.AnchoredSessionBody) domain.ContentHash {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return domain.HashContent(raw)
}

func (s *rootConversionServer) PutAnchoredSession(_ context.Context, _ string, upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
	s.puts++
	key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
	raw, err := json.Marshal(upload.Body)
	if err != nil {
		return domain.AnchoredSessionReceipt{}, err
	}
	hash := domain.HashContent(raw)
	if held, ok := s.hashes[key]; ok && held == hash {
		return domain.AnchoredSessionReceipt{Revision: s.revisions[key], BodyHash: hash}, nil
	}
	if content := upload.Body.Content; content != nil {
		for _, part := range content.Parts {
			if part.Identity == domain.DocumentIdentityRootV1 && !s.takesRoot {
				return domain.AnchoredSessionReceipt{}, segmentUploadCoded{409, "unsupported_document_identity"}
			}
			if _, held := s.docs[part.Doc]; !held {
				return domain.AnchoredSessionReceipt{}, segmentUploadCoded{422, "content_not_held"}
			}
		}
	}
	s.revisions[key]++
	s.bodies[key], s.hashes[key] = upload.Body, hash
	return domain.AnchoredSessionReceipt{Revision: s.revisions[key], BodyHash: hash, Changed: true}, nil
}

func (s *rootConversionServer) convert(t *testing.T) {
	t.Helper()
	for key, body := range s.bodies {
		if body.Content == nil {
			continue
		}
		content := *body.Content
		content.Parts = append([]domain.AnchoredContentPart(nil), body.Content.Parts...)
		converted := map[domain.ContentHash]domain.ContentHash{}
		for index, part := range content.Parts {
			if part.Identity != domain.DocumentIdentityRootV1 {
				continue
			}
			legacy, done := converted[part.Doc]
			if !done {
				doc, held := s.docs[part.Doc]
				if !held {
					t.Fatalf("%s names a root document the server does not hold", key)
				}
				canonical, err := domain.CanonicalBytes(doc)
				if err != nil {
					t.Fatal(err)
				}
				legacy = domain.HashContent(canonical)
				s.docs[legacy], converted[part.Doc] = doc, legacy
				s.revisions[key]++ // a write of its own for each root document
			}
			content.Parts[index] = domain.AnchoredContentPart{Doc: legacy, Events: part.Events}
		}
		for root := range converted {
			delete(s.docs, root)
		}
		body.Content = &content
		s.bodies[key], s.hashes[key] = body, rootConversionBodyHash(t, body)
	}
	s.takesRoot = false
}

func (s *rootConversionServer) ListAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionListed, error) {
	var out []domain.AnchoredSessionListed
	for key, body := range s.bodies {
		provider, id, _ := strings.Cut(key, "/")
		out = append(out, domain.AnchoredSessionListed{Provider: domain.ProviderKind(provider), SessionID: id, Revision: s.revisions[key], BodyHash: s.hashes[key],
			Records: body.Records, Segments: len(body.Segments)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out, nil
}

func (s *rootConversionServer) ListRemovedAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionRemoval, error) {
	return nil, nil
}

func (s *rootConversionServer) RemoveAnchoredSession(context.Context, string, domain.ProviderKind, string) ([]domain.AnchoredSessionRemoval, error) {
	return nil, nil
}

func (s *rootConversionServer) AllowAnchoredSession(context.Context, string, domain.ProviderKind, string) error {
	return nil
}

func (s *rootConversionServer) ListAnchoredCommitSummaries(context.Context, string, string) ([]domain.AnchoredSummary, error) {
	return nil, nil
}

func (s *rootConversionServer) ReadRemoteGitSyncedAt(context.Context, string) (string, error) {
	return "", nil
}

func (s *rootConversionServer) ReadGitHubConnection(context.Context, string) (domain.GitHubRepositoryConnection, error) {
	return domain.GitHubRepositoryConnection{}, nil
}

func (s *rootConversionServer) RequestRemoteGitRefresh(context.Context, string) error { return nil }

func (s *rootConversionServer) SetAnchoredSessionArchived(context.Context, string, domain.ProviderKind, string, bool) error {
	return nil
}

// rootConversionContent uploads a conversation document as a clone with the
// root preference did before (root: a manifest-root document), or as cxt
// does now (the whole document).
type rootConversionContent struct {
	server *rootConversionServer
	root   bool
}

func (c *rootConversionContent) PutSessionContent(_ context.Context, _ string, doc domain.CIRDocument) (domain.DocumentRef, error) {
	if c.root {
		manifest, _, err := domain.ConversationManifestForCIR(doc)
		if err != nil {
			return domain.DocumentRef{}, err
		}
		hash, err := domain.ConversationManifestHash(manifest)
		if err != nil {
			return domain.DocumentRef{}, err
		}
		c.server.docs[hash] = doc
		return domain.DocumentRef{Hash: hash, Identity: domain.DocumentIdentityRootV1}, nil
	}
	canonical, err := domain.CanonicalBytes(doc)
	if err != nil {
		return domain.DocumentRef{}, err
	}
	hash := domain.HashContent(canonical)
	c.server.docs[hash] = doc
	return domain.DocumentRef{Hash: hash}, nil
}

func rootCopyFindings(diagnosis domain.SegmentDiagnosis, code string) []domain.SegmentFinding {
	var out []domain.SegmentFinding
	for _, finding := range diagnosis.Findings {
		if finding.Code == code {
			out = append(out, finding)
		}
	}
	return out
}

// A clone that pushed its sessions as manifest-root documents keeps copies
// that name them. Once the server converted them, the diagnosis says so in
// one finding that is not a problem, with one command; a session uploaded
// again since is not taken for converted. cxt segments resend sends such a
// copy in the format the server reads when it is exactly the root document
// its report names, and keeps the copy and the log as an upload does; a copy
// that is another document is refused before the report is sent.
func TestRootCopiesAfterTheServerConvertedThem(t *testing.T) {
	ctx := context.Background()
	f := newCollectorFixture(t)
	f.source.sealedAt = 2 // with-commit: three records in two documents; without-commit: one record in one
	server := newRootConversionServer()
	dir := t.TempDir()
	files := storage.NewSessionUploadFiles(func(context.Context, string) (string, bool) { return dir, true })
	repo := func(context.Context, string) (domain.Repo, error) { return f.repo, nil }
	clock := func() time.Time { return f.now }
	uploader := func(root bool) *SegmentUploadService {
		return NewSegmentUploadService(NewSegmentReportService(f.git, f.claude), server, repo, "laptop").
			WithSessionContent(&rootConversionContent{server: server, root: root}, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: f.source}).
			WithRemovals(server).WithUploadRecords(files, clock)
	}
	earlier, now := uploader(true), uploader(false)
	care := NewSegmentCareService(files).WithServer(server, repo, now, clock).
		WithLocalFacts(NewSegmentReportService(f.git, f.claude), func(context.Context, string) SegmentLocalFacts {
			return SegmentLocalFacts{SetUp: true, AutoOn: true, Connected: true}
		}, nil)
	diagnose := func() domain.SegmentDiagnosis {
		t.Helper()
		diagnosis, err := care.Diagnose(ctx, "/work/app")
		if err != nil {
			t.Fatal(err)
		}
		return diagnosis
	}
	key := func(id string) domain.SessionUploadKey {
		return domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: id}
	}
	read := func(id string) domain.SessionUploadRecord {
		t.Helper()
		record, err := files.ReadSessionUpload(ctx, "/work/app", key(id), true)
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	folder := func(id string) string { return filepath.Join(dir, ".cxt", "sessions", "claude", id, "conversation") }
	documentFile := func(id string, doc domain.ContentHash) string {
		return filepath.Join(folder(id), strings.TrimPrefix(string(doc), "sha256:")+".json.gz")
	}

	if result, err := earlier.PushSegments(ctx, "/work/app"); err != nil || result.Stored != 2 {
		t.Fatalf("the push of a clone with the root preference: %+v %v", result, err)
	}
	if parts := read("with-commit").Report.Content.Parts; len(parts) != 2 || parts[0].Identity != domain.DocumentIdentityRootV1 || parts[1].Identity != domain.DocumentIdentityRootV1 {
		t.Fatalf("the copy of with-commit names %+v", parts)
	}
	if diagnosis := diagnose(); len(rootCopyFindings(diagnosis, "server-differs"))+len(rootCopyFindings(diagnosis, "converted-on-server")) != 0 {
		t.Fatalf("before the conversion: %+v", diagnosis.Findings)
	}

	server.convert(t)
	if server.revisions["claude/with-commit"] != 3 || server.revisions["claude/without-commit"] != 2 {
		t.Fatalf("revisions after the conversion: %v", server.revisions)
	}
	diagnosis := diagnose()
	converted := rootCopyFindings(diagnosis, "converted-on-server")
	if len(converted) != 1 || converted[0].Problem || converted[0].Fix != "cxt segments push" || len(converted[0].Sessions) != 2 ||
		!strings.Contains(converted[0].What, "2 sessions") || len(rootCopyFindings(diagnosis, "server-differs")) != 0 {
		t.Fatalf("after the conversion: %+v", diagnosis.Findings)
	}

	// Uploaded once more after the conversion, from another computer say:
	// that session is no longer explained by the conversion alone.
	held, revision := server.hashes["claude/with-commit"], server.revisions["claude/with-commit"]
	server.hashes["claude/with-commit"], server.revisions["claude/with-commit"] = domain.HashContent([]byte("another report")), revision+1
	diagnosis = diagnose()
	differs, converted := rootCopyFindings(diagnosis, "server-differs"), rootCopyFindings(diagnosis, "converted-on-server")
	if len(differs) != 1 || differs[0].Session == nil || differs[0].Session.SessionID != "with-commit" || differs[0].Fix != "cxt segments push claude with-commit" ||
		len(converted) != 1 || len(converted[0].Sessions) != 1 || converted[0].Sessions[0].SessionID != "without-commit" {
		t.Fatalf("after another upload: %+v", diagnosis.Findings)
	}
	server.hashes["claude/with-commit"], server.revisions["claude/with-commit"] = held, revision

	// A copy of a document that is not the root document its report names
	// is refused before the report is sent, and the copy stays as it was.
	record := read("with-commit")
	rootDoc := record.Report.Content.Parts[1].Doc
	original, err := os.ReadFile(documentFile("with-commit", rootDoc))
	if err != nil {
		t.Fatal(err)
	}
	other := record.Parts[1].Document
	other.Events = append([]domain.Event(nil), other.Events...)
	other.Events[0].Blocks = []domain.ContentBlock{{Type: "text", Text: "another text"}}
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if err := json.NewEncoder(writer).Encode(other); err != nil || writer.Close() != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(documentFile("with-commit", rootDoc), packed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	puts := server.puts
	if _, err := now.ResendSession(ctx, "/work/app", key("with-commit")); err == nil || !strings.Contains(err.Error(), "is not the document its report names") || server.puts != puts {
		t.Fatalf("a copy of another document: %v, reports sent %d", err, server.puts-puts)
	}
	if parts := read("with-commit").Report.Content.Parts; parts[1].Doc != rootDoc || parts[1].Identity != domain.DocumentIdentityRootV1 {
		t.Fatalf("the refused copy changed: %+v", parts)
	}
	if err := os.WriteFile(documentFile("with-commit", rootDoc), original, 0o600); err != nil {
		t.Fatal(err)
	}

	// The copy that is the root document is sent in the format the server
	// reads: the server holds the same report, and the copy and the log are
	// what an upload keeps.
	for _, id := range []string{"with-commit", "without-commit"} {
		serverKey := "claude/" + id
		revision := server.revisions[serverKey]
		before := read(id)
		result, err := now.ResendSession(ctx, "/work/app", key(id))
		if err != nil || result.Unchanged != 1 || len(result.Sessions) != 1 || result.Sessions[0].Revision != revision || result.Sessions[0].Content != domain.SegmentContentStored ||
			result.LocalRecords == nil || result.LocalRecords.Kept != 1 || result.LocalRecords.NotKept != "" || server.revisions[serverKey] != revision {
			t.Fatalf("%s: the resend of a root copy: %+v %v", id, result, err)
		}
		after := read(id)
		if rootConversionBodyHash(t, *after.Report) != server.hashes[serverKey] || len(after.Parts) != len(before.Parts) {
			t.Fatalf("%s: the copy is not the report the server holds: %+v", id, after.Report.Content)
		}
		var names []string
		for index, part := range after.Report.Content.Parts {
			canonical, err := domain.CanonicalBytes(after.Parts[index].Document)
			if err != nil {
				t.Fatal(err)
			}
			if part.Identity != domain.DocumentIdentityLegacy || part.Doc != domain.HashContent(canonical) || part.Events != before.Report.Content.Parts[index].Events {
				t.Fatalf("%s: part %d of the copy: %+v", id, index, part)
			}
			names = append(names, filepath.Base(documentFile(id, part.Doc)))
		}
		entries, err := os.ReadDir(folder(id))
		if err != nil {
			t.Fatal(err)
		}
		var kept []string
		for _, entry := range entries {
			kept = append(kept, entry.Name())
		}
		sort.Strings(names)
		if strings.Join(kept, " ") != strings.Join(names, " ") {
			t.Fatalf("%s: the conversation folder holds %v, the report names %v", id, kept, names)
		}
		last := after.Log[len(after.Log)-1]
		if last.Action != "sent again from the copy" || last.Report != domain.SegmentPushUnchanged || last.Revision != revision || last.ServerHash != server.hashes[serverKey] ||
			last.Doc != after.Report.Content.Last() || last.ReportHash != domain.Fingerprint(*after.Report) {
			t.Fatalf("%s: the log's last line: %+v", id, last)
		}
		// Sent again, the copy now names whole documents as it is.
		if result, err := now.ResendSession(ctx, "/work/app", key(id)); err != nil || result.Unchanged != 1 || result.LocalRecords != nil {
			t.Fatalf("%s: the resend of the copy brought in line: %+v %v", id, result, err)
		}
	}
	if diagnosis := diagnose(); len(rootCopyFindings(diagnosis, "server-differs"))+len(rootCopyFindings(diagnosis, "converted-on-server")) != 0 {
		t.Fatalf("after the resends: %+v", diagnosis.Findings)
	}
}

// rootCopyResend is a clone that pushed its sessions as manifest-root
// documents, on a server that converted them since; resend is the cxt of now.
type rootCopyResend struct {
	server *rootConversionServer
	files  *storage.SessionUploadFiles
	dir    string
	now    *SegmentUploadService
}

func newRootCopyResend(t *testing.T) *rootCopyResend {
	t.Helper()
	f := newCollectorFixture(t)
	f.source.sealedAt = 2
	r := &rootCopyResend{server: newRootConversionServer(), dir: t.TempDir()}
	r.files = storage.NewSessionUploadFiles(func(context.Context, string) (string, bool) { return r.dir, true })
	repo := func(context.Context, string) (domain.Repo, error) { return f.repo, nil }
	clock := func() time.Time { return f.now }
	uploader := func(root bool) *SegmentUploadService {
		return NewSegmentUploadService(NewSegmentReportService(f.git, f.claude), r.server, repo, "laptop").
			WithSessionContent(&rootConversionContent{server: r.server, root: root}, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: f.source}).
			WithRemovals(r.server).WithUploadRecords(r.files, clock)
	}
	if _, err := uploader(true).PushSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	r.server.convert(t)
	r.now = uploader(false)
	return r
}

func (r *rootCopyResend) read(t *testing.T, id string) domain.SessionUploadRecord {
	t.Helper()
	record, err := r.files.ReadSessionUpload(context.Background(), "/work/app", domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: id}, true)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func (r *rootCopyResend) documentFile(id string, doc domain.ContentHash) string {
	return filepath.Join(r.dir, ".cxt", "sessions", "claude", id, "conversation", strings.TrimPrefix(string(doc), "sha256:")+".json.gz")
}

// A resend of a root copy whose new copy cannot be written, here because a
// document file cannot be written as on a full disk, after the server took
// the report: the copy stays the one it was, whole, the report and the root
// document it names, so it is sent again the same way. The log says what the
// server holds and why the copy was not written, and the resend once the file
// can be written writes it.
func TestResendOfARootCopyThatCannotBeWrittenKeepsTheCopyItHad(t *testing.T) {
	ctx := context.Background()
	r := newRootCopyResend(t)
	id, serverKey := "without-commit", "claude/without-commit"
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: id}
	before := r.read(t, id)
	root := before.Report.Content.Parts[0].Doc
	canonical, err := domain.CanonicalBytes(before.Parts[0].Document)
	if err != nil {
		t.Fatal(err)
	}
	legacy := domain.HashContent(canonical)
	blocked := r.documentFile(id, legacy)
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	revision := r.server.revisions[serverKey]
	result, err := r.now.ResendSession(ctx, "/work/app", key)
	if err != nil || result.Unchanged != 1 || result.LocalRecords == nil || result.LocalRecords.Kept != 0 || result.LocalRecords.NotKept == "" || r.server.revisions[serverKey] != revision {
		t.Fatalf("the resend whose copy cannot be written: %+v %v", result, err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	after := r.read(t, id)
	if !after.ConversationKept || domain.Fingerprint(*after.Report) != domain.Fingerprint(*before.Report) || after.Report.Content.Parts[0].Doc != root ||
		after.Report.Content.Parts[0].Identity != domain.DocumentIdentityRootV1 {
		t.Fatalf("the copy changed: kept %v %+v", after.ConversationKept, after.Report.Content)
	}
	if _, err := os.Stat(r.documentFile(id, root)); err != nil {
		t.Fatalf("the root document of the copy: %v", err)
	}
	if len(after.Log) != len(before.Log)+1 {
		t.Fatalf("log lines %d -> %d", len(before.Log), len(after.Log))
	}
	last := after.Log[len(after.Log)-1]
	if last.Action != "sent again from the copy" || last.Report != domain.SegmentPushUnchanged || last.Revision != revision || last.ServerHash != r.server.hashes[serverKey] ||
		last.CopyReason != result.LocalRecords.NotKept || last.ReportHash == domain.Fingerprint(*after.Report) {
		t.Fatalf("the log's last line: %+v", last)
	}

	// Once the file can be written, the copy is sent again and written.
	result, err = r.now.ResendSession(ctx, "/work/app", key)
	if err != nil || result.Unchanged != 1 || result.LocalRecords == nil || result.LocalRecords.Kept != 1 || result.LocalRecords.NotKept != "" {
		t.Fatalf("the resend once the copy can be written: %+v %v", result, err)
	}
	healed := r.read(t, id)
	if !healed.ConversationKept || healed.Report.Content.Parts[0].Doc != legacy || healed.Report.Content.Parts[0].Identity != domain.DocumentIdentityLegacy ||
		rootConversionBodyHash(t, *healed.Report) != r.server.hashes[serverKey] {
		t.Fatalf("the copy once it could be written: %+v", healed.Report.Content)
	}
	entries, err := os.ReadDir(filepath.Dir(blocked))
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(blocked) {
		t.Fatalf("the conversation folder: %v %v", entries, err)
	}
	if last := healed.Log[len(healed.Log)-1]; last.CopyReason != "" || last.ReportHash != domain.Fingerprint(*healed.Report) {
		t.Fatalf("the log's last line: %+v", last)
	}
}

// cancellingSummarizer cancels the run while the summaries are written.
type cancellingSummarizer struct{ cancel context.CancelFunc }

func (c cancellingSummarizer) Summarize(ctx context.Context, _ string, _ domain.ProviderKind, _ string, _ domain.CIRDocument, _ []domain.EventSpan) ([]domain.MemoryDigest, error) {
	c.cancel()
	return nil, ctx.Err()
}

// A resend of a root copy cancelled while its summaries are written, after
// the server took the report that names the documents sent, still writes the
// copy and the log as they are on the server, and then says it was
// cancelled.
func TestResendOfARootCopyCancelledAfterTheReportKeepsTheCopy(t *testing.T) {
	r := newRootCopyResend(t)
	id, serverKey := "with-commit", "claude/with-commit"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	summaries := &segmentSummaryRemoteFake{}
	r.now.WithSummaries(summaries, cancellingSummarizer{cancel: cancel})
	before := r.read(t, id)
	result, err := r.now.ResendSession(ctx, "/work/app", domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: id})
	if !errors.Is(err, context.Canceled) || len(result.Sessions) != 1 || result.LocalRecords == nil || result.LocalRecords.Kept != 1 || len(summaries.stored) != 0 {
		t.Fatalf("the cancelled resend: %+v %v", result, err)
	}
	after := r.read(t, id)
	if !after.ConversationKept || rootConversionBodyHash(t, *after.Report) != r.server.hashes[serverKey] || len(after.Parts) != len(before.Parts) {
		t.Fatalf("the copy is not the report the server holds: %+v", after.Report.Content)
	}
	for _, part := range after.Report.Content.Parts {
		if part.Identity != domain.DocumentIdentityLegacy {
			t.Fatalf("the copy names %+v", after.Report.Content.Parts)
		}
	}
	if last := after.Log[len(after.Log)-1]; len(after.Log) != len(before.Log)+1 || last.ServerHash != r.server.hashes[serverKey] || last.Revision != r.server.revisions[serverKey] {
		t.Fatalf("the log: %+v", after.Log)
	}
}
