package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

var writeUploadTranscript = flag.Bool("write-upload-transcript", false, "write testdata/upload_transcript.txt again")

// uploadWorld is a computer with every part of the upload wired, and the
// server it sends to. It notes each request, lock and log line in order.
type uploadWorld struct {
	*collectorFixture
	noted []string
	// fail answers a request with an error; it is asked with the line that
	// is noted for the request.
	fail func(request string) error

	reports   map[string]domain.AnchoredSessionStored
	documents map[domain.ContentHash]string
	usage     map[string]domain.AnchoredSessionUsage
	summaries map[string]string
	removed   []domain.AnchoredSessionRemoval

	// noOrigin is a server that takes no word of where a report was worked.
	noOrigin bool

	kept    guardRecordsFake
	keepErr error
	sends   map[domain.SessionUploadKey]uint64
	// locking is called before a lock is given.
	locking func(domain.SessionUploadKey) error
}

func (w *uploadWorld) note(format string, args ...any) string {
	line := fmt.Sprintf(format, args...)
	w.noted = append(w.noted, line)
	return line
}

// ask notes a request and answers how it fails, if it does.
func (w *uploadWorld) ask(format string, args ...any) error {
	line := w.note(format, args...)
	if w.fail == nil {
		return nil
	}
	return w.fail(line)
}

func (w *uploadWorld) RegisterBranchIDs(_ context.Context, _ string, branches []domain.BranchRegistration) ([]domain.BranchRegistrationResult, error) {
	return make([]domain.BranchRegistrationResult, len(branches)), w.ask("server: %d branch ids", len(branches))
}

func (w *uploadWorld) ReportWorktrees(_ context.Context, _, _ string, worktrees []domain.WorktreeRegistration) error {
	return w.ask("server: %d worktrees", len(worktrees))
}

func (w *uploadWorld) PutSessionContent(_ context.Context, _ string, doc domain.CIRDocument) (domain.DocumentRef, error) {
	var said []string
	for _, event := range doc.Events {
		said = append(said, event.Blocks[0].Text)
	}
	hash := domain.HashContent([]byte(doc.Envelope.SessionOriginID + strings.Join(said, " ")))
	if err := w.ask("server: conversation of %s: %s", doc.Envelope.SessionOriginID, strings.Join(said, " ")); err != nil {
		return domain.DocumentRef{}, err
	}
	w.documents[hash] = strings.Join(said, " ")
	return domain.DocumentRef{Hash: hash}, nil
}

func (w *uploadWorld) PutAnchoredSession(_ context.Context, _ string, upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
	content := "no conversation"
	if upload.Body.Content != nil {
		content = fmt.Sprintf("%d parts of conversation", len(upload.Body.Content.Parts))
	}
	if err := w.ask("server: report of %s: %d records, %s", upload.SessionID, upload.Body.Records, content); err != nil {
		return domain.AnchoredSessionReceipt{}, err
	}
	if upload.Body.Content != nil {
		for _, part := range upload.Body.Content.Parts {
			if _, held := w.documents[part.Doc]; !held {
				return domain.AnchoredSessionReceipt{}, codedRefusal{422, "content_not_held"}
			}
		}
	}
	refusesOrigin := w.noOrigin && upload.Body.NamesOrigin()
	if refusesOrigin {
		w.note("server: takes it without its origin")
		upload.Body = upload.Body.WithoutOrigin()
	}
	before, hash := w.reports[upload.SessionID], guardBodyHash(upload.Body)
	if before.BodyHash == hash {
		return domain.AnchoredSessionReceipt{Revision: before.Revision, BodyHash: hash, WithoutOrigin: refusesOrigin}, nil
	}
	w.reports[upload.SessionID] = domain.AnchoredSessionStored{Revision: before.Revision + 1, BodyHash: hash, Body: upload.Body}
	return domain.AnchoredSessionReceipt{Revision: before.Revision + 1, BodyHash: hash, Changed: true, WithoutOrigin: refusesOrigin}, nil
}

func (w *uploadWorld) GetStoredAnchoredSession(_ context.Context, _ string, _ domain.ProviderKind, session string) (domain.AnchoredSessionStored, error) {
	if err := w.ask("server: which report is held of %s", session); err != nil {
		return domain.AnchoredSessionStored{}, err
	}
	if stored, held := w.reports[session]; held {
		return stored, nil
	}
	return domain.AnchoredSessionStored{}, segmentUploadStatus(404)
}

