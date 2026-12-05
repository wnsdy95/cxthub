package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// preparerFake is a content remote that prepares a document apart from
// sending it. It names each document by the text of its first event and
// logs what it does in order.
type preparerFake struct {
	segmentContentRemoteFake
	mu  sync.Mutex
	log []string
	// prepared and sent count documents; most is the most documents ever
	// prepared and not yet answered for.
	prepared, sent, most int
	// fail answers the put of a document with an error.
	fail map[string]error
	// ahead names, for a document, the one whose preparation its send waits
	// for: the send goes on once that preparation started, and fails after
	// a while without it.
	ahead map[string]string
	// started holds, by document, a channel closed when its preparation
	// starts.
	started map[string]chan struct{}
	// blocks names a document whose preparation waits for its context to
	// end and then logs "cancelled <name>".
	blocks string
	// panics names a document whose preparation panics.
	panics string
}

func isClosed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// startedFor is the channel closed when the named preparation starts.
func (f *preparerFake) startedFor(name string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.started == nil {
		f.started = map[string]chan struct{}{}
	}
	if f.started[name] == nil {
		f.started[name] = make(chan struct{})
	}
	return f.started[name]
}

func pipelineName(doc domain.CIRDocument) string {
	return strings.TrimSuffix(doc.Events[0].Blocks[0].Text, "a")
}

func (f *preparerFake) note(line string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, line)
}

func (f *preparerFake) PrepareSessionContent(ctx context.Context, doc domain.CIRDocument) (outbound.PreparedSessionContent, error) {
	name := pipelineName(doc)
	f.note("prepare " + name)
	if started := f.startedFor(name); !isClosed(started) {
		close(started)
	}
	if name == f.panics {
		panic("synthetic prepare panic")
	}
	if name == f.blocks {
		<-ctx.Done()
		f.note("cancelled " + name)
		return outbound.PreparedSessionContent{}, ctx.Err()
	}
	f.mu.Lock()
	f.prepared++
	f.most = max(f.most, f.prepared-f.sent)
	f.mu.Unlock()
	return outbound.PreparedSessionContent{Chunks: outbound.DocumentChunks{Representation: domain.DocumentRepresentation{Hash: domain.HashContent([]byte(name))},
		ReadChunk: func(context.Context, domain.ContentHash) ([]byte, error) { return []byte(name), nil }}}, nil
}

func (f *preparerFake) PutPreparedSessionContent(_ context.Context, _ string, prepared outbound.PreparedSessionContent) (domain.DocumentRef, error) {
	body, _ := prepared.Chunks.ReadChunk(context.Background(), prepared.Chunks.Representation.Hash)
	name := string(body)
	if next := f.ahead[name]; next != "" {
		select {
		case <-f.startedFor(next):
		case <-time.After(5 * time.Second):
			return domain.DocumentRef{}, errors.New("the next document was not prepared while this one was sent")
		}
	}
	f.note("send " + name)
	f.mu.Lock()
	f.sent++
	err := f.fail[name]
	f.mu.Unlock()
	if err != nil {
		return domain.DocumentRef{}, err
	}
	return domain.DocumentRef{Hash: prepared.Chunks.Representation.Hash}, nil
}

func (f *preparerFake) PutSessionContent(ctx context.Context, repoID string, doc domain.CIRDocument) (domain.DocumentRef, error) {
	prepared, err := f.PrepareSessionContent(ctx, doc)
	if err != nil {
		return domain.DocumentRef{}, err
	}
	return f.PutPreparedSessionContent(ctx, repoID, prepared)
}

// Each part's document is prepared while the server takes the one before,
// one ahead at most, and the documents go up in their order.
func TestSegmentUploadPreparesTheNextDocumentWhileOneIsSent(t *testing.T) {
	// The send of each document waits until the next one is being prepared:
	// without the pipeline it fails.
	content := &preparerFake{ahead: map[string]string{"p0": "p1", "p1": "p3"}}
	parts := make([]domain.SessionPartRead, 4)
	for index, name := range []string{"p0", "p1", "", "p3"} {
		if name != "" {
			parts[index].Events = []domain.Event{{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: name + "a"}}}}
		}
	}
	documents := newPartDocuments(context.Background(), content, "repo", parts)
	defer documents.stop()
	if len(content.log) != 0 {
		t.Fatal("a document was prepared before it was asked for")
	}
	for _, step := range []struct {
		index int
		name  string
	}{{0, "p0"}, {1, "p1"}, {3, "p3"}} {
		ref, err := documents.put(step.index)
		if err != nil || ref.Hash != domain.HashContent([]byte(step.name)) {
			t.Fatalf("put %s: %+v %v", step.name, ref, err)
		}
	}
	documents.stop()
	// The documents go up in their order, each prepared once.
	var sends, prepares []string
	for _, line := range content.log {
		if name, ok := strings.CutPrefix(line, "send "); ok {
			sends = append(sends, name)
		} else if name, ok := strings.CutPrefix(line, "prepare "); ok {
			prepares = append(prepares, name)
		}
	}
	if strings.Join(sends, ",") != "p0,p1,p3" || strings.Join(prepares, ",") != "p0,p1,p3" {
		t.Fatalf("log: %v", content.log)
	}
	if content.most > 2 {
		t.Fatalf("%d documents were prepared and not answered for at once; one is sent and one prepared ahead at most", content.most)
	}
}

