package app

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// storedRemoteFake is the server's read of a report: it answers the last
// report the upload fake was given for a session, or held when the test set
// one, and 404 for a session it holds nothing of. Its listing gives the
// same reports' hashes.
type storedRemoteFake struct {
	uploads *segmentRemoteFake
	held    map[string]domain.AnchoredSessionStored
	err     error
	// failFor is the error of single sessions.
	failFor map[string]error
	asked   []string
	lists   int
}

// guardBodyHash is the hash the fake server gives a report.
func guardBodyHash(body domain.AnchoredSessionBody) domain.ContentHash {
	return domain.ContentHash("sha256:" + domain.Fingerprint(body))
}

func (f *storedRemoteFake) ListAnchoredSessions(context.Context, string) ([]domain.AnchoredSessionListed, error) {
	f.lists++
	var out []domain.AnchoredSessionListed
	seen := map[string]bool{}
	for id, stored := range f.held {
		seen[id] = true
		out = append(out, domain.AnchoredSessionListed{Provider: domain.ProviderClaude, SessionID: id, Revision: stored.Revision, BodyHash: stored.BodyHash, Records: stored.Body.Records})
	}
	if f.uploads != nil {
		for index := len(f.uploads.uploads) - 1; index >= 0; index-- {
			upload := f.uploads.uploads[index]
			if !seen[upload.SessionID] {
				seen[upload.SessionID] = true
				out = append(out, domain.AnchoredSessionListed{Provider: upload.Provider, SessionID: upload.SessionID, BodyHash: guardBodyHash(upload.Body), Records: upload.Body.Records})
			}
		}
	}
	return out, nil
}

func (f *storedRemoteFake) GetStoredAnchoredSession(_ context.Context, _ string, _ domain.ProviderKind, sessionID string) (domain.AnchoredSessionStored, error) {
	f.asked = append(f.asked, sessionID)
	if f.err != nil {
		return domain.AnchoredSessionStored{}, f.err
	}
	if err := f.failFor[sessionID]; err != nil {
		return domain.AnchoredSessionStored{}, err
	}
	if stored, ok := f.held[sessionID]; ok {
		return stored, nil
	}
	if f.uploads != nil {
		revision := int64(0)
		var last *domain.AnchoredSessionUpload
		for index := range f.uploads.uploads {
			if upload := f.uploads.uploads[index]; upload.SessionID == sessionID {
				revision, last = revision+1, &f.uploads.uploads[index]
			}
		}
		if last != nil {
			return domain.AnchoredSessionStored{Revision: revision, BodyHash: guardBodyHash(last.Body), Body: last.Body}, nil
		}
	}
	return domain.AnchoredSessionStored{}, segmentUploadStatus(404)
}

// guardRecordsFake keeps copies the way .cxt/sessions does: the report the
// server took and a log of every line.
type guardRecordsFake struct {
	records map[domain.SessionUploadKey]*domain.SessionUploadRecord
	// spoke gives the times of each kept conversation, where it is set.
	spoke map[domain.SessionUploadKey][]int64
}

func (f *guardRecordsFake) record(key domain.SessionUploadKey) *domain.SessionUploadRecord {
	if f.records == nil {
		f.records = map[domain.SessionUploadKey]*domain.SessionUploadRecord{}
	}
	if f.records[key] == nil {
		f.records[key] = &domain.SessionUploadRecord{Provider: key.Provider, SessionID: key.SessionID}
	}
	return f.records[key]
}

func (f *guardRecordsFake) KeepSessionUpload(_ context.Context, _ string, upload domain.AnchoredSessionUpload, _ []domain.SessionPartDocument, entry domain.SessionUploadLogEntry) error {
	record := f.record(domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID})
	if entry.Report == domain.SegmentPushStored || entry.Report == domain.SegmentPushUnchanged {
		body := upload.Body
		record.Report = &body
	}
	record.Log = append(record.Log, entry)
	return nil
}

func (f *guardRecordsFake) LogSessionAction(_ context.Context, _ string, key domain.SessionUploadKey, entry domain.SessionUploadLogEntry) error {
	record := f.record(key)
	if len(record.Log) > 0 && record.Log[len(record.Log)-1].SameOutcome(entry) {
		return nil
	}
	record.Log = append(record.Log, entry)
	return nil
}

func (f *guardRecordsFake) ListSessionUploads(context.Context, string) ([]domain.SessionUploadKey, error) {
	return nil, nil
}

func (f *guardRecordsFake) ReadSessionUpload(_ context.Context, _ string, key domain.SessionUploadKey, conversation bool) (domain.SessionUploadRecord, error) {
	record, ok := f.records[key]
	if !ok {
		return domain.SessionUploadRecord{}, domain.ErrNotFound
	}
	read := *record
	if times := f.spoke[key]; conversation && times != nil {
		var said domain.CIRDocument
		for _, ms := range times {
			said.Events = append(said.Events, domain.Event{Ts: time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)})
		}
		read.ConversationKept, read.Parts = true, []domain.SessionPartDocument{{Document: said}}
	}
	return read, nil
}

func (f *guardRecordsFake) last(id string) domain.SessionUploadLogEntry {
	record := f.records[domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: id}]
	if record == nil || len(record.Log) == 0 {
		return domain.SessionUploadLogEntry{}
	}
	return record.Log[len(record.Log)-1]
}

// guardLostReport is a report the server holds of with-commit, cut from
// records the tool's file no longer has: three in a segment, one after it.
func guardLostReport() domain.AnchoredSessionStored {
	return domain.AnchoredSessionStored{Revision: 59, BodyHash: "sha256:lost", Body: domain.AnchoredSessionBody{RuleVersion: 1, Records: 4,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "old1", Last: "old3", FirstOrdinal: 0, LastOrdinal: 2,
			StartedAt: "2031-01-01T05:03:00Z", EndedAt: "2031-01-01T19:00:00Z"}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "old4", Last: "old4", FirstOrdinal: 3, LastOrdinal: 3,
			StartedAt: "2031-01-01T20:30:00Z", EndedAt: "2031-01-01T20:30:00Z"}}}}
}

func guardFixture(remote *segmentRemoteFake, stored *storedRemoteFake, records *guardRecordsFake) (*SegmentUploadService, *segmentContentRemoteFake) {
	if remote.answer == nil {
		// The server answers its hash of every report it takes.
		remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
			return domain.AnchoredSessionReceipt{Revision: 1, BodyHash: guardBodyHash(upload.Body), Changed: true}, nil
		}
	}
	content := &segmentContentRemoteFake{}
	service := segmentUploadFixture(remote).
		WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: &segmentContentSourceFake{}}).
		WithRecordGuard(stored).WithUploadRecords(records, func() time.Time { return time.Date(2031, 1, 3, 0, 43, 0, 0, time.UTC) })
	return service, content
}

// The incident this guards against: the server holds a report of records
// the tool's file has since lost, and the report built now, from what the
// file holds, would replace it. Nothing of that session is sent, it is said
// on one line with the count and the times, it is logged, and the other
// sessions are uploaded as usual.
func TestSegmentUploadDoesNotReplaceAReportWithOneThatLacksItsRecords(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{held: map[string]domain.AnchoredSessionStored{"with-commit": guardLostReport()}}
	records := &guardRecordsFake{}
	service, content := guardFixture(remote, stored, records)
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if result.Protected != 1 || result.Stored != 1 || result.Refused != 1 || len(remote.uploads) != 1 || remote.uploads[0].SessionID != "without-commit" {
		t.Fatalf("result: %+v uploads=%d", result, len(remote.uploads))
	}
	// Not even its conversation went up.
	for _, doc := range content.docs {
		if doc.Envelope.SessionOriginID == "with-commit" {
			t.Fatal("the conversation of a protected session was uploaded")
		}
	}
	protected := result.Sessions[0]
	if protected.ID != "with-commit" || protected.State != domain.SegmentPushProtected || protected.Revision != 59 || protected.Content != "" ||
		protected.Lacking == nil || !reflect.DeepEqual(*protected.Lacking, domain.RecordsLacking{Records: 4, From: "2031-01-01T05:03:00Z", To: "2031-01-01T20:30:00Z"}) ||
		!strings.Contains(protected.Reason, "holds 4 records of this session, from 2031-01-01T05:03:00Z to 2031-01-01T20:30:00Z") ||
		!strings.Contains(protected.Reason, "cxt segments push claude with-commit --drop-missing") {
		t.Fatalf("protected session: %+v", protected)
	}
	// Neither session had a copy here: the server was asked for both, and
	// held nothing of the other.
	if strings.Join(stored.asked, ",") != "with-commit,without-commit" {
		t.Fatalf("asked the server for %v", stored.asked)
	}
	if entry := records.last("with-commit"); entry.Report != domain.SegmentPushProtected || entry.Revision != 59 || entry.ServerHash != "sha256:lost" ||
		entry.Lacking.Records != 4 || entry.Reason != protected.Reason || entry.Automatic || !entry.Eventful() {
		t.Fatalf("log line: %+v", entry)
	}
	if entry := records.last("without-commit"); entry.Report != domain.SegmentPushStored {
		t.Fatalf("the other session's log line: %+v", entry)
	}
}

