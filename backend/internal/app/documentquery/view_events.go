package documentquery

import (
	"context"
	"encoding/json"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const docViewBytes = 128 << 10
const docViewScanEvents = 512

// A deferred tool call or result no larger than docViewHeadBytes is read for
// its head, as long as the page has read less than docViewHeadBudget so.
const docViewHeadBytes = 16 << 10
const docViewHeadBudget = 512 << 10

func (queries *Queries) ReadDocViewEvents(ctx context.Context, repo, hash domain.ContentHash, offset, limit int, view string) (domain.DocViewPage, error) {
	ctx = queries.readContext(ctx)
	if offset < -1 || limit < 0 || limit > 100 || (view != "chat" && view != "prompts" && view != "all" && view != "raw") {
		return domain.DocViewPage{}, domain.ErrValidation
	}
	if limit == 0 {
		limit = 20
	}
	return queries.readDocViewEvents(ctx, repo, hash, offset, limit, view)
}

func (queries *Queries) readDocViewEvents(ctx context.Context, repo, hash domain.ContentHash, offset, limit int, view string) (response domain.DocViewPage, resultErr error) {
	ctx, release, err := queries.acquireViewInteractive(ctx)
	if err != nil {
		return domain.DocViewPage{}, err
	}
	defer func() { finishDocumentResponse(ctx, release, resultErr) }()
	ctx, err = queries.reauthorizeDocumentRead(ctx, repo)
	if err != nil {
		return domain.DocViewPage{}, err
	}
	return repositoryReadForRepo(ctx, queries, repo, func(read context.Context) (domain.DocViewPage, error) {
		out := domain.DocViewPage{Hash: hash, Next: -1, Events: []domain.DocViewEvent{}}
		source, err := queries.docViewSource(read, repo, hash)
		if err != nil {
			return out, err
		}
		out.Envelope, out.Total = source.envelope, source.total
		if offset == -1 {
			offset = 0
		}
		if offset > source.total {
			return out, domain.ErrValidation
		}
		out.Offset = offset
		visible, bytes, position, headBytes := 0, 0, offset, 0
		for position < source.total && position-offset < docViewScanEvents && visible < limit {
			if err := read.Err(); err != nil {
				return out, err
			}
			entry, err := source.entry(position)
			if err != nil {
				return out, err
			}
			shown := view == "all" || view == "raw" || (entry.Kind == domain.EventMessage && (view == "chat" || (entry.Role == string(domain.RoleUser) && !entry.CompactSummary)))
			// A call between agents is sent in full where it is shown, as a
			// message is: a reader sees what was asked and reported without
			// opening each call. Other tool traffic and reasoning are
			// described, and read when they are opened.
			toolWork := entry.Kind == domain.EventToolCall && !domain.AgentExchangeTool(entry.ToolName)
			deferred := entry.Length > docViewBytes || (view != "raw" && (!shown || toolWork || entry.Kind == domain.EventToolResult || entry.Kind == domain.EventReasoning || entry.CompactSummary))
			event := domain.CIREvent{Kind: entry.Kind, Role: domain.Role(entry.Role), Seq: entry.Seq, ToolName: entry.ToolName, CompactSummary: entry.CompactSummary}
			cost := entry.Length + 128
			head := ""
			// A tool row the page leaves out says what it did: its tool, its
			// argument or first line, and whether it failed. Only a small one
			// is read for that, and only so much on one page.
			if deferred && (toolWork || entry.Kind == domain.EventToolResult) && entry.Length <= docViewHeadBytes && headBytes+entry.Length <= docViewHeadBudget {
				headBytes += entry.Length
				if raw, err := source.read(entry.Offset, entry.Length); err == nil {
					if full, err := domain.DecodeIndexedEvent(raw, entry.DocEventIndex); err == nil {
						head = domain.ToolEventHead(full)
						event.ProviderToolName, event.IsError = full.ProviderToolName, full.IsError
					}
				} else if read.Err() != nil {
					return out, read.Err()
				}
			}
			if deferred {
				metadata, err := json.Marshal(domain.DocViewEvent{Event: event, Index: position, Deferred: true, Bytes: entry.Length,
					EmptyReasoning: entry.EmptyReasoning, SeedSummary: entry.SeedSummary, Head: head})
				if err != nil {
					return out, err
				}
				cost = len(metadata) + 1
			}
			if len(out.Events) > 0 && bytes+cost > docViewBytes {
				break
			}
			if !deferred {
				raw, err := source.read(entry.Offset, entry.Length)
				if err != nil {
					return out, err
				}
				event, err = domain.DecodeIndexedEvent(raw, entry.DocEventIndex)
				if err != nil {
					return out, err
				}
			}
			out.Events = append(out.Events, domain.DocViewEvent{Event: event, Index: position, Deferred: deferred, Bytes: entry.Length,
				EmptyReasoning: deferred && entry.EmptyReasoning, SeedSummary: deferred && entry.SeedSummary, Head: head})
			bytes += cost
			if shown {
				visible++
			}
			position++
		}
		if position < source.total {
			out.Next = position
		}
		return out, nil
	})
}

// docEventStartsAtOnce is how many events one read of their beginnings names
// at most: as many as one search of a document answers.
const docEventStartsAtOnce = 200

// ReadDocEventStarts reads the beginning of each event indices names, at most
// budget bytes of each, with one read of the document's index: a caller that
// wants only the fields the canonical form puts first, such as the agent
// fields of a message, reads no more of an event than that, and opens the
// document once for all of them. The answer is keyed by event index; an
// index the document does not hold is left out.
func (queries *Queries) ReadDocEventStarts(ctx context.Context, repo, hash domain.ContentHash, indices []int, budget int) (map[int][]byte, error) {
	ctx = queries.readContext(ctx)
	return resourceReadForRepo(ctx, queries, repo, func(ctx context.Context) (map[int][]byte, error) {
		if len(indices) > docEventStartsAtOnce || budget < 1 || budget > 64<<10 {
			return nil, domain.ErrValidation
		}
		starts := make(map[int][]byte, len(indices))
		if len(indices) == 0 {
			return starts, nil
		}
		source, err := queries.documentReadSource(ctx, repo, hash)
		if err != nil {
			return nil, err
		}
		for _, index := range indices {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if _, read := starts[index]; read || index < 0 || index >= len(source.index.Events) || source.index.Events[index].Length <= 0 {
				continue
			}
			item := source.index.Events[index]
			raw, err := source.read(item.Offset, min(item.Length, budget))
			if err != nil {
				return nil, err
			}
			starts[index] = raw
		}
		return starts, nil
	})
}
