package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/sessionrecords"
	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// conversionTestServer is a server made for the test that holds documents
// both ways an earlier version sent them: whole, or as a root manifest of
// chunks. Like the real one, it answers each report's own revision and body
// hash: a report of the same hash is unchanged at its revision, any other is
// stored at the next one. And like the real one, convert re-points every
// report from its root documents to the whole documents the same chunks
// make, in a write of its own per document, which raises the report's
// revision by one, and from then on the server takes no root document and no
// report that names one.
type conversionTestServer struct {
	mu        sync.Mutex
	root      bool // the server still takes root documents
	chunks    map[string][]byte
	docs      map[string]domain.DocumentRepresentation
	reports   map[string]domain.AnchoredSessionBody
	revisions map[string]int64
	requests  int // every request of any kind
	uploaded  int // chunk bodies received
	docJobs   int // documents finalized
	refused   []string
	unchanged []string
	stored    []string
	// usage holds each session's token usage, and usageSent the sessions
	// whose usage was sent since the last reset.
	usage     map[string]domain.AnchoredSessionUsage
	usageSent []string
}

func newConversionTestServer(root bool) *conversionTestServer {
	return &conversionTestServer{root: root, chunks: map[string][]byte{}, docs: map[string]domain.DocumentRepresentation{}, reports: map[string]domain.AnchoredSessionBody{},
		revisions: map[string]int64{}, usage: map[string]domain.AnchoredSessionUsage{}}
}

// bodyHash is the hash the server answers and lists for a report.
func (s *conversionTestServer) bodyHash(body domain.AnchoredSessionBody) string {
	return "sha256:" + domain.Fingerprint(body)
}

func (s *conversionTestServer) fail(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error":{"code":%q,"message":%q}}`, code, code)
}

func (s *conversionTestServer) identities() []domain.DocumentIdentity {
	if s.root {
		return []domain.DocumentIdentity{domain.DocumentIdentityLegacy, domain.DocumentIdentityRootV1}
	}
	return []domain.DocumentIdentity{domain.DocumentIdentityLegacy}
}