// A run that sends a few sessions reads the server's report of each, a few
// kilobytes, rather than one listing of every report of the repository.
// One whose copy names records this run lacks is compared with what the
// server holds now, which decides.
func TestSegmentUploadAsksTheServerOnlyWhereTheCopyDoesNotSettleIt(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{uploads: remote}
	records := &guardRecordsFake{}
	service, _ := guardFixture(remote, stored, records)
	if _, err := service.PushSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	if len(stored.asked) != 2 || stored.lists != 0 {
		t.Fatalf("a first upload without copies asks for each session: %v lists=%d", stored.asked, stored.lists)
	}
	// The sessions went on: two reports are read, and no listing.
	claude := service.reports.sources[0].(*segmentSourceFake)
	claude.batch.Sessions[0].Items = append(claude.batch.Sessions[0].Items, domain.RecordedItem{ID: "m4", Turn: "t2", AtMs: 7000, Folder: "/work/app", Branch: "main"})
	stored.asked, stored.lists = nil, 0
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Protected != 0 || len(stored.asked) != 2 || stored.lists != 0 || len(remote.uploads) != 4 {
		t.Fatalf("a session that went on: %+v asked=%v lists=%d uploads=%d err=%v", result, stored.asked, stored.lists, len(remote.uploads), err)
	}
	remote.uploads = remote.uploads[2:]

	// The copy names records the file has lost, but the server holds no
	// report of the session any more, as after a removal taken back: it is
	// sent.
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	lost := guardLostReport().Body
	records.records[key].Report = &lost
	records.records[key].Log = append(records.records[key].Log, domain.SessionUploadLogEntry{At: "2031-01-03T00:00:00Z", Report: domain.SegmentPushStored, ReportHash: domain.Fingerprint(lost)})
	stored.uploads, stored.asked = nil, nil
	result, err = service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{key})
	if err != nil || result.Protected != 0 || result.Stored != 1 || strings.Join(stored.asked, ",") != "with-commit" {
		t.Fatalf("a report the server no longer holds: %+v asked=%v err=%v", result, stored.asked, err)
	}

	// A server that cannot answer stops the run before anything is sent,
	// as a failed upload would.
	records.records[key].Report = &lost
	records.records[key].Log = append(records.records[key].Log, domain.SessionUploadLogEntry{At: "2031-01-03T00:01:00Z", Report: domain.SegmentPushStored, ReportHash: domain.Fingerprint(lost)})
	stored.err, remote.uploads = segmentUploadStatus(503), nil
	if _, err := service.PushSegments(context.Background(), "/work/app"); !errors.Is(err, segmentUploadStatus(503)) || !strings.Contains(err.Error(), "could not be read to compare") || len(remote.uploads) != 0 {
		t.Fatalf("the server could not be read: %v uploads=%d", err, len(remote.uploads))
	}
}

// --drop-missing, for one session a person names, replaces the report all
// the same, and says what that dropped. A push of the same session without
// it, or of every session, still does not.
func TestSegmentUploadReplacesAReportThatLacksRecordsOnlyWhenAsked(t *testing.T) {
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{held: map[string]domain.AnchoredSessionStored{"with-commit": guardLostReport()}}
	records := &guardRecordsFake{}
	service, content := guardFixture(remote, stored, records)
	result, err := service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{key})
	if err != nil || result.Protected != 1 || len(remote.uploads) != 0 || len(content.docs) != 0 {
		t.Fatalf("the named session without the flag: %+v uploads=%d err=%v", result, len(remote.uploads), err)
	}
	result, err = service.PushSessionDroppingMissing(context.Background(), "/work/app", key)
	if err != nil || result.Protected != 0 || result.Stored != 1 || len(remote.uploads) != 1 || remote.uploads[0].SessionID != "with-commit" || len(content.docs) != 1 {
		t.Fatalf("with --drop-missing: %+v uploads=%d docs=%d err=%v", result, len(remote.uploads), len(content.docs), err)
	}
	if replaced := result.Sessions[0]; replaced.State != domain.SegmentPushStored || replaced.Lacking == nil || replaced.Lacking.Records != 4 {
		t.Fatalf("replaced session: %+v", replaced)
	}
	if entry := records.last("with-commit"); entry.Report != domain.SegmentPushStored || entry.Lacking.Records != 4 || entry.Lacking.From != "2031-01-01T05:03:00Z" {
		t.Fatalf("log line of the replacement: %+v", entry)
	}
	// The flag is for that one session: another in the same run is not
	// replaced by it.
	if _, err := service.PushSessionDroppingMissing(context.Background(), "/work/app", domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "absent"}); err != nil {
		t.Fatal(err)
	}
}

// The automatic upload never replaces such a report, does not count it as a
// failure, and checks again on its next run, since the files may come back.
func TestCollectorLeavesAReportThatLacksRecordsAndChecksAgain(t *testing.T) {
	f := newCollectorFixture(t)
	stored := &storedRemoteFake{uploads: f.remote}
	records := &guardRecordsFake{}
	removals := &removalRemoteFake{}
	f.service.WithRecordGuard(stored).WithUploadRecords(records, func() time.Time { return f.now }).WithRemovals(removals)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	if first := f.run(t); first.Stored != 2 {
		t.Fatalf("first run: %+v", first)
	}
	held := f.remote.uploads
	// The tool began the session's file anew: what it held is gone, and it
	// went on writing.
	f.claude.batch.Sessions[0].Items = []domain.RecordedItem{
		{ID: "n1", Turn: "t9", AtMs: collectorDay(20), Folder: "/work/app", Branch: "main"},
		{ID: "n2", Turn: "t9", AtMs: collectorDay(21), Folder: "/work/app", Branch: "main"},
		{ID: "n3", Turn: "t9", AtMs: collectorDay(22), Folder: "/work/app", Branch: "main"},
		{ID: "n4", Turn: "t9", AtMs: collectorDay(23), Folder: "/work/app", Branch: "main"},
	}
	remembered := f.state.state.Sessions["claude/with-commit"]
	for run := 0; run < 4; run++ {
		stored.uploads = &segmentRemoteFake{uploads: held}
		stored.asked = nil
		lists := removals.lists
		if run == 3 {
			// The session went on: its records are compared again.
			f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, domain.RecordedItem{ID: "n5", Turn: "t9", AtMs: collectorDay(24), Folder: "/work/app", Branch: "main"})
		}
		result := f.run(t)
		// The server is asked about the session, its report and whether it
		// was removed, only when the records read are not those of the run
		// that held it back last: a run with nothing new asks nothing.
		asked, listed := "with-commit", 1
		if run == 1 || run == 2 {
			asked, listed = "", 0
		}
		if result.Protected != 1 || result.Stored != 0 || len(f.remote.uploads) != 0 || len(f.content.docs) != 0 || strings.Join(stored.asked, ",") != asked || removals.lists-lists != listed {
			t.Fatalf("run %d: %+v uploads=%d docs=%d asked=%v removal lists=%d", run, result, len(f.remote.uploads), len(f.content.docs), stored.asked, removals.lists-lists)
		}
		if f.state.state.LastRun.Protected != 1 || f.state.state.LastRun.Error != "" {
			t.Fatalf("run %d: last run %+v", run, f.state.state.LastRun)
		}
		if got := f.state.state.Sessions["claude/with-commit"]; got.Sent != remembered.Sent || got.ContentKey != remembered.ContentKey || got.HeldBack == "" {
			t.Fatalf("run %d: the memory of what was sent changed: %+v", run, got)
		}
	}
	// The same outcome is logged once, marked as automatic.
	record := records.records[domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}]
	protectedLines := 0
	for _, entry := range record.Log {
		if entry.Report == domain.SegmentPushProtected {
			protectedLines++
			if !entry.Automatic || entry.Lacking.Records != 3 {
				t.Fatalf("log line: %+v", entry)
			}
		}
	}
	if protectedLines != 1 {
		t.Fatalf("%d protected lines in %+v", protectedLines, record.Log)
	}
}

// guardItems are records of one working folder, each at the time its name
// gives: m at m-number seconds, f a little after m7, n and o later, e
// before m1.
func guardItems(ids ...string) []domain.RecordedItem {
	out := make([]domain.RecordedItem, 0, len(ids))
	for _, id := range ids {
		number, _ := strconv.Atoi(id[1:])
		base := map[byte]int64{'e': 0, 'm': 1000, 'f': 7500, 'o': 15000, 'n': 20000}[id[0]]
		out = append(out, domain.RecordedItem{ID: id, Turn: "t1", AtMs: base + int64(number)*1000, Folder: "/work/app", Branch: "main"})
	}
	return out
}

// guardForkFixture holds two sessions: orig, and fork, whose file begins
// with copies of orig's first six records. orig wrote m7 before fork wrote
// anything, so orig started first and owns all ten of its records.
func guardForkFixture(remote *segmentRemoteFake, stored *storedRemoteFake, records *guardRecordsFake) (*SegmentUploadService, *segmentSourceFake) {
	service, _ := guardFixture(remote, stored, records)
	claude := service.reports.sources[0].(*segmentSourceFake)
	claude.batch.Sessions = []domain.RecordedSession{
		{Provider: domain.ProviderClaude, ID: "orig", Scope: domain.SessionScopeFolder, Items: guardItems("m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9", "m10")},
		{Provider: domain.ProviderClaude, ID: "fork", Scope: domain.SessionScopeFolder, Items: guardItems("m1", "m2", "m3", "m4", "m5", "m6", "f1", "f2")},
	}
	return service, claude
}

// The copy under .cxt/sessions is the report this computer last sent, not
// necessarily the one the server holds: another computer or clone of the
// same account may have uploaded the session since. The server's report is
// read, and it decides.
func TestSegmentUploadReadsTheServersReportWhenItIsNotTheCopy(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{uploads: remote}
	records := &guardRecordsFake{}
	service, _ := guardFixture(remote, stored, records)
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	if _, err := service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{key}); err != nil {
		t.Fatal(err)
	}
	// Another computer's report of the same session: three records more,
	// which this computer never had.
	other := remote.uploads[0].Body
	other.Records = 6
	other.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "x1", Last: "x3", FirstOrdinal: 3, LastOrdinal: 5,
		StartedAt: "2031-01-02T08:00:00Z", EndedAt: "2031-01-02T08:30:00Z"}}
	stored.held = map[string]domain.AnchoredSessionStored{"with-commit": {Revision: 9, BodyHash: guardBodyHash(other), Body: other}}
	stored.asked, stored.lists, remote.uploads = nil, 0, nil
	result, err := service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{key})
	if err != nil || result.Protected != 1 || len(remote.uploads) != 0 || strings.Join(stored.asked, ",") != "with-commit" || stored.lists != 0 {
		t.Fatalf("another computer's report: %+v asked=%v lists=%d puts=%d err=%v", result, stored.asked, stored.lists, len(remote.uploads), err)
	}
	if lacking := result.Sessions[0].Lacking; lacking == nil || lacking.Records != 3 || lacking.From != "2031-01-02T08:00:00Z" || result.Sessions[0].Revision != 9 {
		t.Fatalf("protected session: %+v", result.Sessions[0])
	}
}

