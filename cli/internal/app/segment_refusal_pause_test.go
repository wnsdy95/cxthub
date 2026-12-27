package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// refusalLogFake keeps each session's log as the files under .cxt/sessions
// do: a refusal another upload meets again is always written.
type refusalLogFake struct {
	uploadRecordsFake
	logs map[domain.SessionUploadKey][]domain.SessionUploadLogEntry
}

func (f *refusalLogFake) KeepSessionUpload(_ context.Context, _ string, upload domain.AnchoredSessionUpload, _ []domain.SessionPartDocument, entry domain.SessionUploadLogEntry) error {
	if f.logs == nil {
		f.logs = map[domain.SessionUploadKey][]domain.SessionUploadLogEntry{}
	}
	key := domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}
	f.logs[key] = append(f.logs[key], entry)
	return nil
}

func (f *refusalLogFake) ReadSessionUpload(_ context.Context, _ string, key domain.SessionUploadKey, _ bool) (domain.SessionUploadRecord, error) {
	log, ok := f.logs[key]
	if !ok {
		return domain.SessionUploadRecord{}, domain.ErrNotFound
	}
	return domain.SessionUploadRecord{Provider: key.Provider, SessionID: key.SessionID, Log: log}, nil
}

type codedRefusal struct {
	status int
	code   string
}

func (e codedRefusal) Error() string     { return "synthetic refusal " + e.code }
func (e codedRefusal) StatusCode() int   { return e.status }
func (e codedRefusal) ErrorCode() string { return e.code }

// grow adds one record to the session that made the commit, as a new turn
// of it would.
func (f *collectorFixture) grow(id string, second int) {
	f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items,
		domain.RecordedItem{ID: id, Turn: "t" + id, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"})
}

func TestCollectorUploadsNothingOfASessionWhoseReportTheServerRefused(t *testing.T) {
	for _, refusal := range []error{codedRefusal{413, "payload_too_large"}, codedRefusal{422, "validation"}, codedRefusal{409, "conflict"}, segmentUploadStatus(409)} {
		f := newCollectorFixture(t)
		f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
		records := &refusalLogFake{}
		f.service.WithUploadRecords(records, func() time.Time { return f.now })
		f.service.version = "1.2.3"
		key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
		f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
			if upload.SessionID == key.SessionID {
				return domain.AnchoredSessionReceipt{}, refusal
			}
			return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
		}
		// The first refusal: what went up of the conversation in this run is
		// what the server holds without a report. The log says it will not
		// change by itself.
		if first := f.run(t); first.Refused != 1 || first.Paused != 0 || len(f.content.docs) != 2 {
			t.Fatalf("%v: first run: %+v docs=%d", refusal, first, len(f.content.docs))
		}
		line := records.logs[key][0]
		if line.Report != domain.SegmentPushRefused || line.Refusal == "" || line.Cxt != "1.2.3" {
			t.Fatalf("%v: the refusal's line: %+v", refusal, line)
		}

		// The session goes on, turn after turn: nothing of it goes up, not a
		// document and not its report, and the run says why.
		for turn := 0; turn < 3; turn++ {
			f.grow("g"+string(rune('a'+turn)), 20+turn)
			result := f.run(t)
			if result.Paused != 1 || result.Refused != 1 || len(f.content.docs) != 0 || len(f.remote.uploads) != 0 || len(f.source.read) != 0 {
				t.Fatalf("%v: turn %d: %+v docs=%d uploads=%d", refusal, turn, result, len(f.content.docs), len(f.remote.uploads))
			}
			session := result.Sessions[0]
			if session.State != domain.SegmentPushRefused || !strings.Contains(session.Reason, "cxt segments push claude with-commit") || session.Content != "" {
				t.Fatalf("%v: turn %d session: %+v", refusal, turn, session)
			}
		}
		if len(records.logs[key]) != 1 {
			t.Fatalf("%v: a paused run logged: %+v", refusal, records.logs[key])
		}

		// A person's push tries again, and its refusal starts the pause again.
		f.remote.uploads, f.content.docs = nil, nil
		pushed, err := f.service.PushSegmentsOf(context.Background(), "/work/app", []domain.SessionUploadKey{key})
		if err != nil || pushed.Refused != 1 || pushed.Paused != 0 || len(f.remote.uploads) != 1 {
			t.Fatalf("%v: a push by hand: %+v %v", refusal, pushed, err)
		}
		if len(records.logs[key]) != 2 || records.logs[key][1].Automatic {
			t.Fatalf("%v: the push's line: %+v", refusal, records.logs[key])
		}

		// Another cxt tries again on its own.
		f.service.version = "1.2.4"
		f.grow("h", 30)
		if result := f.run(t); result.Paused != 0 || len(f.remote.uploads) != 1 {
			t.Fatalf("%v: a newer cxt: %+v", refusal, result)
		}
		// So does the collector once the pause is over, and then it is
		// taken.
		f.grow("i", 31)
		if result := f.run(t); result.Paused != 1 {
			t.Fatalf("%v: paused again: %+v", refusal, result)
		}
		f.now = f.now.Add(domain.RefusalRetryAfter)
		f.remote.answer = nil
		f.grow("j", 32)
		if result := f.run(t); result.Paused != 0 || result.Stored != 1 || len(f.content.docs) == 0 {
			t.Fatalf("%v: after the pause: %+v", refusal, result)
		}
	}
}

