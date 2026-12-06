package store

import (
	"errors"
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// readIndexBackfillShown bounds how many failed documents the error of a read
// index backfill names; it always says how many failed.
const readIndexBackfillShown = 20

// readIndexBackfillFailures collects the documents a read index backfill
// (cxtd index) could not index, so that one document that cannot be read does
// not stop the others: the backfill goes on, and its error at the end names
// them. Running it again tries only the documents still without an index.
type readIndexBackfillFailures struct {
	count  int
	failed []error
}

func (failures *readIndexBackfillFailures) add(repo, hash domain.ContentHash, err error) {
	failures.count++
	if len(failures.failed) < readIndexBackfillShown {
		failures.failed = append(failures.failed, fmt.Errorf("document %s of repository %s: %w", hash, repo, err))
	}
}

func (failures *readIndexBackfillFailures) err() error {
	if failures.count == 0 {
		return nil
	}
	return fmt.Errorf("%d document(s) could not be indexed (the first %d named): %w", failures.count, len(failures.failed), errors.Join(failures.failed...))
}