// The incident with a fork: orig's file is begun anew keeping only its last
// two records. fork's copies of m1..m6 then belong to fork, but m7 and m8
// are in no file: orig is not replaced, though one end of its range moved
// into fork's file and the other is still read.
func TestSegmentUploadDoesNotTakeARangeWhoseEndMovedToAnotherSessionAsHeld(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{uploads: remote}
	records := &guardRecordsFake{}
	service, claude := guardForkFixture(remote, stored, records)
	if result, err := service.PushSegments(context.Background(), "/work/app"); err != nil || result.Stored != 2 || remote.uploads[0].SessionID != "orig" || remote.uploads[0].Body.Records != 10 {
		t.Fatalf("first push: %+v err=%v", result, err)
	}
	claude.batch.Sessions[0].Items = guardItems("m9", "m10", "n1")
	remote.uploads = remote.uploads[:2:2]
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Protected != 1 {
		t.Fatalf("after the file was begun anew: %+v err=%v", result, err)
	}
	for _, upload := range remote.uploads[2:] {
		if upload.SessionID == "orig" {
			t.Fatalf("orig was replaced with %d records", upload.Body.Records)
		}
	}
	for _, session := range result.Sessions {
		if session.ID == "orig" && (session.State != domain.SegmentPushProtected || session.Lacking == nil || session.Lacking.Records != 8) {
			t.Fatalf("orig: %+v", session)
		}
	}
}

// fork is removed from the server, and orig's file lost m1..m6, which only
// fork's file still holds: they would be in no report on the server.
func TestSegmentUploadDoesNotDropRecordsThatOnlyARemovedSessionHolds(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{uploads: remote}
	service, claude := guardForkFixture(remote, stored, &guardRecordsFake{})
	removals := &removalRemoteFake{}
	service.WithRemovals(removals)
	if _, err := service.PushSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "fork", ByYou: true}}
	claude.batch.Sessions[0].Items = guardItems("m7", "m8", "m9", "m10")
	remote.uploads = remote.uploads[:2:2]
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Protected != 1 || result.Removed != 1 || len(remote.uploads) != 2 {
		t.Fatalf("fork removed: %+v puts=%d err=%v", result, len(remote.uploads)-2, err)
	}
	for _, session := range result.Sessions {
		if session.ID == "orig" && (session.Lacking == nil || session.Lacking.Records != 6) {
			t.Fatalf("orig: %+v", session)
		}
	}
}

// Records that now belong to another session are kept on the server only
// when that session is sent too. Here they moved to e, a session that
// started earlier and whose file is read now; orig's file still holds them
// as copies.
func TestSegmentUploadCountsRecordsOfASessionItDoesNotSend(t *testing.T) {
	setup := func() (*SegmentUploadService, *segmentRemoteFake, *removalRemoteFake, *segmentSourceFake) {
		remote := &segmentRemoteFake{}
		stored := &storedRemoteFake{uploads: remote}
		service, _ := guardFixture(remote, stored, &guardRecordsFake{})
		removals := &removalRemoteFake{}
		service.WithRemovals(removals)
		claude := service.reports.sources[0].(*segmentSourceFake)
		claude.batch.Sessions = []domain.RecordedSession{{Provider: domain.ProviderClaude, ID: "orig", Scope: domain.SessionScopeFolder, Items: guardItems("e1", "e2", "e3", "o1", "o2")}}
		if result, err := service.PushSegments(context.Background(), "/work/app"); err != nil || result.Stored != 1 {
			t.Fatalf("first push: %+v err=%v", result, err)
		}
		claude.batch.Sessions = append(claude.batch.Sessions, domain.RecordedSession{Provider: domain.ProviderClaude, ID: "earlier", Scope: domain.SessionScopeFolder, Items: guardItems("e1", "e2", "e3")})
		return service, remote, removals, claude
	}
	sentOrig := func(remote *segmentRemoteFake) bool {
		for _, upload := range remote.uploads[1:] {
			if upload.SessionID == "orig" {
				return true
			}
		}
		return false
	}
	// Both are sent: the records moved, and nothing is lost.
	service, remote, _, _ := setup()
	if result, err := service.PushSegments(context.Background(), "/work/app"); err != nil || result.Protected != 0 || !sentOrig(remote) {
		t.Fatalf("both sent: %+v err=%v", result, err)
	}
	// The session they would belong to is removed from the server, so they
	// stay orig's: orig is sent with all five, and nothing is held back.
	service, remote, removals, _ := setup()
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "earlier", ByYou: true}}
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Protected != 0 || result.Removed != 1 || !sentOrig(remote) || remote.uploads[len(remote.uploads)-1].Body.Records != 5 {
		t.Fatalf("the owner removed: %+v err=%v", result, err)
	}
	// A push of orig alone does not send them: earlier is not sent.
	service, remote, _, _ = setup()
	result, err = service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{{Provider: domain.ProviderClaude, SessionID: "orig"}})
	if err != nil || result.Protected != 1 || sentOrig(remote) {
		t.Fatalf("orig named alone: %+v err=%v", result, err)
	}
	for _, session := range result.Sessions {
		if session.ID == "orig" && (session.Lacking == nil || session.Lacking.Records != 3 || session.Lacking.Held != 3 || !reflect.DeepEqual(session.Lacking.Sessions, []string{"claude earlier"}) ||
			!strings.Contains(session.Reason, "now belong to claude earlier, which this run does not send") ||
			domain.RecordsLackingFix(domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "orig"}, *session.Lacking) != "cxt segments push") {
			t.Fatalf("orig named alone: %+v", session)
		}
	}
}

// resend sends the copy for a server that lost the session. Over a report
// the server holds with records the copy does not have, as one another
// computer uploaded since, it sends nothing unless --drop-missing is given.
func TestResendDoesNotSendTheCopyOverANewerReport(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{uploads: remote}
	records := &guardRecordsFake{}
	service, _ := guardFixture(remote, stored, records)
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	if _, err := service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{key}); err != nil {
		t.Fatal(err)
	}
	// The copy as resend reads it, without a conversation.
	copied := *records.records[key].Report
	copied.Content = nil
	records.records[key].Report = &copied
	// The server still holds the copy: it is sent again. What it leaves out
	// between the ends of its ranges stays known.
	line := &records.records[key].Log[len(records.records[key].Log)-1]
	line.ReportHash, line.LeftOut = domain.Fingerprint(copied), []string{"copy1"}
	remote.uploads = remote.uploads[:1:1]
	if result, err := service.ResendSession(context.Background(), "/work/app", key); err != nil || result.Protected != 0 || len(remote.uploads) != 2 {
		t.Fatalf("over the same report: %+v puts=%d err=%v", result, len(remote.uploads), err)
	}
	if entry := records.last("with-commit"); entry.Action != "sent again from the copy" || !reflect.DeepEqual(entry.LeftOut, []string{"copy1"}) {
		t.Fatalf("log line: %+v", entry)
	}
	// Another computer uploaded the session with three more records.
	if copied.Records != 3 || copied.Uncommitted != nil {
		t.Fatalf("the copy: %+v", copied)
	}
	newer := copied
	newer.Records = 6
	newer.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "x1", Last: "x3", FirstOrdinal: 3, LastOrdinal: 5, StartedAt: "2031-01-02T08:00:00Z", EndedAt: "2031-01-02T08:30:00Z"}}
	stored.held = map[string]domain.AnchoredSessionStored{"with-commit": {Revision: 9, BodyHash: "sha256:newer", Body: newer}}
	remote.uploads = nil
	result, err := service.ResendSession(context.Background(), "/work/app", key)
	if err != nil || result.Protected != 1 || len(remote.uploads) != 0 || result.Sessions[0].State != domain.SegmentPushProtected || result.Sessions[0].Lacking.Records != 3 ||
		!strings.Contains(result.Sessions[0].Reason, "cxt segments resend claude with-commit --drop-missing") {
		t.Fatalf("over a newer report: %+v puts=%d err=%v", result, len(remote.uploads), err)
	}
	if entry := records.last("with-commit"); entry.Action != "not sent again from the copy" || entry.Lacking.Records != 3 || entry.Revision != 9 {
		t.Fatalf("log line: %+v", entry)
	}
	// Asked for, the copy replaces it, and what that drops is said.
	result, err = service.ResendSessionDroppingMissing(context.Background(), "/work/app", key)
	if err != nil || result.Protected != 0 || len(remote.uploads) != 1 || result.Sessions[0].Lacking == nil || result.Sessions[0].Lacking.Records != 3 {
		t.Fatalf("with --drop-missing: %+v puts=%d err=%v", result, len(remote.uploads), err)
	}
	if entry := records.last("with-commit"); entry.Lacking.Records != 3 || !strings.Contains(entry.Reason, "replaced as asked, dropping 3 records") {
		t.Fatalf("log line of the replacement: %+v", entry)
	}
	// A server that cannot be read stops the resend before anything is sent.
	stored.err, remote.uploads = segmentUploadStatus(503), nil
	if _, err := service.ResendSession(context.Background(), "/work/app", key); err == nil || !strings.Contains(err.Error(), "could not be read to compare it with the copy") || len(remote.uploads) != 0 {
		t.Fatalf("the server could not be read: %v puts=%d", err, len(remote.uploads))
	}
}

// guardServer is the server as an upload leaves it: a report is held only
// once a PUT of it succeeded. refuse answers a session's PUT with an error.
type guardServer struct {
	held   map[string]domain.AnchoredSessionStored
	refuse map[string]error
}

func newGuardServer(remote *segmentRemoteFake, stored *storedRemoteFake) *guardServer {
	server := &guardServer{held: map[string]domain.AnchoredSessionStored{}, refuse: map[string]error{}}
	stored.held = server.held
	remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if err := server.refuse[upload.SessionID]; err != nil {
			return domain.AnchoredSessionReceipt{}, err
		}
		revision := server.held[upload.SessionID].Revision + 1
		server.held[upload.SessionID] = domain.AnchoredSessionStored{Revision: revision, BodyHash: guardBodyHash(upload.Body), Body: upload.Body}
		return domain.AnchoredSessionReceipt{Revision: revision, BodyHash: guardBodyHash(upload.Body), Changed: true}, nil
	}
	return server
}

