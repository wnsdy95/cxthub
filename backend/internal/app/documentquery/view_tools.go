package documentquery

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// docToolsBytes is how much of a document one count of its tools goes
// through, so that a long conversation is counted in several short reads and
// the pages of a conversation that wait for one get their turn in between.
const docToolsBytes = 4 << 20

// ReadDocToolsUsed counts the MCP servers and the skills the events
// [offset, offset+limit) of a document called. The stored index holds no tool
// names, so the events themselves are read. Next is the event to go on at
// when docToolsBytes ended the count before the last event.
func (queries *Queries) ReadDocToolsUsed(ctx context.Context, repo, hash domain.ContentHash, offset, limit int) (domain.ToolsUsed, error) {
	return queries.readDocToolsUsed(ctx, repo, hash, offset, limit, docToolsBytes)
}

func (queries *Queries) readDocToolsUsed(ctx context.Context, repo, hash domain.ContentHash, offset, limit, budget int) (domain.ToolsUsed, error) {
	ctx = queries.readContext(ctx)
	if offset < 0 || limit < 1 {
		return domain.ToolsUsed{}, domain.ErrValidation
	}
	// A count is admitted as a page of events is. As bulk work it would hold
	// what those pages need to open a document, and they do not wait for that:
	// opening a conversation would have refused its own next pages.
	ctx, release, err := queries.acquireViewInteractive(ctx)
	if err != nil {
		return domain.ToolsUsed{}, err
	}
	defer release()
	return repositoryReadForRepo(ctx, queries, repo, func(ctx context.Context) (domain.ToolsUsed, error) {
		source, err := queries.documentReadSource(ctx, repo, hash)
		if err != nil {
			return domain.ToolsUsed{}, err
		}
		events := source.index.Events
		if offset >= len(events) {
			return domain.ToolsUsed{}, domain.ErrValidation
		}
		if limit < len(events)-offset {
			events = events[:offset+limit]
		}
		count, next := domain.NewToolUseCount(), -1
		for position := offset; position < len(events); position++ {
			if err := ctx.Err(); err != nil {
				return domain.ToolsUsed{}, err
			}
			item := events[position]
			// One event is read whatever its size, so that every read goes on.
			if budget -= item.Length; budget < 0 && position > offset {
				next = position
				break
			}
			raw, err := source.read(item.Offset, item.Length)
			if err != nil {
				return domain.ToolsUsed{}, err
			}
			if err := count.Add(raw); err != nil {
				return domain.ToolsUsed{}, err
			}
		}
		used := count.Used()
		used.Next = next
		return used, nil
	})
}
