package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// SearchPackStore reads the packs of the words of a repository's
// conversations (domain.ConversationPack). They only say where to look:
// whether a reader may be shown what is found, and what it says, is read from
// the reports and the documents.
type SearchPackStore interface {
	// SearchPacksReadable reports whether this process's account may do
	// everything that reading the packs and the stored reports takes.
	SearchPacksReadable(ctx context.Context) (bool, error)
	// ListSearchPacks names the packs of the repository, in the order they were made.
	ListSearchPacks(ctx context.Context, repo domain.ContentHash) ([]domain.SearchPack, error)
	// ReadSearchPacks reads packs of the repository, but for their groups. One that is not there any more is left out.
	ReadSearchPacks(ctx context.Context, repo domain.ContentHash, packs []int64) ([]domain.StoredSearchPack, error)
	// ReadSearchPackGroups reads groups of lists and marks of packs. One that is not there is left out.
	ReadSearchPackGroups(ctx context.Context, groups []domain.SearchPackGroup) (map[domain.SearchPackGroup][]byte, error)
	// ReadWholeSearchPack reads all lists of a pack, or all its marks, in their order.
	ReadWholeSearchPack(ctx context.Context, pack int64, marks bool) ([][]byte, error)
	// ReadSearchReports reads what PutSearchReports stored of the repository in this database, or nil.
	ReadSearchReports(ctx context.Context, repo domain.ContentHash) ([]byte, error)
	// ReadConversationEventsAt reads events of documents the repository holds by their place in the document, in the
	// order they are named. One it does not hold is nil.
	ReadConversationEventsAt(ctx context.Context, repo domain.ContentHash, events []domain.ConversationEventPlace) ([]*domain.DocEventIndex, error)
	// HoldingConversationEvents says of each of the events whether its text holds the query, in lower case.
	HoldingConversationEvents(ctx context.Context, repo domain.ContentHash, query string, events []domain.ConversationEventPlace) ([]bool, error)
}

// SearchIndexStore is what the worker that keeps the packs up to date needs
// besides.
type SearchIndexStore interface {
	SearchPackStore
	// SearchPacksWritable reports whether this process's account may write
	// the packs and the reports as well as read them.
	SearchPacksWritable(ctx context.Context) (bool, error)
	// NextSearchRepository names the first repository after the given one that is to be looked at: one that changed since
	// its packs were checked or was to be looked at again by now, or whose stored reports are of another database or do
	// not begin with the format. It is empty when there is none. Deleted repositories have no packs.
	NextSearchRepository(ctx context.Context, after domain.ContentHash, format []byte) (domain.ContentHash, error)
	// ReadConversationTexts calls visit for the events of an indexed document of the repository, a bounded number of
	// them from the given one on, in their order: each with its place, where its bytes are, its hash and role, and its
	// text in lower case. It answers the place of the event after them, which is the given one when there are none.
	ReadConversationTexts(ctx context.Context, repo, doc domain.ContentHash, first int, visit func(domain.DocEventIndex)) (int, error)
	// SearchPackAges says when each pack of the repository was made.
	SearchPackAges(ctx context.Context, repo domain.ContentHash) (map[int64]time.Time, error)
	// PutSearchPack stores a pack and deletes the ones it replaces, as one change. It answers domain.ErrConflict and
	// changes nothing when one of those is not there any more or the repository is deleted. A pack of no events is not
	// stored.
	PutSearchPack(ctx context.Context, repo domain.ContentHash, pack domain.ConversationPackParts, replaced []int64) error
	// PutSearchState stores the revision the packs were brought up to, and how long from now the repository is to be
	// looked at again although it does not change; nil is never. It answers domain.ErrConflict for a deleted repository.
	PutSearchState(ctx context.Context, repo domain.ContentHash, revision domain.RepositoryRevision, again *time.Duration) error
	// SearchReportsAge says how long ago the reports were stored; false when none are, or those of another database or
	// ones that do not begin with the format.
	SearchReportsAge(ctx context.Context, repo domain.ContentHash, format []byte) (time.Duration, bool, error)
	// PutSearchReports keeps the reports of the repository as a search reads them, or none for nil. It changes nothing
	// for a repository without a state.
	PutSearchReports(ctx context.Context, repo domain.ContentHash, reports []byte) error
}