// ends names the first and last record of each range of a session's report
// on the server.
func (g *guardServer) ends(id string) string {
	stored, ok := g.held[id]
	if !ok {
		return "none"
	}
	var out []string
	for _, segment := range stored.Body.Segments {
		out = append(out, segment.First+".."+segment.Last)
	}
	if stored.Body.Uncommitted != nil {
		out = append(out, stored.Body.Uncommitted.First+".."+stored.Body.Uncommitted.Last)
	}
	return strconv.Itoa(stored.Body.Records) + " " + strings.Join(out, ",")
}

func guardSession(id string, items ...string) domain.RecordedSession {
	return domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder, Items: guardItems(items...)}
}

// orig's first three records now belong to earlier, which started first and
// is sent in the same run before orig. When the server does not store
// earlier's report, they are in no report the run leaves on the server:
// orig is held back, whatever kept earlier out, and goes up once earlier is
// stored. When the server refused earlier for a reason another upload meets
// again, as a report too large, the only fix said is the one that gives the
// records up; otherwise there is none of orig's own, since earlier is put
// right first.
func TestSegmentUploadHoldsBackRecordsWhoseOwnerTheServerDidNotStore(t *testing.T) {
	cases := map[string]func(server *guardServer){
		"refused":   func(server *guardServer) { server.refuse["earlier"] = segmentUploadStatus(422) },
		"too large": func(server *guardServer) { server.refuse["earlier"] = segmentUploadStatus(413) },
		"kept":      func(server *guardServer) { server.refuse["earlier"] = segmentUploadCoded{409, "conversation_kept"} },
		"part gone": func(server *guardServer) { server.refuse["earlier"] = segmentUploadCoded{422, "content_not_held"} },
		"held back": func(server *guardServer) {
			server.held["earlier"] = domain.AnchoredSessionStored{Revision: 4, BodyHash: "sha256:earlier", Body: domain.AnchoredSessionBody{RuleVersion: 1, Records: 1,
				Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "lost", Last: "lost", FirstOrdinal: 0, LastOrdinal: 0}}}}
		},
	}
	forGood := map[string]bool{"refused": true, "too large": true}
	for name, outcome := range cases {
		remote := &segmentRemoteFake{}
		stored := &storedRemoteFake{}
		server := newGuardServer(remote, stored)
		service, _ := guardFixture(remote, stored, &guardRecordsFake{})
		claude := service.reports.sources[0].(*segmentSourceFake)
		claude.batch.Sessions = []domain.RecordedSession{guardSession("orig", "e1", "e2", "e3", "o1", "o2")}
		if _, err := service.PushSegments(context.Background(), "/work/app"); err != nil || server.ends("orig") != "5 e1..o2" {
			t.Fatalf("%s: first push: %s err=%v", name, server.ends("orig"), err)
		}
		claude.batch.Sessions = append(claude.batch.Sessions, guardSession("earlier", "e1", "e2", "e3"))
		outcome(server)
		result, err := service.PushSegments(context.Background(), "/work/app")
		if err != nil || result.Protected == 0 || server.ends("orig") != "5 e1..o2" {
			t.Fatalf("%s: %+v err=%v; the server holds orig as %s", name, result, err, server.ends("orig"))
		}
		var orig domain.SegmentPushSession
		for _, session := range result.Sessions {
			if session.ID == "orig" {
				orig = session
			}
		}
		key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "orig"}
		if orig.State != domain.SegmentPushProtected || orig.Lacking == nil || orig.Lacking.Records != 3 || orig.Lacking.Held != 3 || orig.Lacking.Sessions != nil {
			t.Fatalf("%s: orig: %+v lacking %+v", name, orig, orig.Lacking)
		}
		if forGood[name] {
			if !reflect.DeepEqual(orig.Lacking.Refused, []string{"claude earlier"}) || orig.Lacking.Unstored != nil ||
				!strings.Contains(orig.Reason, "now belong to claude earlier, whose report the server refused in this run for a reason another upload meets again") ||
				strings.Contains(orig.Reason, "Once the server stores") || domain.RecordsLackingFix(key, *orig.Lacking) != domain.DropMissingCommand(key) {
				t.Fatalf("%s: orig: %+v lacking %+v", name, orig, orig.Lacking)
			}
		} else if !reflect.DeepEqual(orig.Lacking.Unstored, []string{"claude earlier"}) || orig.Lacking.Refused != nil ||
			!strings.Contains(orig.Reason, "now belong to claude earlier, which the server did not store in this run") ||
			!strings.Contains(orig.Reason, "Once the server stores claude earlier, the next upload keeps them on the server with it") ||
			domain.RecordsLackingFix(key, *orig.Lacking) != "" {
			t.Fatalf("%s: orig: %+v lacking %+v", name, orig, orig.Lacking)
		}
		// earlier is stored: orig goes up without them, and they are in
		// earlier's report.
		delete(server.refuse, "earlier")
		delete(server.held, "earlier")
		if result, err := service.PushSegments(context.Background(), "/work/app"); err != nil || result.Protected != 0 || server.ends("orig") != "2 o1..o2" || server.ends("earlier") != "3 e1..e3" {
			t.Fatalf("%s: once earlier is stored: %+v err=%v orig=%s earlier=%s", name, result, err, server.ends("orig"), server.ends("earlier"))
		}
	}
}

// A fork that took over the original's history is removed from the server
// as a throwaway, and the original goes on. The records stay the
// original's, whose report is sent: nothing is held back, and none of them
// leaves the server. Once the fork is allowed again they are its own again,
// and both reports go up.
func TestSegmentUploadGivesARemovedSessionsRecordsToTheSessionThatIsSent(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{}
	server := newGuardServer(remote, stored)
	service, _ := guardFixture(remote, stored, &guardRecordsFake{})
	removals := &removalRemoteFake{}
	service.WithRemovals(removals)
	claude := service.reports.sources[0].(*segmentSourceFake)
	claude.batch.Sessions = []domain.RecordedSession{guardSession("S", "m1", "m2", "m3", "m4", "m5")}
	if _, err := service.PushSegments(context.Background(), "/work/app"); err != nil || server.ends("S") != "5 m1..m5" {
		t.Fatalf("first push: %s err=%v", server.ends("S"), err)
	}
	// F forked S and worked first (f1); then S went on (o1), so F started
	// first and would own m1..m5. F is removed.
	claude.batch.Sessions = []domain.RecordedSession{guardSession("S", "m1", "m2", "m3", "m4", "m5", "o1"), guardSession("F", "m1", "m2", "m3", "m4", "m5", "f1")}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "F", ByYou: true}}
	for run := 0; run < 2; run++ {
		result, err := service.PushSegments(context.Background(), "/work/app")
		if err != nil || result.Protected != 0 || result.Removed != 1 || server.ends("S") != "6 m1..o1" || server.ends("F") != "none" {
			t.Fatalf("run %d with F removed: %+v err=%v S=%s F=%s", run, result, err, server.ends("S"), server.ends("F"))
		}
	}
	// F is allowed again: m1..m5 are F's, S keeps only o1, and nothing is
	// lost.
	removals.listed = nil
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Protected != 0 || server.ends("F") != "6 m1..f1" || server.ends("S") != "1 o1..o1" {
		t.Fatalf("F allowed again: %+v err=%v S=%s F=%s", result, err, server.ends("S"), server.ends("F"))
	}
}

// guardManySessions gives the fixture n more sessions, each of two records
// of its own.
func guardManySessions(claude *segmentSourceFake, n int) {
	for index := 0; index < n; index++ {
		id := "s" + strconv.Itoa(index)
		claude.batch.Sessions = append(claude.batch.Sessions, domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder,
			Items: []domain.RecordedItem{{ID: id + "-1", Turn: "t1", AtMs: int64(30000 + index*10), Folder: "/work/app", Branch: "main"}, {ID: id + "-2", Turn: "t1", AtMs: int64(30001 + index*10), Folder: "/work/app", Branch: "main"}}})
	}
}

// A run that sends many sessions reads one listing of the caller's reports
// after the first few, instead of one report each: the copies settle the
// sessions the server still holds as this computer last sent them, and a
// session the listing does not name has no report there to read.
func TestSegmentUploadReadsOneListingOnlyForARunOfManySessions(t *testing.T) {
	remote := &segmentRemoteFake{}
	stored := &storedRemoteFake{uploads: remote}
	records := &guardRecordsFake{}
	service, _ := guardFixture(remote, stored, records)
	claude := service.reports.sources[0].(*segmentSourceFake)
	guardManySessions(claude, 2*guardListingAfter)
	if _, err := service.PushSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	sessions := 2 + 2*guardListingAfter
	// No copies yet: the first few are read, then the listing, which names
	// none of the rest, so they are not read.
	if len(stored.asked) != guardListingAfter || stored.lists != 1 || len(remote.uploads) != sessions {
		t.Fatalf("first push: asked=%d lists=%d uploads=%d", len(stored.asked), stored.lists, len(remote.uploads))
	}
	// Every session went on: the first few are read, the rest are settled
	// by their copies.
	for index := range claude.batch.Sessions {
		session := &claude.batch.Sessions[index]
		session.Items = append(session.Items, domain.RecordedItem{ID: session.ID + "-more", Turn: "t9", AtMs: 90000 + int64(index), Folder: "/work/app", Branch: "main"})
	}
	stored.asked, stored.lists = nil, 0
	result, err := service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Protected != 0 || len(stored.asked) != guardListingAfter || stored.lists != 1 || len(remote.uploads) != 2*sessions {
		t.Fatalf("every session went on: %+v asked=%d lists=%d uploads=%d err=%v", result, len(stored.asked), stored.lists, len(remote.uploads), err)
	}
	// Another computer uploaded one of the later sessions with more records:
	// the listing gives another hash, so that report is read, and decides.
	other := remote.uploads[len(remote.uploads)-1]
	body := other.Body
	body.Records++
	body.Uncommitted = &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "x1", Last: "x1", FirstOrdinal: body.Records - 1, LastOrdinal: body.Records - 1, StartedAt: "2031-01-02T08:00:00Z"}}
	stored.held = map[string]domain.AnchoredSessionStored{other.SessionID: {Revision: 9, BodyHash: guardBodyHash(body), Body: body}}
	stored.asked, stored.lists = nil, 0
	result, err = service.PushSegments(context.Background(), "/work/app")
	if err != nil || result.Protected != 1 || len(stored.asked) != guardListingAfter+1 || stored.asked[len(stored.asked)-1] != other.SessionID || stored.lists != 1 {
		t.Fatalf("another computer's report of %s: %+v asked=%v lists=%d err=%v", other.SessionID, result, stored.asked, stored.lists, err)
	}
}