func TestCollectorIsNotPausedByARefusalTheNextUploadPutsRight(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	records := &refusalLogFake{}
	f.service.WithUploadRecords(records, func() time.Time { return f.now })
	refused := true
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if upload.SessionID == "with-commit" && refused {
			return domain.AnchoredSessionReceipt{}, codedRefusal{422, "content_not_held"}
		}
		return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
	}
	if first := f.run(t); first.Refused != 1 {
		t.Fatalf("first run: %+v", first)
	}
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	if line := records.logs[key][0]; line.Refusal != "" {
		t.Fatalf("a part the server no longer holds pauses nothing: %+v", line)
	}
	refused = false
	if second := f.run(t); second.Paused != 0 || second.Stored != 1 || len(f.content.docs) != 1 {
		t.Fatalf("the next run: %+v docs=%d", second, len(f.content.docs))
	}
}

type onTheWayRefusal struct{ codedRefusal }

func (onTheWayRefusal) RefusedOnTheWay() bool { return true }

// A firewall in front of the server can refuse one session's report for its
// text. The other sessions still go up. That one is held back for an hour, not
// for days, as it is not the server's word on it: meanwhile its new turns leave
// no conversation documents that no report names.
func TestCollectorGoesOnAfterAReportRefusedOnTheWay(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	records := &refusalLogFake{}
	f.service.WithUploadRecords(records, func() time.Time { return f.now })
	refused := true
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		if upload.SessionID == "with-commit" && refused {
			return domain.AnchoredSessionReceipt{}, onTheWayRefusal{codedRefusal{status: 403}}
		}
		return domain.AnchoredSessionReceipt{Revision: 1, Changed: true}, nil
	}
	first := f.run(t)
	if first.Refused != 1 || first.Stored == 0 {
		t.Fatalf("first run: %+v", first)
	}
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	if line := records.logs[key][0]; line.Report != domain.SegmentPushRefused || line.Refusal != domain.RefusedOnTheWay || line.Reason == "" {
		t.Fatalf("what the log says: %+v", line)
	}
	refused = false
	f.grow("ga", 20)
	held := f.run(t)
	if held.Paused != 1 || held.Stored != 0 || len(f.content.docs) != 0 || !strings.Contains(held.Sessions[0].Reason, "did not reach the server") {
		t.Fatalf("within the hour: %+v docs=%d", held, len(f.content.docs))
	}
	f.now = f.now.Add(domain.OnTheWayRetryAfter)
	if later := f.run(t); later.Paused != 0 || later.Stored != 1 || len(f.content.docs) == 0 {
		t.Fatalf("after the hour: %+v", later)
	}
}

// Nor does a conversation refused on the way stop the run or stay away: the
// report goes up without it, and the next run sends both.
func TestCollectorGoesOnAfterAConversationRefusedOnTheWay(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.content.answer = func(domain.CIRDocument) (domain.DocumentRef, error) {
		return domain.DocumentRef{}, onTheWayRefusal{codedRefusal{status: 403}}
	}
	first := f.run(t)
	if first.Stored != 2 || first.ContentNotUploaded != 2 || first.Refused != 0 {
		t.Fatalf("first run: %+v", first)
	}
	f.content.answer = nil
	if second := f.run(t); second.Stored != 2 || second.ContentNotUploaded != 0 {
		t.Fatalf("the next run: %+v", second)
	}
}

// A summary refused on the way is sent by the next run too. One the server
// itself does not take is not.
func TestCollectorSendsASummaryRefusedOnTheWayAgain(t *testing.T) {
	for _, test := range []struct {
		refusal error
		again   int
	}{{onTheWayRefusal{codedRefusal{status: 403}}, 1}, {codedRefusal{403, "forbidden"}, 0}} {
		f := newCollectorFixture(t)
		f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
		summaries := &segmentSummaryRemoteFake{err: test.refusal}
		f.service.WithSummaries(summaries, &segmentSummarizerFake{})
		if first := f.run(t); first.Stored != 2 || first.Summaries != 0 {
			t.Fatalf("%v: first run: %+v", test.refusal, first)
		}
		summaries.err = nil
		if second := f.run(t); second.Summaries != test.again || len(summaries.stored) != test.again {
			t.Fatalf("%v: the next run: %+v", test.refusal, second)
		}
	}
}

// An interrupted run leaves on the server the documents it uploaded before
// the report. The run after it builds the same documents from the same
// records and names them in its report, so that they are no longer left
// over: the server holds each document once, by its content.
func TestCollectorAfterAnInterruptedRunNamesWhatThatRunUploaded(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(context.Background())
	f.remote.answer = func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		cancel()
		return domain.AnchoredSessionReceipt{}, context.Canceled
	}
	if _, err := f.service.CollectSegments(ctx, "/work/app"); err == nil {
		t.Fatal("the interrupted run ended well")
	}
	if len(f.content.docs) == 0 {
		t.Fatal("nothing went up before the report")
	}
	uploaded := map[domain.ContentHash]bool{}
	for _, doc := range f.content.docs {
		ref, _ := (&segmentContentRemoteFake{}).PutSessionContent(context.Background(), "", doc)
		uploaded[ref.Hash] = true
	}
	f.remote.answer = nil
	f.run(t)
	if len(f.remote.uploads) == 0 {
		t.Fatal("the run after sent nothing")
	}
	named := map[domain.ContentHash]bool{}
	for _, upload := range f.remote.uploads {
		if upload.Body.Content != nil {
			for _, part := range upload.Body.Content.Parts {
				named[part.Doc] = true
			}
		}
	}
	for doc := range uploaded {
		if !named[doc] {
			t.Fatalf("a document the interrupted run uploaded is named by no report: %s", doc)
		}
	}
}
