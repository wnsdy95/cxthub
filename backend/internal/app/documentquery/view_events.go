package documentquery

import (
	"context"
	"encoding/json"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const docViewBytes = 128 << 10
const docViewScanEvents = 512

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
		visible, bytes, position := 0, 0, offset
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
			if deferred {
				metadata, err := json.Marshal(domain.DocViewEvent{Event: event, Index: position, Deferred: true, Bytes: entry.Length,
					EmptyReasoning: entry.EmptyReasoning, SeedSummary: entry.SeedSummary})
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
				EmptyReasoning: deferred && entry.EmptyReasoning, SeedSummary: deferred && entry.SeedSummary})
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