// The collector does the same: the original keeps the records of a removed
// fork, and once it was sent with them a run with nothing new sends nothing.
// It reads the removed sessions in such a run, since only they say whose the
// records are; a run of sessions that hold no copies does not.
func TestCollectorGivesARemovedSessionsRecordsToTheSessionThatIsSent(t *testing.T) {
	f := newCollectorFixture(t)
	held := map[string]domain.AnchoredSessionStored{}
	stored := &storedRemoteFake{held: held}
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		revision := held[upload.SessionID].Revision + 1
		held[upload.SessionID] = domain.AnchoredSessionStored{Revision: revision, BodyHash: guardBodyHash(upload.Body), Body: upload.Body}
		return domain.AnchoredSessionReceipt{Revision: revision, BodyHash: guardBodyHash(upload.Body), Changed: true}, nil
	}
	removals := &removalRemoteFake{}
	f.service.WithRecordGuard(stored).WithUploadRecords(&guardRecordsFake{}, func() time.Time { return f.now }).WithRemovals(removals)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	item := func(id string, second int) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: "t-" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	shared := []domain.RecordedItem{item("m1", 20), item("m2", 21), item("m3", 22)}
	f.claude.batch.Sessions = []domain.RecordedSession{{Provider: domain.ProviderClaude, ID: "S", Scope: domain.SessionScopeFolder, Items: shared}}
	if first := f.run(t); first.Stored != 1 {
		t.Fatalf("first run: %+v", first)
	}
	lists := removals.lists
	if quiet := f.run(t); quiet.Unchanged != 1 || removals.lists != lists {
		t.Fatalf("nothing new without copies: %+v lists=%d", quiet, removals.lists-lists)
	}
	f.claude.batch.Sessions = []domain.RecordedSession{
		{Provider: domain.ProviderClaude, ID: "S", Scope: domain.SessionScopeFolder, Items: append(append([]domain.RecordedItem{}, shared...), item("o1", 40))},
		{Provider: domain.ProviderClaude, ID: "F", Scope: domain.SessionScopeFolder, Items: append(append([]domain.RecordedItem{}, shared...), item("f1", 30))},
	}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "F", ByYou: true}}
	stored.asked = nil
	if second := f.run(t); second.Protected != 0 || second.Stored != 1 || second.Removed != 1 || held["S"].Body.Records != 4 || strings.Join(stored.asked, ",") != "S" {
		t.Fatalf("F removed: %+v S holds %d records, reports read %v", second, held["S"].Body.Records, stored.asked)
	}
	// Nothing new: S was last sent with these very records, so its report
	// is not read again. F's files are still read, and a removed session is
	// forgotten, so the run asks which sessions are removed, as for any.
	lists = removals.lists
	stored.asked = nil
	if quiet := f.run(t); quiet.Protected != 0 || quiet.Unchanged != 1 || len(f.remote.uploads) != 0 || removals.lists != lists+1 || len(stored.asked) != 0 {
		t.Fatalf("nothing new: %+v uploads=%d lists=%d reports read %v", quiet, len(f.remote.uploads), removals.lists-lists, stored.asked)
	}
}

// guardDocs lists what the conversation documents uploaded for a session
// say, in order: two events for each record, its name and a or b.
func guardDocs(content *segmentContentRemoteFake, id string) string {
	var out []string
	for _, doc := range content.docs {
		if doc.Envelope.SessionOriginID != id {
			continue
		}
		for _, event := range doc.Events {
			out = append(out, event.Blocks[0].Text)
		}
	}
	return strings.Join(out, " ")
}

// Removing a session keeps its records off the server, also when another
// session's files hold copies of them, as a fork's or a resumed session's
// file holds the earlier conversation: they go into no other session's
// report or conversation, unless the report the server holds of that other
// session holds them already. Here none does, so after the removal every
// other session goes up as it did before, and nothing is held back. That
// holds whoever started first: also when the removed session went on after
// its fork worked, or its file was begun anew or deleted, and the fork
// would own the history it copied.
func TestSegmentUploadNeverSendsARemovedSessionsRecordsUnderAnotherSession(t *testing.T) {
	cases := []struct {
		name     string
		sessions []domain.RecordedSession
		removed  string
		// then is what the sessions hold after the removal.
		then []domain.RecordedSession
		// fileGone says that the removed session's file is gone then, so
		// the run does not come to it.
		fileGone bool
		// onlyCopy says that only the copy under .cxt/sessions of the
		// removed session's last report still names its records: its file
		// no longer holds them. Otherwise the run is also made with no
		// copies kept, as in a fresh clone, and the files alone decide.
		onlyCopy bool
		// want is each kept session's report on the server and its
		// conversation, once the removal is followed by a push.
		want map[string][2]string
	}{
		{name: "the removed session goes on after its fork worked",
			sessions: []domain.RecordedSession{guardSession("S", "m1", "m2", "m3", "m4", "m5")},
			removed:  "S",
			then:     []domain.RecordedSession{guardSession("S", "m1", "m2", "m3", "m4", "m5", "o1"), guardSession("F", "m1", "m2", "m3", "m4", "m5", "f1")},
			want:     map[string][2]string{"F": {"1 f1..f1", "f1a f1b"}}},
		{name: "the removed session's file begun anew",
			sessions: []domain.RecordedSession{guardSession("S", "m1", "m2", "m3", "m4", "m5"), guardSession("F", "m1", "m2", "m3", "m4", "m5", "f1")},
			removed:  "S",
			then:     []domain.RecordedSession{guardSession("S", "o1"), guardSession("F", "m1", "m2", "m3", "m4", "m5", "f1")},
			onlyCopy: true,
			want:     map[string][2]string{"F": {"1 f1..f1", "f1a f1b"}}},
		{name: "a fork of part of a removed session, whose file was deleted",
			sessions: []domain.RecordedSession{guardSession("S", "m1", "m2", "m3", "m4", "m5"), guardSession("F", "m1", "m2", "m3", "f1")},
			removed:  "S",
			then:     []domain.RecordedSession{guardSession("F", "m1", "m2", "m3", "f1")},
			fileGone: true, onlyCopy: true,
			want: map[string][2]string{"F": {"1 f1..f1", "f1a f1b"}}},
		{name: "the removed session's file deleted",
			sessions: []domain.RecordedSession{guardSession("S", "m1", "m2", "m3", "m4", "m5"), guardSession("F", "m1", "m2", "m3", "m4", "m5", "f1")},
			removed:  "S",
			then:     []domain.RecordedSession{guardSession("F", "m1", "m2", "m3", "m4", "m5", "f1")},
			fileGone: true, onlyCopy: true,
			want: map[string][2]string{"F": {"1 f1..f1", "f1a f1b"}}},
		{name: "the original removed, its fork kept",
			sessions: []domain.RecordedSession{guardSession("orig", "m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9", "m10"), guardSession("fork", "m1", "m2", "m3", "m4", "m5", "m6", "f1", "f2")},
			removed:  "orig",
			want:     map[string][2]string{"fork": {"2 f1..f2", "f1a f1b f2a f2b"}}},
		{name: "a fork removed, a session forked from it kept",
			sessions: []domain.RecordedSession{guardSession("orig", "m1", "m2", "m3", "m4", "m5", "m6", "m7"), guardSession("F", "m1", "m2", "m3", "f1", "f2", "f3"),
				guardSession("G", "m1", "m2", "m3", "f1", "f2", "f3", "n1")},
			removed: "F",
			want:    map[string][2]string{"orig": {"7 m1..m7", "m1a m1b m2a m2b m3a m3b m4a m4b m5a m5b m6a m6b m7a m7b"}, "G": {"1 n1..n1", "n1a n1b"}}},
		{name: "a session removed, the session resumed from it goes on",
			sessions: []domain.RecordedSession{guardSession("S1", "m1", "m2", "m3", "m4", "m5"), guardSession("S2", "m1", "m2", "m3", "m4", "m5", "o1", "o2")},
			removed:  "S1",
			then:     []domain.RecordedSession{guardSession("S1", "m1", "m2", "m3", "m4", "m5"), guardSession("S2", "m1", "m2", "m3", "m4", "m5", "o1", "o2", "o3")},
			want:     map[string][2]string{"S2": {"3 o1..o3", "o1a o1b o2a o2b o3a o3b"}}},
	}
	for _, c := range cases {
		for _, variant := range []struct{ by, fresh bool }{{true, false}, {false, false}, {true, true}} {
			by := variant.by
			if variant.fresh && c.onlyCopy {
				continue
			}
			remote := &segmentRemoteFake{}
			stored := &storedRemoteFake{}
			server := newGuardServer(remote, stored)
			records := &guardRecordsFake{}
			service, content := guardFixture(remote, stored, records)
			removals := &removalRemoteFake{}
			service.WithRemovals(removals)
			claude := service.reports.sources[0].(*segmentSourceFake)
			claude.batch.Sessions = c.sessions
			if _, err := service.PushSegments(context.Background(), "/work/app"); err != nil {
				t.Fatal(err)
			}
			if variant.fresh {
				records.records = nil
			}
			// Removed by the member it belongs to, or by a maintainer.
			removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: c.removed, ByYou: by}}
			delete(server.held, c.removed)
			if c.then != nil {
				claude.batch.Sessions = c.then
			}
			content.docs = nil
			result, err := service.PushSegments(context.Background(), "/work/app")
			removedSent := 1
			if c.fileGone {
				removedSent = 0
			}
			if err != nil || result.Protected != 0 || result.Removed != removedSent {
				t.Fatalf("%s (by you %v): %+v err=%v", c.name, by, result, err)
			}
			for id, want := range c.want {
				if got := server.ends(id); got != want[0] {
					t.Fatalf("%s (by you %v): the server holds %s as %s, want %s", c.name, by, id, got, want[0])
				}
				if got := guardDocs(content, id); got != want[1] {
					t.Fatalf("%s (by you %v): the conversation of %s sent: %s, want %s", c.name, by, id, got, want[1])
				}
			}
			if docs := guardDocs(content, c.removed); docs != "" || server.ends(c.removed) != "none" {
				t.Fatalf("%s (by you %v): the removed session went up: %s %s", c.name, by, server.ends(c.removed), docs)
			}
		}
	}
}