func (s *conversionTestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/repos/"), "/")
	repo := parts[0]
	switch {
	case r.Method == http.MethodGet && len(parts) == 1:
		// What a root upload checks first.
		view := map[string]any{"id": repo, "doc_identities_supported": s.identities(), "root_publication_enabled": s.root}
		if s.root {
			view["required_doc_identity"] = domain.DocumentIdentityRootV1
		}
		_ = json.NewEncoder(w).Encode(view)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/push/negotiate"):
		var req struct {
			DocHaves   []string `json:"doc_haves"`
			ChunkHaves []string `json:"chunk_haves"`
		}
		_ = json.Unmarshal(raw, &req)
		docWants, chunkWants := []string{}, []string{}
		for _, hash := range req.DocHaves {
			if _, ok := s.docs[hash]; !ok {
				docWants = append(docWants, hash)
			}
		}
		for _, hash := range req.ChunkHaves {
			if _, ok := s.chunks[hash]; !ok {
				chunkWants = append(chunkWants, hash)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"snapshot_wants": []string{}, "doc_wants": docWants, "chunk_wants": chunkWants,
			"doc_identities_supported": s.identities(), "root_publication_enabled": s.root, "async_docs_supported": true, "chunks_supported": true,
			"bounded_chunks_supported": true, "chunk_formats_supported": []string{"cxt-doc-chunks-v1", "cxt-doc-chunks-v2"}, "cir_versions_supported": []string{"1", "2"}})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/push/chunks"):
		var req struct {
			Chunks []struct {
				Hash string `json:"hash"`
				Data []byte `json:"data"`
			} `json:"chunks"`
		}
		_ = json.Unmarshal(raw, &req)
		for _, chunk := range req.Chunks {
			s.chunks[chunk.Hash] = chunk.Data
			s.uploaded++
		}
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/push/doc-jobs"):
		s.docJobs++
		var doc domain.DocumentRepresentation
		if err := json.Unmarshal(raw, &doc); err != nil {
			s.fail(w, http.StatusUnprocessableEntity, "validation")
			return
		}
		status := domain.DocFinalizationStatus{ID: string(domain.HashContent(raw)), DocHash: doc.Hash, State: "completed", UpdatedAt: time.Now().UTC()}
		if doc.Identity == domain.DocumentIdentityRootV1 {
			if !s.root {
				s.fail(w, http.StatusConflict, "unsupported_document_identity")
				return
			}
			id, err := domain.RootDocFinalizationID(domain.ContentHash(repo), doc)
			if err != nil {
				s.fail(w, http.StatusUnprocessableEntity, "validation")
				return
			}
			status.ID, status.DocIdentity = id, doc.Identity
		} else if s.whole(doc) != doc.Hash {
			s.fail(w, http.StatusUnprocessableEntity, "validation")
			return
		}
		s.docs[string(doc.Hash)] = doc
		_ = json.NewEncoder(w).Encode(status)
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/worktrees"):
		_, _ = w.Write([]byte(`[]`))
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/collector"):
		_, _ = w.Write([]byte(`{"heard":true}`))
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/branch-ids"):
		_ = json.NewEncoder(w).Encode(map[string]any{"branches": []any{}})
	case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/anchored-sessions/claude/") && strings.Contains(r.URL.Path, "/summaries/"):
		_, _ = w.Write([]byte(`{"body_hash":"sha256:` + strings.Repeat("0", 64) + `","changed":true}`))
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/usage"):
		// Like the real one, it takes a session's usage only while it holds
		// the report the usage names.
		session := strings.TrimSuffix(r.URL.Path, "/usage")
		session = session[strings.LastIndex(session, "/")+1:]
		var usage domain.AnchoredSessionUsage
		if err := json.Unmarshal(raw, &usage); err != nil {
			s.fail(w, http.StatusUnprocessableEntity, "validation")
			return
		}
		if held, ok := s.reports[session]; !ok || string(usage.BodyHash) != s.bodyHash(held) {
			s.fail(w, http.StatusConflict, "conflict")
			return
		}
		s.usage[session], s.usageSent = usage, append(s.usageSent, session)
		_, _ = fmt.Fprintf(w, `{"stored":%d}`, len(usage.Slots))
	case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/anchored-sessions/claude/"):
		session := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		var body domain.AnchoredSessionBody
		if err := json.Unmarshal(raw, &body); err != nil {
			s.fail(w, http.StatusUnprocessableEntity, "validation")
			return
		}
		if body.Content != nil {
			for _, part := range body.Content.Parts {
				if part.Identity == domain.DocumentIdentityRootV1 && !s.root {
					s.refused = append(s.refused, session)
					s.fail(w, http.StatusConflict, "unsupported_document_identity")
					return
				}
				if _, ok := s.docs[string(part.Doc)]; !ok {
					s.refused = append(s.refused, session)
					s.fail(w, http.StatusUnprocessableEntity, "content_not_held")
					return
				}
			}
		}
		changed := true
		if held, ok := s.reports[session]; ok && domain.Fingerprint(held) == domain.Fingerprint(body) {
			changed = false
			s.unchanged = append(s.unchanged, session)
		} else {
			s.reports[session] = body
			s.revisions[session]++
			s.stored = append(s.stored, session)
		}
		_, _ = fmt.Fprintf(w, `{"revision":%d,"body_hash":%q,"changed":%v}`, s.revisions[session], s.bodyHash(s.reports[session]), changed)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/anchored-sessions"):
		// What cxt segments doctor compares with.
		listed := []map[string]any{}
		for session, body := range s.reports {
			listed = append(listed, map[string]any{"provider": "claude", "session_id": session, "revision": s.revisions[session], "body_hash": s.bodyHash(body),
				"records": body.Records, "segments": len(body.Segments), "commits": []any{}})
		}
		_ = json.NewEncoder(w).Encode(listed)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/remote-git"):
		_, _ = w.Write([]byte(`{}`))
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/anchored-commits/") && strings.HasSuffix(r.URL.Path, "/summaries"):
		_, _ = w.Write([]byte(`[]`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"not found"}}`))
	}
}

// whole is the hash of the whole document a list of chunks makes: its
// envelope and the chunks' events, as one document.
func (s *conversionTestServer) whole(doc domain.DocumentRepresentation) domain.ContentHash {
	envelope, chunks := doc.Envelope, doc.Chunks
	if doc.Identity == domain.DocumentIdentityRootV1 {
		manifest, err := doc.ConversationManifest()
		if err != nil {
			return ""
		}
		envelope, chunks = manifest.Envelope, nil
		for _, chunk := range manifest.Chunks {
			chunks = append(chunks, chunk.Hash)
		}
	}
	var events strings.Builder
	for _, chunk := range chunks {
		events.Write(s.chunks[string(chunk)])
	}
	return domain.HashContent([]byte(`{"envelope":` + string(envelope) + `,"events":[` + events.String() + `]}`))
}

// convert re-points every report from its root documents to the whole
// documents made of the same chunks, drops the root documents, and takes no
// root document or report naming one after that. It returns how many parts
// it re-pointed.
func (s *conversionTestServer) convert(t *testing.T) int {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	converted := 0
	for session, body := range s.reports {
		if body.Content == nil {
			continue
		}
		repointed := map[domain.ContentHash]bool{}
		for index, part := range body.Content.Parts {
			if part.Identity != domain.DocumentIdentityRootV1 {
				continue
			}
			if !repointed[part.Doc] {
				repointed[part.Doc] = true
				s.revisions[session]++ // a write of its own for each root document
			}
			rootDoc, ok := s.docs[string(part.Doc)]
			if !ok {
				t.Fatalf("%s names a root document the server does not hold", session)
			}
			hash := s.whole(rootDoc)
			manifest, _ := rootDoc.ConversationManifest()
			wholeDoc := domain.DocumentRepresentation{Hash: hash, Format: manifest.ChunkFormat, Envelope: manifest.Envelope}
			for _, chunk := range manifest.Chunks {
				wholeDoc.Chunks = append(wholeDoc.Chunks, chunk.Hash)
			}
			s.docs[string(hash)] = wholeDoc
			delete(s.docs, string(part.Doc))
			body.Content.Parts[index] = domain.AnchoredContentPart{Doc: hash, Events: part.Events}
			converted++
		}
		s.reports[session] = body
	}
	s.root = false
	return converted
}

// reset forgets what the server was asked so far.
func (s *conversionTestServer) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests, s.uploaded, s.docJobs = 0, 0, 0
	s.refused, s.unchanged, s.stored, s.usageSent = nil, nil, nil, nil
}

// fingerprints names every report the server holds by its fingerprint.
func (s *conversionTestServer) fingerprints() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for session, body := range s.reports {
		out[session] = domain.Fingerprint(body)
	}
	return out
}

// earlierCollector is the collector as v0.3.0 built it for this clone: the
// same readers and uploader as now, sending each conversation in the identity
// the clone's preference chose, under an epoch that names that identity. The
// upload and the collector's memory have not changed since, so what it
// remembers is what v0.3.0 remembered.
func earlierCollector(t *testing.T, identity domain.DocumentIdentity) *app.SegmentUploadService {
	t.Helper()
	cfg := loadConfig()
	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	service, err := newSegmentUploader(cfg, filepath.Join(dir, "cxthub", "session-records-v1"), true)
	if err != nil {
		t.Fatal(err)
	}
	remote := backendclient.NewResolvedBackendClient(func() (string, string, error) { return configuredTransport(cfg) })
	codexSessions, err := providerfs.CodexSessionsDir()
	if err != nil {
		t.Fatal(err)
	}
	// An earlier cxt sent no token usage.
	service.WithUsage(nil)
	content := backendclient.NewSessionContentUploader(remote, func(context.Context) (domain.DocumentIdentity, error) { return identity, nil })
	service.WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{
		domain.ProviderClaude: sessionrecords.NewClaudeContent(),
		domain.ProviderCodex:  sessionrecords.NewCodexContent(filepath.Dir(codexSessions)),
	})
	return service.WithCollectorState(gitctx.NewCollectorFiles(), time.Now, func(context.Context, string) string {
		policy, _ := capture.ScrubPolicyFingerprint(cfg.RepoRoot)
		return policy + "\n" + string(identity) + "\n" + sessionrecords.ContentVersion
	})
}

// segmentIdentityTestClone is a clone set up for automatic upload, connected
// to the server, whose fork session is long enough to be sent in several
// parts, the first ones sealed.
func segmentIdentityTestClone(t *testing.T, fake *conversionTestServer) (repo, statePath string) {
	t.Helper()
	base, repo, _ := segmentsTestFixture(t)
	if _, err := gitctx.NewSetupMarker().MarkSetUp(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	forkFile := filepath.Join(base, "home", ".claude", "projects", "-synthetic", "fork.jsonl")
	file, err := os.OpenFile(forkFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 6; index++ {
		text := strings.Repeat("lorem ipsum dolor sit amet ", (1<<20)/27+1)
		if _, err := fmt.Fprintf(file, `{"type":"user","uuid":"g%d","sessionId":"fork","timestamp":"2031-01-02T03:01:%02d.000Z","cwd":%q,"gitBranch":"main","promptId":"q%d","message":{"content":%q}}`+"\n", index, index, repo, index, text); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	if err := configFixtureSave(repo, map[string]string{"origin": server.URL + "/acme/app"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CXT_REMOTE", server.URL+"/api/v1")
	t.Setenv("CXT_TOKEN", "synthetic-token")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "home", ".cache"))
	return repo, filepath.Join(repo, ".git", "cxt", "collector-v1.json")
}

// segmentIdentityTestState reads the collector's memory. A run starts at once
// only when the last one is a while ago; the test moves the last run back
// instead of waiting.
// forgetBodyHashes leaves the collector's memory as a cxt from before token
// usage left it: without the server's hash of each report it sent.
func forgetBodyHashes(t *testing.T, statePath string) {
	t.Helper()
	var state domain.CollectorState
	if err := json.Unmarshal(mustRead(t, statePath), &state); err != nil {
		t.Fatal(err)
	}
	for key, session := range state.Sessions {
		session.BodyHash, session.UsageSent = "", ""
		state.Sessions[key] = session
	}
	raw, _ := json.Marshal(state)
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func segmentIdentityTestState(t *testing.T, statePath string) domain.CollectorState {
	t.Helper()
	var state domain.CollectorState
	if err := json.Unmarshal(mustRead(t, statePath), &state); err != nil || state.LastRun == nil {
		t.Fatalf("collector state: %v", err)
	}
	moved := state
	run := *state.LastRun
	run.At = "2026-01-01T00:00:00Z"
	moved.LastRun = &run
	raw, _ := json.Marshal(moved)
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return state
}

// partIdentities names the identity of every part the collector remembers
// sending, and of every part it sealed, for each session.
func partIdentities(state domain.CollectorState) (sent, sealed map[domain.DocumentIdentity]int) {
	sent, sealed = map[domain.DocumentIdentity]int{}, map[domain.DocumentIdentity]int{}
	for _, session := range state.Sessions {
		if session.Content != nil {
			for _, part := range session.Content.Parts {
				sent[part.Identity]++
			}
		}
		for _, part := range session.Parts {
			if part.Part.Events > 0 {
				sealed[part.Part.Identity]++
			}
		}
	}
	return sent, sealed
}

// segmentIdentityTestDoctor runs cxt segments doctor --json against the
// server and gives its findings by code.
func segmentIdentityTestDoctor(t *testing.T) map[string][]domain.SegmentFinding {
	t.Helper()
	out, err := segmentsTestRunErr(t, "segments", "doctor", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var diagnosis domain.SegmentDiagnosis
	if err := json.Unmarshal([]byte(out), &diagnosis); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	found := map[string][]domain.SegmentFinding{}
	for _, finding := range diagnosis.Findings {
		found[finding.Code] = append(found[finding.Code], finding)
	}
	if len(found["server-not-read"]) > 0 {
		t.Fatalf("the diagnosis did not read the server: %+v", found["server-not-read"])
	}
	return found
}

// A clone where v0.3.0 sent root documents, because cxt config
// capture.identity cxt-manifest-sha256-v1 was set there, remembers root parts,
// sealed ones among them. Once the server converted them to whole documents,
// cxt segments doctor says so once, as something to know, and cxt segments
// resend sends a copy that names root documents again as the whole documents
// the server holds, and keeps the copy in that form. The first run of
// this collector, with the preference still set, reads each conversation
// again as a whole document, finds every one already on the server, and
// finds every report unchanged: it sends no chunk and no document, and
// nothing is refused. The copies kept here then match the server. The run
// after it asks the server nothing.
func TestSegmentCollectorFindsConvertedRootConversationsUnchanged(t *testing.T) {
	fake := newConversionTestServer(true)
	repo, statePath := segmentIdentityTestClone(t, fake)
	origin, _ := remotecfg.Origin(repo)
	storeEarlierRootPreference(t, repo, origin)
	ctx := context.Background()

	if _, err := earlierCollector(t, domain.DocumentIdentityRootV1).CollectSegments(ctx, repo); err != nil {
		t.Fatal(err)
	}
	forgetBodyHashes(t, statePath)
	earlier := segmentIdentityTestState(t, statePath)
	sent, sealed := partIdentities(earlier)
	if earlier.LastRun.Stored != 3 || earlier.LastRun.Error != "" || sent[domain.DocumentIdentityRootV1] == 0 || sent[domain.DocumentIdentityLegacy] != 0 || sealed[domain.DocumentIdentityRootV1] == 0 {
		t.Fatalf("v0.3.0's run: %+v, parts sent %v, sealed %v", *earlier.LastRun, sent, sealed)
	}
	if converted := fake.convert(t); converted != sent[domain.DocumentIdentityRootV1] {
		t.Fatalf("the server converted %d parts of %d", converted, sent[domain.DocumentIdentityRootV1])
	}
	converted := fake.fingerprints()
	found := segmentIdentityTestDoctor(t)
	if c := found["converted-on-server"]; len(c) != 1 || c[0].Problem || c[0].Fix != "cxt segments push" || len(c[0].Sessions) != 3 || len(found["server-differs"]) != 0 {
		t.Fatalf("the diagnosis after the conversion: %+v", found)
	}
	// The copy of the session sent in several root documents is sent again
	// as the whole documents the server converted them to, which it holds,
	// so no chunk is sent: the server finds the report unchanged, and the
	// copy names those documents from then on.
	fake.reset()
	if out, err := segmentsTestRunErr(t, "segments", "resend", "claude", "fork"); err != nil || !strings.Contains(out, "report unchanged") {
		t.Fatalf("the resend of a root copy: %v\n%s", err, out)
	}
	copied := mustRead(t, filepath.Join(repo, ".cxt", "sessions", "claude", "fork", "report.json"))
	if strings.Contains(string(copied), string(domain.DocumentIdentityRootV1)) || len(fake.stored) != 0 || len(fake.unchanged) != 1 || fake.uploaded != 0 {
		t.Fatalf("after the resend the copy is %s; stored %v, unchanged %v, %d chunks sent", copied, fake.stored, fake.unchanged, fake.uploaded)
	}
	if c := segmentIdentityTestDoctor(t)["converted-on-server"]; len(c) != 1 || len(c[0].Sessions) != 2 {
		t.Fatalf("the diagnosis after the resend: %+v", c)
	}
	fake.reset()

	if _, err := segmentsTestRunErr(t, "git-hook", "segment-collect"); err != nil {
		t.Fatal(err)
	}
	state := segmentIdentityTestState(t, statePath)
	run := *state.LastRun
	if run.Error != "" || run.Unchanged != 3 || run.Stored != 0 || run.Refused != 0 || run.Kept != 0 {
		t.Fatalf("the first run after the conversion: %+v", run)
	}
	if fake.uploaded != 0 || fake.docJobs != 0 || len(fake.refused) != 0 || len(fake.stored) != 0 || len(fake.unchanged) != 3 {
		t.Fatalf("the first run after the conversion sent %d chunks and %d documents; refused %v, stored %v, unchanged %v", fake.uploaded, fake.docJobs, fake.refused, fake.stored, fake.unchanged)
	}
	// The token usage an earlier cxt did not send goes up with them, each
	// session's pinned to the report the server holds.
	if len(fake.usageSent) != 3 || run.UsageNotSent != "" {
		t.Fatalf("the first run after the conversion sent the usage of %v: %+v", fake.usageSent, run)
	}
	if after := fake.fingerprints(); fmt.Sprint(after) != fmt.Sprint(converted) {
		t.Fatalf("the server's reports changed:\n%v\n%v", converted, after)
	}
	// What the collector remembers now is whole documents only, sealed parts
	// included, and the preference is still stored: it is only not read.
	sent, sealed = partIdentities(state)
	if sent[domain.DocumentIdentityRootV1] != 0 || sent[domain.DocumentIdentityLegacy] == 0 || sealed[domain.DocumentIdentityRootV1] != 0 || sealed[domain.DocumentIdentityLegacy] == 0 {
		t.Fatalf("the collector remembers parts sent %v, sealed %v", sent, sealed)
	}
	if fork := state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "fork")]; fork.PartsEpoch == earlier.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "fork")].PartsEpoch {
		t.Fatal("the sealed parts kept the epoch of the root documents")
	}
	if !strings.Contains(string(mustRead(t, filepath.Join(repo, ".cxt", "config"))), "capture_document") {
		t.Fatal("the collector changed the clone's configuration")
	}
	if found := segmentIdentityTestDoctor(t); len(found["converted-on-server"])+len(found["server-differs"]) != 0 {
		t.Fatalf("the diagnosis after the first run: %+v", found)
	}

	fake.reset()
	if _, err := segmentsTestRunErr(t, "git-hook", "segment-collect"); err != nil {
		t.Fatal(err)
	}
	if state := segmentIdentityTestState(t, statePath); fake.requests != 0 || state.LastRun.Unchanged != 3 || state.LastRun.Error != "" {
		t.Fatalf("the next run made %d requests: %+v", fake.requests, *state.LastRun)
	}
}

// A clone without a root preference keeps the epoch v0.3.0 gave its
// conversations, so this collector uses everything it remembers: a run over
// the same records asks the server nothing.
func TestSegmentCollectorKeepsTheEpochOfALegacyClone(t *testing.T) {
	fake := newConversionTestServer(false)
	repo, statePath := segmentIdentityTestClone(t, fake)
	ctx := context.Background()

	if _, err := earlierCollector(t, domain.DocumentIdentityLegacy).CollectSegments(ctx, repo); err != nil {
		t.Fatal(err)
	}
	forgetBodyHashes(t, statePath)
	earlier := segmentIdentityTestState(t, statePath)
	if earlier.LastRun.Stored != 3 || earlier.LastRun.Error != "" {
		t.Fatalf("v0.3.0's run: %+v", *earlier.LastRun)
	}
	fake.reset()

	if _, err := segmentsTestRunErr(t, "git-hook", "segment-collect"); err != nil {
		t.Fatal(err)
	}
	state := segmentIdentityTestState(t, statePath)
	// It sends no conversation and changes no report. The token usage an
	// earlier cxt did not send goes up once, pinned to the server's hash of
	// each report, which the server names again for a report it holds.
	if fake.uploaded != 0 || fake.docJobs != 0 || len(fake.stored) != 0 || len(fake.unchanged) != 3 || len(fake.usageSent) != 3 ||
		state.LastRun.Unchanged != 3 || state.LastRun.Error != "" || state.LastRun.UsageNotSent != "" {
		t.Fatalf("the first run of this collector sent %d chunks and %d documents, stored %v, found %v unchanged and sent the usage of %v: %+v",
			fake.uploaded, fake.docJobs, fake.stored, fake.unchanged, fake.usageSent, *state.LastRun)
	}
	// From then on a run over the same records asks the server nothing.
	fake.reset()
	if _, err := segmentsTestRunErr(t, "git-hook", "segment-collect"); err != nil {
		t.Fatal(err)
	}
	if again := segmentIdentityTestState(t, statePath); fake.requests != 0 || again.LastRun.Unchanged != 3 || again.LastRun.Error != "" {
		t.Fatalf("the next run of this collector made %d requests: %+v", fake.requests, *again.LastRun)
	}
	for key, session := range earlier.Sessions {
		if now := state.Sessions[key]; now.PartsEpoch != session.PartsEpoch || now.ContentKey != session.ContentKey {
			t.Fatalf("%s: epoch %q became %q", key, session.PartsEpoch, now.PartsEpoch)
		}
	}
}