func (w *uploadWorld) ListAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionListed, error) {
	return nil, w.ask("server: which sessions are held")
}

func (w *uploadWorld) PutAnchoredSessionUsage(_ context.Context, _ string, _ domain.ProviderKind, session string, usage domain.AnchoredSessionUsage) (domain.AnchoredUsageReceipt, error) {
	if err := w.ask("server: usage of %s", session); err != nil {
		return domain.AnchoredUsageReceipt{}, err
	}
	w.usage[session] = usage
	return domain.AnchoredUsageReceipt{Stored: len(usage.Slots)}, nil
}

func (w *uploadWorld) PutAnchoredSummary(_ context.Context, _ string, _ domain.ProviderKind, session, commit string, body domain.AnchoredSummaryBody) error {
	if err := w.ask("server: summary of %s at %s: %s", session, commit[:7], body.Summary); err != nil {
		return err
	}
	w.summaries[session+"@"+commit] = body.Summary
	return nil
}

func (w *uploadWorld) Summarize(ctx context.Context, folder string, provider domain.ProviderKind, session string, conversation domain.CIRDocument, segments []domain.EventSpan) ([]domain.MemoryDigest, error) {
	w.note("summarize %s, begun in %s", session, folder)
	return new(segmentSummarizerFake).Summarize(ctx, folder, provider, session, conversation, segments)
}

func (w *uploadWorld) ListRemovedAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionRemoval, error) {
	return w.removed, w.ask("server: which sessions were removed")
}

func (w *uploadWorld) RemoveAnchoredSession(context.Context, string, domain.ProviderKind, string) ([]domain.AnchoredSessionRemoval, error) {
	return nil, errors.New("an upload removes nothing")
}

func (w *uploadWorld) AllowAnchoredSession(context.Context, string, domain.ProviderKind, string) error {
	return errors.New("an upload allows nothing")
}

func (w *uploadWorld) OpenSessionLocks(context.Context, string) (outbound.SessionLockPlace, error) {
	return w, nil
}

func (w *uploadWorld) Sends() (func(domain.SessionUploadKey) uint64, error) {
	read := maps.Clone(w.sends)
	return func(key domain.SessionUploadKey) uint64 { return read[key] }, nil
}

func (w *uploadWorld) Lock(_ context.Context, key domain.SessionUploadKey, _ func()) (outbound.SessionLock, error) {
	w.note("lock %s", key.SessionID)
	if w.locking != nil {
		if err := w.locking(key); err != nil {
			return nil, err
		}
	}
	return uploadWorldLock{w, key}, nil
}

type uploadWorldLock struct {
	*uploadWorld
	key domain.SessionUploadKey
}

func (l uploadWorldLock) Sends() uint64  { return l.sends[l.key] }
func (l uploadWorldLock) Sending() error { l.sends[l.key]++; return nil }
func (l uploadWorldLock) Unlock()        { l.note("unlock %s", l.key.SessionID) }

func (w *uploadWorld) KeepSessionUpload(ctx context.Context, cwd string, upload domain.AnchoredSessionUpload, built []domain.SessionPartDocument, entry domain.SessionUploadLogEntry) error {
	w.note("log of %s, %d documents built: %s", upload.SessionID, len(built), asLine(entry))
	if w.keepErr != nil {
		return w.keepErr
	}
	return w.kept.KeepSessionUpload(ctx, cwd, upload, built, entry)
}

func (w *uploadWorld) LogSessionAction(ctx context.Context, cwd string, key domain.SessionUploadKey, entry domain.SessionUploadLogEntry) error {
	w.note("log of %s: %s", key.SessionID, asLine(entry))
	return w.kept.LogSessionAction(ctx, cwd, key, entry)
}

func (w *uploadWorld) ListSessionUploads(ctx context.Context, cwd string) ([]domain.SessionUploadKey, error) {
	return w.kept.ListSessionUploads(ctx, cwd)
}

func (w *uploadWorld) ReadSessionUpload(ctx context.Context, cwd string, key domain.SessionUploadKey, whole bool) (domain.SessionUploadRecord, error) {
	return w.kept.ReadSessionUpload(ctx, cwd, key, whole)
}

func asLine(value any) string {
	line, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(line)
}