// The collector does the same: a session a maintainer removed stays off the
// server when the session resumed from it goes on, though its records are
// read again in that session's file.
func TestCollectorNeverSendsARemovedSessionsRecordsUnderAnotherSession(t *testing.T) {
	f := newCollectorFixture(t)
	held := map[string]domain.AnchoredSessionStored{}
	stored := &storedRemoteFake{held: held}
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		revision := held[upload.SessionID].Revision + 1
		held[upload.SessionID] = domain.AnchoredSessionStored{Revision: revision, BodyHash: guardBodyHash(upload.Body), Body: upload.Body}
		return domain.AnchoredSessionReceipt{Revision: revision, BodyHash: guardBodyHash(upload.Body), Changed: true}, nil
	}
	removals := &removalRemoteFake{}
	f.service.WithRecordGuard(stored).WithUploadRecords(&guardRecordsFake{}, func() time.Time { return f.now }).WithRemovals(removals)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	item := func(id string, second int) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: "t-" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	secret := []domain.RecordedItem{item("secret1", 20), item("secret2", 21), item("secret3", 22)}
	f.claude.batch.Sessions = []domain.RecordedSession{{Provider: domain.ProviderClaude, ID: "S1", Scope: domain.SessionScopeFolder, Items: secret}}
	if first := f.run(t); first.Stored != 1 {
		t.Fatalf("first run: %+v", first)
	}
	f.claude.batch.Sessions = append(f.claude.batch.Sessions, domain.RecordedSession{Provider: domain.ProviderClaude, ID: "S2", Scope: domain.SessionScopeFolder,
		Items: append(append([]domain.RecordedItem{}, secret...), item("o1", 40))})
	if second := f.run(t); second.Stored != 1 || held["S2"].Body.Records != 1 {
		t.Fatalf("S2 resumed S1: %+v S2 holds %d records", second, held["S2"].Body.Records)
	}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "S1", ByYou: false}}
	delete(held, "S1")
	f.claude.batch.Sessions[1].Items = append(f.claude.batch.Sessions[1].Items, item("o2", 41))
	result := f.run(t)
	if result.Protected != 0 || result.Stored != 1 || held["S2"].Body.Records != 2 || held["S2"].Body.Uncommitted == nil || held["S2"].Body.Uncommitted.First != "o1" ||
		guardDocs(f.content, "S2") != "o1a o1b o2a o2b" || guardDocs(f.content, "S1") != "" {
		t.Fatalf("S1 removed by a maintainer, S2 went on: %+v S2 holds %d records, conversation sent %q", result, held["S2"].Body.Records, guardDocs(f.content, "S2"))
	}
}

// guardAt is a record of one working folder at a time in milliseconds.
func guardAt(id string, ms int64) domain.RecordedItem {
	return domain.RecordedItem{ID: id, Turn: "t1", AtMs: ms, Folder: "/work/app", Branch: "main"}
}

func guardSessionOf(id string, items ...domain.RecordedItem) domain.RecordedSession {
	return domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder, Items: items}
}

// guardCollector is a collector whose server keeps what it is given, with
// removals and copies under .cxt/sessions, reading automatically from began.
func guardCollector(t *testing.T, began time.Time) (*collectorFixture, map[string]domain.AnchoredSessionStored, *storedRemoteFake, *removalRemoteFake, *guardRecordsFake) {
	f := newCollectorFixture(t)
	held := map[string]domain.AnchoredSessionStored{}
	stored := &storedRemoteFake{held: held}
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		revision := held[upload.SessionID].Revision + 1
		held[upload.SessionID] = domain.AnchoredSessionStored{Revision: revision, BodyHash: guardBodyHash(upload.Body), Body: upload.Body}
		return domain.AnchoredSessionReceipt{Revision: revision, BodyHash: guardBodyHash(upload.Body), Changed: true}, nil
	}
	removals := &removalRemoteFake{}
	records := &guardRecordsFake{}
	f.service.WithRecordGuard(stored).WithUploadRecords(records, func() time.Time { return f.now }).WithRemovals(removals)
	f.began(began)
	return f, held, stored, removals, records
}

// guardHeld names the first and last record of each range of a report.
func guardHeld(held map[string]domain.AnchoredSessionStored, id string) string {
	return (&guardServer{held: held}).ends(id)
}

// The collector keeps a removed session's records off the server when the
// fork that copied them started first: the removed session went on after
// the fork worked, as when its member keeps using it without knowing a
// maintainer removed it, or its file was deleted since.
func TestCollectorNeverSendsARemovedSessionsHistoryUnderAForkThatStartedFirst(t *testing.T) {
	f, held, stored, removals, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	item := func(id string, second int) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: "t-" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	secret := []domain.RecordedItem{item("secret1", 20), item("secret2", 21), item("secret3", 22)}
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("S", secret...)}
	if first := f.run(t); first.Stored != 1 {
		t.Fatalf("first run: %+v", first)
	}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "S", ByYou: false}}
	delete(held, "S")
	f.claude.batch.Sessions = append(f.claude.batch.Sessions, guardSessionOf("F", append(append([]domain.RecordedItem{}, secret...), item("f1", 30))...))
	if fork := f.run(t); fork.Stored != 1 || guardHeld(held, "F") != "1 f1..f1" || guardDocs(f.content, "F") != "f1a f1b" {
		t.Fatalf("the fork: %+v F=%s sent %q", fork, guardHeld(held, "F"), guardDocs(f.content, "F"))
	}
	// S goes on after f1: the fork would start first and own the secrets.
	f.claude.batch.Sessions[0].Items = append(append([]domain.RecordedItem{}, secret...), item("o1", 40))
	f.claude.batch.Sessions[1].Items = append(f.claude.batch.Sessions[1].Items, item("f2", 41))
	if result := f.run(t); result.Protected != 0 || guardHeld(held, "F") != "2 f1..f2" || guardDocs(f.content, "F") != "f1a f1b f2a f2b" || guardHeld(held, "S") != "none" {
		t.Fatalf("S went on: %+v F=%s sent %q", result, guardHeld(held, "F"), guardDocs(f.content, "F"))
	}
	// Nothing new: F was last sent without them, so its report is not read
	// again to know that it holds none of them.
	stored.asked = nil
	if quiet := f.run(t); quiet.Protected != 0 || quiet.Unchanged != 1 || len(f.remote.uploads) != 0 || len(stored.asked) != 0 {
		t.Fatalf("nothing new: %+v uploads=%d reports read %v", quiet, len(f.remote.uploads), stored.asked)
	}
	// S's file is deleted: only the copy under .cxt/sessions says the
	// secrets were S's.
	f.claude.batch.Sessions = f.claude.batch.Sessions[1:]
	f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, item("f3", 42))
	if result := f.run(t); result.Protected != 0 || guardHeld(held, "F") != "3 f1..f3" || guardDocs(f.content, "F") != "f1a f1b f2a f2b f3a f3b" {
		t.Fatalf("S's file deleted: %+v F=%s sent %q", result, guardHeld(held, "F"), guardDocs(f.content, "F"))
	}
}

// guardTakeBack is a session that took back a removed session's records,
// with another session's copies between its own records: K forks H and
// works first, so it owns h1; S's second fork G owns o1..o3. Each run, the
// one that takes them back and those after it with nothing changed, keeps
// the records in the report of the session that took them, and holds
// nothing back.
type guardTakeBack struct {
	name string
	// steps are the sessions of each run; removed is removed before the run
	// at index removedAt.
	steps     [][]domain.RecordedSession
	removed   string
	removedAt int
	// want is the report of each session named, after the last step and
	// after two runs more with nothing changed.
	want map[string]string
	// goesOn is what the session that took them back holds next, and then
	// the report it is sent with.
	goesOn []domain.RecordedSession
	then   map[string]string
}

