package memory

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

type summarizerSourceFake struct {
	folders []string
	native  domain.NativeMemory
	found   bool
	err     error
}

func (f *summarizerSourceFake) ReadNative(_ context.Context, folder, _ string) (domain.NativeMemory, bool, error) {
	f.folders = append(f.folders, folder)
	return f.native, f.found, f.err
}

type summarizerDistillerFake struct {
	events []int
	native []string
	err    error
}

func (f *summarizerDistillerFake) Distill(_ context.Context, cir domain.CIRDocument, native *domain.NativeMemory) (domain.MemoryDigest, error) {
	f.events = append(f.events, len(cir.Events))
	text := "none"
	if native != nil {
		text = native.Text
	}
	f.native = append(f.native, text)
	return domain.MemoryDigest{Summary: "digest"}, f.err
}

func summarizerConversation(events int) domain.CIRDocument {
	doc := domain.CIRDocument{Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV1, SourceProvider: domain.ProviderClaude, SessionOriginID: "session-1"}}
	for index := 0; index < events; index++ {
		doc.Events = append(doc.Events, domain.Event{Kind: domain.EventMessage, Seq: index, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "said"}}})
	}
	return doc
}

func TestSessionSummarizerDistillsEachSegment(t *testing.T) {
	source := &summarizerSourceFake{native: domain.NativeMemory{Provider: domain.ProviderClaude, Text: "secret notes"}, found: true}
	distiller := &summarizerDistillerFake{}
	mask := func(_ string, native domain.NativeMemory) (domain.NativeMemory, error) {
		native.Text = "masked notes"
		return native, nil
	}
	summarizer := NewSessionSummarizer(map[domain.ProviderKind]outbound.MemorySource{domain.ProviderClaude: source}, distiller, mask)
	conversation := summarizerConversation(5)
	digests, err := summarizer.Summarize(context.Background(), "/work/app", domain.ProviderClaude, "session-1", conversation, []domain.EventSpan{{Start: 0, End: 2}, {Start: 2, End: 5}})
	if err != nil || len(digests) != 2 {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	// Each segment is distilled from its own events alone. The tool's memory
	// is read once, for the session's folder, and masked.
	if !reflect.DeepEqual(source.folders, []string{"/work/app"}) || !reflect.DeepEqual(distiller.events, []int{2, 3}) || !reflect.DeepEqual(distiller.native, []string{"masked notes", "masked notes"}) {
		t.Fatalf("read for %v, distilled %v with %v", source.folders, distiller.events, distiller.native)
	}
	if len(conversation.Events) != 5 {
		t.Fatal("the conversation was changed")
	}
}

type summarizerDigestFake struct{ digest domain.MemoryDigest }

func (f summarizerDigestFake) Distill(context.Context, domain.CIRDocument, *domain.NativeMemory) (domain.MemoryDigest, error) {
	return f.digest, nil
}

// What a summary says is read by others: the writer's home folder, and the
// folder names tools derive from a working folder, are masked in all of it.
func TestSessionSummarizerMasksTheWritersHome(t *testing.T) {
	distiller := summarizerDigestFake{digest: domain.MemoryDigest{
		Summary:            "Edited /srv/people/q/app/main.go; the transcript is at /srv/people/q/.claude/projects/-home-q-app/s.jsonl.",
		KeyFacts:           []string{"The config lives in /srv/people/q/app/config.toml."},
		OpenTasks:          []string{"Clean /home/q/tmp."},
		TasksAuthoritative: true,
	}}
	summarizer := NewSessionSummarizer(nil, distiller, func(_ string, native domain.NativeMemory) (domain.NativeMemory, error) { return native, nil })
	summarizer.homes = []string{"/srv/people/q"}
	digests, err := summarizer.Summarize(context.Background(), "", domain.ProviderClaude, "session-1", summarizerConversation(1), []domain.EventSpan{{End: 1}})
	if err != nil || len(digests) != 1 {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	want := domain.MemoryDigest{
		Summary:            "Edited ~/app/main.go; the transcript is at ~/.claude/projects/<project>/s.jsonl.",
		KeyFacts:           []string{"The config lives in ~/app/config.toml."},
		OpenTasks:          []string{"Clean ~/tmp."},
		TasksAuthoritative: true,
	}
	if !reflect.DeepEqual(digests[0], want) {
		t.Fatalf("masked:\n%+v\nwant\n%+v", digests[0], want)
	}
	if distiller.digest.KeyFacts[0] != "The config lives in /srv/people/q/app/config.toml." {
		t.Fatal("the distiller's digest was changed")
	}
	// The summarizer knows the writer's home as each tool writes it: a home
	// on a Windows drive also as Git Bash writes it.
	testenv.SetHome(t, `D:\people\q`)
	if home, err := os.UserHomeDir(); err == nil && home == `D:\people\q` {
		windows := NewSessionSummarizer(nil, summarizerDigestFake{digest: domain.MemoryDigest{Summary: `Ran go test in /d/people/q/app and D:\people\q\app.`}}, func(_ string, native domain.NativeMemory) (domain.NativeMemory, error) { return native, nil })
		if digests, err := windows.Summarize(context.Background(), "", domain.ProviderClaude, "session-1", summarizerConversation(1), []domain.EventSpan{{End: 1}}); err != nil || len(digests) != 1 || digests[0].Summary != `Ran go test in ~/app and ~\app.` {
			t.Fatalf("a Windows home: %+v %v", digests, err)
		}
	}
}

// A task or a decision that is cut inside the writer's home folder still says
// nothing of it.
func TestSessionSummarizerMasksTheHomeBeforeItCutsAText(t *testing.T) {
	long := strings.Repeat("\uac00", 280) + "/srv/people/quentin/app"
	conversation := summarizerConversation(1)
	conversation.Events = append(conversation.Events,
		domain.Event{Kind: domain.EventToolCall, CallID: "plan", ToolName: "update_plan", Input: map[string]interface{}{"plan": []interface{}{map[string]interface{}{"step": long, "status": "pending"}}}},
		domain.Event{Kind: domain.EventToolResult, CallID: "plan", Output: "ok"},
		domain.Event{Kind: domain.EventToolCall, CallID: "form", ToolName: "unknown:AskUserQuestion", Input: map[string]interface{}{"questions": []interface{}{map[string]interface{}{"question": "Where?"}}}},
		domain.Event{Kind: domain.EventToolResult, CallID: "form", Output: `"Where?"="` + long[len("\uac00")*100:] + `"`})
	summarizer := NewSessionSummarizer(nil, summarizerDigestFake{}, func(_ string, native domain.NativeMemory) (domain.NativeMemory, error) { return native, nil })
	summarizer.homes = []string{"/srv/people/quentin"}
	digests, err := summarizer.Summarize(context.Background(), "", domain.ProviderClaude, "session-1", conversation, []domain.EventSpan{{End: len(conversation.Events)}})
	if err != nil || len(digests) != 1 || len(digests[0].OpenTasks) != 1 || len(digests[0].KeyFacts) != 1 {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	for _, text := range []string{digests[0].OpenTasks[0], digests[0].KeyFacts[0]} {
		if strings.Contains(text, "people") {
			t.Fatalf("a part of the home folder is left: %q", text)
		}
	}
}

func TestSessionSummarizerGoesOnWithoutTheToolsMemory(t *testing.T) {
	for name, source := range map[string]*summarizerSourceFake{
		"it is not there":   {found: false},
		"it cannot be read": {err: errors.New("unreadable")},
	} {
		distiller := &summarizerDistillerFake{}
		summarizer := NewSessionSummarizer(map[domain.ProviderKind]outbound.MemorySource{domain.ProviderClaude: source}, distiller, func(_ string, native domain.NativeMemory) (domain.NativeMemory, error) { return native, nil })
		if _, err := summarizer.Summarize(context.Background(), "/work/app", domain.ProviderClaude, "session-1", summarizerConversation(3), []domain.EventSpan{{End: 3}}); err != nil || !reflect.DeepEqual(distiller.native, []string{"none"}) {
			t.Fatalf("%s: %v with %v", name, err, distiller.native)
		}
	}
	// A tool with no memory source, and a session with no folder, are distilled from the conversation alone.
	distiller := &summarizerDistillerFake{}
	summarizer := NewSessionSummarizer(nil, distiller, func(_ string, native domain.NativeMemory) (domain.NativeMemory, error) { return native, nil })
	if _, err := summarizer.Summarize(context.Background(), "", domain.ProviderCodex, "thread-1", summarizerConversation(1), []domain.EventSpan{{End: 1}}); err != nil || !reflect.DeepEqual(distiller.native, []string{"none"}) {
		t.Fatalf("no source: %v with %v", err, distiller.native)
	}
}

func TestSessionSummarizerRefusesWhatItCannotWriteDown(t *testing.T) {
	keep := func(_ string, native domain.NativeMemory) (domain.NativeMemory, error) { return native, nil }
	for name, span := range map[string]domain.EventSpan{
		"a segment with no event":              {Start: 1, End: 1},
		"a segment before the conversation":    {Start: -1, End: 2},
		"a segment past its end":               {Start: 2, End: 4},
		"a segment that ends before it starts": {Start: 2, End: 1},
	} {
		if _, err := NewSessionSummarizer(nil, &summarizerDistillerFake{}, keep).Summarize(context.Background(), "/work/app", domain.ProviderClaude, "session-1", summarizerConversation(3), []domain.EventSpan{span}); err == nil {
			t.Errorf("%s was written down", name)
		}
	}
	failing := &summarizerDistillerFake{err: errors.New("cannot distill")}
	if _, err := NewSessionSummarizer(nil, failing, keep).Summarize(context.Background(), "/work/app", domain.ProviderClaude, "session-1", summarizerConversation(3), []domain.EventSpan{{End: 3}}); err == nil {
		t.Fatal("a failed distillation gave a summary")
	}
	if _, err := NewSessionSummarizer(nil, nil, keep).Summarize(context.Background(), "/work/app", domain.ProviderClaude, "session-1", summarizerConversation(3), []domain.EventSpan{{End: 3}}); err == nil {
		t.Fatal("a summarizer without a distiller gave a summary")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewSessionSummarizer(nil, &summarizerDistillerFake{}, keep).Summarize(cancelled, "/work/app", domain.ProviderClaude, "session-1", summarizerConversation(3), []domain.EventSpan{{End: 3}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled run: %v", err)
	}
}

// A memory that cannot be masked is not given to the distiller: the segment
// alone is summarized.
func TestSessionSummarizerLeavesOutAMemoryItCannotMask(t *testing.T) {
	source := &summarizerSourceFake{native: domain.NativeMemory{Provider: domain.ProviderClaude, Text: "secret notes"}, found: true}
	distiller := &summarizerDistillerFake{}
	unmaskable := func(_ string, _ domain.NativeMemory) (domain.NativeMemory, error) {
		return domain.NativeMemory{}, errors.New(".cxtsecrets could not be read")
	}
	digests, err := NewSessionSummarizer(map[domain.ProviderKind]outbound.MemorySource{domain.ProviderClaude: source}, distiller, unmaskable).Summarize(context.Background(), "/work/app", domain.ProviderClaude, "session-1", summarizerConversation(3), []domain.EventSpan{{End: 3}})
	if err != nil || len(digests) != 1 || !reflect.DeepEqual(distiller.native, []string{"none"}) {
		t.Fatalf("digests %+v, distilled with %v, %v", digests, distiller.native, err)
	}
}