// newUploadWorld has two Claude Code sessions: with-commit, of three
// records, made a commit; without-commit, of one record, made none.
// Automatic upload is on since the day before.
func newUploadWorld(t *testing.T) *uploadWorld {
	t.Helper()
	w := &uploadWorld{collectorFixture: newCollectorFixture(t), reports: map[string]domain.AnchoredSessionStored{}, documents: map[domain.ContentHash]string{},
		usage: map[string]domain.AnchoredSessionUsage{}, summaries: map[string]string{}, sends: map[domain.SessionUploadKey]uint64{}}
	w.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	for index := range w.claude.batch.Sessions {
		session := &w.claude.batch.Sessions[index]
		session.UsageRead = true
		session.StartFolder = "/work/app/" + session.ID
		session.Items[0].Usage = &domain.RecordedUsage{MessageID: session.ID, Output: 5, Input: 1}
	}
	w.source.sealedAt = 2
	w.service.remote = w
	w.service.WithSessionContent(w, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: w.source}).
		WithBranchIDs(&branchIDStoreFake{branches: []domain.LocalBranch{{Name: "main", ID: strings.Repeat("b", 32), IssuedFor: "main", Remote: "main"}}}, w,
			func() (string, error) { return "", errors.New("every branch has its identifier") }).
		WithWorktreeList(w).WithSummaries(w, w).WithRemovals(w).WithRecordGuard(w).WithUsage(w).WithSessionLocks(w, func(message string) { w.note("said: %s", message) }).
		WithUploadRecords(w, func() time.Time { return w.now })
	w.service.version = "1.2.3"
	return w
}

// refuse fails every request whose line begins so.
func (w *uploadWorld) refuse(request string, err error) {
	w.fail = func(line string) error {
		if strings.HasPrefix(line, "server: "+request) {
			return err
		}
		return nil
	}
}

// memoryLine is what an automatic run remembers of a session. Of the
// conversation it says how many parts and events are remembered.
func memoryLine(memory domain.CollectorSessionState) string {
	line := fmt.Sprintf("sent=%s hash=%s content=%s", memory.Sent, memory.BodyHash, memory.ContentKey)
	if memory.Content != nil {
		line += fmt.Sprintf(" (%d parts, events %v from %v)", len(memory.Content.Parts), memory.Events, memory.FirstEvent)
	}
	return line + fmt.Sprintf(" sealed=%d of %q summarized=%d usage=%s usage-refused=%s held-back=%s",
		len(memory.Parts), memory.PartsEpoch, len(memory.Summarized), memory.UsageSent, memory.UsageRefused, memory.HeldBack)
}

func uploadKeyOf(session string) domain.SessionUploadKey {
	return domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: session}
}