func guardTakeBacks() []guardTakeBack {
	x1, h1, r1, k1, h2 := guardAt("x1", 1000), guardAt("h1", 2000), guardAt("r1", 3000), guardAt("k1", 4000), guardAt("h2", 5000)
	m1, m2, f1, o1, o2, o3, g1, s9 := guardAt("m1", 1000), guardAt("m2", 2000), guardAt("f1", 3000), guardAt("o1", 4000), guardAt("o2", 5000), guardAt("o3", 6000), guardAt("g1", 7000), guardAt("s9", 8000)
	return []guardTakeBack{
		{name: "a fork of the session that took them back works first",
			steps: [][]domain.RecordedSession{
				{guardSessionOf("R", x1)},
				{guardSessionOf("R", x1, r1), guardSessionOf("H", x1, h1)},
				{guardSessionOf("R", x1, r1), guardSessionOf("H", x1, h1, h2), guardSessionOf("K", x1, h1, k1)},
			},
			removed: "R", removedAt: 2,
			want:   map[string]string{"H": "2 x1..h2", "K": "2 h1..k1"},
			goesOn: []domain.RecordedSession{guardSessionOf("R", x1, r1), guardSessionOf("H", x1, h1, h2, guardAt("h3", 9000)), guardSessionOf("K", x1, h1, k1)},
			then:   map[string]string{"H": "3 x1..h3", "K": "2 h1..k1"}},
		{name: "two forks of the original, one removed",
			steps: [][]domain.RecordedSession{
				{guardSessionOf("S", m1, m2)},
				{guardSessionOf("S", m1, m2, o1, o2, o3), guardSessionOf("F", m1, m2, f1)},
				{guardSessionOf("S", m1, m2, o1, o2, o3, s9), guardSessionOf("F", m1, m2, f1), guardSessionOf("G", m1, m2, o1, o2, o3, g1)},
			},
			removed: "F", removedAt: 1,
			want:   map[string]string{"S": "3 m1..s9", "G": "4 o1..g1"},
			goesOn: []domain.RecordedSession{guardSessionOf("S", m1, m2, o1, o2, o3, s9, guardAt("s10", 9000)), guardSessionOf("F", m1, m2, f1), guardSessionOf("G", m1, m2, o1, o2, o3, g1)},
			then:   map[string]string{"S": "4 m1..s10", "G": "4 o1..g1"}},
		{name: "fewer copies between than records taken back",
			steps: [][]domain.RecordedSession{
				{guardSessionOf("S", m1, m2, guardAt("m3", 2500))},
				{guardSessionOf("S", m1, m2, guardAt("m3", 2500), o1, guardAt("o2", 6500)), guardSessionOf("F", m1, m2, guardAt("m3", 2500), f1)},
				{guardSessionOf("S", m1, m2, guardAt("m3", 2500), o1, guardAt("o2", 6500)), guardSessionOf("F", m1, m2, guardAt("m3", 2500), f1),
					guardSessionOf("G", m1, m2, guardAt("m3", 2500), o1, guardAt("g1", 6000))},
			},
			removed: "F", removedAt: 1,
			want: map[string]string{"S": "4 m1..o2", "G": "2 o1..g1"},
			goesOn: []domain.RecordedSession{guardSessionOf("S", m1, m2, guardAt("m3", 2500), o1, guardAt("o2", 6500), guardAt("o9", 9000)), guardSessionOf("F", m1, m2, guardAt("m3", 2500), f1),
				guardSessionOf("G", m1, m2, guardAt("m3", 2500), o1, guardAt("g1", 6000))},
			then: map[string]string{"S": "5 m1..o9", "G": "2 o1..g1"}},
		{name: "a record taken over moves back to the session that took them back",
			steps: [][]domain.RecordedSession{
				{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000)), guardSessionOf("B", guardAt("a1", 1000), guardAt("b1", 3000)),
					guardSessionOf("C", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("c1", 4000))},
				{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 5000)), guardSessionOf("B", guardAt("a1", 1000), guardAt("b1", 3000)),
					guardSessionOf("C", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("c1", 4000), guardAt("c2", 6000))},
				// D and E copy C's own records: C starts later, and a2 is A's
				// again, between the ends of the report A was sent with.
				{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 5000)), guardSessionOf("B", guardAt("a1", 1000), guardAt("b1", 3000)),
					guardSessionOf("C", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("c1", 4000), guardAt("c2", 6000)),
					guardSessionOf("D", guardAt("a1", 1000), guardAt("d1", 7000)),
					guardSessionOf("E", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("c1", 4000), guardAt("c2", 6000), guardAt("e1", 8000))},
			},
			removed: "B", removedAt: 1,
			want: map[string]string{"A": "3 a1..a3", "C": "2 c1..c2"},
			goesOn: []domain.RecordedSession{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 5000), guardAt("a4", 9000)),
				guardSessionOf("B", guardAt("a1", 1000), guardAt("b1", 3000)),
				guardSessionOf("C", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("c1", 4000), guardAt("c2", 6000)),
				guardSessionOf("D", guardAt("a1", 1000), guardAt("d1", 7000)),
				guardSessionOf("E", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("c1", 4000), guardAt("c2", 6000), guardAt("e1", 8000))},
			then: map[string]string{"A": "4 a1..a4", "C": "2 c1..c2"}},
		{name: "a fork without records of its own took over the history from the session removed later",
			steps: [][]domain.RecordedSession{
				{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000)), guardSessionOf("B", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("b1", 3000))},
				// B's file holds nothing A's does not but b1, which D copied:
				// B starts at b1, before A, and takes over a1 and a2.
				{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000)), guardSessionOf("B", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("b1", 3000)),
					guardSessionOf("C", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000), guardAt("c1", 5000)),
					guardSessionOf("D", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("b1", 3000), guardAt("d1", 6000))},
				// A is removed. Its last report held a3 alone: a1 and a2 were
				// B's then, and are C's now, which starts first. a3 is
				// withheld, between the ends of the report C is sent with,
				// and that report leaves it out in every run after.
				{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000), guardAt("a4", 7000)),
					guardSessionOf("B", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("b1", 3000), guardAt("b2", 9000)),
					guardSessionOf("C", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000), guardAt("c1", 5000)),
					guardSessionOf("D", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("b1", 3000), guardAt("d1", 6000)),
					guardSessionOf("E", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000), guardAt("e1", 8000))},
			},
			removed: "A", removedAt: 2,
			want: map[string]string{"B": "1 b2..b2", "C": "3 a1..c1", "D": "2 b1..d1", "E": "1 e1..e1"},
			goesOn: []domain.RecordedSession{guardSessionOf("A", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000), guardAt("a4", 7000)),
				guardSessionOf("B", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("b1", 3000), guardAt("b2", 9000), guardAt("b3", 10000)),
				guardSessionOf("C", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000), guardAt("c1", 5000)),
				guardSessionOf("D", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("b1", 3000), guardAt("d1", 6000)),
				guardSessionOf("E", guardAt("a1", 1000), guardAt("a2", 2000), guardAt("a3", 4000), guardAt("e1", 8000))},
			then: map[string]string{"B": "2 b2..b3", "C": "3 a1..c1", "D": "2 b1..d1", "E": "1 e1..e1"}},
		guardTakeBackOfEnds(),
	}
}

// guardTakeBackOfEnds is the history s1 took back from s2 in the run s2 is
// removed in. Then s2's records are all copied onward, and the records s1
// took back go to the forks that start first: s2's last report did not hold
// them, s1's did, so they are not withheld, and nothing of s1's report is
// lost.
func guardTakeBackOfEnds() guardTakeBack {
	r := func(numbers ...int) []domain.RecordedItem {
		out := make([]domain.RecordedItem, len(numbers))
		for index, number := range numbers {
			out[index] = guardAt("r"+strconv.Itoa(number), int64(number)*1000)
		}
		return out
	}
	first := []domain.RecordedSession{guardSessionOf("s2", r(1, 2, 3, 5, 9)...), guardSessionOf("s3", r(1, 2, 4, 6, 8, 11)...), guardSessionOf("s4", r(1, 2, 4, 7, 10)...),
		guardSessionOf("s5", r(1, 2, 12)...)}
	then := append([]domain.RecordedSession{guardSessionOf("s1", r(1, 2, 4, 7, 15)...)}, first...)
	then = append(then, guardSessionOf("s6", r(1, 2, 12, 13)...), guardSessionOf("s7", r(1, 2, 3, 5, 9, 14)...), guardSessionOf("s8", r(1, 2, 16)...))
	goesOn := append([]domain.RecordedSession{guardSessionOf("s1", r(1, 2, 4, 7, 15, 17)...)}, then[1:]...)
	return guardTakeBack{name: "the end of the report taken back moves to a fork that starts first",
		steps: [][]domain.RecordedSession{
			{guardSessionOf("s1", r(1, 2)...), guardSessionOf("s2", r(1, 2, 3)...)},
			append([]domain.RecordedSession{guardSessionOf("s1", r(1, 2, 4, 7)...)}, first...),
			then,
		},
		removed: "s2", removedAt: 1,
		want:   map[string]string{"s1": "1 r15..r15", "s3": "6 r1..r11", "s4": "2 r7..r10", "s7": "1 r14..r14"},
		goesOn: goesOn,
		then:   map[string]string{"s1": "2 r15..r17", "s3": "6 r1..r11", "s4": "2 r7..r10", "s7": "1 r14..r14"}}
}

func TestSegmentUploadKeepsWhatItTookBackFromARemovedSession(t *testing.T) {
	for _, c := range guardTakeBacks() {
		p := struct {
			remote *segmentRemoteFake
			stored *storedRemoteFake
		}{&segmentRemoteFake{}, &storedRemoteFake{}}
		server := newGuardServer(p.remote, p.stored)
		service, _ := guardFixture(p.remote, p.stored, &guardRecordsFake{})
		removals := &removalRemoteFake{}
		service.WithRemovals(removals)
		claude := service.reports.sources[0].(*segmentSourceFake)
		check := func(step string, want map[string]string) {
			t.Helper()
			result, err := service.PushSegments(context.Background(), "/work/app")
			if err != nil || result.Protected != 0 {
				t.Fatalf("%s, %s: %+v err=%v", c.name, step, result, err)
			}
			for id, ends := range want {
				if got := server.ends(id); got != ends {
					t.Fatalf("%s, %s: the server holds %s as %s, want %s", c.name, step, id, got, ends)
				}
			}
		}
		for index, sessions := range c.steps {
			if index == c.removedAt {
				removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: c.removed, ByYou: true}}
				delete(server.held, c.removed)
			}
			claude.batch.Sessions = sessions
			want := map[string]string{}
			if index == len(c.steps)-1 {
				want = c.want
			}
			check("step "+strconv.Itoa(index), want)
		}
		check("nothing changed", c.want)
		check("nothing changed again", c.want)
		claude.batch.Sessions = c.goesOn
		check("it goes on", c.then)
	}
}

func TestCollectorKeepsWhatItTookBackFromARemovedSession(t *testing.T) {
	for _, c := range guardTakeBacks() {
		f, held, _, removals, _ := guardCollector(t, time.Unix(0, 0).UTC())
		check := func(step string, want map[string]string) {
			t.Helper()
			result := f.run(t)
			if result.Protected != 0 {
				t.Fatalf("%s, %s: %+v", c.name, step, result)
			}
			for id, ends := range want {
				if got := guardHeld(held, id); got != ends {
					t.Fatalf("%s, %s: the server holds %s as %s, want %s", c.name, step, id, got, ends)
				}
			}
		}
		for index, sessions := range c.steps {
			if index == c.removedAt {
				removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: c.removed, ByYou: false}}
				delete(held, c.removed)
			}
			f.claude.batch.Sessions = sessions
			want := map[string]string{}
			if index == len(c.steps)-1 {
				want = c.want
			}
			check("step "+strconv.Itoa(index), want)
		}
		check("nothing changed", c.want)
		check("nothing changed again", c.want)
		f.claude.batch.Sessions = c.goesOn
		check("it goes on", c.then)
	}
}

