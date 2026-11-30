package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// RootConversionStore is what converting the conversation documents stored
// in the earlier manifest-root format into the format the server reads needs
// beyond the ordinary stores. Only the PostgreSQL store has it: the format was
// only ever published there.
type RootConversionStore interface {
	// RootConversionWork lists, by repository then document, the
	// manifest-root documents stored session reports still name, after the
	// given repository and document.
	RootConversionWork(ctx context.Context, afterRepo, afterRoot domain.ContentHash, limit int) ([]domain.RootConversionItem, error)
	// StoredRootManifest reads the repository's manifest-root document: its
	// manifest, which hashes to the document's name. A document the
	// repository does not hold is ErrNotFound; one in another format is
	// ErrValidation.
	StoredRootManifest(ctx context.Context, repo, root domain.ContentHash) (domain.ConversationManifest, error)
	// ConvertedDocEvents is the number of events of a document the
	// repository holds in the format the server reads, from its read index.
	// A document not held, or held without its read index, is ErrNotFound.
	ConvertedDocEvents(ctx context.Context, repo, doc domain.ContentHash) (int64, error)
	// AnchoredSessionsNaming lists every stored report of the repository
	// that names the document as a part, archived ones included. With lock,
	// it locks them in the caller's repository transaction.
	AnchoredSessionsNaming(ctx context.Context, repo, doc domain.ContentHash, lock bool) ([]domain.AnchoredSessionName, error)
	// ReplaceAnchoredSessionBody stores the session's body, body hash and
	// revision when its stored body still has the previous hash, and
	// changes nothing else: its uploader, times, archive mark, parent and
	// commit links stay. A report that changed since is ErrConflict.
	ReplaceAnchoredSessionBody(ctx context.Context, session domain.AnchoredSession, previous domain.ContentHash) error
	// PendingRootDocJobs counts the document jobs of the manifest-root
	// format that have not ended.
	PendingRootDocJobs(ctx context.Context) (int64, error)
	// RootConversionRightsMissing names the table rights the conversion
	// needs that the account does not have.
	RootConversionRightsMissing(ctx context.Context) ([]string, error)
	// DatabaseBytes is the size of the database.
	DatabaseBytes(ctx context.Context) (int64, error)
}