// run notes one run: what it asked, what it answered, and what an automatic
// run remembers of each session afterwards.
func (w *uploadWorld) run(name string, run func(context.Context) (domain.SegmentPushResult, error)) {
	before := map[string]string{}
	for key, memory := range w.state.state.Sessions {
		before[key] = memoryLine(memory)
	}
	w.note("$ %s", name)
	result, err := run(context.Background())
	w.note("result: %s", asLine(result))
	if err != nil {
		w.note("error: %v", err)
	}
	after := w.state.state.Sessions
	for _, key := range slices.Sorted(maps.Keys(before)) {
		if _, still := after[key]; !still {
			w.note("forgotten: %s", strings.ReplaceAll(key, "\n", " "))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(after)) {
		if memory := memoryLine(after[key]); memory != before[key] {
			w.note("remembered of %s: %s", strings.ReplaceAll(key, "\n", " "), memory)
		}
	}
}

func (w *uploadWorld) push() {
	w.run("push", func(ctx context.Context) (domain.SegmentPushResult, error) {
		return w.service.PushSegments(ctx, "/work/app")
	})
}

func (w *uploadWorld) pushOf(session string) {
	w.run("push "+session, func(ctx context.Context) (domain.SegmentPushResult, error) {
		return w.service.PushSegmentsOf(ctx, "/work/app", []domain.SessionUploadKey{uploadKeyOf(session)})
	})
}

func (w *uploadWorld) replace(session string) {
	w.run("push "+session+", dropping what is missing here", func(ctx context.Context) (domain.SegmentPushResult, error) {
		return w.service.PushSessionDroppingMissing(ctx, "/work/app", uploadKeyOf(session))
	})
}

func (w *uploadWorld) collect() {
	w.now = w.now.Add(time.Minute)
	w.run("automatic run", func(ctx context.Context) (domain.SegmentPushResult, error) {
		return w.service.CollectSegments(ctx, "/work/app")
	})
}

// forks adds a session that copied what with-commit holds and went on.
func (w *uploadWorld) forks() {
	original := w.claude.batch.Sessions[0]
	fork := original
	fork.ID = "fork"
	fork.Items = append(slices.Clone(original.Items), domain.RecordedItem{ID: "f1", Turn: "t2", AtMs: collectorDay(30), Folder: "/work/app", Branch: "main"})
	w.claude.batch.Sessions = []domain.RecordedSession{original, fork}
}

// loses takes the first record out of the file of a session.
func (w *uploadWorld) loses(session int) {
	items := &w.claude.batch.Sessions[session].Items
	*items = append([]domain.RecordedItem(nil), (*items)[1:]...)
}

var errNoServer = errors.New("connection refused")

// What an upload asks of the server and in which order, what it keeps back
// and why, what it says and what it remembers, in the situations it can be
// in, is held in testdata/upload_transcript.txt. After a change that is
// meant, write it again with
//
//	go test ./internal/app -run TestUploadTranscript -write-upload-transcript
//
// and read the difference.
func TestUploadTranscript(t *testing.T) {
	tooLarge, notSignedIn := codedRefusal{413, "payload_too_large"}, segmentUploadStatus(401)
	var transcript strings.Builder
	for _, situation := range []struct {
		name string
		do   func(*uploadWorld)
	}{
		{"a person pushes twice", func(w *uploadWorld) { w.push(); w.push() }},
		{"automatic runs: the first, one with nothing new, one after the session went on", func(w *uploadWorld) {
			w.collect()
			w.collect()
			w.grow("m4", 20)
			w.collect()
		}},
		{"a person pushes one session, and one that is not here", func(w *uploadWorld) { w.pushOf("without-commit"); w.pushOf("nowhere") }},
		{"a session whose identifier the server cannot take", func(w *uploadWorld) {
			w.claude.batch.Sessions[1].ID = "not/a key"
			w.push()
			w.collect()
		}},
		{"a session from before automatic upload", func(w *uploadWorld) {
			w.began(time.UnixMilli(collectorDay(5)))
			w.collect()
		}},
		{"the server refuses a report for good", func(w *uploadWorld) {
			w.refuse("report of with-commit", tooLarge)
			w.collect()
			// Paused: nothing of the session is asked or sent, whether its
			// conversation is remembered or has to be read again.
			w.collect()
			w.grow("m4", 20)
			w.collect()
			// A person's push asks again.
			w.push()
			// The pause is over, and the server takes it.
			w.fail = nil
			w.now = w.now.Add(domain.RefusalRetryAfter)
			w.collect()
		}},
		{"the server refuses a report that names a part it no longer holds", func(w *uploadWorld) {
			w.collect()
			clear(w.documents)
			w.grow("m4", 20)
			w.collect()
			w.collect()
		}},
		{"the server refuses a report after a conversation it did not take", func(w *uploadWorld) {
			w.fail = func(line string) error {
				if strings.Contains(line, "of with-commit: ") {
					return tooLarge
				}
				return nil
			}
			w.push()
			w.collect()
			w.collect()
		}},
		{"the server keeps a report with its conversation", func(w *uploadWorld) {
			w.collect()
			w.grow("m4", 20)
			w.fail = func(line string) error {
				switch {
				case strings.Contains(line, "conversation of with-commit"):
					return tooLarge
				case strings.Contains(line, "report of with-commit"):
					return codedRefusal{409, "conversation_kept"}
				}
				return nil
			}
			w.collect()
			w.fail = nil
			w.collect()
		}},
		{"the server keeps a report, and this run found no conversation", func(w *uploadWorld) {
			w.source.answer = func(_ domain.SessionRecordRanges, ids []string, _ domain.SessionPartResume) (domain.SessionPartsRead, error) {
				return domain.SessionPartsRead{Parts: []domain.SessionPartRead{{Counts: make([]int, len(ids))}}}, nil
			}
			w.refuse("report of with-commit", codedRefusal{409, "conversation_kept"})
			w.collect()
			w.collect()
		}},
		{"a server from before commits linked by written files", func(w *uploadWorld) {
			held := strings.Repeat("b", 40)
			worktree := &w.git.records.Worktrees[0]
			worktree.Made = append(worktree.Made, domain.MadeCommit{SHA: held, AtSec: collectorDay(20) / 1000})
			w.git.records.Commits = append(w.git.records.Commits, domain.RecordedCommit{SHA: held, Parents: 1, CreatedSec: collectorDay(20) / 1000,
				AuthoredSec: collectorDay(20) / 1000, AuthorEmail: "dev@example.test", Subject: "fix: by hand", OnBranch: true})
			w.git.files = map[string][]string{held: {"main.go"}}
			w.claude.batch.Sessions[1].Items[0].SetWrote([]string{platform.FolderKey(filepath.Join("/work/app", "main.go"))})
			w.source.missing = map[string][]string{"without-commit": {"w1"}}
			w.refuse("report of without-commit", heldWorkRefusal{})
			w.push()
			w.collect()
			w.fail = nil
			w.collect()
		}},
		{"nobody is signed in", func(w *uploadWorld) { w.refuse("", notSignedIn); w.push(); w.collect() }},
		{"a session that was removed from the server", func(w *uploadWorld) {
			w.collect()
			delete(w.reports, "with-commit")
			w.removed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "with-commit", RemovedAt: "2031-01-02T03:30:00Z", ByYou: true}}
			w.grow("m4", 20)
			w.collect()
			w.push()
		}},
		{"the removed sessions cannot be read", func(w *uploadWorld) { w.refuse("which sessions were removed", errNoServer); w.push(); w.collect() }},
		{"the server holds records this computer lost", func(w *uploadWorld) {
			w.collect()
			w.loses(0)
			w.collect()
			w.collect()
			w.push()
			w.refuse("report of with-commit", tooLarge)
			w.replace("with-commit")
			w.fail = nil
			w.replace("with-commit")
			w.collect()
		}},
		{"a conversation went up, its report did not, and then the server cannot be asked first", func(w *uploadWorld) {
			w.refuse("report of", errNoServer)
			w.collect()
			w.refuse("which report is held", errNoServer)
			w.collect()
			w.refuse("which sessions were removed", errNoServer)
			w.collect()
			w.fail = nil
			// Meanwhile another computer sent a report with other records.
			w.reports["with-commit"] = guardLostReport()
			w.collect()
			w.collect()
		}},
		{"a fork, and then the file of the session it was made from", func(w *uploadWorld) {
			w.forks()
			both := w.claude.batch.Sessions
			w.claude.batch.Sessions = both[1:]
			w.collect()
			w.claude.batch.Sessions = both
			w.refuse("report of fork", errNoServer)
			w.collect()
			// The original is taken as sent; that is confirmed before the
			// report of the fork, which now leaves its records out, goes up.
			w.fail = nil
			w.collect()
			w.collect()
		}},
		{"a fork, and the server lost the report of the session it was made from", func(w *uploadWorld) {
			w.forks()
			both := w.claude.batch.Sessions
			w.claude.batch.Sessions = both[1:]
			w.collect()
			w.claude.batch.Sessions = both
			w.refuse("report of fork", errNoServer)
			w.collect()
			w.fail = nil
			delete(w.reports, "with-commit")
			w.collect()
			w.collect()
		}},
		{"a fork of a session that was removed from the server", func(w *uploadWorld) {
			w.forks()
			w.push()
			delete(w.reports, "with-commit")
			w.removed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "with-commit", RemovedAt: "2031-01-02T03:30:00Z"}}
			w.push()
			w.collect()
			w.pushOf("fork")
		}},
		{"a server that takes no word of where reports were worked", func(w *uploadWorld) {
			w.noOrigin = true
			w.push()
			w.collect()
			w.collect()
		}},
		{"the report the server holds cannot be read", func(w *uploadWorld) { w.refuse("which report is held", errNoServer); w.push(); w.collect() }},
		{"the conversation cannot be read", func(w *uploadWorld) {
			w.source.missing = map[string][]string{"with-commit": {"m2"}}
			w.push()
			w.collect()
			w.source.missing = nil
			w.collect()
		}},
		{"another run holds the session", func(w *uploadWorld) {
			w.locking = func(key domain.SessionUploadKey) error {
				if key.SessionID == "with-commit" {
					return context.DeadlineExceeded
				}
				return nil
			}
			w.push()
		}},
		{"another run sent the session after this one read it", func(w *uploadWorld) {
			w.collect()
			sent := func(key domain.SessionUploadKey) error { w.sends[key]++; return nil }
			w.locking = sent
			w.collect()
			w.loses(0)
			w.locking = nil
			w.collect()
			w.locking = sent
			w.collect()
			w.push()
		}},
		{"the copy of what was sent cannot be kept", func(w *uploadWorld) {
			w.keepErr = errors.New("no space left on device")
			w.push()
			w.collect()
			w.keepErr = nil
			w.collect()
		}},
		{"branch ids and worktrees that are not taken", func(w *uploadWorld) {
			w.fail = func(line string) error {
				if strings.Contains(line, "branch ids") || strings.Contains(line, "worktrees") {
					return tooLarge
				}
				return nil
			}
			w.collect()
		}},
	} {
		w := newUploadWorld(t)
		wait := sessionLockWait
		if strings.HasPrefix(situation.name, "another run holds") {
			sessionLockWait = 0
		}
		situation.do(w)
		sessionLockWait = wait
		fmt.Fprintf(&transcript, "## %s\n%s\n\n", situation.name, strings.Join(namedHashes(w.noted), "\n"))
	}
	compareTranscript(t, filepath.Join("testdata", "upload_transcript.txt"), transcript.String(), *writeUploadTranscript)
}