// A record of a removed session that a session starting later took back
// from the report the server holds of it stays on the server whatever
// becomes of that session's upload: in the report it is stored with, or in
// the one the server keeps. A session sent before it, whose report built
// elsewhere holds the record too, is not held back waiting on it, which it
// would be in every run, as the session that took it back is always sent
// after it.
func TestSegmentUploadDoesNotWaitOnASessionLaterInTheRunThatTookARecordBack(t *testing.T) {
	stamp := func(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano) }
	// report is a report built on another computer, with its conversation.
	report := func(first, last string, from, to int64, records int) domain.AnchoredSessionStored {
		body := domain.AnchoredSessionBody{RuleVersion: 1, Records: records,
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: first, Last: last, FirstOrdinal: 0, LastOrdinal: records - 1, StartedAt: stamp(from), EndedAt: stamp(to)}},
			Content:     &domain.AnchoredContent{Events: 2 * records, Parts: []domain.AnchoredContentPart{{Doc: domain.ContentHash("sha256:" + first), Events: 2 * records}}}}
		return domain.AnchoredSessionStored{Revision: 1, BodyHash: guardBodyHash(body), Body: body}
	}
	k1, h1, x1, h2, r1, t1 := guardAt("k1", 500), guardAt("h1", 1000), guardAt("x1", 2000), guardAt("h2", 3000), guardAt("r1", 4000), guardAt("t1", 5000)
	// K starts first and owns k1, which H's file holds between h1 and h2;
	// x1 is the removed R's, and the report of H and the one of T, which
	// starts after H, hold it.
	sessions := []domain.RecordedSession{guardSessionOf("K", k1), guardSessionOf("H", h1, k1, x1, h2), guardSessionOf("R", x1, r1), guardSessionOf("T", x1, t1)}
	servers := func(held map[string]domain.AnchoredSessionStored) {
		held["K"] = report("k1", "k1", 500, 500, 1)
		held["H"] = report("h1", "h2", 1000, 3000, 3)
		held["T"] = report("x1", "t1", 2000, 5000, 2)
	}
	removal := []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "R", ByYou: true}}
	want := func(t *testing.T, run string, result domain.SegmentPushResult, held map[string]domain.AnchoredSessionStored) {
		t.Helper()
		if result.Protected != 0 {
			t.Fatalf("%s: %+v", run, result.Sessions)
		}
		if got := guardHeld(held, "H") + " | " + guardHeld(held, "T"); got != "2 h1..h2 | 2 x1..t1" {
			t.Fatalf("%s: the server holds %s", run, got)
		}
	}
	t.Run("push", func(t *testing.T) {
		remote, stored := &segmentRemoteFake{}, &storedRemoteFake{}
		server := newGuardServer(remote, stored)
		service, _ := guardFixture(remote, stored, &guardRecordsFake{})
		service.WithRemovals(&removalRemoteFake{listed: removal})
		service.reports.sources[0].(*segmentSourceFake).batch.Sessions = sessions
		servers(server.held)
		for _, run := range []string{"first run", "second run"} {
			result, err := service.PushSegments(context.Background(), "/work/app")
			if err != nil {
				t.Fatal(err)
			}
			want(t, run, result, server.held)
		}
	})
	t.Run("collect", func(t *testing.T) {
		f, held, _, removals, _ := guardCollector(t, time.Unix(0, 0).UTC())
		removals.listed = removal
		f.claude.batch.Sessions = sessions
		servers(held)
		for _, run := range []string{"first run", "second run"} {
			want(t, run, f.run(t), held)
		}
	})
}

// A session held back for records of a removed session that began before
// automatic reading is said to wait on that removed session, not on one the
// run does not send: no run sends it, and the doctor's fix is the one that
// gives the records up, or allowing the session again.
func TestCollectorNamesARemovedOwnerOlderThanAutomaticReadingAsRemoved(t *testing.T) {
	f, held, _, removals, _ := guardCollector(t, time.UnixMilli(4500).UTC())
	m := []domain.RecordedItem{guardAt("m1", 1000), guardAt("m2", 2000), guardAt("m3", 3000)}
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("F", append(append([]domain.RecordedItem{}, m...), guardAt("f1", 4000))...),
		guardSessionOf("H", append(append([]domain.RecordedItem{}, m...), guardAt("h1", 5000))...)}
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "F", ByYou: false}}
	// Another computer's report of H holds F's records, cut otherwise.
	held["H"] = domain.AnchoredSessionStored{Revision: 3, BodyHash: "sha256:elsewhere", Body: domain.AnchoredSessionBody{RuleVersion: 1, Records: 3,
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "h1", FirstOrdinal: 0, LastOrdinal: 2, StartedAt: "1970-01-01T00:00:01Z", EndedAt: "1970-01-01T00:00:05Z"}}}}
	result := f.run(t)
	if result.Protected != 1 || result.BeforeAutomatic != 1 || len(f.remote.uploads) != 0 {
		t.Fatalf("H held back: %+v uploads=%d", result, len(f.remote.uploads))
	}
	h := result.Sessions[0]
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "H"}
	if h.ID != "H" || h.Lacking == nil || !reflect.DeepEqual(h.Lacking.Removed, []string{"claude F"}) || h.Lacking.Sessions != nil ||
		domain.RecordsLackingFix(key, *h.Lacking) != domain.DropMissingCommand(key) || strings.Contains(h.Reason, "which this run does not send") {
		t.Fatalf("H: %+v lacking %+v", h, h.Lacking)
	}
}

// A fork held back with copies of the original's records asks the server
// nothing in a run that reads the same records: neither its report nor
// which sessions are removed.
func TestCollectorAsksNothingAboutAHeldBackForkThatReadsTheSameRecords(t *testing.T) {
	f := newCollectorFixture(t)
	stored := &storedRemoteFake{uploads: f.remote}
	removals := &removalRemoteFake{}
	f.service.WithRecordGuard(stored).WithUploadRecords(&guardRecordsFake{}, func() time.Time { return f.now }).WithRemovals(removals)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	item := func(id string, second int) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: "t-" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	m := []domain.RecordedItem{item("m1", 20), item("m2", 21), item("m3", 22)}
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("S", append(append([]domain.RecordedItem{}, m...), item("s1", 23))...),
		guardSessionOf("F", append(append([]domain.RecordedItem{}, m...), item("f1", 30), item("f2", 31))...)}
	if first := f.run(t); first.Stored != 2 {
		t.Fatalf("first run: %+v", first)
	}
	held := f.remote.uploads
	// F's file is begun anew without f1.
	f.claude.batch.Sessions[1].Items = append(append([]domain.RecordedItem{}, m...), item("f2", 31))
	for run := 0; run < 4; run++ {
		stored.uploads, stored.asked = &segmentRemoteFake{uploads: held}, nil
		lists := removals.lists
		result := f.run(t)
		asked, listed := "", 0
		if run == 0 {
			asked, listed = "F", 1
		}
		if result.Protected != 1 || result.Unchanged != 1 || len(f.remote.uploads) != 0 || strings.Join(stored.asked, ",") != asked || removals.lists-lists != listed {
			t.Fatalf("run %d: %+v uploads=%d reports read %v removal lists=%d", run, result, len(f.remote.uploads), stored.asked, removals.lists-lists)
		}
	}
}

// A session held back while its files hold a removed session's records,
// that session's own file being gone, is held back before the run asks
// anything. Its records are those it was held back with only once the
// removed session's are left out, so the run asks which sessions are
// removed before it holds it back again, or compares it once its records
// change, as when the record it lacked is read again: what it then sends is
// without the removed session's records.
func TestCollectorLooksForRemovedSessionsBeforeItSendsAHeldBackSessionAgain(t *testing.T) {
	f, held, _, removals, _ := guardCollector(t, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	item := func(id string, second int) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: "t-" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	secret := []domain.RecordedItem{item("secret1", 20), item("secret2", 21)}
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("S", secret...), guardSessionOf("F", append(append([]domain.RecordedItem{}, secret...), item("f1", 30))...)}
	if first := f.run(t); first.Stored != 2 || guardHeld(held, "F") != "1 f1..f1" {
		t.Fatalf("first run: %+v F=%s", first, guardHeld(held, "F"))
	}
	// S is removed and its file deleted; F's file loses f1 and goes on.
	removals.listed = []domain.AnchoredSessionRemoval{{Provider: domain.ProviderClaude, SessionID: "S", ByYou: false}}
	delete(held, "S")
	f.claude.batch.Sessions = []domain.RecordedSession{guardSessionOf("F", append(append([]domain.RecordedItem{}, secret...), item("f2", 31))...)}
	if result := f.run(t); result.Protected != 1 {
		t.Fatalf("F lost f1: %+v", result)
	}
	lists := removals.lists
	if result := f.run(t); result.Protected != 1 || len(f.remote.uploads) != 0 || len(f.content.docs) != 0 || removals.lists != lists+1 {
		t.Fatalf("nothing changed: %+v uploads=%d removal lists=%d", result, len(f.remote.uploads), removals.lists-lists)
	}
	// f1 is read again: F is sent, without the secrets.
	f.claude.batch.Sessions[0].Items = append(append([]domain.RecordedItem{}, secret...), item("f1", 30), item("f2", 31))
	if result := f.run(t); result.Protected != 0 || result.Stored != 1 || guardHeld(held, "F") != "2 f1..f2" || guardDocs(f.content, "F") != "f1a f1b f2a f2b" {
		t.Fatalf("f1 read again: %+v F=%s sent %q", result, guardHeld(held, "F"), guardDocs(f.content, "F"))
	}
}
