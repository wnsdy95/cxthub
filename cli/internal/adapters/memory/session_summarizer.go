package memory

import (
	"context"
	"fmt"
	"os"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SessionSummarizer writes down what a session did in the segments that end
// at its commits, with the distiller and the memory sources a capture uses.
type SessionSummarizer struct {
	sources   map[domain.ProviderKind]outbound.MemorySource
	distiller outbound.MemoryDistiller
	mask      func(folder string, native domain.NativeMemory) (domain.NativeMemory, error)
	// homes are the ways tools write the writer's home folder
	// (domain.HomeSpellings), each written as ~ in what is summarized.
	homes []string
}

// NewSessionSummarizer creates the summarizer. mask hides secret values in
// the tool's own memory the way the conversation was masked; a memory it
// cannot mask is not used.
func NewSessionSummarizer(sources map[domain.ProviderKind]outbound.MemorySource, distiller outbound.MemoryDistiller, mask func(folder string, native domain.NativeMemory) (domain.NativeMemory, error)) *SessionSummarizer {
	home, _ := os.UserHomeDir()
	return &SessionSummarizer{sources: sources, distiller: distiller, mask: mask, homes: domain.HomeSpellings(home)}
}

// Summarize distills each segment's own conversation, as it was recorded
// and without the summaries the tool wrote when it compacted the
// conversation (domain.SegmentConversation): a commit's summary says what was
// done in the segment that ends at it. Neither the conversation before the
// segment nor the context the tool kept of it after a compaction is read: a
// compaction summary, written perhaps days and commits earlier, would stand
// as the baseline of every later commit's summary. A segment in which nothing
// was said, such as a commit made right after another one, gives an empty
// digest. Its key facts are what the session's person decided in the segment
// (personDecisions), and its open tasks the session's own list as it stood
// where the segment ends (openTasks). The tool's own memory is read once, as
// it is now: cxt may run long after the commit, and the tool keeps no earlier
// state of it. When it cannot be read, the segment alone is distilled. A
// summary is read by other people and given to other sessions, so the
// writer's home folder, and the folder names tools derive from a working
// folder, are masked in all it says (domain.WithoutLocalPaths).
func (s *SessionSummarizer) Summarize(ctx context.Context, folder string, provider domain.ProviderKind, sessionID string, conversation domain.CIRDocument, segments []domain.EventSpan) ([]domain.MemoryDigest, error) {
	if s.distiller == nil || s.mask == nil {
		return nil, fmt.Errorf("session summaries unavailable")
	}
	var native *domain.NativeMemory
	if source := s.sources[provider]; source != nil && folder != "" {
		if read, found, err := source.ReadNative(ctx, folder, sessionID); err == nil && found {
			if masked, err := s.mask(folder, read); err == nil {
				native = &masked
			}
		}
	}
	masked := func(text string) string { return domain.WithoutLocalPaths(text, s.homes...) }
	digests := make([]domain.MemoryDigest, 0, len(segments))
	for _, span := range segments {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if span.Start < 0 || span.End <= span.Start || span.End > len(conversation.Events) {
			return nil, fmt.Errorf("session %s: a summary point lies outside the conversation", sessionID)
		}
		segment := domain.SegmentConversation(conversation, span)
		if extractiveConversationDigest(segment.Events, domain.ExtractiveFallbackHeader) == "" {
			// The tool's memory alone tells nothing of the segment.
			digests = append(digests, domain.MemoryDigest{})
			continue
		}
		digest, err := s.distiller.Distill(ctx, segment, native)
		if err != nil {
			return nil, fmt.Errorf("session %s: %w", sessionID, err)
		}
		digest.KeyFacts = append(digest.KeyFacts, personDecisions(segment.Events, masked)...)
		if tasks := openTasks(conversation.Events[:span.End], masked); len(tasks) > 0 {
			digest.OpenTasks, digest.TasksAuthoritative = tasks, true
		}
		digests = append(digests, s.withoutLocalPaths(digest))
	}
	return digests, nil
}

func (s *SessionSummarizer) withoutLocalPaths(digest domain.MemoryDigest) domain.MemoryDigest {
	masked := func(items []string) []string {
		if items == nil {
			return nil
		}
		out := make([]string, len(items))
		for index, item := range items {
			out[index] = domain.WithoutLocalPaths(item, s.homes...)
		}
		return out
	}
	digest.Summary = domain.WithoutLocalPaths(digest.Summary, s.homes...)
	digest.KeyFacts = masked(digest.KeyFacts)
	digest.OpenTasks = masked(digest.OpenTasks)
	return digest
}

var _ outbound.SessionSummarizer = (*SessionSummarizer)(nil)