// A run that is cancelled asks nothing more, at a lock as at a request, also
// when a person started it.
func TestACancelledPushAsksNothingMore(t *testing.T) {
	for _, at := range []string{"lock with-commit", "lock without-commit", "server: summary of with-commit", "server: conversation of without-commit", "server: usage of without-commit"} {
		w := newUploadWorld(t)
		ctx, cancel := context.WithCancel(context.Background())
		stop := func(line string) error {
			if strings.HasPrefix(line, at) {
				cancel()
			}
			return ctx.Err()
		}
		w.fail, w.locking = stop, func(key domain.SessionUploadKey) error { return stop("lock " + key.SessionID) }
		_, err := w.service.PushSegments(ctx, "/work/app")
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled at %q: %v", at, err)
		}
		cut := slices.IndexFunc(w.noted, func(line string) bool { return strings.HasPrefix(line, at) })
		if cut < 0 {
			t.Errorf("the push never came to %q", at)
			continue
		}
		for _, line := range w.noted[cut+1:] {
			if strings.HasPrefix(line, "server: ") || strings.HasPrefix(line, "lock ") {
				t.Errorf("cancelled at %q, and then: %s", at, line)
			}
		}
	}
}

var uploadHash = regexp.MustCompile(`[0-9a-f]{64}`)

