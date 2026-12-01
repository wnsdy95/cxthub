//go:build postgres

package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type rootConversionPGFixture struct {
	service  *Service
	storage  *store.PostgresStore
	repo     domain.ContentHash
	member   context.Context
	uploader string
	workers  *DocumentWorkers
	system   context.Context
}

// rootConversionPG is a repository that requires manifest-root documents,
// bound to a workspace with one member, on a server that publishes them, as
// cxthub.io was when the documents were published.
func rootConversionPG(t *testing.T) *rootConversionPGFixture {
	t.Helper()
	service, storage, repo := remoteGitPG(t)
	ctx := systemTestContext()
	suffix := domain.NewID("")[:10]
	var users []string
	for _, name := range []string{"owner", "member"} {
		user := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		users = append(users, user.ID)
	}
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "convert-" + suffix, OwnerID: users[0], Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	if err := storage.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: users[1], Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	current, err := storage.GetRepo(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	current.RepositoryID = repository.ID
	if _, err := storage.PutRepo(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err := storage.RequireDocumentIdentity(ctx, repo, domain.DocumentIdentityRootV1); err != nil {
		t.Fatal(err)
	}
	if err := service.ConfigureConversationRootPublication(true); err != nil {
		t.Fatal(err)
	}
	workers, err := service.DocumentWorkersForProfile(documentquery.VerifiedRoots)
	if err != nil {
		t.Fatal(err)
	}
	// The web and cxt declare the manifest-root format on every request, as
	// the repository requires it.
	member := inbound.WithDocumentIdentities(anchoredActor(users[1]), []domain.DocumentIdentity{domain.DocumentIdentityRootV1})
	return &rootConversionPGFixture{service: service, storage: storage, repo: repo, member: member, uploader: users[1],
		workers: workers, system: service.systemDocumentContext(context.Background())}
}

// finish runs the document jobs until the one named ends, and says how.
func (f *rootConversionPGFixture) finish(t *testing.T, id string) domain.DocFinalizationJob {
	t.Helper()
	for attempt := 0; attempt < 200; attempt++ {
		job, err := f.storage.GetDocJob(f.system, f.repo, id)
		if err != nil {
			t.Fatal(err)
		}
		if !job.Pending() {
			return job
		}
		_ = f.workers.Finalization.Process(f.system, 1)
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the document job did not end")
	return domain.DocFinalizationJob{}
}

// publishRoot publishes a conversation as a manifest-root document, through
// the upload and the job cxt and the server used for it.
func (f *rootConversionPGFixture) publishRoot(t *testing.T, cir domain.CIRDocument) (domain.ContentHash, domain.ConversationManifest) {
	t.Helper()
	manifest, bodies, err := domain.ConversationManifestForCIR(cir)
	if err != nil {
		t.Fatal(err)
	}
	root, err := domain.ConversationManifestHash(manifest)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := domain.CanonicalConversationManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.storage.PutChunks(f.system, f.repo, bodies); err != nil {
		t.Fatal(err)
	}
	status, err := f.service.SubmitDocFinalization(f.system, f.repo, domain.DocumentRepresentation{Hash: root, Identity: domain.DocumentIdentityRootV1, RootManifest: raw})
	if err != nil {
		t.Fatal(err)
	}
	if job := f.finish(t, status.ID); job.State != "completed" {
		t.Fatalf("the root document's job: %s %s", job.State, job.Reason)
	}
	return root, manifest
}

// storeReport stores a report as the server stored them before it refused
// the format: straight into the store.
func (f *rootConversionPGFixture) storeReport(t *testing.T, sessionID, parent string, parts ...domain.AnchoredContentPart) domain.AnchoredSession {
	t.Helper()
	events := 0
	for _, part := range parts {
		events += part.Events
	}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: events,
		Content: &domain.AnchoredContent{Events: events, Parts: parts},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m9", FirstOrdinal: 0, LastOrdinal: events - 1, FirstEvent: 0, Events: events},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "main", Rule: domain.AnchoredPlaceRecorded}}},
	}
	if parent != "" {
		body.Sub, body.Parent = true, parent
		body.Spawn = &domain.AnchoredSpawn{AtRecord: "m1", AtOrdinal: 0, Rule: domain.AnchoredSpawnToolCall}
	}
	body = body.Canonical()
	hash, err := body.Hash()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	session := domain.AnchoredSession{RepoID: f.repo, Provider: domain.ProviderCodex, SessionID: sessionID, Uploader: f.uploader, Revision: 2, BodyHash: hash, CreatedAt: at, UpdatedAt: at, Body: body}
	if err := f.storage.WithinRepository(f.system, f.repo, func(bound context.Context) error { return f.storage.PutAnchoredSession(bound, session) }); err != nil {
		t.Fatal(err)
	}
	return session
}

func (f *rootConversionPGFixture) held(t *testing.T, doc domain.ContentHash) bool {
	t.Helper()
	have, err := f.storage.HasDocs(f.system, f.repo, []domain.ContentHash{doc})
	if err != nil {
		t.Fatal(err)
	}
	return len(have) == 1
}

func (f *rootConversionPGFixture) work(t *testing.T) []domain.RootConversionItem {
	t.Helper()
	// The listing starts at this fixture's repository: documents of other
	// tests' repositories, before it, are not this test's.
	items, err := f.storage.RootConversionWork(f.system, f.repo, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var mine []domain.RootConversionItem
	for _, item := range items {
		if item.Repo == f.repo {
			mine = append(mine, item)
		}
	}
	return mine
}

// readAll reads a session's whole conversation as the web does, a page of
// fragments at a time, and gives each event's JSON.
func (f *rootConversionPGFixture) readAll(t *testing.T, sessionID string) ([]string, error) {
	t.Helper()
	var events []string
	index, offset := 0, 0
	for pages := 0; pages < 1000; pages++ {
		page, err := f.service.ReadAnchoredSessionFragments(f.member, f.repo, domain.ProviderCodex, sessionID, index, offset, 50, 64<<10)
		if err != nil {
			return nil, err
		}
		for _, fragment := range page.Fragments {
			if fragment.Offset == 0 {
				events = append(events, "")
			}
			events[len(events)-1] += fragment.JSON
		}
		if page.NextIndex < 0 {
			return events, nil
		}
		index, offset = page.NextIndex, page.NextOffset
	}
	t.Fatal("reading the conversation did not end")
	return nil, nil
}

func rootConversionCIR(t *testing.T, origin string, texts ...string) domain.CIRDocument {
	t.Helper()
	cir := domain.CIRDocument{Envelope: domain.CIREnvelope{CIRVersion: "1", SourceProvider: "codex", SessionOriginID: origin}}
	for index, text := range texts {
		role := domain.RoleUser
		if index%2 == 1 {
			role = domain.RoleAssistant
		}
		cir.Events = append(cir.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
	}
	return cir
}

func rootConversionStates(t *testing.T, conversion RootConversion, err error, want string) RootConversion {
	t.Helper()
	if err != nil || conversion.State != want {
		t.Fatalf("conversion: %+v %v, want %s", conversion, err, want)
	}
	return conversion
}

// A conversation published in the earlier manifest-root format, which the
// server no longer reads, is converted into the format it reads: the same
// conversation, byte for byte, from the chunks it holds already, and every
// report that named it names the converted document instead. Looking first
// changes nothing; converting again does nothing.
func TestPGRootDocumentIsConvertedToTheFormatTheServerReads(t *testing.T) {
	f := rootConversionPG(t)
	// Korean text, written as escapes: the source tree is English only.
	long := strings.Repeat("\uae34 \uba54\uc2dc\uc9c0 long message ", 40000)
	suffix := domain.NewID("")[:8]
	cir := rootConversionCIR(t, "origin-"+suffix, "Plan the parser \ud55c\uad6d\uc5b4 "+suffix, "The parser is planned.", long, "before\x00after \ud55c\uad6d\uc5b4 "+suffix, "Done.")
	root, manifest := f.publishRoot(t, cir)
	if len(manifest.Chunks) < 2 {
		t.Fatalf("the conversation is in %d chunks; the long message must cross one", len(manifest.Chunks))
	}
	parts := func(doc domain.ContentHash, identity domain.DocumentIdentity) domain.AnchoredContentPart {
		return domain.AnchoredContentPart{Doc: doc, Identity: identity, Events: len(cir.Events)}
	}
	original := f.storeReport(t, "original", "", parts(root, domain.DocumentIdentityRootV1))
	fork := f.storeReport(t, "fork", "original", parts(root, domain.DocumentIdentityRootV1))
	archivedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err := f.storage.SetAnchoredSessionArchive(f.system, f.repo, domain.ProviderCodex, "fork", &archivedAt, f.uploader); err != nil {
		t.Fatal(err)
	}
	// A legacy session stays exactly as it is.
	control := rootConversionCIR(t, "control-"+suffix, "A legacy conversation "+suffix)
	controlRaw, err := domain.CanonicalBytes(control)
	if err != nil {
		t.Fatal(err)
	}
	controlDoc := domain.SessionDoc{CIR: control, Hash: domain.HashContent(controlRaw)}
	if _, err := f.storage.PutDoc(f.system, f.repo, controlDoc); err != nil {
		t.Fatal(err)
	}
	legacyControl := f.storeReport(t, "legacy", "", domain.AnchoredContentPart{Doc: controlDoc.Hash, Events: 1})

	// Before: the sessions are listed, and their conversation is not read.
	listed, err := f.service.ListAnchoredSessions(f.member, f.repo)
	if err != nil || len(listed) != 3 {
		t.Fatalf("listed before the conversion: %d %v", len(listed), err)
	}
	if _, err := f.readAll(t, "original"); !errors.Is(err, domain.ErrUnsupportedDocumentIdentity) {
		t.Fatalf("reading a manifest-root conversation: %v", err)
	}
	if err := f.service.ConfigureConversationRootPublication(false); err != nil {
		t.Fatal(err)
	}

	items := f.work(t)
	if len(items) != 1 || items[0].Root != root || items[0].Parts != 2 || items[0].MinEvents != len(cir.Events) || items[0].MaxEvents != len(cir.Events) {
		t.Fatalf("the work: %+v", items)
	}
	canonical, err := domain.CanonicalBytes(cir)
	if err != nil {
		t.Fatal(err)
	}
	legacy := domain.HashContent(canonical)

	// Looking changes nothing.
	conversion, err := f.service.ConvertRootDocument(context.Background(), f.workers.Finalization, items[0], RootConversionOptions{})
	conversion = rootConversionStates(t, conversion, err, "would-convert")
	if conversion.Legacy != legacy || conversion.LegacyHeld || conversion.Chunks != len(manifest.Chunks) || conversion.Events != int64(len(cir.Events)) || conversion.NUL != 1 {
		t.Fatalf("what converting would do: %+v (the document the server reads is %s)", conversion, legacy)
	}
	if f.held(t, legacy) || !f.held(t, root) {
		t.Fatal("looking changed what the repository holds")
	}
	for _, session := range []domain.AnchoredSession{original, fork, legacyControl} {
		now, err := f.storage.GetAnchoredSession(f.system, f.repo, session.Provider, session.SessionID)
		if err != nil || now.BodyHash != session.BodyHash || now.Revision != session.Revision {
			t.Fatalf("looking changed the report %s: %+v %v", session.SessionID, now, err)
		}
	}

	// Converting.
	conversion, err = f.service.ConvertRootDocument(context.Background(), f.workers.Finalization, items[0], RootConversionOptions{Apply: true, Poll: 10 * time.Millisecond, Wait: 20 * time.Second})
	conversion = rootConversionStates(t, conversion, err, "converted")
	if conversion.Legacy != legacy || conversion.Sessions != 2 || !slices.Equal(conversion.Named, []string{"codex:fork", "codex:original"}) || conversion.MaxEventBytes < int64(len(long)) {
		t.Fatalf("the conversion: %+v", conversion)
	}
	for _, session := range []domain.AnchoredSession{original, fork} {
		now, err := f.storage.GetAnchoredSession(f.system, f.repo, session.Provider, session.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		if now.Revision != session.Revision+1 || !now.UpdatedAt.Equal(session.UpdatedAt) || !now.CreatedAt.Equal(session.CreatedAt) || now.Uploader != session.Uploader {
			t.Fatalf("the report %s changed more than its parts: %+v", session.SessionID, now)
		}
		if got := now.Body.Content.Parts; len(got) != 1 || got[0] != (domain.AnchoredContentPart{Doc: legacy, Events: len(cir.Events)}) {
			t.Fatalf("the report %s names %+v", session.SessionID, got)
		}
		want := session.Body
		want.Content = now.Body.Content
		if wantHash, _ := want.Canonical().Hash(); wantHash != now.BodyHash {
			t.Fatalf("the report %s changed in more than the document it names", session.SessionID)
		}
	}
	if now, err := f.storage.GetAnchoredSession(f.system, f.repo, domain.ProviderCodex, "fork"); err != nil || now.ArchivedAt == nil || !now.ArchivedAt.Equal(archivedAt) || now.Body.Parent != "original" {
		t.Fatalf("the archived fork: %+v %v", now, err)
	}
	if now, err := f.storage.GetAnchoredSession(f.system, f.repo, domain.ProviderCodex, "legacy"); err != nil || now.BodyHash != legacyControl.BodyHash || now.Revision != legacyControl.Revision || !now.UpdatedAt.Equal(legacyControl.UpdatedAt) {
		t.Fatalf("the legacy report changed: %+v %v", now, err)
	}
	// The root document is gone with what only its reader used; its chunks
	// are the converted document's and stay.
	if f.held(t, root) || !f.held(t, legacy) {
		t.Fatal("after the conversion the repository holds the wrong document")
	}
	have, err := f.storage.HasChunks(f.system, f.repo, conversionChunkHashes(manifest))
	if err != nil || len(have) != len(manifest.Chunks) {
		t.Fatalf("the chunks: %d of %d %v", len(have), len(manifest.Chunks), err)
	}

	// The conversation is read as the web reads it, byte for byte, the long
	// message continued to its end.
	for _, id := range []string{"original", "fork"} {
		events, err := f.readAll(t, id)
		if err != nil {
			t.Fatalf("reading %s: %v", id, err)
		}
		if got := "[" + strings.Join(events, ",") + "]"; !strings.Contains(string(canonical), `"events":`+got) {
			t.Fatalf("reading %s gave %d events that are not the conversation", id, len(events))
		}
	}
	// Search finds it, and the text it keeps has no NUL.
	found, err := f.service.SearchAnchored(f.member, f.repo, "\ud55c\uad6d\uc5b4 "+suffix)
	if err != nil || len(found.Hits) == 0 {
		t.Fatalf("search: %+v %v", found, err)
	}
	hits, err := f.storage.SearchDocEvents(f.system, f.repo, legacy, "beforeafter \ud55c\uad6d\uc5b4 "+suffix, -1, 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("search without the NUL: %d %v", len(hits), err)
	}
	// An agent's read, which may not build an index, reads it.
	if index, err := f.storage.DocReadIndex(outbound.WithDocReadOnly(f.system), f.repo, legacy); err != nil || len(index.Events) != len(cir.Events) {
		t.Fatalf("an agent's read: %d %v", len(index.Events), err)
	}
	// Nothing is left to convert, and a cxt that remembers the root document
	// cannot point the report back at it.
	if items := f.work(t); len(items) != 0 {
		t.Fatalf("left to convert: %+v", items)
	}
	back := original.Body
	uncommitted := *back.Uncommitted
	uncommitted.LastOrdinal++
	back.Records, back.Uncommitted = back.Records+1, &uncommitted
	if _, err := f.service.PutAnchoredSession(f.member, f.repo, domain.ProviderCodex, "original", back); !errors.Is(err, domain.ErrContentNotHeld) {
		t.Fatalf("a report naming the deleted root document: %v", err)
	}
	// A cxt uploading the same conversation today finds it held.
	if have, err := f.storage.HasDocs(f.system, f.repo, []domain.ContentHash{legacy}); err != nil || len(have) != 1 {
		t.Fatalf("a cxt's negotiation: %v %v", have, err)
	}
}

// A document whose job ended earlier but whose reports were not pointed at
// it (the conversion stopped there) is finished by the next run; a report
// that changed since it was read, or names both documents, leaves the
// document as it was, every report with it.
func TestPGRootConversionGoesOnWhereItStoppedAndLeavesWhatChanged(t *testing.T) {
	f := rootConversionPG(t)
	suffix := domain.NewID("")[:8]
	cir := rootConversionCIR(t, "resume-"+suffix, "Resume "+suffix, "Resumed.")
	root, manifest := f.publishRoot(t, cir)
	canonical, err := domain.CanonicalBytes(cir)
	if err != nil {
		t.Fatal(err)
	}
	legacy := domain.HashContent(canonical)
	first := f.storeReport(t, "first", "", domain.AnchoredContentPart{Doc: root, Identity: domain.DocumentIdentityRootV1, Events: 2})
	// Both documents named by one report: left as they are.
	if err := f.service.ConfigureConversationRootPublication(false); err != nil {
		t.Fatal(err)
	}
	status, err := f.service.SubmitDocFinalization(f.system, f.repo, domain.DocumentRepresentation{
		Hash: legacy, Identity: domain.DocumentIdentityLegacy, Format: domain.ChunkFormatV2, Envelope: manifest.Envelope, Chunks: conversionChunkHashes(manifest)})
	if err != nil {
		t.Fatal(err)
	}
	if job := f.finish(t, status.ID); job.State != "completed" {
		t.Fatalf("the converted document's job: %s %s", job.State, job.Reason)
	}
	// It sorts after the other report, which is pointed at the converted
	// document first: that change is undone with the rest.
	both := f.storeReport(t, "zz-both", "", domain.AnchoredContentPart{Doc: root, Identity: domain.DocumentIdentityRootV1, Events: 2}, domain.AnchoredContentPart{Doc: legacy, Events: 2})
	items := f.work(t)
	if len(items) != 1 {
		t.Fatalf("the work: %+v", items)
	}
	conversion, err := f.service.ConvertRootDocument(context.Background(), f.workers.Finalization, items[0], RootConversionOptions{Apply: true, Wait: 20 * time.Second})
	conversion = rootConversionStates(t, conversion, err, "skip:names-both")
	for _, session := range []domain.AnchoredSession{first, both} {
		if now, err := f.storage.GetAnchoredSession(f.system, f.repo, session.Provider, session.SessionID); err != nil || now.BodyHash != session.BodyHash || now.Revision != session.Revision {
			t.Fatalf("a document left as it was changed the report %s: %+v %v", session.SessionID, now, err)
		}
	}
	if !f.held(t, root) {
		t.Fatal("a document left as it was is gone")
	}
	// Once that report is gone, the next run finishes the document.
	if err := f.storage.WithinRepository(f.system, f.repo, func(bound context.Context) error {
		return f.storage.DeleteAnchoredSession(bound, f.repo, domain.ProviderCodex, "zz-both")
	}); err != nil {
		t.Fatal(err)
	}
	conversion, err = f.service.ConvertRootDocument(context.Background(), f.workers.Finalization, items[0], RootConversionOptions{Apply: true, Wait: 20 * time.Second})
	conversion = rootConversionStates(t, conversion, err, "converted")
	if !conversion.LegacyHeld || conversion.Sessions != 1 || f.held(t, root) {
		t.Fatalf("finishing the document: %+v", conversion)
	}
	// A report is replaced only as it was read.
	now, err := f.storage.GetAnchoredSession(f.system, f.repo, domain.ProviderCodex, "first")
	if err != nil {
		t.Fatal(err)
	}
	stale := now
	stale.Revision++
	if err := f.storage.WithinRepository(f.system, f.repo, func(bound context.Context) error {
		return f.storage.ReplaceAnchoredSessionBody(bound, stale, first.BodyHash)
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("replacing a report that changed since: %v", err)
	}
	// A report that gives the document another number of events than it
	// holds is left as it is, for a person to look at.
	odd := rootConversionCIR(t, "odd-"+suffix, "Odd "+suffix, "Odd.")
	if err := f.service.ConfigureConversationRootPublication(true); err != nil {
		t.Fatal(err)
	}
	oddRoot, _ := f.publishRoot(t, odd)
	if err := f.service.ConfigureConversationRootPublication(false); err != nil {
		t.Fatal(err)
	}
	oddReport := f.storeReport(t, "odd", "", domain.AnchoredContentPart{Doc: oddRoot, Identity: domain.DocumentIdentityRootV1, Events: 3})
	items = f.work(t)
	if len(items) != 1 || items[0].Root != oddRoot {
		t.Fatalf("the work: %+v", items)
	}
	conversion, err = f.service.ConvertRootDocument(context.Background(), f.workers.Finalization, items[0], RootConversionOptions{Apply: true, Wait: 20 * time.Second})
	rootConversionStates(t, conversion, err, "failed:report-events")
	if now, err := f.storage.GetAnchoredSession(f.system, f.repo, domain.ProviderCodex, "odd"); err != nil || now.BodyHash != oddReport.BodyHash || !f.held(t, oddRoot) {
		t.Fatalf("a document left for a person changed: %+v %v", now, err)
	}
	if err := f.storage.WithinRepository(f.system, f.repo, func(bound context.Context) error {
		return f.storage.DeleteAnchoredSession(bound, f.repo, domain.ProviderCodex, "odd")
	}); err != nil {
		t.Fatal(err)
	}

	// A document with an event larger than the job that publishes it takes
	// is left for a person, before any job is sent.
	large := rootConversionCIR(t, "large-"+suffix, "Large "+suffix, strings.Repeat("x", 4096))
	if err := f.service.ConfigureConversationRootPublication(true); err != nil {
		t.Fatal(err)
	}
	largeRoot, _ := f.publishRoot(t, large)
	if err := f.service.ConfigureConversationRootPublication(false); err != nil {
		t.Fatal(err)
	}
	f.storeReport(t, "large", "", domain.AnchoredContentPart{Doc: largeRoot, Identity: domain.DocumentIdentityRootV1, Events: 2})
	items = f.work(t)
	if len(items) != 1 || items[0].Root != largeRoot {
		t.Fatalf("the work: %+v", items)
	}
	limit := rootConversionEventLimit
	rootConversionEventLimit = 4096
	conversion, err = f.service.ConvertRootDocument(context.Background(), f.workers.Finalization, items[0], RootConversionOptions{Apply: true, Wait: 20 * time.Second})
	rootConversionEventLimit = limit
	conversion = rootConversionStates(t, conversion, err, "failed:event-too-large")
	largeCanonical, err := domain.CanonicalBytes(large)
	if err != nil {
		t.Fatal(err)
	}
	if f.held(t, domain.HashContent(largeCanonical)) || !f.held(t, largeRoot) || conversion.MaxEventBytes <= 4096 {
		t.Fatalf("a document with an event too large: %+v", conversion)
	}

	// When the converted document is gone by the time the reports are
	// pointed at it (a report that named it was replaced or removed while
	// the conversion waited), nothing is changed.
	gone := domain.HashContent([]byte("a converted document no longer held " + suffix))
	if _, _, state, err := f.service.repointRootReports(f.system, f.storage, f.repo, largeRoot, gone); err != nil || state != "skip:legacy-not-held" {
		t.Fatalf("pointing reports at a document not held: %s %v", state, err)
	}
	if now, err := f.storage.GetAnchoredSession(f.system, f.repo, domain.ProviderCodex, "large"); err != nil || now.Body.Content.Parts[0].Doc != largeRoot || !f.held(t, largeRoot) {
		t.Fatalf("after pointing reports at a document not held: %+v %v", now, err)
	}
}

func conversionChunkHashes(manifest domain.ConversationManifest) []domain.ContentHash {
	hashes := make([]domain.ContentHash, len(manifest.Chunks))
	for i, chunk := range manifest.Chunks {
		hashes[i] = chunk.Hash
	}
	return slices.Clip(hashes)
}