// The collector's first upload of a long session sends its parts one after
// the other. When the server fails one, the run stops: the part prepared
// ahead is not sent, and no part after the one that failed is remembered as
// sent. The next run sends what is left.
func TestCollectorRemembersNoPartAfterOneThatFailed(t *testing.T) {
	f := newCollectorFixture(t)
	content := &preparerFake{fail: map[string]error{"m2": errors.New("synthetic network failure")}}
	f.source.sealedAt = 1
	f.service.WithSessionContent(content, map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: f.source})
	f.began(time.Date(2031, 1, 2, 0, 0, 0, 0, time.UTC))
	if _, err := f.service.CollectSegments(context.Background(), "/work/app"); err == nil {
		t.Fatal("the run did not stop at the failed document")
	}
	if strings.Contains(strings.Join(content.log, ","), "send m3") {
		t.Fatalf("a document after the failed one was sent: %v", content.log)
	}
	if len(f.remote.uploads) != 0 {
		t.Fatalf("a report was sent without its conversation: %d", len(f.remote.uploads))
	}
	memory := f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")]
	if len(memory.Parts) != 0 || memory.Content != nil {
		t.Fatalf("the collector remembers parts of a conversation it did not finish sending: %+v", memory)
	}
	// The next run sends every part and the report.
	content.fail, content.log = nil, nil
	f.now = f.now.Add(time.Hour)
	f.run(t)
	log := strings.Join(content.log, ",")
	for _, name := range []string{"send m1", "send m2", "send m3"} {
		if !strings.Contains(log, name) {
			t.Fatalf("the next run did not %s: %v", name, content.log)
		}
	}
	if len(f.remote.uploads) == 0 || f.remote.uploads[0].Body.Content == nil || len(f.remote.uploads[0].Body.Content.Parts) != 3 {
		t.Fatalf("the report does not name the three parts: %+v", f.remote.uploads)
	}
}

// A run cancelled while a document is sent stops: stop cancels the
// preparation it started ahead and returns only once that preparation
// ended, so none outlives the run, and nothing more is sent.
func TestSegmentUploadStopsPreparingWhenItIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	content := &preparerFake{blocks: "p1"}
	parts := []domain.SessionPartRead{
		{Events: []domain.Event{{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "p0a"}}}}},
		{Events: []domain.Event{{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "p1a"}}}}},
	}
	documents := newPartDocuments(ctx, content, "repo", parts)
	if _, err := documents.put(0); err != nil {
		t.Fatal(err)
	}
	// p1 is being prepared, and waits for the run's context.
	select {
	case <-content.startedFor("p1"):
	case <-time.After(5 * time.Second):
		t.Fatal("p1 was not prepared ahead")
	}
	stopped := make(chan struct{})
	go func() { documents.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not return")
	}
	content.mu.Lock()
	log := strings.Join(content.log, ",")
	content.mu.Unlock()
	if !strings.Contains(log, "cancelled p1") || strings.Contains(log, "send p1") {
		t.Fatalf("stop returned before the preparation ahead ended, or sent it: %s", log)
	}
}

// A panic in a preparation ahead is raised again in the run's goroutine,
// where whatever recovers there (the collector's crash note) sees it.
func TestSegmentUploadRaisesAPanicOfAPreparationAhead(t *testing.T) {
	content := &preparerFake{panics: "p1"}
	parts := []domain.SessionPartRead{
		{Events: []domain.Event{{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "p0a"}}}}},
		{Events: []domain.Event{{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "p1a"}}}}},
	}
	for _, step := range []string{"put", "stop"} {
		content.started, content.log = nil, nil
		documents := newPartDocuments(context.Background(), content, "repo", parts)
		if _, err := documents.put(0); err != nil {
			t.Fatal(err)
		}
		got := func() (recovered any) {
			defer func() { recovered = recover() }()
			if step == "put" {
				_, _ = documents.put(1)
			} else {
				documents.stop()
			}
			return nil
		}()
		if got != "synthetic prepare panic" {
			t.Fatalf("%s: recovered %v, want the preparation's panic", step, got)
		}
	}
}