// namedHashes writes <1>, <2> and so on for each hash, in the order they
// come up, so that equal hashes stay recognizable and a new field of a
// report changes no line.
func namedHashes(lines []string) []string {
	names := map[string]string{}
	out := make([]string, len(lines))
	for index, line := range lines {
		out[index] = uploadHash.ReplaceAllStringFunc(line, func(hash string) string {
			if names[hash] == "" {
				names[hash] = fmt.Sprintf("<%d>", len(names)+1)
			}
			return names[hash]
		})
	}
	return out
}

func compareTranscript(t *testing.T, path, got string, write bool) {
	t.Helper()
	if write {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	section := ""
	for index := range min(len(gotLines), len(wantLines)) {
		if strings.HasPrefix(wantLines[index], "## ") {
			section = wantLines[index]
		}
		if gotLines[index] != wantLines[index] {
			t.Fatalf("%s, line %d of %s:\n got  %s\n want %s", section, index+1, path, gotLines[index], wantLines[index])
		}
	}
	if len(gotLines) != len(wantLines) {
		t.Fatalf("%s has %d lines, the runs gave %d", path, len(wantLines), len(gotLines))
	}
}

// An automatic run may end at any request: the server is gone, or the
// computer goes to sleep. Whatever was asked last, the next run leaves the
// server with what an undisturbed run leaves there.
func TestAnInterruptedUploadIsFinishedByTheNextRun(t *testing.T) {
	// holds lists what the server has, a line for each thing.
	holds := func(w *uploadWorld) []string {
		var out []string
		for session, stored := range w.reports {
			out = append(out, "report of "+session+": "+string(stored.BodyHash))
		}
		for hash, said := range w.documents {
			out = append(out, "document "+string(hash)+": "+said)
		}
		for session, usage := range w.usage {
			out = append(out, "usage of "+session+": "+asLine(usage))
		}
		for of, summary := range w.summaries {
			out = append(out, "summary of "+of+": "+summary)
		}
		slices.Sort(out)
		return out
	}
	// prepare has an earlier run behind it. The run that is interrupted finds
	// a new session with a commit to summarize, and goes on from a sealed
	// part of the other.
	prepare := func() *uploadWorld {
		w := newUploadWorld(t)
		first, second := w.claude.batch.Sessions[0], w.claude.batch.Sessions[1]
		more := func(id string, at int) domain.RecordedItem {
			return domain.RecordedItem{ID: id, Turn: "t1", AtMs: collectorDay(at), Folder: "/work/app", Branch: "main"}
		}
		second.Items = append(second.Items, more("w2", 11), more("w3", 12))
		w.claude.batch.Sessions = []domain.RecordedSession{second}
		w.collect()
		second.Items = append(second.Items, more("w4", 13))
		w.claude.batch.Sessions = []domain.RecordedSession{first, second}
		w.state.state.Branches, w.state.state.Worktrees = "", ""
		w.noted = nil
		return w
	}
	undisturbed := prepare()
	undisturbed.collect()
	want, requests := holds(undisturbed), 0
	for _, line := range undisturbed.noted {
		if strings.HasPrefix(line, "server: ") {
			requests++
		}
	}
	if requests < 10 {
		t.Fatalf("the undisturbed run made %d requests:\n%s", requests, strings.Join(undisturbed.noted, "\n"))
	}
	var without []string
	for stopAt := 1; stopAt <= requests; stopAt++ {
		for _, cancelled := range []bool{false, true} {
			w := prepare()
			ctx, cancel := context.WithCancel(context.Background())
			asked, at := 0, ""
			w.fail = func(line string) error {
				if asked++; asked < stopAt {
					return nil
				}
				if asked == stopAt {
					at = line
				}
				if cancelled {
					cancel()
					return ctx.Err()
				}
				return errNoServer
			}
			w.now = w.now.Add(time.Minute)
			_, err := w.service.CollectSegments(ctx, "/work/app")
			cancel()
			if cancelled && (!errors.Is(err, context.Canceled) || asked != stopAt) {
				t.Errorf("cancelled at %q: %v, and %d requests after it", at, err, asked-stopAt)
			}
			w.fail = nil
			w.collect()
			got := holds(w)
			for _, line := range want {
				if strings.HasPrefix(line, "summary of ") && !slices.Contains(got, line) {
					without = append(without, fmt.Sprintf("%s (cancelled %v)", strings.TrimPrefix(at, "server: "), cancelled))
				} else if !slices.Contains(got, line) {
					t.Errorf("stopped at %q (cancelled %v): after the next run the server lacks %s", at, cancelled, line)
				}
			}
			for _, line := range got {
				if !slices.Contains(want, line) {
					t.Errorf("stopped at %q (cancelled %v): after the next run the server has also %s", at, cancelled, line)
				}
			}
			// And the one after it has nothing left to send.
			w.noted = nil
			w.collect()
			for _, line := range w.noted {
				if strings.HasPrefix(line, "server: conversation") || strings.HasPrefix(line, "server: report") || strings.HasPrefix(line, "server: summary") || strings.HasPrefix(line, "server: usage") {
					t.Errorf("stopped at %q (cancelled %v): sent again later: %s", at, cancelled, line)
				}
			}
		}
	}
	// Known, and wrong: a run that ends after the conversation is up and
	// before the summary of its commit is, leaves that commit without one. The
	// next run takes the conversation as sent and does not read it again, so
	// the summary waits until the session goes on or a person pushes.
	known := []string{
		"report of with-commit: 3 records, 2 parts of conversation (cancelled false)",
		"report of with-commit: 3 records, 2 parts of conversation (cancelled true)",
		"usage of with-commit (cancelled true)",
		"summary of with-commit at aaaaaaa: with-commit from 0 to 6 (cancelled true)",
	}
	if !slices.Equal(without, known) {
		t.Errorf("left without a summary when stopped at\n%s\nknown:\n%s", strings.Join(without, "\n"), strings.Join(known, "\n"))
	}
}
