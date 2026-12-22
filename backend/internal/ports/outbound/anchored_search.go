package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// AnchoredSearchStore is what a store adds so that a search does not read
// every report of the repository again: it says which stored version of each
// report is current, and gives the ones that changed. A store without it is
// read in full for each search.
type AnchoredSearchStore interface {
	// AnchoredSearchReadable reports whether this process's account may read what the methods below read. An account that
	// was given rights table by table may lack some.
	AnchoredSearchReadable(ctx context.Context) (bool, error)
	// ListAnchoredSessionMarks lists the mark of every stored report of the repository.
	ListAnchoredSessionMarks(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionMark, error)
	// ReadMarkedAnchoredSessions reads the reports the marks name, and what is stored as open of them. A report this
	// server does not accept as it is stored is left out, as ListRepositoryAnchoredSessions leaves it out.
	ReadMarkedAnchoredSessions(ctx context.Context, repo domain.ContentHash, marks []domain.AnchoredSessionMark) ([]domain.AnchoredSession, []domain.AnchoredPublication, error)

	// ConversationTextStore finds a query in the conversations without opening each document.
	ConversationTextStore
}

// ConversationTextStore reads the texts of conversations as the read index
// keeps them, in blocks.
type ConversationTextStore interface {
	// ListConversationBlocks lists the blocks of those of the documents that the repository holds and that are indexed,
	// in their order.
	ListConversationBlocks(ctx context.Context, repo domain.ContentHash, docs []domain.ContentHash) (map[domain.ContentHash][]domain.ConversationBlock, error)
	// FindConversationBlocks lists which of the documents hold one of the blocks, and where, in the order of each document.
	// It does not say whether a document that is not in the answer is indexed. It answers domain.ErrSearchTooBroad when
	// that takes too long.
	FindConversationBlocks(ctx context.Context, docs []domain.ContentHash, blocks []string) (map[domain.ContentHash][]domain.ConversationBlock, error)
	// ReadConversationBlocks reads the texts of the blocks. A block that is not stored any more is left out.
	ReadConversationBlocks(ctx context.Context, blocks []string) ([]domain.ConversationBlockText, error)
	// MatchConversationBlocks finds the query, in lower case, in the blocks of every repository: the caller keeps the
	// ones of its own. It answers domain.ErrSearchTooBroad when that takes too long.
	MatchConversationBlocks(ctx context.Context, query string) ([]domain.ConversationMatch, error)
	// ReadConversationEvents reads the events of documents the repository holds, in the order they are named: an event's
	// place in its document, where its bytes are, its role and its text. One it does not hold is nil.
	ReadConversationEvents(ctx context.Context, repo domain.ContentHash, events []domain.ConversationEventRef) ([]*domain.DocEventIndex, error)
}
